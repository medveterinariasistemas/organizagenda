package messaging

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/store"
)

func testPreparedJobOwnership(t *testing.T, db *store.Store, businessID, intentID, attemptID string, now time.Time) {
	t.Helper()
	ctx := context.Background()
	queue := &jobs.Queue{Pool: db.Pool}
	enqueue := func(key string) jobs.Job {
		t.Helper()
		var result jobs.Job
		err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			var err error
			result, _, err = jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: businessID, Kind: "message_dispatch", DedupeKey: key,
				ResourceID: intentID, ResourceVersion: 1, RunAfter: now, MaxAttempts: 5})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := enqueue("dispatch:" + attemptID)
	claimed, err := queue.Claim(ctx, httpapi.NewID(), []string{"message_dispatch"}, now, time.Minute, 10)
	if err != nil || len(claimed) != 1 || claimed[0].ID != first.ID {
		t.Fatalf("owning job claim failed: %v", err)
	}
	claim := claimed[0]
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error { return jobs.AttachAttempt(ctx, tx, claim, attemptID, now) }); err != nil {
		t.Fatal(err)
	}
	future := now.Add(365 * 24 * time.Hour)
	if retry, err := queue.Claim(ctx, httpapi.NewID(), []string{"message_dispatch"}, future, time.Minute, 10); err != nil || len(retry) != 0 {
		t.Fatalf("expired prepared job was reclaimed for another submission: %v", err)
	}
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		return jobs.Retry(ctx, tx, claim, future, future.Add(time.Minute), "network_timeout")
	}); !errors.Is(err, jobs.ErrUnsafeRetry) {
		t.Fatalf("lease expiry authorized retry of prepared effect: %v", err)
	}
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error { return jobs.Complete(ctx, tx, claim, future) }); !errors.Is(err, jobs.ErrClaimLost) {
		t.Fatalf("prepared result was acknowledged as known success: %v", err)
	}
	candidates, err := queue.OrphanCandidates(ctx, future, 10)
	if err != nil || len(candidates) != 1 || candidates[0].PreparedAttemptID != attemptID {
		t.Fatalf("uncertain prepared work missing from reconciliation candidates: %v", err)
	}
	second := enqueue("other-owner:" + attemptID)
	claimed, err = queue.Claim(ctx, httpapi.NewID(), []string{"message_dispatch"}, now, time.Minute, 10)
	if err != nil || len(claimed) != 1 || claimed[0].ID != second.ID {
		t.Fatalf("second ownership probe claim failed: %v", err)
	}
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error { return jobs.AttachAttempt(ctx, tx, claimed[0], attemptID, now) }); err == nil {
		t.Fatal("two jobs obtained ownership of the same prepared attempt")
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE jobs SET prepared_attempt_id=NULL,claim_token=NULL WHERE id=$1", claim.ID); err == nil {
		t.Fatal("prepared ownership was cleared to make an uncertain attempt reclaimable")
	}
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error { return jobs.Cancel(ctx, tx, businessID, first.DedupeKey) }); err != nil {
		t.Fatal(err)
	}
	var status string
	var requested bool
	if err := db.Pool.QueryRow(ctx, "SELECT status,cancel_requested FROM jobs WHERE id=$1", claim.ID).Scan(&status, &requested); err != nil || status != "running" || !requested {
		t.Fatalf("canceling prepared work erased its in-flight result: %v", err)
	}
	original, err := scanIntent(db.Pool.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE id=$1", intentID))
	if err != nil {
		t.Fatal(err)
	}
	client, err := (&crm.Service{DB: db}).CreateClient(ctx, original.AuthorizerID, "", businessID, crm.ClientInput{Name: "Preparacao atomica", Phone: "+5511944444444"})
	if err != nil {
		t.Fatal(err)
	}
	var pending MessageIntent
	var pendingJob jobs.Job
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		var err error
		input := IntentInput{ClientID: client.ID, Kind: ScheduledCampaign, CampaignID: httpapi.NewID(),
			AuthorizerID: original.AuthorizerID, ConfigurationVersion: 1, TemplateID: original.TemplateID}
		if err := insertCampaignFixture(ctx, tx, businessID, input); err != nil {
			return err
		}
		pending, err = insertMessageIntent(ctx, tx, businessID, input)
		if err != nil {
			return err
		}
		pendingJob, _, err = jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: businessID, Kind: "message_dispatch", DedupeKey: "atomic:" + pending.ID,
			ResourceID: pending.ID, ResourceVersion: 1, RunAfter: now, MaxAttempts: 5})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	claimed, err = queue.Claim(ctx, httpapi.NewID(), []string{"message_dispatch"}, now, time.Minute, 10)
	if err != nil || len(claimed) != 1 || claimed[0].ID != pendingJob.ID {
		t.Fatalf("atomic preparation claim failed: %v", err)
	}
	atomicClaim := claimed[0]
	prepareAndAttach := func(at time.Time) error {
		return db.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
			if err := business.RequireAccess(ctx, tx, original.AuthorizerID, businessID); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, "SELECT id FROM whatsapp_channels WHERE business_id=$1 FOR SHARE", businessID); err != nil {
				return nil, err
			}
			attempt, err := prepareMessageAttempt(ctx, tx, pending, client.DestinationVersion, at)
			if err != nil {
				return nil, err
			}
			if err := jobs.AttachAttempt(ctx, tx, atomicClaim, attempt.ID, at); err != nil {
				return nil, err
			}
			return []store.AuditEvent{{Origin: store.OriginWorker, BusinessID: businessID, ResourceType: "message_attempt",
				ResourceID: attempt.ID, Action: "message_attempt.prepared"}}, nil
		})
	}
	expired := now.Add(2 * time.Minute)
	if err := prepareAndAttach(expired); !errors.Is(err, jobs.ErrClaimLost) {
		t.Fatalf("expired worker prepared an unowned effect: %v", err)
	}
	var attempts int
	var reservation, attachment *string
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM message_attempts WHERE intent_id=$1),
		g.reserved_campaign_attempt_id::text,j.prepared_attempt_id::text FROM client_dispatch_gates g JOIN jobs j ON j.id=$2
		WHERE g.business_id=$3 AND g.client_id=$4`, pending.ID, pendingJob.ID, businessID, client.ID).Scan(&attempts, &reservation, &attachment); err != nil || attempts != 0 || reservation != nil || attachment != nil {
		t.Fatalf("claim loss did not atomically roll back preparation/gate/attachment: %v", err)
	}
	reclaimed, err := queue.Claim(ctx, httpapi.NewID(), []string{"message_dispatch"}, expired, time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, candidate := range reclaimed {
		if candidate.ID == pendingJob.ID {
			atomicClaim = candidate
			found = true
		}
	}
	if !found {
		t.Fatal("unprepared rolled-back job could not be reclaimed")
	}
	if err := prepareAndAttach(expired); err != nil {
		t.Fatalf("new owner could not atomically prepare and attach: %v", err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM jobs j JOIN message_attempts a ON a.id=j.prepared_attempt_id
		JOIN client_dispatch_gates g ON g.business_id=a.business_id AND g.client_id=a.client_id AND g.reserved_campaign_attempt_id=a.id
		WHERE j.id=$1 AND a.state='prepared'`, pendingJob.ID).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("successful preparation did not durably commit all ownership records: %v", err)
	}
}

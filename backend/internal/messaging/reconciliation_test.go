package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/testkit"
)

type statusFixture struct {
	dispatch dispatchFixture
	prepared PreparedDispatch
	sent     SubmissionResult
}

func testMessageReconciliation(t *testing.T, database *testkit.Database, service *Service, source *clock.Fake,
	create func(string, bool) statusFixture, claimIntent func(string) jobs.Job, completedCycle func(string, time.Time) string,
	posts func() int32, mode func(string), drain func()) {
	t.Helper()
	ctx := context.Background()
	db := service.DB
	receive := func(fixture statusFixture, status, messageID, recipient, correlation string, occurred time.Time) jobs.Job {
		t.Helper()
		source.Advance(time.Second)
		if messageID == "" {
			messageID = "wamid.evidence." + rand.Text()
		}
		if occurred.IsZero() {
			occurred = source.Now()
		}
		raw, err := json.Marshal(map[string]any{"object": "whatsapp_business_account", "entry": []any{
			map[string]any{"id": "111", "changes": []any{map[string]any{"field": "messages", "value": map[string]any{
				"messaging_product": "whatsapp", "metadata": map[string]string{"phone_number_id": "222"},
				"statuses": []any{map[string]any{"id": messageID, "recipient_id": recipient, "status": status,
					"timestamp": strconv.FormatInt(occurred.Unix(), 10), "biz_opaque_callback_data": correlation,
					"errors": []map[string]int{{"code": 130429}}}},
			}}}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		var channelID string
		if err := db.Pool.QueryRow(ctx, "SELECT id::text FROM whatsapp_channels WHERE business_id=$1", fixture.dispatch.intent.BusinessID).Scan(&channelID); err != nil {
			t.Fatal(err)
		}
		receipt, err := service.ReceiveWebhook(ctx, channelID, signWebhook(raw, "fixture-app-secret"), raw)
		if err != nil || receipt.Inserted != 1 {
			t.Fatalf("status evidence was not authenticated/persisted: %+v %v", receipt, err)
		}
		var eventID string
		if err := db.Pool.QueryRow(ctx, "SELECT id::text FROM webhook_events WHERE batch_id=$1", receipt.BatchID).Scan(&eventID); err != nil {
			t.Fatal(err)
		}
		claimed, err := (&jobs.Queue{Pool: db.Pool}).Claim(ctx, httpapi.NewID(), []string{"webhook_event"}, source.Now(), 5*time.Minute, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, claim := range claimed {
			if claim.ResourceID == eventID {
				return claim
			}
		}
		t.Fatal("status processing job was not claimed")
		return jobs.Job{}
	}
	assertOutcome := func(fixture statusFixture, state, intentState string, accepted bool) {
		t.Helper()
		var actual, logical string
		var at, applied *time.Time
		if err := db.Pool.QueryRow(ctx, `SELECT a.state,i.status,a.accepted_at,a.acceptance_applied_at FROM message_attempts a
			JOIN message_intents i ON i.id=a.intent_id WHERE a.id=$1`, fixture.prepared.Attempt.ID).Scan(&actual, &logical, &at, &applied); err != nil ||
			actual != state || logical != intentState || (at != nil) != accepted || (applied != nil) != accepted {
			t.Fatalf("attempt/logical acceptance differs: %s/%s accepted=%v applied=%v err=%v", actual, logical, at != nil, applied != nil, err)
		}
	}
	t.Run("read evidence resolves uncertainty and sent or delivered cannot regress it", func(t *testing.T) {
		fixture := create("uncertain", false)
		messageID := "wamid.read-proof." + rand.Text()
		claim := receive(fixture, "read", messageID, "5599991111222", fixture.prepared.Attempt.Correlation, time.Time{})
		result, err := service.ProcessStatus(ctx, claim)
		if err != nil || result.Disposition != "processed" || result.AttemptID != fixture.prepared.Attempt.ID {
			t.Fatalf("read evidence did not reconcile original attempt: %+v %v", result, err)
		}
		assertOutcome(fixture, "read", "delivered", true)
		history, err := service.MessageAttempts(ctx, fixture.dispatch.intent.AuthorizerID, fixture.dispatch.intent.BusinessID,
			fixture.dispatch.intent.ID, httpapi.Page{Limit: 25})
		if err != nil || len(history.Items) != 1 || history.Items[0].State != "read" ||
			!history.Items[0].AcceptanceKnown || !history.Items[0].DeliveryConfirmed {
			t.Fatalf("history hid authenticated read/delivery proof: %+v %v", history, err)
		}
		var acceptedAt, counter time.Time
		var deliveredAt, readAt *time.Time
		var reserved *string
		if err := db.Pool.QueryRow(ctx, `SELECT a.accepted_at,a.delivered_at,a.read_at,g.last_campaign_accepted_at,g.reserved_campaign_attempt_id::text
			FROM message_attempts a JOIN client_dispatch_gates g ON g.business_id=a.business_id AND g.client_id=a.client_id WHERE a.id=$1`,
			fixture.prepared.Attempt.ID).Scan(&acceptedAt, &deliveredAt, &readAt, &counter, &reserved); err != nil ||
			deliveredAt == nil || readAt == nil || reserved != nil || !acceptedAt.Equal(counter) {
			t.Fatalf("read did not prove delivery and apply acceptance once: %v", err)
		}
		for _, status := range []string{"delivered", "sent", "read"} {
			current := receive(fixture, status, messageID, "5599991111222", fixture.prepared.Attempt.Correlation, time.Time{})
			if _, err := service.ProcessStatus(ctx, current); err != nil {
				t.Fatal(err)
			}
		}
		assertOutcome(fixture, "read", "delivered", true)
		var current time.Time
		if err := db.Pool.QueryRow(ctx, "SELECT last_campaign_accepted_at FROM client_dispatch_gates WHERE business_id=$1 AND client_id=$2",
			fixture.dispatch.intent.BusinessID, fixture.dispatch.client.ID).Scan(&current); err != nil || !current.Equal(counter) {
			t.Fatalf("later/duplicate evidence reapplied the campaign counter: %v", err)
		}
		if _, err := service.ProcessStatus(ctx, claim); !errors.Is(err, jobs.ErrClaimLost) {
			t.Fatalf("settled inbox claim replayed: %v", err)
		}
	})
	t.Run("asynchronous failure is accepted delivery failure not a safe rejection retry", func(t *testing.T) {
		fixture := create("uncertain", false)
		current := receive(fixture, "failed", "", "5599991111222", fixture.prepared.Attempt.Correlation, time.Time{})
		if result, err := service.ProcessStatus(ctx, current); err != nil || result.Disposition != "processed" {
			t.Fatalf("failed evidence was not reconciled: %+v %v", result, err)
		}
		assertOutcome(fixture, "failed", "failed", true)
		history, err := service.MessageAttempts(ctx, fixture.dispatch.intent.AuthorizerID, fixture.dispatch.intent.BusinessID,
			fixture.dispatch.intent.ID, httpapi.Page{Limit: 25})
		if err != nil || len(history.Items) != 1 || !history.Items[0].AcceptanceKnown || history.Items[0].DeliveryConfirmed ||
			history.Items[0].FailedAt == nil || history.Items[0].SafeToRetry {
			t.Fatalf("history disguised accepted delivery failure as preacceptance rejection: %+v %v", history, err)
		}
		var safe bool
		var deliveredAt, retry *time.Time
		var pending int
		if err := db.Pool.QueryRow(ctx, `SELECT safe_to_retry,delivered_at,retry_not_before,
			(SELECT count(*) FROM jobs WHERE resource_id=a.intent_id AND kind='message_dispatch' AND status IN ('pending','running'))
			FROM message_attempts a WHERE id=$1`, fixture.prepared.Attempt.ID).Scan(&safe, &deliveredAt, &retry, &pending); err != nil ||
			safe || deliveredAt != nil || retry != nil || pending != 0 {
			t.Fatalf("webhook rate-limit code authorized resubmission after acceptance: %v", err)
		}
	})
	t.Run("unknown IDs are never guessed from recipient phone", func(t *testing.T) {
		fixture := create("uncertain", false)
		current := receive(fixture, "delivered", "", fixture.dispatch.client.Phone[1:], "", time.Time{})
		if result, err := service.ProcessStatus(ctx, current); err != nil || result.Disposition != "unassociated" {
			t.Fatalf("recipient identity alone associated an unknown send: %+v %v", result, err)
		}
		assertOutcome(fixture, "unknown", "unknown", false)
	})
	t.Run("known message ID proves missing recipient without requiring opaque callback echo", func(t *testing.T) {
		fixture := create("accept_without_identity", false)
		if fixture.sent.ProviderRecipientID != "" {
			t.Fatal("fixture unexpectedly supplied recipient proof")
		}
		current := receive(fixture, "sent", fixture.sent.ProviderMessageID, "5599991111222", "", time.Time{})
		if _, err := service.ProcessStatus(ctx, current); err != nil {
			t.Fatal(err)
		}
		var identity, reason string
		if err := db.Pool.QueryRow(ctx, "SELECT provider_recipient_id,reason FROM message_attempts WHERE id=$1", fixture.prepared.Attempt.ID).
			Scan(&identity, &reason); err != nil || identity != "5599991111222" || reason != "" {
			t.Fatalf("verified message recipient mapping was not retained: %v", err)
		}
	})
	t.Run("revoked operational access does not erase authenticated outcomes of earlier sends", func(t *testing.T) {
		fixture := create("uncertain", false)
		claim := receive(fixture, "sent", "", "5599991111222", fixture.prepared.Attempt.Correlation, time.Time{})
		if _, err := db.Pool.Exec(ctx, "UPDATE accounts SET active=false WHERE id=$1", fixture.dispatch.intent.AuthorizerID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, "UPDATE businesses SET active=false WHERE id=$1", fixture.dispatch.intent.BusinessID); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := db.Pool.Exec(ctx, "UPDATE accounts SET active=true WHERE id=$1", fixture.dispatch.intent.AuthorizerID); err != nil {
				t.Error(err)
			}
			if _, err := db.Pool.Exec(ctx, "UPDATE businesses SET active=true WHERE id=$1", fixture.dispatch.intent.BusinessID); err != nil {
				t.Error(err)
			}
		}()
		if result, err := service.ProcessStatus(ctx, claim); err != nil || result.Disposition != "processed" {
			t.Fatalf("historical authenticated truth depended on current operational access: %+v %v", result, err)
		}
		assertOutcome(fixture, "accepted", "submitted", true)
	})
	t.Run("message ID and live correlation from different attempts cannot update either history", func(t *testing.T) {
		first, second := create("accept", false), create("accept", false)
		if first.sent.ProviderRecipientID != second.sent.ProviderRecipientID {
			t.Fatal("fixture must share provider recipient identity across distinct attempts")
		}
		before := posts()
		current := receive(first, "delivered", first.sent.ProviderMessageID, first.sent.ProviderRecipientID, second.prepared.Attempt.Correlation, time.Time{})
		result, err := service.ProcessStatus(ctx, current)
		if err != nil || result.Disposition != "contradictory" || result.Reason != "status_correlation_conflict" || result.AttemptID != "" {
			t.Fatalf("ambiguous authenticated evidence chose an arbitrary attempt: %+v %v", result, err)
		}
		for _, fixture := range []statusFixture{first, second} {
			assertOutcome(fixture, "accepted", "submitted", true)
			var delivered *time.Time
			if err := db.Pool.QueryRow(ctx, "SELECT delivered_at FROM message_attempts WHERE id=$1", fixture.prepared.Attempt.ID).Scan(&delivered); err != nil || delivered != nil {
				t.Fatalf("ambiguous status created delivery evidence: %v", err)
			}
		}
		if posts() != before {
			t.Fatal("contradictory evidence caused external resubmission")
		}
	})
	t.Run("contradictory identity and failure after delivery preserve positive evidence", func(t *testing.T) {
		fixture := create("accept", false)
		valid := receive(fixture, "delivered", fixture.sent.ProviderMessageID, fixture.sent.ProviderRecipientID, fixture.prepared.Attempt.Correlation, time.Time{})
		if _, err := service.ProcessStatus(ctx, valid); err != nil {
			t.Fatal(err)
		}
		for _, kind := range []string{"recipient", "message", "correlation", "future", "failed"} {
			messageID, recipient, correlation := fixture.sent.ProviderMessageID, fixture.sent.ProviderRecipientID, fixture.prepared.Attempt.Correlation
			status := "read"
			at := time.Time{}
			switch kind {
			case "recipient":
				recipient = "5511888888888"
			case "message":
				messageID = "wamid.another"
			case "correlation":
				correlation = rand.Text()
			case "future":
				at = source.Now().Add(24 * time.Hour)
			case "failed":
				status = "failed"
			}
			claim := receive(fixture, status, messageID, recipient, correlation, at)
			result, err := service.ProcessStatus(ctx, claim)
			if err != nil || result.Disposition != "contradictory" {
				t.Fatalf("%s evidence was not classified explicitly: %+v %v", kind, result, err)
			}
			assertOutcome(fixture, "delivered", "delivered", true)
		}
		history, err := service.MessageAttempts(ctx, fixture.dispatch.intent.AuthorizerID, fixture.dispatch.intent.BusinessID,
			fixture.dispatch.intent.ID, httpapi.Page{Limit: 25})
		if err != nil || len(history.Items) != 1 || !history.Items[0].DeliveryConfirmed ||
			!slices.Contains(history.Items[0].Warnings, "contradictory_provider_evidence") {
			t.Fatalf("history hid contradictory evidence or erased known delivery: %+v %v", history, err)
		}
		messages, err := service.ListMessages(ctx, fixture.dispatch.intent.AuthorizerID, fixture.dispatch.intent.BusinessID,
			MessageFilter{ClientID: fixture.dispatch.client.ID}, httpapi.Page{Limit: 25})
		if err != nil || len(messages.Items) != 1 || !slices.Contains(messages.Items[0].Warnings, "contradictory_provider_evidence") {
			t.Fatalf("logical history hid the contradiction alert: %+v %v", messages, err)
		}
	})
	t.Run("late acceptance consumes only its immutable original reactivation cycle", func(t *testing.T) {
		fixture := create("uncertain", true)
		oldCycle := fixture.dispatch.intent.CycleAppointmentID
		newCycle := completedCycle(fixture.dispatch.client.ID, source.Now().Add(-time.Hour))
		claim := receive(fixture, "sent", "", "5599991111222", fixture.prepared.Attempt.Correlation, time.Time{})
		if _, err := service.ProcessStatus(ctx, claim); err != nil {
			t.Fatal(err)
		}
		var original, newer int
		if err := db.Pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE cycle_appointment_id=$2),count(*) FILTER(WHERE cycle_appointment_id=$3)
			FROM message_attempts WHERE business_id=$1 AND accepted_at IS NOT NULL`, fixture.dispatch.intent.BusinessID, oldCycle, newCycle).
			Scan(&original, &newer); err != nil || original != 1 || newer != 0 {
			t.Fatalf("late acceptance overwrote a newer completed cycle: %v", err)
		}
	})
	t.Run("late rejected acceptance preserves another prepared owner and prevents its live resubmission", func(t *testing.T) {
		fixture := create("rate_limit", false)
		source.Set(*fixture.sent.RetryAt)
		secondClaim := claimIntent(fixture.dispatch.intent.ID)
		second, err := service.PrepareDispatch(ctx, secondClaim)
		if err != nil || second.Disposition != "prepared" {
			t.Fatalf("second safe attempt was not prepared: %v", err)
		}
		claim := receive(fixture, "sent", "", "5599991111222", fixture.prepared.Attempt.Correlation, time.Time{})
		result, err := service.ProcessStatus(ctx, claim)
		if err != nil || result.Disposition != "contradictory" || result.Reason != "acceptance_after_rejection" {
			t.Fatalf("late contradiction lost known acceptance: %+v %v", result, err)
		}
		var owner string
		if err := db.Pool.QueryRow(ctx, "SELECT reserved_campaign_attempt_id::text FROM client_dispatch_gates WHERE business_id=$1 AND client_id=$2",
			fixture.dispatch.intent.BusinessID, fixture.dispatch.client.ID).Scan(&owner); err != nil || owner != second.Attempt.ID {
			t.Fatalf("old acceptance released the newer reservation: %v", err)
		}
		before := posts()
		if result, err := service.SubmitDispatch(ctx, secondClaim, second); err != nil || result.State != "rejected" || posts() != before {
			t.Fatalf("superseded live capability submitted after original acceptance: %+v %v", result, err)
		}
		assertOutcome(fixture, "accepted", "submitted", true)
	})
	t.Run("old first acceptance and duplicate statuses preserve a newer cycle reservation and counter", func(t *testing.T) {
		fixture := create("rate_limit", true)
		originalTime := source.Now()
		newCycle := completedCycle(fixture.dispatch.client.ID, originalTime.Add(-time.Hour))
		source.Advance(168 * time.Hour)
		rule, err := service.GetReactivationRule(ctx, fixture.dispatch.intent.AuthorizerID, fixture.dispatch.intent.BusinessID)
		if err != nil {
			t.Fatal(err)
		}
		var next MessageIntent
		if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			var err error
			next, _, err = queueReactivation(ctx, tx, rule, reactivationCandidate{ClientID: fixture.dispatch.client.ID, CycleID: newCycle}, source.Now())
			return err
		}); err != nil {
			t.Fatal(err)
		}
		nextClaim := claimIntent(next.ID)
		prepared, err := service.PrepareDispatch(ctx, nextClaim)
		if err != nil || prepared.Disposition != "prepared" {
			t.Fatalf("new cycle could not reserve independently: %+v %v", prepared, err)
		}
		before := posts()
		messageID := "wamid.late-original." + rand.Text()
		old := receive(fixture, "sent", messageID, "5599991111222", fixture.prepared.Attempt.Correlation, originalTime)
		result, err := service.ProcessStatus(ctx, old)
		if err != nil || result.Disposition != "contradictory" || result.Reason != "acceptance_after_rejection" {
			t.Fatalf("old first acceptance was not recorded explicitly: %+v %v", result, err)
		}
		var owner string
		var counter time.Time
		if err := db.Pool.QueryRow(ctx, "SELECT reserved_campaign_attempt_id::text,last_campaign_accepted_at FROM client_dispatch_gates WHERE client_id=$1",
			fixture.dispatch.client.ID).Scan(&owner, &counter); err != nil || owner != prepared.Attempt.ID || !counter.Equal(originalTime) {
			t.Fatalf("old acceptance released new owner or used receipt time as acceptance: owner=%s counter=%v err=%v", owner, counter, err)
		}
		mode("accept")
		newAccepted := source.Now()
		sent, err := service.SubmitDispatch(ctx, nextClaim, prepared)
		if posts() > before {
			drain()
		}
		if err != nil || sent.State != "accepted" || posts() != before+1 {
			t.Fatalf("new cycle was incorrectly consumed or blocked by old evidence: %+v %v", sent, err)
		}
		for index, status := range []string{"read", "delivered", "sent", "read"} {
			old := receive(fixture, status, messageID, "5599991111222", fixture.prepared.Attempt.Correlation, originalTime.Add(time.Duration(index)*time.Second))
			if _, err := service.ProcessStatus(ctx, old); err != nil {
				t.Fatal(err)
			}
			var reserved *string
			if err := db.Pool.QueryRow(ctx, "SELECT reserved_campaign_attempt_id::text,last_campaign_accepted_at FROM client_dispatch_gates WHERE client_id=$1",
				fixture.dispatch.client.ID).Scan(&reserved, &counter); err != nil || reserved != nil || !counter.Equal(newAccepted) {
				t.Fatalf("old/duplicate status regressed newer acceptance: counter=%v err=%v", counter, err)
			}
		}
		var oldConsumed, newConsumed int
		if err := db.Pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE cycle_appointment_id=$2),
			count(*) FILTER(WHERE cycle_appointment_id=$3) FROM message_attempts WHERE client_id=$1 AND accepted_at IS NOT NULL`,
			fixture.dispatch.client.ID, fixture.dispatch.intent.CycleAppointmentID, newCycle).Scan(&oldConsumed, &newConsumed); err != nil ||
			oldConsumed != 1 || newConsumed != 1 || posts() != before+1 {
			t.Fatalf("late evidence changed cycle consumption or repeated submission: old=%d new=%d err=%v", oldConsumed, newConsumed, err)
		}
	})
	t.Run("orphan preparation becomes unknown without age-based retry and later authentic evidence resolves it", func(t *testing.T) {
		fixture := create("prepared", false)
		source.Advance(5 * time.Minute)
		candidate := fixture.dispatch.claim
		candidate.PreparedAttemptID = httpapi.NewID()
		result, err := service.ReconcileOrphan(ctx, candidate)
		if err != nil || result.AttemptID != fixture.prepared.Attempt.ID || result.Reason != "orphan_awaiting_reconciliation" {
			t.Fatalf("orphan trusted caller metadata or guessed nonsubmission: %+v %v", result, err)
		}
		assertOutcome(fixture, "unknown", "unknown", false)
		source.Advance(8 * 24 * time.Hour)
		var owner string
		if err := db.Pool.QueryRow(ctx, "SELECT reserved_campaign_attempt_id::text FROM client_dispatch_gates WHERE business_id=$1 AND client_id=$2",
			fixture.dispatch.intent.BusinessID, fixture.dispatch.client.ID).Scan(&owner); err != nil || owner != fixture.prepared.Attempt.ID {
			t.Fatalf("orphan age released its reservation: %v", err)
		}
		current := receive(fixture, "sent", "", "5599991111222", fixture.prepared.Attempt.Correlation, time.Time{})
		if _, err := service.ProcessStatus(ctx, current); err != nil {
			t.Fatal(err)
		}
		assertOutcome(fixture, "accepted", "submitted", true)
	})
	t.Run("expired known acceptance remains known and does not reapply its counter", func(t *testing.T) {
		fixture := create("accept", false)
		accepted := source.Now()
		if _, err := db.Pool.Exec(ctx, "UPDATE jobs SET status='running',claim_until=$2 WHERE id=$1", fixture.dispatch.claim.ID, accepted); err != nil {
			t.Fatal(err)
		}
		if result, err := service.ReconcileOrphan(ctx, fixture.dispatch.claim); err != nil || result.Reason != "known_outcome" {
			t.Fatalf("orphan classifier downgraded proven acceptance: %+v %v", result, err)
		}
		assertOutcome(fixture, "accepted", "submitted", true)
		var counter time.Time
		if err := db.Pool.QueryRow(ctx, "SELECT last_campaign_accepted_at FROM client_dispatch_gates WHERE business_id=$1 AND client_id=$2",
			fixture.dispatch.intent.BusinessID, fixture.dispatch.client.ID).Scan(&counter); err != nil || !counter.Equal(accepted) {
			t.Fatalf("known orphan reapplied acceptance: %v", err)
		}
	})
	t.Run("orphan candidate waits for live locks and cannot overwrite a committed acceptance", func(t *testing.T) {
		fixture := create("prepared", false)
		source.Advance(5 * time.Minute)
		tx, err := db.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		var holder int
		if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&holder); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "SELECT client_id FROM client_dispatch_gates WHERE business_id=$1 AND client_id=$2 FOR UPDATE",
			fixture.dispatch.intent.BusinessID, fixture.dispatch.client.ID); err != nil {
			t.Fatal(err)
		}
		if err := applyAcceptance(ctx, tx, fixture.dispatch.intent, fixture.prepared.Attempt.ID, "wamid.live-commit", "5599991111222", source.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "UPDATE jobs SET status='done' WHERE id=$1", fixture.dispatch.claim.ID); err != nil {
			t.Fatal(err)
		}
		processing, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		finished := make(chan error, 1)
		go func() {
			_, err := service.ReconcileOrphan(processing, fixture.dispatch.claim)
			finished <- err
		}()
		waiting := false
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity a
				WHERE a.datname=current_database() AND $1=ANY(pg_blocking_pids(a.pid)))`, holder).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if !waiting {
			t.Fatal("orphan classification did not wait for the live destination gate")
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-finished; !errors.Is(err, jobs.ErrClaimLost) {
			t.Fatalf("stale orphan candidate overwrote committed truth: %v", err)
		}
		assertOutcome(fixture, "accepted", "submitted", true)
	})
	t.Run("audit failure rolls back evidence and acceptance before same-claim recovery", func(t *testing.T) {
		fixture := create("uncertain", false)
		claim := receive(fixture, "delivered", "", "5599991111222", fixture.prepared.Attempt.Correlation, time.Time{})
		func() {
			if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
					t.Fatal(err)
				}
			}()
			if _, err := service.ProcessStatus(ctx, claim); err == nil {
				t.Fatal("status/counter committed without mandatory audit")
			}
			assertOutcome(fixture, "unknown", "unknown", false)
		}()
		if _, err := service.ProcessStatus(ctx, claim); err != nil {
			t.Fatal(err)
		}
		assertOutcome(fixture, "delivered", "delivered", true)
	})
}

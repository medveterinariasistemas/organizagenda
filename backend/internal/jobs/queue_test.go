package jobs

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func queueFixture(t *testing.T) (*testkit.Database, *Queue, string, time.Time) {
	t.Helper()
	database := testkit.NewDatabase(t)
	businessID := httpapi.NewID()
	if _, err := database.Pool.Exec(context.Background(), "INSERT INTO businesses(id,name,timezone) VALUES($1,'Fixture','UTC')", businessID); err != nil {
		t.Fatal(err)
	}
	return database, &Queue{Pool: database.Pool}, businessID, time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
}

func enqueueFixture(t *testing.T, queue *Queue, input Input) Job {
	t.Helper()
	var job Job
	err := pgx.BeginFunc(context.Background(), queue.Pool, func(tx pgx.Tx) error {
		var err error
		job, _, err = Enqueue(context.Background(), tx, input)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return job
}

func TestRenewalPreservesOwnershipWithoutCountingPaginationAsAnotherAttempt(t *testing.T) {
	_, queue, businessID, now := queueFixture(t)
	ctx := context.Background()
	enqueueFixture(t, queue, Input{BusinessID: businessID, Kind: "selection", DedupeKey: "renewal",
		ResourceID: httpapi.NewID(), ResourceVersion: 1, RunAfter: now, MaxAttempts: 5})
	claimed, err := queue.Claim(ctx, httpapi.NewID(), []string{"selection"}, now, time.Minute, 1)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("missing renewable claim: %v", err)
	}
	claim := claimed[0]
	next := now.Add(30 * time.Second)
	if err := queue.Renew(ctx, claim, next, time.Minute); err != nil {
		t.Fatal(err)
	}
	var attempts int
	var token string
	var until time.Time
	if err := queue.Pool.QueryRow(ctx, "SELECT attempts,claim_token::text,claim_until FROM jobs WHERE id=$1", claim.ID).
		Scan(&attempts, &token, &until); err != nil || attempts != 1 || token != claim.ClaimToken || !until.Equal(next.Add(time.Minute)) {
		t.Fatalf("renewal changed ownership/attempt count: %v", err)
	}
	forged := claim
	forged.ClaimToken = httpapi.NewID()
	if err := queue.Renew(ctx, forged, next, time.Minute); !errors.Is(err, ErrClaimLost) {
		t.Fatalf("foreign renewal succeeded: %v", err)
	}
	if err := queue.Renew(ctx, claim, until, time.Minute); !errors.Is(err, ErrClaimLost) {
		t.Fatalf("expired renewal succeeded: %v", err)
	}
}

func TestOutboxRollsBackWithDomainAndRequiredAuditAndDeduplicatesImmutableResource(t *testing.T) {
	database, queue, businessID, now := queueFixture(t)
	ctx := context.Background()
	input := Input{BusinessID: businessID, Kind: "selection", DedupeKey: "campaign:fixture", ResourceID: httpapi.NewID(), ResourceVersion: 1, RunAfter: now, MaxAttempts: 5}
	if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := database.Migrator.Exec(context.Background(), "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
			t.Error(err)
		}
	})
	db := &store.Store{Pool: database.Pool}
	var job Job
	write := func() error {
		return db.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
			if _, err := tx.Exec(ctx, "UPDATE businesses SET name='Changed' WHERE id=$1", businessID); err != nil {
				return nil, err
			}
			var err error
			job, _, err = Enqueue(ctx, tx, input)
			if err != nil {
				return nil, err
			}
			return []store.AuditEvent{{Origin: store.OriginWorker, BusinessID: businessID, ResourceType: "job", ResourceID: job.ID, Action: "job.enqueued"}}, nil
		})
	}
	if err := write(); err == nil {
		t.Fatal("outbox/domain mutation committed without audit")
	}
	var name string
	var count int
	if err := queue.Pool.QueryRow(ctx, "SELECT name,(SELECT count(*) FROM jobs) FROM businesses WHERE id=$1", businessID).Scan(&name, &count); err != nil || name != "Fixture" || count != 0 {
		t.Fatalf("outbox/domain did not share rollback: %v", err)
	}
	if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
		t.Fatal(err)
	}
	if err := write(); err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, queue.Pool, func(tx pgx.Tx) error {
		replayed, created, err := Enqueue(ctx, tx, input)
		if err == nil && (created || replayed.ID != job.ID) {
			t.Error("deduplication created another logical job")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	input.ResourceID = httpapi.NewID()
	if err := pgx.BeginFunc(ctx, queue.Pool, func(tx pgx.Tx) error { _, _, err := Enqueue(ctx, tx, input); return err }); !errors.Is(err, ErrDedupeConflict) {
		t.Fatalf("dedupe key silently changed resource: %v", err)
	}
}

func TestIndependentClaimsFenceExpiredWorkersAndResumeCursorWithBoundedRetries(t *testing.T) {
	_, queue, businessID, now := queueFixture(t)
	ctx := context.Background()
	for index := range 20 {
		enqueueFixture(t, queue, Input{BusinessID: businessID, Kind: "selection", DedupeKey: "batch:" + strconv.Itoa(index), ResourceID: httpapi.NewID(), ResourceVersion: 1, RunAfter: now, MaxAttempts: 3})
	}
	var results [2][]Job
	var failures [2]error
	var wait sync.WaitGroup
	begin := make(chan struct{})
	for index := range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-begin
			results[index], failures[index] = queue.Claim(ctx, httpapi.NewID(), []string{"selection"}, now, time.Minute, 10)
		}()
	}
	close(begin)
	wait.Wait()
	seen := map[string]bool{}
	all := []Job{}
	for index, jobs := range results {
		if failures[index] != nil {
			t.Fatal(failures[index])
		}
		for _, job := range jobs {
			if seen[job.ID] {
				t.Fatal("independent workers claimed same job")
			}
			seen[job.ID] = true
			all = append(all, job)
		}
	}
	if len(all) != 20 {
		t.Fatalf("claimed=%d want20", len(all))
	}
	old := all[0]
	for _, job := range all[1:] {
		if err := pgx.BeginFunc(ctx, queue.Pool, func(tx pgx.Tx) error { return Complete(ctx, tx, job, now.Add(time.Second)) }); err != nil {
			t.Fatal(err)
		}
	}
	reclaimed, err := queue.Claim(ctx, httpapi.NewID(), []string{"selection"}, now.Add(time.Minute), time.Minute, 10)
	if err != nil || len(reclaimed) != 1 || reclaimed[0].ID != old.ID || reclaimed[0].ClaimToken == old.ClaimToken {
		t.Fatalf("expired non-effect job not fenced/reclaimed: %v", err)
	}
	cursor := httpapi.NewID()
	if err := pgx.BeginFunc(ctx, queue.Pool, func(tx pgx.Tx) error { return Progress(ctx, tx, old, "recipients", cursor, now.Add(61*time.Second)) }); !errors.Is(err, ErrClaimLost) {
		t.Fatalf("old worker overwrote resumed progress: %v", err)
	}
	current := reclaimed[0]
	if err := pgx.BeginFunc(ctx, queue.Pool, func(tx pgx.Tx) error {
		return Progress(ctx, tx, current, "recipients", cursor, now.Add(61*time.Second))
	}); err != nil {
		t.Fatal(err)
	}
	next := now.Add(3 * time.Minute)
	if err := pgx.BeginFunc(ctx, queue.Pool, func(tx pgx.Tx) error {
		return Retry(ctx, tx, current, now.Add(62*time.Second), next, "dependency_unavailable")
	}); err != nil {
		t.Fatal(err)
	}
	if premature, err := queue.Claim(ctx, httpapi.NewID(), []string{"selection"}, next.Add(-time.Microsecond), time.Minute, 10); err != nil || len(premature) != 0 {
		t.Fatalf("backoff was ignored: %v", err)
	}
	reclaimed, err = queue.Claim(ctx, httpapi.NewID(), []string{"selection"}, next, time.Minute, 10)
	if err != nil || len(reclaimed) != 1 || reclaimed[0].CursorID != cursor || reclaimed[0].Stage != "recipients" {
		t.Fatalf("claim lost persisted stage/cursor: %v", err)
	}
	current = reclaimed[0]
	if err := pgx.BeginFunc(ctx, queue.Pool, func(tx pgx.Tx) error {
		return Retry(ctx, tx, current, next.Add(time.Second), next.Add(time.Minute), "dependency_unavailable")
	}); err != nil {
		t.Fatal(err)
	}
	if final, err := scan(queue.Pool.QueryRow(ctx, "SELECT "+columns+" FROM jobs WHERE id=$1", old.ID)); err != nil || final.Status != "failed" || final.Attempts != 3 {
		t.Fatalf("retry limit was not terminal: %v", err)
	}
	canceled := enqueueFixture(t, queue, Input{BusinessID: businessID, Kind: "selection", DedupeKey: "cancel:fixture", ResourceID: httpapi.NewID(), ResourceVersion: 1, RunAfter: now, MaxAttempts: 3})
	if err := pgx.BeginFunc(ctx, queue.Pool, func(tx pgx.Tx) error { return Cancel(ctx, tx, businessID, canceled.DedupeKey) }); err != nil {
		t.Fatal(err)
	}
	if candidates, err := queue.Claim(ctx, httpapi.NewID(), []string{"selection"}, next, time.Minute, 10); err != nil || len(candidates) != 0 {
		t.Fatalf("canceled job was claimed: %v", err)
	}
}

func TestClaimSkipsHeldRowsAndTerminatesExhaustedAbandonedWork(t *testing.T) {
	_, queue, businessID, now := queueFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first := enqueueFixture(t, queue, Input{BusinessID: businessID, Kind: "selection", DedupeKey: "locked:first", ResourceID: httpapi.NewID(), ResourceVersion: 1, RunAfter: now, MaxAttempts: 1})
	second := enqueueFixture(t, queue, Input{BusinessID: businessID, Kind: "selection", DedupeKey: "locked:second", ResourceID: httpapi.NewID(), ResourceVersion: 1, RunAfter: now, MaxAttempts: 1})
	tx, err := queue.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "SELECT id FROM jobs WHERE id=$1 FOR UPDATE", first.ID); err != nil {
		t.Fatal(err)
	}
	claimed, err := queue.Claim(ctx, httpapi.NewID(), []string{"selection"}, now, time.Minute, 2)
	if err != nil || len(claimed) != 1 || claimed[0].ID != second.ID {
		t.Fatalf("claim did not skip independently held row: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	claimed, err = queue.Claim(ctx, httpapi.NewID(), []string{"selection"}, now.Add(time.Minute), time.Minute, 2)
	if err != nil || len(claimed) != 1 || claimed[0].ID != first.ID {
		t.Fatalf("exhausted work was reclaimed or held row remained blocked: %v", err)
	}
	var status string
	if err := queue.Pool.QueryRow(ctx, "SELECT status FROM jobs WHERE id=$1", second.ID).Scan(&status); err != nil || status != "failed" {
		t.Fatalf("abandoned exhausted claim remained live: %v", err)
	}
}

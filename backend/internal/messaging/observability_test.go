package messaging

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/observability"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func TestWorkerClaimLossHasJobCorrelationAndDoesNotCountAsProcessingFailure(t *testing.T) {
	database := testkit.NewDatabase(t)
	ctx := context.Background()
	bid := httpapi.NewID()
	if _, err := database.Pool.Exec(ctx, "INSERT INTO businesses(id,name,timezone) VALUES($1,'Worker metrics','UTC')", bid); err != nil {
		t.Fatal(err)
	}
	var job jobs.Job
	if err := pgx.BeginFunc(ctx, database.Pool, func(tx pgx.Tx) error {
		var err error
		job, _, err = jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: bid, Kind: "campaign_scan", DedupeKey: "missing_campaign",
			ResourceID: httpapi.NewID(), ResourceVersion: 1, RunAfter: time.Now().UTC(), MaxAttempts: 5})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	automation, err := NewAutomation(&Service{DB: &store.Store{Pool: database.Pool}, Clock: clock.Real{}, Graph: NewGraph(EnvironmentSecrets{})},
		observability.NewLogger(&logs))
	if err != nil {
		t.Fatal(err)
	}
	before := observability.Snapshot()
	if worked, err := automation.RunOnce(ctx); err != nil || !worked {
		t.Fatalf("controlled claim loss did not finish its iteration: %v", err)
	}
	after := observability.Snapshot()
	if after.JobRuns-before.JobRuns != 1 || after.JobClaimLost-before.JobClaimLost != 1 || after.JobErrors != before.JobErrors {
		t.Fatal("claim loss was not distinguished from a failed processing run")
	}
	if !bytes.Contains(logs.Bytes(), []byte(job.ID)) || !bytes.Contains(logs.Bytes(), []byte("automation claim lost")) ||
		bytes.Contains(logs.Bytes(), []byte(bid)) {
		t.Fatal("job correlation missing or business ID exposed in metrics/logs")
	}
}

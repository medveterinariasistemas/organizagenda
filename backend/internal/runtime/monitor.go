package runtime

import (
	"context"
	"log/slog"
	"time"

	"organizagenda/internal/observability"
	"organizagenda/internal/store"
)

func reportOperations(ctx context.Context, db *store.Store) {
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err := db.Ready(ctx)
	var durable store.OperationalSnapshot
	if err == nil {
		durable, err = db.OperationalSnapshot(ctx)
	}
	if parent.Err() != nil {
		return
	}
	local := observability.Snapshot()
	fields := []any{"database_ready", err == nil,
		"http_requests_total", local.HTTPRequests, "http_failures_total", local.HTTPFailures,
		"http_canceled_total", local.HTTPCanceled, "http_panics_total", local.HTTPPanics,
		"job_runs_total", local.JobRuns, "job_errors_total", local.JobErrors, "job_claim_lost_total", local.JobClaimLost}
	if err != nil {
		fields = append(fields, "error", err)
		slog.WarnContext(ctx, "operational snapshot unavailable", fields...)
		return
	}
	fields = append(fields, "jobs_failed", durable.JobsFailed, "jobs_unknown", durable.JobsUnknown,
		"attempts_unknown", durable.AttemptsUnknown, "attempts_failed", durable.AttemptsFailed, "attempts_rejected", durable.AttemptsRejected,
		"database_lock_waiters", durable.LockWaiters, "webhook_unassociated", durable.WebhookUnassociated,
		"webhook_contradictory", durable.WebhookContradictory)
	slog.InfoContext(ctx, "operational snapshot", fields...)
}

// Sampling is local and read-only; failure never resets durable gauges to a fake zero.
func StartMonitoring(ctx context.Context, db *store.Store) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			if ctx.Err() != nil {
				return
			}
			reportOperations(ctx, db)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() {
		cancel()
		<-done
		reportOperations(context.Background(), db)
	}
}

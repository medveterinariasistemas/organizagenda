package messaging

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/observability"
	"organizagenda/internal/store"
)

const automationLease = time.Minute

var automationKinds = []string{"campaign_scan", "reactivation_scan", "reminder_plan", "reminder_settings_scan", "message_dispatch", "webhook_event"}

type Automation struct {
	service  *Service
	queue    *jobs.Queue
	workerID string
	logger   *slog.Logger
}

func NewAutomation(service *Service, logger *slog.Logger) (*Automation, error) {
	if service == nil || service.DB == nil || service.DB.Pool == nil || service.Clock == nil ||
		service.Graph == nil || service.Graph.client == nil || service.Graph.secrets == nil || service.Graph.base == "" || logger == nil {
		return nil, fmt.Errorf("automation requires database, clock, official provider and structured logger")
	}
	return &Automation{service: service, queue: &jobs.Queue{Pool: service.DB.Pool}, workerID: httpapi.NewID(), logger: logger}, nil
}

func (s *Service) ProcessWebhookEvent(ctx context.Context, claim jobs.Job) error {
	if claim.Kind != "webhook_event" || !httpapi.ValidID(claim.ID) || !httpapi.ValidID(claim.BusinessID) ||
		!httpapi.ValidID(claim.ClaimToken) || s.Clock == nil {
		return ErrInvalidInput
	}
	var kind string
	err := s.DB.Pool.QueryRow(ctx, `SELECT e.kind FROM jobs j JOIN webhook_events e ON e.business_id=j.business_id AND e.id=j.resource_id
		WHERE j.business_id=$1 AND j.id=$2 AND j.claim_token=$3 AND j.kind='webhook_event' AND j.resource_version=1
		AND j.status='running' AND NOT j.cancel_requested AND j.claim_until>$4`,
		claim.BusinessID, claim.ID, claim.ClaimToken, s.Clock.Now()).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return jobs.ErrClaimLost
	}
	if err != nil {
		return err
	}
	switch kind {
	case "status":
		_, err = s.ProcessStatus(ctx, claim)
	case "button", "unsupported", "provider_error":
		_, err = s.ProcessReply(ctx, claim)
	default:
		return ErrInvalidInput
	}
	return err
}

func (a *Automation) process(ctx context.Context, claim jobs.Job) error {
	for {
		if err := a.queue.Renew(ctx, claim, a.service.Clock.Now(), automationLease); err != nil {
			return err
		}
		done := true
		var err error
		switch claim.Kind {
		case "campaign_scan":
			var result CampaignScanResult
			result, err = a.service.ProcessCampaignScan(ctx, claim, 100)
			done = result.Done
		case "reactivation_scan":
			var result ReactivationScanResult
			result, err = a.service.ProcessReactivationScan(ctx, claim, 100)
			done = result.Done
		case "reminder_plan", "reminder_settings_scan":
			var result ReminderPlanResult
			result, err = a.service.ProcessReminderPlanning(ctx, claim, 100)
			done = result.Done
		case "message_dispatch":
			var prepared PreparedDispatch
			prepared, err = a.service.PrepareDispatch(ctx, claim)
			if err == nil {
				switch prepared.Disposition {
				case "prepared":
					_, err = a.service.SubmitDispatch(ctx, claim, prepared)
				case "excluded", "deferred":
				default:
					err = ErrInvalidInput
				}
			}
		case "webhook_event":
			err = a.service.ProcessWebhookEvent(ctx, claim)
		default:
			return ErrInvalidInput
		}
		if err != nil || done {
			return err
		}
	}
}

func (a *Automation) retryUnprepared(ctx context.Context, claim jobs.Job, reason string) error {
	return a.service.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		now := a.service.Clock.Now()
		backoff := time.Minute * time.Duration(1<<min(max(claim.Attempts-1, 0), 4))
		if err := jobs.Retry(ctx, tx, claim, now, now.Add(backoff), reason); err != nil {
			return nil, err
		}
		return []store.AuditEvent{{Origin: store.OriginWorker, BusinessID: claim.BusinessID, ResourceType: "job",
			ResourceID: claim.ID, Action: "automation.retry_recorded"}}, nil
	})
}

func (a *Automation) RunOnce(ctx context.Context) (bool, error) {
	orphans, err := a.queue.OrphanCandidates(ctx, a.service.Clock.Now(), 1)
	if err != nil {
		return false, err
	}
	for _, candidate := range orphans {
		jobCtx := observability.WithJob(ctx, candidate.ID)
		a.logger.InfoContext(jobCtx, "orphan reconciliation started", "job_id", candidate.ID)
		if _, err := a.service.ReconcileOrphan(jobCtx, candidate); err != nil && !errors.Is(err, jobs.ErrClaimLost) {
			a.logger.ErrorContext(jobCtx, "orphan reconciliation failed", "job_id", candidate.ID, "error", err)
			return false, err
		}
	}
	claims, err := a.queue.Claim(ctx, a.workerID, automationKinds, a.service.Clock.Now(), automationLease, 1)
	if err != nil {
		return false, err
	}
	for _, claim := range claims {
		jobCtx := observability.WithJob(ctx, claim.ID)
		a.logger.InfoContext(jobCtx, "automation job started", "job_id", claim.ID, "kind", claim.Kind)
		err := a.process(jobCtx, claim)
		lost := errors.Is(err, jobs.ErrClaimLost)
		observability.RecordJob(err != nil && !lost && ctx.Err() == nil, lost)
		if err == nil {
			a.logger.InfoContext(jobCtx, "automation job run finished", "job_id", claim.ID, "kind", claim.Kind)
			continue
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if errors.Is(err, jobs.ErrClaimLost) {
			a.logger.InfoContext(jobCtx, "automation claim lost", "job_id", claim.ID, "kind", claim.Kind)
			continue
		}
		reason := "automation_failed"
		switch {
		case errors.Is(err, ErrSecret):
			reason = "secret_unavailable"
		case errors.Is(err, ErrProvider):
			reason = "provider_unavailable"
		case errors.Is(err, business.ErrNotFound):
			reason = "authorization_revoked"
		case errors.Is(err, ErrAutomationChanged):
			reason = "configuration_changed"
		case errors.Is(err, context.DeadlineExceeded):
			reason = "automation_timeout"
		case errors.Is(err, ErrInvalidInput):
			reason = "invalid_automation_work"
		}
		a.logger.ErrorContext(jobCtx, "automation processing failed", "job_id", claim.ID, "kind", claim.Kind, "reason", reason, "error", err)
		if err := a.retryUnprepared(jobCtx, claim, reason); err != nil {
			if errors.Is(err, jobs.ErrUnsafeRetry) {
				a.logger.WarnContext(jobCtx, "prepared owner retained for reconciliation", "job_id", claim.ID)
			} else if !errors.Is(err, jobs.ErrClaimLost) {
				return false, err
			}
		}
	}
	return len(claims)+len(orphans) > 0, nil
}

func (a *Automation) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		worked, err := a.RunOnce(ctx)
		if err != nil {
			return err
		}
		if worked {
			continue
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

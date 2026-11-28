package messaging

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
)

type reconciliationAttempt struct {
	ID, IntentID, ChannelID, PhoneID, Correlation, MessageID, RecipientID, State string
	AcceptedAt, AppliedAt                                                        *time.Time
}

const reconciliationAttemptColumns = `id::text,intent_id::text,channel_id::text,phone_number_id,opaque_correlation,
	COALESCE(provider_message_id,''),COALESCE(provider_recipient_id,''),state,accepted_at,acceptance_applied_at`

func scanReconciliationAttempt(row pgx.Row) (reconciliationAttempt, error) {
	var attempt reconciliationAttempt
	err := row.Scan(&attempt.ID, &attempt.IntentID, &attempt.ChannelID, &attempt.PhoneID, &attempt.Correlation,
		&attempt.MessageID, &attempt.RecipientID, &attempt.State, &attempt.AcceptedAt, &attempt.AppliedAt)
	return attempt, err
}

// Evidence reconciliation is not a new operational command. Revoked accounts
// and disabled businesses still retain authenticated outcomes of earlier sends.
func lockReconciliation(ctx context.Context, tx pgx.Tx, businessID, attemptID string) (MessageIntent, reconciliationAttempt, error) {
	initial, err := scanReconciliationAttempt(tx.QueryRow(ctx, "SELECT "+reconciliationAttemptColumns+" FROM message_attempts WHERE business_id=$1 AND id=$2", businessID, attemptID))
	if err != nil {
		return MessageIntent{}, initial, err
	}
	intent, err := scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE business_id=$1 AND id=$2", businessID, initial.IntentID))
	if err != nil {
		return intent, initial, err
	}
	if _, err := tx.Exec(ctx, "SELECT id FROM whatsapp_channels WHERE business_id=$1 AND id=$2 FOR SHARE", businessID, initial.ChannelID); err != nil {
		return intent, initial, err
	}
	if intent.Kind == ScheduledCampaign {
		if _, err := tx.Exec(ctx, "SELECT id FROM campaigns WHERE business_id=$1 AND id=$2 FOR SHARE", businessID, intent.CampaignID); err != nil {
			return intent, initial, err
		}
	}
	if err := locking.Clients(ctx, tx, businessID, intent.ClientID); err != nil {
		return intent, initial, err
	}
	intent, err = scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE business_id=$1 AND id=$2 FOR UPDATE", businessID, intent.ID))
	if err != nil {
		return intent, initial, err
	}
	attempt, err := scanReconciliationAttempt(tx.QueryRow(ctx, "SELECT "+reconciliationAttemptColumns+" FROM message_attempts WHERE business_id=$1 AND id=$2 FOR UPDATE", businessID, attemptID))
	return intent, attempt, err
}

func refreshIntentOutcome(ctx context.Context, tx pgx.Tx, intentID string) error {
	_, err := tx.Exec(ctx, `WITH outcome AS (
		SELECT CASE
			WHEN bool_or(state IN ('prepared','submitting','unknown')) THEN 'unknown'
			WHEN bool_or(state IN ('delivered','read')) THEN 'delivered'
			WHEN bool_or(state='accepted') THEN 'submitted'
			ELSE 'failed' END AS status
		FROM message_attempts WHERE intent_id=$1
	), projection AS (
		SELECT status,CASE WHEN status='unknown' THEN 'awaiting_reconciliation'
			WHEN status='failed' THEN COALESCE((SELECT reason FROM message_attempts WHERE intent_id=$1 ORDER BY attempt_number DESC LIMIT 1),'')
			ELSE '' END AS reason FROM outcome
	) UPDATE message_intents i SET status=p.status,reason=p.reason,version=i.version+1
		FROM projection p WHERE i.id=$1 AND (i.status,i.reason) IS DISTINCT FROM (p.status,p.reason)`, intentID)
	return err
}

type ReconciliationResult struct {
	Disposition, Reason, AttemptID string
}

func (s *Service) ProcessStatus(ctx context.Context, claim jobs.Job) (ReconciliationResult, error) {
	if claim.Kind != "webhook_event" || !httpapi.ValidID(claim.ID) || !httpapi.ValidID(claim.BusinessID) || !httpapi.ValidID(claim.ClaimToken) {
		return ReconciliationResult{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return ReconciliationResult{}, fmt.Errorf("reconciliation clock is not configured")
	}
	var result ReconciliationResult
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		now := s.Clock.Now().UTC().Truncate(time.Microsecond)
		var eventID string
		err := tx.QueryRow(ctx, `SELECT resource_id::text FROM jobs WHERE business_id=$1 AND id=$2 AND claim_token=$3
			AND kind='webhook_event' AND resource_version=1 AND status='running' AND NOT cancel_requested AND claim_until>$4`,
			claim.BusinessID, claim.ID, claim.ClaimToken, now).Scan(&eventID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, jobs.ErrClaimLost
		}
		if err != nil {
			return nil, err
		}
		event, err := scanInboxEvent(tx.QueryRow(ctx, "SELECT "+replyEventColumns+" FROM webhook_events WHERE business_id=$1 AND id=$2", claim.BusinessID, eventID))
		if err != nil {
			return nil, err
		}
		if event.Kind != "status" {
			return nil, ErrInvalidInput
		}
		var status, correlation string
		var occurred time.Time
		if err := tx.QueryRow(ctx, "SELECT provider_status,opaque_correlation,occurred_at FROM webhook_events WHERE id=$1", eventID).
			Scan(&status, &correlation, &occurred); err != nil {
			return nil, err
		}
		rows, err := tx.Query(ctx, `SELECT id::text FROM message_attempts WHERE business_id=$1 AND channel_id=$2
			AND (provider_message_id=$3 OR ($4<>'' AND opaque_correlation=$4)) ORDER BY id LIMIT 2`,
			event.BusinessID, event.ChannelID, event.MessageID, correlation)
		if err != nil {
			return nil, err
		}
		matches := []string{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			matches = append(matches, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		result.Disposition, result.Reason = "unassociated", "status_not_correlated"
		var intent MessageIntent
		var attempt reconciliationAttempt
		if len(matches) > 1 {
			result.Disposition, result.Reason = "contradictory", "status_correlation_conflict"
		}
		if len(matches) == 1 {
			intent, attempt, err = lockReconciliation(ctx, tx, event.BusinessID, matches[0])
			if err != nil {
				return nil, err
			}
			result.AttemptID = attempt.ID
			switch {
			case attempt.PhoneID != event.PhoneID:
				result.Disposition, result.Reason = "contradictory", "status_channel_mismatch"
			case correlation != "" && correlation != attempt.Correlation:
				result.Disposition, result.Reason = "contradictory", "status_correlation_conflict"
			case attempt.MessageID != "" && attempt.MessageID != event.MessageID:
				result.Disposition, result.Reason = "contradictory", "status_message_conflict"
			case attempt.RecipientID != "" && attempt.RecipientID != event.SenderID:
				result.Disposition, result.Reason = "contradictory", "status_recipient_conflict"
			case occurred.After(event.ReceivedAt):
				result.Disposition, result.Reason = "contradictory", "status_timestamp_in_future"
			case status != "sent" && status != "delivered" && status != "read" && status != "failed":
				result.Disposition, result.Reason = "ignored", "unsupported_provider_status"
			default:
				result.Disposition, result.Reason = "processed", "status_"+status
			}
		}
		locked, err := scanInboxEvent(tx.QueryRow(ctx, "SELECT "+replyEventColumns+" FROM webhook_events WHERE business_id=$1 AND id=$2 FOR UPDATE", event.BusinessID, event.ID))
		if err != nil {
			return nil, err
		}
		if locked.State != "pending" {
			result.Disposition, result.Reason = locked.State, locked.Reason
		}
		now = s.Clock.Now().UTC().Truncate(time.Microsecond)
		if err := jobs.Progress(ctx, tx, claim, "status_processing", "", now); err != nil {
			return nil, err
		}
		if locked.State == "pending" && result.Disposition == "processed" {
			if attempt.State == "rejected" {
				result.Disposition, result.Reason = "contradictory", "acceptance_after_rejection"
			}
			if err := applyAcceptance(ctx, tx, intent, attempt.ID, event.MessageID, event.SenderID, occurred); err != nil {
				return nil, err
			}
			switch status {
			case "delivered", "read":
				if attempt.State == "failed" {
					result.Disposition, result.Reason = "contradictory", "delivery_after_failure"
				}
				if _, err := tx.Exec(ctx, `UPDATE message_attempts SET state=CASE WHEN state='read' OR $2='read' THEN 'read' ELSE 'delivered' END,
					delivered_at=COALESCE(delivered_at,$3),read_at=CASE WHEN $2='read' THEN COALESCE(read_at,$3) ELSE read_at END,
					reason='' WHERE id=$1`, attempt.ID, status, occurred); err != nil {
					return nil, err
				}
			case "failed":
				if attempt.State == "delivered" || attempt.State == "read" {
					result.Disposition, result.Reason = "contradictory", "failure_after_delivery"
				} else if _, err := tx.Exec(ctx, `UPDATE message_attempts SET state='failed',failed_at=COALESCE(failed_at,$2),
					reason='provider_delivery_failed' WHERE id=$1`, attempt.ID, occurred); err != nil {
					return nil, err
				}
			case "sent":
				if _, err := tx.Exec(ctx, "UPDATE message_attempts SET reason='' WHERE id=$1 AND reason='recipient_identity_unverified'", attempt.ID); err != nil {
					return nil, err
				}
			}
			if err := refreshIntentOutcome(ctx, tx, intent.ID); err != nil {
				return nil, err
			}
			// Accepted evidence fences only untouched retries. Another prepared
			// attempt remains conservative and keeps its own durable reservation.
			if _, err := tx.Exec(ctx, `UPDATE jobs SET status='canceled',cancel_requested=true,reason='acceptance_reconciled',updated_at=clock_timestamp()
				WHERE business_id=$1 AND kind='message_dispatch' AND resource_id=$2 AND prepared_attempt_id IS NULL AND status IN ('pending','running')`,
				event.BusinessID, intent.ID); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `UPDATE jobs SET status='done',reason='',updated_at=clock_timestamp()
				WHERE business_id=$1 AND prepared_attempt_id=$2 AND status IN ('running','unknown')`, event.BusinessID, attempt.ID); err != nil {
				return nil, err
			}
		}
		if locked.State == "pending" {
			if _, err := tx.Exec(ctx, "UPDATE webhook_events SET processing_state=$2,reason=$3,processed_at=$4 WHERE id=$1",
				event.ID, result.Disposition, result.Reason, now); err != nil {
				return nil, err
			}
		}
		if err := jobs.Complete(ctx, tx, claim, now); err != nil {
			return nil, err
		}
		return []store.AuditEvent{{Origin: store.OriginWebhook, BusinessID: event.BusinessID, ResourceType: "webhook_event",
			ResourceID: event.ID, Action: "message_status." + result.Disposition}}, nil
	})
	if err != nil {
		return ReconciliationResult{}, err
	}
	return result, nil
}

func (s *Service) ReconcileOrphan(ctx context.Context, candidate jobs.Job) (ReconciliationResult, error) {
	if !httpapi.ValidID(candidate.BusinessID) || !httpapi.ValidID(candidate.ID) || s.Clock == nil {
		return ReconciliationResult{}, ErrInvalidInput
	}
	var result ReconciliationResult
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		now := s.Clock.Now().UTC().Truncate(time.Microsecond)
		var attemptID string
		err := tx.QueryRow(ctx, `SELECT prepared_attempt_id::text FROM jobs WHERE business_id=$1 AND id=$2
			AND kind='message_dispatch' AND status='running' AND prepared_attempt_id IS NOT NULL AND claim_until<=$3`,
			candidate.BusinessID, candidate.ID, now).Scan(&attemptID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, jobs.ErrClaimLost
		}
		if err != nil {
			return nil, err
		}
		intent, attempt, err := lockReconciliation(ctx, tx, candidate.BusinessID, attemptID)
		if err != nil {
			return nil, err
		}
		var state string
		var until time.Time
		if err := tx.QueryRow(ctx, "SELECT status,claim_until FROM jobs WHERE business_id=$1 AND id=$2 AND prepared_attempt_id=$3 FOR UPDATE",
			candidate.BusinessID, candidate.ID, attempt.ID).Scan(&state, &until); err != nil {
			return nil, err
		}
		now = s.Clock.Now().UTC().Truncate(time.Microsecond)
		if state != "running" || until.After(now) {
			return nil, jobs.ErrClaimLost
		}
		result.AttemptID, result.Disposition, result.Reason = attempt.ID, "processed", "known_outcome"
		jobState := "done"
		if attempt.State == "prepared" || attempt.State == "submitting" || attempt.State == "unknown" {
			result.Disposition, result.Reason, jobState = "unassociated", "orphan_awaiting_reconciliation", "unknown"
			if _, err := tx.Exec(ctx, "UPDATE message_attempts SET state='unknown',reason='orphan_awaiting_reconciliation' WHERE id=$1", attempt.ID); err != nil {
				return nil, err
			}
			if err := refreshIntentOutcome(ctx, tx, intent.ID); err != nil {
				return nil, err
			}
		} else if attempt.State == "rejected" {
			if err := releaseOwnReservation(ctx, tx, intent, attempt.ID); err != nil {
				return nil, err
			}
		} else {
			accepted := now
			if attempt.AcceptedAt != nil {
				accepted = *attempt.AcceptedAt
			}
			if err := applyAcceptance(ctx, tx, intent, attempt.ID, attempt.MessageID, attempt.RecipientID, accepted); err != nil {
				return nil, err
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE jobs SET status=$3,reason=$4,updated_at=clock_timestamp() WHERE business_id=$1 AND id=$2",
			candidate.BusinessID, candidate.ID, jobState, result.Reason); err != nil {
			return nil, err
		}
		return []store.AuditEvent{{Origin: store.OriginWorker, BusinessID: candidate.BusinessID, ResourceType: "message_attempt",
			ResourceID: attempt.ID, Action: "message_orphan.reconciled"}}, nil
	})
	if err != nil {
		return ReconciliationResult{}, err
	}
	return result, nil
}

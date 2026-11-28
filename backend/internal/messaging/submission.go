package messaging

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/jobs"
	"organizagenda/internal/store"
)

var ErrSubmissionConsumed = errors.New("submission capability is missing, mismatched or already consumed")

type SubmissionResult struct {
	State, Reason, ProviderMessageID, ProviderRecipientID string
	RetryAt                                               *time.Time
}

func submissionPayload(ctx context.Context, tx pgx.Tx, scope dispatchScope, attemptID string, tokens replyTokens) (templateSend, string, error) {
	input := templateSend{MessagingProduct: "whatsapp", RecipientType: "individual", Type: "template"}
	var phoneID, format string
	var variables []string
	err := tx.QueryRow(ctx, `SELECT phone_number_id,destination,opaque_correlation,template_name,template_language,parameter_format,variables
		FROM message_attempts WHERE business_id=$1 AND id=$2`, scope.Intent.BusinessID, attemptID).
		Scan(&phoneID, &input.To, &input.Correlation, &input.Template.Name, &input.Template.Language.Code, &format, &variables)
	if err != nil {
		return input, "", err
	}
	input.To = strings.TrimPrefix(input.To, "+")
	var businessName, clientName, zone string
	if err := tx.QueryRow(ctx, `SELECT b.name,b.timezone,c.name FROM businesses b JOIN clients c ON c.business_id=b.id
		WHERE b.id=$1 AND c.id=$2`, scope.Intent.BusinessID, scope.Intent.ClientID).Scan(&businessName, &zone, &clientName); err != nil {
		return input, "", err
	}
	values := map[string]string{"business_name": businessName}
	if names := strings.Fields(clientName); len(names) > 0 {
		values["client_first_name"] = names[0]
	}
	if scope.Appointment != nil {
		location, err := time.LoadLocation(zone)
		if err != nil {
			return input, "", err
		}
		start := scope.Appointment.Start.In(location)
		values["appointment_date"], values["appointment_time"] = start.Format("02/01/2006"), start.Format("15:04")
	}
	parameters := []sendParameter{}
	for _, name := range variables {
		value, ok := values[name]
		if !ok || value == "" || !allowedVariable(scope.Template.Purpose, name) {
			return input, "", ErrInvalidInput
		}
		parameter := sendParameter{Type: "text", Text: value}
		if format == "NAMED" {
			parameter.ParameterName = name
		}
		parameters = append(parameters, parameter)
	}
	if len(parameters) > 0 {
		input.Template.Components = append(input.Template.Components, sendComponent{Type: "body", Parameters: parameters})
	}
	if appointmentMessage(scope.Intent.Kind) {
		buttons, err := replyButtonComponents(tokens)
		if err != nil {
			return input, "", err
		}
		input.Template.Components = append(input.Template.Components, buttons...)
	}
	return input, phoneID, nil
}

// Copies share a single-use capability. A database/network error never grants a
// second call; the durable prepared attempt remains reserved for reconciliation.
func (s *Service) SubmitDispatch(ctx context.Context, claim jobs.Job, prepared PreparedDispatch) (SubmissionResult, error) {
	capability := prepared.capability
	if capability == nil || capability.businessID != claim.BusinessID || capability.jobID != claim.ID ||
		capability.token != claim.ClaimToken || !capability.used.CompareAndSwap(false, true) {
		return SubmissionResult{}, ErrSubmissionConsumed
	}
	if s.Clock == nil {
		return SubmissionResult{}, fmt.Errorf("dispatch clock is not configured")
	}
	var result SubmissionResult
	started := false
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		now := s.Clock.Now().UTC().Truncate(time.Microsecond)
		scope, err := s.lockDispatch(ctx, tx, claim, now, capability.attemptID)
		if err != nil {
			return nil, err
		}
		outcome := sendOutcome{state: "rejected", safeToRetry: true}
		eligibility := evaluateDispatch(scope, now)
		if eligibility.Reason == "" {
			reason, err := s.currentProviderEligibility(ctx, scope)
			if err != nil {
				outcome.reason, outcome.retry = "provider_preflight_unavailable", true
			} else {
				eligibility.Reason = reason
			}
			now = s.Clock.Now().UTC().Truncate(time.Microsecond)
			if err := refreshDispatchAudience(ctx, tx, &scope, now); err != nil {
				return nil, err
			}
			if current := evaluateDispatch(scope, now); current.Reason != "" {
				eligibility = current
			}
		}
		if eligibility.Reason != "" {
			outcome.reason = eligibility.Reason
			outcome.retry = false
		}
		if outcome.reason == "" {
			payload, phoneID, err := submissionPayload(ctx, tx, scope, capability.attemptID, capability.tokens)
			if err != nil {
				return nil, err
			}
			now = s.Clock.Now().UTC().Truncate(time.Microsecond)
			if err := refreshDispatchAudience(ctx, tx, &scope, now); err != nil {
				return nil, err
			}
			if current := evaluateDispatch(scope, now); current.Reason != "" {
				outcome.reason = current.Reason
			} else {
				timeout := 10 * time.Second
				if scope.Appointment != nil {
					timeout = min(timeout, scope.Appointment.Start.Sub(now))
				}
				command, err := tx.Exec(ctx, `UPDATE message_attempts SET state='submitting',submitted_at=$2 WHERE id=$1 AND state='prepared'
					AND EXISTS(SELECT 1 FROM jobs WHERE business_id=$3 AND id=$4 AND claim_token=$5 AND status='running'
						AND prepared_attempt_id=$1 AND NOT cancel_requested AND claim_until>$2)`,
					capability.attemptID, now, claim.BusinessID, claim.ID, claim.ClaimToken)
				if err != nil {
					return nil, err
				}
				if command.RowsAffected() != 1 {
					return nil, jobs.ErrClaimLost
				}
				// Once the adapter is entered, failures after this point are never replayed.
				started = true
				outcome = s.Graph.send(ctx, phoneID, scope.Channel.tokenRef, payload, timeout)
			}
		}
		result = SubmissionResult{State: outcome.state, Reason: outcome.reason, ProviderMessageID: outcome.messageID, ProviderRecipientID: outcome.recipientID}
		now = s.Clock.Now().UTC().Truncate(time.Microsecond)
		if err := settleSubmission(ctx, tx, scope, claim, capability.attemptID, outcome, now, &result); err != nil {
			return nil, err
		}
		return []store.AuditEvent{{ActorID: scope.Intent.AuthorizerID, Origin: store.OriginWorker, BusinessID: scope.Intent.BusinessID,
			ResourceType: "message_attempt", ResourceID: capability.attemptID, Action: "message_attempt." + outcome.state}}, nil
	})
	if err != nil {
		if started {
			// A failed commit may conceal provider acceptance. The persisted prepared
			// attempt and its reservation must survive until authenticated reconciliation.
			return SubmissionResult{State: "unknown", Reason: "submission_persistence_uncertain"}, err
		}
		return SubmissionResult{}, err
	}
	return result, nil
}

func settleSubmission(ctx context.Context, tx pgx.Tx, scope dispatchScope, claim jobs.Job, attemptID string, outcome sendOutcome, now time.Time, result *SubmissionResult) error {
	if outcome.state == "accepted" {
		if err := applyAcceptance(ctx, tx, scope.Intent, attemptID, outcome.messageID, outcome.recipientID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE message_attempts SET reason=$2 WHERE id=$1", attemptID, outcome.reason); err != nil {
			return err
		}
		return jobs.Complete(ctx, tx, claim, now)
	}
	if outcome.state == "unknown" {
		if _, err := tx.Exec(ctx, "UPDATE message_attempts SET state='unknown',reason=$2 WHERE id=$1", attemptID, outcome.reason); err != nil {
			return err
		}
		if err := refreshIntentOutcome(ctx, tx, scope.Intent.ID); err != nil {
			return err
		}
		command, err := tx.Exec(ctx, `UPDATE jobs SET status='unknown',reason=$5,updated_at=clock_timestamp()
			WHERE business_id=$1 AND id=$2 AND claim_token=$3 AND prepared_attempt_id=$4 AND status='running'`,
			claim.BusinessID, claim.ID, claim.ClaimToken, attemptID, outcome.reason)
		if err == nil && command.RowsAffected() != 1 {
			return jobs.ErrClaimLost
		}
		return err
	}
	var number int32
	if err := tx.QueryRow(ctx, "SELECT attempt_number FROM message_attempts WHERE id=$1", attemptID).Scan(&number); err != nil {
		return err
	}
	safe := outcome.safeToRetry && number < maximumMessageAttempts
	retry := safe && outcome.retry
	if _, err := tx.Exec(ctx, "UPDATE message_attempts SET state='rejected',reason=$2,safe_to_retry=$3 WHERE id=$1", attemptID, outcome.reason, safe); err != nil {
		return err
	}
	if err := releaseOwnReservation(ctx, tx, scope.Intent, attemptID); err != nil {
		return err
	}
	var accepted bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM message_attempts WHERE intent_id=$1 AND accepted_at IS NOT NULL)", scope.Intent.ID).Scan(&accepted); err != nil {
		return err
	}
	if accepted {
		if err := refreshIntentOutcome(ctx, tx, scope.Intent.ID); err != nil {
			return err
		}
		return jobs.Complete(ctx, tx, claim, now)
	}
	if !scope.CurrentWork {
		return jobs.Complete(ctx, tx, claim, now)
	}
	status := "failed"
	if !outcome.started && !retry {
		status = "skipped"
	}
	if retry {
		status = "pending"
	}
	if _, err := tx.Exec(ctx, "UPDATE message_intents SET status=$2,reason=$3,version=version+1 WHERE id=$1", scope.Intent.ID, status, outcome.reason); err != nil {
		return err
	}
	if status == "skipped" {
		if err := excludeCampaignRecipient(ctx, tx, scope.Intent, outcome.reason); err != nil {
			return err
		}
	}
	if err := jobs.Complete(ctx, tx, claim, now); err != nil {
		return err
	}
	if retry {
		next := now.Add(time.Minute * time.Duration(1<<uint(number-1)))
		if _, err := tx.Exec(ctx, "UPDATE message_attempts SET retry_not_before=$2 WHERE id=$1", attemptID, next); err != nil {
			return err
		}
		version := scope.Intent.Version + 1
		if _, _, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: scope.Intent.BusinessID, Kind: "message_dispatch",
			DedupeKey: "message:" + scope.Intent.ID + ":" + strconv.FormatInt(version, 10), ResourceID: scope.Intent.ID,
			ResourceVersion: version, RunAfter: next, MaxAttempts: maximumMessageAttempts}); err != nil {
			return err
		}
		result.RetryAt = &next
	}
	if safe && !retry {
		kind, resourceID := "", ""
		var version int64
		if outcome.reason == "reminders_changed" && scope.Reminder != nil && scope.Reminder.Enabled {
			kind, resourceID, version = "reminder_settings_scan", scope.Reminder.ID, scope.Reminder.Version
		}
		if outcome.reason == "reactivation_changed" && scope.Reactivation != nil && scope.Reactivation.Enabled {
			kind, resourceID, version = "reactivation_scan", scope.Reactivation.ID, scope.Reactivation.Version
		}
		if kind != "" {
			if _, _, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: scope.Intent.BusinessID, Kind: kind,
				DedupeKey: "rejected_refresh:" + attemptID, ResourceID: resourceID, ResourceVersion: version,
				RunAfter: now.Add(time.Minute), MaxAttempts: maximumMessageAttempts}); err != nil {
				return err
			}
		}
	}
	return nil
}

func excludeCampaignRecipient(ctx context.Context, tx pgx.Tx, intent MessageIntent, reason string) error {
	if intent.Kind != ScheduledCampaign {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE campaign_recipients SET status='skipped',reason=$4 WHERE business_id=$1 AND campaign_id=$2 AND intent_id=$3",
		intent.BusinessID, intent.CampaignID, intent.ID, reason)
	return err
}

func releaseOwnReservation(ctx context.Context, tx pgx.Tx, intent MessageIntent, attemptID string) error {
	_, err := tx.Exec(ctx, `UPDATE client_dispatch_gates SET reserved_campaign_attempt_id=NULL
		WHERE business_id=$1 AND client_id=$2 AND reserved_campaign_attempt_id=$3`, intent.BusinessID, intent.ClientID, attemptID)
	return err
}

// The caller holds the shared client gate and original attempt lock. First
// acceptance consumes only that immutable cycle and never regresses a later gate.
func applyAcceptance(ctx context.Context, tx pgx.Tx, intent MessageIntent, attemptID, messageID, recipientID string, acceptedAt time.Time) error {
	if !validProviderIdentity(messageID) || (recipientID != "" && !validProviderIdentity(recipientID)) || acceptedAt.IsZero() {
		return ErrInvalidInput
	}
	var existingMessage, existingRecipient string
	var applied, existingAccepted *time.Time
	err := tx.QueryRow(ctx, `SELECT COALESCE(provider_message_id,''),COALESCE(provider_recipient_id,''),accepted_at,acceptance_applied_at
		FROM message_attempts WHERE business_id=$1 AND id=$2 AND intent_id=$3 AND client_id=$4 FOR UPDATE`,
		intent.BusinessID, attemptID, intent.ID, intent.ClientID).Scan(&existingMessage, &existingRecipient, &existingAccepted, &applied)
	if err != nil {
		return err
	}
	if (existingMessage != "" && existingMessage != messageID) || (recipientID != "" && existingRecipient != "" && existingRecipient != recipientID) {
		return ErrWebhookConflict
	}
	if existingAccepted != nil {
		acceptedAt = *existingAccepted
	}
	_, err = tx.Exec(ctx, `UPDATE message_attempts SET state=CASE WHEN state IN ('delivered','read','failed') THEN state ELSE 'accepted' END,
		safe_to_retry=false,retry_not_before=NULL,provider_message_id=COALESCE(provider_message_id,$3),
		provider_recipient_id=COALESCE(provider_recipient_id,NULLIF($4,'')),accepted_at=COALESCE(accepted_at,$5),
		acceptance_applied_at=COALESCE(acceptance_applied_at,$5) WHERE business_id=$1 AND id=$2`,
		intent.BusinessID, attemptID, messageID, recipientID, acceptedAt)
	if err != nil {
		return err
	}
	if applied == nil && !appointmentMessage(intent.Kind) {
		if _, err := tx.Exec(ctx, `UPDATE client_dispatch_gates SET last_campaign_accepted_at=GREATEST(last_campaign_accepted_at,$3),
			reserved_campaign_attempt_id=CASE WHEN reserved_campaign_attempt_id=$4 THEN NULL ELSE reserved_campaign_attempt_id END
			WHERE business_id=$1 AND client_id=$2`, intent.BusinessID, intent.ClientID, acceptedAt, attemptID); err != nil {
			return err
		}
	}
	return refreshIntentOutcome(ctx, tx, intent.ID)
}

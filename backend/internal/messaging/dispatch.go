package messaging

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
)

type dispatchTemplate struct {
	ID, ProviderID, Name, Language, ContentHash, Category, Approval, BlockedReason string
	Format                                                                         string
	Variables                                                                      []string
	Purpose                                                                        Purpose
	Version                                                                        int64
	Enabled                                                                        bool
}

type dispatchScope struct {
	Intent             MessageIntent
	Channel            Channel
	Template           dispatchTemplate
	Campaign           *CampaignRecord
	Reactivation       *ReactivationRule
	Reminder           *ReminderSettings
	Appointment        *reminderAppointment
	Phone              string
	DestinationVersion int64
	Consent            bool
	LastAccepted       *time.Time
	RetryNotBefore     *time.Time
	Reserved           string
	LatestCycle        string
	LastVisit          *time.Time
	Consumed           bool
	Audience           bool
	CurrentWork        bool
	OwnedAttemptID     string
	Reason             string
}

func (scope *dispatchScope) exclude(reason string) {
	if scope.Reason == "" {
		scope.Reason = reason
	}
}

type dispatchEligibility struct {
	Reason  string
	RetryAt *time.Time
}

type PreparedDispatch struct {
	Disposition string
	Reason      string
	RetryAt     *time.Time
	Intent      MessageIntent
	Attempt     PreparedAttempt
	tokens      replyTokens
	capability  *submissionCapability
}

type submissionCapability struct {
	used                     atomic.Bool
	businessID, jobID, token string
	attemptID                string
	tokens                   replyTokens
}

func (s *Service) lockDispatch(ctx context.Context, tx pgx.Tx, claim jobs.Job, now time.Time, ownedAttemptID string) (dispatchScope, error) {
	var scope dispatchScope
	var resourceID string
	var resourceVersion int64
	err := tx.QueryRow(ctx, `SELECT resource_id::text,resource_version FROM jobs WHERE business_id=$1 AND id=$2 AND claim_token=$3
		AND kind='message_dispatch' AND status='running' AND NOT cancel_requested
		AND ((NULLIF($5,'')::uuid IS NULL AND prepared_attempt_id IS NULL) OR prepared_attempt_id=NULLIF($5,'')::uuid) AND claim_until>$4`,
		claim.BusinessID, claim.ID, claim.ClaimToken, now, ownedAttemptID).Scan(&resourceID, &resourceVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return scope, jobs.ErrClaimLost
	}
	if err != nil {
		return scope, err
	}
	scope.OwnedAttemptID = ownedAttemptID
	if ownedAttemptID != "" {
		resourceVersion++
	}
	initial, err := scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE business_id=$1 AND id=$2", claim.BusinessID, resourceID))
	if err != nil {
		return scope, err
	}
	roles := []business.Role{}
	if appointmentMessage(initial.Kind) {
		roles = append(roles, business.Owner)
	}
	if err := business.RequireAccess(ctx, tx, initial.AuthorizerID, claim.BusinessID, roles...); err != nil {
		if !errors.Is(err, business.ErrNotFound) {
			return scope, err
		}
		scope.exclude("authorization_revoked")
	}
	scope.Channel, err = scanChannel(tx.QueryRow(ctx, "SELECT "+channelColumns+" FROM whatsapp_channels WHERE business_id=$1 FOR SHARE", claim.BusinessID))
	if err != nil {
		return scope, err
	}
	err = tx.QueryRow(ctx, `SELECT id::text,provider_id,name,language,reviewed_content_hash,category,approval_status,blocked_reason,
		parameter_format,variables,purpose,version,enabled FROM message_templates WHERE business_id=$1 AND id=$2 FOR SHARE`,
		claim.BusinessID, initial.TemplateID).Scan(&scope.Template.ID, &scope.Template.ProviderID, &scope.Template.Name, &scope.Template.Language,
		&scope.Template.ContentHash, &scope.Template.Category, &scope.Template.Approval, &scope.Template.BlockedReason, &scope.Template.Format,
		&scope.Template.Variables, &scope.Template.Purpose, &scope.Template.Version, &scope.Template.Enabled)
	if err != nil {
		return scope, err
	}
	switch initial.Kind {
	case ScheduledCampaign:
		campaign, err := scanCampaign(tx.QueryRow(ctx, "SELECT "+campaignColumns+campaignSource+"WHERE c.business_id=$1 AND c.id=$2 FOR SHARE OF c", claim.BusinessID, initial.CampaignID))
		if err != nil {
			return scope, err
		}
		scope.Campaign = &campaign
		if campaign.Status != "scheduled" && campaign.Status != "running" {
			scope.exclude("campaign_canceled")
		}
		if campaign.AuthorizerID != initial.AuthorizerID || campaign.TemplateID != initial.TemplateID || campaign.Version != initial.ConfigurationVersion ||
			campaign.TemplateVersion != scope.Template.Version {
			scope.exclude("campaign_changed")
		}
	case Reactivation:
		rule, err := scanReactivation(tx.QueryRow(ctx, "SELECT "+reactivationColumns+" FROM reactivation_rules WHERE business_id=$1 FOR SHARE", claim.BusinessID))
		if errors.Is(err, pgx.ErrNoRows) {
			scope.exclude("reactivation_not_configured")
		} else if err != nil {
			return scope, err
		} else {
			scope.Reactivation = &rule
			if !rule.Enabled || rule.AuthorizerID != initial.AuthorizerID || rule.TemplateID != initial.TemplateID || rule.Version != initial.ConfigurationVersion {
				scope.exclude("reactivation_changed")
			}
		}
	case AppointmentReminder, AppointmentConfirmation:
		settings, err := scanReminderSettings(tx.QueryRow(ctx, "SELECT "+reminderSettingsColumns+" FROM reminder_settings WHERE business_id=$1 FOR SHARE", claim.BusinessID))
		if errors.Is(err, pgx.ErrNoRows) {
			scope.exclude("reminders_not_configured")
		} else if err != nil {
			return scope, err
		} else {
			scope.Reminder = &settings
			enabled, template := settings.Enabled, settings.TemplateID
			if initial.Kind == AppointmentConfirmation {
				enabled, template = settings.ConfirmationEnabled, settings.ConfirmationTemplateID
			}
			if !enabled || settings.AuthorizerID != initial.AuthorizerID || template != initial.TemplateID || settings.Version != initial.ConfigurationVersion {
				scope.exclude("reminders_changed")
			}
		}
		prior, err := scanReminderAppointment(tx.QueryRow(ctx, "SELECT "+reminderAppointmentColumns+" FROM appointments WHERE business_id=$1 AND id=$2", claim.BusinessID, initial.AppointmentID))
		if err != nil {
			return scope, err
		}
		if err := locking.Professionals(ctx, tx, claim.BusinessID, prior.ProfessionalID); err != nil {
			return scope, err
		}
		if err := locking.Clients(ctx, tx, claim.BusinessID, initial.ClientID, prior.ClientID); err != nil {
			return scope, err
		}
		current, err := scanReminderAppointment(tx.QueryRow(ctx, "SELECT "+reminderAppointmentColumns+" FROM appointments WHERE business_id=$1 AND id=$2 FOR UPDATE", claim.BusinessID, initial.AppointmentID))
		if err != nil {
			return scope, err
		}
		if current.ProfessionalID != prior.ProfessionalID || current.ClientID != prior.ClientID {
			return scope, ErrVersionConflict
		}
		scope.Appointment = &current
	default:
		return scope, ErrInvalidInput
	}
	if !appointmentMessage(initial.Kind) {
		if err := locking.Clients(ctx, tx, claim.BusinessID, initial.ClientID); err != nil {
			return scope, err
		}
	}
	scope.Intent, err = scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE business_id=$1 AND id=$2 FOR UPDATE", claim.BusinessID, resourceID))
	if err != nil {
		return scope, err
	}
	scope.CurrentWork = scope.Intent.Version == resourceVersion && scope.Intent.TemplateID == initial.TemplateID &&
		scope.Intent.AuthorizerID == initial.AuthorizerID && scope.Intent.ConfigurationVersion == initial.ConfigurationVersion
	scope.RetryNotBefore, err = retryNotBefore(ctx, tx, scope.Intent.ID)
	if err != nil {
		return scope, err
	}
	if !scope.CurrentWork {
		scope.exclude("work_superseded")
	}
	if (ownedAttemptID == "" && scope.Intent.Status != "pending") || (ownedAttemptID != "" && scope.Intent.Status != "prepared") {
		scope.exclude("message_not_pending")
	}
	if scope.Intent.TemplateID != initial.TemplateID || scope.Intent.AuthorizerID != initial.AuthorizerID || scope.Intent.ConfigurationVersion != initial.ConfigurationVersion {
		scope.exclude("work_superseded")
	}
	err = tx.QueryRow(ctx, `SELECT COALESCE(c.phone,''),c.destination_version,
		COALESCE(e.state='granted' AND e.destination=c.phone,false),g.last_campaign_accepted_at,COALESCE(g.reserved_campaign_attempt_id::text,'')
		FROM clients c JOIN client_dispatch_gates g ON g.business_id=c.business_id AND g.client_id=c.id
		LEFT JOIN client_consents p ON p.business_id=c.business_id AND p.client_id=c.id AND p.destination_version=c.destination_version AND p.purpose=$3
		LEFT JOIN consent_events e ON e.id=p.last_event_id WHERE c.business_id=$1 AND c.id=$2`,
		claim.BusinessID, scope.Intent.ClientID, scope.Template.Purpose).Scan(&scope.Phone, &scope.DestinationVersion, &scope.Consent, &scope.LastAccepted, &scope.Reserved)
	if err != nil {
		return scope, err
	}
	if ownedAttemptID != "" {
		var state, channelID, templateID, contentHash, destination, intentID string
		var channelVersion, templateVersion, destinationVersion int64
		err := tx.QueryRow(ctx, `SELECT state,channel_id::text,channel_version,template_id::text,template_version,template_content_hash,
			destination,destination_version,intent_id::text FROM message_attempts WHERE business_id=$1 AND id=$2 FOR UPDATE`,
			claim.BusinessID, ownedAttemptID).Scan(&state, &channelID, &channelVersion, &templateID, &templateVersion, &contentHash, &destination, &destinationVersion, &intentID)
		if err != nil {
			return scope, err
		}
		if state != "prepared" || intentID != scope.Intent.ID {
			return scope, ErrAttemptExists
		}
		if channelID != scope.Channel.ID || channelVersion != scope.Channel.Version || templateID != scope.Template.ID ||
			templateVersion != scope.Template.Version || contentHash != scope.Template.ContentHash {
			scope.exclude("attempt_configuration_changed")
		}
		if destination != scope.Phone || destinationVersion != scope.DestinationVersion {
			scope.exclude("destination_changed")
		}
	}
	if scope.Campaign != nil {
		var status string
		var intentID *string
		err := tx.QueryRow(ctx, "SELECT status,intent_id::text FROM campaign_recipients WHERE business_id=$1 AND campaign_id=$2 AND client_id=$3",
			claim.BusinessID, scope.Intent.CampaignID, scope.Intent.ClientID).Scan(&status, &intentID)
		if errors.Is(err, pgx.ErrNoRows) {
			scope.exclude("audience_changed")
		} else if err != nil {
			return scope, err
		} else if status != "pending" || intentID == nil || *intentID != scope.Intent.ID {
			scope.exclude("audience_changed")
		}
		if err := refreshDispatchAudience(ctx, tx, &scope, now); err != nil {
			return scope, err
		}
	}
	if scope.Reactivation != nil {
		var lastCycle *string
		if err := tx.QueryRow(ctx, "SELECT last_appointment_id,last_visit FROM ("+crm.SegmentSelectionSQL+") latest WHERE latest.id::uuid=$6",
			claim.BusinessID, "all", "", nil, now, scope.Intent.ClientID).Scan(&lastCycle, &scope.LastVisit); err != nil {
			return scope, err
		}
		if lastCycle != nil {
			scope.LatestCycle = *lastCycle
		}
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM message_attempts WHERE business_id=$1 AND client_id=$2
			AND cycle_appointment_id=$3 AND accepted_at IS NOT NULL)`, claim.BusinessID, scope.Intent.ClientID, scope.Intent.CycleAppointmentID).Scan(&scope.Consumed); err != nil {
			return scope, err
		}
	}
	return scope, nil
}

func refreshDispatchAudience(ctx context.Context, tx pgx.Tx, scope *dispatchScope, now time.Time) error {
	if scope.Campaign == nil {
		return nil
	}
	args := append(audienceArguments(scope.Intent.BusinessID, scope.Campaign.Audience, now), scope.Intent.ClientID)
	return tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM ("+campaignAudienceSQL+") selected WHERE selected.id::uuid=$7)", args...).Scan(&scope.Audience)
}

func evaluateDispatch(scope dispatchScope, now time.Time) dispatchEligibility {
	if scope.Reason != "" {
		return dispatchEligibility{Reason: scope.Reason}
	}
	expectedPurpose, category := Campaign, "MARKETING"
	if appointmentMessage(scope.Intent.Kind) {
		expectedPurpose, category = Reminder, "UTILITY"
	}
	if !scope.Channel.Active {
		return dispatchEligibility{Reason: scope.Channel.BlockedReason}
	}
	if !scope.Template.Enabled || scope.Template.Purpose != expectedPurpose || scope.Template.Category != category ||
		scope.Template.Approval != "APPROVED" || scope.Template.BlockedReason != "" {
		return dispatchEligibility{Reason: "template_unavailable"}
	}
	if scope.Campaign != nil {
		if scope.Campaign.Status != "scheduled" && scope.Campaign.Status != "running" {
			return dispatchEligibility{Reason: "campaign_canceled"}
		}
		if now.Before(scope.Campaign.SendAt) {
			return dispatchEligibility{Reason: "not_due", RetryAt: &scope.Campaign.SendAt}
		}
		if !scope.Audience {
			return dispatchEligibility{Reason: "audience_changed"}
		}
	}
	if scope.Reactivation != nil {
		if scope.LastVisit == nil || scope.LatestCycle == "" {
			return dispatchEligibility{Reason: "no_completed_attendance"}
		}
		if scope.LatestCycle != scope.Intent.CycleAppointmentID {
			return dispatchEligibility{Reason: "reactivation_cycle_changed"}
		}
		if scope.Consumed {
			return dispatchEligibility{Reason: "reactivation_cycle_consumed"}
		}
		if now.Before(*scope.LastVisit) || elapsedDaysBefore(now, *scope.LastVisit, scope.Reactivation.InactiveDays) {
			return dispatchEligibility{Reason: "inactivity_threshold_not_reached"}
		}
	}
	if scope.Appointment != nil {
		if scope.Appointment.Revision != scope.Intent.ScheduleRevision || scope.Appointment.ClientID != scope.Intent.ClientID {
			return dispatchEligibility{Reason: "appointment_changed"}
		}
		if scope.Appointment.Status != "scheduled" && scope.Appointment.Status != "confirmed" {
			return dispatchEligibility{Reason: "appointment_terminal"}
		}
		if !scope.Appointment.Start.After(now) {
			return dispatchEligibility{Reason: "appointment_started"}
		}
		if scope.Reminder != nil && scope.Intent.Kind == AppointmentReminder {
			due := reminderDue(scope.Appointment.Start, scope.Reminder.LeadMinutes)
			if now.Before(due) {
				return dispatchEligibility{Reason: "not_due", RetryAt: &due}
			}
		}
	}
	if scope.Phone == "" {
		return dispatchEligibility{Reason: "missing_destination"}
	}
	if !scope.Consent {
		return dispatchEligibility{Reason: "consent_required"}
	}
	if scope.RetryNotBefore != nil && now.Before(*scope.RetryNotBefore) {
		return dispatchEligibility{Reason: "not_due", RetryAt: scope.RetryNotBefore}
	}
	if expectedPurpose == Campaign {
		if scope.OwnedAttemptID != "" && scope.Reserved != scope.OwnedAttemptID {
			return dispatchEligibility{Reason: "campaign_reservation_lost"}
		}
		if scope.Reserved != "" && scope.Reserved != scope.OwnedAttemptID {
			return dispatchEligibility{Reason: "campaign_pending_reconciliation"}
		}
		if scope.LastAccepted != nil {
			next := scope.LastAccepted.Add(168 * time.Hour)
			if now.Before(next) {
				result := dispatchEligibility{Reason: "campaign_frequency"}
				if scope.Intent.Kind == Reactivation {
					result.RetryAt = &next
				}
				return result
			}
		}
	}
	return dispatchEligibility{}
}

func elapsedDaysBefore(now, visit time.Time, days int32) bool {
	seconds := now.Unix() - visit.Unix()
	threshold := int64(days) * 86400
	return seconds < threshold || (seconds == threshold && now.Nanosecond() < visit.Nanosecond())
}

func (s *Service) currentProviderEligibility(ctx context.Context, scope dispatchScope) (string, error) {
	phone, templates, err := s.Graph.Snapshot(ctx, scope.Channel.WABAID, scope.Channel.PhoneNumberID, scope.Channel.tokenRef)
	if err != nil {
		return "", err
	}
	if phone.Status != "CONNECTED" || phone.VerificationStatus != "VERIFIED" {
		return "channel_not_connected", nil
	}
	for _, template := range templates {
		if template.ID == scope.Template.ProviderID {
			return templateReason(template, TemplateBinding{ProviderID: scope.Template.ProviderID, Purpose: scope.Template.Purpose,
				Variables: scope.Template.Variables, ReviewedContentHash: scope.Template.ContentHash}), nil
		}
	}
	return "template_missing", nil
}

func (s *Service) PrepareDispatch(ctx context.Context, claim jobs.Job) (PreparedDispatch, error) {
	if claim.Kind != "message_dispatch" || !httpapi.ValidID(claim.ID) || !httpapi.ValidID(claim.BusinessID) || !httpapi.ValidID(claim.ClaimToken) {
		return PreparedDispatch{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return PreparedDispatch{}, fmt.Errorf("dispatch clock is not configured")
	}
	var result PreparedDispatch
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		now := s.Clock.Now().UTC().Truncate(time.Microsecond)
		scope, err := s.lockDispatch(ctx, tx, claim, now, "")
		if err != nil {
			return nil, err
		}
		eligibility := evaluateDispatch(scope, now)
		if eligibility.Reason == "" {
			reason, err := s.currentProviderEligibility(ctx, scope)
			if err != nil {
				return nil, err
			}
			now = s.Clock.Now().UTC().Truncate(time.Microsecond)
			if err := refreshDispatchAudience(ctx, tx, &scope, now); err != nil {
				return nil, err
			}
			eligibility = evaluateDispatch(scope, now)
			if eligibility.Reason == "" {
				eligibility.Reason = reason
			}
		}
		result.Intent, result.Reason, result.RetryAt = scope.Intent, eligibility.Reason, eligibility.RetryAt
		if eligibility.Reason != "" {
			if eligibility.RetryAt != nil {
				result.Disposition = "deferred"
				if err := jobs.Retry(ctx, tx, claim, now, *eligibility.RetryAt, eligibility.Reason); err != nil {
					return nil, err
				}
			} else {
				result.Disposition = "excluded"
				if scope.Intent.Status == "pending" && scope.CurrentWork {
					if _, err := tx.Exec(ctx, `UPDATE message_intents SET status='skipped',reason=$2,version=version+1 WHERE id=$1
						AND NOT EXISTS(SELECT 1 FROM message_attempts WHERE intent_id=$1 AND (state<>'rejected' OR NOT safe_to_retry))`, scope.Intent.ID, eligibility.Reason); err != nil {
						return nil, err
					}
					if scope.Intent.Kind == ScheduledCampaign {
						if _, err := tx.Exec(ctx, "UPDATE campaign_recipients SET status='skipped',reason=$4 WHERE business_id=$1 AND campaign_id=$2 AND intent_id=$3",
							scope.Intent.BusinessID, scope.Intent.CampaignID, scope.Intent.ID, eligibility.Reason); err != nil {
							return nil, err
						}
					}
				}
				if err := jobs.Progress(ctx, tx, claim, "excluded", "", now); err != nil {
					return nil, err
				}
				if err := jobs.Complete(ctx, tx, claim, now); err != nil {
					return nil, err
				}
			}
			return []store.AuditEvent{{ActorID: scope.Intent.AuthorizerID, Origin: store.OriginWorker, BusinessID: scope.Intent.BusinessID,
				ResourceType: "job", ResourceID: claim.ID, Action: "message_dispatch." + result.Disposition}}, nil
		}
		result.Attempt, err = prepareMessageAttempt(ctx, tx, scope.Intent, scope.DestinationVersion, now)
		if err != nil {
			return nil, err
		}
		if appointmentMessage(scope.Intent.Kind) {
			result.tokens, err = prepareReplyTokens(ctx, tx, scope.Intent.BusinessID, result.Attempt.ID, now)
			if err != nil {
				return nil, err
			}
		}
		if err := jobs.AttachAttempt(ctx, tx, claim, result.Attempt.ID, s.Clock.Now()); err != nil {
			return nil, err
		}
		result.Disposition = "prepared"
		result.Intent.Status, result.Intent.Version = "prepared", result.Intent.Version+1
		return []store.AuditEvent{{ActorID: scope.Intent.AuthorizerID, Origin: store.OriginWorker, BusinessID: scope.Intent.BusinessID,
			ResourceType: "message_attempt", ResourceID: result.Attempt.ID, Action: "message_attempt.prepared"}}, nil
	})
	if err != nil {
		return PreparedDispatch{}, err
	}
	if result.Disposition == "prepared" {
		result.capability = &submissionCapability{businessID: claim.BusinessID, jobID: claim.ID, token: claim.ClaimToken,
			attemptID: result.Attempt.ID, tokens: result.tokens}
	}
	return result, nil
}

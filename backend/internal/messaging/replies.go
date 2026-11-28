package messaging

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/scheduling"
	"organizagenda/internal/store"
)

type inboxEvent struct {
	ID, BusinessID, ChannelID, PhoneID, Kind, MessageID, ContextID, SenderID string
	TokenHash                                                                []byte
	ReceivedAt                                                               time.Time
	State, Reason                                                            string
}

const replyEventColumns = `id::text,business_id::text,channel_id::text,phone_number_id,kind,provider_message_id,context_message_id,
	sender_id,reply_token_hash,first_received_at,processing_state,reason`

func scanInboxEvent(row pgx.Row) (inboxEvent, error) {
	var event inboxEvent
	err := row.Scan(&event.ID, &event.BusinessID, &event.ChannelID, &event.PhoneID, &event.Kind, &event.MessageID, &event.ContextID,
		&event.SenderID, &event.TokenHash, &event.ReceivedAt, &event.State, &event.Reason)
	event.ReceivedAt = event.ReceivedAt.UTC()
	return event, err
}

type ReplyResult struct {
	Disposition, Reason, AppointmentID string
}

func (s *Service) ProcessReply(ctx context.Context, claim jobs.Job) (ReplyResult, error) {
	if claim.Kind != "webhook_event" || !httpapi.ValidID(claim.ID) || !httpapi.ValidID(claim.BusinessID) || !httpapi.ValidID(claim.ClaimToken) {
		return ReplyResult{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return ReplyResult{}, fmt.Errorf("reply processing clock is not configured")
	}
	var result ReplyResult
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
		if event.Kind == "status" {
			return nil, ErrInvalidInput
		}
		result.Disposition, result.Reason = "ignored", "unsupported_message"
		events := []store.AuditEvent{}
		var appointment scheduling.Appointment
		var binding replyBinding
		valid := false
		if event.Kind == "button" {
			result.Disposition, result.Reason = "unassociated", "reply_binding_invalid"
			binding, err = readHashedReplyBinding(ctx, tx, event.BusinessID, event.TokenHash, event.ReceivedAt)
			if err != nil && !errors.Is(err, ErrReplyBinding) {
				return nil, err
			}
			if err == nil {
				var active bool
				if err := tx.QueryRow(ctx, "SELECT active FROM businesses WHERE id=$1 FOR SHARE", event.BusinessID).Scan(&active); err != nil {
					return nil, err
				}
				channel, err := scanChannel(tx.QueryRow(ctx, "SELECT "+channelColumns+" FROM whatsapp_channels WHERE business_id=$1 AND id=$2 FOR SHARE", event.BusinessID, event.ChannelID))
				if err != nil {
					return nil, err
				}
				appointment, err = scheduling.LockReplyAppointment(ctx, tx, event.BusinessID, binding.AppointmentID, binding.ClientID)
				if err != nil {
					return nil, err
				}
				// Wait for any live submission via the shared gate before checking its
				// final provider identity. A pre-lock snapshot may still be prepared.
				binding, err = readHashedReplyBinding(ctx, tx, event.BusinessID, event.TokenHash, event.ReceivedAt)
				if err != nil {
					return nil, err
				}
				var destination string
				var version int64
				if err := tx.QueryRow(ctx, "SELECT COALESCE(phone,''),destination_version FROM clients WHERE business_id=$1 AND id=$2",
					event.BusinessID, binding.ClientID).Scan(&destination, &version); err != nil {
					return nil, err
				}
				switch {
				case !active:
					result.Reason = "business_inactive"
				case binding.ChannelID != event.ChannelID || binding.PhoneNumberID != event.PhoneID || channel.PhoneNumberID != event.PhoneID:
					result.Reason = "reply_channel_mismatch"
				case binding.ProviderMessageID == "" || binding.ProviderRecipientID == "":
					result.Reason = "recipient_identity_unverified"
				case binding.ProviderMessageID != event.ContextID || binding.ProviderRecipientID != event.SenderID:
					result.Reason = "reply_identity_mismatch"
				case binding.Destination != destination || binding.DestinationVersion != version:
					result.Reason = "destination_changed"
				case appointment.ClientID != binding.ClientID || appointment.ScheduleRevision != binding.ScheduleRevision:
					result.Reason = "appointment_changed"
				case !event.ReceivedAt.Before(appointment.Start):
					result.Reason = "reply_arrived_too_late"
				case appointment.Status != scheduling.Scheduled && appointment.Status != scheduling.Confirmed:
					result.Disposition, result.Reason = "ignored", "appointment_terminal"
				case binding.Action == "confirm" && appointment.Status == scheduling.Confirmed:
					result.Disposition, result.Reason = "ignored", "already_confirmed"
				default:
					valid = true
				}
				result.AppointmentID = appointment.ID
			}
		}
		locked, err := scanInboxEvent(tx.QueryRow(ctx, "SELECT "+replyEventColumns+" FROM webhook_events WHERE business_id=$1 AND id=$2 FOR UPDATE", event.BusinessID, event.ID))
		if err != nil {
			return nil, err
		}
		if locked.State != "pending" {
			valid = false
			result.Disposition, result.Reason = locked.State, locked.Reason
		}
		now = s.Clock.Now().UTC().Truncate(time.Microsecond)
		if err := jobs.Progress(ctx, tx, claim, "reply_processing", "", now); err != nil {
			return nil, err
		}
		if valid {
			status := scheduling.Confirmed
			if binding.Action == "cancel" {
				status = scheduling.Canceled
			} else if binding.Action != "confirm" {
				return nil, ErrReplyBinding
			}
			_, audit, err := scheduling.ApplyReplyOutcome(ctx, tx, appointment, status, now)
			if err != nil {
				return nil, err
			}
			events = append(events, audit)
			result.Disposition, result.Reason = "processed", "appointment_"+string(status)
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
		events = append(events, store.AuditEvent{Origin: store.OriginWebhook, BusinessID: event.BusinessID, ResourceType: "webhook_event",
			ResourceID: event.ID, Action: "webhook_reply." + result.Disposition})
		return events, nil
	})
	if err != nil {
		return ReplyResult{}, err
	}
	return result, nil
}

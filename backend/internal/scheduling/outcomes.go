package scheduling

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

type OutcomeInput struct {
	Status          Status `json:"status"`
	ExpectedVersion int64  `json:"expected_version"`
}

func (s *Service) RecordOutcome(ctx context.Context, accountID, requestID, businessID, appointmentID, key string, input OutcomeInput) (store.CommandResult, error) {
	if !httpapi.ValidID(appointmentID) {
		return store.CommandResult{}, ErrNotFound
	}
	if input.ExpectedVersion <= 0 {
		return store.CommandResult{}, &ValidationError{Fields: map[string]string{"expected_version": "Revise a versao atual do agendamento."}}
	}
	switch input.Status {
	case Confirmed, Canceled, Completed, NoShow:
	default:
		return store.CommandResult{}, &ValidationError{Fields: map[string]string{"status": "Selecione um resultado valido."}}
	}
	if s.Clock == nil {
		return store.CommandResult{}, errors.New("scheduling clock is not configured")
	}
	payload, err := json.Marshal(struct {
		AppointmentID   string `json:"appointment_id"`
		Status          Status `json:"status"`
		ExpectedVersion int64  `json:"expected_version"`
	}{appointmentID, input.Status, input.ExpectedVersion})
	if err != nil {
		return store.CommandResult{}, err
	}
	return s.DB.ExecuteIdempotent(ctx, store.CommandScope{AccountID: accountID, BusinessID: businessID, Operation: "appointment.outcome"}, key, payload,
		func(tx pgx.Tx) error { return business.RequireAccess(ctx, tx, accountID, businessID) },
		func(tx pgx.Tx) (store.CommandResult, []store.AuditEvent, error) {
			current, err := lockReservationTargets(ctx, tx, businessID, appointmentID, nil, nil)
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			if current.Version != input.ExpectedVersion {
				return store.CommandResult{}, nil, ErrVersionConflict
			}
			if (current.Status != Scheduled && current.Status != Confirmed) || current.Status == input.Status {
				return store.CommandResult{}, nil, ErrStateConflict
			}
			now := s.Clock.Now().UTC()
			if (input.Status == Completed || input.Status == NoShow) && !current.Start.Before(now) {
				return store.CommandResult{}, nil, ErrStateConflict
			}
			result, err := writeAppointmentOutcome(ctx, tx, current, input.Status, now)
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			body, err := json.Marshal(result)
			if err != nil {
				return store.CommandResult{}, nil, err
			}

			event := store.AuditEvent{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID,
				ResourceID: result.ID, ResourceType: "appointment", Action: "appointment." + string(input.Status),
				PreviousVersion: &input.ExpectedVersion, Version: &result.Version, RequestID: requestID}
			return store.CommandResult{Status: 200, Body: body}, []store.AuditEvent{event}, nil
		})
}

func writeAppointmentOutcome(ctx context.Context, tx pgx.Tx, current Appointment, status Status, now time.Time) (Appointment, error) {
	result, err := scanAppointment(tx.QueryRow(ctx, `UPDATE appointments SET status=$1,version=version+1
		WHERE business_id=$2 AND id=$3 AND version=$4 RETURNING `+appointmentColumns, status, current.BusinessID, current.ID, current.Version))
	if err != nil {
		return Appointment{}, err
	}
	if status == Completed {
		if _, err := tx.Exec(ctx, `INSERT INTO consumptions
			(id,business_id,appointment_id,client_id,professional_id,service_id,client_name_snapshot,professional_name_snapshot,
			service_name_snapshot,duration_minutes,occurred_at,recorded_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
			httpapi.NewID(), current.BusinessID, result.ID, result.ClientID, result.ProfessionalID, result.ServiceID,
			result.ClientName, result.ProfessionalName, result.ServiceName, result.DurationMinutes, result.Start, now.Truncate(time.Microsecond)); err != nil {
			return Appointment{}, err
		}
	}
	if err := appointmentReminderOutbox(ctx, tx, result, current, now); err != nil {
		return Appointment{}, err
	}
	if status == Canceled && (current.Status == Scheduled || current.Status == Confirmed) {
		if err := openWaitlistSlot(ctx, tx, current, now); err != nil {
			return Appointment{}, err
		}
	}
	return result, nil
}

// The webhook caller holds the channel lock; this reuses the reservation lock order.
func LockReplyAppointment(ctx context.Context, tx pgx.Tx, businessID, appointmentID, originalClientID string) (Appointment, error) {
	return lockReservationTargets(ctx, tx, businessID, appointmentID, nil, []string{originalClientID})
}

// The caller verifies the authenticated binding and holds the appointment lock.
func ApplyReplyOutcome(ctx context.Context, tx pgx.Tx, current Appointment, status Status, now time.Time) (Appointment, store.AuditEvent, error) {
	if (status != Confirmed && status != Canceled) || (current.Status != Scheduled && current.Status != Confirmed) || current.Status == status {
		return Appointment{}, store.AuditEvent{}, ErrStateConflict
	}
	result, err := writeAppointmentOutcome(ctx, tx, current, status, now)
	if err != nil {
		return Appointment{}, store.AuditEvent{}, err
	}
	event := store.AuditEvent{Origin: store.OriginWebhook, BusinessID: current.BusinessID, ResourceType: "appointment", ResourceID: current.ID,
		Action: "appointment." + string(status), PreviousVersion: &current.Version, Version: &result.Version}
	return result, event, nil
}

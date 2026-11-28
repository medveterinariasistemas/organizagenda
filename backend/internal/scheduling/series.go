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

// Agendamentos recorrentes: a mesma cliente, profissional e serviço no mesmo
// horário (relógio do negócio) a cada 1, 2 ou 4 semanas. A primeira ocorrência
// precisa estar livre; as seguintes que esbarrarem em ocupação, folga ou
// fechamento são puladas e informadas.

const MaxSeriesCount = 12

type SeriesInput struct {
	AppointmentInput
	EveryWeeks int `json:"every_weeks"`
	Count      int `json:"count"`
}

type SkippedOccurrence struct {
	Start  time.Time `json:"start"`
	Reason string    `json:"reason"`
}

type SeriesResult struct {
	SeriesID string              `json:"series_id"`
	Created  []Appointment       `json:"created"`
	Skipped  []SkippedOccurrence `json:"skipped"`
}

func skipReason(err error) (string, bool) {
	var conflict *ReservationConflict
	switch {
	case errors.As(err, &conflict), errors.Is(err, ErrAppointmentConflict):
		return "occupied", true
	case errors.Is(err, ErrUnavailableTime):
		return "unavailable", true
	}
	return "", false
}

// occurrence devolve o mesmo horário local, semanas depois (seguro na troca de horário de verão).
func occurrence(first time.Time, zone *time.Location, weeks int) time.Time {
	local := first.In(zone)
	return time.Date(local.Year(), local.Month(), local.Day()+7*weeks, local.Hour(), local.Minute(), 0, 0, zone).UTC()
}

func (s *Service) CreateSeries(ctx context.Context, accountID, requestID, businessID, key string, input SeriesInput) (store.CommandResult, error) {
	if s.Clock == nil {
		return store.CommandResult{}, errors.New("scheduling clock is not configured")
	}
	if (input.EveryWeeks != 1 && input.EveryWeeks != 2 && input.EveryWeeks != 4) || input.Count < 2 || input.Count > MaxSeriesCount {
		return store.CommandResult{}, &ValidationError{Fields: map[string]string{"count": "Escolha repetir a cada 1, 2 ou 4 semanas, de 2 a 12 vezes."}}
	}
	start, err := validateAppointmentInput(input.AppointmentInput)
	if err != nil {
		return store.CommandResult{}, err
	}
	payload, err := json.Marshal(struct {
		ClientID       string    `json:"client_id"`
		ProfessionalID string    `json:"professional_id"`
		ServiceID      string    `json:"service_id"`
		Start          time.Time `json:"start"`
		EveryWeeks     int       `json:"every_weeks"`
		Count          int       `json:"count"`
	}{input.ClientID, input.ProfessionalID, input.ServiceID, start, input.EveryWeeks, input.Count})
	if err != nil {
		return store.CommandResult{}, err
	}
	var zone *time.Location
	return s.DB.ExecuteIdempotent(ctx, store.CommandScope{AccountID: accountID, BusinessID: businessID, Operation: "appointment.series"}, key, payload,
		func(tx pgx.Tx) error {
			if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
				return err
			}
			var timezone string
			if err := tx.QueryRow(ctx, "SELECT timezone FROM businesses WHERE id=$1", businessID).Scan(&timezone); err != nil {
				return err
			}
			var err error
			if zone, err = time.LoadLocation(timezone); err != nil {
				return err
			}
			return validateBusinessOffset(input.Start, start, zone)
		},
		func(tx pgx.Tx) (store.CommandResult, []store.AuditEvent, error) {
			result := SeriesResult{SeriesID: httpapi.NewID(), Created: []Appointment{}, Skipped: []SkippedOccurrence{}}
			events := []store.AuditEvent{}
			for index := range input.Count {
				at := occurrence(start, zone, index*input.EveryWeeks)
				occurrenceInput := input.AppointmentInput
				occurrenceInput.Start = at.In(zone).Format(time.RFC3339)
				// Cada ocorrência num savepoint: uma ocupada não desfaz as outras.
				savepoint, err := tx.Begin(ctx)
				if err != nil {
					return store.CommandResult{}, nil, err
				}
				appointment, err := s.placeReservation(ctx, savepoint, zone, businessID, "", occurrenceInput, at, 0, "staff", accountID)
				if err == nil {
					appointment, err = scanAppointment(savepoint.QueryRow(ctx, "UPDATE appointments SET series_id=$3 WHERE business_id=$1 AND id=$2 RETURNING "+appointmentColumns,
						businessID, appointment.ID, result.SeriesID))
				}
				if err != nil {
					_ = savepoint.Rollback(ctx)
					reason, skippable := skipReason(err)
					if !skippable || index == 0 {
						return store.CommandResult{}, nil, err
					}
					result.Skipped = append(result.Skipped, SkippedOccurrence{Start: at, Reason: reason})
					continue
				}
				if err := savepoint.Commit(ctx); err != nil {
					return store.CommandResult{}, nil, err
				}
				result.Created = append(result.Created, appointment)
				events = append(events, store.AuditEvent{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID,
					ResourceID: appointment.ID, ResourceType: "appointment", Action: "appointment.created", Version: &appointment.Version, RequestID: requestID})
			}
			body, err := json.Marshal(result)
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			return store.CommandResult{Status: 201, Body: body}, events, nil
		})
}

type SeriesCancellation struct {
	Canceled []Appointment `json:"canceled"`
}

// CancelFollowing cancela este agendamento e os seguintes ainda ativos da mesma série.
func (s *Service) CancelFollowing(ctx context.Context, accountID, requestID, businessID, appointmentID string, expectedVersion int64) (SeriesCancellation, error) {
	if !httpapi.ValidID(appointmentID) || expectedVersion <= 0 {
		return SeriesCancellation{}, ErrInvalidInput
	}
	result := SeriesCancellation{Canceled: []Appointment{}}
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		var seriesID *string
		var start time.Time
		err := tx.QueryRow(ctx, "SELECT series_id::text,start_at FROM appointments WHERE business_id=$1 AND id=$2", businessID, appointmentID).Scan(&seriesID, &start)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if seriesID == nil {
			return nil, ErrStateConflict
		}
		rows, err := tx.Query(ctx, `SELECT id::text FROM appointments WHERE business_id=$1 AND series_id=$2 AND start_at>=$3
			AND status IN ('scheduled','confirmed') ORDER BY start_at,id`, businessID, *seriesID, start)
		if err != nil {
			return nil, err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		now := s.Clock.Now().UTC()
		events := []store.AuditEvent{}
		for _, id := range ids {
			current, err := lockReservationTargets(ctx, tx, businessID, id, nil, nil)
			if err != nil {
				return nil, err
			}
			if id == appointmentID && current.Version != expectedVersion {
				return nil, ErrVersionConflict
			}
			previous := current.Version
			updated, err := writeAppointmentOutcome(ctx, tx, current, Canceled, now)
			if err != nil {
				return nil, err
			}
			result.Canceled = append(result.Canceled, updated)
			events = append(events, store.AuditEvent{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceID: id,
				ResourceType: "appointment", Action: "appointment.canceled", PreviousVersion: &previous, Version: &updated.Version, RequestID: requestID})
		}
		if len(ids) == 0 {
			return nil, ErrStateConflict
		}
		return events, nil
	})
	return result, err
}

package scheduling

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
)

var (
	ErrAppointmentConflict = errors.New("appointment conflicts with an existing reservation")
	ErrUnavailableTime     = errors.New("requested interval is outside availability")
	ErrStateConflict       = errors.New("appointment state does not allow this command")
	// ErrServiceNotOffered: a profissional não faz o serviço escolhido.
	ErrServiceNotOffered = errors.New("professional does not offer this service")
)

type ValidationError struct{ Fields map[string]string }

func (*ValidationError) Error() string { return "invalid scheduling fields" }

type ReservationConflict struct{ Appointments []AppointmentConflict }

func (*ReservationConflict) Error() string { return ErrAppointmentConflict.Error() }
func (*ReservationConflict) Unwrap() error { return ErrAppointmentConflict }

type AppointmentInput struct {
	ClientID       string `json:"client_id"`
	ProfessionalID string `json:"professional_id"`
	ServiceID      string `json:"service_id"`
	Start          string `json:"start"`
}

type AppointmentUpdate struct {
	AppointmentInput
	ExpectedVersion int64 `json:"expected_version"`
}

const appointmentColumns = `id::text,business_id::text,client_id::text,professional_id::text,service_id::text,
	client_name_snapshot,professional_name_snapshot,service_name_snapshot,duration_minutes,start_at,end_at,status,version,schedule_revision,
	price_cents,deposit_cents,deposit_paid_at,source,buffer_minutes,series_id::text,client_action,client_action_at`

func scanAppointment(row pgx.Row) (Appointment, error) {
	var appointment Appointment
	err := row.Scan(&appointment.ID, &appointment.BusinessID, &appointment.ClientID, &appointment.ProfessionalID, &appointment.ServiceID,
		&appointment.ClientName, &appointment.ProfessionalName, &appointment.ServiceName, &appointment.DurationMinutes,
		&appointment.Start, &appointment.End, &appointment.Status, &appointment.Version, &appointment.ScheduleRevision,
		&appointment.PriceCents, &appointment.DepositCents, &appointment.DepositPaidAt, &appointment.Source,
		&appointment.BufferMinutes, &appointment.SeriesID, &appointment.ClientAction, &appointment.ClientActionAt)
	appointment.Start, appointment.End = appointment.Start.UTC(), appointment.End.UTC()
	if appointment.ClientActionAt != nil {
		at := appointment.ClientActionAt.UTC()
		appointment.ClientActionAt = &at
	}
	if appointment.DepositPaidAt != nil {
		paid := appointment.DepositPaidAt.UTC()
		appointment.DepositPaidAt = &paid
	}
	return appointment, err
}

func validateAppointmentInput(input AppointmentInput) (time.Time, error) {
	fields := map[string]string{}
	for name, id := range map[string]string{"client_id": input.ClientID, "professional_id": input.ProfessionalID, "service_id": input.ServiceID} {
		if !httpapi.ValidID(id) {
			fields[name] = "Selecione um registro valido."
		}
	}
	start, err := httpapi.ParseInstant(input.Start)
	if err != nil || start.IsZero() || start.Year() < 1 || start.Year() > 9999 || start.Nanosecond()%1000 != 0 {
		fields["start"] = "Informe um horario valido com offset e precisao de microssegundos."
	}
	if len(fields) > 0 {
		return time.Time{}, &ValidationError{Fields: fields}
	}
	return start, nil
}

func validateBusinessOffset(value string, start time.Time, zone *time.Location) error {
	original, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return &ValidationError{Fields: map[string]string{"start": "Informe o horario com o offset do negocio."}}
	}
	_, given := original.Zone()
	_, expected := start.In(zone).Zone()
	if given != expected {
		return &ValidationError{Fields: map[string]string{"start": "O horario ou offset nao existe no fuso do negocio. Revise a data e o fuso."}}
	}
	return nil
}

func lockReservationTargets(ctx context.Context, tx pgx.Tx, businessID, appointmentID string, professionals, clients []string) (Appointment, error) {
	var prior Appointment
	if appointmentID != "" {
		var err error
		prior, err = scanAppointment(tx.QueryRow(ctx, "SELECT "+appointmentColumns+" FROM appointments WHERE business_id=$1 AND id=$2", businessID, appointmentID))
		if errors.Is(err, pgx.ErrNoRows) {
			return Appointment{}, ErrNotFound
		}
		if err != nil {
			return Appointment{}, err
		}
		professionals = append(professionals, prior.ProfessionalID)
		clients = append(clients, prior.ClientID)
	}
	if err := locking.Professionals(ctx, tx, businessID, professionals...); err != nil {
		if errors.Is(err, locking.ErrNotFound) {
			err = ErrNotFound
		}
		return Appointment{}, err
	}
	if err := locking.Clients(ctx, tx, businessID, clients...); err != nil {
		if errors.Is(err, locking.ErrNotFound) {
			err = ErrNotFound
		}
		return Appointment{}, err
	}
	if appointmentID == "" {
		return Appointment{}, nil
	}
	current, err := scanAppointment(tx.QueryRow(ctx, "SELECT "+appointmentColumns+" FROM appointments WHERE business_id=$1 AND id=$2 FOR UPDATE", businessID, appointmentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Appointment{}, ErrNotFound
	}
	if err != nil {
		return Appointment{}, err
	}
	if current.ProfessionalID != prior.ProfessionalID || current.ClientID != prior.ClientID {
		return Appointment{}, ErrVersionConflict
	}
	return current, nil
}

func (s *Service) CreateAppointment(ctx context.Context, accountID, requestID, businessID, key string, input AppointmentInput) (store.CommandResult, error) {
	return s.reserveAppointment(ctx, accountID, requestID, businessID, "", key, input, 0)
}

func (s *Service) UpdateAppointment(ctx context.Context, accountID, requestID, businessID, appointmentID, key string, input AppointmentUpdate) (store.CommandResult, error) {
	if !httpapi.ValidID(appointmentID) {
		return store.CommandResult{}, ErrNotFound
	}
	if input.ExpectedVersion <= 0 {
		return store.CommandResult{}, &ValidationError{Fields: map[string]string{"expected_version": "Revise a versao atual do agendamento."}}
	}
	return s.reserveAppointment(ctx, accountID, requestID, businessID, appointmentID, key, input.AppointmentInput, input.ExpectedVersion)
}

func (s *Service) reserveAppointment(ctx context.Context, accountID, requestID, businessID, appointmentID, key string, input AppointmentInput, expectedVersion int64) (store.CommandResult, error) {
	if s.Clock == nil {
		return store.CommandResult{}, errors.New("scheduling clock is not configured")
	}
	start, err := validateAppointmentInput(input)
	if err != nil {
		return store.CommandResult{}, err
	}
	payload, err := json.Marshal(struct {
		AppointmentID   string    `json:"appointment_id"`
		ClientID        string    `json:"client_id"`
		ProfessionalID  string    `json:"professional_id"`
		ServiceID       string    `json:"service_id"`
		Start           time.Time `json:"start"`
		ExpectedVersion int64     `json:"expected_version"`
	}{appointmentID, input.ClientID, input.ProfessionalID, input.ServiceID, start, expectedVersion})
	if err != nil {
		return store.CommandResult{}, err
	}
	operation := "appointment.create"
	if appointmentID != "" {
		operation = "appointment.update"
	}
	var zone *time.Location
	return s.DB.ExecuteIdempotent(ctx, store.CommandScope{AccountID: accountID, BusinessID: businessID, Operation: operation}, key, payload,
		func(tx pgx.Tx) error {
			if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
				return err
			}
			var timezone string
			if err := tx.QueryRow(ctx, "SELECT timezone FROM businesses WHERE id=$1", businessID).Scan(&timezone); err != nil {
				return err
			}
			var err error
			zone, err = time.LoadLocation(timezone)
			if err != nil {
				return err
			}
			return validateBusinessOffset(input.Start, start, zone)
		},
		func(tx pgx.Tx) (store.CommandResult, []store.AuditEvent, error) {
			result, err := s.placeReservation(ctx, tx, zone, businessID, appointmentID, input, start, expectedVersion, "staff", accountID)
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			body, err := json.Marshal(result)
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			status, action := 201, "appointment.created"
			if appointmentID != "" {
				status, action = 200, "appointment.updated"
			}
			event := store.AuditEvent{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID,
				ResourceID: result.ID, ResourceType: "appointment", Action: action, Version: &result.Version, RequestID: requestID}
			if expectedVersion > 0 {
				event.PreviousVersion = &expectedVersion
			}
			return store.CommandResult{Status: status, Body: body}, []store.AuditEvent{event}, nil
		})
}

// placeReservation valida e grava a reserva dentro de uma transação já autorizada.
// É compartilhada pela equipe (source=staff) e pelo link público (source=public).
// createdBy registra a conta autora na criação (vazio para pedidos do link).
func (s *Service) placeReservation(ctx context.Context, tx pgx.Tx, zone *time.Location, businessID, appointmentID string,
	input AppointmentInput, start time.Time, expectedVersion int64, source, createdBy string) (Appointment, error) {
	current, err := lockReservationTargets(ctx, tx, businessID, appointmentID, []string{input.ProfessionalID}, []string{input.ClientID})
	if err != nil {
		return Appointment{}, err
	}
	if appointmentID != "" {
		if current.Version != expectedVersion {
			return Appointment{}, ErrVersionConflict
		}
		if current.Status != Scheduled && current.Status != Confirmed {
			return Appointment{}, ErrStateConflict
		}
	}
	result := Appointment{ID: appointmentID, BusinessID: businessID, ClientID: input.ClientID, ProfessionalID: input.ProfessionalID, ServiceID: input.ServiceID, Start: start}
	var professionalActive, serviceActive bool
	if err := tx.QueryRow(ctx, "SELECT name,active FROM professionals WHERE business_id=$1 AND id=$2", businessID, input.ProfessionalID).
		Scan(&result.ProfessionalName, &professionalActive); err != nil {
		return Appointment{}, err
	}
	if err := tx.QueryRow(ctx, "SELECT name FROM clients WHERE business_id=$1 AND id=$2 FOR SHARE", businessID, input.ClientID).
		Scan(&result.ClientName); err != nil {
		return Appointment{}, err
	}
	var depositPercent *int16
	err = tx.QueryRow(ctx, "SELECT name,duration_minutes,active,price_cents,deposit_percent,buffer_minutes FROM services WHERE business_id=$1 AND id=$2 FOR SHARE", businessID, input.ServiceID).
		Scan(&result.ServiceName, &result.DurationMinutes, &serviceActive, &result.PriceCents, &depositPercent, &result.BufferMinutes)
	if errors.Is(err, pgx.ErrNoRows) {
		return Appointment{}, ErrNotFound
	}
	if err != nil {
		return Appointment{}, err
	}
	if !professionalActive || !serviceActive {
		return Appointment{}, ErrInvalidInput
	}
	result.DepositCents = depositFor(result.PriceCents, depositPercent)
	changed := appointmentID == "" || current.ClientID != input.ClientID || current.ProfessionalID != input.ProfessionalID ||
		current.ServiceID != input.ServiceID || !current.Start.Equal(start)
	if appointmentID != "" {
		if current.ClientID == input.ClientID {
			result.ClientName = current.ClientName
		}
		if current.ProfessionalID == input.ProfessionalID {
			result.ProfessionalName = current.ProfessionalName
		}
		if current.ServiceID == input.ServiceID {
			result.ServiceName, result.DurationMinutes = current.ServiceName, current.DurationMinutes
			result.PriceCents, result.DepositCents = current.PriceCents, current.DepositCents
			result.BufferMinutes = current.BufferMinutes
		}
		result.DepositPaidAt = current.DepositPaidAt
		if result.DepositCents == nil {
			result.DepositPaidAt = nil
		}
	}
	// Reserva nova, ou troca de profissional/serviço: a profissional precisa fazer o serviço.
	if appointmentID == "" || current.ProfessionalID != input.ProfessionalID || current.ServiceID != input.ServiceID {
		offered, err := offersService(ctx, tx, businessID, input.ProfessionalID, input.ServiceID)
		if err != nil {
			return Appointment{}, err
		}
		if !offered {
			return Appointment{}, ErrServiceNotOffered
		}
	}
	result.End = addMinutes(start, result.DurationMinutes)
	occupied := addMinutes(result.End, int32(result.BufferMinutes))
	if !validPeriod(start, result.End) {
		return Appointment{}, &ValidationError{Fields: map[string]string{"start": "O fim do agendamento excede os limites de data permitidos."}}
	}
	intervals, err := loadWorkingIntervals(ctx, tx, businessID, input.ProfessionalID)
	if err != nil {
		return Appointment{}, err
	}
	if !coversWeek(intervals, zone, start, result.End) {
		return Appointment{}, ErrUnavailableTime
	}
	var blocked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM unavailability_blocks WHERE business_id=$1 AND professional_id=$2
		AND tstzrange(start_at,end_at,'[)') && tstzrange($3,$4,'[)'))
		OR EXISTS(SELECT 1 FROM business_closures WHERE business_id=$1 AND tstzrange(start_at,end_at,'[)') && tstzrange($3,$4,'[)'))`,
		businessID, input.ProfessionalID, start, result.End).Scan(&blocked); err != nil {
		return Appointment{}, err
	}
	if blocked {
		return Appointment{}, ErrUnavailableTime
	}
	rows, err := tx.Query(ctx, `SELECT id::text,start_at,end_at FROM appointments WHERE business_id=$1 AND professional_id=$2
		AND status IN ('scheduled','confirmed') AND (NULLIF($3,'')::uuid IS NULL OR id<>NULLIF($3,'')::uuid)
		AND tstzrange(start_at,occupied_until,'[)') && tstzrange($4,$5,'[)') ORDER BY start_at,id`,
		businessID, input.ProfessionalID, appointmentID, start, occupied)
	if err != nil {
		return Appointment{}, err
	}
	conflicts, err := pgx.CollectRows(rows, scanAppointmentConflict)
	if err != nil {
		return Appointment{}, err
	}
	if len(conflicts) > 0 {
		return Appointment{}, &ReservationConflict{Appointments: conflicts}
	}
	if appointmentID == "" {
		result, err = scanAppointment(tx.QueryRow(ctx, `INSERT INTO appointments
			(id,business_id,client_id,professional_id,service_id,client_name_snapshot,professional_name_snapshot,service_name_snapshot,duration_minutes,start_at,end_at,
			 price_cents,deposit_cents,source,created_by,buffer_minutes)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,NULLIF($15,'')::uuid,$16) RETURNING `+appointmentColumns,
			httpapi.NewID(), businessID, input.ClientID, input.ProfessionalID, input.ServiceID,
			result.ClientName, result.ProfessionalName, result.ServiceName, result.DurationMinutes, start, result.End,
			result.PriceCents, result.DepositCents, source, createdBy, result.BufferMinutes))
	} else {
		result, err = scanAppointment(tx.QueryRow(ctx, `UPDATE appointments SET client_id=$1,professional_id=$2,service_id=$3,
			client_name_snapshot=$4,professional_name_snapshot=$5,service_name_snapshot=$6,duration_minutes=$7,start_at=$8,end_at=$9,
			price_cents=$13,deposit_cents=$14,deposit_paid_at=$15,buffer_minutes=$16,
			version=version+1,schedule_revision=schedule_revision+CASE WHEN $10 THEN 1 ELSE 0 END,
			status=CASE WHEN $10 THEN 'scheduled' ELSE status END
			WHERE business_id=$11 AND id=$12 RETURNING `+appointmentColumns, input.ClientID, input.ProfessionalID, input.ServiceID,
			result.ClientName, result.ProfessionalName, result.ServiceName, result.DurationMinutes, start, result.End, changed, businessID, appointmentID,
			result.PriceCents, result.DepositCents, result.DepositPaidAt, result.BufferMinutes))
	}
	if err != nil {
		var postgres *pgconn.PgError
		if errors.As(err, &postgres) && postgres.Code == "23P01" && postgres.ConstraintName == "appointment_no_overlap" {
			err = fmt.Errorf("%w: %w", ErrAppointmentConflict, err)
		}
		return Appointment{}, err
	}
	if err := appointmentReminderOutbox(ctx, tx, result, current, s.Clock.Now()); err != nil {
		return Appointment{}, err
	}
	// Remarcou ou trocou de profissional/serviço: o horário antigo pode ir para a lista de espera.
	if appointmentID != "" && (current.Status == Scheduled || current.Status == Confirmed) &&
		(!current.Start.Equal(result.Start) || current.ProfessionalID != result.ProfessionalID || current.ServiceID != result.ServiceID) {
		if err := openWaitlistSlot(ctx, tx, current, s.Clock.Now()); err != nil {
			return Appointment{}, err
		}
	}
	return result, nil
}

// offersService: sem lista cadastrada a profissional faz todos os serviços.
func offersService(ctx context.Context, tx pgx.Tx, businessID, professionalID, serviceID string) (bool, error) {
	var offered bool
	err := tx.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM professional_services WHERE business_id=$1 AND professional_id=$2)
		OR EXISTS(SELECT 1 FROM professional_services WHERE business_id=$1 AND professional_id=$2 AND service_id=$3)`,
		businessID, professionalID, serviceID).Scan(&offered)
	return offered, err
}

// depositFor calcula o sinal em centavos (arredondado) a partir do preço e do percentual.
func depositFor(price *int32, percent *int16) *int32 {
	if price == nil || percent == nil || *price <= 0 {
		return nil
	}
	value := int32((int64(*price)*int64(*percent) + 50) / 100)
	if value <= 0 {
		return nil
	}
	return &value
}

func (s *Service) GetAppointment(ctx context.Context, accountID, businessID, appointmentID string) (Appointment, error) {
	if !httpapi.ValidID(appointmentID) {
		return Appointment{}, ErrNotFound
	}
	var result Appointment
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		var err error
		result, err = scanAppointment(tx.QueryRow(ctx, "SELECT "+appointmentColumns+" FROM appointments WHERE business_id=$1 AND id=$2", businessID, appointmentID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return Appointment{}, err
	}
	return result, nil
}

package scheduling

import (
	"context"
	"crypto/rand"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

// O link pessoal da cliente (/reserva/{token}) permite consultar, remarcar ou
// cancelar o próprio agendamento até o prazo definido pelo negócio.

var (
	// ErrChangeClosed: passou do prazo para a cliente remarcar ou cancelar sozinha.
	ErrChangeClosed = errors.New("client change window closed")
	manageToken     = regexp.MustCompile(`^[a-z0-9]{24}$`)
)

func ValidManageToken(token string) bool { return manageToken.MatchString(token) }

func newManageToken() string { return strings.ToLower(rand.Text())[:24] }

// ensureManageToken devolve o token do agendamento, criando um na primeira vez.
// O mesmo link continua valendo depois de enviado (não é rotacionado).
func ensureManageToken(ctx context.Context, tx pgx.Tx, businessID, appointmentID string) (string, error) {
	var token string
	err := tx.QueryRow(ctx, `UPDATE appointments SET manage_token=COALESCE(manage_token,$3)
		WHERE business_id=$1 AND id=$2 RETURNING manage_token`, businessID, appointmentID, newManageToken()).Scan(&token)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return token, err
}

type ClientLink struct {
	Token       string `json:"token"`
	CutoffHours int    `json:"cutoff_hours"`
}

// ClientLink devolve (criando se preciso) o link pessoal de um agendamento ativo, para a equipe enviar à cliente.
func (s *Service) ClientLink(ctx context.Context, accountID, requestID, businessID, appointmentID string) (ClientLink, error) {
	if !httpapi.ValidID(appointmentID) {
		return ClientLink{}, ErrNotFound
	}
	var result ClientLink
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		var status Status
		err := tx.QueryRow(ctx, `SELECT a.status,b.manage_cutoff_hours FROM appointments a JOIN businesses b ON b.id=a.business_id
			WHERE a.business_id=$1 AND a.id=$2 FOR UPDATE OF a`, businessID, appointmentID).Scan(&status, &result.CutoffHours)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if status != Scheduled && status != Confirmed {
			return nil, ErrStateConflict
		}
		result.Token, err = ensureManageToken(ctx, tx, businessID, appointmentID)
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceID: appointmentID,
			ResourceType: "appointment", Action: "appointment.client_link_shared", RequestID: requestID}}, nil
	})
	return result, err
}

type ClientAppointment struct {
	BusinessName     string    `json:"business_name"`
	Timezone         string    `json:"timezone"`
	ServiceName      string    `json:"service_name"`
	ProfessionalName string    `json:"professional_name"`
	ClientName       string    `json:"client_name"`
	Start            time.Time `json:"start"`
	End              time.Time `json:"end"`
	Status           Status    `json:"status"`
	PriceCents       *int32    `json:"price_cents"`
	DepositCents     *int32    `json:"deposit_cents"`
	CutoffHours      int       `json:"cutoff_hours"`
	// ContactPhone: WhatsApp do negócio (E.164), se cadastrado.
	ContactPhone string `json:"contact_phone,omitempty"`
	// Deadline: até quando a cliente pode remarcar ou cancelar; CanChange já considera status e prazo.
	Deadline  time.Time `json:"deadline"`
	CanChange bool      `json:"can_change"`
	// ClientAction: o que ela já fez por este link (rescheduled|canceled), se fez.
	ClientAction *string `json:"client_action"`
}

type clientTarget struct {
	Appointment
	Timezone, BusinessName, ContactPhone string
	Zone                                 *time.Location
	Cutoff                               int
}

func resolveClient(ctx context.Context, tx pgx.Tx, token string, lock bool) (clientTarget, error) {
	if !ValidManageToken(token) {
		return clientTarget{}, ErrNotFound
	}
	query := `SELECT a.id::text,a.business_id::text,b.name,b.timezone,b.manage_cutoff_hours,COALESCE(b.contact_phone,'') FROM appointments a
		JOIN businesses b ON b.id=a.business_id WHERE a.manage_token=$1 AND b.active`
	var target clientTarget
	err := tx.QueryRow(ctx, query, token).Scan(&target.ID, &target.BusinessID, &target.BusinessName, &target.Timezone, &target.Cutoff, &target.ContactPhone)
	if errors.Is(err, pgx.ErrNoRows) {
		return clientTarget{}, ErrNotFound
	}
	if err != nil {
		return clientTarget{}, err
	}
	if lock {
		target.Appointment, err = lockReservationTargets(ctx, tx, target.BusinessID, target.ID, nil, nil)
	} else {
		target.Appointment, err = scanAppointment(tx.QueryRow(ctx, "SELECT "+appointmentColumns+" FROM appointments WHERE business_id=$1 AND id=$2", target.BusinessID, target.ID))
	}
	if err != nil {
		return clientTarget{}, err
	}
	target.Zone, err = time.LoadLocation(target.Timezone)
	return target, err
}

func (target clientTarget) view(now time.Time) ClientAppointment {
	deadline := target.Start.Add(-time.Duration(target.Cutoff) * time.Hour)
	return ClientAppointment{BusinessName: target.BusinessName, Timezone: target.Timezone, ServiceName: target.ServiceName,
		ProfessionalName: target.ProfessionalName, ClientName: target.ClientName, Start: target.Start, End: target.End, Status: target.Status,
		PriceCents: target.PriceCents, DepositCents: target.DepositCents, CutoffHours: target.Cutoff, ContactPhone: target.ContactPhone, Deadline: deadline,
		CanChange: (target.Status == Scheduled || target.Status == Confirmed) && !now.After(deadline), ClientAction: target.ClientAction}
}

func (s *Service) GetClientAppointment(ctx context.Context, token string) (ClientAppointment, error) {
	var result ClientAppointment
	err := s.readPublic(ctx, func(tx pgx.Tx) error {
		target, err := resolveClient(ctx, tx, token, false)
		if err != nil {
			return err
		}
		result = target.view(s.Clock.Now().UTC())
		return nil
	})
	return result, err
}

// ClientAvailability lista horários para remarcar (mesma profissional e serviço; o próprio horário fica de fora).
func (s *Service) ClientAvailability(ctx context.Context, token, date string) (Availability, error) {
	day, err := time.Parse(time.DateOnly, date)
	if err != nil || day.Format(time.DateOnly) != date {
		return Availability{}, ErrInvalidInput
	}
	var result Availability
	err = s.readPublic(ctx, func(tx pgx.Tx) error {
		target, err := resolveClient(ctx, tx, token, false)
		if err != nil {
			return err
		}
		result = Availability{Date: date, ProfessionalID: target.ProfessionalID, ServiceID: target.ServiceID, Intervals: []AvailableInterval{}}
		if err := availabilityIn(ctx, tx, target.BusinessID, day, AvailabilityQuery{Date: date, ProfessionalID: target.ProfessionalID,
			ServiceID: target.ServiceID, ExcludeAppointmentID: target.ID}, &result); err != nil {
			return err
		}
		result.Intervals = trimPublic(result.Intervals, s.Clock.Now().UTC())
		return nil
	})
	return result, err
}

func (s *Service) changeByClient(ctx context.Context, token, ip, requestID string, change func(pgx.Tx, clientTarget, time.Time) (Appointment, string, error)) (ClientAppointment, error) {
	if !ValidManageToken(token) {
		return ClientAppointment{}, ErrNotFound
	}
	if err := s.limitByIP(ctx, "client_change", ip, ClientChangesPerIP); err != nil {
		return ClientAppointment{}, err
	}
	now := s.Clock.Now().UTC()
	var result ClientAppointment
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		target, err := resolveClient(ctx, tx, token, true)
		if err != nil {
			return nil, err
		}
		if !target.view(now).CanChange {
			if target.Status != Scheduled && target.Status != Confirmed {
				return nil, ErrStateConflict
			}
			return nil, ErrChangeClosed
		}
		previous := target.Version
		updated, action, err := change(tx, target, now)
		if err != nil {
			return nil, err
		}
		updated, err = scanAppointment(tx.QueryRow(ctx, `UPDATE appointments SET client_action=$3,client_action_at=$4
			WHERE business_id=$1 AND id=$2 RETURNING `+appointmentColumns, target.BusinessID, target.ID, strings.TrimPrefix(action, "appointment.client_"), now))
		if err != nil {
			return nil, err
		}
		target.Appointment = updated
		result = target.view(now)
		return []store.AuditEvent{{Origin: store.OriginPublic, BusinessID: target.BusinessID, ResourceID: target.ID, ResourceType: "appointment",
			Action: action, PreviousVersion: &previous, Version: &updated.Version, RequestID: requestID}}, nil
	})
	return result, err
}

// CancelByClient cancela pelo link pessoal, dentro do prazo.
func (s *Service) CancelByClient(ctx context.Context, token, ip, requestID string) (ClientAppointment, error) {
	return s.changeByClient(ctx, token, ip, requestID, func(tx pgx.Tx, target clientTarget, now time.Time) (Appointment, string, error) {
		updated, err := writeAppointmentOutcome(ctx, tx, target.Appointment, Canceled, now)
		return updated, "appointment.client_canceled", err
	})
}

// RescheduleByClient move para outro horário livre da mesma profissional e serviço.
// O agendamento volta a "Agendado" para a equipe confirmar de novo.
func (s *Service) RescheduleByClient(ctx context.Context, token, ip, requestID, start string) (ClientAppointment, error) {
	return s.changeByClient(ctx, token, ip, requestID, func(tx pgx.Tx, target clientTarget, now time.Time) (Appointment, string, error) {
		input := AppointmentInput{ClientID: target.ClientID, ProfessionalID: target.ProfessionalID, ServiceID: target.ServiceID, Start: start}
		instant, err := validateAppointmentInput(input)
		if err != nil {
			return Appointment{}, "", err
		}
		if err := validateBusinessOffset(start, instant, target.Zone); err != nil {
			return Appointment{}, "", err
		}
		if instant.Before(now.Add(PublicLeadTime)) || instant.After(now.Add(PublicHorizon)) {
			return Appointment{}, "", ErrUnavailableTime
		}
		if instant.Equal(target.Start) {
			return Appointment{}, "", ErrInvalidInput
		}
		updated, err := s.placeReservation(ctx, tx, target.Zone, target.BusinessID, target.ID, input, instant, target.Version, target.Source, "")
		return updated, "appointment.client_rescheduled", err
	})
}

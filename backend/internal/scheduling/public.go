package scheduling

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

// Link público de agendamento: a cliente final escolhe serviço, profissional e
// horário sem login. O pedido entra na agenda como "Agendado" (status scheduled,
// source public) e ocupa o horário até a equipe confirmar ou cancelar.

var (
	ErrPublicRateLimited  = errors.New("too many public booking requests")
	ErrPublicPendingLimit = errors.New("too many pending public bookings for this phone")
)

const (
	// PublicLeadTime é a antecedência mínima de um pedido pelo link.
	PublicLeadTime = 2 * time.Hour
	// PublicHorizon limita até quando o link oferece horários.
	PublicHorizon = 90 * 24 * time.Hour
	// Limites contra abuso: pedidos por IP numa janela e pedidos pendentes por telefone.
	PublicRequestWindow   = time.Hour
	PublicRequestsPerIP   = 6
	PublicPendingPerPhone = 2
	// Remarcações e cancelamentos pelo link pessoal, por IP e janela.
	ClientChangesPerIP = 20
)

var slugPattern = regexp.MustCompile(`^[a-z0-9]{10,32}$`)

func ValidSlug(slug string) bool { return slugPattern.MatchString(slug) }

// NewSlug gera um identificador aleatório e não adivinhável para o link.
func NewSlug() string {
	return strings.ToLower(rand.Text())[:16]
}

type PublicService struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	DurationMinutes int32  `json:"duration_minutes"`
	PriceCents      *int32 `json:"price_cents"`
	DepositCents    *int32 `json:"deposit_cents"`
}

type PublicProfessional struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Weekdays são os dias da semana padrão com expediente (0 = domingo, relógio do negócio).
	Weekdays []int16 `json:"weekdays"`
	// ServiceIDs são os serviços que ela faz; vazio = todos.
	ServiceIDs []string `json:"service_ids"`
}

type PublicBusiness struct {
	Name          string               `json:"name"`
	Timezone      string               `json:"timezone"`
	LeadMinutes   int                  `json:"lead_minutes"`
	HorizonDays   int                  `json:"horizon_days"`
	Services      []PublicService      `json:"services"`
	Professionals []PublicProfessional `json:"professionals"`
	// ContactPhone: WhatsApp do negócio (E.164) para a cliente falar com o estabelecimento.
	ContactPhone string `json:"contact_phone,omitempty"`
}

type PublicBookingInput struct {
	ServiceID      string `json:"service_id"`
	ProfessionalID string `json:"professional_id"`
	Start          string `json:"start"`
	Name           string `json:"name"`
	Phone          string `json:"phone"`
}

type PublicBooking struct {
	ID               string    `json:"id"`
	BusinessName     string    `json:"business_name"`
	Timezone         string    `json:"timezone"`
	ServiceName      string    `json:"service_name"`
	ProfessionalName string    `json:"professional_name"`
	Start            time.Time `json:"start"`
	End              time.Time `json:"end"`
	Status           Status    `json:"status"`
	PriceCents       *int32    `json:"price_cents"`
	DepositCents     *int32    `json:"deposit_cents"`
	// ManageToken abre o link pessoal da cliente (/reserva/{token}) para remarcar ou cancelar.
	ManageToken  string `json:"manage_token"`
	CutoffHours  int    `json:"cutoff_hours"`
	ContactPhone string `json:"contact_phone,omitempty"`
}

type publicTarget struct {
	ID, Name, Timezone, ContactPhone string
	Zone                             *time.Location
}

// resolvePublic encontra o negócio ativo com link habilitado. Links desligados,
// inexistentes ou de negócios inativos são indistinguíveis (ErrNotFound).
func resolvePublic(ctx context.Context, tx pgx.Tx, slug string, lock bool) (publicTarget, error) {
	if !ValidSlug(slug) {
		return publicTarget{}, ErrNotFound
	}
	query := `SELECT id::text,name,timezone,COALESCE(contact_phone,'') FROM businesses WHERE booking_slug=$1 AND booking_enabled AND active`
	if lock {
		query += " FOR SHARE"
	}
	var target publicTarget
	err := tx.QueryRow(ctx, query, slug).Scan(&target.ID, &target.Name, &target.Timezone, &target.ContactPhone)
	if errors.Is(err, pgx.ErrNoRows) {
		return publicTarget{}, ErrNotFound
	}
	if err != nil {
		return publicTarget{}, err
	}
	target.Zone, err = time.LoadLocation(target.Timezone)
	return target, err
}

func (s *Service) readPublic(ctx context.Context, query func(pgx.Tx) error) error {
	tx, err := s.DB.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	return query(tx)
}

func (s *Service) GetPublicBusiness(ctx context.Context, slug string) (PublicBusiness, error) {
	result := PublicBusiness{LeadMinutes: int(PublicLeadTime / time.Minute), HorizonDays: int(PublicHorizon / (24 * time.Hour)),
		Services: []PublicService{}, Professionals: []PublicProfessional{}}
	err := s.readPublic(ctx, func(tx pgx.Tx) error {
		target, err := resolvePublic(ctx, tx, slug, false)
		if err != nil {
			return err
		}
		result.Name, result.Timezone, result.ContactPhone = target.Name, target.Timezone, target.ContactPhone
		rows, err := tx.Query(ctx, `SELECT id::text,name,duration_minutes,price_cents,deposit_percent FROM services
			WHERE business_id=$1 AND active ORDER BY name,id LIMIT 100`, target.ID)
		if err != nil {
			return err
		}
		services, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (PublicService, error) {
			var item PublicService
			var percent *int16
			err := row.Scan(&item.ID, &item.Name, &item.DurationMinutes, &item.PriceCents, &percent)
			item.DepositCents = depositFor(item.PriceCents, percent)
			return item, err
		})
		if err != nil {
			return err
		}
		// Só profissionais ativas com expediente definido aparecem no link.
		rows, err = tx.Query(ctx, `SELECT p.id::text,p.name,
			(SELECT array_agg(DISTINCT w.weekday ORDER BY w.weekday) FROM working_intervals w
				WHERE w.business_id=p.business_id AND w.professional_id=p.id),
			COALESCE((SELECT array_agg(ps.service_id::text ORDER BY ps.service_id) FROM professional_services ps
				WHERE ps.business_id=p.business_id AND ps.professional_id=p.id),'{}')
			FROM professionals p WHERE p.business_id=$1 AND p.active
			AND EXISTS(SELECT 1 FROM working_intervals w WHERE w.business_id=p.business_id AND w.professional_id=p.id)
			ORDER BY p.name,p.id LIMIT 100`, target.ID)
		if err != nil {
			return err
		}
		professionals, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (PublicProfessional, error) {
			var item PublicProfessional
			return item, row.Scan(&item.ID, &item.Name, &item.Weekdays, &item.ServiceIDs)
		})
		if err != nil {
			return err
		}
		if services != nil {
			result.Services = services
		}
		if professionals != nil {
			result.Professionals = professionals
		}
		return nil
	})
	if err != nil {
		return PublicBusiness{}, err
	}
	return result, nil
}

// GetPublicAvailability devolve os horários livres respeitando a antecedência
// mínima e o horizonte do link.
func (s *Service) GetPublicAvailability(ctx context.Context, slug string, input AvailabilityQuery) (Availability, error) {
	date, err := time.Parse("2006-01-02", input.Date)
	if err != nil || date.Year() < 1 || !httpapi.ValidID(input.ProfessionalID) || !httpapi.ValidID(input.ServiceID) || input.ExcludeAppointmentID != "" {
		return Availability{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return Availability{}, errors.New("scheduling clock is not configured")
	}
	result := Availability{Date: input.Date, ProfessionalID: input.ProfessionalID, ServiceID: input.ServiceID, Intervals: []AvailableInterval{}}
	err = s.readPublic(ctx, func(tx pgx.Tx) error {
		target, err := resolvePublic(ctx, tx, slug, false)
		if err != nil {
			return err
		}
		if err := availabilityIn(ctx, tx, target.ID, date, input, &result); err != nil {
			return err
		}
		result.Intervals = trimPublic(result.Intervals, s.Clock.Now().UTC())
		return nil
	})
	if err != nil {
		return Availability{}, err
	}
	return result, nil
}

// trimPublic aplica a antecedência mínima e o horizonte do link público.
func trimPublic(intervals []AvailableInterval, now time.Time) []AvailableInterval {
	earliest, latest := now.Add(PublicLeadTime), now.Add(PublicHorizon)
	trimmed := []AvailableInterval{}
	for _, interval := range intervals {
		if interval.Start.Before(earliest) {
			// Próximo minuto inteiro após a antecedência mínima.
			interval.Start = earliest.Truncate(time.Minute).Add(time.Minute)
		}
		if interval.LatestStart.After(latest) {
			interval.LatestStart = latest
		}
		if !interval.Start.After(interval.LatestStart) {
			trimmed = append(trimmed, interval)
		}
	}
	return trimmed
}

func (s *Service) limitPublic(ctx context.Context, ip string) error {
	return s.limitByIP(ctx, "public_booking", ip, PublicRequestsPerIP)
}

func (s *Service) limitByIP(ctx context.Context, scope, ip string, limit int) error {
	key := sha256.Sum256([]byte(scope + ":" + ip))
	now := s.Clock.Now().UTC()
	var attempts int
	err := s.DB.Pool.QueryRow(ctx, `INSERT INTO login_attempts(scope,key_hash,window_start,attempts) VALUES ($4,$1,$2,1)
		ON CONFLICT (scope,key_hash) DO UPDATE SET
			window_start=CASE WHEN login_attempts.window_start <= $3 THEN $2 ELSE login_attempts.window_start END,
			attempts=CASE WHEN login_attempts.window_start <= $3 THEN 1 ELSE LEAST(login_attempts.attempts+1, 1000000) END
		RETURNING attempts`, key[:], now, now.Add(-PublicRequestWindow), scope).Scan(&attempts)
	if err != nil {
		return err
	}
	if attempts > limit {
		return ErrPublicRateLimited
	}
	return nil
}

// CreatePublicBooking registra o pedido da cliente final como agendamento
// "Agendado" de origem pública. Encontra a cliente pelo telefone ou cria uma
// nova; não registra consentimento de mensagens.
func (s *Service) CreatePublicBooking(ctx context.Context, slug, ip, requestID string, input PublicBookingInput) (PublicBooking, error) {
	if s.Clock == nil {
		return PublicBooking{}, errors.New("scheduling clock is not configured")
	}
	input.Name = strings.TrimSpace(input.Name)
	fields := map[string]string{}
	if !business.ValidName(input.Name) {
		fields["name"] = "Informe seu nome."
	}
	phone, err := crm.NormalizePhone(strings.TrimSpace(input.Phone))
	if err != nil || phone == "" {
		fields["phone"] = "Informe um telefone válido com DDD."
	}
	start, err := validateAppointmentInput(AppointmentInput{ClientID: httpapi.NewID(), ProfessionalID: input.ProfessionalID, ServiceID: input.ServiceID, Start: input.Start})
	if err != nil {
		var validation *ValidationError
		if errors.As(err, &validation) {
			for key, value := range validation.Fields {
				fields[key] = value
			}
		} else {
			return PublicBooking{}, err
		}
	}
	if len(fields) > 0 {
		return PublicBooking{}, &ValidationError{Fields: fields}
	}
	if !ValidSlug(slug) {
		return PublicBooking{}, ErrNotFound
	}
	if err := s.limitPublic(ctx, ip); err != nil {
		return PublicBooking{}, err
	}
	now := s.Clock.Now().UTC()
	if start.Before(now.Add(PublicLeadTime)) || start.After(now.Add(PublicHorizon)) {
		return PublicBooking{}, ErrUnavailableTime
	}
	var result PublicBooking
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		target, err := resolvePublic(ctx, tx, slug, true)
		if err != nil {
			return nil, err
		}
		if err := validateBusinessOffset(input.Start, start, target.Zone); err != nil {
			return nil, err
		}
		var pending int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM appointments a JOIN clients c ON c.business_id=a.business_id AND c.id=a.client_id
			WHERE a.business_id=$1 AND c.phone=$2 AND a.source='public' AND a.status='scheduled' AND a.end_at>$3`,
			target.ID, phone, now).Scan(&pending); err != nil {
			return nil, err
		}
		if pending >= PublicPendingPerPhone {
			return nil, ErrPublicPendingLimit
		}
		events := []store.AuditEvent{}
		var clientID string
		err = tx.QueryRow(ctx, `SELECT id::text FROM clients WHERE business_id=$1 AND phone=$2 ORDER BY version DESC,id LIMIT 1 FOR SHARE`,
			target.ID, phone).Scan(&clientID)
		if errors.Is(err, pgx.ErrNoRows) {
			clientID = httpapi.NewID()
			var version int64
			if err := tx.QueryRow(ctx, `INSERT INTO clients(id,business_id,name,phone) VALUES($1,$2,$3,$4) RETURNING version`,
				clientID, target.ID, input.Name, phone).Scan(&version); err != nil {
				return nil, err
			}
			events = append(events, store.AuditEvent{Origin: store.OriginPublic, BusinessID: target.ID, ResourceID: clientID,
				ResourceType: "client", Action: "client.created", Version: &version, RequestID: requestID})
		} else if err != nil {
			return nil, err
		}
		appointment, err := s.placeReservation(ctx, tx, target.Zone, target.ID, "",
			AppointmentInput{ClientID: clientID, ProfessionalID: input.ProfessionalID, ServiceID: input.ServiceID, Start: input.Start},
			start, 0, "public", "")
		if err != nil {
			return nil, err
		}
		events = append(events, store.AuditEvent{Origin: store.OriginPublic, BusinessID: target.ID, ResourceID: appointment.ID,
			ResourceType: "appointment", Action: "appointment.requested", Version: &appointment.Version, RequestID: requestID})
		token, err := ensureManageToken(ctx, tx, target.ID, appointment.ID)
		if err != nil {
			return nil, err
		}
		var cutoff int
		if err := tx.QueryRow(ctx, "SELECT manage_cutoff_hours FROM businesses WHERE id=$1", target.ID).Scan(&cutoff); err != nil {
			return nil, err
		}
		result = PublicBooking{ManageToken: token, CutoffHours: cutoff, ContactPhone: target.ContactPhone, ID: appointment.ID, BusinessName: target.Name, Timezone: target.Timezone,
			ServiceName: appointment.ServiceName, ProfessionalName: appointment.ProfessionalName, Start: appointment.Start, End: appointment.End,
			Status: appointment.Status, PriceCents: appointment.PriceCents, DepositCents: appointment.DepositCents}
		return events, nil
	})
	if err != nil {
		return PublicBooking{}, err
	}
	return result, nil
}

// BookingSettings é a configuração do link público de um negócio.
type BookingSettings struct {
	Enabled bool   `json:"enabled"`
	Slug    string `json:"slug,omitempty"`
	// CutoffHours: até quantas horas antes a cliente pode remarcar ou cancelar pelo link pessoal.
	CutoffHours int `json:"cutoff_hours"`
	// ContactPhone: WhatsApp do negócio mostrado às clientes (E.164); vazio = não mostrar.
	ContactPhone string `json:"contact_phone"`
}

func (s *Service) GetBookingSettings(ctx context.Context, accountID, businessID string) (BookingSettings, error) {
	var result BookingSettings
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		var slug *string
		if err := tx.QueryRow(ctx, "SELECT booking_enabled,booking_slug,manage_cutoff_hours,COALESCE(contact_phone,'') FROM businesses WHERE id=$1", businessID).Scan(&result.Enabled, &slug, &result.CutoffHours, &result.ContactPhone); err != nil {
			return err
		}
		if slug != nil {
			result.Slug = *slug
		}
		return nil
	})
	return result, err
}

// SetBookingSettings liga/desliga o link (somente a responsável). Gerar um novo
// endereço invalida o anterior imediatamente.
// cutoffHours nil mantém o prazo atual de remarcação/cancelamento pela cliente.
// contactPhone nil mantém o WhatsApp do negócio; "" apaga.
func (s *Service) SetBookingSettings(ctx context.Context, accountID, requestID, businessID string, enabled, regenerate bool, cutoffHours *int, contactPhone *string) (BookingSettings, error) {
	if cutoffHours != nil && (*cutoffHours < 0 || *cutoffHours > 168) {
		return BookingSettings{}, ErrInvalidInput
	}
	var contact *string
	if contactPhone != nil {
		normalized, err := crm.NormalizePhone(*contactPhone)
		if err != nil {
			return BookingSettings{}, crm.ErrInvalidPhone
		}
		contact = &normalized
	}
	var result BookingSettings
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID, business.Owner); err != nil {
			return nil, err
		}
		var slug *string
		if err := tx.QueryRow(ctx, "SELECT booking_slug FROM businesses WHERE id=$1 FOR UPDATE", businessID).Scan(&slug); err != nil {
			return nil, err
		}
		if slug == nil || regenerate {
			fresh := NewSlug()
			slug = &fresh
		}
		var version int64
		var cutoff int
		var phone string
		if err := tx.QueryRow(ctx, `UPDATE businesses SET booking_enabled=$1,booking_slug=$2,manage_cutoff_hours=COALESCE($4,manage_cutoff_hours),
			contact_phone=CASE WHEN $5::text IS NULL THEN contact_phone ELSE NULLIF($5::text,'') END,
			version=version+1 WHERE id=$3 RETURNING version,manage_cutoff_hours,COALESCE(contact_phone,'')`, enabled, *slug, businessID, cutoffHours, contact).Scan(&version, &cutoff, &phone); err != nil {
			return nil, err
		}
		result = BookingSettings{Enabled: enabled, Slug: *slug, CutoffHours: cutoff, ContactPhone: phone}
		return []store.AuditEvent{{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceID: businessID,
			ResourceType: "business", Action: "business.booking_link_updated", Version: &version, RequestID: requestID}}, nil
	})
	return result, err
}

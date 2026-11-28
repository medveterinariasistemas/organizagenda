package scheduling

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

// Lista de espera: a equipe anota quem quer um horário (serviço, profissional
// opcional e um intervalo de datas). Quando um agendamento futuro é cancelado,
// o horário vira uma "vaga" oferecida a quem combina; cada pessoa recebe um
// link e a primeira que confirmar fica com o horário.

var (
	ErrOpeningTaken = errors.New("waitlist opening already taken or expired")
)

const (
	MaxWaitlistOffers   = 10
	WaitlistClaimsPerIP = 20
)

type WaitlistEntry struct {
	ID               string    `json:"id"`
	ClientID         string    `json:"client_id"`
	ClientName       string    `json:"client_name"`
	ClientPhone      string    `json:"client_phone"`
	ServiceID        string    `json:"service_id"`
	ServiceName      string    `json:"service_name"`
	ProfessionalID   *string   `json:"professional_id"`
	ProfessionalName *string   `json:"professional_name"`
	EarliestDate     string    `json:"earliest_date"`
	LatestDate       string    `json:"latest_date"`
	Note             string    `json:"note"`
	Status           string    `json:"status"`
	CreatedAt        time.Time `json:"created_at"`
	Version          int64     `json:"version"`
}

type WaitlistInput struct {
	ClientID       string `json:"client_id"`
	ServiceID      string `json:"service_id"`
	ProfessionalID string `json:"professional_id"`
	EarliestDate   string `json:"earliest_date"`
	LatestDate     string `json:"latest_date"`
	Note           string `json:"note"`
}

type WaitlistOffer struct {
	Token       string `json:"token"`
	EntryID     string `json:"entry_id"`
	ClientName  string `json:"client_name"`
	ClientPhone string `json:"client_phone"`
}

type WaitlistOpening struct {
	ID               string          `json:"id"`
	ProfessionalID   string          `json:"professional_id"`
	ProfessionalName string          `json:"professional_name"`
	ServiceID        string          `json:"service_id"`
	ServiceName      string          `json:"service_name"`
	Start            time.Time       `json:"start"`
	End              time.Time       `json:"end"`
	Status           string          `json:"status"`
	FilledBy         *string         `json:"filled_by"` // nome da cliente que ficou com a vaga
	CreatedAt        time.Time       `json:"created_at"`
	Offers           []WaitlistOffer `json:"offers"`
}

type Waitlist struct {
	Entries  []WaitlistEntry   `json:"entries"`
	Openings []WaitlistOpening `json:"openings"`
}

const waitlistColumns = `w.id::text,w.client_id::text,c.name,COALESCE(c.phone,''),w.service_id::text,s.name,w.professional_id::text,p.name,
	w.earliest_date::text,w.latest_date::text,w.note,w.status,w.created_at,w.version`
const waitlistJoins = ` FROM waitlist_entries w JOIN clients c ON c.business_id=w.business_id AND c.id=w.client_id
	JOIN services s ON s.business_id=w.business_id AND s.id=w.service_id
	LEFT JOIN professionals p ON p.business_id=w.business_id AND p.id=w.professional_id`

func scanWaitlistEntry(row pgx.Row) (WaitlistEntry, error) {
	var item WaitlistEntry
	err := row.Scan(&item.ID, &item.ClientID, &item.ClientName, &item.ClientPhone, &item.ServiceID, &item.ServiceName, &item.ProfessionalID,
		&item.ProfessionalName, &item.EarliestDate, &item.LatestDate, &item.Note, &item.Status, &item.CreatedAt, &item.Version)
	item.CreatedAt = item.CreatedAt.UTC()
	return item, err
}

// GetWaitlist: quem está esperando e as vagas abertas (futuras) com os links de cada pessoa.
func (s *Service) GetWaitlist(ctx context.Context, accountID, businessID string) (Waitlist, error) {
	result := Waitlist{Entries: []WaitlistEntry{}, Openings: []WaitlistOpening{}}
	now := s.Clock.Now().UTC()
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+waitlistColumns+waitlistJoins+` WHERE w.business_id=$1 AND w.status='waiting'
			ORDER BY w.earliest_date, w.created_at LIMIT 200`, businessID)
		if err != nil {
			return err
		}
		for rows.Next() {
			item, err := scanWaitlistEntry(rows)
			if err != nil {
				rows.Close()
				return err
			}
			result.Entries = append(result.Entries, item)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT o.id::text,o.professional_id::text,p.name,o.service_id::text,s.name,o.start_at,o.end_at,o.status,
			fc.name,o.created_at
			FROM waitlist_openings o JOIN professionals p ON p.business_id=o.business_id AND p.id=o.professional_id
			JOIN services s ON s.business_id=o.business_id AND s.id=o.service_id
			LEFT JOIN waitlist_entries fe ON fe.business_id=o.business_id AND fe.id=o.filled_by
			LEFT JOIN clients fc ON fc.business_id=fe.business_id AND fc.id=fe.client_id
			WHERE o.business_id=$1 AND o.start_at>$2 AND (o.status='filled' OR (o.status='open' AND NOT EXISTS(SELECT 1 FROM appointments a
				WHERE a.business_id=o.business_id AND a.professional_id=o.professional_id AND a.status IN ('scheduled','confirmed')
				AND tstzrange(a.start_at,a.occupied_until,'[)') && tstzrange(o.start_at,o.end_at,'[)'))))
			ORDER BY o.start_at LIMIT 50`, businessID, now)
		if err != nil {
			return err
		}
		for rows.Next() {
			var item WaitlistOpening
			if err := rows.Scan(&item.ID, &item.ProfessionalID, &item.ProfessionalName, &item.ServiceID, &item.ServiceName, &item.Start, &item.End,
				&item.Status, &item.FilledBy, &item.CreatedAt); err != nil {
				rows.Close()
				return err
			}
			item.Start, item.End, item.CreatedAt, item.Offers = item.Start.UTC(), item.End.UTC(), item.CreatedAt.UTC(), []WaitlistOffer{}
			result.Openings = append(result.Openings, item)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for index := range result.Openings {
			opening := &result.Openings[index]
			if opening.Status != "open" {
				continue
			}
			rows, err := tx.Query(ctx, `SELECT f.token,f.entry_id::text,c.name,COALESCE(c.phone,'') FROM waitlist_offers f
				JOIN waitlist_entries w ON w.business_id=f.business_id AND w.id=f.entry_id
				JOIN clients c ON c.business_id=w.business_id AND c.id=w.client_id
				WHERE f.business_id=$1 AND f.opening_id=$2 AND w.status='waiting' ORDER BY f.created_at`, businessID, opening.ID)
			if err != nil {
				return err
			}
			for rows.Next() {
				var offer WaitlistOffer
				if err := rows.Scan(&offer.Token, &offer.EntryID, &offer.ClientName, &offer.ClientPhone); err != nil {
					rows.Close()
					return err
				}
				opening.Offers = append(opening.Offers, offer)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}
		return nil
	})
	return result, err
}

func (s *Service) AddToWaitlist(ctx context.Context, accountID, requestID, businessID string, input WaitlistInput) (WaitlistEntry, error) {
	input.Note = strings.TrimSpace(input.Note)
	earliest, err1 := time.Parse(time.DateOnly, input.EarliestDate)
	latest, err2 := time.Parse(time.DateOnly, input.LatestDate)
	if !httpapi.ValidID(input.ClientID) || !httpapi.ValidID(input.ServiceID) || (input.ProfessionalID != "" && !httpapi.ValidID(input.ProfessionalID)) ||
		err1 != nil || err2 != nil || latest.Before(earliest) || latest.Sub(earliest) > 120*24*time.Hour ||
		!utf8.ValidString(input.Note) || utf8.RuneCountInString(input.Note) > 300 {
		return WaitlistEntry{}, ErrInvalidInput
	}
	var result WaitlistEntry
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		var zone string
		if err := tx.QueryRow(ctx, `SELECT timezone FROM businesses WHERE id=$1`, businessID).Scan(&zone); err != nil {
			return nil, err
		}
		location, err := time.LoadLocation(zone)
		if err != nil {
			return nil, err
		}
		if latest.Format(time.DateOnly) < s.Clock.Now().In(location).Format(time.DateOnly) {
			return nil, ErrInvalidInput
		}
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM clients WHERE business_id=$1 AND id=$2)
			AND EXISTS(SELECT 1 FROM services WHERE business_id=$1 AND id=$3 AND active)
			AND (NULLIF($4,'')::uuid IS NULL OR EXISTS(SELECT 1 FROM professionals WHERE business_id=$1 AND id=NULLIF($4,'')::uuid AND active))`,
			businessID, input.ClientID, input.ServiceID, input.ProfessionalID).Scan(&ok); err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrInvalidInput
		}
		if input.ProfessionalID != "" {
			offered, err := offersService(ctx, tx, businessID, input.ProfessionalID, input.ServiceID)
			if err != nil {
				return nil, err
			}
			if !offered {
				return nil, ErrServiceNotOffered
			}
		}
		id := httpapi.NewID()
		if _, err := tx.Exec(ctx, `INSERT INTO waitlist_entries(id,business_id,client_id,service_id,professional_id,earliest_date,latest_date,note,created_by)
			VALUES($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9)`, id, businessID, input.ClientID, input.ServiceID, input.ProfessionalID,
			input.EarliestDate, input.LatestDate, input.Note, accountID); err != nil {
			return nil, err
		}
		result, err = scanWaitlistEntry(tx.QueryRow(ctx, `SELECT `+waitlistColumns+waitlistJoins+` WHERE w.business_id=$1 AND w.id=$2`, businessID, id))
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceType: "waitlist_entry",
			ResourceID: id, Action: "waitlist.added", Version: &result.Version, RequestID: requestID}}, nil
	})
	return result, err
}

func (s *Service) RemoveFromWaitlist(ctx context.Context, accountID, requestID, businessID, entryID string, expectedVersion int64) error {
	if !httpapi.ValidID(entryID) {
		return ErrNotFound
	}
	return s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		var version int64
		err := tx.QueryRow(ctx, `UPDATE waitlist_entries SET status='removed',version=version+1
			WHERE business_id=$1 AND id=$2 AND version=$3 AND status='waiting' RETURNING version`, businessID, entryID, expectedVersion).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM waitlist_entries WHERE business_id=$1 AND id=$2)`, businessID, entryID).Scan(&exists); err != nil {
				return nil, err
			}
			if !exists {
				return nil, ErrNotFound
			}
			return nil, ErrVersionConflict
		}
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceType: "waitlist_entry",
			ResourceID: entryID, Action: "waitlist.removed", Version: &version, RequestID: requestID}}, nil
	})
}

// openWaitlistSlot é chamado quando um horário futuro vaga (cancelamento ou
// remarcação pela cliente). Só cria a vaga se houver alguém esperando que combine.
func openWaitlistSlot(ctx context.Context, tx pgx.Tx, freed Appointment, now time.Time) error {
	if !freed.Start.After(now.Add(PublicLeadTime)) {
		return nil
	}
	var zone string
	if err := tx.QueryRow(ctx, `SELECT timezone FROM businesses WHERE id=$1`, freed.BusinessID).Scan(&zone); err != nil {
		return err
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return err
	}
	day := freed.Start.In(location).Format(time.DateOnly)
	rows, err := tx.Query(ctx, `SELECT id::text FROM waitlist_entries WHERE business_id=$1 AND status='waiting' AND service_id=$2
		AND (professional_id IS NULL OR professional_id=$3) AND earliest_date<=$4::date AND latest_date>=$4::date AND client_id<>$5
		ORDER BY created_at LIMIT $6`, freed.BusinessID, freed.ServiceID, freed.ProfessionalID, day, freed.ClientID, MaxWaitlistOffers)
	if err != nil {
		return err
	}
	entries := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		entries = append(entries, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(entries) == 0 {
		return err
	}
	opening := httpapi.NewID()
	if _, err := tx.Exec(ctx, `INSERT INTO waitlist_openings(id,business_id,professional_id,service_id,start_at,end_at,source_appointment_id)
		VALUES($1,$2,$3,$4,$5,$6,$7)`, opening, freed.BusinessID, freed.ProfessionalID, freed.ServiceID, freed.Start, freed.End, freed.ID); err != nil {
		return err
	}
	for _, entry := range entries {
		if _, err := tx.Exec(ctx, `INSERT INTO waitlist_offers(token,business_id,opening_id,entry_id) VALUES($1,$2,$3,$4)`,
			newManageToken(), freed.BusinessID, opening, entry); err != nil {
			return err
		}
	}
	return nil
}

type WaitlistClaimView struct {
	BusinessName     string    `json:"business_name"`
	Timezone         string    `json:"timezone"`
	ServiceName      string    `json:"service_name"`
	ProfessionalName string    `json:"professional_name"`
	ClientFirstName  string    `json:"client_first_name"`
	Start            time.Time `json:"start"`
	End              time.Time `json:"end"`
	// open: ainda dá para pegar; taken: alguém pegou antes; expired: passou do prazo;
	// booked: esta cliente já ficou com o horário.
	State       string  `json:"state"`
	ManageToken *string `json:"manage_token"`
}

type claimTarget struct {
	BusinessID, OpeningID, EntryID, ClientID, ProfessionalID, ServiceID, OpeningStatus, EntryStatus, Zone string
	FilledBy                                                                                              *string
	Start, End                                                                                            time.Time
	View                                                                                                  WaitlistClaimView
	EntryVersion                                                                                          int64
	AppointmentID                                                                                         *string
	Occupied                                                                                              bool
}

func resolveClaim(ctx context.Context, tx pgx.Tx, token string, lock bool) (claimTarget, error) {
	if !ValidManageToken(token) {
		return claimTarget{}, ErrNotFound
	}
	query := `SELECT f.business_id::text,o.id::text,w.id::text,w.client_id::text,o.professional_id::text,o.service_id::text,o.status,w.status,
		b.timezone,o.filled_by::text,o.start_at,o.end_at,b.name,s.name,p.name,c.name,w.version,w.appointment_id::text,
		EXISTS(SELECT 1 FROM appointments a WHERE a.business_id=o.business_id AND a.professional_id=o.professional_id
			AND a.status IN ('scheduled','confirmed') AND tstzrange(a.start_at,a.occupied_until,'[)') && tstzrange(o.start_at,o.end_at,'[)'))
		FROM waitlist_offers f JOIN waitlist_openings o ON o.business_id=f.business_id AND o.id=f.opening_id
		JOIN waitlist_entries w ON w.business_id=f.business_id AND w.id=f.entry_id
		JOIN businesses b ON b.id=f.business_id AND b.active
		JOIN services s ON s.business_id=o.business_id AND s.id=o.service_id
		JOIN professionals p ON p.business_id=o.business_id AND p.id=o.professional_id
		JOIN clients c ON c.business_id=w.business_id AND c.id=w.client_id
		WHERE f.token=$1`
	if lock {
		query += ` FOR UPDATE OF o, w`
	}
	var target claimTarget
	var clientName string
	err := tx.QueryRow(ctx, query, token).Scan(&target.BusinessID, &target.OpeningID, &target.EntryID, &target.ClientID, &target.ProfessionalID,
		&target.ServiceID, &target.OpeningStatus, &target.EntryStatus, &target.Zone, &target.FilledBy, &target.Start, &target.End,
		&target.View.BusinessName, &target.View.ServiceName, &target.View.ProfessionalName, &clientName, &target.EntryVersion, &target.AppointmentID,
		&target.Occupied)
	if errors.Is(err, pgx.ErrNoRows) {
		return claimTarget{}, ErrNotFound
	}
	if err != nil {
		return claimTarget{}, err
	}
	target.Start, target.End = target.Start.UTC(), target.End.UTC()
	target.View.Timezone, target.View.Start, target.View.End = target.Zone, target.Start, target.End
	target.View.ClientFirstName = strings.Fields(clientName + " ")[0]
	return target, nil
}

func (t claimTarget) state(now time.Time) string {
	switch {
	case t.FilledBy != nil && *t.FilledBy == t.EntryID:
		return "booked"
	case t.OpeningStatus != "open" || t.EntryStatus != "waiting" || t.Occupied:
		return "taken"
	case !t.Start.After(now.Add(PublicLeadTime)):
		return "expired"
	}
	return "open"
}

// GetWaitlistClaim mostra à cliente o horário oferecido (sem login).
func (s *Service) GetWaitlistClaim(ctx context.Context, token string) (WaitlistClaimView, error) {
	var result WaitlistClaimView
	now := s.Clock.Now().UTC()
	err := pgx.BeginFunc(ctx, s.DB.Pool, func(tx pgx.Tx) error {
		target, err := resolveClaim(ctx, tx, token, false)
		if err != nil {
			return err
		}
		result = target.View
		result.State = target.state(now)
		if result.State == "booked" && target.AppointmentID != nil {
			var manage *string
			if err := tx.QueryRow(ctx, `SELECT manage_token FROM appointments WHERE business_id=$1 AND id=$2`, target.BusinessID, *target.AppointmentID).Scan(&manage); err != nil {
				return err
			}
			result.ManageToken = manage
		}
		return nil
	})
	return result, err
}

// ClaimWaitlist: a primeira pessoa que confirmar fica com o horário. O pedido
// entra como "Agendado" de origem pública, para a equipe ver no sininho.
func (s *Service) ClaimWaitlist(ctx context.Context, token, ip, requestID string) (WaitlistClaimView, error) {
	if !ValidManageToken(token) {
		return WaitlistClaimView{}, ErrNotFound
	}
	if err := s.limitByIP(ctx, "waitlist_claim", ip, WaitlistClaimsPerIP); err != nil {
		return WaitlistClaimView{}, err
	}
	now := s.Clock.Now().UTC()
	var result WaitlistClaimView
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		target, err := resolveClaim(ctx, tx, token, true)
		if err != nil {
			return nil, err
		}
		if state := target.state(now); state != "open" {
			if state == "booked" {
				return nil, ErrStateConflict
			}
			return nil, ErrOpeningTaken
		}
		location, err := time.LoadLocation(target.Zone)
		if err != nil {
			return nil, err
		}
		input := AppointmentInput{ClientID: target.ClientID, ProfessionalID: target.ProfessionalID, ServiceID: target.ServiceID,
			Start: target.Start.In(location).Format(time.RFC3339)}
		created, err := s.placeReservation(ctx, tx, location, target.BusinessID, "", input, target.Start, 0, "public", "")
		if err != nil {
			var conflict *ReservationConflict
			if errors.As(err, &conflict) || errors.Is(err, ErrUnavailableTime) {
				return nil, ErrOpeningTaken
			}
			return nil, err
		}
		manage, err := ensureManageToken(ctx, tx, target.BusinessID, created.ID)
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE waitlist_entries SET status='booked',appointment_id=$3,version=version+1 WHERE business_id=$1 AND id=$2`,
			target.BusinessID, target.EntryID, created.ID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE waitlist_openings SET status='filled',filled_by=$2,version=version+1 WHERE id=$1`, target.OpeningID, target.EntryID); err != nil {
			return nil, err
		}
		result = target.View
		result.State, result.ManageToken = "booked", &manage
		return []store.AuditEvent{
			{Origin: store.OriginPublic, BusinessID: target.BusinessID, ResourceType: "appointment", ResourceID: created.ID,
				Action: "appointment.waitlist_claimed", Version: &created.Version, RequestID: requestID},
		}, nil
	})
	return result, err
}

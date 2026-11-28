package onboarding

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
)

const (
	OwnerInvite    = "owner_invite"
	OrganizerOffer = "organizer_offer"
)

type Person struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Login string `json:"login"`
}

type Invitation struct {
	ID              string     `json:"id"`
	Direction       string     `json:"direction"`
	BusinessID      *string    `json:"business_id"`
	BusinessName    *string    `json:"business_name"`
	Owner           Person     `json:"owner"`
	Organizer       Person     `json:"organizer"`
	MonthlyFeeCents int32      `json:"monthly_fee_cents"`
	CommissionBps   int32      `json:"commission_bps"`
	Message         string     `json:"message"`
	Status          string     `json:"status"`
	CreatedAt       time.Time  `json:"created_at"`
	RespondedAt     *time.Time `json:"responded_at"`
	Version         int64      `json:"version"`
	// Incoming: cabe a quem está consultando responder.
	Incoming bool `json:"incoming"`
}

type InvitationInput struct {
	Direction        string `json:"direction"`
	BusinessID       string `json:"business_id"`
	CounterpartLogin string `json:"counterpart_login"`
	MonthlyFeeCents  int32  `json:"monthly_fee_cents"`
	CommissionBps    int32  `json:"commission_bps"`
	Message          string `json:"message"`
}

type Terms struct {
	MonthlyFeeCents int32  `json:"monthly_fee_cents"`
	CommissionBps   int32  `json:"commission_bps"`
	Message         string `json:"message"`
	BusinessID      string `json:"business_id"`
	ExpectedVersion int64  `json:"expected_version"`
}

const invitationColumns = `i.id::text,i.direction,i.business_id::text,b.name,o.id::text,o.name,o.login,g.id::text,g.name,g.login,
	i.monthly_fee_cents,i.commission_bps,i.message,i.status,i.created_at,i.responded_at,i.version`
const invitationJoins = ` FROM organizer_invitations i JOIN accounts o ON o.id=i.owner_account_id JOIN accounts g ON g.id=i.organizer_account_id
	LEFT JOIN businesses b ON b.id=i.business_id`

func scanInvitation(row pgx.Row, viewer string) (Invitation, error) {
	var item Invitation
	err := row.Scan(&item.ID, &item.Direction, &item.BusinessID, &item.BusinessName, &item.Owner.ID, &item.Owner.Name, &item.Owner.Login,
		&item.Organizer.ID, &item.Organizer.Name, &item.Organizer.Login, &item.MonthlyFeeCents, &item.CommissionBps, &item.Message,
		&item.Status, &item.CreatedAt, &item.RespondedAt, &item.Version)
	item.CreatedAt = item.CreatedAt.UTC()
	if item.RespondedAt != nil {
		at := item.RespondedAt.UTC()
		item.RespondedAt = &at
	}
	item.Incoming = item.Status == "pending" && recipient(item) == viewer
	return item, err
}

func recipient(item Invitation) string {
	if item.Direction == OwnerInvite {
		return item.Organizer.ID
	}
	return item.Owner.ID
}

func sender(item Invitation) string {
	if item.Direction == OwnerInvite {
		return item.Owner.ID
	}
	return item.Organizer.ID
}

func validTerms(fee, bps int32, message string) bool {
	return fee >= 0 && fee <= 100_000_000 && bps >= 0 && bps <= 10_000 && utf8.ValidString(message) && utf8.RuneCountInString(message) <= 500
}

// activeAccount confere a conta de quem está agindo (sessão já validada).
func activeAccount(ctx context.Context, tx pgx.Tx, id string) error {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT active AND NOT password_change_required FROM accounts WHERE id=$1 FOR SHARE`, id).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !ok) {
		return ErrNotFound
	}
	return err
}

// ListInvitations devolve os convites e propostas em que a conta é uma das partes.
func (s *Service) ListInvitations(ctx context.Context, accountID string) ([]Invitation, error) {
	if !httpapi.ValidID(accountID) {
		return nil, ErrNotFound
	}
	rows, err := s.DB.Pool.Query(ctx, `SELECT `+invitationColumns+invitationJoins+`
		WHERE i.owner_account_id=$1 OR i.organizer_account_id=$1 ORDER BY (i.status='pending') DESC, i.created_at DESC LIMIT 100`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Invitation{}
	for rows.Next() {
		item, err := scanInvitation(rows, accountID)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Service) loadInvitation(ctx context.Context, tx pgx.Tx, id, viewer string) (Invitation, error) {
	if !httpapi.ValidID(id) {
		return Invitation{}, ErrNotFound
	}
	item, err := scanInvitation(tx.QueryRow(ctx, `SELECT `+invitationColumns+invitationJoins+` WHERE i.id=$1 FOR UPDATE OF i`, id), viewer)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && item.Owner.ID != viewer && item.Organizer.ID != viewer) {
		return Invitation{}, ErrNotFound
	}
	return item, err
}

// CreateInvitation: a dona convida (owner_invite, com o negócio) ou a
// organizadora oferece o serviço a uma dona (organizer_offer, pelo login dela).
func (s *Service) CreateInvitation(ctx context.Context, accountID, requestID string, input InvitationInput) (Invitation, error) {
	input.Message = strings.TrimSpace(input.Message)
	login := identity.NormalizeLogin(input.CounterpartLogin)
	if (input.Direction != OwnerInvite && input.Direction != OrganizerOffer) || login == "" || len(login) > 254 ||
		!validTerms(input.MonthlyFeeCents, input.CommissionBps, input.Message) ||
		(input.Direction == OwnerInvite && !httpapi.ValidID(input.BusinessID)) {
		return Invitation{}, ErrInvalidInput
	}
	var result Invitation
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := activeAccount(ctx, tx, accountID); err != nil {
			return nil, err
		}
		var counterpart string
		err := tx.QueryRow(ctx, `SELECT id::text FROM accounts WHERE login=$1 AND active AND NOT administrator`, login).Scan(&counterpart)
		if errors.Is(err, pgx.ErrNoRows) || counterpart == accountID {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		owner, organizer := accountID, counterpart
		var businessID any
		if input.Direction == OwnerInvite {
			if err := business.RequireAccess(ctx, tx, accountID, input.BusinessID, business.Owner); err != nil {
				return nil, err
			}
			businessID = input.BusinessID
			var member bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_memberships WHERE business_id=$1 AND account_id=$2 AND active)`,
				input.BusinessID, counterpart).Scan(&member); err != nil {
				return nil, err
			}
			if member {
				return nil, ErrAlreadyMember
			}
		} else {
			owner, organizer = counterpart, accountID
			// Só se oferece a quem é responsável por algum negócio ativo.
			var owns bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_memberships m JOIN businesses b ON b.id=m.business_id
				WHERE m.account_id=$1 AND m.role='owner' AND m.active AND b.active)`, counterpart).Scan(&owns); err != nil {
				return nil, err
			}
			if !owns {
				return nil, ErrNotFound
			}
		}
		id := httpapi.NewID()
		_, err = tx.Exec(ctx, `INSERT INTO organizer_invitations(id,direction,business_id,owner_account_id,organizer_account_id,monthly_fee_cents,commission_bps,message)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, input.Direction, businessID, owner, organizer, input.MonthlyFeeCents, input.CommissionBps, input.Message)
		var postgres *pgconn.PgError
		if errors.As(err, &postgres) && postgres.Code == "23505" {
			return nil, ErrStateConflict
		}
		if err != nil {
			return nil, err
		}
		result, err = s.loadInvitation(ctx, tx, id, accountID)
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{invitationEvent(accountID, requestID, result, "invitation.created")}, nil
	})
	return result, err
}

func invitationEvent(actorID, requestID string, item Invitation, action string) store.AuditEvent {
	event := store.AuditEvent{ActorID: actorID, Origin: store.OriginAccount, ResourceType: "organizer_invitation", ResourceID: item.ID,
		Action: action, Version: &item.Version, RequestID: requestID}
	if item.BusinessID != nil {
		event.BusinessID = *item.BusinessID
	}
	return event
}

// Respond aplica a resposta de quem recebeu (accept, decline, counter) ou o
// cancelamento de quem enviou (cancel). Aceitar libera o acesso da organizadora
// ao negócio com as condições combinadas.
func (s *Service) Respond(ctx context.Context, accountID, requestID, invitationID, action string, terms Terms) (Invitation, error) {
	terms.Message = strings.TrimSpace(terms.Message)
	var result Invitation
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := activeAccount(ctx, tx, accountID); err != nil {
			return nil, err
		}
		item, err := s.loadInvitation(ctx, tx, invitationID, accountID)
		if err != nil {
			return nil, err
		}
		if item.Version != terms.ExpectedVersion {
			return nil, ErrVersionConflict
		}
		if item.Status != "pending" {
			return nil, ErrStateConflict
		}
		switch action {
		case "cancel":
			if sender(item) != accountID {
				return nil, ErrNotFound
			}
		case "accept", "decline", "counter":
			if recipient(item) != accountID {
				return nil, ErrNotFound
			}
		default:
			return nil, ErrInvalidInput
		}
		now := s.now()
		events := []store.AuditEvent{}
		status := map[string]string{"cancel": "canceled", "accept": "accepted", "decline": "declined", "counter": "countered"}[action]
		businessID := ""
		if item.BusinessID != nil {
			businessID = *item.BusinessID
		}
		if action == "accept" || action == "counter" {
			if item.Direction == OrganizerOffer {
				// A dona escolhe para qual negócio está contratando.
				if !httpapi.ValidID(terms.BusinessID) {
					return nil, ErrInvalidInput
				}
				businessID = terms.BusinessID
			}
			if err := business.RequireAccess(ctx, tx, item.Owner.ID, businessID, business.Owner); err != nil {
				return nil, err
			}
		}
		if action == "counter" && !validTerms(terms.MonthlyFeeCents, terms.CommissionBps, terms.Message) {
			return nil, ErrInvalidInput
		}
		if _, err := tx.Exec(ctx, `UPDATE organizer_invitations SET status=$2,responded_at=$3,business_id=COALESCE(business_id,NULLIF($4,'')::uuid),version=version+1
			WHERE id=$1`, item.ID, status, now, businessID); err != nil {
			return nil, err
		}
		switch action {
		case "accept":
			var member bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_memberships WHERE business_id=$1 AND account_id=$2 AND role='owner' AND active)`,
				businessID, item.Organizer.ID).Scan(&member); err != nil {
				return nil, err
			}
			if member {
				return nil, ErrAlreadyMember
			}
			var membership string
			var version int64
			if err := tx.QueryRow(ctx, `INSERT INTO business_memberships(id,business_id,account_id,role) VALUES($1,$2,$3,'organizer')
				ON CONFLICT (business_id,account_id,role) DO UPDATE SET active=true, version=business_memberships.version+1
				RETURNING id::text, version`, httpapi.NewID(), businessID, item.Organizer.ID).Scan(&membership, &version); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO organizer_terms(business_id,account_id,monthly_fee_cents,commission_bps,updated_by)
				VALUES($1,$2,$3,$4,$5) ON CONFLICT (business_id,account_id) DO UPDATE SET monthly_fee_cents=EXCLUDED.monthly_fee_cents,
				commission_bps=EXCLUDED.commission_bps, updated_by=EXCLUDED.updated_by, updated_at=clock_timestamp(), version=organizer_terms.version+1`,
				businessID, item.Organizer.ID, item.MonthlyFeeCents, item.CommissionBps, accountID); err != nil {
				return nil, err
			}
			events = append(events, store.AuditEvent{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceType: "membership",
				ResourceID: membership, Action: "membership.assigned", Version: &version, RequestID: requestID})
		case "counter":
			direction := OwnerInvite
			if item.Direction == OwnerInvite {
				direction = OrganizerOffer
			}
			id := httpapi.NewID()
			var target any = businessID
			if _, err := tx.Exec(ctx, `INSERT INTO organizer_invitations(id,direction,business_id,owner_account_id,organizer_account_id,monthly_fee_cents,
				commission_bps,message,replaces_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, direction, target, item.Owner.ID, item.Organizer.ID,
				terms.MonthlyFeeCents, terms.CommissionBps, terms.Message, item.ID); err != nil {
				return nil, err
			}
			counter, err := s.loadInvitation(ctx, tx, id, accountID)
			if err != nil {
				return nil, err
			}
			events = append(events, invitationEvent(accountID, requestID, counter, "invitation.created"))
		}
		result, err = s.loadInvitation(ctx, tx, item.ID, accountID)
		if err != nil {
			return nil, err
		}
		return append(events, invitationEvent(accountID, requestID, result, "invitation."+status)), nil
	})
	return result, err
}

// EndOrganizer encerra o trabalho de uma organizadora no negócio (só a responsável).
func (s *Service) EndOrganizer(ctx context.Context, accountID, requestID, businessID, organizerID string) error {
	if !httpapi.ValidID(organizerID) {
		return ErrNotFound
	}
	return s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID, business.Owner); err != nil {
			return nil, err
		}
		var membership string
		var version int64
		err := tx.QueryRow(ctx, `UPDATE business_memberships SET active=false, version=version+1
			WHERE business_id=$1 AND account_id=$2 AND role='organizer' AND active RETURNING id::text, version`, businessID, organizerID).Scan(&membership, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceType: "membership",
			ResourceID: membership, Action: "membership.removed", Version: &version, RequestID: requestID}}, nil
	})
}

// Organizers lista quem organiza o negócio agora, com as condições (só a responsável).
type ActiveOrganizer struct {
	Person
	MonthlyFeeCents int32 `json:"monthly_fee_cents"`
	CommissionBps   int32 `json:"commission_bps"`
}

func (s *Service) Organizers(ctx context.Context, accountID, businessID string) ([]ActiveOrganizer, error) {
	items := []ActiveOrganizer{}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		if err := business.RequireAccess(ctx, tx, accountID, businessID, business.Owner); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT a.id::text,a.name,a.login,COALESCE(t.monthly_fee_cents,0),COALESCE(t.commission_bps,0)
			FROM business_memberships m JOIN accounts a ON a.id=m.account_id
			LEFT JOIN organizer_terms t ON t.business_id=m.business_id AND t.account_id=m.account_id
			WHERE m.business_id=$1 AND m.role='organizer' AND m.active ORDER BY a.name`, businessID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item ActiveOrganizer
			if err := rows.Scan(&item.ID, &item.Name, &item.Login, &item.MonthlyFeeCents, &item.CommissionBps); err != nil {
				return err
			}
			items = append(items, item)
		}
		return rows.Err()
	})
	return items, err
}

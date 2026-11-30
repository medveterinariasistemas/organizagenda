package business

import (
	"context"
	"errors"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
)

var (
	ErrInvalidInput = errors.New("invalid business input")
	ErrNotFound     = errors.New("business or assignment not found")
	// ErrOrganizerOnly: a conta tem vínculo com o negócio, mas a área é operada só pela organizadora de agendas.
	ErrOrganizerOnly   = errors.New("area operated only by the business organizer")
	ErrVersionConflict = errors.New("record changed")
	ErrAlreadyAssigned = errors.New("account already assigned")
)

type Role string

const (
	Owner     Role = "owner"
	Organizer Role = "organizer"
)

type Business struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Timezone string `json:"timezone"`
	Active   bool   `json:"active"`
	Version  int64  `json:"version"`
}

type Membership struct {
	ID         string `json:"id"`
	BusinessID string `json:"business_id"`
	AccountID  string `json:"account_id"`
	Role       Role   `json:"role"`
	Active     bool   `json:"active"`
	Version    int64  `json:"version"`
}

type Workspace struct {
	Business
	Roles []Role `json:"roles"`
}

type Service struct {
	DB *store.Store
}

func ValidName(name string) bool {
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 160 {
		return false
	}
	for _, character := range name {
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

func ValidTimezone(zone string) bool {
	if zone == "" || zone == "Local" || len(zone) > 255 {
		return false
	}
	_, err := time.LoadLocation(zone)
	return err == nil
}

func (s *Service) Create(ctx context.Context, actorID, requestID, name, timezone string) (Business, error) {
	name = strings.TrimSpace(name)
	if !ValidName(name) || !ValidTimezone(timezone) {
		return Business{}, ErrInvalidInput
	}
	var result Business
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := identity.RequireAdmin(ctx, tx, actorID); err != nil {
			return nil, err
		}
		err := tx.QueryRow(ctx, `INSERT INTO businesses(id,name,timezone) VALUES($1,$2,$3)
			RETURNING id::text,name,timezone,active,version`, httpapi.NewID(), name, timezone).
			Scan(&result.ID, &result.Name, &result.Timezone, &result.Active, &result.Version)
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{event(actorID, requestID, result.ID, result.ID, "business", "business.created", result.Version)}, nil
	})
	return result, err
}

func event(actorID, requestID, businessID, resourceID, resourceType, action string, version int64) store.AuditEvent {
	return store.AuditEvent{
		ActorID: actorID, Origin: store.OriginAccount, BusinessID: businessID, ResourceID: resourceID,
		ResourceType: resourceType, Action: action, Version: &version, RequestID: requestID,
	}
}

// RequireAccess locks current authorization before any operational write.
func RequireAccess(ctx context.Context, tx pgx.Tx, accountID, businessID string, roles ...Role) error {
	if !httpapi.ValidID(accountID) || !httpapi.ValidID(businessID) {
		return ErrNotFound
	}
	allowed := []string{string(Owner), string(Organizer)}
	if len(roles) != 0 {
		allowed = make([]string, len(roles))
		for i, role := range roles {
			if role != Owner && role != Organizer {
				return ErrInvalidInput
			}
			allowed[i] = string(role)
		}
	}
	var id string
	err := tx.QueryRow(ctx, `SELECT m.id::text FROM accounts a
		JOIN business_memberships m ON m.account_id=a.id JOIN businesses b ON b.id=m.business_id
		WHERE a.id=$1 AND b.id=$2 AND a.active AND NOT a.password_change_required AND b.active AND m.active
		AND m.role=ANY($3::text[]) ORDER BY m.id FOR SHARE OF a,m,b`, accountID, businessID, allowed).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Service) ListWorkspaces(ctx context.Context, accountID string, page httpapi.Page) (httpapi.PageResult[Workspace], error) {
	if page.Limit < 1 || page.Limit > 100 || (page.AfterID != "" && !httpapi.ValidID(page.AfterID)) {
		return httpapi.PageResult[Workspace]{}, ErrInvalidInput
	}
	if !httpapi.ValidID(accountID) {
		return httpapi.PageResult[Workspace]{}, ErrNotFound
	}
	rows, err := s.DB.Pool.Query(ctx, `SELECT b.id::text,b.name,b.timezone,b.active,b.version,
		ARRAY(SELECT m.role FROM business_memberships m WHERE m.business_id=b.id AND m.account_id=$1 AND m.active ORDER BY m.role)
		FROM businesses b
		WHERE b.active AND (NULLIF($2,'')::uuid IS NULL OR b.id>NULLIF($2,'')::uuid)
		AND EXISTS(SELECT 1 FROM business_memberships m JOIN accounts a ON a.id=m.account_id
		WHERE m.business_id=b.id AND m.account_id=$1 AND m.active AND a.active AND NOT a.password_change_required)
		ORDER BY b.id LIMIT $3`, accountID, page.AfterID, page.Limit+1)
	if err != nil {
		return httpapi.PageResult[Workspace]{}, err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Workspace, error) {
		var item Workspace
		err := row.Scan(&item.ID, &item.Name, &item.Timezone, &item.Active, &item.Version, &item.Roles)
		return item, err
	})
	if err != nil {
		return httpapi.PageResult[Workspace]{}, err
	}
	result := httpapi.PageResult[Workspace]{Items: items}
	if result.Items == nil {
		result.Items = []Workspace{}
	}
	if len(items) > page.Limit {
		result.Items = items[:page.Limit]
		result.NextCursor = httpapi.Cursor(result.Items[len(result.Items)-1].ID)
	}
	return result, nil
}

func (s *Service) Assign(ctx context.Context, actorID, requestID, businessID, accountID string, role Role) (Membership, error) {
	if !httpapi.ValidID(businessID) || !httpapi.ValidID(accountID) || (role != Owner && role != Organizer) {
		return Membership{}, ErrInvalidInput
	}
	var result Membership
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := identity.LockAccounts(ctx, tx, actorID, accountID); err != nil {
			return nil, err
		}
		if err := identity.RequireAdmin(ctx, tx, actorID); err != nil {
			return nil, err
		}
		var found string
		if err := tx.QueryRow(ctx, `SELECT b.id::text FROM businesses b JOIN accounts a ON a.id=$2
			WHERE b.id=$1 AND b.active AND a.active FOR SHARE OF b`, businessID, accountID).Scan(&found); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrNotFound
			}
			return nil, err
		}
		err := tx.QueryRow(ctx, `INSERT INTO business_memberships(id,business_id,account_id,role) VALUES($1,$2,$3,$4)
			ON CONFLICT (business_id,account_id,role) DO UPDATE SET active=true,version=business_memberships.version+1
			WHERE NOT business_memberships.active
			RETURNING id::text,business_id::text,account_id::text,role,active,version`,
			httpapi.NewID(), businessID, accountID, role).
			Scan(&result.ID, &result.BusinessID, &result.AccountID, &result.Role, &result.Active, &result.Version)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrAlreadyAssigned
		}
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{event(actorID, requestID, businessID, result.ID, "membership", "membership.assigned", result.Version)}, nil
	})
	return result, err
}

func (s *Service) RemoveAssignment(ctx context.Context, actorID, requestID, membershipID string, expectedVersion int64) error {
	if !httpapi.ValidID(membershipID) || expectedVersion <= 0 {
		return ErrInvalidInput
	}

	return s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		var accountID, businessID string
		if err := tx.QueryRow(ctx, "SELECT account_id::text,business_id::text FROM business_memberships WHERE id=$1", membershipID).Scan(&accountID, &businessID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrNotFound
			}
			return nil, err
		}
		if err := identity.LockAccounts(ctx, tx, actorID, accountID); err != nil {
			return nil, err
		}
		if err := identity.RequireAdmin(ctx, tx, actorID); err != nil {
			return nil, err
		}
		var version int64
		err := tx.QueryRow(ctx, `UPDATE business_memberships SET active=false,version=version+1
			WHERE id=$1 AND account_id=$2 AND version=$3 AND active RETURNING version`,
			membershipID, accountID, expectedVersion).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrVersionConflict
		}
		if err != nil {
			return nil, err
		}
		audit := event(actorID, requestID, businessID, membershipID, "membership", "membership.removed", version)
		audit.PreviousVersion = &expectedVersion
		return []store.AuditEvent{audit}, nil
	})
}

func (s *Service) SetActive(ctx context.Context, actorID, requestID, businessID string, active bool, expectedVersion int64) (Business, error) {
	if !httpapi.ValidID(businessID) || expectedVersion <= 0 {
		return Business{}, ErrInvalidInput
	}
	var result Business
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := identity.RequireAdmin(ctx, tx, actorID); err != nil {
			return nil, err
		}
		err := tx.QueryRow(ctx, `UPDATE businesses SET active=$1,version=version+1 WHERE id=$2 AND version=$3
			RETURNING id::text,name,timezone,active,version`, active, businessID, expectedVersion).
			Scan(&result.ID, &result.Name, &result.Timezone, &result.Active, &result.Version)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrVersionConflict
		}
		if err != nil {
			return nil, err
		}
		audit := event(actorID, requestID, businessID, businessID, "business", "business.activation_changed", result.Version)
		audit.PreviousVersion = &expectedVersion
		return []store.AuditEvent{audit}, nil
	})
	return result, err
}

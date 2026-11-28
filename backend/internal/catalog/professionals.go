package catalog

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

type Professional struct {
	ID         string `json:"id"`
	BusinessID string `json:"business_id"`
	Name       string `json:"name"`
	AccountID  string `json:"account_id,omitempty"`
	Active     bool   `json:"active"`
	// ServiceIDs são os serviços que ela faz; lista vazia = faz todos.
	ServiceIDs []string `json:"service_ids"`
	// CommissionBps é a comissão (pontos-base sobre a receita realizada dela).
	CommissionBps int32 `json:"commission_bps"`
	Version       int64 `json:"version"`
}

type ProfessionalInput struct {
	Name      string `json:"name"`
	AccountID string `json:"account_id,omitempty"`
}

type ProfessionalUpdate struct {
	Name   *string `json:"name"`
	Active *bool   `json:"active"`
	// ServiceIDs substitui a lista de serviços que ela faz ([] = todos).
	ServiceIDs      *[]string `json:"service_ids"`
	ExpectedVersion int64     `json:"expected_version"`
}

const professionalColumns = `p.id::text,p.business_id::text,p.name,COALESCE(p.account_id::text,''),p.active,
	COALESCE((SELECT array_agg(ps.service_id::text ORDER BY ps.service_id) FROM professional_services ps
		WHERE ps.business_id=p.business_id AND ps.professional_id=p.id),'{}'),p.commission_bps,p.version`

func scanProfessional(row pgx.Row) (Professional, error) {
	var result Professional
	err := row.Scan(&result.ID, &result.BusinessID, &result.Name, &result.AccountID, &result.Active, &result.ServiceIDs, &result.CommissionBps, &result.Version)
	if result.ServiceIDs == nil {
		result.ServiceIDs = []string{}
	}
	return result, err
}

func readProfessional(ctx context.Context, tx pgx.Tx, businessID, professionalID string) (Professional, error) {
	return scanProfessional(tx.QueryRow(ctx, "SELECT "+professionalColumns+" FROM professionals p WHERE p.business_id=$1 AND p.id=$2", businessID, professionalID))
}

// setProfessionalServices grava a lista de serviços (todos do mesmo negócio).
func setProfessionalServices(ctx context.Context, tx pgx.Tx, businessID, professionalID string, serviceIDs []string) error {
	unique := map[string]bool{}
	for _, id := range serviceIDs {
		if !httpapi.ValidID(id) || unique[id] {
			return ErrInvalidInput
		}
		unique[id] = true
	}
	if len(serviceIDs) > 200 {
		return ErrInvalidInput
	}
	var found int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM services WHERE business_id=$1 AND id=ANY($2::uuid[])", businessID, serviceIDs).Scan(&found); err != nil {
		return err
	}
	if found != len(serviceIDs) {
		return ErrInvalidInput
	}
	if _, err := tx.Exec(ctx, "DELETE FROM professional_services WHERE business_id=$1 AND professional_id=$2", businessID, professionalID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO professional_services(business_id,professional_id,service_id)
		SELECT $1,$2,unnest($3::uuid[])`, businessID, professionalID, serviceIDs)
	return err
}

// SetCommission grava a comissão da profissional. Somente a responsável.
func (s *Service) SetCommission(ctx context.Context, accountID, requestID, businessID, professionalID string, bps int32, expectedVersion int64) (Professional, error) {
	if !httpapi.ValidID(professionalID) || expectedVersion <= 0 || bps < 0 || bps > 10_000 {
		return Professional{}, ErrInvalidInput
	}
	var result Professional
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID, business.Owner); err != nil {
			return nil, err
		}
		tag, err := tx.Exec(ctx, `UPDATE professionals SET commission_bps=$1,version=version+1
			WHERE business_id=$2 AND id=$3 AND version=$4`, bps, businessID, professionalID, expectedVersion)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			return nil, versionError(ctx, tx, "professionals", businessID, professionalID)
		}
		if result, err = readProfessional(ctx, tx, businessID, professionalID); err != nil {
			return nil, err
		}
		event := audit(accountID, requestID, businessID, result.ID, "professional", "professional.commission_updated", result.Version)
		event.PreviousVersion = &expectedVersion
		return []store.AuditEvent{event}, nil
	})
	return result, err
}

func (s *Service) CreateProfessional(ctx context.Context, accountID, requestID, businessID string, input ProfessionalInput) (Professional, error) {
	input.Name = strings.TrimSpace(input.Name)
	if !business.ValidName(input.Name) || (input.AccountID != "" && !httpapi.ValidID(input.AccountID)) {
		return Professional{}, ErrInvalidInput
	}
	var result Professional
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		if input.AccountID != "" {
			var owner bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_memberships m JOIN accounts a ON a.id=m.account_id
				WHERE m.business_id=$1 AND m.account_id=$2 AND m.role='owner' AND m.active AND a.active)`,
				businessID, input.AccountID).Scan(&owner); err != nil {
				return nil, err
			}
			if !owner {
				return nil, ErrInvalidInput
			}
		}
		var err error
		id := httpapi.NewID()
		if _, err = tx.Exec(ctx, `INSERT INTO professionals(id,business_id,name,account_id) VALUES($1,$2,$3,NULLIF($4,'')::uuid)`,
			id, businessID, input.Name, input.AccountID); err != nil {
			return nil, err
		}
		if result, err = readProfessional(ctx, tx, businessID, id); err != nil {
			return nil, err
		}
		return []store.AuditEvent{audit(accountID, requestID, businessID, result.ID, "professional", "professional.created", result.Version)}, nil
	})
	return result, err
}

func (s *Service) UpdateProfessional(ctx context.Context, accountID, requestID, businessID, professionalID string, input ProfessionalUpdate) (Professional, error) {
	if !httpapi.ValidID(professionalID) || input.ExpectedVersion <= 0 || (input.Name == nil && input.Active == nil && input.ServiceIDs == nil) {
		return Professional{}, ErrInvalidInput
	}
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if !business.ValidName(name) {
			return Professional{}, ErrInvalidInput
		}
		input.Name = &name
	}
	var result Professional
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		tag, err := tx.Exec(ctx, `UPDATE professionals SET name=COALESCE($1,name),
			active=COALESCE($2,active),version=version+1 WHERE business_id=$3 AND id=$4 AND version=$5`,
			input.Name, input.Active, businessID, professionalID, input.ExpectedVersion)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 0 {
			return nil, versionError(ctx, tx, "professionals", businessID, professionalID)
		}
		if input.ServiceIDs != nil {
			if err := setProfessionalServices(ctx, tx, businessID, professionalID, *input.ServiceIDs); err != nil {
				return nil, err
			}
		}
		if result, err = readProfessional(ctx, tx, businessID, professionalID); err != nil {
			return nil, err
		}
		event := audit(accountID, requestID, businessID, result.ID, "professional", "professional.updated", result.Version)
		event.PreviousVersion = &input.ExpectedVersion
		return []store.AuditEvent{event}, nil
	})
	return result, err
}

func (s *Service) ListProfessionals(ctx context.Context, accountID, businessID string, page httpapi.Page, includeInactive bool) (httpapi.PageResult[Professional], error) {
	if !validPage(page) {
		return httpapi.PageResult[Professional]{}, ErrInvalidInput
	}
	result := httpapi.PageResult[Professional]{Items: []Professional{}}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+professionalColumns+` FROM professionals p
			WHERE p.business_id=$1 AND (p.active OR $2) AND (NULLIF($3,'')::uuid IS NULL OR p.id>NULLIF($3,'')::uuid)
			ORDER BY p.id LIMIT $4`, businessID, includeInactive, page.AfterID, page.Limit+1)
		if err != nil {
			return err
		}
		result.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Professional, error) { return scanProfessional(row) })
		if err != nil {
			return err
		}
		result = pageResult(result.Items, page.Limit, func(item Professional) string { return item.ID })
		return nil
	})
	if err != nil {
		return httpapi.PageResult[Professional]{}, err
	}
	return result, nil
}

package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

type ServiceRecord struct {
	ID              string `json:"id"`
	BusinessID      string `json:"business_id"`
	Name            string `json:"name"`
	DurationMinutes int32  `json:"duration_minutes"`
	// Preço em centavos e percentual de sinal; null quando não informados.
	PriceCents     *int32 `json:"price_cents"`
	DepositPercent *int16 `json:"deposit_percent"`
	// Intervalo após o atendimento (limpeza/preparo), em minutos.
	BufferMinutes int16 `json:"buffer_minutes"`
	Active        bool  `json:"active"`
	Version       int64 `json:"version"`
}

type ServiceInput struct {
	Name            string `json:"name"`
	DurationMinutes int32  `json:"duration_minutes"`
	PriceCents      *int32 `json:"price_cents"`
	DepositPercent  *int16 `json:"deposit_percent"`
	BufferMinutes   int16  `json:"buffer_minutes,omitempty"`
}

// Nullable distingue campo ausente (não altera) de null (remove) em PATCH.
type Nullable[T any] struct {
	Set   bool
	Value *T
}

// MarshalJSON emite o valor (ou null); use com omitzero para omitir quando ausente.
func (n Nullable[T]) MarshalJSON() ([]byte, error) { return json.Marshal(n.Value) }

// IsZero informa ausência para a opção omitzero do encoding/json.
func (n Nullable[T]) IsZero() bool { return !n.Set }

func (n *Nullable[T]) UnmarshalJSON(data []byte) error {
	n.Set = true
	if string(data) == "null" {
		n.Value = nil
		return nil
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	n.Value = &value
	return nil
}

type ServiceUpdate struct {
	Name            *string         `json:"name"`
	DurationMinutes *int32          `json:"duration_minutes"`
	PriceCents      Nullable[int32] `json:"price_cents,omitzero"`
	DepositPercent  Nullable[int16] `json:"deposit_percent,omitzero"`
	BufferMinutes   *int16          `json:"buffer_minutes"`
	Active          *bool           `json:"active"`
	ExpectedVersion int64           `json:"expected_version"`
}

const serviceColumns = `id::text,business_id::text,name,duration_minutes,price_cents,deposit_percent,buffer_minutes,active,version`

func scanService(row pgx.Row) (ServiceRecord, error) {
	var result ServiceRecord
	err := row.Scan(&result.ID, &result.BusinessID, &result.Name, &result.DurationMinutes, &result.PriceCents, &result.DepositPercent, &result.BufferMinutes, &result.Active, &result.Version)
	return result, err
}

const maxPriceCents = 100_000_000

// MaxBufferMinutes limita o intervalo após o atendimento.
const MaxBufferMinutes = 120

func validBuffer(minutes int16) bool { return minutes >= 0 && minutes <= MaxBufferMinutes }

func validPrice(price *int32, deposit *int16) bool {
	return (price == nil || (*price >= 0 && *price <= maxPriceCents)) &&
		(deposit == nil || (price != nil && *deposit >= 1 && *deposit <= 100))
}

func (s *Service) CreateService(ctx context.Context, accountID, requestID, businessID string, input ServiceInput) (ServiceRecord, error) {
	input.Name = strings.TrimSpace(input.Name)
	if !business.ValidName(input.Name) || input.DurationMinutes <= 0 || !validPrice(input.PriceCents, input.DepositPercent) || !validBuffer(input.BufferMinutes) {
		return ServiceRecord{}, ErrInvalidInput
	}
	var result ServiceRecord
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		var err error
		result, err = scanService(tx.QueryRow(ctx, `INSERT INTO services(id,business_id,name,duration_minutes,price_cents,deposit_percent,buffer_minutes)
			VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING `+serviceColumns, httpapi.NewID(), businessID, input.Name, input.DurationMinutes,
			input.PriceCents, input.DepositPercent, input.BufferMinutes))
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{audit(accountID, requestID, businessID, result.ID, "service", "service.created", result.Version)}, nil
	})
	return result, err
}

func (s *Service) UpdateService(ctx context.Context, accountID, requestID, businessID, serviceID string, input ServiceUpdate) (ServiceRecord, error) {
	if !httpapi.ValidID(serviceID) || input.ExpectedVersion <= 0 ||
		(input.Name == nil && input.DurationMinutes == nil && input.Active == nil && !input.PriceCents.Set && !input.DepositPercent.Set && input.BufferMinutes == nil) ||
		(input.BufferMinutes != nil && !validBuffer(*input.BufferMinutes)) ||
		(input.DurationMinutes != nil && *input.DurationMinutes <= 0) ||
		(input.PriceCents.Value != nil && (*input.PriceCents.Value < 0 || *input.PriceCents.Value > maxPriceCents)) ||
		(input.DepositPercent.Value != nil && (*input.DepositPercent.Value < 1 || *input.DepositPercent.Value > 100)) {
		return ServiceRecord{}, ErrInvalidInput
	}
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if !business.ValidName(name) {
			return ServiceRecord{}, ErrInvalidInput
		}
		input.Name = &name
	}
	var result ServiceRecord
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		var err error
		result, err = scanService(tx.QueryRow(ctx, `UPDATE services SET name=COALESCE($1,name),
			duration_minutes=COALESCE($2,duration_minutes),active=COALESCE($3,active),
			price_cents=CASE WHEN $7 THEN $8::integer ELSE price_cents END,
			deposit_percent=CASE WHEN $9 THEN $10::smallint WHEN $7 AND $8::integer IS NULL THEN NULL ELSE deposit_percent END,
			buffer_minutes=COALESCE($11::smallint,buffer_minutes),
			version=version+1
			WHERE business_id=$4 AND id=$5 AND version=$6 RETURNING `+serviceColumns,
			input.Name, input.DurationMinutes, input.Active, businessID, serviceID, input.ExpectedVersion,
			input.PriceCents.Set, input.PriceCents.Value, input.DepositPercent.Set, input.DepositPercent.Value, input.BufferMinutes))
		var constraint *pgconn.PgError
		if errors.As(err, &constraint) && constraint.Code == "23514" {
			return nil, ErrInvalidInput
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, versionError(ctx, tx, "services", businessID, serviceID)
		}
		if err != nil {
			return nil, err
		}
		event := audit(accountID, requestID, businessID, result.ID, "service", "service.updated", result.Version)
		event.PreviousVersion = &input.ExpectedVersion
		return []store.AuditEvent{event}, nil
	})
	return result, err
}

func (s *Service) ListServices(ctx context.Context, accountID, businessID string, page httpapi.Page, includeInactive bool) (httpapi.PageResult[ServiceRecord], error) {
	if !validPage(page) {
		return httpapi.PageResult[ServiceRecord]{}, ErrInvalidInput
	}
	var result httpapi.PageResult[ServiceRecord]
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+serviceColumns+` FROM services
			WHERE business_id=$1 AND (active OR $2) AND (NULLIF($3,'')::uuid IS NULL OR id>NULLIF($3,'')::uuid)
			ORDER BY id LIMIT $4`, businessID, includeInactive, page.AfterID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ServiceRecord, error) { return scanService(row) })
		if err != nil {
			return err
		}
		result = pageResult(items, page.Limit, func(item ServiceRecord) string { return item.ID })
		return nil
	})
	if err != nil {
		return httpapi.PageResult[ServiceRecord]{}, err
	}
	return result, nil
}

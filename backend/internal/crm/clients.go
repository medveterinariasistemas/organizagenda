package crm

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nyaruka/phonenumbers"

	"organizagenda/internal/business"
	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
)

var (
	ErrInvalidInput    = errors.New("invalid client input")
	ErrInvalidPhone    = errors.New("invalid international phone number")
	ErrNotFound        = errors.New("client not found")
	ErrVersionConflict = errors.New("client record changed")
)

type Service struct {
	DB    *store.Store
	Clock clock.Clock
}

type Client struct {
	ID                 string `json:"id"`
	BusinessID         string `json:"business_id"`
	Name               string `json:"name"`
	Phone              string `json:"phone,omitempty"`
	DestinationVersion int64  `json:"destination_version"`
	Version            int64  `json:"version"`
}

type ClientInput struct {
	Name  string `json:"name"`
	Phone string `json:"phone,omitempty"`
}

type ClientUpdate struct {
	Name            *string `json:"name"`
	Phone           *string `json:"phone"`
	ExpectedVersion int64   `json:"expected_version"`
}

func NormalizePhone(input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", nil
	}
	if len(input) > 64 || input[0] != '+' {
		return "", ErrInvalidPhone
	}
	for _, character := range input[1:] {
		if !(character >= '0' && character <= '9') && !strings.ContainsRune(" ().-", character) {
			return "", ErrInvalidPhone
		}
	}
	number, err := phonenumbers.Parse(input, "ZZ")
	if err != nil || !phonenumbers.IsValidNumber(number) || number.GetExtension() != "" {
		return "", ErrInvalidPhone
	}
	return phonenumbers.Format(number, phonenumbers.E164), nil
}

const clientColumns = `id::text,business_id::text,name,COALESCE(phone,''),destination_version,version`

func scanClient(row pgx.Row) (Client, error) {
	var result Client
	err := row.Scan(&result.ID, &result.BusinessID, &result.Name, &result.Phone, &result.DestinationVersion, &result.Version)
	return result, err
}

func clientEvent(accountID, requestID string, record Client, action string) store.AuditEvent {
	return store.AuditEvent{
		ActorID: accountID, Origin: store.OriginAccount, BusinessID: record.BusinessID,
		ResourceType: "client", ResourceID: record.ID, Action: action, Version: &record.Version, RequestID: requestID,
	}
}

func (s *Service) CreateClient(ctx context.Context, accountID, requestID, businessID string, input ClientInput) (Client, error) {
	input.Name = strings.TrimSpace(input.Name)
	if !business.ValidName(input.Name) {
		return Client{}, ErrInvalidInput
	}
	phone, err := NormalizePhone(input.Phone)
	if err != nil {
		return Client{}, err
	}
	var result Client
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		var err error
		result, err = scanClient(tx.QueryRow(ctx, `INSERT INTO clients(id,business_id,name,phone)
			VALUES($1,$2,$3,NULLIF($4,'')) RETURNING `+clientColumns, httpapi.NewID(), businessID, input.Name, phone))
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{clientEvent(accountID, requestID, result, "client.created")}, nil
	})
	return result, err
}

func (s *Service) UpdateClient(ctx context.Context, accountID, requestID, businessID, clientID string, input ClientUpdate) (Client, error) {
	if !httpapi.ValidID(clientID) || input.ExpectedVersion <= 0 || (input.Name == nil && input.Phone == nil) {
		return Client{}, ErrInvalidInput
	}
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if !business.ValidName(name) {
			return Client{}, ErrInvalidInput
		}
		input.Name = &name
	}
	if input.Phone != nil {
		phone, err := NormalizePhone(*input.Phone)
		if err != nil {
			return Client{}, err
		}
		input.Phone = &phone
	}
	var result Client
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		if err := locking.Clients(ctx, tx, businessID, clientID); err != nil {
			if errors.Is(err, locking.ErrNotFound) {
				return nil, ErrNotFound
			}
			return nil, err
		}
		var err error
		result, err = scanClient(tx.QueryRow(ctx, `UPDATE clients SET
			destination_version=destination_version+CASE WHEN $1::text IS NOT NULL AND phone IS DISTINCT FROM NULLIF($1,'') THEN 1 ELSE 0 END,
			phone=CASE WHEN $1::text IS NULL THEN phone ELSE NULLIF($1,'') END,
			name=COALESCE($2,name),version=version+1
			WHERE business_id=$3 AND id=$4 AND version=$5 RETURNING `+clientColumns,
			input.Phone, input.Name, businessID, clientID, input.ExpectedVersion))
		if errors.Is(err, pgx.ErrNoRows) {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM clients WHERE business_id=$1 AND id=$2)", businessID, clientID).Scan(&exists); err != nil {
				return nil, err
			}
			if exists {
				return nil, ErrVersionConflict
			}
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		event := clientEvent(accountID, requestID, result, "client.updated")
		event.PreviousVersion = &input.ExpectedVersion
		return []store.AuditEvent{event}, nil
	})
	return result, err
}

func (s *Service) GetClient(ctx context.Context, accountID, businessID, clientID string) (Client, error) {
	if !httpapi.ValidID(clientID) {
		return Client{}, ErrNotFound
	}
	var result Client
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		var err error
		result, err = scanClient(tx.QueryRow(ctx, "SELECT "+clientColumns+" FROM clients WHERE business_id=$1 AND id=$2", businessID, clientID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return Client{}, err
	}
	return result, nil
}

func phoneSearchTerm(query string) string {
	var result strings.Builder
	for _, character := range query {
		if character >= '0' && character <= '9' {
			result.WriteRune(character)
		} else if !strings.ContainsRune(" +().-", character) {
			return ""
		}
	}
	return result.String()
}

// ClientListItem acrescenta a última visita concluída à listagem de clientes.
type ClientListItem struct {
	Client
	LastVisit *time.Time `json:"last_visit"`
}

// ListClientDirectory é a listagem da tela de clientes: mesma busca e paginação
// de ListClients, com a última visita concluída (início realizado) de cada cliente.
func (s *Service) ListClientDirectory(ctx context.Context, accountID, businessID string, page httpapi.Page, query string) (httpapi.PageResult[ClientListItem], error) {
	query = strings.TrimSpace(query)
	if page.Limit < 1 || page.Limit > 100 || (page.AfterID != "" && !httpapi.ValidID(page.AfterID)) ||
		(query != "" && !business.ValidName(query)) {
		return httpapi.PageResult[ClientListItem]{}, ErrInvalidInput
	}
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
	var result httpapi.PageResult[ClientListItem]
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT c.id::text,c.business_id::text,c.name,COALESCE(c.phone,''),c.destination_version,c.version,latest.occurred_at
			FROM clients c`+latestAttendanceJoin+`WHERE c.business_id=$1
			AND (c.name ILIKE $2 ESCAPE '\' OR ($3<>'' AND c.phone LIKE '%'||$3||'%'))
			AND (NULLIF($4,'')::uuid IS NULL OR c.id>NULLIF($4,'')::uuid)
			ORDER BY c.id LIMIT $5`, businessID, "%"+escaped+"%", phoneSearchTerm(query), page.AfterID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ClientListItem, error) {
			var item ClientListItem
			err := row.Scan(&item.ID, &item.BusinessID, &item.Name, &item.Phone, &item.DestinationVersion, &item.Version, &item.LastVisit)
			if item.LastVisit != nil {
				*item.LastVisit = item.LastVisit.UTC()
			}
			return item, err
		})
		if err != nil {
			return err
		}
		if items == nil {
			items = []ClientListItem{}
		}
		result.Items = items
		if len(items) > page.Limit {
			result.Items = items[:page.Limit]
			result.NextCursor = httpapi.Cursor(result.Items[len(result.Items)-1].ID)
		}
		return nil
	})
	if err != nil {
		return httpapi.PageResult[ClientListItem]{}, err
	}
	return result, nil
}

func (s *Service) ListClients(ctx context.Context, accountID, businessID string, page httpapi.Page, query string) (httpapi.PageResult[Client], error) {
	query = strings.TrimSpace(query)
	if page.Limit < 1 || page.Limit > 100 || (page.AfterID != "" && !httpapi.ValidID(page.AfterID)) ||
		(query != "" && !business.ValidName(query)) {
		return httpapi.PageResult[Client]{}, ErrInvalidInput
	}
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
	var result httpapi.PageResult[Client]
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+clientColumns+` FROM clients WHERE business_id=$1
			AND (name ILIKE $2 ESCAPE '\' OR ($3<>'' AND phone LIKE '%'||$3||'%'))
			AND (NULLIF($4,'')::uuid IS NULL OR id>NULLIF($4,'')::uuid)
			ORDER BY id LIMIT $5`, businessID, "%"+escaped+"%", phoneSearchTerm(query), page.AfterID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Client, error) { return scanClient(row) })
		if err != nil {
			return err
		}
		if items == nil {
			items = []Client{}
		}
		result.Items = items
		if len(items) > page.Limit {
			result.Items = items[:page.Limit]
			result.NextCursor = httpapi.Cursor(result.Items[len(result.Items)-1].ID)
		}
		return nil
	})
	if err != nil {
		return httpapi.PageResult[Client]{}, err
	}
	return result, nil
}

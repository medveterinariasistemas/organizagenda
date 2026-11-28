package catalog

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

var (
	ErrInvalidInput    = errors.New("invalid catalog input")
	ErrNotFound        = errors.New("catalog record not found")
	ErrVersionConflict = errors.New("catalog record changed")
)

type Service struct {
	DB *store.Store
}

func validPage(page httpapi.Page) bool {
	return page.Limit > 0 && page.Limit <= 100 && (page.AfterID == "" || httpapi.ValidID(page.AfterID))
}

func audit(accountID, requestID, businessID, resourceID, resourceType, action string, version int64) store.AuditEvent {
	return store.AuditEvent{
		ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceID: resourceID,
		ResourceType: resourceType, Action: action, Version: &version, RequestID: requestID,
	}
}

func versionError(ctx context.Context, tx pgx.Tx, table, businessID, id string) error {
	var exists bool
	query := "SELECT EXISTS(SELECT 1 FROM " + pgx.Identifier{table}.Sanitize() + " WHERE business_id=$1 AND id=$2)"
	if err := tx.QueryRow(ctx, query, businessID, id).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return ErrVersionConflict
	}
	return ErrNotFound
}

func pageResult[T any](items []T, limit int, id func(T) string) httpapi.PageResult[T] {
	if items == nil {
		items = []T{}
	}
	result := httpapi.PageResult[T]{Items: items}
	if len(items) > limit {
		result.Items = items[:limit]
		result.NextCursor = httpapi.Cursor(id(result.Items[limit-1]))
	}
	return result
}

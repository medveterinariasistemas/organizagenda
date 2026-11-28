package locking

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
)

var (
	ErrInvalidInput = errors.New("invalid lock scope or identifiers")
	ErrNotFound     = errors.New("scoped lock target not found")
)

func Professionals(ctx context.Context, tx pgx.Tx, businessID string, ids ...string) error {
	return lock(ctx, tx, `SELECT id::text FROM professionals WHERE business_id=$1 AND id=ANY($2::uuid[]) ORDER BY id FOR UPDATE`, businessID, ids)
}

func Clients(ctx context.Context, tx pgx.Tx, businessID string, ids ...string) error {
	return lock(ctx, tx, `SELECT client_id::text FROM client_dispatch_gates WHERE business_id=$1 AND client_id=ANY($2::uuid[]) ORDER BY client_id FOR UPDATE`, businessID, ids)
}

func Appointments(ctx context.Context, tx pgx.Tx, businessID string, ids ...string) error {
	return lock(ctx, tx, `SELECT id::text FROM appointments WHERE business_id=$1 AND id=ANY($2::uuid[]) ORDER BY id FOR UPDATE`, businessID, ids)
}

func lock(ctx context.Context, tx pgx.Tx, query, businessID string, ids []string) error {
	if !httpapi.ValidID(businessID) || len(ids) == 0 {
		return ErrInvalidInput
	}
	ids = slices.Clone(ids)
	for _, id := range ids {
		if !httpapi.ValidID(id) {
			return ErrInvalidInput
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	rows, err := tx.Query(ctx, query, businessID, ids)
	if err != nil {
		return err
	}
	locked, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if !slices.Equal(locked, ids) {
		return ErrNotFound
	}
	return nil
}

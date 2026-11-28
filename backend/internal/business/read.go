package business

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/store"
)

func View(ctx context.Context, db *store.Store, accountID, businessID string, query func(pgx.Tx) error) error {
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tx.Rollback(cleanup); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			slog.ErrorContext(ctx, "authorized read transaction cleanup failed", "error", err)
		}
	}()
	if err := RequireAccess(ctx, tx, accountID, businessID); err != nil {
		return err
	}
	return query(tx)
}

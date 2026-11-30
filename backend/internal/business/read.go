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

// RequireOrganizer confirma que a conta é organizadora de agendas ativa do negócio.
// CRM, campanhas, reativação e WhatsApp são operados só por ela: a responsável sem
// esse papel recebe ErrOrganizerOnly (e quem não tem vínculo, ErrNotFound).
func RequireOrganizer(ctx context.Context, db *store.Store, accountID, businessID string) error {
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	err = RequireAccess(ctx, tx, accountID, businessID, Organizer)
	if !errors.Is(err, ErrNotFound) {
		return err
	}
	if member := RequireAccess(ctx, tx, accountID, businessID); member != nil {
		return member
	}
	return ErrOrganizerOnly
}

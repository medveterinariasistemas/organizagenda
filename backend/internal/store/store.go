package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	Pool *pgxpool.Pool
}

func Open(ctx context.Context, connectionURL string) (*Store, error) {
	config, err := pgxpool.ParseConfig(connectionURL)
	if err != nil {
		return nil, errors.New("invalid database pool configuration")
	}
	config.MaxConns = 10
	config.MinConns = 0
	config.MaxConnLifetime = 30 * time.Minute
	config.MaxConnIdleTime = 5 * time.Minute
	config.ConnConfig.ConnectTimeout = 5 * time.Second
	config.ConnConfig.RuntimeParams["timezone"] = "UTC"
	config.ConnConfig.RuntimeParams["statement_timeout"] = "10000"
	config.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "15000"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errors.New("cannot create database pool")
	}
	readyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var version int
	var role string
	if err := pool.QueryRow(readyCtx, "SELECT current_setting('server_version_num')::int, current_user").Scan(&version, &role); err != nil {
		pool.Close()
		return nil, errors.New("database connection unavailable")
	}
	if version < 170000 || version >= 190000 || role != "organizagenda_app" {
		pool.Close()
		return nil, errors.New("runtime requires PostgreSQL 17 or 18 and the organizagenda_app role")
	}
	return &Store{Pool: pool}, nil
}

func (s *Store) Close() { s.Pool.Close() }

func (s *Store) Ready(ctx context.Context) error {
	var ready bool
	err := s.Pool.QueryRow(ctx, `SELECT to_regclass('public.audit_events') IS NOT NULL
		AND to_regclass('public.attempt_history_message') IS NOT NULL`).Scan(&ready)
	if err != nil {
		return errors.New("database readiness query failed")
	}
	if !ready {
		return errors.New("database migrations are not applied")
	}
	return nil
}

// Write makes required audit events part of the same commit as the command.
func (s *Store) Write(ctx context.Context, command func(pgx.Tx) ([]AuditEvent, error)) error {
	return s.transact(ctx, func(tx pgx.Tx) error {
		events, err := command(tx)
		if err != nil {
			return err
		}
		return writeAuditEvents(ctx, tx, events)
	})
}

func writeAuditEvents(ctx context.Context, tx pgx.Tx, events []AuditEvent) error {
	if len(events) == 0 {
		return errors.New("audited command returned no audit events")
	}
	for _, event := range events {
		if err := appendAudit(ctx, tx, event); err != nil {
			return fmt.Errorf("append required audit: %w", err)
		}
	}
	return nil
}

func (s *Store) transact(ctx context.Context, command func(pgx.Tx) error) error {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin command: %w", err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tx.Rollback(cleanup); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			slog.ErrorContext(ctx, "transaction rollback failed", "error", err)
		}
	}()
	if err := command(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit command: %w", err)
	}
	return nil
}

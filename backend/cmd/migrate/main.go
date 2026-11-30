package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"organizagenda/migrations"
)

func main() {
	timeout := flag.Duration("timeout", 2*time.Minute, "maximum connection, lock and migration duration")
	flag.Parse()
	if flag.NArg() != 0 || *timeout <= 0 {
		fmt.Fprintln(os.Stderr, "usage: migrate [-timeout 2m] (forward migrations only)")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func migrationURL() (string, error) {
	value := os.Getenv("MIGRATION_DATABASE_URL")
	file := os.Getenv("MIGRATION_DATABASE_URL_FILE")
	if (value == "") == (file == "") {
		return "", errors.New("set exactly one of MIGRATION_DATABASE_URL or MIGRATION_DATABASE_URL_FILE")
	}
	if file != "" {
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
			return "", errors.New("migration URL file must be a readable regular file with private permissions")
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return "", errors.New("cannot read migration URL file")
		}
		value = strings.TrimSpace(string(data))
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" || u.User == nil {
		return "", errors.New("migration connection must be a PostgreSQL URL")
	}
	return value, nil
}

func run(ctx context.Context) error {
	dsn, err := migrationURL()
	if err != nil {
		return err
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return errors.New("cannot configure migration database connection")
	}
	defer db.Close()
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(2)
	var version int
	var role string
	if err := db.QueryRowContext(ctx, "SELECT current_setting('server_version_num')::int, current_user").Scan(&version, &role); err != nil {
		return errors.New("cannot connect to migration database")
	}
	if version < 170000 || version >= 190000 || role != "organizagenda_migrator" {
		return errors.New("migrations require PostgreSQL 17 or 18 and the organizagenda_migrator role")
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return errors.New("cannot configure migration lock")
	}
	// Goose's Up checks pending versions before acquiring its optional provider
	// lock. Hold a dedicated session lock around that check as well.
	conn, err := db.Conn(ctx)
	if err != nil {
		return errors.New("cannot open migration lock connection")
	}
	defer conn.Close()
	if err := locker.SessionLock(ctx, conn); err != nil {
		return errors.New("migration failed while waiting for the database migration lock")
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = locker.SessionUnlock(unlockCtx, conn)
	}()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.Files)
	if err != nil {
		return errors.New("cannot configure SQL migrations")
	}
	if _, err := provider.Up(ctx); err != nil {
		// Avoid printing a driver error that might contain connection credentials.
		return errors.New("migration failed; check database availability, lock timeout and SQL compatibility")
	}
	fmt.Println("Database migrations are up to date.")
	return nil
}

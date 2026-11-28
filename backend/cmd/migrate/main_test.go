package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pressly/goose/v3/lock"
)

func TestMigrationURL(t *testing.T) {
	tests := []struct {
		name  string
		value string
		file  string
		valid bool
	}{
		{name: "missing"},
		{name: "both sources", value: "postgres://user@localhost/db", file: "ignored"},
		{name: "invalid scheme", value: "https://user@localhost/db"},
		{name: "missing host", value: "postgres:///db"},
		{name: "missing role", value: "postgres://localhost/db"},
		{name: "invalid URL", value: "postgres://user:%xx@localhost/db"},
		{name: "URL", value: "postgres://user@localhost/db", valid: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("MIGRATION_DATABASE_URL", tt.value)
			t.Setenv("MIGRATION_DATABASE_URL_FILE", tt.file)
			_, err := migrationURL()
			if (err == nil) != tt.valid {
				t.Fatalf("valid=%v, error=%v", tt.valid, err)
			}
		})
	}
}

func TestMigrationURLPrivateFile(t *testing.T) {
	// Keep test files inside the project, never the system temporary directory.
	f, err := os.CreateTemp(".", ".migration-url-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())
	const value = "postgres://migration_user@localhost/db"
	if _, err := f.WriteString(value + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MIGRATION_DATABASE_URL", "")
	t.Setenv("MIGRATION_DATABASE_URL_FILE", f.Name())
	got, err := migrationURL()
	if err != nil || got != value {
		t.Fatalf("private file was not read: %v", err)
	}
	if err := os.Chmod(f.Name(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := migrationURL(); err == nil {
		t.Fatal("accepted world-readable secret")
	}
}

func TestPostgres18BootstrapAndSerialization(t *testing.T) {
	file := os.Getenv("MIGRATION_TEST_DATABASE_URL_FILE")
	if file == "" {
		t.Skip("set MIGRATION_TEST_DATABASE_URL_FILE for an isolated PostgreSQL 18 instance")
	}
	t.Setenv("MIGRATION_DATABASE_URL", "")
	t.Setenv("MIGRATION_DATABASE_URL_FILE", file)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := run(ctx); err != nil {
		t.Fatalf("repeat was not idempotent: %v", err)
	}
	dsn, err := migrationURL()
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open test database")
	}
	defer db.Close()
	var extension string
	if err := db.QueryRowContext(ctx, "SELECT extversion FROM pg_extension WHERE extname='btree_gist'").Scan(&extension); err != nil {
		t.Fatal("btree_gist is not enabled")
	}
	var versions int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM goose_db_version WHERE version_id=1 AND is_applied").Scan(&versions); err != nil || versions != 1 {
		t.Fatalf("bootstrap applied count=%d, error=%v", versions, err)
	}
	var privileged, createSchema, createTemp, metadata bool
	if err := db.QueryRowContext(ctx, `
		SELECT rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls,
		       has_schema_privilege(oid, 'public', 'CREATE'),
		       has_database_privilege(oid, current_database(), 'TEMP'),
		       has_table_privilege(oid, 'goose_db_version', 'SELECT,INSERT,UPDATE,DELETE')
		FROM pg_roles WHERE rolname='organizagenda_app'`).Scan(&privileged, &createSchema, &createTemp, &metadata); err != nil {
		t.Fatal("cannot inspect application privileges")
	}
	if privileged || createSchema || createTemp || metadata {
		t.Fatalf("application privilege leak: elevated=%v ddl=%v temp=%v metadata=%v", privileged, createSchema, createTemp, metadata)
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal("cannot open lock holder")
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_lock($1)", lock.DefaultLockID); err != nil {
		t.Fatal("cannot hold goose lock")
	}
	blocked, stop := context.WithTimeout(ctx, 200*time.Millisecond)
	defer stop()
	if err := run(blocked); err == nil || !strings.Contains(err.Error(), "migration failed") {
		t.Fatalf("migration did not wait for held lock: %v", err)
	}
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", lock.DefaultLockID); err != nil {
		t.Fatal("cannot release goose lock")
	}
	if err := run(ctx); err != nil {
		t.Fatalf("migration did not recover after lock release: %v", err)
	}
	t.Logf("PostgreSQL 18, btree_gist %s, restricted app role, repeat and lock timeout/recovery verified", extension)
}

func TestApplicationRoleRestrictions(t *testing.T) {
	file := os.Getenv("MIGRATION_TEST_DATABASE_URL_FILE")
	appFile := os.Getenv("MIGRATION_TEST_APPLICATION_URL_FILE")
	if file == "" || appFile == "" {
		t.Skip("set both isolated migration and application test URL file variables")
	}
	t.Setenv("MIGRATION_DATABASE_URL", "")
	t.Setenv("MIGRATION_DATABASE_URL_FILE", file)
	dsn, err := migrationURL()
	if err != nil {
		t.Fatal(err)
	}
	migrator, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open test migrator")
	}
	defer migrator.Close()
	appURL, err := os.ReadFile(appFile)
	if err != nil {
		t.Fatal("cannot read application test URL")
	}
	app, err := sql.Open("pgx", strings.TrimSpace(string(appURL)))
	if err != nil {
		t.Fatal("cannot open test application database")
	}
	defer app.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var role string
	if err := app.QueryRowContext(ctx, "SELECT current_user").Scan(&role); err != nil || role != "organizagenda_app" {
		t.Fatalf("expected authenticated application role: %v", err)
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal(err)
	}
	table := fmt.Sprintf("public._bootstrap_privilege_probe_%x", suffix)
	if _, err := migrator.ExecContext(ctx, "CREATE TABLE "+table+" (id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, value text NOT NULL)"); err != nil {
		t.Fatal("cannot create isolated privilege probe")
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := migrator.ExecContext(cleanup, "DROP TABLE "+table); err != nil {
			t.Error("cannot clean up isolated privilege probe")
		}
	}()
	var id int
	if err := app.QueryRowContext(ctx, "INSERT INTO "+table+" (value) VALUES ($1) RETURNING id", "probe").Scan(&id); err != nil {
		t.Fatal("application cannot insert using default table/sequence grants")
	}
	var value string
	if err := app.QueryRowContext(ctx, "SELECT value FROM "+table+" WHERE id=$1", id).Scan(&value); err != nil || value != "probe" {
		t.Fatal("application cannot select using default grants")
	}
	for _, query := range []string{
		"UPDATE " + table + " SET value='updated'",
		"DELETE FROM " + table,
	} {
		if _, err := app.ExecContext(ctx, query); err != nil {
			t.Fatal("application cannot perform permitted DML")
		}
	}
	for _, query := range []string{
		"CREATE TABLE public._forbidden_probe (id int)",
		"CREATE TEMP TABLE _forbidden_probe (id int)",
		"CREATE SCHEMA _forbidden_probe",
		"CREATE EXTENSION cube",
		"ALTER TABLE " + table + " ADD COLUMN forbidden int",
		"TRUNCATE " + table,
		"SELECT * FROM public.goose_db_version",
		"SET LOCAL ROLE organizagenda_migrator",
	} {
		tx, err := app.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal("cannot open restricted role probe transaction")
		}
		_, denied := tx.ExecContext(ctx, query)
		_ = tx.Rollback()
		var pgError *pgconn.PgError
		if !errors.As(denied, &pgError) || pgError.Code != "42501" {
			t.Errorf("expected insufficient_privilege for %q, got %v", query, denied)
		}
	}
	t.Log("Application authentication/DML succeed; schema, table, temporary table, extension, truncate, metadata and role escalation are denied")
}

// Package testkit provisions opt-in PostgreSQL 18 integration databases.
//
// Tests require APP_ENV=test and three explicit URLs on the same isolated
// PostgreSQL endpoint: TEST_DATABASE_ADMIN_URL (database-creating administrator),
// TEST_MIGRATION_DATABASE_URL (organizagenda_migrator), and
// TEST_DATABASE_URL (organizagenda_app). No local database or secret
// files are discovered automatically. Missing opt-in produces a visible skip;
// incomplete or unsafe configuration is a test failure.
package testkit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"organizagenda/migrations"
)

type Database struct {
	Name     string
	Pool     *pgxpool.Pool
	Migrator *pgxpool.Pool
}

// NewDatabase creates and migrates a unique database, then opens a genuine
// least-privilege application connection. Cleanup never drops a configured DB.
func NewDatabase(t testing.TB) *Database {
	t.Helper()
	adminConfig, migrationConfig, applicationConfig := configs(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	admin, err := pgx.ConnectConfig(ctx, adminConfig)
	if err != nil {
		t.Fatal("testkit: cannot connect to explicit test administrator")
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	var version int
	var allowed bool
	if err := admin.QueryRow(ctx, `SELECT current_setting('server_version_num')::int,
		rolsuper OR rolcreatedb FROM pg_roles WHERE rolname = current_user`).Scan(&version, &allowed); err != nil {
		t.Fatal("testkit: cannot check test administrator")
	}
	if version < 170000 || version >= 190000 || !allowed {
		t.Fatal("testkit: explicit administrator must be PostgreSQL 17 or 18 with CREATEDB")
	}
	var suffix [12]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		t.Fatal("testkit: cannot generate isolated database name")
	}
	name := "organizagenda_test_" + hex.EncodeToString(suffix[:])
	identifier := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+identifier+" OWNER organizagenda_migrator TEMPLATE template0"); err != nil {
		t.Fatal("testkit: cannot create isolated test database")
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if _, err := admin.Exec(cleanupCtx, "DROP DATABASE "+identifier+" WITH (FORCE)"); err != nil {
			t.Errorf("testkit: failed to remove isolated database %s", name)
		}
	})
	if _, err := admin.Exec(ctx, "REVOKE ALL ON DATABASE "+identifier+" FROM PUBLIC"); err != nil {
		t.Fatal("testkit: cannot restrict isolated database")
	}
	if _, err := admin.Exec(ctx, "GRANT CONNECT ON DATABASE "+identifier+" TO organizagenda_app"); err != nil {
		t.Fatal("testkit: cannot grant isolated application connection")
	}
	migrationConfig.Database = name
	applicationConfig.Database = name
	migrator := openPool(t, ctx, migrationConfig, "organizagenda_migrator")
	// The owner, not PUBLIC or the application role, may create schema objects.
	if _, err := migrator.Exec(ctx, "REVOKE CREATE ON SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatal("testkit: cannot restrict isolated schema")
	}
	sqlDB := stdlib.OpenDB(*migrationConfig)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.Files)
	if err != nil {
		t.Fatal("testkit: cannot configure embedded test migrations")
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal("testkit: cannot apply embedded migrations to isolated test database")
	}
	return &Database{Name: name, Pool: openPool(t, ctx, applicationConfig, "organizagenda_app"), Migrator: migrator}
}

func configs(t testing.TB) (*pgx.ConnConfig, *pgx.ConnConfig, *pgx.ConnConfig) {
	t.Helper()
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("PostgreSQL integration skipped: set APP_ENV=test, TEST_DATABASE_URL, TEST_MIGRATION_DATABASE_URL and TEST_DATABASE_ADMIN_URL; see scripts/test.sh --help")
	}
	if os.Getenv("APP_ENV") != "test" {
		t.Fatal("testkit: explicit APP_ENV=test is required")
	}
	parse := func(key string) *pgx.ConnConfig {
		t.Helper()
		value := os.Getenv(key)
		if value == "" {
			t.Fatalf("testkit: %s is required", key)
		}
		parsed, err := url.Parse(value)
		if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") || parsed.Host == "" || parsed.User == nil {
			t.Fatalf("testkit: %s must explicitly name a PostgreSQL host and user", key)
		}
		config, err := pgx.ParseConfig(value)
		if err != nil {
			t.Fatalf("testkit: invalid %s (connection details redacted)", key)
		}
		config.ConnectTimeout = 5 * time.Second
		config.RuntimeParams["application_name"] = "organizagenda_testkit"
		return config
	}
	admin := parse("TEST_DATABASE_ADMIN_URL")
	migrator := parse("TEST_MIGRATION_DATABASE_URL")
	app := parse("TEST_DATABASE_URL")
	for _, config := range []*pgx.ConnConfig{migrator, app} {
		if config.Host != admin.Host || config.Port != admin.Port {
			t.Fatal("testkit: all explicit test URLs must use the same isolated PostgreSQL endpoint")
		}
	}
	if migrator.User != "organizagenda_migrator" || app.User != "organizagenda_app" {
		t.Fatal("testkit: test connections must use the migrator and least-privilege application roles")
	}
	return admin, migrator, app
}

func openPool(t testing.TB, ctx context.Context, config *pgx.ConnConfig, role string) *pgxpool.Pool {
	t.Helper()
	poolConfig, err := pgxpool.ParseConfig(config.ConnString())
	if err != nil {
		t.Fatal("testkit: cannot configure isolated connection pool")
	}
	poolConfig.ConnConfig = config.Copy()
	poolConfig.MaxConns = 8
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		t.Fatal("testkit: cannot open isolated connection pool")
	}
	t.Cleanup(pool.Close)
	var actual string
	var privileged bool
	if err := pool.QueryRow(ctx, `SELECT current_user, rolsuper OR rolcreatedb OR rolcreaterole OR rolbypassrls
		FROM pg_roles WHERE rolname = current_user`).Scan(&actual, &privileged); err != nil || actual != role || privileged {
		t.Fatal("testkit: isolated connection must use the expected non-administrative role")
	}
	return pool
}

// Begin provides rollback isolation for tests whose code accepts pgx.Tx.
// Concurrency/commit tests should use their own NewDatabase instead.
func (db *Database) Begin(t testing.TB) pgx.Tx {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal("testkit: cannot begin rollback-isolated application transaction")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := tx.Rollback(ctx); err != nil && err != pgx.ErrTxClosed {
			t.Error("testkit: cannot roll back isolated test transaction")
		}
	})
	return tx
}

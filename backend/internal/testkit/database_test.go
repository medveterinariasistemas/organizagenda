package testkit

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestIsolatedPostgres(t *testing.T) {
	adminConfig, _, _ := configs(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := pgx.ConnectConfig(ctx, adminConfig)
	if err != nil {
		t.Fatal("cannot connect to explicit administrator for cleanup verification")
	}
	defer admin.Close(context.Background())
	var names []string
	t.Run("independent suites", func(t *testing.T) {
		first := NewDatabase(t)
		second := NewDatabase(t)
		names = []string{first.Name, second.Name}
		if first.Name == second.Name {
			t.Fatal("suites must not share a database")
		}
		var extension string
		if err := first.Pool.QueryRow(ctx, "SELECT extname FROM pg_extension WHERE extname='btree_gist'").Scan(&extension); err != nil {
			t.Fatal("embedded migrations must install real btree_gist")
		}
		if _, err := first.Migrator.Exec(ctx, "CREATE TABLE isolation_probe (id bigint PRIMARY KEY)"); err != nil {
			t.Fatal(err)
		}
		if _, err := second.Pool.Exec(ctx, "SELECT * FROM isolation_probe"); !postgresCode(err, "42P01") {
			t.Fatal("a separate database must not see the first suite's table")
		}
		t.Run("rollback", func(t *testing.T) {
			tx := first.Begin(t)
			if _, err := tx.Exec(ctx, "INSERT INTO isolation_probe VALUES (1)"); err != nil {
				t.Fatal("application role must inherit migration DML permissions")
			}
			var count int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM isolation_probe").Scan(&count); err != nil || count != 1 {
				t.Fatal("transaction must see its own data")
			}
		})
		var count int
		if err := first.Pool.QueryRow(ctx, "SELECT count(*) FROM isolation_probe").Scan(&count); err != nil || count != 0 {
			t.Fatal("subtest cleanup must roll back data")
		}
		for _, query := range []string{
			"CREATE TABLE forbidden_probe (id int)",
			"CREATE TEMP TABLE forbidden_probe (id int)",
			"SELECT * FROM goose_db_version",
		} {
			if _, err := first.Pool.Exec(ctx, query); !postgresCode(err, "42501") {
				t.Fatalf("application privileges must reject %q", query)
			}
		}
		if err := first.Migrator.QueryRow(ctx, "SELECT count(*) FROM goose_db_version WHERE is_applied").Scan(&count); err != nil || count < 2 {
			t.Fatal("isolated database must contain applied embedded migration tracking")
		}
	})
	if len(names) != 2 {
		t.Fatal("both isolated suites must be created")
	}
	var remaining int
	if err := admin.QueryRow(ctx, "SELECT count(*) FROM pg_database WHERE datname = ANY($1)", names).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatal("suite cleanup must remove its generated databases")
	}
}

func postgresCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

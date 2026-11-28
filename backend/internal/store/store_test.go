package store

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
)

func TestAuditRejectsInvalidMetadata(t *testing.T) {
	valid := AuditEvent{Origin: OriginBootstrap, ResourceType: "account", ResourceID: httpapi.NewID(), Action: "account.created"}
	if err := valid.validate(); err != nil {
		t.Fatal(err)
	}
	invalid := valid
	invalid.Origin = OriginAccount
	if err := invalid.validate(); err == nil {
		t.Fatal("account event accepted without actor")
	}
	invalid = valid
	invalid.Action = "sensitive free text"
	if err := invalid.validate(); err == nil {
		t.Fatal("free-text audit action accepted")
	}
}

func TestAuditFailureRollsBackAndEventsAreAppendOnly(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("set APP_ENV=test and TEST_DATABASE_URL to an isolated PostgreSQL 18 application-role database")
	}
	if os.Getenv("APP_ENV") != "test" {
		t.Fatal("database integration tests require APP_ENV=test")
	}
	ctx := context.Background()
	db, err := Open(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	id := httpapi.NewID()
	event := AuditEvent{ID: id, Origin: OriginBootstrap, ResourceType: "probe", ResourceID: id, Action: "probe.created"}
	if err := db.Write(ctx, func(pgx.Tx) ([]AuditEvent, error) { return []AuditEvent{event}, nil }); err != nil {
		t.Fatal(err)
	}
	probeID := httpapi.NewID()
	err = db.Write(ctx, func(tx pgx.Tx) ([]AuditEvent, error) {
		_, err := tx.Exec(ctx, `INSERT INTO audit_events(id, origin, resource_type, resource_id, action) VALUES ($1,'bootstrap','probe',$1,'probe.created')`, probeID)
		return []AuditEvent{event}, err
	})
	if err == nil {
		t.Fatal("duplicate required audit did not fail the command")
	}
	var count int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE id=$1", probeID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("command persisted despite failed audit: count=%d error=%v", count, err)
	}
	for _, query := range []string{"UPDATE audit_events SET action='probe.changed' WHERE id=$1", "DELETE FROM audit_events WHERE id=$1"} {
		if _, err := db.Pool.Exec(ctx, query, id); err == nil {
			t.Fatalf("audit mutation allowed: %s", query)
		}
	}
	if err := db.Write(ctx, func(pgx.Tx) ([]AuditEvent, error) { return nil, nil }); err == nil {
		t.Fatal("unaudited command accepted")
	}
}

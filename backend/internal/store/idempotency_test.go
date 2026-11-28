package store_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func TestConcurrentIdempotencyReplaysOneAtomicResult(t *testing.T) {
	ctx := context.Background()
	fixture := testkit.NewDatabase(t)
	db := &store.Store{Pool: fixture.Pool}
	accounts := &identity.Service{DB: db}
	password := rand.Text()
	admin, err := accounts.Bootstrap(ctx, "Administradora", "administrator", password)
	if err != nil {
		t.Fatal(err)
	}
	admin, err = accounts.ChangePassword(ctx, admin.ID, "", password, rand.Text(), admin.CredentialVersion)
	if err != nil {
		t.Fatal(err)
	}
	businesses := &business.Service{DB: db}
	record, err := businesses.Create(ctx, admin.ID, "", "Negocio", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	membership, err := businesses.Assign(ctx, admin.ID, "", record.ID, admin.ID, business.Owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.Migrator.Exec(ctx, "CREATE TABLE command_probes(id uuid PRIMARY KEY,business_id uuid NOT NULL REFERENCES businesses(id))"); err != nil {
		t.Fatal(err)
	}
	scope := store.CommandScope{AccountID: admin.ID, BusinessID: record.ID, Operation: "probe.create"}
	authorize := func(tx pgx.Tx) error { return business.RequireAccess(ctx, tx, admin.ID, record.ID) }
	var executions atomic.Int32
	command := func(tx pgx.Tx) (store.CommandResult, []store.AuditEvent, error) {
		executions.Add(1)
		id := httpapi.NewID()
		if _, err := tx.Exec(ctx, "INSERT INTO command_probes(id,business_id) VALUES($1,$2)", id, record.ID); err != nil {
			return store.CommandResult{}, nil, err
		}
		body, err := json.Marshal(struct {
			ID string `json:"id"`
		}{ID: id})
		return store.CommandResult{Status: 201, Body: body}, []store.AuditEvent{{
			ActorID: admin.ID, Origin: store.OriginAccount, BusinessID: record.ID,
			ResourceType: "probe", ResourceID: id, Action: "probe.created",
		}}, err
	}
	key := httpapi.NewID()
	payload := []byte(`{"name":"Ana"}`)
	const requests = 8
	var results [requests]store.CommandResult
	var failures [requests]error
	var group sync.WaitGroup
	start := make(chan struct{})
	for i := range requests {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			results[i], failures[i] = db.ExecuteIdempotent(ctx, scope, key, payload, authorize, command)
		}()
	}
	close(start)
	group.Wait()
	for i := range requests {
		if failures[i] != nil || results[i].Status != 201 || string(results[i].Body) != string(results[0].Body) {
			t.Fatalf("concurrent result %d failed or differed: %v", i, failures[i])
		}
	}
	if executions.Load() != 1 {
		t.Fatalf("command executed %d times", executions.Load())
	}
	var probes, events int
	if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM command_probes").Scan(&probes); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action='probe.created'").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if probes != 1 || events != 1 {
		t.Fatalf("effects=%d audit=%d", probes, events)
	}
	result, err := db.ExecuteIdempotent(ctx, scope, key, []byte(`{"name":"Different"}`), authorize, command)
	if !errors.Is(err, store.ErrIdempotencyConflict) || result.Status != 0 {
		t.Fatalf("conflicting payload replayed success: %v", err)
	}
	forced := errors.New("injected command failure")
	failedKey := httpapi.NewID()
	_, err = db.ExecuteIdempotent(ctx, scope, failedKey, payload, authorize,
		func(tx pgx.Tx) (store.CommandResult, []store.AuditEvent, error) {
			result, events, err := command(tx)
			if err != nil {
				return result, events, err
			}
			return result, events, forced
		})
	if !errors.Is(err, forced) {
		t.Fatalf("command failure not surfaced: %v", err)
	}
	var failedRecords int
	if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM idempotency_records WHERE idempotency_key=$1", failedKey).Scan(&failedRecords); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM command_probes").Scan(&probes); err != nil {
		t.Fatal(err)
	}
	if failedRecords != 0 || probes != 1 {
		t.Fatalf("failed command committed effects=%d records=%d", probes, failedRecords)
	}
	var persisted struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(results[0].Body, &persisted); err != nil {
		t.Fatal(err)
	}
	sqlFailureKey := httpapi.NewID()
	failedResult, err := db.ExecuteIdempotent(ctx, scope, sqlFailureKey, payload, authorize,
		func(tx pgx.Tx) (store.CommandResult, []store.AuditEvent, error) {
			result, events, err := command(tx)
			if err != nil {
				return result, events, err
			}
			_, err = tx.Exec(ctx, "INSERT INTO command_probes(id,business_id) VALUES($1,$2)", persisted.ID, record.ID)
			return result, events, err
		})
	if err == nil || failedResult.Status != 0 {
		t.Fatal("storage failure returned success")
	}
	if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM command_probes").Scan(&probes); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM idempotency_records WHERE idempotency_key=$1", sqlFailureKey).Scan(&failedRecords); err != nil {
		t.Fatal(err)
	}
	if probes != 1 || failedRecords != 0 {
		t.Fatalf("storage failure committed effects=%d records=%d", probes, failedRecords)
	}
	var existingAuditID string
	if err := fixture.Pool.QueryRow(ctx, "SELECT id::text FROM audit_events WHERE action='probe.created'").Scan(&existingAuditID); err != nil {
		t.Fatal(err)
	}
	auditFailureKey := httpapi.NewID()
	failedResult, err = db.ExecuteIdempotent(ctx, scope, auditFailureKey, payload, authorize,
		func(tx pgx.Tx) (store.CommandResult, []store.AuditEvent, error) {
			result, events, err := command(tx)
			if err != nil {
				return result, events, err
			}
			events[0].ID = existingAuditID
			return result, events, nil
		})
	if err == nil || failedResult.Status != 0 || len(failedResult.Body) != 0 {
		t.Fatal("required audit insert failure returned a success result")
	}
	if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM command_probes").Scan(&probes); err != nil {
		t.Fatal(err)
	}
	if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM idempotency_records WHERE idempotency_key=$1", auditFailureKey).Scan(&failedRecords); err != nil {
		t.Fatal(err)
	}
	if probes != 1 || failedRecords != 0 {
		t.Fatalf("audit failure committed effects=%d records=%d", probes, failedRecords)
	}
	retried, err := db.ExecuteIdempotent(ctx, scope, auditFailureKey, payload, authorize, command)
	if err != nil || retried.Status != 201 {
		t.Fatalf("uncommitted failure prevented a legitimate retry: %v", err)
	}
	if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action='probe.created'").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 2 {
		t.Fatalf("audit effects after legitimate retry=%d want=2", events)
	}
	if err := businesses.RemoveAssignment(ctx, admin.ID, "", membership.ID, membership.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecuteIdempotent(ctx, scope, key, payload, authorize, command); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("replayed after authorization revoked: %v", err)
	}
}

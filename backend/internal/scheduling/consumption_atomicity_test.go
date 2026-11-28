package scheduling

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
)

func TestFailedCompletionAuditRollsBackConsumptionHistoryIndicatorsAndReplayRecord(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	service := &Service{DB: fixture.DB, Clock: clock.NewFake(start.Add(time.Hour))}
	clients := &crm.Service{DB: fixture.DB}
	previousStart := start.Add(-24 * time.Hour)
	previousID, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, previousStart, Scheduled)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, previousID, rand.Text(),
		OutcomeInput{Status: Completed, ExpectedVersion: 1}); err != nil {
		t.Fatal(err)
	}
	id, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, Scheduled)
	if err != nil {
		t.Fatal(err)
	}
	key := rand.Text()
	input := OutcomeInput{Status: Completed, ExpectedVersion: 1}
	restore := func() {
		t.Helper()
		if _, err := fixture.Database.Migrator.Exec(context.Background(), "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
			t.Errorf("restore isolated audit permission: %v", err)
		}
	}
	t.Cleanup(restore)
	if _, err := fixture.Database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, key, input); postgresCode(err) != "42501" {
		t.Fatalf("mandatory audit failure was not surfaced: %v", err)
	}
	reservation, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, id)
	if err != nil || reservation.Status != Scheduled || reservation.Version != 1 {
		t.Fatalf("failed audit committed appointment outcome: %v", err)
	}
	var consumptions, audits, replays int
	if err := fixture.DB.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM consumptions WHERE appointment_id=$1),
		(SELECT count(*) FROM audit_events WHERE resource_id=$1),
		(SELECT count(*) FROM idempotency_records WHERE idempotency_key=$2)`, id, key).
		Scan(&consumptions, &audits, &replays); err != nil || consumptions != 0 || audits != 0 || replays != 0 {
		t.Fatalf("failed audit left consumption=%d audit=%d replay=%d error=%v", consumptions, audits, replays, err)
	}
	relationship, err := clients.GetRelationship(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Client.ID)
	if err != nil || relationship.LastVisit == nil || !relationship.LastVisit.Equal(previousStart) {
		t.Fatalf("failed completion changed latest attendance: %v", err)
	}
	history, err := service.ClientHistory(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Client.ID, httpapi.Page{Limit: 25})
	if err != nil || len(history.Items) != 1 || history.Items[0].AppointmentID != previousID {
		t.Fatalf("failed completion changed completed history: %v", err)
	}
	indicators, err := clients.Indicators(ctx, fixture.Owner.ID, fixture.First.ID, "2026-11-01", "2026-11-02")
	if err != nil || indicators.Counts.Scheduled != 1 || indicators.Counts.Completed != 0 || len(indicators.Services) != 0 {
		t.Fatalf("failed completion affected period totals: %v", err)
	}
	restore()
	completed, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, key, input)
	if err != nil {
		t.Fatalf("rolled-back key could not retry after audit restoration: %v", err)
	}
	replayed, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, key, input)
	if err != nil || string(replayed.Body) != string(completed.Body) {
		t.Fatalf("successful retry was not exactly replayable: %v", err)
	}
	if err := fixture.DB.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM consumptions WHERE appointment_id=$1),
		(SELECT count(*) FROM audit_events WHERE resource_id=$1 AND action='appointment.completed'),
		(SELECT count(*) FROM idempotency_records WHERE idempotency_key=$2)`, id, key).
		Scan(&consumptions, &audits, &replays); err != nil || consumptions != 1 || audits != 1 || replays != 1 {
		t.Fatalf("completion retry did not commit exactly once: consumption=%d audit=%d replay=%d error=%v", consumptions, audits, replays, err)
	}
	relationship, err = clients.GetRelationship(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Client.ID)
	if err != nil || relationship.LastVisit == nil || !relationship.LastVisit.Equal(start) {
		t.Fatalf("successful completion did not advance latest attendance: %v", err)
	}
	indicators, err = clients.Indicators(ctx, fixture.Owner.ID, fixture.First.ID, "2026-11-01", "2026-11-02")
	if err != nil || indicators.Counts.Scheduled != 0 || indicators.Counts.Completed != 1 ||
		len(indicators.Services) != 1 || indicators.Services[0].Completed != 1 {
		t.Fatalf("successful completion/replay produced wrong period totals: %v", err)
	}
}

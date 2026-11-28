package scheduling

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/clock"
	"organizagenda/internal/locking"
)

func TestOutcomesRespectServerStartBoundaryAndRecordImmutableConsumptionOnce(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	now := clock.NewFake(start.Add(-time.Second))
	service := &Service{DB: fixture.DB, Clock: now}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	id, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, Scheduled)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []Status{Completed, NoShow} {
		if _, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, rand.Text(), OutcomeInput{Status: status, ExpectedVersion: 1}); !errors.Is(err, ErrStateConflict) {
			t.Fatalf("outcome before appointment start accepted: %v", err)
		}
	}
	now.Set(start)
	for _, status := range []Status{Completed, NoShow} {
		if _, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, rand.Text(), OutcomeInput{Status: status, ExpectedVersion: 1}); !errors.Is(err, ErrStateConflict) {
			t.Fatalf("attendance outcome at exact start accepted: %v", err)
		}
	}
	confirmed, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, rand.Text(), OutcomeInput{Status: Confirmed, ExpectedVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	current := decodeAppointment(t, confirmed)
	if current.Version != 2 || current.ScheduleRevision != 1 || current.Status != Confirmed {
		t.Fatal("confirmation invalidated operational revision")
	}
	now.Set(start.Add(time.Second))
	key := rand.Text()
	input := OutcomeInput{Status: Completed, ExpectedVersion: current.Version}
	completed, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, key, input)
	if err != nil {
		t.Fatal(err)
	}
	current = decodeAppointment(t, completed)
	replay, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, key, input)
	if err != nil || string(replay.Body) != string(completed.Body) {
		t.Fatalf("completion replay repeated or changed effect: %v", err)
	}
	if current.Status != Completed || current.Version != 3 || current.ScheduleRevision != 1 {
		t.Fatal("completion changed schedule revision or wrong state")
	}
	var occurred, recorded time.Time
	var name string
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT occurred_at,recorded_at,service_name_snapshot FROM consumptions WHERE business_id=$1 AND appointment_id=$2", fixture.First.ID, id).
		Scan(&occurred, &recorded, &name); err != nil || !occurred.Equal(start) || !recorded.Equal(now.Now()) || name != fixture.Service.Name {
		t.Fatalf("consumption used click time as occurrence or lost snapshot: %v", err)
	}
	if _, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, rand.Text(), OutcomeInput{Status: Canceled, ExpectedVersion: current.Version}); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("completed appointment reopened or changed: %v", err)
	}
	for _, statement := range []string{"UPDATE consumptions SET service_name_snapshot='Changed' WHERE appointment_id=$1", "DELETE FROM consumptions WHERE appointment_id=$1"} {
		if _, err := fixture.DB.Pool.Exec(ctx, statement, id); postgresCode(err) != "42501" {
			t.Fatalf("immutable consumption history changed: %v", err)
		}
	}
	now.Set(start.Add(8 * time.Hour))
	pending, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start.Add(time.Hour), Scheduled)
	if err != nil {
		t.Fatal(err)
	}
	block, err := service.CreateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, BlockInput{
		ProfessionalID: fixture.Professional.ID, Start: start.Add(90 * time.Minute), End: start.Add(2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	cancellation, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, pending, rand.Text(), OutcomeInput{Status: Canceled, ExpectedVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	canceled := decodeAppointment(t, cancellation)
	retained, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, pending)
	if err != nil || retained != canceled || retained.Status != Canceled || retained.Version != 2 {
		t.Fatalf("canceled reservation was not retained exactly for consultation: %v", err)
	}
	reserve := AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-11-01T11:00:00-03:00"}
	if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), reserve); err != nil {
		t.Fatalf("cancellation did not free its interval: %v", err)
	}
	if _, err := service.GetBlock(ctx, fixture.Owner.ID, fixture.First.ID, block.ID); err != nil {
		t.Fatal("cancellation removed independent block")
	}
	reserve.Start = "2026-11-01T11:30:00-03:00"
	if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), reserve); !errors.Is(err, ErrUnavailableTime) {
		t.Fatal("cancellation removed independent blocking")
	}
	missed, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start.Add(2*time.Hour), Confirmed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, missed, rand.Text(), OutcomeInput{Status: NoShow, ExpectedVersion: 1}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM consumptions WHERE business_id=$1", fixture.First.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("cancellation/no-show added consumption or completion duplicated it")
	}
	for _, terminalID := range []string{id, pending, missed} {
		before, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, terminalID)
		if err != nil {
			t.Fatal(err)
		}
		for _, next := range []Status{Confirmed, Completed, NoShow, Canceled} {
			if _, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, terminalID, rand.Text(),
				OutcomeInput{Status: next, ExpectedVersion: before.Version}); !errors.Is(err, ErrStateConflict) {
				t.Fatalf("terminal appointment accepted ordinary outcome: %v", err)
			}
			after, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, terminalID)
			if err != nil || after != before {
				t.Fatalf("terminal rejection changed appointment: %v", err)
			}
		}
	}
}

func TestConcurrentCompletionsProduceOneConsumptionAndOneAudit(t *testing.T) {
	fixture := newPersistenceFixture(t)
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	service := &Service{DB: fixture.DB, Clock: clock.NewFake(start.Add(time.Hour))}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	id, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, Scheduled)
	if err != nil {
		t.Fatal(err)
	}
	var failures [8]error
	var wait sync.WaitGroup
	for i := range 8 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, failures[i] = service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, rand.Text(), OutcomeInput{Status: Completed, ExpectedVersion: 1})
		}()
	}
	wait.Wait()
	successes := 0
	for _, err := range failures {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrVersionConflict) {
			t.Fatalf("unexpected completion failure: %v", err)
		}
	}
	var consumptions, audits int
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM consumptions WHERE appointment_id=$1", id).Scan(&consumptions); err != nil {
		t.Fatal(err)
	}
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE resource_id=$1 AND action='appointment.completed'", id).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if successes != 1 || consumptions != 1 || audits != 1 {
		t.Fatalf("concurrent completions successes=%d consumptions=%d audits=%d", successes, consumptions, audits)
	}
}

func awaitDatabaseBlock(t *testing.T, ctx context.Context, holder pgx.Tx, done <-chan error) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := holder.Exec(ctx, "SELECT pg_stat_clear_snapshot()"); err != nil {
			t.Fatal(err)
		}
		var blocked bool
		if err := holder.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
			WHERE datname=current_database() AND wait_event_type='Lock'
			AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("command did not wait for held database lock: %v", err)
		case <-deadline.C:
			t.Fatal("command never reached the expected database lock")
		case <-ticker.C:
		}
	}
}

func TestCompletionWaitsForPersistentClientDispatchGate(t *testing.T) {
	fixture := newPersistenceFixture(t)
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	service := &Service{DB: fixture.DB, Clock: clock.NewFake(start.Add(time.Hour))}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	id, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, Scheduled)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := fixture.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if err := locking.Clients(ctx, tx, fixture.First.ID, fixture.Client.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, rand.Text(), OutcomeInput{Status: Completed, ExpectedVersion: 1})
		done <- err
	}()
	awaitDatabaseBlock(t, ctx, tx, done)
	var count int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM consumptions WHERE appointment_id=$1", id).Scan(&count); err != nil || count != 0 {
		t.Fatal("consumption appeared while dispatch gate was held")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

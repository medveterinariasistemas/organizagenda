package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/jobs"
	"organizagenda/internal/scheduling"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func testCompletionDispatchSerialization(t *testing.T, database *testkit.Database, service *Service, source *clock.Fake,
	create func(bool) dispatchFixture, claimIntent func(string) jobs.Job, completedCycle func(string, time.Time) string,
	arm func(*providerPostBarrier), posts func() int32, drain func()) {
	t.Helper()
	ctx := context.Background()
	for _, first := range []string{"completion", "submission"} {
		t.Run(first+" commits before its concurrent competitor", func(t *testing.T) {
			fixture := create(true)
			oldCycle := completedCycle(fixture.client.ID, source.Now().Add(-48*time.Hour))
			current, err := service.GetReactivationRule(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID)
			if err != nil {
				t.Fatal(err)
			}
			rule, err := service.PutReactivationRule(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID,
				ReactivationInput{Enabled: true, InactiveDays: 1, TemplateID: fixture.intent.TemplateID, ExpectedVersion: &current.Version})
			if err != nil {
				t.Fatal(err)
			}
			if err := pgx.BeginFunc(ctx, service.DB.Pool, func(tx pgx.Tx) error {
				var err error
				fixture.intent, _, err = queueReactivation(ctx, tx, rule, reactivationCandidate{ClientID: fixture.client.ID, CycleID: oldCycle}, source.Now())
				return err
			}); err != nil {
				t.Fatal(err)
			}
			offering, err := (&scheduling.Service{DB: service.DB, Clock: source}).GetAppointment(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID, oldCycle)
			if err != nil {
				t.Fatal(err)
			}
			professional, err := (&catalog.Service{DB: service.DB}).CreateProfessional(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID,
				catalog.ProfessionalInput{Name: "Conclusao concorrente"})
			if err != nil {
				t.Fatal(err)
			}
			schedule := &scheduling.Service{DB: service.DB, Clock: source}
			week := make([]scheduling.WorkingInterval, 0, 7)
			for day := range 7 {
				week = append(week, scheduling.WorkingInterval{Weekday: day, StartMinute: 0, EndMinute: 1440})
			}
			if _, err := schedule.SetWeekly(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, professional.ID,
				scheduling.WeeklyInput{ExpectedVersion: professional.Version, Intervals: week}); err != nil {
				t.Fatal(err)
			}
			command, err := schedule.CreateAppointment(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, rand.Text(),
				scheduling.AppointmentInput{ClientID: fixture.client.ID, ProfessionalID: professional.ID, ServiceID: offering.ServiceID,
					Start: source.Now().Add(time.Minute).Format(time.RFC3339)})
			if err != nil {
				t.Fatal(err)
			}
			var attendance scheduling.Appointment
			if err := json.Unmarshal(command.Body, &attendance); err != nil {
				t.Fatal(err)
			}
			source.Advance(2 * time.Minute)
			fixture.claim = claimIntent(fixture.intent.ID)
			prepared, err := service.PrepareDispatch(ctx, fixture.claim)
			if err != nil || prepared.Disposition != "prepared" {
				t.Fatalf("old cycle was not prepared: %+v %v", prepared, err)
			}
			processing, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			config := service.DB.Pool.Config().Copy()
			config.MaxConns, config.MinConns = 1, 0
			pool, err := pgxpool.NewWithConfig(processing, config)
			if err != nil {
				t.Fatal("cannot create independent completion connection")
			}
			defer pool.Close()
			var completionPID int
			if err := pool.QueryRow(processing, "SELECT pg_backend_pid()").Scan(&completionPID); err != nil {
				t.Fatal(err)
			}
			completion := &scheduling.Service{DB: &store.Store{Pool: pool}, Clock: source}
			complete := func() error {
				_, err := completion.RecordOutcome(processing, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID,
					attendance.ID, rand.Text(), scheduling.OutcomeInput{Status: scheduling.Completed, ExpectedVersion: attendance.Version})
				return err
			}
			waitForBlock := func(blocker int, waiter int) {
				t.Helper()
				for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
					var blocked bool
					if err := service.DB.Pool.QueryRow(processing, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
						WHERE datname=current_database() AND ($1=0 OR pid=$1) AND $2=ANY(pg_blocking_pids(pid)))`,
						waiter, blocker).Scan(&blocked); err != nil {
						t.Fatal(err)
					}
					if blocked {
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
				t.Fatal("expected actual completion/submission lock wait was not observed")
			}
			type outcome struct {
				result SubmissionResult
				err    error
			}
			sent, changed := make(chan outcome, 1), make(chan error, 1)
			before := posts()
			if first == "completion" {
				// Pause the real command's final audit INSERT after it holds the client gate.
				auditGate, err := database.Migrator.Begin(processing)
				if err != nil {
					t.Fatal(err)
				}
				defer auditGate.Rollback(ctx)
				var auditPID int
				if err := auditGate.QueryRow(processing, "SELECT pg_backend_pid()").Scan(&auditPID); err != nil {
					t.Fatal(err)
				}
				if _, err := auditGate.Exec(processing, "LOCK TABLE audit_events IN SHARE MODE"); err != nil {
					t.Fatal(err)
				}
				go func() { changed <- complete() }()
				waitForBlock(auditPID, completionPID)
				go func() {
					result, err := service.SubmitDispatch(processing, fixture.claim, prepared)
					sent <- outcome{result, err}
				}()
				waitForBlock(completionPID, 0)
				if err := auditGate.Commit(processing); err != nil {
					t.Fatal(err)
				}
			} else {
				barrier := &providerPostBarrier{entered: make(chan struct{}), release: make(chan struct{})}
				arm(barrier)
				defer arm(nil)
				var once sync.Once
				release := func() { once.Do(func() { close(barrier.release) }) }
				defer release()
				go func() {
					result, err := service.SubmitDispatch(processing, fixture.claim, prepared)
					sent <- outcome{result, err}
				}()
				select {
				case <-barrier.entered:
				case <-processing.Done():
					t.Fatal("controlled POST did not start")
				}
				go func() { changed <- complete() }()
				var blocked bool
				for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
					if err := service.DB.Pool.QueryRow(processing, `SELECT cardinality(pg_blocking_pids(pid))>0
						FROM pg_stat_activity WHERE pid=$1`, completionPID).Scan(&blocked); err != nil {
						t.Fatal(err)
					}
					if blocked {
						break
					}
					time.Sleep(5 * time.Millisecond)
				}
				if !blocked {
					t.Fatal("completion did not wait for live submission")
				}
				select {
				case err := <-changed:
					t.Fatalf("completion committed before live POST released its gate: %v", err)
				default:
				}
				release()
			}
			var sentResult outcome
			select {
			case sentResult = <-sent:
			case <-processing.Done():
				t.Fatal("concurrent submission did not finish")
			}
			select {
			case err := <-changed:
				if err != nil {
					t.Fatal(err)
				}
			case <-processing.Done():
				t.Fatal("concurrent completion did not finish")
			}
			if first == "completion" {
				if sentResult.err != nil || sentResult.result.State != "rejected" || sentResult.result.Reason != "reactivation_cycle_changed" || posts() != before {
					t.Fatalf("old cycle sent after confirmed completion: %+v posts=%d err=%v", sentResult.result, posts()-before, sentResult.err)
				}
			} else {
				drain()
				if sentResult.err != nil || sentResult.result.State != "accepted" || posts() != before+1 {
					t.Fatalf("already-started original cycle lost acceptance: %+v posts=%d err=%v", sentResult.result, posts()-before, sentResult.err)
				}
			}
			var consumedOld, consumedNew, history int
			if err := service.DB.Pool.QueryRow(ctx, `SELECT
				(SELECT count(*) FROM message_attempts WHERE cycle_appointment_id=$1 AND accepted_at IS NOT NULL),
				(SELECT count(*) FROM message_attempts WHERE cycle_appointment_id=$2 AND accepted_at IS NOT NULL),
				(SELECT count(*) FROM consumptions WHERE appointment_id=$2)`, oldCycle, attendance.ID).
				Scan(&consumedOld, &consumedNew, &history); err != nil || consumedNew != 0 || history != 1 ||
				(first == "completion" && consumedOld != 0) || (first == "submission" && consumedOld != 1) {
				t.Fatalf("concurrency consumed wrong attendance cycle: old=%d new=%d history=%d err=%v", consumedOld, consumedNew, history, err)
			}
		})
	}
}

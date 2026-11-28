package messaging

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/jobs"
	"organizagenda/internal/scheduling"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func testReplyMutationSerialization(t *testing.T, database *testkit.Database, service *Service, source *clock.Fake,
	create func(bool) replyFixture, receive func(replyFixture) string, claim func(string) jobs.Job) {
	t.Helper()
	ctx := context.Background()
	for _, kind := range []string{"client", "destination"} {
		t.Run(kind+" commits while an authenticated reply waits for its locks", func(t *testing.T) {
			fixture := create(true)
			eventID := receive(fixture)
			replyClaim := claim(eventID)
			businessID, ownerID := fixture.dispatch.intent.BusinessID, fixture.dispatch.intent.AuthorizerID
			schedule := &scheduling.Service{DB: service.DB, Clock: source}
			appointment, err := schedule.GetAppointment(ctx, ownerID, businessID, fixture.appointment.ID)
			if err != nil {
				t.Fatal(err)
			}
			var replacement crm.Client
			if kind == "client" {
				replacement, err = (&crm.Service{DB: service.DB}).CreateClient(ctx, ownerID, "", businessID,
					crm.ClientInput{Name: "Nova cliente do horario", Phone: fixture.dispatch.client.Phone})
				if err != nil {
					t.Fatal(err)
				}
				week := make([]scheduling.WorkingInterval, 0, 7)
				for day := range 7 {
					week = append(week, scheduling.WorkingInterval{Weekday: day, StartMinute: 0, EndMinute: 1440})
				}
				if _, err := schedule.SetWeekly(ctx, ownerID, "", businessID, appointment.ProfessionalID,
					scheduling.WeeklyInput{ExpectedVersion: 1, Intervals: week}); err != nil {
					t.Fatal(err)
				}
			}
			processing, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			config := service.DB.Pool.Config().Copy()
			config.MaxConns, config.MinConns = 1, 0
			pool, err := pgxpool.NewWithConfig(processing, config)
			if err != nil {
				t.Fatal("cannot create independent mutation connection")
			}
			defer pool.Close()
			var mutationPID int
			if err := pool.QueryRow(processing, "SELECT pg_backend_pid()").Scan(&mutationPID); err != nil {
				t.Fatal(err)
			}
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
			changed := make(chan error, 1)
			go func() {
				db := &store.Store{Pool: pool}
				if kind == "destination" {
					_, err := (&crm.Service{DB: db}).UpdateClient(processing, ownerID, "", businessID, fixture.dispatch.client.ID,
						crm.ClientUpdate{Phone: new("+5511986665555"), ExpectedVersion: fixture.dispatch.client.Version})
					changed <- err
					return
				}
				_, err := (&scheduling.Service{DB: db, Clock: source}).UpdateAppointment(processing, ownerID, "", businessID,
					appointment.ID, rand.Text(), scheduling.AppointmentUpdate{ExpectedVersion: appointment.Version,
						AppointmentInput: scheduling.AppointmentInput{ClientID: replacement.ID, ProfessionalID: appointment.ProfessionalID,
							ServiceID: appointment.ServiceID, Start: appointment.Start.Format(time.RFC3339)}})
				changed <- err
			}()
			waitForBlock := func(blocker, waiter int) {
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
				t.Fatal("reply/mutation did not exhibit the expected real PostgreSQL lock wait")
			}
			waitForBlock(auditPID, mutationPID)
			type outcome struct {
				result ReplyResult
				err    error
			}
			finished := make(chan outcome, 1)
			go func() {
				result, err := service.ProcessReply(processing, replyClaim)
				finished <- outcome{result, err}
			}()
			waitForBlock(mutationPID, 0)
			select {
			case result := <-finished:
				t.Fatalf("reply settled before the live mutation released its locks: %+v %v", result.result, result.err)
			default:
			}
			if err := auditGate.Commit(processing); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-changed:
				if err != nil {
					t.Fatal(err)
				}
			case <-processing.Done():
				t.Fatal("operational mutation did not finish")
			}
			var result outcome
			select {
			case result = <-finished:
			case <-processing.Done():
				t.Fatal("reply did not finish after mutation commit")
			}
			if kind == "client" && errors.Is(result.err, scheduling.ErrVersionConflict) {
				// The optimistic pre-lock snapshot changed; re-read under the same live job.
				result.result, result.err = service.ProcessReply(processing, replyClaim)
			}
			reason := "destination_changed"
			if kind == "client" {
				reason = "appointment_changed"
			}
			if result.err != nil || result.result.Disposition != "unassociated" || result.result.Reason != reason {
				t.Fatalf("reply used stale %s after lock wait: %+v %v", kind, result.result, result.err)
			}
			current, err := schedule.GetAppointment(ctx, ownerID, businessID, appointment.ID)
			wantClient, wantVersion, wantRevision := appointment.ClientID, int64(1), int64(1)
			if kind == "client" {
				wantClient, wantVersion, wantRevision = replacement.ID, 2, 2
			}
			if err != nil || current.Status != scheduling.Scheduled || current.ClientID != wantClient ||
				current.Version != wantVersion || current.ScheduleRevision != wantRevision {
				t.Fatalf("obsolete reply changed current reservation: %+v %v", current, err)
			}
			var effects int
			if err := service.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE resource_id=$1 AND origin='webhook' AND action='appointment.canceled'",
				appointment.ID).Scan(&effects); err != nil || effects != 0 {
				t.Fatalf("rejected reply retained a domain side effect: %d %v", effects, err)
			}
		})
	}
}

package scheduling

import (
	"context"
	"errors"
	"testing"
	"time"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/locking"
)

func TestWeeklyChangesRevalidateReservationAndVersionAfterIndependentTransactionCommits(t *testing.T) {
	for _, changedVersion := range []bool{false, true} {
		name := "reservation conflict"
		if changedVersion {
			name = "stale professional version"
		}
		t.Run(name, func(t *testing.T) {
			fixture := newPersistenceFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			service := &Service{DB: fixture.DB}
			openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
			version := fixture.Professional.Version + 1
			tx, err := fixture.DB.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(context.Background())
			if err := locking.Professionals(ctx, tx, fixture.First.ID, fixture.Professional.ID); err != nil {
				t.Fatal(err)
			}
			id := httpapi.NewID()
			start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
			if _, err := tx.Exec(ctx, `INSERT INTO appointments
				(id,business_id,professional_id,client_id,service_id,client_name_snapshot,professional_name_snapshot,service_name_snapshot,duration_minutes,start_at,end_at)
				VALUES($1,$2,$3,$4,$5,'Cliente','Profissional','Manicure',30,$6,$7)`,
				id, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, start.Add(30*time.Minute)); err != nil {
				t.Fatal(err)
			}
			if changedVersion {
				if _, err := tx.Exec(ctx, "UPDATE professionals SET version=version+1 WHERE id=$1", fixture.Professional.ID); err != nil {
					t.Fatal(err)
				}
			}
			done := make(chan error, 1)
			go func() {
				_, err := service.SetWeekly(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Professional.ID,
					WeeklyInput{ExpectedVersion: version, Intervals: []WorkingInterval{}})
				done <- err
			}()
			awaitDatabaseBlock(t, ctx, tx, done)
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			err = <-done
			if changedVersion {
				if !errors.Is(err, ErrVersionConflict) {
					t.Fatalf("concurrent professional version was overwritten: %v", err)
				}
				version++
			} else {
				var conflict *AvailabilityConflict
				if !errors.As(err, &conflict) || len(conflict.Appointments) != 1 || conflict.Appointments[0].ID != id {
					t.Fatalf("concurrently committed reservation was not revalidated: %v", err)
				}
			}
			current, err := service.GetWeekly(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Professional.ID)
			if err != nil || current.Version != version || len(current.Intervals) != 7 {
				t.Fatalf("rejected concurrent edit changed availability: %v", err)
			}
			reservation, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, id)
			if err != nil || reservation.Status != Scheduled || reservation.Version != 1 || !reservation.Start.Equal(start) {
				t.Fatalf("rejected availability edit changed reservation: %v", err)
			}
		})
	}
}

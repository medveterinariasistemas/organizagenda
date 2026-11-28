package scheduling

import (
	"context"
	"crypto/rand"
	"testing"
	"time"

	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
)

func TestIndicatorsCountCurrentStatesAndOnlyCompletedOccurrenceInsideLocalHalfOpenPeriod(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	start := time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC)
	end := time.Date(2026, 3, 9, 4, 0, 0, 0, time.UTC)
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.DB.Pool.Exec(ctx, "UPDATE businesses SET timezone=$1 WHERE id=$2", zone.String(), fixture.First.ID); err != nil {
		t.Fatal(err)
	}
	schedule := &Service{DB: fixture.DB, Clock: clock.NewFake(end.Add(48 * time.Hour))}
	clients := &crm.Service{DB: fixture.DB}
	openProfessional(t, fixture, schedule, fixture.Professional.ID, fixture.Professional.Version)
	otherService, err := (&catalog.Service{DB: fixture.DB}).CreateService(ctx, fixture.Owner.ID, "", fixture.First.ID, catalog.ServiceInput{Name: "Pedicure", DurationMinutes: 15})
	if err != nil {
		t.Fatal(err)
	}
	create := func(when time.Time, serviceID string, status Status) {
		t.Helper()
		result, err := schedule.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), AppointmentInput{
			ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: serviceID, Start: when.In(zone).Format(time.RFC3339)})
		if err != nil {
			t.Fatal(err)
		}
		if status != Scheduled {
			appointment := decodeAppointment(t, result)
			if _, err := schedule.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, appointment.ID, rand.Text(), OutcomeInput{Status: status, ExpectedVersion: appointment.Version}); err != nil {
				t.Fatal(err)
			}
		}
	}
	create(start.Add(-15*time.Minute), fixture.Service.ID, Completed)
	create(start, fixture.Service.ID, Scheduled)
	create(start.Add(3*time.Hour), fixture.Service.ID, Confirmed)
	create(start.Add(5*time.Hour), fixture.Service.ID, Completed)
	create(start.Add(6*time.Hour), otherService.ID, Completed)
	create(start.Add(7*time.Hour), fixture.Service.ID, Canceled)
	create(start.Add(9*time.Hour), fixture.Service.ID, NoShow)
	create(end, fixture.Service.ID, Scheduled)
	if _, err := fixture.insert(ctx, fixture.Second.ID, fixture.ForeignProfessional.ID, fixture.ForeignClient.ID, fixture.ForeignService.ID, start, Scheduled); err != nil {
		t.Fatal(err)
	}
	if _, err := (&catalog.Service{DB: fixture.DB}).UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, otherService.ID,
		catalog.ServiceUpdate{Active: new(false), ExpectedVersion: otherService.Version}); err != nil {
		t.Fatal(err)
	}
	indicators, err := clients.Indicators(ctx, fixture.Owner.ID, fixture.First.ID, "2026-03-08", "2026-03-09")
	if err != nil {
		t.Fatal(err)
	}
	if indicators.Timezone != zone.String() || indicators.Counts != (crm.AppointmentCounts{Scheduled: 1, Confirmed: 1, Completed: 2, Canceled: 1, NoShow: 1}) {
		t.Fatalf("indicator included adjacent starts, foreign business, or wrong current states: %+v", indicators)
	}
	if len(indicators.Services) != 2 {
		t.Fatal("completed service grouping omitted historical service or included incomplete appointments")
	}
	for _, item := range indicators.Services {
		if item.Completed != 1 || (item.ServiceID != fixture.Service.ID && item.ServiceID != otherService.ID) || item.ServiceName == "" {
			t.Fatal("consumption indicators counted completion click time or wrong service")
		}
	}
	empty, err := clients.Indicators(ctx, fixture.Owner.ID, fixture.First.ID, "2025-01-01", "2025-01-02")
	if err != nil || empty.Counts != (crm.AppointmentCounts{}) || empty.Services == nil || len(empty.Services) != 0 {
		t.Fatalf("empty period did not expose explicit zero counts: %v", err)
	}
	if _, err := fixture.DB.Pool.Exec(ctx, "UPDATE businesses SET timezone='Pacific/Apia' WHERE id=$1", fixture.First.ID); err != nil {
		t.Fatal(err)
	}
	skipped, err := clients.Indicators(ctx, fixture.Owner.ID, fixture.First.ID, "2011-12-30", "2011-12-31")
	if err != nil || skipped.Counts != (crm.AppointmentCounts{}) || len(skipped.Services) != 0 {
		t.Fatal("nonexistent local date generated indicators")
	}
}

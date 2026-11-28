package scheduling

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"testing"
	"time"

	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
)

func TestAgendaAndConsumptionHistoryUseLocalDatesAndStableOccurrenceOrder(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	now := clock.NewFake(start.Add(72 * time.Hour))
	service := &Service{DB: fixture.DB, Clock: now}
	oldStart := time.Date(2026, 11, 1, 2, 45, 0, 0, time.UTC)
	var completed []Appointment
	for _, input := range []struct {
		professional string
		start        time.Time
	}{
		{fixture.Professional.ID, start}, {fixture.Professional.ID, oldStart}, {fixture.Other.ID, start},
	} {
		id, err := fixture.insert(ctx, fixture.First.ID, input.professional, fixture.Client.ID, fixture.Service.ID, input.start, Scheduled)
		if err != nil {
			t.Fatal(err)
		}
		outcome, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, id, rand.Text(), OutcomeInput{Status: Completed, ExpectedVersion: 1})
		if err != nil {
			t.Fatal(err)
		}
		completed = append(completed, decodeAppointment(t, outcome))
		now.Advance(time.Hour)
	}
	for _, input := range []struct {
		start  time.Time
		status Status
	}{
		{start.Add(time.Hour), Canceled}, {start.Add(2 * time.Hour), NoShow}, {start.Add(3 * time.Hour), Scheduled},
		{time.Date(2026, 11, 1, 2, 30, 0, 0, time.UTC), Scheduled},
		{time.Date(2026, 11, 2, 3, 0, 0, 0, time.UTC), Scheduled},
	} {
		if _, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, input.start, input.status); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fixture.insert(ctx, fixture.Second.ID, fixture.ForeignProfessional.ID, fixture.ForeignClient.ID, fixture.ForeignService.ID, start, Scheduled); err != nil {
		t.Fatal(err)
	}
	query := AgendaQuery{Date: "2026-11-01", Page: httpapi.Page{Limit: 1}}
	var all []Appointment
	for {
		result, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, query)
		if err != nil {
			t.Fatal(err)
		}
		if result.Timezone != "America/Sao_Paulo" {
			t.Fatal("agenda did not identify business timezone")
		}
		all = append(all, result.Items...)
		if result.NextCursor == "" {
			break
		}
		if len(result.Items) != 1 || result.NextCursor != httpapi.Cursor(result.Items[0].ID) {
			t.Fatal("invalid chronological agenda cursor")
		}
		query.Page.AfterID = result.Items[0].ID
	}
	if len(all) != 6 || !all[0].Start.Equal(oldStart) {
		t.Fatalf("local date omitted midnight continuation or included an adjacent day: %d", len(all))
	}
	for i, appointment := range all {
		if appointment.BusinessID != fixture.First.ID || appointment.ClientName == "" || appointment.ServiceName == "" || appointment.ProfessionalName == "" ||
			appointment.Start.Location() != time.UTC {
			t.Fatal("agenda lost safe identifications or business scope")
		}
		if i > 0 && (all[i-1].Start.After(appointment.Start) || (all[i-1].Start.Equal(appointment.Start) && all[i-1].ID >= appointment.ID)) {
			t.Fatal("agenda chronological pagination duplicated or reordered records")
		}
	}
	query.Page = httpapi.Page{Limit: 25}
	query.ProfessionalID = fixture.Other.ID
	filtered, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, query)
	if err != nil || len(filtered.Items) != 1 || filtered.Items[0].ProfessionalID != fixture.Other.ID {
		t.Fatalf("professional filter failed: %v", err)
	}
	query.Page.AfterID = completed[0].ID
	if _, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, query); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("cursor crossed professional context: %v", err)
	}
	page := httpapi.Page{Limit: 1}
	history := []Consumption{}
	for {
		result, err := service.ClientHistory(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Client.ID, page)
		if err != nil {
			t.Fatal(err)
		}
		if result.Timezone != "America/Sao_Paulo" {
			t.Fatal("consumption history lost timezone")
		}
		history = append(history, result.Items...)
		if result.NextCursor == "" {
			break
		}
		page.AfterID = result.Items[0].ID
	}
	slices.SortFunc(completed, func(a, b Appointment) int {
		if result := b.Start.Compare(a.Start); result != 0 {
			return result
		}
		if a.ID > b.ID {
			return -1
		}
		if a.ID < b.ID {
			return 1
		}
		return 0
	})
	if len(history) != 3 {
		t.Fatalf("non-completed appointments counted as consumption: %d", len(history))
	}
	for i, item := range history {
		if item.AppointmentID != completed[i].ID || !item.OccurredAt.Equal(completed[i].Start) ||
			item.ServiceName != fixture.Service.Name || item.ProfessionalName == "" || item.OccurredAt.Location() != time.UTC {
			t.Fatal("history used completion click time, unstable tie ordering, or missing snapshots")
		}
	}
	empty, err := service.ClientHistory(ctx, fixture.Owner.ID, fixture.First.ID, fixture.OtherClient.ID, httpapi.Page{Limit: 25})
	if err != nil || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatal("empty completed history was not explicit")
	}
	if _, err := service.ClientHistory(ctx, fixture.Owner.ID, fixture.First.ID, fixture.ForeignClient.ID, httpapi.Page{Limit: 25}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign client consumption exposed: %v", err)
	}
}

func TestAppointmentChangeHistoryIncludesOriginActorAndVersionsWithoutOtherResources(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &Service{DB: fixture.DB, Clock: clock.Real{}}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	input := AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-11-01T10:00:00-03:00"}
	result, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input)
	if err != nil {
		t.Fatal(err)
	}
	appointment := decodeAppointment(t, result)
	input.Start = "2026-11-01T11:00:00-03:00"
	result, err = service.UpdateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, appointment.ID, rand.Text(), AppointmentUpdate{
		AppointmentInput: input, ExpectedVersion: appointment.Version})
	if err != nil {
		t.Fatal(err)
	}
	appointment = decodeAppointment(t, result)
	if _, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, appointment.ID, rand.Text(), OutcomeInput{Status: Confirmed, ExpectedVersion: appointment.Version}); err != nil {
		t.Fatal(err)
	}
	first, err := service.AppointmentHistory(ctx, fixture.Owner.ID, fixture.First.ID, appointment.ID, httpapi.Page{Limit: 2})
	if err != nil || len(first.Items) != 2 || first.NextCursor == "" {
		t.Fatalf("change-history pagination failed: %v", err)
	}
	if first.Items[0].Action != "appointment.confirmed" || first.Items[1].Action != "appointment.updated" {
		t.Fatal("change history is not newest first")
	}
	for _, event := range first.Items {
		if event.Origin != "account" || event.ActorID != fixture.Owner.ID || event.ActorName == "" || event.PreviousVersion == nil ||
			event.Version == nil || *event.Version != *event.PreviousVersion+1 || event.OccurredAt.Location() != time.UTC {
			t.Fatal("change history omitted origin, actor, time, or versions")
		}
	}
	next, err := service.AppointmentHistory(ctx, fixture.Owner.ID, fixture.First.ID, appointment.ID, httpapi.Page{Limit: 2, AfterID: first.Items[1].ID})
	if err != nil || len(next.Items) != 1 || next.Items[0].Action != "appointment.created" || next.NextCursor != "" {
		t.Fatal("change-history cursor lost creation event")
	}
	if _, err := service.AppointmentHistory(ctx, fixture.Owner.ID, fixture.Second.ID, appointment.ID, httpapi.Page{Limit: 25}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign appointment history exposed: %v", err)
	}
	if _, err := service.AppointmentHistory(ctx, fixture.Owner.ID, fixture.First.ID, appointment.ID, httpapi.Page{Limit: 25, AfterID: httpapi.NewID()}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unknown audit cursor silently accepted: %v", err)
	}
}

func TestAgendaDayCountsUseCivilOverlap(t *testing.T) {
	zone := time.FixedZone("BRT", -3*60*60)
	start := time.Date(2026, 1, 31, 23, 45, 0, 0, zone)
	days, err := countAgendaDays([][2]time.Time{{start.UTC(), start.Add(30 * time.Minute).UTC()}},
		time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), zone)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 2 || days[0].Date != "2026-01-31" || days[0].Count != 1 || days[1].Date != "2026-02-01" || days[1].Count != 1 {
		t.Fatalf("overnight appointment was not counted on both civil days: %+v", days)
	}
}

func TestAgendaMonthAndYearReturnOneScopedRange(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &Service{DB: fixture.DB, Clock: clock.Real{}}
	zone := time.FixedZone("BRT", -3*60*60)
	overnight := time.Date(2026, 1, 31, 23, 45, 0, 0, zone).UTC()
	noon := time.Date(2026, 2, 2, 12, 0, 0, 0, zone).UTC()
	afternoon := time.Date(2026, 2, 2, 15, 0, 0, 0, zone).UTC()
	march := time.Date(2026, 3, 1, 12, 0, 0, 0, zone).UTC()
	for _, start := range []struct {
		professional string
		at           time.Time
	}{
		{fixture.Professional.ID, overnight}, {fixture.Professional.ID, noon},
		{fixture.Other.ID, afternoon}, {fixture.Professional.ID, march},
	} {
		if _, err := fixture.insert(ctx, fixture.First.ID, start.professional, fixture.Client.ID, fixture.Service.ID, start.at, Scheduled); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fixture.insert(ctx, fixture.Second.ID, fixture.ForeignProfessional.ID, fixture.ForeignClient.ID, fixture.ForeignService.ID, noon, Scheduled); err != nil {
		t.Fatal(err)
	}
	february, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, AgendaQuery{Date: "2026-02-15", View: "month", Page: httpapi.Page{Limit: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if february.View != "month" || february.Date != "2026-02-15" || february.From != "2026-02-01" || february.To != "2026-02-28" || february.Timezone != "America/Sao_Paulo" || february.NextCursor != "" || len(february.Items) != 3 {
		t.Fatalf("month range was paginated or clipped: %+v len=%d", february, len(february.Items))
	}
	if !february.Items[0].Start.Equal(overnight) || !february.Items[1].Start.Equal(noon) || february.Items[2].ProfessionalID != fixture.Other.ID || february.Items[2].BusinessID != fixture.First.ID {
		t.Fatal("month range lost overnight overlap, order, or business scope")
	}
	january, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, AgendaQuery{Date: "2026-01-15", View: "month", Page: httpapi.Page{Limit: 25}})
	if err != nil || len(january.Items) != 1 || !january.Items[0].Start.Equal(overnight) {
		t.Fatalf("january lost the overnight continuation: %v %d", err, len(january.Items))
	}
	filtered, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, AgendaQuery{Date: "2026-02-01", View: "month", ProfessionalID: fixture.Other.ID, Page: httpapi.Page{Limit: 25}})
	if err != nil || len(filtered.Items) != 1 || filtered.Items[0].ProfessionalID != fixture.Other.ID {
		t.Fatalf("month professional filter failed: %v", err)
	}
	week, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, AgendaQuery{Date: "2026-02-02", View: "week", Page: httpapi.Page{Limit: 1}})
	if err != nil || week.View != "week" || week.From != "2026-02-02" || week.To != "2026-02-08" || week.NextCursor != "" || len(week.Items) != 2 {
		t.Fatalf("week range was paginated or clipped: %v %+v len=%d", err, week, len(week.Items))
	}
	if !week.Items[0].Start.Equal(noon) || week.Items[1].ProfessionalID != fixture.Other.ID {
		t.Fatal("week range lost monday appointments or professional order")
	}
	previous, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, AgendaQuery{Date: "2026-01-31", View: "week", Page: httpapi.Page{Limit: 25}})
	if err != nil || previous.From != "2026-01-26" || previous.To != "2026-02-01" || len(previous.Items) != 1 || !previous.Items[0].Start.Equal(overnight) {
		t.Fatalf("previous week lost the overnight appointment: %v %+v", err, previous)
	}
	filteredWeek, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, AgendaQuery{Date: "2026-02-04", View: "week", ProfessionalID: fixture.Other.ID, Page: httpapi.Page{Limit: 25}})
	if err != nil || filteredWeek.From != "2026-02-02" || len(filteredWeek.Items) != 1 || filteredWeek.Items[0].ProfessionalID != fixture.Other.ID {
		t.Fatalf("week professional filter failed: %v %+v", err, filteredWeek.Items)
	}
	day, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, AgendaQuery{Date: "2026-02-02", Page: httpapi.Page{Limit: 1}})
	if err != nil || len(day.Items) != 1 || day.NextCursor == "" || day.View != "" || !day.Items[0].Start.Equal(noon) {
		t.Fatalf("day pagination changed: %v cursor=%q len=%d", err, day.NextCursor, len(day.Items))
	}
	if _, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, AgendaQuery{Date: "2026-02-02", View: "year", Page: httpapi.Page{Limit: 25}}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("year view accepted: %v", err)
	}
	if _, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID, AgendaQuery{Date: "2026-02-02", View: "month", Page: httpapi.Page{Limit: 25, AfterID: day.Items[0].ID}}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("month accepted a day cursor: %v", err)
	}
}

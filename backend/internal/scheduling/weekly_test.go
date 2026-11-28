package scheduling

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWeeklyCoverageRespectsGapsRepeatedHoursAndMidnight(t *testing.T) {
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	parse := func(value string) time.Time {
		t.Helper()
		result, err := time.Parse(time.RFC3339, value)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	for _, test := range []struct {
		name       string
		intervals  []WorkingInterval
		start, end string
		want       bool
	}{
		{"missing hour does not open earlier time", []WorkingInterval{{0, 120, 180}}, "2026-03-08T06:00:00Z", "2026-03-08T06:30:00Z", false},
		{"spring gap does not interrupt actual working time", []WorkingInterval{{0, 90, 210}}, "2026-03-08T06:45:00Z", "2026-03-08T07:15:00Z", true},
		{"repeated hour remains fully covered", []WorkingInterval{{0, 60, 120}}, "2026-11-01T05:30:00Z", "2026-11-01T06:30:00Z", true},
		{"repeated closed minutes are not skipped", []WorkingInterval{{0, 90, 150}}, "2026-11-01T05:45:00Z", "2026-11-01T06:45:00Z", false},
		{"adjacent midnight intervals form continuous work", []WorkingInterval{{0, 0, 30}, {6, 1410, 1440}}, "2026-11-01T03:45:00Z", "2026-11-01T04:15:00Z", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			intervals, err := normalizeWeek(test.intervals)
			if err != nil {
				t.Fatal(err)
			}
			if got := coversWeek(intervals, newYork, parse(test.start), parse(test.end)); got != test.want {
				t.Fatalf("coverage=%v want=%v", got, test.want)
			}
		})
	}
	intervals := []WorkingInterval{{0, 0, 120}, {0, 180, 1440}}
	for weekday := 1; weekday <= 6; weekday++ {
		intervals = append(intervals, WorkingInterval{weekday, 0, 1440})
	}
	start, end := parse("2026-03-01T08:00:00Z"), parse("2026-03-15T06:00:00Z")
	if !coversWeek(intervals, newYork, start, end) || coversWeek(intervals, newYork, start, end.Add(time.Minute)) {
		t.Fatal("spring-skipped weekly closure lost the following week's boundary")
	}
	allWeek := []WorkingInterval{}
	for weekday := range 7 {
		allWeek = append(allWeek, WorkingInterval{weekday, 0, 1440})
	}
	if !coversWeek(allWeek, newYork, start, time.Date(7000, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal("continuous weekly working time imposed an arbitrary duration cap")
	}
	kathmandu, err := time.LoadLocation("Asia/Kathmandu")
	if err != nil {
		t.Fatal(err)
	}
	historical := time.Date(1900, 1, 2, 0, 15, 0, 0, kathmandu)
	if !coversWeek([]WorkingInterval{{int(historical.Weekday()), 0, 60}}, kathmandu, historical, historical.Add(30*time.Minute)) {
		t.Fatal("historical second-granularity zone offset lost working minutes")
	}
}

func TestWeeklyChangesRejectAndIdentifyExistingReservationConflicts(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &Service{DB: fixture.DB}
	original, err := service.SetWeekly(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Professional.ID,
		WeeklyInput{ExpectedVersion: fixture.Professional.Version, Intervals: []WorkingInterval{{0, 540, 1080}}})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	id, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, Scheduled)
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.SetWeekly(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Professional.ID,
		WeeklyInput{ExpectedVersion: original.Version, Intervals: []WorkingInterval{{0, 660, 1080}}})
	var conflict *AvailabilityConflict
	if !errors.As(err, &conflict) || len(conflict.Appointments) != 1 || conflict.Appointments[0].ID != id || !conflict.Appointments[0].Start.Equal(start) {
		t.Fatalf("conflicting reservation was not identified: %v", err)
	}
	current, err := service.GetWeekly(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Professional.ID)
	if err != nil || current.Version != original.Version || len(current.Intervals) != 1 || current.Intervals[0].StartMinute != 540 {
		t.Fatalf("rejected weekly edit changed persisted data: %v", err)
	}
	if _, err := service.SetWeekly(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Professional.ID,
		WeeklyInput{ExpectedVersion: fixture.Professional.Version, Intervals: []WorkingInterval{}}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale weekly configuration accepted: %v", err)
	}
	if _, err := fixture.DB.Pool.Exec(ctx, "UPDATE appointments SET status='canceled' WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	cleared, err := service.SetWeekly(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Professional.ID,
		WeeklyInput{ExpectedVersion: original.Version, Intervals: []WorkingInterval{}})
	if err != nil || len(cleared.Intervals) != 0 || cleared.Version != original.Version+1 {
		t.Fatalf("cancelled reservation blocked availability update: %v", err)
	}
}

func TestWorkingIntervalsRejectInvalidAndOverlappingValues(t *testing.T) {
	for _, intervals := range [][]WorkingInterval{
		nil, {{0, 600, 600}}, {{0, 600, 500}}, {{7, 0, 60}}, {{0, -1, 60}}, {{0, 0, 1441}}, {{1, 540, 720}, {1, 600, 780}},
	} {
		if _, err := normalizeWeek(intervals); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("invalid weekly intervals accepted: %v", err)
		}
	}
	if intervals, err := normalizeWeek([]WorkingInterval{}); err != nil || intervals == nil {
		t.Fatal("explicitly empty weekly configuration was not retained")
	}
}

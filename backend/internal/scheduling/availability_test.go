package scheduling

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"organizagenda/internal/catalog"
)

func TestLocalCalendarDaysRespectSkippedAndRepeatedMidnights(t *testing.T) {
	for _, test := range []struct {
		zone, date string
		hours      int
	}{
		{"America/New_York", "2026-03-08", 23},
		{"America/New_York", "2026-11-01", 25},
		{"America/Sao_Paulo", "2018-11-04", 23},
		{"America/Havana", "2020-11-01", 25},
		{"Pacific/Apia", "2011-12-30", 0},
	} {
		t.Run(test.zone+"/"+test.date, func(t *testing.T) {
			zone, err := time.LoadLocation(test.zone)
			if err != nil {
				t.Fatal(err)
			}
			date, err := time.Parse("2006-01-02", test.date)
			if err != nil {
				t.Fatal(err)
			}
			windows, err := civilDay(date, zone)
			if err != nil {
				t.Fatal(err)
			}
			var total time.Duration
			for _, window := range windows {
				total += window.End.Sub(window.Start)
				if window.Start.In(zone).Format("2006-01-02") != test.date ||
					window.End.Add(-time.Microsecond).In(zone).Format("2006-01-02") != test.date {
					t.Fatal("local date projection leaked into an adjacent date")
				}
			}
			if total != time.Duration(test.hours)*time.Hour {
				t.Fatalf("day length=%v want=%dh", total, test.hours)
			}
		})
	}
}

func TestAvailableStartsFitAcrossMidnightAndBothRepeatedHours(t *testing.T) {
	for _, test := range []struct {
		name, date  string
		week        []WorkingInterval
		duration    int32
		start, last string
	}{
		{"repeated hour supports elapsed ninety minutes", "2026-11-01", []WorkingInterval{{0, 60, 120}}, 90, "2026-11-01T05:00:00Z", "2026-11-01T05:30:00Z"},
		{"missing hour is not offered", "2026-03-08", []WorkingInterval{{0, 120, 180}}, 30, "", ""},
		{"adjacent days support overnight appointments", "2026-11-01", []WorkingInterval{{0, 1380, 1440}, {1, 0, 60}}, 90, "2026-11-02T04:00:00Z", "2026-11-02T04:30:00Z"},
	} {
		t.Run(test.name, func(t *testing.T) {
			zone, err := time.LoadLocation("America/New_York")
			if err != nil {
				t.Fatal(err)
			}
			date, err := time.Parse("2006-01-02", test.date)
			if err != nil {
				t.Fatal(err)
			}
			days, err := civilDay(date, zone)
			if err != nil {
				t.Fatal(err)
			}
			working, err := workingWindows(test.week, zone, days[0].Start, addMinutes(days[len(days)-1].End, test.duration), days[len(days)-1].End)
			if err != nil {
				t.Fatal(err)
			}
			intervals := fitIntervals(working, days, test.duration)
			if test.start == "" {
				if len(intervals) != 0 {
					t.Fatal("nonexistent working hour offered")
				}
				return
			}
			if len(intervals) != 1 || intervals[0].Start.Format(time.RFC3339) != test.start || intervals[0].LatestStart.Format(time.RFC3339) != test.last {
				t.Fatalf("incorrect feasible starts: %+v", intervals)
			}
			for _, start := range []time.Time{intervals[0].Start, intervals[0].LatestStart} {
				if !coversWeek(test.week, zone, start, addMinutes(start, test.duration)) {
					t.Fatal("offered start does not fit the working week")
				}
			}
		})
	}
}

func TestMinuteArithmeticDoesNotOverflowForLargeCatalogDurations(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	end := addMinutes(start, math.MaxInt32)
	if end.Year() < 6000 || !addMinutes(end, -math.MaxInt32).Equal(start) {
		t.Fatal("large duration overflowed elapsed-minute arithmetic")
	}
	allWeek := []WorkingInterval{}
	for day := range 7 {
		allWeek = append(allWeek, WorkingInterval{day, 0, 1440})
	}
	windows, err := workingWindows(allWeek, time.UTC, start, end, start.Add(24*time.Hour))
	if err != nil || len(windows) != 1 || !windows[0].End.Equal(end) {
		t.Fatal("continuous availability scanned or truncated a large duration")
	}
}

func TestSkippedWeeklyClosureCanAllowMoreThanAWeekOfContinuousAvailability(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	days, err := civilDay(date, zone)
	if err != nil {
		t.Fatal(err)
	}
	week := []WorkingInterval{{0, 0, 120}, {0, 180, 1440}}
	for day := 1; day <= 6; day++ {
		week = append(week, WorkingInterval{day, 0, 1440})
	}
	duration := int32((13*24 + 22) * 60)
	windows, err := workingWindows(week, zone, days[0].Start, addMinutes(days[0].End, duration), days[0].End)
	if err != nil {
		t.Fatal(err)
	}
	intervals := fitIntervals(windows, days, duration)
	if len(intervals) != 1 || intervals[0].Start.Format(time.RFC3339) != "2026-03-01T08:00:00Z" ||
		!intervals[0].Start.Equal(intervals[0].LatestStart) {
		t.Fatalf("continuous availability incorrectly capped at a week: %+v", intervals)
	}
}

func TestAvailabilitySubtractsReservationsAndIndependentBlocksForFullServiceDuration(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &Service{DB: fixture.DB}
	if _, err := service.SetWeekly(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Professional.ID,
		WeeklyInput{ExpectedVersion: fixture.Professional.Version, Intervals: []WorkingInterval{{0, 540, 1020}}}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	id, err := fixture.insert(ctx, fixture.First.ID, fixture.Professional.ID, fixture.Client.ID, fixture.Service.ID, start, Scheduled)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.insert(ctx, fixture.First.ID, fixture.Other.ID, fixture.OtherClient.ID, fixture.Service.ID, start.Add(-time.Hour), Scheduled); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := service.CreateBlock(ctx, fixture.Owner.ID, "", fixture.First.ID, BlockInput{
			ProfessionalID: fixture.Professional.ID, Start: start.Add(2 * time.Hour), End: start.Add(3 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	query := AvailabilityQuery{Date: "2026-11-01", ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID}
	result, err := service.GetAvailability(ctx, fixture.Owner.ID, fixture.First.ID, query)
	if err != nil {
		t.Fatal(err)
	}
	if result.Timezone != "America/Sao_Paulo" || result.DurationMinutes != 30 || len(result.Intervals) != 3 ||
		!result.Intervals[0].Start.Equal(start.Add(-time.Hour)) ||
		!result.Intervals[0].LatestStart.Equal(start.Add(-30*time.Minute)) ||
		!result.Intervals[1].Start.Equal(start.Add(30*time.Minute)) ||
		!result.Intervals[2].Start.Equal(start.Add(3*time.Hour)) {
		t.Fatalf("incorrect scoped available intervals: %+v", result)
	}
	query.ExcludeAppointmentID = id
	without, err := service.GetAvailability(ctx, fixture.Owner.ID, fixture.First.ID, query)
	if err != nil || len(without.Intervals) != 2 {
		t.Fatalf("rescheduling query failed to exclude its own reservation: %v", err)
	}
	query.ExcludeAppointmentID = ""
	if _, err := (&catalog.Service{DB: fixture.DB}).UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID,
		catalog.ServiceUpdate{DurationMinutes: new(int32(90)), ExpectedVersion: fixture.Service.Version}); err != nil {
		t.Fatal(err)
	}
	longer, err := service.GetAvailability(ctx, fixture.Owner.ID, fixture.First.ID, query)
	if err != nil || len(longer.Intervals) != 2 || !longer.Intervals[0].Start.Equal(longer.Intervals[0].LatestStart) {
		t.Fatalf("availability offered a shorter-than-service interval: %+v, %v", longer, err)
	}
	for _, availability := range []Availability{result, longer} {
		for _, interval := range availability.Intervals {
			for _, candidate := range []time.Time{interval.Start, interval.LatestStart} {
				end := addMinutes(candidate, availability.DurationMinutes)
				if candidate.Before(interval.Start) || candidate.After(interval.LatestStart) || end.After(interval.End) ||
					(candidate.Before(start.Add(30*time.Minute)) && end.After(start)) ||
					(candidate.Before(start.Add(3*time.Hour)) && end.After(start.Add(2*time.Hour))) {
					t.Fatal("offered boundary start does not fit full service outside reservation and dated blocks")
				}
			}
		}
	}
	query.ExcludeAppointmentID = id
	retained, err := service.GetAvailability(ctx, fixture.Owner.ID, fixture.First.ID, query)
	if err != nil || retained.DurationMinutes != 30 || retained.Intervals[0].LatestStart.Hour() != 14 || retained.Intervals[0].LatestStart.Minute() != 30 {
		t.Fatal("rescheduling availability used changed catalog duration instead of the reservation snapshot")
	}
	query.ExcludeAppointmentID = ""
	query.ProfessionalID = fixture.ForeignProfessional.ID
	if _, err := service.GetAvailability(ctx, fixture.Owner.ID, fixture.First.ID, query); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign professional availability exposed: %v", err)
	}
	query.ProfessionalID = fixture.Professional.ID
	query.ServiceID = fixture.ForeignService.ID
	if _, err := service.GetAvailability(ctx, fixture.Owner.ID, fixture.First.ID, query); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign service selected: %v", err)
	}
}

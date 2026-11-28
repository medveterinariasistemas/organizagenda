package calendar

import (
	"testing"
	"time"
)

func TestCivilDatePeriodsPreserveElapsedBoundariesAcrossOffsetChanges(t *testing.T) {
	for _, test := range []struct{ zone, from, to, start, end string }{
		{"America/New_York", "2026-03-07", "2026-03-10", "2026-03-07T05:00:00Z", "2026-03-10T04:00:00Z"},
		{"America/New_York", "2026-10-31", "2026-11-03", "2026-10-31T04:00:00Z", "2026-11-03T05:00:00Z"},
		{"Pacific/Apia", "2011-12-29", "2011-12-31", "2011-12-29T10:00:00Z", "2011-12-30T10:00:00Z"},
		{"Pacific/Apia", "2011-12-30", "2011-12-31", "", ""},
	} {
		t.Run(test.zone+"/"+test.from, func(t *testing.T) {
			zone, err := time.LoadLocation(test.zone)
			if err != nil {
				t.Fatal(err)
			}
			from, err := time.Parse("2006-01-02", test.from)
			if err != nil {
				t.Fatal(err)
			}
			to, err := time.Parse("2006-01-02", test.to)
			if err != nil {
				t.Fatal(err)
			}
			periods, err := DatePeriods(from, to, zone)
			if err != nil {
				t.Fatal(err)
			}
			if test.start == "" {
				if len(periods) != 0 {
					t.Fatal("skipped civil date invented elapsed time")
				}
				return
			}
			if len(periods) != 1 || periods[0].Start.Format(time.RFC3339) != test.start || periods[0].End.Format(time.RFC3339) != test.end {
				t.Fatalf("incorrect local date boundary projection: %+v", periods)
			}
		})
	}
}

func TestCivilDatePeriodsRejectInvalidRangesAndMissingZones(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := DatePeriods(start, start, time.UTC); err == nil {
		t.Fatal("empty date range accepted")
	}
	if _, err := DatePeriods(start, start.Add(24*time.Hour), nil); err == nil {
		t.Fatal("missing zone accepted")
	}
	if _, err := OffsetPeriodEnd(start, start, time.UTC); err == nil {
		t.Fatal("nonadvancing offset period accepted")
	}
}

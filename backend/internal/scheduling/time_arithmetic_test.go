package scheduling

import (
	"math"
	"reflect"
	"testing"
	"time"
)

func TestElapsedMinuteArithmeticRetainsExactSecondsAcrossDSTAndIntegerExtremes(t *testing.T) {
	zone, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"2026-03-08T01:30:00-05:00", "2026-11-01T01:30:00-04:00", "2028-02-28T23:59:00-05:00"} {
		start, err := time.Parse(time.RFC3339, value)
		if err != nil {
			t.Fatal(err)
		}
		start = start.In(zone)
		for _, minutes := range []int32{math.MinInt32, -1441, -1, 0, 1, 60, 90, 1441, math.MaxInt32} {
			end := addMinutes(start, minutes)
			if end.Unix()-start.Unix() != int64(minutes)*60 || end.Nanosecond() != start.Nanosecond() {
				t.Fatalf("duration %d from %s did not represent exact elapsed minutes", minutes, value)
			}
		}
	}
}

func TestHalfOpenSubtractionAndDurationFitPreserveAdjacentMidnightBoundaries(t *testing.T) {
	start := time.Date(2026, 11, 1, 23, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	free := []timeWindow{{Start: start, End: end}}
	day := []timeWindow{{Start: start.Add(-23 * time.Hour), End: end}}
	for _, test := range []struct {
		name string
		busy []timeWindow
		want []timeWindow
	}{
		{"adjacent on both sides", []timeWindow{{Start: start.Add(-time.Hour), End: start}, {Start: end, End: end.Add(time.Hour)}}, free},
		{"fully occupied", free, []timeWindow{}},
		{"overlap at beginning", []timeWindow{{Start: start.Add(-time.Hour), End: start.Add(30 * time.Minute)}},
			[]timeWindow{{Start: start.Add(30 * time.Minute), End: end}}},
		{"overlap at end", []timeWindow{{Start: start.Add(30 * time.Minute), End: end.Add(time.Hour)}},
			[]timeWindow{{Start: start, End: start.Add(30 * time.Minute)}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			actual := subtractWindows(free, test.busy)
			if !reflect.DeepEqual(actual, test.want) {
				t.Fatalf("half-open subtraction=%v want=%v", actual, test.want)
			}
			for _, duration := range []int32{30, 60} {
				fitted := fitIntervals(actual, day, duration)
				for _, interval := range fitted {
					if interval.Start.Before(start) || !interval.LatestStart.Before(end) ||
						addMinutes(interval.LatestStart, duration).After(interval.End) {
						t.Fatalf("offered start violated duration or civil day: %+v", interval)
					}
				}
				want := len(actual)
				if len(actual) == 1 && actual[0].End.Sub(actual[0].Start) < time.Duration(duration)*time.Minute {
					want = 0
				}
				if len(fitted) != want {
					t.Fatalf("duration=%d offered=%d want=%d", duration, len(fitted), want)
				}
			}
		})
	}
	short := []timeWindow{{Start: start, End: start.Add(30*time.Minute - time.Microsecond)}}
	if got := fitIntervals(short, day, 30); len(got) != 0 {
		t.Fatal("interval shorter by one microsecond accepted a full-duration service")
	}
	if got := fitIntervals(free, day, 60); len(got) != 1 || !got[0].Start.Equal(start) || !got[0].LatestStart.Equal(start) {
		t.Fatal("exact duration ending at midnight did not retain its sole feasible start")
	}
}

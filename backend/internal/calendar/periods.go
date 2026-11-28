package calendar

import (
	"fmt"
	"time"
)

type Period struct{ Start, End time.Time }

func OffsetPeriodEnd(cursor, limit time.Time, zone *time.Location) (time.Time, error) {
	if zone == nil {
		return time.Time{}, fmt.Errorf("timezone is not configured")
	}
	_, end := cursor.In(zone).ZoneBounds()
	if end.IsZero() || end.After(limit) {
		end = limit
	}
	if !end.After(cursor) {
		return time.Time{}, fmt.Errorf("timezone period does not advance")
	}
	return end, nil
}

// DatePeriods projects [from,to) civil dates through actual offset periods.
// IANA offsets are within one day of UTC; skipped or repeated dates remain exact.
func DatePeriods(from, to time.Time, zone *time.Location) ([]Period, error) {
	from = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	to = time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
	if zone == nil || !from.Before(to) {
		return nil, fmt.Errorf("invalid local date period")
	}
	limit := to.Add(24 * time.Hour)
	result := []Period{}
	for cursor := from.Add(-24 * time.Hour); cursor.Before(limit); {
		end, err := OffsetPeriodEnd(cursor, limit, zone)
		if err != nil {
			return nil, err
		}
		_, offset := cursor.In(zone).Zone()
		fixed := time.FixedZone("", offset)
		start := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, fixed)
		stop := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, fixed)
		if cursor.After(start) {
			start = cursor
		}
		if end.Before(stop) {
			stop = end
		}
		if start.Before(stop) {
			next := Period{Start: start.UTC(), End: stop.UTC()}
			if len(result) > 0 && !next.Start.After(result[len(result)-1].End) {
				if next.End.After(result[len(result)-1].End) {
					result[len(result)-1].End = next.End
				}
			} else {
				result = append(result, next)
			}
		}
		cursor = end
	}
	return result, nil
}

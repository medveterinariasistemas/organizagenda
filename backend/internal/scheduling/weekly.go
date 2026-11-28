package scheduling

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
)

var (
	ErrInvalidInput    = errors.New("invalid scheduling input")
	ErrNotFound        = errors.New("scheduling record not found")
	ErrVersionConflict = errors.New("scheduling record changed")
)

type Service struct {
	DB    *store.Store
	Clock clock.Clock
}

type WorkingInterval struct {
	Weekday     int `json:"weekday"`
	StartMinute int `json:"start_minute"`
	EndMinute   int `json:"end_minute"`
}

type WeeklyInput struct {
	ExpectedVersion int64             `json:"expected_version"`
	Intervals       []WorkingInterval `json:"intervals"`
}

type WeeklyAvailability struct {
	ProfessionalID string            `json:"professional_id"`
	Timezone       string            `json:"timezone"`
	Version        int64             `json:"version"`
	Intervals      []WorkingInterval `json:"intervals"`
}

type AppointmentConflict struct {
	ID    string
	Start time.Time
	End   time.Time
}

func scanAppointmentConflict(row pgx.CollectableRow) (AppointmentConflict, error) {
	var appointment AppointmentConflict
	err := row.Scan(&appointment.ID, &appointment.Start, &appointment.End)
	appointment.Start, appointment.End = appointment.Start.UTC(), appointment.End.UTC()
	return appointment, err
}

type AvailabilityConflict struct {
	Appointments []AppointmentConflict
}

func (*AvailabilityConflict) Error() string {
	return "availability change conflicts with active appointments"
}

func normalizeWeek(intervals []WorkingInterval) ([]WorkingInterval, error) {
	if intervals == nil {
		return nil, ErrInvalidInput
	}
	for _, interval := range intervals {
		if interval.Weekday < 0 || interval.Weekday > 6 || interval.StartMinute < 0 || interval.StartMinute > 1439 ||
			interval.EndMinute < 1 || interval.EndMinute > 1440 || interval.StartMinute >= interval.EndMinute {
			return nil, ErrInvalidInput
		}
	}
	intervals = slices.Clone(intervals)
	slices.SortFunc(intervals, func(a, b WorkingInterval) int {
		if a.Weekday != b.Weekday {
			return a.Weekday - b.Weekday
		}
		return a.StartMinute - b.StartMinute
	})
	for i, interval := range intervals {
		if i > 0 && intervals[i-1].Weekday == interval.Weekday && intervals[i-1].EndMinute > interval.StartMinute {
			return nil, ErrInvalidInput
		}
	}
	return intervals, nil
}

func fullWeek(intervals []WorkingInterval) bool {
	for weekday := range 7 {
		cursor := 0
		for _, interval := range intervals {
			if interval.Weekday != weekday {
				continue
			}
			if interval.StartMinute != cursor {
				return false
			}
			cursor = interval.EndMinute
		}
		if cursor != 1440 {
			return false
		}
	}
	return true
}

// Constant-offset zone periods avoid inventing spring-gap hours or losing
// either occurrence of a repeated local time.
func coversWeek(intervals []WorkingInterval, zone *time.Location, start, end time.Time) bool {
	if !start.Before(end) {
		return false
	}
	if fullWeek(intervals) {
		return true
	}
	for cursor := start; cursor.Before(end); {
		local := cursor.In(zone)
		_, periodEnd := local.ZoneBounds()
		if periodEnd.IsZero() || periodEnd.After(end) {
			periodEnd = end
		}
		if !periodEnd.After(cursor) || periodEnd.Sub(cursor) >= 7*24*time.Hour {
			return false
		}
		_, offset := local.Zone()
		fixed := time.FixedZone("", offset)
		local = cursor.In(fixed)
		day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, fixed)
		for day.Before(periodEnd) && cursor.Before(periodEnd) {
			for _, interval := range intervals {
				if interval.Weekday != int(day.Weekday()) {
					continue
				}
				windowStart := day.Add(time.Duration(interval.StartMinute) * time.Minute)
				windowEnd := day.Add(time.Duration(interval.EndMinute) * time.Minute)
				if !windowEnd.After(cursor) {
					continue
				}
				if windowStart.After(cursor) {
					return false
				}
				if windowEnd.After(cursor) {
					cursor = windowEnd
				}
				if !cursor.Before(periodEnd) {
					break
				}
			}
			if cursor.Before(day.Add(24*time.Hour)) && cursor.Before(periodEnd) {
				return false
			}
			day = day.AddDate(0, 0, 1)
		}
		if cursor.Before(periodEnd) {
			return false
		}
		cursor = periodEnd
	}
	return true
}

func (s *Service) GetWeekly(ctx context.Context, accountID, businessID, professionalID string) (WeeklyAvailability, error) {
	if !httpapi.ValidID(professionalID) {
		return WeeklyAvailability{}, ErrNotFound
	}
	result := WeeklyAvailability{ProfessionalID: professionalID, Intervals: []WorkingInterval{}}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT p.version,b.timezone FROM professionals p JOIN businesses b ON b.id=p.business_id
			WHERE p.business_id=$1 AND p.id=$2 FOR SHARE OF p`, businessID, professionalID).Scan(&result.Version, &result.Timezone)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		result.Intervals, err = loadWorkingIntervals(ctx, tx, businessID, professionalID)
		return err
	})
	if err != nil {
		return WeeklyAvailability{}, err
	}
	return result, nil
}

func (s *Service) SetWeekly(ctx context.Context, accountID, requestID, businessID, professionalID string, input WeeklyInput) (WeeklyAvailability, error) {
	intervals, err := normalizeWeek(input.Intervals)
	if err != nil || input.ExpectedVersion <= 0 || !httpapi.ValidID(professionalID) {
		return WeeklyAvailability{}, ErrInvalidInput
	}
	result := WeeklyAvailability{ProfessionalID: professionalID, Intervals: intervals}
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		if err := locking.Professionals(ctx, tx, businessID, professionalID); err != nil {
			if errors.Is(err, locking.ErrNotFound) {
				return nil, ErrNotFound
			}
			return nil, err
		}
		if err := tx.QueryRow(ctx, `SELECT p.version,b.timezone FROM professionals p JOIN businesses b ON b.id=p.business_id
			WHERE p.business_id=$1 AND p.id=$2`, businessID, professionalID).Scan(&result.Version, &result.Timezone); err != nil {
			return nil, err
		}
		if result.Version != input.ExpectedVersion {
			return nil, ErrVersionConflict
		}
		zone, err := time.LoadLocation(result.Timezone)
		if err != nil {
			return nil, err
		}
		rows, err := tx.Query(ctx, `SELECT id::text,start_at,end_at FROM appointments WHERE business_id=$1 AND professional_id=$2
			AND status IN ('scheduled','confirmed') ORDER BY start_at,id`, businessID, professionalID)
		if err != nil {
			return nil, err
		}
		appointments, err := pgx.CollectRows(rows, scanAppointmentConflict)
		if err != nil {
			return nil, err
		}
		conflicts := &AvailabilityConflict{}
		for _, appointment := range appointments {
			if !coversWeek(intervals, zone, appointment.Start, appointment.End) {
				conflicts.Appointments = append(conflicts.Appointments, appointment)
			}
		}
		if len(conflicts.Appointments) != 0 {
			return nil, conflicts
		}
		if _, err := tx.Exec(ctx, "DELETE FROM working_intervals WHERE business_id=$1 AND professional_id=$2", businessID, professionalID); err != nil {
			return nil, err
		}
		for _, interval := range intervals {
			if _, err := tx.Exec(ctx, `INSERT INTO working_intervals(id,business_id,professional_id,weekday,start_minute,end_minute)
				VALUES($1,$2,$3,$4,$5,$6)`, httpapi.NewID(), businessID, professionalID,
				interval.Weekday, interval.StartMinute, interval.EndMinute); err != nil {
				return nil, err
			}
		}
		if err := tx.QueryRow(ctx, "UPDATE professionals SET version=version+1 WHERE business_id=$1 AND id=$2 RETURNING version",
			businessID, professionalID).Scan(&result.Version); err != nil {
			return nil, err
		}
		return []store.AuditEvent{{
			ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceID: professionalID,
			ResourceType: "professional", Action: "availability.weekly_updated", PreviousVersion: &input.ExpectedVersion,
			Version: &result.Version, RequestID: requestID,
		}}, nil
	})
	if err != nil {
		return WeeklyAvailability{}, err
	}
	return result, nil
}

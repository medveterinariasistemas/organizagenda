package scheduling

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/calendar"
	"organizagenda/internal/httpapi"
)

type AvailabilityQuery struct {
	Date                 string
	ProfessionalID       string
	ServiceID            string
	ExcludeAppointmentID string
}

type AvailableInterval struct {
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	LatestStart time.Time `json:"latest_start"`
}

type Availability struct {
	Date            string              `json:"date"`
	Timezone        string              `json:"timezone"`
	ProfessionalID  string              `json:"professional_id"`
	ServiceID       string              `json:"service_id"`
	DurationMinutes int32               `json:"duration_minutes"`
	Intervals       []AvailableInterval `json:"intervals"`
}

type timeWindow = calendar.Period

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// UTC calendar days retain elapsed minutes without overflowing time.Duration.
func addMinutes(instant time.Time, minutes int32) time.Time {
	return instant.UTC().AddDate(0, 0, int(minutes/1440)).Add(time.Duration(minutes%1440) * time.Minute)
}

func appendWindow(windows []timeWindow, next timeWindow) []timeWindow {
	if !next.Start.Before(next.End) {
		return windows
	}
	if len(windows) > 0 && !next.Start.After(windows[len(windows)-1].End) {
		windows[len(windows)-1].End = later(windows[len(windows)-1].End, next.End)
		return windows
	}
	return append(windows, next)
}

func civilDay(date time.Time, zone *time.Location) ([]timeWindow, error) {
	return calendar.DatePeriods(date, date.AddDate(0, 0, 1), zone)
}

func workingWindows(intervals []WorkingInterval, zone *time.Location, from, horizon, startLimit time.Time) ([]timeWindow, error) {
	if fullWeek(intervals) {
		return []timeWindow{{Start: from, End: horizon}}, nil
	}
	windows := []timeWindow{}
	if len(intervals) == 0 {
		return windows, nil
	}
	for cursor := from; cursor.Before(horizon); {
		end, err := calendar.OffsetPeriodEnd(cursor, horizon, zone)
		if err != nil {
			return nil, err
		}
		local := cursor.In(zone)
		_, offset := local.Zone()
		day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.FixedZone("", offset))
		for day.Before(end) {
			for _, interval := range intervals {
				if interval.Weekday != int(day.Weekday()) {
					continue
				}
				next := timeWindow{
					Start: later(cursor, day.Add(time.Duration(interval.StartMinute)*time.Minute)).UTC(),
					End:   earlier(end, day.Add(time.Duration(interval.EndMinute)*time.Minute)).UTC(),
				}
				if !next.Start.Before(next.End) {
					continue
				}
				if !next.Start.Before(startLimit) && (len(windows) == 0 || next.Start.After(windows[len(windows)-1].End)) {
					return windows, nil
				}
				windows = appendWindow(windows, next)
			}
			day = day.AddDate(0, 0, 1)
		}
		cursor = end
	}
	return windows, nil
}

func subtractWindows(working, busy []timeWindow) []timeWindow {
	result := []timeWindow{}
	index := 0
	for _, window := range working {
		cursor := window.Start
		for index < len(busy) && !busy[index].End.After(cursor) {
			index++
		}
		for i := index; i < len(busy) && busy[i].Start.Before(window.End); i++ {
			if cursor.Before(busy[i].Start) {
				result = append(result, timeWindow{Start: cursor, End: earlier(window.End, busy[i].Start)})
			}
			cursor = later(cursor, busy[i].End)
			if !cursor.Before(window.End) {
				break
			}
		}
		if cursor.Before(window.End) {
			result = append(result, timeWindow{Start: cursor, End: window.End})
		}
	}
	return result
}

func fitIntervals(free, days []timeWindow, duration int32) []AvailableInterval {
	result := []AvailableInterval{}
	for _, window := range free {
		latest := addMinutes(window.End, -duration)
		for _, day := range days {
			start := later(window.Start, day.Start)
			last := earlier(latest, day.End.Add(-time.Microsecond))
			if !start.After(last) {
				result = append(result, AvailableInterval{Start: start.UTC(), End: window.End.UTC(), LatestStart: last.UTC()})
			}
		}
	}
	return result
}

func loadWorkingIntervals(ctx context.Context, tx pgx.Tx, businessID, professionalID string) ([]WorkingInterval, error) {
	rows, err := tx.Query(ctx, `SELECT weekday,start_minute,end_minute FROM working_intervals
		WHERE business_id=$1 AND professional_id=$2 ORDER BY weekday,start_minute`, businessID, professionalID)
	if err != nil {
		return nil, err
	}
	intervals, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (WorkingInterval, error) {
		var interval WorkingInterval
		err := row.Scan(&interval.Weekday, &interval.StartMinute, &interval.EndMinute)
		return interval, err
	})
	if err != nil {
		return nil, err
	}
	if intervals == nil {
		intervals = []WorkingInterval{}
	}
	return intervals, nil
}

func (s *Service) GetAvailability(ctx context.Context, accountID, businessID string, input AvailabilityQuery) (Availability, error) {
	date, err := time.Parse("2006-01-02", input.Date)
	if err != nil || date.Year() < 1 || !httpapi.ValidID(input.ProfessionalID) || !httpapi.ValidID(input.ServiceID) ||
		(input.ExcludeAppointmentID != "" && !httpapi.ValidID(input.ExcludeAppointmentID)) {
		return Availability{}, ErrInvalidInput
	}
	result := Availability{Date: input.Date, ProfessionalID: input.ProfessionalID, ServiceID: input.ServiceID, Intervals: []AvailableInterval{}}
	err = business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		return availabilityIn(ctx, tx, businessID, date, input, &result)
	})
	if err != nil {
		return Availability{}, err
	}
	return result, nil
}

// availabilityIn calcula os horários livres dentro de uma transação já autorizada
// (pela equipe ou pelo link público habilitado).
func availabilityIn(ctx context.Context, tx pgx.Tx, businessID string, date time.Time, input AvailabilityQuery, result *Availability) error {
	{
		var professionalActive, serviceActive bool
		err := tx.QueryRow(ctx, `SELECT p.active,b.timezone FROM professionals p JOIN businesses b ON b.id=p.business_id
			WHERE p.business_id=$1 AND p.id=$2 FOR SHARE OF p`, businessID, input.ProfessionalID).Scan(&professionalActive, &result.Timezone)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var buffer int32
		err = tx.QueryRow(ctx, "SELECT duration_minutes,active,buffer_minutes FROM services WHERE business_id=$1 AND id=$2 FOR SHARE", businessID, input.ServiceID).
			Scan(&result.DurationMinutes, &serviceActive, &buffer)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !professionalActive || !serviceActive {
			return ErrInvalidInput
		}
		keepsService := false
		if input.ExcludeAppointmentID != "" {
			var serviceID, professionalID string
			var duration int32
			var kept int16
			err := tx.QueryRow(ctx, "SELECT service_id::text,professional_id::text,duration_minutes,buffer_minutes FROM appointments WHERE business_id=$1 AND id=$2", businessID, input.ExcludeAppointmentID).
				Scan(&serviceID, &professionalID, &duration, &kept)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return err
			}
			if serviceID == input.ServiceID {
				result.DurationMinutes, buffer = duration, int32(kept)
				keepsService = professionalID == input.ProfessionalID
			}
		}
		if !keepsService {
			offered, err := offersService(ctx, tx, businessID, input.ProfessionalID, input.ServiceID)
			if err != nil {
				return err
			}
			if !offered {
				return ErrServiceNotOffered
			}
		}
		zone, err := time.LoadLocation(result.Timezone)
		if err != nil {
			return err
		}
		days, err := civilDay(date, zone)
		if err != nil {
			return err
		}
		if len(days) == 0 {
			return nil
		}
		from, startLimit := days[0].Start, days[len(days)-1].End
		minimum := time.Date(1, 1, 1, 0, 0, 0, 1000, time.UTC)
		maximum := time.Date(9999, 12, 31, 23, 59, 59, 999999000, time.UTC)
		from = later(from, minimum)
		horizon := earlier(addMinutes(startLimit, result.DurationMinutes), maximum)
		intervals, err := loadWorkingIntervals(ctx, tx, businessID, input.ProfessionalID)
		if err != nil {
			return err
		}
		working, err := workingWindows(intervals, zone, from, horizon, startLimit)
		if err != nil {
			return err
		}
		if len(working) == 0 {
			return nil
		}
		// Outros atendimentos ocupam do início ao fim do intervalo deles; recuar o início pelo
		// intervalo do serviço pedido garante espaço para ele também (mesma regra da reserva).
		rows, err := tx.Query(ctx, `SELECT lower(period),upper(period) FROM unnest((
			SELECT range_agg(tstzrange(start_at,end_at,'[)')) FROM (
				SELECT start_at - $6 * INTERVAL '1 minute' AS start_at,occupied_until AS end_at FROM appointments WHERE business_id=$1 AND professional_id=$2
				AND status IN ('scheduled','confirmed') AND (NULLIF($3,'')::uuid IS NULL OR id<>NULLIF($3,'')::uuid)
				AND tstzrange(start_at - $6 * INTERVAL '1 minute',occupied_until,'[)') && tstzrange($4,$5,'[)')
				UNION ALL
				SELECT start_at,end_at FROM unavailability_blocks WHERE business_id=$1 AND professional_id=$2
				AND tstzrange(start_at,end_at,'[)') && tstzrange($4,$5,'[)')
				UNION ALL
				SELECT start_at,end_at FROM business_closures WHERE business_id=$1
				AND tstzrange(start_at,end_at,'[)') && tstzrange($4,$5,'[)')
			) occupied
		)) period ORDER BY lower(period)`, businessID, input.ProfessionalID, input.ExcludeAppointmentID, from, horizon, buffer)
		if err != nil {
			return err
		}
		busy, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (timeWindow, error) {
			var window timeWindow
			err := row.Scan(&window.Start, &window.End)
			return window, err
		})
		if err != nil {
			return err
		}
		result.Intervals = fitIntervals(subtractWindows(working, busy), days, result.DurationMinutes)
		return nil
	}
}

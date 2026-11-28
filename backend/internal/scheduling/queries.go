package scheduling

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/calendar"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

type AgendaQuery struct {
	Date           string
	View           string
	ProfessionalID string
	Page           httpapi.Page
}

type AgendaDay struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

type Agenda struct {
	Date       string        `json:"date"`
	View       string        `json:"view,omitempty"`
	Timezone   string        `json:"timezone"`
	From       string        `json:"from,omitempty"`
	To         string        `json:"to,omitempty"`
	Items      []Appointment `json:"items"`
	Days       []AgendaDay   `json:"days,omitempty"`
	NextCursor string        `json:"next_cursor,omitempty"`
}

type Consumption struct {
	ID               string    `json:"id"`
	AppointmentID    string    `json:"appointment_id"`
	ClientID         string    `json:"client_id"`
	ProfessionalID   string    `json:"professional_id"`
	ServiceID        string    `json:"service_id"`
	ClientName       string    `json:"client_name"`
	ProfessionalName string    `json:"professional_name"`
	ServiceName      string    `json:"service_name"`
	DurationMinutes  int32     `json:"duration_minutes"`
	OccurredAt       time.Time `json:"occurred_at"`
	RecordedAt       time.Time `json:"recorded_at"`
}

type ConsumptionHistory struct {
	Timezone   string        `json:"timezone"`
	Items      []Consumption `json:"items"`
	NextCursor string        `json:"next_cursor,omitempty"`
}

type AppointmentEvent struct {
	ID              string            `json:"id"`
	OccurredAt      time.Time         `json:"occurred_at"`
	Origin          store.AuditOrigin `json:"origin"`
	ActorID         string            `json:"actor_id,omitempty"`
	ActorName       string            `json:"actor_name,omitempty"`
	Action          string            `json:"action"`
	PreviousVersion *int64            `json:"previous_version,omitempty"`
	Version         *int64            `json:"version,omitempty"`
}

func validPage(page httpapi.Page) bool {
	return page.Limit >= 1 && page.Limit <= 100 && (page.AfterID == "" || httpapi.ValidID(page.AfterID))
}

func resultPage[T any](items []T, limit int, id func(T) string) httpapi.PageResult[T] {
	result := httpapi.PageResult[T]{Items: items}
	if len(items) > limit {
		result.Items = items[:limit]
		result.NextCursor = httpapi.Cursor(id(result.Items[limit-1]))
	}
	if result.Items == nil {
		result.Items = []T{}
	}
	return result
}

const agendaPredicate = `a.business_id=$1 AND (NULLIF($2,'')::uuid IS NULL OR a.professional_id=NULLIF($2,'')::uuid)
	AND EXISTS(SELECT 1 FROM unnest($3::timestamptz[],$4::timestamptz[]) AS d(start_at,end_at)
	WHERE tstzrange(a.start_at,a.end_at,'[)') && tstzrange(d.start_at,d.end_at,'[)'))`

func agendaView(view string) (string, bool) {
	switch view {
	case "", "day":
		return "day", true
	case "week", "month":
		return view, true
	default:
		return "", false
	}
}

func agendaCivilSpan(date time.Time, view string) (time.Time, time.Time) {
	switch view {
	case "week":
		start := date.AddDate(0, 0, -((int(date.Weekday()) + 6) % 7))
		return start, start.AddDate(0, 0, 7)
	case "month":
		start := time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 1, 0)
	default:
		start := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
		return start, start.AddDate(0, 0, 1)
	}
}

func countAgendaDays(spans [][2]time.Time, from, until time.Time, zone *time.Location) ([]AgendaDay, error) {
	days := []AgendaDay{}
	for cursor := from; cursor.Before(until); cursor = cursor.AddDate(0, 0, 1) {
		windows, err := calendar.DatePeriods(cursor, cursor.AddDate(0, 0, 1), zone)
		if err != nil {
			return nil, err
		}
		count := 0
		for _, span := range spans {
			for _, window := range windows {
				if span[0].Before(window.End) && window.Start.Before(span[1]) {
					count++
					break
				}
			}
		}
		if count > 0 {
			days = append(days, AgendaDay{Date: cursor.Format("2006-01-02"), Count: count})
		}
	}
	return days, nil
}

func (s *Service) ListAgenda(ctx context.Context, accountID, businessID string, input AgendaQuery) (Agenda, error) {
	view, ok := agendaView(input.View)
	date, err := time.Parse("2006-01-02", input.Date)
	if err != nil || !ok || date.Year() < 1 || !validPage(input.Page) || (input.ProfessionalID != "" && !httpapi.ValidID(input.ProfessionalID)) || (view != "day" && input.Page.AfterID != "") {
		return Agenda{}, ErrInvalidInput
	}
	result := Agenda{Date: input.Date, Items: []Appointment{}}
	err = business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT timezone FROM businesses WHERE id=$1", businessID).Scan(&result.Timezone); err != nil {
			return err
		}
		if input.ProfessionalID != "" {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM professionals WHERE business_id=$1 AND id=$2)", businessID, input.ProfessionalID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
		}
		zone, err := time.LoadLocation(result.Timezone)
		if err != nil {
			return err
		}
		from, until := agendaCivilSpan(date, view)
		windows, err := calendar.DatePeriods(from, until, zone)
		if err != nil {
			return err
		}
		if view != "day" {
			result.View = view
			result.From = from.Format("2006-01-02")
			result.To = until.AddDate(0, 0, -1).Format("2006-01-02")
		}
		if len(windows) == 0 {
			if input.Page.AfterID != "" {
				return ErrInvalidInput
			}
			return nil
		}
		starts, ends := make([]time.Time, len(windows)), make([]time.Time, len(windows))
		for i, window := range windows {
			starts[i], ends[i] = window.Start, window.End
		}
		query := "SELECT " + appointmentColumns + " FROM appointments a WHERE " + agendaPredicate
		args := []any{businessID, input.ProfessionalID, starts, ends}
		if view == "day" {
			if input.Page.AfterID != "" {
				var exists bool
				if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM appointments a WHERE "+agendaPredicate+" AND a.id=$5)",
					businessID, input.ProfessionalID, starts, ends, input.Page.AfterID).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					return ErrInvalidInput
				}
			}
			query += ` AND (NULLIF($5,'')::uuid IS NULL OR (a.start_at,a.id) > (SELECT start_at,id FROM appointments WHERE business_id=$1 AND id=NULLIF($5,'')::uuid))
				ORDER BY a.start_at,a.id LIMIT $6`
			args = append(args, input.Page.AfterID, input.Page.Limit+1)
		} else {
			query += ` ORDER BY a.start_at,a.id`
		}
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Appointment, error) { return scanAppointment(row) })
		if err != nil {
			return err
		}
		if view == "day" {
			page := resultPage(items, input.Page.Limit, func(appointment Appointment) string { return appointment.ID })
			result.Items, result.NextCursor = page.Items, page.NextCursor
			return nil
		}
		if items == nil {
			items = []Appointment{}
		}
		result.Items = items
		return nil
	})
	if err != nil {
		return Agenda{}, err
	}
	return result, nil
}

func (s *Service) ClientHistory(ctx context.Context, accountID, businessID, clientID string, page httpapi.Page) (ConsumptionHistory, error) {
	if !httpapi.ValidID(clientID) {
		return ConsumptionHistory{}, ErrNotFound
	}
	if !validPage(page) {
		return ConsumptionHistory{}, ErrInvalidInput
	}
	result := ConsumptionHistory{Items: []Consumption{}}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, "SELECT b.timezone FROM clients c JOIN businesses b ON b.id=c.business_id WHERE c.business_id=$1 AND c.id=$2",
			businessID, clientID).Scan(&result.Timezone)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if page.AfterID != "" {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM consumptions WHERE business_id=$1 AND client_id=$2 AND id=$3)", businessID, clientID, page.AfterID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrInvalidInput
			}
		}
		rows, err := tx.Query(ctx, `SELECT id::text,appointment_id::text,client_id::text,professional_id::text,service_id::text,
			client_name_snapshot,professional_name_snapshot,service_name_snapshot,duration_minutes,occurred_at,recorded_at
			FROM consumptions WHERE business_id=$1 AND client_id=$2 AND (NULLIF($3,'')::uuid IS NULL OR
			(occurred_at,appointment_id) < (SELECT occurred_at,appointment_id FROM consumptions WHERE business_id=$1 AND client_id=$2 AND id=NULLIF($3,'')::uuid))
			ORDER BY occurred_at DESC,appointment_id DESC LIMIT $4`, businessID, clientID, page.AfterID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Consumption, error) {
			var consumption Consumption
			err := row.Scan(&consumption.ID, &consumption.AppointmentID, &consumption.ClientID, &consumption.ProfessionalID, &consumption.ServiceID,
				&consumption.ClientName, &consumption.ProfessionalName, &consumption.ServiceName, &consumption.DurationMinutes, &consumption.OccurredAt, &consumption.RecordedAt)
			consumption.OccurredAt, consumption.RecordedAt = consumption.OccurredAt.UTC(), consumption.RecordedAt.UTC()
			return consumption, err
		})
		if err != nil {
			return err
		}
		paged := resultPage(items, page.Limit, func(consumption Consumption) string { return consumption.ID })
		result.Items, result.NextCursor = paged.Items, paged.NextCursor
		return nil
	})
	if err != nil {
		return ConsumptionHistory{}, err
	}
	return result, nil
}

func (s *Service) AppointmentHistory(ctx context.Context, accountID, businessID, appointmentID string, page httpapi.Page) (httpapi.PageResult[AppointmentEvent], error) {
	if !httpapi.ValidID(appointmentID) {
		return httpapi.PageResult[AppointmentEvent]{}, ErrNotFound
	}
	if !validPage(page) {
		return httpapi.PageResult[AppointmentEvent]{}, ErrInvalidInput
	}
	var result httpapi.PageResult[AppointmentEvent]
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM appointments WHERE business_id=$1 AND id=$2)", businessID, appointmentID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		if page.AfterID != "" {
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM audit_events WHERE business_id=$1 AND resource_type='appointment' AND resource_id=$2 AND id=$3)`,
				businessID, appointmentID, page.AfterID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrInvalidInput
			}
		}
		rows, err := tx.Query(ctx, `SELECT e.id::text,e.occurred_at,e.origin,COALESCE(e.actor_id::text,''),COALESCE(a.name,''),
			e.action,e.previous_version,e.version FROM audit_events e LEFT JOIN accounts a ON a.id=e.actor_id
			WHERE e.business_id=$1 AND e.resource_type='appointment' AND e.resource_id=$2 AND (NULLIF($3,'')::uuid IS NULL OR
			(e.occurred_at,e.id) < (SELECT occurred_at,id FROM audit_events WHERE business_id=$1 AND resource_type='appointment' AND resource_id=$2 AND id=NULLIF($3,'')::uuid))
			ORDER BY e.occurred_at DESC,e.id DESC LIMIT $4`, businessID, appointmentID, page.AfterID, page.Limit+1)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AppointmentEvent, error) {
			var event AppointmentEvent
			err := row.Scan(&event.ID, &event.OccurredAt, &event.Origin, &event.ActorID, &event.ActorName, &event.Action, &event.PreviousVersion, &event.Version)
			event.OccurredAt = event.OccurredAt.UTC()
			return event, err
		})
		if err != nil {
			return err
		}
		result = resultPage(items, page.Limit, func(event AppointmentEvent) string { return event.ID })
		return nil
	})
	if err != nil {
		return httpapi.PageResult[AppointmentEvent]{}, err
	}
	return result, nil
}

package crm

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/calendar"
	"organizagenda/internal/httpapi"
)

// ReactivationHint é o tempo sem voltar usado para sugerir contato no painel.
const ReactivationHint = 60 * 24 * time.Hour

type NextAppointment struct {
	ID          string    `json:"id"`
	Start       time.Time `json:"start"`
	ClientName  string    `json:"client_name"`
	ServiceName string    `json:"service_name"`
}

type BusinessOverview struct {
	business.Workspace
	Date            string            `json:"date"`
	Today           AppointmentCounts `json:"today"`
	PendingRequests int64             `json:"pending_requests"`
	Unconfirmed     int64             `json:"unconfirmed"`
	Inactive        int64             `json:"inactive_clients"`
	Next            *NextAppointment  `json:"next"`
}

type Overview struct {
	AsOf  time.Time          `json:"as_of"`
	Items []BusinessOverview `json:"items"`
}

// Overview resume o dia de cada negócio ativo em que a conta tem vínculo
// operacional, no fuso de cada negócio. Cada leitura é reautorizada.
func (s *Service) Overview(ctx context.Context, accountID string) (Overview, error) {
	if s.Clock == nil {
		return Overview{}, errors.New("CRM clock is not configured")
	}
	now := s.Clock.Now().UTC().Truncate(time.Microsecond)
	result := Overview{AsOf: now, Items: []BusinessOverview{}}
	workspaces := &business.Service{DB: s.DB}
	page := httpapi.Page{Limit: 100}
	for {
		listed, err := workspaces.ListWorkspaces(ctx, accountID, page)
		if err != nil {
			return Overview{}, err
		}
		for _, workspace := range listed.Items {
			item := BusinessOverview{Workspace: workspace}
			err := business.View(ctx, s.DB, accountID, workspace.ID, func(tx pgx.Tx) error {
				zone, err := time.LoadLocation(workspace.Timezone)
				if err != nil {
					return err
				}
				local := now.In(zone)
				day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
				item.Date = day.Format("2006-01-02")
				periods, err := calendar.DatePeriods(day, day.AddDate(0, 0, 1), zone)
				if err != nil {
					return err
				}
				starts, ends := make([]time.Time, len(periods)), make([]time.Time, len(periods))
				for i, period := range periods {
					starts[i], ends[i] = period.Start, period.End
				}
				if err := tx.QueryRow(ctx, `WITH periods AS (
					SELECT * FROM unnest($2::timestamptz[],$3::timestamptz[]) AS p(start_at,end_at)
				) SELECT count(*) FILTER (WHERE status='scheduled'),count(*) FILTER (WHERE status='confirmed'),
					count(*) FILTER (WHERE status='completed'),count(*) FILTER (WHERE status='canceled'),
					count(*) FILTER (WHERE status='no_show')
					FROM appointments a WHERE a.business_id=$1
					AND EXISTS(SELECT 1 FROM periods p WHERE a.start_at>=p.start_at AND a.start_at<p.end_at)`,
					workspace.ID, starts, ends).Scan(&item.Today.Scheduled, &item.Today.Confirmed, &item.Today.Completed,
					&item.Today.Canceled, &item.Today.NoShow); err != nil {
					return err
				}
				if err := tx.QueryRow(ctx, `SELECT
					count(*) FILTER (WHERE source='public'),count(*)
					FROM appointments WHERE business_id=$1 AND status='scheduled' AND start_at>=$2`,
					workspace.ID, now).Scan(&item.PendingRequests, &item.Unconfirmed); err != nil {
					return err
				}
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM clients c`+latestAttendanceJoin+`
					WHERE c.business_id=$1 AND latest.occurred_at<=$2`, workspace.ID, now.Add(-ReactivationHint)).Scan(&item.Inactive); err != nil {
					return err
				}
				var next NextAppointment
				err = tx.QueryRow(ctx, `SELECT id::text,start_at,client_name_snapshot,service_name_snapshot FROM appointments
					WHERE business_id=$1 AND status IN ('scheduled','confirmed') AND start_at>=$2 ORDER BY start_at,id LIMIT 1`,
					workspace.ID, now).Scan(&next.ID, &next.Start, &next.ClientName, &next.ServiceName)
				if err == nil {
					next.Start = next.Start.UTC()
					item.Next = &next
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				return nil
			})
			if errors.Is(err, business.ErrNotFound) {
				continue // vínculo removido entre a listagem e a leitura
			}
			if err != nil {
				return Overview{}, err
			}
			result.Items = append(result.Items, item)
		}
		if listed.NextCursor == "" {
			break
		}
		next, err := httpapi.ParsePage(map[string][]string{"limit": {"100"}, "cursor": {listed.NextCursor}})
		if err != nil {
			return Overview{}, err
		}
		page = next
	}
	return result, nil
}

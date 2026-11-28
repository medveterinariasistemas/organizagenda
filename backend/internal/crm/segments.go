package crm

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
)

type AttendanceSummary struct {
	HasCompletedAttendance bool       `json:"has_completed_attendance"`
	LastVisit              *time.Time `json:"last_visit"`
	LastAppointmentID      *string    `json:"last_appointment_id"`
}

func (summary *AttendanceSummary) normalize() {
	summary.HasCompletedAttendance = summary.LastVisit != nil
	if summary.LastVisit != nil {
		*summary.LastVisit = summary.LastVisit.UTC()
	}
}

type ClientRelationship struct {
	ClientID string `json:"client_id"`
	Timezone string `json:"timezone"`
	AttendanceSummary
	// Resumo do relacionamento: atendimentos concluídos, primeira visita e o
	// serviço mais realizado (nome atual do catálogo; desempate pelo mais recente).
	CompletedCount int64      `json:"completed_count"`
	FirstVisit     *time.Time `json:"first_visit"`
	TopServiceName *string    `json:"top_service_name"`
}

type SegmentClient struct {
	Client
	AttendanceSummary
}

type SegmentQuery struct {
	ServiceID    string
	InactiveDays *int32
	History      string
	Page         httpapi.Page
}

type ClientSegment struct {
	Timezone   string          `json:"timezone"`
	AsOf       time.Time       `json:"as_of"`
	Items      []SegmentClient `json:"items"`
	NextCursor string          `json:"next_cursor,omitempty"`
}

const latestAttendanceJoin = ` LEFT JOIN LATERAL (
	SELECT appointment_id,occurred_at FROM consumptions
	WHERE business_id=c.business_id AND client_id=c.id
	ORDER BY occurred_at DESC,appointment_id DESC LIMIT 1
) latest ON true `

// SegmentSelectionSQL binds business, history, service, inactive days and as-of.
// Consumers materialize these same IDs rather than reimplementing CRM eligibility.
const SegmentSelectionSQL = `SELECT c.id::text AS id,c.business_id::text AS business_id,c.name,
	COALESCE(c.phone,'') AS phone,c.destination_version,c.version,
	latest.appointment_id::text AS last_appointment_id,latest.occurred_at AS last_visit
	FROM clients c` + latestAttendanceJoin + `
	WHERE c.business_id=$1
	AND ($2='all' OR ($2='none' AND latest.appointment_id IS NULL) OR ($2='completed' AND latest.appointment_id IS NOT NULL))
	AND (NULLIF($3,'')::uuid IS NULL OR EXISTS(SELECT 1 FROM consumptions h WHERE h.business_id=c.business_id AND h.client_id=c.id AND h.service_id=NULLIF($3,'')::uuid))
	AND ($4::integer IS NULL OR EXTRACT(EPOCH FROM ($5::timestamptz-latest.occurred_at)) >= $4::bigint*86400)`

func NormalizeSegmentFilter(input SegmentQuery) (SegmentQuery, error) {
	if input.History == "" {
		input.History = "all"
	}
	if (input.History != "all" && input.History != "completed" && input.History != "none") ||
		(input.ServiceID != "" && !httpapi.ValidID(input.ServiceID)) || (input.InactiveDays != nil && *input.InactiveDays <= 0) {
		return SegmentQuery{}, ErrInvalidInput
	}
	return input, nil
}

func (s *Service) GetRelationship(ctx context.Context, accountID, businessID, clientID string) (ClientRelationship, error) {
	if !httpapi.ValidID(clientID) {
		return ClientRelationship{}, ErrNotFound
	}
	result := ClientRelationship{ClientID: clientID}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT b.timezone,latest.appointment_id::text,latest.occurred_at,
			(SELECT count(*) FROM consumptions k WHERE k.business_id=c.business_id AND k.client_id=c.id),
			(SELECT min(k.occurred_at) FROM consumptions k WHERE k.business_id=c.business_id AND k.client_id=c.id),
			(SELECT s.name FROM consumptions k JOIN services s ON s.business_id=k.business_id AND s.id=k.service_id
				WHERE k.business_id=c.business_id AND k.client_id=c.id
				GROUP BY s.id,s.name ORDER BY count(*) DESC,max(k.occurred_at) DESC,s.id LIMIT 1)
			FROM clients c JOIN businesses b ON b.id=c.business_id`+latestAttendanceJoin+`WHERE c.business_id=$1 AND c.id=$2`,
			businessID, clientID).Scan(&result.Timezone, &result.LastAppointmentID, &result.LastVisit,
			&result.CompletedCount, &result.FirstVisit, &result.TopServiceName)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return ClientRelationship{}, err
	}
	result.normalize()
	if result.FirstVisit != nil {
		*result.FirstVisit = result.FirstVisit.UTC()
	}
	return result, nil
}

func (s *Service) ListSegment(ctx context.Context, accountID, businessID string, input SegmentQuery) (ClientSegment, error) {
	var err error
	input, err = NormalizeSegmentFilter(input)
	if err != nil || input.Page.Limit < 1 || input.Page.Limit > 100 || (input.Page.AfterID != "" && !httpapi.ValidID(input.Page.AfterID)) {
		return ClientSegment{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return ClientSegment{}, errors.New("CRM clock is not configured")
	}
	result := ClientSegment{AsOf: s.Clock.Now().UTC().Truncate(time.Microsecond), Items: []SegmentClient{}}
	err = business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT timezone FROM businesses WHERE id=$1", businessID).Scan(&result.Timezone); err != nil {
			return err
		}
		if input.ServiceID != "" {
			var exists bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM services WHERE business_id=$1 AND id=$2)", businessID, input.ServiceID).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
		}
		rows, err := tx.Query(ctx, `SELECT * FROM (`+SegmentSelectionSQL+`) audience
			WHERE (NULLIF($6::text,'') IS NULL OR id>NULLIF($6,'')) ORDER BY id LIMIT $7`,
			businessID, input.History, input.ServiceID, input.InactiveDays, result.AsOf, input.Page.AfterID, input.Page.Limit+1)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (SegmentClient, error) {
			var item SegmentClient
			err := row.Scan(&item.ID, &item.BusinessID, &item.Name, &item.Phone, &item.DestinationVersion, &item.Version, &item.LastAppointmentID, &item.LastVisit)
			item.normalize()
			return item, err
		})
		if err != nil {
			return err
		}
		if len(items) > input.Page.Limit {
			items = items[:input.Page.Limit]
			result.NextCursor = httpapi.Cursor(items[len(items)-1].ID)
		}
		if items != nil {
			result.Items = items
		}
		return nil
	})
	if err != nil {
		return ClientSegment{}, err
	}
	return result, nil
}

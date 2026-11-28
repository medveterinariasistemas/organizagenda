package crm

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/calendar"
)

type AppointmentCounts struct {
	Scheduled int64 `json:"scheduled"`
	Confirmed int64 `json:"confirmed"`
	Completed int64 `json:"completed"`
	Canceled  int64 `json:"canceled"`
	NoShow    int64 `json:"no_show"`
}

type ServiceConsumptionCount struct {
	ServiceID   string `json:"service_id"`
	ServiceName string `json:"service_name"`
	Completed   int64  `json:"completed"`
}

// Revenue soma o preço registrado em cada agendamento (snapshot da reserva),
// em centavos. Não é contabilidade: não considera pagamentos fora do sistema.
type Revenue struct {
	ExpectedCents     int64 `json:"expected_cents"`
	CompletedCents    int64 `json:"completed_cents"`
	NoShowCents       int64 `json:"no_show_cents"`
	DepositsPaidCents int64 `json:"deposits_paid_cents"`
	Unpriced          int64 `json:"unpriced"`
}

type Indicators struct {
	From     string                    `json:"from"`
	To       string                    `json:"to"`
	Timezone string                    `json:"timezone"`
	Counts   AppointmentCounts         `json:"counts"`
	Services []ServiceConsumptionCount `json:"services"`
	Revenue  Revenue                   `json:"revenue"`
}

func (s *Service) Indicators(ctx context.Context, accountID, businessID, from, to string) (Indicators, error) {
	start, startErr := time.Parse("2006-01-02", from)
	end, endErr := time.Parse("2006-01-02", to)
	if startErr != nil || endErr != nil || start.Year() < 1 || !start.Before(end) {
		return Indicators{}, ErrInvalidInput
	}
	result := Indicators{From: from, To: to, Services: []ServiceConsumptionCount{}}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT timezone FROM businesses WHERE id=$1", businessID).Scan(&result.Timezone); err != nil {
			return err
		}
		zone, err := time.LoadLocation(result.Timezone)
		if err != nil {
			return err
		}
		periods, err := calendar.DatePeriods(start, end, zone)
		if err != nil {
			return err
		}
		if len(periods) == 0 {
			return nil
		}
		starts, ends := make([]time.Time, len(periods)), make([]time.Time, len(periods))
		for i, period := range periods {
			starts[i], ends[i] = period.Start, period.End
		}
		if err := tx.QueryRow(ctx, `WITH periods AS (
			SELECT * FROM unnest($2::timestamptz[],$3::timestamptz[]) AS p(start_at,end_at)
		) SELECT
			COALESCE(sum(price_cents) FILTER (WHERE status IN ('scheduled','confirmed')),0),
			COALESCE(sum(price_cents) FILTER (WHERE status='completed'),0),
			COALESCE(sum(price_cents) FILTER (WHERE status='no_show'),0),
			COALESCE(sum(deposit_cents) FILTER (WHERE deposit_paid_at IS NOT NULL),0),
			count(*) FILTER (WHERE price_cents IS NULL AND status<>'canceled')
			FROM appointments a WHERE a.business_id=$1
			AND EXISTS(SELECT 1 FROM periods p WHERE a.start_at>=p.start_at AND a.start_at<p.end_at)`, businessID, starts, ends).Scan(
			&result.Revenue.ExpectedCents, &result.Revenue.CompletedCents, &result.Revenue.NoShowCents,
			&result.Revenue.DepositsPaidCents, &result.Revenue.Unpriced); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `WITH periods AS (
			SELECT * FROM unnest($2::timestamptz[],$3::timestamptz[]) AS p(start_at,end_at)
		)
		SELECT 'state' AS category,a.status AS identifier,'' AS label,count(*) AS quantity
			FROM appointments a WHERE a.business_id=$1
			AND EXISTS(SELECT 1 FROM periods p WHERE a.start_at>=p.start_at AND a.start_at<p.end_at)
			GROUP BY a.status
		UNION ALL
		SELECT 'service',c.service_id::text,s.name,count(*)
			FROM consumptions c JOIN services s ON s.business_id=c.business_id AND s.id=c.service_id
			WHERE c.business_id=$1
			AND EXISTS(SELECT 1 FROM periods p WHERE c.occurred_at>=p.start_at AND c.occurred_at<p.end_at)
			GROUP BY c.service_id,s.name
		ORDER BY category,identifier`, businessID, starts, ends)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var category, id, label string
			var quantity int64
			if err := rows.Scan(&category, &id, &label, &quantity); err != nil {
				return err
			}
			if category == "service" {
				result.Services = append(result.Services, ServiceConsumptionCount{ServiceID: id, ServiceName: label, Completed: quantity})
				continue
			}
			switch id {
			case "scheduled":
				result.Counts.Scheduled = quantity
			case "confirmed":
				result.Counts.Confirmed = quantity
			case "completed":
				result.Counts.Completed = quantity
			case "canceled":
				result.Counts.Canceled = quantity
			case "no_show":
				result.Counts.NoShow = quantity
			default:
				return fmt.Errorf("unexpected appointment indicator state %q", id)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return Indicators{}, err
	}
	return result, nil
}

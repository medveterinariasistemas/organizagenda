package crm

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
)

// Financeiro simples (só a responsável): receita dos atendimentos realizados
// pelo dia do atendimento no fuso do negócio, receita prevista dos agendados,
// sinais pagos pelo dia do pagamento e exportação para planilha.

type FinanceDay struct {
	Date          string `json:"date"`
	Completed     int64  `json:"completed"`
	RevenueCents  int64  `json:"revenue_cents"`
	ExpectedCents int64  `json:"expected_cents"`
	DepositsCents int64  `json:"deposits_cents"`
	NoShow        int64  `json:"no_show"`
	Canceled      int64  `json:"canceled"`
}

type FinanceMonth struct {
	Month        string `json:"month"`
	Completed    int64  `json:"completed"`
	RevenueCents int64  `json:"revenue_cents"`
}

type FinanceGroup struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Completed    int64  `json:"completed"`
	RevenueCents int64  `json:"revenue_cents"`
}

type FinanceDeposit struct {
	AppointmentID string    `json:"appointment_id"`
	ClientName    string    `json:"client_name"`
	ServiceName   string    `json:"service_name"`
	Start         time.Time `json:"start"`
	PaidAt        time.Time `json:"paid_at"`
	AmountCents   int64     `json:"amount_cents"`
}

type Finance struct {
	Month          string           `json:"month"`
	Timezone       string           `json:"timezone"`
	Days           []FinanceDay     `json:"days"`
	Totals         FinanceDay       `json:"totals"`
	TicketCents    int64            `json:"ticket_cents"`
	Unpriced       int64            `json:"unpriced"`
	PendingDeposit int64            `json:"pending_deposit_cents"`
	Months         []FinanceMonth   `json:"months"`
	Services       []FinanceGroup   `json:"services"`
	Professionals  []FinanceGroup   `json:"professionals"`
	Deposits       []FinanceDeposit `json:"deposits"`
}

func (s *Service) ownerZone(ctx context.Context, tx pgx.Tx, accountID, businessID string) (string, error) {
	roles, err := accountRoles(ctx, tx, businessID, accountID)
	if err != nil {
		return "", err
	}
	if !hasRole(roles, business.Owner) {
		return "", business.ErrNotFound
	}
	var timezone string
	err = tx.QueryRow(ctx, "SELECT timezone FROM businesses WHERE id=$1", businessID).Scan(&timezone)
	return timezone, err
}

func (s *Service) Finance(ctx context.Context, accountID, businessID, month string) (Finance, error) {
	first, ok := parseMonth(month)
	if !ok {
		return Finance{}, ErrInvalidInput
	}
	last := first.AddDate(0, 1, -1)
	result := Finance{Month: month, Days: []FinanceDay{}, Months: []FinanceMonth{}, Services: []FinanceGroup{}, Professionals: []FinanceGroup{}, Deposits: []FinanceDeposit{}}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		zone, err := s.ownerZone(ctx, tx, accountID, businessID)
		if err != nil {
			return err
		}
		result.Timezone = zone
		rows, err := tx.Query(ctx, `WITH days AS (SELECT generate_series($3::date,$4::date,'1 day')::date AS day),
			local AS (SELECT a.*, (a.start_at AT TIME ZONE $2)::date AS day FROM appointments a
				WHERE a.business_id=$1 AND (a.start_at AT TIME ZONE $2)::date BETWEEN $3::date AND $4::date),
			paid AS (SELECT (a.deposit_paid_at AT TIME ZONE $2)::date AS day, sum(a.deposit_cents) AS cents FROM appointments a
				WHERE a.business_id=$1 AND a.deposit_paid_at IS NOT NULL AND (a.deposit_paid_at AT TIME ZONE $2)::date BETWEEN $3::date AND $4::date GROUP BY 1)
			SELECT d.day::text,
				count(l.id) FILTER (WHERE l.status='completed'),
				COALESCE(sum(l.price_cents) FILTER (WHERE l.status='completed'),0),
				COALESCE(sum(l.price_cents) FILTER (WHERE l.status IN ('scheduled','confirmed')),0),
				COALESCE(max(p.cents),0),
				count(l.id) FILTER (WHERE l.status='no_show'),
				count(l.id) FILTER (WHERE l.status='canceled')
			FROM days d LEFT JOIN local l ON l.day=d.day LEFT JOIN paid p ON p.day=d.day
			GROUP BY d.day ORDER BY d.day`, businessID, zone, first.Format(time.DateOnly), last.Format(time.DateOnly))
		if err != nil {
			return err
		}
		days, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (FinanceDay, error) {
			var day FinanceDay
			err := row.Scan(&day.Date, &day.Completed, &day.RevenueCents, &day.ExpectedCents, &day.DepositsCents, &day.NoShow, &day.Canceled)
			return day, err
		})
		if err != nil {
			return err
		}
		result.Days = days
		for _, day := range days {
			result.Totals.Completed += day.Completed
			result.Totals.RevenueCents += day.RevenueCents
			result.Totals.ExpectedCents += day.ExpectedCents
			result.Totals.DepositsCents += day.DepositsCents
			result.Totals.NoShow += day.NoShow
			result.Totals.Canceled += day.Canceled
		}
		if result.Totals.Completed > 0 {
			result.TicketCents = result.Totals.RevenueCents / result.Totals.Completed
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status='completed' AND price_cents IS NULL),
				COALESCE(sum(deposit_cents) FILTER (WHERE status IN ('scheduled','confirmed') AND deposit_cents IS NOT NULL AND deposit_paid_at IS NULL),0)
			FROM appointments WHERE business_id=$1 AND (start_at AT TIME ZONE $2)::date BETWEEN $3::date AND $4::date`,
			businessID, zone, first.Format(time.DateOnly), last.Format(time.DateOnly)).Scan(&result.Unpriced, &result.PendingDeposit); err != nil {
			return err
		}
		// Últimos 12 meses até o mês consultado.
		rows, err = tx.Query(ctx, `WITH months AS (SELECT to_char(m, 'YYYY-MM') AS month FROM generate_series($3::date - interval '11 months', $3::date, '1 month') m)
			SELECT months.month, count(a.id) FILTER (WHERE a.status='completed'), COALESCE(sum(a.price_cents) FILTER (WHERE a.status='completed'),0)
			FROM months LEFT JOIN appointments a ON a.business_id=$1 AND to_char(a.start_at AT TIME ZONE $2,'YYYY-MM')=months.month
				AND a.start_at >= ($3::date - interval '12 months') AND a.start_at < ($3::date + interval '2 months')
			GROUP BY months.month ORDER BY months.month`, businessID, zone, first.Format(time.DateOnly))
		if err != nil {
			return err
		}
		result.Months, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (FinanceMonth, error) {
			var item FinanceMonth
			err := row.Scan(&item.Month, &item.Completed, &item.RevenueCents)
			return item, err
		})
		if err != nil {
			return err
		}
		group := func(column string) ([]FinanceGroup, error) {
			rows, err := tx.Query(ctx, fmt.Sprintf(`SELECT a.%[1]s_id::text, max(a.%[1]s_name_snapshot), count(*), COALESCE(sum(a.price_cents),0)
				FROM appointments a WHERE a.business_id=$1 AND a.status='completed' AND (a.start_at AT TIME ZONE $2)::date BETWEEN $3::date AND $4::date
				GROUP BY 1 ORDER BY 4 DESC, 2 LIMIT 20`, column), businessID, zone, first.Format(time.DateOnly), last.Format(time.DateOnly))
			if err != nil {
				return nil, err
			}
			return pgx.CollectRows(rows, func(row pgx.CollectableRow) (FinanceGroup, error) {
				var item FinanceGroup
				err := row.Scan(&item.ID, &item.Name, &item.Completed, &item.RevenueCents)
				return item, err
			})
		}
		if result.Services, err = group("service"); err != nil {
			return err
		}
		if result.Professionals, err = group("professional"); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT id::text, client_name_snapshot, service_name_snapshot, start_at, deposit_paid_at, deposit_cents
			FROM appointments WHERE business_id=$1 AND deposit_paid_at IS NOT NULL AND (deposit_paid_at AT TIME ZONE $2)::date BETWEEN $3::date AND $4::date
			ORDER BY deposit_paid_at DESC LIMIT 100`, businessID, zone, first.Format(time.DateOnly), last.Format(time.DateOnly))
		if err != nil {
			return err
		}
		result.Deposits, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (FinanceDeposit, error) {
			var item FinanceDeposit
			err := row.Scan(&item.AppointmentID, &item.ClientName, &item.ServiceName, &item.Start, &item.PaidAt, &item.AmountCents)
			item.Start, item.PaidAt = item.Start.UTC(), item.PaidAt.UTC()
			return item, err
		})
		return err
	})
	return result, err
}

var financeStatus = map[string]string{"scheduled": "Agendado", "confirmed": "Confirmado", "completed": "Realizado", "no_show": "Não compareceu", "canceled": "Cancelado"}

// ExportFinance grava os atendimentos do mês em CSV para Excel/Google Planilhas
// em português: separador ";", vírgula decimal e BOM para acentos.
func (s *Service) ExportFinance(ctx context.Context, accountID, businessID, month string, out io.Writer) error {
	first, ok := parseMonth(month)
	if !ok {
		return ErrInvalidInput
	}
	last := first.AddDate(0, 1, -1)
	return business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		zone, err := s.ownerZone(ctx, tx, accountID, businessID)
		if err != nil {
			return err
		}
		location, err := time.LoadLocation(zone)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT start_at, client_name_snapshot, service_name_snapshot, professional_name_snapshot, status,
				price_cents, deposit_cents, deposit_paid_at, source
			FROM appointments WHERE business_id=$1 AND (start_at AT TIME ZONE $2)::date BETWEEN $3::date AND $4::date ORDER BY start_at, id`,
			businessID, zone, first.Format(time.DateOnly), last.Format(time.DateOnly))
		if err != nil {
			return err
		}
		defer rows.Close()
		if _, err := io.WriteString(out, "\xef\xbb\xbf"); err != nil {
			return err
		}
		writer := csv.NewWriter(out)
		writer.Comma = ';'
		if err := writer.Write([]string{"Data", "Hora", "Cliente", "Serviço", "Profissional", "Situação", "Valor (R$)", "Sinal (R$)", "Sinal pago em", "Origem"}); err != nil {
			return err
		}
		money := func(value *int32) string {
			if value == nil {
				return ""
			}
			return strings.Replace(fmt.Sprintf("%.2f", float64(*value)/100), ".", ",", 1)
		}
		for rows.Next() {
			var start time.Time
			var client, service, professional, status, source string
			var price, deposit *int32
			var paid *time.Time
			if err := rows.Scan(&start, &client, &service, &professional, &status, &price, &deposit, &paid, &source); err != nil {
				return err
			}
			local := start.In(location)
			paidText := ""
			if paid != nil {
				paidText = paid.In(location).Format("02/01/2006 15:04")
			}
			origin := "Equipe"
			if source == "public" {
				origin = "Link"
			}
			if err := writer.Write([]string{local.Format("02/01/2006"), local.Format("15:04"), spreadsheetSafe(client), spreadsheetSafe(service),
				spreadsheetSafe(professional), financeStatus[status], money(price), money(deposit), paidText, origin}); err != nil {
				return err
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		writer.Flush()
		return writer.Error()
	})
}

// spreadsheetSafe evita que um nome começando com = + - @ vire fórmula na planilha.
func spreadsheetSafe(value string) string {
	if value != "" && strings.ContainsRune("=+-@\t\r", rune(value[0])) {
		return "'" + value
	}
	return value
}

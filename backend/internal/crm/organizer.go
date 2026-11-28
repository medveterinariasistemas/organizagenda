package crm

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

// ReactivationWindow é o prazo, após a mensagem de reativação aceita pelo
// WhatsApp, em que um novo agendamento da cliente conta como reativação.
const ReactivationWindow = 30 * 24 * time.Hour

// Terms são a mensalidade e a comissão (em pontos-base sobre a receita
// realizada que a organizadora gerou) combinadas com a dona do negócio.
type Terms struct {
	MonthlyFeeCents int64 `json:"monthly_fee_cents"`
	CommissionBps   int64 `json:"commission_bps"`
	Version         int64 `json:"version"`
}

type TermsInput struct {
	MonthlyFeeCents int64 `json:"monthly_fee_cents"`
	CommissionBps   int64 `json:"commission_bps"`
	ExpectedVersion int64 `json:"expected_version"`
}

// OrganizerMetrics é o resultado de uma organizadora em um negócio no mês.
// Agendamentos atribuídos = criados por ela + reativados pela automação que ela configurou.
type OrganizerMetrics struct {
	Created              int64 `json:"created"`
	CreatedCompleted     int64 `json:"created_completed"`
	CreatedCanceled      int64 `json:"created_canceled"`
	Reactivations        int64 `json:"reactivations"`
	LeadsCreated         int64 `json:"leads_created"`
	LeadsConverted       int64 `json:"leads_converted"`
	RevenueCents         int64 `json:"revenue_cents"`
	ExpectedCents        int64 `json:"expected_cents"`
	Unpriced             int64 `json:"unpriced"`
	CommissionCents      int64 `json:"commission_cents"`
	FeeDueCents          int64 `json:"fee_due_cents"`
	BusinessRevenueCents int64 `json:"business_revenue_cents"`
}

type OrganizerResult struct {
	AccountID   string           `json:"account_id"`
	AccountName string           `json:"account_name"`
	Terms       Terms            `json:"terms"`
	Metrics     OrganizerMetrics `json:"metrics"`
}

type OrganizerResults struct {
	Month       string            `json:"month"`
	Timezone    string            `json:"timezone"`
	CanEdit     bool              `json:"can_edit_terms"`
	Items       []OrganizerResult `json:"items"`
	GeneratedAt time.Time         `json:"generated_at"`
}

type BusinessResult struct {
	business.Workspace
	Terms   Terms            `json:"terms"`
	Metrics OrganizerMetrics `json:"metrics"`
}

type MyResults struct {
	Month  string           `json:"month"`
	Items  []BusinessResult `json:"items"`
	Totals OrganizerMetrics `json:"totals"`
}

func parseMonth(month string) (time.Time, bool) {
	start, err := time.Parse("2006-01", month)
	if err != nil || start.Format("2006-01") != month || start.Year() < 2000 || start.Year() > 2100 {
		return time.Time{}, false
	}
	return start, true
}

func monthPeriods(month time.Time, zone *time.Location) ([]time.Time, []time.Time, error) {
	periods, err := calendar.DatePeriods(month, month.AddDate(0, 1, 0), zone)
	if err != nil {
		return nil, nil, err
	}
	starts, ends := make([]time.Time, len(periods)), make([]time.Time, len(periods))
	for i, period := range periods {
		starts[i], ends[i] = period.Start, period.End
	}
	return starts, ends, nil
}

func readTerms(ctx context.Context, tx pgx.Tx, businessID, accountID string) (Terms, error) {
	var terms Terms
	err := tx.QueryRow(ctx, "SELECT monthly_fee_cents,commission_bps,version FROM organizer_terms WHERE business_id=$1 AND account_id=$2",
		businessID, accountID).Scan(&terms.MonthlyFeeCents, &terms.CommissionBps, &terms.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return Terms{}, nil
	}
	return terms, err
}

// organizerMetrics calcula o mês de uma organizadora (períodos já no fuso do negócio).
func organizerMetrics(ctx context.Context, tx pgx.Tx, businessID, accountID string, starts, ends []time.Time, terms Terms) (OrganizerMetrics, error) {
	var metrics OrganizerMetrics
	err := tx.QueryRow(ctx, `WITH periods AS (
			SELECT * FROM unnest($3::timestamptz[],$4::timestamptz[]) AS p(start_at,end_at)
		), month AS (
			SELECT a.* FROM appointments a WHERE a.business_id=$1
			AND EXISTS(SELECT 1 FROM periods p WHERE a.start_at>=p.start_at AND a.start_at<p.end_at)
		), reactivated AS (
			SELECT DISTINCT a.id,a.client_id FROM month a
			JOIN message_intents i ON i.business_id=a.business_id AND i.client_id=a.client_id AND i.kind='reactivation' AND i.authorizer_id=$2
			JOIN message_attempts m ON m.business_id=i.business_id AND m.intent_id=i.id AND m.accepted_at IS NOT NULL
			WHERE a.status<>'canceled' AND a.created_at>m.accepted_at AND a.created_at<=m.accepted_at+$5::interval
		), attributed AS (
			SELECT * FROM month a WHERE a.created_by=$2 OR a.id IN (SELECT id FROM reactivated)
		) SELECT
			(SELECT count(*) FROM month WHERE created_by=$2),
			(SELECT count(*) FROM month WHERE created_by=$2 AND status='completed'),
			(SELECT count(*) FROM month WHERE created_by=$2 AND status='canceled'),
			(SELECT count(DISTINCT client_id) FROM reactivated),
			(SELECT COALESCE(sum(price_cents),0) FROM attributed WHERE status='completed'),
			(SELECT COALESCE(sum(price_cents),0) FROM attributed WHERE status IN ('scheduled','confirmed')),
			(SELECT count(*) FROM attributed WHERE status='completed' AND price_cents IS NULL),
			(SELECT COALESCE(sum(price_cents),0) FROM month WHERE status='completed'),
			(SELECT count(*) FROM leads l WHERE l.business_id=$1 AND l.created_by=$2
				AND EXISTS(SELECT 1 FROM periods p WHERE l.created_at>=p.start_at AND l.created_at<p.end_at)),
			(SELECT count(*) FROM leads l WHERE l.business_id=$1 AND l.converted_by=$2
				AND EXISTS(SELECT 1 FROM periods p WHERE l.converted_at>=p.start_at AND l.converted_at<p.end_at))`,
		businessID, accountID, starts, ends, ReactivationWindow).Scan(&metrics.Created, &metrics.CreatedCompleted,
		&metrics.CreatedCanceled, &metrics.Reactivations, &metrics.RevenueCents, &metrics.ExpectedCents, &metrics.Unpriced,
		&metrics.BusinessRevenueCents, &metrics.LeadsCreated, &metrics.LeadsConverted)
	if err != nil {
		return OrganizerMetrics{}, err
	}
	metrics.CommissionCents = commission(metrics.RevenueCents, terms.CommissionBps)
	metrics.FeeDueCents = terms.MonthlyFeeCents + metrics.CommissionCents
	return metrics, nil
}

// commission aplica pontos-base sobre a receita, arredondando ao centavo.
func commission(revenue, bps int64) int64 {
	if revenue <= 0 || bps <= 0 {
		return 0
	}
	return (revenue*bps + 5000) / 10000
}

func hasRole(roles []business.Role, role business.Role) bool {
	for _, item := range roles {
		if item == role {
			return true
		}
	}
	return false
}

func accountRoles(ctx context.Context, tx pgx.Tx, businessID, accountID string) ([]business.Role, error) {
	var roles []business.Role
	err := tx.QueryRow(ctx, `SELECT COALESCE(array_agg(role ORDER BY role),'{}') FROM business_memberships
		WHERE business_id=$1 AND account_id=$2 AND active`, businessID, accountID).Scan(&roles)
	return roles, err
}

// OrganizerResults mostra o mês de cada organizadora do negócio. A dona vê
// todas e pode editar os termos; a organizadora vê só o próprio resultado.
func (s *Service) OrganizerResults(ctx context.Context, accountID, businessID, month string) (OrganizerResults, error) {
	start, ok := parseMonth(month)
	if !ok {
		return OrganizerResults{}, ErrInvalidInput
	}
	result := OrganizerResults{Month: month, Items: []OrganizerResult{}}
	if s.Clock != nil {
		result.GeneratedAt = s.Clock.Now().UTC().Truncate(time.Second)
	}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT timezone FROM businesses WHERE id=$1", businessID).Scan(&result.Timezone); err != nil {
			return err
		}
		zone, err := time.LoadLocation(result.Timezone)
		if err != nil {
			return err
		}
		starts, ends, err := monthPeriods(start, zone)
		if err != nil {
			return err
		}
		roles, err := accountRoles(ctx, tx, businessID, accountID)
		if err != nil {
			return err
		}
		result.CanEdit = hasRole(roles, business.Owner)
		rows, err := tx.Query(ctx, `SELECT a.id::text,a.name FROM business_memberships m JOIN accounts a ON a.id=m.account_id
			WHERE m.business_id=$1 AND m.role='organizer' AND m.active AND a.active AND ($2 OR a.id=$3)
			ORDER BY a.name,a.id`, businessID, result.CanEdit, accountID)
		if err != nil {
			return err
		}
		organizers, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (OrganizerResult, error) {
			var item OrganizerResult
			err := row.Scan(&item.AccountID, &item.AccountName)
			return item, err
		})
		if err != nil {
			return err
		}
		for _, item := range organizers {
			if item.Terms, err = readTerms(ctx, tx, businessID, item.AccountID); err != nil {
				return err
			}
			if item.Metrics, err = organizerMetrics(ctx, tx, businessID, item.AccountID, starts, ends, item.Terms); err != nil {
				return err
			}
			result.Items = append(result.Items, item)
		}
		return nil
	})
	if err != nil {
		return OrganizerResults{}, err
	}
	return result, nil
}

// SetOrganizerTerms grava mensalidade e comissão de uma organizadora (só a dona).
// ExpectedVersion 0 cria os termos; senão, precisa ser a versão atual.
func (s *Service) SetOrganizerTerms(ctx context.Context, accountID, requestID, businessID, organizerID string, input TermsInput) (Terms, error) {
	if !httpapi.ValidID(organizerID) {
		return Terms{}, ErrNotFound
	}
	if input.MonthlyFeeCents < 0 || input.MonthlyFeeCents > 100_000_000 || input.CommissionBps < 0 || input.CommissionBps > 10_000 || input.ExpectedVersion < 0 {
		return Terms{}, ErrInvalidInput
	}
	var result Terms
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID, business.Owner); err != nil {
			return nil, err
		}
		var member string
		err := tx.QueryRow(ctx, `SELECT m.id::text FROM business_memberships m JOIN accounts a ON a.id=m.account_id
			WHERE m.business_id=$1 AND m.account_id=$2 AND m.role='organizer' AND m.active AND a.active FOR SHARE OF m`,
			businessID, organizerID).Scan(&member)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if input.ExpectedVersion == 0 {
			err = tx.QueryRow(ctx, `INSERT INTO organizer_terms(business_id,account_id,monthly_fee_cents,commission_bps,updated_by)
				VALUES($1,$2,$3,$4,$5) ON CONFLICT (business_id,account_id) DO NOTHING
				RETURNING monthly_fee_cents,commission_bps,version`, businessID, organizerID, input.MonthlyFeeCents, input.CommissionBps, accountID).
				Scan(&result.MonthlyFeeCents, &result.CommissionBps, &result.Version)
		} else {
			err = tx.QueryRow(ctx, `UPDATE organizer_terms SET monthly_fee_cents=$3,commission_bps=$4,updated_by=$5,
				updated_at=clock_timestamp(),version=version+1 WHERE business_id=$1 AND account_id=$2 AND version=$6
				RETURNING monthly_fee_cents,commission_bps,version`, businessID, organizerID, input.MonthlyFeeCents, input.CommissionBps,
				accountID, input.ExpectedVersion).Scan(&result.MonthlyFeeCents, &result.CommissionBps, &result.Version)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrVersionConflict
		}
		if err != nil {
			return nil, err
		}
		event := store.AuditEvent{ActorID: accountID, Origin: store.OriginAccount, BusinessID: businessID, ResourceType: "membership",
			ResourceID: member, Action: "organizer_terms.updated", Version: &result.Version, RequestID: requestID}
		if input.ExpectedVersion > 0 {
			event.PreviousVersion = &input.ExpectedVersion
		}
		return []store.AuditEvent{event}, nil
	})
	return result, err
}

// MyResults soma o mês da própria organizadora em todos os negócios em que
// ela organiza a agenda. O mês é interpretado no fuso de cada negócio.
func (s *Service) MyResults(ctx context.Context, accountID, month string) (MyResults, error) {
	start, ok := parseMonth(month)
	if !ok {
		return MyResults{}, ErrInvalidInput
	}
	result := MyResults{Month: month, Items: []BusinessResult{}}
	workspaces := &business.Service{DB: s.DB}
	page := httpapi.Page{Limit: 100}
	for {
		listed, err := workspaces.ListWorkspaces(ctx, accountID, page)
		if err != nil {
			return MyResults{}, err
		}
		for _, workspace := range listed.Items {
			if !hasRole(workspace.Roles, business.Organizer) {
				continue
			}
			item := BusinessResult{Workspace: workspace}
			err := business.View(ctx, s.DB, accountID, workspace.ID, func(tx pgx.Tx) error {
				zone, err := time.LoadLocation(workspace.Timezone)
				if err != nil {
					return err
				}
				starts, ends, err := monthPeriods(start, zone)
				if err != nil {
					return err
				}
				if item.Terms, err = readTerms(ctx, tx, workspace.ID, accountID); err != nil {
					return err
				}
				item.Metrics, err = organizerMetrics(ctx, tx, workspace.ID, accountID, starts, ends, item.Terms)
				return err
			})
			if errors.Is(err, business.ErrNotFound) {
				continue
			}
			if err != nil {
				return MyResults{}, err
			}
			result.Items = append(result.Items, item)
			totals, metrics := &result.Totals, item.Metrics
			totals.Created += metrics.Created
			totals.CreatedCompleted += metrics.CreatedCompleted
			totals.CreatedCanceled += metrics.CreatedCanceled
			totals.Reactivations += metrics.Reactivations
			totals.LeadsCreated += metrics.LeadsCreated
			totals.LeadsConverted += metrics.LeadsConverted
			totals.RevenueCents += metrics.RevenueCents
			totals.ExpectedCents += metrics.ExpectedCents
			totals.Unpriced += metrics.Unpriced
			totals.CommissionCents += metrics.CommissionCents
			totals.FeeDueCents += metrics.FeeDueCents
			totals.BusinessRevenueCents += metrics.BusinessRevenueCents
		}
		if listed.NextCursor == "" {
			break
		}
		next, err := httpapi.ParsePage(map[string][]string{"limit": {"100"}, "cursor": {listed.NextCursor}})
		if err != nil {
			return MyResults{}, err
		}
		page = next
	}
	return result, nil
}

// AttributedAppointment é uma linha do relatório da organizadora.
type AttributedAppointment struct {
	ID               string    `json:"id"`
	Start            time.Time `json:"start"`
	ClientName       string    `json:"client_name"`
	ServiceName      string    `json:"service_name"`
	ProfessionalName string    `json:"professional_name"`
	Status           string    `json:"status"`
	PriceCents       *int32    `json:"price_cents"`
	// Reason: created (ela criou) ou reactivation (voltou pela reativação configurada por ela).
	Reason string `json:"reason"`
}

type OrganizerReport struct {
	Month        string                  `json:"month"`
	Timezone     string                  `json:"timezone"`
	CanEdit      bool                    `json:"can_edit_terms"`
	GeneratedAt  time.Time               `json:"generated_at"`
	BusinessName string                  `json:"business_name"`
	Organizer    OrganizerResult         `json:"organizer"`
	Appointments []AttributedAppointment `json:"appointments"`
}

// OrganizerReport junta o resultado do mês de uma organizadora e os atendimentos
// atribuídos a ela, para o relatório mensal. A dona vê qualquer organizadora; a
// organizadora, só o próprio relatório.
func (s *Service) OrganizerReport(ctx context.Context, accountID, businessID, organizerID, month string) (OrganizerReport, error) {
	if !httpapi.ValidID(organizerID) {
		return OrganizerReport{}, ErrNotFound
	}
	results, err := s.OrganizerResults(ctx, accountID, businessID, month)
	if err != nil {
		return OrganizerReport{}, err
	}
	report := OrganizerReport{Month: results.Month, Timezone: results.Timezone, CanEdit: results.CanEdit,
		GeneratedAt: results.GeneratedAt, Appointments: []AttributedAppointment{}}
	found := false
	for _, item := range results.Items {
		if item.AccountID == organizerID {
			report.Organizer, found = item, true
		}
	}
	if !found {
		return OrganizerReport{}, ErrNotFound
	}
	start, _ := parseMonth(month)
	err = business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT name FROM businesses WHERE id=$1", businessID).Scan(&report.BusinessName); err != nil {
			return err
		}
		zone, err := time.LoadLocation(results.Timezone)
		if err != nil {
			return err
		}
		starts, ends, err := monthPeriods(start, zone)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `WITH periods AS (
				SELECT * FROM unnest($3::timestamptz[],$4::timestamptz[]) AS p(start_at,end_at)
			), month AS (
				SELECT a.* FROM appointments a WHERE a.business_id=$1
				AND EXISTS(SELECT 1 FROM periods p WHERE a.start_at>=p.start_at AND a.start_at<p.end_at)
			), reactivated AS (
				SELECT DISTINCT a.id FROM month a
				JOIN message_intents i ON i.business_id=a.business_id AND i.client_id=a.client_id AND i.kind='reactivation' AND i.authorizer_id=$2
				JOIN message_attempts m ON m.business_id=i.business_id AND m.intent_id=i.id AND m.accepted_at IS NOT NULL
				WHERE a.status<>'canceled' AND a.created_at>m.accepted_at AND a.created_at<=m.accepted_at+$5::interval
			)
			SELECT a.id::text,a.start_at,a.client_name_snapshot,a.service_name_snapshot,a.professional_name_snapshot,a.status,a.price_cents,
				CASE WHEN a.created_by=$2 THEN 'created' ELSE 'reactivation' END
			FROM month a WHERE a.created_by=$2 OR a.id IN (SELECT id FROM reactivated)
			ORDER BY a.start_at,a.id LIMIT 1000`, businessID, organizerID, starts, ends, ReactivationWindow)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AttributedAppointment, error) {
			var item AttributedAppointment
			err := row.Scan(&item.ID, &item.Start, &item.ClientName, &item.ServiceName, &item.ProfessionalName, &item.Status, &item.PriceCents, &item.Reason)
			item.Start = item.Start.UTC()
			return item, err
		})
		if items != nil {
			report.Appointments = items
		}
		return err
	})
	if err != nil {
		return OrganizerReport{}, err
	}
	return report, nil
}

// ProfessionalResult é o mês de uma profissional: atendimentos realizados, receita e comissão.
type ProfessionalResult struct {
	ProfessionalID string `json:"professional_id"`
	Name           string `json:"name"`
	Active         bool   `json:"active"`
	CommissionBps  int32  `json:"commission_bps"`
	Version        int64  `json:"version"`
	ProfessionalTotals
}

// ProfessionalTotals são os números do mês (de uma profissional ou da equipe).
type ProfessionalTotals struct {
	Completed       int64 `json:"completed"`
	NoShow          int64 `json:"no_show"`
	RevenueCents    int64 `json:"revenue_cents"`
	Unpriced        int64 `json:"unpriced"`
	CommissionCents int64 `json:"commission_cents"`
}

type ProfessionalResults struct {
	Month  string               `json:"month"`
	Items  []ProfessionalResult `json:"items"`
	Totals ProfessionalTotals   `json:"totals"`
}

// ProfessionalResults calcula a comissão das profissionais no mês (somente a responsável).
func (s *Service) ProfessionalResults(ctx context.Context, accountID, businessID, month string) (ProfessionalResults, error) {
	start, ok := parseMonth(month)
	if !ok {
		return ProfessionalResults{}, ErrInvalidInput
	}
	result := ProfessionalResults{Month: month, Items: []ProfessionalResult{}}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		roles, err := accountRoles(ctx, tx, businessID, accountID)
		if err != nil {
			return err
		}
		if !hasRole(roles, business.Owner) {
			return business.ErrNotFound
		}
		var timezone string
		if err := tx.QueryRow(ctx, "SELECT timezone FROM businesses WHERE id=$1", businessID).Scan(&timezone); err != nil {
			return err
		}
		zone, err := time.LoadLocation(timezone)
		if err != nil {
			return err
		}
		starts, ends, err := monthPeriods(start, zone)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `WITH periods AS (
				SELECT * FROM unnest($2::timestamptz[],$3::timestamptz[]) AS p(start_at,end_at)
			), month AS (
				SELECT a.* FROM appointments a WHERE a.business_id=$1
				AND EXISTS(SELECT 1 FROM periods p WHERE a.start_at>=p.start_at AND a.start_at<p.end_at)
			)
			SELECT p.id::text,p.name,p.active,p.commission_bps,p.version,
				count(m.id) FILTER (WHERE m.status='completed'),
				count(m.id) FILTER (WHERE m.status='no_show'),
				COALESCE(sum(m.price_cents) FILTER (WHERE m.status='completed'),0),
				count(m.id) FILTER (WHERE m.status='completed' AND m.price_cents IS NULL)
			FROM professionals p LEFT JOIN month m ON m.professional_id=p.id
			WHERE p.business_id=$1
			GROUP BY p.id HAVING p.active OR count(m.id)>0
			ORDER BY p.name,p.id`, businessID, starts, ends)
		if err != nil {
			return err
		}
		items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ProfessionalResult, error) {
			var item ProfessionalResult
			err := row.Scan(&item.ProfessionalID, &item.Name, &item.Active, &item.CommissionBps, &item.Version, &item.Completed, &item.NoShow, &item.RevenueCents, &item.Unpriced)
			item.CommissionCents = commission(item.RevenueCents, int64(item.CommissionBps))
			return item, err
		})
		if err != nil {
			return err
		}
		for _, item := range items {
			result.Items = append(result.Items, item)
			result.Totals.Completed += item.Completed
			result.Totals.NoShow += item.NoShow
			result.Totals.RevenueCents += item.RevenueCents
			result.Totals.Unpriced += item.Unpriced
			result.Totals.CommissionCents += item.CommissionCents
		}
		return nil
	})
	if err != nil {
		return ProfessionalResults{}, err
	}
	return result, nil
}

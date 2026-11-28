package crm

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

// ErrLeadState indica uma mudança de etapa que o funil não permite
// (por exemplo, editar a etapa de um lead já convertido em cliente).
var ErrLeadState = errors.New("lead stage change not allowed")

type LeadStage string

const (
	LeadContact    LeadStage = "contact"
	LeadInterested LeadStage = "interested"
	LeadBooked     LeadStage = "booked"
	LeadLost       LeadStage = "lost"
)

// LeadSources são as origens aceitas para um lead.
var LeadSources = []string{"instagram", "whatsapp", "referral", "google", "walk_in", "other"}

// MaxLeadsPerStage limita a listagem de cada coluna do funil.
const MaxLeadsPerStage = 100

type Lead struct {
	ID            string     `json:"id"`
	BusinessID    string     `json:"business_id"`
	Name          string     `json:"name"`
	Phone         string     `json:"phone,omitempty"`
	Source        string     `json:"source"`
	Stage         LeadStage  `json:"stage"`
	NextStep      string     `json:"next_step"`
	NextStepOn    *string    `json:"next_step_on"`
	Notes         string     `json:"notes"`
	LostReason    string     `json:"lost_reason"`
	ClientID      *string    `json:"client_id"`
	CreatedBy     string     `json:"created_by"`
	CreatedByName string     `json:"created_by_name"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	ConvertedAt   *time.Time `json:"converted_at"`
	Version       int64      `json:"version"`
}

type LeadInput struct {
	Name       string    `json:"name"`
	Phone      string    `json:"phone,omitempty"`
	Source     string    `json:"source"`
	Stage      LeadStage `json:"stage,omitempty"`
	NextStep   string    `json:"next_step,omitempty"`
	NextStepOn string    `json:"next_step_on,omitempty"`
	Notes      string    `json:"notes,omitempty"`
}

// LeadUpdate altera só os campos enviados. Etapa "booked" só por conversão.
type LeadUpdate struct {
	Name            *string    `json:"name"`
	Phone           *string    `json:"phone"`
	Source          *string    `json:"source"`
	Stage           *LeadStage `json:"stage"`
	NextStep        *string    `json:"next_step"`
	NextStepOn      *string    `json:"next_step_on"`
	Notes           *string    `json:"notes"`
	LostReason      *string    `json:"lost_reason"`
	ExpectedVersion int64      `json:"expected_version"`
}

type LeadConversion struct {
	ClientID        string `json:"client_id,omitempty"`
	ExpectedVersion int64  `json:"expected_version"`
}

type LeadConversionResult struct {
	Lead          Lead   `json:"lead"`
	Client        Client `json:"client"`
	ClientCreated bool   `json:"client_created"`
}

type LeadColumn struct {
	Stage LeadStage `json:"stage"`
	Total int64     `json:"total"`
	Items []Lead    `json:"items"`
}

type LeadBoard struct {
	Columns []LeadColumn `json:"columns"`
}

const leadColumns = `l.id::text,l.business_id::text,l.name,COALESCE(l.phone,''),l.source,l.stage,l.next_step,
	to_char(l.next_step_on,'YYYY-MM-DD'),l.notes,l.lost_reason,l.client_id::text,l.created_by::text,a.name,
	l.created_at,l.updated_at,l.converted_at,l.version`

const leadFrom = ` FROM leads l JOIN accounts a ON a.id=l.created_by `

func scanLead(row pgx.Row) (Lead, error) {
	var item Lead
	err := row.Scan(&item.ID, &item.BusinessID, &item.Name, &item.Phone, &item.Source, &item.Stage, &item.NextStep,
		&item.NextStepOn, &item.Notes, &item.LostReason, &item.ClientID, &item.CreatedBy, &item.CreatedByName,
		&item.CreatedAt, &item.UpdatedAt, &item.ConvertedAt, &item.Version)
	item.CreatedAt, item.UpdatedAt = item.CreatedAt.UTC(), item.UpdatedAt.UTC()
	if item.ConvertedAt != nil {
		converted := item.ConvertedAt.UTC()
		item.ConvertedAt = &converted
	}
	return item, err
}

func validSource(source string) bool {
	for _, known := range LeadSources {
		if source == known {
			return true
		}
	}
	return false
}

// validText aceita texto livre curto (sem caracteres de controle além de quebra de linha).
func validText(value string, limit int, multiline bool) bool {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > limit {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) && !(multiline && (character == '\n' || character == '\t')) {
			return false
		}
	}
	return true
}

func validDay(value string) bool {
	if value == "" {
		return true
	}
	day, err := time.Parse(time.DateOnly, value)
	return err == nil && day.Format(time.DateOnly) == value && day.Year() >= 2000 && day.Year() <= 2100
}

func leadEvent(accountID, requestID string, item Lead, action string) store.AuditEvent {
	return store.AuditEvent{ActorID: accountID, Origin: store.OriginAccount, BusinessID: item.BusinessID,
		ResourceType: "lead", ResourceID: item.ID, Action: action, Version: &item.Version, RequestID: requestID}
}

func readLead(ctx context.Context, tx pgx.Tx, businessID, leadID string) (Lead, error) {
	item, err := scanLead(tx.QueryRow(ctx, "SELECT "+leadColumns+leadFrom+"WHERE l.business_id=$1 AND l.id=$2", businessID, leadID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Lead{}, ErrNotFound
	}
	return item, err
}

func (s *Service) CreateLead(ctx context.Context, accountID, requestID, businessID string, input LeadInput) (Lead, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.NextStep = strings.TrimSpace(input.NextStep)
	input.Notes = strings.TrimSpace(input.Notes)
	if input.Stage == "" {
		input.Stage = LeadContact
	}
	if !business.ValidName(input.Name) || !validSource(input.Source) || (input.Stage != LeadContact && input.Stage != LeadInterested) ||
		!validText(input.NextStep, 200, false) || !validText(input.Notes, 2000, true) || !validDay(input.NextStepOn) {
		return Lead{}, ErrInvalidInput
	}
	phone, err := NormalizePhone(input.Phone)
	if err != nil {
		return Lead{}, err
	}
	var result Lead
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		id := httpapi.NewID()
		if _, err := tx.Exec(ctx, `INSERT INTO leads(id,business_id,name,phone,source,stage,next_step,next_step_on,notes,created_by)
			VALUES($1,$2,$3,NULLIF($4,''),$5,$6,$7,NULLIF($8,'')::date,$9,$10)`,
			id, businessID, input.Name, phone, input.Source, input.Stage, input.NextStep, input.NextStepOn, input.Notes, accountID); err != nil {
			return nil, err
		}
		var err error
		if result, err = readLead(ctx, tx, businessID, id); err != nil {
			return nil, err
		}
		return []store.AuditEvent{leadEvent(accountID, requestID, result, "lead.created")}, nil
	})
	return result, err
}

func (s *Service) UpdateLead(ctx context.Context, accountID, requestID, businessID, leadID string, input LeadUpdate) (Lead, error) {
	if !httpapi.ValidID(leadID) {
		return Lead{}, ErrNotFound
	}
	if input.ExpectedVersion <= 0 || (input.Name == nil && input.Phone == nil && input.Source == nil && input.Stage == nil &&
		input.NextStep == nil && input.NextStepOn == nil && input.Notes == nil && input.LostReason == nil) {
		return Lead{}, ErrInvalidInput
	}
	trim := func(value *string) {
		if value != nil {
			*value = strings.TrimSpace(*value)
		}
	}
	trim(input.Name)
	trim(input.NextStep)
	trim(input.Notes)
	trim(input.LostReason)
	if (input.Name != nil && !business.ValidName(*input.Name)) || (input.Source != nil && !validSource(*input.Source)) ||
		(input.Stage != nil && *input.Stage != LeadContact && *input.Stage != LeadInterested && *input.Stage != LeadLost) ||
		(input.NextStep != nil && !validText(*input.NextStep, 200, false)) || (input.Notes != nil && !validText(*input.Notes, 2000, true)) ||
		(input.LostReason != nil && !validText(*input.LostReason, 200, false)) || (input.NextStepOn != nil && !validDay(*input.NextStepOn)) {
		return Lead{}, ErrInvalidInput
	}
	if input.Phone != nil {
		phone, err := NormalizePhone(*input.Phone)
		if err != nil {
			return Lead{}, err
		}
		input.Phone = &phone
	}
	var result Lead
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		var stage LeadStage
		var version int64
		err := tx.QueryRow(ctx, "SELECT stage,version FROM leads WHERE business_id=$1 AND id=$2 FOR UPDATE", businessID, leadID).Scan(&stage, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if version != input.ExpectedVersion {
			return nil, ErrVersionConflict
		}
		if stage == LeadBooked && input.Stage != nil && *input.Stage != LeadBooked {
			return nil, ErrLeadState
		}
		if _, err := tx.Exec(ctx, `UPDATE leads SET name=COALESCE($1,name),
			phone=CASE WHEN $2::text IS NULL THEN phone ELSE NULLIF($2,'') END,
			source=COALESCE($3,source),stage=COALESCE($4,stage),next_step=COALESCE($5,next_step),
			next_step_on=CASE WHEN $6::text IS NULL THEN next_step_on ELSE NULLIF($6,'')::date END,
			notes=COALESCE($7,notes),
			lost_reason=CASE WHEN COALESCE($4,stage)<>'lost' THEN '' ELSE COALESCE($8,lost_reason) END,
			updated_at=clock_timestamp(),version=version+1
			WHERE business_id=$9 AND id=$10`, input.Name, input.Phone, input.Source, input.Stage, input.NextStep,
			input.NextStepOn, input.Notes, input.LostReason, businessID, leadID); err != nil {
			return nil, err
		}
		if result, err = readLead(ctx, tx, businessID, leadID); err != nil {
			return nil, err
		}
		event := leadEvent(accountID, requestID, result, "lead.updated")
		event.PreviousVersion = &input.ExpectedVersion
		return []store.AuditEvent{event}, nil
	})
	return result, err
}

// ConvertLead transforma o lead em cliente: vincula a cliente indicada, ou a
// cliente do negócio com o mesmo telefone, ou cria uma nova. O lead vai para "booked".
func (s *Service) ConvertLead(ctx context.Context, accountID, requestID, businessID, leadID string, input LeadConversion) (LeadConversionResult, error) {
	if !httpapi.ValidID(leadID) {
		return LeadConversionResult{}, ErrNotFound
	}
	if input.ExpectedVersion <= 0 || (input.ClientID != "" && !httpapi.ValidID(input.ClientID)) {
		return LeadConversionResult{}, ErrInvalidInput
	}
	var result LeadConversionResult
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, accountID, businessID); err != nil {
			return nil, err
		}
		var name, phone string
		var stage LeadStage
		var version int64
		err := tx.QueryRow(ctx, "SELECT name,COALESCE(phone,''),stage,version FROM leads WHERE business_id=$1 AND id=$2 FOR UPDATE",
			businessID, leadID).Scan(&name, &phone, &stage, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if version != input.ExpectedVersion {
			return nil, ErrVersionConflict
		}
		if stage == LeadBooked {
			return nil, ErrLeadState
		}
		var events []store.AuditEvent
		clientID := input.ClientID
		if clientID == "" && phone != "" {
			err := tx.QueryRow(ctx, "SELECT id::text FROM clients WHERE business_id=$1 AND phone=$2 ORDER BY id LIMIT 1", businessID, phone).Scan(&clientID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, err
			}
		}
		if clientID == "" {
			client, err := scanClient(tx.QueryRow(ctx, `INSERT INTO clients(id,business_id,name,phone)
				VALUES($1,$2,$3,NULLIF($4,'')) RETURNING `+clientColumns, httpapi.NewID(), businessID, name, phone))
			if err != nil {
				return nil, err
			}
			result.Client, result.ClientCreated = client, true
			clientID = client.ID
			events = append(events, clientEvent(accountID, requestID, client, "client.created"))
		} else {
			client, err := scanClient(tx.QueryRow(ctx, "SELECT "+clientColumns+" FROM clients WHERE business_id=$1 AND id=$2 FOR SHARE", businessID, clientID))
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrNotFound
			}
			if err != nil {
				return nil, err
			}
			result.Client = client
		}
		if _, err := tx.Exec(ctx, `UPDATE leads SET stage='booked',client_id=$1,converted_by=$2,converted_at=clock_timestamp(),
			lost_reason='',updated_at=clock_timestamp(),version=version+1 WHERE business_id=$3 AND id=$4`,
			clientID, accountID, businessID, leadID); err != nil {
			return nil, err
		}
		if result.Lead, err = readLead(ctx, tx, businessID, leadID); err != nil {
			return nil, err
		}
		event := leadEvent(accountID, requestID, result.Lead, "lead.converted")
		event.PreviousVersion = &input.ExpectedVersion
		return append(events, event), nil
	})
	return result, err
}

// ListLeads devolve o funil em colunas. Etapas abertas vêm pelo próximo passo
// (mais urgente primeiro); agendados e perdidos, pelos mais recentes.
func (s *Service) ListLeads(ctx context.Context, accountID, businessID, query string) (LeadBoard, error) {
	query = strings.TrimSpace(query)
	if query != "" && !business.ValidName(query) {
		return LeadBoard{}, ErrInvalidInput
	}
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query)
	result := LeadBoard{Columns: []LeadColumn{}}
	err := business.View(ctx, s.DB, accountID, businessID, func(tx pgx.Tx) error {
		for _, stage := range []LeadStage{LeadContact, LeadInterested, LeadBooked, LeadLost} {
			column := LeadColumn{Stage: stage, Items: []Lead{}}
			filter := ` WHERE l.business_id=$1 AND l.stage=$2 AND (l.name ILIKE $3 ESCAPE '\' OR ($4<>'' AND l.phone LIKE '%'||$4||'%'))`
			args := []any{businessID, stage, "%" + escaped + "%", phoneSearchTerm(query)}
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM leads l"+filter, args...).Scan(&column.Total); err != nil {
				return err
			}
			order := " ORDER BY l.next_step_on NULLS LAST,l.updated_at DESC,l.id"
			if stage == LeadBooked || stage == LeadLost {
				order = " ORDER BY l.updated_at DESC,l.id"
			}
			rows, err := tx.Query(ctx, "SELECT "+leadColumns+leadFrom+strings.TrimPrefix(filter, " ")+order+" LIMIT $5",
				append(args, MaxLeadsPerStage)...)
			if err != nil {
				return err
			}
			items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Lead, error) { return scanLead(row) })
			if err != nil {
				return err
			}
			if items != nil {
				column.Items = items
			}
			result.Columns = append(result.Columns, column)
		}
		return nil
	})
	if err != nil {
		return LeadBoard{}, err
	}
	return result, nil
}

package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/store"
)

var (
	ErrTemplateUnavailable = errors.New("campaign template is not approved, reviewed or suitable for this purpose")
	ErrEmptyAudience       = errors.New("campaign audience contains no matching clients")
	ErrCampaignState       = errors.New("campaign state does not allow this command")
)

type Audience struct {
	Mode         string   `json:"mode"`
	ClientIDs    []string `json:"client_ids,omitempty"`
	ServiceID    string   `json:"service_id,omitempty"`
	InactiveDays *int32   `json:"inactive_days,omitempty"`
	History      string   `json:"history"`
}

func normalizeAudience(input Audience) (Audience, error) {
	filter, err := crm.NormalizeSegmentFilter(crm.SegmentQuery{ServiceID: input.ServiceID, InactiveDays: input.InactiveDays, History: input.History})
	if err != nil || (input.Mode != "segment" && input.Mode != "clients") || (input.Mode == "segment" && len(input.ClientIDs) > 0) ||
		(input.Mode == "clients" && len(input.ClientIDs) == 0) {
		return Audience{}, ErrInvalidInput
	}
	input.History = filter.History
	input.ClientIDs = append([]string(nil), input.ClientIDs...)
	for index, id := range input.ClientIDs {
		if !httpapi.ValidID(id) {
			return Audience{}, ErrInvalidInput
		}
		input.ClientIDs[index] = strings.ToLower(id)
	}
	slices.Sort(input.ClientIDs)
	input.ClientIDs = slices.Compact(input.ClientIDs)
	return input, nil
}

func validateAudienceScope(ctx context.Context, tx pgx.Tx, businessID string, audience Audience) error {
	if audience.ServiceID != "" {
		var found bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM services WHERE business_id=$1 AND id=$2)", businessID, audience.ServiceID).Scan(&found); err != nil {
			return err
		}
		if !found {
			return crm.ErrNotFound
		}
	}
	if audience.Mode == "clients" {
		var count int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM clients WHERE business_id=$1 AND id=ANY($2::uuid[])", businessID, audience.ClientIDs).Scan(&count); err != nil {
			return err
		}
		if count != len(audience.ClientIDs) {
			return crm.ErrNotFound
		}
	}
	return nil
}

const campaignAudienceSQL = `SELECT * FROM (` + crm.SegmentSelectionSQL + `) a
	WHERE ($6::uuid[] IS NULL OR a.id::uuid=ANY($6::uuid[]))`

func audienceArguments(businessID string, audience Audience, asOf time.Time) []any {
	var ids []string
	if audience.Mode == "clients" {
		ids = audience.ClientIDs
	}
	return []any{businessID, audience.History, audience.ServiceID, audience.InactiveDays, asOf, ids}
}

type campaignTemplate struct {
	ID, ChannelID, Name, Language, ContentHash string
	Version                                    int64
}

func loadCampaignTemplate(ctx context.Context, tx pgx.Tx, businessID, templateID string) (campaignTemplate, error) {
	return loadCampaignTemplateState(ctx, tx, businessID, templateID, true)
}

func loadCampaignTemplateState(ctx context.Context, tx pgx.Tx, businessID, templateID string, requireUsable bool) (campaignTemplate, error) {
	return loadPurposeTemplateState(ctx, tx, businessID, templateID, Campaign, requireUsable)
}

func loadPurposeTemplateState(ctx context.Context, tx pgx.Tx, businessID, templateID string, expectedPurpose Purpose, requireUsable bool) (campaignTemplate, error) {
	channel, err := scanChannel(tx.QueryRow(ctx, "SELECT "+channelColumns+" FROM whatsapp_channels WHERE business_id=$1 FOR SHARE", businessID))
	if errors.Is(err, pgx.ErrNoRows) {
		return campaignTemplate{}, ErrNotConfigured
	}
	if err != nil {
		return campaignTemplate{}, err
	}
	if requireUsable && !channel.Active {
		return campaignTemplate{}, ErrChannelUnavailable
	}
	var template campaignTemplate
	var purpose Purpose
	var category, approval, reason string
	var enabled bool
	err = tx.QueryRow(ctx, `SELECT id::text,channel_id::text,name,language,reviewed_content_hash,version,purpose,category,approval_status,blocked_reason,enabled
		FROM message_templates WHERE business_id=$1 AND id=$2 AND channel_id=$3 FOR SHARE`, businessID, templateID, channel.ID).
		Scan(&template.ID, &template.ChannelID, &template.Name, &template.Language, &template.ContentHash, &template.Version, &purpose, &category, &approval, &reason, &enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return campaignTemplate{}, crm.ErrNotFound
	}
	if err != nil {
		return campaignTemplate{}, err
	}
	expectedCategory := "MARKETING"
	if expectedPurpose == Reminder {
		expectedCategory = "UTILITY"
	}
	if purpose != expectedPurpose || (requireUsable && (category != expectedCategory || approval != "APPROVED" || reason != "" || !enabled)) {
		return campaignTemplate{}, ErrTemplateUnavailable
	}
	return template, nil
}

type CampaignPreviewInput struct {
	TemplateID string   `json:"template_id"`
	Audience   Audience `json:"audience"`
}

type CampaignExclusionCount struct {
	Reason string `json:"reason"`
	Count  int64  `json:"count"`
}

type CampaignPreview struct {
	AsOf       time.Time                `json:"as_of"`
	Matched    int64                    `json:"matched"`
	Eligible   int64                    `json:"eligible"`
	Exclusions []CampaignExclusionCount `json:"exclusions"`
}

func (s *Service) PreviewCampaign(ctx context.Context, actorID, businessID string, input CampaignPreviewInput) (CampaignPreview, error) {
	audience, err := normalizeAudience(input.Audience)
	if err != nil || !httpapi.ValidID(input.TemplateID) {
		return CampaignPreview{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return CampaignPreview{}, fmt.Errorf("campaign clock is not configured")
	}
	result := CampaignPreview{AsOf: s.Clock.Now().UTC().Truncate(time.Microsecond), Exclusions: []CampaignExclusionCount{}}
	err = business.View(ctx, s.DB, actorID, businessID, func(tx pgx.Tx) error {
		if _, err := loadCampaignTemplate(ctx, tx, businessID, input.TemplateID); err != nil {
			return err
		}
		if err := validateAudienceScope(ctx, tx, businessID, audience); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `WITH audience AS (`+campaignAudienceSQL+`), reasons AS (
			SELECT CASE
				WHEN a.phone='' THEN 'missing_destination'
				WHEN e.id IS NULL OR e.state<>'granted' OR e.destination<>a.phone THEN 'consent_required'
				WHEN g.reserved_campaign_attempt_id IS NOT NULL THEN 'campaign_pending_reconciliation'
				WHEN g.last_campaign_accepted_at IS NOT NULL AND $5::timestamptz<g.last_campaign_accepted_at+INTERVAL '168 hours' THEN 'campaign_frequency'
				ELSE '' END AS reason FROM audience a
			JOIN client_dispatch_gates g ON g.business_id=a.business_id::uuid AND g.client_id=a.id::uuid
			LEFT JOIN client_consents p ON p.business_id=a.business_id::uuid AND p.client_id=a.id::uuid AND p.purpose='campaign' AND p.destination_version=a.destination_version
			LEFT JOIN consent_events e ON e.id=p.last_event_id)
			SELECT reason,count(*) FROM reasons GROUP BY reason ORDER BY reason`, audienceArguments(businessID, audience, result.AsOf)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var reason string
			var count int64
			if err := rows.Scan(&reason, &count); err != nil {
				return err
			}
			result.Matched += count
			if reason == "" {
				result.Eligible = count
			} else {
				result.Exclusions = append(result.Exclusions, CampaignExclusionCount{Reason: reason, Count: count})
			}
		}
		return rows.Err()
	})
	return result, err
}

type CampaignInput struct {
	TemplateID string   `json:"template_id"`
	Audience   Audience `json:"audience"`
	SendAt     string   `json:"send_at"`
}

type CampaignRecord struct {
	ID               string    `json:"id"`
	BusinessID       string    `json:"business_id"`
	AuthorizerID     string    `json:"authorizer_id"`
	ChannelID        string    `json:"channel_id"`
	TemplateID       string    `json:"template_id"`
	TemplateVersion  int64     `json:"template_version"`
	TemplateName     string    `json:"template_name"`
	TemplateLanguage string    `json:"template_language"`
	Audience         Audience  `json:"audience"`
	SendAt           time.Time `json:"send_at"`
	Status           string    `json:"status"`
	RecipientCount   int64     `json:"recipient_count"`
	Version          int64     `json:"version"`
	Timezone         string    `json:"timezone"`
}

const campaignColumns = `c.id::text,c.business_id::text,c.authorizer_id::text,c.channel_id::text,c.template_id::text,
	c.template_version,c.template_name,c.template_language,c.audience,c.send_at,c.status,c.recipient_count,c.version,b.timezone`
const campaignSource = ` FROM campaigns c JOIN businesses b ON b.id=c.business_id `

func scanCampaign(row pgx.Row) (CampaignRecord, error) {
	var record CampaignRecord
	err := row.Scan(&record.ID, &record.BusinessID, &record.AuthorizerID, &record.ChannelID, &record.TemplateID, &record.TemplateVersion,
		&record.TemplateName, &record.TemplateLanguage, &record.Audience, &record.SendAt, &record.Status, &record.RecipientCount, &record.Version, &record.Timezone)
	record.SendAt = record.SendAt.UTC()
	return record, err
}

func campaignEvent(actorID, requestID string, record CampaignRecord, action string) store.AuditEvent {
	return store.AuditEvent{ActorID: actorID, Origin: store.OriginAccount, BusinessID: record.BusinessID, ResourceType: "campaign",
		ResourceID: record.ID, Action: action, Version: &record.Version, RequestID: requestID}
}

func (s *Service) CreateCampaign(ctx context.Context, actorID, requestID, businessID, key string, input CampaignInput) (store.CommandResult, error) {
	var err error
	input.Audience, err = normalizeAudience(input.Audience)
	sendAt, timeErr := httpapi.ParseInstant(input.SendAt)
	if err != nil || !httpapi.ValidID(input.TemplateID) || timeErr != nil || sendAt.IsZero() || sendAt.Year() < 1 || sendAt.Year() > 9999 || sendAt.Nanosecond()%1000 != 0 {
		return store.CommandResult{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return store.CommandResult{}, fmt.Errorf("campaign clock is not configured")
	}
	input.SendAt = sendAt.UTC().Format(time.RFC3339Nano)
	payload, err := json.Marshal(input)
	if err != nil {
		return store.CommandResult{}, err
	}
	return s.DB.ExecuteIdempotent(ctx, store.CommandScope{AccountID: actorID, BusinessID: businessID, Operation: "campaign.create"}, key, payload,
		func(tx pgx.Tx) error { return business.RequireAccess(ctx, tx, actorID, businessID) },
		func(tx pgx.Tx) (store.CommandResult, []store.AuditEvent, error) {
			now := s.Clock.Now().UTC().Truncate(time.Microsecond)
			if !sendAt.After(now) {
				return store.CommandResult{}, nil, ErrInvalidInput
			}
			template, err := loadCampaignTemplate(ctx, tx, businessID, input.TemplateID)
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			if err := validateAudienceScope(ctx, tx, businessID, input.Audience); err != nil {
				return store.CommandResult{}, nil, err
			}
			audienceJSON, err := json.Marshal(input.Audience)
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			id := httpapi.NewID()
			if _, err := tx.Exec(ctx, `INSERT INTO campaigns
				(id,business_id,authorizer_id,channel_id,template_id,template_version,template_name,template_language,template_content_hash,audience,send_at)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, businessID, actorID, template.ChannelID, template.ID,
				template.Version, template.Name, template.Language, template.ContentHash, audienceJSON, sendAt.UTC()); err != nil {
				return store.CommandResult{}, nil, err
			}
			arguments := append(audienceArguments(businessID, input.Audience, now), id)
			materialized, err := tx.Exec(ctx, `INSERT INTO campaign_recipients(business_id,campaign_id,client_id)
				SELECT $1,$7,a.id::uuid FROM (`+campaignAudienceSQL+`) a`, arguments...)
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			if materialized.RowsAffected() == 0 {
				return store.CommandResult{}, nil, ErrEmptyAudience
			}
			if _, err := tx.Exec(ctx, "UPDATE campaigns SET recipient_count=$2 WHERE id=$1", id, materialized.RowsAffected()); err != nil {
				return store.CommandResult{}, nil, err
			}
			record, err := scanCampaign(tx.QueryRow(ctx, "SELECT "+campaignColumns+campaignSource+"WHERE c.business_id=$1 AND c.id=$2", businessID, id))
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			if _, _, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: businessID, Kind: "campaign_scan", DedupeKey: "campaign:" + id,
				ResourceID: id, ResourceVersion: record.Version, RunAfter: sendAt, MaxAttempts: 5}); err != nil {
				return store.CommandResult{}, nil, err
			}
			body, err := json.Marshal(record)
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			return store.CommandResult{Status: 201, Body: body}, []store.AuditEvent{campaignEvent(actorID, requestID, record, "campaign.created")}, nil
		})
}

func (s *Service) CancelCampaign(ctx context.Context, actorID, requestID, businessID, id, key string, expectedVersion int64) (store.CommandResult, error) {
	if !httpapi.ValidID(id) || expectedVersion < 1 {
		return store.CommandResult{}, ErrInvalidInput
	}
	payload, err := json.Marshal(struct {
		ID              string `json:"id"`
		ExpectedVersion int64  `json:"expected_version"`
	}{id, expectedVersion})
	if err != nil {
		return store.CommandResult{}, err
	}
	return s.DB.ExecuteIdempotent(ctx, store.CommandScope{AccountID: actorID, BusinessID: businessID, Operation: "campaign.cancel"}, key, payload,
		func(tx pgx.Tx) error { return business.RequireAccess(ctx, tx, actorID, businessID) },
		func(tx pgx.Tx) (store.CommandResult, []store.AuditEvent, error) {
			record, err := scanCampaign(tx.QueryRow(ctx, "SELECT "+campaignColumns+campaignSource+"WHERE c.business_id=$1 AND c.id=$2 FOR UPDATE OF c", businessID, id))
			if errors.Is(err, pgx.ErrNoRows) {
				return store.CommandResult{}, nil, crm.ErrNotFound
			}
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			if record.Version != expectedVersion {
				return store.CommandResult{}, nil, ErrVersionConflict
			}
			if record.Status != "scheduled" && record.Status != "running" {
				return store.CommandResult{}, nil, ErrCampaignState
			}
			if _, err := tx.Exec(ctx, "UPDATE campaigns SET status='canceled',version=version+1 WHERE id=$1", id); err != nil {
				return store.CommandResult{}, nil, err
			}
			if _, err := tx.Exec(ctx, `UPDATE campaign_recipients SET status='canceled',reason='campaign_canceled'
				WHERE business_id=$1 AND campaign_id=$2 AND status='pending' AND intent_id IS NULL`, businessID, id); err != nil {
				return store.CommandResult{}, nil, err
			}
			if err := jobs.Cancel(ctx, tx, businessID, "campaign:"+id); err != nil {
				return store.CommandResult{}, nil, err
			}
			record.Status, record.Version = "canceled", record.Version+1
			body, err := json.Marshal(record)
			if err != nil {
				return store.CommandResult{}, nil, err
			}
			return store.CommandResult{Status: 200, Body: body}, []store.AuditEvent{campaignEvent(actorID, requestID, record, "campaign.canceled")}, nil
		})
}

func (s *Service) GetCampaign(ctx context.Context, actorID, businessID, id string) (CampaignRecord, error) {
	if !httpapi.ValidID(id) {
		return CampaignRecord{}, crm.ErrNotFound
	}
	var result CampaignRecord
	err := business.View(ctx, s.DB, actorID, businessID, func(tx pgx.Tx) error {
		var err error
		result, err = scanCampaign(tx.QueryRow(ctx, "SELECT "+campaignColumns+campaignSource+"WHERE c.business_id=$1 AND c.id=$2", businessID, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return crm.ErrNotFound
		}
		return err
	})
	return result, err
}

func (s *Service) ListCampaigns(ctx context.Context, actorID, businessID string, page httpapi.Page) (httpapi.PageResult[CampaignRecord], error) {
	if page.Limit < 1 || page.Limit > 100 || (page.AfterID != "" && !httpapi.ValidID(page.AfterID)) {
		return httpapi.PageResult[CampaignRecord]{}, ErrInvalidInput
	}
	result := httpapi.PageResult[CampaignRecord]{Items: []CampaignRecord{}}
	err := business.View(ctx, s.DB, actorID, businessID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT "+campaignColumns+campaignSource+`WHERE c.business_id=$1 AND (NULLIF($2,'')::uuid IS NULL OR c.id>NULLIF($2,'')::uuid)
			ORDER BY c.id LIMIT $3`, businessID, page.AfterID, page.Limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			record, err := scanCampaign(rows)
			if err != nil {
				return err
			}
			result.Items = append(result.Items, record)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(result.Items) > page.Limit {
			result.Items = result.Items[:page.Limit]
			result.NextCursor = httpapi.Cursor(result.Items[len(result.Items)-1].ID)
		}
		return nil
	})
	return result, err
}

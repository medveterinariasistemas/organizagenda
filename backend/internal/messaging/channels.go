package messaging

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"organizagenda/internal/business"
	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
)

var (
	ErrInvalidInput       = errors.New("invalid WhatsApp configuration")
	ErrNotConfigured      = errors.New("WhatsApp channel is not configured")
	ErrVersionConflict    = errors.New("WhatsApp configuration changed")
	ErrChannelUnavailable = errors.New("WhatsApp channel identity or activation could not be verified")
	ErrChannelAssigned    = errors.New("WhatsApp phone number is already assigned")
)

type Service struct {
	DB    *store.Store
	Graph *Graph
	Clock clock.Clock
}

type Channel struct {
	ID                                     string          `json:"id"`
	BusinessID                             string          `json:"business_id"`
	WABAID                                 string          `json:"waba_id"`
	PhoneNumberID                          string          `json:"phone_number_id"`
	DisplayPhoneNumber                     string          `json:"display_phone_number"`
	VerifiedName                           string          `json:"verified_name"`
	Enabled                                bool            `json:"enabled"`
	ProviderStatus                         string          `json:"provider_status"`
	VerificationStatus                     string          `json:"verification_status"`
	Active                                 bool            `json:"active"`
	BlockedReason                          string          `json:"blocked_reason"`
	SyncedAt                               time.Time       `json:"synced_at"`
	Version                                int64           `json:"version"`
	TemplateIssues                         []TemplateIssue `json:"template_issues"`
	tokenRef, appSecretRef, verifyTokenRef string
}

type TemplateIssue struct {
	ProviderID     string  `json:"provider_id"`
	Purpose        Purpose `json:"purpose"`
	ApprovalStatus string  `json:"approval_status"`
	Reason         string  `json:"reason"`
}

func (channel *Channel) normalize() {
	channel.SyncedAt = channel.SyncedAt.UTC()
	channel.Active = channel.Enabled && channel.ProviderStatus == "CONNECTED" && channel.VerificationStatus == "VERIFIED"
	switch {
	case !channel.Enabled:
		channel.BlockedReason = "channel_disabled"
	case channel.VerificationStatus != "VERIFIED":
		channel.BlockedReason = "channel_not_verified"
	case channel.ProviderStatus != "CONNECTED":
		channel.BlockedReason = "channel_not_connected"
	}
}

const channelColumns = `id::text,business_id::text,waba_id,phone_number_id,display_phone_number,verified_name,
	enabled,provider_status,verification_status,synced_at,version,token_ref,app_secret_ref,verify_token_ref`

func scanChannel(row pgx.Row) (Channel, error) {
	var record Channel
	err := row.Scan(&record.ID, &record.BusinessID, &record.WABAID, &record.PhoneNumberID, &record.DisplayPhoneNumber, &record.VerifiedName,
		&record.Enabled, &record.ProviderStatus, &record.VerificationStatus, &record.SyncedAt, &record.Version,
		&record.tokenRef, &record.appSecretRef, &record.verifyTokenRef)
	record.normalize()
	record.TemplateIssues = []TemplateIssue{}
	return record, err
}

func loadTemplateIssues(ctx context.Context, tx pgx.Tx, channel *Channel) error {
	rows, err := tx.Query(ctx, `SELECT provider_id,purpose,approval_status,blocked_reason FROM message_templates
		WHERE channel_id=$1 AND enabled AND blocked_reason<>'' ORDER BY provider_id`, channel.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var issue TemplateIssue
		if err := rows.Scan(&issue.ProviderID, &issue.Purpose, &issue.ApprovalStatus, &issue.Reason); err != nil {
			return err
		}
		channel.TemplateIssues = append(channel.TemplateIssues, issue)
	}
	return rows.Err()
}

type Configuration struct {
	WABAID          string            `json:"waba_id"`
	PhoneNumberID   string            `json:"phone_number_id"`
	TokenRef        string            `json:"token_ref"`
	AppSecretRef    string            `json:"app_secret_ref"`
	VerifyTokenRef  string            `json:"verify_token_ref"`
	Enabled         bool              `json:"enabled"`
	ExpectedVersion int64             `json:"expected_version"`
	Templates       []TemplateBinding `json:"templates"`
}

type Template struct {
	ID              string   `json:"id"`
	BusinessID      string   `json:"business_id"`
	ChannelID       string   `json:"channel_id"`
	ProviderID      string   `json:"provider_id"`
	Name            string   `json:"name"`
	Language        string   `json:"language"`
	Category        string   `json:"category"`
	Purpose         Purpose  `json:"purpose"`
	ApprovalStatus  string   `json:"approval_status"`
	ParameterFormat string   `json:"parameter_format"`
	Variables       []string `json:"variables"`
	Eligible        bool     `json:"eligible"`
	BlockedReason   string   `json:"blocked_reason"`
	Version         int64    `json:"version"`
}

func (s *Service) adminView(ctx context.Context, actorID, businessID string) error {
	if !httpapi.ValidID(businessID) {
		return business.ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.DB.Pool, func(tx pgx.Tx) error {
		if err := identity.RequireAdmin(ctx, tx, actorID); err != nil {
			return err
		}
		var active bool
		err := tx.QueryRow(ctx, "SELECT active FROM businesses WHERE id=$1 FOR SHARE", businessID).Scan(&active)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
			return business.ErrNotFound
		}
		return err
	})
}

type InspectedTemplate struct {
	ProviderTemplate
	ContentHash string `json:"content_hash"`
}

func (s *Service) Inspect(ctx context.Context, actorID, businessID string, input Configuration) ([]InspectedTemplate, error) {
	if err := s.adminView(ctx, actorID, businessID); err != nil {
		return nil, err
	}
	_, templates, err := s.Graph.Snapshot(ctx, input.WABAID, input.PhoneNumberID, input.TokenRef)
	if err != nil {
		return nil, err
	}
	result := make([]InspectedTemplate, len(templates))
	for i, template := range templates {
		result[i] = InspectedTemplate{ProviderTemplate: template, ContentHash: ContentHash(template)}
	}
	return result, nil
}

func validConfiguration(input Configuration) bool {
	if !providerID.MatchString(input.WABAID) || !providerID.MatchString(input.PhoneNumberID) ||
		!secretReference.MatchString(input.TokenRef) || !secretReference.MatchString(input.AppSecretRef) ||
		!secretReference.MatchString(input.VerifyTokenRef) || input.ExpectedVersion < 0 || input.Templates == nil || len(input.Templates) > 10000 {
		return false
	}
	seen := map[string]bool{}
	for _, binding := range input.Templates {
		if !providerID.MatchString(binding.ProviderID) || !validPurpose(binding.Purpose) ||
			!contentHashPattern.MatchString(binding.ReviewedContentHash) || binding.Variables == nil || len(binding.Variables) > 100 ||
			seen[binding.ProviderID] {
			return false
		}
		seen[binding.ProviderID] = true
		for _, variable := range binding.Variables {
			if !allowedVariable(binding.Purpose, variable) {
				return false
			}
		}
	}
	return true
}

func channelEvent(actorID, requestID string, channel Channel, action string) store.AuditEvent {
	return store.AuditEvent{ActorID: actorID, Origin: store.OriginAccount, BusinessID: channel.BusinessID,
		ResourceType: "whatsapp_channel", ResourceID: channel.ID, Action: action, Version: &channel.Version, RequestID: requestID}
}

func (s *Service) Configure(ctx context.Context, actorID, requestID, businessID string, input Configuration) (Channel, error) {
	if !validConfiguration(input) {
		return Channel{}, ErrInvalidInput
	}
	if err := s.adminView(ctx, actorID, businessID); err != nil {
		return Channel{}, err
	}
	if s.Graph == nil || s.Graph.secrets == nil {
		return Channel{}, ErrProvider
	}
	for _, reference := range []string{input.AppSecretRef, input.VerifyTokenRef} {
		if _, err := s.Graph.secrets.Resolve(ctx, reference); err != nil {
			return Channel{}, ErrSecret
		}
	}
	phone, templates, err := s.Graph.Snapshot(ctx, input.WABAID, input.PhoneNumberID, input.TokenRef)
	if err != nil {
		return Channel{}, err
	}
	providers := map[string]ProviderTemplate{}
	for _, template := range templates {
		providers[template.ID] = template
	}
	var result Channel
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := identity.RequireAdmin(ctx, tx, actorID); err != nil {
			return nil, err
		}
		var active bool
		if err := tx.QueryRow(ctx, "SELECT active FROM businesses WHERE id=$1 FOR SHARE", businessID).Scan(&active); err != nil {
			return nil, err
		}
		if !active {
			return nil, business.ErrNotFound
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "whatsapp-channel:"+businessID); err != nil {
			return nil, err
		}
		prior, err := scanChannel(tx.QueryRow(ctx, "SELECT "+channelColumns+" FROM whatsapp_channels WHERE business_id=$1 FOR UPDATE", businessID))
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if (prior.ID == "" && input.ExpectedVersion != 0) || (prior.ID != "" && prior.Version != input.ExpectedVersion) {
			return nil, ErrVersionConflict
		}
		if prior.ID == "" {
			prior.ID = httpapi.NewID()
		}
		result, err = scanChannel(tx.QueryRow(ctx, `INSERT INTO whatsapp_channels
			(id,business_id,waba_id,phone_number_id,token_ref,app_secret_ref,verify_token_ref,display_phone_number,verified_name,enabled,
			provider_status,verification_status,synced_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,clock_timestamp())
			ON CONFLICT (business_id) DO UPDATE SET waba_id=EXCLUDED.waba_id,phone_number_id=EXCLUDED.phone_number_id,
			token_ref=EXCLUDED.token_ref,app_secret_ref=EXCLUDED.app_secret_ref,verify_token_ref=EXCLUDED.verify_token_ref,
			display_phone_number=EXCLUDED.display_phone_number,verified_name=EXCLUDED.verified_name,enabled=EXCLUDED.enabled,
			provider_status=EXCLUDED.provider_status,verification_status=EXCLUDED.verification_status,
			synced_at=EXCLUDED.synced_at,version=whatsapp_channels.version+1 RETURNING `+channelColumns,
			prior.ID, businessID, input.WABAID, input.PhoneNumberID, input.TokenRef, input.AppSecretRef, input.VerifyTokenRef,
			phone.DisplayPhoneNumber, phone.VerifiedName, input.Enabled, phone.Status, phone.VerificationStatus))
		var postgres *pgconn.PgError
		if errors.As(err, &postgres) && postgres.Code == "23505" {
			return nil, ErrChannelAssigned
		}
		if err != nil {
			return nil, err
		}
		selectedIDs := make([]string, len(input.Templates))
		for i, binding := range input.Templates {
			selectedIDs[i] = binding.ProviderID
		}
		if _, err := tx.Exec(ctx, `UPDATE message_templates SET enabled=false,blocked_reason='template_not_selected',version=version+1
			WHERE channel_id=$1 AND enabled AND NOT(provider_id=ANY($2::text[]))`, result.ID, selectedIDs); err != nil {
			return nil, err
		}
		for _, binding := range input.Templates {
			provider, found := providers[binding.ProviderID]
			reason := "template_missing"
			if found {
				reason = templateReason(provider, binding)
			} else {
				provider = ProviderTemplate{ID: binding.ProviderID, Status: "UNAVAILABLE"}
			}
			format := provider.ParameterFormat
			if format == "" {
				format = "POSITIONAL"
			}
			if _, err := tx.Exec(ctx, `INSERT INTO message_templates
				(id,business_id,channel_id,provider_id,name,language,category,purpose,approval_status,parameter_format,
				variables,reviewed_content_hash,blocked_reason,enabled)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,true)
				ON CONFLICT (channel_id,provider_id) DO UPDATE SET name=EXCLUDED.name,language=EXCLUDED.language,
				category=EXCLUDED.category,purpose=EXCLUDED.purpose,approval_status=EXCLUDED.approval_status,
				parameter_format=EXCLUDED.parameter_format,variables=EXCLUDED.variables,reviewed_content_hash=EXCLUDED.reviewed_content_hash,
				blocked_reason=EXCLUDED.blocked_reason,enabled=true,version=message_templates.version+1`,
				httpapi.NewID(), businessID, result.ID, provider.ID, provider.Name, provider.Language, provider.Category, binding.Purpose,
				provider.Status, format, binding.Variables, binding.ReviewedContentHash, reason); err != nil {
				return nil, err
			}
		}
		if err := loadTemplateIssues(ctx, tx, &result); err != nil {
			return nil, err
		}
		return []store.AuditEvent{channelEvent(actorID, requestID, result, "whatsapp_channel.configured")}, nil
	})
	if err != nil {
		return Channel{}, err
	}
	return result, nil
}

func (s *Service) Disable(ctx context.Context, actorID, requestID, businessID string, expectedVersion int64) (Channel, error) {
	if !httpapi.ValidID(businessID) || expectedVersion < 1 {
		return Channel{}, ErrInvalidInput
	}
	var result Channel
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := identity.RequireAdmin(ctx, tx, actorID); err != nil {
			return nil, err
		}
		var err error
		result, err = scanChannel(tx.QueryRow(ctx, `UPDATE whatsapp_channels SET enabled=false,version=version+1
			WHERE business_id=$1 AND version=$2 RETURNING `+channelColumns, businessID, expectedVersion))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrVersionConflict
		}
		if err != nil {
			return nil, err
		}
		if err := loadTemplateIssues(ctx, tx, &result); err != nil {
			return nil, err
		}
		return []store.AuditEvent{channelEvent(actorID, requestID, result, "whatsapp_channel.disabled")}, nil
	})
	return result, err
}

func (s *Service) GetChannel(ctx context.Context, actorID, businessID string) (Channel, error) {
	var result Channel
	err := business.View(ctx, s.DB, actorID, businessID, func(tx pgx.Tx) error {
		var err error
		result, err = scanChannel(tx.QueryRow(ctx, "SELECT "+channelColumns+" FROM whatsapp_channels WHERE business_id=$1", businessID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotConfigured
		}
		if err != nil {
			return err
		}
		return loadTemplateIssues(ctx, tx, &result)
	})
	return result, err
}

func (s *Service) ListTemplates(ctx context.Context, actorID, businessID string, purpose Purpose) ([]Template, error) {
	if !validPurpose(purpose) {
		return nil, ErrInvalidInput
	}
	result := []Template{}
	err := business.View(ctx, s.DB, actorID, businessID, func(tx pgx.Tx) error {
		channel, err := scanChannel(tx.QueryRow(ctx, "SELECT "+channelColumns+" FROM whatsapp_channels WHERE business_id=$1", businessID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotConfigured
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id::text,business_id::text,channel_id::text,provider_id,name,language,category,purpose,
			approval_status,parameter_format,variables,version FROM message_templates
			WHERE channel_id=$1 AND purpose=$2 AND enabled AND approval_status='APPROVED' AND blocked_reason=''
			ORDER BY name,language,id`, channel.ID, purpose)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var template Template
			if err := rows.Scan(&template.ID, &template.BusinessID, &template.ChannelID, &template.ProviderID, &template.Name,
				&template.Language, &template.Category, &template.Purpose, &template.ApprovalStatus, &template.ParameterFormat, &template.Variables, &template.Version); err != nil {
				return err
			}
			template.Eligible, template.BlockedReason = channel.Active, channel.BlockedReason
			result = append(result, template)
		}
		return rows.Err()
	})
	return result, err
}

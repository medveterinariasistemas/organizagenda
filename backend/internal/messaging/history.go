package messaging

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
)

type MessageFilter struct {
	ClientID, CampaignID, AppointmentID string
}

func (filter MessageFilter) valid() bool {
	for _, id := range []string{filter.ClientID, filter.CampaignID, filter.AppointmentID} {
		if id != "" && !httpapi.ValidID(id) {
			return false
		}
	}
	return true
}

type CommunicationTemplate struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Language string `json:"language"`
	Version  int64  `json:"version"`
}

type CommunicationMessage struct {
	ID                   string                `json:"id"`
	BusinessID           string                `json:"business_id"`
	ClientID             string                `json:"client_id"`
	Kind                 MessageKind           `json:"kind"`
	Purpose              Purpose               `json:"purpose"`
	CampaignID           string                `json:"campaign_id,omitempty"`
	CampaignStatus       string                `json:"campaign_status,omitempty"`
	AppointmentID        string                `json:"appointment_id,omitempty"`
	ScheduleRevision     int64                 `json:"schedule_revision,omitempty"`
	CycleAppointmentID   string                `json:"cycle_appointment_id,omitempty"`
	AuthorizerID         string                `json:"authorizer_id"`
	ConfigurationVersion int64                 `json:"configuration_version"`
	Status               string                `json:"status"`
	Reason               string                `json:"reason"`
	CreatedAt            time.Time             `json:"created_at"`
	Version              int64                 `json:"version"`
	Destination          string                `json:"destination"`
	DestinationVersion   int64                 `json:"destination_version"`
	Template             CommunicationTemplate `json:"template"`
	DestinationSource    string                `json:"destination_source"`
	TemplateSource       string                `json:"template_source"`
	AttemptCount         int64                 `json:"attempt_count"`
	LastAttemptAt        *time.Time            `json:"last_attempt_at"`
	JobStatus            string                `json:"job_status"`
	JobReason            string                `json:"job_reason"`
	NextRunAt            *time.Time            `json:"next_run_at"`
	Warnings             []string              `json:"warnings"`
}

type CommunicationAttempt struct {
	ID                        string                `json:"id"`
	BusinessID                string                `json:"business_id"`
	ClientID                  string                `json:"client_id"`
	MessageID                 string                `json:"message_id"`
	Number                    int32                 `json:"number"`
	Purpose                   Purpose               `json:"purpose"`
	Destination               string                `json:"destination"`
	DestinationVersion        int64                 `json:"destination_version"`
	ChannelID                 string                `json:"channel_id"`
	Template                  CommunicationTemplate `json:"template"`
	State                     string                `json:"state"`
	Reason                    string                `json:"reason"`
	SafeToRetry               bool                  `json:"safe_to_retry"`
	RetryNotBefore            *time.Time            `json:"retry_not_before"`
	PreparedAt                time.Time             `json:"prepared_at"`
	SubmittedAt               *time.Time            `json:"submitted_at"`
	AcceptedAt                *time.Time            `json:"accepted_at"`
	DeliveredAt               *time.Time            `json:"delivered_at"`
	ReadAt                    *time.Time            `json:"read_at"`
	FailedAt                  *time.Time            `json:"failed_at"`
	AcceptanceKnown           bool                  `json:"acceptance_known"`
	DeliveryConfirmed         bool                  `json:"delivery_confirmed"`
	RecipientIdentityVerified bool                  `json:"recipient_identity_verified"`
	Warnings                  []string              `json:"warnings"`
}

const messageHistoryScope = ` FROM message_intents i
	WHERE i.business_id=$1
	AND (NULLIF($2,'')::uuid IS NULL OR i.client_id=NULLIF($2,'')::uuid)
	AND (NULLIF($3,'')::uuid IS NULL OR i.campaign_id=NULLIF($3,'')::uuid)
	AND (NULLIF($4,'')::uuid IS NULL OR i.appointment_id=NULLIF($4,'')::uuid)`

func validHistoryPage(page httpapi.Page) bool {
	return page.Limit >= 1 && page.Limit <= 100 && (page.AfterID == "" || httpapi.ValidID(page.AfterID))
}

func requireHistoryFilter(ctx context.Context, tx pgx.Tx, businessID string, filter MessageFilter) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT
		(NULLIF($2,'')::uuid IS NULL OR EXISTS(SELECT 1 FROM clients WHERE business_id=$1 AND id=NULLIF($2,'')::uuid))
		AND (NULLIF($3,'')::uuid IS NULL OR EXISTS(SELECT 1 FROM campaigns WHERE business_id=$1 AND id=NULLIF($3,'')::uuid))
		AND (NULLIF($4,'')::uuid IS NULL OR EXISTS(SELECT 1 FROM appointments WHERE business_id=$1 AND id=NULLIF($4,'')::uuid))`,
		businessID, filter.ClientID, filter.CampaignID, filter.AppointmentID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return crm.ErrNotFound
	}
	return nil
}

const contradictoryEvidence = `EXISTS(SELECT 1 FROM webhook_events e
	WHERE e.business_id=a.business_id AND e.channel_id=a.channel_id AND e.kind='status' AND e.processing_state='contradictory'
	AND ((a.provider_message_id IS NOT NULL AND e.provider_message_id=a.provider_message_id) OR e.opaque_correlation=a.opaque_correlation))`

func communicationWarnings(uncertain, unverified, contradictory bool) []string {
	warnings := []string{}
	if uncertain {
		warnings = append(warnings, "awaiting_reconciliation")
	}
	if unverified {
		warnings = append(warnings, "recipient_identity_unverified")
	}
	if contradictory {
		warnings = append(warnings, "contradictory_provider_evidence")
	}
	return warnings
}

func (s *Service) ListMessages(ctx context.Context, actorID, businessID string, filter MessageFilter, page httpapi.Page) (httpapi.PageResult[CommunicationMessage], error) {
	if !filter.valid() || !validHistoryPage(page) {
		return httpapi.PageResult[CommunicationMessage]{}, ErrInvalidInput
	}
	result := httpapi.PageResult[CommunicationMessage]{Items: []CommunicationMessage{}}
	err := business.View(ctx, s.DB, actorID, businessID, func(tx pgx.Tx) error {
		if err := requireHistoryFilter(ctx, tx, businessID, filter); err != nil {
			return err
		}
		var after *time.Time
		if page.AfterID != "" {
			if err := tx.QueryRow(ctx, "SELECT i.created_at"+messageHistoryScope+" AND i.id=$5",
				businessID, filter.ClientID, filter.CampaignID, filter.AppointmentID, page.AfterID).Scan(&after); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrInvalidInput
				}
				return err
			}
		}
		rows, err := tx.Query(ctx, `WITH selected AS (SELECT i.*`+messageHistoryScope+`
			AND ($5::timestamptz IS NULL OR (i.created_at,i.id)<($5,NULLIF($6,'')::uuid))
			ORDER BY i.created_at DESC,i.id DESC LIMIT $7)
			SELECT i.id::text,i.business_id::text,i.client_id::text,i.kind,
			CASE WHEN i.kind IN ('reminder','confirmation') THEN 'reminder' ELSE 'campaign' END,
			COALESCE(i.campaign_id::text,''),COALESCE(cp.status,''),COALESCE(i.appointment_id::text,''),COALESCE(i.schedule_revision,0),
			COALESCE(i.cycle_appointment_id::text,''),i.authorizer_id::text,i.configuration_version,i.status,i.reason,i.created_at,i.version,
			COALESCE(latest.destination,c.phone,''),COALESCE(latest.destination_version,c.destination_version),
			COALESCE(latest.template_id,i.template_id)::text,COALESCE(latest.template_name,cp.template_name,t.name),
			COALESCE(latest.template_language,cp.template_language,t.language),COALESCE(latest.template_version,cp.template_version,t.version),
			CASE WHEN latest.id IS NOT NULL THEN 'attempt' ELSE 'current_client' END,
			CASE WHEN latest.id IS NOT NULL THEN 'attempt' WHEN cp.id IS NOT NULL THEN 'campaign' ELSE 'current_configuration' END,
			(SELECT count(*) FROM message_attempts a WHERE a.business_id=i.business_id AND a.intent_id=i.id),latest.prepared_at,
			COALESCE(j.status,''),COALESCE(j.reason,''),CASE WHEN j.status='pending' THEN j.run_after END,
			EXISTS(SELECT 1 FROM message_attempts a WHERE a.business_id=i.business_id AND a.intent_id=i.id
				AND a.state='unknown'),
			EXISTS(SELECT 1 FROM message_attempts a WHERE a.business_id=i.business_id AND a.intent_id=i.id
				AND a.accepted_at IS NOT NULL AND a.provider_recipient_id IS NULL),
			EXISTS(SELECT 1 FROM message_attempts a WHERE a.business_id=i.business_id AND a.intent_id=i.id AND `+contradictoryEvidence+`)
			FROM selected i JOIN clients c ON c.business_id=i.business_id AND c.id=i.client_id
			JOIN message_templates t ON t.business_id=i.business_id AND t.id=i.template_id
			LEFT JOIN campaigns cp ON cp.business_id=i.business_id AND cp.id=i.campaign_id
			LEFT JOIN LATERAL (SELECT a.* FROM message_attempts a WHERE a.business_id=i.business_id AND a.intent_id=i.id
				ORDER BY a.attempt_number DESC LIMIT 1) latest ON true
			LEFT JOIN LATERAL (SELECT status,reason,run_after FROM jobs WHERE business_id=i.business_id AND resource_id=i.id AND kind='message_dispatch'
				ORDER BY resource_version DESC,id DESC LIMIT 1) j ON true
			ORDER BY i.created_at DESC,i.id DESC`, businessID, filter.ClientID, filter.CampaignID, filter.AppointmentID, after, page.AfterID, page.Limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item CommunicationMessage
			var uncertain, unverified, contradictory bool
			if err := rows.Scan(&item.ID, &item.BusinessID, &item.ClientID, &item.Kind, &item.Purpose, &item.CampaignID, &item.CampaignStatus, &item.AppointmentID,
				&item.ScheduleRevision, &item.CycleAppointmentID, &item.AuthorizerID, &item.ConfigurationVersion, &item.Status, &item.Reason,
				&item.CreatedAt, &item.Version, &item.Destination, &item.DestinationVersion, &item.Template.ID, &item.Template.Name,
				&item.Template.Language, &item.Template.Version, &item.DestinationSource, &item.TemplateSource, &item.AttemptCount, &item.LastAttemptAt,
				&item.JobStatus, &item.JobReason, &item.NextRunAt, &uncertain, &unverified, &contradictory); err != nil {
				return err
			}
			item.CreatedAt = item.CreatedAt.UTC()
			normalizeHistoryTimes(item.LastAttemptAt, item.NextRunAt)
			item.Warnings = communicationWarnings(uncertain || item.Status == "unknown", unverified, contradictory)
			result.Items = append(result.Items, item)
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
	if err != nil {
		return httpapi.PageResult[CommunicationMessage]{}, err
	}
	return result, nil
}

func normalizeHistoryTimes(values ...*time.Time) {
	for _, value := range values {
		if value != nil {
			*value = value.UTC()
		}
	}
}

func (s *Service) MessageAttempts(ctx context.Context, actorID, businessID, messageID string, page httpapi.Page) (httpapi.PageResult[CommunicationAttempt], error) {
	if !httpapi.ValidID(messageID) {
		return httpapi.PageResult[CommunicationAttempt]{}, crm.ErrNotFound
	}
	if !validHistoryPage(page) {
		return httpapi.PageResult[CommunicationAttempt]{}, ErrInvalidInput
	}
	result := httpapi.PageResult[CommunicationAttempt]{Items: []CommunicationAttempt{}}
	err := business.View(ctx, s.DB, actorID, businessID, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM message_intents WHERE business_id=$1 AND id=$2)", businessID, messageID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return crm.ErrNotFound
		}
		var after *time.Time
		if page.AfterID != "" {
			if err := tx.QueryRow(ctx, "SELECT prepared_at FROM message_attempts WHERE business_id=$1 AND intent_id=$2 AND id=$3",
				businessID, messageID, page.AfterID).Scan(&after); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrInvalidInput
				}
				return err
			}
		}
		rows, err := tx.Query(ctx, `SELECT a.id::text,a.business_id::text,a.client_id::text,a.intent_id::text,a.attempt_number,a.purpose,
			a.destination,a.destination_version,a.channel_id::text,a.template_id::text,a.template_name,a.template_language,a.template_version,
			a.state,a.reason,a.safe_to_retry,a.retry_not_before,a.prepared_at,a.submitted_at,a.accepted_at,a.delivered_at,a.read_at,a.failed_at,
			a.accepted_at IS NOT NULL,(a.delivered_at IS NOT NULL OR a.read_at IS NOT NULL),a.provider_recipient_id IS NOT NULL,
			`+contradictoryEvidence+` FROM message_attempts a WHERE a.business_id=$1 AND a.intent_id=$2
			AND ($3::timestamptz IS NULL OR (a.prepared_at,a.id)<($3,NULLIF($4,'')::uuid))
			ORDER BY a.prepared_at DESC,a.id DESC LIMIT $5`, businessID, messageID, after, page.AfterID, page.Limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item CommunicationAttempt
			var contradictory bool
			if err := rows.Scan(&item.ID, &item.BusinessID, &item.ClientID, &item.MessageID, &item.Number, &item.Purpose,
				&item.Destination, &item.DestinationVersion, &item.ChannelID, &item.Template.ID, &item.Template.Name, &item.Template.Language,
				&item.Template.Version, &item.State, &item.Reason, &item.SafeToRetry, &item.RetryNotBefore, &item.PreparedAt,
				&item.SubmittedAt, &item.AcceptedAt, &item.DeliveredAt, &item.ReadAt, &item.FailedAt, &item.AcceptanceKnown,
				&item.DeliveryConfirmed, &item.RecipientIdentityVerified, &contradictory); err != nil {
				return err
			}
			item.PreparedAt = item.PreparedAt.UTC()
			normalizeHistoryTimes(item.RetryNotBefore, item.SubmittedAt, item.AcceptedAt, item.DeliveredAt, item.ReadAt, item.FailedAt)
			item.Warnings = communicationWarnings(item.State == "unknown",
				item.AcceptanceKnown && !item.RecipientIdentityVerified, contradictory)
			result.Items = append(result.Items, item)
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
	if err != nil {
		return httpapi.PageResult[CommunicationAttempt]{}, err
	}
	return result, nil
}

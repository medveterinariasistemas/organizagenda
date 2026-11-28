package messaging

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
)

type CampaignScanResult struct {
	Selected, Queued int
	Done             bool
}

func (s *Service) ProcessCampaignScan(ctx context.Context, claim jobs.Job, limit int) (CampaignScanResult, error) {
	if claim.Kind != "campaign_scan" || !httpapi.ValidID(claim.ID) || !httpapi.ValidID(claim.BusinessID) ||
		!httpapi.ValidID(claim.ClaimToken) || limit < 1 || limit > 100 {
		return CampaignScanResult{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return CampaignScanResult{}, fmt.Errorf("campaign clock is not configured")
	}
	var result CampaignScanResult
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		now := s.Clock.Now().UTC().Truncate(time.Microsecond)
		var campaignID, authorizerID, cursorID string
		var version int64
		err := tx.QueryRow(ctx, `SELECT j.resource_id::text,c.authorizer_id::text,j.resource_version,COALESCE(j.cursor_id::text,'')
			FROM jobs j JOIN campaigns c ON c.business_id=j.business_id AND c.id=j.resource_id
			WHERE j.business_id=$1 AND j.id=$2 AND j.claim_token=$3 AND j.kind='campaign_scan'
			AND j.status='running' AND NOT j.cancel_requested AND j.claim_until>$4`,
			claim.BusinessID, claim.ID, claim.ClaimToken, now).Scan(&campaignID, &authorizerID, &version, &cursorID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, jobs.ErrClaimLost
		}
		if err != nil {
			return nil, err
		}
		if err := business.RequireAccess(ctx, tx, authorizerID, claim.BusinessID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, "SELECT id FROM whatsapp_channels WHERE business_id=$1 FOR SHARE", claim.BusinessID); err != nil {
			return nil, err
		}
		campaign, err := scanCampaign(tx.QueryRow(ctx, "SELECT "+campaignColumns+campaignSource+
			"WHERE c.business_id=$1 AND c.id=$2 FOR UPDATE OF c", claim.BusinessID, campaignID))
		if err != nil {
			return nil, err
		}
		if campaign.Status == "canceled" || campaign.Status == "completed" {
			result.Done = true
			if err := jobs.Complete(ctx, tx, claim, now); err != nil {
				return nil, err
			}
			return []store.AuditEvent{{ActorID: authorizerID, Origin: store.OriginWorker, BusinessID: claim.BusinessID,
				ResourceType: "job", ResourceID: claim.ID, Action: "campaign.scan_stopped"}}, nil
		}
		if campaign.Version != version || campaign.AuthorizerID != authorizerID {
			return nil, ErrAutomationChanged
		}
		if now.Before(campaign.SendAt) {
			return nil, ErrCampaignState
		}
		// Processing progress must not invalidate the captured send configuration.
		if _, err := tx.Exec(ctx, "UPDATE campaigns SET status='running' WHERE id=$1", campaign.ID); err != nil {
			return nil, err
		}
		rows, err := tx.Query(ctx, `SELECT client_id::text FROM campaign_recipients
			WHERE business_id=$1 AND campaign_id=$2 AND status='pending' AND intent_id IS NULL
			AND (NULLIF($3,'')::uuid IS NULL OR client_id>NULLIF($3,'')::uuid) ORDER BY client_id LIMIT $4`,
			claim.BusinessID, campaign.ID, cursorID, limit+1)
		if err != nil {
			return nil, err
		}
		ids := []string{}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		result.Done = len(ids) <= limit
		if !result.Done {
			ids = ids[:limit]
		}
		if len(ids) > 0 {
			if err := locking.Clients(ctx, tx, claim.BusinessID, ids...); err != nil {
				return nil, err
			}
		}
		events := []store.AuditEvent{}
		for _, id := range ids {
			result.Selected++
			cursorID = id
			intent, err := insertMessageIntent(ctx, tx, claim.BusinessID, IntentInput{ClientID: id, Kind: ScheduledCampaign,
				CampaignID: campaign.ID, AuthorizerID: authorizerID, ConfigurationVersion: campaign.Version, TemplateID: campaign.TemplateID})
			if err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `UPDATE campaign_recipients SET intent_id=$4
				WHERE business_id=$1 AND campaign_id=$2 AND client_id=$3 AND intent_id IS NULL`,
				claim.BusinessID, campaign.ID, id, intent.ID); err != nil {
				return nil, err
			}
			blocked, err := hasBlockingAttempt(ctx, tx, intent.ID)
			if err != nil {
				return nil, err
			}
			if !blocked && intent.Status == "pending" {
				if _, queued, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: claim.BusinessID, Kind: "message_dispatch",
					DedupeKey: "message:" + intent.ID + ":" + strconv.FormatInt(intent.Version, 10), ResourceID: intent.ID,
					ResourceVersion: intent.Version, RunAfter: campaign.SendAt, MaxAttempts: 5}); err != nil {
					return nil, err
				} else if queued {
					result.Queued++
				}
			}
			events = append(events, store.AuditEvent{ActorID: authorizerID, Origin: store.OriginWorker, BusinessID: claim.BusinessID,
				ResourceType: "message_intent", ResourceID: intent.ID, Action: "message_intent.queued", Version: &intent.Version})
		}
		if err := jobs.Progress(ctx, tx, claim, "selecting", cursorID, now); err != nil {
			return nil, err
		}
		if result.Done {
			var outstanding bool
			if err := tx.QueryRow(ctx, `SELECT
				EXISTS(SELECT 1 FROM campaign_recipients WHERE business_id=$1 AND campaign_id=$2 AND status='pending' AND intent_id IS NULL)
				OR EXISTS(SELECT 1 FROM message_intents WHERE business_id=$1 AND campaign_id=$2 AND status IN ('pending','prepared'))`,
				claim.BusinessID, campaign.ID).Scan(&outstanding); err != nil {
				return nil, err
			}
			if outstanding {
				if _, _, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: claim.BusinessID, Kind: "campaign_scan",
					DedupeKey: "campaign:" + campaign.ID + ":" + claim.ID, ResourceID: campaign.ID, ResourceVersion: campaign.Version,
					RunAfter: now.Add(time.Minute), MaxAttempts: 5}); err != nil {
					return nil, err
				}
			} else {
				if _, err := tx.Exec(ctx, "UPDATE campaigns SET status='completed' WHERE id=$1", campaign.ID); err != nil {
					return nil, err
				}
			}
			if err := jobs.Complete(ctx, tx, claim, now); err != nil {
				return nil, err
			}
		}
		events = append(events, store.AuditEvent{ActorID: authorizerID, Origin: store.OriginWorker, BusinessID: claim.BusinessID,
			ResourceType: "job", ResourceID: claim.ID, Action: "campaign.scan_advanced"})
		return events, nil
	})
	if err != nil {
		return CampaignScanResult{}, err
	}
	return result, nil
}

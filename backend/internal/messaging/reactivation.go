package messaging

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
)

var (
	ErrReactivationNotConfigured = errors.New("reactivation rule is not configured")
	ErrAutomationChanged         = errors.New("automation configuration no longer matches this work")
)

const reactivationScanInterval = time.Minute

type ReactivationInput struct {
	Enabled         bool   `json:"enabled"`
	InactiveDays    int32  `json:"inactive_days"`
	TemplateID      string `json:"template_id"`
	ExpectedVersion *int64 `json:"expected_version"`
}

type ReactivationRule struct {
	ID           string `json:"id"`
	BusinessID   string `json:"business_id"`
	AuthorizerID string `json:"authorizer_id"`
	Enabled      bool   `json:"enabled"`
	InactiveDays int32  `json:"inactive_days"`
	TemplateID   string `json:"template_id"`
	Version      int64  `json:"version"`
}

const reactivationColumns = `id::text,business_id::text,authorizer_id::text,enabled,inactive_days,template_id::text,version`

func scanReactivation(row pgx.Row) (ReactivationRule, error) {
	var rule ReactivationRule
	err := row.Scan(&rule.ID, &rule.BusinessID, &rule.AuthorizerID, &rule.Enabled, &rule.InactiveDays, &rule.TemplateID, &rule.Version)
	return rule, err
}

func (s *Service) GetReactivationRule(ctx context.Context, actorID, businessID string) (ReactivationRule, error) {
	var rule ReactivationRule
	err := business.View(ctx, s.DB, actorID, businessID, func(tx pgx.Tx) error {
		var err error
		rule, err = scanReactivation(tx.QueryRow(ctx, "SELECT "+reactivationColumns+" FROM reactivation_rules WHERE business_id=$1", businessID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrReactivationNotConfigured
		}
		return err
	})
	return rule, err
}

func (s *Service) PutReactivationRule(ctx context.Context, actorID, requestID, businessID string, input ReactivationInput) (ReactivationRule, error) {
	if input.ExpectedVersion == nil || *input.ExpectedVersion < 0 || input.InactiveDays <= 0 || !httpapi.ValidID(input.TemplateID) {
		return ReactivationRule{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return ReactivationRule{}, fmt.Errorf("reactivation clock is not configured")
	}
	var rule ReactivationRule
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, actorID, businessID); err != nil {
			return nil, err
		}
		if _, err := loadCampaignTemplateState(ctx, tx, businessID, input.TemplateID, input.Enabled); err != nil {
			return nil, err
		}
		current, err := scanReactivation(tx.QueryRow(ctx, "SELECT "+reactivationColumns+" FROM reactivation_rules WHERE business_id=$1 FOR UPDATE", businessID))
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		var previous *int64
		if errors.Is(err, pgx.ErrNoRows) {
			if *input.ExpectedVersion != 0 {
				return nil, ErrVersionConflict
			}
			// Serialize first creation even when there is no configuration row yet.
			result, err := tx.Exec(ctx, `INSERT INTO reactivation_rules(id,business_id,authorizer_id,enabled,inactive_days,template_id)
				VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(business_id) DO NOTHING`, httpapi.NewID(), businessID, actorID, input.Enabled, input.InactiveDays, input.TemplateID)
			if err != nil {
				return nil, err
			}
			if result.RowsAffected() != 1 {
				return nil, ErrVersionConflict
			}
		} else {
			if current.Version != *input.ExpectedVersion {
				return nil, ErrVersionConflict
			}
			previous = &current.Version
			if _, err := tx.Exec(ctx, `UPDATE reactivation_rules SET authorizer_id=$2,enabled=$3,inactive_days=$4,template_id=$5,version=version+1
				WHERE business_id=$1`, businessID, actorID, input.Enabled, input.InactiveDays, input.TemplateID); err != nil {
				return nil, err
			}
		}
		rule, err = scanReactivation(tx.QueryRow(ctx, "SELECT "+reactivationColumns+" FROM reactivation_rules WHERE business_id=$1", businessID))
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE jobs SET cancel_requested=true,status='canceled',reason='configuration_changed',updated_at=clock_timestamp()
			WHERE business_id=$1 AND kind='reactivation_scan' AND resource_id=$2 AND status IN ('pending','running') AND prepared_attempt_id IS NULL`, businessID, rule.ID); err != nil {
			return nil, err
		}
		if rule.Enabled {
			if _, _, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: businessID, Kind: "reactivation_scan",
				DedupeKey: "reactivation_scan:" + rule.ID + ":" + strconv.FormatInt(rule.Version, 10), ResourceID: rule.ID, ResourceVersion: rule.Version,
				RunAfter: s.Clock.Now(), MaxAttempts: 5}); err != nil {
				return nil, err
			}
		}
		return []store.AuditEvent{{ActorID: actorID, Origin: store.OriginAccount, BusinessID: businessID, ResourceType: "reactivation_rule",
			ResourceID: rule.ID, Action: "reactivation_rule.updated", PreviousVersion: previous, Version: &rule.Version, RequestID: requestID}}, nil
	})
	return rule, err
}

type reactivationCandidate struct {
	ClientID, CycleID string
	LastAccepted      *time.Time
}

const reactivationCandidatesSQL = `WITH audience AS (` + crm.SegmentSelectionSQL + `)
	SELECT a.id,a.last_appointment_id,g.last_campaign_accepted_at FROM audience a
	JOIN client_dispatch_gates g ON g.business_id=a.business_id::uuid AND g.client_id=a.id::uuid
	WHERE NOT EXISTS(SELECT 1 FROM message_attempts accepted WHERE accepted.business_id=a.business_id::uuid
		AND accepted.client_id=a.id::uuid AND accepted.cycle_appointment_id=a.last_appointment_id::uuid AND accepted.accepted_at IS NOT NULL)`

type ReactivationScanResult struct {
	Selected int
	Queued   int
	Deferred int
	Done     bool
}

func (s *Service) ProcessReactivationScan(ctx context.Context, claim jobs.Job, limit int) (ReactivationScanResult, error) {
	if claim.Kind != "reactivation_scan" || !httpapi.ValidID(claim.ID) || !httpapi.ValidID(claim.BusinessID) ||
		!httpapi.ValidID(claim.ResourceID) || !httpapi.ValidID(claim.ClaimToken) || limit < 1 || limit > 100 {
		return ReactivationScanResult{}, ErrInvalidInput
	}
	if s.Clock == nil {
		return ReactivationScanResult{}, fmt.Errorf("reactivation clock is not configured")
	}
	now := s.Clock.Now().UTC().Truncate(time.Microsecond)
	var result ReactivationScanResult
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		var authorizerID, cursorID string
		var resourceVersion int64
		err := tx.QueryRow(ctx, `SELECT r.authorizer_id::text,COALESCE(j.cursor_id::text,''),j.resource_version
			FROM jobs j JOIN reactivation_rules r ON r.business_id=j.business_id AND r.id=j.resource_id
			WHERE j.business_id=$1 AND j.id=$2 AND j.claim_token=$3 AND j.kind='reactivation_scan' AND j.resource_id=$4
			AND j.status='running' AND NOT j.cancel_requested AND j.claim_until>$5`,
			claim.BusinessID, claim.ID, claim.ClaimToken, claim.ResourceID, now).Scan(&authorizerID, &cursorID, &resourceVersion)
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
		rule, err := scanReactivation(tx.QueryRow(ctx, "SELECT "+reactivationColumns+" FROM reactivation_rules WHERE business_id=$1 AND id=$2 FOR SHARE", claim.BusinessID, claim.ResourceID))
		if err != nil {
			return nil, err
		}
		if !rule.Enabled || rule.Version != resourceVersion || rule.AuthorizerID != authorizerID {
			return nil, ErrAutomationChanged
		}
		args := []any{rule.BusinessID, "completed", "", rule.InactiveDays, now, cursorID, limit + 1}
		rows, err := tx.Query(ctx, reactivationCandidatesSQL+` AND (NULLIF($6,'')::uuid IS NULL OR a.id::uuid>NULLIF($6,'')::uuid)
			ORDER BY a.id::uuid LIMIT $7`, args...)
		if err != nil {
			return nil, err
		}
		candidates := []reactivationCandidate{}
		for rows.Next() {
			var candidate reactivationCandidate
			if err := rows.Scan(&candidate.ClientID, &candidate.CycleID, &candidate.LastAccepted); err != nil {
				rows.Close()
				return nil, err
			}
			candidates = append(candidates, candidate)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		result.Done = len(candidates) <= limit
		if !result.Done {
			candidates = candidates[:limit]
		}
		ids := make([]string, len(candidates))
		for index, candidate := range candidates {
			ids[index] = candidate.ClientID
		}
		if len(ids) > 0 {
			if err := locking.Clients(ctx, tx, rule.BusinessID, ids...); err != nil {
				return nil, err
			}
		}
		events := []store.AuditEvent{}
		for _, candidate := range candidates {
			result.Selected++
			cursorID = candidate.ClientID
			var current reactivationCandidate
			err := tx.QueryRow(ctx, reactivationCandidatesSQL+" AND a.id::uuid=$6",
				rule.BusinessID, "completed", "", rule.InactiveDays, now, candidate.ClientID).
				Scan(&current.ClientID, &current.CycleID, &current.LastAccepted)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if current.CycleID != candidate.CycleID {
				continue
			}
			runAfter := now
			if current.LastAccepted != nil && current.LastAccepted.Add(168*time.Hour).After(runAfter) {
				runAfter = current.LastAccepted.Add(168 * time.Hour)
				result.Deferred++
			}
			intent, queued, err := queueReactivation(ctx, tx, rule, current, runAfter)
			if err != nil {
				return nil, err
			}
			if queued {
				result.Queued++
				events = append(events, store.AuditEvent{ActorID: rule.AuthorizerID, Origin: store.OriginWorker, BusinessID: rule.BusinessID,
					ResourceType: "message_intent", ResourceID: intent.ID, Action: "message_intent.queued", Version: &intent.Version})
			}
		}
		if err := jobs.Progress(ctx, tx, claim, "selecting", cursorID, now); err != nil {
			return nil, err
		}
		if result.Done {
			if err := jobs.Complete(ctx, tx, claim, now); err != nil {
				return nil, err
			}
			if _, _, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: rule.BusinessID, Kind: "reactivation_scan",
				DedupeKey: "reactivation_scan:" + rule.ID + ":" + claim.ID, ResourceID: rule.ID, ResourceVersion: rule.Version,
				RunAfter: now.Add(reactivationScanInterval), MaxAttempts: 5}); err != nil {
				return nil, err
			}
		}
		events = append(events, store.AuditEvent{ActorID: rule.AuthorizerID, Origin: store.OriginWorker, BusinessID: rule.BusinessID,
			ResourceType: "job", ResourceID: claim.ID, Action: "reactivation.scan_advanced"})
		return events, nil
	})
	return result, err
}

func queueReactivation(ctx context.Context, tx pgx.Tx, rule ReactivationRule, candidate reactivationCandidate, runAfter time.Time) (MessageIntent, bool, error) {
	intent, err := insertMessageIntent(ctx, tx, rule.BusinessID, IntentInput{ClientID: candidate.ClientID, Kind: Reactivation, CycleAppointmentID: candidate.CycleID,
		AuthorizerID: rule.AuthorizerID, ConfigurationVersion: rule.Version, TemplateID: rule.TemplateID})
	if err != nil {
		return MessageIntent{}, false, err
	}
	intent, err = scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE business_id=$1 AND id=$2 FOR UPDATE", rule.BusinessID, intent.ID))
	if err != nil {
		return MessageIntent{}, false, err
	}
	blocked, err := hasBlockingAttempt(ctx, tx, intent.ID)
	if err != nil {
		return MessageIntent{}, false, err
	}
	if blocked {
		return intent, false, nil
	}
	notBefore, err := retryNotBefore(ctx, tx, intent.ID)
	if err != nil {
		return MessageIntent{}, false, err
	}
	if notBefore != nil && runAfter.Before(*notBefore) {
		runAfter = *notBefore
	}
	var terminalJob bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE resource_id=$1 AND kind='message_dispatch'
		AND resource_version=$2 AND status IN ('done','failed','canceled'))`, intent.ID, intent.Version).Scan(&terminalJob); err != nil {
		return MessageIntent{}, false, err
	}
	if intent.ConfigurationVersion != rule.Version || intent.AuthorizerID != rule.AuthorizerID || intent.TemplateID != rule.TemplateID || intent.Status != "pending" || terminalJob {
		if err := jobs.Cancel(ctx, tx, rule.BusinessID, "message:"+intent.ID+":"+strconv.FormatInt(intent.Version, 10)); err != nil {
			return MessageIntent{}, false, err
		}
		if _, err := tx.Exec(ctx, `UPDATE message_intents SET authorizer_id=$2,configuration_version=$3,template_id=$4,status='pending',reason='',version=version+1
			WHERE id=$1`, intent.ID, rule.AuthorizerID, rule.Version, rule.TemplateID); err != nil {
			return MessageIntent{}, false, err
		}
		intent, err = scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE id=$1", intent.ID))
		if err != nil {
			return MessageIntent{}, false, err
		}
	}
	_, queued, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: rule.BusinessID, Kind: "message_dispatch",
		DedupeKey: "message:" + intent.ID + ":" + strconv.FormatInt(intent.Version, 10), ResourceID: intent.ID, ResourceVersion: intent.Version, RunAfter: runAfter, MaxAttempts: 5})
	return intent, queued, err
}

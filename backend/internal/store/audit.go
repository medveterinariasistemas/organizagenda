package store

import (
	"context"
	"errors"
	"regexp"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
)

type AuditOrigin string

const (
	OriginAccount   AuditOrigin = "account"
	OriginBootstrap AuditOrigin = "bootstrap"
	OriginWorker    AuditOrigin = "worker"
	OriginWebhook   AuditOrigin = "webhook"
	// OriginPublic marca pedidos feitos pelo link público de agendamento, sem conta.
	OriginPublic AuditOrigin = "public"
)

var auditName = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,63}$`)

type AuditEvent struct {
	ID              string
	ActorID         string
	Origin          AuditOrigin
	BusinessID      string
	ResourceType    string
	ResourceID      string
	Action          string
	PreviousVersion *int64
	Version         *int64
	RequestID       string
}

func (event AuditEvent) validate() error {
	switch event.Origin {
	case OriginAccount:
		if !httpapi.ValidID(event.ActorID) {
			return errors.New("account audit requires an actor")
		}
	case OriginBootstrap, OriginWorker, OriginWebhook, OriginPublic:
	default:
		return errors.New("invalid audit origin")
	}
	if !httpapi.ValidID(event.ResourceID) || !auditName.MatchString(event.ResourceType) || !auditName.MatchString(event.Action) {
		return errors.New("invalid audit resource or action")
	}
	for _, id := range []string{event.ID, event.ActorID, event.BusinessID} {
		if id != "" && !httpapi.ValidID(id) {
			return errors.New("invalid audit identifier")
		}
	}
	for _, version := range []*int64{event.PreviousVersion, event.Version} {
		if version != nil && *version <= 0 {
			return errors.New("invalid audit version")
		}
	}
	if len(event.RequestID) > 64 {
		return errors.New("invalid audit request ID")
	}
	return nil
}

func appendAudit(ctx context.Context, tx pgx.Tx, event AuditEvent) error {
	if err := event.validate(); err != nil {
		return err
	}
	if event.ID == "" {
		event.ID = httpapi.NewID()
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO audit_events
		(id, actor_id, origin, business_id, resource_type, resource_id, action,
		 previous_version, version, request_id)
		VALUES ($1, NULLIF($2, '')::uuid, $3, NULLIF($4, '')::uuid, $5, $6, $7, $8, $9, NULLIF($10, ''))`,
		event.ID, event.ActorID, event.Origin, event.BusinessID, event.ResourceType,
		event.ResourceID, event.Action, event.PreviousVersion, event.Version, event.RequestID)
	return err
}

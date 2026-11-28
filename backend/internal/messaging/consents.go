package messaging

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/locking"
	"organizagenda/internal/store"
)

type ConsentInput struct {
	Purpose                    Purpose `json:"purpose"`
	State                      string  `json:"state"`
	Source                     string  `json:"source"`
	OccurredAt                 string  `json:"occurred_at"`
	Destination                string  `json:"destination"`
	ExpectedDestinationVersion int64   `json:"expected_destination_version"`
	ExpectedVersion            *int64  `json:"expected_version"`
}

type ConsentEvent struct {
	ID                 string    `json:"id"`
	BusinessID         string    `json:"business_id"`
	ClientID           string    `json:"client_id"`
	Purpose            Purpose   `json:"purpose"`
	Destination        string    `json:"destination"`
	DestinationVersion int64     `json:"destination_version"`
	State              string    `json:"state"`
	Source             string    `json:"source"`
	OccurredAt         time.Time `json:"occurred_at"`
	RecordedAt         time.Time `json:"recorded_at"`
	ActorID            string    `json:"actor_id"`
	Version            int64     `json:"version"`
}

const consentColumns = `e.id::text,e.business_id::text,e.client_id::text,e.purpose,e.destination,e.destination_version,
	e.state,e.source,e.occurred_at,e.recorded_at,e.actor_id::text,e.version`

func scanConsent(row pgx.Row) (ConsentEvent, error) {
	var event ConsentEvent
	err := row.Scan(&event.ID, &event.BusinessID, &event.ClientID, &event.Purpose, &event.Destination, &event.DestinationVersion,
		&event.State, &event.Source, &event.OccurredAt, &event.RecordedAt, &event.ActorID, &event.Version)
	event.OccurredAt, event.RecordedAt = event.OccurredAt.UTC(), event.RecordedAt.UTC()
	return event, err
}

func (s *Service) RecordConsent(ctx context.Context, actorID, requestID, businessID, clientID string, input ConsentInput) (ConsentEvent, error) {
	if s.Clock == nil {
		return ConsentEvent{}, fmt.Errorf("consent clock is not configured")
	}
	now := s.Clock.Now().UTC()
	occurred, err := httpapi.ParseInstant(input.OccurredAt)
	destination, phoneErr := crm.NormalizePhone(input.Destination)
	input.Source = strings.TrimSpace(input.Source)
	if !httpapi.ValidID(clientID) || !validPurpose(input.Purpose) || (input.State != "granted" && input.State != "revoked") ||
		!business.ValidName(input.Source) || err != nil || occurred.IsZero() || occurred.Year() < 1 || occurred.Year() > 9999 ||
		occurred.Nanosecond()%1000 != 0 || occurred.After(now) || phoneErr != nil || destination == "" ||
		input.ExpectedDestinationVersion < 1 || input.ExpectedVersion == nil || *input.ExpectedVersion < 0 {
		return ConsentEvent{}, ErrInvalidInput
	}
	var result ConsentEvent
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := business.RequireAccess(ctx, tx, actorID, businessID); err != nil {
			return nil, err
		}
		if err := locking.Clients(ctx, tx, businessID, clientID); err != nil {
			if errors.Is(err, locking.ErrNotFound) {
				return nil, crm.ErrNotFound
			}
			return nil, err
		}
		var currentDestination string
		var destinationVersion int64
		if err := tx.QueryRow(ctx, `SELECT COALESCE(phone,''),destination_version FROM clients WHERE business_id=$1 AND id=$2 FOR UPDATE`,
			businessID, clientID).Scan(&currentDestination, &destinationVersion); err != nil {
			return nil, err
		}
		if destinationVersion != input.ExpectedDestinationVersion || currentDestination != destination {
			return nil, ErrDestinationChanged
		}
		var version int64
		err := tx.QueryRow(ctx, `SELECT version FROM client_consents WHERE business_id=$1 AND client_id=$2 AND purpose=$3 AND destination_version=$4 FOR UPDATE`,
			businessID, clientID, input.Purpose, destinationVersion).Scan(&version)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if version != *input.ExpectedVersion {
			return nil, ErrVersionConflict
		}
		result, err = scanConsent(tx.QueryRow(ctx, `INSERT INTO consent_events AS e
			(id,business_id,client_id,purpose,destination,destination_version,state,source,occurred_at,actor_id,version)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING `+consentColumns,
			httpapi.NewID(), businessID, clientID, input.Purpose, destination, destinationVersion, input.State, input.Source, occurred, actorID, version+1))
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO client_consents(business_id,client_id,purpose,destination_version,last_event_id,version)
			VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (business_id,client_id,purpose,destination_version)
			DO UPDATE SET last_event_id=EXCLUDED.last_event_id,version=EXCLUDED.version`,
			businessID, clientID, input.Purpose, destinationVersion, result.ID, result.Version); err != nil {
			return nil, err
		}
		event := store.AuditEvent{ActorID: actorID, Origin: store.OriginAccount, BusinessID: businessID, ResourceType: "consent",
			ResourceID: result.ID, Action: "consent." + input.State, Version: &result.Version, RequestID: requestID}
		if *input.ExpectedVersion > 0 {
			event.PreviousVersion = input.ExpectedVersion
		}
		return []store.AuditEvent{event}, nil
	})
	return result, err
}

type ConsentPermission struct {
	Purpose   Purpose       `json:"purpose"`
	State     string        `json:"state"`
	Version   int64         `json:"version"`
	LastEvent *ConsentEvent `json:"last_event"`
}

type ClientPermissions struct {
	ClientID           string              `json:"client_id"`
	Destination        string              `json:"destination"`
	DestinationVersion int64               `json:"destination_version"`
	Permissions        []ConsentPermission `json:"permissions"`
}

func consentClient(ctx context.Context, tx pgx.Tx, businessID, clientID string) (ClientPermissions, error) {
	result := ClientPermissions{ClientID: clientID, Permissions: []ConsentPermission{
		{Purpose: Campaign, State: "not_granted"}, {Purpose: Reminder, State: "not_granted"},
	}}
	err := tx.QueryRow(ctx, `SELECT COALESCE(phone,''),destination_version FROM clients WHERE business_id=$1 AND id=$2`,
		businessID, clientID).Scan(&result.Destination, &result.DestinationVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return ClientPermissions{}, crm.ErrNotFound
	}
	return result, err
}

func (s *Service) GetPermissions(ctx context.Context, actorID, businessID, clientID string) (ClientPermissions, error) {
	if !httpapi.ValidID(clientID) {
		return ClientPermissions{}, crm.ErrNotFound
	}
	var result ClientPermissions
	err := business.View(ctx, s.DB, actorID, businessID, func(tx pgx.Tx) error {
		var err error
		result, err = consentClient(ctx, tx, businessID, clientID)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+consentColumns+` FROM client_consents p JOIN consent_events e ON e.id=p.last_event_id
			WHERE p.business_id=$1 AND p.client_id=$2 AND p.destination_version=$3 AND e.destination=$4`,
			businessID, clientID, result.DestinationVersion, result.Destination)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			event, err := scanConsent(rows)
			if err != nil {
				return err
			}
			for index := range result.Permissions {
				if result.Permissions[index].Purpose == event.Purpose {
					result.Permissions[index] = ConsentPermission{Purpose: event.Purpose, State: event.State, Version: event.Version, LastEvent: &event}
				}
			}
		}
		return rows.Err()
	})
	return result, err
}

func (s *Service) ConsentHistory(ctx context.Context, actorID, businessID, clientID string, page httpapi.Page) (httpapi.PageResult[ConsentEvent], error) {
	if !httpapi.ValidID(clientID) {
		return httpapi.PageResult[ConsentEvent]{}, crm.ErrNotFound
	}
	if page.Limit < 1 || page.Limit > 100 || (page.AfterID != "" && !httpapi.ValidID(page.AfterID)) {
		return httpapi.PageResult[ConsentEvent]{}, ErrInvalidInput
	}
	result := httpapi.PageResult[ConsentEvent]{Items: []ConsentEvent{}}
	err := business.View(ctx, s.DB, actorID, businessID, func(tx pgx.Tx) error {
		if _, err := consentClient(ctx, tx, businessID, clientID); err != nil {
			return err
		}
		var after *time.Time
		if page.AfterID != "" {
			if err := tx.QueryRow(ctx, `SELECT recorded_at FROM consent_events WHERE business_id=$1 AND client_id=$2 AND id=$3`,
				businessID, clientID, page.AfterID).Scan(&after); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrInvalidInput
				}
				return err
			}
		}
		rows, err := tx.Query(ctx, `SELECT `+consentColumns+` FROM consent_events e WHERE e.business_id=$1 AND e.client_id=$2
			AND ($3::timestamptz IS NULL OR (e.recorded_at,e.id)<($3,NULLIF($4,'')::uuid))
			ORDER BY e.recorded_at DESC,e.id DESC LIMIT $5`, businessID, clientID, after, page.AfterID, page.Limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			event, err := scanConsent(rows)
			if err != nil {
				return err
			}
			result.Items = append(result.Items, event)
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

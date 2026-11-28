package messaging

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"organizagenda/internal/business"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func testConsentLifecycle(t *testing.T, database *testkit.Database, db *store.Store, ownerID, businessID, foreignBusinessID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 10, 30, 10, 0, 0, 0, time.UTC)
	service := &Service{DB: db, Clock: clock.NewFake(now)}
	clients := &crm.Service{DB: db}
	client, err := clients.CreateClient(ctx, ownerID, "", businessID, crm.ClientInput{Name: "Consentimento", Phone: "+5511966666666"})
	if err != nil {
		t.Fatal(err)
	}
	input := ConsentInput{Purpose: Campaign, State: "granted", Source: "Autorizacao presencial", OccurredAt: now.Add(-24 * time.Hour).Format(time.RFC3339),
		Destination: client.Phone, ExpectedDestinationVersion: client.DestinationVersion, ExpectedVersion: new(int64(0))}
	campaign, err := service.RecordConsent(ctx, ownerID, "", businessID, client.ID, input)
	if err != nil || campaign.Version != 1 || campaign.OccurredAt.Location() != time.UTC || campaign.RecordedAt.Location() != time.UTC {
		t.Fatalf("explicit consent grant failed: %v", err)
	}
	permissions, err := service.GetPermissions(ctx, ownerID, businessID, client.ID)
	if err != nil || len(permissions.Permissions) != 2 || permissions.Permissions[0].State != "granted" || permissions.Permissions[1].State != "not_granted" {
		t.Fatalf("campaign consent authorized reminders: %v", err)
	}
	reminderInput := input
	reminderInput.Purpose = Reminder
	if _, err := service.RecordConsent(ctx, ownerID, "", businessID, client.ID, reminderInput); err != nil {
		t.Fatal(err)
	}
	beforeInvalid, err := service.ConsentHistory(ctx, ownerID, businessID, client.ID, httpapi.Page{Limit: 25})
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*ConsentInput){
		func(value *ConsentInput) { value.Purpose = "clinical" },
		func(value *ConsentInput) { value.Source = " " },
		func(value *ConsentInput) { value.Destination = "" },
		func(value *ConsentInput) { value.OccurredAt = now.Add(time.Microsecond).Format(time.RFC3339Nano) },
		func(value *ConsentInput) { value.ExpectedDestinationVersion = 0 },
		func(value *ConsentInput) { value.ExpectedVersion = new(int64(-1)) },
		func(value *ConsentInput) { value.ExpectedVersion = nil },
	} {
		invalid := input
		change(&invalid)
		if _, err := service.RecordConsent(ctx, ownerID, "", businessID, client.ID, invalid); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("incomplete/future consent accepted: %v", err)
		}
		afterInvalid, err := service.ConsentHistory(ctx, ownerID, businessID, client.ID, httpapi.Page{Limit: 25})
		if err != nil || !reflect.DeepEqual(beforeInvalid, afterInvalid) {
			t.Fatalf("invalid consent changed immutable evidence history: %v", err)
		}
	}
	if _, err := service.RecordConsent(ctx, ownerID, "", businessID, client.ID, input); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale consent overwrote current permission: %v", err)
	}
	if _, err := service.GetPermissions(ctx, ownerID, foreignBusinessID, client.ID); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("foreign permissions exposed: %v", err)
	}
	withdraw := input
	withdraw.State, withdraw.Source, withdraw.OccurredAt, withdraw.ExpectedVersion = "revoked", "Solicitacao de retirada", now.Format(time.RFC3339), &campaign.Version
	if _, err := service.RecordConsent(ctx, ownerID, "", businessID, client.ID, withdraw); err != nil {
		t.Fatal(err)
	}
	permissions, err = service.GetPermissions(ctx, ownerID, businessID, client.ID)
	if err != nil || permissions.Permissions[0].State != "revoked" || permissions.Permissions[1].State != "granted" {
		t.Fatalf("withdrawal crossed purpose boundaries: %v", err)
	}
	updated, err := clients.UpdateClient(ctx, ownerID, "", businessID, client.ID, crm.ClientUpdate{Phone: new("+55 (11) 96666-6666"), ExpectedVersion: client.Version})
	if err != nil || updated.DestinationVersion != client.DestinationVersion {
		t.Fatalf("formatting only changed consent destination: %v", err)
	}
	permissions, err = service.GetPermissions(ctx, ownerID, businessID, client.ID)
	if err != nil || permissions.Permissions[1].State != "granted" {
		t.Fatalf("formatting only invalidated consent: %v", err)
	}
	for _, phone := range []string{"+5511955555555", client.Phone} {
		updated, err = clients.UpdateClient(ctx, ownerID, "", businessID, client.ID, crm.ClientUpdate{Phone: &phone, ExpectedVersion: updated.Version})
		if err != nil {
			t.Fatal(err)
		}
		permissions, err = service.GetPermissions(ctx, ownerID, businessID, client.ID)
		if err != nil || permissions.Permissions[0].State != "not_granted" || permissions.Permissions[1].State != "not_granted" ||
			permissions.Permissions[0].Version != 0 || permissions.Permissions[1].LastEvent != nil {
			t.Fatalf("new/returned destination reused old consent: %v", err)
		}
	}
	if _, err := service.RecordConsent(ctx, ownerID, "", businessID, client.ID, input); !errors.Is(err, ErrDestinationChanged) {
		t.Fatalf("old destination version reused after return: %v", err)
	}
	input.ExpectedDestinationVersion = updated.DestinationVersion
	if _, err := service.RecordConsent(ctx, ownerID, "", businessID, client.ID, input); err != nil {
		t.Fatalf("explicit new-destination consent failed: %v", err)
	}
	updated, err = clients.UpdateClient(ctx, ownerID, "", businessID, client.ID, crm.ClientUpdate{Phone: new(""), ExpectedVersion: updated.Version})
	if err != nil {
		t.Fatal(err)
	}
	permissions, err = service.GetPermissions(ctx, ownerID, businessID, client.ID)
	if err != nil || permissions.Destination != "" || permissions.Permissions[0].State != "not_granted" {
		t.Fatalf("removed destination retained eligible consent: %v", err)
	}
	firstPage, err := service.ConsentHistory(ctx, ownerID, businessID, client.ID, httpapi.Page{Limit: 1})
	if err != nil || len(firstPage.Items) != 1 || firstPage.NextCursor == "" {
		t.Fatalf("consent history pagination failed: %v", err)
	}
	rest, err := service.ConsentHistory(ctx, ownerID, businessID, client.ID, httpapi.Page{Limit: 25, AfterID: firstPage.Items[0].ID})
	if err != nil || len(rest.Items) != 3 {
		t.Fatalf("consent history lost prior destinations or withdrawal: %v", err)
	}
	for _, event := range append(firstPage.Items, rest.Items...) {
		if event.BusinessID != businessID || event.ClientID != client.ID || event.ActorID != ownerID ||
			event.Destination == "" || event.DestinationVersion < 1 || event.Source == "" || event.Version < 1 ||
			event.OccurredAt.IsZero() || event.RecordedAt.IsZero() || event.RecordedAt.Location() != time.UTC ||
			(event.Purpose != Campaign && event.Purpose != Reminder) {
			t.Fatal("consent evidence omitted scope, purpose, destination version, actor or occurrence/recording time")
		}
	}
	if _, err := service.ConsentHistory(ctx, ownerID, businessID, client.ID, httpapi.Page{Limit: 25, AfterID: httpapi.NewID()}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("foreign history cursor accepted: %v", err)
	}
	updated, err = clients.UpdateClient(ctx, ownerID, "", businessID, client.ID, crm.ClientUpdate{Phone: &client.Phone, ExpectedVersion: updated.Version})
	if err != nil {
		t.Fatal(err)
	}
	input.ExpectedDestinationVersion = updated.DestinationVersion
	if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := database.Migrator.Exec(context.Background(), "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
			t.Error(err)
		}
	})
	if _, err := service.RecordConsent(ctx, ownerID, "", businessID, client.ID, input); err == nil {
		t.Fatal("consent committed without mandatory audit")
	}
	permissions, err = service.GetPermissions(ctx, ownerID, businessID, client.ID)
	if err != nil || permissions.Permissions[0].State != "not_granted" {
		t.Fatalf("failed audit changed consent projection: %v", err)
	}
	history, err := service.ConsentHistory(ctx, ownerID, businessID, client.ID, httpapi.Page{Limit: 25})
	if err != nil || len(history.Items) != 4 {
		t.Fatalf("failed audit appended consent history: %v", err)
	}
	if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RecordConsent(ctx, ownerID, "", businessID, client.ID, input); err != nil {
		t.Fatalf("rolled-back consent could not retry: %v", err)
	}
	for _, statement := range []string{"UPDATE consent_events SET source='changed' WHERE id=$1", "DELETE FROM consent_events WHERE id=$1"} {
		if _, err := db.Pool.Exec(ctx, statement, campaign.ID); err == nil {
			t.Fatal("consent event history was mutable")
		}
	}
}

package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"organizagenda/internal/business"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func TestAdministrativeChannelSyncIsScopedVersionedAuditedAndFailClosed(t *testing.T) {
	database := testkit.NewDatabase(t)
	ctx := context.Background()
	db := &store.Store{Pool: database.Pool}
	accounts := &identity.Service{DB: db}
	password := rand.Text()
	admin, err := accounts.Bootstrap(ctx, "Administradora", "administrator", password)
	if err != nil {
		t.Fatal(err)
	}
	admin, err = accounts.ChangePassword(ctx, admin.ID, "", password, rand.Text(), admin.CredentialVersion)
	if err != nil {
		t.Fatal(err)
	}
	provisioned, err := accounts.CreateAccount(ctx, admin.ID, "", identity.AccountInput{Name: "Responsavel", Login: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := accounts.ChangePassword(ctx, provisioned.Account.ID, "", provisioned.InitialPassword, rand.Text(), provisioned.Account.CredentialVersion)
	if err != nil {
		t.Fatal(err)
	}
	businesses := &business.Service{DB: db}
	first, err := businesses.Create(ctx, admin.ID, "", "Negocio A", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	second, err := businesses.Create(ctx, admin.ID, "", "Negocio B", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := businesses.Assign(ctx, admin.ID, "", first.ID, owner.ID, business.Owner); err != nil {
		t.Fatal(err)
	}
	type responseState struct {
		status      int
		phoneStatus string
		templates   []ProviderTemplate
	}
	var state atomic.Value
	models := fixtureTemplates()
	state.Store(responseState{200, "CONNECTED", models})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := state.Load().(responseState)
		if current.status != 200 {
			http.Error(w, "fixture-token", current.status)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/phone_numbers") {
			json.NewEncoder(w).Encode(map[string]any{"data": []ProviderPhone{{ID: "222", DisplayPhoneNumber: "+5511999999999", VerifiedName: "Fixture", Status: current.phoneStatus, VerificationStatus: "VERIFIED"}}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": current.templates})
	}))
	defer server.Close()
	graph := NewGraph(testSecrets{"WHATSAPP_TOKEN": "fixture-token", "WHATSAPP_APP_SECRET": "fixture-app-secret", "WHATSAPP_VERIFY_TOKEN": "fixture-verify-token"})
	graph.base, graph.client = server.URL+"/"+GraphVersion, server.Client()
	service := &Service{DB: db, Graph: graph}
	config := Configuration{WABAID: "111", PhoneNumberID: "222", TokenRef: "WHATSAPP_TOKEN", AppSecretRef: "WHATSAPP_APP_SECRET", VerifyTokenRef: "WHATSAPP_VERIFY_TOKEN", Enabled: true,
		Templates: []TemplateBinding{
			{ProviderID: "333", Purpose: Campaign, Variables: []string{"client_first_name", "business_name"}, ReviewedContentHash: ContentHash(models[0])},
			{ProviderID: "444", Purpose: Reminder, Variables: []string{"business_name", "appointment_date", "appointment_time"}, ReviewedContentHash: ContentHash(models[1])},
		}}
	if _, err := service.GetChannel(ctx, owner.ID, first.ID); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing channel was hidden: %v", err)
	}
	if _, err := service.Configure(ctx, owner.ID, "", first.ID, config); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("nonadministrator configured channel: %v", err)
	}
	channel, err := service.Configure(ctx, admin.ID, "", first.ID, config)
	if err != nil || !channel.Active || channel.Version != 1 || channel.SyncedAt.IsZero() {
		t.Fatalf("verified channel configuration failed: %v", err)
	}
	if _, err := service.GetChannel(ctx, admin.ID, first.ID); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("administration implied operational access: %v", err)
	}
	if _, err := service.GetChannel(ctx, owner.ID, second.ID); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("foreign channel exposed: %v", err)
	}
	if _, err := service.Configure(ctx, admin.ID, "", first.ID, config); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale configuration overwrote channel: %v", err)
	}
	for _, purpose := range []Purpose{Campaign, Reminder} {
		templates, err := service.ListTemplates(ctx, owner.ID, first.ID, purpose)
		if err != nil || len(templates) != 1 || templates[0].Purpose != purpose || !templates[0].Eligible {
			t.Fatalf("purpose-scoped selection failed: %v", err)
		}
	}
	encoded, err := json.Marshal(channel)
	if err != nil || strings.Contains(string(encoded), "fixture-token") || strings.Contains(string(encoded), "WHATSAPP_") {
		t.Fatal("channel DTO disclosed credentials or secret references")
	}
	t.Run("durable preparation", func(t *testing.T) {
		selected, err := service.ListTemplates(ctx, owner.ID, first.ID, Campaign)
		if err != nil || len(selected) != 1 {
			t.Fatalf("missing campaign fixture template: %v", err)
		}
		testDurableMessagePreparation(t, db, owner.ID, first.ID, selected[0].ID)
	})
	t.Run("purpose and destination consent", func(t *testing.T) {
		testConsentLifecycle(t, database, db, owner.ID, first.ID, second.ID)
	})
	t.Run("scheduled campaign commands", func(t *testing.T) {
		selected, err := service.ListTemplates(ctx, owner.ID, first.ID, Campaign)
		if err != nil || len(selected) != 1 {
			t.Fatalf("missing campaign fixture template: %v", err)
		}
		reminders, err := service.ListTemplates(ctx, owner.ID, first.ID, Reminder)
		if err != nil || len(reminders) != 1 {
			t.Fatalf("missing reminder fixture template: %v", err)
		}
		testCampaignCommands(t, database, db, owner.ID, first.ID, second.ID, selected[0].ID, reminders[0].ID)
		testReactivationCycles(t, database, db, owner.ID, first.ID, second.ID, selected[0].ID, reminders[0].ID)
		t.Run("reminder planning", func(t *testing.T) {
			testReminderPlanning(t, database, db, owner.ID, first.ID, reminders[0].ID, selected[0].ID)
		})
		t.Run("dispatch eligibility", func(t *testing.T) {
			testDispatchEligibility(t, database, db, owner.ID, first.ID, selected[0].ID, reminders[0].ID, graph, func(mode string) {
				current := append([]ProviderTemplate(nil), models...)
				phone := "CONNECTED"
				if mode == "reject_template" {
					current[0].Status = "REJECTED"
				}
				if mode == "offline_channel" {
					phone = "DISCONNECTED"
				}
				state.Store(responseState{200, phone, current})
			})
		})
	})
	t.Run("authenticated webhook inbox", func(t *testing.T) {
		testAuthenticatedInbox(t, database, db, graph, first.ID, second.ID)
	})
	config.ExpectedVersion = channel.Version
	revoked := append([]ProviderTemplate{}, models...)
	revoked[0].Status = "REJECTED"
	state.Store(responseState{200, "DISCONNECTED", revoked})
	channel, err = service.Configure(ctx, admin.ID, "", first.ID, config)
	if err != nil || channel.Active || channel.BlockedReason != "channel_not_connected" || len(channel.TemplateIssues) != 1 ||
		channel.TemplateIssues[0].Reason != "template_not_approved" {
		t.Fatalf("provider activation/approval revocation was hidden: %v", err)
	}
	if templates, err := service.ListTemplates(ctx, owner.ID, first.ID, Campaign); err != nil || len(templates) != 0 {
		t.Fatalf("revoked template remained selectable: %v", err)
	}
	if templates, err := service.ListTemplates(ctx, owner.ID, first.ID, Reminder); err != nil || len(templates) != 1 || templates[0].Eligible {
		t.Fatalf("disconnected channel remained sendable: %v", err)
	}
	state.Store(responseState{503, "CONNECTED", models})
	config.ExpectedVersion = channel.Version
	if _, err := service.Configure(ctx, admin.ID, "", first.ID, config); !errors.Is(err, ErrProvider) {
		t.Fatalf("provider outage produced success: %v", err)
	}
	disabled, err := service.Disable(ctx, admin.ID, "", first.ID, channel.Version)
	if err != nil || disabled.Active || disabled.Enabled || disabled.BlockedReason != "channel_disabled" {
		t.Fatalf("offline emergency disable required provider availability: %v", err)
	}
	channel = disabled
	state.Store(responseState{200, "CONNECTED", models})
	config.ExpectedVersion = channel.Version
	if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := database.Migrator.Exec(context.Background(), "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
			t.Error(err)
		}
	})
	if _, err := service.Configure(ctx, admin.ID, "", first.ID, config); err == nil {
		t.Fatal("configuration committed without mandatory audit")
	}
	retained, err := service.GetChannel(ctx, owner.ID, first.ID)
	if err != nil || retained.Version != channel.Version || retained.Active {
		t.Fatalf("failed audit changed channel configuration: %v", err)
	}
}

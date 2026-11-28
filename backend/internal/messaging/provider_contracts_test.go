package messaging

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"organizagenda/internal/httpapi"
)

func testOfficialChannelContracts(t *testing.T, service *Service, create func(bool) dispatchFixture,
	newReminder func() (dispatchFixture, ReminderSettings, reminderAppointment), prepare func(dispatchFixture) PreparedDispatch,
	mode, snapshot func(string), posts func() int32, receive func() templateSend) {
	t.Helper()
	ctx := context.Background()
	defer snapshot("healthy")
	defer mode("accept")
	t.Run("provider readiness is reread immediately before both message purposes", func(t *testing.T) {
		for _, reminder := range []bool{false, true} {
			for _, change := range []struct{ mode, reason string }{
				{"offline", "channel_not_connected"}, {"approval_revoked", "template_not_approved"},
				{"content_changed", "template_content_changed"}, {"category_changed", "template_content_changed"},
				{"language_changed", "template_content_changed"}, {"missing", "template_missing"},
			} {
				name := "campaign/"
				if reminder {
					name = "reminder/"
				}
				t.Run(name+change.mode, func(t *testing.T) {
					snapshot("healthy")
					mode("accept")
					var fixture dispatchFixture
					if reminder {
						fixture, _, _ = newReminder()
					} else {
						fixture = create(true)
					}
					prepared := prepare(fixture)
					snapshot(change.mode)
					defer snapshot("healthy")
					before := posts()
					result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
					if err != nil || result.State != "rejected" || result.Reason != change.reason || posts() != before ||
						result.ProviderMessageID != "" || result.ProviderRecipientID != "" {
						t.Fatalf("changed live provider reached a POST or success: %+v calls=%d err=%v", result, posts()-before, err)
					}
					attempts, err := service.MessageAttempts(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID, fixture.intent.ID, httpapi.Page{Limit: 25})
					if err != nil || len(attempts.Items) != 1 || attempts.Items[0].State != "rejected" ||
						attempts.Items[0].Reason != change.reason || attempts.Items[0].AcceptanceKnown || attempts.Items[0].DeliveryConfirmed {
						t.Fatalf("live exclusion was not consultable without false delivery: %+v %v", attempts, err)
					}
				})
			}
		}
	})
	t.Run("actual positional marketing payload uses only reviewed safe fields", func(t *testing.T) {
		snapshot("healthy")
		mode("accept")
		fixture := create(true)
		prepared := prepare(fixture)
		if result, err := service.SubmitDispatch(ctx, fixture.claim, prepared); err != nil || result.State != "accepted" {
			t.Fatalf("official campaign failed submission: %+v %v", result, err)
		}
		payload := receive()
		var businessName string
		if err := service.DB.Pool.QueryRow(ctx, "SELECT name FROM businesses WHERE id=$1", fixture.intent.BusinessID).Scan(&businessName); err != nil {
			t.Fatal(err)
		}
		if payload.MessagingProduct != "whatsapp" || payload.RecipientType != "individual" || payload.Type != "template" ||
			payload.To != strings.TrimPrefix(fixture.client.Phone, "+") || payload.Correlation != prepared.Attempt.Correlation ||
			payload.Template.Name != "retorno" || payload.Template.Language.Code != "pt_BR" || len(payload.Template.Components) != 1 {
			t.Fatalf("unexpected official marketing envelope: %+v", payload)
		}
		component := payload.Template.Components[0]
		if component.Type != "body" || component.SubType != "" || component.Index != "" || len(component.Parameters) != 2 ||
			component.Parameters[0].Text != strings.Fields(fixture.client.Name)[0] || component.Parameters[1].Text != businessName {
			t.Fatalf("positional reviewed parameter order changed: %+v", component)
		}
		for _, parameter := range component.Parameters {
			if parameter.Type != "text" || parameter.ParameterName != "" || parameter.Payload != "" {
				t.Fatalf("marketing gained an unreviewed dynamic field: %+v", parameter)
			}
		}
	})
	t.Run("actual named utility payload binds localized date time and one-use buttons", func(t *testing.T) {
		snapshot("healthy")
		mode("accept")
		fixture, _, appointment := newReminder()
		prepared := prepare(fixture)
		if result, err := service.SubmitDispatch(ctx, fixture.claim, prepared); err != nil || result.State != "accepted" {
			t.Fatalf("official reminder failed submission: %+v %v", result, err)
		}
		payload := receive()
		var businessName, zone string
		if err := service.DB.Pool.QueryRow(ctx, "SELECT name,timezone FROM businesses WHERE id=$1", fixture.intent.BusinessID).Scan(&businessName, &zone); err != nil {
			t.Fatal(err)
		}
		location, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		local := appointment.Start.In(location)
		if payload.Type != "template" || payload.Template.Name != "lembrete" || payload.Template.Language.Code != "pt_BR" ||
			len(payload.Template.Components) != 3 {
			t.Fatalf("utility envelope omitted reviewed template/components: %+v", payload)
		}
		body := payload.Template.Components[0]
		want := map[string]string{"business_name": businessName, "appointment_date": local.Format("02/01/2006"), "appointment_time": local.Format("15:04")}
		if body.Type != "body" || len(body.Parameters) != len(want) {
			t.Fatalf("utility body did not match named contract: %+v", body)
		}
		for _, parameter := range body.Parameters {
			value, ok := want[parameter.ParameterName]
			if !ok || parameter.Type != "text" || parameter.Text != value || parameter.Payload != "" {
				t.Fatalf("unreviewed or duplicate named parameter: %+v", parameter)
			}
			delete(want, parameter.ParameterName)
		}
		for index, button := range payload.Template.Components[1:] {
			expected := []string{prepared.tokens.confirm, prepared.tokens.cancel}[index]
			if button.Type != "button" || button.SubType != "quick_reply" || button.Index != []string{"0", "1"}[index] ||
				len(button.Parameters) != 1 || button.Parameters[0].Type != "payload" || button.Parameters[0].Payload != expected ||
				button.Parameters[0].Text != "" || button.Parameters[0].ParameterName != "" {
				t.Fatalf("outbound quick reply was confused with template creation: %+v", button)
			}
		}
	})
	t.Run("unreviewed clinical variable bindings never survive final preparation", func(t *testing.T) {
		snapshot("healthy")
		mode("accept")
		fixture := create(true)
		prepared := prepare(fixture)
		var original []string
		if err := service.DB.Pool.QueryRow(ctx, "SELECT variables FROM message_templates WHERE id=$1", fixture.intent.TemplateID).Scan(&original); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := service.DB.Pool.Exec(ctx, "UPDATE message_templates SET variables=$2 WHERE id=$1", fixture.intent.TemplateID, original); err != nil {
				t.Error(err)
			}
		}()
		changed := slices.Clone(original)
		changed[0] = "diagnosis"
		if _, err := service.DB.Pool.Exec(ctx, "UPDATE message_templates SET variables=$2 WHERE id=$1", fixture.intent.TemplateID, changed); err != nil {
			t.Fatal(err)
		}
		before := posts()
		result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
		if err != nil || result.State != "rejected" || result.Reason != "template_variable_mismatch" || posts() != before {
			t.Fatalf("clinical binding entered provider payload: %+v %v", result, err)
		}
	})
	t.Run("missing provider credential yields safe explicit failure without credential disclosure", func(t *testing.T) {
		snapshot("healthy")
		mode("accept")
		fixture := create(true)
		prepared := prepare(fixture)
		original := service.Graph.secrets
		service.Graph.secrets = testSecrets{}
		defer func() { service.Graph.secrets = original }()
		var logs bytes.Buffer
		logger := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
		defer slog.SetDefault(logger)
		before := posts()
		result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
		if err != nil || result.State != "rejected" || result.Reason != "provider_preflight_unavailable" || result.RetryAt == nil || posts() != before {
			t.Fatalf("credential failure became success or unknown provider entry: %+v %v", result, err)
		}
		attempts, err := service.MessageAttempts(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID, fixture.intent.ID, httpapi.Page{Limit: 25})
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(attempts)
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{"fixture-token", "fixture-app-secret", "WHATSAPP_TOKEN", "WHATSAPP_APP_SECRET",
			prepared.Attempt.Correlation, prepared.tokens.confirm, prepared.tokens.cancel} {
			if private != "" && (strings.Contains(string(encoded), private) || strings.Contains(logs.String(), private)) {
				t.Fatalf("provider credential/capability reached public output or logs")
			}
		}
	})
}

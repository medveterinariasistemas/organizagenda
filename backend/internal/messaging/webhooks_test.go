package messaging

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func signWebhook(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestWebhookParsingEnforcesExactBatchBoundsAndDropsUntrustedContent(t *testing.T) {
	build := func(count int) []byte {
		t.Helper()
		messages := make([]webhookMessage, count)
		for index := range messages {
			messages[index] = webhookMessage{ID: "wamid.bound", From: "5599991111222", Timestamp: "1793700000", Type: "text"}
		}
		value := webhookValue{Product: "whatsapp", Messages: messages}
		value.Metadata.PhoneID = "222"
		body, err := json.Marshal(map[string]any{"object": "whatsapp_business_account", "entry": []any{
			map[string]any{"id": "111", "changes": []any{map[string]any{"field": "messages", "value": value}}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		return body
	}
	if events, err := parseWebhook(build(1000)); err != nil || len(events) != 1000 {
		t.Fatalf("documented exact event bound was not accepted: count=%d err=%v", len(events), err)
	}
	if _, err := parseWebhook(build(1001)); !errors.Is(err, ErrWebhookPayload) {
		t.Fatalf("over-limit batch was accepted: %v", err)
	}
	for _, invalid := range [][]byte{
		[]byte(`{"object":"whatsapp_business_account","entry":[]}`),
		[]byte(`{"object":"other","entry":[{}]}`),
		append(build(1), []byte(` {}`)...),
		append([]byte{0xff}, build(1)...),
	} {
		if _, err := parseWebhook(invalid); !errors.Is(err, ErrWebhookPayload) {
			t.Fatalf("invalid envelope was accepted: %v", err)
		}
	}
	for _, invalid := range []string{"-1", "+1", "01", "1.5", "9223372036854775807", "253402300800"} {
		if _, err := webhookInstant(invalid); !errors.Is(err, ErrWebhookPayload) {
			t.Fatalf("invalid provider instant was accepted: %s %v", invalid, err)
		}
	}
}

func testAuthenticatedInbox(t *testing.T, database *testkit.Database, db *store.Store, graph *Graph, businessID, otherBusinessID string) {
	t.Helper()
	ctx := context.Background()
	source := clock.NewFake(time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC))
	service := &Service{DB: db, Graph: graph, Clock: source}
	var anchorID string
	if err := db.Pool.QueryRow(ctx, "SELECT id::text FROM whatsapp_channels WHERE business_id=$1", businessID).Scan(&anchorID); err != nil {
		t.Fatal(err)
	}
	otherChannelID := httpapi.NewID()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO whatsapp_channels(id,business_id,waba_id,phone_number_id,token_ref,app_secret_ref,verify_token_ref,
		display_phone_number,verified_name,enabled,provider_status,verification_status,synced_at)
		VALUES($1,$2,'999','888','WHATSAPP_TOKEN','WHATSAPP_APP_SECRET','WHATSAPP_VERIFY_TOKEN','+5511988888888','Outro negocio',false,'DISCONNECTED','VERIFIED',$3)`,
		otherChannelID, otherBusinessID, source.Now()); err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	entry := func(wabaID, phoneID string, messages, statuses []map[string]any) map[string]any {
		return map[string]any{"id": wabaID, "changes": []any{map[string]any{"field": "messages", "value": map[string]any{
			"messaging_product": "whatsapp", "metadata": map[string]string{"phone_number_id": phoneID}, "messages": messages, "statuses": statuses,
			"business_id": otherBusinessID}}}}
	}
	body := func(entries ...map[string]any) []byte {
		t.Helper()
		result, err := json.Marshal(map[string]any{"object": "whatsapp_business_account", "entry": entries})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	message := func(id string) map[string]any {
		return map[string]any{"id": id, "from": "5599991111222", "type": "button", "timestamp": "1793700000",
			"context": map[string]string{"id": "wamid.outbound"}, "button": map[string]string{"payload": token, "text": "Confirmar"}}
	}
	status := func(id string) map[string]any {
		return map[string]any{"id": id, "recipient_id": "5599991111222", "status": "delivered", "timestamp": "1793700000"}
	}
	counts := func() [3]int {
		t.Helper()
		var result [3]int
		if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM webhook_batches),(SELECT count(*) FROM webhook_events),
			(SELECT count(*) FROM jobs WHERE kind='webhook_event')`).Scan(&result[0], &result[1], &result[2]); err != nil {
			t.Fatal(err)
		}
		return result
	}
	t.Run("challenge requires exact configured verification token", func(t *testing.T) {
		if result, err := service.WebhookChallenge(ctx, anchorID, "subscribe", "fixture-verify-token", "123456"); err != nil || result != "123456" {
			t.Fatalf("valid challenge was rejected: %v", err)
		}
		for _, test := range []struct{ id, mode, token string }{
			{anchorID, "subscribe", "wrong"}, {anchorID, "unsubscribe", "fixture-verify-token"}, {httpapi.NewID(), "subscribe", "fixture-verify-token"},
		} {
			if _, err := service.WebhookChallenge(ctx, test.id, test.mode, test.token, "123456"); !errors.Is(err, ErrWebhookAuthentication) {
				t.Fatalf("challenge did not fail closed: %v", err)
			}
		}
	})
	t.Run("signature covers raw bytes before any event parsing", func(t *testing.T) {
		before := counts()
		invalid := []byte("{not JSON")
		if _, err := service.ReceiveWebhook(ctx, anchorID, signWebhook(invalid, "wrong"), invalid); !errors.Is(err, ErrWebhookAuthentication) {
			t.Fatalf("unauthenticated JSON reached parsing: %v", err)
		}
		if _, err := service.ReceiveWebhook(ctx, anchorID, signWebhook(invalid, "fixture-app-secret"), invalid); !errors.Is(err, ErrWebhookPayload) {
			t.Fatalf("authenticated malformed payload was accepted: %v", err)
		}
		valid := body(entry("111", "222", []map[string]any{message("wamid.tampered")}, nil))
		if _, err := service.ReceiveWebhook(ctx, anchorID, signWebhook(valid, "fixture-app-secret"), append(valid, ' ')); !errors.Is(err, ErrWebhookAuthentication) {
			t.Fatalf("signature was not checked over original bytes: %v", err)
		}
		if counts() != before {
			t.Fatal("authentication/parsing failure persisted inbox work")
		}
	})
	t.Run("all channels must prove the same app signature and actual registered identity", func(t *testing.T) {
		before := counts()
		for _, invalid := range [][]byte{
			body(entry("999", "222", []map[string]any{message("wamid.wrong-waba")}, nil)),
			body(entry("111", "777", []map[string]any{message("wamid.unknown-phone")}, nil)),
			body(entry("111", "222", []map[string]any{message("wamid.partial-valid")}, nil), entry("999", "777", nil, []map[string]any{status("wamid.partial-invalid")})),
		} {
			if _, err := service.ReceiveWebhook(ctx, anchorID, signWebhook(invalid, "fixture-app-secret"), invalid); !errors.Is(err, ErrWebhookAuthentication) {
				t.Fatalf("foreign identity was accepted: %v", err)
			}
		}
		if _, err := db.Pool.Exec(ctx, "UPDATE whatsapp_channels SET app_secret_ref='WHATSAPP_OTHER_APP_SECRET' WHERE id=$1", otherChannelID); err != nil {
			t.Fatal(err)
		}
		func() {
			defer func() {
				if _, err := db.Pool.Exec(ctx, "UPDATE whatsapp_channels SET app_secret_ref='WHATSAPP_APP_SECRET' WHERE id=$1", otherChannelID); err != nil {
					t.Fatal(err)
				}
			}()
			copy := *graph
			copy.secrets = testSecrets{"WHATSAPP_APP_SECRET": "fixture-app-secret", "WHATSAPP_OTHER_APP_SECRET": "different-app-secret"}
			other := &Service{DB: db, Graph: &copy, Clock: source}
			mixed := body(entry("111", "222", []map[string]any{message("wamid.partial-valid")}, nil), entry("999", "888", nil, []map[string]any{status("wamid.other-app")}))
			if _, err := other.ReceiveWebhook(ctx, anchorID, signWebhook(mixed, "fixture-app-secret"), mixed); !errors.Is(err, ErrWebhookAuthentication) {
				t.Fatalf("one valid anchor authenticated another app: %v", err)
			}
		}()
		if counts() != before {
			t.Fatal("invalid mixed batch committed a partial receipt")
		}
	})
	t.Run("atomic mixed-business receipt deduplicates events and preserves first authenticated receipt", func(t *testing.T) {
		baseline := counts()
		privateText := "conteudo privado que nao deve ser persistido"
		free := map[string]any{"id": "wamid.unsupported", "from": "5599991111222", "type": "text", "timestamp": "1793700000", "text": map[string]string{"body": privateText}}
		raw := body(entry("111", "222", []map[string]any{message("wamid.reply"), free}, []map[string]any{status("wamid.delivery")}),
			entry("999", "888", nil, []map[string]any{status("wamid.other-delivery")}))
		firstAt := source.Now()
		first, err := service.ReceiveWebhook(ctx, anchorID, signWebhook(raw, "fixture-app-secret"), raw)
		if err != nil || first.Inserted != 4 || first.Duplicates != 0 {
			t.Fatalf("full batch was not persisted: %+v %v", first, err)
		}
		source.Advance(time.Hour)
		reformatted := append([]byte(" \n"), raw...)
		var wait sync.WaitGroup
		for range 4 {
			wait.Go(func() {
				receipt, err := service.ReceiveWebhook(ctx, anchorID, signWebhook(reformatted, "fixture-app-secret"), reformatted)
				if err != nil || receipt.Inserted != 0 || receipt.Duplicates != 4 {
					t.Errorf("duplicate receipt changed domain work: %+v %v", receipt, err)
				}
			})
		}
		wait.Wait()
		var events, jobs, other, firstTimes int
		if err := db.Pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE business_id=$1),count(*) FILTER(WHERE first_received_at=$2),
			(SELECT count(*) FROM jobs WHERE kind='webhook_event') FROM webhook_events`, otherBusinessID, firstAt).
			Scan(&events, &other, &firstTimes, &jobs); err != nil || events != baseline[1]+4 || jobs != baseline[2]+4 || other != 1 || firstTimes != 4 {
			t.Fatalf("dedupe/routing/receipt-time invariants differ: %v", err)
		}
		var stored string
		var tokenHash []byte
		if err := db.Pool.QueryRow(ctx, "SELECT to_jsonb(e)::text,reply_token_hash FROM webhook_events e WHERE provider_message_id='wamid.reply'").
			Scan(&stored, &tokenHash); err != nil || strings.Contains(stored, token) || len(tokenHash) != 32 {
			t.Fatalf("raw reply token was persisted or hash was lost: %v", err)
		}
		if err := db.Pool.QueryRow(ctx, "SELECT to_jsonb(e)::text FROM webhook_events e WHERE provider_message_id='wamid.unsupported'").Scan(&stored); err != nil || strings.Contains(stored, privateText) {
			t.Fatalf("free text was retained: %v", err)
		}
		if _, err := db.Pool.Exec(ctx, "UPDATE webhook_events SET first_received_at=first_received_at-INTERVAL '1 hour' WHERE provider_message_id='wamid.reply'"); err == nil {
			t.Fatal("a duplicate could rewrite first receipt")
		}
		conflict := message("wamid.reply")
		conflict["from"] = "5511888888888"
		conflicting := body(entry("111", "222", []map[string]any{conflict}, nil))
		before := counts()
		if _, err := service.ReceiveWebhook(ctx, anchorID, signWebhook(conflicting, "fixture-app-secret"), conflicting); !errors.Is(err, ErrWebhookConflict) || counts() != before {
			t.Fatalf("contradictory authenticated identity overwrote prior evidence: %v", err)
		}
	})
	t.Run("inbox write failure rolls back receipt and permits exact provider redelivery", func(t *testing.T) {
		raw := body(entry("111", "222", []map[string]any{message("wamid.inbox-unavailable")}, nil))
		before := counts()
		func() {
			if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON webhook_events FROM organizagenda_app"); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON webhook_events TO organizagenda_app"); err != nil {
					t.Error(err)
				}
			}()
			if _, err := service.ReceiveWebhook(ctx, anchorID, signWebhook(raw, "fixture-app-secret"), raw); err == nil || counts() != before {
				t.Fatalf("failed inbox write acknowledged or retained partial work: %v", err)
			}
		}()
		if result, err := service.ReceiveWebhook(ctx, anchorID, signWebhook(raw, "fixture-app-secret"), raw); err != nil || result.Inserted != 1 {
			t.Fatalf("provider redelivery did not recover inbox write failure: %+v %v", result, err)
		}
	})
	t.Run("required audit failure rolls back every event batch and job", func(t *testing.T) {
		raw := body(entry("111", "222", []map[string]any{message("wamid.rollback")}, []map[string]any{status("wamid.rollback-status")}))
		before := counts()
		func() {
			if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
					t.Fatal(err)
				}
			}()
			if _, err := service.ReceiveWebhook(ctx, anchorID, signWebhook(raw, "fixture-app-secret"), raw); err == nil || counts() != before {
				t.Fatalf("failed audit retained partial inbox work: %v", err)
			}
		}()
		if result, err := service.ReceiveWebhook(ctx, anchorID, signWebhook(raw, "fixture-app-secret"), raw); err != nil || result.Inserted != 2 {
			t.Fatalf("provider redelivery could not recover after full rollback: %+v %v", result, err)
		}
	})
}

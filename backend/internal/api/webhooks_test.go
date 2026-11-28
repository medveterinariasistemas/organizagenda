package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func TestWebhookHTTPAuthenticatesRawPayloadAndAcknowledgesOnlyCommittedInbox(t *testing.T) {
	fixture := testkit.NewDatabase(t)
	ctx := context.Background()
	db := &store.Store{Pool: fixture.Pool}
	businessID, channelID := httpapi.NewID(), httpapi.NewID()
	if _, err := db.Pool.Exec(ctx, "INSERT INTO businesses(id,name,timezone) VALUES($1,'Negocio webhook','UTC')", businessID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO whatsapp_channels(id,business_id,waba_id,phone_number_id,token_ref,app_secret_ref,verify_token_ref,
		display_phone_number,verified_name,enabled,provider_status,verification_status,synced_at)
		VALUES($1,$2,'111','222','WHATSAPP_HTTP_TOKEN','WHATSAPP_HTTP_APP_SECRET','WHATSAPP_HTTP_VERIFY_TOKEN',
		'+5511999999999','Fixture',false,'DISCONNECTED','VERIFIED',clock_timestamp())`, channelID, businessID); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WHATSAPP_HTTP_APP_SECRET", "fixture-http-app-secret")
	t.Setenv("WHATSAPP_HTTP_VERIFY_TOKEN", "fixture-http-verify-token")
	server := httptest.NewServer(New(db, nil))
	defer server.Close()
	path := server.URL + "/api/v1/webhooks/whatsapp/" + channelID
	sign := func(body []byte) string {
		mac := hmac.New(sha256.New, []byte("fixture-http-app-secret"))
		mac.Write(body)
		return "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	request := func(method, url, signature string, body []byte, want int) string {
		t.Helper()
		req, err := http.NewRequest(method, url, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Hub-Signature-256", signature)
		req.Header.Set("Content-Type", "application/json")
		response, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		result, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != want || response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("X-Request-ID") == "" {
			t.Fatalf("webhook HTTP status=%d want=%d err=%v", response.StatusCode, want, err)
		}
		return string(result)
	}
	if result := request("GET", path+"?hub.mode=subscribe&hub.verify_token=fixture-http-verify-token&hub.challenge=12345", "", nil, 200); result != "12345" {
		t.Fatal("challenge was not echoed exactly")
	}
	request("GET", path+"?hub.mode=subscribe&hub.verify_token=wrong&hub.challenge=12345", "", nil, 401)
	raw := []byte(`{"object":"whatsapp_business_account","entry":[{"id":"111","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"222"},"statuses":[{"id":"wamid.http","recipient_id":"5599991111222","status":"sent","timestamp":"1793700000"}],"messages":[{"id":"wamid.http-incoming","from":"5599991111222","timestamp":"1793700000","type":"text","text":{"body":"nao persistir texto livre"}}]}}]}]}`)
	request("POST", path, "sha256="+strings.Repeat("0", 64), raw, 401)
	malformed := []byte("{")
	request("POST", path, sign(malformed), malformed, 400)
	request("POST", path, "", bytes.Repeat([]byte("x"), (1<<20)+1), 413)
	func() {
		if _, err := fixture.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := fixture.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
				t.Fatal(err)
			}
		}()
		request("POST", path, sign(raw), raw, 500)
		var count int
		if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM webhook_events").Scan(&count); err != nil || count != 0 {
			t.Fatalf("failed ACK retained partial work: %v", err)
		}
	}()
	for range 2 {
		if result := request("POST", path, sign(raw), raw, 200); result != "EVENT_RECEIVED" {
			t.Fatal("committed receipt was not acknowledged")
		}
		var events, jobs int
		if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM webhook_events),(SELECT count(*) FROM jobs WHERE kind='webhook_event')`).
			Scan(&events, &jobs); err != nil || events != 2 || jobs != 2 {
			t.Fatalf("ACK preceded durable atomic inbox/outbox: events=%d jobs=%d err=%v", events, jobs, err)
		}
	}
	exactLimit := append(append([]byte{}, raw...), bytes.Repeat([]byte(" "), (1<<20)-len(raw))...)
	request("POST", path, sign(exactLimit), exactLimit, 200)
}

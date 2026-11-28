package messaging

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSubmissionAdapterNeverGuessesAcceptanceOrRetriesUncertainRequests(t *testing.T) {
	for _, test := range []struct {
		name, body, state, reason, recipient string
		status                               int
		safe                                 bool
	}{
		{"accepted identity differs from telephone", `{"messaging_product":"whatsapp","contacts":[{"input":"5511992345678","wa_id":"5599991111222"}],"messages":[{"id":"wamid.fixture"}]}`, "accepted", "", "5599991111222", 200, false},
		{"missing identity is not inferred", `{"messaging_product":"whatsapp","messages":[{"id":"wamid.fixture"}]}`, "accepted", "recipient_identity_unverified", "", 200, false},
		{"wrong input does not prove recipient", `{"messaging_product":"whatsapp","contacts":[{"input":"5511888888888","wa_id":"5599991111222"}],"messages":[{"id":"wamid.fixture"}]}`, "accepted", "recipient_identity_unverified", "", 200, false},
		{"explicit rate limit", `{"error":{"code":130429,"message":"never log this"}}`, "rejected", "provider_rate_limited", "", 429, true},
		{"explicit invalid template", `{"error":{"code":132001}}`, "rejected", "provider_rejected", "", 400, false},
		{"server error may follow acceptance", `{"error":{"code":130429}}`, "unknown", "submission_uncertain", "", 503, false},
		{"unrecognized error is not proof", `{"error":{"code":999999}}`, "unknown", "submission_uncertain", "", 400, false},
		{"contradictory rejection has message ID", `{"error":{"code":100},"messages":[{"id":"wamid.fixture"}]}`, "unknown", "submission_uncertain", "", 400, false},
		{"truncated JSON", `{"messages":[`, "unknown", "submission_uncertain", "", 200, false},
		{"multiple messages are ambiguous", `{"messaging_product":"whatsapp","messages":[{"id":"wamid.a"},{"id":"wamid.b"}]}`, "unknown", "submission_uncertain", "", 200, false},
		{"empty success", `{}`, "unknown", "submission_uncertain", "", 200, false},
		{"oversized body", strings.Repeat("x", 1024*1024+1), "unknown", "submission_uncertain", "", 200, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/"+GraphVersion+"/222/messages" ||
					r.Header.Get("Authorization") != "Bearer fixture-token" || r.Header.Get("Content-Type") != "application/json" {
					t.Error("submission did not use the bounded official request shape")
				}
				w.WriteHeader(test.status)
				fmt.Fprint(w, test.body)
			}))
			defer server.Close()
			graph := NewGraph(testSecrets{"WHATSAPP_TOKEN": "fixture-token"})
			graph.base, graph.client = server.URL+"/"+GraphVersion, server.Client()
			result := graph.send(context.Background(), "222", "WHATSAPP_TOKEN", templateSend{To: "5511992345678"}, time.Second)
			if result.state != test.state || result.reason != test.reason || result.recipientID != test.recipient ||
				result.safeToRetry != test.safe || calls.Load() != 1 || !result.started {
				t.Fatalf("unexpected submission classification: %+v calls=%d", result, calls.Load())
			}
		})
	}
}

func TestSubmissionAdapterStopsAtRedirectAndTimeout(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer target.Close()
	for _, mode := range []string{"redirect", "timeout", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				switch mode {
				case "redirect":
					http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
				case "timeout":
					time.Sleep(50 * time.Millisecond)
				case "disconnect":
					connection, _, err := http.NewResponseController(w).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					connection.Close()
				}
			}))
			defer server.Close()
			graph := NewGraph(testSecrets{"WHATSAPP_TOKEN": "fixture-token"})
			graph.base, graph.client = server.URL+"/"+GraphVersion, server.Client()
			result := graph.send(context.Background(), "222", "WHATSAPP_TOKEN", templateSend{To: "5511992345678"}, 10*time.Millisecond)
			if result.state != "unknown" || result.safeToRetry || calls.Load() != 1 || redirected.Load() != 0 {
				t.Fatalf("transport outcome was guessed or repeated: %+v calls=%d", result, calls.Load())
			}
		})
	}
}

package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestStrictJSON(t *testing.T) {
	for _, test := range []struct {
		name, body, contentType string
		status                  int
	}{
		{"valid", `{"name":"Ana"}`, "application/json; charset=utf-8", 200},
		{"unknown field", `{"secret":true}`, "application/json", 400},
		{"trailing object", `{"name":"Ana"} {}`, "application/json", 400},
		{"malformed", `{"name":`, "application/json", 400},
		{"null", `null`, "application/json", 400},
		{"wrong media", `{}`, "text/plain", 415},
		{"oversized", `{"name":"` + strings.Repeat("a", int(MaxBodyBytes)) + `"}`, "application/json", 413},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var input struct {
					Name string `json:"name"`
				}
				if DecodeJSON(w, r, &input) {
					WriteJSON(w, http.StatusOK, input)
				}
			}))
			request := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
			request.Header.Set("Content-Type", test.contentType)
			request.Header.Set("X-Request-ID", "untrusted")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d", response.Code, test.status)
			}
			if response.Header().Get("X-Request-ID") == "" || response.Header().Get("X-Request-ID") == "untrusted" {
				t.Fatal("request ID not generated")
			}
			if test.status >= 400 {
				var problem Problem
				if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
					t.Fatal(err)
				}
				if problem.RequestID != response.Header().Get("X-Request-ID") || problem.Code == "" || response.Header().Get("Content-Type") != "application/problem+json" {
					t.Fatal("invalid problem response")
				}
			}
		})
	}
}

func TestBoundedPaginationAndOpaqueIDs(t *testing.T) {
	id := NewID()
	if !ValidID(id) || ValidID("not-an-id") {
		t.Fatal("invalid generated identifier")
	}
	page, err := ParsePage(url.Values{"limit": {"100"}, "cursor": {Cursor(id)}})
	if err != nil || page.Limit != 100 || page.AfterID != id {
		t.Fatalf("page = %+v, error = %v", page, err)
	}
	for _, query := range []url.Values{{"limit": {"101"}}, {"limit": {"0"}}, {"limit": {"1", "2"}}, {"cursor": {"bad"}}} {
		if _, err := ParsePage(query); err == nil {
			t.Fatalf("accepted invalid page: %v", query)
		}
	}
	for _, invalid := range []string{"2026-10-30T10:00:00", "2026-10-30T10:00:00+24:00", "2026-10-30T10:00:00+03:60", "2026-10-30T10:00:00.1234567891Z", "2026-10-30T10:00:00,123Z"} {
		if _, err := ParseInstant(invalid); err == nil {
			t.Fatalf("accepted invalid RFC3339 instant: %s", invalid)
		}
	}
	instant, err := ParseInstant("2026-10-30T10:00:00-03:00")
	if err != nil || instant.Hour() != 13 {
		t.Fatalf("instant = %v, error = %v", instant, err)
	}
}

func TestNewIDIsVersion7AndCreationOrdered(t *testing.T) {
	previous := NewID()
	for range 50 {
		time.Sleep(time.Millisecond)
		next := NewID()
		if !ValidID(next) || next[14] != '7' || !strings.Contains("89ab", next[19:20]) {
			t.Fatalf("not a UUIDv7: %s", next)
		}
		if next <= previous {
			t.Fatalf("IDs are not ordered by creation: %s after %s", next, previous)
		}
		previous = next
	}
}

package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/observability"
	"organizagenda/internal/store"
)

func TestInternalFailureRetainsCorrelationWithoutLoggingDatabaseDetails(t *testing.T) {
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(observability.NewLogger(&out))
	defer slog.SetDefault(previous)
	api := &API{}
	handler := httpapi.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.fail(w, r, &pgconn.PgError{Code: "23505", Message: "private-message", Detail: "private-password +5511999999999"})
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest("POST", "/?token=private-query", nil))
	var problem httpapi.Problem
	if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
		t.Fatal(err)
	}
	if response.Code != 500 || problem.RequestID == "" || problem.RequestID != response.Header().Get("X-Request-ID") ||
		!strings.Contains(out.String(), problem.RequestID) || !strings.Contains(out.String(), "database_error") {
		t.Fatal("explicit failure lost safe correlation")
	}
	if strings.Contains(out.String(), "private-") || strings.Contains(out.String(), "5511999999999") || strings.Contains(response.Body.String(), "private-") {
		t.Fatal("database/request payload reached operational output")
	}
}

func TestBrowserErrorsBecomeScrubbedStructuredLogsWithLimits(t *testing.T) {
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(observability.NewLogger(&out))
	defer slog.SetDefault(previous)
	sessions, err := identity.NewSessions(&store.Store{Pool: new(pgxpool.Pool)}, clock.Real{}, identity.SessionConfig{Origin: "https://app.test"})
	if err != nil {
		t.Fatal(err)
	}
	api := &API{sessions: sessions}
	mux := http.NewServeMux()
	api.registerClientErrors(mux)
	handler := httpapi.Middleware(mux)
	send := func(origin, body string) int {
		request := httptest.NewRequest("POST", "/api/v1/client-errors", strings.NewReader(body))
		request.RemoteAddr = "203.0.113.7:4000"
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code
	}
	report := `{"kind":"render","name":"TypeError","message":"Cannot read properties of undefined (reading 'maria@example.com')",
		"stack":"TypeError: x\n    at Editor (https://app.test/assets/App-E-VCZasx.js:12:345)\n    at https://app.test/reserva/abcdefghijklmnopqrstuvwx?token=secret:1:2",
		"route":"/businesses/0196a3f0-1111-7000-8000-000000000001/agenda?cliente=+5527998001234","release":"2026.11.25","agent":"Mozilla/5.0"}`
	if send("https://app.test", report) != 204 {
		t.Fatal("browser report not accepted")
	}
	var row map[string]any
	if err := json.Unmarshal([]byte(strings.Split(strings.TrimSpace(out.String()), "\n")[0]), &row); err != nil {
		t.Fatal(err)
	}
	if row["message"] != "browser error" || row["error.origin"] != "browser" || row["error.type"] != "TypeError" ||
		row["browser.kind"] != "render" || row["browser.route"] != "/businesses/:id/agenda" || row["browser.release"] != "2026.11.25" {
		t.Fatalf("browser error fields wrong: %v", row)
	}
	if !strings.Contains(row["error.stack"].(string), "App-E-VCZasx.js:12:345") {
		t.Fatalf("stack lost the frame: %v", row["error.stack"])
	}
	for _, private := range []string{"maria@", "abcdefghijklmnopqrstuvwx", "secret", "5527998001234", "0196a3f0"} {
		if strings.Contains(out.String(), private) {
			t.Fatalf("%q reached the logs: %s", private, out.String())
		}
	}
	out.Reset()
	if send("https://evil.test", report) != 204 || send("", report) != 204 || strings.Contains(out.String(), "browser error") {
		t.Fatal("cross-site reports must be dropped silently")
	}
	for range 25 {
		send("https://app.test", report)
	}
	if count := strings.Count(out.String(), "browser error"); count != clientErrorsPerIP-1 {
		t.Fatalf("per-IP limit not applied: %d", count)
	}
}

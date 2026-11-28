package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"organizagenda/internal/observability"
)

func TestRequestLogsCorrelateWithoutURLsHeadersBodiesOrPanicValues(t *testing.T) {
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(observability.NewLogger(&out))
	defer slog.SetDefault(previous)
	handler := Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("private-panic") }))
	request := httptest.NewRequest(http.MethodPost, "/+5511999999999?token=private-query", strings.NewReader("private-body"))
	request.Header.Set("Authorization", "Bearer synthetic-private-token")
	request.Header.Set("Cookie", "session=private-cookie")
	request.Header.Set("X-Request-ID", "untrusted")
	response := httptest.NewRecorder()
	before := observability.Snapshot()
	handler.ServeHTTP(response, request)
	after := observability.Snapshot()
	if response.Code != 500 || !strings.Contains(out.String(), response.Header().Get("X-Request-ID")) ||
		after.HTTPFailures-before.HTTPFailures != 1 || after.HTTPPanics-before.HTTPPanics != 1 {
		t.Fatal("panic outcome lost its request correlation or counters")
	}
	for _, private := range []string{"private-", "5511999999999", "untrusted"} {
		if strings.Contains(out.String(), private) || strings.Contains(response.Body.String(), private) {
			t.Fatal("request/panic data escaped into operational output")
		}
	}
}

func TestPanicAfterResponseStartsAbortsInsteadOfAppendingFalseProblem(t *testing.T) {
	response := httptest.NewRecorder()
	handler := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(202)
		panic("private-value")
	}))
	defer func() {
		if recover() != http.ErrAbortHandler || response.Code != 202 || response.Body.Len() != 0 {
			t.Fatal("partially committed response was not aborted without a second body")
		}
	}()
	handler.ServeHTTP(response, httptest.NewRequest("GET", "/", nil))
}

func TestImplicitStatusAndCancellationAreObservedWithoutChangingResponse(t *testing.T) {
	before := observability.Snapshot()
	handler := Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/", nil).WithContext(ctx))
	after := observability.Snapshot()
	if w.Code != 200 || w.Body.String() != "ok" || after.HTTPRequests-before.HTTPRequests != 1 || after.HTTPCanceled-before.HTTPCanceled != 1 {
		t.Fatal("observation changed the HTTP response or missed cancellation")
	}
}

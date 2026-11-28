package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestLocalLoggerDropsPayloadsAndClassifiesErrorsWithoutFormatting(t *testing.T) {
	var out bytes.Buffer
	logger := NewLogger(&out).With("component", "api", "password", "private-password", "cookie", "private-cookie")
	ctx := WithJob(WithRequest(context.Background(), "ABCDEFGHIJKLMNOPQRSTUV1234"), "00000000-0000-4000-8000-000000000001")
	if !opaqueID.MatchString(RequestID(ctx)) {
		t.Fatal("invalid correlation fixture")
	}
	logger.InfoContext(ctx, "correlation probe")
	var probe map[string]any
	if err := json.Unmarshal(out.Bytes(), &probe); err != nil || probe["request_id"] == nil || probe["job_id"] == nil {
		t.Fatal("context correlation missing without payload fields")
	}
	out.Reset()
	logger.ErrorContext(ctx, "operation failed", "error", &pgconn.PgError{Code: "23505", Message: "private-db-message", Detail: "+5511999999999"},
		"body", "private-body", "destination", "+5511999999999", "url", "https://private-url/?token=private-token",
		"reason", "private-reason", "kind", "private-kind", "status", "private-status",
		"component", map[string]string{"value": "private-component"},
		"payload", slog.GroupValue(slog.String("token", "private-group")), "stack", "private-stack")
	for _, private := range []string{"private-", "5511999999999"} {
		if strings.Contains(out.String(), private) {
			t.Fatal("sensitive content reached structured logs")
		}
	}
	var row map[string]any
	if err := json.Unmarshal(out.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	if row["request_id"] != RequestID(ctx) || row["job_id"] == nil || row["component"] != "api" || row["error_class"] != "database_error" {
		t.Fatalf("safe correlation fields missing: %v", row)
	}
	// Metadados de esquema ajudam a diagnosticar sem expor valores.
	if row["error.class"] != "database_error" || row["error.type"] != "*pgconn.PgError" || row["db.sqlstate"] != "23505" ||
		row["message"] != "operation failed" || row["level"] != "ERROR" {
		t.Fatalf("New Relic error fields missing: %v", row)
	}
	if _, ok := row["timestamp"].(float64); !ok || row["time"] != nil || row["msg"] != nil {
		t.Fatalf("timestamp/message must use the New Relic keys: %v", row)
	}
}

func TestServiceAttributesPanicsAndScrubbing(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("APP_VERSION", "2026.11.25")
	var out bytes.Buffer
	logger := NewLogger(&out, ServiceAttrs("api")...)
	logger.Error("request panic", PanicAttrs(runtimeFailure())[0], PanicAttrs(runtimeFailure())[1], "error.stack", ScrubStack([]byte("goroutine 7 [running]:\nmain.handler(0xc000012345, 0x5)\n\t/app/internal/api/api.go:42 +0x1d\n"), 4000),
		"error.message", "maria@example.com typed \"Rua das Flores 12\" phone +55 27 99800-1234 at /reserva/abcdefghijklmnopqrstuvwx?token=x",
		"db.constraint", "drop table; --", "browser.route", "/businesses/:id/agenda")
	var row map[string]any
	if err := json.Unmarshal(out.Bytes(), &row); err != nil {
		t.Fatal(err)
	}
	if row["service.name"] != "organizagenda-api" || row["deployment.environment"] != "production" || row["service.version"] != "2026.11.25" {
		t.Fatalf("service identity missing: %v", row)
	}
	if row["error.class"] != "panic" || row["db.constraint"] != nil || row["browser.route"] != "/businesses/:id/agenda" {
		t.Fatalf("panic or allowlist wrong: %v", row)
	}
	text := out.String()
	for _, private := range []string{"maria@", "Flores", "99800", "abcdefghijklmnopqrstuvwx", "token=x", "0xc000012345"} {
		if strings.Contains(text, private) {
			t.Fatalf("%q leaked: %s", private, text)
		}
	}
	if !strings.Contains(text, "main.handler()") || !strings.Contains(text, "api.go:42") {
		t.Fatalf("stack lost function or line: %s", text)
	}
	attrs := PanicAttrs(runtimeFailure())
	found := map[string]string{}
	for _, a := range attrs {
		found[a.Key] = a.Value.String()
	}
	if found["error.type"] != "runtime.boundsError" || !strings.Contains(found["error.message"], "index out of range") || found["error.stack"] == "" {
		t.Fatalf("runtime panic not described: %v", found)
	}
	if custom := PanicAttrs("cliente +5511999999999"); len(custom) != 4 || custom[2].Value.String() != "string" {
		t.Fatalf("custom panic values must not be logged: %v", custom)
	}
}

func runtimeFailure() (recovered any) {
	defer func() { recovered = recover() }()
	values := []int{}
	index := 3
	_ = values[index]
	return nil
}

func TestErrorClassificationUsesBoundedCodes(t *testing.T) {
	for _, test := range []struct {
		err  error
		want string
	}{
		{nil, "none"}, {context.Canceled, "canceled"}, {fmt.Errorf("wrapped: %w", context.DeadlineExceeded), "timeout"},
		{&pgconn.PgError{Code: "40001"}, "database_contention"}, {&pgconn.PgError{Code: "40P01"}, "database_contention"},
		{&pgconn.PgError{Code: "55P03"}, "database_contention"}, {&pgconn.PgError{Code: "57014"}, "database_timeout"},
		{errors.New("secret"), "operation_error"},
	} {
		if got := ErrorClass(test.err); got != test.want {
			t.Fatalf("classification %s, want %s", got, test.want)
		}
	}
}

func TestRouteMetadataUsesOnlyStaticPatternsAndGroupsCannotHideCorrelation(t *testing.T) {
	if Route("GET /api/v1/businesses/{business_id}/clients/{id}") == "unmatched" || Route("/+5511999999999?token=private") != "unmatched" ||
		Method("PRIVATE_METHOD") != "OTHER" {
		t.Fatal("request-controlled metadata was accepted as an operational label")
	}
	var out bytes.Buffer
	logger := NewLogger(&out).WithGroup("private-group").With("destination", "+5511999999999")
	ctx := WithRequest(context.Background(), "ABCDEFGHIJKLMNOPQRSTUV1234")
	logger.InfoContext(ctx, "static event", "route", "/private-path", "method", "PRIVATE_METHOD")
	if !strings.Contains(out.String(), RequestID(ctx)) || strings.Contains(out.String(), "private") || strings.Contains(out.String(), "5511999999999") {
		t.Fatal("grouped logging lost correlation or exposed arbitrary dimensions")
	}
}
func TestCountersAreRaceSafeAndKeepCancellationAndClaimLossSeparate(t *testing.T) {
	before := Snapshot()
	var group sync.WaitGroup
	for range 100 {
		group.Go(func() {
			RecordHTTP(500, false, false)
			RecordHTTP(200, true, true)
			RecordJob(true, false)
			RecordJob(false, true)
		})
	}
	group.Wait()
	after := Snapshot()
	if after.HTTPRequests-before.HTTPRequests != 200 || after.HTTPFailures-before.HTTPFailures != 200 ||
		after.HTTPPanics-before.HTTPPanics != 100 || after.HTTPCanceled-before.HTTPCanceled != 100 ||
		after.JobRuns-before.JobRuns != 200 || after.JobErrors-before.JobErrors != 100 || after.JobClaimLost-before.JobClaimLost != 100 {
		t.Fatal("counter events were lost or conflated")
	}
}

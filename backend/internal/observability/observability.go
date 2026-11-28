// Package observability keeps local, bounded operational metadata without customer payloads.
package observability

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"regexp"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgconn"
)

type contextKey uint8

const (
	requestKey contextKey = iota
	jobKey
)

var opaqueID = regexp.MustCompile(`^[A-Za-z0-9_-]{20,128}$`)
var jobID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
var routePattern = regexp.MustCompile(`^(GET |HEAD |POST |PUT |PATCH |DELETE |OPTIONS )?/(api/v1|health)(/[a-z_{}-]+)*$`)

func WithRequest(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestKey, id)
}

func WithJob(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, jobKey, id)
}

func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestKey).(string)
	return id
}

// ErrorClass never calls Error(): database/provider errors may contain secrets or customer data.
func ErrorClass(err error) string {
	switch {
	case err == nil:
		return "none"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "40001", "40P01", "55P03":
			return "database_contention"
		case "57014":
			return "database_timeout"
		default:
			return "database_error"
		}
	}
	var network net.Error
	if errors.As(err, &network) {
		return "network_error"
	}
	return "operation_error"
}

// Keep a fixed vocabulary: never use paths, query strings, account or client IDs as labels.
func safeAttr(groups []string, a slog.Attr) slog.Attr {
	if len(groups) != 0 {
		return slog.Attr{}
	}
	if structured, ok := structuredAttr(a); ok {
		return structured
	}
	switch a.Key {
	case "request_id", "job_id", "error_class", "kind", "component", "method", "route", "reason":
		if a.Value.Kind() != slog.KindString {
			return slog.Attr{}
		}
	}
	switch a.Key {
	case slog.TimeKey, slog.LevelKey, slog.MessageKey:
		return a
	case "request_id":
		if opaqueID.MatchString(a.Value.String()) {
			return a
		}
	case "job_id":
		if jobID.MatchString(a.Value.String()) {
			return a
		}
	case "error":
		if err, ok := a.Value.Any().(error); ok {
			return slog.String("error_class", ErrorClass(err))
		}
	case "error_class":
		for _, code := range []string{"none", "canceled", "timeout", "database_contention", "database_timeout", "database_error", "network_error", "operation_error"} {
			if a.Value.String() == code {
				return a
			}
		}
	case "kind":
		for _, kind := range []string{"campaign_scan", "reactivation_scan", "reminder_plan", "reminder_settings_scan", "message_dispatch", "webhook_event"} {
			if a.Value.String() == kind {
				return a
			}
		}
	case "component":
		if a.Value.String() == "api" || a.Value.String() == "worker" {
			return a
		}
	case "method":
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "OTHER"} {
			if a.Value.String() == method {
				return a
			}
		}
	case "route":
		if a.Value.String() == "unmatched" || routePattern.MatchString(a.Value.String()) {
			return a
		}
	case "reason":
		for _, reason := range []string{"automation_failed", "secret_unavailable", "provider_unavailable", "authorization_revoked", "configuration_changed", "automation_timeout", "invalid_automation_work"} {
			if a.Value.String() == reason {
				return a
			}
		}
	case "status", "duration_ms", "http_requests_total", "http_failures_total", "http_canceled_total", "http_panics_total",
		"job_runs_total", "job_errors_total", "job_claim_lost_total", "jobs_failed", "jobs_unknown", "attempts_unknown",
		"attempts_failed", "attempts_rejected", "database_lock_waiters", "webhook_unassociated", "webhook_contradictory":
		if a.Value.Kind() == slog.KindInt64 || a.Value.Kind() == slog.KindUint64 {
			return a
		}
	case "dispatch_enabled", "database_ready", "panicked", "canceled":
		if a.Value.Kind() == slog.KindBool {
			return a
		}
	}
	return slog.Attr{}
}

type correlationHandler struct {
	next   slog.Handler
	static []slog.Attr
}

func (h correlationHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}
func (h correlationHandler) Handle(ctx context.Context, record slog.Record) error {
	clean := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	request := RequestID(ctx)
	job, _ := ctx.Value(jobKey).(string)
	record.Attrs(func(a slog.Attr) bool {
		if (a.Key != "request_id" || request == "") && (a.Key != "job_id" || job == "") {
			clean.AddAttrs(flatAttrs([]slog.Attr{a})...)
		}
		return true
	})
	if request != "" {
		clean.AddAttrs(slog.String("request_id", request))
	}
	if job != "" {
		clean.AddAttrs(slog.String("job_id", job))
	}
	if record.Level >= slog.LevelError {
		// Todo erro leva error.class, que o New Relic usa para agrupar a caixa de erros.
		class, hasClass := "", false
		clean.Attrs(func(a slog.Attr) bool {
			switch a.Key {
			case "error.class":
				hasClass = true
			case "error_class":
				class = a.Value.String()
			}
			return true
		})
		if !hasClass {
			if class == "" {
				class = "operation_error"
			}
			clean.AddAttrs(slog.String("error.class", class))
		}
	}
	clean.AddAttrs(h.static...)
	return h.next.Handle(ctx, clean)
}
func (h correlationHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return correlationHandler{next: h.next.WithAttrs(flatAttrs(attrs)), static: h.static}
}
func (h correlationHandler) WithGroup(string) slog.Handler {
	// Operational records use a flat schema, not caller-defined dimensions.
	return h
}

func flatAttrs(attrs []slog.Attr) []slog.Attr {
	clean := make([]slog.Attr, 0, len(attrs))
	for _, a := range attrs {
		if a.Key == slog.TimeKey || a.Key == slog.LevelKey || a.Key == slog.MessageKey || a.Value.Kind() == slog.KindGroup {
			continue
		}
		if err, ok := a.Value.Any().(error); ok && a.Key == "error" {
			clean = append(clean, ErrorAttrs(err)...)
			continue
		}
		if safe := safeAttr(nil, a); !safe.Equal(slog.Attr{}) {
			clean = append(clean, safe)
		}
	}
	return clean
}

// NewLogger grava JSON no formato do New Relic Logs (ver structured.go).
// service traz os atributos fixos do processo (ServiceAttrs).
func NewLogger(writer io.Writer, service ...slog.Attr) *slog.Logger {
	handler := slog.NewJSONHandler(writer, &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 {
			switch a.Key {
			case slog.TimeKey:
				return slog.Int64("timestamp", a.Value.Time().UnixMilli())
			case slog.MessageKey:
				return slog.String("message", a.Value.String())
			case "service.name", "service.version", "deployment.environment", "host.name":
				return a
			}
		}
		return safeAttr(groups, a)
	}})
	return slog.New(correlationHandler{next: handler, static: service})
}

func Route(pattern string) string {
	if routePattern.MatchString(pattern) {
		return pattern
	}
	return "unmatched"
}

func Method(method string) string {
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
		return method
	default:
		return "OTHER"
	}
}

type Counters struct {
	HTTPRequests, HTTPFailures, HTTPCanceled, HTTPPanics uint64
	JobRuns, JobErrors, JobClaimLost                     uint64
}

var counters struct {
	requests, failures, canceled, panics atomic.Uint64
	jobs, jobErrors, claimLost           atomic.Uint64
}

func RecordHTTP(status int, canceled, panicked bool) {
	counters.requests.Add(1)
	if status >= 500 || panicked {
		counters.failures.Add(1)
	}
	if canceled {
		counters.canceled.Add(1)
	}
	if panicked {
		counters.panics.Add(1)
	}
}

func RecordJob(failed, claimLost bool) {
	counters.jobs.Add(1)
	if failed {
		counters.jobErrors.Add(1)
	}
	if claimLost {
		counters.claimLost.Add(1)
	}
}

func Snapshot() Counters {
	return Counters{counters.requests.Load(), counters.failures.Load(), counters.canceled.Load(), counters.panics.Load(),
		counters.jobs.Load(), counters.jobErrors.Load(), counters.claimLost.Load()}
}

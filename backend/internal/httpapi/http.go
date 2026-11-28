package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"time"

	"organizagenda/internal/observability"
)

const MaxBodyBytes int64 = 1 << 20

type Problem struct {
	Type        string            `json:"type"`
	Title       string            `json:"title"`
	Status      int               `json:"status"`
	Code        string            `json:"code"`
	Detail      string            `json:"detail,omitempty"`
	RequestID   string            `json:"request_id"`
	FieldErrors map[string]string `json:"field_errors,omitempty"`
	Conflicts   []Conflict        `json:"conflicts,omitempty"`
}

type Conflict struct {
	ID    string    `json:"id"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

func RequestID(ctx context.Context) string {
	return observability.RequestID(ctx)
}

type responseStatus struct {
	http.ResponseWriter
	status int
}

func (w *responseStatus) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *responseStatus) WriteHeader(code int) {
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if w.status == 0 {
		w.status = code
		w.ResponseWriter.WriteHeader(code)
	}
}
func (w *responseStatus) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		response := &responseStatus{ResponseWriter: w}
		w = response
		id := rand.Text()
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		r = r.WithContext(observability.WithRequest(r.Context(), id))
		defer func() {
			panicked := false
			abort := false
			if recovered := recover(); recovered != nil {
				panicked = true
				attrs := append(observability.PanicAttrs(recovered), slog.String("request_id", id),
					slog.String("method", observability.Method(r.Method)), slog.String("route", observability.Route(r.Pattern)))
				slog.LogAttrs(r.Context(), slog.LevelError, "request panic", attrs...)
				if response.status == 0 {
					WriteProblem(w, r, http.StatusInternalServerError, "internal_error", "")
				} else {
					abort = true
				}
			}
			status := response.status
			if status == 0 {
				status = http.StatusOK
			}
			canceled := r.Context().Err() != nil
			observability.RecordHTTP(status, canceled, panicked)
			slog.InfoContext(r.Context(), "http request finished", "request_id", id, "status", status,
				"duration_ms", time.Since(start).Milliseconds(), "canceled", canceled, "panicked", panicked,
				"method", observability.Method(r.Method), "route", observability.Route(r.Pattern))
			if abort {
				panic(http.ErrAbortHandler)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func WriteJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		slog.Error("response encoding failed", "request_id", w.Header().Get("X-Request-ID"), "error", err)
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = fmt.Fprintf(w, "{\"type\":\"about:blank\",\"title\":\"Internal Server Error\",\"status\":500,\"code\":\"internal_error\",\"request_id\":%q}\n", w.Header().Get("X-Request-ID"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(append(body, '\n')); err != nil {
		slog.Warn("response write failed", "request_id", w.Header().Get("X-Request-ID"), "error", err)
	}
}

func WriteProblem(w http.ResponseWriter, r *http.Request, status int, code, detail string) {
	WriteProblemResponse(w, r, Problem{Status: status, Code: code, Detail: detail})
}

func WriteProblemResponse(w http.ResponseWriter, r *http.Request, problem Problem) {
	problem.Type = "about:blank"
	problem.Title = http.StatusText(problem.Status)
	problem.RequestID = RequestID(r.Context())
	body, err := json.Marshal(problem)
	if err != nil {
		panic(fmt.Errorf("encode problem: %w", err))
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(problem.Status)
	if _, err := w.Write(append(body, '\n')); err != nil {
		slog.WarnContext(r.Context(), "problem response write failed", "request_id", problem.RequestID, "error", err)
	}
}

func DecodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		WriteProblem(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type", "Envie application/json.")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeDecodeError(w, r, err)
		return false
	}
	if trimmed := bytes.TrimSpace(body); len(trimmed) == 0 || trimmed[0] != '{' {
		WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Envie um objeto JSON.")
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeDecodeError(w, r, err)
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("multiple JSON values")
		}
		writeDecodeError(w, r, err)
		return false
	}
	return true
}

func writeDecodeError(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		WriteProblem(w, r, http.StatusRequestEntityTooLarge, "body_too_large", "")
		return
	}
	WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "JSON invalido ou campos desconhecidos.")
}

func NotFound(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, r, http.StatusNotFound, "not_found", "")
}

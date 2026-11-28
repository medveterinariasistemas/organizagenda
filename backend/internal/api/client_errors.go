package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/observability"
)

// Erros do navegador viram linhas de log estruturado ("browser error"), que o
// New Relic agrupa por error.type e browser.route. Sem login: a falha pode
// acontecer antes da sessão ou na página pública. O texto é higienizado e o
// volume é limitado por IP e no total, para não virar canal de spam nos logs.
const (
	clientErrorBody     = 16 << 10
	clientErrorsPerIP   = 20
	clientErrorsTotal   = 600
	clientErrorInterval = time.Minute
)

type clientErrorLimiter struct {
	mu     sync.Mutex
	window time.Time
	byIP   map[string]int
	total  int
}

func (l *clientErrorLimiter) allow(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.window) >= clientErrorInterval || l.byIP == nil {
		l.window, l.byIP, l.total = now, map[string]int{}, 0
	}
	if l.total >= clientErrorsTotal || l.byIP[ip] >= clientErrorsPerIP {
		return false
	}
	l.total++
	l.byIP[ip]++
	return true
}

type clientError struct {
	Kind    string `json:"kind"`
	Name    string `json:"name"`
	Message string `json:"message"`
	Stack   string `json:"stack"`
	Route   string `json:"route"`
	Release string `json:"release"`
	Agent   string `json:"agent"`
}

var (
	jsName    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,59}$`)
	routeID   = regexp.MustCompile(`/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	routeSlug = regexp.MustCompile(`^/(agendar|reserva)/[^/]+`)
	routeRest = regexp.MustCompile(`[^a-z0-9:/_-]`)
)

// normalizeRoute troca identificadores e links de cliente por marcadores fixos.
func normalizeRoute(path string) string {
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	path = routeSlug.ReplaceAllString(path, "/$1/:link")
	path = routeID.ReplaceAllString(path, "/:id")
	path = routeRest.ReplaceAllString(strings.ToLower(path), "")
	if len(path) > 200 || path == "" || path[0] != '/' {
		return "/:invalida"
	}
	return path
}

func (a *API) registerClientErrors(mux *http.ServeMux) {
	limiter := &clientErrorLimiter{}
	mux.HandleFunc("POST /api/v1/client-errors", func(w http.ResponseWriter, r *http.Request) {
		// Responde sempre 204: quem reporta não precisa saber se foi aceito, e erros
		// do próprio relatório nunca devem gerar novos relatórios no navegador.
		defer w.WriteHeader(http.StatusNoContent)
		if a.sessions.CheckOrigin(r) != nil {
			return
		}
		ip, err := identity.RemoteIP(r)
		if err != nil || !limiter.allow(ip, time.Now()) {
			return
		}
		var report clientError
		decoder := json.NewDecoder(io.LimitReader(r.Body, clientErrorBody))
		if decoder.Decode(&report) != nil {
			return
		}
		kind := report.Kind
		switch kind {
		case "error", "unhandledrejection", "render", "chunk":
		default:
			kind = "error"
		}
		name := report.Name
		if !jsName.MatchString(name) {
			name = "Error"
		}
		release := report.Release
		if release == "" {
			release = "desconhecida"
		}
		slog.LogAttrs(r.Context(), slog.LevelError, "browser error",
			slog.String("request_id", httpapi.RequestID(r.Context())),
			slog.String("error.origin", "browser"), slog.String("error.class", "browser"), slog.String("error.type", name),
			slog.String("error.message", observability.ScrubText(report.Message, 300)),
			slog.String("error.stack", scrubBrowserStack(report.Stack)),
			slog.String("browser.kind", kind), slog.String("browser.route", normalizeRoute(report.Route)),
			slog.String("browser.release", release), slog.String("browser.agent", report.Agent))
	})
}

var frameURL = regexp.MustCompile(`(https?://[^\s/]+)?(/[^\s:()]*/)?([^\s/:()]+\.(js|mjs|tsx?)):(\d+):(\d+)`)

// scrubBrowserStack deixa só arquivo:linha:coluna e nomes de funções.
func scrubBrowserStack(stack string) string {
	if len(stack) > 8000 {
		stack = stack[:8000]
	}
	lines := strings.Split(stack, "\n")
	if len(lines) > 25 {
		lines = lines[:25]
	}
	for i, line := range lines {
		lines[i] = frameURL.ReplaceAllString(strings.TrimSpace(line), "$3:$5:$6")
	}
	return observability.ScrubText(strings.Join(lines, "\n"), 4000)
}

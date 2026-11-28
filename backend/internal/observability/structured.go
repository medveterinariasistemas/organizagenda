package observability

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// Formato dos logs para o New Relic Logs: uma linha JSON por evento, com
// timestamp (ms desde a época), level, message e atributos planos com ponto
// (service.name, error.class, error.type...), que a plataforma indexa sem
// regras de parsing. A filtragem de privacidade de safeAttr continua valendo.

// Metadados de esquema e de código: nunca contêm dados de clientes.
var (
	identifier   = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
	sqlState     = regexp.MustCompile(`^[0-9A-Z]{5}$`)
	typeName     = regexp.MustCompile(`^[*\[\]A-Za-z0-9_./-]{1,120}$`)
	browserRoute = regexp.MustCompile(`^(/[a-z0-9:_-]{1,40}){0,8}/?$`)
	releaseName  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	agentText    = regexp.MustCompile(`[^A-Za-z0-9 ._/();,:+-]`)
)

// structuredAttr cuida dos atributos novos; ok=false devolve a decisão para safeAttr.
func structuredAttr(a slog.Attr) (slog.Attr, bool) {
	switch a.Key {
	case "error.class", "error.type", "error.message", "error.stack", "error.origin", "db.sqlstate", "db.constraint", "db.table",
		"browser.kind", "browser.route", "browser.release", "browser.agent":
	default:
		return slog.Attr{}, false
	}
	if a.Value.Kind() != slog.KindString {
		return slog.Attr{}, true
	}
	value := a.Value.String()
	switch a.Key {
	case "error.class":
		for _, class := range []string{"none", "canceled", "timeout", "database_contention", "database_timeout", "database_error",
			"network_error", "operation_error", "panic", "browser"} {
			if value == class {
				return a, true
			}
		}
	case "error.type":
		if typeName.MatchString(value) {
			return a, true
		}
	case "error.message":
		// Só chega aqui texto já higienizado; a higiene é refeita por garantia.
		return slog.String(a.Key, ScrubText(value, 300)), true
	case "error.stack":
		return slog.String(a.Key, ScrubText(value, 4000)), true
	case "error.origin":
		if value == "browser" || value == "server" {
			return a, true
		}
	case "db.sqlstate":
		if sqlState.MatchString(value) {
			return a, true
		}
	case "db.constraint", "db.table":
		if identifier.MatchString(value) {
			return a, true
		}
	case "browser.kind":
		for _, kind := range []string{"error", "unhandledrejection", "render", "chunk"} {
			if value == kind {
				return a, true
			}
		}
	case "browser.route":
		if browserRoute.MatchString(value) {
			return a, true
		}
	case "browser.release":
		if releaseName.MatchString(value) {
			return a, true
		}
	case "browser.agent":
		// O user agent identifica navegador e sistema, não a pessoa; números de versão ficam.
		return slog.String(a.Key, clip(agentText.ReplaceAllString(value, ""), 160)), true
	}
	return slog.Attr{}, true
}

// ServiceAttrs identifica o processo para o New Relic (entidade e ambiente).
// SERVICE_NAME, APP_ENV e APP_VERSION vêm do ambiente; nada disso é dado de cliente.
func ServiceAttrs(component string) []slog.Attr {
	name := strings.TrimSpace(os.Getenv("SERVICE_NAME"))
	if name == "" {
		name = "organizagenda-" + component
	}
	environment := strings.TrimSpace(os.Getenv("APP_ENV"))
	if environment == "" {
		environment = "development"
	}
	attrs := []slog.Attr{slog.String("service.name", clip(name, 80)), slog.String("deployment.environment", clip(environment, 40)),
		slog.String("service.version", clip(Version(), 64))}
	if host, err := os.Hostname(); err == nil && host != "" {
		attrs = append(attrs, slog.String("host.name", clip(host, 80)))
	}
	return attrs
}

// Version usa APP_VERSION (definida no deploy) ou a revisão gravada pelo go build.
func Version() string {
	if version := strings.TrimSpace(os.Getenv("APP_VERSION")); version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && len(setting.Value) >= 12 {
				return setting.Value[:12]
			}
		}
	}
	return "dev"
}

func clip(value string, limit int) string {
	if len(value) > limit {
		return strings.ToValidUTF8(value[:limit], "")
	}
	return value
}

// ErrorAttrs descreve um erro sem chamar Error(): classe limitada, tipo Go da
// causa mais interna e, para o PostgreSQL, código SQLSTATE, restrição e tabela.
// Mensagens, SQL e detalhes do banco podem conter dados de clientes e ficam de fora.
func ErrorAttrs(err error) []slog.Attr {
	if err == nil {
		return nil
	}
	class := ErrorClass(err)
	attrs := []slog.Attr{slog.String("error_class", class), slog.String("error.class", class)}
	root := err
	for {
		next := errors.Unwrap(root)
		if next == nil {
			break
		}
		root = next
	}
	if kind := reflect.TypeOf(root); kind != nil && typeName.MatchString(kind.String()) {
		attrs = append(attrs, slog.String("error.type", kind.String()))
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		if sqlState.MatchString(pg.Code) {
			attrs = append(attrs, slog.String("db.sqlstate", pg.Code))
		}
		if identifier.MatchString(pg.ConstraintName) {
			attrs = append(attrs, slog.String("db.constraint", pg.ConstraintName))
		}
		if identifier.MatchString(pg.TableName) {
			attrs = append(attrs, slog.String("db.table", pg.TableName))
		}
	}
	return attrs
}

// PanicAttrs registra um panic recuperado: tipo, mensagem só quando é um erro
// do próprio runtime do Go (texto fixo, como "index out of range") e a pilha
// apenas com funções e arquivo:linha — sem valores de argumentos.
func PanicAttrs(recovered any) []slog.Attr {
	attrs := []slog.Attr{slog.String("error_class", "operation_error"), slog.String("error.class", "panic"),
		slog.String("error.type", clip(fmt.Sprintf("%T", recovered), 120))}
	if failure, ok := recovered.(runtime.Error); ok {
		attrs = append(attrs, slog.String("error.message", ScrubText(failure.Error(), 300)))
	}
	return append(attrs, slog.String("error.stack", ScrubStack(debug.Stack(), 4000)))
}

var (
	emailText  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	uuidText   = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)
	queryText  = regexp.MustCompile(`[?#][^\s)'"]*`)
	quotedText = regexp.MustCompile(`"[^"\n]{0,200}"|'[^'\n]{0,200}'|“[^”\n]{0,200}”`)
	digitsText = regexp.MustCompile(`\+?[0-9][0-9 ().-]{6,}[0-9]`)
	tokenText  = regexp.MustCompile(`[A-Za-z0-9_-]{20,}`)
	argsText   = regexp.MustCompile(`\((0x[0-9a-f]+|\.\.\.|, |\{|\}|[0-9]+)*\)$`)
	offsetText = regexp.MustCompile(` \+0x[0-9a-f]+$`)
)

// ScrubText tira de um texto livre o que pode identificar pessoas ou sessões:
// e-mails, UUIDs, query strings/fragmentos, trechos entre aspas (valores
// digitados), telefones/documentos e tokens longos. Corta no limite.
func ScrubText(value string, limit int) string {
	value = strings.ToValidUTF8(value, "")
	value = emailText.ReplaceAllString(value, "[email]")
	value = uuidText.ReplaceAllString(value, "[id]")
	value = queryText.ReplaceAllString(value, "")
	value = quotedText.ReplaceAllString(value, "[valor]")
	value = digitsText.ReplaceAllString(value, "[numero]")
	value = tokenText.ReplaceAllStringFunc(value, func(token string) string {
		// Identificadores de código (snake_case ou camelCase, sem dígitos) ficam; tokens e slugs aleatórios saem.
		code := strings.Contains(token, "_") || strings.ToLower(token) != token && strings.ToUpper(token) != token
		if code && !strings.ContainsAny(token, "0123456789") {
			return token
		}
		return "[token]"
	})
	return clip(value, limit)
}

// ScrubStack mantém só nomes de funções e arquivo:linha de uma pilha do Go.
func ScrubStack(stack []byte, limit int) string {
	lines := strings.Split(string(stack), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "goroutine ") || strings.HasPrefix(line, "runtime/debug.") ||
			strings.Contains(line, "/runtime/debug/stack.go") {
			continue
		}
		line = offsetText.ReplaceAllString(argsText.ReplaceAllString(line, "()"), "")
		kept = append(kept, line)
	}
	return ScrubText(strings.Join(kept, "\n"), limit)
}

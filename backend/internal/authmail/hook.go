// Package authmail envia pelo Resend os e-mails de acesso do Supabase Auth
// (confirmação de cadastro, convite, nova senha, avisos de segurança).
//
// O Supabase não manda e-mail nenhum: o "Send Email Hook" chama a API com o
// usuário e o token; a API confere a assinatura (Standard Webhooks), monta o
// e-mail em português e entrega pelo Resend.
package authmail

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"organizagenda/internal/clock"
)

const (
	maxBody   = 1 << 20
	tolerance = 5 * time.Minute
)

var ErrSignature = errors.New("invalid webhook signature")

// Mailer entrega uma mensagem pronta.
type Mailer interface {
	Send(ctx context.Context, message Message) error
}

type Message struct {
	To             string
	Subject        string
	HTML           string
	Text           string
	IdempotencyKey string
}

// Hook recebe o Send Email Hook do Supabase.
type Hook struct {
	secret      []byte
	supabaseURL string
	Mailer      Mailer
	Clock       clock.Clock
}

// NewHook recebe o segredo como o painel do Supabase mostra ("v1,whsec_…").
func NewHook(secret, supabaseURL string, mailer Mailer) (*Hook, error) {
	encoded := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(secret), "v1,"), "whsec_")
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) < 16 {
		return nil, errors.New("SUPABASE_EMAIL_HOOK_SECRET must be the hook secret shown by Supabase (v1,whsec_…)")
	}
	if mailer == nil || supabaseURL == "" {
		return nil, errors.New("email hook requires a mailer and the Supabase URL")
	}
	return &Hook{secret: key, supabaseURL: strings.TrimRight(supabaseURL, "/"), Mailer: mailer, Clock: clock.Real{}}, nil
}

// Verify confere a assinatura Standard Webhooks: base64(HMAC-SHA256(id.timestamp.body)).
func (h *Hook) Verify(header http.Header, body []byte) error {
	id, stamp, signatures := header.Get("webhook-id"), header.Get("webhook-timestamp"), header.Get("webhook-signature")
	if id == "" || stamp == "" || signatures == "" {
		return ErrSignature
	}
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return ErrSignature
	}
	sent := time.Unix(seconds, 0)
	now := h.Clock.Now()
	if sent.Before(now.Add(-tolerance)) || sent.After(now.Add(tolerance)) {
		return ErrSignature
	}
	mac := hmac.New(sha256.New, h.secret)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(body)
	expected := mac.Sum(nil)
	for _, candidate := range strings.Fields(signatures) {
		version, value, ok := strings.Cut(candidate, ",")
		if !ok || version != "v1" {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(value)
		if err == nil && hmac.Equal(decoded, expected) {
			return nil
		}
	}
	return ErrSignature
}

// Payload é o que o Supabase manda (só os campos usados).
type Payload struct {
	User struct {
		ID           string         `json:"id"`
		Email        string         `json:"email"`
		NewEmail     string         `json:"new_email"`
		UserMetadata map[string]any `json:"user_metadata"`
	} `json:"user"`
	EmailData struct {
		Token           string `json:"token"`
		TokenHash       string `json:"token_hash"`
		RedirectTo      string `json:"redirect_to"`
		EmailActionType string `json:"email_action_type"`
		SiteURL         string `json:"site_url"`
		TokenNew        string `json:"token_new"`
		TokenHashNew    string `json:"token_hash_new"`
		OldEmail        string `json:"old_email"`
	} `json:"email_data"`
}

func (h *Hook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		reply(w, http.StatusBadRequest, "invalid body")
		return
	}
	if err := h.Verify(r.Header, body); err != nil {
		slog.WarnContext(r.Context(), "supabase email hook rejected", "reason", "signature")
		reply(w, http.StatusUnauthorized, "invalid signature")
		return
	}
	var payload Payload
	if err := json.Unmarshal(body, &payload); err != nil || payload.EmailData.EmailActionType == "" {
		reply(w, http.StatusBadRequest, "invalid payload")
		return
	}
	messages, err := h.Messages(payload)
	if err != nil {
		slog.WarnContext(r.Context(), "supabase email hook unsupported", "action", payload.EmailData.EmailActionType)
		reply(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.Header.Get("webhook-id")
	for index, message := range messages {
		message.IdempotencyKey = id + ":" + strconv.Itoa(index)
		if err := h.Mailer.Send(r.Context(), message); err != nil {
			slog.ErrorContext(r.Context(), "auth email not sent", "error", err, "action", payload.EmailData.EmailActionType, "user_id", payload.User.ID)
			reply(w, http.StatusInternalServerError, "email provider unavailable")
			return
		}
	}
	slog.InfoContext(r.Context(), "auth email sent", "action", payload.EmailData.EmailActionType, "user_id", payload.User.ID, "count", len(messages))
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte("{}"))
}

func reply(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"http_code": status, "message": message}})
}

// verifyLink é o link que confirma o token no Supabase e volta ao app.
func (h *Hook) verifyLink(tokenHash, action, redirect, site string) string {
	if redirect == "" {
		redirect = site
	}
	query := url.Values{"token": {tokenHash}, "type": {action}}
	if redirect != "" {
		query.Set("redirect_to", redirect)
	}
	return h.supabaseURL + "/auth/v1/verify?" + query.Encode()
}

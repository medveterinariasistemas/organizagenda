package api

import (
	"errors"
	"net/http"
	"net/mail"
	"strings"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/onboarding"
	"organizagenda/internal/supabaseauth"
)

// AuthConfig diz ao navegador como autenticar. Com o Supabase ligado, a senha
// nunca passa pela API: o navegador entra no Supabase e troca o token pela sessão.
type AuthConfig struct {
	Provider       string `json:"provider"` // "supabase" | "password"
	URL            string `json:"url,omitempty"`
	PublishableKey string `json:"publishable_key,omitempty"`
}

// Option configura a API.
type Option func(*API)

// WithSupabase liga o Supabase Auth: login, cadastro e senhas passam a ser dele.
func WithSupabase(client *supabaseauth.Client, publishableKey string) Option {
	return func(a *API) { a.supabase, a.publishableKey = client, publishableKey }
}

// WithEmailHook recebe o Send Email Hook do Supabase (e-mails de acesso enviados pelo Resend).
func WithEmailHook(hook http.Handler) Option {
	return func(a *API) { a.emailHook = hook }
}

func (a *API) registerAuth(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/auth/config", a.authConfig)
	mux.HandleFunc("POST /api/v1/auth/supabase", a.supabaseSession)
	mux.HandleFunc("POST /api/v1/hooks/supabase/email", func(w http.ResponseWriter, r *http.Request) {
		if a.emailHook == nil {
			httpapi.NotFound(w, r)
			return
		}
		a.emailHook.ServeHTTP(w, r)
	})
}

func (a *API) authConfig(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if a.supabase == nil {
		httpapi.WriteJSON(w, http.StatusOK, AuthConfig{Provider: "password"})
		return
	}
	httpapi.WriteJSON(w, http.StatusOK, AuthConfig{Provider: "supabase", URL: a.supabase.URL(), PublishableKey: a.publishableKey})
}

// supabaseSession troca o access token do Supabase pela sessão do app (cookie + CSRF).
func (a *API) supabaseSession(w http.ResponseWriter, r *http.Request) {
	if a.supabase == nil {
		httpapi.NotFound(w, r)
		return
	}
	if err := a.sessions.CheckOrigin(r); err != nil {
		a.fail(w, r, err)
		return
	}
	var input struct {
		AccessToken string `json:"access_token"`
	}
	if !httpapi.DecodeJSON(w, r, &input) {
		return
	}
	claims, err := a.supabase.Verify(r.Context(), input.AccessToken)
	if err != nil {
		if errors.Is(err, supabaseauth.ErrUnavailable) {
			a.fail(w, r, identity.ErrSessionUnavailable)
			return
		}
		a.fail(w, r, identity.ErrUnauthenticated)
		return
	}
	_, cookie, err := a.onboarding.ExternalLogin(r.Context(), a.sessions, onboarding.ExternalIdentity{
		Subject: claims.Subject, Email: claims.Email, EmailVerified: claims.EmailVerified,
		Signup: onboarding.SignupFromMetadata(claims.Metadata),
	}, httpapi.RequestID(r.Context()))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.SetCookie(w, cookie)
	w.WriteHeader(http.StatusNoContent)
}

// passwordAuthOff: com o Supabase ligado, login, cadastro e troca de senha locais não existem.
func (a *API) passwordAuthOff(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.supabase != nil {
			httpapi.NotFound(w, r)
			return
		}
		next(w, r)
	}
}

func validEmail(value string) bool {
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value && strings.Contains(value, "@")
}

// accessRedirect é para onde os e-mails de convite e de nova senha levam.
func (a *API) accessRedirect() string { return a.sessions.Origin() + "/redefinir-senha" }

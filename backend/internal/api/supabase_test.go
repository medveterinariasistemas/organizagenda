package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"organizagenda/internal/clock"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
	"organizagenda/internal/supabaseauth"
	"organizagenda/internal/testkit"
)

// fakeSupabase publica a chave de assinatura e registra os e-mails pedidos.
type fakeSupabase struct {
	key    *ecdsa.PrivateKey
	server *httptest.Server
	mu     sync.Mutex
	mails  []string
}

func newFakeSupabase(t *testing.T) *fakeSupabase {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSupabase{key: key}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/v1/.well-known/jwks.json":
			pad := func(b []byte) string {
				out := make([]byte, 32)
				copy(out[32-len(b):], b)
				return base64.RawURLEncoding.EncodeToString(out)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kid": "k1", "kty": "EC", "crv": "P-256", "x": pad(key.X.Bytes()), "y": pad(key.Y.Bytes())}}})
		case "/auth/v1/invite", "/auth/v1/recover":
			if r.Header.Get("apikey") != "sb_secret_test" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var body struct {
				Email string `json:"email"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.mails = append(f.mails, strings.TrimPrefix(r.URL.Path, "/auth/v1/")+":"+body.Email+":"+r.URL.Query().Get("redirect_to"))
			f.mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeSupabase) token(t *testing.T, subject, email string, verified bool, signup map[string]any) string {
	t.Helper()
	encode := func(value any) string {
		raw, _ := json.Marshal(value)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	metadata := map[string]any{"email_verified": verified}
	if signup != nil {
		metadata["signup"] = signup
	}
	signed := encode(map[string]string{"alg": "ES256", "kid": "k1"}) + "." + encode(map[string]any{
		"sub": subject, "iss": f.server.URL + "/auth/v1", "aud": "authenticated", "role": "authenticated",
		"exp": time.Now().Add(time.Hour).Unix(), "email": email, "user_metadata": metadata,
	})
	digest := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, f.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestSupabaseAuthReplacesPasswordLogin(t *testing.T) {
	ctx := context.Background()
	fixture := testkit.NewDatabase(t)
	db := &store.Store{Pool: fixture.Pool}
	if _, err := (&identity.Service{DB: db}).Bootstrap(ctx, "Administradora", "admin@ganiza.app", "senha-da-administradora"); err != nil {
		t.Fatal(err)
	}
	supabase := newFakeSupabase(t)
	client, err := supabaseauth.New(supabaseauth.Config{URL: supabase.server.URL, SecretKey: "sb_secret_test"})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	sessions, err := identity.NewSessions(db, clock.Real{}, identity.SessionConfig{Origin: origin, AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = New(db, sessions, WithSupabase(client, "sb_publishable_test"))
	server.Start()
	defer server.Close()

	type person struct {
		http *http.Client
		csrf string
	}
	newPerson := func() *person {
		jar, _ := cookiejar.New(nil)
		return &person{http: &http.Client{Jar: jar}}
	}
	call := func(p *person, method, path string, input any, want int, output any) string {
		t.Helper()
		body, _ := json.Marshal(input)
		if input == nil {
			body = nil
		}
		req, _ := http.NewRequest(method, server.URL+path, bytes.NewReader(body))
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		if p.csrf != "" && method != http.MethodGet {
			req.Header.Set("X-CSRF-Token", p.csrf)
		}
		response, err := p.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		raw, _ := io.ReadAll(response.Body)
		if response.StatusCode != want {
			t.Fatalf("%s %s = %d (want %d): %s", method, path, response.StatusCode, want, raw)
		}
		if output != nil {
			if err := json.Unmarshal(raw, output); err != nil {
				t.Fatal(err)
			}
		}
		return string(raw)
	}
	exchange := func(p *person, token string, want int) string {
		t.Helper()
		raw := call(p, http.MethodPost, "/api/v1/auth/supabase", map[string]string{"access_token": token}, want, nil)
		if want == http.StatusNoContent {
			var me identity.Session
			call(p, http.MethodGet, "/api/v1/me", nil, http.StatusOK, &me)
			p.csrf = me.CSRFToken
		}
		return raw
	}
	me := func(p *person) identity.Session {
		var session identity.Session
		call(p, http.MethodGet, "/api/v1/me", nil, http.StatusOK, &session)
		return session
	}

	// O navegador descobre que deve usar o Supabase.
	var config AuthConfig
	call(newPerson(), http.MethodGet, "/api/v1/auth/config", nil, http.StatusOK, &config)
	if config != (AuthConfig{Provider: "supabase", URL: supabase.server.URL, PublishableKey: "sb_publishable_test"}) {
		t.Fatalf("config %+v", config)
	}
	// Login, cadastro e troca de senha locais deixam de existir.
	anonymous := newPerson()
	call(anonymous, http.MethodPost, "/api/v1/sessions", map[string]string{"login": "admin@ganiza.app", "password": "senha-da-administradora"}, http.StatusNotFound, nil)
	call(anonymous, http.MethodPost, "/api/v1/signup", map[string]any{"kind": "organizer"}, http.StatusNotFound, nil)

	// Tokens inválidos não abrem sessão.
	exchange(anonymous, "abc.def.ghi", http.StatusUnauthorized)
	forger := newFakeSupabase(t)
	exchange(anonymous, forger.token(t, "11111111-1111-4111-8111-111111111111", "admin@ganiza.app", true, nil), http.StatusUnauthorized)

	// A administradora existente é vinculada pelo e-mail confirmado no primeiro login.
	adminSubject := "0b6f6a54-55d8-4c55-9b4a-0d8f8c1f3a01"
	exchange(anonymous, supabase.token(t, adminSubject, "Admin@Ganiza.app", false, nil), http.StatusForbidden)
	admin := newPerson()
	exchange(admin, supabase.token(t, adminSubject, "Admin@Ganiza.app", true, nil), http.StatusNoContent)
	if session := me(admin); !session.Account.Administrator || session.Account.PasswordChangeRequired {
		t.Fatalf("admin session %+v", session.Account)
	}
	call(admin, http.MethodPost, "/api/v1/me/password", map[string]string{"current_password": "x", "new_password": "y"}, http.StatusNotFound, nil)
	// Depois de vinculado, entra pelo id do Supabase mesmo se o e-mail mudar lá.
	exchange(newPerson(), supabase.token(t, adminSubject, "novo@ganiza.app", true, nil), http.StatusNoContent)
	// Outra pessoa com o mesmo e-mail (outro usuário do Supabase) não toma a conta.
	exchange(newPerson(), supabase.token(t, "22222222-2222-4222-8222-222222222222", "admin@ganiza.app", true, nil), http.StatusUnauthorized)

	// Cadastro pelo app: os dados vêm dos metadados gravados no signUp do Supabase.
	owner := newPerson()
	ownerSubject := "33333333-3333-4333-8333-333333333333"
	signup := map[string]any{"kind": "owner", "name": "Dona Nova", "business_name": "Studio Nova", "timezone": "America/Sao_Paulo", "accept_terms": true}
	exchange(owner, supabase.token(t, ownerSubject, "dona@exemplo.com", false, signup), http.StatusForbidden)
	exchange(owner, supabase.token(t, ownerSubject, "dona@exemplo.com", true, signup), http.StatusNoContent)
	if session := me(owner); session.Account.Login != "dona@exemplo.com" || session.Account.Name != "Dona Nova" || session.Account.Administrator {
		t.Fatalf("owner %+v", session.Account)
	}
	var workspaces struct {
		Items []struct {
			Name  string   `json:"name"`
			Roles []string `json:"roles"`
		} `json:"items"`
	}
	call(owner, http.MethodGet, "/api/v1/businesses", nil, http.StatusOK, &workspaces)
	if len(workspaces.Items) != 1 || workspaces.Items[0].Name != "Studio Nova" || workspaces.Items[0].Roles[0] != "owner" {
		t.Fatalf("workspaces %+v", workspaces)
	}
	// Entrar de novo não cria outro negócio.
	exchange(newPerson(), supabase.token(t, ownerSubject, "dona@exemplo.com", true, signup), http.StatusNoContent)
	var count int
	if err := fixture.Pool.QueryRow(ctx, `SELECT count(*) FROM businesses WHERE name='Studio Nova'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("businesses %d %v", count, err)
	}
	// Quem tem usuário no Supabase mas nunca se cadastrou pelo app nem foi convidada não entra.
	stranger := exchange(newPerson(), supabase.token(t, "44444444-4444-4444-8444-444444444444", "estranha@exemplo.com", true, nil), http.StatusForbidden)
	if !strings.Contains(stranger, "account_not_found") {
		t.Fatalf("stranger: %s", stranger)
	}
	// Cadastro com dados inválidos é recusado.
	exchange(newPerson(), supabase.token(t, "55555555-5555-4555-8555-555555555555", "x@exemplo.com", true,
		map[string]any{"kind": "owner", "name": "X", "accept_terms": true}), http.StatusUnprocessableEntity)

	// A administração cria a conta por e-mail: a pessoa recebe o convite do Supabase.
	var created struct {
		Account         identity.Account `json:"account"`
		InitialPassword string           `json:"initial_password"`
		Delivery        string           `json:"delivery"`
		Sent            *bool            `json:"email_sent"`
	}
	call(admin, http.MethodPost, "/api/v1/admin/accounts", map[string]any{"name": "Bruna", "login": "sem-email"}, http.StatusUnprocessableEntity, nil)
	call(admin, http.MethodPost, "/api/v1/admin/accounts", map[string]any{"name": "Bruna", "login": "Bruna@Exemplo.com"}, http.StatusCreated, &created)
	if created.Delivery != "email" || created.Sent == nil || !*created.Sent || created.InitialPassword != "" {
		t.Fatalf("created %+v", created)
	}
	call(admin, http.MethodPost, "/api/v1/admin/accounts/"+created.Account.ID+"/reset-password",
		map[string]any{"expected_version": created.Account.Version}, http.StatusOK, &created)
	supabase.mu.Lock()
	mails := strings.Join(supabase.mails, "|")
	supabase.mu.Unlock()
	if mails != "invite:bruna@exemplo.com:"+origin+"/redefinir-senha|recover:bruna@exemplo.com:"+origin+"/redefinir-senha" {
		t.Fatalf("mails %s", mails)
	}
	// Ao aceitar o convite, a conta é vinculada e não pede a "troca da senha provisória".
	bruna := newPerson()
	exchange(bruna, supabase.token(t, "66666666-6666-4666-8666-666666666666", "bruna@exemplo.com", true, nil), http.StatusNoContent)
	if session := me(bruna); session.Account.Name != "Bruna" || session.Account.PasswordChangeRequired {
		t.Fatalf("bruna %+v", session.Account)
	}
	// Conta desativada pela administração não entra.
	var target identity.Account
	if err := fixture.Pool.QueryRow(ctx, `SELECT version FROM accounts WHERE login='bruna@exemplo.com'`).Scan(&target.Version); err != nil {
		t.Fatal(err)
	}
	call(admin, http.MethodPatch, "/api/v1/admin/accounts/"+created.Account.ID, map[string]any{"active": false, "expected_version": target.Version}, http.StatusOK, nil)
	exchange(newPerson(), supabase.token(t, "66666666-6666-4666-8666-666666666666", "bruna@exemplo.com", true, nil), http.StatusUnauthorized)
}

func TestSupabaseEmailHookRouteSkipsBrowserProtections(t *testing.T) {
	fixture := testkit.NewDatabase(t)
	db := &store.Store{Pool: fixture.Pool}
	sessions, err := identity.NewSessions(db, clock.Real{}, identity.SessionConfig{Origin: "http://127.0.0.1:1", AllowInsecureHTTP: true})
	if err != nil {
		t.Fatal(err)
	}
	called := 0
	hook := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called++; _, _ = w.Write([]byte("{}")) })
	// Sem o hook configurado a rota não existe.
	plain := httptest.NewServer(New(db, sessions))
	defer plain.Close()
	response, err := http.Post(plain.URL+"/api/v1/hooks/supabase/email", "application/json", strings.NewReader("{}"))
	if err != nil || response.StatusCode != http.StatusNotFound {
		t.Fatalf("without hook: %v %v", response.StatusCode, err)
	}
	server := httptest.NewServer(New(db, sessions, WithEmailHook(hook)))
	defer server.Close()
	// O Supabase chama de fora: sem Origin, sem cookie, sem CSRF. Quem protege é a assinatura do hook.
	response, err = http.Post(server.URL+"/api/v1/hooks/supabase/email", "application/json", strings.NewReader(`{"user":{}}`))
	if err != nil || response.StatusCode != http.StatusOK || called != 1 {
		t.Fatalf("with hook: %v %v %d", response.StatusCode, err, called)
	}
}

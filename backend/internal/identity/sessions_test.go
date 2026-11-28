package identity

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func sessionFixture(t *testing.T) (*Sessions, *Service, *clock.Fake, Account, string) {
	t.Helper()
	db := testkit.NewDatabase(t)
	source := clock.NewFake(time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC))
	accounts := &Service{DB: &store.Store{Pool: db.Pool}}
	password := rand.Text()
	account, err := accounts.Bootstrap(context.Background(), "Administradora", "admin-"+httpapi.NewID(), password)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := NewSessions(accounts.DB, source, SessionConfig{Origin: "https://agenda.example"})
	if err != nil {
		t.Fatal(err)
	}
	return sessions, accounts, source, account, password
}

func loginSession(t *testing.T, service *Sessions, account Account, password string) (Session, *http.Cookie) {
	t.Helper()
	session, cookie, err := service.Login(context.Background(), account.Login, password, "192.0.2.10", "")
	if err != nil {
		t.Fatal(err)
	}
	return session, cookie
}

func TestSessionsCredentialLifecycle(t *testing.T) {
	if SessionLifetime != 12*time.Hour || LoginAttemptWindow != 15*time.Minute ||
		LoginAttemptLimit != 5 || IPAttemptLimit != 20 {
		t.Fatal("authentication technical defaults changed")
	}
	sessions, accounts, source, account, password := sessionFixture(t)
	ctx := context.Background()
	loggedIn, cookie := loginSession(t, sessions, account, password)
	if !httpapi.ValidID(loggedIn.ID) || loggedIn.ID == cookie.Value || loggedIn.CSRFToken != "" {
		t.Fatal("login exposed a secret or invalid cache identity")
	}
	if cookie.Name != SessionCookieName || !cookie.HttpOnly || !cookie.Secure || cookie.Path != "/" ||
		cookie.Domain != "" || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge != int(SessionLifetime.Seconds()) {
		t.Fatal("unsafe session cookie flags")
	}
	digest := sha256.Sum256([]byte(cookie.Value))
	var stored []byte
	var created, revoked int
	if err := accounts.DB.Pool.QueryRow(ctx, "SELECT token_hash FROM sessions WHERE id=$1", loggedIn.ID).Scan(&stored); err != nil ||
		!bytes.Equal(stored, digest[:]) {
		t.Fatal("session token was not stored as SHA-256")
	}
	authenticated, err := sessions.Authenticate(ctx, cookie.Value)
	if err != nil || authenticated.Account.ID != account.ID || authenticated.CSRFToken == "" ||
		authenticated.CSRFToken == cookie.Value || !errors.Is(authenticated.RequireOperational(), ErrPasswordChangeRequired) {
		t.Fatal("initial credential session did not remain restricted")
	}
	encoded, err := json.Marshal(authenticated)
	if err != nil || strings.Contains(string(encoded), cookie.Value) || strings.Contains(string(encoded), password) ||
		strings.Contains(string(encoded), "credential_version") {
		t.Fatal("session serialization exposed credentials")
	}
	newPassword := rand.Text()
	account, err = accounts.ChangePassword(ctx, account.ID, "", password, newPassword, account.CredentialVersion)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.Authenticate(ctx, cookie.Value); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("password change did not revoke previous credential version")
	}
	_, current := loginSession(t, sessions, account, newPassword)
	active, err := sessions.Authenticate(ctx, current.Value)
	if err != nil || active.RequireOperational() != nil {
		t.Fatal("changed credentials still restricted")
	}
	if err := sessions.Logout(ctx, current.Value, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.Authenticate(ctx, current.Value); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("revoked session still authenticates")
	}
	_, expiring := loginSession(t, sessions, account, newPassword)
	source.Advance(SessionLifetime)
	if _, err := sessions.Authenticate(ctx, expiring.Value); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("session authenticated at exact expiration")
	}
	_, beforeReset := loginSession(t, sessions, account, newPassword)
	reset, err := accounts.ResetPassword(ctx, account.ID, "", account.ID, account.Version)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.Authenticate(ctx, beforeReset.Value); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("administrative reset left old session active")
	}
	_, afterReset := loginSession(t, sessions, reset.Account, reset.InitialPassword)
	if _, err := accounts.DB.Pool.Exec(ctx, "UPDATE accounts SET active=false WHERE id=$1", account.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.Authenticate(ctx, afterReset.Value); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("deactivated account kept its session")
	}
	if _, _, err := sessions.Login(ctx, account.Login, reset.InitialPassword, "192.0.2.11", ""); !errors.Is(err, ErrCredentials) {
		t.Fatal("inactive login did not use generic credential error")
	}
	if err := accounts.DB.Pool.QueryRow(ctx, "SELECT count(*) FILTER (WHERE action='session.created'), count(*) FILTER (WHERE action='session.revoked') FROM audit_events WHERE resource_type='session'").Scan(&created, &revoked); err != nil ||
		created != 5 || revoked != 1 {
		t.Fatalf("session auditing incomplete: created=%d revoked=%d error=%v", created, revoked, err)
	}
}

func TestSessionsAuditFailureRollsBack(t *testing.T) {
	sessions, accounts, _, account, password := sessionFixture(t)
	ctx := context.Background()
	session, cookie, err := sessions.Login(ctx, account.Login, password, "192.0.2.10", strings.Repeat("x", 65))
	if !errors.Is(err, ErrSessionUnavailable) || session.ID != "" || cookie != nil {
		t.Fatal("audit rejection did not return a safe session failure")
	}
	var count int
	if err := accounts.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM sessions").Scan(&count); err != nil || count != 0 {
		t.Fatal("unaudited login committed a session")
	}
	_, current := loginSession(t, sessions, account, password)
	if err := sessions.Logout(ctx, current.Value, strings.Repeat("x", 65)); !errors.Is(err, ErrSessionUnavailable) {
		t.Fatal("unaudited logout did not fail safely")
	}
	if _, err := sessions.Authenticate(ctx, current.Value); err != nil {
		t.Fatal("failed audit committed revocation")
	}
}

func TestSessionsPersistentLoginLimits(t *testing.T) {
	first, _, source, account, password := sessionFixture(t)
	second, err := NewSessions(first.DB, source, SessionConfig{Origin: "https://agenda.example"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := 0; i < LoginAttemptLimit; i++ {
		service := first
		if i%2 == 1 {
			service = second
		}
		login := "  " + strings.ToUpper(account.Login) + " "
		if _, _, err := service.Login(ctx, login, "incorrect", "192.0.2.20", ""); !errors.Is(err, ErrCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, _, err := second.Login(ctx, account.Login, password, "192.0.2.21", ""); !errors.Is(err, ErrRateLimited) {
		t.Fatal("another instance or IP bypassed account limit")
	}
	source.Advance(LoginAttemptWindow)
	if _, _, err := second.Login(ctx, account.Login, password, "192.0.2.21", ""); err != nil {
		t.Fatal("account gate did not reset at boundary")
	}
	for i := 0; i < IPAttemptLimit; i++ {
		if _, _, err := first.Login(ctx, "missing-"+httpapi.NewID(), password, "192.0.2.30", ""); !errors.Is(err, ErrCredentials) {
			t.Fatalf("missing account did not use generic credentials: %v", err)
		}
	}
	if _, _, err := second.Login(ctx, "missing-new", password, "::ffff:192.0.2.30", ""); !errors.Is(err, ErrRateLimited) {
		t.Fatal("rotating login or mapped IPv4 bypassed persistent IP limit")
	}
	source.Advance(LoginAttemptWindow)
	if _, _, err := second.Login(ctx, "missing-new", password, "192.0.2.30", ""); !errors.Is(err, ErrCredentials) {
		t.Fatal("IP gate did not reset")
	}
	for _, invalid := range []string{"", "not-a-token", strings.Repeat("x", 43)} {
		if _, err := first.Authenticate(ctx, invalid); !errors.Is(err, ErrUnauthenticated) {
			t.Fatal("invalid token authenticated")
		}
		if _, _, err := first.Login(ctx, account.Login, password, "untrusted.invalid", ""); !errors.Is(err, ErrInvalidInput) {
			t.Fatal("non-IP origin accepted")
		}
	}
}

func TestSessionsConcurrentAttemptReservation(t *testing.T) {
	first, _, source, account, password := sessionFixture(t)
	second, err := NewSessions(first.DB, source, SessionConfig{Origin: "https://agenda.example"})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, LoginAttemptLimit+3)
	for i := 0; i < cap(results); i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			service := first
			if i%2 == 1 {
				service = second
			}
			_, _, err := service.Login(context.Background(), account.Login, "incorrect-"+password, "192.0.2.99", "")
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	rejected, limited := 0, 0
	for err := range results {
		switch {
		case errors.Is(err, ErrCredentials):
			rejected++
		case errors.Is(err, ErrRateLimited):
			limited++
		default:
			t.Fatal(err)
		}
	}
	if rejected != LoginAttemptLimit || limited != 3 {
		t.Fatalf("non-atomic attempt gate: rejected=%d limited=%d", rejected, limited)
	}
	if _, _, err := first.Login(context.Background(), account.Login, password, "192.0.2.98", ""); !errors.Is(err, ErrRateLimited) {
		t.Fatal("correct password bypassed an exhausted account gate")
	}
}

func TestSessionsCorrectLoginsNeverLockAnyoneOut(t *testing.T) {
	first, _, _, account, password := sessionFixture(t)
	ctx := context.Background()
	// Um salão inteiro entrando de manhã pelo mesmo IP: logins certos não gastam o limite.
	for i := 0; i < IPAttemptLimit+LoginAttemptLimit+5; i++ {
		if _, _, err := first.Login(ctx, account.Login, password, "198.51.100.7", ""); err != nil {
			t.Fatalf("correct login %d blocked: %v", i, err)
		}
	}
	// Errar algumas vezes e acertar zera o contador da conta.
	for round := 0; round < 3; round++ {
		for i := 0; i < LoginAttemptLimit-1; i++ {
			if _, _, err := first.Login(ctx, account.Login, "typo", "198.51.100.7", ""); !errors.Is(err, ErrCredentials) {
				t.Fatalf("round %d attempt %d: %v", round, i, err)
			}
		}
		if _, _, err := first.Login(ctx, account.Login, password, "198.51.100.7", ""); err != nil {
			t.Fatalf("round %d: typos accumulated across successful logins: %v", round, err)
		}
	}
	// Um login certo num IP sem erros devolve a única tentativa: a linha some, sem violar attempts > 0.
	if _, _, err := first.Login(ctx, account.Login, password, "198.51.100.8", ""); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := first.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM login_attempts WHERE scope='ip' AND attempts > 0
		AND key_hash=sha256('198.51.100.8'::bytea)`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("a correct login kept %d IP attempt rows", rows)
	}
}

func TestRemoteIPTrustsRealIPOnlyFromTheConfiguredProxy(t *testing.T) {
	defer TrustProxies(nil)
	request := func(peer string, headers map[string][]string) *http.Request {
		r := httptest.NewRequest("POST", "/api/v1/sessions", nil)
		r.RemoteAddr = peer
		for key, values := range headers {
			for _, value := range values {
				r.Header.Add(key, value)
			}
		}
		return r
	}
	spoof := map[string][]string{"X-Real-IP": {"203.0.113.50"}, "X-Forwarded-For": {"203.0.113.60"}, "Forwarded": {"for=203.0.113.70"}}
	TrustProxies(nil)
	if ip, err := RemoteIP(request("172.30.80.5:5000", spoof)); err != nil || ip != "172.30.80.5" {
		t.Fatalf("headers trusted without a configured proxy: %s %v", ip, err)
	}
	prefixes, err := ParseTrustedProxies(" 172.30.80.0/24, 10.9.8.7 ")
	if err != nil || len(prefixes) != 2 {
		t.Fatalf("parse: %v %v", prefixes, err)
	}
	if _, err := ParseTrustedProxies("172.30.80.0/24, proxy.example"); err == nil {
		t.Fatal("hostname accepted as trusted proxy")
	}
	TrustProxies(prefixes)
	if ip, err := RemoteIP(request("172.30.80.5:5000", spoof)); err != nil || ip != "203.0.113.50" {
		t.Fatalf("real IP from trusted proxy ignored: %s %v", ip, err)
	}
	if ip, err := RemoteIP(request("[::ffff:10.9.8.7]:5000", map[string][]string{"X-Real-IP": {"::ffff:198.51.100.9"}})); err != nil || ip != "198.51.100.9" {
		t.Fatalf("single trusted address or mapped IPv4: %s %v", ip, err)
	}
	if ip, err := RemoteIP(request("198.51.100.20:5000", spoof)); err != nil || ip != "198.51.100.20" {
		t.Fatalf("untrusted peer could choose its IP: %s %v", ip, err)
	}
	for _, bad := range []map[string][]string{nil, {"X-Real-IP": {"203.0.113.1", "203.0.113.2"}}, {"X-Real-IP": {"not-an-ip"}}} {
		if _, err := RemoteIP(request("172.30.80.5:5000", bad)); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("trusted proxy without one valid X-Real-IP accepted: %v", bad)
		}
	}
}

func TestSessionHTTPGuards(t *testing.T) {
	sessions, _, _, account, password := sessionFixture(t)
	_, cookie := loginSession(t, sessions, account, password)
	other, otherCookie := loginSession(t, sessions, account, password)
	if other.ID == "" {
		t.Fatal("missing second session")
	}
	session, err := sessions.Authenticate(context.Background(), cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodDelete, "https://agenda.example/api/v1/sessions/current", nil)
	r.RemoteAddr = "192.0.2.50:4567"
	r.Header.Set("X-Forwarded-For", "203.0.113.1")
	r.Header.Set("Forwarded", "for=203.0.113.2")
	if ip, err := RemoteIP(r); err != nil || ip != "192.0.2.50" {
		t.Fatal("remote identity trusted forwarded headers")
	}
	if err := sessions.CheckMutation(r, session); !errors.Is(err, ErrInvalidOrigin) {
		t.Fatal("missing origin allowed")
	}
	for _, origin := range []string{"null", "https://agenda.example.evil", "http://agenda.example", "https://agenda.example/", "https://AGENDA.example", "https://agenda.example:443"} {
		r.Header.Set("Origin", origin)
		if err := sessions.CheckOrigin(r); !errors.Is(err, ErrInvalidOrigin) {
			t.Fatalf("inexact origin allowed: %s", origin)
		}
	}
	r.Header.Set("Origin", "https://agenda.example")
	r.Header.Add("Origin", "https://agenda.example")
	if err := sessions.CheckOrigin(r); !errors.Is(err, ErrInvalidOrigin) {
		t.Fatal("ambiguous origin accepted")
	}
	r.Header.Set("Origin", "https://agenda.example")
	if err := sessions.CheckMutation(r, session); !errors.Is(err, ErrCSRF) {
		t.Fatal("missing CSRF allowed")
	}
	r.Header.Set("X-CSRF-Token", session.CSRFToken)
	r.AddCookie(otherCookie)
	if err := sessions.LogoutRequest(r); !errors.Is(err, ErrCSRF) {
		t.Fatal("CSRF from another session allowed")
	}
	r.Header.Del("Cookie")
	r.AddCookie(cookie)
	r.Header.Add("X-CSRF-Token", session.CSRFToken)
	if err := sessions.LogoutRequest(r); !errors.Is(err, ErrCSRF) {
		t.Fatal("ambiguous CSRF header allowed")
	}
	r.Header.Set("X-CSRF-Token", session.CSRFToken)
	if err := sessions.LogoutRequest(r); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.AuthenticateRequest(r); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("HTTP logout did not revoke")
	}
	r.Header.Del("Cookie")
	r.AddCookie(otherCookie)
	r.AddCookie(otherCookie)
	if _, err := sessions.AuthenticateRequest(r); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("ambiguous cookie accepted")
	}
	r.Header.Set("Origin", "https://evil.example")
	if _, _, err := sessions.LoginRequest(r, account.Login, password); !errors.Is(err, ErrInvalidOrigin) {
		t.Fatal("login CSRF not blocked")
	}
	r.Header.Set("Origin", "https://agenda.example")
	r.Header.Del("X-CSRF-Token")
	if _, _, err := sessions.LoginRequest(r, account.Login, password); err != nil {
		t.Fatal("origin-only login rejected")
	}
	cleared := sessions.ClearCookie()
	if cleared.MaxAge != -1 || cleared.Value != "" || !cleared.Secure || !cleared.HttpOnly || cleared.Path != "/" || cleared.Domain != "" {
		t.Fatal("unsafe logout cookie")
	}
	for _, config := range []SessionConfig{
		{Origin: "http://agenda.example"}, {Origin: "http://agenda.example", AllowInsecureHTTP: true},
		{Origin: "https://user@agenda.example"}, {Origin: "https://agenda.example/path"},
		{Origin: "https://agenda.example?query=1"}, {Origin: "https://agenda.example#fragment"},
	} {
		if _, err := NewSessions(sessions.DB, nil, config); !errors.Is(err, ErrInvalidOrigin) {
			t.Fatalf("unsafe configuration allowed: %+v", config)
		}
	}
	local, err := NewSessions(sessions.DB, nil, SessionConfig{Origin: "http://localhost:5173", AllowInsecureHTTP: true})
	if err != nil || local.ClearCookie().Secure {
		t.Fatal("explicit local HTTP exception did not work")
	}
	if err := (Session{}).RequireOperational(); !errors.Is(err, ErrUnauthenticated) {
		t.Fatal("zero session bypassed operational guard")
	}
	for _, err := range []error{ErrCredentials, ErrUnauthenticated, ErrRateLimited, ErrCSRF, ErrInvalidOrigin, ErrPasswordChangeRequired, ErrSessionUnavailable} {
		status, code := SessionProblem(err)
		if status < 400 || code == "" {
			t.Fatal("missing stable public problem mapping")
		}
	}
}

func TestInsecureLoopbackOriginAcceptsHostAliasOnly(t *testing.T) {
	request := func(origin string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5173/api/v1/sessions", nil)
		r.Header.Set("Origin", origin)
		return r
	}
	local := &Sessions{config: SessionConfig{Origin: "http://127.0.0.1:5173", AllowInsecureHTTP: true}}
	if err := local.CheckOrigin(request("http://127.0.0.1:5173")); err != nil {
		t.Fatal(err)
	}
	if err := local.CheckOrigin(request("http://localhost:5173")); err != nil {
		t.Fatal("localhost alias of the configured loopback origin was rejected")
	}
	mirrored := &Sessions{config: SessionConfig{Origin: "http://localhost:5173", AllowInsecureHTTP: true}}
	if err := mirrored.CheckOrigin(request("http://127.0.0.1:5173")); err != nil {
		t.Fatal("127.0.0.1 alias of the configured localhost origin was rejected")
	}
	for _, origin := range []string{
		"http://localhost:5174",
		"https://localhost:5173",
		"http://localhost:5173/",
		"http://evil.example:5173",
		"http://127.0.0.1:5173.evil",
		"null",
	} {
		if err := local.CheckOrigin(request(origin)); !errors.Is(err, ErrInvalidOrigin) {
			t.Fatalf("loopback alias accepted %q", origin)
		}
	}
	exact := &Sessions{config: SessionConfig{Origin: "https://agenda.example"}}
	if err := exact.CheckOrigin(request("http://localhost:5173")); !errors.Is(err, ErrInvalidOrigin) {
		t.Fatal("secure origin accepted a loopback alias")
	}
}

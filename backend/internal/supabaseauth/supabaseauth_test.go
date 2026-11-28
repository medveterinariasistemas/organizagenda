package supabaseauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fixedClock struct{ now time.Time }

func (c *fixedClock) Now() time.Time { return c.now }

// Signer imita o Supabase: chave ES256 publicada em /auth/v1/.well-known/jwks.json.
type signer struct {
	key     *ecdsa.PrivateKey
	kid     string
	fetches atomic.Int32
	server  *httptest.Server
}

func newSigner(t *testing.T) *signer {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s := &signer{key: key, kid: "kid-1"}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/v1/.well-known/jwks.json":
			s.fetches.Add(1)
			pad := func(b []byte) string {
				out := make([]byte, 32)
				copy(out[32-len(b):], b)
				return base64.RawURLEncoding.EncodeToString(out)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
				"kid": s.kid, "kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig",
				"x": pad(s.key.X.Bytes()), "y": pad(s.key.Y.Bytes()),
			}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.server.Close)
	return s
}

func segment(value any) string {
	raw, _ := json.Marshal(value)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func (s *signer) token(t *testing.T, kid string, claims map[string]any) string {
	signed := segment(map[string]string{"alg": "ES256", "kid": kid, "typ": "JWT"}) + "." + segment(claims)
	digest := sha256.Sum256([]byte(signed))
	r, sig, err := ecdsa.Sign(rand.Reader, s.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 64)
	r.FillBytes(out[:32])
	sig.FillBytes(out[32:])
	return signed + "." + base64.RawURLEncoding.EncodeToString(out)
}

const subject = "6f1c2c36-4a41-4b5e-9a0e-9d4b8c3f2a10"

func claimsFor(base string, now time.Time) map[string]any {
	return map[string]any{
		"sub": subject, "iss": base + "/auth/v1", "aud": "authenticated", "role": "authenticated",
		"exp": now.Add(time.Hour).Unix(), "email": "Dona@Exemplo.com",
		"user_metadata": map[string]any{"email_verified": true, "signup": map[string]any{"kind": "owner"}},
	}
}

func client(t *testing.T, base string, now time.Time, jwtSecret string) *Client {
	c, err := New(Config{URL: base, JWTSecret: jwtSecret})
	if err != nil {
		t.Fatal(err)
	}
	c.Clock = &fixedClock{now: now}
	return c
}

func TestVerifyAcceptsSupabaseTokensAndRejectsForgeries(t *testing.T) {
	s := newSigner(t)
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	c := client(t, s.server.URL, now, "")
	claims, err := c.Verify(context.Background(), s.token(t, s.kid, claimsFor(s.server.URL, now)))
	if err != nil {
		t.Fatal(err)
	}
	if claims.Subject != subject || claims.Email != "dona@exemplo.com" || !claims.EmailVerified || claims.Metadata["signup"] == nil {
		t.Fatalf("unexpected claims %+v", claims)
	}
	// A chave fica em cache: a segunda verificação não busca o JWKS de novo.
	if _, err := c.Verify(context.Background(), s.token(t, s.kid, claimsFor(s.server.URL, now))); err != nil || s.fetches.Load() != 1 {
		t.Fatalf("cache: err=%v fetches=%d", err, s.fetches.Load())
	}

	mutate := func(change func(map[string]any)) string {
		claims := claimsFor(s.server.URL, now)
		change(claims)
		return s.token(t, s.kid, claims)
	}
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	forged := (&signer{key: other}).token(t, s.kid, claimsFor(s.server.URL, now))
	valid := s.token(t, s.kid, claimsFor(s.server.URL, now))
	parts := strings.Split(valid, ".")
	tampered := parts[0] + "." + segment(mutate2(claimsFor(s.server.URL, now))) + "." + parts[2]
	cases := map[string]string{
		"expired":        mutate(func(m map[string]any) { m["exp"] = now.Add(-time.Minute).Unix() }),
		"other issuer":   mutate(func(m map[string]any) { m["iss"] = "https://evil.supabase.co/auth/v1" }),
		"anon role":      mutate(func(m map[string]any) { m["role"] = "anon" }),
		"wrong audience": mutate(func(m map[string]any) { m["aud"] = "service" }),
		"bad subject":    mutate(func(m map[string]any) { m["sub"] = "admin" }),
		"forged key":     forged,
		"tampered":       tampered,
		"no signature":   parts[0] + "." + parts[1] + ".",
		"alg none":       segment(map[string]string{"alg": "none"}) + "." + parts[1] + ".",
		"hs256 off":      hs256(t, "secret", claimsFor(s.server.URL, now)),
		"garbage":        "abc",
	}
	for name, token := range cases {
		if _, err := c.Verify(context.Background(), token); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%s: expected invalid token, got %v", name, err)
		}
	}
	// Audiência em lista também vale.
	if _, err := c.Verify(context.Background(), mutate(func(m map[string]any) { m["aud"] = []string{"x", "authenticated"} })); err != nil {
		t.Fatalf("aud list: %v", err)
	}
}

func mutate2(m map[string]any) map[string]any {
	m["sub"] = "11111111-1111-4111-8111-111111111111"
	return m
}

func hs256(t *testing.T, secret string, claims map[string]any) string {
	t.Helper()
	signed := segment(map[string]string{"alg": "HS256", "typ": "JWT"}) + "." + segment(claims)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signed))
	return signed + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestLegacySharedSecretAndKeyRotation(t *testing.T) {
	s := newSigner(t)
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	c := client(t, s.server.URL, now, "legacy-secret")
	if _, err := c.Verify(context.Background(), hs256(t, "legacy-secret", claimsFor(s.server.URL, now))); err != nil {
		t.Fatalf("legacy HS256: %v", err)
	}
	if _, err := c.Verify(context.Background(), hs256(t, "other", claimsFor(s.server.URL, now))); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("wrong secret accepted: %v", err)
	}
	if _, err := c.Verify(context.Background(), s.token(t, s.kid, claimsFor(s.server.URL, now))); err != nil {
		t.Fatal(err)
	}
	// O Supabase gira a chave: id novo provoca uma nova busca (respeitando o intervalo mínimo).
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	s.key, s.kid = key, "kid-2"
	clock := c.Clock.(*fixedClock)
	clock.now = now.Add(time.Minute)
	if _, err := c.Verify(context.Background(), s.token(t, "kid-2", claimsFor(s.server.URL, now))); err != nil {
		t.Fatalf("rotated key: %v", err)
	}
	if s.fetches.Load() != 2 {
		t.Fatalf("expected a refetch on rotation, got %d fetches", s.fetches.Load())
	}
	// Ids desconhecidos não viram uma enxurrada de buscas.
	for range 5 {
		_, _ = c.Verify(context.Background(), s.token(t, "kid-unknown", claimsFor(s.server.URL, now)))
	}
	if s.fetches.Load() != 2 {
		t.Fatalf("unknown kids should be throttled, got %d fetches", s.fetches.Load())
	}
}

func TestConfigRequiresProjectURL(t *testing.T) {
	for _, bad := range []string{"", "ftp://x.supabase.co", "http://x.supabase.co", "https://x.supabase.co/rest", "https://u:p@x.supabase.co"} {
		if _, err := New(Config{URL: bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	c, err := New(Config{URL: "https://abcd.supabase.co/"})
	if err != nil || c.URL() != "https://abcd.supabase.co" || c.CanAdminister() {
		t.Fatalf("unexpected: %v %v", c, err)
	}
}

func TestAdminCallsUseTheSecretKey(t *testing.T) {
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path+"?"+r.URL.RawQuery+" apikey="+r.Header.Get("apikey")+" auth="+r.Header.Get("Authorization"))
		if strings.Contains(r.URL.RawQuery, "dup") {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	c, _ := New(Config{URL: server.URL, SecretKey: "sb_secret_abc"})
	if err := c.Invite(context.Background(), "a@b.com", "Ana", "https://app/redefinir-senha"); err != nil {
		t.Fatal(err)
	}
	if err := c.Recover(context.Background(), "a@b.com", "dup"); !errors.Is(err, ErrAlreadyRegistered) {
		t.Fatalf("422 should be already registered: %v", err)
	}
	if !strings.HasPrefix(got[0], "/auth/v1/invite?redirect_to=https%3A%2F%2Fapp%2Fredefinir-senha apikey=sb_secret_abc auth=") || strings.HasSuffix(got[0], "Bearer sb_secret_abc") {
		t.Fatalf("invite request: %s", got[0])
	}
	legacy, _ := New(Config{URL: server.URL, SecretKey: "a.b.c"})
	_ = legacy.Recover(context.Background(), "a@b.com", "x")
	if !strings.HasSuffix(got[2], "auth=Bearer a.b.c") {
		t.Fatalf("legacy service role should use Bearer: %s", got[2])
	}
	none, _ := New(Config{URL: server.URL})
	if err := none.Invite(context.Background(), "a@b.com", "", "x"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("without key: %v", err)
	}
}

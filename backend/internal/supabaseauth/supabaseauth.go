// Package supabaseauth verifies Supabase Auth access tokens and calls the few
// Auth admin endpoints the app needs (invite and password recovery).
//
// The browser signs in with Supabase and hands the access token to the API
// once; the API verifies it here and opens its own session cookie, so every
// other route keeps the existing cookie + CSRF protection and authorization.
package supabaseauth

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"organizagenda/internal/clock"
)

var (
	ErrInvalidToken = errors.New("invalid supabase token")
	ErrUnavailable  = errors.New("supabase auth unavailable")
	uuidPattern     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

const (
	leeway         = 30 * time.Second
	keysLifetime   = 10 * time.Minute
	refetchBackoff = 30 * time.Second
	maxTokenBytes  = 16 << 10
)

// Claims are the verified facts the app relies on.
type Claims struct {
	Subject       string
	Email         string
	EmailVerified bool
	Metadata      map[string]any
	ExpiresAt     time.Time
}

// Config describes one Supabase project.
type Config struct {
	// URL is the project URL, e.g. https://abcd.supabase.co.
	URL string
	// SecretKey (sb_secret_… or legacy service_role) is only needed for admin calls.
	SecretKey string
	// JWTSecret is only for projects still signing with the legacy shared secret (HS256).
	JWTSecret string
}

type Client struct {
	base      string
	issuer    string
	secretKey string
	jwtSecret []byte
	HTTP      *http.Client
	Clock     clock.Clock

	mu      sync.Mutex
	keys    map[string]crypto.PublicKey
	fetched time.Time
	tried   time.Time
}

func New(config Config) (*Client, error) {
	parsed, err := url.Parse(strings.TrimRight(config.URL, "/"))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Path != "" ||
		(parsed.Scheme != "https" && !(parsed.Scheme == "http" && (parsed.Hostname() == "127.0.0.1" || parsed.Hostname() == "localhost"))) {
		return nil, errors.New("SUPABASE_URL must be the project https URL")
	}
	base := parsed.Scheme + "://" + parsed.Host
	return &Client{
		base: base, issuer: base + "/auth/v1", secretKey: config.SecretKey, jwtSecret: []byte(config.JWTSecret),
		HTTP: &http.Client{Timeout: 10 * time.Second}, Clock: clock.Real{},
	}, nil
}

// URL is the project URL (used to tell the browser which project to talk to).
func (c *Client) URL() string { return c.base }

// CanAdminister reports whether invites and recovery e-mails can be sent.
func (c *Client) CanAdminister() bool { return c.secretKey != "" }

type header struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
}

type payload struct {
	Sub          string          `json:"sub"`
	Iss          string          `json:"iss"`
	Aud          json.RawMessage `json:"aud"`
	Exp          json.Number     `json:"exp"`
	Role         string          `json:"role"`
	Email        string          `json:"email"`
	UserMetadata map[string]any  `json:"user_metadata"`
}

// Verify checks signature, issuer, audience, role and expiry.
func (c *Client) Verify(ctx context.Context, token string) (Claims, error) {
	if len(token) > maxTokenBytes {
		return Claims{}, ErrInvalidToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return Claims{}, ErrInvalidToken
	}
	var h header
	if err := decodeSegment(parts[0], &h); err != nil {
		return Claims{}, ErrInvalidToken
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	signed := []byte(parts[0] + "." + parts[1])
	if err := c.checkSignature(ctx, h, signed, signature); err != nil {
		return Claims{}, err
	}
	var p payload
	decoder := json.NewDecoder(bytes.NewReader(mustSegment(parts[1])))
	decoder.UseNumber()
	if err := decoder.Decode(&p); err != nil {
		return Claims{}, ErrInvalidToken
	}
	exp, err := p.Exp.Int64()
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	expires := time.Unix(exp, 0).UTC()
	now := c.Clock.Now().UTC()
	if !now.Before(expires.Add(leeway)) || p.Iss != c.issuer || p.Role != "authenticated" ||
		!audience(p.Aud, "authenticated") || !uuidPattern.MatchString(p.Sub) {
		return Claims{}, ErrInvalidToken
	}
	verified, _ := p.UserMetadata["email_verified"].(bool)
	return Claims{Subject: p.Sub, Email: strings.ToLower(strings.TrimSpace(p.Email)), EmailVerified: verified,
		Metadata: p.UserMetadata, ExpiresAt: expires}, nil
}

func mustSegment(segment string) []byte {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return nil
	}
	return raw
}

func decodeSegment(segment string, target any) error {
	raw, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, target)
}

func audience(raw json.RawMessage, want string) bool {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return single == want
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		for _, item := range many {
			if item == want {
				return true
			}
		}
	}
	return false
}

func (c *Client) checkSignature(ctx context.Context, h header, signed, signature []byte) error {
	switch h.Alg {
	case "HS256":
		if len(c.jwtSecret) == 0 {
			return ErrInvalidToken
		}
		mac := hmac.New(sha256.New, c.jwtSecret)
		mac.Write(signed)
		if !hmac.Equal(mac.Sum(nil), signature) {
			return ErrInvalidToken
		}
		return nil
	case "ES256", "RS256":
		key, err := c.key(ctx, h.Kid)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(signed)
		switch typed := key.(type) {
		case *ecdsa.PublicKey:
			if h.Alg != "ES256" || len(signature) != 64 {
				return ErrInvalidToken
			}
			r, s := new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])
			if !ecdsa.Verify(typed, digest[:], r, s) {
				return ErrInvalidToken
			}
			return nil
		case *rsa.PublicKey:
			if h.Alg != "RS256" || rsa.VerifyPKCS1v15(typed, crypto.SHA256, digest[:], signature) != nil {
				return ErrInvalidToken
			}
			return nil
		}
	}
	return ErrInvalidToken
}

// key returns the signing key by id, refreshing the JWKS when it is stale or
// the id is unknown (key rotation), at most once per backoff period.
func (c *Client) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	if kid == "" {
		return nil, ErrInvalidToken
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.Clock.Now()
	key, known := c.keys[kid]
	if known && now.Sub(c.fetched) < keysLifetime {
		return key, nil
	}
	if now.Sub(c.tried) < refetchBackoff && c.keys != nil {
		if known {
			return key, nil
		}
		return nil, ErrInvalidToken
	}
	c.tried = now
	keys, err := c.fetchKeys(ctx)
	if err != nil {
		if known {
			return key, nil
		}
		return nil, ErrUnavailable
	}
	c.keys, c.fetched = keys, now
	if key, ok := keys[kid]; ok {
		return key, nil
	}
	return nil, ErrInvalidToken
}

type jwk struct {
	Kid string `json:"kid"`
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
	N   string `json:"n"`
	E   string `json:"e"`
}

func (c *Client) fetchKeys(ctx context.Context) (map[string]crypto.PublicKey, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.issuer+"/.well-known/jwks.json", nil)
	if err != nil {
		return nil, err
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jwks status %d", response.StatusCode)
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&set); err != nil {
		return nil, err
	}
	keys := map[string]crypto.PublicKey{}
	for _, item := range set.Keys {
		if key := item.public(); key != nil && item.Kid != "" {
			keys[item.Kid] = key
		}
	}
	return keys, nil
}

func (k jwk) public() crypto.PublicKey {
	decode := func(value string) []byte {
		raw, err := base64.RawURLEncoding.DecodeString(value)
		if err != nil {
			return nil
		}
		return raw
	}
	switch {
	case k.Kty == "EC" && k.Crv == "P-256":
		x, y := decode(k.X), decode(k.Y)
		if len(x) != 32 || len(y) != 32 {
			return nil
		}
		key := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		if !key.Curve.IsOnCurve(key.X, key.Y) {
			return nil
		}
		return key
	case k.Kty == "RSA":
		n, e := decode(k.N), decode(k.E)
		if len(n) < 256 || len(e) == 0 || len(e) > 4 {
			return nil
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	return nil
}

// Invite sends the Supabase invitation e-mail; the person sets a password at redirectTo.
func (c *Client) Invite(ctx context.Context, email, name, redirectTo string) error {
	return c.admin(ctx, "/invite?redirect_to="+url.QueryEscape(redirectTo), map[string]any{"email": email, "data": map[string]any{"name": name}})
}

// Recover sends the "reset your password" e-mail.
func (c *Client) Recover(ctx context.Context, email, redirectTo string) error {
	return c.admin(ctx, "/recover?redirect_to="+url.QueryEscape(redirectTo), map[string]any{"email": email})
}

func (c *Client) admin(ctx context.Context, path string, body any) error {
	if c.secretKey == "" {
		return ErrUnavailable
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.issuer+path, bytes.NewReader(encoded))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("apikey", c.secretKey)
	if strings.Count(c.secretKey, ".") == 2 { // legacy service_role JWT
		request.Header.Set("Authorization", "Bearer "+c.secretKey)
	}
	response, err := c.HTTP.Do(request)
	if err != nil {
		return ErrUnavailable
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1<<16))
	if response.StatusCode == http.StatusUnprocessableEntity {
		return ErrAlreadyRegistered
	}
	if response.StatusCode/100 != 2 {
		return fmt.Errorf("%w: status %d", ErrUnavailable, response.StatusCode)
	}
	return nil
}

// ErrAlreadyRegistered: the e-mail already has a Supabase user (invite not needed).
var ErrAlreadyRegistered = errors.New("supabase user already registered")

package identity

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

// Sessions have an absolute, non-sliding lifetime. Login gates count failed
// attempts in fixed windows independently per normalized login and client IP.
// Each attempt is reserved before the password check (so concurrent guesses
// cannot overshoot the limit) and refunded when the password is right: people
// logging in correctly never lock themselves or their colleagues out.
const (
	SessionCookieName  = "organizagenda_session"
	SessionLifetime    = 12 * time.Hour
	LoginAttemptWindow = 15 * time.Minute
	LoginAttemptLimit  = 5
	IPAttemptLimit     = 20
)

var (
	ErrUnauthenticated        = errors.New("authentication required")
	ErrRateLimited            = errors.New("too many login attempts")
	ErrSessionUnavailable     = errors.New("session service unavailable")
	ErrInvalidOrigin          = errors.New("invalid request origin")
	ErrCSRF                   = errors.New("invalid csrf token")
	ErrPasswordChangeRequired = errors.New("password change required")
)

// Session contains the safe cache identity, never the opaque cookie. Only an
// authenticated /me response should serialize the populated CSRFToken.
type Session struct {
	ID        string    `json:"id"`
	Account   Account   `json:"account"`
	ExpiresAt time.Time `json:"expires_at"`
	CSRFToken string    `json:"csrf_token"`
}

type SessionConfig struct {
	Origin string
	// AllowInsecureHTTP is only for explicitly configured local development/tests.
	AllowInsecureHTTP bool
}

type Sessions struct {
	DB     *store.Store
	Clock  clock.Clock
	config SessionConfig
}

func NewSessions(db *store.Store, source clock.Clock, config SessionConfig) (*Sessions, error) {
	origin, err := url.Parse(config.Origin)
	if err != nil || origin.Host == "" || origin.User != nil || origin.Path != "" ||
		origin.RawQuery != "" || origin.Fragment != "" || origin.RawPath != "" ||
		(origin.Scheme != "https" && origin.Scheme != "http") {
		return nil, ErrInvalidOrigin
	}
	if config.AllowInsecureHTTP {
		host := origin.Hostname()
		ip, _ := netip.ParseAddr(host)
		if host != "localhost" && !ip.IsLoopback() {
			return nil, ErrInvalidOrigin
		}
	} else if origin.Scheme != "https" {
		return nil, ErrInvalidOrigin
	}
	if db == nil || db.Pool == nil {
		return nil, ErrSessionUnavailable
	}
	if source == nil {
		source = clock.Real{}
	}
	return &Sessions{DB: db, Clock: source, config: config}, nil
}

// Login receives a trusted socket peer IP, never a forwarded header. Attempts
// include successes so repeated valid logins cannot bypass the persistent gate.
func (s *Sessions) Login(ctx context.Context, login, password, remoteIP, requestID string) (Session, *http.Cookie, error) {
	ip, err := netip.ParseAddr(remoteIP)
	if err != nil {
		return Session{}, nil, ErrInvalidInput
	}
	login = NormalizeLogin(login)
	now := s.Clock.Now().UTC()
	if err := s.reserveAttempt(ctx, login, ip.Unmap().String(), now); err != nil {
		return Session{}, nil, err
	}
	var id, encoded string
	var version int64
	err = s.DB.Pool.QueryRow(ctx, `SELECT id::text, password_hash, credential_version FROM accounts WHERE login=$1`, login).Scan(&id, &encoded, &version)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Session{}, nil, ErrSessionUnavailable
	}
	found := err == nil
	if !found {
		// Fixed valid encoding uses exactly the real Argon2id parameters and cost.
		encoded = hashPrefix + "AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	}
	valid, verifyErr := VerifyPassword(encoded, password)
	if verifyErr != nil {
		return Session{}, nil, ErrSessionUnavailable
	}
	if !found || !valid {
		return Session{}, nil, ErrCredentials
	}
	s.refundAttempt(ctx, login, ip.Unmap().String(), now)
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Session{}, nil, ErrSessionUnavailable
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	digest := sha256.Sum256([]byte(token))
	session := Session{ID: httpapi.NewID(), ExpiresAt: now.Add(SessionLifetime)}
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		account, err := scanAccount(tx.QueryRow(ctx, `SELECT `+accountColumns+` FROM accounts WHERE id=$1 FOR SHARE`, id))
		if err != nil {
			return nil, err
		}
		if !account.Active || account.CredentialVersion != version {
			return nil, ErrCredentials
		}
		session.Account = account
		_, err = tx.Exec(ctx, `INSERT INTO sessions(id, account_id, token_hash, credential_version, created_at, expires_at)
			VALUES ($1,$2,$3,$4,$5,$6)`, session.ID, id, digest[:], version, now, session.ExpiresAt)
		return []store.AuditEvent{sessionEvent(session, requestID, "session.created")}, err
	})
	if err != nil {
		if errors.Is(err, ErrCredentials) {
			return Session{}, nil, ErrCredentials
		}
		return Session{}, nil, ErrSessionUnavailable
	}
	return session, s.cookie(token, session.ExpiresAt, int(SessionLifetime.Seconds())), nil
}

func (s *Sessions) reserveAttempt(ctx context.Context, login, ip string, now time.Time) error {
	tx, err := s.DB.Pool.Begin(ctx)
	if err != nil {
		return ErrSessionUnavailable
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	}()
	limited := false
	for _, bucket := range []struct {
		scope, key string
		limit      int
	}{{"login", login, LoginAttemptLimit}, {"ip", ip, IPAttemptLimit}} {
		key := sha256.Sum256([]byte(bucket.key))
		var attempts int
		err := tx.QueryRow(ctx, `INSERT INTO login_attempts(scope,key_hash,window_start,attempts) VALUES ($1,$2,$3,1)
			ON CONFLICT (scope,key_hash) DO UPDATE SET
				window_start=CASE WHEN login_attempts.window_start <= $4 THEN $3 ELSE login_attempts.window_start END,
				attempts=CASE WHEN login_attempts.window_start <= $4 THEN 1 ELSE LEAST(login_attempts.attempts+1, 1000000) END
			RETURNING attempts`, bucket.scope, key[:], now, now.Add(-LoginAttemptWindow)).Scan(&attempts)
		if err != nil {
			return ErrSessionUnavailable
		}
		limited = limited || attempts > bucket.limit
	}
	if err := tx.Commit(ctx); err != nil {
		return ErrSessionUnavailable
	}
	if limited {
		return ErrRateLimited
	}
	return nil
}

// refundAttempt desfaz a reserva de um login certo: zera o contador da conta
// (erros antigos não se somam aos próximos) e devolve a tentativa ao IP.
func (s *Sessions) refundAttempt(ctx context.Context, login, ip string, now time.Time) {
	loginKey := sha256.Sum256([]byte(login))
	ipKey := sha256.Sum256([]byte(ip))
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.DB.Pool.Exec(cleanup, `DELETE FROM login_attempts WHERE scope='login' AND key_hash=$1`, loginKey[:]); err != nil {
		slog.WarnContext(ctx, "login attempt refund failed", "error", err)
	}
	// attempts > 0 é regra do banco: a última tentativa devolvida apaga a linha.
	if _, err := s.DB.Pool.Exec(cleanup, `WITH gone AS (
			DELETE FROM login_attempts WHERE scope='ip' AND key_hash=$1 AND window_start > $2 AND attempts <= 1 RETURNING 1)
		UPDATE login_attempts SET attempts=attempts-1
		WHERE scope='ip' AND key_hash=$1 AND window_start > $2 AND attempts > 1`, ipKey[:], now.Add(-LoginAttemptWindow)); err != nil {
		slog.WarnContext(ctx, "login attempt refund failed", "error", err)
	}
}

func validSessionToken(token string) bool {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(raw) == 32 && len(token) == 43
}

func (s *Sessions) Authenticate(ctx context.Context, token string) (Session, error) {
	if !validSessionToken(token) {
		return Session{}, ErrUnauthenticated
	}
	digest := sha256.Sum256([]byte(token))
	var session Session
	err := s.DB.Pool.QueryRow(ctx, `SELECT s.id::text, s.expires_at, a.id::text, a.name, a.login,
		a.active, a.administrator, a.password_change_required, a.version, a.credential_version
		FROM sessions s JOIN accounts a ON a.id=s.account_id
		WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND s.expires_at>$2
		AND a.active AND a.credential_version=s.credential_version`, digest[:], s.Clock.Now().UTC()).Scan(
		&session.ID, &session.ExpiresAt, &session.Account.ID, &session.Account.Name, &session.Account.Login,
		&session.Account.Active, &session.Account.Administrator, &session.Account.PasswordChangeRequired,
		&session.Account.Version, &session.Account.CredentialVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrUnauthenticated
	}
	if err != nil {
		return Session{}, ErrSessionUnavailable
	}
	session.CSRFToken = csrfToken(token)
	return session, nil
}

func sessionEvent(session Session, requestID, action string) store.AuditEvent {
	return store.AuditEvent{ActorID: session.Account.ID, Origin: store.OriginAccount,
		ResourceType: "session", ResourceID: session.ID, Action: action, RequestID: requestID}
}

func (s *Sessions) Logout(ctx context.Context, token, requestID string) error {
	session, err := s.Authenticate(ctx, token)
	if err != nil {
		return err
	}
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := LockAccounts(ctx, tx, session.Account.ID); err != nil {
			return nil, err
		}
		_, err := tx.Exec(ctx, `UPDATE sessions SET revoked_at=COALESCE(revoked_at,$2) WHERE id=$1`, session.ID, s.Clock.Now().UTC())
		return []store.AuditEvent{sessionEvent(session, requestID, "session.revoked")}, err
	})
	if err != nil {
		return ErrSessionUnavailable
	}
	return nil
}

func csrfToken(token string) string {
	mac := hmac.New(sha256.New, []byte(token))
	_, _ = mac.Write([]byte("csrf-v1"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Sessions) cookie(token string, expires time.Time, maxAge int) *http.Cookie {
	return &http.Cookie{Name: SessionCookieName, Value: token, Path: "/", HttpOnly: true,
		Secure: !s.config.AllowInsecureHTTP, SameSite: http.SameSiteLaxMode, Expires: expires, MaxAge: maxAge}
}

func (s *Sessions) ClearCookie() *http.Cookie {
	return s.cookie("", time.Unix(1, 0).UTC(), -1)
}

var trustedProxies atomic.Pointer[[]netip.Prefix]

// TrustProxies define quais pares de conexão são o nosso proxy (o Nginx do
// deploy). Só deles o cabeçalho X-Real-IP é aceito, e o Nginx sempre o
// sobrescreve com o endereço que ele próprio viu, então a cliente não o forja.
// Lista vazia: nenhum proxy é confiável e vale o endereço da conexão.
func TrustProxies(prefixes []netip.Prefix) {
	copied := append([]netip.Prefix(nil), prefixes...)
	trustedProxies.Store(&copied)
}

// ParseTrustedProxies lê "172.30.80.0/24, 10.0.0.5" (CIDRs ou IPs isolados).
func ParseTrustedProxies(value string) ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(part); err == nil {
			prefixes = append(prefixes, prefix.Masked())
			continue
		}
		ip, err := netip.ParseAddr(part)
		if err != nil {
			return nil, ErrInvalidInput
		}
		prefixes = append(prefixes, netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen()))
	}
	return prefixes, nil
}

// RemoteIP devolve o IP da cliente. Forwarded e X-Forwarded-For são sempre
// ignorados; X-Real-IP só vale quando a conexão vem de um proxy confiável.
func RemoteIP(r *http.Request) (string, error) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "", ErrInvalidInput
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return "", ErrInvalidInput
	}
	peer = peer.Unmap()
	if trusted := trustedProxies.Load(); trusted != nil {
		for _, prefix := range *trusted {
			if !prefix.Contains(peer) {
				continue
			}
			values := r.Header.Values("X-Real-IP")
			if len(values) != 1 {
				return "", ErrInvalidInput
			}
			client, err := netip.ParseAddr(strings.TrimSpace(values[0]))
			if err != nil {
				return "", ErrInvalidInput
			}
			return client.Unmap().String(), nil
		}
	}
	return peer.String(), nil
}

func (s *Sessions) CheckOrigin(r *http.Request) error {
	values := r.Header.Values("Origin")
	if len(values) != 1 || !s.originAllowed(values[0]) {
		return ErrInvalidOrigin
	}
	return nil
}

// originAllowed keeps production origins exact. Local insecure HTTP may also
// accept the other loopback host on the same port, so opening the dev app as
// localhost or 127.0.0.1 does not fail CSRF origin checks.
func (s *Sessions) originAllowed(origin string) bool {
	if origin == s.config.Origin {
		return true
	}
	if !s.config.AllowInsecureHTTP {
		return false
	}
	configured, err := url.Parse(s.config.Origin)
	if err != nil {
		return false
	}
	candidate, err := url.Parse(origin)
	if err != nil || candidate.User != nil || candidate.Path != "" || candidate.RawQuery != "" || candidate.Fragment != "" || candidate.RawPath != "" {
		return false
	}
	if configured.Scheme != "http" || candidate.Scheme != "http" || configured.Port() != candidate.Port() {
		return false
	}
	return loopbackHost(configured.Hostname()) && loopbackHost(candidate.Hostname())
}

func loopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

func (s *Sessions) AuthenticateRequest(r *http.Request) (Session, error) {
	cookies := r.CookiesNamed(SessionCookieName)
	if len(cookies) != 1 {
		return Session{}, ErrUnauthenticated
	}
	return s.Authenticate(r.Context(), cookies[0].Value)
}

func (s *Sessions) CheckMutation(r *http.Request, session Session) error {
	if err := s.CheckOrigin(r); err != nil {
		return err
	}
	values := r.Header.Values("X-CSRF-Token")
	if len(values) != 1 || session.CSRFToken == "" || !hmac.Equal([]byte(values[0]), []byte(session.CSRFToken)) {
		return ErrCSRF
	}
	return nil
}

// RequireOperational must guard every route except identification, password
// change and logout when a newly provisioned credential is still pending.
func (session Session) RequireOperational() error {
	if !httpapi.ValidID(session.ID) || !session.Account.Active {
		return ErrUnauthenticated
	}
	if session.Account.PasswordChangeRequired {
		return ErrPasswordChangeRequired
	}
	return nil
}

// SessionProblem exposes stable public mappings without database error details.
func SessionProblem(err error) (int, string) {
	switch {
	case errors.Is(err, ErrCredentials):
		return http.StatusUnauthorized, "invalid_credentials"
	case errors.Is(err, ErrUnauthenticated):
		return http.StatusUnauthorized, "unauthenticated"
	case errors.Is(err, ErrRateLimited):
		return http.StatusTooManyRequests, "rate_limited"
	case errors.Is(err, ErrInvalidOrigin), errors.Is(err, ErrCSRF):
		return http.StatusForbidden, "invalid_request_origin_or_csrf"
	case errors.Is(err, ErrPasswordChangeRequired):
		return http.StatusForbidden, "password_change_required"
	case errors.Is(err, ErrInvalidInput):
		return http.StatusUnprocessableEntity, "invalid_input"
	default:
		return http.StatusInternalServerError, "internal_error"
	}
}

// LoginRequest performs origin validation before any credential processing.
func (s *Sessions) LoginRequest(r *http.Request, login, password string) (Session, *http.Cookie, error) {
	if err := s.CheckOrigin(r); err != nil {
		return Session{}, nil, err
	}
	ip, err := RemoteIP(r)
	if err != nil {
		return Session{}, nil, err
	}
	return s.Login(r.Context(), login, password, ip, httpapi.RequestID(r.Context()))
}

func (s *Sessions) LogoutRequest(r *http.Request) error {
	session, err := s.AuthenticateRequest(r)
	if err != nil {
		return err
	}
	if err := s.CheckMutation(r, session); err != nil {
		return err
	}
	cookie, _ := r.Cookie(SessionCookieName)
	return s.Logout(r.Context(), cookie.Value, httpapi.RequestID(r.Context()))
}

// OpenSession abre uma sessão, dentro da transação, para uma conta cuja identidade
// já foi provada fora daqui (o Supabase Auth). A conta precisa estar ativa.
func (s *Sessions) OpenSession(ctx context.Context, tx pgx.Tx, accountID, requestID string) (Session, *http.Cookie, store.AuditEvent, error) {
	account, err := scanAccount(tx.QueryRow(ctx, `SELECT `+accountColumns+` FROM accounts WHERE id=$1 FOR SHARE`, accountID))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !account.Active) {
		return Session{}, nil, store.AuditEvent{}, ErrCredentials
	}
	if err != nil {
		return Session{}, nil, store.AuditEvent{}, err
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Session{}, nil, store.AuditEvent{}, ErrSessionUnavailable
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	digest := sha256.Sum256([]byte(token))
	now := s.Clock.Now().UTC()
	session := Session{ID: httpapi.NewID(), Account: account, ExpiresAt: now.Add(SessionLifetime)}
	if _, err := tx.Exec(ctx, `INSERT INTO sessions(id, account_id, token_hash, credential_version, created_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6)`, session.ID, account.ID, digest[:], account.CredentialVersion, now, session.ExpiresAt); err != nil {
		return Session{}, nil, store.AuditEvent{}, err
	}
	return session, s.cookie(token, session.ExpiresAt, int(SessionLifetime.Seconds())), sessionEvent(session, requestID, "session.created"), nil
}

// UnusablePasswordHash é gravado em contas que entram só pelo Supabase: um hash
// válido de uma senha aleatória que ninguém conhece.
func UnusablePasswordHash() (string, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	return HashPassword(base64.RawURLEncoding.EncodeToString(random[:]))
}

// Origin é a origem pública do app (usada nos links dos e-mails de acesso).
func (s *Sessions) Origin() string { return strings.TrimRight(s.config.Origin, "/") }

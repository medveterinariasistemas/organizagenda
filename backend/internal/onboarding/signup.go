// Package onboarding cuida de quem chega sozinho: cadastro self-service da dona
// (com o primeiro negócio) ou da organizadora, e o convite/contratação entre elas.
package onboarding

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"organizagenda/internal/business"
	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
)

var (
	ErrInvalidInput    = errors.New("invalid onboarding input")
	ErrDuplicateLogin  = errors.New("login already in use")
	ErrRateLimited     = errors.New("too many sign-ups")
	ErrNotFound        = errors.New("onboarding resource not found")
	ErrStateConflict   = errors.New("invitation is no longer pending")
	ErrVersionConflict = errors.New("record changed")
	ErrAlreadyMember   = errors.New("organizer already works for this business")
)

const (
	SignupWindow    = time.Hour
	SignupsPerIP    = 5
	DefaultTimezone = "America/Sao_Paulo"
)

type Service struct {
	DB    *store.Store
	Clock clock.Clock
}

type SignupInput struct {
	Kind         string `json:"kind"` // owner | organizer
	Name         string `json:"name"`
	Login        string `json:"login"`
	Password     string `json:"password"`
	BusinessName string `json:"business_name"`
	Timezone     string `json:"timezone"`
	AcceptTerms  bool   `json:"accept_terms"`
}

type SignupResult struct {
	AccountID  string `json:"account_id"`
	BusinessID string `json:"business_id,omitempty"`
}

func (s *Service) now() time.Time {
	if s.Clock == nil {
		return time.Now().UTC()
	}
	return s.Clock.Now().UTC()
}

// Signup cria a conta já ativa (a própria pessoa escolheu a senha) e, para a
// dona, o primeiro negócio com ela como responsável. Limitado por IP.
func (s *Service) Signup(ctx context.Context, ip, requestID string, input SignupInput) (SignupResult, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Login = identity.NormalizeLogin(input.Login)
	input.BusinessName = strings.TrimSpace(input.BusinessName)
	if input.Timezone == "" {
		input.Timezone = DefaultTimezone
	}
	if (input.Kind != "owner" && input.Kind != "organizer") || !input.AcceptTerms || !identity.ValidAccountInput(input.Name, input.Login) ||
		!identity.ValidPassword(input.Password) {
		return SignupResult{}, ErrInvalidInput
	}
	if input.Kind == "owner" && (!business.ValidName(input.BusinessName) || !business.ValidTimezone(input.Timezone)) {
		return SignupResult{}, ErrInvalidInput
	}
	if err := s.limit(ctx, ip); err != nil {
		return SignupResult{}, err
	}
	hash, err := identity.HashPassword(input.Password)
	if err != nil {
		return SignupResult{}, ErrInvalidInput
	}
	var result SignupResult
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		var events []store.AuditEvent
		var err error
		result, events, err = createSignup(ctx, tx, input, hash, "", requestID)
		return events, err
	})
	return result, err
}

// createSignup grava a conta (e, para a dona, o negócio e o vínculo de responsável).
func createSignup(ctx context.Context, tx pgx.Tx, input SignupInput, hash, authUserID, requestID string) (SignupResult, []store.AuditEvent, error) {
	result := SignupResult{AccountID: httpapi.NewID()}
	var version int64
	var auth any
	if authUserID != "" {
		auth = authUserID
	}
	err := tx.QueryRow(ctx, `INSERT INTO accounts(id,name,login,password_hash,password_change_required,signed_up_as,auth_user_id)
		VALUES($1,$2,$3,$4,false,$5,$6) RETURNING version`, result.AccountID, input.Name, input.Login, hash, input.Kind, auth).Scan(&version)
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) && postgres.Code == "23505" {
		return SignupResult{}, nil, ErrDuplicateLogin
	}
	if err != nil {
		return SignupResult{}, nil, err
	}
	events := []store.AuditEvent{{ActorID: result.AccountID, Origin: store.OriginPublic, ResourceType: "account",
		ResourceID: result.AccountID, Action: "account.signed_up", Version: &version, RequestID: requestID}}
	if input.Kind == "owner" {
		result.BusinessID = httpapi.NewID()
		if _, err := tx.Exec(ctx, `INSERT INTO businesses(id,name,timezone) VALUES($1,$2,$3)`, result.BusinessID, input.BusinessName, input.Timezone); err != nil {
			return SignupResult{}, nil, err
		}
		membership := httpapi.NewID()
		if _, err := tx.Exec(ctx, `INSERT INTO business_memberships(id,business_id,account_id,role) VALUES($1,$2,$3,'owner')`,
			membership, result.BusinessID, result.AccountID); err != nil {
			return SignupResult{}, nil, err
		}
		one := int64(1)
		events = append(events,
			store.AuditEvent{ActorID: result.AccountID, Origin: store.OriginPublic, BusinessID: result.BusinessID, ResourceType: "business",
				ResourceID: result.BusinessID, Action: "business.signed_up", Version: &one, RequestID: requestID},
			store.AuditEvent{ActorID: result.AccountID, Origin: store.OriginPublic, BusinessID: result.BusinessID, ResourceType: "membership",
				ResourceID: membership, Action: "membership.assigned", Version: &one, RequestID: requestID})
	}
	return result, events, nil
}

func (s *Service) limit(ctx context.Context, ip string) error {
	key := sha256.Sum256([]byte("signup:" + ip))
	now := s.now()
	var attempts int
	if err := s.DB.Pool.QueryRow(ctx, `INSERT INTO login_attempts(scope,key_hash,window_start,attempts) VALUES ('signup',$1,$2,1)
		ON CONFLICT (scope,key_hash) DO UPDATE SET
			window_start=CASE WHEN login_attempts.window_start <= $3 THEN $2 ELSE login_attempts.window_start END,
			attempts=CASE WHEN login_attempts.window_start <= $3 THEN 1 ELSE LEAST(login_attempts.attempts+1, 1000000) END
		RETURNING attempts`, key[:], now, now.Add(-SignupWindow)).Scan(&attempts); err != nil {
		return err
	}
	if attempts > SignupsPerIP {
		return ErrRateLimited
	}
	return nil
}

package onboarding

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
)

var (
	// ErrAccountNotFound: a pessoa provou quem é no Supabase, mas não tem conta
	// aqui (não se cadastrou pelo app nem foi convidada pela administração).
	ErrAccountNotFound = errors.New("no account for this identity")
	// ErrEmailNotConfirmed: e-mail ainda não confirmado; não dá para vincular nem criar conta.
	ErrEmailNotConfirmed = errors.New("email not confirmed")
)

// ExternalIdentity é o que o Supabase Auth garantiu sobre a pessoa.
type ExternalIdentity struct {
	Subject       string
	Email         string
	EmailVerified bool
	// Signup vem dos metadados gravados no cadastro pelo app (sem senha: quem guarda a senha é o Supabase).
	Signup *SignupInput
}

// SignupFromMetadata lê o cadastro que o app grava em user_metadata.signup.
func SignupFromMetadata(metadata map[string]any) *SignupInput {
	raw, ok := metadata["signup"].(map[string]any)
	if !ok {
		return nil
	}
	text := func(key string) string { value, _ := raw[key].(string); return strings.TrimSpace(value) }
	accept, _ := raw["accept_terms"].(bool)
	return &SignupInput{Kind: text("kind"), Name: text("name"), BusinessName: text("business_name"), Timezone: text("timezone"), AcceptTerms: accept}
}

// ExternalLogin abre a sessão do app para quem entrou pelo Supabase:
//  1. conta já vinculada ao usuário do Supabase;
//  2. senão, conta existente com o mesmo e-mail como login (criada pela administração
//     ou antes da migração) é vinculada — só com e-mail confirmado;
//  3. senão, o cadastro feito pelo app (metadados) cria a conta e, para a dona, o negócio.
func (s *Service) ExternalLogin(ctx context.Context, sessions *identity.Sessions, who ExternalIdentity, requestID string) (identity.Session, *http.Cookie, error) {
	email := identity.NormalizeLogin(who.Email)
	var session identity.Session
	var cookie *http.Cookie
	err := s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		var events []store.AuditEvent
		var accountID string
		err := tx.QueryRow(ctx, `SELECT id::text FROM accounts WHERE auth_user_id=$1`, who.Subject).Scan(&accountID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if accountID == "" {
			if !who.EmailVerified || email == "" {
				return nil, ErrEmailNotConfirmed
			}
			var linked *string
			var version int64
			err := tx.QueryRow(ctx, `SELECT id::text, auth_user_id::text, version FROM accounts WHERE login=$1 FOR UPDATE`, email).Scan(&accountID, &linked, &version)
			switch {
			case err == nil && linked != nil:
				// O e-mail já pertence a outro usuário do Supabase: nunca troca o vínculo sozinho.
				return nil, identity.ErrCredentials
			case err == nil:
				if err := tx.QueryRow(ctx, `UPDATE accounts SET auth_user_id=$1, version=version+1 WHERE id=$2 RETURNING version`,
					who.Subject, accountID).Scan(&version); err != nil {
					return nil, err
				}
				events = append(events, store.AuditEvent{ActorID: accountID, Origin: store.OriginPublic, ResourceType: "account",
					ResourceID: accountID, Action: "account.auth_linked", Version: &version, RequestID: requestID})
			case errors.Is(err, pgx.ErrNoRows):
				input := who.Signup
				if input == nil {
					return nil, ErrAccountNotFound
				}
				input.Login = email
				if input.Timezone == "" {
					input.Timezone = DefaultTimezone
				}
				if (input.Kind != "owner" && input.Kind != "organizer") || !input.AcceptTerms || !identity.ValidAccountInput(input.Name, input.Login) ||
					(input.Kind == "owner" && (!business.ValidName(input.BusinessName) || !business.ValidTimezone(input.Timezone))) {
					return nil, ErrInvalidInput
				}
				hash, err := identity.UnusablePasswordHash()
				if err != nil {
					return nil, err
				}
				result, created, err := createSignup(ctx, tx, *input, hash, who.Subject, requestID)
				if err != nil {
					return nil, err
				}
				accountID = result.AccountID
				events = append(events, created...)
			default:
				return nil, err
			}
		}
		// A senha é do Supabase: a "troca obrigatória" da senha provisória não se aplica.
		if _, err := tx.Exec(ctx, `UPDATE accounts SET password_change_required=false WHERE id=$1 AND password_change_required`, accountID); err != nil {
			return nil, err
		}
		opened, issued, event, err := sessions.OpenSession(ctx, tx, accountID, requestID)
		if err != nil {
			return nil, err
		}
		session, cookie = opened, issued
		return append(events, event), nil
	})
	if err != nil {
		return identity.Session{}, nil, err
	}
	return session, cookie, nil
}

package identity

import (
	"context"
	"crypto/rand"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

var (
	ErrInvalidInput        = errors.New("invalid account input")
	ErrForbidden           = errors.New("operation forbidden")
	ErrCredentials         = errors.New("invalid credentials")
	ErrDuplicateLogin      = errors.New("login already in use")
	ErrNotFound            = errors.New("account not found")
	ErrVersionConflict     = errors.New("record changed")
	ErrAlreadyBootstrapped = errors.New("administrator bootstrap already completed")
	loginPattern           = regexp.MustCompile(`^[a-z0-9][a-z0-9._@+-]{2,253}$`)
)

type Account struct {
	ID                     string `json:"id"`
	Name                   string `json:"name"`
	Login                  string `json:"login"`
	Active                 bool   `json:"active"`
	Administrator          bool   `json:"administrator"`
	PasswordChangeRequired bool   `json:"password_change_required"`
	Version                int64  `json:"version"`
	CredentialVersion      int64  `json:"-"`
}

type AccountInput struct {
	Name          string `json:"name"`
	Login         string `json:"login"`
	Administrator bool   `json:"administrator"`
}

type InitialCredential struct {
	Account         Account `json:"account"`
	InitialPassword string  `json:"initial_password"`
}

type Service struct {
	DB *store.Store
}

func NormalizeLogin(login string) string { return strings.ToLower(strings.TrimSpace(login)) }

func validName(name string) bool {
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) == 0 || utf8.RuneCountInString(name) > 160 {
		return false
	}
	for _, character := range name {
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

const accountColumns = `id::text, name, login, active, administrator, password_change_required, version, credential_version`

func scanAccount(row pgx.Row) (Account, error) {
	var account Account
	err := row.Scan(&account.ID, &account.Name, &account.Login, &account.Active, &account.Administrator,
		&account.PasswordChangeRequired, &account.Version, &account.CredentialVersion)
	return account, err
}

func insertAccount(ctx context.Context, tx pgx.Tx, input AccountInput, hash string) (Account, error) {
	account, err := scanAccount(tx.QueryRow(ctx, `
		INSERT INTO accounts(id, name, login, administrator, password_hash) VALUES ($1,$2,$3,$4,$5)
		RETURNING `+accountColumns, httpapi.NewID(), input.Name, input.Login, input.Administrator, hash))
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) && postgres.Code == "23505" {
		return Account{}, ErrDuplicateLogin
	}
	return account, err
}

func accountEvent(actorID, requestID string, account Account, action string) store.AuditEvent {
	return store.AuditEvent{
		ActorID: actorID, Origin: store.OriginAccount, ResourceType: "account", ResourceID: account.ID,
		Action: action, Version: &account.Version, RequestID: requestID,
	}
}

func RequireAdmin(ctx context.Context, tx pgx.Tx, actorID string) error {
	if !httpapi.ValidID(actorID) {
		return ErrForbidden
	}
	var allowed bool
	err := tx.QueryRow(ctx, `SELECT active AND administrator AND NOT password_change_required FROM accounts WHERE id=$1 FOR SHARE`, actorID).Scan(&allowed)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !allowed) {
		return ErrForbidden
	}
	return err
}

func LockAccounts(ctx context.Context, tx pgx.Tx, ids ...string) error {
	for _, id := range ids {
		if !httpapi.ValidID(id) {
			return ErrInvalidInput
		}
	}
	rows, err := tx.Query(ctx, `SELECT id FROM accounts WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE`, ids)
	if err != nil {
		return err
	}
	_, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return err
}

func normalizeInput(input AccountInput) (AccountInput, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Login = NormalizeLogin(input.Login)
	if !validName(input.Name) || !loginPattern.MatchString(input.Login) {
		return AccountInput{}, ErrInvalidInput
	}
	return input, nil
}

func (s *Service) Bootstrap(ctx context.Context, name, login, password string) (Account, error) {
	input, err := normalizeInput(AccountInput{Name: name, Login: login, Administrator: true})
	if err != nil {
		return Account{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return Account{}, err
	}
	var account Account
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(738219407)"); err != nil {
			return nil, err
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE administrator)").Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			return nil, ErrAlreadyBootstrapped
		}
		account, err = insertAccount(ctx, tx, input, hash)
		if err != nil {
			return nil, err
		}
		event := accountEvent(account.ID, "", account, "account.bootstrapped")
		event.Origin = store.OriginBootstrap
		return []store.AuditEvent{event}, nil
	})
	return account, err
}

func (s *Service) CreateAccount(ctx context.Context, actorID, requestID string, input AccountInput) (InitialCredential, error) {
	input, err := normalizeInput(input)
	if err != nil {
		return InitialCredential{}, err
	}
	password := rand.Text()
	hash, err := HashPassword(password)
	if err != nil {
		return InitialCredential{}, err
	}
	var account Account
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := RequireAdmin(ctx, tx, actorID); err != nil {
			return nil, err
		}
		account, err = insertAccount(ctx, tx, input, hash)
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{accountEvent(actorID, requestID, account, "account.created")}, nil
	})
	if err != nil {
		return InitialCredential{}, err
	}
	return InitialCredential{Account: account, InitialPassword: password}, nil
}

func (s *Service) ResetPassword(ctx context.Context, actorID, requestID, targetID string, expectedVersion int64) (InitialCredential, error) {
	if !httpapi.ValidID(targetID) || expectedVersion <= 0 {
		return InitialCredential{}, ErrInvalidInput
	}
	password := rand.Text()
	hash, err := HashPassword(password)
	if err != nil {
		return InitialCredential{}, err
	}
	var account Account
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		if err := LockAccounts(ctx, tx, actorID, targetID); err != nil {
			return nil, err
		}
		if err := RequireAdmin(ctx, tx, actorID); err != nil {
			return nil, err
		}
		account, err = scanAccount(tx.QueryRow(ctx, `UPDATE accounts SET password_hash=$1, password_change_required=true,
			credential_version=credential_version+1, version=version+1 WHERE id=$2 AND version=$3 RETURNING `+accountColumns,
			hash, targetID, expectedVersion))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrVersionConflict
		}
		if err != nil {
			return nil, err
		}
		event := accountEvent(actorID, requestID, account, "account.password_reset")
		event.PreviousVersion = &expectedVersion
		return []store.AuditEvent{event}, nil
	})
	if err != nil {
		return InitialCredential{}, err
	}
	return InitialCredential{Account: account, InitialPassword: password}, nil
}

func (s *Service) ChangePassword(ctx context.Context, accountID, requestID, currentPassword, newPassword string, credentialVersion int64) (Account, error) {
	if !httpapi.ValidID(accountID) || credentialVersion <= 0 || currentPassword == newPassword {
		return Account{}, ErrInvalidInput
	}
	newHash, err := HashPassword(newPassword)
	if err != nil {
		return Account{}, err
	}
	var account Account
	err = s.DB.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
		var encoded string
		if err := tx.QueryRow(ctx, `SELECT password_hash FROM accounts WHERE id=$1 AND active AND credential_version=$2 FOR UPDATE`,
			accountID, credentialVersion).Scan(&encoded); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, ErrCredentials
			}
			return nil, err
		}
		valid, err := VerifyPassword(encoded, currentPassword)
		if err != nil {
			return nil, err
		}
		if !valid {
			return nil, ErrCredentials
		}
		account, err = scanAccount(tx.QueryRow(ctx, `UPDATE accounts SET password_hash=$1, password_change_required=false,
			credential_version=credential_version+1, version=version+1 WHERE id=$2 RETURNING `+accountColumns, newHash, accountID))
		if err != nil {
			return nil, err
		}
		return []store.AuditEvent{accountEvent(accountID, requestID, account, "account.password_changed")}, nil
	})
	return account, err
}

// ValidAccountInput confere nome e login (já normalizado) com as mesmas regras do cadastro pela administradora.
func ValidAccountInput(name, login string) bool {
	return validName(name) && loginPattern.MatchString(login) && login == NormalizeLogin(login)
}

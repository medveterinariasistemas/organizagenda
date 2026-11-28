package identity

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

func TestAccountProvisioningAndCredentialLifecycle(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("set APP_ENV=test and TEST_DATABASE_URL to an isolated PostgreSQL 18 application-role database")
	}
	if os.Getenv("APP_ENV") != "test" {
		t.Fatal("account integration tests require APP_ENV=test")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := &Service{DB: db}
	var admin Account
	password := rand.Text()
	var exists bool
	if err := db.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE administrator)").Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		admin, err = service.Bootstrap(ctx, "Administradora de teste", "bootstrap-"+httpapi.NewID(), password)
	} else {
		hash, hashErr := HashPassword(password)
		if hashErr != nil {
			t.Fatal(hashErr)
		}
		err = db.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
			admin, err = insertAccount(ctx, tx, AccountInput{Name: "Administradora de teste", Login: "admin-" + httpapi.NewID(), Administrator: true}, hash)
			event := accountEvent(admin.ID, "", admin, "account.fixture_created")
			event.Origin = store.OriginBootstrap
			return []store.AuditEvent{event}, err
		})
	}
	if err != nil {
		t.Fatal(err)
	}
	if !admin.PasswordChangeRequired {
		t.Fatal("initial administrator did not require a password change")
	}
	admin, err = service.ChangePassword(ctx, admin.ID, "", password, rand.Text(), admin.CredentialVersion)
	if err != nil || admin.PasswordChangeRequired {
		t.Fatalf("initial password change failed: %v", err)
	}
	if _, err := service.Bootstrap(ctx, "Another administrator", "bootstrap-"+httpapi.NewID(), rand.Text()); !errors.Is(err, ErrAlreadyBootstrapped) {
		t.Fatalf("bootstrap could be repeated: %v", err)
	}
	input := AccountInput{Name: " Operadora ", Login: "OWNER-" + httpapi.NewID()}
	credential, err := service.CreateAccount(ctx, admin.ID, "", input)
	if err != nil {
		t.Fatal(err)
	}
	if !credential.Account.PasswordChangeRequired || !ValidPassword(credential.InitialPassword) || credential.Account.Login != NormalizeLogin(input.Login) {
		t.Fatal("invalid initial credential lifecycle")
	}
	duplicate, err := service.CreateAccount(ctx, admin.ID, "", input)
	if !errors.Is(err, ErrDuplicateLogin) || duplicate.InitialPassword != "" {
		t.Fatalf("duplicate login not rejected safely: %v", err)
	}
	if _, err := service.CreateAccount(ctx, credential.Account.ID, "", AccountInput{Name: "Denied", Login: "denied-" + httpapi.NewID()}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("nonadministrator could create account: %v", err)
	}
	changed, err := service.ChangePassword(ctx, credential.Account.ID, "", credential.InitialPassword, rand.Text(), credential.Account.CredentialVersion)
	if err != nil || changed.PasswordChangeRequired || changed.CredentialVersion <= credential.Account.CredentialVersion {
		t.Fatalf("password change did not invalidate earlier credentials: %v", err)
	}
	reset, err := service.ResetPassword(ctx, admin.ID, "", changed.ID, changed.Version)
	if err != nil || !reset.Account.PasswordChangeRequired || reset.Account.CredentialVersion <= changed.CredentialVersion {
		t.Fatalf("reset did not invalidate earlier credentials: %v", err)
	}
	if _, err := service.ChangePassword(ctx, changed.ID, "", reset.InitialPassword, rand.Text(), changed.CredentialVersion); !errors.Is(err, ErrCredentials) {
		t.Fatalf("outdated authentication could change password: %v", err)
	}
}

package business

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"testing"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func TestBusinessValidation(t *testing.T) {
	for _, timezone := range []string{"", "Local", "../etc/passwd", "Not/AZone"} {
		if ValidTimezone(timezone) {
			t.Fatalf("accepted timezone %q", timezone)
		}
	}
	if !ValidTimezone("America/Sao_Paulo") || !ValidTimezone("UTC") {
		t.Fatal("valid IANA timezones rejected")
	}
	for _, name := range []string{"", "Ana\nTest"} {
		if ValidName(name) {
			t.Fatalf("accepted invalid name %q", name)
		}
	}
}

func TestBusinessAssignmentsAreCurrentAndIsolated(t *testing.T) {
	ctx := context.Background()
	fixture := testkit.NewDatabase(t)
	db := &store.Store{Pool: fixture.Pool}
	accounts := &identity.Service{DB: db}
	service := &Service{DB: db}
	password := rand.Text()
	admin, err := accounts.Bootstrap(ctx, "Administradora", "administrator", password)
	if err != nil {
		t.Fatal(err)
	}
	admin, err = accounts.ChangePassword(ctx, admin.ID, "", password, rand.Text(), admin.CredentialVersion)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := accounts.CreateAccount(ctx, admin.ID, "", identity.AccountInput{Name: "Operadora", Login: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	operator, err := accounts.ChangePassword(ctx, credential.Account.ID, "", credential.InitialPassword, rand.Text(), credential.Account.CredentialVersion)
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.Create(ctx, admin.ID, "", "Negocio A", "America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Create(ctx, admin.ID, "", "Negocio B", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	membership, err := service.Assign(ctx, admin.ID, "", first.ID, operator.ID, Owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Assign(ctx, admin.ID, "", second.ID, operator.ID, Organizer); err != nil {
		t.Fatal(err)
	}
	assertAccess := func(accountID, businessID string, allowed bool) {
		t.Helper()
		tx, err := fixture.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		accessErr := RequireAccess(ctx, tx, accountID, businessID)
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		if allowed && accessErr != nil {
			t.Fatalf("valid current access denied: %v", accessErr)
		}
		if !allowed && !errors.Is(accessErr, ErrNotFound) {
			t.Fatalf("unauthorized identifier disclosed or accepted: %v", accessErr)
		}
	}
	assertAccess(admin.ID, first.ID, false)
	assertAccess(operator.ID, httpapi.NewID(), false)
	assertAccess(operator.ID, first.ID, true)
	assertAccess(operator.ID, second.ID, true)
	page, err := service.ListWorkspaces(ctx, operator.ID, httpapi.Page{Limit: 25})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("assigned business list=%d error=%v", len(page.Items), err)
	}
	for _, workspace := range page.Items {
		want := []Role{Owner}
		if workspace.ID == second.ID {
			want = []Role{Organizer}
		}
		if !slices.Equal(workspace.Roles, want) {
			t.Fatalf("workspace disclosed incorrect current roles: %v", workspace.Roles)
		}
	}
	page, err = service.ListWorkspaces(ctx, admin.ID, httpapi.Page{Limit: 25})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("administrator received implicit workspace access: %v", err)
	}
	if _, err := service.Create(ctx, operator.ID, "", "Unauthorized", "UTC"); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("operator could provision a business: %v", err)
	}
	if err := service.RemoveAssignment(ctx, admin.ID, "", membership.ID, membership.Version); err != nil {
		t.Fatal(err)
	}
	assertAccess(operator.ID, first.ID, false)
	assertAccess(operator.ID, second.ID, true)
	page, err = service.ListWorkspaces(ctx, operator.ID, httpapi.Page{Limit: 25})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != second.ID {
		t.Fatalf("revoked assignment remained visible: %v", err)
	}
	if err := service.RemoveAssignment(ctx, admin.ID, "", membership.ID, membership.Version); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("outdated membership version accepted: %v", err)
	}
	if _, err := service.Assign(ctx, operator.ID, "", first.ID, operator.ID, Owner); !errors.Is(err, identity.ErrForbidden) {
		t.Fatalf("operator assigned itself a business role: %v", err)
	}
	reactivated, err := service.Assign(ctx, admin.ID, "", first.ID, operator.ID, Owner)
	if err != nil {
		t.Fatal(err)
	}
	organizer, err := service.Assign(ctx, admin.ID, "", first.ID, operator.ID, Organizer)
	if err != nil {
		t.Fatal(err)
	}
	page, err = service.ListWorkspaces(ctx, operator.ID, httpapi.Page{Limit: 25})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("multiple roles duplicated business list: %v", err)
	}
	for _, workspace := range page.Items {
		if workspace.ID == first.ID && !slices.Equal(workspace.Roles, []Role{Organizer, Owner}) {
			t.Fatalf("workspace omitted a current role: %v", workspace.Roles)
		}
	}
	if err := service.RemoveAssignment(ctx, admin.ID, "", reactivated.ID, reactivated.Version); err != nil {
		t.Fatal(err)
	}
	assertAccess(operator.ID, first.ID, true)
	page, err = service.ListWorkspaces(ctx, operator.ID, httpapi.Page{Limit: 25})
	if err != nil {
		t.Fatal(err)
	}
	for _, workspace := range page.Items {
		if workspace.ID == first.ID && !slices.Equal(workspace.Roles, []Role{Organizer}) {
			t.Fatal("revoked owner role remained visible")
		}
	}
	if err := service.RemoveAssignment(ctx, admin.ID, "", organizer.ID, organizer.Version); err != nil {
		t.Fatal(err)
	}
	assertAccess(operator.ID, first.ID, false)
	if _, err := accounts.SetAccountActive(ctx, admin.ID, "", operator.ID, false, operator.Version); err != nil {
		t.Fatal(err)
	}
	assertAccess(operator.ID, second.ID, false)
	page, err = service.ListWorkspaces(ctx, operator.ID, httpapi.Page{Limit: 25})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("inactive operator retained business visibility: %v", err)
	}
	var assigned, removed, incomplete int
	if err := fixture.Pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE action='membership.assigned'),
		count(*) FILTER(WHERE action='membership.removed'),
		count(*) FILTER(WHERE actor_id IS DISTINCT FROM $2::uuid OR origin<>'account' OR business_id IS DISTINCT FROM $1::uuid
			OR resource_type<>'membership' OR occurred_at IS NULL OR version IS NULL)
		FROM audit_events WHERE resource_id=ANY($3::uuid[])`,
		first.ID, admin.ID, []string{membership.ID, reactivated.ID, organizer.ID}).Scan(&assigned, &removed, &incomplete); err != nil ||
		assigned != 3 || removed != 3 || incomplete != 0 {
		t.Fatalf("administrative assignment history lost exact actor/scope/resource/action/time evidence: %v", err)
	}
	func() {
		if _, err := fixture.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := fixture.Migrator.Exec(context.Background(), "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
				t.Error(err)
			}
		}()
		if _, err := service.Assign(ctx, admin.ID, "", second.ID, admin.ID, Owner); err == nil {
			t.Fatal("administrative membership committed without required audit")
		}
		var memberships int
		if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM business_memberships WHERE business_id=$1 AND account_id=$2",
			second.ID, admin.ID).Scan(&memberships); err != nil || memberships != 0 {
			t.Fatalf("failed membership audit left operational access behind: %v", err)
		}
	}()
}

package catalog

import (
	"context"
	"crypto/rand"
	"errors"
	"reflect"
	"testing"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func catalogFixture(t *testing.T) (*Service, identity.Account, business.Business, business.Business) {
	t.Helper()
	fixture := testkit.NewDatabase(t)
	db := &store.Store{Pool: fixture.Pool}
	accounts := &identity.Service{DB: db}
	ctx := context.Background()
	password := rand.Text()
	admin, err := accounts.Bootstrap(ctx, "Responsavel", "owner", password)
	if err != nil {
		t.Fatal(err)
	}
	admin, err = accounts.ChangePassword(ctx, admin.ID, "", password, rand.Text(), admin.CredentialVersion)
	if err != nil {
		t.Fatal(err)
	}
	businesses := &business.Service{DB: db}
	first, err := businesses.Create(ctx, admin.ID, "", "Negocio A", "America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	second, err := businesses.Create(ctx, admin.ID, "", "Negocio B", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []business.Business{first, second} {
		if _, err := businesses.Assign(ctx, admin.ID, "", record.ID, admin.ID, business.Owner); err != nil {
			t.Fatal(err)
		}
	}
	return &Service{DB: db}, admin, first, second
}

func TestProfessionalLifecyclePreservesRecordWithoutCreatingLogin(t *testing.T) {
	service, owner, first, second := catalogFixture(t)
	ctx := context.Background()
	var before int
	if err := service.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM accounts").Scan(&before); err != nil {
		t.Fatal(err)
	}

	professional, err := service.CreateProfessional(ctx, owner.ID, "", first.ID, ProfessionalInput{Name: " Responsavel ", AccountID: owner.ID})
	if err != nil || professional.Name != "Responsavel" || professional.AccountID != owner.ID || !professional.Active {
		t.Fatalf("professional creation failed: %v", err)
	}
	var after int
	if err := service.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM accounts").Scan(&after); err != nil || before != after {
		t.Fatalf("professional created an additional login: before=%d after=%d error=%v", before, after, err)
	}
	if _, err := service.CreateProfessional(ctx, owner.ID, "", first.ID, ProfessionalInput{Name: ""}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty professional name accepted: %v", err)
	}
	if _, err := service.CreateProfessional(ctx, owner.ID, "", first.ID, ProfessionalInput{Name: "Out of scope", AccountID: httpapi.NewID()}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unassigned owner association accepted: %v", err)
	}
	name := "Nome atualizado"
	updated, err := service.UpdateProfessional(ctx, owner.ID, "", first.ID, professional.ID,
		ProfessionalUpdate{Name: &name, ExpectedVersion: professional.Version})
	if err != nil || updated.Name != name || updated.Version != professional.Version+1 {
		t.Fatalf("professional update failed: %v", err)
	}
	if _, err := service.UpdateProfessional(ctx, owner.ID, "", first.ID, professional.ID,
		ProfessionalUpdate{Name: &name, ExpectedVersion: professional.Version}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("outdated professional version accepted: %v", err)
	}
	if _, err := service.UpdateProfessional(ctx, owner.ID, "", second.ID, professional.ID,
		ProfessionalUpdate{Name: &name, ExpectedVersion: updated.Version}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-business professional accepted: %v", err)
	}
	active := false
	deactivated, err := service.UpdateProfessional(ctx, owner.ID, "", first.ID, professional.ID,
		ProfessionalUpdate{Active: &active, ExpectedVersion: updated.Version})
	if err != nil || deactivated.Active || deactivated.ID != professional.ID {
		t.Fatalf("professional deactivation failed: %v", err)
	}
	page, err := service.ListProfessionals(ctx, owner.ID, first.ID, httpapi.Page{Limit: 25}, false)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("inactive professional remained selectable: %v", err)
	}
	page, err = service.ListProfessionals(ctx, owner.ID, first.ID, httpapi.Page{Limit: 25}, true)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != professional.ID {
		t.Fatalf("deactivation erased professional: %v", err)
	}
	page, err = service.ListProfessionals(ctx, owner.ID, second.ID, httpapi.Page{Limit: 25}, true)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("professional leaked to other business: %v", err)
	}
}

func TestProfessionalMissingNamesLeaveCatalogUnchanged(t *testing.T) {
	service, owner, first, _ := catalogFixture(t)
	ctx := context.Background()
	professional, err := service.CreateProfessional(ctx, owner.ID, "", first.ID, ProfessionalInput{Name: "Profissional"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := service.ListProfessionals(ctx, owner.ID, first.ID, httpapi.Page{Limit: 100}, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", " ", "\t\n"} {
		if _, err := service.CreateProfessional(ctx, owner.ID, "", first.ID, ProfessionalInput{Name: name}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("nameless creation was not rejected: %v", err)
		}
		if _, err := service.UpdateProfessional(ctx, owner.ID, "", first.ID, professional.ID,
			ProfessionalUpdate{Name: &name, ExpectedVersion: professional.Version}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("nameless rename was not rejected: %v", err)
		}
		after, err := service.ListProfessionals(ctx, owner.ID, first.ID, httpapi.Page{Limit: 100}, true)
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatalf("rejected professional name changed catalog state: %v", err)
		}
	}
}

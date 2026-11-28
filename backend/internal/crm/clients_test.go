package crm

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"

	"organizagenda/internal/business"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func TestInternationalPhoneValidation(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"", ""},
		{" +55 (11) 98765-4321 ", "+5511987654321"},
		{"+1 650 253 0000", "+16502530000"},
	} {
		value, err := NormalizePhone(test.input)
		if err != nil || value != test.want {
			t.Fatalf("phone normalization failed: %v", err)
		}
	}
	for _, input := range []string{"11987654321", "+999123456789", "+55", "+1 650 253 0000 ext 123", "+1-800-FLOWERS", "++5511987654321"} {
		if _, err := NormalizePhone(input); !errors.Is(err, ErrInvalidPhone) {
			t.Fatalf("invalid phone accepted: %v", err)
		}
	}
}

func TestClientSearchAndDestinationVersionsRemainBusinessScoped(t *testing.T) {
	ctx := context.Background()
	fixture := testkit.NewDatabase(t)
	db := &store.Store{Pool: fixture.Pool}
	accounts := &identity.Service{DB: db}
	password := rand.Text()
	owner, err := accounts.Bootstrap(ctx, "Responsavel", "owner", password)
	if err != nil {
		t.Fatal(err)
	}
	owner, err = accounts.ChangePassword(ctx, owner.ID, "", password, rand.Text(), owner.CredentialVersion)
	if err != nil {
		t.Fatal(err)
	}
	businesses := &business.Service{DB: db}
	first, err := businesses.Create(ctx, owner.ID, "", "Negocio A", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	second, err := businesses.Create(ctx, owner.ID, "", "Negocio B", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []business.Business{first, second} {
		if _, err := businesses.Assign(ctx, owner.ID, "", record.ID, owner.ID, business.Owner); err != nil {
			t.Fatal(err)
		}
	}
	service := &Service{DB: db}
	client, err := service.CreateClient(ctx, owner.ID, "", first.ID, ClientInput{Name: " Ana 100% ", Phone: "+5511987654321"})
	if err != nil || client.Name != "Ana 100%" {
		t.Fatalf("client creation failed: %v", err)
	}
	withoutPhone, err := service.CreateClient(ctx, owner.ID, "", first.ID, ClientInput{Name: "Bia"})
	if err != nil || withoutPhone.Phone != "" {
		t.Fatalf("phone-less manual client rejected: %v", err)
	}
	if _, err := service.CreateClient(ctx, owner.ID, "", second.ID, ClientInput{Name: client.Name, Phone: client.Phone}); err != nil {
		t.Fatal(err)
	}
	var accountCount int
	if err := fixture.Pool.QueryRow(ctx, "SELECT count(*) FROM accounts").Scan(&accountCount); err != nil || accountCount != 1 {
		t.Fatal("client creation changed login accounts")
	}
	for _, query := range []string{"ana", "11 98765", "%"} {
		page, err := service.ListClients(ctx, owner.ID, first.ID, httpapi.Page{Limit: 25}, query)
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != client.ID {
			t.Fatalf("name/phone search escaped scope or wildcards for %q: %v", query, err)
		}
	}
	page, err := service.ListClients(ctx, owner.ID, first.ID, httpapi.Page{Limit: 1}, "")
	if err != nil || len(page.Items) != 1 || page.NextCursor == "" {
		t.Fatalf("client pagination failed: %v", err)
	}
	next, err := httpapi.ParsePage(map[string][]string{"limit": {"1"}, "cursor": {page.NextCursor}})
	if err != nil {
		t.Fatal(err)
	}
	secondPage, err := service.ListClients(ctx, owner.ID, first.ID, next, "")
	if err != nil || len(secondPage.Items) != 1 || secondPage.Items[0].ID == page.Items[0].ID || secondPage.NextCursor != "" {
		t.Fatalf("client cursor repeated or skipped record: %v", err)
	}
	if _, err := service.GetClient(ctx, owner.ID, second.ID, client.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("client detail crossed business: %v", err)
	}
	originalDestinationVersion := client.DestinationVersion
	for index, phone := range []string{"+55 (11) 98765-4321", "+5511976543210", "+5511987654321", ""} {
		updated, err := service.UpdateClient(ctx, owner.ID, "", first.ID, client.ID, ClientUpdate{Phone: &phone, ExpectedVersion: client.Version})
		if err != nil {
			t.Fatal(err)
		}
		want := originalDestinationVersion + int64(index)
		if updated.DestinationVersion != want {
			t.Fatalf("destination version=%d want=%d", updated.DestinationVersion, want)
		}
		if _, err := service.UpdateClient(ctx, owner.ID, "", first.ID, client.ID, ClientUpdate{Phone: &phone, ExpectedVersion: client.Version}); !errors.Is(err, ErrVersionConflict) {
			t.Fatalf("outdated client version accepted: %v", err)
		}
		client = updated
	}
	if client.Phone != "" || client.DestinationVersion != originalDestinationVersion+3 {
		t.Fatal("cleared destination did not invalidate its consent version")
	}
}

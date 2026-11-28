package catalog

import (
	"context"
	"errors"
	"testing"

	"organizagenda/internal/httpapi"
)

func TestServiceCatalogUsesPositiveIntegerDurationsAndPreservesInactiveRecords(t *testing.T) {
	service, owner, first, second := catalogFixture(t)
	ctx := context.Background()
	for _, duration := range []int32{0, -1} {
		if _, err := service.CreateService(ctx, owner.ID, "", first.ID, ServiceInput{Name: "Manicure", DurationMinutes: duration}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("invalid service duration accepted: %v", err)
		}
	}
	record, err := service.CreateService(ctx, owner.ID, "", first.ID, ServiceInput{Name: " Manicure ", DurationMinutes: 45})
	if err != nil || record.DurationMinutes != 45 || record.Name != "Manicure" {
		t.Fatalf("service creation failed: %v", err)
	}
	for _, invalid := range []int32{0, -1} {
		if _, err := service.UpdateService(ctx, owner.ID, "", first.ID, record.ID,
			ServiceUpdate{DurationMinutes: &invalid, ExpectedVersion: record.Version}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("invalid duration edit accepted: %v", err)
		}
		unchanged, err := service.ListServices(ctx, owner.ID, first.ID, httpapi.Page{Limit: 25}, true)
		if err != nil || len(unchanged.Items) != 1 || unchanged.Items[0] != record {
			t.Fatalf("invalid duration edit changed service: %v", err)
		}
	}
	name, duration := "Manicure completa", int32(60)
	updated, err := service.UpdateService(ctx, owner.ID, "", first.ID, record.ID,
		ServiceUpdate{Name: &name, DurationMinutes: &duration, ExpectedVersion: record.Version})
	if err != nil || updated.Name != name || updated.DurationMinutes != duration || updated.Version != record.Version+1 {
		t.Fatalf("service update failed: %v", err)
	}
	if _, err := service.UpdateService(ctx, owner.ID, "", first.ID, record.ID,
		ServiceUpdate{DurationMinutes: &duration, ExpectedVersion: record.Version}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("outdated service version accepted: %v", err)
	}
	if _, err := service.UpdateService(ctx, owner.ID, "", second.ID, record.ID,
		ServiceUpdate{DurationMinutes: &duration, ExpectedVersion: updated.Version}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-business service accepted: %v", err)
	}
	active := false
	deactivated, err := service.UpdateService(ctx, owner.ID, "", first.ID, record.ID,
		ServiceUpdate{Active: &active, ExpectedVersion: updated.Version})
	if err != nil || deactivated.Active {
		t.Fatalf("service deactivation failed: %v", err)
	}
	page, err := service.ListServices(ctx, owner.ID, first.ID, httpapi.Page{Limit: 25}, false)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("inactive service remained selectable: %v", err)
	}
	page, err = service.ListServices(ctx, owner.ID, first.ID, httpapi.Page{Limit: 25}, true)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != record.ID || page.Items[0].DurationMinutes != 60 {
		t.Fatalf("deactivated service history erased: %v", err)
	}
}

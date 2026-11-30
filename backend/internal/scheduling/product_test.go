package scheduling

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/store"
)

func TestServicePricesSnapshotIntoAppointmentsAndDepositsAreRecordedManually(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &Service{DB: fixture.DB, Clock: clock.NewFake(time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC))}
	catalogs := &catalog.Service{DB: fixture.DB}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)

	if _, err := catalogs.CreateService(ctx, fixture.Owner.ID, "", fixture.First.ID, catalog.ServiceInput{
		Name: "Sinal sem preço", DurationMinutes: 30, DepositPercent: new(int16(30)),
	}); !errors.Is(err, catalog.ErrInvalidInput) {
		t.Fatalf("deposit without price accepted: %v", err)
	}
	priced, err := catalogs.UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID, catalog.ServiceUpdate{
		PriceCents: catalog.Nullable[int32]{Set: true, Value: new(int32(8000))}, DepositPercent: catalog.Nullable[int16]{Set: true, Value: new(int16(25))},
		ExpectedVersion: fixture.Service.Version,
	})
	if err != nil || priced.PriceCents == nil || *priced.PriceCents != 8000 || priced.DepositPercent == nil || *priced.DepositPercent != 25 {
		t.Fatalf("price update failed: %+v %v", priced, err)
	}
	input := AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-11-01T10:00:00-03:00"}
	created, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input)
	if err != nil {
		t.Fatal(err)
	}
	appointment := decodeAppointment(t, created)
	if appointment.PriceCents == nil || *appointment.PriceCents != 8000 || appointment.DepositCents == nil || *appointment.DepositCents != 2000 ||
		appointment.DepositPaidAt != nil || appointment.Source != "staff" {
		t.Fatalf("appointment did not snapshot price and deposit: %+v", appointment)
	}
	// A later catalog price change must not rewrite the existing reservation.
	repriced, err := catalogs.UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID, catalog.ServiceUpdate{
		PriceCents: catalog.Nullable[int32]{Set: true, Value: new(int32(9900))}, ExpectedVersion: priced.Version,
	})
	if err != nil || *repriced.DepositPercent != 25 {
		t.Fatalf("price change lost the deposit percent: %+v %v", repriced, err)
	}
	if _, err := service.SetDepositPaid(ctx, fixture.Owner.ID, "", fixture.First.ID, appointment.ID, DepositInput{Paid: true, ExpectedVersion: appointment.Version + 1}); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale deposit write accepted: %v", err)
	}
	paid, err := service.SetDepositPaid(ctx, fixture.Owner.ID, "", fixture.First.ID, appointment.ID, DepositInput{Paid: true, ExpectedVersion: appointment.Version})
	if err != nil || paid.DepositPaidAt == nil || paid.Version != appointment.Version+1 || *paid.PriceCents != 8000 {
		t.Fatalf("deposit not recorded: %+v %v", paid, err)
	}
	if _, err := service.SetDepositPaid(ctx, fixture.Owner.ID, "", fixture.First.ID, appointment.ID, DepositInput{Paid: true, ExpectedVersion: paid.Version}); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("double payment accepted: %v", err)
	}
	// Moving the reservation keeps the paid deposit and the original price.
	moved := input
	moved.Start = "2026-11-01T11:00:00-03:00"
	updated, err := service.UpdateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, appointment.ID, rand.Text(), AppointmentUpdate{AppointmentInput: moved, ExpectedVersion: paid.Version})
	if err != nil {
		t.Fatal(err)
	}
	if after := decodeAppointment(t, updated); after.DepositPaidAt == nil || *after.PriceCents != 8000 {
		t.Fatalf("reschedule lost price or paid deposit: %+v", after)
	}
	cleared, err := service.SetDepositPaid(ctx, fixture.Owner.ID, "", fixture.First.ID, appointment.ID, DepositInput{Paid: false, ExpectedVersion: paid.Version + 1})
	if err != nil || cleared.DepositPaidAt != nil {
		t.Fatalf("deposit not cleared: %+v %v", cleared, err)
	}
	if _, err := catalogs.UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID, catalog.ServiceUpdate{
		PriceCents: catalog.Nullable[int32]{Set: true}, ExpectedVersion: repriced.Version,
	}); err != nil {
		t.Fatalf("clearing price failed: %v", err)
	}
	plain, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(),
		AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-11-02T10:00:00-03:00"})
	if err != nil {
		t.Fatal(err)
	}
	unpriced := decodeAppointment(t, plain)
	if unpriced.PriceCents != nil || unpriced.DepositCents != nil {
		t.Fatalf("cleared price still snapshotted: %+v", unpriced)
	}
	if _, err := service.SetDepositPaid(ctx, fixture.Owner.ID, "", fixture.First.ID, unpriced.ID, DepositInput{Paid: true, ExpectedVersion: unpriced.Version}); !errors.Is(err, ErrNoDeposit) {
		t.Fatalf("deposit recorded without a deposit: %v", err)
	}
	indicators, err := (&crm.Service{DB: fixture.DB, Clock: service.Clock}).Indicators(ctx, fixture.Owner.ID, fixture.First.ID, "2026-11-01", "2026-11-03")
	if err != nil || indicators.Revenue.ExpectedCents != 8000 || indicators.Revenue.Unpriced != 1 || indicators.Revenue.DepositsPaidCents != 0 {
		t.Fatalf("revenue indicators wrong: %+v %v", indicators.Revenue, err)
	}
}

func TestPublicBookingLinkCreatesPendingRequestsWithinLimits(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC) // 09:00 em São Paulo
	service := &Service{DB: fixture.DB, Clock: clock.NewFake(now)}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)

	settings, err := service.GetBookingSettings(ctx, fixture.Owner.ID, fixture.First.ID)
	if err != nil || settings.Enabled || settings.Slug != "" {
		t.Fatalf("booking link should start disabled: %+v %v", settings, err)
	}
	enabled, err := service.SetBookingSettings(ctx, fixture.Owner.ID, "", fixture.First.ID, false, false, nil, nil)
	if err != nil || enabled.Enabled || !ValidSlug(enabled.Slug) {
		t.Fatalf("slug not generated: %+v %v", enabled, err)
	}
	if _, err := service.GetPublicBusiness(ctx, enabled.Slug); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disabled link exposed the business: %v", err)
	}
	enabled, err = service.SetBookingSettings(ctx, fixture.Owner.ID, "", fixture.First.ID, true, false, nil, nil)
	if err != nil || !enabled.Enabled {
		t.Fatal(err)
	}
	page, err := service.GetPublicBusiness(ctx, enabled.Slug)
	if err != nil || page.Name != fixture.First.Name || len(page.Services) != 1 || len(page.Professionals) != 1 || page.Professionals[0].ID != fixture.Professional.ID {
		t.Fatalf("public page wrong (only professionals with hours): %+v %v", page, err)
	}
	if weekdays := page.Professionals[0].Weekdays; len(weekdays) != 7 || weekdays[0] != 0 || weekdays[6] != 6 {
		t.Fatalf("public page must list the weekdays with hours: %v", weekdays)
	}
	if page.ContactPhone != "" {
		t.Fatalf("contact phone shown before being set: %q", page.ContactPhone)
	}
	bad := "27 9"
	if _, err := service.SetBookingSettings(ctx, fixture.Owner.ID, "", fixture.First.ID, true, false, nil, &bad); !errors.Is(err, crm.ErrInvalidPhone) {
		t.Fatalf("invalid contact phone accepted: %v", err)
	}
	contact := "+55 (27) 99800-0000"
	withContact, err := service.SetBookingSettings(ctx, fixture.Owner.ID, "", fixture.First.ID, true, false, nil, &contact)
	if err != nil || withContact.ContactPhone != "+5527998000000" || withContact.Slug != enabled.Slug {
		t.Fatalf("contact phone not saved: %+v %v", withContact, err)
	}
	if page, err = service.GetPublicBusiness(ctx, enabled.Slug); err != nil || page.ContactPhone != "+5527998000000" {
		t.Fatalf("public page must show the contact phone: %+v %v", page, err)
	}
	kept, err := service.SetBookingSettings(ctx, fixture.Owner.ID, "", fixture.First.ID, true, false, nil, nil)
	if err != nil || kept.ContactPhone != "+5527998000000" {
		t.Fatalf("omitted contact phone must be kept: %+v %v", kept, err)
	}
	available, err := service.GetPublicAvailability(ctx, enabled.Slug, AvailabilityQuery{Date: "2026-11-02", ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID})
	if err != nil || len(available.Intervals) == 0 || available.Intervals[0].Start.Before(now.Add(PublicLeadTime)) {
		t.Fatalf("public availability ignored the lead time: %+v %v", available, err)
	}
	request := PublicBookingInput{ServiceID: fixture.Service.ID, ProfessionalID: fixture.Professional.ID, Start: "2026-11-02T10:00:00-03:00", Name: "Nova cliente", Phone: "+55 27 99800-1234"}
	if _, err := service.CreatePublicBooking(ctx, enabled.Slug, "203.0.113.1", "", request); !errors.Is(err, ErrUnavailableTime) {
		t.Fatalf("request inside the lead time accepted: %v", err)
	}
	request.Start = "2026-11-02T15:00:00-03:00"
	booked, err := service.CreatePublicBooking(ctx, enabled.Slug, "203.0.113.1", "", request)
	if err != nil || booked.Status != Scheduled || booked.BusinessName != fixture.First.Name || !ValidManageToken(booked.ManageToken) || booked.CutoffHours != 24 {
		t.Fatalf("public request not created: %+v %v", booked, err)
	}
	stored, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, booked.ID)
	if err != nil || stored.Source != "public" || stored.Status != Scheduled || stored.ClientName != "Nova cliente" {
		t.Fatalf("public request not visible to the team: %+v %v", stored, err)
	}
	clients := &crm.Service{DB: fixture.DB, Clock: service.Clock}
	found, err := clients.GetClient(ctx, fixture.Owner.ID, fixture.First.ID, stored.ClientID)
	if err != nil || found.Phone != "+5527998001234" {
		t.Fatalf("client not created with the normalized phone: %+v %v", found, err)
	}
	var audited int
	if err := fixture.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE origin='public' AND business_id=$1`, fixture.First.ID).Scan(&audited); err != nil || audited != 2 {
		t.Fatalf("public origin not audited: %d %v", audited, err)
	}
	// Same phone reuses the client; the second pending request reaches the per-phone limit.
	request.Start = "2026-11-02T16:00:00-03:00"
	second, err := service.CreatePublicBooking(ctx, enabled.Slug, "203.0.113.2", "", request)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, second.ID); again.ClientID != stored.ClientID {
		t.Fatal("public request duplicated an existing client")
	}
	request.Start = "2026-11-02T17:00:00-03:00"
	if _, err := service.CreatePublicBooking(ctx, enabled.Slug, "203.0.113.3", "", request); !errors.Is(err, ErrPublicPendingLimit) {
		t.Fatalf("pending limit per phone not enforced: %v", err)
	}
	// Occupied slots are rejected like any reservation.
	other := request
	other.Phone, other.Start = "+5527998009999", "2026-11-02T15:00:00-03:00"
	var conflict *ReservationConflict
	if _, err := service.CreatePublicBooking(ctx, enabled.Slug, "203.0.113.4", "", other); !errors.As(err, &conflict) {
		t.Fatalf("public request overlapped an existing reservation: %v", err)
	}
	// Per-IP rate limit.
	limited := other
	for attempt := range PublicRequestsPerIP + 1 {
		limited.Phone = "+55279980020" + string(rune('0'+attempt%10)) + string(rune('0'+attempt/10))
		_, err = service.CreatePublicBooking(ctx, enabled.Slug, "198.51.100.7", "", limited)
	}
	if !errors.Is(err, ErrPublicRateLimited) {
		t.Fatalf("per-IP rate limit not enforced: %v", err)
	}
	// Regenerating the address invalidates the previous one.
	regenerated, err := service.SetBookingSettings(ctx, fixture.Owner.ID, "", fixture.First.ID, true, true, nil, nil)
	if err != nil || regenerated.Slug == enabled.Slug {
		t.Fatal("slug not regenerated")
	}
	if _, err := service.GetPublicBusiness(ctx, enabled.Slug); !errors.Is(err, ErrNotFound) {
		t.Fatal("old link still answers")
	}
	overview, err := clients.Overview(ctx, fixture.Owner.ID)
	if err != nil || len(overview.Items) != 2 {
		t.Fatalf("overview missing businesses: %+v %v", overview, err)
	}
	for _, item := range overview.Items {
		if item.ID == fixture.First.ID && (item.PendingRequests != 2 || item.Unconfirmed != 2 || item.Date != "2026-11-02" ||
			item.Today.Scheduled != 2 || item.Next == nil || item.Next.ID != booked.ID) {
			t.Fatalf("overview wrong for the first business: %+v", item)
		}
	}
	var stray int
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE origin='public' AND actor_id IS NOT NULL").Scan(&stray); err != nil || stray != 0 {
		t.Fatal("public audit carried an actor")
	}
	_ = store.OriginPublic
}

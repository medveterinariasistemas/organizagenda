package scheduling

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
)

func TestWaitlistOffersAFreedSlotToTheFirstWhoClaims(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	fake := clock.NewFake(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	service := &Service{DB: fixture.DB, Clock: fake}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	openProfessional(t, fixture, service, fixture.Other.ID, fixture.Other.Version)

	waiting, err := service.AddToWaitlist(ctx, fixture.Owner.ID, "", fixture.First.ID, WaitlistInput{ClientID: fixture.OtherClient.ID,
		ServiceID: fixture.Service.ID, EarliestDate: "2026-12-03", LatestDate: "2026-12-10", Note: "Prefere de manhã"})
	if err != nil || waiting.ClientName != fixture.OtherClient.Name || waiting.ProfessionalID != nil {
		t.Fatalf("add: %+v %v", waiting, err)
	}
	// Só com a profissional "Other": não deve receber vaga da outra profissional.
	picky, err := service.AddToWaitlist(ctx, fixture.Owner.ID, "", fixture.First.ID, WaitlistInput{ClientID: fixture.ForeignClient.ID,
		ServiceID: fixture.Service.ID, ProfessionalID: fixture.Other.ID, EarliestDate: "2026-12-03", LatestDate: "2026-12-10"})
	if err == nil {
		t.Fatalf("client from another business accepted: %+v", picky)
	}
	for _, bad := range []WaitlistInput{
		{ClientID: fixture.Client.ID, ServiceID: fixture.Service.ID, EarliestDate: "2026-12-10", LatestDate: "2026-12-03"},
		{ClientID: fixture.Client.ID, ServiceID: fixture.Service.ID, EarliestDate: "2026-11-01", LatestDate: "2026-11-20"},
		{ClientID: fixture.Client.ID, ServiceID: fixture.ForeignService.ID, EarliestDate: "2026-12-03", LatestDate: "2026-12-04"},
	} {
		if _, err := service.AddToWaitlist(ctx, fixture.Owner.ID, "", fixture.First.ID, bad); err == nil {
			t.Fatalf("invalid waitlist entry accepted: %+v", bad)
		}
	}
	if _, err := service.GetWaitlist(ctx, fixture.Owner.ID, fixture.Second.ID); err != nil {
		t.Fatal(err)
	}

	booked := decodeAppointment(t, mustCreate(t, service, fixture, AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID,
		ServiceID: fixture.Service.ID, Start: "2026-12-05T10:00:00-03:00"}))
	// Fora do intervalo da espera: não abre vaga.
	far := decodeAppointment(t, mustCreate(t, service, fixture, AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID,
		ServiceID: fixture.Service.ID, Start: "2026-12-20T10:00:00-03:00"}))
	if err := cancelAppointment(t, service, fixture, far); err != nil {
		t.Fatal(err)
	}
	if err := cancelAppointment(t, service, fixture, booked); err != nil {
		t.Fatal(err)
	}
	list, err := service.GetWaitlist(ctx, fixture.Owner.ID, fixture.First.ID)
	if err != nil || len(list.Openings) != 1 || len(list.Openings[0].Offers) != 1 || list.Openings[0].Offers[0].EntryID != waiting.ID ||
		!list.Openings[0].Start.Equal(booked.Start) {
		t.Fatalf("opening not created for the matching entry: %+v %v", list, err)
	}
	token := list.Openings[0].Offers[0].Token
	view, err := service.GetWaitlistClaim(ctx, token)
	if err != nil || view.State != "open" || view.ServiceName != fixture.Service.Name {
		t.Fatalf("claim view: %+v %v", view, err)
	}
	claimed, err := service.ClaimWaitlist(ctx, token, "203.0.113.4", "")
	if err != nil || claimed.State != "booked" || claimed.ManageToken == nil {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	if _, err := service.ClaimWaitlist(ctx, token, "203.0.113.4", ""); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("second claim: %v", err)
	}
	var status, source string
	if err := fixture.DB.Pool.QueryRow(ctx, `SELECT status,source FROM appointments WHERE business_id=$1 AND client_id=$2 AND start_at=$3`,
		fixture.First.ID, fixture.OtherClient.ID, booked.Start).Scan(&status, &source); err != nil || status != "scheduled" || source != "public" {
		t.Fatalf("claimed appointment: %s %s %v", status, source, err)
	}
	list, _ = service.GetWaitlist(ctx, fixture.Owner.ID, fixture.First.ID)
	if len(list.Entries) != 0 || len(list.Openings) != 1 || list.Openings[0].Status != "filled" {
		t.Fatalf("entry/opening not closed after claim: %+v", list)
	}

	// Outra pessoa esperando, mas a equipe ocupa o horário antes dela clicar.
	second, err := service.AddToWaitlist(ctx, fixture.Owner.ID, "", fixture.First.ID, WaitlistInput{ClientID: fixture.Client.ID,
		ServiceID: fixture.Service.ID, EarliestDate: "2026-12-07", LatestDate: "2026-12-07"})
	if err != nil {
		t.Fatal(err)
	}
	slot := decodeAppointment(t, mustCreate(t, service, fixture, AppointmentInput{ClientID: fixture.OtherClient.ID, ProfessionalID: fixture.Professional.ID,
		ServiceID: fixture.Service.ID, Start: "2026-12-07T15:00:00-03:00"}))
	if err := cancelAppointment(t, service, fixture, slot); err != nil {
		t.Fatal(err)
	}
	list, _ = service.GetWaitlist(ctx, fixture.Owner.ID, fixture.First.ID)
	var offer string
	for _, opening := range list.Openings {
		if opening.Status == "open" && len(opening.Offers) == 1 && opening.Offers[0].EntryID == second.ID {
			offer = opening.Offers[0].Token
		}
	}
	if offer == "" {
		t.Fatalf("second opening missing: %+v", list)
	}
	mustCreate(t, service, fixture, AppointmentInput{ClientID: fixture.OtherClient.ID, ProfessionalID: fixture.Professional.ID,
		ServiceID: fixture.Service.ID, Start: "2026-12-07T15:00:00-03:00"})
	if _, err := service.ClaimWaitlist(ctx, offer, "203.0.113.4", ""); !errors.Is(err, ErrOpeningTaken) {
		t.Fatalf("claim of an occupied slot: %v", err)
	}
	if view, err := service.GetWaitlistClaim(ctx, offer); err != nil || view.State != "taken" {
		t.Fatalf("taken view: %+v %v", view, err)
	}
	if err := service.RemoveFromWaitlist(ctx, fixture.Owner.ID, "", fixture.First.ID, second.ID, second.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetWaitlistClaim(ctx, "aaaaaaaaaaaaaaaaaaaaaaaa"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown token: %v", err)
	}
	inbox, err := (&crm.Service{DB: fixture.DB, Clock: fake}).Notifications(ctx, fixture.Owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range inbox.Items {
		if item.Kind == "opening" {
			t.Fatalf("closed openings still notified: %+v", item)
		}
	}
}

func TestFinanceSumsRevenueDepositsAndExportsSpreadsheet(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	fake := clock.NewFake(time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC))
	service := &Service{DB: fixture.DB, Clock: fake}
	catalogs := &catalog.Service{DB: fixture.DB}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	price, percent := int32(10000), int16(30)
	if _, err := catalogs.UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID, catalog.ServiceUpdate{
		PriceCents: catalog.Nullable[int32]{Set: true, Value: &price}, DepositPercent: catalog.Nullable[int16]{Set: true, Value: &percent},
		ExpectedVersion: fixture.Service.Version}); err != nil {
		t.Fatal(err)
	}
	create := func(start string) Appointment {
		return decodeAppointment(t, mustCreate(t, service, fixture, AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID,
			ServiceID: fixture.Service.ID, Start: start}))
	}
	done := create("2026-11-03T10:00:00-03:00")
	late := create("2026-11-03T23:30:00-03:00") // dia 3 no fuso do negócio (dia 4 em UTC)
	missed := create("2026-11-04T10:00:00-03:00")
	future := create("2026-11-20T10:00:00-03:00")
	paid, err := service.SetDepositPaid(ctx, fixture.Owner.ID, "", fixture.First.ID, future.ID, DepositInput{Paid: true, ExpectedVersion: future.Version})
	if err != nil {
		t.Fatal(err)
	}
	_ = paid
	fake.Set(time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC))
	for _, item := range []struct {
		appointment Appointment
		status      Status
	}{{done, Completed}, {late, Completed}, {missed, NoShow}} {
		if _, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, item.appointment.ID, rand.Text(),
			OutcomeInput{Status: item.status, ExpectedVersion: item.appointment.Version}); err != nil {
			t.Fatal(err)
		}
	}
	finance := &crm.Service{DB: fixture.DB, Clock: fake}
	report, err := finance.Finance(ctx, fixture.Owner.ID, fixture.First.ID, "2026-11")
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Days) != 30 || report.Days[2].Date != "2026-11-03" || report.Days[2].Completed != 2 || report.Days[2].RevenueCents != 20000 ||
		report.Days[3].NoShow != 1 || report.Totals.RevenueCents != 20000 || report.TicketCents != 10000 || report.Totals.ExpectedCents != 10000 ||
		report.Totals.DepositsCents != 3000 || report.Days[1].DepositsCents != 3000 || len(report.Deposits) != 1 || len(report.Months) != 12 ||
		report.Months[11].Month != "2026-11" || report.Months[11].RevenueCents != 20000 || len(report.Services) != 1 || report.Services[0].Completed != 2 {
		t.Fatalf("finance wrong: %+v", report)
	}
	var out bytes.Buffer
	if err := finance.ExportFinance(ctx, fixture.Owner.ID, fixture.First.ID, "2026-11", &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.HasPrefix(text, "\xef\xbb\xbfData;Hora;Cliente") || !strings.Contains(text, "03/11/2026;23:30;") || !strings.Contains(text, ";Realizado;100,00;30,00;") ||
		strings.Count(text, "\n") != 5 {
		t.Fatalf("csv wrong:\n%s", text)
	}
	if _, err := finance.Finance(ctx, fixture.Owner.ID, fixture.First.ID, "2026-13"); err == nil {
		t.Fatal("invalid month accepted")
	}
}

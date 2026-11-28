package scheduling

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/store"
)

func TestBufferAndServicesPerProfessional(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &Service{DB: fixture.DB, Clock: clock.Real{}}
	catalogs := &catalog.Service{DB: fixture.DB}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	openProfessional(t, fixture, service, fixture.Other.ID, fixture.Other.Version)

	buffer := int16(15)
	record, err := catalogs.UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID, catalog.ServiceUpdate{BufferMinutes: &buffer, ExpectedVersion: fixture.Service.Version})
	if err != nil || record.BufferMinutes != 15 {
		t.Fatalf("buffer not saved: %+v %v", record, err)
	}
	tooLong := int16(121)
	if _, err := catalogs.UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID, catalog.ServiceUpdate{BufferMinutes: &tooLong, ExpectedVersion: record.Version}); err == nil {
		t.Fatal("buffer above the limit accepted")
	}
	input := AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-12-01T10:00:00-03:00"}
	first := decodeAppointment(t, mustCreate(t, service, fixture, input))
	if first.BufferMinutes != 15 {
		t.Fatalf("buffer not snapshotted: %+v", first)
	}
	// 10:30 fica dentro do intervalo (10:30-10:45).
	input.Start = "2026-12-01T10:30:00-03:00"
	var conflict *ReservationConflict
	if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input); !errors.As(err, &conflict) {
		t.Fatalf("appointment inside the buffer accepted: %v", err)
	}
	input.Start = "2026-12-01T10:45:00-03:00"
	mustCreate(t, service, fixture, input)
	// Antes: um atendimento às 09:30 termina 10:00 mas precisa de 15 min de folga.
	input.Start = "2026-12-01T09:30:00-03:00"
	if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input); !errors.As(err, &conflict) {
		t.Fatalf("buffer of the earlier appointment ignored: %v", err)
	}
	available, err := service.GetAvailability(ctx, fixture.Owner.ID, fixture.First.ID, AvailabilityQuery{Date: "2026-12-01", ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, interval := range available.Intervals {
		if interval.LatestStart.After(time.Date(2026, 12, 1, 12, 45, 0, 0, time.UTC)) && interval.Start.Before(time.Date(2026, 12, 1, 13, 15, 0, 0, time.UTC)) {
			t.Fatalf("availability offered a start that collides with the buffer: %+v", interval)
		}
	}

	// Serviços por profissional: só a "Other" faz o serviço.
	other, err := catalogs.UpdateProfessional(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Other.ID, catalog.ProfessionalUpdate{ServiceIDs: &[]string{fixture.Service.ID}, ExpectedVersion: currentProfessionalVersion(t, fixture, fixture.Other.ID)})
	if err != nil || len(other.ServiceIDs) != 1 {
		t.Fatalf("services not saved: %+v %v", other, err)
	}
	if _, err := catalogs.UpdateProfessional(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Professional.ID, catalog.ProfessionalUpdate{ServiceIDs: &[]string{fixture.ForeignService.ID}, ExpectedVersion: currentProfessionalVersion(t, fixture, fixture.Professional.ID)}); err == nil {
		t.Fatal("service from another business accepted")
	}
	second := createService(t, catalogs, fixture, "Pedicure")
	input = AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Other.ID, ServiceID: second.ID, Start: "2026-12-02T10:00:00-03:00"}
	if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input); !errors.Is(err, ErrServiceNotOffered) {
		t.Fatalf("professional booked for a service she does not do: %v", err)
	}
	if _, err := service.GetAvailability(ctx, fixture.Owner.ID, fixture.First.ID, AvailabilityQuery{Date: "2026-12-02", ProfessionalID: fixture.Other.ID, ServiceID: second.ID}); !errors.Is(err, ErrServiceNotOffered) {
		t.Fatalf("availability offered a service she does not do: %v", err)
	}
	// Lista vazia = faz todos.
	input.ProfessionalID = fixture.Professional.ID
	mustCreate(t, service, fixture, input)
}

func TestBusinessClosuresBlockTheWholeTeam(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &Service{DB: fixture.DB, Clock: clock.NewFake(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	openProfessional(t, fixture, service, fixture.Other.ID, fixture.Other.Version)
	booked := decodeAppointment(t, mustCreate(t, service, fixture, AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Other.ID, ServiceID: fixture.Service.ID, Start: "2026-12-24T15:00:00-03:00"}))
	holiday := ClosureInput{Start: time.Date(2026, 12, 24, 3, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC), Reason: "Natal"}
	var overlapping *AvailabilityConflict
	if _, err := service.CreateClosure(ctx, fixture.Owner.ID, "", fixture.First.ID, holiday); !errors.As(err, &overlapping) {
		t.Fatalf("closure over an existing appointment accepted: %v", err)
	}
	if err := cancelAppointment(t, service, fixture, booked); err != nil {
		t.Fatal(err)
	}
	closure, err := service.CreateClosure(ctx, fixture.Owner.ID, "", fixture.First.ID, holiday)
	if err != nil || closure.Reason != "Natal" {
		t.Fatalf("closure not created: %+v %v", closure, err)
	}
	for _, professional := range []string{fixture.Professional.ID, fixture.Other.ID} {
		input := AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: professional, ServiceID: fixture.Service.ID, Start: "2026-12-25T10:00:00-03:00"}
		if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input); !errors.Is(err, ErrUnavailableTime) {
			t.Fatalf("appointment during the closure accepted: %v", err)
		}
		available, err := service.GetAvailability(ctx, fixture.Owner.ID, fixture.First.ID, AvailabilityQuery{Date: "2026-12-25", ProfessionalID: professional, ServiceID: fixture.Service.ID})
		if err != nil || len(available.Intervals) != 0 {
			t.Fatalf("availability during the closure: %+v %v", available, err)
		}
	}
	if _, err := service.CreateClosure(ctx, fixture.Owner.ID, "", fixture.First.ID, ClosureInput{Start: holiday.End, End: holiday.Start}); err == nil {
		t.Fatal("inverted closure accepted")
	}
	listed, err := service.ListClosures(ctx, fixture.Owner.ID, fixture.First.ID)
	if err != nil || len(listed) != 1 {
		t.Fatalf("closure not listed: %+v %v", listed, err)
	}
	if other, err := service.ListClosures(ctx, fixture.Owner.ID, fixture.Second.ID); err != nil || len(other) != 0 {
		t.Fatal("closure leaked to another business")
	}
	if err := service.DeleteClosure(ctx, fixture.Owner.ID, "", fixture.First.ID, closure.ID, closure.Version+1); err == nil {
		t.Fatal("stale delete accepted")
	}
	if err := service.DeleteClosure(ctx, fixture.Owner.ID, "", fixture.First.ID, closure.ID, closure.Version); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, service, fixture, AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-12-25T10:00:00-03:00"})
}

func TestClientLinkReschedulesAndCancelsWithinTheDeadline(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	fake := clock.NewFake(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	service := &Service{DB: fixture.DB, Clock: fake}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	booked := decodeAppointment(t, mustCreate(t, service, fixture, AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-12-05T10:00:00-03:00"}))
	link, err := service.ClientLink(ctx, fixture.Owner.ID, "", fixture.First.ID, booked.ID)
	if err != nil || !ValidManageToken(link.Token) || link.CutoffHours != 24 {
		t.Fatalf("client link not issued: %+v %v", link, err)
	}
	again, err := service.ClientLink(ctx, fixture.Owner.ID, "", fixture.First.ID, booked.ID)
	if err != nil || again.Token != link.Token {
		t.Fatal("client link changed on the second request")
	}
	if _, err := service.ClientLink(ctx, fixture.Owner.ID, "", fixture.Second.ID, booked.ID); err == nil {
		t.Fatal("client link issued through another business")
	}
	if _, err := service.GetClientAppointment(ctx, "aaaaaaaaaaaaaaaaaaaaaaaa"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown token answered: %v", err)
	}
	view, err := service.GetClientAppointment(ctx, link.Token)
	if err != nil || !view.CanChange || view.BusinessName != fixture.First.Name || view.ClientName != fixture.Client.Name {
		t.Fatalf("client view wrong: %+v %v", view, err)
	}
	available, err := service.ClientAvailability(ctx, link.Token, "2026-12-06")
	if err != nil || len(available.Intervals) == 0 {
		t.Fatalf("client availability empty: %+v %v", available, err)
	}
	if _, err := service.RescheduleByClient(ctx, link.Token, "203.0.113.9", "", "2026-12-05T10:00:00-03:00"); err == nil {
		t.Fatal("reschedule to the same time accepted")
	}
	moved, err := service.RescheduleByClient(ctx, link.Token, "203.0.113.9", "", "2026-12-06T14:00:00-03:00")
	if err != nil || moved.ClientAction == nil || *moved.ClientAction != "rescheduled" || !moved.Start.Equal(time.Date(2026, 12, 6, 17, 0, 0, 0, time.UTC)) {
		t.Fatalf("reschedule failed: %+v %v", moved, err)
	}
	stored, _ := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, booked.ID)
	if stored.Status != Scheduled || stored.ClientAction == nil {
		t.Fatalf("team does not see the client change: %+v", stored)
	}
	notices := &crm.Service{DB: fixture.DB, Clock: fake}
	inbox, err := notices.Notifications(ctx, fixture.Owner.ID)
	if err != nil || inbox.Pending != 1 || len(inbox.Items) != 1 || inbox.Items[0].Kind != "rescheduled" || inbox.Items[0].AppointmentID != booked.ID {
		t.Fatalf("reschedule not notified: %+v %v", inbox, err)
	}
	// Dentro do prazo de 24h a mudança fecha.
	fake.Set(time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
	if _, err := service.CancelByClient(ctx, link.Token, "203.0.113.9", ""); !errors.Is(err, ErrChangeClosed) {
		t.Fatalf("cancel after the deadline accepted: %v", err)
	}
	fake.Set(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC))
	canceled, err := service.CancelByClient(ctx, link.Token, "203.0.113.9", "")
	if err != nil || canceled.Status != Canceled || canceled.CanChange {
		t.Fatalf("client cancel failed: %+v %v", canceled, err)
	}
	if _, err := service.CancelByClient(ctx, link.Token, "203.0.113.9", ""); err == nil {
		t.Fatal("second cancel accepted")
	}
	inbox, err = notices.Notifications(ctx, fixture.Owner.ID)
	if err != nil || inbox.Pending != 0 || len(inbox.Items) != 1 || inbox.Items[0].Kind != "canceled" {
		t.Fatalf("client cancel not notified: %+v %v", inbox, err)
	}
	var audited int
	if err := fixture.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE origin='public' AND action IN ('appointment.client_canceled','appointment.client_rescheduled')`).Scan(&audited); err != nil || audited != 2 {
		t.Fatalf("client changes not audited: %d %v", audited, err)
	}
}

func TestRecurringSeriesSkipsOccupiedWeeksAndCancelsFollowing(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &Service{DB: fixture.DB, Clock: clock.NewFake(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	// A terceira semana já está ocupada.
	mustCreate(t, service, fixture, AppointmentInput{ClientID: fixture.OtherClient.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-12-17T10:00:00-03:00"})
	input := SeriesInput{AppointmentInput: AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-12-03T10:00:00-03:00"}, EveryWeeks: 1, Count: 4}
	key := rand.Text()
	result, err := service.CreateSeries(ctx, fixture.Owner.ID, "", fixture.First.ID, key, input)
	if err != nil || result.Status != 201 {
		t.Fatalf("series not created: %v", err)
	}
	var series SeriesResult
	if err := json.Unmarshal(result.Body, &series); err != nil {
		t.Fatal(err)
	}
	if len(series.Created) != 3 || len(series.Skipped) != 1 || series.Skipped[0].Reason != "occupied" {
		t.Fatalf("series wrong: %+v", series)
	}
	for _, appointment := range series.Created {
		if appointment.SeriesID == nil || *appointment.SeriesID != series.SeriesID {
			t.Fatalf("occurrence without the series: %+v", appointment)
		}
		if local := appointment.Start.In(time.FixedZone("BRT", -3*3600)); local.Hour() != 10 || local.Weekday() != time.Thursday {
			t.Fatalf("occurrence moved: %v", local)
		}
	}
	replay, err := service.CreateSeries(ctx, fixture.Owner.ID, "", fixture.First.ID, key, input)
	if err != nil || string(replay.Body) != string(result.Body) {
		t.Fatal("series replay differed")
	}
	bad := input
	bad.EveryWeeks, bad.Count = 3, 4
	if _, err := service.CreateSeries(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), bad); err == nil {
		t.Fatal("invalid frequency accepted")
	}
	bad.EveryWeeks, bad.Count = 1, 13
	if _, err := service.CreateSeries(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), bad); err == nil {
		t.Fatal("too many occurrences accepted")
	}
	// A primeira ocorrência precisa caber.
	occupied := input
	occupied.Start = "2026-12-17T10:00:00-03:00"
	var conflict *ReservationConflict
	if _, err := service.CreateSeries(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), occupied); !errors.As(err, &conflict) {
		t.Fatalf("series accepted an occupied first occurrence: %v", err)
	}
	second := series.Created[1]
	canceled, err := service.CancelFollowing(ctx, fixture.Owner.ID, "", fixture.First.ID, second.ID, second.Version)
	if err != nil || len(canceled.Canceled) != 2 {
		t.Fatalf("cancel following wrong: %+v %v", canceled, err)
	}
	first, _ := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, series.Created[0].ID)
	if first.Status != Scheduled {
		t.Fatal("cancel following touched an earlier occurrence")
	}
	lone := decodeAppointment(t, mustCreate(t, service, fixture, AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: "2026-12-04T10:00:00-03:00"}))
	if _, err := service.CancelFollowing(ctx, fixture.Owner.ID, "", fixture.First.ID, lone.ID, lone.Version); !errors.Is(err, ErrStateConflict) {
		t.Fatalf("cancel following on a single appointment: %v", err)
	}
}

func mustCreate(t *testing.T, service *Service, fixture persistenceFixture, input AppointmentInput) store.CommandResult {
	t.Helper()
	result, err := service.CreateAppointment(context.Background(), fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input)
	if err != nil {
		t.Fatalf("create %s: %v", input.Start, err)
	}
	return result
}

func currentProfessionalVersion(t *testing.T, fixture persistenceFixture, id string) int64 {
	t.Helper()
	var version int64
	if err := fixture.DB.Pool.QueryRow(context.Background(), "SELECT version FROM professionals WHERE id=$1", id).Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

func createService(t *testing.T, catalogs *catalog.Service, fixture persistenceFixture, name string) catalog.ServiceRecord {
	t.Helper()
	record, err := catalogs.CreateService(context.Background(), fixture.Owner.ID, "", fixture.First.ID, catalog.ServiceInput{Name: name, DurationMinutes: 30})
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func cancelAppointment(t *testing.T, service *Service, fixture persistenceFixture, appointment Appointment) error {
	t.Helper()
	_, err := service.RecordOutcome(context.Background(), fixture.Owner.ID, "", fixture.First.ID, appointment.ID, rand.Text(), OutcomeInput{Status: Canceled, ExpectedVersion: appointment.Version})
	return err
}

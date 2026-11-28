package scheduling

import (
	"context"
	"crypto/rand"
	"errors"
	"reflect"
	"testing"
	"time"

	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
)

func TestProfessionalDeactivationPreservesExistingBookingsAndHistoryWithoutNewAccounts(t *testing.T) {
	for _, linkedOwner := range []bool{false, true} {
		name := "independent professional"
		if linkedOwner {
			name = "responsible person as provider"
		}
		t.Run(name, func(t *testing.T) {
			fixture := newPersistenceFixture(t)
			ctx := context.Background()
			service := &Service{DB: fixture.DB, Clock: clock.NewFake(time.Date(2026, 11, 1, 14, 0, 0, 0, time.UTC))}
			catalogs := &catalog.Service{DB: fixture.DB}
			identityCounts := func() [2]int {
				t.Helper()
				var counts [2]int
				if err := fixture.DB.Pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM accounts),(SELECT count(*) FROM sessions)").
					Scan(&counts[0], &counts[1]); err != nil {
					t.Fatal(err)
				}
				return counts
			}
			beforeIdentity := identityCounts()
			input := catalog.ProfessionalInput{Name: "Profissional original"}
			if linkedOwner {
				input.Name, input.AccountID = fixture.Owner.Name, fixture.Owner.ID
			}
			professional, err := catalogs.CreateProfessional(ctx, fixture.Owner.ID, "", fixture.First.ID, input)
			if err != nil || professional.AccountID != input.AccountID {
				t.Fatalf("professional creation or optional existing-account association failed: %v", err)
			}
			openProfessional(t, fixture, service, professional.ID, professional.Version)
			openProfessional(t, fixture, service, fixture.Other.ID, fixture.Other.Version)
			page := httpapi.Page{Limit: 100}
			selectable, err := catalogs.ListProfessionals(ctx, fixture.Owner.ID, fixture.First.ID, page, false)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, item := range selectable.Items {
				if item.ID == professional.ID {
					found = item.Name == input.Name && item.Active
				}
			}
			if !found {
				t.Fatal("new professional missing from active appointment selection")
			}
			book := func(professionalID, start string) Appointment {
				t.Helper()
				result, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(),
					AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: professionalID, ServiceID: fixture.Service.ID, Start: start})
				if err != nil {
					t.Fatal(err)
				}
				return decodeAppointment(t, result)
			}
			completed := book(professional.ID, "2026-11-01T10:00:00-03:00")
			outcome, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, completed.ID, rand.Text(),
				OutcomeInput{Status: Completed, ExpectedVersion: completed.Version})
			if err != nil {
				t.Fatal(err)
			}
			completed = decodeAppointment(t, outcome)
			beforeHistory, err := service.ClientHistory(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Client.ID, page)
			if err != nil || len(beforeHistory.Items) != 1 || beforeHistory.Items[0].ProfessionalID != professional.ID ||
				beforeHistory.Items[0].ProfessionalName != input.Name {
				t.Fatalf("completed professional history control failed: %v", err)
			}
			renamed, err := catalogs.UpdateProfessional(ctx, fixture.Owner.ID, "", fixture.First.ID, professional.ID,
				catalog.ProfessionalUpdate{Name: new("Nome atualizado"), ExpectedVersion: professional.Version + 1})
			if err != nil {
				t.Fatal(err)
			}
			booked := book(professional.ID, "2026-11-01T11:00:00-03:00")
			if booked.ProfessionalName != renamed.Name || completed.ProfessionalName != input.Name {
				t.Fatal("rename did not apply only to subsequent appointment identification")
			}
			other := book(fixture.Other.ID, "2026-11-01T12:00:00-03:00")
			deactivated, err := catalogs.UpdateProfessional(ctx, fixture.Owner.ID, "", fixture.First.ID, professional.ID,
				catalog.ProfessionalUpdate{Active: new(false), ExpectedVersion: renamed.Version})
			if err != nil || deactivated.Active || deactivated.ID != professional.ID {
				t.Fatalf("professional deactivation failed: %v", err)
			}
			for _, includeInactive := range []bool{false, true} {
				list, err := catalogs.ListProfessionals(ctx, fixture.Owner.ID, fixture.First.ID, page, includeInactive)
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, item := range list.Items {
					if item.ID == professional.ID {
						found = true
						if !reflect.DeepEqual(item, deactivated) {
							t.Fatal("retained professional record changed")
						}
					}
				}
				if found != includeInactive {
					t.Fatal("deactivated professional was selectable or absent from retained records")
				}
			}
			rejected := AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: professional.ID,
				ServiceID: fixture.Service.ID, Start: "2026-11-01T12:00:00-03:00"}
			if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), rejected); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("new booking accepted inactive professional: %v", err)
			}
			if _, err := service.UpdateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, other.ID, rand.Text(),
				AppointmentUpdate{AppointmentInput: rejected, ExpectedVersion: other.Version}); !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("existing booking newly assigned to inactive professional: %v", err)
			}
			agenda, err := service.ListAgenda(ctx, fixture.Owner.ID, fixture.First.ID,
				AgendaQuery{Date: "2026-11-01", ProfessionalID: professional.ID, Page: page})
			if err != nil || !reflect.DeepEqual(agenda.Items, []Appointment{completed, booked}) {
				t.Fatalf("deactivation changed or erased completed/scheduled agenda records: %v", err)
			}
			retained, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, other.ID)
			if err != nil || !reflect.DeepEqual(retained, other) {
				t.Fatalf("rejected reassignment changed original booking: %v", err)
			}
			afterHistory, err := service.ClientHistory(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Client.ID, page)
			if err != nil || !reflect.DeepEqual(beforeHistory, afterHistory) {
				t.Fatalf("rename or deactivation changed completed consumption history: %v", err)
			}
			if afterIdentity := identityCounts(); afterIdentity != beforeIdentity {
				t.Fatal("professional lifecycle created or removed login accounts or sessions")
			}
		})
	}
}

func TestServiceEditsAffectOnlyNewBookingsAndRetainCompletedConsumption(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &Service{DB: fixture.DB, Clock: clock.NewFake(time.Date(2026, 11, 1, 16, 0, 0, 0, time.UTC))}
	catalogs := &catalog.Service{DB: fixture.DB}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	input := AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID,
		ServiceID: fixture.Service.ID, Start: "2026-11-01T10:00:00-03:00"}
	book := func() Appointment {
		t.Helper()
		result, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input)
		if err != nil {
			t.Fatal(err)
		}
		return decodeAppointment(t, result)
	}
	original := book()
	result, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, original.ID, rand.Text(),
		OutcomeInput{Status: Completed, ExpectedVersion: original.Version})
	if err != nil {
		t.Fatal(err)
	}
	completed := decodeAppointment(t, result)
	input.Start = "2026-11-01T11:00:00-03:00"
	reserved := book()
	before, err := service.ClientHistory(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Client.ID, httpapi.Page{Limit: 25})
	if err != nil || len(before.Items) != 1 {
		t.Fatalf("missing completed control: %v", err)
	}
	updated, err := catalogs.UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID,
		catalog.ServiceUpdate{Name: new("Servico revisado"), DurationMinutes: new(int32(60)), ExpectedVersion: fixture.Service.Version})
	if err != nil {
		t.Fatal(err)
	}
	input.Start = "2026-11-01T12:00:00-03:00"
	future := book()
	if future.ServiceName != updated.Name || future.DurationMinutes != 60 || future.End.Sub(future.Start) != time.Hour {
		t.Fatal("new booking did not use updated service name and duration")
	}
	if _, err := catalogs.UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, updated.ID,
		catalog.ServiceUpdate{Active: new(false), ExpectedVersion: updated.Version}); err != nil {
		t.Fatal(err)
	}
	input.Start = "2026-11-01T14:00:00-03:00"
	if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("inactive service accepted for new booking: %v", err)
	}
	for _, expected := range []Appointment{completed, reserved, future} {
		actual, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, expected.ID)
		if err != nil || !reflect.DeepEqual(actual, expected) {
			t.Fatalf("service edit/deactivation changed existing booking: %v", err)
		}
	}
	after, err := service.ClientHistory(ctx, fixture.Owner.ID, fixture.First.ID, fixture.Client.ID, httpapi.Page{Limit: 25})
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("service edit/deactivation changed completed history: %v", err)
	}
}

func TestCatalogAndClientChangesPreserveBookedAndCompletedSnapshotsWithoutNewAccounts(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	start := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	service := &Service{DB: fixture.DB, Clock: clock.NewFake(start.Add(time.Hour))}
	catalogs := &catalog.Service{DB: fixture.DB}
	clients := &crm.Service{DB: fixture.DB}
	professional, err := catalogs.CreateProfessional(ctx, fixture.Owner.ID, "", fixture.First.ID,
		catalog.ProfessionalInput{Name: "Responsavel", AccountID: fixture.Owner.ID})
	if err != nil || professional.AccountID != fixture.Owner.ID {
		t.Fatalf("existing owner could not act as professional: %v", err)
	}
	openProfessional(t, fixture, service, professional.ID, professional.Version)
	client, err := clients.CreateClient(ctx, fixture.Owner.ID, "", fixture.First.ID, crm.ClientInput{Name: "Cliente 100%"})
	if err != nil {
		t.Fatal(err)
	}
	input := AppointmentInput{ClientID: client.ID, ProfessionalID: professional.ID, ServiceID: fixture.Service.ID, Start: "2026-11-01T10:00:00-03:00"}
	booked, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input)
	if err != nil {
		t.Fatal(err)
	}
	original := decodeAppointment(t, booked)
	if _, err := catalogs.UpdateProfessional(ctx, fixture.Owner.ID, "", fixture.First.ID, professional.ID,
		catalog.ProfessionalUpdate{Name: new("Profissional nova"), Active: new(false), ExpectedVersion: professional.Version + 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := catalogs.UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID,
		catalog.ServiceUpdate{Name: new("Servico novo"), DurationMinutes: new(int32(90)), Active: new(false), ExpectedVersion: fixture.Service.Version}); err != nil {
		t.Fatal(err)
	}
	updated, err := clients.UpdateClient(ctx, fixture.Owner.ID, "", fixture.First.ID, client.ID,
		crm.ClientUpdate{Name: new("Cliente nova 100%"), Phone: new("+55 (11) 99999-9999"), ExpectedVersion: client.Version})
	if err != nil || updated.Phone != "+5511999999999" {
		t.Fatalf("client update or normalized destination failed: %v", err)
	}
	if _, err := service.CreateAppointment(ctx, fixture.Owner.ID, "", fixture.First.ID, rand.Text(), input); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("inactive catalog remained bookable: %v", err)
	}
	retained, err := service.GetAppointment(ctx, fixture.Owner.ID, fixture.First.ID, original.ID)
	if err != nil || retained.ClientName != original.ClientName || retained.ProfessionalName != original.ProfessionalName ||
		retained.ServiceName != original.ServiceName || retained.DurationMinutes != original.DurationMinutes {
		t.Fatalf("catalog or client update rewrote reservation snapshots: %v", err)
	}
	if _, err := service.RecordOutcome(ctx, fixture.Owner.ID, "", fixture.First.ID, original.ID, rand.Text(),
		OutcomeInput{Status: Completed, ExpectedVersion: original.Version}); err != nil {
		t.Fatalf("deactivation prevented completion of an existing reservation: %v", err)
	}
	history, err := service.ClientHistory(ctx, fixture.Owner.ID, fixture.First.ID, client.ID, httpapi.Page{Limit: 25})
	if err != nil || len(history.Items) != 1 {
		t.Fatalf("completed retained reservation missing from history: %v", err)
	}
	consumed := history.Items[0]
	if consumed.ClientName != original.ClientName || consumed.ProfessionalName != original.ProfessionalName ||
		consumed.ServiceName != original.ServiceName || consumed.DurationMinutes != original.DurationMinutes || !consumed.OccurredAt.Equal(start) {
		t.Fatal("completion copied mutable catalog/client data instead of booked snapshots")
	}
	matches, err := clients.ListClients(ctx, fixture.Owner.ID, fixture.First.ID, httpapi.Page{Limit: 25}, "%")
	if err != nil || len(matches.Items) != 1 || matches.Items[0].ID != client.ID {
		t.Fatalf("literal phone/name search lost scoped client: %v", err)
	}
	if _, err := service.ClientHistory(ctx, fixture.Owner.ID, fixture.Second.ID, client.ID, httpapi.Page{Limit: 25}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("retained history leaked to another business: %v", err)
	}
	var accounts int
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM accounts").Scan(&accounts); err != nil || accounts != 1 {
		t.Fatalf("professional/client lifecycle created accounts: count=%d error=%v", accounts, err)
	}
}

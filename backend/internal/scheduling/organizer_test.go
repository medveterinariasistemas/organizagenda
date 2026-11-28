package scheduling

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"organizagenda/internal/business"
	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/identity"
)

func newOrganizer(t *testing.T, fixture persistenceFixture, name string, businessIDs ...string) identity.Account {
	t.Helper()
	ctx := context.Background()
	accounts := &identity.Service{DB: fixture.DB}
	credential, err := accounts.CreateAccount(ctx, fixture.Owner.ID, "", identity.AccountInput{Name: name, Login: "org-" + rand.Text()[:10]})
	if err != nil {
		t.Fatal(err)
	}
	account, err := accounts.ChangePassword(ctx, credential.Account.ID, "", credential.InitialPassword, rand.Text(), credential.Account.CredentialVersion)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range businessIDs {
		if _, err := (&business.Service{DB: fixture.DB}).Assign(ctx, fixture.Owner.ID, "", id, account.ID, business.Organizer); err != nil {
			t.Fatal(err)
		}
	}
	return account
}

func TestLeadFunnelConvertsIntoClientsWithinBusinessScope(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	service := &crm.Service{DB: fixture.DB, Clock: clock.NewFake(time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC))}
	organizer := newOrganizer(t, fixture, "Organizadora", fixture.First.ID)

	for _, bad := range []crm.LeadInput{
		{Name: "", Source: "instagram"},
		{Name: "Ana", Source: "tiktok"},
		{Name: "Ana", Source: "instagram", Stage: crm.LeadBooked},
		{Name: "Ana", Source: "instagram", NextStepOn: "2026-02-30"},
	} {
		if _, err := service.CreateLead(ctx, organizer.ID, "", fixture.First.ID, bad); !errors.Is(err, crm.ErrInvalidInput) {
			t.Fatalf("invalid lead accepted %+v: %v", bad, err)
		}
	}
	if _, err := service.CreateLead(ctx, organizer.ID, "", fixture.First.ID, crm.LeadInput{Name: "Ana", Source: "instagram", Phone: "11 99999"}); !errors.Is(err, crm.ErrInvalidPhone) {
		t.Fatalf("invalid phone accepted: %v", err)
	}
	if _, err := service.CreateLead(ctx, organizer.ID, "", fixture.Second.ID, crm.LeadInput{Name: "Ana", Source: "instagram"}); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("organizer reached a foreign business: %v", err)
	}
	lead, err := service.CreateLead(ctx, organizer.ID, "", fixture.First.ID, crm.LeadInput{
		Name: " Ana Souza ", Phone: "+55 (27) 99876-5432", Source: "instagram", NextStep: "Mandar tabela de preços", NextStepOn: "2026-11-12",
	})
	if err != nil || lead.Name != "Ana Souza" || lead.Phone != "+5527998765432" || lead.Stage != crm.LeadContact ||
		lead.NextStepOn == nil || *lead.NextStepOn != "2026-11-12" || lead.CreatedBy != organizer.ID || lead.CreatedByName != "Organizadora" {
		t.Fatalf("lead not created: %+v %v", lead, err)
	}
	booked := crm.LeadBooked
	if _, err := service.UpdateLead(ctx, organizer.ID, "", fixture.First.ID, lead.ID, crm.LeadUpdate{Stage: &booked, ExpectedVersion: lead.Version}); !errors.Is(err, crm.ErrInvalidInput) {
		t.Fatalf("booked stage set without conversion: %v", err)
	}
	interested, lost := crm.LeadInterested, crm.LeadLost
	moved, err := service.UpdateLead(ctx, organizer.ID, "", fixture.First.ID, lead.ID, crm.LeadUpdate{Stage: &interested, NextStepOn: new(""), ExpectedVersion: lead.Version})
	if err != nil || moved.Stage != crm.LeadInterested || moved.NextStepOn != nil || moved.NextStep != "Mandar tabela de preços" || moved.Version != lead.Version+1 {
		t.Fatalf("stage change failed: %+v %v", moved, err)
	}
	if _, err := service.UpdateLead(ctx, organizer.ID, "", fixture.First.ID, lead.ID, crm.LeadUpdate{Stage: &lost, ExpectedVersion: lead.Version}); !errors.Is(err, crm.ErrVersionConflict) {
		t.Fatalf("stale lead update accepted: %v", err)
	}
	if _, err := service.UpdateLead(ctx, fixture.Owner.ID, "", fixture.Second.ID, lead.ID, crm.LeadUpdate{Stage: &lost, ExpectedVersion: moved.Version}); !errors.Is(err, crm.ErrNotFound) {
		t.Fatalf("lead crossed business scope: %v", err)
	}
	gone, err := service.CreateLead(ctx, fixture.Owner.ID, "", fixture.First.ID, crm.LeadInput{Name: "Beatriz", Source: "referral"})
	if err != nil {
		t.Fatal(err)
	}
	gone, err = service.UpdateLead(ctx, fixture.Owner.ID, "", fixture.First.ID, gone.ID, crm.LeadUpdate{Stage: &lost, LostReason: new("Achou caro"), ExpectedVersion: gone.Version})
	if err != nil || gone.LostReason != "Achou caro" {
		t.Fatalf("lost reason not stored: %+v %v", gone, err)
	}
	reopened, err := service.UpdateLead(ctx, fixture.Owner.ID, "", fixture.First.ID, gone.ID, crm.LeadUpdate{Stage: &interested, ExpectedVersion: gone.Version})
	if err != nil || reopened.LostReason != "" {
		t.Fatalf("reopening kept the lost reason: %+v %v", reopened, err)
	}

	converted, err := service.ConvertLead(ctx, organizer.ID, "", fixture.First.ID, lead.ID, crm.LeadConversion{ExpectedVersion: moved.Version})
	if err != nil || !converted.ClientCreated || converted.Client.Phone != "+5527998765432" || converted.Client.Name != "Ana Souza" ||
		converted.Lead.Stage != crm.LeadBooked || converted.Lead.ClientID == nil || *converted.Lead.ClientID != converted.Client.ID || converted.Lead.ConvertedAt == nil {
		t.Fatalf("conversion failed: %+v %v", converted, err)
	}
	if _, err := service.UpdateLead(ctx, organizer.ID, "", fixture.First.ID, lead.ID, crm.LeadUpdate{Stage: &lost, ExpectedVersion: converted.Lead.Version}); !errors.Is(err, crm.ErrLeadState) {
		t.Fatalf("converted lead left the booked stage: %v", err)
	}
	if _, err := service.ConvertLead(ctx, organizer.ID, "", fixture.First.ID, lead.ID, crm.LeadConversion{ExpectedVersion: converted.Lead.Version}); !errors.Is(err, crm.ErrLeadState) {
		t.Fatalf("double conversion accepted: %v", err)
	}
	// Mesmo telefone: a conversão reaproveita a cliente existente em vez de duplicar.
	twin, err := service.CreateLead(ctx, organizer.ID, "", fixture.First.ID, crm.LeadInput{Name: "Ana (WhatsApp)", Phone: "+5527998765432", Source: "whatsapp"})
	if err != nil {
		t.Fatal(err)
	}
	linked, err := service.ConvertLead(ctx, organizer.ID, "", fixture.First.ID, twin.ID, crm.LeadConversion{ExpectedVersion: twin.Version})
	if err != nil || linked.ClientCreated || linked.Client.ID != converted.Client.ID {
		t.Fatalf("conversion duplicated the client: %+v %v", linked, err)
	}
	explicit, err := service.CreateLead(ctx, organizer.ID, "", fixture.First.ID, crm.LeadInput{Name: "Carla", Source: "google"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ConvertLead(ctx, organizer.ID, "", fixture.First.ID, explicit.ID, crm.LeadConversion{ClientID: fixture.ForeignClient.ID, ExpectedVersion: explicit.Version}); !errors.Is(err, crm.ErrNotFound) {
		t.Fatalf("conversion linked a foreign client: %v", err)
	}
	if picked, err := service.ConvertLead(ctx, organizer.ID, "", fixture.First.ID, explicit.ID, crm.LeadConversion{ClientID: fixture.Client.ID, ExpectedVersion: explicit.Version}); err != nil || picked.Client.ID != fixture.Client.ID {
		t.Fatalf("explicit client link failed: %+v %v", picked, err)
	}

	board, err := service.ListLeads(ctx, organizer.ID, fixture.First.ID, "")
	if err != nil || len(board.Columns) != 4 {
		t.Fatalf("board failed: %+v %v", board, err)
	}
	counts := map[crm.LeadStage]int64{}
	for _, column := range board.Columns {
		counts[column.Stage] = column.Total
		if int64(len(column.Items)) != column.Total {
			t.Fatalf("column items differ from total: %+v", column)
		}
	}
	if counts[crm.LeadContact] != 0 || counts[crm.LeadInterested] != 1 || counts[crm.LeadBooked] != 3 || counts[crm.LeadLost] != 0 {
		t.Fatalf("unexpected funnel counts: %v", counts)
	}
	if searched, err := service.ListLeads(ctx, organizer.ID, fixture.First.ID, "9876"); err != nil || searched.Columns[2].Total != 2 {
		t.Fatalf("phone search failed: %+v %v", searched, err)
	}
	if _, err := service.ListLeads(ctx, organizer.ID, fixture.Second.ID, ""); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("board crossed business scope: %v", err)
	}
	if foreign, err := service.ListLeads(ctx, fixture.Owner.ID, fixture.Second.ID, ""); err != nil || foreign.Columns[0].Total+foreign.Columns[1].Total+foreign.Columns[2].Total != 0 {
		t.Fatalf("leads leaked into another business: %+v %v", foreign, err)
	}
}

func TestOrganizerResultsAttributeAppointmentsAndComputeFees(t *testing.T) {
	fixture := newPersistenceFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	service := &Service{DB: fixture.DB, Clock: clock.NewFake(now)}
	results := &crm.Service{DB: fixture.DB, Clock: clock.NewFake(now)}
	openProfessional(t, fixture, service, fixture.Professional.ID, fixture.Professional.Version)
	first := newOrganizer(t, fixture, "Bruna", fixture.First.ID, fixture.Second.ID)
	second := newOrganizer(t, fixture, "Alice", fixture.First.ID)
	if _, err := (&catalog.Service{DB: fixture.DB}).UpdateService(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Service.ID, catalog.ServiceUpdate{
		PriceCents: catalog.Nullable[int32]{Set: true, Value: new(int32(12000))}, ExpectedVersion: fixture.Service.Version,
	}); err != nil {
		t.Fatal(err)
	}
	book := func(accountID, start string) Appointment {
		t.Helper()
		created, err := service.CreateAppointment(ctx, accountID, "", fixture.First.ID, rand.Text(),
			AppointmentInput{ClientID: fixture.Client.ID, ProfessionalID: fixture.Professional.ID, ServiceID: fixture.Service.ID, Start: start})
		if err != nil {
			t.Fatal(err)
		}
		return decodeAppointment(t, created)
	}
	done := book(first.ID, "2026-11-11T10:00:00-03:00")
	book(first.ID, "2026-11-11T11:00:00-03:00")
	canceled := book(first.ID, "2026-11-12T10:00:00-03:00")
	book(second.ID, "2026-11-13T10:00:00-03:00")
	owned := book(fixture.Owner.ID, "2026-11-14T10:00:00-03:00")
	book(first.ID, "2026-12-01T10:00:00-03:00") // fora do mês
	if _, err := fixture.DB.Pool.Exec(ctx, "UPDATE appointments SET status=CASE id WHEN $1::uuid THEN 'canceled' ELSE 'completed' END WHERE id=ANY($2::uuid[])",
		canceled.ID, []string{done.ID, canceled.ID, owned.ID}); err != nil {
		t.Fatal(err)
	}
	var author string
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT created_by::text FROM appointments WHERE id=$1 AND created_at IS NOT NULL", done.ID).Scan(&author); err != nil || author != first.ID {
		t.Fatalf("appointment author not recorded: %q %v", author, err)
	}
	if _, err := results.CreateLead(ctx, first.ID, "", fixture.First.ID, crm.LeadInput{Name: "Lead", Source: "instagram"}); err != nil {
		t.Fatal(err)
	}

	if _, err := results.OrganizerResults(ctx, first.ID, fixture.First.ID, "2026-13"); !errors.Is(err, crm.ErrInvalidInput) {
		t.Fatalf("invalid month accepted: %v", err)
	}
	// Só a dona define os termos, e só para organizadoras do negócio.
	if _, err := results.SetOrganizerTerms(ctx, first.ID, "", fixture.First.ID, first.ID, crm.TermsInput{MonthlyFeeCents: 1}); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("organizer set her own terms: %v", err)
	}
	if _, err := results.SetOrganizerTerms(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Owner.ID, crm.TermsInput{MonthlyFeeCents: 1}); !errors.Is(err, crm.ErrNotFound) {
		t.Fatalf("terms set for a non-organizer: %v", err)
	}
	if _, err := results.SetOrganizerTerms(ctx, fixture.Owner.ID, "", fixture.First.ID, first.ID, crm.TermsInput{CommissionBps: 10001}); !errors.Is(err, crm.ErrInvalidInput) {
		t.Fatalf("commission above 100%% accepted: %v", err)
	}
	terms, err := results.SetOrganizerTerms(ctx, fixture.Owner.ID, "", fixture.First.ID, first.ID, crm.TermsInput{MonthlyFeeCents: 30000, CommissionBps: 1250})
	if err != nil || terms.Version != 1 {
		t.Fatalf("terms not created: %+v %v", terms, err)
	}
	if _, err := results.SetOrganizerTerms(ctx, fixture.Owner.ID, "", fixture.First.ID, first.ID, crm.TermsInput{MonthlyFeeCents: 1}); !errors.Is(err, crm.ErrVersionConflict) {
		t.Fatalf("terms recreated over existing ones: %v", err)
	}

	owner, err := results.OrganizerResults(ctx, fixture.Owner.ID, fixture.First.ID, "2026-11")
	if err != nil || !owner.CanEdit || len(owner.Items) != 2 || owner.Items[0].AccountName != "Alice" || owner.Items[1].AccountName != "Bruna" {
		t.Fatalf("owner view failed: %+v %v", owner, err)
	}
	bruna := owner.Items[1].Metrics
	if bruna.Created != 4-1 || bruna.CreatedCompleted != 1 || bruna.CreatedCanceled != 1 || bruna.RevenueCents != 12000 ||
		bruna.ExpectedCents != 12000 || bruna.LeadsCreated != 1 || bruna.BusinessRevenueCents != 24000 ||
		bruna.CommissionCents != 1500 || bruna.FeeDueCents != 31500 || owner.Items[1].Terms.MonthlyFeeCents != 30000 {
		t.Fatalf("unexpected organizer metrics: %+v", bruna)
	}
	if alice := owner.Items[0]; alice.Metrics.Created != 1 || alice.Metrics.FeeDueCents != 0 || alice.Terms.Version != 0 {
		t.Fatalf("unexpected second organizer: %+v", alice)
	}
	self, err := results.OrganizerResults(ctx, second.ID, fixture.First.ID, "2026-11")
	if err != nil || self.CanEdit || len(self.Items) != 1 || self.Items[0].AccountID != second.ID {
		t.Fatalf("organizer saw other organizers: %+v %v", self, err)
	}
	if _, err := results.OrganizerResults(ctx, second.ID, fixture.Second.ID, "2026-11"); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("results crossed business scope: %v", err)
	}
	updated, err := results.SetOrganizerTerms(ctx, fixture.Owner.ID, "", fixture.First.ID, first.ID, crm.TermsInput{MonthlyFeeCents: 0, CommissionBps: 2000, ExpectedVersion: terms.Version})
	if err != nil || updated.Version != 2 {
		t.Fatalf("terms update failed: %+v %v", updated, err)
	}
	mine, err := results.MyResults(ctx, first.ID, "2026-11")
	if err != nil || len(mine.Items) != 2 || mine.Totals.RevenueCents != 12000 || mine.Totals.FeeDueCents != 2400 || mine.Totals.Created != 3 {
		t.Fatalf("my results failed: %+v %v", mine, err)
	}
	if december, err := results.MyResults(ctx, first.ID, "2026-12"); err != nil || december.Totals.Created != 1 || december.Totals.RevenueCents != 0 {
		t.Fatalf("month boundary wrong: %+v %v", december, err)
	}
	if ownerOnly, err := results.MyResults(ctx, fixture.Owner.ID, "2026-11"); err != nil || len(ownerOnly.Items) != 0 {
		t.Fatalf("owner without organizer role listed results: %+v %v", ownerOnly, err)
	}

	// Relatório mensal: a dona vê o de qualquer organizadora; a organizadora, só o seu.
	report, err := results.OrganizerReport(ctx, fixture.Owner.ID, fixture.First.ID, first.ID, "2026-11")
	if err != nil || report.BusinessName != fixture.First.Name || report.Organizer.AccountID != first.ID || len(report.Appointments) != 3 ||
		report.Appointments[0].ID != done.ID || report.Appointments[0].Reason != "created" || report.Organizer.Metrics.RevenueCents != 12000 {
		t.Fatalf("organizer report wrong: %+v %v", report, err)
	}
	if _, err := results.OrganizerReport(ctx, second.ID, fixture.First.ID, first.ID, "2026-11"); !errors.Is(err, crm.ErrNotFound) {
		t.Fatalf("organizer read another organizer's report: %v", err)
	}
	if own, err := results.OrganizerReport(ctx, second.ID, fixture.First.ID, second.ID, "2026-11"); err != nil || len(own.Appointments) != 1 {
		t.Fatalf("organizer own report failed: %+v %v", own, err)
	}

	// Comissão das profissionais: só a dona define e vê.
	catalogs := &catalog.Service{DB: fixture.DB}
	var professionalVersion int64
	if err := fixture.DB.Pool.QueryRow(ctx, "SELECT version FROM professionals WHERE id=$1", fixture.Professional.ID).Scan(&professionalVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := catalogs.SetCommission(ctx, first.ID, "", fixture.First.ID, fixture.Professional.ID, 1000, professionalVersion); err == nil {
		t.Fatal("organizer set a professional commission")
	}
	if _, err := catalogs.SetCommission(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Professional.ID, 10001, professionalVersion); err == nil {
		t.Fatal("commission above 100% accepted")
	}
	professional, err := catalogs.SetCommission(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Professional.ID, 4000, professionalVersion)
	if err != nil || professional.CommissionBps != 4000 {
		t.Fatalf("commission not saved: %+v %v", professional, err)
	}
	if _, err := catalogs.SetCommission(ctx, fixture.Owner.ID, "", fixture.First.ID, fixture.Professional.ID, 3000, professionalVersion); err == nil {
		t.Fatal("stale commission accepted")
	}
	team, err := results.ProfessionalResults(ctx, fixture.Owner.ID, fixture.First.ID, "2026-11")
	if err != nil {
		t.Fatal(err)
	}
	var paid *crm.ProfessionalResult
	for i := range team.Items {
		if team.Items[i].ProfessionalID == fixture.Professional.ID {
			paid = &team.Items[i]
		}
	}
	if paid == nil || paid.Completed != 2 || paid.RevenueCents != 24000 || paid.CommissionCents != 9600 || team.Totals.CommissionCents != 9600 {
		t.Fatalf("professional results wrong: %+v", team)
	}
	if _, err := results.ProfessionalResults(ctx, first.ID, fixture.First.ID, "2026-11"); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("organizer read professional commissions: %v", err)
	}
}

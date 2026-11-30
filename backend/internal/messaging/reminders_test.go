package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/scheduling"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func testReminderPlanning(t *testing.T, database *testkit.Database, db *store.Store, ownerID, businessID, templateID, campaignTemplateID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	source := clock.NewFake(now)
	service := &Service{DB: db, Clock: source}
	schedule := &scheduling.Service{DB: db, Clock: source}
	catalogService := &catalog.Service{DB: db}
	professional, err := catalogService.CreateProfessional(ctx, ownerID, "", businessID, catalog.ProfessionalInput{Name: "Lembretes"})
	if err != nil {
		t.Fatal(err)
	}
	offering, err := catalogService.CreateService(ctx, ownerID, "", businessID, catalog.ServiceInput{Name: "Lembretes", DurationMinutes: 15})
	if err != nil {
		t.Fatal(err)
	}
	client, err := (&crm.Service{DB: db}).CreateClient(ctx, ownerID, "", businessID, crm.ClientInput{Name: "Lembretes", Phone: "+5511992345678"})
	if err != nil {
		t.Fatal(err)
	}
	week := []scheduling.WorkingInterval{}
	for day := range 7 {
		week = append(week, scheduling.WorkingInterval{Weekday: day, StartMinute: 0, EndMinute: 1440})
	}
	if _, err := schedule.SetWeekly(ctx, ownerID, "", businessID, professional.ID, scheduling.WeeklyInput{ExpectedVersion: professional.Version, Intervals: week}); err != nil {
		t.Fatal(err)
	}
	decode := func(result store.CommandResult) scheduling.Appointment {
		t.Helper()
		var appointment scheduling.Appointment
		if err := json.Unmarshal(result.Body, &appointment); err != nil {
			t.Fatal(err)
		}
		return appointment
	}
	create := func(start time.Time) scheduling.Appointment {
		t.Helper()
		result, err := schedule.CreateAppointment(ctx, ownerID, "", businessID, rand.Text(), scheduling.AppointmentInput{
			ClientID: client.ID, ProfessionalID: professional.ID, ServiceID: offering.ID, Start: start.Format(time.RFC3339)})
		if err != nil {
			t.Fatal(err)
		}
		return decode(result)
	}
	queue := &jobs.Queue{Pool: db.Pool}
	claim := func(kind string) jobs.Job {
		t.Helper()
		claimed, err := queue.Claim(ctx, httpapi.NewID(), []string{kind}, source.Now(), 30*time.Second, 1)
		if err != nil || len(claimed) != 1 {
			t.Fatalf("expected due %s work: %v", kind, err)
		}
		return claimed[0]
	}
	process := func(job jobs.Job) ReminderPlanResult {
		t.Helper()
		var total ReminderPlanResult
		for page := 0; page < 20; page++ {
			result, err := service.ProcessReminderPlanning(ctx, job, 2)
			if err != nil {
				t.Fatal(err)
			}
			total.Selected += result.Selected
			total.Queued += result.Queued
			total.Skipped += result.Skipped
			total.Reason = result.Reason
			if result.Done {
				total.Done = true
				return total
			}
		}
		t.Fatal("reminder planning did not finish")
		return total
	}
	noConfiguration := create(now.Add(6 * time.Hour))
	if result := process(claim("reminder_plan")); result.Reason != "reminders_not_configured" {
		t.Fatal("unconfigured automation was not explicit")
	}
	planned := create(now.Add(2 * time.Hour))
	late := create(now.Add(30 * time.Minute))
	boundary := create(now.Add(time.Hour))
	canceled := create(now.Add(3 * time.Hour))
	if _, err := schedule.RecordOutcome(ctx, ownerID, "", businessID, canceled.ID, rand.Text(), scheduling.OutcomeInput{Status: scheduling.Canceled, ExpectedVersion: canceled.Version}); err != nil {
		t.Fatal(err)
	}
	input := ReminderInput{Enabled: true, LeadMinutes: 60, TemplateID: templateID, ExpectedVersion: new(int64(0))}
	if _, err := service.GetReminderSettings(ctx, ownerID, businessID); !errors.Is(err, ErrRemindersNotConfigured) {
		t.Fatalf("missing reminder settings were not explicit: %v", err)
	}
	bad := input
	bad.TemplateID = campaignTemplateID
	if _, err := service.PutReminderSettings(ctx, ownerID, "", businessID, bad); !errors.Is(err, ErrTemplateUnavailable) {
		t.Fatalf("campaign template accepted for reminders: %v", err)
	}
	func() {
		if _, err := db.Pool.Exec(ctx, "UPDATE business_memberships SET role='organizer' WHERE business_id=$1 AND account_id=$2", businessID, ownerID); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := db.Pool.Exec(ctx, "UPDATE business_memberships SET role='owner' WHERE business_id=$1 AND account_id=$2", businessID, ownerID); err != nil {
				t.Fatal(err)
			}
		}()
		// O serviço aceita qualquer vínculo ativo; a rota HTTP é que limita à organizadora.
		// Sem gravar nada: o modelo errado prova que passou da autorização.
		if _, err := service.PutReminderSettings(ctx, ownerID, "", businessID, bad); !errors.Is(err, ErrTemplateUnavailable) {
			t.Fatalf("linked organizer could not reach reminder validation: %v", err)
		}
	}()
	func() {
		if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
				t.Fatal(err)
			}
		}()
		if _, err := service.PutReminderSettings(ctx, ownerID, "", businessID, input); err == nil {
			t.Fatal("reminder settings committed without audit")
		}
		var count int
		if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM reminder_settings WHERE business_id=$1)
			+(SELECT count(*) FROM jobs WHERE business_id=$1 AND kind='reminder_settings_scan')`, businessID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("settings/outbox leaked after audit failure: %v", err)
		}
	}()
	settings, err := service.PutReminderSettings(ctx, ownerID, "", businessID, input)
	if err != nil {
		t.Fatal(err)
	}
	scanClaim := claim("reminder_settings_scan")
	func() {
		var beforeIntents, beforeDispatches int
		if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM message_intents WHERE business_id=$1),
			(SELECT count(*) FROM jobs WHERE business_id=$1 AND kind='message_dispatch')`, businessID).Scan(&beforeIntents, &beforeDispatches); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
				t.Fatal(err)
			}
		}()
		if _, err := service.ProcessReminderPlanning(ctx, scanClaim, 2); err == nil {
			t.Fatal("reminder scan committed without audit")
		}
		var afterIntents, afterDispatches int
		var cursor *string
		if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM message_intents WHERE business_id=$1),
			(SELECT count(*) FROM jobs WHERE business_id=$1 AND kind='message_dispatch'),cursor_id::text FROM jobs WHERE id=$2`,
			businessID, scanClaim.ID).Scan(&afterIntents, &afterDispatches, &cursor); err != nil || cursor != nil || afterIntents != beforeIntents || afterDispatches != beforeDispatches {
			t.Fatalf("reminder planning audit failure leaked intent/job/cursor: %v", err)
		}
	}()
	if result := process(scanClaim); result.Selected != 5 || result.Queued != 3 || result.Skipped != 2 {
		t.Fatalf("future, late or terminal reminder planning differs: %+v", result)
	}
	status := func(appointment scheduling.Appointment) (MessageIntent, string) {
		t.Helper()
		intent, err := scanIntent(db.Pool.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE business_id=$1 AND appointment_id=$2 AND schedule_revision=$3", businessID, appointment.ID, appointment.ScheduleRevision))
		if err != nil {
			t.Fatal(err)
		}
		var reason string
		if err := db.Pool.QueryRow(ctx, "SELECT reason FROM message_intents WHERE id=$1", intent.ID).Scan(&reason); err != nil {
			t.Fatal(err)
		}
		return intent, reason
	}
	lateIntent, reason := status(late)
	if lateIntent.Status != "skipped" || reason != "reminder_too_late" {
		t.Fatal("late creation was not explicitly skipped")
	}
	canceledIntent, reason := status(canceled)
	if canceledIntent.Status != "skipped" || reason != "appointment_terminal" {
		t.Fatal("terminal appointment produced a pending reminder")
	}
	for _, appointment := range []scheduling.Appointment{noConfiguration, planned, boundary} {
		intent, _ := status(appointment)
		var due time.Time
		if err := db.Pool.QueryRow(ctx, "SELECT run_after FROM jobs WHERE resource_id=$1 AND kind='message_dispatch' AND status='pending'", intent.ID).Scan(&due); err != nil || !due.Equal(appointment.Start.Add(-time.Hour)) {
			t.Fatalf("reminder due instant differs: %v", err)
		}
	}
	for range 3 {
		if result := process(claim("reminder_plan")); result.Queued != 0 {
			t.Fatal("reservation/configuration events duplicated a logical reminder")
		}
	}
	for _, appointment := range []scheduling.Appointment{planned, late, canceled} {
		messages, err := service.ListMessages(ctx, ownerID, businessID, MessageFilter{AppointmentID: appointment.ID}, httpapi.Page{Limit: 25})
		expected := "pending"
		if appointment.ID != planned.ID {
			expected = "skipped"
		}
		if err != nil || len(messages.Items) != 1 || messages.Items[0].AppointmentID != appointment.ID ||
			messages.Items[0].ScheduleRevision != appointment.ScheduleRevision || messages.Items[0].Status != expected ||
			messages.Items[0].AttemptCount != 0 {
			t.Fatalf("repeated planning lost unique consultable pending/skipped reminder state: %v", err)
		}
	}
	originalIntent, _ := status(planned)
	updated, err := schedule.UpdateAppointment(ctx, ownerID, "", businessID, planned.ID, rand.Text(), scheduling.AppointmentUpdate{
		AppointmentInput: scheduling.AppointmentInput{ClientID: client.ID, ProfessionalID: professional.ID, ServiceID: offering.ID, Start: now.Add(4 * time.Hour).Format(time.RFC3339)}, ExpectedVersion: planned.Version})
	if err != nil {
		t.Fatal(err)
	}
	planned = decode(updated)
	var oldStatus string
	if err := db.Pool.QueryRow(ctx, "SELECT status FROM message_intents WHERE id=$1", originalIntent.ID).Scan(&oldStatus); err != nil || oldStatus != "skipped" {
		t.Fatalf("rescheduling left previous pending reminder valid: %v", err)
	}
	if result := process(claim("reminder_plan")); result.Queued != 1 {
		t.Fatal("new schedule revision did not evaluate a unique reminder")
	}
	confirmed, err := schedule.RecordOutcome(ctx, ownerID, "", businessID, planned.ID, rand.Text(), scheduling.OutcomeInput{Status: scheduling.Confirmed, ExpectedVersion: planned.Version})
	if err != nil {
		t.Fatal(err)
	}
	planned = decode(confirmed)
	if _, err := schedule.RecordOutcome(ctx, ownerID, "", businessID, planned.ID, rand.Text(), scheduling.OutcomeInput{Status: scheduling.Canceled, ExpectedVersion: planned.Version}); err != nil {
		t.Fatal(err)
	}
	terminalIntent, reason := status(planned)
	if terminalIntent.Status != "skipped" || reason != "appointment_terminal" {
		t.Fatal("confirmation/cancellation did not preserve revision and suppress pending reminder")
	}
	boundaryIntent, _ := status(boundary)
	var replyAttempt PreparedAttempt
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		var err error
		replyAttempt, err = prepareMessageAttempt(ctx, tx, boundaryIntent, client.DestinationVersion, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	testBoundReplyTokens(t, db, businessID, boundary, replyAttempt, now)
	input.ExpectedVersion = &settings.Version
	input.LeadMinutes = 30
	settings, err = service.PutReminderSettings(ctx, ownerID, "", businessID, input)
	if err != nil {
		t.Fatal(err)
	}
	process(claim("reminder_settings_scan"))
	boundaryIntent, _ = status(boundary)
	var attempts int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM message_attempts WHERE intent_id=$1", boundaryIntent.ID).Scan(&attempts); err != nil || boundaryIntent.Status != "prepared" || attempts != 1 {
		t.Fatalf("configuration change reset an existing attempt: %v", err)
	}
	input.ExpectedVersion = &settings.Version
	input.LeadMinutes = 60
	settings, err = service.PutReminderSettings(ctx, ownerID, "", businessID, input)
	if err != nil {
		t.Fatal(err)
	}
	process(claim("reminder_settings_scan"))
	delayed := create(now.Add(5 * time.Hour))
	delayedClaim := claim("reminder_plan")
	if delayedClaim.ResourceID != delayed.ID {
		t.Fatal("unexpected pending reservation plan")
	}
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		return jobs.Retry(ctx, tx, delayedClaim, now, now.Add(270*time.Minute), "database_unavailable")
	}); err != nil {
		t.Fatal(err)
	}
	source.Set(now.Add(270 * time.Minute))
	if result := process(claim("reminder_plan")); result.Queued != 1 || result.Skipped != 0 {
		t.Fatalf("safe retry lost original on-time evaluation: %+v", result)
	}
	delayedIntent, _ := status(delayed)
	if delayedIntent.Status != "pending" {
		t.Fatal("on-time planning backlog was mistaken for a late booking")
	}
	expired := create(now.Add(7 * time.Hour))
	source.Set(now.Add(8 * time.Hour))
	if result := process(claim("reminder_plan")); result.Skipped != 1 {
		t.Fatal("planner sent after appointment start")
	}
	expiredIntent, reason := status(expired)
	if expiredIntent.Status != "skipped" || reason != "appointment_started" {
		t.Fatal("expired reminder reason was not explicit")
	}
	input.LeadMinutes = 2147483647
	input.ExpectedVersion = &settings.Version
	settings, err = service.PutReminderSettings(ctx, ownerID, "", businessID, input)
	if err != nil {
		t.Fatalf("positive int32 lead time overflowed: %v", err)
	}
	hugeLead := create(source.Now().Add(2 * time.Hour))
	if result := process(claim("reminder_plan")); result.Skipped != 1 {
		t.Fatal("extreme lead time was not safely classified as late")
	}
	_, reason = status(hugeLead)
	if reason != "reminder_too_late" {
		t.Fatal("extreme duration arithmetic produced the wrong due instant")
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE whatsapp_channels SET enabled=false WHERE business_id=$1", businessID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.Pool.Exec(ctx, "UPDATE whatsapp_channels SET enabled=true WHERE business_id=$1", businessID); err != nil {
			t.Fatal(err)
		}
	}()
	input.ExpectedVersion = &settings.Version
	input.Enabled = false
	if _, err := service.PutReminderSettings(ctx, ownerID, "", businessID, input); err != nil {
		t.Fatalf("offline reminder disable failed: %v", err)
	}

	// Confirmação automática: chave própria, vale só para mudanças depois de ligar.
	if _, err := db.Pool.Exec(ctx, "UPDATE whatsapp_channels SET enabled=true WHERE business_id=$1", businessID); err != nil {
		t.Fatal(err)
	}
	current, err := service.GetReminderSettings(ctx, ownerID, businessID)
	if err != nil {
		t.Fatal(err)
	}
	confirm := input
	confirm.ExpectedVersion = &current.Version
	confirm.ConfirmationEnabled = true
	missing := confirm
	missing.ConfirmationTemplateID = ""
	if _, err := service.PutReminderSettings(ctx, ownerID, "", businessID, missing); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("confirmation enabled without template: %v", err)
	}
	wrong := confirm
	wrong.ConfirmationTemplateID = campaignTemplateID
	if _, err := service.PutReminderSettings(ctx, ownerID, "", businessID, wrong); !errors.Is(err, ErrTemplateUnavailable) {
		t.Fatalf("campaign template accepted for confirmations: %v", err)
	}
	confirm.ConfirmationTemplateID = templateID
	current, err = service.PutReminderSettings(ctx, ownerID, "", businessID, confirm)
	if err != nil || !current.ConfirmationEnabled || current.ConfirmationTemplateID != templateID || current.Enabled {
		t.Fatalf("confirmation settings: %+v %v", current, err)
	}
	process(claim("reminder_settings_scan"))
	confirmations := func() int {
		t.Helper()
		var count int
		if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM message_intents WHERE business_id=$1 AND kind='confirmation'`, businessID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	if confirmations() != 0 {
		t.Fatal("enabling confirmations messaged existing appointments")
	}
	booked := create(source.Now().Add(26 * time.Hour))
	process(claim("reminder_plan"))
	var kind, intentStatus, intentTemplate string
	var runAfter time.Time
	if err := db.Pool.QueryRow(ctx, `SELECT i.kind,i.status,i.template_id::text,j.run_after FROM message_intents i
		JOIN jobs j ON j.business_id=i.business_id AND j.kind='message_dispatch' AND j.resource_id=i.id
		WHERE i.business_id=$1 AND i.appointment_id=$2 AND i.kind='confirmation'`, businessID, booked.ID).Scan(&kind, &intentStatus, &intentTemplate, &runAfter); err != nil {
		t.Fatalf("confirmation not planned: %v", err)
	}
	if intentStatus != "pending" || intentTemplate != templateID || runAfter.After(source.Now()) {
		t.Fatalf("confirmation must go out now: %s %s %v", intentStatus, intentTemplate, runAfter)
	}
	var reminderStatus string
	if err := db.Pool.QueryRow(ctx, `SELECT status FROM message_intents WHERE business_id=$1 AND appointment_id=$2 AND kind='reminder'`,
		businessID, booked.ID).Scan(&reminderStatus); err != nil || reminderStatus != "skipped" {
		t.Fatalf("disabled reminder must stay off while confirmations are on: %s %v", reminderStatus, err)
	}
	if _, err := schedule.RecordOutcome(ctx, ownerID, "", businessID, booked.ID, rand.Text(), scheduling.OutcomeInput{Status: scheduling.Canceled, ExpectedVersion: booked.Version}); err != nil {
		t.Fatal(err)
	}
	if err := db.Pool.QueryRow(ctx, `SELECT status FROM message_intents WHERE business_id=$1 AND appointment_id=$2 AND kind='confirmation'`,
		businessID, booked.ID).Scan(&intentStatus); err != nil || intentStatus != "skipped" {
		t.Fatalf("canceled appointment kept its confirmation: %s %v", intentStatus, err)
	}
	confirm.ExpectedVersion = &current.Version
	confirm.ConfirmationEnabled = false
	if _, err := service.PutReminderSettings(ctx, ownerID, "", businessID, confirm); err != nil {
		t.Fatal(err)
	}
	process(claim("reminder_settings_scan"))
	create(source.Now().Add(30 * time.Hour))
	process(claim("reminder_plan"))
	if confirmations() != 1 {
		t.Fatal("confirmation sent while disabled")
	}
}

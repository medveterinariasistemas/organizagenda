package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"

	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/scheduling"
)

func testReminderSubmissionSemantics(t *testing.T, service *Service, source *clock.Fake,
	newReminder func() (dispatchFixture, ReminderSettings, reminderAppointment), prepare func(dispatchFixture) PreparedDispatch,
	claimIntent func(string) jobs.Job, posts func() int32, drain func()) {
	t.Helper()
	ctx := context.Background()
	scheduler := &scheduling.Service{DB: service.DB, Clock: source}
	t.Run("manual booking without phone does not authorize an old reminder", func(t *testing.T) {
		fixture, _, appointment := newReminder()
		prepared := prepare(fixture)
		client, err := (&crm.Service{DB: service.DB}).UpdateClient(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, fixture.client.ID,
			crm.ClientUpdate{Phone: new(""), ExpectedVersion: fixture.client.Version})
		if err != nil {
			t.Fatal(err)
		}
		current, err := scheduler.GetAppointment(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID, appointment.ID)
		if err != nil {
			t.Fatal(err)
		}
		week := make([]scheduling.WorkingInterval, 0, 7)
		for day := range 7 {
			week = append(week, scheduling.WorkingInterval{Weekday: day, StartMinute: 0, EndMinute: 1440})
		}
		if _, err := scheduler.SetWeekly(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, current.ProfessionalID,
			scheduling.WeeklyInput{ExpectedVersion: 1, Intervals: week}); err != nil {
			t.Fatal(err)
		}
		if _, err := scheduler.CreateAppointment(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, rand.Text(),
			scheduling.AppointmentInput{ClientID: client.ID, ProfessionalID: current.ProfessionalID, ServiceID: current.ServiceID,
				Start: current.Start.Add(2 * time.Hour).Format(time.RFC3339)}); err != nil {
			t.Fatalf("phone-less manual booking was rejected: %v", err)
		}
		before := posts()
		result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
		if err != nil || result.State != "rejected" || result.Reason != "destination_changed" || posts() != before {
			t.Fatalf("removed destination reached provider: %+v %v", result, err)
		}
		permissions, err := service.GetPermissions(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID, client.ID)
		if err != nil || permissions.Destination != "" {
			t.Fatalf("removed destination remained authorized: %v", err)
		}
		for _, permission := range permissions.Permissions {
			if permission.State != "not_granted" {
				t.Fatal("phone-less client retained messaging permission")
			}
		}
	})
	for _, status := range []scheduling.Status{scheduling.Canceled, scheduling.Completed, scheduling.NoShow} {
		t.Run(string(status)+" after preparation suppresses reminder POST", func(t *testing.T) {
			fixture, _, appointment := newReminder()
			source.Set(appointment.Start.Add(-time.Minute))
			fixture.claim = claimIntent(fixture.intent.ID)
			prepared := prepare(fixture)
			source.Set(appointment.Start.Add(time.Microsecond))
			if _, err := scheduler.RecordOutcome(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, appointment.ID, rand.Text(),
				scheduling.OutcomeInput{Status: status, ExpectedVersion: 1}); err != nil {
				t.Fatal(err)
			}
			before := posts()
			result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
			if err != nil || result.State != "rejected" || result.Reason != "appointment_terminal" || posts() != before {
				t.Fatalf("terminal appointment reached provider: %+v calls=%d err=%v", result, posts()-before, err)
			}
			current, err := scheduler.GetAppointment(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID, appointment.ID)
			if err != nil || current.Status != status || current.Version != 2 || current.ScheduleRevision != 1 {
				t.Fatalf("reminder changed terminal appointment: %+v %v", current, err)
			}
		})
	}
	t.Run("changed reminder destination requires new independent authorization", func(t *testing.T) {
		fixture, _, appointment := newReminder()
		prepared := prepare(fixture)
		client, err := (&crm.Service{DB: service.DB}).UpdateClient(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, fixture.client.ID,
			crm.ClientUpdate{Phone: new("+5511983334444"), ExpectedVersion: fixture.client.Version})
		if err != nil {
			t.Fatal(err)
		}
		before := posts()
		result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
		if err != nil || result.State != "rejected" || result.Reason != "destination_changed" || posts() != before {
			t.Fatalf("reminder sent to an obsolete authorized destination: %+v %v", result, err)
		}
		consents, err := service.GetPermissions(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID, client.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, consent := range consents.Permissions {
			if consent.Purpose == Reminder && consent.State == "granted" {
				t.Fatal("new reminder destination inherited old consent")
			}
		}
		current, err := scheduler.GetAppointment(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID, appointment.ID)
		if err != nil || current.ScheduleRevision != 1 || current.Version != 1 || current.Status != scheduling.Scheduled {
			t.Fatalf("destination exclusion changed reservation: %+v %v", current, err)
		}
	})
	t.Run("rescheduling rejects prepared revision and submits one new reminder", func(t *testing.T) {
		fixture, _, appointment := newReminder()
		old := prepare(fixture)
		current, err := scheduler.GetAppointment(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID, appointment.ID)
		if err != nil {
			t.Fatal(err)
		}
		week := make([]scheduling.WorkingInterval, 0, 7)
		for day := range 7 {
			week = append(week, scheduling.WorkingInterval{Weekday: day, StartMinute: 0, EndMinute: 1440})
		}
		if _, err := scheduler.SetWeekly(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, current.ProfessionalID,
			scheduling.WeeklyInput{ExpectedVersion: 1, Intervals: week}); err != nil {
			t.Fatal(err)
		}
		command, err := scheduler.UpdateAppointment(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, appointment.ID, rand.Text(),
			scheduling.AppointmentUpdate{ExpectedVersion: current.Version, AppointmentInput: scheduling.AppointmentInput{
				ClientID: current.ClientID, ProfessionalID: current.ProfessionalID, ServiceID: current.ServiceID,
				Start: current.Start.Add(time.Hour).Format(time.RFC3339)}})
		if err != nil {
			t.Fatal(err)
		}
		var updated scheduling.Appointment
		if err := json.Unmarshal(command.Body, &updated); err != nil {
			t.Fatal(err)
		}
		before := posts()
		result, err := service.SubmitDispatch(ctx, fixture.claim, old)
		if err != nil || result.State != "rejected" || result.Reason != "appointment_changed" || posts() != before ||
			updated.ScheduleRevision != 2 || updated.Version != 2 || updated.Status != scheduling.Scheduled {
			t.Fatalf("rescheduling retained old send authorization: %+v %v", result, err)
		}
		queue := &jobs.Queue{Pool: service.DB.Pool}
		claims, err := queue.Claim(ctx, httpapi.NewID(), []string{"reminder_plan"}, source.Now(), 5*time.Minute, 100)
		if err != nil {
			t.Fatal(err)
		}
		planned := false
		for _, claim := range claims {
			if claim.ResourceID == appointment.ID && claim.ResourceVersion == updated.ScheduleRevision {
				plan, err := service.ProcessReminderPlanning(ctx, claim, 100)
				if err != nil || !plan.Done || plan.Queued != 1 {
					t.Fatalf("rescheduled reminder was not durably planned: %+v %v", plan, err)
				}
				planned = true
			}
		}
		if !planned {
			t.Fatal("rescheduled appointment lost reminder outbox")
		}
		if err := service.DB.Pool.QueryRow(ctx, "SELECT id::text FROM message_intents WHERE appointment_id=$1 AND schedule_revision=2", appointment.ID).
			Scan(&fixture.intent.ID); err != nil {
			t.Fatal(err)
		}
		source.Set(updated.Start.Add(-time.Hour))
		fixture.claim = claimIntent(fixture.intent.ID)
		next := prepare(fixture)
		if next.tokens.confirm == old.tokens.confirm || next.tokens.cancel == old.tokens.cancel || next.Intent.ScheduleRevision != 2 {
			t.Fatal("new schedule revision reused obsolete reply capabilities")
		}
		result, err = service.SubmitDispatch(ctx, fixture.claim, next)
		if posts() > before {
			drain()
		}
		if err != nil || result.State != "accepted" || posts() != before+1 {
			t.Fatalf("new revision did not submit exactly once: %+v %v", result, err)
		}
		var logical, accepted int
		if err := service.DB.Pool.QueryRow(ctx, `SELECT count(DISTINCT i.id),count(*) FILTER(WHERE a.state='accepted')
			FROM message_intents i LEFT JOIN message_attempts a ON a.intent_id=i.id WHERE i.appointment_id=$1`, appointment.ID).
			Scan(&logical, &accepted); err != nil || logical != 2 || accepted != 1 {
			t.Fatalf("reschedule duplicated logical revisions or accepted obsolete work: logical=%d accepted=%d err=%v", logical, accepted, err)
		}
		settings, err := service.GetReminderSettings(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID)
		if err != nil {
			t.Fatal(err)
		}
		settings, err = service.PutReminderSettings(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID,
			ReminderInput{Enabled: true, LeadMinutes: 59, TemplateID: settings.TemplateID, ExpectedVersion: &settings.Version})
		if err != nil {
			t.Fatal(err)
		}
		claims, err = queue.Claim(ctx, httpapi.NewID(), []string{"reminder_settings_scan"}, source.Now(), 5*time.Minute, 100)
		if err != nil {
			t.Fatal(err)
		}
		replanned := false
		for _, claim := range claims {
			if claim.ResourceID == settings.ID && claim.ResourceVersion == settings.Version {
				for {
					plan, err := service.ProcessReminderPlanning(ctx, claim, 100)
					if err != nil {
						t.Fatal(err)
					}
					if plan.Done {
						break
					}
				}
				replanned = true
			}
		}
		if !replanned {
			t.Fatal("new lead time was not evaluated after acceptance")
		}
		var submittedAttempts, active int
		if err := service.DB.Pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM message_attempts WHERE intent_id=$1),
			(SELECT count(*) FROM jobs WHERE resource_id=$1 AND kind='message_dispatch' AND status IN ('pending','running'))`,
			fixture.intent.ID).Scan(&submittedAttempts, &active); err != nil || submittedAttempts != 1 || active != 0 || posts() != before+1 {
			t.Fatalf("changed lead time recreated accepted reminder: attempts=%d active=%d err=%v", submittedAttempts, active, err)
		}
	})
}

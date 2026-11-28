package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

type dispatchFixture struct {
	client   crm.Client
	campaign CampaignRecord
	intent   MessageIntent
	claim    jobs.Job
	consent  ConsentEvent
}

func testDispatchEligibility(t *testing.T, database *testkit.Database, db *store.Store, ownerID, businessID, templateID, reminderID string, graph *Graph, providerState func(string)) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 11, 2, 13, 0, 0, 0, time.UTC)
	source := clock.NewFake(now)
	service := &Service{DB: db, Clock: source, Graph: graph}
	clients := &crm.Service{DB: db}
	queue := &jobs.Queue{Pool: db.Pool}
	create := func(consent bool) dispatchFixture {
		t.Helper()
		source.Set(now)
		client, err := clients.CreateClient(ctx, ownerID, "", businessID, crm.ClientInput{Name: "Gate atual", Phone: "+5511992345678"})
		if err != nil {
			t.Fatal(err)
		}
		var event ConsentEvent
		if consent {
			event, err = service.RecordConsent(ctx, ownerID, "", businessID, client.ID, ConsentInput{Purpose: Campaign, State: "granted",
				Source: "Autorizacao presencial", OccurredAt: now.Add(-time.Hour).Format(time.RFC3339), Destination: client.Phone,
				ExpectedDestinationVersion: client.DestinationVersion, ExpectedVersion: new(int64(0))})
			if err != nil {
				t.Fatal(err)
			}
		}
		command, err := service.CreateCampaign(ctx, ownerID, "", businessID, rand.Text(), CampaignInput{TemplateID: templateID,
			Audience: Audience{Mode: "clients", ClientIDs: []string{client.ID}, History: "none"}, SendAt: now.Add(time.Hour).Format(time.RFC3339)})
		if err != nil {
			t.Fatal(err)
		}
		var campaign CampaignRecord
		if err := json.Unmarshal(command.Body, &campaign); err != nil {
			t.Fatal(err)
		}
		source.Set(now.Add(time.Hour))
		var intent MessageIntent
		if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			var err error
			intent, err = insertMessageIntent(ctx, tx, businessID, IntentInput{ClientID: client.ID, Kind: ScheduledCampaign, CampaignID: campaign.ID,
				AuthorizerID: ownerID, ConfigurationVersion: campaign.Version, TemplateID: templateID})
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE campaign_recipients SET intent_id=$3 WHERE business_id=$1 AND campaign_id=$2", businessID, campaign.ID, intent.ID); err != nil {
				return err
			}
			_, _, err = jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: businessID, Kind: "message_dispatch", DedupeKey: "message:" + intent.ID + ":1",
				ResourceID: intent.ID, ResourceVersion: intent.Version, RunAfter: source.Now(), MaxAttempts: 5})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		claimed, err := queue.Claim(ctx, httpapi.NewID(), []string{"message_dispatch"}, source.Now(), 5*time.Minute, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, claim := range claimed {
			if claim.ResourceID == intent.ID {
				return dispatchFixture{client, campaign, intent, claim, event}
			}
		}
		t.Fatal("fixture dispatch job was not claimed")
		return dispatchFixture{}
	}
	assertExcluded := func(fixture dispatchFixture, reason string) {
		t.Helper()
		result, err := service.PrepareDispatch(ctx, fixture.claim)
		if err != nil || result.Disposition != "excluded" || result.Reason != reason || result.Attempt.ID != "" {
			t.Fatalf("dispatch exclusion differs: result=%+v error=%v", result, err)
		}
		var attempts int
		var state, storedReason, jobState string
		if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM message_attempts WHERE intent_id=i.id),i.status,i.reason,j.status
			FROM message_intents i JOIN jobs j ON j.resource_id=i.id WHERE i.id=$1 AND j.id=$2`, fixture.intent.ID, fixture.claim.ID).
			Scan(&attempts, &state, &storedReason, &jobState); err != nil || attempts != 0 || state != "skipped" || storedReason != reason || jobState != "done" {
			t.Fatalf("exclusion was not persisted without submission: %v", err)
		}
	}
	completedCycle := func(clientID string, start time.Time) string {
		t.Helper()
		id := httpapi.NewID()
		_, err := db.Pool.Exec(ctx, `WITH saved AS (
				INSERT INTO appointments(id,business_id,client_id,professional_id,service_id,client_name_snapshot,professional_name_snapshot,service_name_snapshot,
					duration_minutes,start_at,end_at,status)
				SELECT $1,$2,$3,professional_id,service_id,'Cliente','Profissional','Servico',30,$4,$4::timestamptz+INTERVAL '30 minutes','completed'
				FROM consumptions WHERE business_id=$2 LIMIT 1 RETURNING *)
				INSERT INTO consumptions(id,business_id,appointment_id,client_id,professional_id,service_id,client_name_snapshot,professional_name_snapshot,
					service_name_snapshot,duration_minutes,occurred_at,recorded_at)
				SELECT $5,business_id,id,client_id,professional_id,service_id,client_name_snapshot,professional_name_snapshot,service_name_snapshot,30,start_at,$6 FROM saved`,
			id, businessID, clientID, start, httpapi.NewID(), source.Now())
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	claimIntent := func(intentID string) jobs.Job {
		t.Helper()
		claimed, err := queue.Claim(ctx, httpapi.NewID(), []string{"message_dispatch"}, source.Now(), 5*time.Minute, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, claim := range claimed {
			if claim.ResourceID == intentID {
				return claim
			}
		}
		t.Fatal("expected current intent work")
		return jobs.Job{}
	}
	t.Run("bounded submission", func(t *testing.T) {
		testBoundedSubmission(t, database, service, source, create, claimIntent, completedCycle, ownerID, businessID, templateID)
	})
	t.Run("consent blocks before provider access", func(t *testing.T) {
		fixture := create(false)
		service.Graph = nil
		defer func() { service.Graph = graph }()
		assertExcluded(fixture, "consent_required")
	})
	t.Run("one-off frequency exclusion is final", func(t *testing.T) {
		fixture := create(true)
		if _, err := db.Pool.Exec(ctx, "UPDATE client_dispatch_gates SET last_campaign_accepted_at=$3 WHERE business_id=$1 AND client_id=$2", businessID, fixture.client.ID, source.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		assertExcluded(fixture, "campaign_frequency")
		var reason string
		if err := db.Pool.QueryRow(ctx, "SELECT reason FROM campaign_recipients WHERE business_id=$1 AND campaign_id=$2", businessID, fixture.campaign.ID).Scan(&reason); err != nil || reason != "campaign_frequency" {
			t.Fatalf("campaign exclusion was silently rescheduled: %v", err)
		}
	})
	for _, test := range []struct{ state, reason string }{{"reject_template", "template_not_approved"}, {"offline_channel", "channel_not_connected"}} {
		t.Run(test.state, func(t *testing.T) {
			fixture := create(true)
			providerState(test.state)
			defer providerState("healthy")
			assertExcluded(fixture, test.reason)
		})
	}
	t.Run("cancellation remains visible", func(t *testing.T) {
		fixture := create(true)
		if _, err := service.CancelCampaign(ctx, ownerID, "", businessID, fixture.campaign.ID, rand.Text(), fixture.campaign.Version); err != nil {
			t.Fatal(err)
		}
		assertExcluded(fixture, "campaign_canceled")
	})
	t.Run("original audience is rechecked", func(t *testing.T) {
		fixture := create(true)
		completedCycle(fixture.client.ID, source.Now().Add(-24*time.Hour))
		assertExcluded(fixture, "audience_changed")
	})
	t.Run("membership revocation blocks dispatch", func(t *testing.T) {
		fixture := create(true)
		if _, err := db.Pool.Exec(ctx, "UPDATE business_memberships SET active=false WHERE business_id=$1 AND account_id=$2", businessID, ownerID); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := db.Pool.Exec(ctx, "UPDATE business_memberships SET active=true WHERE business_id=$1 AND account_id=$2", businessID, ownerID); err != nil {
				t.Fatal(err)
			}
		}()
		assertExcluded(fixture, "authorization_revoked")
	})
	t.Run("preparation and ownership roll back on audit failure", func(t *testing.T) {
		fixture := create(true)
		func() {
			if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
					t.Fatal(err)
				}
			}()
			if _, err := service.PrepareDispatch(ctx, fixture.claim); err == nil {
				t.Fatal("preparation committed without audit")
			}
			var attempts int
			var reserved, attached *string
			if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM message_attempts WHERE intent_id=$1),g.reserved_campaign_attempt_id::text,j.prepared_attempt_id::text
				FROM client_dispatch_gates g JOIN jobs j ON j.id=$3 WHERE g.business_id=$4 AND g.client_id=$2`,
				fixture.intent.ID, fixture.client.ID, fixture.claim.ID, businessID).Scan(&attempts, &reserved, &attached); err != nil || attempts != 0 || reserved != nil || attached != nil {
				t.Fatalf("failed audit retained preparation/gate/owner: %v", err)
			}
		}()
		result, err := service.PrepareDispatch(ctx, fixture.claim)
		if err != nil || result.Disposition != "prepared" || result.Attempt.ID == "" {
			t.Fatalf("safe retry after full rollback did not prepare: %v", err)
		}
		if _, err := service.PrepareDispatch(ctx, fixture.claim); !errors.Is(err, jobs.ErrClaimLost) {
			t.Fatalf("prepared owner authorized a second preparation: %v", err)
		}
		_, err = clients.UpdateClient(ctx, ownerID, "", businessID, fixture.client.ID, crm.ClientUpdate{
			Phone: new("+5511987654321"), ExpectedVersion: fixture.client.Version})
		if err != nil {
			t.Fatal(err)
		}
		if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			scope, err := service.lockDispatch(ctx, tx, fixture.claim, source.Now(), result.Attempt.ID)
			if err != nil {
				return err
			}
			if outcome := evaluateDispatch(scope, source.Now()); outcome.Reason != "destination_changed" {
				t.Fatalf("prepared snapshot silently followed a new destination: %+v", outcome)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("revocation is rechecked after preparation", func(t *testing.T) {
		fixture := create(true)
		result, err := service.PrepareDispatch(ctx, fixture.claim)
		if err != nil || result.Disposition != "prepared" {
			t.Fatalf("eligible campaign was not prepared: %v", err)
		}
		if _, err := service.RecordConsent(ctx, ownerID, "", businessID, fixture.client.ID, ConsentInput{Purpose: Campaign, State: "revoked",
			Source: "Retirada presencial", OccurredAt: source.Now().Format(time.RFC3339), Destination: fixture.client.Phone,
			ExpectedDestinationVersion: fixture.client.DestinationVersion, ExpectedVersion: &fixture.consent.Version}); err != nil {
			t.Fatal(err)
		}
		if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			scope, err := service.lockDispatch(ctx, tx, fixture.claim, source.Now(), result.Attempt.ID)
			if err != nil {
				return err
			}
			if outcome := evaluateDispatch(scope, source.Now()); outcome.Reason != "consent_required" {
				t.Fatalf("prepared attempt retained revoked consent: %+v", outcome)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("reactivation defers and cannot migrate its original cycle", func(t *testing.T) {
		fixture := create(true)
		cycle := completedCycle(fixture.client.ID, source.Now().Add(-48*time.Hour))
		current, err := service.GetReactivationRule(ctx, ownerID, businessID)
		if err != nil {
			t.Fatal(err)
		}
		rule, err := service.PutReactivationRule(ctx, ownerID, "", businessID, ReactivationInput{Enabled: true, InactiveDays: 1, TemplateID: templateID, ExpectedVersion: &current.Version})
		if err != nil {
			t.Fatal(err)
		}
		var intent MessageIntent
		if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			var err error
			intent, err = insertMessageIntent(ctx, tx, businessID, IntentInput{ClientID: fixture.client.ID, Kind: Reactivation, CycleAppointmentID: cycle,
				AuthorizerID: ownerID, ConfigurationVersion: rule.Version, TemplateID: templateID})
			if err != nil {
				return err
			}
			_, _, err = jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: businessID, Kind: "message_dispatch", DedupeKey: "message:" + intent.ID + ":1",
				ResourceID: intent.ID, ResourceVersion: intent.Version, RunAfter: source.Now(), MaxAttempts: 5})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, "UPDATE client_dispatch_gates SET last_campaign_accepted_at=$3 WHERE business_id=$1 AND client_id=$2", businessID, fixture.client.ID, source.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		next := source.Now().Add(167 * time.Hour)
		result, err := service.PrepareDispatch(ctx, claimIntent(intent.ID))
		if err != nil || result.Disposition != "deferred" || result.Reason != "campaign_frequency" || result.RetryAt == nil || !result.RetryAt.Equal(next) || result.Attempt.ID != "" {
			t.Fatalf("temporary reactivation frequency was not deferred: %+v error=%v", result, err)
		}
		source.Set(next)
		claimed := claimIntent(intent.ID)
		result, err = service.PrepareDispatch(ctx, claimed)
		if err != nil || result.Disposition != "prepared" {
			t.Fatalf("reactivation remained blocked at exact frequency boundary: %v", err)
		}
		completedCycle(fixture.client.ID, source.Now().Add(-24*time.Hour))
		if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			scope, err := service.lockDispatch(ctx, tx, claimed, source.Now(), result.Attempt.ID)
			if err != nil {
				return err
			}
			if outcome := evaluateDispatch(scope, source.Now()); outcome.Reason != "reactivation_cycle_changed" {
				t.Fatalf("prepared reactivation silently migrated its cycle: %+v", outcome)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("reminders require their own consent but not campaign frequency", func(t *testing.T) {
		fixture := create(true)
		current, err := service.GetReminderSettings(ctx, ownerID, businessID)
		if err != nil {
			t.Fatal(err)
		}
		settings, err := service.PutReminderSettings(ctx, ownerID, "", businessID, ReminderInput{Enabled: true, LeadMinutes: 60, TemplateID: reminderID, ExpectedVersion: &current.Version})
		if err != nil {
			t.Fatal(err)
		}
		appointmentID := httpapi.NewID()
		if _, err := db.Pool.Exec(ctx, `INSERT INTO appointments(id,business_id,client_id,professional_id,service_id,
			client_name_snapshot,professional_name_snapshot,service_name_snapshot,duration_minutes,start_at,end_at)
			SELECT $1,$2,$3,professional_id,service_id,'Cliente','Profissional','Servico',30,$4,$4::timestamptz+INTERVAL '30 minutes'
			FROM consumptions WHERE business_id=$2 LIMIT 1`, appointmentID, businessID, fixture.client.ID, source.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		var appointment reminderAppointment
		var reminder MessageIntent
		if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			var err error
			appointment, err = scanReminderAppointment(tx.QueryRow(ctx, "SELECT "+reminderAppointmentColumns+" FROM appointments WHERE id=$1", appointmentID))
			if err != nil {
				return err
			}
			_, _, err = planReminder(ctx, tx, settings, appointment, source.Now(), source.Now())
			if err != nil {
				return err
			}
			reminder, err = scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE appointment_id=$1", appointmentID))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		reminderClaim := claimIntent(reminder.ID)
		result, err := service.PrepareDispatch(ctx, reminderClaim)
		if err != nil || result.Reason != "consent_required" || result.Disposition != "excluded" {
			t.Fatalf("campaign consent authorized a reminder: %+v error=%v", result, err)
		}
		if _, err := service.RecordConsent(ctx, ownerID, "", businessID, fixture.client.ID, ConsentInput{Purpose: Reminder, State: "granted",
			Source: "Autorizacao de lembrete", OccurredAt: source.Now().Format(time.RFC3339), Destination: fixture.client.Phone,
			ExpectedDestinationVersion: fixture.client.DestinationVersion, ExpectedVersion: new(int64(0))}); err != nil {
			t.Fatal(err)
		}
		campaignPrepared, err := service.PrepareDispatch(ctx, fixture.claim)
		if err != nil || campaignPrepared.Disposition != "prepared" {
			t.Fatalf("campaign fixture did not reserve its own gate: %v", err)
		}
		if _, err := db.Pool.Exec(ctx, "UPDATE client_dispatch_gates SET last_campaign_accepted_at=$3 WHERE business_id=$1 AND client_id=$2", businessID, fixture.client.ID, source.Now()); err != nil {
			t.Fatal(err)
		}
		if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			_, _, err := planReminder(ctx, tx, settings, appointment, source.Now(), source.Now())
			return err
		}); err != nil {
			t.Fatal(err)
		}
		result, err = service.PrepareDispatch(ctx, claimIntent(reminder.ID))
		if err != nil || result.Disposition != "prepared" || result.tokens.confirm == "" || result.tokens.cancel == "" {
			t.Fatalf("eligible reminder was blocked by campaign gating: %v", err)
		}
		var tokenCount int
		var reserved string
		if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM reminder_reply_tokens WHERE attempt_id=$1),reserved_campaign_attempt_id::text
			FROM client_dispatch_gates WHERE business_id=$2 AND client_id=$3`, result.Attempt.ID, businessID, fixture.client.ID).Scan(&tokenCount, &reserved); err != nil || tokenCount != 2 || reserved != campaignPrepared.Attempt.ID {
			t.Fatalf("reminder changed campaign reservation or lost atomic reply tokens: %v", err)
		}
	})
}

func TestDispatchTimeThresholdsDoNotOverflowAndKeepExactBoundaries(t *testing.T) {
	visit := time.Date(2026, 11, 1, 13, 0, 0, 123000, time.UTC)
	if !elapsedDaysBefore(visit.Add(7*24*time.Hour-time.Microsecond), visit, 7) || elapsedDaysBefore(visit.Add(7*24*time.Hour), visit, 7) ||
		!elapsedDaysBefore(time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), visit, 2147483647) {
		t.Fatal("elapsed inactivity threshold overflowed or lost precision")
	}
	scope := dispatchScope{Intent: MessageIntent{IntentInput: IntentInput{Kind: Reactivation}}, Channel: Channel{Active: true},
		Template: dispatchTemplate{Enabled: true, Purpose: Campaign, Category: "MARKETING", Approval: "APPROVED"}, Phone: "+5511992345678", Consent: true}
	accepted := visit
	scope.LastAccepted = &accepted
	before := evaluateDispatch(scope, visit.Add(168*time.Hour-time.Microsecond))
	if before.Reason != "campaign_frequency" || before.RetryAt == nil || !before.RetryAt.Equal(visit.Add(168*time.Hour)) {
		t.Fatal("reactivation frequency did not retain exact reevaluation")
	}
	scope.Intent.Kind = ScheduledCampaign
	if before := evaluateDispatch(scope, visit.Add(168*time.Hour-time.Microsecond)); before.Reason != "campaign_frequency" || before.RetryAt != nil {
		t.Fatal("one-off campaign was silently rescheduled")
	}
	if boundary := evaluateDispatch(scope, visit.Add(168*time.Hour)); boundary.Reason != "" {
		t.Fatal("exact 168-hour boundary remained blocked")
	}
}

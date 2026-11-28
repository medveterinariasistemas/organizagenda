package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func TestAutomationFailsClosedWithoutCompleteDependencies(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	for _, service := range []*Service{nil, {}, {DB: &store.Store{}}, {Clock: clock.Real{}, Graph: NewGraph(EnvironmentSecrets{})}} {
		if _, err := NewAutomation(service, logger); err == nil {
			t.Fatal("incomplete automation configuration was armed")
		}

	}
}

func TestIdleAutomationLeavesUnknownKindsUnclaimedAndStopsOnCancellation(t *testing.T) {
	database := testkit.NewDatabase(t)
	ctx := context.Background()
	businessID := httpapi.NewID()
	if _, err := database.Pool.Exec(ctx, "INSERT INTO businesses(id,name,timezone) VALUES($1,'Worker','UTC')", businessID); err != nil {
		t.Fatal(err)
	}
	source := clock.NewFake(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC))
	service := &Service{DB: &store.Store{Pool: database.Pool}, Clock: source, Graph: NewGraph(EnvironmentSecrets{})}
	automation, err := NewAutomation(service, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewAutomation(service, nil); err == nil {
		t.Fatal("automation without an error logger was armed")
	}
	if err := pgx.BeginFunc(ctx, database.Pool, func(tx pgx.Tx) error {
		_, _, err := jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: businessID, Kind: "unsupported_work",
			DedupeKey: "unsupported", ResourceID: httpapi.NewID(), ResourceVersion: 1, RunAfter: source.Now(), MaxAttempts: 5})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if worked, err := automation.RunOnce(ctx); err != nil || worked {
		t.Fatalf("unregistered work was claimed: worked=%v err=%v", worked, err)
	}
	if err := automation.process(ctx, jobs.Job{Kind: "unsupported_work"}); err == nil {
		t.Fatal("unsupported execution returned success")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := automation.Run(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("worker did not honor cancellation: %v", err)
	}
}

func testAutomationPipeline(t *testing.T, database *testkit.Database, service *Service, source *clock.Fake,
	create func(bool) dispatchFixture, newReminder func() (dispatchFixture, ReminderSettings, reminderAppointment),
	completedCycle func(string, time.Time) string, ownerID, businessID, templateID string, mode func(string), posts func() int32, drain func() templateSend) {
	t.Helper()
	ctx := context.Background()
	automation, err := NewAutomation(service, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	claims := map[string]jobs.Job{}
	claimJob := func(id, kind string) jobs.Job {
		t.Helper()
		if claim, ok := claims[id]; ok {
			return claim
		}
		current, err := automation.queue.Claim(ctx, httpapi.NewID(), []string{kind}, source.Now(), automationLease, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, claim := range current {
			claims[claim.ID] = claim
		}
		if claim, ok := claims[id]; ok {
			return claim
		}
		t.Fatalf("automation job %s was not claimable", id)
		return jobs.Job{}
	}
	t.Run("campaign scanner resumes and dispatch settles before campaign completion", func(t *testing.T) {
		mode("accept")
		first, second := create(true), create(true)
		sendAt := source.Now().Add(time.Second)
		command, err := service.CreateCampaign(ctx, ownerID, "", businessID, rand.Text(), CampaignInput{TemplateID: templateID,
			Audience: Audience{Mode: "clients", ClientIDs: []string{first.client.ID, second.client.ID}}, SendAt: sendAt.Format(time.RFC3339)})
		if err != nil {
			t.Fatal(err)
		}
		var campaign CampaignRecord
		if err := json.Unmarshal(command.Body, &campaign); err != nil {
			t.Fatal(err)
		}
		var scanID string
		if err := service.DB.Pool.QueryRow(ctx, "SELECT id::text FROM jobs WHERE dedupe_key=$1 AND business_id=$2",
			"campaign:"+campaign.ID, businessID).Scan(&scanID); err != nil {
			t.Fatal(err)
		}
		source.Set(sendAt)
		claim := claimJob(scanID, "campaign_scan")
		part, err := service.ProcessCampaignScan(ctx, claim, 1)
		if err != nil || part.Done || part.Queued != 1 {
			t.Fatalf("selection did not checkpoint one page: %+v %v", part, err)
		}
		if err := automation.process(ctx, claim); err != nil {
			t.Fatal(err)
		}
		current, err := service.GetCampaign(ctx, ownerID, businessID, campaign.ID)
		if err != nil || current.Status != "running" || current.Version != campaign.Version {
			t.Fatalf("queueing recipients completed or invalidated active campaign: %+v %v", current, err)
		}
		var dispatchIDs []string
		rows, err := service.DB.Pool.Query(ctx, `SELECT j.id::text FROM jobs j JOIN message_intents i ON i.id=j.resource_id
			WHERE i.campaign_id=$1 AND j.kind='message_dispatch' ORDER BY j.id`, campaign.ID)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			dispatchIDs = append(dispatchIDs, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(dispatchIDs) != 2 {
			t.Fatalf("selection did not enqueue exactly two immutable messages: %d", len(dispatchIDs))
		}
		before := posts()
		for _, id := range dispatchIDs {
			claim := claimJob(id, "message_dispatch")
			if err := automation.process(ctx, claim); err != nil {
				t.Fatal(err)
			}
			drain()
			if err := automation.process(ctx, claim); !errors.Is(err, jobs.ErrClaimLost) {
				t.Fatalf("settled capability was reconstructed: %v", err)
			}
		}
		if posts() != before+2 {
			t.Fatal("worker emitted duplicate provider calls")
		}
		var accepted int
		if err := service.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM message_attempts a
			JOIN message_intents i ON i.id=a.intent_id WHERE i.campaign_id=$1 AND a.state='accepted'`, campaign.ID).
			Scan(&accepted); err != nil || accepted != 2 {
			t.Fatalf("automation did not persist real adapter outcomes: count=%d err=%v", accepted, err)
		}
		source.Advance(time.Minute)
		var finalizeID string
		if err := service.DB.Pool.QueryRow(ctx, `SELECT id::text FROM jobs WHERE resource_id=$1 AND kind='campaign_scan' AND status='pending'`,
			campaign.ID).Scan(&finalizeID); err != nil {
			t.Fatal(err)
		}
		if err := automation.process(ctx, claimJob(finalizeID, "campaign_scan")); err != nil {
			t.Fatal(err)
		}
		current, err = service.GetCampaign(ctx, ownerID, businessID, campaign.ID)
		if err != nil || current.Status != "completed" || current.Version != campaign.Version {
			t.Fatalf("known settled campaign did not complete: %+v %v", current, err)
		}
	})
	t.Run("typed inbox routing reads durable resource instead of claim hints", func(t *testing.T) {
		fixture := create(true)
		mode("accept")
		if err := automation.process(ctx, fixture.claim); err != nil {
			t.Fatal(err)
		}
		drain()
		var messageID, correlation, channelID string
		if err := service.DB.Pool.QueryRow(ctx, `SELECT provider_message_id,opaque_correlation,channel_id::text
			FROM message_attempts WHERE intent_id=$1`, fixture.intent.ID).Scan(&messageID, &correlation, &channelID); err != nil {
			t.Fatal(err)
		}
		source.Advance(time.Second)
		raw := []byte(fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"id":"111","changes":[{"field":"messages","value":{
			"messaging_product":"whatsapp","metadata":{"phone_number_id":"222"},"statuses":[{"id":%q,"recipient_id":"5599991111222","status":"read",
			"timestamp":%q,"biz_opaque_callback_data":%q}]}}]}]}`, messageID, strconv.FormatInt(source.Now().Unix(), 10), correlation))
		receipt, err := service.ReceiveWebhook(ctx, channelID, signWebhook(raw, "fixture-app-secret"), raw)
		if err != nil {
			t.Fatal(err)
		}
		var jobID string
		if err := service.DB.Pool.QueryRow(ctx, `SELECT j.id::text FROM jobs j JOIN webhook_events e ON e.id=j.resource_id
			WHERE e.batch_id=$1`, receipt.BatchID).Scan(&jobID); err != nil {
			t.Fatal(err)
		}
		claim := claimJob(jobID, "webhook_event")
		claim.ResourceID = httpapi.NewID()
		if err := automation.process(ctx, claim); err != nil {
			t.Fatalf("typed status router trusted forged resource hint: %v", err)
		}
		var state string
		if err := service.DB.Pool.QueryRow(ctx, "SELECT state FROM message_attempts WHERE intent_id=$1", fixture.intent.ID).Scan(&state); err != nil || state != "read" {
			t.Fatalf("worker did not route read to reconciliation: %s %v", state, err)
		}
	})
	t.Run("reactivation runner preserves the authorized original attendance cycle", func(t *testing.T) {
		fixture := create(true)
		cycle := completedCycle(fixture.client.ID, source.Now().Add(-48*time.Hour))
		current, err := service.GetReactivationRule(ctx, ownerID, businessID)
		if err != nil {
			t.Fatal(err)
		}
		rule, err := service.PutReactivationRule(ctx, ownerID, "", businessID, ReactivationInput{Enabled: true, InactiveDays: 1,
			TemplateID: templateID, ExpectedVersion: &current.Version})
		if err != nil {
			t.Fatal(err)
		}
		var scanID string
		if err := service.DB.Pool.QueryRow(ctx, `SELECT id::text FROM jobs WHERE resource_id=$1 AND resource_version=$2
			AND kind='reactivation_scan' AND status='pending'`, rule.ID, rule.Version).Scan(&scanID); err != nil {
			t.Fatal(err)
		}
		if err := automation.process(ctx, claimJob(scanID, "reactivation_scan")); err != nil {
			t.Fatal(err)
		}
		var dispatchID string
		if err := service.DB.Pool.QueryRow(ctx, `SELECT j.id::text FROM message_intents i JOIN jobs j ON j.resource_id=i.id
			WHERE i.client_id=$1 AND i.cycle_appointment_id=$2 AND i.configuration_version=$3 AND i.authorizer_id=$4
			AND j.kind='message_dispatch' AND j.status='pending'`, fixture.client.ID, cycle, rule.Version, ownerID).Scan(&dispatchID); err != nil {
			t.Fatal(err)
		}
		mode("accept")
		if err := automation.process(ctx, claimJob(dispatchID, "message_dispatch")); err != nil {
			t.Fatal(err)
		}
		drain()
		var consumed bool
		if err := service.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM message_attempts
			WHERE client_id=$1 AND cycle_appointment_id=$2 AND state='accepted' AND acceptance_applied_at IS NOT NULL)`,
			fixture.client.ID, cycle).Scan(&consumed); err != nil || !consumed {
			t.Fatalf("worker did not consume its original cycle: %v", err)
		}
	})
	t.Run("both reminder planners converge and typed buttons confirm the actual reservation", func(t *testing.T) {
		fixture, settings, appointment := newReminder()
		var scanID string
		if err := service.DB.Pool.QueryRow(ctx, `SELECT id::text FROM jobs WHERE resource_id=$1 AND resource_version=$2
			AND kind='reminder_settings_scan' AND status='pending'`, settings.ID, settings.Version).Scan(&scanID); err != nil {
			t.Fatal(err)
		}
		if err := automation.process(ctx, claimJob(scanID, "reminder_settings_scan")); err != nil {
			t.Fatal(err)
		}
		var plan jobs.Job
		if err := pgx.BeginFunc(ctx, service.DB.Pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO reminder_evaluations(business_id,appointment_id,schedule_revision,evaluated_at)
				VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, businessID, appointment.ID, appointment.Revision, source.Now()); err != nil {
				return err
			}
			var err error
			plan, _, err = jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: businessID, Kind: "reminder_plan",
				DedupeKey: "worker_reminder:" + appointment.ID, ResourceID: appointment.ID, ResourceVersion: appointment.Revision,
				RunAfter: source.Now(), MaxAttempts: 5})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := automation.process(ctx, claimJob(plan.ID, "reminder_plan")); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := service.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM message_intents WHERE appointment_id=$1", appointment.ID).
			Scan(&count); err != nil || count != 1 {
			t.Fatalf("planner runners duplicated the logical reminder: %d %v", count, err)
		}
		mode("accept")
		if err := automation.process(ctx, fixture.claim); err != nil {
			t.Fatal(err)
		}
		outgoing := drain()
		token := ""
		for _, component := range outgoing.Template.Components {
			if component.Type == "button" && component.Index == "0" && len(component.Parameters) == 1 {
				token = component.Parameters[0].Payload
			}
		}
		if token == "" {
			t.Fatal("runtime reminder omitted its actual confirm capability")
		}
		var messageID, channelID string
		var accepted *time.Time
		if err := service.DB.Pool.QueryRow(ctx, `SELECT a.provider_message_id,a.channel_id::text,g.last_campaign_accepted_at
			FROM message_attempts a JOIN client_dispatch_gates g ON g.business_id=a.business_id AND g.client_id=a.client_id
			WHERE a.intent_id=$1`, fixture.intent.ID).Scan(&messageID, &channelID, &accepted); err != nil || accepted != nil {
			t.Fatalf("reminder modified campaign frequency: %v", err)
		}
		source.Advance(time.Second)
		raw := []byte(fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"id":"111","changes":[{"field":"messages","value":{
			"messaging_product":"whatsapp","metadata":{"phone_number_id":"222"},"messages":[{"id":%q,"from":"5599991111222",
			"timestamp":%q,"type":"button","context":{"id":%q},"button":{"payload":%q,"text":"Confirmar"}}]}}]}]}`,
			"wamid.worker-button."+rand.Text(), strconv.FormatInt(source.Now().Unix(), 10), messageID, token))
		receipt, err := service.ReceiveWebhook(ctx, channelID, signWebhook(raw, "fixture-app-secret"), raw)
		if err != nil {
			t.Fatal(err)
		}
		var eventJobID string
		if err := service.DB.Pool.QueryRow(ctx, `SELECT j.id::text FROM jobs j JOIN webhook_events e ON e.id=j.resource_id
			WHERE e.batch_id=$1`, receipt.BatchID).Scan(&eventJobID); err != nil {
			t.Fatal(err)
		}
		if err := automation.process(ctx, claimJob(eventJobID, "webhook_event")); err != nil {
			t.Fatal(err)
		}
		var state string
		var revision int64
		if err := service.DB.Pool.QueryRow(ctx, "SELECT status,schedule_revision FROM appointments WHERE id=$1", appointment.ID).
			Scan(&state, &revision); err != nil || state != "confirmed" || revision != appointment.Revision {
			t.Fatalf("worker button did not confirm the bound reservation: %s/%d %v", state, revision, err)
		}
	})
	t.Run("prepared owner is never renewed into another submission", func(t *testing.T) {
		fixture := create(true)
		prepared, err := service.PrepareDispatch(ctx, fixture.claim)
		if err != nil || prepared.Disposition != "prepared" {
			t.Fatalf("prepared worker fixture failed: %+v %v", prepared, err)
		}
		before := posts()
		if err := automation.process(ctx, fixture.claim); !errors.Is(err, jobs.ErrClaimLost) {
			t.Fatalf("runner reconstructed old live capability: %v", err)
		}
		if err := automation.retryUnprepared(ctx, fixture.claim, "automation_failed"); !errors.Is(err, jobs.ErrUnsafeRetry) {
			t.Fatalf("generic runner retried durable preparation: %v", err)
		}
		if posts() != before {
			t.Fatal("another POST followed prepared ownership")
		}
		source.Advance(5 * time.Minute)
		if _, err := service.ReconcileOrphan(ctx, fixture.claim); err != nil {
			t.Fatal(err)
		}
		var state string
		if err := service.DB.Pool.QueryRow(ctx, "SELECT state FROM message_attempts WHERE id=$1", prepared.Attempt.ID).Scan(&state); err != nil || state != "unknown" {
			t.Fatalf("prepared orphan did not preserve uncertainty: %s %v", state, err)
		}
	})
	t.Run("pagination beyond the retry limit remains a single owned selection", func(t *testing.T) {
		tag := rand.Text()
		rows, err := service.DB.Pool.Query(ctx, `INSERT INTO clients(id,business_id,name,phone)
			SELECT gen_random_uuid(),$1,$2,NULL FROM generate_series(1,601) RETURNING id::text`,
			businessID, tag)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(ids) != 601 {
			t.Fatal("pagination fixture did not contain 601 clients")
		}
		due := source.Now().Add(time.Second)
		command, err := service.CreateCampaign(ctx, ownerID, "", businessID, rand.Text(), CampaignInput{TemplateID: templateID,
			Audience: Audience{Mode: "clients", ClientIDs: ids}, SendAt: due.Format(time.RFC3339)})
		if err != nil {
			t.Fatal(err)
		}
		var campaign CampaignRecord
		if err := json.Unmarshal(command.Body, &campaign); err != nil {
			t.Fatal(err)
		}
		var id string
		if err := service.DB.Pool.QueryRow(ctx, "SELECT id::text FROM jobs WHERE resource_id=$1 AND kind='campaign_scan'", campaign.ID).
			Scan(&id); err != nil {
			t.Fatal(err)
		}
		defer func() {
			// Keep later bounded claim probes independent of this synthetic batch.
			if _, err := service.DB.Pool.Exec(ctx, `UPDATE jobs SET status='canceled',cancel_requested=true
				WHERE business_id=$1 AND kind='message_dispatch' AND prepared_attempt_id IS NULL AND status IN ('pending','running')
				AND resource_id IN (SELECT id FROM message_intents WHERE campaign_id=$2)`, businessID, campaign.ID); err != nil {
				t.Error(err)
			}
		}()
		source.Set(due)
		claim := claimJob(id, "campaign_scan")
		if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
				t.Error(err)
			}
		}()
		if result, err := service.ProcessCampaignScan(ctx, claim, 100); err == nil || result != (CampaignScanResult{}) {
			t.Fatalf("scanner returned successful selection without audit: %+v %v", result, err)
		}
		var count int
		if err := service.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM message_intents WHERE campaign_id=$1", campaign.ID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("failed scanner persisted an unaudited page: %d %v", count, err)
		}
		if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
			t.Fatal(err)
		}
		if err := automation.process(ctx, claim); err != nil {
			t.Fatal(err)
		}
		var attempts, queued int
		var state string
		if err := service.DB.Pool.QueryRow(ctx, `SELECT attempts,status,
			(SELECT count(*) FROM message_intents WHERE campaign_id=$2) FROM jobs WHERE id=$1`, claim.ID, campaign.ID).
			Scan(&attempts, &state, &queued); err != nil || attempts != 1 || state != "done" || queued != 601 {
			t.Fatalf("pagination was exhausted as retries: attempts=%d state=%s queued=%d err=%v", attempts, state, queued, err)
		}
		current, err := service.GetCampaign(ctx, ownerID, businessID, campaign.ID)
		if err != nil || current.Status != "running" || current.Version != campaign.Version {
			t.Fatalf("pending dispatches lost their active source: %+v %v", current, err)
		}
		if _, err := service.CancelCampaign(ctx, ownerID, "", businessID, campaign.ID, rand.Text(), campaign.Version); err != nil {
			t.Fatal(err)
		}
		var dispatchID string
		if err := service.DB.Pool.QueryRow(ctx, `SELECT j.id::text FROM jobs j JOIN message_intents i ON i.id=j.resource_id
			WHERE i.campaign_id=$1 AND j.kind='message_dispatch' ORDER BY j.id LIMIT 1`, campaign.ID).Scan(&dispatchID); err != nil {
			t.Fatal(err)
		}
		before := posts()
		if err := automation.process(ctx, claimJob(dispatchID, "message_dispatch")); err != nil {
			t.Fatal(err)
		}
		if posts() != before {
			t.Fatal("canceling a queued campaign still emitted a POST")
		}
		var intentReason string
		if err := service.DB.Pool.QueryRow(ctx, "SELECT i.reason FROM message_intents i JOIN jobs j ON j.resource_id=i.id WHERE j.id=$1", dispatchID).
			Scan(&intentReason); err != nil || intentReason != "campaign_canceled" {
			t.Fatalf("queued cancellation was not explicit: %q %v", intentReason, err)
		}
		source.Advance(time.Minute)
		var followupID string
		if err := service.DB.Pool.QueryRow(ctx, "SELECT id::text FROM jobs WHERE resource_id=$1 AND kind='campaign_scan' AND status='pending'",
			campaign.ID).Scan(&followupID); err != nil {
			t.Fatal(err)
		}
		if err := automation.process(ctx, claimJob(followupID, "campaign_scan")); err != nil {
			t.Fatalf("canceled source did not settle its obsolete follow-up: %v", err)
		}
		if err := service.DB.Pool.QueryRow(ctx, "SELECT status FROM jobs WHERE id=$1", followupID).Scan(&state); err != nil || state != "done" {
			t.Fatalf("canceled campaign scanner kept recurring: %s %v", state, err)
		}
	})
}

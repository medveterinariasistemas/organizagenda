package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/testkit"
)

func testBoundedSubmission(t *testing.T, database *testkit.Database, service *Service, source *clock.Fake,
	create func(bool) dispatchFixture, claimIntent func(string) jobs.Job, completedCycle func(string, time.Time) string, ownerID, businessID, templateID string) {
	t.Helper()
	ctx := context.Background()
	db := service.DB
	original := service.Graph
	defer func() { service.Graph = original }()
	var calls atomic.Int32
	var mode atomic.Value
	mode.Store("accept")
	var snapshotMode atomic.Value
	snapshotMode.Store("healthy")
	var advanceTo atomic.Pointer[time.Time]
	var postBarrier atomic.Pointer[providerPostBarrier]
	requests := make(chan templateSend, 100)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			if strings.HasSuffix(r.URL.Path, "/phone_numbers") {
				status := "CONNECTED"
				if snapshotMode.Load().(string) == "offline" {
					status = "DISCONNECTED"
				}
				json.NewEncoder(w).Encode(map[string]any{"data": []ProviderPhone{{ID: "222", DisplayPhoneNumber: "+5511999999999",
					VerifiedName: "Fixture", Status: status, VerificationStatus: "VERIFIED"}}})
			} else {
				models := fixtureTemplates()
				switch snapshotMode.Load().(string) {
				case "approval_revoked":
					models[0].Status = "REJECTED"
					models[1].Status = "REJECTED"
				case "content_changed":
					models[0].Components[0].Text += " Novo conteudo."
					models[1].Components[0].Text += " Novo conteudo."
				case "category_changed":
					models[0].Category = "AUTHENTICATION"
					models[1].Category = "MARKETING"
				case "language_changed":
					models[0].Language = "en_US"
					models[1].Language = "en_US"
				case "missing":
					models = []ProviderTemplate{}
				}
				json.NewEncoder(w).Encode(map[string]any{"data": models})
				if instant := advanceTo.Swap(nil); instant != nil {
					source.Set(*instant)
				}
			}
			return
		}
		if r.URL.Path != "/v26.0/222/messages" || r.URL.RawQuery != "" ||
			r.Header.Get("Authorization") != "Bearer "+"fixture-token" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("submission violated official versioned path/header contract")
		}
		index := calls.Add(1)
		var input templateSend
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			t.Error(err)
		}
		requests <- input
		if barrier := postBarrier.Swap(nil); barrier != nil {
			close(barrier.entered)
			select {
			case <-barrier.release:
			case <-r.Context().Done():
				return
			}
		}
		switch mode.Load().(string) {
		case "rate_limit":
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":{"code":130429}}`)
		case "uncertain":
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":{"code":2}}`)
		default:
			response := map[string]any{"messaging_product": "whatsapp",
				"messages": []map[string]string{{"id": fmt.Sprintf("wamid.submission.%d", index)}},
				"contacts": []map[string]string{{"input": input.To, "wa_id": "5599991111222"}}}
			if mode.Load().(string) == "accept_without_identity" {
				delete(response, "contacts")
			}
			json.NewEncoder(w).Encode(response)
		}
	}))
	defer server.Close()
	graph := *original
	graph.base, graph.client = server.URL+"/"+GraphVersion, server.Client()
	service.Graph = &graph
	prepare := func(fixture dispatchFixture) PreparedDispatch {
		t.Helper()
		result, err := service.PrepareDispatch(ctx, fixture.claim)
		if err != nil || result.Disposition != "prepared" {
			t.Fatalf("submission fixture did not prepare: %+v %v", result, err)
		}
		return result
	}
	newReminder := func() (dispatchFixture, ReminderSettings, reminderAppointment) {
		t.Helper()
		fixture := create(true)
		current, err := service.GetReminderSettings(ctx, ownerID, businessID)
		if err != nil {
			t.Fatal(err)
		}
		settings, err := service.PutReminderSettings(ctx, ownerID, "", businessID, ReminderInput{Enabled: true, LeadMinutes: 60,
			TemplateID: current.TemplateID, ExpectedVersion: &current.Version})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.RecordConsent(ctx, ownerID, "", businessID, fixture.client.ID, ConsentInput{Purpose: Reminder, State: "granted",
			Source: "Autorizacao de lembrete", OccurredAt: source.Now().Format(time.RFC3339), Destination: fixture.client.Phone,
			ExpectedDestinationVersion: fixture.client.DestinationVersion, ExpectedVersion: new(int64(0))}); err != nil {
			t.Fatal(err)
		}
		appointmentID, professionalID := httpapi.NewID(), httpapi.NewID()
		if _, err := db.Pool.Exec(ctx, "INSERT INTO professionals(id,business_id,name) VALUES($1,$2,'Profissional de envio')", professionalID, businessID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO appointments(id,business_id,client_id,professional_id,service_id,
			client_name_snapshot,professional_name_snapshot,service_name_snapshot,duration_minutes,start_at,end_at)
			SELECT $1,$2,$3,$4,service_id,'Cliente','Profissional','Servico',30,$5,$5::timestamptz+INTERVAL '30 minutes'
			FROM consumptions WHERE business_id=$2 LIMIT 1`, appointmentID, businessID, fixture.client.ID, professionalID, source.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		var appointment reminderAppointment
		if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			var err error
			appointment, err = scanReminderAppointment(tx.QueryRow(ctx, "SELECT "+reminderAppointmentColumns+" FROM appointments WHERE id=$1", appointmentID))
			if err != nil {
				return err
			}
			if _, _, err := planReminder(ctx, tx, settings, appointment, source.Now(), source.Now()); err != nil {
				return err
			}
			fixture.intent, err = scanIntent(tx.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE appointment_id=$1", appointmentID))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		fixture.claim = claimIntent(fixture.intent.ID)
		return fixture, settings, appointment
	}
	t.Run("copied capability submits only once and stores acceptance not delivery", func(t *testing.T) {
		mode.Store("accept")
		fixture := create(true)
		prepared := prepare(fixture)
		before := calls.Load()
		var wait sync.WaitGroup
		var accepted, consumed atomic.Int32
		for range 8 {
			wait.Go(func() {
				result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
				if errors.Is(err, ErrSubmissionConsumed) {
					consumed.Add(1)
				} else if err == nil && result.State == "accepted" && result.ProviderRecipientID == "5599991111222" {
					accepted.Add(1)
				} else {
					t.Errorf("unexpected submission result: %+v %v", result, err)
				}
			})
		}
		wait.Wait()
		if calls.Load() != before+1 || accepted.Load() != 1 || consumed.Load() != 7 {
			t.Fatalf("capability allowed repeat submission: calls=%d accepted=%d consumed=%d", calls.Load()-before, accepted.Load(), consumed.Load())
		}
		input := <-requests
		if input.To != strings.TrimPrefix(fixture.client.Phone, "+") || input.MessagingProduct != "whatsapp" || input.Type != "template" ||
			input.Correlation != prepared.Attempt.Correlation || strings.Contains(input.Correlation, fixture.client.Phone) ||
			len(input.Template.Components) != 1 || len(input.Template.Components[0].Parameters) != 2 ||
			input.Template.Components[0].Parameters[0].Text != "Gate" || input.Template.Components[0].Parameters[1].Text != "Negocio A" {
			t.Fatalf("template payload is not the reviewed safe projection: %+v", input)
		}
		var state, intentState, jobState, recipient string
		var acceptedAt, appliedAt, counter *time.Time
		var deliveredAt *time.Time
		var reserved *string
		if err := db.Pool.QueryRow(ctx, `SELECT a.state,i.status,j.status,a.provider_recipient_id,a.accepted_at,a.acceptance_applied_at,
			a.delivered_at,g.last_campaign_accepted_at,g.reserved_campaign_attempt_id::text FROM message_attempts a
			JOIN message_intents i ON i.id=a.intent_id JOIN jobs j ON j.prepared_attempt_id=a.id
			JOIN client_dispatch_gates g ON g.business_id=a.business_id AND g.client_id=a.client_id WHERE a.id=$1`, prepared.Attempt.ID).
			Scan(&state, &intentState, &jobState, &recipient, &acceptedAt, &appliedAt, &deliveredAt, &counter, &reserved); err != nil ||
			state != "accepted" || intentState != "submitted" || jobState != "done" || recipient == input.To ||
			acceptedAt == nil || appliedAt == nil || counter == nil || !counter.Equal(*acceptedAt) || deliveredAt != nil || reserved != nil {
			t.Fatalf("acceptance projection/counter was not atomic and distinct from delivery: %v", err)
		}
	})
	t.Run("revoked consent prevents the POST and releases only this reservation", func(t *testing.T) {
		fixture := create(true)
		prepared := prepare(fixture)
		before := calls.Load()
		if _, err := service.RecordConsent(ctx, ownerID, "", businessID, fixture.client.ID, ConsentInput{Purpose: Campaign, State: "revoked",
			Source: "Revogacao presencial", OccurredAt: source.Now().Format(time.RFC3339), Destination: fixture.client.Phone,
			ExpectedDestinationVersion: fixture.client.DestinationVersion, ExpectedVersion: &fixture.consent.Version}); err != nil {
			t.Fatal(err)
		}
		result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
		if err != nil || result.State != "rejected" || result.Reason != "consent_required" || calls.Load() != before {
			t.Fatalf("revoked consent reached the provider: %+v %v", result, err)
		}
		var state string
		var reserved *string
		if err := db.Pool.QueryRow(ctx, `SELECT i.status,g.reserved_campaign_attempt_id::text FROM message_intents i JOIN client_dispatch_gates g
			ON g.business_id=i.business_id AND g.client_id=i.client_id WHERE i.id=$1`, fixture.intent.ID).Scan(&state, &reserved); err != nil || state != "skipped" || reserved != nil {
			t.Fatalf("preflight exclusion did not commit: %v", err)
		}
	})
	t.Run("reminder payload binds distinct buttons and never consumes campaign frequency", func(t *testing.T) {
		mode.Store("accept")
		fixture, _, appointment := newReminder()
		prepared := prepare(fixture)
		result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
		input := <-requests
		if err != nil || result.State != "accepted" || len(input.Template.Components) != 3 ||
			input.Template.Components[0].Parameters[1].Text != appointment.Start.Format("02/01/2006") ||
			input.Template.Components[0].Parameters[2].Text != appointment.Start.Format("15:04") ||
			input.Template.Components[1].Parameters[0].Payload != prepared.tokens.confirm ||
			input.Template.Components[2].Parameters[0].Payload != prepared.tokens.cancel {
			t.Fatalf("reminder did not submit the reviewed bound button payload: %v", err)
		}
		var acceptedAt *time.Time
		if err := db.Pool.QueryRow(ctx, "SELECT last_campaign_accepted_at FROM client_dispatch_gates WHERE business_id=$1 AND client_id=$2",
			businessID, fixture.client.ID).Scan(&acceptedAt); err != nil || acceptedAt != nil {
			t.Fatalf("reminder consumed campaign frequency: %v", err)
		}
	})
	t.Run("provider preflight cannot cross appointment start", func(t *testing.T) {
		fixture, _, appointment := newReminder()
		prepared := prepare(fixture)
		advanceTo.Store(&appointment.Start)
		before := calls.Load()
		result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
		if err != nil || result.State != "rejected" || result.Reason != "appointment_started" || calls.Load() != before {
			t.Fatalf("provider read allowed a reminder after its boundary: %+v %v", result, err)
		}
	})
	t.Run("changed reminder configuration refreshes only proven unsent attempts", func(t *testing.T) {
		mode.Store("accept")
		fixture, settings, _ := newReminder()
		old := prepare(fixture)
		settings, err := service.PutReminderSettings(ctx, ownerID, "", businessID, ReminderInput{Enabled: true, LeadMinutes: 59,
			TemplateID: settings.TemplateID, ExpectedVersion: &settings.Version})
		if err != nil {
			t.Fatal(err)
		}
		before := calls.Load()
		result, err := service.SubmitDispatch(ctx, fixture.claim, old)
		if err != nil || result.State != "rejected" || result.Reason != "reminders_changed" || calls.Load() != before {
			t.Fatalf("old configuration reached submission: %+v %v", result, err)
		}
		var refreshID string
		if err := db.Pool.QueryRow(ctx, `SELECT id::text FROM jobs WHERE business_id=$1 AND dedupe_key=$2 AND kind='reminder_settings_scan'
			AND resource_id=$3 AND resource_version=$4`, businessID, "rejected_refresh:"+old.Attempt.ID, settings.ID, settings.Version).Scan(&refreshID); err != nil {
			t.Fatalf("new configuration lost its replan after prior prepared work: %v", err)
		}
		source.Advance(time.Minute)
		claims, err := (&jobs.Queue{Pool: db.Pool}).Claim(ctx, httpapi.NewID(), []string{"reminder_settings_scan"}, source.Now(), 5*time.Minute, 100)
		if err != nil {
			t.Fatal(err)
		}
		processed := false
		for _, claim := range claims {
			if claim.ID == refreshID {
				if _, err := service.ProcessReminderPlanning(ctx, claim, 100); err != nil {
					t.Fatal(err)
				}
				processed = true
			}
		}
		if !processed {
			t.Fatal("refresh was not claimed")
		}
		fixture.claim = claimIntent(fixture.intent.ID)
		next := prepare(fixture)
		if next.Attempt.Number != 2 || next.tokens.confirm == old.tokens.confirm || next.tokens.cancel == old.tokens.cancel {
			t.Fatal("configuration refresh reused immutable reply capability or reset attempts")
		}
		result, err = service.SubmitDispatch(ctx, fixture.claim, next)
		<-requests
		if err != nil || result.State != "accepted" {
			t.Fatalf("proven unsent reminder could not use current configuration: %+v %v", result, err)
		}
	})
	t.Run("appointment reply processing", func(t *testing.T) {
		testAppointmentReplies(t, database, service, source, ownerID, func(submit bool) replyFixture {
			mode.Store("accept")
			fixture, _, appointment := newReminder()
			prepared := prepare(fixture)
			var result SubmissionResult
			if submit {
				var err error
				result, err = service.SubmitDispatch(ctx, fixture.claim, prepared)
				<-requests
				if err != nil || result.State != "accepted" {
					t.Fatalf("reply fixture could not submit: %v", err)
				}
			}
			return replyFixture{fixture, prepared, result, appointment}
		})
	})
	t.Run("message reconciliation", func(t *testing.T) {
		testMessageReconciliation(t, database, service, source, func(requested string, reactivate bool) statusFixture {
			fixture := create(true)
			if reactivate {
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
				if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
					var err error
					fixture.intent, _, err = queueReactivation(ctx, tx, rule, reactivationCandidate{ClientID: fixture.client.ID, CycleID: cycle}, source.Now())
					return err
				}); err != nil {
					t.Fatal(err)
				}
				fixture.claim = claimIntent(fixture.intent.ID)
			}
			prepared := prepare(fixture)
			mode.Store(requested)
			var sent SubmissionResult
			if requested != "prepared" {
				var err error
				sent, err = service.SubmitDispatch(ctx, fixture.claim, prepared)
				<-requests
				if err != nil {
					t.Fatal(err)
				}
			}
			return statusFixture{fixture, prepared, sent}
		}, claimIntent, completedCycle, calls.Load, func(value string) { mode.Store(value) }, func() { <-requests })
	})
	t.Run("typed automation pipeline", func(t *testing.T) {
		testAutomationPipeline(t, database, service, source, create, newReminder, completedCycle, ownerID, businessID, templateID,
			func(value string) { mode.Store(value) }, calls.Load, func() templateSend { return <-requests })
	})
	t.Run("communication history", func(t *testing.T) {
		testCommunicationHistory(t, service, source, create, claimIntent, ownerID, businessID,
			func(value string) { mode.Store(value) }, func() { <-requests })
	})
	t.Run("official channel contracts", func(t *testing.T) {
		testOfficialChannelContracts(t, service, create, newReminder, prepare,
			func(value string) { mode.Store(value) }, func(value string) { snapshotMode.Store(value) }, calls.Load,
			func() templateSend { return <-requests })
	})
	t.Run("dispatch mutation serialization", func(t *testing.T) {
		mode.Store("accept")
		testDispatchMutationSerialization(t, service, source, create, newReminder, prepare, claimIntent,
			func(barrier *providerPostBarrier) { postBarrier.Store(barrier) }, calls.Load, func() { <-requests })
	})
	t.Run("shared campaign frequency", func(t *testing.T) {
		mode.Store("accept")
		testCampaignFrequency(t, service, source, create, claimIntent, completedCycle, calls.Load, func() { <-requests })
	})
	t.Run("independent worker restart", func(t *testing.T) {
		testDispatchRestart(t, database, service, source, create, func(value string) { mode.Store(value) },
			func(barrier *providerPostBarrier) { postBarrier.Store(barrier) }, calls.Load, func() templateSend { return <-requests })
	})
	t.Run("reminder scheduling semantics", func(t *testing.T) {
		mode.Store("accept")
		testReminderSubmissionSemantics(t, service, source, newReminder, prepare, claimIntent, calls.Load, func() { <-requests })
	})
	t.Run("completed attendance and reactivation serialization", func(t *testing.T) {
		mode.Store("accept")
		testCompletionDispatchSerialization(t, database, service, source, create, claimIntent, completedCycle,
			func(barrier *providerPostBarrier) { postBarrier.Store(barrier) }, calls.Load, func() { <-requests })
	})
	t.Run("server uncertainty remains blocked after eight days", func(t *testing.T) {
		mode.Store("uncertain")
		fixture := create(true)
		prepared := prepare(fixture)
		before := calls.Load()
		result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
		<-requests
		if err != nil || result.State != "unknown" || result.RetryAt != nil {
			t.Fatalf("server error was mistaken for a safe retry: %+v %v", result, err)
		}
		var reserved, state, jobState string
		var safe bool
		if err := db.Pool.QueryRow(ctx, `SELECT g.reserved_campaign_attempt_id::text,a.state,a.safe_to_retry,j.status
			FROM message_attempts a JOIN jobs j ON j.prepared_attempt_id=a.id
			JOIN client_dispatch_gates g ON g.business_id=a.business_id AND g.client_id=a.client_id WHERE a.id=$1`, prepared.Attempt.ID).
			Scan(&reserved, &state, &safe, &jobState); err != nil || reserved != prepared.Attempt.ID || state != "unknown" || safe || jobState != "unknown" {
			t.Fatalf("unknown result lost its durable reservation: %v", err)
		}
		source.Advance(8 * 24 * time.Hour)
		claims, err := (&jobs.Queue{Pool: db.Pool}).Claim(ctx, httpapi.NewID(), []string{"message_dispatch"}, source.Now(), time.Minute, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, claim := range claims {
			if claim.ResourceID == fixture.intent.ID {
				t.Fatal("age authorized an uncertain retry")
			}
		}
		if _, err := service.SubmitDispatch(ctx, fixture.claim, prepared); !errors.Is(err, ErrSubmissionConsumed) {
			t.Fatal("uncertain live call could repeat")
		}
		var attempts int
		if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM message_attempts WHERE intent_id=$1", fixture.intent.ID).
			Scan(&attempts); err != nil || attempts != 1 || calls.Load() != before+1 {
			t.Fatalf("age or expired claim repeated an uncertain attempt/external call: %v", err)
		}
	})
	t.Run("proven rejection backs off and stops at five attempts", func(t *testing.T) {
		mode.Store("rate_limit")
		fixture := create(true)
		before := calls.Load()
		for number := 1; number <= maximumMessageAttempts; number++ {
			prepared := prepare(fixture)
			if prepared.Attempt.Number != int32(number) {
				t.Fatalf("retry changed logical intent or reset attempt number: %+v", prepared.Attempt)
			}
			result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
			<-requests
			if err != nil || result.State != "rejected" || result.Reason != "provider_rate_limited" {
				t.Fatalf("explicit rejection lost its classification: %+v %v", result, err)
			}
			if number == maximumMessageAttempts {
				if result.RetryAt != nil {
					t.Fatal("bounded retry scheduled a sixth submission")
				}
				break
			}
			expected := source.Now().Add(time.Minute * time.Duration(1<<uint(number-1)))
			if result.RetryAt == nil || !result.RetryAt.Equal(expected) {
				t.Fatalf("retry did not preserve exponential backoff: %+v", result)
			}
			source.Set(*result.RetryAt)
			fixture.claim = claimIntent(fixture.intent.ID)
		}
		var count, pending int
		if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM message_attempts WHERE intent_id=$1),
			(SELECT count(*) FROM jobs WHERE resource_id=$1 AND status IN ('pending','running'))`, fixture.intent.ID).Scan(&count, &pending); err != nil ||
			count != maximumMessageAttempts || pending != 0 || calls.Load()-before != maximumMessageAttempts {
			t.Fatalf("attempt bound is not persistent: count=%d pending=%d err=%v", count, pending, err)
		}
	})
	t.Run("reactivation changes preserve backoff and consume only the original accepted cycle", func(t *testing.T) {
		mode.Store("rate_limit")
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
		candidate := reactivationCandidate{ClientID: fixture.client.ID, CycleID: cycle}
		queueCurrent := func(rule ReactivationRule) bool {
			t.Helper()
			queued := false
			if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
				var err error
				fixture.intent, queued, err = queueReactivation(ctx, tx, rule, candidate, source.Now())
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return queued
		}
		if !queueCurrent(rule) {
			t.Fatal("original cycle was not queued")
		}
		fixture.claim = claimIntent(fixture.intent.ID)
		old := prepare(fixture)
		result, err := service.SubmitDispatch(ctx, fixture.claim, old)
		<-requests
		if err != nil || result.RetryAt == nil {
			t.Fatalf("reactivation fixture did not get a proven rejection: %v", err)
		}
		nextAt := *result.RetryAt
		rule, err = service.PutReactivationRule(ctx, ownerID, "", businessID, ReactivationInput{Enabled: true, InactiveDays: 2,
			TemplateID: templateID, ExpectedVersion: &rule.Version})
		if err != nil || !queueCurrent(rule) {
			t.Fatalf("safe rejection could not refresh configuration: %v", err)
		}
		var runAfter time.Time
		if err := db.Pool.QueryRow(ctx, `SELECT run_after FROM jobs WHERE resource_id=$1 AND resource_version=$2 AND kind='message_dispatch'`,
			fixture.intent.ID, fixture.intent.Version).Scan(&runAfter); err != nil || !runAfter.Equal(nextAt) {
			t.Fatalf("rule refresh bypassed persistent backoff: %v", err)
		}
		source.Set(nextAt)
		fixture.claim = claimIntent(fixture.intent.ID)
		next := prepare(fixture)
		mode.Store("accept")
		result, err = service.SubmitDispatch(ctx, fixture.claim, next)
		<-requests
		if err != nil || result.State != "accepted" || next.Attempt.Number != 2 {
			t.Fatalf("current rule did not safely retry the same logical cycle: %+v %v", result, err)
		}
		var consumedCycle string
		if err := db.Pool.QueryRow(ctx, "SELECT cycle_appointment_id::text FROM message_attempts WHERE id=$1 AND accepted_at IS NOT NULL", next.Attempt.ID).
			Scan(&consumedCycle); err != nil || consumedCycle != cycle {
			t.Fatalf("acceptance consumed a different cycle: %v", err)
		}
		source.Advance(8 * 24 * time.Hour)
		rule, err = service.PutReactivationRule(ctx, ownerID, "", businessID, ReactivationInput{Enabled: true, InactiveDays: 3,
			TemplateID: templateID, ExpectedVersion: &rule.Version})
		if err != nil || queueCurrent(rule) {
			t.Fatalf("accepted cycle restarted after configuration change: %v", err)
		}
	})
	t.Run("retry rechecks the new destination consent instead of resending the old snapshot", func(t *testing.T) {
		mode.Store("rate_limit")
		fixture := create(true)
		prepared := prepare(fixture)
		result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
		<-requests
		if err != nil || result.RetryAt == nil {
			t.Fatalf("fixture was not safely rejected: %v", err)
		}
		clients := &crm.Service{DB: db}
		if _, err := clients.UpdateClient(ctx, ownerID, "", businessID, fixture.client.ID, crm.ClientUpdate{
			Phone: new("+5511987654321"), ExpectedVersion: fixture.client.Version}); err != nil {
			t.Fatal(err)
		}
		source.Set(*result.RetryAt)
		next := claimIntent(fixture.intent.ID)
		before := calls.Load()
		outcome, err := service.PrepareDispatch(ctx, next)
		if err != nil || outcome.Disposition != "excluded" || outcome.Reason != "consent_required" || calls.Load() != before {
			t.Fatalf("safe retry bypassed destination consent: %+v %v", outcome, err)
		}
		var status string
		if err := db.Pool.QueryRow(ctx, "SELECT status FROM message_intents WHERE id=$1", fixture.intent.ID).Scan(&status); err != nil || status != "skipped" {
			t.Fatalf("retry exclusion was not persistent: %v", err)
		}
	})
	t.Run("audit failure after acceptance never authorizes another HTTP call", func(t *testing.T) {
		mode.Store("accept")
		fixture := create(true)
		prepared := prepare(fixture)
		before := calls.Load()
		func() {
			if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
					t.Fatal(err)
				}
			}()
			result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
			<-requests
			if err == nil || result.State != "unknown" || result.Reason != "submission_persistence_uncertain" || calls.Load() != before+1 {
				t.Fatalf("failed persistence was represented as known acceptance: %+v %v", result, err)
			}
		}()
		if _, err := service.SubmitDispatch(ctx, fixture.claim, prepared); !errors.Is(err, ErrSubmissionConsumed) || calls.Load() != before+1 {
			t.Fatal("failed commit allowed a repeated submission")
		}
		var state, reserved string
		var acceptedAt *time.Time
		if err := db.Pool.QueryRow(ctx, `SELECT a.state,a.accepted_at,g.reserved_campaign_attempt_id::text FROM message_attempts a
			JOIN client_dispatch_gates g ON g.business_id=a.business_id AND g.client_id=a.client_id WHERE a.id=$1`, prepared.Attempt.ID).
			Scan(&state, &acceptedAt, &reserved); err != nil || state != "prepared" || acceptedAt != nil || reserved != prepared.Attempt.ID {
			t.Fatalf("rollback destroyed the durable uncertainty boundary: %v", err)
		}
	})
	t.Run("acceptance helper never regresses a later counter or releases another reservation", func(t *testing.T) {
		fixture := create(true)
		prepared := prepare(fixture)
		future := source.Now().Add(8 * 24 * time.Hour)
		var other PreparedAttempt
		if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE message_attempts SET state='rejected',safe_to_retry=true WHERE id=$1", prepared.Attempt.ID); err != nil {
				return err
			}
			if err := releaseOwnReservation(ctx, tx, fixture.intent, prepared.Attempt.ID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE client_dispatch_gates SET last_campaign_accepted_at=$3 WHERE business_id=$1 AND client_id=$2", businessID, fixture.client.ID, future); err != nil {
				return err
			}
			input := fixture.intent.IntentInput
			input.CampaignID = httpapi.NewID()
			if err := insertCampaignFixture(ctx, tx, businessID, input); err != nil {
				return err
			}
			intent, err := insertMessageIntent(ctx, tx, businessID, input)
			if err != nil {
				return err
			}
			other, err = prepareMessageAttempt(ctx, tx, intent, fixture.client.DestinationVersion, future.Add(168*time.Hour))
			if err != nil {
				return err
			}
			if err := applyAcceptance(ctx, tx, fixture.intent, prepared.Attempt.ID, "wamid.late-original", "5599991111222", source.Now()); err != nil {
				return err
			}
			return applyAcceptance(ctx, tx, fixture.intent, prepared.Attempt.ID, "wamid.late-original", "5599991111222", source.Now().Add(time.Hour))
		}); err != nil {
			t.Fatal(err)
		}
		var actual time.Time
		var reserved string
		if err := db.Pool.QueryRow(ctx, "SELECT last_campaign_accepted_at,reserved_campaign_attempt_id::text FROM client_dispatch_gates WHERE business_id=$1 AND client_id=$2",
			businessID, fixture.client.ID).Scan(&actual, &reserved); err != nil || !actual.Equal(future) || reserved != other.ID {
			t.Fatalf("first acceptance regressed a later counter or released another reservation: %v", err)
		}
	})
}

package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/scheduling"
	"organizagenda/internal/testkit"
)

type replyFixture struct {
	dispatch    dispatchFixture
	prepared    PreparedDispatch
	sent        SubmissionResult
	appointment reminderAppointment
}

func testAppointmentReplies(t *testing.T, database *testkit.Database, service *Service, source *clock.Fake, ownerID string, create func(bool) replyFixture) {
	t.Helper()
	ctx := context.Background()
	db := service.DB
	receiveMessage := func(channelID, wabaID, phoneID string, message map[string]any) string {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"object": "whatsapp_business_account", "entry": []any{
			map[string]any{"id": wabaID, "changes": []any{map[string]any{"field": "messages", "value": map[string]any{
				"messaging_product": "whatsapp", "metadata": map[string]string{"phone_number_id": phoneID},
				"messages": []any{message},
			}}}},
		}})
		if err != nil {
			t.Fatal(err)
		}
		result, err := service.ReceiveWebhook(ctx, channelID, signWebhook(raw, "fixture-app-secret"), raw)
		if err != nil || result.Inserted+result.Duplicates != 1 {
			t.Fatalf("reply did not reach authenticated durable inbox: %+v %v", result, err)
		}
		var eventID string
		if err := db.Pool.QueryRow(ctx, "SELECT id::text FROM webhook_events WHERE batch_id=$1", result.BatchID).Scan(&eventID); err != nil {
			t.Fatal(err)
		}
		return eventID
	}
	receive := func(fixture replyFixture, token, sender, contextID string) string {
		t.Helper()
		var channelID string
		if err := db.Pool.QueryRow(ctx, "SELECT id::text FROM whatsapp_channels WHERE business_id=$1", fixture.dispatch.intent.BusinessID).Scan(&channelID); err != nil {
			t.Fatal(err)
		}
		return receiveMessage(channelID, "111", "222", map[string]any{
			"id": "wamid.reply." + rand.Text(), "from": sender,
			"timestamp": strconv.FormatInt(fixture.appointment.Start.Add(-time.Hour).Unix(), 10),
			"type":      "button", "context": map[string]string{"id": contextID},
			"button": map[string]string{"payload": token, "text": "Texto nao autoriza a acao"},
		})
	}
	claim := func(eventID string) jobs.Job {
		t.Helper()
		claims, err := (&jobs.Queue{Pool: db.Pool}).Claim(ctx, httpapi.NewID(), []string{"webhook_event"}, source.Now(), 5*time.Minute, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, current := range claims {
			if current.ResourceID == eventID {
				return current
			}
		}
		t.Fatal("reply job was not claimed")
		return jobs.Job{}
	}
	assertState := func(fixture replyFixture, state string, version, revision int64) {
		t.Helper()
		var actual string
		var v, r int64
		if err := db.Pool.QueryRow(ctx, "SELECT status,version,schedule_revision FROM appointments WHERE id=$1", fixture.appointment.ID).
			Scan(&actual, &v, &r); err != nil || actual != state || v != version || r != revision {
			t.Fatalf("reply appointment state=%s version=%d revision=%d want=%s/%d/%d err=%v", actual, v, r, state, version, revision, err)
		}
	}
	t.Run("early authenticated receipt remains valid after processing backlog", func(t *testing.T) {
		fixture := create(true)
		source.Set(fixture.appointment.Start.Add(-time.Microsecond))
		eventID := receive(fixture, fixture.prepared.tokens.confirm, fixture.sent.ProviderRecipientID, fixture.sent.ProviderMessageID)
		source.Set(fixture.appointment.Start.Add(time.Hour))
		claimed := claim(eventID)
		result, err := service.ProcessReply(ctx, claimed)
		if err != nil || result.Disposition != "processed" || result.Reason != "appointment_confirmed" {
			t.Fatalf("processing time replaced first authenticated receipt: %+v %v", result, err)
		}
		assertState(fixture, "confirmed", 2, 1)
		if _, err := service.ProcessReply(ctx, claimed); !errors.Is(err, jobs.ErrClaimLost) {
			t.Fatalf("settled event could mutate the appointment twice: %v", err)
		}
	})
	t.Run("redelivery after start preserves first authenticated receipt across backlog", func(t *testing.T) {
		for _, offset := range []time.Duration{-time.Microsecond, 0, time.Microsecond} {
			t.Run(offset.String(), func(t *testing.T) {
				fixture := create(true)
				var channelID string
				if err := db.Pool.QueryRow(ctx, "SELECT id::text FROM whatsapp_channels WHERE business_id=$1", fixture.dispatch.intent.BusinessID).Scan(&channelID); err != nil {
					t.Fatal(err)
				}
				message := map[string]any{
					"id": "wamid.boundary." + rand.Text(), "from": fixture.sent.ProviderRecipientID,
					"timestamp": strconv.FormatInt(fixture.appointment.Start.Add(-time.Hour).Unix(), 10),
					"type":      "button", "context": map[string]string{"id": fixture.sent.ProviderMessageID},
					"button": map[string]string{"payload": fixture.prepared.tokens.confirm, "text": "Confirmar"},
				}
				firstAt := fixture.appointment.Start.Add(offset)
				source.Set(firstAt)
				eventID := receiveMessage(channelID, "111", "222", message)
				source.Set(fixture.appointment.Start.Add(time.Hour))
				if duplicateID := receiveMessage(channelID, "111", "222", message); duplicateID != eventID {
					t.Fatal("redelivery created another logical reply")
				}
				var receivedAt time.Time
				var queued int
				if err := db.Pool.QueryRow(ctx, "SELECT first_received_at,(SELECT count(*) FROM jobs WHERE resource_id=$1) FROM webhook_events WHERE id=$1",
					eventID).Scan(&receivedAt, &queued); err != nil || !receivedAt.Equal(firstAt) || queued != 1 {
					t.Fatalf("redelivery changed first receipt or duplicated work: time=%v jobs=%d err=%v", receivedAt, queued, err)
				}
				result, err := service.ProcessReply(ctx, claim(eventID))
				expected, state, version := "unassociated", "scheduled", int64(1)
				if offset < 0 {
					expected, state, version = "processed", "confirmed", 2
				}
				if err != nil || result.Disposition != expected {
					t.Fatalf("backlog/redelivery replaced authenticated arrival boundary: %+v %v", result, err)
				}
				assertState(fixture, state, version, 1)
				if duplicateID := receiveMessage(channelID, "111", "222", message); duplicateID != eventID {
					t.Fatal("processed reply redelivery created new work")
				}
				var effects int
				if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE resource_id=$1 AND action='appointment.confirmed'",
					fixture.appointment.ID).Scan(&effects); err != nil || effects != int(version-1) {
					t.Fatalf("boundary reply repeated or invented an appointment effect: effects=%d err=%v", effects, err)
				}
			})
		}
	})
	t.Run("reply processing serializes current client and destination changes", func(t *testing.T) {
		testReplyMutationSerialization(t, database, service, source, create, func(fixture replyFixture) string {
			return receive(fixture, fixture.prepared.tokens.cancel, fixture.sent.ProviderRecipientID, fixture.sent.ProviderMessageID)
		}, claim)
	})
	t.Run("arrival at appointment start cannot borrow earlier sender timestamp", func(t *testing.T) {
		for _, offset := range []time.Duration{0, time.Microsecond} {
			fixture := create(true)
			source.Set(fixture.appointment.Start.Add(offset))
			eventID := receive(fixture, fixture.prepared.tokens.cancel, fixture.sent.ProviderRecipientID, fixture.sent.ProviderMessageID)
			result, err := service.ProcessReply(ctx, claim(eventID))
			if err != nil || result.Disposition != "unassociated" {
				t.Fatalf("at/after-start reply was accepted using sender time: %+v %v", result, err)
			}
			assertState(fixture, "scheduled", 1, 1)
			var changes int
			if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE resource_id=$1 AND action IN ('appointment.confirmed','appointment.canceled')",
				fixture.appointment.ID).Scan(&changes); err != nil || changes != 0 {
				t.Fatalf("invalid arrival created an appointment change audit: %v", err)
			}
		}
	})
	t.Run("repeated confirmation keeps revision and cancellation frees the interval without reopening", func(t *testing.T) {
		fixture := create(true)
		for index, action := range []string{"confirm", "confirm", "cancel", "confirm", "cancel"} {
			token := fixture.prepared.tokens.confirm
			if action == "cancel" {
				token = fixture.prepared.tokens.cancel
			}
			eventID := receive(fixture, token, fixture.sent.ProviderRecipientID, fixture.sent.ProviderMessageID)
			result, err := service.ProcessReply(ctx, claim(eventID))
			expected := "ignored"
			if index == 0 || index == 2 {
				expected = "processed"
			}
			if err != nil || result.Disposition != expected {
				t.Fatalf("repeated/ordered reply outcome=%+v err=%v", result, err)
			}
		}
		assertState(fixture, "canceled", 3, 1)
		var confirmations, cancellations int
		if err := db.Pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE action='appointment.confirmed'),
			count(*) FILTER(WHERE action='appointment.canceled') FROM audit_events WHERE resource_id=$1`,
			fixture.appointment.ID).Scan(&confirmations, &cancellations); err != nil || confirmations != 1 || cancellations != 1 {
			t.Fatalf("repeated buttons duplicated confirmation/cancellation audit effects: %v", err)
		}
		command, err := db.Pool.Exec(ctx, `INSERT INTO appointments(id,business_id,client_id,professional_id,service_id,client_name_snapshot,
			professional_name_snapshot,service_name_snapshot,duration_minutes,start_at,end_at)
			SELECT $2,business_id,client_id,professional_id,service_id,client_name_snapshot,professional_name_snapshot,service_name_snapshot,
			duration_minutes,start_at,end_at FROM appointments WHERE id=$1`, fixture.appointment.ID, httpapi.NewID())
		if err != nil || command.RowsAffected() != 1 {
			t.Fatalf("button cancellation did not free the actual exclusion-constrained interval: %v", err)
		}
	})
	t.Run("provider sender and original context must match rather than the E164 telephone", func(t *testing.T) {
		for _, field := range []string{"sender", "context", "token"} {
			fixture := create(true)
			sender, contextID, token := fixture.sent.ProviderRecipientID, fixture.sent.ProviderMessageID, fixture.prepared.tokens.confirm
			switch field {
			case "sender":
				sender = fixture.dispatch.client.Phone[1:]
			case "context":
				contextID = "wamid.other-submission"
			case "token":
				token = "opaque-but-not-a-valid-bound-token"
			}
			eventID := receive(fixture, token, sender, contextID)
			result, err := service.ProcessReply(ctx, claim(eventID))
			if err != nil || result.Disposition != "unassociated" {
				t.Fatalf("unproven %s association changed the agenda: %+v %v", field, result, err)
			}
			assertState(fixture, "scheduled", 1, 1)
		}
	})
	t.Run("live tokens cannot borrow context from another accepted reminder", func(t *testing.T) {
		first, second := create(true), create(true)
		if first.sent.ProviderRecipientID != second.sent.ProviderRecipientID || first.sent.ProviderRecipientID == first.dispatch.client.Phone[1:] {
			t.Fatal("fixture must exercise shared verified provider identity distinct from E164")
		}
		for _, contextID := range []string{"", second.sent.ProviderMessageID} {
			eventID := receive(first, first.prepared.tokens.cancel, first.sent.ProviderRecipientID, contextID)
			result, err := service.ProcessReply(ctx, claim(eventID))
			if err != nil || result.Disposition != "unassociated" || result.Reason != "reply_identity_mismatch" {
				t.Fatalf("live token borrowed missing/foreign context: %+v %v", result, err)
			}
			assertState(first, "scheduled", 1, 1)
			assertState(second, "scheduled", 1, 1)
		}
		eventID := receive(first, first.prepared.tokens.confirm, first.sent.ProviderRecipientID, first.sent.ProviderMessageID)
		result, err := service.ProcessReply(ctx, claim(eventID))
		if err != nil || result.Disposition != "processed" {
			t.Fatalf("exact verified non-E164 association was rejected: %+v %v", result, err)
		}
		assertState(first, "confirmed", 2, 1)
		assertState(second, "scheduled", 1, 1)
	})
	t.Run("signed foreign channel cannot use a valid reminder token", func(t *testing.T) {
		fixture := create(true)
		foreignBusinessID, channelID := httpapi.NewID(), httpapi.NewID()
		if _, err := db.Pool.Exec(ctx, "INSERT INTO businesses(id,name,timezone) VALUES($1,'Canal de teste isolado','UTC')", foreignBusinessID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO whatsapp_channels(id,business_id,waba_id,phone_number_id,token_ref,app_secret_ref,verify_token_ref,
			display_phone_number,verified_name,enabled,provider_status,verification_status,synced_at)
			SELECT $1,$2,'99999','88888',token_ref,app_secret_ref,verify_token_ref,'+5511988880000','Canal isolado',false,
			'DISCONNECTED','VERIFIED',$3 FROM whatsapp_channels WHERE business_id=$4`,
			channelID, foreignBusinessID, source.Now(), fixture.dispatch.intent.BusinessID); err != nil {
			t.Fatal(err)
		}
		eventID := receiveMessage(channelID, "99999", "88888", map[string]any{
			"id": "wamid.foreign." + rand.Text(), "from": fixture.sent.ProviderRecipientID, "timestamp": strconv.FormatInt(source.Now().Unix(), 10),
			"type": "button", "context": map[string]string{"id": fixture.sent.ProviderMessageID},
			"button": map[string]string{"payload": fixture.prepared.tokens.cancel, "text": "Cancelar"},
		})
		result, err := service.ProcessReply(ctx, claim(eventID))
		if err != nil || result.Disposition != "unassociated" || result.AppointmentID != "" {
			t.Fatalf("foreign signed channel affected or exposed bound appointment: %+v %v", result, err)
		}
		assertState(fixture, "scheduled", 1, 1)
	})
	t.Run("free text with valid token and context is ignored without retaining private content", func(t *testing.T) {
		fixture := create(true)
		var channelID string
		if err := db.Pool.QueryRow(ctx, "SELECT id::text FROM whatsapp_channels WHERE business_id=$1", fixture.dispatch.intent.BusinessID).Scan(&channelID); err != nil {
			t.Fatal(err)
		}
		privateText := "confirmar e cancelar consulta privada"
		eventID := receiveMessage(channelID, "111", "222", map[string]any{
			"id": "wamid.text." + rand.Text(), "from": fixture.sent.ProviderRecipientID, "timestamp": strconv.FormatInt(source.Now().Unix(), 10),
			"type": "text", "context": map[string]string{"id": fixture.sent.ProviderMessageID},
			"text": map[string]string{"body": privateText}, "button": map[string]string{"payload": fixture.prepared.tokens.cancel, "text": "Cancelar"},
		})
		result, err := service.ProcessReply(ctx, claim(eventID))
		if err != nil || result.Disposition != "ignored" || result.Reason != "unsupported_message" {
			t.Fatalf("free text was interpreted as a bound action: %+v %v", result, err)
		}
		assertState(fixture, "scheduled", 1, 1)
		var stored string
		if err := db.Pool.QueryRow(ctx, "SELECT to_jsonb(e)::text FROM webhook_events e WHERE id=$1", eventID).Scan(&stored); err != nil ||
			strings.Contains(stored, privateText) || strings.Contains(stored, fixture.prepared.tokens.cancel) {
			t.Fatalf("unsupported message retained private content or capability: %v", err)
		}
	})
	t.Run("prepared snapshot without verified provider identity never authorizes a reply", func(t *testing.T) {
		fixture := create(false)
		eventID := receive(fixture, fixture.prepared.tokens.confirm, fixture.dispatch.client.Phone[1:], "wamid.guessed")
		result, err := service.ProcessReply(ctx, claim(eventID))
		if err != nil || result.Disposition != "unassociated" || result.Reason != "recipient_identity_unverified" {
			t.Fatalf("reply guessed a recipient mapping for unproven submission: %+v %v", result, err)
		}
		assertState(fixture, "scheduled", 1, 1)
	})
	t.Run("reply waits for live submission and rereads committed recipient proof", func(t *testing.T) {
		fixture := create(false)
		fixture.sent.ProviderMessageID, fixture.sent.ProviderRecipientID = "wamid.commit-race", "5599991111222"
		tx, err := db.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		var holder int
		if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&holder); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "SELECT client_id FROM client_dispatch_gates WHERE business_id=$1 AND client_id=$2 FOR UPDATE",
			fixture.dispatch.intent.BusinessID, fixture.dispatch.client.ID); err != nil {
			t.Fatal(err)
		}
		if err := applyAcceptance(ctx, tx, fixture.dispatch.intent, fixture.prepared.Attempt.ID,
			fixture.sent.ProviderMessageID, fixture.sent.ProviderRecipientID, source.Now()); err != nil {
			t.Fatal(err)
		}
		eventID := receive(fixture, fixture.prepared.tokens.confirm, fixture.sent.ProviderRecipientID, fixture.sent.ProviderMessageID)
		current := claim(eventID)
		type outcome struct {
			result ReplyResult
			err    error
		}
		finished := make(chan outcome, 1)
		processing, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		go func() {
			result, err := service.ProcessReply(processing, current)
			finished <- outcome{result, err}
		}()
		waiting := false
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity a
				WHERE a.datname=current_database() AND $1=ANY(pg_blocking_pids(a.pid)))`, holder).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if !waiting {
			t.Fatal("reply did not wait for the in-flight destination gate")
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		result := <-finished
		if result.err != nil || result.result.Disposition != "processed" {
			t.Fatalf("reply used the stale pre-lock provider snapshot: %+v %v", result.result, result.err)
		}
		assertState(fixture, "confirmed", 2, 1)
	})
	t.Run("current destination and revision override previously valid receipts", func(t *testing.T) {
		for _, change := range []string{"destination", "revision"} {
			fixture := create(true)
			eventID := receive(fixture, fixture.prepared.tokens.cancel, fixture.sent.ProviderRecipientID, fixture.sent.ProviderMessageID)
			wantVersion, wantRevision := int64(1), int64(1)
			if change == "destination" {
				clients := &crm.Service{DB: db}
				if _, err := clients.UpdateClient(ctx, ownerID, "", fixture.dispatch.intent.BusinessID, fixture.dispatch.client.ID, crm.ClientUpdate{
					Phone: new("+5511987654321"), ExpectedVersion: fixture.dispatch.client.Version}); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := db.Pool.Exec(ctx, `UPDATE appointments SET start_at=start_at+INTERVAL '1 hour',end_at=end_at+INTERVAL '1 hour',
					version=version+1,schedule_revision=schedule_revision+1 WHERE id=$1`, fixture.appointment.ID); err != nil {
					t.Fatal(err)
				}
				wantVersion, wantRevision = 2, 2
			}
			result, err := service.ProcessReply(ctx, claim(eventID))
			if err != nil || result.Disposition != "unassociated" {
				t.Fatalf("stale %s receipt changed current agenda: %+v %v", change, result, err)
			}
			assertState(fixture, "scheduled", wantVersion, wantRevision)
		}
	})
	for _, status := range []scheduling.Status{scheduling.Completed, scheduling.Canceled, scheduling.NoShow} {
		t.Run(string(status)+" attendance cannot be reopened by a valid early receipt", func(t *testing.T) {
			fixture := create(true)
			eventID := receive(fixture, fixture.prepared.tokens.cancel, fixture.sent.ProviderRecipientID, fixture.sent.ProviderMessageID)
			source.Set(fixture.appointment.Start.Add(time.Hour))
			scheduler := &scheduling.Service{DB: db, Clock: source}
			if _, err := scheduler.RecordOutcome(ctx, ownerID, "", fixture.dispatch.intent.BusinessID, fixture.appointment.ID, rand.Text(),
				scheduling.OutcomeInput{Status: status, ExpectedVersion: 1}); err != nil {
				t.Fatal(err)
			}
			result, err := service.ProcessReply(ctx, claim(eventID))
			if err != nil || result.Disposition != "ignored" || result.Reason != "appointment_terminal" {
				t.Fatalf("terminal attendance was overwritten by a queued reply: %+v %v", result, err)
			}
			assertState(fixture, string(status), 2, 1)
		})
	}
	t.Run("audit failure rolls back appointment inbox and job before same-claim recovery", func(t *testing.T) {
		fixture := create(true)
		eventID := receive(fixture, fixture.prepared.tokens.confirm, fixture.sent.ProviderRecipientID, fixture.sent.ProviderMessageID)
		current := claim(eventID)
		func() {
			if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
					t.Fatal(err)
				}
			}()
			if _, err := service.ProcessReply(ctx, current); err == nil {
				t.Fatal("appointment reply committed without mandatory audit")
			}
			assertState(fixture, "scheduled", 1, 1)
			var state, jobState string
			if err := db.Pool.QueryRow(ctx, "SELECT e.processing_state,j.status FROM webhook_events e JOIN jobs j ON j.resource_id=e.id WHERE e.id=$1", eventID).
				Scan(&state, &jobState); err != nil || state != "pending" || jobState != "running" {
				t.Fatalf("audit rollback retained reply/job progress: %v", err)
			}
		}()
		if result, err := service.ProcessReply(ctx, current); err != nil || result.Disposition != "processed" {
			t.Fatalf("safe same-claim recovery failed: %+v %v", result, err)
		}
		assertState(fixture, "confirmed", 2, 1)
	})
}

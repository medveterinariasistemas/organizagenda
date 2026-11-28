package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"organizagenda/internal/clock"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func testDispatchRestart(t *testing.T, database *testkit.Database, service *Service, source *clock.Fake,
	create func(bool) dispatchFixture, mode func(string), arm func(*providerPostBarrier), posts func() int32, drain func() templateSend) {
	t.Helper()
	ctx := context.Background()
	reopen := func(t *testing.T) (*Service, string) {
		t.Helper()
		config := service.DB.Pool.Config().Copy()
		name := "restart_" + rand.Text()
		config.ConnConfig.RuntimeParams["application_name"] = name
		config.MaxConns, config.MinConns = 1, 0
		pool, err := pgxpool.NewWithConfig(ctx, config)
		if err != nil {
			t.Fatal("cannot reopen isolated worker database pool")
		}
		t.Cleanup(pool.Close)
		return &Service{DB: &store.Store{Pool: pool}, Clock: source, Graph: service.Graph}, name
	}
	for _, boundary := range []string{"prepared before call", "connection lost during call", "accepted response rolled back", "accepted commit"} {
		t.Run(boundary+" survives an independent worker restart", func(t *testing.T) {
			fixture := create(true)
			worker, workerName := reopen(t)
			prepared, err := worker.PrepareDispatch(ctx, fixture.claim)
			if err != nil || prepared.Disposition != "prepared" {
				t.Fatalf("worker did not durably prepare: %+v %v", prepared, err)
			}
			before := posts()
			mode("accept")
			switch boundary {
			case "connection lost during call":
				var pid int
				if err := worker.DB.Pool.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
					t.Fatal(err)
				}
				barrier := &providerPostBarrier{entered: make(chan struct{}), release: make(chan struct{})}
				arm(barrier)
				defer arm(nil)
				var once sync.Once
				release := func() { once.Do(func() { close(barrier.release) }) }
				defer release()
				type outcome struct {
					result SubmissionResult
					err    error
				}
				finished := make(chan outcome, 1)
				callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				defer cancel()
				go func() {
					result, err := worker.SubmitDispatch(callCtx, fixture.claim, prepared)
					finished <- outcome{result, err}
				}()
				select {
				case <-barrier.entered:
				case <-callCtx.Done():
					t.Fatal("controlled provider did not receive submission")
				}
				var terminated bool
				if err := service.DB.Pool.QueryRow(callCtx, `SELECT pg_terminate_backend(pid,2000)
					FROM pg_stat_activity WHERE pid=$1 AND datname=current_database() AND application_name=$2`,
					pid, workerName).Scan(&terminated); err != nil || !terminated {
					t.Fatalf("isolated worker connection was not terminated: %v", err)
				}
				release()
				select {
				case outcome := <-finished:
					if outcome.err == nil || outcome.result.State != "unknown" || outcome.result.Reason != "submission_persistence_uncertain" {
						t.Fatalf("lost transaction claimed a known provider outcome: %+v %v", outcome.result, outcome.err)
					}
				case <-callCtx.Done():
					t.Fatal("interrupted worker did not settle")
				}
			case "accepted response rolled back":
				func() {
					if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
						t.Fatal(err)
					}
					defer func() {
						if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
							t.Error(err)
						}
					}()
					result, err := worker.SubmitDispatch(ctx, fixture.claim, prepared)
					if err == nil || result.State != "unknown" || result.Reason != "submission_persistence_uncertain" {
						t.Fatalf("rolled-back acceptance returned known success: %+v %v", result, err)
					}
				}()
			case "accepted commit":
				result, err := worker.SubmitDispatch(ctx, fixture.claim, prepared)
				if err != nil || result.State != "accepted" {
					t.Fatalf("acceptance fixture failed: %+v %v", result, err)
				}
			}
			var sent templateSend
			expectedPosts := before
			if boundary != "prepared before call" {
				expectedPosts++
				sent = drain()
			}
			if posts() != expectedPosts {
				t.Fatalf("interrupted worker made unexpected calls: %d", posts()-before)
			}
			worker.DB.Pool.Close()
			restarted, _ := reopen(t)
			// Only persisted public data survives restart, never the live capability.
			reconstructed := PreparedDispatch{Disposition: "prepared", Intent: prepared.Intent, Attempt: prepared.Attempt}
			if _, err := restarted.SubmitDispatch(ctx, fixture.claim, reconstructed); !errors.Is(err, ErrSubmissionConsumed) {
				t.Fatalf("restart reconstructed a live submission capability: %v", err)
			}
			automation, err := NewAutomation(restarted, slog.New(slog.NewJSONHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			if err := automation.process(ctx, fixture.claim); !errors.Is(err, jobs.ErrClaimLost) {
				t.Fatalf("restarted runner reclaimed attached preparation: %v", err)
			}
			source.Advance(5 * time.Minute)
			if boundary != "accepted commit" {
				result, err := restarted.ReconcileOrphan(ctx, fixture.claim)
				if err != nil || result.Reason != "orphan_awaiting_reconciliation" {
					t.Fatalf("expired orphan did not preserve uncertainty: %+v %v", result, err)
				}
			}
			source.Advance(8 * 24 * time.Hour)
			queue := &jobs.Queue{Pool: restarted.DB.Pool}
			claims, err := queue.Claim(ctx, httpapi.NewID(), []string{"message_dispatch"}, source.Now(), time.Minute, 100)
			if err != nil {
				t.Fatal(err)
			}
			for _, claim := range claims {
				if claim.ResourceID == fixture.intent.ID {
					t.Fatal("expired preparation was resubmitted after restart")
				}
			}
			var state, jobState string
			var reservation *string
			var counter *time.Time
			var attempts int
			if err := restarted.DB.Pool.QueryRow(ctx, `SELECT a.state,j.status,g.reserved_campaign_attempt_id::text,
				g.last_campaign_accepted_at,(SELECT count(*) FROM message_attempts WHERE intent_id=a.intent_id)
				FROM message_attempts a JOIN jobs j ON j.prepared_attempt_id=a.id JOIN client_dispatch_gates g
				ON g.business_id=a.business_id AND g.client_id=a.client_id WHERE a.id=$1`, prepared.Attempt.ID).
				Scan(&state, &jobState, &reservation, &counter, &attempts); err != nil || attempts != 1 {
				t.Fatalf("restart lost original durable attempt: %v", err)
			}
			if boundary == "accepted commit" {
				if state != "accepted" || jobState != "done" || reservation != nil || counter == nil {
					t.Fatalf("restart lost committed acceptance: %s/%s reservation=%v counter=%v", state, jobState, reservation, counter)
				}
			} else if state != "unknown" || jobState != "unknown" || reservation == nil || *reservation != prepared.Attempt.ID || counter != nil {
				t.Fatalf("restart invented acceptance or released uncertainty: %s/%s reservation=%v counter=%v", state, jobState, reservation, counter)
			}
			if boundary != "prepared before call" && boundary != "accepted commit" {
				raw, err := json.Marshal(map[string]any{"object": "whatsapp_business_account", "entry": []any{
					map[string]any{"id": "111", "changes": []any{map[string]any{"field": "messages", "value": map[string]any{
						"messaging_product": "whatsapp", "metadata": map[string]string{"phone_number_id": "222"},
						"statuses": []any{map[string]any{"id": "wamid.restart." + rand.Text(), "recipient_id": "5599991111222",
							"status": "delivered", "timestamp": strconv.FormatInt(source.Now().Unix(), 10), "biz_opaque_callback_data": sent.Correlation}},
					}}}},
				}})
				if err != nil {
					t.Fatal(err)
				}
				var channelID string
				if err := restarted.DB.Pool.QueryRow(ctx, "SELECT channel_id::text FROM message_attempts WHERE id=$1", prepared.Attempt.ID).Scan(&channelID); err != nil {
					t.Fatal(err)
				}
				receipt, err := restarted.ReceiveWebhook(ctx, channelID, signWebhook(raw, "fixture-app-secret"), raw)
				if err != nil || receipt.Inserted != 1 {
					t.Fatalf("restart could not persist authenticated evidence: %+v %v", receipt, err)
				}
				var eventID string
				if err := restarted.DB.Pool.QueryRow(ctx, "SELECT id::text FROM webhook_events WHERE batch_id=$1", receipt.BatchID).Scan(&eventID); err != nil {
					t.Fatal(err)
				}
				claims, err := queue.Claim(ctx, httpapi.NewID(), []string{"webhook_event"}, source.Now(), time.Minute, 100)
				if err != nil {
					t.Fatal(err)
				}
				processed := false
				for _, claim := range claims {
					if claim.ResourceID == eventID {
						result, err := restarted.ProcessStatus(ctx, claim)
						if err != nil || result.Disposition != "processed" || result.AttemptID != prepared.Attempt.ID {
							t.Fatalf("restart reconciled the wrong attempt: %+v %v", result, err)
						}
						processed = true
					}
				}
				if !processed {
					t.Fatal("authenticated recovery job was not claimed")
				}
				history, err := restarted.MessageAttempts(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID, fixture.intent.ID, httpapi.Page{Limit: 25})
				if err != nil || len(history.Items) != 1 || history.Items[0].State != "delivered" ||
					!history.Items[0].AcceptanceKnown || !history.Items[0].DeliveryConfirmed {
					t.Fatalf("recovery duplicated history or hid delivery evidence: %+v %v", history, err)
				}
			}
			if posts() != expectedPosts {
				t.Fatal("restart or authenticated reconciliation made another external submission")
			}
		})
	}
}

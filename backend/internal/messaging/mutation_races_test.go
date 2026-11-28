package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/jobs"
)

type providerPostBarrier struct {
	entered, release chan struct{}
}

func testDispatchMutationSerialization(t *testing.T, service *Service, source *clock.Fake, create func(bool) dispatchFixture,
	newReminder func() (dispatchFixture, ReminderSettings, reminderAppointment), prepare func(dispatchFixture) PreparedDispatch,
	claimIntent func(string) jobs.Job, arm func(*providerPostBarrier), posts func() int32, drain func()) {
	t.Helper()
	ctx := context.Background()
	clients := &crm.Service{DB: service.DB}
	businesses := &business.Service{DB: service.DB}
	var adminID string
	if err := service.DB.Pool.QueryRow(ctx, "SELECT id::text FROM accounts WHERE administrator ORDER BY id LIMIT 1").Scan(&adminID); err != nil {
		t.Fatal(err)
	}
	mutate := func(ctx context.Context, kind string, fixture dispatchFixture) error {
		switch kind {
		case "consent":
			_, err := service.RecordConsent(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, fixture.client.ID,
				ConsentInput{Purpose: Campaign, State: "revoked", Source: "Retirada concorrente", OccurredAt: source.Now().Format(time.RFC3339),
					Destination: fixture.client.Phone, ExpectedDestinationVersion: fixture.client.DestinationVersion, ExpectedVersion: &fixture.consent.Version})
			return err
		case "destination":
			_, err := clients.UpdateClient(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, fixture.client.ID,
				crm.ClientUpdate{Phone: new("+5511982220000"), ExpectedVersion: fixture.client.Version})
			return err
		case "membership":
			var id string
			var version int64
			if err := service.DB.Pool.QueryRow(ctx, `SELECT id::text,version FROM business_memberships WHERE business_id=$1
				AND account_id=$2 AND role='owner' AND active`, fixture.intent.BusinessID, fixture.intent.AuthorizerID).Scan(&id, &version); err != nil {
				return err
			}
			return businesses.RemoveAssignment(ctx, adminID, "", id, version)
		default:
			return ErrInvalidInput
		}
	}
	restore := func(t *testing.T, kind string, fixture dispatchFixture) {
		t.Helper()
		if kind == "membership" {
			if _, err := businesses.Assign(ctx, adminID, "", fixture.intent.BusinessID, fixture.intent.AuthorizerID, business.Owner); err != nil {
				t.Fatal(err)
			}
		}
	}
	queueNext := func(t *testing.T, fixture dispatchFixture) MessageIntent {
		t.Helper()
		sendAt := source.Now().Add(time.Second)
		command, err := service.CreateCampaign(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, rand.Text(),
			CampaignInput{TemplateID: fixture.intent.TemplateID, Audience: Audience{Mode: "clients", ClientIDs: []string{fixture.client.ID}},
				SendAt: sendAt.Format(time.RFC3339)})
		if err != nil {
			t.Fatal(err)
		}
		var campaign CampaignRecord
		if err := json.Unmarshal(command.Body, &campaign); err != nil {
			t.Fatal(err)
		}
		var intent MessageIntent
		if err := pgx.BeginFunc(ctx, service.DB.Pool, func(tx pgx.Tx) error {
			var err error
			intent, err = insertMessageIntent(ctx, tx, fixture.intent.BusinessID, IntentInput{ClientID: fixture.client.ID, Kind: ScheduledCampaign,
				CampaignID: campaign.ID, AuthorizerID: fixture.intent.AuthorizerID, ConfigurationVersion: campaign.Version, TemplateID: campaign.TemplateID})
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE campaign_recipients SET intent_id=$3 WHERE business_id=$1 AND campaign_id=$2",
				fixture.intent.BusinessID, campaign.ID, intent.ID); err != nil {
				return err
			}
			_, _, err = jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: intent.BusinessID, Kind: "message_dispatch",
				DedupeKey: "message:" + intent.ID + ":1", ResourceID: intent.ID, ResourceVersion: intent.Version, RunAfter: sendAt, MaxAttempts: 5})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		source.Set(sendAt)
		return intent
	}
	for _, kind := range []string{"consent", "destination", "membership"} {
		t.Run(kind+" committed before submission blocks the prepared snapshot", func(t *testing.T) {
			fixture := create(true)
			prepared := prepare(fixture)
			if err := mutate(ctx, kind, fixture); err != nil {
				t.Fatal(err)
			}
			defer restore(t, kind, fixture)
			before := posts()
			result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
			expected := map[string]string{"consent": "consent_required", "destination": "destination_changed", "membership": "authorization_revoked"}[kind]
			if err != nil || result.State != "rejected" || result.Reason != expected || posts() != before {
				t.Fatalf("committed %s failed to fence prepared send: %+v calls=%d err=%v", kind, result, posts()-before, err)
			}
			if _, err := service.SubmitDispatch(ctx, fixture.claim, prepared); !errors.Is(err, ErrSubmissionConsumed) || posts() != before {
				t.Fatalf("revoked snapshot was reusable: %v", err)
			}
		})
		t.Run(kind+" waits for live submission and fences subsequent scheduled work", func(t *testing.T) {
			fixture := create(true)
			prepared := prepare(fixture)
			next := queueNext(t, fixture)
			barrier := &providerPostBarrier{entered: make(chan struct{}), release: make(chan struct{})}
			arm(barrier)
			defer arm(nil)
			var release sync.Once
			unblock := func() { release.Do(func() { close(barrier.release) }) }
			defer unblock()
			processing, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			type outcome struct {
				result SubmissionResult
				err    error
			}
			sent := make(chan outcome, 1)
			before := posts()
			go func() {
				result, err := service.SubmitDispatch(processing, fixture.claim, prepared)
				sent <- outcome{result, err}
			}()
			select {
			case <-barrier.entered:
			case <-processing.Done():
				t.Fatal("live provider barrier was never reached")
			}
			changed := make(chan error, 1)
			go func() { changed <- mutate(processing, kind, fixture) }()
			waiting := false
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				if err := service.DB.Pool.QueryRow(processing, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
					WHERE datname=current_database() AND wait_event_type='Lock' AND cardinality(pg_blocking_pids(pid))>0)`).
					Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if waiting {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if !waiting {
				t.Fatal("operational mutation did not wait for live submission locks")
			}
			select {
			case err := <-changed:
				t.Fatalf("mutation completed before provider release: %v", err)
			default:
			}
			unblock()
			result := <-sent
			drain()
			if result.err != nil || result.result.State != "accepted" || posts() != before+1 {
				t.Fatalf("already-started send lost its known outcome: %+v %v", result.result, result.err)
			}
			if err := <-changed; err != nil {
				t.Fatal(err)
			}
			defer restore(t, kind, fixture)
			claim := claimIntent(next.ID)
			excluded, err := service.PrepareDispatch(ctx, claim)
			expected := "consent_required"
			if kind == "membership" {
				expected = "authorization_revoked"
			}
			if err != nil || excluded.Disposition != "excluded" || excluded.Reason != expected || posts() != before+1 {
				t.Fatalf("committed mutation allowed subsequent scheduled send: %+v %v", excluded, err)
			}
			var extra int
			if err := service.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM message_attempts WHERE intent_id=$1", next.ID).Scan(&extra); err != nil || extra != 0 {
				t.Fatalf("excluded work acquired new provider ownership: %d %v", extra, err)
			}
		})
	}
	t.Run("withdrawing campaigns leaves independently granted reminders eligible", func(t *testing.T) {
		fixture, _, _ := newReminder()
		prepared := prepare(fixture)
		if err := mutate(ctx, "consent", fixture); err != nil {
			t.Fatal(err)
		}
		if result, err := service.SubmitDispatch(ctx, fixture.claim, prepared); err != nil || result.State != "accepted" {
			t.Fatalf("campaign withdrawal revoked independently granted reminder: %+v %v", result, err)
		}
		drain()
		permissions, err := service.GetPermissions(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID, fixture.client.ID)
		if err != nil || permissions.Permissions[0].State != "revoked" || permissions.Permissions[1].State != "granted" {
			t.Fatalf("withdrawal crossed communication purposes: %+v %v", permissions, err)
		}
	})
	t.Run("withdrawing reminders leaves independently granted campaigns eligible", func(t *testing.T) {
		fixture := create(true)
		grant, err := service.RecordConsent(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, fixture.client.ID,
			ConsentInput{Purpose: Reminder, State: "granted", Source: "Lembrete independente", OccurredAt: source.Now().Format(time.RFC3339),
				Destination: fixture.client.Phone, ExpectedDestinationVersion: fixture.client.DestinationVersion, ExpectedVersion: new(int64(0))})
		if err != nil {
			t.Fatal(err)
		}
		prepared := prepare(fixture)
		if _, err := service.RecordConsent(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, fixture.client.ID,
			ConsentInput{Purpose: Reminder, State: "revoked", Source: "Retirada independente", OccurredAt: source.Now().Format(time.RFC3339),
				Destination: fixture.client.Phone, ExpectedDestinationVersion: fixture.client.DestinationVersion, ExpectedVersion: &grant.Version}); err != nil {
			t.Fatal(err)
		}
		if result, err := service.SubmitDispatch(ctx, fixture.claim, prepared); err != nil || result.State != "accepted" {
			t.Fatalf("reminder withdrawal revoked independently granted campaign: %+v %v", result, err)
		}
		drain()
	})
}

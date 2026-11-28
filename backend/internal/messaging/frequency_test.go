package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/clock"
	"organizagenda/internal/jobs"
)

func testCampaignFrequency(t *testing.T, service *Service, source *clock.Fake, create func(bool) dispatchFixture,
	claimIntent func(string) jobs.Job, completedCycle func(string, time.Time) string, posts func() int32, drain func()) {
	t.Helper()
	ctx := context.Background()
	scheduled := func(t *testing.T, fixture dispatchFixture, at time.Time) dispatchFixture {
		t.Helper()
		command, err := service.CreateCampaign(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID, rand.Text(),
			CampaignInput{TemplateID: fixture.intent.TemplateID, Audience: Audience{Mode: "clients", ClientIDs: []string{fixture.client.ID}},
				SendAt: at.Format(time.RFC3339)})
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(command.Body, &fixture.campaign); err != nil {
			t.Fatal(err)
		}
		if err := pgx.BeginFunc(ctx, service.DB.Pool, func(tx pgx.Tx) error {
			var err error
			fixture.intent, err = insertMessageIntent(ctx, tx, fixture.intent.BusinessID, IntentInput{ClientID: fixture.client.ID,
				Kind: ScheduledCampaign, CampaignID: fixture.campaign.ID, AuthorizerID: fixture.campaign.AuthorizerID,
				ConfigurationVersion: fixture.campaign.Version, TemplateID: fixture.campaign.TemplateID})
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE campaign_recipients SET intent_id=$3 WHERE campaign_id=$1 AND client_id=$2",
				fixture.campaign.ID, fixture.client.ID, fixture.intent.ID); err != nil {
				return err
			}
			_, _, err = jobs.Enqueue(ctx, tx, jobs.Input{BusinessID: fixture.intent.BusinessID, Kind: "message_dispatch",
				DedupeKey: "message:" + fixture.intent.ID + ":1", ResourceID: fixture.intent.ID,
				ResourceVersion: fixture.intent.Version, RunAfter: at, MaxAttempts: 5})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return fixture
	}
	reactivation := func(t *testing.T, fixture dispatchFixture, visit time.Time) dispatchFixture {
		t.Helper()
		cycle := completedCycle(fixture.client.ID, visit)
		current, err := service.GetReactivationRule(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID)
		if err != nil {
			t.Fatal(err)
		}
		rule, err := service.PutReactivationRule(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID,
			ReactivationInput{Enabled: true, InactiveDays: 1, TemplateID: fixture.intent.TemplateID, ExpectedVersion: &current.Version})
		if err != nil {
			t.Fatal(err)
		}
		if err := pgx.BeginFunc(ctx, service.DB.Pool, func(tx pgx.Tx) error {
			var err error
			fixture.intent, _, err = queueReactivation(ctx, tx, rule, reactivationCandidate{ClientID: fixture.client.ID, CycleID: cycle}, source.Now())
			return err
		}); err != nil {
			t.Fatal(err)
		}
		fixture.claim = claimIntent(fixture.intent.ID)
		return fixture
	}
	send := func(t *testing.T, fixture dispatchFixture) {
		t.Helper()
		prepared, err := service.PrepareDispatch(ctx, fixture.claim)
		if err != nil || prepared.Disposition != "prepared" {
			t.Fatalf("eligible message did not prepare: %+v %v", prepared, err)
		}
		before := posts()
		result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
		if posts() > before {
			drain()
		}
		if err != nil || result.State != "accepted" || posts() != before+1 {
			t.Fatalf("eligible message did not submit exactly once: %+v posts=%d err=%v", result, posts()-before, err)
		}
	}
	t.Run("distinct clients with the same destination keep independent frequency gates", func(t *testing.T) {
		first, second := create(true), create(true)
		if first.client.ID == second.client.ID || first.client.Phone != second.client.Phone {
			t.Fatal("independent same-destination controls were not established")
		}
		before := posts()
		send(t, first)
		send(t, second)
		if posts() != before+2 {
			t.Fatal("one client consumed another client's frequency allowance")
		}
	})
	for _, firstKind := range []MessageKind{ScheduledCampaign, Reactivation} {
		t.Run(string(firstKind)+" acceptance blocks the other kind until exactly 168 hours", func(t *testing.T) {
			first := create(true)
			if firstKind == Reactivation {
				first = reactivation(t, first, source.Now().Add(-48*time.Hour))
			}
			send(t, first)
			acceptedAt := source.Now()
			boundary := acceptedAt.Add(168 * time.Hour)
			beforePreview := posts()
			preview, err := service.PreviewCampaign(ctx, first.intent.AuthorizerID, first.intent.BusinessID,
				CampaignPreviewInput{TemplateID: first.intent.TemplateID, Audience: Audience{Mode: "clients", ClientIDs: []string{first.client.ID}}})
			if err != nil || preview.Matched != 1 || preview.Eligible != 0 || len(preview.Exclusions) != 1 ||
				preview.Exclusions[0].Reason != "campaign_frequency" || posts() != beforePreview {
				t.Fatalf("preview ignored actual acceptance or submitted a message: %+v %v", preview, err)
			}
			var next dispatchFixture
			if firstKind == ScheduledCampaign {
				next = reactivation(t, first, acceptedAt.Add(-48*time.Hour))
				source.Set(boundary.Add(-time.Microsecond))
				before := posts()
				next.claim = claimIntent(next.intent.ID)
				blocked, err := service.PrepareDispatch(ctx, next.claim)
				if err != nil || blocked.Disposition != "deferred" || blocked.Reason != "campaign_frequency" ||
					blocked.RetryAt == nil || !blocked.RetryAt.Equal(boundary) || blocked.Attempt.ID != "" || posts() != before {
					t.Fatalf("reactivation lost exact shared boundary: %+v posts=%d err=%v", blocked, posts()-before, err)
				}
				source.Set(boundary)
				next.claim = claimIntent(next.intent.ID)
			} else {
				blocked := scheduled(t, first, acceptedAt.Add(time.Second))
				next = scheduled(t, first, boundary)
				source.Set(boundary.Add(-time.Microsecond))
				blocked.claim = claimIntent(blocked.intent.ID)
				before := posts()
				result, err := service.PrepareDispatch(ctx, blocked.claim)
				if err != nil || result.Disposition != "excluded" || result.Reason != "campaign_frequency" ||
					result.RetryAt != nil || result.Attempt.ID != "" || posts() != before {
					t.Fatalf("one-off campaign was rescheduled inside shared window: %+v %v", result, err)
				}
				source.Set(boundary)
				var pending, attempts, terminal int
				if err := service.DB.Pool.QueryRow(ctx, `SELECT
					(SELECT count(*) FROM jobs WHERE resource_id=$1 AND status IN ('pending','running')),
					(SELECT count(*) FROM message_attempts WHERE intent_id=$1),
					(SELECT count(*) FROM campaign_recipients WHERE intent_id=$1 AND status='skipped' AND reason='campaign_frequency')`,
					blocked.intent.ID).Scan(&pending, &attempts, &terminal); err != nil || pending != 0 || attempts != 0 || terminal != 1 {
					t.Fatalf("excluded one-off campaign revived at boundary: pending=%d attempts=%d terminal=%d err=%v", pending, attempts, terminal, err)
				}
				next.claim = claimIntent(next.intent.ID)
			}
			preview, err = service.PreviewCampaign(ctx, first.intent.AuthorizerID, first.intent.BusinessID,
				CampaignPreviewInput{TemplateID: first.intent.TemplateID, Audience: Audience{Mode: "clients", ClientIDs: []string{first.client.ID}}})
			if err != nil || preview.Eligible != 1 || posts() != beforePreview {
				t.Fatalf("preview lost exact-boundary eligibility or submitted: %+v %v", preview, err)
			}
			send(t, next)
			var counter time.Time
			if err := service.DB.Pool.QueryRow(ctx, "SELECT last_campaign_accepted_at FROM client_dispatch_gates WHERE client_id=$1",
				first.client.ID).Scan(&counter); err != nil || !counter.Equal(boundary) {
				t.Fatalf("exact-boundary acceptance did not advance shared counter: %v", err)
			}
		})
	}
	for _, competitor := range []MessageKind{ScheduledCampaign, Reactivation} {
		t.Run("distinct scheduled and "+string(competitor)+" jobs compete for one external submission", func(t *testing.T) {
			fixture := create(true)
			second := scheduled(t, fixture, source.Now().Add(time.Second))
			if competitor == Reactivation {
				fixture = reactivation(t, fixture, source.Now().Add(-48*time.Hour))
			}
			source.Set(second.campaign.SendAt)
			second.claim = claimIntent(second.intent.ID)
			before := posts()
			start := make(chan struct{})
			var wait sync.WaitGroup
			for _, work := range []dispatchFixture{fixture, second} {
				wait.Go(func() {
					<-start
					prepared, err := service.PrepareDispatch(ctx, work.claim)
					if err != nil {
						t.Errorf("competing preparation failed: %v", err)
						return
					}
					if prepared.Disposition != "prepared" {
						if prepared.Reason != "campaign_pending_reconciliation" && prepared.Reason != "campaign_frequency" {
							t.Errorf("unexpected competition outcome: %+v", prepared)
						}
						return
					}
					result, err := service.SubmitDispatch(ctx, work.claim, prepared)
					if err != nil || result.State != "accepted" {
						t.Errorf("winning submission failed: %+v %v", result, err)
					}
				})
			}
			close(start)
			wait.Wait()
			if posts() > before {
				drain()
			}
			var attempts, accepted int
			if err := service.DB.Pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE state='accepted' AND acceptance_applied_at IS NOT NULL)
				FROM message_attempts WHERE intent_id=ANY($1::uuid[])`, []string{fixture.intent.ID, second.intent.ID}).
				Scan(&attempts, &accepted); err != nil || attempts != 1 || accepted != 1 || posts() != before+1 {
				t.Fatalf("distinct jobs bypassed shared reservation: attempts=%d accepted=%d posts=%d err=%v", attempts, accepted, posts()-before, err)
			}
		})
	}
	t.Run("scheduled send waits until the exact due instant", func(t *testing.T) {
		fixture := create(true)
		source.Set(fixture.campaign.SendAt.Add(-time.Microsecond))
		before := posts()
		result, err := service.PrepareDispatch(ctx, fixture.claim)
		if err != nil || result.Disposition != "deferred" || result.Reason != "not_due" || result.RetryAt == nil ||
			!result.RetryAt.Equal(fixture.campaign.SendAt) || result.Attempt.ID != "" || posts() != before {
			t.Fatalf("scheduled message crossed its due boundary: %+v %v", result, err)
		}
		source.Set(fixture.campaign.SendAt)
		fixture.claim = claimIntent(fixture.intent.ID)
		send(t, fixture)
	})
	for _, change := range []string{"cancellation", "audience", "disabled reactivation"} {
		t.Run(change+" after preparation prevents an external submission", func(t *testing.T) {
			fixture := create(true)
			if change == "disabled reactivation" {
				fixture = reactivation(t, fixture, source.Now().Add(-48*time.Hour))
			}
			prepared, err := service.PrepareDispatch(ctx, fixture.claim)
			if err != nil || prepared.Disposition != "prepared" {
				t.Fatalf("fixture did not prepare: %+v %v", prepared, err)
			}
			reason := "campaign_canceled"
			switch change {
			case "cancellation":
				_, err = service.CancelCampaign(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID,
					fixture.campaign.ID, rand.Text(), fixture.campaign.Version)
			case "audience":
				completedCycle(fixture.client.ID, source.Now().Add(-48*time.Hour))
				reason = "audience_changed"
			case "disabled reactivation":
				current, getErr := service.GetReactivationRule(ctx, fixture.intent.AuthorizerID, fixture.intent.BusinessID)
				if getErr != nil {
					t.Fatal(getErr)
				}
				_, err = service.PutReactivationRule(ctx, fixture.intent.AuthorizerID, "", fixture.intent.BusinessID,
					ReactivationInput{Enabled: false, InactiveDays: current.InactiveDays, TemplateID: current.TemplateID, ExpectedVersion: &current.Version})
				reason = "reactivation_changed"
			}
			if err != nil {
				t.Fatal(err)
			}
			before := posts()
			result, err := service.SubmitDispatch(ctx, fixture.claim, prepared)
			if err != nil || result.State != "rejected" || result.Reason != reason || posts() != before {
				t.Fatalf("changed campaign eligibility authorized an external call: %+v posts=%d err=%v", result, posts()-before, err)
			}
		})
	}
}

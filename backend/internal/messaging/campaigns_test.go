package messaging

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func testCampaignCommands(t *testing.T, database *testkit.Database, db *store.Store, ownerID, businessID, foreignBusinessID, templateID, reminderTemplateID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	source := clock.NewFake(now)
	service := &Service{DB: db, Clock: source}
	clients := &crm.Service{DB: db}
	createClient := func(name, phone string) crm.Client {
		t.Helper()
		result, err := clients.CreateClient(ctx, ownerID, "", businessID, crm.ClientInput{Name: name, Phone: phone})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	grant := func(client crm.Client, purpose Purpose) {
		t.Helper()
		_, err := service.RecordConsent(ctx, ownerID, "", businessID, client.ID, ConsentInput{Purpose: purpose, State: "granted",
			Source: "Autorizacao presencial", OccurredAt: now.Add(-time.Hour).Format(time.RFC3339), Destination: client.Phone,
			ExpectedDestinationVersion: client.DestinationVersion, ExpectedVersion: new(int64(0))})
		if err != nil {
			t.Fatal(err)
		}
	}
	eligible := createClient("Elegivel", "+5511933333333")
	missingConsent := createClient("Somente lembrete", "+5511922222222")
	missingPhone := createClient("Sem destino", "")
	frequent := createClient("Frequencia", "+5511911111111")
	var reservedClientID string
	if err := db.Pool.QueryRow(ctx, `SELECT client_id::text FROM client_dispatch_gates
		WHERE business_id=$1 AND reserved_campaign_attempt_id IS NOT NULL ORDER BY client_id LIMIT 1`, businessID).Scan(&reservedClientID); err != nil {
		t.Fatal(err)
	}
	reserved, err := clients.GetClient(ctx, ownerID, businessID, reservedClientID)
	if err != nil {
		t.Fatal(err)
	}
	for _, client := range []crm.Client{eligible, frequent, reserved} {
		grant(client, Campaign)
	}
	grant(missingConsent, Reminder)
	if _, err := db.Pool.Exec(ctx, `UPDATE client_dispatch_gates SET last_campaign_accepted_at=$3 WHERE business_id=$1 AND client_id=$2`,
		businessID, frequent.ID, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	audience := Audience{Mode: "clients", ClientIDs: []string{eligible.ID, missingConsent.ID, missingPhone.ID, frequent.ID, reserved.ID}}
	previewInput := CampaignPreviewInput{TemplateID: templateID, Audience: audience}
	preview, err := service.PreviewCampaign(ctx, ownerID, businessID, previewInput)
	if err != nil || preview.Matched != 5 || preview.Eligible != 1 || len(preview.Exclusions) != 4 {
		t.Fatalf("current eligibility preview was not explicit: %+v error=%v", preview, err)
	}
	for _, exclusion := range preview.Exclusions {
		if exclusion.Count != 1 {
			t.Fatal("preview exclusion counts did not cover distinct restrictions")
		}
	}
	sendAt := now.Add(24 * time.Hour)
	input := CampaignInput{TemplateID: templateID, Audience: audience, SendAt: sendAt.Format(time.RFC3339)}
	key := rand.Text()
	result, err := service.CreateCampaign(ctx, ownerID, "", businessID, key, input)
	if err != nil {
		t.Fatal(err)
	}
	var record CampaignRecord
	if err := json.Unmarshal(result.Body, &record); err != nil {
		t.Fatal(err)
	}
	if record.Status != "scheduled" || record.RecipientCount != 5 || record.Audience.History != "all" || record.SendAt.Location() != time.UTC ||
		record.AuthorizerID != ownerID || record.Timezone != "UTC" {
		t.Fatal("campaign did not retain original audience/template/authorization")
	}
	var recipients, outbox, audits int
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM campaign_recipients WHERE campaign_id=$1),
		(SELECT count(*) FROM jobs WHERE resource_id=$1 AND kind='campaign_scan'),
		(SELECT count(*) FROM audit_events WHERE resource_id=$1 AND action='campaign.created')`, record.ID).Scan(&recipients, &outbox, &audits); err != nil || recipients != 5 || outbox != 1 || audits != 1 {
		t.Fatalf("campaign/audience/job/audit did not commit once: %v", err)
	}
	equivalent := input
	equivalent.Audience.ClientIDs = append([]string{reserved.ID}, audience.ClientIDs...)
	equivalent.SendAt = sendAt.In(time.FixedZone("", -3*60*60)).Format(time.RFC3339)
	source.Set(sendAt.Add(time.Hour))
	replay, err := service.CreateCampaign(ctx, ownerID, "", businessID, key, equivalent)
	if err != nil || string(replay.Body) != string(result.Body) {
		t.Fatalf("canonical replay failed after scheduled time: %v", err)
	}
	source.Set(now)
	changed := input
	changed.SendAt = sendAt.Add(time.Minute).Format(time.RFC3339)
	if _, err := service.CreateCampaign(ctx, ownerID, "", businessID, key, changed); !errors.Is(err, store.ErrIdempotencyConflict) {
		t.Fatalf("key accepted a different campaign command: %v", err)
	}
	if _, err := service.GetCampaign(ctx, ownerID, foreignBusinessID, record.ID); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("campaign leaked to another business: %v", err)
	}
	invalidTemplate := previewInput
	invalidTemplate.TemplateID = reminderTemplateID
	if _, err := service.PreviewCampaign(ctx, ownerID, businessID, invalidTemplate); !errors.Is(err, ErrTemplateUnavailable) {
		t.Fatalf("reminder template accepted for campaign: %v", err)
	}
	invalidAudience := previewInput
	invalidAudience.Audience = Audience{Mode: "clients", ClientIDs: []string{httpapi.NewID()}}
	if _, err := service.PreviewCampaign(ctx, ownerID, businessID, invalidAudience); !errors.Is(err, crm.ErrNotFound) {
		t.Fatalf("foreign/unknown selected client accepted: %v", err)
	}
	past := input
	past.SendAt = now.Format(time.RFC3339)
	if _, err := service.CreateCampaign(ctx, ownerID, "", businessID, rand.Text(), past); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("nonfuture campaign accepted: %v", err)
	}
	empty := input
	empty.Audience = Audience{Mode: "clients", ClientIDs: []string{eligible.ID}, History: "completed"}
	if _, err := service.CreateCampaign(ctx, ownerID, "", businessID, rand.Text(), empty); !errors.Is(err, ErrEmptyAudience) {
		t.Fatalf("zero-matching audience scheduled: %v", err)
	}
	countEffects := func() [5]int {
		t.Helper()
		var counts [5]int
		err := db.Pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM campaigns WHERE business_id=$1),
			(SELECT count(*) FROM campaign_recipients WHERE business_id=$1),
			(SELECT count(*) FROM jobs WHERE business_id=$1 AND kind='campaign_scan'),
			(SELECT count(*) FROM idempotency_records WHERE business_id=$1 AND operation='campaign.create'),
			(SELECT count(*) FROM audit_events WHERE business_id=$1 AND action='campaign.created')`, businessID).
			Scan(&counts[0], &counts[1], &counts[2], &counts[3], &counts[4])
		if err != nil {
			t.Fatal(err)
		}
		return counts
	}
	before := countEffects()
	rollbackKey := rand.Text()
	func() {
		if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
				t.Fatal(err)
			}
		}()
		if _, err := service.CreateCampaign(ctx, ownerID, "", businessID, rollbackKey, input); err == nil {
			t.Fatal("campaign committed without mandatory audit")
		}
		if after := countEffects(); after != before {
			t.Fatalf("audit failure leaked campaign effects: before=%v after=%v", before, after)
		}
	}()
	if _, err := service.CreateCampaign(ctx, ownerID, "", businessID, rollbackKey, input); err != nil {
		t.Fatalf("rolled-back idempotency key was consumed: %v", err)
	}
	if after := countEffects(); after != [5]int{before[0] + 1, before[1] + 5, before[2] + 1, before[3] + 1, before[4] + 1} {
		t.Fatal("campaign retry failed to persist exactly one complete operation")
	}
	segmentInput := input
	segmentInput.Audience = Audience{Mode: "segment", History: "none"}
	segmentResult, err := service.CreateCampaign(ctx, ownerID, "", businessID, rand.Text(), segmentInput)
	if err != nil {
		t.Fatal(err)
	}

	var segmentCampaign CampaignRecord
	if err := json.Unmarshal(segmentResult.Body, &segmentCampaign); err != nil {
		t.Fatal(err)
	}
	later := createClient("Entrou depois", "+5511991234567")
	var included bool
	if err := db.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM campaign_recipients WHERE campaign_id=$1 AND client_id=$2)", segmentCampaign.ID, later.ID).Scan(&included); err != nil || included {
		t.Fatalf("scheduled segment audience was not materialized: %v", err)
	}
	var retainedIntent MessageIntent
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		var err error
		retainedIntent, err = insertMessageIntent(ctx, tx, businessID, IntentInput{ClientID: eligible.ID, Kind: ScheduledCampaign, CampaignID: record.ID,
			AuthorizerID: ownerID, ConfigurationVersion: record.Version, TemplateID: templateID})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE message_intents SET status='submitted' WHERE id=$1", retainedIntent.ID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE campaign_recipients SET intent_id=$3 WHERE campaign_id=$1 AND client_id=$2", record.ID, eligible.ID, retainedIntent.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CancelCampaign(ctx, ownerID, "", businessID, record.ID, rand.Text(), record.Version+1); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale campaign cancellation accepted: %v", err)
	}
	cancelKey := rand.Text()
	canceled, err := service.CancelCampaign(ctx, ownerID, "", businessID, record.ID, cancelKey, record.Version)
	if err != nil {
		t.Fatal(err)
	}
	replayedCancel, err := service.CancelCampaign(ctx, ownerID, "", businessID, record.ID, cancelKey, record.Version)
	if err != nil || string(replayedCancel.Body) != string(canceled.Body) {
		t.Fatalf("campaign cancellation did not replay exactly: %v", err)
	}
	var retainedStatus, jobStatus string
	var pendingCanceled int
	if err := db.Pool.QueryRow(ctx, `SELECT i.status,j.status,(SELECT count(*) FROM campaign_recipients WHERE campaign_id=$1 AND status='canceled')
		FROM message_intents i JOIN jobs j ON j.resource_id=$1 AND j.kind='campaign_scan' WHERE i.id=$2`,
		record.ID, retainedIntent.ID).Scan(&retainedStatus, &jobStatus, &pendingCanceled); err != nil || retainedStatus != "submitted" || jobStatus != "canceled" || pendingCanceled != 4 {
		t.Fatalf("cancel erased retained outcomes or left pending selection active: %v", err)
	}
}

func TestAudienceRequiresExplicitSelectionAndCanonicalizesClientSet(t *testing.T) {
	id := httpapi.NewID()
	for _, input := range []Audience{
		{},
		{Mode: "clients"},
		{Mode: "segment", ClientIDs: []string{id}},
		{Mode: "clients", ClientIDs: []string{"invalid"}},
		{Mode: "segment", History: "invalid"},
		{Mode: "segment", InactiveDays: new(int32(0))},
		{Mode: "segment", ServiceID: "invalid"},
	} {
		if _, err := normalizeAudience(input); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("invalid audience accepted: %+v error=%v", input, err)
		}
	}
	result, err := normalizeAudience(Audience{Mode: "clients", ClientIDs: []string{id, id}})
	if err != nil || len(result.ClientIDs) != 1 || result.History != "all" {
		t.Fatal("equivalent selected-client sets did not canonicalize")
	}
}

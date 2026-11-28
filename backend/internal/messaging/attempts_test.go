package messaging

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"organizagenda/internal/business"
	"organizagenda/internal/catalog"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/store"
)

func insertCampaignFixture(ctx context.Context, tx pgx.Tx, businessID string, input IntentInput) error {
	if input.Kind != ScheduledCampaign {
		return nil
	}
	result, err := tx.Exec(ctx, `INSERT INTO campaigns
		(id,business_id,authorizer_id,channel_id,template_id,template_version,template_name,template_language,template_content_hash,audience,send_at)
		SELECT $1,$2,$3,channel_id,id,version,name,language,reviewed_content_hash,'{"mode":"segment","history":"all"}'::jsonb,clock_timestamp()+INTERVAL '1 day'
		FROM message_templates WHERE business_id=$2 AND id=$4 ON CONFLICT(id) DO NOTHING`,
		input.CampaignID, businessID, input.AuthorizerID, input.TemplateID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		var found bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM campaigns WHERE business_id=$1 AND id=$2)", businessID, input.CampaignID).Scan(&found); err != nil {
			return err
		}
		if !found {
			return ErrInvalidInput
		}
	}
	return nil
}

func testDurableMessagePreparation(t *testing.T, db *store.Store, ownerID, businessID, templateID string) {
	t.Helper()
	ctx := context.Background()
	client, err := (&crm.Service{DB: db}).CreateClient(ctx, ownerID, "", businessID, crm.ClientInput{Name: "Cliente", Phone: "+5511999999999"})
	if err != nil {
		t.Fatal(err)
	}
	catalogs := &catalog.Service{DB: db}
	professional, err := catalogs.CreateProfessional(ctx, ownerID, "", businessID, catalog.ProfessionalInput{Name: "Profissional"})
	if err != nil {
		t.Fatal(err)
	}
	service, err := catalogs.CreateService(ctx, ownerID, "", businessID, catalog.ServiceInput{Name: "Servico", DurationMinutes: 30})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	createCycle := func(start time.Time) string {
		t.Helper()
		id := httpapi.NewID()
		if _, err := db.Pool.Exec(ctx, `INSERT INTO appointments
			(id,business_id,client_id,professional_id,service_id,client_name_snapshot,professional_name_snapshot,service_name_snapshot,
			duration_minutes,start_at,end_at,status) VALUES($1,$2,$3,$4,$5,'Cliente','Profissional','Servico',30,$6,$7,'completed')`,
			id, businessID, client.ID, professional.ID, service.ID, start, start.Add(30*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO consumptions
			(id,business_id,appointment_id,client_id,professional_id,service_id,client_name_snapshot,professional_name_snapshot,service_name_snapshot,
			duration_minutes,occurred_at,recorded_at)
			SELECT $1,business_id,id,client_id,professional_id,service_id,client_name_snapshot,professional_name_snapshot,service_name_snapshot,
			duration_minutes,start_at,$3 FROM appointments WHERE id=$2`, httpapi.NewID(), id, now); err != nil {
			t.Fatal(err)
		}
		return id
	}
	createIntent := func(input IntentInput) MessageIntent {
		t.Helper()
		var result MessageIntent
		err := db.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
			if err := business.RequireAccess(ctx, tx, ownerID, businessID); err != nil {
				return nil, err
			}
			if err := insertCampaignFixture(ctx, tx, businessID, input); err != nil {
				return nil, err
			}
			var err error
			result, err = insertMessageIntent(ctx, tx, businessID, input)
			if err != nil {
				return nil, err
			}
			return []store.AuditEvent{{ActorID: ownerID, Origin: store.OriginAccount, BusinessID: businessID,
				ResourceType: "message_intent", ResourceID: result.ID, Action: "message_intent.created"}}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	prepare := func(intent MessageIntent, at time.Time) (PreparedAttempt, error) {
		var result PreparedAttempt
		err := db.Write(ctx, func(tx pgx.Tx) ([]store.AuditEvent, error) {
			if err := business.RequireAccess(ctx, tx, ownerID, businessID); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, "SELECT id FROM whatsapp_channels WHERE business_id=$1 FOR SHARE", businessID); err != nil {
				return nil, err
			}
			var err error
			result, err = prepareMessageAttempt(ctx, tx, intent, client.DestinationVersion, at)
			if err != nil {
				return nil, err
			}
			return []store.AuditEvent{{ActorID: ownerID, Origin: store.OriginAccount, BusinessID: businessID,
				ResourceType: "message_attempt", ResourceID: result.ID, Action: "message_attempt.prepared"}}, nil
		})
		return result, err
	}
	cycle := createCycle(now.Add(-30 * 24 * time.Hour))
	input := IntentInput{ClientID: client.ID, Kind: Reactivation, CycleAppointmentID: cycle, AuthorizerID: ownerID, ConfigurationVersion: 1, TemplateID: templateID}
	intent := createIntent(input)
	if replay := createIntent(input); replay.ID != intent.ID {
		t.Fatal("logical cycle created another intent")
	}
	attempt, err := prepare(intent, now)
	if err != nil || attempt.State != "prepared" || attempt.Correlation == "" {
		t.Fatalf("durable preparation failed: %v", err)
	}
	var state, destination, storedCycle, reserved string
	var accepted, delivered, applied *time.Time
	if err := db.Pool.QueryRow(ctx, `SELECT a.state,a.destination,a.cycle_appointment_id::text,g.reserved_campaign_attempt_id::text,
		a.accepted_at,a.delivered_at,a.acceptance_applied_at FROM message_attempts a
		JOIN client_dispatch_gates g ON g.business_id=a.business_id AND g.client_id=a.client_id WHERE a.id=$1`, attempt.ID).
		Scan(&state, &destination, &storedCycle, &reserved, &accepted, &delivered, &applied); err != nil ||
		state != "prepared" || destination != client.Phone || storedCycle != cycle || reserved != attempt.ID || accepted != nil || delivered != nil || applied != nil {
		t.Fatalf("preparation claimed success or failed to reserve durably: %v", err)
	}
	t.Run("durable owning job", func(t *testing.T) {
		testPreparedJobOwnership(t, db, businessID, intent.ID, attempt.ID, now)
	})
	intent, err = scanIntent(db.Pool.QueryRow(ctx, "SELECT "+intentColumns+" FROM message_intents WHERE id=$1", intent.ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepare(intent, now.Add(365*24*time.Hour)); !errors.Is(err, ErrAttemptExists) {
		t.Fatalf("old prepared attempt authorized a blind retry: %v", err)
	}
	newCycle := createCycle(now.Add(-24 * time.Hour))
	for _, query := range []string{
		"UPDATE message_attempts SET cycle_appointment_id=$2 WHERE id=$1",
		"UPDATE message_intents SET cycle_appointment_id=$2 WHERE id=$1",
	} {
		id := attempt.ID
		if query == "UPDATE message_intents SET cycle_appointment_id=$2 WHERE id=$1" {
			id = intent.ID
		}
		_, err := db.Pool.Exec(ctx, query, id, newCycle)
		var postgres *pgconn.PgError
		if !errors.As(err, &postgres) || postgres.Code != "42501" {
			t.Fatalf("reactivation cycle identity changed: %v", err)
		}
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE message_attempts SET state='unknown',provider_message_id='fixture-message',
		provider_recipient_id='provider-identity-distinct-from-phone' WHERE id=$1`, attempt.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := prepare(intent, now.Add(365*24*time.Hour)); !errors.Is(err, ErrAttemptExists) {
		t.Fatalf("unknown result became retryable with age: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE message_attempts SET provider_recipient_id='different-recipient' WHERE id=$1", attempt.ID); err == nil {
		t.Fatal("provider-verified recipient identity was replaced")
	}
	newInput := input
	newInput.CycleAppointmentID = newCycle
	newIntent := createIntent(newInput)
	if _, err := prepare(newIntent, now.Add(365*24*time.Hour)); !errors.Is(err, ErrCampaignReserved) {
		t.Fatalf("new cycle bypassed unresolved old attempt: %v", err)
	}

	otherClient, err := (&crm.Service{DB: db}).CreateClient(ctx, ownerID, "", businessID, crm.ClientInput{Name: "Outra cliente", Phone: "+5511988888888"})
	if err != nil {
		t.Fatal(err)
	}
	invalid := newInput
	invalid.ClientID = otherClient.ID
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, insertErr := insertMessageIntent(ctx, tx, businessID, invalid)
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var postgres *pgconn.PgError
	if !errors.As(insertErr, &postgres) || postgres.Code != "23503" {
		t.Fatalf("another client's completed cycle was accepted: %v", insertErr)
	}
	makeCampaign := func() MessageIntent {
		return createIntent(IntentInput{ClientID: otherClient.ID, Kind: ScheduledCampaign, CampaignID: httpapi.NewID(),
			AuthorizerID: ownerID, ConfigurationVersion: 1, TemplateID: templateID})
	}
	competitors := []MessageIntent{makeCampaign(), makeCampaign()}
	var wait sync.WaitGroup
	begin := make(chan struct{})
	failures := make([]error, len(competitors))
	for index, candidate := range competitors {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-begin
			_, failures[index] = prepare(candidate, now)
		}()
	}
	close(begin)
	wait.Wait()
	successes := 0
	for _, err := range failures {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrCampaignReserved) {
			t.Fatalf("unexpected preparation race result: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent campaign preparations committed=%d", successes)
	}
	limited, err := (&crm.Service{DB: db}).CreateClient(ctx, ownerID, "", businessID, crm.ClientInput{Name: "Cliente com limite", Phone: "+5511977777777"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE client_dispatch_gates SET last_campaign_accepted_at=$3 WHERE business_id=$1 AND client_id=$2`,
		businessID, limited.ID, now.Add(-168*time.Hour)); err != nil {
		t.Fatal(err)
	}
	limitedIntent := createIntent(IntentInput{ClientID: limited.ID, Kind: ScheduledCampaign, CampaignID: httpapi.NewID(),
		AuthorizerID: ownerID, ConfigurationVersion: 1, TemplateID: templateID})
	if _, err := prepare(limitedIntent, now.Add(-time.Microsecond)); !errors.Is(err, ErrCampaignFrequency) {
		t.Fatalf("campaign frequency allowed preparation before exact 168-hour boundary: %v", err)
	}
	if _, err := prepare(limitedIntent, now); err != nil {
		t.Fatalf("exact 168-hour boundary remained blocked: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE client_dispatch_gates SET last_campaign_accepted_at=$3 WHERE business_id=$1 AND client_id=$2`,
		businessID, limited.ID, now.Add(-169*time.Hour)); err == nil {
		t.Fatal("campaign acceptance counter moved backwards")
	}
}

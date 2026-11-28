package messaging

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"organizagenda/internal/business"
	"organizagenda/internal/catalog"
	"organizagenda/internal/clock"
	"organizagenda/internal/crm"
	"organizagenda/internal/httpapi"
	"organizagenda/internal/jobs"
	"organizagenda/internal/store"
	"organizagenda/internal/testkit"
)

func testReactivationCycles(t *testing.T, database *testkit.Database, db *store.Store, ownerID, businessID, foreignBusinessID, templateID, reminderID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	source := clock.NewFake(now)
	service := &Service{DB: db, Clock: source}
	catalogService := &catalog.Service{DB: db}
	professional, err := catalogService.CreateProfessional(ctx, ownerID, "", businessID, catalog.ProfessionalInput{Name: "Reativacao"})
	if err != nil {
		t.Fatal(err)
	}
	offering, err := catalogService.CreateService(ctx, ownerID, "", businessID, catalog.ServiceInput{Name: "Reativacao", DurationMinutes: 30})
	if err != nil {
		t.Fatal(err)
	}
	client := func(name string) crm.Client {
		t.Helper()
		result, err := (&crm.Service{DB: db}).CreateClient(ctx, ownerID, "", businessID, crm.ClientInput{Name: name, Phone: "+5511992345678"})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	cycle := func(clientID string, start time.Time) string {
		t.Helper()
		id := httpapi.NewID()
		_, err := db.Pool.Exec(ctx, `WITH saved AS (
			INSERT INTO appointments(id,business_id,client_id,professional_id,service_id,client_name_snapshot,professional_name_snapshot,service_name_snapshot,
				duration_minutes,start_at,end_at,status) VALUES($1,$2,$3,$4,$5,'Cliente','Profissional','Servico',30,$6,$7,'completed') RETURNING *)
			INSERT INTO consumptions(id,business_id,appointment_id,client_id,professional_id,service_id,
				client_name_snapshot,professional_name_snapshot,service_name_snapshot,duration_minutes,occurred_at,recorded_at)
			SELECT $8,business_id,id,client_id,professional_id,service_id,client_name_snapshot,professional_name_snapshot,service_name_snapshot,
				duration_minutes,start_at,$9 FROM saved`, id, businessID, clientID, professional.ID, offering.ID, start, start.Add(30*time.Minute), httpapi.NewID(), now)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	noHistory := client("Sem historico para reativacao")
	before := client("Antes do limite")
	cycle(before.ID, now.Add(-7*24*time.Hour).Add(time.Microsecond))
	boundary := client("Limite exato")
	boundaryCycle := cycle(boundary.ID, now.Add(-7*24*time.Hour))
	frequent := client("Reavaliar frequencia")
	cycle(frequent.ID, now.Add(-10*24*time.Hour))
	if _, err := db.Pool.Exec(ctx, "UPDATE client_dispatch_gates SET last_campaign_accepted_at=$3 WHERE business_id=$1 AND client_id=$2", businessID, frequent.ID, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	consumed := client("Ciclo ja aceito")
	consumedCycle := cycle(consumed.ID, now.Add(-14*24*time.Hour))
	tied := client("Ultima visita empatada")
	tiedCycles := []string{cycle(tied.ID, now.Add(-7*24*time.Hour)), cycle(tied.ID, now.Add(-7*24*time.Hour))}
	slices.Sort(tiedCycles)
	if _, err := service.GetReactivationRule(ctx, ownerID, businessID); !errors.Is(err, ErrReactivationNotConfigured) {
		t.Fatalf("missing reactivation rule was not explicit: %v", err)
	}
	input := ReactivationInput{Enabled: true, InactiveDays: 7, TemplateID: templateID, ExpectedVersion: new(int64(0))}
	for _, bad := range []ReactivationInput{
		{Enabled: true, InactiveDays: 0, TemplateID: templateID, ExpectedVersion: new(int64(0))},
		{Enabled: true, InactiveDays: 7, TemplateID: templateID},
		{Enabled: true, InactiveDays: 7, TemplateID: reminderID, ExpectedVersion: new(int64(0))},
	} {
		if _, err := service.PutReactivationRule(ctx, ownerID, "", businessID, bad); err == nil {
			t.Fatal("invalid reactivation rule accepted")
		}
	}
	if _, err := service.PutReactivationRule(ctx, ownerID, "", foreignBusinessID, input); !errors.Is(err, business.ErrNotFound) {
		t.Fatalf("reactivation crossed business scope: %v", err)
	}
	func() {
		if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
				t.Fatal(err)
			}
		}()
		if _, err := service.PutReactivationRule(ctx, ownerID, "", businessID, input); err == nil {
			t.Fatal("reactivation configuration committed without audit")
		}
		var count int
		if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM reactivation_rules WHERE business_id=$1)
			+(SELECT count(*) FROM jobs WHERE business_id=$1 AND kind='reactivation_scan')`, businessID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("configuration/outbox leaked on audit failure: %v", err)
		}
	}()
	rule, err := service.PutReactivationRule(ctx, ownerID, "", businessID, input)
	if err != nil || rule.Version != 1 || !rule.Enabled {
		t.Fatalf("reactivation configuration failed: %v", err)
	}
	if _, err := service.PutReactivationRule(ctx, ownerID, "", businessID, input); !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("stale reactivation version accepted: %v", err)
	}
	var consumedIntent MessageIntent
	if err := pgx.BeginFunc(ctx, db.Pool, func(tx pgx.Tx) error {
		var err error
		consumedIntent, err = insertMessageIntent(ctx, tx, businessID, IntentInput{ClientID: consumed.ID, Kind: Reactivation, CycleAppointmentID: consumedCycle,
			AuthorizerID: ownerID, ConfigurationVersion: rule.Version, TemplateID: templateID})
		if err != nil {
			return err
		}
		attempt, err := prepareMessageAttempt(ctx, tx, consumedIntent, consumed.DestinationVersion, now.Add(-24*time.Hour))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE message_attempts SET state='accepted',accepted_at=$2,acceptance_applied_at=$2 WHERE id=$1", attempt.ID, now.Add(-24*time.Hour)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE client_dispatch_gates SET reserved_campaign_attempt_id=NULL,last_campaign_accepted_at=$3
			WHERE business_id=$1 AND client_id=$2`, businessID, consumed.ID, now.Add(-24*time.Hour))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	queue := &jobs.Queue{Pool: db.Pool}
	claimScan := func() jobs.Job {
		t.Helper()
		claimed, err := queue.Claim(ctx, httpapi.NewID(), []string{"reactivation_scan"}, source.Now(), 30*time.Second, 1)
		if err != nil || len(claimed) != 1 {
			t.Fatalf("scan not durably scheduled: %v", err)
		}
		return claimed[0]
	}
	drain := func(claim jobs.Job) ReactivationScanResult {
		t.Helper()
		var total ReactivationScanResult
		for page := 0; page < 20; page++ {
			result, err := service.ProcessReactivationScan(ctx, claim, 1)
			if err != nil {
				t.Fatal(err)
			}
			total.Selected += result.Selected
			total.Queued += result.Queued
			total.Deferred += result.Deferred
			if result.Done {
				total.Done = true
				return total
			}
		}
		t.Fatal("scanner did not finish bounded pages")
		return total
	}
	claim := claimScan()
	func() {
		var beforeCount, afterCount, beforeDispatches int
		if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM message_intents WHERE business_id=$1),
			(SELECT count(*) FROM jobs WHERE business_id=$1 AND kind='message_dispatch')`, businessID).Scan(&beforeCount, &beforeDispatches); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Migrator.Exec(ctx, "REVOKE INSERT ON audit_events FROM organizagenda_app"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := database.Migrator.Exec(ctx, "GRANT INSERT ON audit_events TO organizagenda_app"); err != nil {
				t.Fatal(err)
			}
		}()
		if _, err := service.ProcessReactivationScan(ctx, claim, 1); err == nil {
			t.Fatal("scan advanced without mandatory audit")
		}
		var persistedCursor *string
		var dispatches int
		if err := db.Pool.QueryRow(ctx, `SELECT cursor_id::text,(SELECT count(*) FROM message_intents WHERE business_id=$2),
			(SELECT count(*) FROM jobs WHERE business_id=$2 AND kind='message_dispatch') FROM jobs WHERE id=$1`,
			claim.ID, businessID).Scan(&persistedCursor, &afterCount, &dispatches); err != nil || persistedCursor != nil || afterCount != beforeCount || dispatches != beforeDispatches {
			t.Fatalf("scan audit failure retained cursor, intent or dispatch work: %v", err)
		}
	}()
	firstPage, err := service.ProcessReactivationScan(ctx, claim, 1)
	if err != nil || firstPage.Done || firstPage.Selected != 1 {
		t.Fatalf("scanner was not paginated: %+v error=%v", firstPage, err)
	}
	var cursor string
	if err := db.Pool.QueryRow(ctx, "SELECT cursor_id::text FROM jobs WHERE id=$1", claim.ID).Scan(&cursor); err != nil || cursor == "" {
		t.Fatalf("scan cursor was not persisted: %v", err)
	}
	rest := drain(claim)
	if firstPage.Selected+rest.Selected != 3 || firstPage.Queued+rest.Queued != 3 || firstPage.Deferred+rest.Deferred != 1 {
		t.Fatalf("reactivation history/boundary/frequency selection differs: first=%+v rest=%+v", firstPage, rest)
	}
	if _, err := service.ProcessReactivationScan(ctx, claim, 1); !errors.Is(err, jobs.ErrClaimLost) {
		t.Fatalf("completed claim processed twice: %v", err)
	}
	var currentCycle string
	if err := db.Pool.QueryRow(ctx, "SELECT cycle_appointment_id::text FROM message_intents WHERE business_id=$1 AND client_id=$2 AND kind='reactivation'", businessID, boundary.ID).Scan(&currentCycle); err != nil || currentCycle != boundaryCycle {
		t.Fatalf("exact threshold did not create original cycle: %v", err)
	}
	if err := db.Pool.QueryRow(ctx, "SELECT cycle_appointment_id::text FROM message_intents WHERE business_id=$1 AND client_id=$2 AND kind='reactivation'", businessID, tied.ID).Scan(&currentCycle); err != nil || currentCycle != tiedCycles[1] {
		t.Fatalf("latest visit tie break differs from CRM: %v", err)
	}
	var forbidden, consumedJobs int
	if err := db.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM message_intents WHERE business_id=$1 AND client_id=ANY($2::uuid[]) AND kind='reactivation'),
		(SELECT count(*) FROM jobs WHERE resource_id=$3 AND kind='message_dispatch')`, businessID, []string{noHistory.ID, before.ID}, consumedIntent.ID).Scan(&forbidden, &consumedJobs); err != nil || forbidden != 0 || consumedJobs != 0 {
		t.Fatalf("scanner included no-history/premature/consumed cycles: %v", err)
	}
	var deferredUntil time.Time
	if err := db.Pool.QueryRow(ctx, `SELECT j.run_after FROM jobs j JOIN message_intents i ON i.id=j.resource_id
		WHERE i.business_id=$1 AND i.client_id=$2 AND j.kind='message_dispatch'`, businessID, frequent.ID).Scan(&deferredUntil); err != nil || !deferredUntil.Equal(now.Add(167*time.Hour)) {
		t.Fatalf("frequency did not retain reevaluation at exact boundary: %v", err)
	}
	alternateTemplateID := httpapi.NewID()
	if _, err := database.Migrator.Exec(ctx, `INSERT INTO message_templates(id,business_id,channel_id,provider_id,name,language,category,purpose,approval_status,parameter_format,
		variables,reviewed_content_hash,blocked_reason,enabled)
		SELECT $2,business_id,channel_id,'987654321','novo_retorno',language,category,purpose,approval_status,parameter_format,
		variables,reviewed_content_hash,blocked_reason,enabled FROM message_templates WHERE id=$1`, templateID, alternateTemplateID); err != nil {
		t.Fatal(err)
	}
	input.TemplateID = alternateTemplateID
	input.ExpectedVersion = &rule.Version
	rule, err = service.PutReactivationRule(ctx, ownerID, "", businessID, input)
	if err != nil {
		t.Fatal(err)
	}
	if result := drain(claimScan()); result.Selected != 3 || result.Queued != 3 {
		t.Fatalf("configuration change recreated consumed cycle or lost idle candidates: %+v", result)
	}
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM message_intents WHERE business_id=$1 AND client_id=$2 AND kind='reactivation'", businessID, consumed.ID).Scan(&forbidden); err != nil || forbidden != 1 {
		t.Fatalf("changing rule/template reset consumption: %v", err)
	}
	newCycle := cycle(consumed.ID, now.Add(-8*24*time.Hour))
	input.ExpectedVersion = &rule.Version
	rule, err = service.PutReactivationRule(ctx, ownerID, "", businessID, input)
	if err != nil {
		t.Fatal(err)
	}
	if result := drain(claimScan()); result.Selected != 4 || result.Queued != 4 {
		t.Fatalf("new attendance did not produce fresh eligibility: %+v", result)
	}
	var newIntents int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM message_intents WHERE business_id=$1 AND client_id=$2 AND cycle_appointment_id=$3", businessID, consumed.ID, newCycle).Scan(&newIntents); err != nil || newIntents != 1 {
		t.Fatalf("new attendance was not bound to a new immutable cycle: %v", err)
	}
	var oldAcceptances, newAcceptances int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE i.cycle_appointment_id=$3),
		count(*) FILTER(WHERE i.cycle_appointment_id=$4)
		FROM message_attempts a JOIN message_intents i ON i.id=a.intent_id
		WHERE i.business_id=$1 AND i.client_id=$2 AND a.accepted_at IS NOT NULL`,
		businessID, consumed.ID, consumedCycle, newCycle).Scan(&oldAcceptances, &newAcceptances); err != nil ||
		oldAcceptances != 1 || newAcceptances != 0 {
		t.Fatalf("rule changes or new attendance copied/repeated cycle acceptance: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE whatsapp_channels SET enabled=false WHERE business_id=$1", businessID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.Pool.Exec(ctx, "UPDATE whatsapp_channels SET enabled=true WHERE business_id=$1", businessID); err != nil {
			t.Fatal(err)
		}
	}()
	input.ExpectedVersion = &rule.Version
	input.Enabled = false
	rule, err = service.PutReactivationRule(ctx, ownerID, "", businessID, input)
	if err != nil || rule.Enabled {
		t.Fatalf("offline automation disable failed: %v", err)
	}
	var activeScans int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM jobs WHERE business_id=$1 AND kind='reactivation_scan' AND status IN ('pending','running')", businessID).Scan(&activeScans); err != nil || activeScans != 0 {
		t.Fatalf("disabled rule left scanner active: %v", err)
	}
	input.Enabled = true
	input.ExpectedVersion = &rule.Version
	if _, err := service.PutReactivationRule(ctx, ownerID, "", businessID, input); !errors.Is(err, ErrChannelUnavailable) {
		t.Fatalf("offline channel permitted activation: %v", err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE whatsapp_channels SET enabled=true WHERE business_id=$1", businessID); err != nil {
		t.Fatal(err)
	}
	input.InactiveDays = 2147483647
	rule, err = service.PutReactivationRule(ctx, ownerID, "", businessID, input)
	if err != nil {
		t.Fatalf("positive int32 inactivity threshold overflowed: %v", err)
	}
	if result := drain(claimScan()); result.Selected != 0 || result.Queued != 0 {
		t.Fatal("extreme threshold selected premature clients")
	}

	testReactivationAttribution(t, db, ownerID, businessID, consumed.ID, professional.ID, offering.ID, now.Add(-24*time.Hour))
}

// O resultado da organizadora conta como reativação o agendamento criado até
// 30 dias depois da mensagem de reativação aceita, autorizada por ela.
func testReactivationAttribution(t *testing.T, db *store.Store, authorizerID, businessID, clientID, professionalID, serviceID string, acceptedAt time.Time) {
	t.Helper()
	ctx := context.Background()
	membership := httpapi.NewID()
	if _, err := db.Pool.Exec(ctx, "INSERT INTO business_memberships(id,business_id,account_id,role) VALUES($1,$2,$3,'organizer')",
		membership, businessID, authorizerID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.Pool.Exec(ctx, "DELETE FROM business_memberships WHERE id=$1", membership); err != nil {
			t.Fatal(err)
		}
	}()
	results := &crm.Service{DB: db, Clock: clock.NewFake(acceptedAt)}
	read := func() crm.OrganizerMetrics {
		t.Helper()
		mine, err := results.MyResults(ctx, authorizerID, "2026-11")
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range mine.Items {
			if item.ID == businessID {
				return item.Metrics
			}
		}
		t.Fatal("organizer business missing from results")
		return crm.OrganizerMetrics{}
	}
	var inserted []string
	defer func() {
		if _, err := db.Pool.Exec(ctx, "DELETE FROM appointments WHERE id=ANY($1::uuid[])", inserted); err != nil {
			t.Fatal(err)
		}
	}()
	insert := func(start, created time.Time, status string) {
		t.Helper()
		id := httpapi.NewID()
		inserted = append(inserted, id)
		if _, err := db.Pool.Exec(ctx, `INSERT INTO appointments(id,business_id,client_id,professional_id,service_id,client_name_snapshot,
			professional_name_snapshot,service_name_snapshot,duration_minutes,start_at,end_at,status,price_cents,source,created_at)
			VALUES($1,$2,$3,$4,$5,'Cliente','Profissional','Servico',30,$6,$7,$8,5000,'public',$9)`,
			id, businessID, clientID, professionalID, serviceID, start, start.Add(30*time.Minute), status, created); err != nil {
			t.Fatal(err)
		}
	}
	before := read()
	insert(time.Date(2026, 11, 20, 15, 0, 0, 0, time.UTC), acceptedAt.Add(-time.Hour), "completed")
	insert(time.Date(2026, 11, 20, 16, 0, 0, 0, time.UTC), acceptedAt.Add(12*time.Hour), "canceled")
	insert(time.Date(2026, 11, 21, 15, 0, 0, 0, time.UTC), acceptedAt.Add(31*24*time.Hour), "completed")
	if after := read(); after.Reactivations != before.Reactivations || after.RevenueCents != before.RevenueCents {
		t.Fatalf("appointments outside the reactivation window were attributed: %+v -> %+v", before, after)
	}
	insert(time.Date(2026, 11, 22, 15, 0, 0, 0, time.UTC), acceptedAt.Add(12*time.Hour), "completed")
	after := read()
	if after.Reactivations != before.Reactivations+1 || after.RevenueCents != before.RevenueCents+5000 || after.Created != before.Created {
		t.Fatalf("reactivated appointment not attributed: %+v -> %+v", before, after)
	}
}

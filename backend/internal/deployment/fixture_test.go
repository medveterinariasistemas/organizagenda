package deployment

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"testing"
	"time"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/identity"
	"organizagenda/internal/store"
)

type fixture struct {
	Project       string `json:"project"`
	Login         string `json:"login"`
	Password      string `json:"password"`
	BusinessID    string `json:"business_id"`
	ClientID      string `json:"client_id"`
	AppointmentID string `json:"appointment_id"`
	AuthorizerID  string `json:"authorizer_id"`
}

func deploymentFixture(t *testing.T) (context.Context, *store.Store, fixture) {
	t.Helper()
	if os.Getenv("DEPLOYMENT_TEST_RUN") != "1" {
		t.Skip("owned deployment driver opt-in required")
	}
	if os.Getenv("APP_ENV") != "test" {
		t.Fatal("deployment fixture requires the test environment")
	}
	path := os.Getenv("DEPLOYMENT_FIXTURE_FILE")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > 65536 {
		t.Fatal("deployment fixture must be a private regular file")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("could not read deployment fixture")
	}
	var f fixture
	if json.Unmarshal(body, &f) != nil || !regexp.MustCompile(`^organizagenda_[a-f0-9]{12}$`).MatchString(f.Project) ||
		f.Project != os.Getenv("DEPLOYMENT_TEST_PROJECT") {
		t.Fatal("deployment fixture identity is invalid")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	db, err := store.Open(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal("deployment fixture database connection failed")
	}
	t.Cleanup(db.Close)
	if err := db.Ready(ctx); err != nil {
		t.Fatal("deployment fixture schema is not ready")
	}
	return ctx, db, f
}

func TestBootstrapFixture(t *testing.T) {
	ctx, db, f := deploymentFixture(t)
	var count int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM accounts`).Scan(&count); err != nil || count != 0 {
		t.Fatal("bootstrap fixture requires a newly empty deployment database")
	}
	if _, err := (&identity.Service{DB: db}).Bootstrap(ctx, "Deployment acceptance", f.Login, f.Password); err != nil {
		t.Fatal("could not bootstrap synthetic administrator")
	}
}

func TestUncertainDispatchFixture(t *testing.T) {
	ctx, db, f := deploymentFixture(t)
	channel, template := httpapi.NewID(), httpapi.NewID()
	intent, attempt, job := httpapi.NewID(), httpapi.NewID(), httpapi.NewID()
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal("could not begin synthetic dispatch fixture")
	}
	defer tx.Rollback(ctx)
	commands := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO whatsapp_channels(id,business_id,waba_id,phone_number_id,token_ref,app_secret_ref,verify_token_ref,
			display_phone_number,verified_name,enabled,provider_status,verification_status,synced_at)
			VALUES($1,$2,'111','222','WHATSAPP_DEPLOYMENT_UNUSED','WHATSAPP_DEPLOYMENT_UNUSED','WHATSAPP_DEPLOYMENT_UNUSED',
			'+5511999999999','Synthetic deployment',false,'DISCONNECTED','UNVERIFIED',clock_timestamp())`,
			[]any{channel, f.BusinessID}},
		{`INSERT INTO message_templates(id,business_id,channel_id,provider_id,name,language,category,purpose,approval_status,
			parameter_format,variables,reviewed_content_hash,blocked_reason,enabled)
			VALUES($1,$2,$3,'333','synthetic_reminder','pt_BR','UTILITY','reminder','APPROVED','NAMED',
			ARRAY['business_name'],repeat('a',64),'channel_disabled',false)`, []any{template, f.BusinessID, channel}},
		{`INSERT INTO message_intents(id,business_id,client_id,kind,logical_key,appointment_id,schedule_revision,
			authorizer_id,configuration_version,template_id,status,reason)
			VALUES($1,$2,$3,'reminder','reminder:' || ($4::uuid)::text || ':1',$4::uuid,1,$5,1,$6,'unknown','transport_uncertain')`,
			[]any{intent, f.BusinessID, f.ClientID, f.AppointmentID, f.AuthorizerID, template}},
		{`INSERT INTO message_attempts(id,business_id,client_id,intent_id,attempt_number,purpose,appointment_id,schedule_revision,
			channel_id,channel_version,phone_number_id,template_id,template_version,provider_template_id,template_name,
			template_language,template_content_hash,parameter_format,variables,destination,destination_version,
			opaque_correlation,state,reason,submitted_at)
			VALUES($1,$2,$3,$4,1,'reminder',$5,1,$6,1,'222',$7,1,'333','synthetic_reminder','pt_BR',repeat('a',64),
			'NAMED',ARRAY['business_name'],'+5511999999999',1,$8,'unknown','transport_uncertain',clock_timestamp())`,
			[]any{attempt, f.BusinessID, f.ClientID, intent, f.AppointmentID, channel, template, "deployment_" + httpapi.NewID()}},
		{`INSERT INTO jobs(id,business_id,kind,dedupe_key,resource_id,resource_version,run_after,status,reason,
			prepared_attempt_id,attempts) VALUES($1,$2,'message.submit',$3,$4,1,clock_timestamp()-interval '1 hour',
			'unknown','awaiting_reconciliation',$5,1)`, []any{job, f.BusinessID, "deployment:" + intent, intent, attempt}},
		{`INSERT INTO jobs(id,business_id,kind,dedupe_key,resource_id,resource_version,run_after)
			VALUES($1,$2,'reminder.evaluate',$3,$4,1,clock_timestamp()-interval '1 hour')`,
			[]any{httpapi.NewID(), f.BusinessID, "deployment:pending:" + intent, f.AppointmentID}},
	}
	for i, command := range commands {
		if _, err := tx.Exec(ctx, command.sql, command.args...); err != nil {
			t.Fatalf("synthetic dispatch fixture command %d failed", i+1)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal("could not commit synthetic dispatch fixture")
	}
}

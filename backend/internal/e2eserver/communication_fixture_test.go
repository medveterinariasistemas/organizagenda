package e2eserver

import (
	"context"
	"fmt"
	"testing"

	"organizagenda/internal/httpapi"
	"organizagenda/internal/testkit"
)

func seedCommunicationHistory(t *testing.T, ctx context.Context, fixture *testkit.Database, actorID, businessID string, project int, entry *browserFixture) {
	t.Helper()
	professionalID, serviceID, clientID := httpapi.NewID(), httpapi.NewID(), httpapi.NewID()
	if _, err := fixture.Pool.Exec(ctx, `INSERT INTO professionals(id,business_id,name) VALUES($1,$2,'Bia')`, professionalID, businessID); err != nil {
		t.Fatal("cannot seed communication professional")
	}
	if _, err := fixture.Pool.Exec(ctx, `INSERT INTO services(id,business_id,name,duration_minutes) VALUES($1,$2,'Corte',30)`, serviceID, businessID); err != nil {
		t.Fatal("cannot seed communication service")
	}
	if _, err := fixture.Pool.Exec(ctx, `INSERT INTO clients(id,business_id,name,phone) VALUES($1,$2,'Cliente de comunicação','+5511999999999')`, clientID, businessID); err != nil {
		t.Fatal("cannot seed communication client")
	}
	entry.CommunicationClientID, entry.CommunicationAppointmentID = clientID, httpapi.NewID()
	if _, err := fixture.Pool.Exec(ctx, `INSERT INTO appointments
		(id,business_id,professional_id,client_id,service_id,client_name_snapshot,professional_name_snapshot,
		service_name_snapshot,duration_minutes,start_at,end_at,status,schedule_revision)
		VALUES($1,$2,$3,$4,$5,'Cliente de comunicação','Bia','Corte',30,
		'2030-01-07T13:00:00Z','2030-01-07T13:30:00Z','scheduled',5)`,
		entry.CommunicationAppointmentID, businessID, professionalID, clientID, serviceID); err != nil {
		t.Fatal("cannot seed communication appointment")
	}
	channelID, templateID := httpapi.NewID(), httpapi.NewID()
	if _, err := fixture.Migrator.Exec(ctx, `INSERT INTO whatsapp_channels
		(id,business_id,waba_id,phone_number_id,token_ref,app_secret_ref,verify_token_ref,display_phone_number,
		verified_name,enabled,provider_status,verification_status,synced_at)
		VALUES($1,$2,$3,$4,'WHATSAPP_E2E_TOKEN','WHATSAPP_E2E_APP_SECRET','WHATSAPP_E2E_VERIFY_TOKEN',
		'+5511999999999','Snapshot sintético de teste',true,'CONNECTED','VERIFIED',clock_timestamp())`,
		channelID, businessID, fmt.Sprintf("111%d", project), fmt.Sprintf("222%d", project)); err != nil {
		t.Fatal("cannot seed synthetic history channel")
	}
	if _, err := fixture.Migrator.Exec(ctx, `INSERT INTO message_templates
		(id,business_id,channel_id,provider_id,name,language,category,purpose,approval_status,parameter_format,
		variables,reviewed_content_hash,blocked_reason,enabled)
		VALUES($1,$2,$3,'333','lembrete_sintetico','pt_BR','UTILITY','reminder','APPROVED','NAMED',
		ARRAY['business_name','appointment_date','appointment_time'],repeat('a',64),'',true)`,
		templateID, businessID, channelID); err != nil {
		t.Fatal("cannot seed synthetic history template")
	}
	for i, status := range []string{"unknown", "submitted", "delivered", "failed", "skipped"} {
		messageID := httpapi.NewID()
		reason := ""
		if status == "unknown" {
			reason = "awaiting_reconciliation"
		} else if status == "skipped" {
			reason = "reminder_too_late"
		}
		if _, err := fixture.Pool.Exec(ctx, `INSERT INTO message_intents
			(id,business_id,client_id,kind,logical_key,appointment_id,schedule_revision,authorizer_id,configuration_version,template_id,status,reason)
			VALUES($1,$2,$3,'reminder','reminder:'||$4::uuid::text||':'||$5::bigint::text,$4,$5,$6,1,$7,$8,$9)`,
			messageID, businessID, clientID, entry.CommunicationAppointmentID, i+1, actorID, templateID, status, reason); err != nil {
			t.Fatal("cannot seed synthetic history message")
		}
		if status == "skipped" {
			continue
		}
		state := status
		if status == "submitted" {
			state = "accepted"
		}
		if _, err := fixture.Pool.Exec(ctx, `INSERT INTO message_attempts
			(id,business_id,client_id,intent_id,attempt_number,purpose,appointment_id,schedule_revision,
			channel_id,channel_version,phone_number_id,template_id,template_version,provider_template_id,
			template_name,template_language,template_content_hash,parameter_format,variables,destination,destination_version,
			opaque_correlation,state,reason,prepared_at,submitted_at,accepted_at,delivered_at,failed_at,provider_recipient_id)
			SELECT $1,$2,$3,$4,1,'reminder',$5,$6,$7,1,$8,t.id,t.version,t.provider_id,t.name,t.language,
			t.reviewed_content_hash,t.parameter_format,t.variables,'+5511999999999',1,$9,$10,$11,now(),now(),
			CASE WHEN $10<>'unknown' THEN now() END,CASE WHEN $10='delivered' THEN now() END,
			CASE WHEN $10='failed' THEN now() END,CASE WHEN $10<>'unknown' THEN '5511999999999' END
			FROM message_templates t WHERE t.id=$12`,
			httpapi.NewID(), businessID, clientID, messageID, entry.CommunicationAppointmentID, i+1,
			channelID, fmt.Sprintf("222%d", project), httpapi.NewID(), state, reason, templateID); err != nil {
			t.Fatal("cannot seed synthetic attempt evidence")
		}
	}
}

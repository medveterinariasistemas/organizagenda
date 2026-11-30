-- +goose Up
-- Gatilhos com search_path fixo: um objeto de mesmo nome em outro schema não muda o que
-- eles executam (aviso "function_search_path_mutable" do Supabase).
ALTER FUNCTION appointment_occupied_until() SET search_path = public, pg_temp;
ALTER FUNCTION create_client_dispatch_gate() SET search_path = public, pg_temp;
ALTER FUNCTION preserve_campaign_gate() SET search_path = public, pg_temp;
ALTER FUNCTION preserve_consent_history() SET search_path = public, pg_temp;
ALTER FUNCTION preserve_consumption_history() SET search_path = public, pg_temp;
ALTER FUNCTION preserve_job_identity() SET search_path = public, pg_temp;
ALTER FUNCTION preserve_message_identity() SET search_path = public, pg_temp;
ALTER FUNCTION preserve_webhook_receipt() SET search_path = public, pg_temp;
ALTER FUNCTION reject_audit_mutation() SET search_path = public, pg_temp;

-- +goose Down
ALTER FUNCTION appointment_occupied_until() RESET search_path;
ALTER FUNCTION create_client_dispatch_gate() RESET search_path;
ALTER FUNCTION preserve_campaign_gate() RESET search_path;
ALTER FUNCTION preserve_consent_history() RESET search_path;
ALTER FUNCTION preserve_consumption_history() RESET search_path;
ALTER FUNCTION preserve_job_identity() RESET search_path;
ALTER FUNCTION preserve_message_identity() RESET search_path;
ALTER FUNCTION preserve_webhook_receipt() RESET search_path;
ALTER FUNCTION reject_audit_mutation() RESET search_path;

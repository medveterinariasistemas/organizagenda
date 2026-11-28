-- +goose Up
CREATE INDEX message_history_business ON message_intents(business_id,created_at DESC,id DESC);
CREATE INDEX message_history_client ON message_intents(business_id,client_id,created_at DESC,id DESC);
CREATE INDEX message_history_campaign ON message_intents(business_id,campaign_id,created_at DESC,id DESC) WHERE campaign_id IS NOT NULL;
CREATE INDEX message_history_appointment ON message_intents(business_id,appointment_id,created_at DESC,id DESC) WHERE appointment_id IS NOT NULL;
CREATE INDEX attempt_history_message ON message_attempts(business_id,intent_id,prepared_at DESC,id DESC);
CREATE INDEX contradictory_status_message ON webhook_events(business_id,channel_id,provider_message_id)
    WHERE kind='status' AND processing_state='contradictory';
CREATE INDEX contradictory_status_correlation ON webhook_events(business_id,channel_id,opaque_correlation)
    WHERE kind='status' AND processing_state='contradictory';

-- +goose Down
DROP INDEX contradictory_status_correlation,contradictory_status_message,attempt_history_message,
    message_history_appointment,message_history_campaign,message_history_client,message_history_business;

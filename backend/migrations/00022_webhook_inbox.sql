-- +goose Up
CREATE TABLE webhook_batches (
    id uuid PRIMARY KEY,
    anchor_channel_id uuid NOT NULL REFERENCES whatsapp_channels(id),
    body_hash bytea NOT NULL CHECK (octet_length(body_hash)=32),
    first_received_at timestamptz NOT NULL,
    UNIQUE(anchor_channel_id,body_hash)
);

CREATE TABLE webhook_events (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL,
    channel_id uuid NOT NULL,
    phone_number_id text NOT NULL,
    batch_id uuid NOT NULL REFERENCES webhook_batches(id),
    dedupe_hash bytea NOT NULL CHECK (octet_length(dedupe_hash)=32),
    event_hash bytea NOT NULL CHECK (octet_length(event_hash)=32),
    kind text NOT NULL CHECK (kind IN ('status','button','unsupported','provider_error')),
    provider_message_id text NOT NULL DEFAULT '',
    context_message_id text NOT NULL DEFAULT '',
    sender_id text NOT NULL DEFAULT '',
    provider_status text NOT NULL DEFAULT '',
    opaque_correlation text NOT NULL DEFAULT '',
    reply_token_hash bytea CHECK (reply_token_hash IS NULL OR octet_length(reply_token_hash)=32),
    error_codes integer[] NOT NULL,
    occurred_at timestamptz,
    first_received_at timestamptz NOT NULL,
    processing_state text NOT NULL DEFAULT 'pending' CHECK (processing_state IN ('pending','processed','ignored','unassociated','contradictory')),
    reason text NOT NULL DEFAULT '',
    processed_at timestamptz,
    FOREIGN KEY(business_id,channel_id) REFERENCES whatsapp_channels(business_id,id),
    UNIQUE(channel_id,dedupe_hash),
    UNIQUE(business_id,id)
);
CREATE INDEX webhook_pending ON webhook_events(first_received_at,id) WHERE processing_state='pending';

-- +goose StatementBegin
CREATE FUNCTION preserve_webhook_receipt() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME='webhook_batches' THEN
        RAISE EXCEPTION 'webhook batch is immutable' USING ERRCODE='42501';
    END IF;
    IF ROW(NEW.id,NEW.business_id,NEW.channel_id,NEW.phone_number_id,NEW.batch_id,NEW.dedupe_hash,NEW.event_hash,
        NEW.kind,NEW.provider_message_id,NEW.context_message_id,NEW.sender_id,NEW.provider_status,
        NEW.opaque_correlation,NEW.reply_token_hash,NEW.error_codes,NEW.occurred_at,NEW.first_received_at)
        IS DISTINCT FROM ROW(OLD.id,OLD.business_id,OLD.channel_id,OLD.phone_number_id,OLD.batch_id,OLD.dedupe_hash,OLD.event_hash,
        OLD.kind,OLD.provider_message_id,OLD.context_message_id,OLD.sender_id,OLD.provider_status,
        OLD.opaque_correlation,OLD.reply_token_hash,OLD.error_codes,OLD.occurred_at,OLD.first_received_at) THEN
        RAISE EXCEPTION 'webhook event identity and first receipt are immutable' USING ERRCODE='42501';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER webhook_batch_immutable BEFORE UPDATE ON webhook_batches FOR EACH ROW EXECUTE FUNCTION preserve_webhook_receipt();
CREATE TRIGGER webhook_event_immutable BEFORE UPDATE ON webhook_events FOR EACH ROW EXECUTE FUNCTION preserve_webhook_receipt();
REVOKE DELETE,TRUNCATE ON webhook_batches,webhook_events FROM organizagenda_app;

-- +goose Down
DROP TABLE webhook_events,webhook_batches;
DROP FUNCTION preserve_webhook_receipt();

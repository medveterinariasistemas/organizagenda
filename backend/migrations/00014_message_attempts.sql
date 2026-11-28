-- +goose Up
ALTER TABLE consumptions ADD CONSTRAINT consumption_client_appointment_identity UNIQUE (business_id,client_id,appointment_id);
CREATE TABLE message_intents (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL,
    client_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('scheduled_campaign','reactivation','reminder')),
    logical_key text NOT NULL,
    campaign_id uuid,
    appointment_id uuid,
    schedule_revision bigint CHECK (schedule_revision > 0),
    cycle_appointment_id uuid,
    authorizer_id uuid NOT NULL REFERENCES accounts(id),
    configuration_version bigint NOT NULL CHECK (configuration_version > 0),
    template_id uuid NOT NULL,
    status text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending','prepared','submitted','delivered','failed','skipped','unknown','canceled')),
    reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    FOREIGN KEY (business_id,client_id) REFERENCES clients(business_id,id),
    FOREIGN KEY (business_id,template_id) REFERENCES message_templates(business_id,id),
    FOREIGN KEY (business_id,appointment_id) REFERENCES appointments(business_id,id),
    FOREIGN KEY (business_id,client_id,cycle_appointment_id) REFERENCES consumptions(business_id,client_id,appointment_id),
    CHECK (
        (kind='scheduled_campaign' AND campaign_id IS NOT NULL AND appointment_id IS NULL
            AND schedule_revision IS NULL AND cycle_appointment_id IS NULL
            AND logical_key='campaign:' || campaign_id::text || ':' || client_id::text)
        OR (kind='reactivation' AND campaign_id IS NULL AND appointment_id IS NULL
            AND schedule_revision IS NULL AND cycle_appointment_id IS NOT NULL
            AND logical_key='reactivation:' || client_id::text || ':' || cycle_appointment_id::text)
        OR (kind='reminder' AND campaign_id IS NULL AND appointment_id IS NOT NULL
            AND schedule_revision IS NOT NULL AND cycle_appointment_id IS NULL
            AND logical_key='reminder:' || appointment_id::text || ':' || schedule_revision::text)
    ),
    UNIQUE (business_id,logical_key),
    UNIQUE (business_id,id),
    UNIQUE (business_id,client_id,id)
);

CREATE TABLE message_attempts (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL,
    client_id uuid NOT NULL,
    intent_id uuid NOT NULL,
    attempt_number integer NOT NULL CHECK (attempt_number > 0),
    purpose text NOT NULL CHECK (purpose IN ('campaign','reminder')),
    cycle_appointment_id uuid,
    appointment_id uuid,
    schedule_revision bigint CHECK (schedule_revision > 0),
    channel_id uuid NOT NULL,
    channel_version bigint NOT NULL CHECK (channel_version > 0),
    phone_number_id text NOT NULL,
    template_id uuid NOT NULL,
    template_version bigint NOT NULL CHECK (template_version > 0),
    provider_template_id text NOT NULL,
    template_name text NOT NULL,
    template_language text NOT NULL,
    template_content_hash text NOT NULL,
    parameter_format text NOT NULL CHECK (parameter_format IN ('POSITIONAL','NAMED')),
    variables text[] NOT NULL,
    destination text NOT NULL CHECK (destination ~ '^\+[1-9][0-9]{1,14}$'),
    destination_version bigint NOT NULL CHECK (destination_version > 0),
    opaque_correlation text NOT NULL UNIQUE CHECK (opaque_correlation ~ '^[A-Za-z0-9_-]{26,128}$'),
    state text NOT NULL DEFAULT 'prepared'
        CHECK (state IN ('prepared','submitting','accepted','delivered','read','rejected','unknown')),
    reason text NOT NULL DEFAULT '',
    safe_to_retry boolean NOT NULL DEFAULT false,
    provider_message_id text,
    provider_recipient_id text,
    prepared_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    submitted_at timestamptz,
    accepted_at timestamptz,
    delivered_at timestamptz,
    read_at timestamptz,
    acceptance_applied_at timestamptz,
    FOREIGN KEY (business_id,client_id,intent_id) REFERENCES message_intents(business_id,client_id,id),
    FOREIGN KEY (business_id,channel_id) REFERENCES whatsapp_channels(business_id,id),
    FOREIGN KEY (business_id,template_id) REFERENCES message_templates(business_id,id),
    FOREIGN KEY (business_id,client_id,cycle_appointment_id) REFERENCES consumptions(business_id,client_id,appointment_id),
    FOREIGN KEY (business_id,appointment_id) REFERENCES appointments(business_id,id),
    CHECK (NOT safe_to_retry OR (state='rejected' AND accepted_at IS NULL AND provider_message_id IS NULL)),
    CHECK (acceptance_applied_at IS NULL OR accepted_at IS NOT NULL),
    CHECK (purpose='campaign' OR cycle_appointment_id IS NULL),
    UNIQUE (intent_id,attempt_number),
    UNIQUE (business_id,id),
    UNIQUE (business_id,client_id,id),
    UNIQUE (channel_id,provider_message_id)
);

ALTER TABLE client_dispatch_gates
    ADD COLUMN last_campaign_accepted_at timestamptz,
    ADD COLUMN reserved_campaign_attempt_id uuid,
    ADD FOREIGN KEY (business_id,client_id,reserved_campaign_attempt_id)
        REFERENCES message_attempts(business_id,client_id,id);

-- +goose StatementBegin
CREATE FUNCTION preserve_message_identity() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME='message_intents' THEN
        IF ROW(NEW.id,NEW.business_id,NEW.client_id,NEW.kind,NEW.logical_key,NEW.campaign_id,
            NEW.appointment_id,NEW.schedule_revision,NEW.cycle_appointment_id)
            IS DISTINCT FROM ROW(OLD.id,OLD.business_id,OLD.client_id,OLD.kind,OLD.logical_key,OLD.campaign_id,
            OLD.appointment_id,OLD.schedule_revision,OLD.cycle_appointment_id) THEN
            RAISE EXCEPTION 'message intent identity is immutable' USING ERRCODE='42501';
        END IF;
    ELSE
        IF ROW(NEW.id,NEW.business_id,NEW.client_id,NEW.intent_id,NEW.attempt_number,NEW.purpose,
            NEW.cycle_appointment_id,NEW.appointment_id,NEW.schedule_revision,NEW.channel_id,NEW.channel_version,
            NEW.phone_number_id,NEW.template_id,NEW.template_version,NEW.provider_template_id,NEW.template_name,
            NEW.template_language,NEW.template_content_hash,NEW.parameter_format,NEW.variables,
            NEW.destination,NEW.destination_version,NEW.opaque_correlation,NEW.prepared_at)
            IS DISTINCT FROM ROW(OLD.id,OLD.business_id,OLD.client_id,OLD.intent_id,OLD.attempt_number,OLD.purpose,
            OLD.cycle_appointment_id,OLD.appointment_id,OLD.schedule_revision,OLD.channel_id,OLD.channel_version,
            OLD.phone_number_id,OLD.template_id,OLD.template_version,OLD.provider_template_id,OLD.template_name,
            OLD.template_language,OLD.template_content_hash,OLD.parameter_format,OLD.variables,
            OLD.destination,OLD.destination_version,OLD.opaque_correlation,OLD.prepared_at)
            OR (OLD.provider_message_id IS NOT NULL AND NEW.provider_message_id IS DISTINCT FROM OLD.provider_message_id)
            OR (OLD.provider_recipient_id IS NOT NULL AND NEW.provider_recipient_id IS DISTINCT FROM OLD.provider_recipient_id)
            OR (OLD.accepted_at IS NOT NULL AND NEW.accepted_at IS DISTINCT FROM OLD.accepted_at)
            OR (OLD.submitted_at IS NOT NULL AND NEW.submitted_at IS DISTINCT FROM OLD.submitted_at)
            OR (OLD.acceptance_applied_at IS NOT NULL AND NEW.acceptance_applied_at IS DISTINCT FROM OLD.acceptance_applied_at) THEN
            RAISE EXCEPTION 'message attempt identity is immutable' USING ERRCODE='42501';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER message_intent_identity BEFORE UPDATE ON message_intents
    FOR EACH ROW EXECUTE FUNCTION preserve_message_identity();
CREATE TRIGGER message_attempt_identity BEFORE UPDATE ON message_attempts
    FOR EACH ROW EXECUTE FUNCTION preserve_message_identity();

-- +goose StatementBegin
CREATE FUNCTION preserve_campaign_gate() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.last_campaign_accepted_at IS NOT NULL AND
        (NEW.last_campaign_accepted_at IS NULL OR NEW.last_campaign_accepted_at<OLD.last_campaign_accepted_at)
        OR (OLD.reserved_campaign_attempt_id IS NOT NULL AND NEW.reserved_campaign_attempt_id IS NOT NULL
            AND NEW.reserved_campaign_attempt_id<>OLD.reserved_campaign_attempt_id) THEN
        RAISE EXCEPTION 'campaign gate cannot move backwards or replace another reservation' USING ERRCODE='42501';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER campaign_gate_invariants BEFORE UPDATE ON client_dispatch_gates
    FOR EACH ROW EXECUTE FUNCTION preserve_campaign_gate();
REVOKE DELETE,TRUNCATE ON message_intents,message_attempts FROM organizagenda_app;
CREATE INDEX message_intent_client_created ON message_intents(business_id,client_id,created_at,id);
CREATE INDEX message_attempt_intent ON message_attempts(intent_id,attempt_number DESC);

-- +goose Down
DROP TRIGGER campaign_gate_invariants ON client_dispatch_gates;
DROP FUNCTION preserve_campaign_gate();
ALTER TABLE client_dispatch_gates DROP COLUMN reserved_campaign_attempt_id, DROP COLUMN last_campaign_accepted_at;
DROP TABLE message_attempts;
DROP TABLE message_intents;
DROP FUNCTION preserve_message_identity();
ALTER TABLE consumptions DROP CONSTRAINT consumption_client_appointment_identity;

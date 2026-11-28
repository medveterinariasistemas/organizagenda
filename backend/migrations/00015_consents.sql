-- +goose Up
CREATE TABLE consent_events (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL,
    client_id uuid NOT NULL,
    purpose text NOT NULL CHECK (purpose IN ('campaign','reminder')),
    destination text NOT NULL CHECK (destination ~ '^\+[1-9][0-9]{1,14}$'),
    destination_version bigint NOT NULL CHECK (destination_version > 0),
    state text NOT NULL CHECK (state IN ('granted','revoked')),
    source text NOT NULL CHECK (char_length(btrim(source)) BETWEEN 1 AND 160),
    occurred_at timestamptz NOT NULL,
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    actor_id uuid NOT NULL REFERENCES accounts(id),
    version bigint NOT NULL CHECK (version > 0),
    FOREIGN KEY (business_id,client_id) REFERENCES clients(business_id,id),
    UNIQUE (business_id,client_id,purpose,destination_version,version),
    UNIQUE (business_id,client_id,purpose,destination_version,id)
);
CREATE TABLE client_consents (
    business_id uuid NOT NULL,
    client_id uuid NOT NULL,
    purpose text NOT NULL CHECK (purpose IN ('campaign','reminder')),
    destination_version bigint NOT NULL,
    last_event_id uuid NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    PRIMARY KEY (business_id,client_id,purpose,destination_version),
    FOREIGN KEY (business_id,client_id,purpose,destination_version,last_event_id)
        REFERENCES consent_events(business_id,client_id,purpose,destination_version,id)
);
CREATE INDEX consent_history_client ON consent_events(business_id,client_id,recorded_at DESC,id DESC);
-- +goose StatementBegin
CREATE FUNCTION preserve_consent_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'consent history is append-only' USING ERRCODE='42501';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER consent_history_immutable BEFORE UPDATE OR DELETE ON consent_events
    FOR EACH ROW EXECUTE FUNCTION preserve_consent_history();
REVOKE UPDATE,DELETE,TRUNCATE ON consent_events FROM organizagenda_app;

-- +goose Down
DROP TABLE client_consents;
DROP TABLE consent_events;
DROP FUNCTION preserve_consent_history();

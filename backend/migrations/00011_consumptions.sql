-- +goose Up
CREATE TABLE consumptions (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL,
    appointment_id uuid NOT NULL,
    client_id uuid NOT NULL,
    professional_id uuid NOT NULL,
    service_id uuid NOT NULL,
    client_name_snapshot text NOT NULL CHECK (char_length(btrim(client_name_snapshot)) > 0),
    professional_name_snapshot text NOT NULL CHECK (char_length(btrim(professional_name_snapshot)) > 0),
    service_name_snapshot text NOT NULL CHECK (char_length(btrim(service_name_snapshot)) > 0),
    duration_minutes integer NOT NULL CHECK (duration_minutes > 0),
    occurred_at timestamptz NOT NULL,
    recorded_at timestamptz NOT NULL,
    UNIQUE (business_id, id),
    UNIQUE (business_id, appointment_id),
    FOREIGN KEY (business_id, appointment_id) REFERENCES appointments(business_id, id),
    FOREIGN KEY (business_id, client_id) REFERENCES clients(business_id, id),
    FOREIGN KEY (business_id, professional_id) REFERENCES professionals(business_id, id),
    FOREIGN KEY (business_id, service_id) REFERENCES services(business_id, id)
);
CREATE INDEX consumption_client_occurrence ON consumptions (business_id, client_id, occurred_at DESC, appointment_id DESC);
CREATE INDEX consumption_service_occurrence ON consumptions (business_id, service_id, occurred_at);
-- +goose StatementBegin
CREATE FUNCTION preserve_consumption_history() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'completed consumption history is append-only' USING ERRCODE = '42501';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER consumption_history_immutable BEFORE UPDATE OR DELETE ON consumptions
    FOR EACH ROW EXECUTE FUNCTION preserve_consumption_history();

-- +goose Down
DROP TABLE consumptions;
DROP FUNCTION preserve_consumption_history();

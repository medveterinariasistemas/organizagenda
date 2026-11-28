-- +goose Up
CREATE TABLE working_intervals (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL,
    professional_id uuid NOT NULL,
    weekday smallint NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    start_minute smallint NOT NULL CHECK (start_minute BETWEEN 0 AND 1439),
    end_minute smallint NOT NULL CHECK (end_minute BETWEEN 1 AND 1440),
    CHECK (start_minute < end_minute),
    UNIQUE (business_id, id),
    FOREIGN KEY (business_id, professional_id) REFERENCES professionals(business_id, id),
    EXCLUDE USING gist (
        business_id WITH =, professional_id WITH =, weekday WITH =,
        int4range(start_minute::integer,end_minute::integer,'[)') WITH &&
    )
);
CREATE TABLE unavailability_blocks (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL,
    professional_id uuid NOT NULL,
    start_at timestamptz NOT NULL,
    end_at timestamptz NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    CHECK (start_at < end_at),
    UNIQUE (business_id, id),
    FOREIGN KEY (business_id, professional_id) REFERENCES professionals(business_id, id)
);
CREATE INDEX block_professional_period ON unavailability_blocks
    USING gist (business_id,professional_id,tstzrange(start_at,end_at,'[)'));

CREATE TABLE client_dispatch_gates (
    business_id uuid NOT NULL,
    client_id uuid NOT NULL,
    PRIMARY KEY (business_id,client_id),
    FOREIGN KEY (business_id,client_id) REFERENCES clients(business_id,id)
);
INSERT INTO client_dispatch_gates(business_id,client_id) SELECT business_id,id FROM clients;
-- +goose StatementBegin
CREATE FUNCTION create_client_dispatch_gate() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO client_dispatch_gates(business_id,client_id) VALUES(NEW.business_id,NEW.id);
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER client_gate_identity AFTER INSERT ON clients
    FOR EACH ROW EXECUTE FUNCTION create_client_dispatch_gate();

CREATE TABLE appointments (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL,
    client_id uuid NOT NULL,
    professional_id uuid NOT NULL,
    service_id uuid NOT NULL,
    client_name_snapshot text NOT NULL CHECK (char_length(btrim(client_name_snapshot)) > 0),
    professional_name_snapshot text NOT NULL CHECK (char_length(btrim(professional_name_snapshot)) > 0),
    service_name_snapshot text NOT NULL CHECK (char_length(btrim(service_name_snapshot)) > 0),
    duration_minutes integer NOT NULL CHECK (duration_minutes > 0),
    start_at timestamptz NOT NULL,
    end_at timestamptz NOT NULL,
    status text NOT NULL DEFAULT 'scheduled'
        CHECK (status IN ('scheduled','confirmed','canceled','completed','no_show')),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    schedule_revision bigint NOT NULL DEFAULT 1 CHECK (schedule_revision > 0),
    CHECK (start_at < end_at),
    CHECK (end_at = start_at + duration_minutes * INTERVAL '1 minute'),
    UNIQUE (business_id,id),
    FOREIGN KEY (business_id,client_id) REFERENCES clients(business_id,id),
    FOREIGN KEY (business_id,professional_id) REFERENCES professionals(business_id,id),
    FOREIGN KEY (business_id,service_id) REFERENCES services(business_id,id),
    CONSTRAINT appointment_no_overlap EXCLUDE USING gist (
        business_id WITH =, professional_id WITH =, tstzrange(start_at,end_at,'[)') WITH &&
    ) WHERE (status IN ('scheduled','confirmed'))
);
CREATE INDEX appointment_business_start ON appointments (business_id,start_at,id);
CREATE INDEX appointment_client_start ON appointments (business_id,client_id,start_at,id);

-- +goose Down
DROP TABLE appointments;
DROP TRIGGER client_gate_identity ON clients;
DROP FUNCTION create_client_dispatch_gate();
DROP TABLE client_dispatch_gates;
DROP TABLE unavailability_blocks;
DROP TABLE working_intervals;

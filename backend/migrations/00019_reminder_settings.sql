-- +goose Up
CREATE TABLE reminder_settings (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL UNIQUE REFERENCES businesses(id),
    authorizer_id uuid NOT NULL REFERENCES accounts(id),
    enabled boolean NOT NULL,
    lead_minutes integer NOT NULL CHECK (lead_minutes > 0),
    template_id uuid NOT NULL,
    evaluated_at timestamptz NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    FOREIGN KEY (business_id,template_id) REFERENCES message_templates(business_id,id),
    UNIQUE (business_id,id)
);
CREATE TABLE reminder_evaluations (
    business_id uuid NOT NULL,
    appointment_id uuid NOT NULL,
    schedule_revision bigint NOT NULL CHECK (schedule_revision > 0),
    evaluated_at timestamptz NOT NULL,
    PRIMARY KEY (business_id,appointment_id,schedule_revision),
    FOREIGN KEY (business_id,appointment_id) REFERENCES appointments(business_id,id)
);
REVOKE UPDATE, DELETE, TRUNCATE ON reminder_evaluations FROM organizagenda_app;

-- +goose Down
DROP TABLE reminder_evaluations;
DROP TABLE reminder_settings;

-- +goose Up
CREATE TABLE reactivation_rules (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL UNIQUE REFERENCES businesses(id),
    authorizer_id uuid NOT NULL REFERENCES accounts(id),
    enabled boolean NOT NULL,
    inactive_days integer NOT NULL CHECK (inactive_days > 0),
    template_id uuid NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    FOREIGN KEY (business_id,template_id) REFERENCES message_templates(business_id,id),
    UNIQUE (business_id,id)
);
CREATE INDEX reactivation_cycle_acceptance ON message_attempts(business_id,client_id,cycle_appointment_id)
    WHERE accepted_at IS NOT NULL AND cycle_appointment_id IS NOT NULL;

-- +goose Down
DROP INDEX reactivation_cycle_acceptance;
DROP TABLE reactivation_rules;

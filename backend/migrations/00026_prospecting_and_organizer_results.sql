-- +goose Up
-- Autoria dos agendamentos: quem criou e quando. Base do resultado da organizadora.
-- Pedidos pelo link público ficam sem autor (created_by NULL).
ALTER TABLE appointments
    ADD COLUMN created_by uuid REFERENCES accounts(id),
    ADD COLUMN created_at timestamptz;
-- Agendamentos existentes: recupera autor e data a partir da auditoria.
UPDATE appointments a SET created_by = e.actor_id, created_at = e.occurred_at
FROM (
    SELECT DISTINCT ON (resource_id) resource_id, actor_id, origin, occurred_at
    FROM audit_events
    WHERE resource_type = 'appointment' AND action = 'appointment.created'
    ORDER BY resource_id, occurred_at
) e
WHERE e.resource_id = a.id AND e.origin = 'account';
UPDATE appointments a SET created_at = e.occurred_at
FROM audit_events e
WHERE a.created_at IS NULL AND e.resource_type = 'appointment' AND e.resource_id = a.id
    AND e.action = 'appointment.requested';
ALTER TABLE appointments ALTER COLUMN created_at SET DEFAULT clock_timestamp();
CREATE INDEX appointment_author_period ON appointments (business_id, created_by, start_at)
    WHERE created_by IS NOT NULL;
CREATE INDEX appointment_client_created ON appointments (business_id, client_id, created_at);

-- Funil de prospecção: pessoas que ainda não são clientes do negócio.
CREATE TABLE leads (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses(id),
    name text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 160),
    phone text CHECK (phone IS NULL OR phone ~ '^\+[1-9][0-9]{1,14}$'),
    source text NOT NULL CHECK (source IN ('instagram', 'whatsapp', 'referral', 'google', 'walk_in', 'other')),
    stage text NOT NULL DEFAULT 'contact' CHECK (stage IN ('contact', 'interested', 'booked', 'lost')),
    next_step text NOT NULL DEFAULT '' CHECK (char_length(next_step) <= 200),
    next_step_on date,
    notes text NOT NULL DEFAULT '' CHECK (char_length(notes) <= 2000),
    lost_reason text NOT NULL DEFAULT '' CHECK (char_length(lost_reason) <= 200),
    client_id uuid,
    created_by uuid NOT NULL REFERENCES accounts(id),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    converted_by uuid REFERENCES accounts(id),
    converted_at timestamptz,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    FOREIGN KEY (business_id, client_id) REFERENCES clients(business_id, id),
    CHECK ((converted_by IS NULL) = (converted_at IS NULL)),
    CHECK (converted_at IS NULL OR client_id IS NOT NULL),
    CHECK (stage <> 'booked' OR converted_at IS NOT NULL),
    UNIQUE (business_id, id)
);
CREATE INDEX lead_business_stage ON leads (business_id, stage, updated_at DESC, id);
CREATE INDEX lead_business_created ON leads (business_id, created_by, created_at);
CREATE INDEX lead_business_converted ON leads (business_id, converted_by, converted_at) WHERE converted_at IS NOT NULL;

-- Mensalidade e comissão de cada organizadora em cada negócio. Definidas pela dona.
CREATE TABLE organizer_terms (
    business_id uuid NOT NULL REFERENCES businesses(id),
    account_id uuid NOT NULL REFERENCES accounts(id),
    monthly_fee_cents integer NOT NULL DEFAULT 0 CHECK (monthly_fee_cents BETWEEN 0 AND 100000000),
    commission_bps integer NOT NULL DEFAULT 0 CHECK (commission_bps BETWEEN 0 AND 10000),
    updated_by uuid NOT NULL REFERENCES accounts(id),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    PRIMARY KEY (business_id, account_id)
);

-- +goose Down
DROP TABLE organizer_terms;
DROP TABLE leads;
DROP INDEX appointment_client_created;
DROP INDEX appointment_author_period;
ALTER TABLE appointments DROP COLUMN created_at, DROP COLUMN created_by;

-- +goose Up
-- Cadastro sozinho: limite por IP próprio.
ALTER TABLE login_attempts DROP CONSTRAINT login_attempts_scope_check;
ALTER TABLE login_attempts ADD CONSTRAINT login_attempts_scope_check
    CHECK (scope IN ('login', 'ip', 'public_booking', 'client_change', 'signup', 'waitlist_claim'));
ALTER TABLE accounts ADD COLUMN signed_up_as text CHECK (signed_up_as IN ('owner','organizer'));

-- Convite e contratação da organizadora. owner_invite: a dona convida para um
-- negócio. organizer_offer: a organizadora oferece o serviço a uma dona, que
-- escolhe o negócio ao aceitar. Uma contraproposta fecha a atual e abre outra.
CREATE TABLE organizer_invitations (
    id uuid PRIMARY KEY,
    direction text NOT NULL CHECK (direction IN ('owner_invite','organizer_offer')),
    business_id uuid REFERENCES businesses(id),
    owner_account_id uuid NOT NULL REFERENCES accounts(id),
    organizer_account_id uuid NOT NULL REFERENCES accounts(id),
    monthly_fee_cents integer NOT NULL DEFAULT 0 CHECK (monthly_fee_cents BETWEEN 0 AND 100000000),
    commission_bps integer NOT NULL DEFAULT 0 CHECK (commission_bps BETWEEN 0 AND 10000),
    message text NOT NULL DEFAULT '' CHECK (char_length(message) <= 500),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','accepted','declined','canceled','countered')),
    replaces_id uuid REFERENCES organizer_invitations(id),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    responded_at timestamptz,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    CHECK (owner_account_id <> organizer_account_id),
    CHECK (direction = 'organizer_offer' OR business_id IS NOT NULL),
    CHECK ((status = 'pending') = (responded_at IS NULL))
);
CREATE INDEX organizer_invitations_owner ON organizer_invitations(owner_account_id, created_at DESC);
CREATE INDEX organizer_invitations_organizer ON organizer_invitations(organizer_account_id, created_at DESC);
CREATE UNIQUE INDEX organizer_invitation_pending ON organizer_invitations(owner_account_id, organizer_account_id, COALESCE(business_id, '00000000-0000-0000-0000-000000000000'::uuid))
    WHERE status = 'pending';

-- Confirmação automática no WhatsApp, com chave e modelo próprios.
ALTER TABLE reminder_settings
    ADD COLUMN confirmation_enabled boolean NOT NULL DEFAULT false,
    ADD COLUMN confirmation_template_id uuid,
    ADD FOREIGN KEY (business_id, confirmation_template_id) REFERENCES message_templates(business_id, id),
    ADD CONSTRAINT reminder_confirmation_template CHECK (NOT confirmation_enabled OR confirmation_template_id IS NOT NULL);
ALTER TABLE message_intents DROP CONSTRAINT message_intents_kind_check;
ALTER TABLE message_intents ADD CONSTRAINT message_intents_kind_check
    CHECK (kind IN ('scheduled_campaign','reactivation','reminder','confirmation'));
ALTER TABLE message_intents DROP CONSTRAINT message_intents_check;
ALTER TABLE message_intents ADD CONSTRAINT message_intents_check CHECK (
    (kind='scheduled_campaign' AND campaign_id IS NOT NULL AND appointment_id IS NULL
        AND schedule_revision IS NULL AND cycle_appointment_id IS NULL
        AND logical_key='campaign:' || campaign_id::text || ':' || client_id::text)
    OR (kind='reactivation' AND campaign_id IS NULL AND appointment_id IS NULL
        AND schedule_revision IS NULL AND cycle_appointment_id IS NOT NULL
        AND logical_key='reactivation:' || client_id::text || ':' || cycle_appointment_id::text)
    OR (kind IN ('reminder','confirmation') AND campaign_id IS NULL AND appointment_id IS NOT NULL
        AND schedule_revision IS NOT NULL AND cycle_appointment_id IS NULL
        AND logical_key=kind || ':' || appointment_id::text || ':' || schedule_revision::text)
);

-- Lista de espera e vagas liberadas.
CREATE TABLE waitlist_entries (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses(id),
    client_id uuid NOT NULL,
    service_id uuid NOT NULL,
    professional_id uuid,
    earliest_date date NOT NULL,
    latest_date date NOT NULL,
    note text NOT NULL DEFAULT '' CHECK (char_length(note) <= 300),
    status text NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting','booked','removed')),
    appointment_id uuid,
    created_by uuid NOT NULL REFERENCES accounts(id),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    FOREIGN KEY (business_id, client_id) REFERENCES clients(business_id, id),
    FOREIGN KEY (business_id, service_id) REFERENCES services(business_id, id),
    FOREIGN KEY (business_id, professional_id) REFERENCES professionals(business_id, id),
    FOREIGN KEY (business_id, appointment_id) REFERENCES appointments(business_id, id),
    CHECK (latest_date >= earliest_date AND latest_date - earliest_date <= 120),
    CHECK ((status = 'booked') = (appointment_id IS NOT NULL)),
    UNIQUE (business_id, id)
);
CREATE INDEX waitlist_waiting ON waitlist_entries(business_id, service_id, earliest_date) WHERE status = 'waiting';

-- Um horário que vagou e foi oferecido a quem espera; cada pessoa recebe um link.
CREATE TABLE waitlist_openings (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses(id),
    professional_id uuid NOT NULL,
    service_id uuid NOT NULL,
    start_at timestamptz NOT NULL,
    end_at timestamptz NOT NULL,
    source_appointment_id uuid,
    status text NOT NULL DEFAULT 'open' CHECK (status IN ('open','filled','closed')),
    filled_by uuid,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    FOREIGN KEY (business_id, professional_id) REFERENCES professionals(business_id, id),
    FOREIGN KEY (business_id, service_id) REFERENCES services(business_id, id),
    CHECK (end_at > start_at),
    UNIQUE (business_id, id)
);
CREATE INDEX waitlist_openings_open ON waitlist_openings(business_id, start_at) WHERE status = 'open';
CREATE TABLE waitlist_offers (
    token text PRIMARY KEY CHECK (token ~ '^[a-z0-9]{24}$'),
    business_id uuid NOT NULL,
    opening_id uuid NOT NULL,
    entry_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (business_id, opening_id) REFERENCES waitlist_openings(business_id, id),
    FOREIGN KEY (business_id, entry_id) REFERENCES waitlist_entries(business_id, id),
    UNIQUE (opening_id, entry_id)
);

-- +goose Down
DROP TABLE waitlist_offers;
DROP TABLE waitlist_openings;
DROP TABLE waitlist_entries;
DELETE FROM message_intents WHERE kind = 'confirmation';
ALTER TABLE message_intents DROP CONSTRAINT message_intents_check;
ALTER TABLE message_intents ADD CONSTRAINT message_intents_check CHECK (
    (kind='scheduled_campaign' AND campaign_id IS NOT NULL AND appointment_id IS NULL
        AND schedule_revision IS NULL AND cycle_appointment_id IS NULL
        AND logical_key='campaign:' || campaign_id::text || ':' || client_id::text)
    OR (kind='reactivation' AND campaign_id IS NULL AND appointment_id IS NULL
        AND schedule_revision IS NULL AND cycle_appointment_id IS NOT NULL
        AND logical_key='reactivation:' || client_id::text || ':' || cycle_appointment_id::text)
    OR (kind='reminder' AND campaign_id IS NULL AND appointment_id IS NOT NULL
        AND schedule_revision IS NOT NULL AND cycle_appointment_id IS NULL
        AND logical_key='reminder:' || appointment_id::text || ':' || schedule_revision::text)
);
ALTER TABLE message_intents DROP CONSTRAINT message_intents_kind_check;
ALTER TABLE message_intents ADD CONSTRAINT message_intents_kind_check
    CHECK (kind IN ('scheduled_campaign','reactivation','reminder'));
ALTER TABLE reminder_settings DROP CONSTRAINT reminder_confirmation_template,
    DROP COLUMN confirmation_template_id, DROP COLUMN confirmation_enabled;
DROP TABLE organizer_invitations;
ALTER TABLE accounts DROP COLUMN signed_up_as;
DELETE FROM login_attempts WHERE scope IN ('signup', 'waitlist_claim');
ALTER TABLE login_attempts DROP CONSTRAINT login_attempts_scope_check;
ALTER TABLE login_attempts ADD CONSTRAINT login_attempts_scope_check
    CHECK (scope IN ('login', 'ip', 'public_booking', 'client_change'));

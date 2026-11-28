-- +goose Up
-- Preço e sinal (registro manual) por serviço; valores em centavos de real.
ALTER TABLE services
    ADD COLUMN price_cents integer CHECK (price_cents BETWEEN 0 AND 100000000),
    ADD COLUMN deposit_percent smallint CHECK (deposit_percent BETWEEN 1 AND 100),
    ADD CONSTRAINT service_deposit_requires_price CHECK (deposit_percent IS NULL OR price_cents IS NOT NULL);

-- Cada agendamento guarda o preço e o sinal da reserva (snapshot), como já faz
-- com nome e duração. O pagamento do sinal é marcado manualmente.
ALTER TABLE appointments
    ADD COLUMN price_cents integer CHECK (price_cents BETWEEN 0 AND 100000000),
    ADD COLUMN deposit_cents integer CHECK (deposit_cents > 0),
    ADD COLUMN deposit_paid_at timestamptz,
    ADD COLUMN source text NOT NULL DEFAULT 'staff' CHECK (source IN ('staff', 'public')),
    ADD CONSTRAINT appointment_deposit_within_price CHECK (deposit_cents IS NULL OR (price_cents IS NOT NULL AND deposit_cents <= price_cents)),
    ADD CONSTRAINT appointment_paid_deposit_exists CHECK (deposit_paid_at IS NULL OR deposit_cents IS NOT NULL);
CREATE INDEX appointment_public_requests ON appointments (business_id, start_at)
    WHERE source = 'public' AND status = 'scheduled';

-- Link público de agendamento (desligado por padrão).
ALTER TABLE businesses
    ADD COLUMN booking_slug text UNIQUE CHECK (booking_slug ~ '^[a-z0-9]{10,32}$'),
    ADD COLUMN booking_enabled boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT business_booking_requires_slug CHECK (NOT booking_enabled OR booking_slug IS NOT NULL);

-- Origem própria para auditoria de pedidos feitos pelo link, sem conta.
ALTER TABLE audit_events DROP CONSTRAINT audit_events_origin_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_origin_check
    CHECK (origin IN ('account', 'bootstrap', 'worker', 'webhook', 'public'));

-- Limite de pedidos pelo link por IP, reaproveitando a janela de tentativas.
ALTER TABLE login_attempts DROP CONSTRAINT login_attempts_scope_check;
ALTER TABLE login_attempts ADD CONSTRAINT login_attempts_scope_check
    CHECK (scope IN ('login', 'ip', 'public_booking'));

-- +goose Down
DELETE FROM login_attempts WHERE scope = 'public_booking';
ALTER TABLE login_attempts DROP CONSTRAINT login_attempts_scope_check;
ALTER TABLE login_attempts ADD CONSTRAINT login_attempts_scope_check CHECK (scope IN ('login', 'ip'));
ALTER TABLE audit_events DROP CONSTRAINT audit_events_origin_check;
ALTER TABLE audit_events ADD CONSTRAINT audit_events_origin_check
    CHECK (origin IN ('account', 'bootstrap', 'worker', 'webhook'));
ALTER TABLE businesses DROP CONSTRAINT business_booking_requires_slug,
    DROP COLUMN booking_enabled, DROP COLUMN booking_slug;
DROP INDEX appointment_public_requests;
ALTER TABLE appointments DROP CONSTRAINT appointment_paid_deposit_exists, DROP CONSTRAINT appointment_deposit_within_price,
    DROP COLUMN source, DROP COLUMN deposit_paid_at, DROP COLUMN deposit_cents, DROP COLUMN price_cents;
ALTER TABLE services DROP CONSTRAINT service_deposit_requires_price, DROP COLUMN deposit_percent, DROP COLUMN price_cents;

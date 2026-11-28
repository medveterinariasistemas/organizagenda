-- +goose Up
-- Intervalo após o atendimento (limpeza, preparo). O serviço define; o agendamento guarda uma cópia.
ALTER TABLE services ADD COLUMN buffer_minutes smallint NOT NULL DEFAULT 0 CHECK (buffer_minutes BETWEEN 0 AND 120);
ALTER TABLE appointments
    ADD COLUMN buffer_minutes smallint NOT NULL DEFAULT 0 CHECK (buffer_minutes BETWEEN 0 AND 120),
    ADD COLUMN occupied_until timestamptz;
UPDATE appointments SET occupied_until = end_at;
ALTER TABLE appointments
    ALTER COLUMN occupied_until SET NOT NULL,
    ADD CONSTRAINT appointment_occupied_window CHECK (occupied_until = end_at + buffer_minutes * INTERVAL '1 minute');
-- occupied_until é sempre derivado do fim + intervalo; quem grava não precisa calcular.
-- +goose StatementBegin
CREATE FUNCTION appointment_occupied_until() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.occupied_until := NEW.end_at + NEW.buffer_minutes * INTERVAL '1 minute';
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER appointment_occupied_window BEFORE INSERT OR UPDATE OF end_at, buffer_minutes ON appointments
    FOR EACH ROW EXECUTE FUNCTION appointment_occupied_until();
-- A sobreposição passa a considerar o intervalo: o próximo atendimento só começa depois dele.
ALTER TABLE appointments DROP CONSTRAINT appointment_no_overlap;
ALTER TABLE appointments ADD CONSTRAINT appointment_no_overlap EXCLUDE USING gist (
    business_id WITH =, professional_id WITH =, tstzrange(start_at,occupied_until,'[)') WITH &&
) WHERE (status IN ('scheduled','confirmed'));

-- Quais serviços cada profissional faz. Sem linhas = faz todos (compatível com o que já existe).
CREATE TABLE professional_services (
    business_id uuid NOT NULL,
    professional_id uuid NOT NULL,
    service_id uuid NOT NULL,
    PRIMARY KEY (business_id, professional_id, service_id),
    FOREIGN KEY (business_id, professional_id) REFERENCES professionals(business_id, id),
    FOREIGN KEY (business_id, service_id) REFERENCES services(business_id, id)
);

-- Comissão da profissional (pontos-base sobre a receita realizada dela). Só a responsável altera.
ALTER TABLE professionals ADD COLUMN commission_bps integer NOT NULL DEFAULT 0 CHECK (commission_bps BETWEEN 0 AND 10000);

-- Fechamentos do negócio inteiro (feriados, recesso): valem para todas as profissionais.
CREATE TABLE business_closures (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses(id),
    start_at timestamptz NOT NULL,
    end_at timestamptz NOT NULL,
    reason text NOT NULL DEFAULT '' CHECK (char_length(reason) <= 120),
    created_by uuid NOT NULL REFERENCES accounts(id),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    CHECK (start_at < end_at),
    UNIQUE (business_id, id)
);
CREATE INDEX closure_business_period ON business_closures USING gist (business_id, tstzrange(start_at,end_at,'[)'));

-- Link pessoal da cliente para remarcar ou cancelar, e o registro do que ela fez.
ALTER TABLE appointments
    ADD COLUMN manage_token text UNIQUE CHECK (manage_token IS NULL OR manage_token ~ '^[a-z0-9]{24}$'),
    ADD COLUMN client_action text CHECK (client_action IN ('rescheduled','canceled')),
    ADD COLUMN client_action_at timestamptz,
    ADD COLUMN series_id uuid,
    ADD CONSTRAINT appointment_client_action_time CHECK ((client_action IS NULL) = (client_action_at IS NULL));
CREATE INDEX appointment_series ON appointments (business_id, series_id, start_at) WHERE series_id IS NOT NULL;
CREATE INDEX appointment_client_actions ON appointments (business_id, client_action_at) WHERE client_action IS NOT NULL;
-- Até quantas horas antes a cliente pode remarcar ou cancelar sozinha.
ALTER TABLE businesses ADD COLUMN manage_cutoff_hours smallint NOT NULL DEFAULT 24 CHECK (manage_cutoff_hours BETWEEN 0 AND 168);

-- Mudanças pelo link pessoal têm limite próprio por IP, separado dos pedidos.
ALTER TABLE login_attempts DROP CONSTRAINT login_attempts_scope_check;
ALTER TABLE login_attempts ADD CONSTRAINT login_attempts_scope_check
    CHECK (scope IN ('login', 'ip', 'public_booking', 'client_change'));

-- +goose Down
DELETE FROM login_attempts WHERE scope = 'client_change';
ALTER TABLE login_attempts DROP CONSTRAINT login_attempts_scope_check;
ALTER TABLE login_attempts ADD CONSTRAINT login_attempts_scope_check
    CHECK (scope IN ('login', 'ip', 'public_booking'));
ALTER TABLE businesses DROP COLUMN manage_cutoff_hours;
DROP INDEX appointment_client_actions;
DROP INDEX appointment_series;
ALTER TABLE appointments DROP CONSTRAINT appointment_client_action_time,
    DROP COLUMN series_id, DROP COLUMN client_action_at, DROP COLUMN client_action, DROP COLUMN manage_token;
DROP TABLE business_closures;
ALTER TABLE professionals DROP COLUMN commission_bps;
DROP TABLE professional_services;
ALTER TABLE appointments DROP CONSTRAINT appointment_no_overlap;
ALTER TABLE appointments ADD CONSTRAINT appointment_no_overlap EXCLUDE USING gist (
    business_id WITH =, professional_id WITH =, tstzrange(start_at,end_at,'[)') WITH &&
) WHERE (status IN ('scheduled','confirmed'));
DROP TRIGGER appointment_occupied_window ON appointments;
DROP FUNCTION appointment_occupied_until();
ALTER TABLE appointments DROP CONSTRAINT appointment_occupied_window, DROP COLUMN occupied_until, DROP COLUMN buffer_minutes;
ALTER TABLE services DROP COLUMN buffer_minutes;

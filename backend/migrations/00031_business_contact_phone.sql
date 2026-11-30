-- +goose Up
-- WhatsApp do negócio, mostrado à cliente no link de agendamento e no link pessoal
-- (para falar com o estabelecimento depois do prazo de remarcação).
ALTER TABLE businesses ADD COLUMN contact_phone text
    CHECK (contact_phone IS NULL OR contact_phone ~ '^\+[1-9][0-9]{7,14}$');

-- +goose Down
ALTER TABLE businesses DROP COLUMN contact_phone;

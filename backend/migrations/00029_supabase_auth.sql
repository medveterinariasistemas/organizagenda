-- +goose Up
-- Vínculo com o usuário do Supabase Auth (auth.users.id). A conta continua sendo
-- a fonte de papéis e permissões; o Supabase só prova quem é a pessoa.
ALTER TABLE accounts ADD COLUMN auth_user_id uuid UNIQUE;

-- +goose Down
ALTER TABLE accounts DROP COLUMN auth_user_id;

-- +goose Up
CREATE TABLE accounts (
    id uuid PRIMARY KEY,
    name text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 160),
    login text NOT NULL UNIQUE CHECK (
        login = lower(btrim(login)) AND
        char_length(login) BETWEEN 3 AND 254 AND
        login ~ '^[a-z0-9][a-z0-9._@+-]*$'
    ),
    password_hash text NOT NULL CHECK (password_hash LIKE '$argon2id$%'),
    active boolean NOT NULL DEFAULT true,
    administrator boolean NOT NULL DEFAULT false,
    password_change_required boolean NOT NULL DEFAULT true,
    credential_version bigint NOT NULL DEFAULT 1 CHECK (credential_version > 0),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
ALTER TABLE audit_events ADD CONSTRAINT audit_actor_fk
    FOREIGN KEY (actor_id) REFERENCES accounts(id);

-- +goose Down
ALTER TABLE audit_events DROP CONSTRAINT audit_actor_fk;
DROP TABLE accounts;

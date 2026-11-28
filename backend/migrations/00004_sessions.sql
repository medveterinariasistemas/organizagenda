-- +goose Up
CREATE TABLE sessions (
    id uuid PRIMARY KEY,
    account_id uuid NOT NULL REFERENCES accounts(id),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    credential_version bigint NOT NULL CHECK (credential_version > 0),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    CHECK (expires_at > created_at)
);
CREATE INDEX sessions_account_idx ON sessions(account_id);

CREATE TABLE login_attempts (
    scope text NOT NULL CHECK (scope IN ('login', 'ip')),
    key_hash bytea NOT NULL CHECK (octet_length(key_hash) = 32),
    window_start timestamptz NOT NULL,
    attempts integer NOT NULL CHECK (attempts > 0),
    PRIMARY KEY (scope, key_hash)
);

-- +goose Down
DROP TABLE login_attempts;
DROP TABLE sessions;

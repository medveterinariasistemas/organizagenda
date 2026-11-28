-- +goose Up
CREATE TABLE idempotency_records (
    account_id uuid NOT NULL REFERENCES accounts(id),
    business_id uuid NOT NULL REFERENCES businesses(id),
    operation text NOT NULL CHECK (operation ~ '^[a-z][a-z0-9_.]{0,63}$'),
    idempotency_key text NOT NULL CHECK (idempotency_key ~ '^[A-Za-z0-9._:-]{16,128}$'),
    body_hash bytea NOT NULL CHECK (octet_length(body_hash)=32),
    response_status smallint NOT NULL CHECK (response_status BETWEEN 200 AND 299),
    response_body bytea NOT NULL CHECK (octet_length(response_body) <= 1048576),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (account_id, business_id, operation, idempotency_key)
);
REVOKE UPDATE, DELETE, TRUNCATE ON idempotency_records FROM organizagenda_app;

-- +goose Down
DROP TABLE idempotency_records;

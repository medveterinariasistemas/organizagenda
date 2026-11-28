-- +goose Up
CREATE TABLE reminder_reply_tokens (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash)=32),
    business_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    action text NOT NULL CHECK (action IN ('confirm','cancel')),
    expires_at timestamptz NOT NULL,
    FOREIGN KEY (business_id,attempt_id) REFERENCES message_attempts(business_id,id),
    UNIQUE (attempt_id,action)
);
REVOKE UPDATE, DELETE, TRUNCATE ON reminder_reply_tokens FROM organizagenda_app;

-- +goose Down
DROP TABLE reminder_reply_tokens;

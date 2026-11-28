-- +goose Up
ALTER TABLE message_attempts
    ADD COLUMN retry_not_before timestamptz,
    ADD CONSTRAINT retry_requires_proven_rejection
        CHECK (retry_not_before IS NULL OR (state='rejected' AND safe_to_retry));

-- +goose Down
ALTER TABLE message_attempts DROP COLUMN retry_not_before;

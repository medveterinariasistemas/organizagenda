-- +goose Up
ALTER TABLE message_attempts DROP CONSTRAINT message_attempts_state_check;
ALTER TABLE message_attempts ADD CONSTRAINT message_attempts_state_check
    CHECK(state IN ('prepared','submitting','accepted','delivered','read','rejected','unknown','failed'));
ALTER TABLE message_attempts ADD COLUMN failed_at timestamptz;

-- +goose Down
ALTER TABLE message_attempts DROP COLUMN failed_at;
ALTER TABLE message_attempts DROP CONSTRAINT message_attempts_state_check;
ALTER TABLE message_attempts ADD CONSTRAINT message_attempts_state_check
    CHECK(state IN ('prepared','submitting','accepted','delivered','read','rejected','unknown'));

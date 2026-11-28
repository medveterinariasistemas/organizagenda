-- +goose Up
CREATE INDEX appointment_business_period ON appointments
    USING gist (business_id, tstzrange(start_at,end_at,'[)'));

-- +goose Down
DROP INDEX appointment_business_period;

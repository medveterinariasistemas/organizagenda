-- +goose Up
CREATE TABLE audit_events (
    id uuid PRIMARY KEY,
    actor_id uuid,
    origin text NOT NULL CHECK (origin IN ('account', 'bootstrap', 'worker', 'webhook')),
    business_id uuid,
    resource_type text NOT NULL CHECK (resource_type ~ '^[a-z][a-z0-9_.]{0,63}$'),
    resource_id uuid NOT NULL,
    action text NOT NULL CHECK (action ~ '^[a-z][a-z0-9_.]{0,63}$'),
    previous_version bigint CHECK (previous_version > 0),
    version bigint CHECK (version > 0),
    request_id text CHECK (length(request_id) <= 64),
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (origin <> 'account' OR actor_id IS NOT NULL)
);
CREATE INDEX audit_business_time ON audit_events (business_id, occurred_at, id);
CREATE INDEX audit_resource ON audit_events (resource_type, resource_id, occurred_at);

REVOKE UPDATE, DELETE, TRUNCATE ON audit_events FROM organizagenda_app;

-- +goose StatementBegin
CREATE FUNCTION reject_audit_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit events are append-only' USING ERRCODE = '42501';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER audit_no_mutation BEFORE UPDATE OR DELETE OR TRUNCATE
ON audit_events FOR EACH STATEMENT EXECUTE FUNCTION reject_audit_mutation();

-- +goose Down
DROP TABLE audit_events;
DROP FUNCTION reject_audit_mutation();

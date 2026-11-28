-- +goose Up
CREATE TABLE jobs (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses(id),
    kind text NOT NULL CHECK (kind ~ '^[a-z][a-z0-9_.]{0,63}$'),
    dedupe_key text NOT NULL CHECK (dedupe_key ~ '^[A-Za-z0-9_.:-]{1,255}$'),
    resource_id uuid NOT NULL,
    resource_version bigint NOT NULL CHECK (resource_version > 0),
    stage text NOT NULL DEFAULT 'initial' CHECK (stage ~ '^[a-z][a-z0-9_.]{0,63}$'),
    cursor_id uuid,
    run_after timestamptz NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','running','done','failed','canceled','unknown')),
    reason text NOT NULL DEFAULT '' CHECK (reason='' OR reason ~ '^[a-z][a-z0-9_.]{0,63}$'),
    cancel_requested boolean NOT NULL DEFAULT false,
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    max_attempts smallint NOT NULL DEFAULT 5 CHECK (max_attempts BETWEEN 1 AND 20),
    locked_by uuid,
    claim_token uuid,
    claim_until timestamptz,
    prepared_attempt_id uuid UNIQUE,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (status<>'running' OR (locked_by IS NOT NULL AND claim_token IS NOT NULL AND claim_until IS NOT NULL)),
    FOREIGN KEY (business_id,prepared_attempt_id) REFERENCES message_attempts(business_id,id),
    UNIQUE (business_id,dedupe_key),
    UNIQUE (business_id,id)
);
CREATE INDEX job_claim_due ON jobs(kind,run_after,id) WHERE status IN ('pending','running') AND prepared_attempt_id IS NULL;
CREATE INDEX job_orphan_candidates ON jobs(claim_until,id) WHERE status='running' AND prepared_attempt_id IS NOT NULL;
-- +goose StatementBegin
CREATE FUNCTION preserve_job_identity() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF ROW(NEW.id,NEW.business_id,NEW.kind,NEW.dedupe_key,NEW.resource_id,NEW.resource_version,NEW.created_at)
        IS DISTINCT FROM ROW(OLD.id,OLD.business_id,OLD.kind,OLD.dedupe_key,OLD.resource_id,OLD.resource_version,OLD.created_at)
        OR (OLD.prepared_attempt_id IS NOT NULL AND
            ROW(NEW.prepared_attempt_id,NEW.claim_token,NEW.locked_by)
            IS DISTINCT FROM ROW(OLD.prepared_attempt_id,OLD.claim_token,OLD.locked_by)) THEN
        RAISE EXCEPTION 'job identity and prepared attempt ownership are immutable' USING ERRCODE='42501';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER job_identity_immutable BEFORE UPDATE ON jobs
    FOR EACH ROW EXECUTE FUNCTION preserve_job_identity();
REVOKE DELETE,TRUNCATE ON jobs FROM organizagenda_app;

-- +goose Down
DROP TABLE jobs;
DROP FUNCTION preserve_job_identity();

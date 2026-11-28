-- +goose Up
CREATE TABLE businesses (
    id uuid PRIMARY KEY,
    name text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 160),
    timezone text NOT NULL CHECK (char_length(timezone) BETWEEN 1 AND 255 AND timezone <> 'Local'),
    active boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE business_memberships (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses(id),
    account_id uuid NOT NULL REFERENCES accounts(id),
    role text NOT NULL CHECK (role IN ('owner','organizer')),
    active boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (business_id, account_id, role),
    UNIQUE (business_id, id)
);
CREATE INDEX membership_account_active ON business_memberships (account_id, business_id) WHERE active;
ALTER TABLE audit_events ADD CONSTRAINT audit_business_fk FOREIGN KEY (business_id) REFERENCES businesses(id);

-- +goose Down
ALTER TABLE audit_events DROP CONSTRAINT audit_business_fk;
DROP TABLE business_memberships;
DROP TABLE businesses;

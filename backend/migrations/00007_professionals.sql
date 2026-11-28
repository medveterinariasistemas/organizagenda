-- +goose Up
CREATE TABLE professionals (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses(id),
    name text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 160),
    account_id uuid REFERENCES accounts(id),
    active boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (business_id, id)
);
CREATE INDEX professional_business ON professionals (business_id, id);

-- +goose Down
DROP TABLE professionals;

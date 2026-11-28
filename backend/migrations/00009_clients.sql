-- +goose Up
CREATE TABLE clients (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses(id),
    name text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 160),
    phone text CHECK (phone IS NULL OR phone ~ '^\+[1-9][0-9]{1,14}$'),
    destination_version bigint NOT NULL DEFAULT 1 CHECK (destination_version > 0),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (business_id, id)
);

-- +goose Down
DROP TABLE clients;

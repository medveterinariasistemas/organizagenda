-- +goose Up
CREATE TABLE services (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses(id),
    name text NOT NULL CHECK (char_length(btrim(name)) BETWEEN 1 AND 160),
    duration_minutes integer NOT NULL CHECK (duration_minutes > 0),
    active boolean NOT NULL DEFAULT true,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (business_id, id)
);

-- +goose Down
DROP TABLE services;

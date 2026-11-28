-- +goose Up
CREATE TABLE whatsapp_channels (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL UNIQUE REFERENCES businesses(id),
    waba_id text NOT NULL CHECK (waba_id ~ '^[1-9][0-9]{0,31}$'),
    phone_number_id text NOT NULL UNIQUE CHECK (phone_number_id ~ '^[1-9][0-9]{0,31}$'),
    token_ref text NOT NULL CHECK (token_ref ~ '^WHATSAPP_[A-Z][A-Z0-9_]{0,100}$'),
    app_secret_ref text NOT NULL CHECK (app_secret_ref ~ '^WHATSAPP_[A-Z][A-Z0-9_]{0,100}$'),
    verify_token_ref text NOT NULL CHECK (verify_token_ref ~ '^WHATSAPP_[A-Z][A-Z0-9_]{0,100}$'),
    display_phone_number text NOT NULL,
    verified_name text NOT NULL,
    enabled boolean NOT NULL,
    provider_status text NOT NULL,
    verification_status text NOT NULL,
    synced_at timestamptz NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    UNIQUE (business_id,id)
);

CREATE TABLE message_templates (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL,
    channel_id uuid NOT NULL,
    provider_id text NOT NULL CHECK (provider_id ~ '^[1-9][0-9]{0,31}$'),
    name text NOT NULL,
    language text NOT NULL,
    category text NOT NULL,
    purpose text NOT NULL CHECK (purpose IN ('campaign','reminder')),
    approval_status text NOT NULL,
    parameter_format text NOT NULL,
    variables text[] NOT NULL,
    reviewed_content_hash text NOT NULL CHECK (reviewed_content_hash ~ '^[a-f0-9]{64}$'),
    blocked_reason text NOT NULL,
    enabled boolean NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    FOREIGN KEY (business_id,channel_id) REFERENCES whatsapp_channels(business_id,id),
    UNIQUE (channel_id,provider_id),
    UNIQUE (business_id,id)
);

-- +goose Down
DROP TABLE message_templates;
DROP TABLE whatsapp_channels;

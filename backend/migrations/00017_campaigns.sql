-- +goose Up
CREATE TABLE campaigns (
    id uuid PRIMARY KEY,
    business_id uuid NOT NULL REFERENCES businesses(id),
    authorizer_id uuid NOT NULL REFERENCES accounts(id),
    channel_id uuid NOT NULL,
    template_id uuid NOT NULL,
    template_version bigint NOT NULL CHECK (template_version > 0),
    template_name text NOT NULL,
    template_language text NOT NULL,
    template_content_hash text NOT NULL,
    audience jsonb NOT NULL,
    send_at timestamptz NOT NULL,
    status text NOT NULL DEFAULT 'scheduled' CHECK (status IN ('scheduled','running','completed','canceled')),
    recipient_count bigint NOT NULL DEFAULT 0 CHECK (recipient_count >= 0),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (business_id,channel_id) REFERENCES whatsapp_channels(business_id,id),
    FOREIGN KEY (business_id,template_id) REFERENCES message_templates(business_id,id),
    UNIQUE (business_id,id)
);
ALTER TABLE message_intents ADD CONSTRAINT message_intent_campaign_identity UNIQUE (business_id,campaign_id,client_id,id);
CREATE TABLE campaign_recipients (
    business_id uuid NOT NULL,
    campaign_id uuid NOT NULL,
    client_id uuid NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','skipped','canceled')),
    reason text NOT NULL DEFAULT '',
    intent_id uuid,
    PRIMARY KEY (business_id,campaign_id,client_id),
    FOREIGN KEY (business_id,campaign_id) REFERENCES campaigns(business_id,id),
    FOREIGN KEY (business_id,client_id) REFERENCES clients(business_id,id),
    FOREIGN KEY (business_id,campaign_id,client_id,intent_id) REFERENCES message_intents(business_id,campaign_id,client_id,id)
);
ALTER TABLE message_intents ADD CONSTRAINT message_intent_campaign_scope
    FOREIGN KEY (business_id,campaign_id) REFERENCES campaigns(business_id,id);
CREATE INDEX campaign_business_time ON campaigns(business_id,send_at,id);

-- +goose Down
ALTER TABLE message_intents DROP CONSTRAINT message_intent_campaign_scope;
DROP TABLE campaign_recipients;
ALTER TABLE message_intents DROP CONSTRAINT message_intent_campaign_identity;
DROP TABLE campaigns;

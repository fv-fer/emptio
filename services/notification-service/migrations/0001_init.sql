-- +goose Up
-- The notification schema: the delivery log that is the record, the preferences, the
-- contacts letters are addressed from, devices and unsubscribe tokens.
--
CREATE TABLE device_tokens (
    token       text NOT NULL,
    user_id     text NOT NULL,
    platform    text NOT NULL,
    created_at  timestamp with time zone DEFAULT now() NOT NULL,
    last_seen   timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT device_tokens_pkey PRIMARY KEY (token)
);

CREATE TABLE notification_log (
    id           text NOT NULL,
    request_id   text DEFAULT ''::text NOT NULL,
    user_id      text DEFAULT ''::text NOT NULL,
    channel      text NOT NULL,
    kind         text DEFAULT ''::text NOT NULL,
    template     text NOT NULL,
    to_addr      text NOT NULL,
    dedupe_key   text NOT NULL,
    status       text NOT NULL,
    attempts     integer DEFAULT 0 NOT NULL,
    error        text DEFAULT ''::text NOT NULL,
    provider_id  text DEFAULT ''::text NOT NULL,
    created_at   timestamp with time zone DEFAULT now() NOT NULL,
    sent_at      timestamp with time zone,
    CONSTRAINT notification_log_dedupe_key_key UNIQUE (dedupe_key),
    CONSTRAINT notification_log_pkey PRIMARY KEY (id)
);

CREATE TABLE notification_prefs (
    user_id     text NOT NULL,
    kind        text NOT NULL,
    channel     text NOT NULL,
    enabled     boolean DEFAULT true NOT NULL,
    updated_at  timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT notification_prefs_pkey PRIMARY KEY (user_id, kind, channel)
);

CREATE TABLE unsubscribe_tokens (
    token       text NOT NULL,
    user_id     text NOT NULL,
    kind        text NOT NULL,
    created_at  timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT unsubscribe_tokens_pkey PRIMARY KEY (token)
);

CREATE TABLE user_contacts (
    user_id     text NOT NULL,
    email       text DEFAULT ''::text NOT NULL,
    name        text DEFAULT ''::text NOT NULL,
    updated_at  timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT user_contacts_pkey PRIMARY KEY (user_id)
);

CREATE INDEX idx_device_tokens_user ON device_tokens USING btree (user_id);
CREATE INDEX idx_notification_log_created ON notification_log USING btree (created_at);
CREATE INDEX idx_notification_log_user_kind_time ON notification_log USING btree (user_id, kind, created_at DESC);

-- +goose Down

DROP TABLE IF EXISTS user_contacts;
DROP TABLE IF EXISTS unsubscribe_tokens;
DROP TABLE IF EXISTS notification_prefs;
DROP TABLE IF EXISTS notification_log;
DROP TABLE IF EXISTS device_tokens;

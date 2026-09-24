-- +goose Up
-- The auth schema, written once: accounts, the tokens behind the link and code flows,
-- and one row per verified sale.
--
-- Baseline (0001): folded back from thirteen ADD COLUMN IF NOT EXISTS statements and a
-- DROP-then-ADD swap of the auth_tokens purpose check, which is why that constraint is
-- written out in full below.
--
CREATE TABLE auth_tokens (
    id          text NOT NULL,
    user_id     text NOT NULL,
    purpose     text NOT NULL,
    token_hash  text NOT NULL,
    email       text NOT NULL,
    expires_at  timestamp with time zone NOT NULL,
    used_at     timestamp with time zone,
    created_at  timestamp with time zone NOT NULL,
    phone       text DEFAULT ''::text NOT NULL,
    attempts    integer DEFAULT 0 NOT NULL,
    CONSTRAINT auth_tokens_purpose_check CHECK ((purpose = ANY (ARRAY['verify_email'::text, 'reset_password'::text, 'change_email'::text, 'verify_phone'::text]))),
    CONSTRAINT auth_tokens_pkey PRIMARY KEY (id),
    CONSTRAINT auth_tokens_token_hash_key UNIQUE (token_hash)
);

CREATE TABLE users (
    id                  text NOT NULL,
    email               text NOT NULL,
    password_hash       text,
    name                text NOT NULL,
    google_id           text,
    facebook_id         text,
    account_type        text DEFAULT 'person'::text NOT NULL,
    created_at          timestamp with time zone NOT NULL,
    phone               text,
    phone_verified_at   timestamp with time zone,
    show_phone          boolean DEFAULT true NOT NULL,
    google_email        text,
    google_linked_at    timestamp with time zone,
    facebook_email      text,
    facebook_linked_at  timestamp with time zone,
    email_verified_at   timestamp with time zone,
    pending_email       text,
    token_version       integer DEFAULT 0 NOT NULL,
    CONSTRAINT users_email_key UNIQUE (email),
    CONSTRAINT users_facebook_id_key UNIQUE (facebook_id),
    CONSTRAINT users_google_id_key UNIQUE (google_id),
    CONSTRAINT users_pkey PRIMARY KEY (id)
);

CREATE TABLE verified_sales (
    seller_id     text NOT NULL,
    buyer_id      text NOT NULL,
    listing_id    text NOT NULL,
    confirmed_at  timestamp with time zone NOT NULL,
    CONSTRAINT verified_sales_pkey PRIMARY KEY (seller_id, buyer_id)
);

CREATE INDEX idx_auth_tokens_phone ON auth_tokens USING btree (phone, purpose);
CREATE INDEX idx_auth_tokens_user ON auth_tokens USING btree (user_id, purpose);

-- +goose Down

DROP TABLE IF EXISTS verified_sales;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS auth_tokens;

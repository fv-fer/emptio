-- +goose Up
-- The search service's own tables: saved searches, the alert log, the recently-viewed
-- dedupe and the per-user affinities behind suggestions.
--
-- The search INDEX is not here. It is a projection (docs/adr/0003), rebuilt from
-- listings with 'make republish', never a schema anybody migrates.
--
CREATE TABLE listing_views (
    listing_id  text NOT NULL,
    user_id     text NOT NULL,
    viewed_at   timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT listing_views_pkey PRIMARY KEY (listing_id, user_id)
);

CREATE TABLE saved_searches (
    id               text NOT NULL,
    user_id          text NOT NULL,
    name             text NOT NULL,
    q                text DEFAULT ''::text NOT NULL,
    filters          jsonb DEFAULT '{}'::jsonb NOT NULL,
    fingerprint      text NOT NULL,
    alerts_paused    boolean DEFAULT false NOT NULL,
    last_checked_at  timestamp with time zone DEFAULT now() NOT NULL,
    alerts_today     integer DEFAULT 0 NOT NULL,
    alerts_day       date DEFAULT CURRENT_DATE NOT NULL,
    created_at       timestamp with time zone DEFAULT now() NOT NULL,
    last_alerted_at  timestamp with time zone,
    CONSTRAINT saved_searches_pkey PRIMARY KEY (id),
    CONSTRAINT saved_searches_user_id_fingerprint_key UNIQUE (user_id, fingerprint)
);

CREATE TABLE search_alert_sent (
    saved_search_id  text NOT NULL,
    listing_id       text NOT NULL,
    sent_at          timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT search_alert_sent_pkey PRIMARY KEY (saved_search_id, listing_id)
);

CREATE TABLE user_attr_views (
    user_id      text NOT NULL,
    category_id  text NOT NULL,
    attr_key     text NOT NULL,
    attr_value   text NOT NULL,
    count        bigint DEFAULT 1 NOT NULL,
    CONSTRAINT user_attr_views_pkey PRIMARY KEY (user_id, category_id, attr_key, attr_value)
);

CREATE TABLE user_category_views (
    user_id      text NOT NULL,
    category_id  text NOT NULL,
    count        bigint DEFAULT 1 NOT NULL,
    CONSTRAINT user_category_views_pkey PRIMARY KEY (user_id, category_id)
);

CREATE TABLE user_location_views (
    user_id      text NOT NULL,
    location_id  text NOT NULL,
    count        bigint DEFAULT 1 NOT NULL,
    CONSTRAINT user_location_views_pkey PRIMARY KEY (user_id, location_id)
);

CREATE INDEX idx_listing_views_user ON listing_views USING btree (user_id);
CREATE INDEX idx_saved_searches_due ON saved_searches USING btree (last_checked_at) WHERE (alerts_paused = false);
CREATE INDEX idx_search_alert_sent_time ON search_alert_sent USING btree (sent_at);

-- +goose Down

DROP TABLE IF EXISTS user_location_views;
DROP TABLE IF EXISTS user_category_views;
DROP TABLE IF EXISTS user_attr_views;
DROP TABLE IF EXISTS search_alert_sent;
DROP TABLE IF EXISTS saved_searches;
DROP TABLE IF EXISTS listing_views;

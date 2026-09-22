-- +goose Up
-- The trust schema: fraud scores, the per-category statistics they are compared
-- against, the listings already seen, and the suggestion cache.
--
CREATE TABLE category_stats (
    category_id         text NOT NULL,
    median_price_cents  bigint DEFAULT 0 NOT NULL,
    sample_count        integer DEFAULT 0 NOT NULL,
    CONSTRAINT category_stats_pkey PRIMARY KEY (category_id)
);

CREATE TABLE category_suggestion_cache (
    media_id          text NOT NULL,
    taxonomy_version  text NOT NULL,
    category_id       text DEFAULT ''::text NOT NULL,
    confidence        double precision DEFAULT 0 NOT NULL,
    source            text DEFAULT ''::text NOT NULL,
    model             text DEFAULT ''::text NOT NULL,
    alternatives      jsonb DEFAULT '[]'::jsonb NOT NULL,
    created_at        timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT category_suggestion_cache_pkey PRIMARY KEY (media_id, taxonomy_version)
);

CREATE TABLE scores (
    listing_id          text NOT NULL,
    score               integer NOT NULL,
    reasons             jsonb NOT NULL,
    suggested_category  text DEFAULT ''::text NOT NULL,
    confidence          double precision DEFAULT 0 NOT NULL,
    created_at          timestamp with time zone NOT NULL,
    CONSTRAINT scores_pkey PRIMARY KEY (listing_id)
);

CREATE TABLE seen_listings (
    id           text NOT NULL,
    category_id  text NOT NULL,
    price_cents  bigint NOT NULL,
    seller_id    text NOT NULL,
    created_at   timestamp with time zone NOT NULL,
    CONSTRAINT seen_listings_pkey PRIMARY KEY (id)
);

CREATE INDEX idx_seen_listings_category ON seen_listings USING btree (category_id);
CREATE INDEX idx_seen_listings_seller_time ON seen_listings USING btree (seller_id, created_at);
CREATE INDEX idx_suggestion_cache_media ON category_suggestion_cache USING btree (media_id, created_at DESC);

-- +goose Down

DROP TABLE IF EXISTS seen_listings;
DROP TABLE IF EXISTS scores;
DROP TABLE IF EXISTS category_suggestion_cache;
DROP TABLE IF EXISTS category_stats;

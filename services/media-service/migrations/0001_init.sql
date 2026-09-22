-- +goose Up
-- The media table: one row per uploaded object and the derivatives FFmpeg produced
-- from it.
--
-- Baseline (0001): the ALTER that made listing_id nullable (an upload can exist before
-- the listing it will belong to) is folded into the column.
--
CREATE TABLE media (
    id          text NOT NULL,
    listing_id  text,
    orig_key    text NOT NULL,
    status      text NOT NULL,
    created_at  timestamp with time zone NOT NULL,
    CONSTRAINT media_pkey PRIMARY KEY (id)
);

CREATE INDEX idx_media_listing_id ON media USING btree (listing_id);

-- +goose Down

DROP TABLE IF EXISTS media;

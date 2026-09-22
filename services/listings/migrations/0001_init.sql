-- +goose Up
-- The listings schema, written once: the listing table and its six-state lifecycle,
-- the taxonomy and catalogues it references, and everything that hangs off a listing
-- (views, reports, saves, holds, removals).
--
-- Baseline (0001): the shape twenty-two ADD COLUMN IF NOT EXISTS statements had been
-- describing one column at a time — the whole lifecycle, the pin columns, and a
-- condition column the CREATE already declared. Nothing here is new: the diff log is
-- gone, and what is left is the schema.
--
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS unaccent;

CREATE SEQUENCE engines_id_seq;
CREATE SEQUENCE manufacturers_id_seq;
CREATE SEQUENCE models_id_seq;

CREATE TABLE categories (
    id               text NOT NULL,
    name             text NOT NULL,
    parent_id        text,
    search_template  text[],
    card_attrs       text[] DEFAULT '{}'::text[],
    CONSTRAINT categories_pkey PRIMARY KEY (id),
    CONSTRAINT categories_parent_id_fkey FOREIGN KEY (parent_id) REFERENCES categories(id)
);

CREATE TABLE listing_removals (
    id          text NOT NULL,
    seller_id   text NOT NULL,
    listing_id  text NOT NULL,
    removed_at  timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT listing_removals_pkey PRIMARY KEY (id)
);

CREATE TABLE listings (
    id                 text NOT NULL,
    seller_id          text NOT NULL,
    title              text NOT NULL,
    description        text DEFAULT ''::text NOT NULL,
    price_cents        bigint NOT NULL,
    condition          text DEFAULT 'used'::text NOT NULL,
    category_id        text NOT NULL,
    location_id        text NOT NULL,
    attributes         jsonb DEFAULT '{}'::jsonb NOT NULL,
    image_urls         text[] DEFAULT '{}'::text[] NOT NULL,
    status             text NOT NULL,
    created_at         timestamp with time zone NOT NULL,
    updated_at         timestamp with time zone NOT NULL,
    views              bigint DEFAULT 0 NOT NULL,
    street             text,
    pin_lat            double precision,
    pin_lon            double precision,
    pin_source         text,
    duration_days      integer DEFAULT 30 NOT NULL,
    expires_at         timestamp with time zone,
    visible_until      timestamp with time zone,
    paused_until       timestamp with time zone,
    sold_at            timestamp with time zone,
    suspended_at       timestamp with time zone,
    suspension_reason  text,
    sold_to_user_id    text,
    sale_confirmed_at  timestamp with time zone,
    reserved_until     timestamp with time zone,
    CONSTRAINT listings_status_check CHECK ((status = ANY (ARRAY['active'::text, 'sold'::text, 'expired'::text, 'paused'::text, 'suspended'::text, 'removed'::text]))),
    CONSTRAINT listings_pkey PRIMARY KEY (id)
);

CREATE TABLE locations (
    id         text NOT NULL,
    type       text NOT NULL,
    name       text NOT NULL,
    parent_id  text,
    lat        double precision NOT NULL,
    lon        double precision NOT NULL,
    CONSTRAINT locations_type_check CHECK ((type = ANY (ARRAY['country'::text, 'county'::text, 'city'::text, 'neighbourhood'::text]))),
    CONSTRAINT locations_pkey PRIMARY KEY (id),
    CONSTRAINT locations_parent_id_fkey FOREIGN KEY (parent_id) REFERENCES locations(id)
);

CREATE TABLE manufacturers (
    id          bigint NOT NULL DEFAULT nextval('manufacturers_id_seq'::regclass),
    name        text NOT NULL,
    group_name  text NOT NULL,
    CONSTRAINT manufacturers_name_key UNIQUE (name),
    CONSTRAINT manufacturers_pkey PRIMARY KEY (id)
);

CREATE TABLE category_attributes (
    category_id  text NOT NULL,
    key          text NOT NULL,
    label        text NOT NULL,
    type         text NOT NULL,
    required     boolean DEFAULT false NOT NULL,
    searchable   boolean DEFAULT true NOT NULL,
    "values"     text[],
    unit         text DEFAULT ''::text NOT NULL,
    CONSTRAINT category_attributes_type_check CHECK ((type = ANY (ARRAY['number'::text, 'string'::text, 'boolean'::text]))),
    CONSTRAINT category_attributes_pkey PRIMARY KEY (category_id, key),
    CONSTRAINT category_attributes_category_id_fkey FOREIGN KEY (category_id) REFERENCES categories(id)
);

CREATE TABLE category_manufacturers (
    category_id      text NOT NULL,
    manufacturer_id  bigint NOT NULL,
    CONSTRAINT category_manufacturers_pkey PRIMARY KEY (category_id, manufacturer_id),
    CONSTRAINT category_manufacturers_category_id_fkey FOREIGN KEY (category_id) REFERENCES categories(id),
    CONSTRAINT category_manufacturers_manufacturer_id_fkey FOREIGN KEY (manufacturer_id) REFERENCES manufacturers(id)
);

CREATE TABLE listing_reservations (
    id            text NOT NULL,
    listing_id    text NOT NULL,
    seller_id     text NOT NULL,
    buyer_id      text NOT NULL,
    days          integer NOT NULL,
    status        text NOT NULL,
    reason        text DEFAULT ''::text NOT NULL,
    source        text DEFAULT 'request'::text NOT NULL,
    price_cents   bigint DEFAULT 0 NOT NULL,
    requested_at  timestamp with time zone DEFAULT now() NOT NULL,
    decided_at    timestamp with time zone,
    ends_at       timestamp with time zone,
    created_at    timestamp with time zone DEFAULT now() NOT NULL,
    updated_at    timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT listing_reservations_pkey PRIMARY KEY (id),
    CONSTRAINT listing_reservations_listing_id_fkey FOREIGN KEY (listing_id) REFERENCES listings(id) ON DELETE CASCADE
);

CREATE TABLE listing_views (
    listing_id  text NOT NULL,
    user_id     text NOT NULL,
    viewed_at   timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT listing_views_pkey PRIMARY KEY (listing_id, user_id),
    CONSTRAINT listing_views_listing_id_fkey FOREIGN KEY (listing_id) REFERENCES listings(id) ON DELETE CASCADE
);

CREATE TABLE models (
    id               bigint NOT NULL DEFAULT nextval('models_id_seq'::regclass),
    category_id      text NOT NULL,
    manufacturer_id  bigint NOT NULL,
    name             text NOT NULL,
    year_start       integer,
    year_end         integer,
    CONSTRAINT models_category_id_manufacturer_id_name_key UNIQUE (category_id, manufacturer_id, name),
    CONSTRAINT models_pkey PRIMARY KEY (id),
    CONSTRAINT models_category_id_fkey FOREIGN KEY (category_id) REFERENCES categories(id),
    CONSTRAINT models_manufacturer_id_fkey FOREIGN KEY (manufacturer_id) REFERENCES manufacturers(id)
);

CREATE TABLE reports (
    id           text NOT NULL,
    listing_id   text NOT NULL,
    reporter_id  text NOT NULL,
    reason       text NOT NULL,
    created_at   timestamp with time zone NOT NULL,
    note         text,
    CONSTRAINT reports_reason_check CHECK ((reason = ANY (ARRAY['fraud'::text, 'counterfeit'::text, 'prohibited'::text, 'other'::text]))),
    CONSTRAINT reports_listing_id_reporter_id_key UNIQUE (listing_id, reporter_id),
    CONSTRAINT reports_pkey PRIMARY KEY (id),
    CONSTRAINT reports_listing_id_fkey FOREIGN KEY (listing_id) REFERENCES listings(id)
);

CREATE TABLE saved_listings (
    listing_id  text NOT NULL,
    user_id     text NOT NULL,
    saved_at    timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT saved_listings_pkey PRIMARY KEY (user_id, listing_id),
    CONSTRAINT saved_listings_listing_id_fkey FOREIGN KEY (listing_id) REFERENCES listings(id) ON DELETE CASCADE
);

CREATE TABLE streets (
    id             text NOT NULL,
    city_id        text NOT NULL,
    name           text NOT NULL,
    name_norm      text NOT NULL,
    lat            double precision NOT NULL,
    lon            double precision NOT NULL,
    segment_count  integer DEFAULT 1 NOT NULL,
    CONSTRAINT streets_pkey PRIMARY KEY (id),
    CONSTRAINT streets_city_id_fkey FOREIGN KEY (city_id) REFERENCES locations(id) ON DELETE CASCADE
);

CREATE TABLE engines (
    id                bigint NOT NULL DEFAULT nextval('engines_id_seq'::regclass),
    model_id          bigint NOT NULL,
    label             text NOT NULL,
    generation        text DEFAULT ''::text NOT NULL,
    fuel              text,
    gearbox           text,
    drive_type        text,
    engine_size_cm3   integer,
    power_hp          integer,
    cylinders_count   integer,
    consumption_l100  double precision,
    torque_nm         integer,
    CONSTRAINT engines_model_id_label_generation_key UNIQUE (model_id, label, generation),
    CONSTRAINT engines_pkey PRIMARY KEY (id),
    CONSTRAINT engines_model_id_fkey FOREIGN KEY (model_id) REFERENCES models(id)
);

ALTER SEQUENCE engines_id_seq OWNED BY engines.id;
ALTER SEQUENCE manufacturers_id_seq OWNED BY manufacturers.id;
ALTER SEQUENCE models_id_seq OWNED BY models.id;

CREATE INDEX idx_engines_model ON engines USING btree (model_id);
CREATE INDEX idx_listings_location_category_status ON listings USING btree (location_id, category_id, status);
CREATE INDEX idx_reports_listing ON reports USING btree (listing_id);
CREATE INDEX idx_reservations_due ON listing_reservations USING btree (status, ends_at);
CREATE INDEX idx_reservations_listing ON listing_reservations USING btree (listing_id, status);
CREATE INDEX idx_reservations_request_age ON listing_reservations USING btree (requested_at) WHERE (status = 'requested'::text);
CREATE INDEX idx_reservations_seller ON listing_reservations USING btree (seller_id, status, requested_at DESC);
CREATE INDEX idx_saved_listings_listing ON saved_listings USING btree (listing_id);
CREATE INDEX idx_saved_listings_user_time ON saved_listings USING btree (user_id, saved_at DESC, listing_id DESC);
CREATE INDEX listing_removals_seller_idx ON listing_removals USING btree (seller_id, removed_at DESC);
CREATE INDEX listings_due_expiry_idx ON listings USING btree (expires_at) WHERE ((status = 'active'::text) AND (expires_at IS NOT NULL));
CREATE INDEX listings_due_pause_idx ON listings USING btree (paused_until) WHERE ((status = 'paused'::text) AND (paused_until IS NOT NULL));
CREATE INDEX listings_due_reserved_idx ON listings USING btree (reserved_until) WHERE (reserved_until IS NOT NULL);
CREATE INDEX listings_seller_created_idx ON listings USING btree (seller_id, created_at DESC);
CREATE INDEX listings_visible_created_idx ON listings USING btree (created_at DESC) WHERE (status = ANY (ARRAY['active'::text, 'sold'::text]));
CREATE INDEX streets_city_norm_idx ON streets USING btree (city_id, name_norm text_pattern_ops);
CREATE INDEX streets_norm_trgm_idx ON streets USING gin (name_norm gin_trgm_ops);
CREATE UNIQUE INDEX uq_reservations_active ON listing_reservations USING btree (listing_id) WHERE (status = 'active'::text);
CREATE UNIQUE INDEX uq_reservations_pending ON listing_reservations USING btree (listing_id, buyer_id) WHERE (status = 'requested'::text);

-- +goose Down

DROP TABLE IF EXISTS engines;
DROP TABLE IF EXISTS streets;
DROP TABLE IF EXISTS saved_listings;
DROP TABLE IF EXISTS reports;
DROP TABLE IF EXISTS models;
DROP TABLE IF EXISTS listing_views;
DROP TABLE IF EXISTS listing_reservations;
DROP TABLE IF EXISTS category_manufacturers;
DROP TABLE IF EXISTS category_attributes;
DROP TABLE IF EXISTS manufacturers;
DROP TABLE IF EXISTS locations;
DROP TABLE IF EXISTS listings;
DROP TABLE IF EXISTS listing_removals;
DROP TABLE IF EXISTS categories;
DROP SEQUENCE IF EXISTS models_id_seq;
DROP SEQUENCE IF EXISTS manufacturers_id_seq;
DROP SEQUENCE IF EXISTS engines_id_seq;

package repository

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/internal/pkg/dbutil"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(ctx context.Context, dsn string) (*PostgresRepository, error) {
	pool, err := dbutil.NewPool(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("new repository: %w", err)
	}
	repo := &PostgresRepository{pool: pool}
	if err := repo.initSchema(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return repo, nil
}

func (r *PostgresRepository) Close() { r.pool.Close() }

// initSchema creates the taxonomy lookup tables (categories + unified
// locations) and the listings table (ID-referenced taxonomy; a listing's
// coordinates are resolved from its location row, never stored).
func (r *PostgresRepository) initSchema(ctx context.Context) error {
	queries := []string{
		`CREATE TABLE IF NOT EXISTS categories (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			parent_id TEXT REFERENCES categories(id)
		)`,
		// Curated "show for search" templates: a non-null, non-empty list
		// restricts which attribute keys search UIs expose for this category
		// (in_search=true only for listed keys); NULL/empty = all searchable.
		`ALTER TABLE categories ADD COLUMN IF NOT EXISTS search_template TEXT[]`,
		// Curated "show on listing card" attribute keys (two per category).
		`ALTER TABLE categories ADD COLUMN IF NOT EXISTS card_attrs TEXT[] DEFAULT '{}'`,
		`CREATE TABLE IF NOT EXISTS locations (
			id TEXT PRIMARY KEY,
			type TEXT NOT NULL CHECK (type IN ('country', 'county', 'city', 'neighbourhood')),
			name TEXT NOT NULL,
			parent_id TEXT REFERENCES locations(id),
			lat DOUBLE PRECISION NOT NULL,
			lon DOUBLE PRECISION NOT NULL
		)`,
		// Widen the type check for databases created before country/county
		// seeding existed (CREATE TABLE IF NOT EXISTS never touches it).
		`ALTER TABLE locations DROP CONSTRAINT IF EXISTS locations_type_check,
			ADD CONSTRAINT locations_type_check
			CHECK (type IN ('country', 'county', 'city', 'neighbourhood'))`,
		`CREATE TABLE IF NOT EXISTS listings (
			id TEXT PRIMARY KEY,
			seller_id TEXT NOT NULL,
			title TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			price_cents BIGINT NOT NULL,
			condition TEXT NOT NULL DEFAULT 'used',
			category_id TEXT NOT NULL,
			location_id TEXT NOT NULL,
			attributes JSONB NOT NULL DEFAULT '{}',
			image_urls TEXT[] NOT NULL DEFAULT '{}',
			status TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`,
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS condition TEXT NOT NULL DEFAULT 'used'`,
		// Unique-view counter: each (listing_id, user_id) row is inserted once,
		// so views counts each person at most once (max 1 per person).
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS views BIGINT NOT NULL DEFAULT 0`,
		// Optional seller-entered street name (free text, display-only — never
		// geocoded; the pin is the listing's resolved point, which the
		// repository spreads per listing around the location centroid — see
		// docs/plans/listing-pins.md).
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS street TEXT`,
		// Seller-placed / street-level pin (docs/plans/listing-pins.md). NULL
		// pin_lat/pin_lon means "no pin": the listing's point is then the
		// deterministic spread around its location row's centroid. pin_source is
		// 'seller' | 'street' and stays NULL exactly while the pin does.
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS pin_lat DOUBLE PRECISION`,
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS pin_lon DOUBLE PRECISION`,
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS pin_source TEXT`,
		`CREATE TABLE IF NOT EXISTS listing_views (
			listing_id TEXT NOT NULL REFERENCES listings(id) ON DELETE CASCADE,
			user_id TEXT NOT NULL,
			viewed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (listing_id, user_id)
		)`,
		// Street-name lookup for the sell page (docs/plans/listing-pins.md, P2),
		// loaded from the OSM extract by `make load-streets` — not seeded, and
		// not part of the taxonomy: it is derived data, replaceable wholesale.
		// name_norm is the matching form (lower-case, unaccented, collapsed
		// whitespace) and is what the indexes are on, so a seller may type
		// "crnomerec" for "Črnomerec". The prefix index serves short prefixes
		// (a trigram index cannot help below 3 characters), the GIN index
		// serves substring lookups and similarity ranking. Both extensions are
		// trusted in PG16, so a database owner may create them without
		// superuser rights.
		`CREATE EXTENSION IF NOT EXISTS unaccent`,
		`CREATE EXTENSION IF NOT EXISTS pg_trgm`,
		`CREATE TABLE IF NOT EXISTS streets (
			id TEXT PRIMARY KEY,
			city_id TEXT NOT NULL REFERENCES locations(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			name_norm TEXT NOT NULL,
			lat DOUBLE PRECISION NOT NULL,
			lon DOUBLE PRECISION NOT NULL,
			segment_count INT NOT NULL DEFAULT 1
		)`,
		`CREATE INDEX IF NOT EXISTS streets_city_norm_idx ON streets (city_id, name_norm text_pattern_ops)`,
		`CREATE INDEX IF NOT EXISTS streets_norm_trgm_idx ON streets USING gin (name_norm gin_trgm_ops)`,
		`CREATE TABLE IF NOT EXISTS category_attributes (
			category_id TEXT NOT NULL REFERENCES categories(id),
			key TEXT NOT NULL,
			label TEXT NOT NULL,
			type TEXT NOT NULL CHECK (type IN ('number', 'string', 'boolean')),
			required BOOLEAN NOT NULL DEFAULT false,
			searchable BOOLEAN NOT NULL DEFAULT true,
			PRIMARY KEY (category_id, key)
		)`,
		`ALTER TABLE category_attributes ADD COLUMN IF NOT EXISTS values TEXT[]`,
		`ALTER TABLE category_attributes ADD COLUMN IF NOT EXISTS unit TEXT NOT NULL DEFAULT ''`,
		// Vehicle catalog (seeded by scripts/seed-vehicles, read-only at
		// runtime). Column names of engines mirror the category_attributes
		// keys where an attribute exists, so sell-page auto-fill is a direct
		// column → listing-attribute copy. category_manufacturers decides
		// which manufacturers apply to which category; every model carries
		// its own category_id because a manufacturer can span several
		// categories (Apple → phones + laptops).
		`CREATE TABLE IF NOT EXISTS manufacturers (
			id BIGSERIAL PRIMARY KEY,
			name TEXT NOT NULL UNIQUE,
			group_name TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS models (
			id BIGSERIAL PRIMARY KEY,
			category_id TEXT NOT NULL REFERENCES categories(id),
			manufacturer_id BIGINT NOT NULL REFERENCES manufacturers(id),
			name TEXT NOT NULL,
			year_start INT,
			year_end INT,
			UNIQUE (category_id, manufacturer_id, name)
		)`,
		// Databases created before models.category_id existed: add the
		// column (nullable — seed-vehicles backfills it and sets NOT NULL
		// after a full run) and swap the uniqueness onto the category.
		`ALTER TABLE models ADD COLUMN IF NOT EXISTS category_id TEXT REFERENCES categories(id)`,
		`ALTER TABLE models DROP CONSTRAINT IF EXISTS models_manufacturer_id_name_key,
			DROP CONSTRAINT IF EXISTS models_category_manufacturer_name_key,
			ADD CONSTRAINT models_category_manufacturer_name_key UNIQUE (category_id, manufacturer_id, name)`,
		// The composite unique index above covers (category_id,
		// manufacturer_id) lookups — the old manufacturer-only index is
		// redundant and dropped where it exists.
		`DROP INDEX IF EXISTS idx_models_manufacturer`,
		`CREATE TABLE IF NOT EXISTS category_manufacturers (
			category_id TEXT NOT NULL REFERENCES categories(id),
			manufacturer_id BIGINT NOT NULL REFERENCES manufacturers(id),
			PRIMARY KEY (category_id, manufacturer_id)
		)`,
		`CREATE TABLE IF NOT EXISTS engines (
			id BIGSERIAL PRIMARY KEY,
			model_id BIGINT NOT NULL REFERENCES models(id),
			label TEXT NOT NULL,
			generation TEXT NOT NULL DEFAULT '',
			fuel TEXT,
			gearbox TEXT,
			drive_type TEXT,
			engine_size_cm3 INT,
			power_hp INT,
			cylinders_count INT,
			consumption_l100 DOUBLE PRECISION,
			torque_nm INT,
			UNIQUE (model_id, label, generation)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_engines_model ON engines(model_id)`,
		`CREATE TABLE IF NOT EXISTS reports (
			id TEXT PRIMARY KEY,
			listing_id TEXT NOT NULL REFERENCES listings(id),
			reporter_id TEXT NOT NULL,
			reason TEXT NOT NULL CHECK (reason IN ('fraud', 'counterfeit', 'prohibited', 'other')),
			created_at TIMESTAMPTZ NOT NULL,
			UNIQUE (listing_id, reporter_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_reports_listing ON reports(listing_id)`,
		// The reporter's own words, optional. Nullable rather than NOT NULL
		// DEFAULT '': "wrote nothing" is a real state, and NULL keeps it legible
		// in the table and in a moderator's filter.
		`ALTER TABLE reports ADD COLUMN IF NOT EXISTS note TEXT`,
		// ── listing lifecycle: duration, expiry, pause, moderation ──────────
		// See docs/plans/account-settings-and-listing-lifecycle.md. No migration
		// tool: every statement here must be idempotent, and the ORDER matters
		// (the status migration runs before the CHECK that would reject it).
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS duration_days INTEGER NOT NULL DEFAULT 30`,
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ`,
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS visible_until TIMESTAMPTZ`,
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS paused_until TIMESTAMPTZ`,
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS sold_at TIMESTAMPTZ`,
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS suspended_at TIMESTAMPTZ`,
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS suspension_reason TEXT`,
		// Backfill for listings that predate durations: they get the new default
		// tier, 30 days from their own created_at. Guarded by expires_at IS NULL
		// and duration_days <> 0, so it re-runs as a no-op — including for
		// unlimited listings created later (duration_days = 0 keeps expires_at
		// NULL on purpose).
		`UPDATE listings SET expires_at = created_at + INTERVAL '30 days'
		  WHERE expires_at IS NULL AND duration_days <> 0`,
		// visible_until is the column every read filters on, so it must be set
		// for existing rows too: equal to the deadline while active, the 24 h
		// grace window for a listing that already sold (sold_at is backfilled
		// from updated_at, which is when the old code flipped the status), and
		// the deadline for the hidden states.
		`UPDATE listings SET sold_at = updated_at WHERE status = 'sold' AND sold_at IS NULL`,
		`UPDATE listings SET visible_until = expires_at
		  WHERE visible_until IS NULL AND expires_at IS NOT NULL
		    AND status IN ('active', 'expired', 'paused', 'suspended')`,
		`UPDATE listings SET visible_until = sold_at + INTERVAL '24 hours'
		  WHERE visible_until IS NULL AND sold_at IS NOT NULL AND status = 'sold'`,
		// The state rename: `archived` was two different things at once (the
		// seller took the ad down vs a moderator pulled it) and is replaced by
		// `removed`. This MUST run before the CHECK below, or the surviving
		// archived rows fail it and the service refuses to start.
		`UPDATE listings SET status = 'removed' WHERE status = 'archived'`,
		// ADD CONSTRAINT is not idempotent, hence the DROP in front of it.
		`ALTER TABLE listings DROP CONSTRAINT IF EXISTS listings_status_check,
		  ADD CONSTRAINT listings_status_check
		  CHECK (status IN ('active', 'sold', 'expired', 'paused', 'suspended', 'removed'))`,
		// The sweeper's two partial indexes. A partial index predicate must be
		// IMMUTABLE, which is why the deadline lives in the index *condition*
		// (a runtime range scan) and never in the predicate.
		`CREATE INDEX IF NOT EXISTS listings_due_expiry_idx ON listings (expires_at)
		  WHERE status = 'active' AND expires_at IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS listings_due_pause_idx ON listings (paused_until)
		  WHERE status = 'paused' AND paused_until IS NOT NULL`,
		// The browse index that was missing: the public list orders by
		// created_at over the advertised set, and without this it is a
		// sequential scan of the whole table (measured: 237 ms / 8,342 buffers
		// on a million-row table, against 0.20 ms / 43 buffers with it).
		`CREATE INDEX IF NOT EXISTS listings_visible_created_idx ON listings (created_at DESC)
		  WHERE status IN ('active', 'sold')`,
		// "Moji oglasi" reads one seller's rows newest-first; the same
		// argument as above, on the read the seller uses most.
		`CREATE INDEX IF NOT EXISTS listings_seller_created_idx ON listings (seller_id, created_at DESC)`,
		// ── who bought it, and how often a seller may delete ads ─────────────
		// The buyer the seller picked when marking the listing sold (NULL =
		// "someone else"), and the moment that buyer confirmed the transaction
		// in the chat. Only a confirmation counts towards the seller's verified
		// sale total, and only once per distinct buyer.
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS sold_to_user_id TEXT`,
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS sale_confirmed_at TIMESTAMPTZ`,
		// Manual removals, one row per taken-down ad. This is what the 5-per-30
		// days quota counts: the rule exists so that "ukloni" is not the reflex
		// and "prodano" is — a removed ad is gone (and cannot be republished),
		// while a sold one keeps its history and tells buyers the item is gone.
		// The automatic removal of stale sold listings does NOT write here: it
		// is the system cleaning up, not the seller acting.
		`CREATE TABLE IF NOT EXISTS listing_removals (
			id TEXT PRIMARY KEY,
			seller_id TEXT NOT NULL,
			listing_id TEXT NOT NULL,
			removed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS listing_removals_seller_idx ON listing_removals (seller_id, removed_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_listings_location_category_status ON listings(location_id, category_id, status)`,
		// ── saving a listing, and reserving one ──────────────────────────────
		// See docs/plans/saved-listings-and-reservations.md. Two features that
		// share one idea ("a listing can be spoken for"), and both live HERE
		// rather than in search-service: everything the saved page must render
		// (the six states, the derived state, what a stranger may see of a
		// removed row, the hold) is this service's knowledge, and the index is
		// built not to answer "show me this listing anyway".
		//
		// The deadline of a live hold. A denormalised copy of the active
		// reservation's ends_at, and the column every read compares against its
		// own clock — so a hold ends on time with every worker down, exactly like
		// an expiry (D1). NULL means "nobody holds this".
		`ALTER TABLE listings ADD COLUMN IF NOT EXISTS reserved_until TIMESTAMPTZ`,
		// A person's bookmarks. The foreign key is the same ON DELETE CASCADE
		// `listing_views` carries, and for the same reason: nothing deletes a
		// listing row today (a removed listing stays a row with a state), so it
		// is a net rather than a mechanism — if a deletion ever lands, it takes
		// the bookmarks with it instead of leaving rows pointing at nothing.
		//
		// There is NO snapshot column, and that is a decision: a removed listing
		// is shown to a stranger as title + price + "Uklonjeno" with no photo
		// (see stripContent), so there is nothing to remember that the listing
		// row does not still hold.
		`CREATE TABLE IF NOT EXISTS saved_listings (
			listing_id TEXT NOT NULL REFERENCES listings(id) ON DELETE CASCADE,
			user_id TEXT NOT NULL,
			saved_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (user_id, listing_id)
		)`,
		// The saver fan-out asks "who saved this listing?" once per ended hold.
		`CREATE INDEX IF NOT EXISTS idx_saved_listings_listing ON saved_listings (listing_id)`,
		// The page's own order is "most recently saved first", so its keyset is
		// on saved_at rather than on the listing's created_at.
		`CREATE INDEX IF NOT EXISTS idx_saved_listings_user_time ON saved_listings (user_id, saved_at DESC, listing_id DESC)`,
		// One row per ask, per hold. The row is the truth for WHO; the
		// listings.reserved_until column above is the truth for WHEN.
		`CREATE TABLE IF NOT EXISTS listing_reservations (
			id TEXT PRIMARY KEY,
			listing_id TEXT NOT NULL REFERENCES listings(id) ON DELETE CASCADE,
			seller_id TEXT NOT NULL,
			buyer_id TEXT NOT NULL,
			days INT NOT NULL,
			status TEXT NOT NULL,
			reason TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT 'request',
			price_cents BIGINT NOT NULL DEFAULT 0,
			requested_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			decided_at TIMESTAMPTZ,
			ends_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		// One hold per listing, enforced by the DATABASE rather than by a check
		// the service performs and hopes wins the race. A partial unique index is
		// the only way to say "at most one row per listing, among the rows in
		// this state" — and the service still checks first, so the index is the
		// net and not the error message.
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_reservations_active
			ON listing_reservations (listing_id) WHERE status = 'active'`,
		// One pending request per buyer per listing; a declined buyer may ask
		// again, which is why this is partial on `requested` and not on the pair.
		`CREATE UNIQUE INDEX IF NOT EXISTS uq_reservations_pending
			ON listing_reservations (listing_id, buyer_id) WHERE status = 'requested'`,
		`CREATE INDEX IF NOT EXISTS idx_reservations_listing ON listing_reservations (listing_id, status)`,
		`CREATE INDEX IF NOT EXISTS idx_reservations_seller ON listing_reservations (seller_id, status, requested_at DESC)`,
		// The sweeper's two passes: holds whose deadline passed, and requests
		// nobody answered.
		`CREATE INDEX IF NOT EXISTS idx_reservations_due ON listing_reservations (status, ends_at)`,
		`CREATE INDEX IF NOT EXISTS idx_reservations_request_age ON listing_reservations (requested_at) WHERE status = 'requested'`,
		// The sweeper's reconcile pass reads the listings that still LOOK held.
		`CREATE INDEX IF NOT EXISTS listings_due_reserved_idx ON listings (reserved_until)
			WHERE reserved_until IS NOT NULL`,
	}
	return dbutil.InitSchema(ctx, r.pool, queries)
}

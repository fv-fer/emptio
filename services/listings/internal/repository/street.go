package repository

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5"
)

// streetNormExpr normalizes a street name for matching — ONE definition, used both
// when streets are loaded and when they are looked up, so the two sides can never
// disagree. Postgres does the work because `unaccent` knows far more characters
// than a hand-written table, and Croatian sellers type diacritics inconsistently.
//
// The %s is the SQL expression holding the raw name.
const streetNormExpr = `regexp_replace(unaccent(lower(%s)), '\s+', ' ', 'g')`

// streetIngestDDL is the scratch table ReplaceStreets loads through: a temp table
// keeps ~80k rows out of a single parameter list (Postgres has a limit on bind
// parameters) and makes the prune a set operation instead of an ANY(...) over tens
// of thousands of literals.
const streetIngestDDL = `CREATE TEMP TABLE street_ingest (
	id            TEXT PRIMARY KEY,
	city_id       TEXT NOT NULL,
	name          TEXT NOT NULL,
	lat           DOUBLE PRECISION NOT NULL,
	lon           DOUBLE PRECISION NOT NULL,
	segment_count INT NOT NULL
) ON COMMIT DROP`

// ReplaceStreets converges the streets table to exactly the given rows: new rows
// inserted, existing ids updated, anything not in the input deleted — the same
// upsert-and-prune contract the seeders follow. Ids are deterministic (see the
// loader), so a re-load updates rows in place and a listing's `street_id` keeps
// pointing at the same street. Returns how many rows were loaded and pruned.
func (r *PostgresRepository) ReplaceStreets(ctx context.Context, rows []model.Street) (loaded, pruned int, err error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("begin streets load: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, streetIngestDDL); err != nil {
		return 0, 0, fmt.Errorf("create street_ingest: %w", err)
	}
	copied, err := tx.CopyFrom(ctx,
		pgx.Identifier{"street_ingest"},
		[]string{"id", "city_id", "name", "lat", "lon", "segment_count"},
		pgx.CopyFromSlice(len(rows), func(i int) ([]any, error) {
			s := rows[i]
			return []any{s.ID, s.CityID, s.Name, s.Lat, s.Lon, s.SegmentCount}, nil
		}))
	if err != nil {
		return 0, 0, fmt.Errorf("copy streets: %w", err)
	}

	// name_norm is computed here, by the database, through the same expression
	// the lookup uses.
	if _, err := tx.Exec(ctx, `
		INSERT INTO streets (id, city_id, name, name_norm, lat, lon, segment_count)
		SELECT k.id, k.city_id, k.name, `+fmt.Sprintf(streetNormExpr, "k.name")+`, k.lat, k.lon, k.segment_count
		FROM street_ingest k
		ON CONFLICT (id) DO UPDATE SET
			city_id = EXCLUDED.city_id, name = EXCLUDED.name, name_norm = EXCLUDED.name_norm,
			lat = EXCLUDED.lat, lon = EXCLUDED.lon, segment_count = EXCLUDED.segment_count`); err != nil {
		return 0, 0, fmt.Errorf("upsert streets: %w", err)
	}

	tag, err := tx.Exec(ctx, `DELETE FROM streets WHERE id NOT IN (SELECT id FROM street_ingest)`)
	if err != nil {
		return 0, 0, fmt.Errorf("prune streets: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, fmt.Errorf("commit streets load: %w", err)
	}
	return int(copied), int(tag.RowsAffected()), nil
}

// SearchStreets suggests street names within one city, best match first. The scope is the
// city PLUS its neighbourhoods, one row per street NAME (the longest stretch wins), ranked
// on the normalized form: exact name, name-prefix, trigram similarity, OSM segment count,
// then alphabetical. The counts behind each choice are in docs/flows/listing-lifecycle.md.
func (r *PostgresRepository) SearchStreets(ctx context.Context, cityID, q string, limit int) ([]model.Street, error) {
	if limit <= 0 || limit > 50 {
		limit = 8
	}
	rows, err := r.pool.Query(ctx, `
		WITH norm AS (SELECT `+fmt.Sprintf(streetNormExpr, "$2::text")+` AS q),
		scope AS (
			SELECT $1::text AS id
			UNION ALL
			SELECT id FROM locations WHERE parent_id = $1
		),
		candidates AS (
			SELECT s.id, s.city_id, s.name, s.name_norm, s.lat, s.lon, s.segment_count,
			       row_number() OVER (PARTITION BY s.name_norm ORDER BY s.segment_count DESC, s.name) AS rn
			FROM streets s, norm
			WHERE s.city_id IN (SELECT id FROM scope) AND s.name_norm LIKE '%' || norm.q || '%'
		)
		SELECT c.id, c.city_id, c.name, c.name_norm, c.lat, c.lon, c.segment_count
		FROM candidates c, norm
		WHERE c.rn = 1
		ORDER BY
			(c.name_norm = norm.q) DESC,
			(c.name_norm LIKE norm.q || '%') DESC,
			similarity(c.name_norm, norm.q) DESC,
			c.segment_count DESC,
			c.name
		LIMIT $3`, cityID, q, limit)
	if err != nil {
		return nil, fmt.Errorf("search streets: %w", err)
	}
	defer rows.Close()

	var out []model.Street
	for rows.Next() {
		var s model.Street
		if err := rows.Scan(&s.ID, &s.CityID, &s.Name, &s.NameNorm, &s.Lat, &s.Lon, &s.SegmentCount); err != nil {
			return nil, fmt.Errorf("scan street: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// CountStreets reports how many streets are loaded (used by the loader's
// summary and by tests).
func (r *PostgresRepository) CountStreets(ctx context.Context) (int, error) {
	var n int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM streets`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count streets: %w", err)
	}
	return n, nil
}

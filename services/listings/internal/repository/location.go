package repository

import (
	"context"
	"errors"
	"fmt"

	"github.com/fv-fer/emptio/services/listings/internal/model"
	"github.com/jackc/pgx/v5"
)

// ListCounties returns the county rows (first level of the location drill).
func (r *PostgresRepository) ListCounties(ctx context.Context) ([]model.Location, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, type, name, parent_id, lat, lon FROM locations
		 WHERE type = 'county' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list counties: %w", err)
	}
	defer rows.Close()

	var out []model.Location
	for rows.Next() {
		var l model.Location
		if err := rows.Scan(&l.ID, &l.Type, &l.Name, &l.ParentID, &l.Lat, &l.Lon); err != nil {
			return nil, fmt.Errorf("scan county: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ListCities returns the top-level location rows (cities).
func (r *PostgresRepository) ListCities(ctx context.Context) ([]model.Location, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, type, name, parent_id, lat, lon FROM locations
		 WHERE type = 'city' ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list cities: %w", err)
	}
	defer rows.Close()

	var out []model.Location
	for rows.Next() {
		var l model.Location
		if err := rows.Scan(&l.ID, &l.Type, &l.Name, &l.ParentID, &l.Lat, &l.Lon); err != nil {
			return nil, fmt.Errorf("scan city: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// ListNeighbourhoods returns the children of a location (a city's
// neighbourhoods). Unknown parents yield nil,nil.
func (r *PostgresRepository) ListNeighbourhoods(ctx context.Context, parentID string) ([]model.Location, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, type, name, parent_id, lat, lon FROM locations
		 WHERE parent_id = $1 ORDER BY name`, parentID)
	if err != nil {
		return nil, fmt.Errorf("list neighbourhoods: %w", err)
	}
	defer rows.Close()

	var out []model.Location
	for rows.Next() {
		var l model.Location
		if err := rows.Scan(&l.ID, &l.Type, &l.Name, &l.ParentID, &l.Lat, &l.Lon); err != nil {
			return nil, fmt.Errorf("scan neighbourhood: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// LocationExists reports whether the location id is known (covers both cities
// and neighbourhoods in the unified table).
func (r *PostgresRepository) LocationExists(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM locations WHERE id=$1)`, id).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("location exists: %w", err)
	}
	return ok, nil
}

// AllLocations returns every taxonomy row that has coordinates. The street loader
// needs the whole set at once to assign each street to its nearest seeded location,
// rather than walking cities and their children one query at a time.
func (r *PostgresRepository) AllLocations(ctx context.Context) ([]model.Location, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, type, name, parent_id, lat, lon FROM locations
		 WHERE lat IS NOT NULL AND lon IS NOT NULL
		 ORDER BY type, id`)
	if err != nil {
		return nil, fmt.Errorf("all locations: %w", err)
	}
	defer rows.Close()

	var out []model.Location
	for rows.Next() {
		var loc model.Location
		if err := rows.Scan(&loc.ID, &loc.Type, &loc.Name, &loc.ParentID, &loc.Lat, &loc.Lon); err != nil {
			return nil, fmt.Errorf("scan location: %w", err)
		}
		out = append(out, loc)
	}
	return out, rows.Err()
}

// LocationByID returns one taxonomy row, or nil when the id is unknown. The service
// uses it to sanity-check a submitted pin against the listing's own location: a pin
// 300 km away from the chosen city is a client bug or a tampered request, not a
// real listing.
func (r *PostgresRepository) LocationByID(ctx context.Context, id string) (*model.Location, error) {
	var loc model.Location
	err := r.pool.QueryRow(ctx,
		`SELECT id, type, name, parent_id, lat, lon FROM locations WHERE id=$1`, id).
		Scan(&loc.ID, &loc.Type, &loc.Name, &loc.ParentID, &loc.Lat, &loc.Lon)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("location by id: %w", err)
	}
	return &loc, nil
}

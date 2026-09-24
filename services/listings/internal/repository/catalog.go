package repository

import (
	"context"
	"fmt"

	"github.com/fv-fer/emptio/services/listings/internal/model"
)

// ListCategoryManufacturers returns the vehicle-catalog manufacturers mapped to a
// category (ordered by name). Categories with no mapping yield an empty list — the
// sell page treats that as "no catalog for this category".
func (r *PostgresRepository) ListCategoryManufacturers(ctx context.Context, categoryID string) ([]model.Manufacturer, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT m.id, m.name, m.group_name,
		       EXISTS(SELECT 1 FROM models mo
		              WHERE mo.manufacturer_id = m.id
		                AND mo.category_id = cm.category_id)
		FROM manufacturers m
		JOIN category_manufacturers cm ON cm.manufacturer_id = m.id
		WHERE cm.category_id = $1
		ORDER BY m.name`, categoryID)
	if err != nil {
		return nil, fmt.Errorf("list category manufacturers: %w", err)
	}
	defer rows.Close()

	var out []model.Manufacturer
	for rows.Next() {
		var m model.Manufacturer
		if err := rows.Scan(&m.ID, &m.Name, &m.GroupName, &m.HasModels); err != nil {
			return nil, fmt.Errorf("scan manufacturer: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ManufacturerExists reports whether the manufacturer id is known.
func (r *PostgresRepository) ManufacturerExists(ctx context.Context, id int64) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM manufacturers WHERE id=$1)`, id).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("manufacturer exists: %w", err)
	}
	return ok, nil
}

// ListManufacturerModels returns the models of a manufacturer inside ONE category
// (ordered by name, then start year) — a manufacturer can span several categories,
// so the cascades always resolve models per category.
func (r *PostgresRepository) ListManufacturerModels(ctx context.Context, categoryID string, manufacturerID int64) ([]model.VehicleModel, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, category_id, manufacturer_id, name, year_start, year_end
		FROM models
		WHERE category_id = $1 AND manufacturer_id = $2
		ORDER BY name, year_start`, categoryID, manufacturerID)
	if err != nil {
		return nil, fmt.Errorf("list manufacturer models: %w", err)
	}
	defer rows.Close()

	var out []model.VehicleModel
	for rows.Next() {
		var m model.VehicleModel
		if err := rows.Scan(&m.ID, &m.CategoryID, &m.ManufacturerID, &m.Name, &m.YearStart, &m.YearEnd); err != nil {
			return nil, fmt.Errorf("scan model: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ModelExists reports whether the model id is known.
func (r *PostgresRepository) ModelExists(ctx context.Context, id int64) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM models WHERE id=$1)`, id).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("model exists: %w", err)
	}
	return ok, nil
}

// ListModelEngines returns the engine variants of a model, grouped by their
// flattened generation line.
func (r *PostgresRepository) ListModelEngines(ctx context.Context, modelID int64) ([]model.VehicleEngine, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, model_id, label, generation, fuel, gearbox, drive_type,
		       engine_size_cm3, power_hp, cylinders_count, consumption_l100, torque_nm
		FROM engines
		WHERE model_id = $1
		ORDER BY generation, id`, modelID)
	if err != nil {
		return nil, fmt.Errorf("list model engines: %w", err)
	}
	defer rows.Close()

	var out []model.VehicleEngine
	for rows.Next() {
		var e model.VehicleEngine
		if err := rows.Scan(&e.ID, &e.ModelID, &e.Label, &e.Generation, &e.Fuel, &e.Gearbox,
			&e.DriveType, &e.EngineSizeCm3, &e.PowerHp, &e.CylindersCount, &e.ConsumptionL100, &e.TorqueNm); err != nil {
			return nil, fmt.Errorf("scan engine: %w", err)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

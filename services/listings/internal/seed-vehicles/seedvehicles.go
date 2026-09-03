// Package seedvehicles loads the vehicle catalog seed files
// (seed/vehicle-makes/*.json.enc + seed/category_manufacturers.json.enc)
// into the listings database: manufacturers → models → engines plus the
// category_manufacturers mapping (which manufacturers apply to which
// category). Every model row carries its category_id (resolved from that
// mapping — a make must map to exactly one category per model file), so a
// manufacturer spanning several categories keeps per-category model lists.
// It is a SEPARATE seeder from seed-taxonomy (locations + categories +
// attributes) and is invoked by scripts/seed-vehicles via `make seed-vehicles`.
//
// The seed files are trimmed per-make JSONs from the vehicle-makes-models
// dataset (tier-3 shape minus the raw specs maps), decrypted on the fly with
// the SEED_PASSPHRASE passphrase. Everything is idempotent: re-running the
// seeder after a data refresh upserts in place.
package seedvehicles

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ── tier-3 seed shapes (trimmed vehicle-makes-models files) ────────────────

// EngineFile is one per-make seed file: a group holding one or more makes.
type EngineFile struct {
	Group string       `json:"group"`
	Makes []SourceMake `json:"makes"`
}

// SourceMake mirrors the upstream "makes" node.
type SourceMake struct {
	Name   string        `json:"name"`
	Models []SourceModel `json:"models"`
}

// SourceModel mirrors the upstream "models" node (generations flattened by
// the loader onto engine rows).
type SourceModel struct {
	Name        string             `json:"name"`
	YearStart   *int               `json:"yearStart"`
	YearEnd     *int               `json:"yearEnd"`
	Generations []SourceGeneration `json:"generations"`
}

// SourceGeneration mirrors the upstream "generations" node. Its name becomes
// the engine row's display line (e.g. "Corolla Sedan (2022)").
type SourceGeneration struct {
	Name      string         `json:"name"`
	YearStart *int           `json:"yearStart"`
	YearEnd   *int           `json:"yearEnd"`
	Engines   []SourceEngine `json:"engines"`
}

// SourceEngine mirrors the upstream engine core fields. Pointers keep NULL
// apart from zero; floats cover datasets that store ints as floats.
type SourceEngine struct {
	Label                   string   `json:"label"`
	FuelType                *string  `json:"fuelType"`
	Cylinders               *int     `json:"cylinders"`
	DisplacementCc          *float64 `json:"displacementCc"`
	PowerHp                 *float64 `json:"powerHp"`
	TorqueNm                *int     `json:"torqueNm"`
	Transmission            *string  `json:"transmission"`
	Drivetrain              *string  `json:"drivetrain"`
	FuelEconomyCombinedL100 *float64 `json:"fuelEconomyCombinedL100"`
}

// CategoryManufacturers is the curated category → manufacturer mapping file
// (seed/category_manufacturers.json). Keys are marketplace category ids
// (e.g. "cars"); values are manufacturer names from the vehicle files.
type CategoryManufacturers struct {
	Categories map[string][]string `json:"categories"`
}

// Stats summarizes one seeding run.
type Stats struct {
	Manufacturers int `json:"manufacturers"`
	Models        int `json:"models"`
	Engines       int `json:"engines"`
}

// ParseFile parses one trimmed per-make seed file.
func ParseFile(data []byte) (EngineFile, error) {
	var f EngineFile
	if err := json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("parse engine file: %w", err)
	}
	if f.Group == "" {
		return f, fmt.Errorf("parse engine file: missing \"group\"")
	}
	return f, nil
}

// ParseCategoryManufacturers parses the curated category mapping file.
func ParseCategoryManufacturers(data []byte) (CategoryManufacturers, error) {
	var cm CategoryManufacturers
	if err := json.Unmarshal(data, &cm); err != nil {
		return cm, fmt.Errorf("parse category manufacturers: %w", err)
	}
	return cm, nil
}

// Upsert loads one EngineFile into the catalog idempotently (one transaction
// per file). Every model row is pinned to the category its make belongs to:
// makeCategories maps a make name to the marketplace category id (e.g.
// "Toyota" → "cars"), derived from the curated category_manufacturers
// mapping — a make must map to EXACTLY one category so its model file is
// unambiguous (a make spanning several categories — Apple → phones +
// laptops — must be seeded from per-category model files). Engine column
// values are normalized: fuel/gearbox/drive_type hold the Croatian enum
// strings from category_attributes (empty when the source value cannot be
// mapped — the seller then picks manually), numbers are rounded to integers
// where the attribute is integer-typed.
func Upsert(ctx context.Context, pool *pgxpool.Pool, file EngineFile, makeCategories map[string]string) (Stats, error) {
	var stats Stats
	tx, err := pool.Begin(ctx)
	if err != nil {
		return stats, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	for _, mk := range file.Makes {
		if mk.Name == "" {
			continue
		}
		categoryID, ok := makeCategories[mk.Name]
		if !ok || categoryID == "" {
			return stats, fmt.Errorf("make %q has no category mapping (add it to category_manufacturers.json)", mk.Name)
		}
		stats.Manufacturers++
		var makeID int64
		if err := tx.QueryRow(ctx,
			`INSERT INTO manufacturers (name, group_name) VALUES ($1, $2)
			 ON CONFLICT (name) DO UPDATE SET group_name = EXCLUDED.group_name
			 RETURNING id`,
			mk.Name, file.Group).Scan(&makeID); err != nil {
			return stats, fmt.Errorf("upsert manufacturer %s: %w", mk.Name, err)
		}

		for _, mo := range mk.Models {
			if mo.Name == "" {
				continue
			}
			stats.Models++
			var modelID int64
			if err := tx.QueryRow(ctx,
				`INSERT INTO models (category_id, manufacturer_id, name, year_start, year_end)
				 VALUES ($1, $2, $3, $4, $5)
				 ON CONFLICT (category_id, manufacturer_id, name) DO UPDATE SET
				   year_start = EXCLUDED.year_start, year_end = EXCLUDED.year_end
				 RETURNING id`,
				categoryID, makeID, mo.Name, mo.YearStart, mo.YearEnd).Scan(&modelID); err != nil {
				return stats, fmt.Errorf("upsert model %s/%s: %w", mk.Name, mo.Name, err)
			}

			for _, gen := range mo.Generations {
				for _, e := range gen.Engines {
					if e.Label == "" {
						continue
					}
					stats.Engines++
					fuel := ptrOrNil(NormalizeFuel(clean(e.FuelType)))
					gearbox := ptrOrNil(NormalizeGearbox(clean(e.Transmission)))
					drive := ptrOrNil(NormalizeDriveType(clean(e.Drivetrain)))
					var cm3, hp *int
					if e.DisplacementCc != nil {
						cm3 = intPtr(intRound(*e.DisplacementCc))
					}
					if e.PowerHp != nil {
						hp = intPtr(intRound(*e.PowerHp))
					}
					if _, err := tx.Exec(ctx,
						`INSERT INTO engines (model_id, label, generation, fuel, gearbox, drive_type,
						   engine_size_cm3, power_hp, cylinders_count, consumption_l100, torque_nm)
						 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
						 ON CONFLICT (model_id, label, generation) DO UPDATE SET
						   fuel = EXCLUDED.fuel, gearbox = EXCLUDED.gearbox,
						   drive_type = EXCLUDED.drive_type,
						   engine_size_cm3 = EXCLUDED.engine_size_cm3,
						   power_hp = EXCLUDED.power_hp,
						   cylinders_count = EXCLUDED.cylinders_count,
						   consumption_l100 = EXCLUDED.consumption_l100,
						   torque_nm = EXCLUDED.torque_nm`,
						modelID, e.Label, gen.Name, fuel, gearbox, drive,
						cm3, hp, e.Cylinders, e.FuelEconomyCombinedL100, e.TorqueNm); err != nil {
						return stats, fmt.Errorf("upsert engine %s/%s/%s: %w", mk.Name, mo.Name, e.Label, err)
					}
				}
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return stats, fmt.Errorf("commit: %w", err)
	}
	return stats, nil
}

// UpsertCategoryManufacturers (re)loads the curated category mapping. For
// every listed category the existing mapping is replaced by the file's list
// (the file is the single source of truth); unknown categories or
// manufacturer names are hard errors. The whole load runs in one transaction.
func UpsertCategoryManufacturers(ctx context.Context, pool *pgxpool.Pool, cm CategoryManufacturers) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	for categoryID, names := range cm.Categories {
		var known bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM categories WHERE id = $1)`, categoryID).Scan(&known); err != nil {
			return fmt.Errorf("check category %s: %w", categoryID, err)
		}
		if !known {
			return fmt.Errorf("category_manufacturers: unknown category %q", categoryID)
		}
		if _, err := tx.Exec(ctx,
			`DELETE FROM category_manufacturers WHERE category_id = $1`, categoryID); err != nil {
			return fmt.Errorf("clear mapping %s: %w", categoryID, err)
		}
		for _, name := range names {
			var id int64
			if err := tx.QueryRow(ctx,
				`SELECT id FROM manufacturers WHERE name = $1`, name).Scan(&id); err != nil {
				return fmt.Errorf("category_manufacturers: unknown manufacturer %q (for %s)", name, categoryID)
			}
			if _, err := tx.Exec(ctx,
				`INSERT INTO category_manufacturers (category_id, manufacturer_id) VALUES ($1, $2)
				 ON CONFLICT DO NOTHING`, categoryID, id); err != nil {
				return fmt.Errorf("map %s -> %s: %w", categoryID, name, err)
			}
		}
	}

	return tx.Commit(ctx)
}

// ── normalization ───────────────────────────────────────────────────────────
//
// The allowed strings below mirror the values lists in category_attributes.json
// (motor-vehicles: fuel/gearbox/drive_type). Keep both in sync when editing.

const (
	FuelGasoline     = "Benzin"
	FuelDiesel       = "Dizel"
	FuelLPG          = "Benzin + Plin (LPG)"
	FuelCNG          = "Benzin + CNG"
	FuelEthanol      = "Etanol (E85)"
	FuelHybrid       = "Hibridni pogon"
	FuelPlugInHybrid = "Plug-in hibrid"
	FuelElectric     = "Elektro"

	GearboxManual        = "Ručni"
	GearboxAutomatic     = "Automatski"
	GearboxSemiAutomatic = "Poluautomatski"

	DriveFront = "Prednji"
	DriveRear  = "Zadnji"
	DriveAll   = "4x4 / AWD"
)

// NormalizeFuel maps a dataset fuel_type onto the category's fuel enum.
// Unmappable/empty input maps to "".
func NormalizeFuel(raw string) string {
	l := strings.ToLower(raw)
	switch {
	case l == "":
		return ""
	case strings.Contains(l, "lpg") || strings.Contains(l, "liquefied petroleum"):
		return FuelLPG
	case strings.Contains(l, "cng") || strings.Contains(l, "natural gas") || strings.Contains(l, "ngv"):
		return FuelCNG
	case strings.Contains(l, "ethanol") || strings.Contains(l, "e85") || strings.Contains(l, "flexfuel"):
		return FuelEthanol
	case strings.Contains(l, "diesel"):
		return FuelDiesel
	case strings.Contains(l, "plug"):
		return FuelPlugInHybrid
	case strings.Contains(l, "hybrid"):
		return FuelHybrid
	case strings.Contains(l, "electric") || strings.Contains(l, " bev") || l == "ev":
		return FuelElectric
	case strings.Contains(l, "gasoline") || strings.Contains(l, "petrol") || strings.Contains(l, "benzin"):
		return FuelGasoline
	}
	return ""
}

// NormalizeGearbox maps a dataset transmission onto the category's gearbox
// enum (Ručni/Automatski/Poluautomatski). DSG/DCT and branded automatics
// count as automatic; semi/robotized manuals as Poluautomatski.
func NormalizeGearbox(raw string) string {
	l := strings.ToLower(raw)
	switch {
	case l == "":
		return ""
	case strings.Contains(l, "manual"):
		return GearboxManual
	case strings.Contains(l, "semi") || strings.Contains(l, "robot") || strings.Contains(l, "amt"):
		return GearboxSemiAutomatic
	case strings.Contains(l, "automatic") || strings.Contains(l, "auto") ||
		strings.Contains(l, "cvt") || strings.Contains(l, "dsg") || strings.Contains(l, "dct") ||
		strings.Contains(l, "s tronic") || strings.Contains(l, "steptronic") || strings.Contains(l, "tronic"):
		return GearboxAutomatic
	}
	return ""
}

// NormalizeDriveType maps a dataset drivetrain onto the category's drive_type
// enum (Prednji/Zadnji/4x4 / AWD).
func NormalizeDriveType(raw string) string {
	l := strings.ToLower(raw)
	switch {
	case l == "":
		return ""
	case strings.Contains(l, "front") || strings.Contains(l, "fwd"):
		return DriveFront
	case strings.Contains(l, "rear") || strings.Contains(l, "rwd"):
		return DriveRear
	case strings.Contains(l, "all") || strings.Contains(l, "awd") ||
		strings.Contains(l, "4x4") || strings.Contains(l, "4wd") || strings.Contains(l, "4matic"):
		return DriveAll
	}
	return ""
}

// clean trims a nullable source string.
func clean(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

// ptrOrNil turns an empty string into nil (store NULL, not ”).
func ptrOrNil(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func intPtr(v int) *int { return &v }

func intRound(f float64) int {
	if f >= 0 {
		return int(f + 0.5)
	}
	return int(f - 0.5)
}

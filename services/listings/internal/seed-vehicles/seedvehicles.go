// Package seedvehicles loads the manufacturer/model catalogs into the
// listings database (manufacturers → models → engines + the
// category_manufacturers mapping that decides which manufacturers apply to
// which category). All seed files are per-category model catalogs, both
// idempotent:
//
//   - seed/catalogs/<categoryId>/*.json.enc — one file per manufacturer per
//     category, for categories whose sellers pick a model (cars, phones,
//     laptops). The file's DIRECTORY pins the category (UpsertForCategory),
//     so a manufacturer spanning several categories — Apple → phones +
//     laptops — simply ships one model file per category. Engine rows are
//     created whenever a file carries generations/engines, which today only
//     cars files do; models-only files create none.
//
// Categories that only need a brand/manufacturer picker (televisions, tools,
// white goods, ...) ship NO model files: the curated
// category_manufacturers mapping alone registers their manufacturers
// (UpsertCategoryManufacturers creates rows for brands without files).
//
// Every model row carries its category_id, so model lists always resolve per
// category. The seed files are decrypted on the fly with the SEED_PASSPHRASE
// passphrase; run via `make seed-vehicles` (scripts/seed-vehicles), a
// SEPARATE seeder from seed-taxonomy (locations + categories + attributes).
package seedvehicles

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ── seed file shapes ────────────────────────────────────────────────────────

// EngineFile is one seed file: a group holding one or more makes. Per-make
// car files trimmed from the ODbL vehicle-makes-models dataset (see
// seed/README.md) carry generations/engines; the curated phones/laptops
// catalogs carry models only.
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

// SeedPaths lists the canonical files of one seed directory (e.g.
// seed/catalogs/cars): one path per catalog entry. The encrypted
// *.json.enc is canonical; a plaintext *.json next to it is only an editing
// leftover and must not be processed twice (decrypting it would double every
// stat and could diverge from the committed ciphertext). Sorted for
// deterministic seeding.
func SeedPaths(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	pathsByBase := map[string]string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		switch {
		case strings.HasSuffix(name, ".json.enc"):
			pathsByBase[strings.TrimSuffix(name, ".enc")] = filepath.Join(dir, name)
		case strings.HasSuffix(name, ".json"):
			if _, ok := pathsByBase[name]; !ok {
				pathsByBase[name] = filepath.Join(dir, name)
			}
		}
	}
	paths := make([]string, 0, len(pathsByBase))
	for base := range pathsByBase {
		paths = append(paths, pathsByBase[base])
	}
	sort.Strings(paths)
	return paths, nil
}

// UpsertForCategory loads one catalog file idempotently (one transaction per
// file). Every model row is pinned to the given marketplace category, which
// mirrors the seed directories (seed/catalogs/<categoryId>/*.json.enc) where
// the directory IS the category — manufacturers spanning several categories
// (Apple → phones + laptops) simply ship one model file per category. Engine
// rows are created whenever the file carries generations/engines (today only
// cars files do); models-only entries create no engine rows. Engine column
// values are normalized: fuel/gearbox/drive_type hold the Croatian enum
// strings from category_attributes (empty when the source value cannot be
// mapped — the seller then picks manually), numbers are rounded to integers
// where the attribute is integer-typed.
func UpsertForCategory(ctx context.Context, pool *pgxpool.Pool, file EngineFile, categoryID string) (Stats, error) {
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
// (the file is the single source of truth); unknown categories are hard
// errors. A listed manufacturer WITHOUT a model file anywhere (brand-only
// categories — televisions, tools, white goods, ...) is registered here as a
// manufacturers row on its own (group_name = category id); brands that came
// from model files keep their file's group_name. The whole load runs in one
// transaction.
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
			// Register brands that have no model file anywhere (brand-only
			// categories); model-file brands already exist and keep their
			// group_name.
			if _, err := tx.Exec(ctx,
				`INSERT INTO manufacturers (name, group_name) VALUES ($1, $2)
				 ON CONFLICT (name) DO NOTHING`, name, categoryID); err != nil {
				return fmt.Errorf("register manufacturer %q (for %s): %w", name, categoryID, err)
			}
			var id int64
			if err := tx.QueryRow(ctx,
				`SELECT id FROM manufacturers WHERE name = $1`, name).Scan(&id); err != nil {
				return fmt.Errorf("category_manufacturers: manufacturer %q (for %s) missing after register", name, categoryID)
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

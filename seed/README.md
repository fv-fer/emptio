# seed/

Encrypted seed data for the listings taxonomy and catalogs. Plaintext `*.json`
is never committed (`.gitignore` → `seed/**/*.json`); the AES-256-GCM ciphertext
`*.json.enc` is what lands in git. The passphrase lives in the gitignored
`.env` as `SEED_PASSPHRASE`.

```bash
make seed-decrypt   # unseal everything (*.enc -> *.json) for editing
make seed-encrypt   # re-seal everything (*.json -> *.json.enc)
make seed-taxonomy  # categories/attributes + locations -> PG, publish taxonomy.changed
make seed-vehicles  # manufacturer/model catalogs -> PG (needs seed-taxonomy first)
```

## Layout

| Path | Contents | Seeded by |
|---|---|---|
| `category_attributes.json.enc` | 235 categories (id/name/parent), attribute schemas, search templates, card attrs — re-running `seed-taxonomy` prunes categories/attribute keys the file no longer defines | `seed-taxonomy` |
| `locations.json.enc` | country → 21 counties → 128 cities → neighbourhoods with lat/lon | `seed-taxonomy` |
| `category_manufacturers.json.enc` | curated category → manufacturer names (which brands apply to which category) | `seed-vehicles` |
| `catalogs/<categoryId>/*.json.enc` | per-category brand → model catalogs — `cars/`, `phones/` and `laptops/` ship models today; `cars/` files carry generations/engines, `phones/`+`laptops/` are models only | `seed-vehicles` |

## Catalog file shape

One file per manufacturer, named `<slug>.json` (slug = `group`), one `makes`
entry whose `name` is the exact display name used in
`category_manufacturers.json`:

```json
{
  "group": "apple",
  "makes": [
    {
      "name": "Apple",
      "models": [ { "name": "iPhone 15 Pro" }, { "name": "iPad (10th generation)" } ]
    }
  ]
}
```

Car files extend each model with `yearStart`/`yearEnd` and `generations`
→ `engines` (see `catalogs/cars/*.json` after `make seed-decrypt`).

## How a model file's category is resolved

The directory IS the category: every file under
`catalogs/<categoryId>/` belongs to `<categoryId>`. This is how manufacturers
spanning several categories work — Apple ships `catalogs/phones/apple.json`
(iPhones/iPads) and `catalogs/laptops/apple.json` (MacBooks); Honda ships
`catalogs/cars/honda.json` (cars) and is listed for lawn-mowers as a
brand-only entry. A brand mapped to several categories must therefore have
all its model files in per-category directories.

## Brand-only categories

Categories that need a brand picker but no model list (televisions, tools,
white goods, watches, motorcycles, boats, commercial-vehicle leaves
vans-transporters/trucks/buses/trailers, …) ship NO files under
`catalogs/`: their brands live
only in `category_manufacturers.json`, and the seeder registers every listed
brand without a model file as a manufacturers row on its own (brands that do
have model files keep the file's `group` as `group_name`). Adding models to
such a category later = drop files into `catalogs/<categoryId>/` and keep the
mapping list in sync.

`seed/tools/validate-catalogs.py` validates the model-catalog dirs (JSON
shape, filename = group, unique brands per category, unique models per brand)
and dumps a manifest used to keep `category_manufacturers.json` in sync for
those categories; brand-only category lists are curated directly in the
mapping file.


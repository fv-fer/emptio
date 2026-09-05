#!/usr/bin/env python3
"""Trim the vehicle-makes-models dataset for emptio seeding.

The upstream repo (public ODbL, e.g. ~/Desktop/vehicle-makes-models) ships
per-make JSONs with verbose raw `specs` maps and typed columns emptio never
stores. This script rewrites them into the minimal shape the seed-vehicles
loader understands and emits the curated category_manufacturers.json
(cars → every make) next to them.

Output mirrors the repo seed layout: per-make files go to
<catalogs>/cars/ (cars is a per-category model catalog like phones/laptops;
the directory pins the category). Upstream files whose makes already ship
curated files in seed/catalogs/cars (honda, samsung, xiaomi — curated
in-house because those brands also span other categories) are re-trimmed
here too and MUST be reconciled by hand before encrypting.

Output is PLAINTEXT; never commit it. Encrypt with
`make seed-encrypt` (or run the seed-crypt binary in a loop) and commit only
the *.enc files under seed/. See seed/README.md.

Usage:
  python3 services/listings/scripts/seed-data/vendor-vehicles.py \
      --src ~/Desktop/vehicle-makes-models/data/json \
      --out /tmp/emptio-seed-plain
"""

import argparse
import json
import os
import sys

# Engine fields emptio persists (column names match category_attributes keys
# where an attribute exists; everything else is dropped).
ENGINE_FIELDS = [
    "label",          # display: "1.8L CVT FWD (140 HP)"
    "fuelType",       # → fuel (normalized at seed time)
    "cylinders",      # → cylinders_count
    "displacementCc", # → engine_size_cm3
    "powerHp",        # → power_hp
    "torqueNm",       # → torque_nm
    "transmission",   # → gearbox (normalized at seed time)
    "drivetrain",     # → drive_type (normalized at seed time)
    "fuelEconomyCombinedL100",  # → consumption_l100
]

# Categories that get the full manufacturer list in v1. The dataset has no
# category tags of its own; extend here when other categories (e.g.
# vans-transporters) are curated.
FULL_LIST_CATEGORIES = ["cars"]


def trim_engine(engine):
    return {k: engine.get(k) for k in ENGINE_FIELDS if k in engine and engine.get(k) is not None}


def trim_file(path):
    with open(path, encoding="utf-8") as fh:
        data = json.load(fh)
    trimmed = {"group": data.get("group", "")}
    makes = []
    for mk in data.get("makes", []):
        models = []
        for mo in mk.get("models", []):
            gens = []
            for gen in mo.get("generations", []):
                engines = [trim_engine(e) for e in gen.get("engines", []) if e.get("label")]
                if not engines:
                    continue
                gens.append({"name": gen.get("name", ""), "engines": engines})
            if not gens:
                continue
            models.append({
                "name": mo.get("name", ""),
                "yearStart": mo.get("yearStart"),
                "yearEnd": mo.get("yearEnd"),
                "generations": gens,
            })
        if not models:
            continue
        makes.append({"name": mk.get("name", ""), "models": models})
    trimmed["makes"] = makes
    return trimmed


def main():
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("--src", required=True, help="upstream data/json dir (per-make *.json)")
    ap.add_argument("--out", required=True, help="plaintext output dir (never commit)")
    args = ap.parse_args()

    os.makedirs(args.out, exist_ok=True)
    makes_dir = os.path.join(args.out, "catalogs", "cars")
    os.makedirs(makes_dir, exist_ok=True)

    total_engines = 0
    all_makes = []
    files = sorted(f for f in os.listdir(args.src) if f.endswith(".json") and f != "all.json")
    for name in files:
        trimmed = trim_file(os.path.join(args.src, name))
        if not trimmed["makes"]:
            print(f"skip {name}: no makes with engines")
            continue
        with open(os.path.join(makes_dir, name), "w", encoding="utf-8") as fh:
            json.dump(trimmed, fh, ensure_ascii=False, separators=(",", ":"))
        for mk in trimmed["makes"]:
            all_makes.append(mk["name"])
            for mo in mk["models"]:
                for gen in mo["generations"]:
                    total_engines += len(gen["engines"])
        print(f"{name}: {len(trimmed['makes'])} make(s)")

    mapping = {"categories": {c: sorted(set(all_makes)) for c in FULL_LIST_CATEGORIES}}
    with open(os.path.join(args.out, "category_manufacturers.json"), "w", encoding="utf-8") as fh:
        json.dump(mapping, fh, ensure_ascii=False, indent=2)

    size = sum(os.path.getsize(os.path.join(makes_dir, f)) for f in os.listdir(makes_dir))
    print(f"done: {len(files)} files, {len(set(all_makes))} makes, {total_engines} engines, "
          f"{size / 2**20:.1f} MiB -> {makes_dir}")
    return 0


if __name__ == "__main__":
    sys.exit(main())

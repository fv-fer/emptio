#!/usr/bin/env python3
"""Validate seed/catalogs/<category>/<brand>.json catalog files.

Checks:
- every *.json parses and follows the {group, makes:[{name, models:[{name}]}]} shape
- filename == group + ".json"; brand names unique within a category dir
- model names unique per brand (DB has UNIQUE (category_id, manufacturer_id, name))
- no empty model lists
Prints a per-category brand manifest (JSON) usable for category_manufacturers.json.
"""
import json, sys, os
from collections import defaultdict

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "catalogs")

def slugify(s: str) -> str:
    return s.strip().lower().replace(" ", "-").replace("&", "and").replace("'", "").replace(".", "")

def main() -> int:
    errors = []
    manifest = {}
    cat_order = []
    for cat in sorted(os.listdir(ROOT)):
        d = os.path.join(ROOT, cat)
        if not os.path.isdir(d):
            errors.append(f"{cat}: not a directory (remove stray files)")
            continue
        brands = []
        seen_brands = defaultdict(int)
        files = sorted(f for f in os.listdir(d) if f.endswith(".json"))
        if not files:
            errors.append(f"{cat}: no *.json files")
            continue
        cat_order.append(cat)
        for fn in files:
            path = os.path.join(d, fn)
            try:
                data = json.load(open(path))
            except Exception as e:
                errors.append(f"{path}: unparseable JSON: {e}")
                continue
            if not isinstance(data, dict) or "group" not in data or "makes" not in data:
                errors.append(f"{path}: missing 'group' or 'makes'")
                continue
            if data["group"] + ".json" != fn:
                errors.append(f"{path}: filename must equal group slug (got group={data['group']!r})")
            if not isinstance(data["makes"], list) or not data["makes"]:
                errors.append(f"{path}: empty 'makes'")
                continue
            for mk in data["makes"]:
                if not isinstance(mk, dict) or not mk.get("name"):
                    errors.append(f"{path}: make without 'name'")
                    continue
                name = mk["name"]
                if seen_brands[name]:
                    errors.append(f"{path}: duplicate brand {name!r} in category {cat}")
                seen_brands[name] += 1
                models = mk.get("models")
                if not isinstance(models, list) or not models:
                    errors.append(f"{path}/{name}: empty 'models' list")
                    continue
                seen_models = set()
                for mo in models:
                    mn = mo.get("name") if isinstance(mo, dict) else None
                    if not mn or not isinstance(mn, str):
                        errors.append(f"{path}/{name}: model without string 'name'")
                        continue
                    if mn in seen_models:
                        errors.append(f"{path}/{name}: duplicate model {mn!r}")
                    seen_models.add(mn)
                brands.append(name)
        manifest[cat] = brands
        print(f"{cat}: {len(brands)} brands, files={files}")
    if errors:
        print("\n".join("ERROR: " + e for e in errors))
        return 1
    out = os.path.join(os.path.dirname(os.path.abspath(__file__)), "catalog-manifest.json")
    json.dump(manifest, open(out, "w"), indent=2, ensure_ascii=False)
    print(f"\nmanifest written to {out} ({sum(len(v) for v in manifest.values())} brands total)")
    return 0

if __name__ == "__main__":
    sys.exit(main())

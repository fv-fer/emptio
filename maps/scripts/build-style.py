#!/usr/bin/env python3
"""Build maps/style/bright.json from the upstream OpenFreeMap "bright" style.

Vendors the MIT-licensed OpenFreeMap bright style and rewrites it for our
self-hosted Martin instance:

- two vector sources: "croatia" (z0-14 detail archive) and "region"
  (z0-8 basic neighbours archive, maxzoom 8 => MapLibre overzooms, no
  pointless tile requests above z8);
- every layer that only needs the basic archive (place/water/landcover/
  boundary) is duplicated with a "-region" suffix bound to the region
  source, so neighbours render without roads while Croatia keeps full
  detail (the archives never overlap in space: region excludes Croatia);
- glyphs/sprite URLs point at this Martin instance;
- ne2_shaded raster + building layers removed (not served).

Usage:
    python3 maps/scripts/build-style.py [MAP_BASE]
        MAP_BASE  base URL of the Martin instance, default
                  http://localhost:3005
"""
import json
import os
import sys

REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
UPSTREAM = os.path.join(REPO, "maps", "data", "upstream-styles", "styles", "bright", "style.json")
OUT = os.path.join(REPO, "maps", "style", "bright.json")

# source-layers the region (basic) archive contains
REGION_LAYERS = {"place", "water", "landcover", "boundary"}
# source-layers dropped from the output style (tiles exclude buildings)
DROPPED_SOURCE_LAYERS = {"building"}


def main() -> int:
    base = (sys.argv[1] if len(sys.argv) > 1 else os.environ.get("MAP_BASE")) or "http://localhost:3005"
    with open(UPSTREAM, encoding="utf-8") as fh:
        style = json.load(fh)

    # 1. drop unused/unserved stuff
    style["sources"].pop("ne2_shaded", None)
    style["layers"] = [
        layer for layer in style["layers"]
        if layer.get("source-layer") not in DROPPED_SOURCE_LAYERS
    ]

    # 2. sources: croatia + region
    style["sources"] = {
        "croatia": {"type": "vector", "url": f"{base}/croatia"},
        "region": {"type": "vector", "url": f"{base}/region", "maxzoom": 8},
    }

    # 3. glyphs + sprite on this Martin
    style["glyphs"] = f"{base}/font/{{fontstack}}/{{range}}"
    style["sprite"] = f"{base}/sprite/ofm"

    # 4. rebind detail layers to "croatia"; duplicate basic-archive
    # layers for the "region" source
    out_layers = []
    for layer in style["layers"]:
        if layer.get("source") == "openmaptiles":
            layer["source"] = "croatia"
        out_layers.append(layer)
        if layer.get("source-layer") in REGION_LAYERS and layer["source"] == "croatia":
            copy = json.loads(json.dumps(layer))
            copy["id"] = f"{layer['id']}-region"
            copy["source"] = "region"
            out_layers.append(copy)
    style["layers"] = out_layers

    # 5. attribution: NOT embedded here — app surfaces already render the
    # required visible credit via MAP_ATTRIBUTION (© OpenMapTiles
    # © OpenStreetMap contributors) and an embedded style-level field would
    # double it in MapLibre's AttributionControl.
    style.pop("attribution", None)

    with open(OUT, "w", encoding="utf-8") as fh:
        json.dump(style, fh, indent=2, ensure_ascii=False)
        fh.write("\n")
    print(f"wrote {OUT} ({len(style['layers'])} layers, base {base})")
    return 0


if __name__ == "__main__":
    sys.exit(main())

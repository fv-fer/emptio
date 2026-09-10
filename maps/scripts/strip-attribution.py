#!/usr/bin/env python3
"""Strip the attribution from a PMTiles archive's metadata.

The OpenMapTiles profile embeds a credit into the archive metadata, which
Martin then serves in every TileJSON response — and MapLibre shows source
attribution from TileJSON *and* the app's own AttributionControl text, so
the credit would render twice. The app surfaces render the required credit
themselves (MAP_ATTRIBUTION), so the archive keeps none. Requires the
pmtiles CLI at scripts/bin/pmtiles (`make maps-tools`).
"""
import json
import os
import subprocess
import sys
import tempfile

TOOL = os.path.join(os.path.dirname(os.path.abspath(__file__)), "bin", "pmtiles")


def main() -> int:
    archive = sys.argv[1]
    if not os.path.exists(TOOL):
        print("pmtiles CLI missing — run: make maps-tools", file=sys.stderr)
        return 1
    show = subprocess.run([TOOL, "show", "--metadata", archive], check=True, capture_output=True, text=True)
    meta = json.loads(show.stdout)
    if "attribution" not in meta:
        print(f"no attribution in {archive}")
        return 0
    del meta["attribution"]
    with tempfile.NamedTemporaryFile("w", suffix=".json", delete=False) as fh:
        json.dump(meta, fh)
        path = fh.name
    try:
        subprocess.run([TOOL, "edit", "--metadata", path, archive], check=True, capture_output=True)
    finally:
        os.unlink(path)
    print(f"stripped attribution from {archive}")
    return 0


if __name__ == "__main__":
    sys.exit(main())

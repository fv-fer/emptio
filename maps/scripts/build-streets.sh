#!/usr/bin/env bash
# Build the street-name lookup used by the sell-page autocomplete and by pin
# resolution (docs/plans/listing-pins.md, stage P2).
#
# Why here: the stack has no geocoder, and the tiles' Croatia extract already
# contains every named street in the country. This reduces that extract to a
# small artifact the listings service loads into Postgres — offline, no
# third-party geocoding, no rate limits, same data the basemap is drawn from.
#
#   source  data/croatia-latest.osm.pbf   (run `make maps-download` first)
#   output  data/streets.jsonl.gz         one JSON object per named street way
#                                         {"n": name, "h": kind, "lat", "lon", "len"}
#
# Only street-like kinds that carry a name: OSM names plenty of footways and
# service alleys, but nobody picks "the footpath behind the church" as an
# address. Grouping ways into one street per city, and assigning that city, both
# happen in the loader — it is the side that knows the seeded `locations` table.
set -euo pipefail
cd "$(dirname "$0")/.."

FORCE="${FORCE:-0}"
OSMIUM_IMAGE=emptio-osmium
SRC=data/croatia-latest.osm.pbf
OUT=data/streets.jsonl.gz
KINDS=residential,living_street,unclassified,tertiary,secondary,primary,pedestrian

if [ ! -f "$SRC" ]; then
  echo "$SRC missing — run: make maps-download" >&2
  exit 1
fi
if [ -f "$OUT" ] && [ "$FORCE" != 1 ]; then
  echo "skip streets ($OUT exists; FORCE=1 rebuilds)"
  exit 0
fi

docker image inspect "$OSMIUM_IMAGE" >/dev/null 2>&1 || \
  docker build -q -t "$OSMIUM_IMAGE" -f scripts/osmium.Dockerfile .

echo "=== streets: filter + export named ways (kinds: $KINDS) ==="
# Both steps share /tmp, so they run in one container (the image's entrypoint is
# `osmium`, hence --entrypoint sh). Referenced nodes are KEPT (no
# --omit-referenced): osmium can only print a way's coordinates when its nodes
# travelled with it, and the midpoint is computed from those coordinates.
# Nothing large lands in data/ — the intermediates stay in the container's own
# /tmp and only the reduced JSONL is piped out (read-only mount, no -u needed).
docker run --rm --entrypoint sh -v "$PWD/data:/data:ro" "$OSMIUM_IMAGE" -c "
  set -e
  osmium tags-filter --overwrite -o /tmp/ways.osm.pbf /data/croatia-latest.osm.pbf 'w/highway=$KINDS' 2>/dev/null
  osmium export -f geojsonseq -o /tmp/ways.geojsonseq /tmp/ways.osm.pbf 2>/dev/null
  cat /tmp/ways.geojsonseq
" | python3 scripts/build-streets.py | gzip -9 > "$OUT"

echo "=== result ==="
ls -la "$OUT" | awk '{printf "  %s  %.1f MB\n", $9, $5/1048576}'
zcat "$OUT" | wc -l | awk '{printf "  %d named street ways\n", $1}'

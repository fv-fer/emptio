#!/usr/bin/env bash
# Build both PMTiles archives for the self-hosted map (Stage A,
# docs/plans/maps-selfhost.md). Run `maps/scripts/download.sh` first.
#
#   croatia.pmtiles  z0-14, full OpenMapTiles schema (roads, labels, POIs,
#                    water, landcover, ...) minus buildings/housenumbers —
#                    the detailed map of Croatia.
#   region.pmtiles   z0-8 of the nine neighbouring countries, only the basic
#                    layers (place, water, landcover, boundary) — no roads
#                    at all. Croatia is deliberately NOT in this archive: it
#                    has its own z0-14 archive, and including it would
#                    double-render every basic layer over Croatia (see
#                    docs/plans/maps-selfhost.md).
#
# Planetiler does NOT merge repeated --osm_path inputs (spike lesson: only
# the last file's features land in the archive), so the neighbours are
# merged into one pbf with osmium first (official Debian package in a small
# cached local image — no official osmium Docker image exists).
set -euo pipefail
cd "$(dirname "$0")/.."

JAVA_MEM="${JAVA_MEM:--Xmx5g}"
FORCE="${FORCE:-0}"
NEIGHBOURS=(bosnia-herzegovina serbia hungary slovenia italy austria montenegro albania macedonia)
OSMIUM_IMAGE=emptio-osmium

require_jar() {
  if [ ! -f scripts/planetiler.jar ]; then
    echo "planetiler.jar missing — run: make maps-tools" >&2
    exit 1
  fi
}

strip_attribution() {
  python3 scripts/strip-attribution.py "$1"
}

merge_region() {
  local out="data/region-merged.osm.pbf"
  if [ -f "$out" ] && [ "$FORCE" != 1 ]; then echo "skip merge ($out exists)"; return; fi
  local inputs=()
  for c in "${NEIGHBOURS[@]}"; do inputs+=("data/${c}-latest.osm.pbf"); done
  docker image inspect "$OSMIUM_IMAGE" >/dev/null 2>&1 || \
    docker build -q -t "$OSMIUM_IMAGE" -f scripts/osmium.Dockerfile .
  echo "=== osmium merge ${#inputs[@]} extracts -> region-merged.osm.pbf ==="
  docker run --rm -v "$PWD/data:/data" -u "$(id -u):$(id -g)" "$OSMIUM_IMAGE" \
    merge -o /data/region-merged.osm.pbf "${inputs[@]/#/\/data\/}"
}

build_croatia() {
  local out="data/croatia.pmtiles"
  if [ -f "$out" ] && [ "$FORCE" != 1 ]; then echo "skip croatia ($out exists)"; return; fi
  echo "=== croatia z0-14 (OMT profile, no buildings) ==="
  java "$JAVA_MEM" -jar scripts/planetiler.jar \
    --osm_path=data/croatia-latest.osm.pbf \
    --output="$out" \
    --maxzoom=14 \
    --exclude_layers=building,housenumber \
    --output_layerstats=true \
    --download --force
}

build_region() {
  local out="data/region.pmtiles"
  if [ -f "$out" ] && [ "$FORCE" != 1 ]; then echo "skip region ($out exists)"; return; fi
  echo "=== region z0-8 basic (place/water/landcover/boundary only; ${#NEIGHBOURS[@]} extracts) ==="
  java "$JAVA_MEM" -jar scripts/planetiler.jar \
    --osm_path=data/region-merged.osm.pbf \
    --output="$out" \
    --maxzoom=8 \
    --only_layers=place,water,landcover,boundary \
    --output_layerstats=true \
    --download --force
}

require_jar
build_croatia
merge_region
build_region
strip_attribution data/croatia.pmtiles
strip_attribution data/region.pmtiles

echo "=== results ==="
ls -la data/*.pmtiles | awk '{printf "  %s %8.1f MB\n", $9, $5/1048576}'

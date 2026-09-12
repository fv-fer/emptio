#!/usr/bin/env bash
# Download Geofabrik extracts for the self-hosted map pipeline (Stage A,
# docs/plans/maps-selfhost.md). Resume-friendly; safe to re-run.
#
# Croatia gets the detailed archive; the other nine countries (all the
# neighbours) are merged into the basic "region" archive. NOTE: Geofabrik
# still names North Macedonia "macedonia".
set -euo pipefail
cd "$(dirname "$0")/.."

COUNTRIES=(croatia bosnia-herzegovina serbia hungary slovenia italy austria montenegro albania macedonia)

for c in "${COUNTRIES[@]}"; do
  out="data/${c}-latest.osm.pbf"
  if [ -s "$out" ]; then
    echo "skip $c ($out present)"
    continue
  fi
  echo "=== downloading $c ==="
  curl -L --fail --retry 5 --retry-delay 3 --continue-at - \
    -o "$out.part" "https://download.geofabrik.de/europe/${c}-latest.osm.pbf"
  mv "$out.part" "$out"
done

echo "all extracts present:"
ls -la data/*.osm.pbf | awk '{printf "  %s %8.1f MB\n", $9, $5/1048576}'

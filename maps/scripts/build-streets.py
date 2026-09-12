#!/usr/bin/env python3
"""Reduce exported OSM street ways to the street-name lookup.

Input:  `osmium export -f geojsonseq` of the ways selected by
        `maps/scripts/build-streets.sh` (RFC 8142: one Feature per record,
        each preceded by a record separator).
Output: one JSON object per **named street way** on stdout:
        {"n": name, "h": kind, "lat": …, "lon": …, "len": metres}

Why the midpoint is computed at half the polyline length rather than from a
bounding box: a street that curves or dog-legs would otherwise suggest a point
in the middle of a block (or of somebody's garden) instead of on the street.

Grouping ways into one street per city, and deciding which city that is, happen
in the loader (`services/listings/scripts/load-streets`) — the side that knows
the seeded `locations` table, which is the vocabulary the sell page offers.
"""

import json
import math
import sys

# Street-like kinds only. Footways, paths, steps and service alleys are often
# named in OSM but are not addresses.
STREET_KINDS = {
    "residential",
    "living_street",
    "unclassified",
    "tertiary",
    "secondary",
    "primary",
    "pedestrian",
}

# Scraps shorter than this are mapping noise (a 3 m stub with a name).
MIN_LENGTH_M = 15.0


def metres(a: list[float], b: list[float]) -> float:
    """Equirectangular distance between two [lon, lat] pairs (error < 0.1% at
    the scales a city street is measured at)."""
    lat = math.radians((a[1] + b[1]) / 2)
    dx = (b[0] - a[0]) * 111_320 * math.cos(lat)
    dy = (b[1] - a[1]) * 111_320
    return math.hypot(dx, dy)


def midpoint(coords: list[list[float]]) -> tuple[tuple[float, float], float]:
    """Point at half the polyline length, plus the total length in metres."""
    total = sum(metres(coords[i], coords[i + 1]) for i in range(len(coords) - 1))
    if total <= 0:
        return (coords[0][0], coords[0][1]), 0.0
    half = total / 2
    walked = 0.0
    for i in range(len(coords) - 1):
        segment = metres(coords[i], coords[i + 1])
        if segment > 0 and walked + segment >= half:
            t = (half - walked) / segment
            lon = coords[i][0] + (coords[i + 1][0] - coords[i][0]) * t
            lat = coords[i][1] + (coords[i + 1][1] - coords[i][1]) * t
            return (lon, lat), total
        walked += segment
    last = coords[-1]
    return (last[0], last[1]), total


def main() -> int:
    written = 0
    seen = 0
    for raw in sys.stdin:
        line = raw.strip().lstrip("\x1e").rstrip(",")
        if not line or not line.startswith("{"):
            continue
        seen += 1
        try:
            feature = json.loads(line)
        except json.JSONDecodeError:
            continue
        props = feature.get("properties") or {}
        name = (props.get("name") or "").strip()
        kind = props.get("highway")
        geometry = feature.get("geometry") or {}
        if not name or kind not in STREET_KINDS or geometry.get("type") != "LineString":
            continue
        coords = geometry.get("coordinates") or []
        if len(coords) < 2:
            continue
        (lon, lat), length = midpoint(coords)
        if length < MIN_LENGTH_M:
            continue
        sys.stdout.write(
            json.dumps(
                {
                    "n": name,
                    "h": kind,
                    "lat": round(lat, 6),
                    "lon": round(lon, 6),
                    "len": round(length, 1),
                },
                ensure_ascii=False,
            )
            + "\n"
        )
        written += 1
    print(f"streets: {written} named ways kept of {seen} features", file=sys.stderr)
    return 0


if __name__ == "__main__":
    sys.exit(main())

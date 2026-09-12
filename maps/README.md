# maps/ — self-hosted map tiles (Stage A)

Tile pipeline + assets for the web map. **Not a service** — serving is one
off-the-shelf container (Martin) wired into the default stack in
`docker/maps.yml`, so `make up` / `make setup` start it with everything else
(the apps render blank maps without it); the pipeline runs on the host
(java/curl/python + a cached osmium image). Plan + numbers:
`docs/plans/maps-selfhost.md`.

## What is served (Martin, host port :3005)

| Endpoint | Contents |
|---|---|
| `/croatia/{z}/{x}/{y}` + `/croatia` (TileJSON) | Croatia z0–14, full OpenMapTiles schema (roads, labels, POIs, water, landcover) — **no buildings** |
| `/region/{z}/{x}/{y}` + `/region` (TileJSON) | the 9 neighbours z0–8, **basic only** (place/water/landcover/boundary) — no roads; Croatia excluded (its own archive covers it) |
| `/style/bright` | the map style (generated from OpenFreeMap "bright", MIT — `scripts/build-style.py`) |
| `/font/...` | glyphs generated from Noto Sans TTFs (OFL, `make maps-fonts`) |
| `/sprite/ofm` | sprites generated from the vendored SVGs (`sprites/`, see its README) |

Tiles are browser-side fetches on their own port — they must **not** ride the
rate-limited api-gateway.

## Pipeline

The tasks live here, in `maps/Makefile`, next to the assets and the scripts
they drive. The root Makefile forwards to it, so the command names are the
same either way — `make maps` lists them:

```bash
make maps            # list the tasks (also: make -C maps)
make maps-tools      # fetch scripts/planetiler.jar (v0.10.2)
make maps-download   # 10 Geofabrik extracts -> maps/data (resume-friendly)
make maps-build      # osmium merge 9 neighbours -> planetiler x2 -> both .pmtiles
                     #   (FORCE=1 rebuilds existing archives)
make maps-style      # regenerate maps/style/bright.json from upstream
make maps-streets    # data/streets.jsonl.gz — named streets, for the sell page's
                     #   street autocomplete (load with `make load-streets`)
make maps-up         # (re)start just the maps-tiles container — `make up` does too
```

`make maps-<task>` from the root and `make <task>` inside `maps/` are the
same thing, and command-line variables travel with it (`make maps-build
FORCE=1`, `make maps-style MAP_BASE=http://tiles.example`).

`maps/data/` and the font/jar artifacts are gitignored — everything
regenerates from the targets above. The tiles container, by contrast, is part
of the default stack (no compose profile): `make up` / `make setup` start it
alongside the services, and a stack without it renders blank maps. Fresh clone:

```bash
make maps-tools maps-download maps-build
make up                      # starts maps-tiles with the rest of the stack
# verify: http://localhost:3005/style/bright (and /catalog)
```

JVM memory for planetiler: `JAVA_MEM=-Xmx5g` (default) — measured fits on a
16-core/15 GB machine; Croatia ≈ 5 min, region ≈ 8 min, ~25 GB disk
(extracts ~4.2 GB + merged ~4 GB + planetiler sources/temp).

## When the map goes blank

`/catalog` answering 200 proves nothing: Martin lists its sources from the
config it parsed at startup, so a container that can no longer *read* the
assets still reports a healthy catalog.

The likely cause is the bind mounts. `maps/style`, `maps/config` and
`maps/sprites` are mounted as directories, and a container keeps the inode it
bound at start. A `git checkout` / `git pull` that takes the last file out of
one of them makes git delete the (now empty) directory; putting the files back
creates a new one, and the running container is left looking at a directory
that no longer exists. Symptom: blank map, `/style/bright` → 404 while
`/catalog` → 200, and `/maps/style` empty *inside* the container while the host
sees the file.

```bash
docker compose exec maps-tiles ls /maps/style   # empty after a branch switch?
make maps-up                                    # recreates the container
curl -s -o /dev/null -w '%{http_code}\n' localhost:3005/style/bright
```

`make maps-up` force-recreates the container for exactly this reason, and the
healthcheck in `docker/maps.yml` fetches the style and the sprite rather than
`/health` — so a container in this state reports **unhealthy** (visible in
`make ps`, and fatal to an `up --wait`) instead of quietly serving a 404.

## Style provenance

`style/bright.json` is generated, not hand-edited: `build-style.py` rewrites
the upstream OpenFreeMap bright style (sources → croatia/region, glyphs and
sprite → this Martin, region-layer duplicates, building layers removed,
attribution added). Upstream updates: re-clone `openfreemap-styles` into
`maps/data/upstream-styles/` (gitignored) and re-run `make maps-style`.

Attribution: tiles are produced work of OpenStreetMap data (ODbL); the
OpenMapTiles schema license requires the visible credit
`© OpenMapTiles © OpenStreetMap contributors` — it lives in the style and in
every app surface (`MAP_ATTRIBUTION`).

## Production notes

- The web app defaults to `http://localhost:3005/style/bright` (build-time
  `NEXT_PUBLIC_MAP_STYLE_URL`); point it at a reverse-proxied `/tiles` path
  or the public OpenFreeMap CDN as fallback — one build arg.
- Monthly regeneration: `make maps-download maps-build` (idempotent) then
  restart `maps-tiles` (or rely on Martin's PMTiles hot reload); cache-bust
  via TileJSON version param if a CDN sits in front.
- Martin image: `ghcr.io/maplibre/martin:1.16.0` — note Docker Hub's
  `maplibre/martin` is abandoned (v0.8.0) and ghcr tags carry no `v` prefix.

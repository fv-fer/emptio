# maps/ — self-hosted tile pipeline + tile server (Stage A,
# docs/plans/maps-selfhost.md).
#
# From the repo root these run as `make maps-<task>` (forwarded by the root
# Makefile) and print a list with `make maps`; from here they run as
# `make -C maps <task>`. Same task names in both places.
#
# The pipeline runs on the host (java/curl/python3 + a cached local osmium
# image); only `up` starts something long-running — Martin on host port :3005,
# which the main stack already starts (docker/maps.yml carries no profile), so
# `up` here just (re)starts that one container. Server config: config/martin.yml; assets:
# style/, fonts/, sprites/. Everything downloaded/built is gitignored — see
# .gitignore and README.md.

# Compose + .env live at the repo root. `-f` also sets the project directory
# to that file's directory, so relative build contexts and .env keep
# resolving exactly as they do when compose is invoked from the root.
ROOT := $(abspath $(CURDIR)/..)
COMPOSE := docker compose -f $(ROOT)/docker-compose.yml

MAPS_PLANETILER_VER := v0.10.2
MAPS_PMTILES_VER := v1.31.2

.DEFAULT_GOAL := help
.PHONY: help download tools fonts style build streets up down logs

help: ## list the maps tasks (root: `make maps`, here: `make help`)
	@echo "maps tasks — root: make maps-<task> · here: make <task>"
	@grep -hE '^[a-z-]+:.*?## ' $(MAKEFILE_LIST) | \
	  awk -F':.*?## ' '{printf "  %-9s %s\n", $$1, $$2}'

download: ## download the 10 Geofabrik extracts into data/ (resume-friendly, idempotent)
	./scripts/download.sh

tools: ## fetch scripts/planetiler.jar + the pmtiles CLI into scripts/
	curl -sL --fail --retry 3 -o scripts/planetiler.jar \
	  "https://github.com/onthegomap/planetiler/releases/download/$(MAPS_PLANETILER_VER)/planetiler.jar"
	@mkdir -p scripts/bin
	curl -sL --fail --retry 3 \
	  "https://github.com/protomaps/go-pmtiles/releases/download/$(MAPS_PMTILES_VER)/go-pmtiles_$(MAPS_PMTILES_VER)_Linux_x86_64.tar.gz" \
	  | tar xz -C scripts/bin
	@chmod +x scripts/bin/pmtiles 2>/dev/null || true

fonts: ## fetch the Noto Sans TTFs (OFL) Martin turns into glyphs
	@mkdir -p fonts
	@for f in NotoSans-Regular NotoSans-Bold NotoSans-Italic; do \
	  if [ ! -s "fonts/$$f.ttf" ]; then \
	    curl -sL --fail -o "fonts/$$f.ttf" \
	      "https://github.com/notofonts/notofonts.github.io/raw/main/fonts/NotoSans/full/ttf/$$f.ttf"; \
	  fi; \
	done
	@echo "fonts present in fonts/"

style: ## regenerate style/bright.json from upstream OpenFreeMap bright (MAP_BASE overridable)
	python3 scripts/build-style.py

build: ## merge neighbours + planetiler -> data/{croatia,region}.pmtiles (needs download + tools + java; FORCE=1 rebuilds)
	./scripts/build.sh

streets: ## data/streets.jsonl.gz — named streets for the sell-page autocomplete (needs download; FORCE=1 rebuilds)
	./scripts/build-streets.sh

up: fonts ## (re)start just the tiles container — `make up` starts it too (archives must exist first)
	@# --force-recreate, not a plain `up -d`: the style/sprites/fonts are bind
	@# mounts of DIRECTORIES, and a running container keeps the inode it bound at
	@# start. `git checkout` that empties maps/style (or config/sprites) makes git
	@# delete the directory; bringing the files back creates a new one, and the
	@# container then serves 404 for the style — a blank map, with /catalog still
	@# answering 200. Recreating the container rebinds the current directories,
	@# which makes this target the remedy for exactly that.
	$(COMPOSE) up -d --wait --force-recreate maps-tiles
	@echo "map tiles: http://localhost:3005 (style: http://localhost:3005/style/bright)"

down: ## stop the tiles container
	$(COMPOSE) stop maps-tiles

logs: ## follow the tiles container logs
	$(COMPOSE) logs -f maps-tiles

COMPOSE := docker compose
SERVICES := $(wildcard services/*/.)
TOPICS := listings.created listings.updated listings.status_changed listings.reported listings.reservation_changed sales.confirmed user.viewed users.created users.updated media.processed messages.created payments.escrow_created payments.escrow_settled payments.payout_completed trust.flagged trust.category_suggested taxonomy.changed notifications.requested search_alert_matched listing_available search-service-dlq search-service-views-dlq trust-service-dlq trust-service-reports-dlq auth-service-dlq notification-service-dlq notification-service-alerts-dlq notification-service-users-dlq notification-service-listing-available-dlq messaging-service-reservations-dlq

.PHONY: up down ps logs topics db seed-taxonomy seed-vehicles republish sweep verify-search load-streets seed-encrypt seed-decrypt seed-data clean setup test test-repo tidy gen-schemas sms-dev build run maps maps-assets

up: maps-assets ## start all infra + services (incl. the map tiles), then create databases + topics
	$(COMPOSE) up -d --wait --build
	$(MAKE) db topics

down:
	$(COMPOSE) down

clean:
	docker compose down -v --remove-orphans
	docker system prune -af --volumes
	docker builder prune -af

setup: maps-assets ## first-time bootstrap: infra -> dbs/topics -> services -> taxonomy + street lookup + vehicle seeds
	$(COMPOSE) up -d --wait postgres redpanda redis minio meilisearch console
	$(MAKE) db topics
	$(MAKE) up
	$(MAKE) seed-taxonomy
	$(MAKE) load-streets
	$(MAKE) seed-vehicles
	@echo "emptio ready: gateway http://localhost:8080, Console http://localhost:8082"


topics: ## create Kafka topics (idempotent, 3 partitions, auto-create is off)
	@for t in $(TOPICS); do \
		docker compose exec -T redpanda rpk topic list 2>/dev/null | grep -q "$$t" \
			|| docker compose exec -T redpanda rpk topic create "$$t" --partitions 3; \
	done

db: ## create per-service databases (idempotent)
	@for db in auth listings media messaging payments search trust notifications; do \
		docker compose exec -T postgres psql -U emptio -d postgres -tAc "SELECT 1 FROM pg_database WHERE datname='$$db'" | grep -q 1 \
			|| docker compose exec -T postgres psql -U emptio -d postgres -c "CREATE DATABASE $$db"; \
	done

seed-taxonomy: ## load encrypted canonical categories + locations (seed/*.enc) into PG, publish taxonomy.changed (requires make up + SEED_PASSPHRASE in .env)
	$(COMPOSE) run --rm seed-taxonomy -schemas /seed/category_attributes.json.enc -locations /seed/locations.json.enc

seed-vehicles: ## load encrypted per-category model catalogs (manufacturers/models[/engines] + category_manufacturers) into PG (requires make up + seed-taxonomy + SEED_PASSPHRASE in .env)
	$(COMPOSE) run --rm seed-vehicles

republish: ## re-publish every listing so the search index picks up re-resolved pin coordinates (requires make up; idempotent)
	@# --build matters: this tool exists to repair the index after a pin/schema change, so it
	@# must never run a stale image. A stale one published the previous record shape and every
	@# event was rejected by consumers that had not been rebuilt yet.
	$(COMPOSE) run --rm --build republish

sweep: ## run one expiry pass now: expire what is due + end holidays that are over (requires make up; the service also sweeps every LISTINGS_SWEEP_INTERVAL)
	@# The same pass as the daemon's ticker, once, on demand: a listing is
	@# already invisible at its deadline whether or not this has run (visibility
	@# is a stored deadline compared at query time) — this is what makes the
	@# stored status agree and publishes the change to the search index.
	$(COMPOSE) run --rm --build sweep

verify-search: ## count listings per root category vs Meilisearch documents and fail on drift (requires make up)
	@# The index keeps exactly one document per non-removed listing, so the two
	@# counts must match. Fewer documents than rows means a lost publish; more
	@# means documents for listings that no longer exist.
	$(COMPOSE) run --rm --build verify-search

load-streets: ## load the street-name lookup (maps/data/streets.jsonl.gz) into PG for the sell-page autocomplete (requires make up; no-op until make maps-streets has run)
	@# The streets table lives in the listings DB, so `make clean` (down -v) or a
	@# fresh volume empties it and every suggestion silently returns []. That is
	@# why `setup` calls this too. Skipping — not failing — when the artifact has
	@# not been built keeps a first boot without the tiles pipeline working: the
	@# sell page's street field stays a plain free-text input.
	@if [ ! -s "$(STREETS_JSONL)" ]; then \
	  echo "load-streets: skipped — $(STREETS_JSONL) not built yet."; \
	  echo "load-streets: the sell page still works (street stays free text); build it with"; \
	  echo "              make maps-download && make maps-streets, then re-run make load-streets."; \
	else \
	  $(COMPOSE) run --rm --build load-streets; \
	fi

bin/seed-crypt: services/listings/scripts/seed-crypt/main.go internal/go/pkg/seedencrypt/seedencrypt.go
	mkdir -p bin
	cd services/listings && go build -o ../../bin/seed-crypt ./scripts/seed-crypt

# SEED_DIR defaults to the repo's seed/ folder; override for a scratch run
# (e.g. SEED_DIR=bin/seeds-test). Plaintext sources are *.json files, so
# README.md/LICENSE-DATA are never touched.
SEED_DIR ?= seed

seed-encrypt: bin/seed-crypt ## encrypt EVERY plaintext seed file in $(SEED_DIR) (seed/**/*.json -> *.json.enc); requires SEED_PASSPHRASE in .env
	@set -a; . ./.env; set +a; \
	files="$$(find $(SEED_DIR) -type f -name '*.json' ! -name '*.json.enc' | sort)"; \
	if [ -z "$$files" ]; then echo "seed-encrypt: no plaintext seed files under $(SEED_DIR)/"; exit 0; fi; \
	for f in $$files; do ./bin/seed-crypt -encrypt -in "$$f" -out "$$f.enc" || exit 1; done; \
	echo "seed-encrypt: sealed $$(echo "$$files" | wc -l | tr -d ' ') file(s)"

seed-decrypt: bin/seed-crypt ## decrypt EVERY seed ciphertext in $(SEED_DIR) (*.enc -> gitignored plaintext next to it, for editing)
	@set -a; . ./.env; set +a; \
	files="$$(find $(SEED_DIR) -type f -name '*.enc' | sort)"; \
	if [ -z "$$files" ]; then echo "seed-decrypt: no encrypted files under $(SEED_DIR)/"; exit 0; fi; \
	for f in $$files; do ./bin/seed-crypt -decrypt -in "$$f" -out "$${f%.enc}" || exit 1; done; \
	echo "seed-decrypt: decrypted $$(echo "$$files" | wc -l | tr -d ' ') file(s) (plaintext under $(SEED_DIR)/ is gitignored)"

seed-data: ## generate demo listings with photos via the gateway — 250 by default, override with COUNT= (requires make up)
	python3 services/listings/scripts/seed-data/seed-demo-data.py --gateway http://localhost:8080 --total $(or $(COUNT),250)

test: ## unit + black-box tests (no infra needed)
	@cd internal/go && go test ./... -count=1
	@for d in $(SERVICES); do \
		if [ -d "$$d/tests" ]; then (cd "$$d" && go test ./tests/... -count=1) || exit 1; fi; \
	done

test-repo: ## repository tests only — requires make up (real postgres)
	@for d in $(SERVICES); do \
		if [ -d "$$d/tests/repository" ]; then (cd "$$d" && go test ./tests/repository/... -count=1) || exit 1; fi; \
	done

tidy:
	@for d in internal/go $(SERVICES); do (cd "$$d" && go mod tidy) || exit 1; done

gen-schemas: ## copy canonical schemas into the shared avro package
	mkdir -p internal/go/pkg/avro/schemas
# Clear first: `//go:embed schemas/*.avsc` would otherwise keep embedding a copy
# of a schema that was renamed or deleted in schemas/.
	rm -f internal/go/pkg/avro/schemas/*.avsc
	cp schemas/*.avsc internal/go/pkg/avro/schemas/
	@echo "Schemas synced to internal/go/pkg/avro/schemas/"

sms-dev: ## run the local SMS simulator (host; web inbox :4000, API :4001)
# The Mailpit of SMS. It runs on the HOST rather than in compose for the same
# reason the vision model does: it stands in for a third-party service, and the
# point of it is that the code path through a real HTTP gateway is exercised.
# Installed into bin/ (gitignored) with a cache inside the repo, because the
# user-level npm cache is not always writable.
	@test -d bin/smsdev/node_modules || npm install --prefix bin/smsdev \
		--cache bin/npm-cache --no-audit --no-fund @relay-works/sms-dev
	node bin/smsdev/node_modules/@relay-works/sms-dev/dist/cli.js start

build:
	$(COMPOSE) build

# --- maps (Stage A: self-hosted tiles, docs/plans/maps-selfhost.md) --------
# The maps pipeline + tile server live in maps/Makefile; the root only
# forwards, so the pipeline's stages stay next to the assets they build.
#   make maps              list the tasks
#   make maps-<task>       download | tools | fonts | style | build |
#                          up | down | logs
# Command-line variables still reach the sub-make (`make maps-build FORCE=1`).
maps-%:
	@$(MAKE) --no-print-directory -C maps $*

# The tiles container (maps-tiles, docker/maps.yml) is part of the default
# stack — both apps fetch the map style + vector tiles from it on :3005 — but
# its inputs are downloaded, not committed. So before `up` starts anything:
# make sure the bind-mount sources exist (Docker would create a missing dir as
# ROOT, which then breaks `make maps-build`, where planetiler writes as the
# user) and say out loud when the archives have not been built yet.
MAPS_ARCHIVES := $(wildcard maps/data/*.pmtiles)
STREETS_JSONL := maps/data/streets.jsonl.gz

maps-assets:
	@mkdir -p maps/data maps/fonts
	@# A stopped maps-tiles container is a trap, not just dead weight: it still
	@# references the OLD project network, so compose refuses to start it
	@# ("network … not found") after anything that recreated that network
	@# (`make down`, `make clean`, a daemon restart) — the tiles server then
	@# silently stays down while every other service comes up. It is stateless
	@# (read-only bind mounts), so drop it and let `up` create a fresh one.
	@if [ -n "$$($(COMPOSE) ps -aq maps-tiles)" ] && [ -z "$$($(COMPOSE) ps -q maps-tiles)" ]; then \
	  echo "maps: removing stale maps-tiles container (stopped, old network)"; \
	  $(COMPOSE) rm -f maps-tiles >/dev/null; \
	fi
	@if [ -z "$(MAPS_ARCHIVES)" ]; then \
	  echo "maps: no PMTiles archive in maps/data/ yet — maps-tiles will start but serve no tiles."; \
	  echo "maps: build them once with:  make maps-download && make maps-build"; \
	fi

maps: ## list the maps tasks (make maps-<task>)
	@$(MAKE) --no-print-directory -C maps help

COMPOSE := docker compose
SERVICES := $(wildcard services/*/.)

# Service directory -> the database it owns. The same mapping lives in the
# migrate tool (internal/go/cmd/migrate); it is here so `make test-repo` can run
# each suite against its own database.
SERVICE_DBS := auth-service:auth listings:listings search-service:search \
               media-service:media messaging-service:messaging trust-service:trust \
               notification-service:notifications
TOPICS := listings.created listings.updated listings.status_changed listings.reported listings.reservation_changed sales.confirmed user.viewed users.created users.updated media.processed messages.created trust.flagged trust.category_suggested taxonomy.changed notifications.requested search_alert_matched listing_available search-service-dlq search-service-views-dlq trust-service-dlq trust-service-reports-dlq auth-service-dlq notification-service-dlq notification-service-alerts-dlq notification-service-users-dlq notification-service-listing-available-dlq messaging-service-reservations-dlq

.PHONY: check-layers check-nouns comment-density docs-erd lint-yaml up down clean clean-cache db-reset migrate migrate-status migrate-down migrate-new ps logs topics db seed-taxonomy seed-vehicles republish sweep verify-search load-streets seed-encrypt seed-decrypt seed-data clean setup test test-repo tidy gen-schemas sms-dev build run maps maps-assets

up: maps-assets ## start all infra + services (incl. the map tiles), then create databases + topics
	@# Infra first, and the databases before anything else starts: the migrate
	@# one-shot (which every database-owning service waits for) creates a missing
	@# database itself, but it needs a running postgres to do it.
	$(COMPOSE) up -d --wait postgres redpanda redis minio meilisearch console
	$(MAKE) db topics
	$(COMPOSE) up -d --wait --build

down:
	$(COMPOSE) down

# The project name compose labels everything with, derived from the directory the
# root docker-compose.yml lives in. Used to scope clean.
PROJECT := $(notdir $(CURDIR))

ps: ## show what is running
	$(COMPOSE) ps

logs: ## tail the logs (LOGS="listings messaging-service" to narrow, TAIL=200 for a window)
	$(COMPOSE) logs --tail=$(or $(TAIL),50) -f $(LOGS)

clean: ## remove THIS repository's containers, volumes, networks and images (nothing outside it)
	@# Scoped, not global. The old version ran `docker system prune -af --volumes`
	@# and `docker builder prune -af`, which delete every unused image, volume and
	@# cache entry on the MACHINE — other projects' included. Beyond being rude,
	@# it makes `make clean` unusable on a shared box, which is exactly when a
	@# "start from nothing" target is most needed.
	$(COMPOSE) down -v --remove-orphans
	@# Compose labels what it creates with the project name, and names volumes
	@# `<project>_<volume>` and images `<project>-<service>`. Both are swept, so a
	@# volume or image left behind by an older project name still goes — that is
	@# the "from previous runs" half, and it is why the label alone is not enough.
	-@docker ps -aq --filter "label=com.docker.compose.project=$(PROJECT)" | xargs -r docker rm -f >/dev/null
	-@docker network ls -q --filter "label=com.docker.compose.project=$(PROJECT)" | xargs -r docker network rm >/dev/null
	-@docker volume ls -q --filter "label=com.docker.compose.project=$(PROJECT)" | xargs -r docker volume rm -f >/dev/null
	-@docker volume ls -q --filter "name=^$(PROJECT)_" | xargs -r docker volume rm -f >/dev/null
	-@docker images -q --filter "label=com.docker.compose.project=$(PROJECT)" | xargs -r docker image rm -f >/dev/null
	-@docker images -q "$(PROJECT)-*" | xargs -r docker image rm -f >/dev/null
	@echo "clean: $(PROJECT) containers, volumes, networks and images removed"

clean-cache: ## drop the Docker BUILD CACHE — machine-wide, and separate for a reason
	@# Kept out of `clean` on purpose: BuildKit's cache records carry no project
	@# label (checked: `docker builder prune --filter label=…` matches nothing), so
	@# pruning it cannot be scoped to this repository. It is the one part of the
	@# old `clean` that cannot be made safe, so it is its own deliberate target.
	@# Rebuilding after this takes minutes instead of seconds.
	docker builder prune -af

setup: maps-assets ## first-time bootstrap: infra -> dbs/topics -> migrations -> services -> taxonomy + street lookup + vehicle seeds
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

db: ## create per-service databases (idempotent — the migrate one-shot creates missing ones too)
	@for db in auth listings media messaging search trust notifications; do \
		docker compose exec -T postgres psql -U emptio -d postgres -tAc "SELECT 1 FROM pg_database WHERE datname='$$db'" | grep -q 1 \
			|| docker compose exec -T postgres psql -U emptio -d postgres -c "CREATE DATABASE $$db"; \
	done

migrate: ## apply every service's schema migrations (idempotent; the one-shot runs on make up too)
	@# --build on purpose: this is the step a deployment runs, and a stale image
	@# would apply yesterday's schema to today's code.
	$(COMPOSE) run --rm --build migrate

migrate-status: ## show applied vs pending migrations for every service (applies nothing)
	$(COMPOSE) run --rm migrate -status

migrate-down: ## roll back the LAST migration of one service — dev only: make migrate-down SVC=listings
	@test -n "$(SVC)" || { echo "usage: make migrate-down SVC=<service>   (e.g. SVC=listings)"; exit 1; }
	$(COMPOSE) run --rm migrate -down -service $(SVC)

migrate-new: ## create the next migration for a service: make migrate-new SVC=listings NAME=add_foo
	@test -n "$(SVC)" -a -n "$(NAME)" || { echo "usage: make migrate-new SVC=<service> NAME=<description>"; exit 1; }
	@last=$$(ls services/$(SVC)/migrations/[0-9]*.sql 2>/dev/null | sed 's|.*/||' | cut -d_ -f1 | sort -n | tail -1); \
	next=$$(printf "%04d" $$(( $${last:-0} + 1 ))); \
	file=services/$(SVC)/migrations/$${next}_$(NAME).sql; \
	printf -- '-- +goose Up\n\n\n-- +goose Down\n\n' > $$file; \
	echo "created $$file — write the Up half, then run make migrate SVC=$(SVC)"

db-reset: ## DROP EVERY VOLUME and rebuild the databases from migrations + seeds (dev only, destroys all data)
	@# The schema is a migration now, so a reset is the honest way to test one:
	@# make clean -> make up (migrates) -> the seeds.
	$(MAKE) clean
	$(MAKE) up
	$(MAKE) seed-taxonomy
	$(MAKE) load-streets
	$(MAKE) seed-vehicles
	@echo "emptio reset: databases rebuilt from services/*/migrations"

seed-taxonomy: ## load encrypted canonical categories + locations (seed/*.enc) into PG, publish taxonomy.changed (requires make up + SEED_PASSPHRASE in .env)
	@# --build for the same reason republish has it: a seeder is a one-shot built
	@# from the service's image, and a stale one writes yesterday's columns into
	@# today's schema.
	$(COMPOSE) run --rm --build seed-taxonomy -schemas /seed/category_attributes.json.enc -locations /seed/locations.json.enc

seed-vehicles: ## load encrypted per-category model catalogs (manufacturers/models[/engines] + category_manufacturers) into PG (requires make up + seed-taxonomy + SEED_PASSPHRASE in .env)
	$(COMPOSE) run --rm --build seed-vehicles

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

test-repo: ## repository tests, ONE migrated database per service — requires make up (real postgres)
	@# Every suite runs against the database its own service owns, and that
	@# database must be migrated first (services no longer create their tables at
	@# start). One shared TEST_DATABASE_URL used to point every suite at the
	@# listings database, which is exactly where two stray indexes on listings'
	@# tables came from: one suite's fixtures landing in another service's schema.
	@# TZ=UTC because the containers are UTC — the pause arithmetic tests compare
	@# calendar days against absolute spans, which differ by an hour on a host
	@# that observes DST.
	@set -a; if [ -f .env ]; then . ./.env; fi; set +a; \
	for pair in $(SERVICE_DBS); do \
		d=services/$${pair%%:*}; db=$${pair##*:}; \
		if [ ! -d "$$d/tests/repository" ]; then continue; fi; \
		echo "== $$d ($$db)"; \
		(cd "$$d" && TZ=UTC TEST_DATABASE_URL="$${TEST_BASE_URL:-postgres://$${PG_USER:-emptio}:$$PG_PASSWORD@$${PG_HOST:-localhost}:$${PG_PORT:-5432}}/$$db?sslmode=disable" \
			go test ./tests/repository/... -count=1) || exit 1; \
	done

lint-yaml: ## every YAML file this repository ships must be valid, and every make target a workflow calls must exist
	@# This exists because an edit joined two lines in .github/workflows/ci.yml and
	@# GitHub answered with a failed run that had ZERO jobs and nothing to read in
	@# the log. Nothing checked the workflows; now something does, and it also
	@# catches a step calling a target that was removed. See scripts/lint_yaml.py.
	python3 scripts/lint_yaml.py

docs-erd: ## regenerate docs/data.md (the ERDs) from the migrations
	@# Generated, not drawn: a hand-made diagram of the schema goes stale the first
	@# time somebody adds a column. CI regenerates and fails on a diff, so the
	@# document cannot drift from the migrations without somebody noticing.
	python3 scripts/gen_erd.py

comment-density: ## comment lines as a share of production code, per module (target: <= 12%)
	@# A metric, not a gate. The point of the comment diet is that no essay lives in
	@# a .go file; a file that is a TABLE (the gateway's routes, a const list) needs
	@# a line of rationale per entry, and deleting those to hit a number would be
	@# the opposite of the intent. Tests are excluded: their comments explain
	@# fixtures, which is a different job.
	@printf "%-30s %8s %8s %8s\n" module comment code density; \
	tc=0; tk=0; 	for m in internal/go $(SERVICES); do 	  files=$$(find "$$m" -name '*.go' ! -name '*_test.go' ! -path '*/tests/*'); 	  [ -n "$$files" ] || continue; 	  c=$$(cat $$files | grep -c '^[[:space:]]*//'); 	  k=$$(cat $$files | grep -v '^[[:space:]]*//' | grep -cve '^[[:space:]]*$$'); 	  tc=$$((tc + c)); tk=$$((tk + k)); 	  awk -v m="$$m" -v c="$$c" -v k="$$k" 'BEGIN { printf "%-30s %8d %8d %7.1f%%\n", m, c, k, 100*c/(c+k) }'; 	done; 	awk -v c="$$tc" -v k="$$tk" 'BEGIN { printf "%-30s %8d %8d %7.1f%%\n", "TOTAL", c, k, 100*c/(c+k) }'

check-nouns: ## fail when a file under internal/ is named for a KIND instead of a noun
	@# One file per noun, and the noun is the same at every layer (AGENTS.md). A file
	@# named for a kind is the file that grows: crud.go reached 1,402 lines because
	@# it was the only allowed home for a new query. The four load-bearing names
	@# (repository/postgres.go, repository/sql.go, handler/http.go) are not on this
	@# list on purpose.
	@bad=$$(find services/*/internal -name '*.go' ! -name '*_test.go' \
	  \( -name 'model.go' -o -name 'crud.go' -o -name 'service.go' -o -name 'repository.go' \
	     -o -name 'types.go' -o -name 'helpers.go' -o -name 'utils.go' -o -name 'misc.go' \
	     -o -name 'common.go' -o -name 'store.go' -o -name 'handlers.go' \) 2>/dev/null); \
	if [ -n "$$bad" ]; then \
	  echo "named for a kind, not a noun (see the AGENTS.md repository rule):"; \
	  echo "$$bad" | sed 's/^/    /'; exit 1; \
	fi; \
	echo "check-nouns: every internal/ file is named for a noun"

check-layers: ## fail when a layer imports across a boundary it must not (model never imports service, ...)
	@# One direction per layer: model knows nothing below it, repository knows
	@# model, service knows both, handler knows service, a consumer/publisher knows
	@# neither, and a SHARED package knows no service at all. Ten lines of grep,
	@# because the alternative is finding out from a cycle nobody meant to write.
	@fail=0; \
	for d in $(SERVICES); do \
	  mod=$$(awk '/^module /{print $$2; exit}' "$$d/go.mod"); \
	  for pkg in model repository service handler consumer publisher; do \
	    [ -d "$$d/internal/$$pkg" ] || continue; \
	    case $$pkg in \
	      model) forb="repository service handler consumer publisher cmd" ;; \
	      repository) forb="service handler consumer publisher cmd" ;; \
	      service) forb="handler cmd" ;; \
	      handler) forb="repository cmd" ;; \
	      *) forb="handler cmd" ;; \
	    esac; \
	    for f in $$forb; do \
	      hits=$$(grep -rl "\"$$mod/internal/$$f\"" "$$d/internal/$$pkg" 2>/dev/null); \
	      if [ -n "$$hits" ]; then \
	        echo "layer violation: $$pkg imports $$f"; echo "$$hits" | sed 's/^/    /'; fail=1; \
	      fi; \
	    done; \
	  done; \
	done; \
	shared=$$(grep -rl "github.com/fv-fer/emptio/services/" internal/go/pkg internal/go/cmd 2>/dev/null); \
	if [ -n "$$shared" ]; then \
	  echo "layer violation: a shared package imports a service"; echo "$$shared" | sed 's/^/    /'; fail=1; \
	fi; \
	exit $$fail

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

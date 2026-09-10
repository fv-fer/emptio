COMPOSE := docker compose
SERVICES := $(wildcard services/*/.)
TOPICS := listings.created listings.updated listings.status_changed listings.reported user.viewed users.created users.updated media.processed messages.created payments.escrow_created payments.escrow_settled payments.payout_completed trust.flagged trust.category_suggested taxonomy.changed search-service-dlq search-service-views-dlq trust-service-dlq trust-service-reports-dlq

.PHONY: up down ps logs topics db seed-taxonomy seed-vehicles seed-encrypt seed-decrypt seed-data clean setup test test-repo tidy gen-schemas build run maps

up: ## start all infra + services, then create databases + topics
	$(COMPOSE) up -d --wait --build
	$(MAKE) db topics

down:
	$(COMPOSE) down

clean:
	docker compose down -v --remove-orphans
	docker system prune -af --volumes
	docker builder prune -af

setup: ## first-time bootstrap: infra -> dbs/topics -> services -> taxonomy + vehicle seeds
	$(COMPOSE) up -d --wait postgres redpanda redis minio meilisearch console
	$(MAKE) db topics
	$(MAKE) up
	$(MAKE) seed-taxonomy
	$(MAKE) seed-vehicles
	@echo "emptio ready: gateway http://localhost:8080, Console http://localhost:8082"


topics: ## create Kafka topics (idempotent, 3 partitions, auto-create is off)
	@for t in $(TOPICS); do \
		docker compose exec -T redpanda rpk topic list 2>/dev/null | grep -q "$$t" \
			|| docker compose exec -T redpanda rpk topic create "$$t" --partitions 3; \
	done

db: ## create per-service databases (idempotent)
	@for db in auth listings media messaging payments search trust; do \
		docker compose exec -T postgres psql -U emptio -d postgres -tAc "SELECT 1 FROM pg_database WHERE datname='$$db'" | grep -q 1 \
			|| docker compose exec -T postgres psql -U emptio -d postgres -c "CREATE DATABASE $$db"; \
	done

seed-taxonomy: ## load encrypted canonical categories + locations (seed/*.enc) into PG, publish taxonomy.changed (requires make up + SEED_PASSPHRASE in .env)
	$(COMPOSE) run --rm seed-taxonomy -schemas /seed/category_attributes.json.enc -locations /seed/locations.json.enc

seed-vehicles: ## load encrypted per-category model catalogs (manufacturers/models[/engines] + category_manufacturers) into PG (requires make up + seed-taxonomy + SEED_PASSPHRASE in .env)
	$(COMPOSE) run --rm seed-vehicles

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
	cp schemas/*.avsc internal/go/pkg/avro/schemas/
	@echo "Schemas synced to internal/go/pkg/avro/schemas/"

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

maps: ## list the maps tasks (make maps-<task>)
	@$(MAKE) --no-print-directory -C maps help

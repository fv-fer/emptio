COMPOSE := docker compose
SERVICES := $(wildcard services/*/.)
TOPICS := listings.created listings.updated listings.status_changed listings.reported user.viewed users.created users.updated media.processed messages.created payments.escrow_created payments.escrow_settled payments.payout_completed trust.flagged trust.category_suggested taxonomy.changed search-service-dlq search-service-views-dlq trust-service-dlq trust-service-reports-dlq

.PHONY: up down ps logs topics db seed-taxonomy seed-data clean setup test test-repo tidy gen-schemas build run

up: ## start all infra + services, then create databases + topics
	$(COMPOSE) up -d --wait --build
	$(MAKE) db topics

down:
	$(COMPOSE) down

clean: ## stop everything, remove all volumes 
	$(COMPOSE) down -v
	docker volume prune -f

setup: ## first-time bootstrap: infra -> dbs/topics -> services -> taxonomy seed
	$(COMPOSE) up -d --wait postgres redpanda redis minio meilisearch console
	$(MAKE) db topics
	$(MAKE) up
	$(MAKE) seed-taxonomy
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

seed-taxonomy: ## load canonical categories + locations into PG, publish taxonomy.changed (requires make up)
	$(COMPOSE) run --rm seed-taxonomy -schemas /schemas/category_attributes.json -locations /schemas/locations.json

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

COMPOSE := docker compose
SERVICES := $(wildcard services/*/.)
TOPICS := listings.created listings.updated listings.status_changed users.created users.updated media.processed messages.created payments.escrow_created payments.escrow_settled payments.payout_completed trust.flagged trust.category_suggested taxonomy.changed search-service-dlq

.PHONY: up down ps logs topics db seed-taxonomy clean setup test test-repo tidy gen-schemas build run

up: ## start all infra + services, then create databases + topics
	$(COMPOSE) up -d --wait --build
	$(MAKE) db topics

down:
	$(COMPOSE) down

clean: ## stop everything, remove all volumes + docker build cache
	$(COMPOSE) down -v
	docker builder prune -af

setup: ## first-time bootstrap: infra -> dbs/topics -> services -> taxonomy seed
	$(COMPOSE) up -d --wait postgres redpanda redis minio meilisearch console
	$(MAKE) db topics
	$(COMPOSE) up -d --build
	$(MAKE) seed-taxonomy
	@echo "emptio ready: gateway http://localhost:8080, Console http://localhost:8082"

ps:
	$(COMPOSE) ps

logs:
	$(COMPOSE) logs -f

topics: ## create Kafka topics (idempotent, 3 partitions, auto-create is off)
	@for t in $(TOPICS); do \
		docker compose exec -T redpanda rpk topic list 2>/dev/null | grep -q "$$t" \
			|| docker compose exec -T redpanda rpk topic create "$$t" --partitions 3; \
	done

db: ## create per-service databases (idempotent)
	@for db in auth listings media messaging payments trust; do \
		docker compose exec -T postgres psql -U emptio -d postgres -tAc "SELECT 1 FROM pg_database WHERE datname='$$db'" | grep -q 1 \
			|| docker compose exec -T postgres psql -U emptio -d postgres -c "CREATE DATABASE $$db"; \
	done

seed-taxonomy: ## load canonical category + attribute schemas, publish taxonomy.changed (requires make up)
	$(COMPOSE) run --rm seedtaxonomy -schemas /schemas/category_attributes.json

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

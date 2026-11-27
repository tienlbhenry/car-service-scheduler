COMPOSE ?= $(shell if docker compose version >/dev/null 2>&1; then echo "docker compose"; else echo "docker-compose"; fi)
DB_USER ?= scheduler
DB_NAME ?= car_service_scheduler
TEST_DB_NAME ?= car_service_scheduler_test
DATABASE_URL ?= postgres://scheduler:scheduler@localhost:5432/$(DB_NAME)?sslmode=disable
TEST_DATABASE_URL ?= postgres://scheduler:scheduler@localhost:5432/$(TEST_DB_NAME)?sslmode=disable

.PHONY: help up up-db down reset-db migrate seed init-test-db verify-db run vet test test-unit

help:
	@echo "Available targets:"
	@echo "  make up            - Build and start app + PostgreSQL"
	@echo "  make up-db         - Start PostgreSQL container and wait until healthy"
	@echo "  make down          - Stop containers"
	@echo "  make reset-db      - Recreate PostgreSQL volume and run init migrations + seed"
	@echo "  make migrate       - Apply migrations/001_init.sql to $(DB_NAME)"
	@echo "  make seed          - Apply migrations/002_seed.sql to $(DB_NAME)"
	@echo "  make init-test-db  - Create, migrate, and seed isolated $(TEST_DB_NAME)"
	@echo "  make verify-db     - Verify btree_gist, constraints, indexes, and seed counts"
	@echo "  make run           - Run API server locally against $(DB_NAME)"
	@echo "  make vet           - Run go vet ./..."
	@echo "  make test          - Run full test suite with -race against $(TEST_DB_NAME)"
	@echo "  make test-unit     - Run unit tests only (excluding postgres integration)"

up:
	$(COMPOSE) up --build -d

up-db:
	$(COMPOSE) up -d db
	@until $(COMPOSE) exec -T db pg_isready -h 127.0.0.1 -U $(DB_USER) -d $(DB_NAME) >/dev/null 2>&1; do sleep 1; done

down:
	$(COMPOSE) down

reset-db:
	$(COMPOSE) down -v
	$(MAKE) up-db

migrate:
	$(COMPOSE) exec -T db psql -v ON_ERROR_STOP=1 -U $(DB_USER) -d $(DB_NAME) < migrations/001_init.sql

seed:
	$(COMPOSE) exec -T db psql -v ON_ERROR_STOP=1 -U $(DB_USER) -d $(DB_NAME) < migrations/002_seed.sql

init-test-db:
	@$(COMPOSE) exec -T db psql -v ON_ERROR_STOP=1 -U $(DB_USER) -d postgres -tc "SELECT 1 FROM pg_database WHERE datname = '$(TEST_DB_NAME)'" | grep -q 1 || $(COMPOSE) exec -T db psql -v ON_ERROR_STOP=1 -U $(DB_USER) -d postgres -c "CREATE DATABASE $(TEST_DB_NAME);"
	$(COMPOSE) exec -T db psql -v ON_ERROR_STOP=1 -U $(DB_USER) -d $(TEST_DB_NAME) < migrations/001_init.sql
	$(COMPOSE) exec -T db psql -v ON_ERROR_STOP=1 -U $(DB_USER) -d $(TEST_DB_NAME) < migrations/002_seed.sql

verify-db:
	$(COMPOSE) exec -T db psql -v ON_ERROR_STOP=1 -U $(DB_USER) -d $(DB_NAME) -c "\dx btree_gist" \
		-c "SELECT conname, contype FROM pg_constraint WHERE conrelid = 'appointments'::regclass ORDER BY conname;" \
		-c "SELECT indexname FROM pg_indexes WHERE tablename = 'appointments' ORDER BY indexname;" \
		-c "SELECT 'workshops' AS tbl, count(*) FROM workshops UNION ALL SELECT 'customers', count(*) FROM customers UNION ALL SELECT 'vehicles', count(*) FROM vehicles UNION ALL SELECT 'service_types', count(*) FROM service_types UNION ALL SELECT 'service_bays', count(*) FROM service_bays UNION ALL SELECT 'technicians', count(*) FROM technicians UNION ALL SELECT 'appointments', count(*) FROM appointments ORDER BY tbl;"

run:
	DATABASE_URL="$(DATABASE_URL)" go run ./cmd/server

vet:
	go vet ./...

test: init-test-db
	TEST_DATABASE_URL="$(TEST_DATABASE_URL)" go test -race -v ./...

test-unit:
	go test -race -v ./internal/domain/... ./internal/service/... ./internal/adapter/http/...

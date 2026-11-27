# Repository Engineering Guardrails

This file defines mandatory architectural, domain, and workflow constraints for all code and documentation changes in this repository.

---

## 1. Single Source of Truth

- `docs/SYSTEM_DESIGN.md` and `api/openapi.yaml` are the authoritative specifications for schemas, endpoints, status codes, error codes, concurrency behavior, and domain rules.
- Update the specification documents first before introducing or modifying any API contract or schema behavior.
- Keep endpoint scope strictly limited to the 5 defined endpoints:
  - `POST /api/v1/appointments`
  - `GET /api/v1/appointments`
  - `GET /api/v1/appointments/{id}`
  - `GET /health`
  - `GET /metrics`

---

## 2. Architecture & Import Boundaries

This project uses **Pragmatic Hexagonal Architecture (Ports & Adapters) + DDD-lite**:

```text
cmd/server/                   # Composition root only (config, wiring, graceful shutdown)
internal/domain/              # Pure domain entities, TimeSlot value object, typed domain errors
internal/service/             # Core use cases & outbound port interfaces
internal/adapter/http/        # Inbound HTTP handlers, DTOs, validation, middleware, /health, /metrics
internal/adapter/postgres/    # Outbound PostgreSQL persistence, transactions, SQLSTATE handling
migrations/                   # SQL schema & seed data
scripts/                      # Demo & verification scripts
```

**Hard Dependency Rules:**
- `internal/domain`: Pure Go (`stdlib` + `github.com/google/uuid` only). **Never** import `net/http`, `pgx`, `database/sql`, or any `internal/adapter/*` package.
- `internal/service`: May import `internal/domain` and Go `stdlib` only. **Never** import `net/http`, `pgx`, `database/sql`, or any `internal/adapter/*` package.
- `internal/adapter/http`: Inbound transport, request validation, DTO mapping, HTTP error mapping, correlation middleware, `/health`, and `/metrics`. **Never** execute SQL queries directly.
- `internal/adapter/postgres`: Outbound repository adapter (`pgx/v5`), SQL queries, transactions, and PostgreSQL error mapping. **Never** import `net/http` or HTTP DTO types.
- `cmd/server`: Dependency wiring, lifecycle management, and HTTP server startup/shutdown only.

---

## 3. Tech Stack & Dependency Constraints

- **Allowed:**
  - Go 1.27+ (`net/http` stdlib router, `log/slog` structured JSON logger)
  - `github.com/jackc/pgx/v5` (`pgxpool`, `pgconn`)
  - `github.com/google/uuid`
  - PostgreSQL 16 (`btree_gist` extension)
  - Docker Compose + `Makefile`
- **Forbidden without explicit approval:**
  - Third-party HTTP routers or frameworks (Gin, Echo, Chi, Fiber, etc.)
  - ORMs or query-builder frameworks (GORM, Ent, Bun, etc.)
  - Dependency-injection frameworks
  - Extra runtime containers in `docker-compose.yml` (Kafka, Redis, Prometheus, Grafana, etc.)

---

## 4. Domain, Concurrency & Idempotency Invariants

- **Location & Ownership:**
  - Use `workshop_id` as the workshop/location identifier.
  - Derive `customer_id` authoritatively on the server from `vehicles.customer_id`. Never accept or trust `customer_id` in `POST /api/v1/appointments` requests.
- **Time Slots & Operating Hours:**
  - Appointment duration equals `service_type.duration_minutes` (no extra padding).
  - Model intervals as half-open ranges `[start_time, end_time)`.
  - Inject a `Clock` interface for time checks (`start_time > clock.Now()`). Never call `time.Now()` directly inside domain/service validation logic.
  - Validate that `[start_time, end_time]` fits within `workshop.open_time`–`workshop.close_time` on a single local calendar day in `workshop.timezone`.
- **Resource Qualification & Deterministic Selection:**
  - Only `is_active = true` bays (`bay_type = service_type.required_bay_type`) and `is_active = true` technicians (`skills @> ARRAY[service_type.required_skill]`) are eligible.
  - Order available bays and technicians by fewest `CONFIRMED` appointments on that workshop local date `ASC`, breaking ties deterministically by `id ASC`.
- **PostgreSQL Non-Overlap & Retry Rules:**
  - Enforce non-overlap in PostgreSQL using `btree_gist` exclusion constraints (`appointments_no_bay_overlap`, `appointments_no_technician_overlap`, `appointments_no_vehicle_overlap`) for `status = 'CONFIRMED'`.
  - Run allocation and insertion inside a `READ COMMITTED` transaction.
  - Allow **at most 3 attempts total** (including the initial attempt), retrying only on SQLSTATE `23P01` from `appointments_no_bay_overlap` or `appointments_no_technician_overlap`, or deadlock `40P01`.
  - Fail fast without retry when no eligible free bay/technician exists or when `23P01` hits `appointments_no_vehicle_overlap`.
  - Map retry exhaustion to `503 BOOKING_BUSY` (after idempotency recheck if a key is present).
- **Idempotency-Key Handling:**
  - Compute `request_hash = SHA256(workshop_id + "|" + vehicle_id + "|" + service_type_id + "|" + start_time.UTC().Format(time.RFC3339Nano))`.
  - Look up `Idempotency-Key` on the primary before context/allocation.
  - Inside `AllocateAndCreate`, when `Idempotency-Key` is present, acquire `pg_advisory_xact_lock(hashtextextended($1, 0))` right after `BEGIN READ COMMITTED` and recheck `appointments` for the key before selecting a bay or technician (short-circuiting to `ErrIdempotencyKeyDuplicate` if already committed), while keeping `uq_appointments_idempotency_key` intact.
  - If an initial lookup misses and allocation ends with `23505` / `ErrIdempotencyKeyDuplicate` (`uq_appointments_idempotency_key`), a bay/technician/vehicle conflict, or retry exhaustion, recheck `Idempotency-Key` on the primary after the transaction closes.
  - Matching `request_hash` returns `200 OK` with `X-Idempotency-Replayed: true`; mismatched `request_hash` returns `409 IDEMPOTENCY_KEY_MISMATCH`; a key-specific `23505` with no stored record maps to `500 INTERNAL_ERROR`.

---

## 5. Error Handling, Observability & Privacy

- Wrap infrastructure errors with `%w` (`fmt.Errorf("...: %w", err)`) and translate cleanly at boundaries; never leak raw SQL/internal errors to HTTP clients.
- Map all HTTP error responses strictly to the 10 canonical error codes in `api/openapi.yaml`:
  `VALIDATION_ERROR`, `NOT_FOUND`, `NO_AVAILABLE_BAY`, `NO_QUALIFIED_TECHNICIAN`, `VEHICLE_CONFLICT`, `IDEMPOTENCY_KEY_MISMATCH`, `START_TIME_IN_PAST`, `OUTSIDE_BUSINESS_HOURS`, `INTERNAL_ERROR`, `BOOKING_BUSY`.
- Emit structured JSON logs via `log/slog` containing `request_id`, `method`, `path`, `status`, `latency_ms`, `workshop_id`, `appointment_id`, and `outcome`.
- **Never log raw PII** (customer name, email, phone, or raw VIN). Log UUIDs only.
- Keep `GET /health` (bounded DB ping) and `GET /metrics` (Prometheus text exposition) accurate and aligned with `docs/SYSTEM_DESIGN.md`.

---

## 6. Workflow & Test-First Guardrails

- Work in small vertical slices (`Plan -> Implement -> Verify -> Diff Review`) and keep edits strictly within the requested slice.
- Lock tests before implementing behavior; **never weaken, skip, or modify existing tests to make broken production code pass**.
- Never use static/mock data in production handlers or repository implementations to bypass real PostgreSQL constraints.
- Every implementation change must pass `go vet ./...` and `go test -race ./...` (including unit tests and real PostgreSQL integration, concurrency, and idempotency tests).

# Car Service Scheduler

A concurrency-safe RESTful backend service in **Go 1.27+** and **PostgreSQL 16** for booking vehicle service appointments across workshops, service bays, and certified technicians.

## Key Capabilities

- **Resource-Constrained Booking:** Validates workshop operating hours in the workshop's IANA timezone, derives `customer_id` authoritatively from `vehicles.customer_id`, and allocates an active `ServiceBay` (`bay_type`) and active `Technician` (`skills`) for the entire half-open interval `[start_time, start_time + duration_minutes)`.
- **Zero Double-Booking Under Concurrency:** Enforces non-overlap directly in PostgreSQL using `btree_gist` exclusion constraints across bays, technicians, and vehicles (`appointments_no_bay_overlap`, `appointments_no_technician_overlap`, `appointments_no_vehicle_overlap`), paired with bounded `READ COMMITTED` retries (`MaxBookingAttempts = 3`) on bay/technician conflicts and deadlocks (`40P01`).
- **Idempotent Retries:** Supports `Idempotency-Key` with canonical SHA-256 `request_hash` verification, pre-allocation and post-allocation primary lookups (`200 OK` + `X-Idempotency-Replayed: true`), and `409 IDEMPOTENCY_KEY_MISMATCH` protection.
- **Observability & Privacy:** Emits structured JSON logs via `log/slog` (UUIDs only — zero raw customer PII or VINs), echoes `X-Request-ID`, and exposes `/health` and Prometheus text metrics at `/metrics`.

---

## Documentation

| Document | Purpose |
|---|---|
| [docs/SYSTEM_DESIGN.md](docs/SYSTEM_DESIGN.md) | Full architecture, ERD, concurrency & idempotency rules, security/multi-tenancy design, and future scaling plan |
| [docs/SYSTEM_DESIGN_BRIEF.html](docs/SYSTEM_DESIGN_BRIEF.html) | Self-contained 3-page executive design brief (HTML, print-ready) |
| [docs/SYSTEM_DESIGN_BRIEF.pdf](docs/SYSTEM_DESIGN_BRIEF.pdf) | Exported PDF version of the executive design brief |
| [api/openapi.yaml](api/openapi.yaml) | Authoritative OpenAPI 3.0.3 contract and canonical error codes |
| [AGENTS.md](AGENTS.md) | Repository architectural boundaries, constraints, and test-first guardrails |

---

## Architecture Overview

Built using **Pragmatic Hexagonal Architecture (Ports & Adapters) + DDD-lite**:

```text
cmd/server/                   # Composition root (pgxpool config, startup ping, graceful shutdown)
internal/domain/              # Pure Go entities, TimeSlot value object, typed domain errors
internal/service/             # Core booking use cases & outbound port interfaces (Clock, Repository)
internal/adapter/http/        # Resource-oriented HTTP handlers, DTOs, middleware, /health, /metrics
internal/adapter/postgres/    # pgx/v5 repository, tx allocation, SQLSTATE mapping, bounded retry
migrations/                   # PostgreSQL 16 schema (btree_gist) & deterministic seed data
scripts/                      # Executable cURL demonstration script
```

Dependency direction flows strictly inward: `internal/domain` and `internal/service` have zero HTTP or SQL driver imports.

---

## Quick Start

### Prerequisites

- **Docker & Docker Compose** (required for running the containerized stack and PostgreSQL integration tests)
- **Go 1.27+** and **GNU Make** (for running local builds and `go test -race`)

### 1. Run Full Stack via Docker Compose

```bash
make up
```

Wait until the API is healthy (`http://localhost:8080/health`), then run the end-to-end cURL demo:

```bash
./scripts/demo.sh
```

Stop containers when done:

```bash
make down
```

### 2. Run Locally & Execute Tests

Start PostgreSQL 16 (with clean schema + seed data) and verify constraints/seed counts:

```bash
make reset-db
make verify-db
```

Run static checks, unit tests, and the full race-enabled suite (including real PostgreSQL concurrency and idempotency tests). `make test` automatically initializes and targets an isolated `car_service_scheduler_test` database (`TEST_DATABASE_URL`), leaving application data in `car_service_scheduler` untouched:

```bash
make vet
make test-unit
make test
```

Run the API server directly on the host:

```bash
make run
```

---

## API Endpoints & Seed Reference

| Method | Path | Description |
|---|---|---|
| `POST` | `/api/v1/appointments` | Validate availability, allocate bay & technician, and confirm appointment |
| `GET` | `/api/v1/appointments` | List confirmed appointments (`workshop_id`, `vehicle_id`, `date`, `limit`, `offset`) |
| `GET` | `/api/v1/appointments/{id}` | Retrieve full appointment details |
| `GET` | `/health` | Check service and PostgreSQL connectivity (`200 ok` / `503 degraded`) |
| `GET` | `/metrics` | Prometheus text exposition metrics (`0.0.4`) |

### Seeded Master Data (`migrations/002_seed.sql`)

- **Workshops:**
  - London (`11111111-1111-1111-1111-111111111111`, `Europe/London`, `08:00–18:00`) — 2 active `STANDARD` bays, 1 active `EV` bay (+1 inactive), 1 active `HEAVY` bay, 3 active technicians (+1 inactive).
  - Manchester (`11111111-1111-1111-1111-111111111112`, `Europe/London`, `09:00–17:00`) — 1 active `STANDARD` bay, 1 active `EV` bay, 1 active technician (`GENERAL_MAINTENANCE` only; useful for testing `NO_QUALIFIED_TECHNICIAN`).
- **Vehicles:**
  - VW Golf: `22222222-2222-2222-2222-222222222222`
  - Tesla Model 3: `22222222-2222-2222-2222-222222222223`
  - BMW X5: `22222222-2222-2222-2222-222222222224`
- **Service Types:**
  - `OIL_CHANGE` (60m, `GENERAL_MAINTENANCE`, `STANDARD`): `33333333-3333-3333-3333-333333333333`
  - `EV_BATTERY_DIAG` (90m, `EV_CERTIFIED`, `EV`): `33333333-3333-3333-3333-333333333334`
  - `HEAVY_BRAKE_OVERHAUL` (120m, `BRAKES_SUSPENSION`, `HEAVY`): `33333333-3333-3333-3333-333333333335`

### Example Requests

Create an appointment (London workshop, Tesla Model 3, `EV_BATTERY_DIAG`):

```bash
curl -X POST http://localhost:8080/api/v1/appointments \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: booking-demo-001" \
  -d '{
    "workshop_id": "11111111-1111-1111-1111-111111111111",
    "vehicle_id": "22222222-2222-2222-2222-222222222223",
    "service_type_id": "33333333-3333-3333-3333-333333333334",
    "start_time": "2027-06-15T10:00:00Z"
  }'
```

List appointments by workshop and local date:

```bash
curl "http://localhost:8080/api/v1/appointments?workshop_id=11111111-1111-1111-1111-111111111111&date=2027-06-15&limit=20&offset=0"
```

---

## AI Collaboration Narrative

### Strategy for Guiding AI Tools

This project was built using a **Spec-First, Test-First, Human-Owned** workflow rather than open-ended code generation:

1. **Specification as Single Source of Truth:** [docs/SYSTEM_DESIGN.md](docs/SYSTEM_DESIGN.md) and [api/openapi.yaml](api/openapi.yaml) were authored and reviewed before writing any Go or SQL code. Ambiguous requirements (timezone handling, half-open slot boundaries, server-side `customer_id` derivation, no extra buffer padding, and upstream Gateway auth boundaries) were resolved explicitly in the spec first.
2. **Repository Guardrails (`AGENTS.md`):** Strict import rules, allowed libraries (`net/http`, `log/slog`, `pgx/v5`, `google/uuid`), concurrency/idempotency invariants, and PII-free logging constraints were codified in [AGENTS.md](AGENTS.md) so generated slices stayed structurally consistent.
3. **Test-First Vertical Slices:** Compiling stubs were committed first, followed by locked unit, HTTP contract, retry, and real PostgreSQL concurrency test suites (verified RED before implementation). Production code was then implemented in three small slices (`domain + service` → `postgres` → `http`), with test files kept untouched.

### Verification, Refactoring & Issues Caught

Every slice underwent `go vet`, `go test -race`, line-by-line `git diff` review, and an independent clean-context adversarial audit against the spec. Concrete improvements made during review:

- **Contract & Concurrency Alignment:** Caught and fixed a missing `BOOKING_BUSY` enum entry in `api/openapi.yaml`, tightened post-allocation primary idempotency rechecks so concurrent same-key requests racing on the final available bay replay `200 OK` instead of returning `409`, and added `40P01` deadlock retry coverage.
- **HTTP Adapter Decomposition:** Refactored an initial 480-line monolithic `handler.go` into resource-oriented files (`router.go`, `appointment_handler.go`, `appointment_dto.go`, `response.go`) so future resource endpoints scale without handler bloat.
- **Adversarial Audit Hardening:** An independent audit of the completed codebase caught and resolved several subtle production defects:
  - Fixed unbounded Prometheus metric cardinality and potential raw path leakage by mapping unmatched 404/405 routes to a fixed `"unmatched"` label and replacing `%q` with strict Prometheus `0.0.4` label escaping.
  - Switched HTTP response timestamp formatting from `RFC3339` to `RFC3339Nano` and scanned `start_time`/`end_time` from `INSERT ... RETURNING` so sub-second intervals do not truncate across back-to-back bookings.
  - Wrapped `Repository.List` (`COUNT(*)` + paginated `SELECT`) in a read-only `REPEATABLE READ` transaction to eliminate pagination count drift under concurrent writes.
  - Added explicit `pgxpool` connection bounds, startup database `Ping`, `run()` cleanup handling, per-request `context.WithTimeout` deadlines on all appointment handlers, `X-Request-ID` control-character sanitization, and TCP-checked `pg_isready` in Docker health checks.
  - Serialized concurrent same-key booking transactions with `pg_advisory_xact_lock` and pre-allocation key checks, isolated integration tests onto `car_service_scheduler_test` with a `_test` safety guard, and added direct database-level tests covering all three `btree_gist` exclusion constraints.
  - Replaced `r.URL.Query()` with strict `url.ParseQuery` and duplicate-parameter rejection, normalized non-standard HTTP methods to `method="OTHER"` in metrics, and added `X-Content-Type-Options: nosniff` / `Cache-Control: no-store` response headers.
  - Upgraded `domain.NewID()` from random UUIDv4 (`uuid.New()`) to time-ordered UUIDv7 (`uuid.NewV7()`) to improve PostgreSQL B-tree primary-key index locality and reduce page fragmentation.

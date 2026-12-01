# System Design Document — The Unified Service Scheduler

**Domain:** Vehicle Ownership & Workshop Service Scheduling  
**Service Layer:** Backend REST API (Go + PostgreSQL)  
**Architecture Style:** Pragmatic Hexagonal Architecture (Ports & Adapters) + DDD-lite  

---

## 1. Overview

This service replaces manual dealership workshop booking workflows with a strongly consistent, concurrency-safe RESTful backend for scheduling vehicle service appointments.

The service delivers three core capabilities:

1. **Resource-Constrained Booking:** Accepts a booking request identifying a `workshop_id`, `vehicle_id`, `service_type_id`, and desired `start_time`.
2. **Real-Time Availability Check:** Validates business-hour constraints and checks real-time availability of both a qualified `ServiceBay` and a qualified `Technician` across the entire service duration inside the booking transaction.
3. **Confirmed Appointment Record:** Atomically persists a `CONFIRMED` `Appointment` linking the derived `Customer`, `Vehicle`, `Workshop`, `ServiceBay`, and `Technician`, while strictly preventing double-booking under concurrent load.

---

## 2. Assumptions & Scope Boundaries

To keep scheduling behavior unambiguous, predictable, and verifiable, the service establishes the following domain assumptions and scope boundaries:

### Domain Assumptions
- **Workshop Modeling (`workshop_id`):** Physical service locations are modeled as `Workshop` entities (`workshop_id`). This maps directly to a dealership's service center and naturally supports multi-workshop dealership groups without schema changes.
- **Server-Side Customer Derivation:** `POST /api/v1/appointments` does **not** accept `customer_id` in the request payload. The service derives `customer_id` authoritatively from `vehicles.customer_id` in PostgreSQL to eliminate client-side spoofing or customer/vehicle mismatches.
- **Operating Hours & Timezone:**
  - Each `Workshop` defines an IANA `timezone` (e.g., `Europe/London`, `Asia/Ho_Chi_Minh`) and daily `open_time` / `close_time` (`TIME`).
  - `start_time` must be strictly in the future relative to an injectable `Clock` (`start_time > clock.Now()`).
  - The full interval `[start_time, end_time]` converted into `workshop.timezone` must fall within `[open_time, close_time]` on a **single local calendar day** (overnight appointments are out of scope).
- **Service Duration & Half-Open Intervals:**
  - `end_time = start_time + service_type.duration_minutes`. No extra buffer minutes are added.
  - Intervals are modeled as half-open ranges `[start_time, end_time)`. Back-to-back bookings (e.g., `09:00–10:00` and `10:00–11:00`) are valid and do not overlap.
- **Resource Qualification & Active State:**
  - A `ServiceBay` is eligible only if `is_active = true` and `bay_type = service_type.required_bay_type`.
  - A `Technician` is eligible only if `is_active = true` and `skills @> ARRAY[service_type.required_skill]`.
- **Deterministic Load-Balanced Assignment:**
  - When multiple eligible bays or technicians are free for `[start_time, end_time)`, the scheduler selects the resource with the **fewest `CONFIRMED` appointments on that workshop local calendar day**, breaking ties by `id ASC`. This distributes workload predictably and makes concurrency/assignment behavior deterministic to test.
- **Appointment Lifecycle:** Bookings created through `POST /api/v1/appointments` are immediately persisted with `status = 'CONFIRMED'`.

### Explicit Non-Goals (Intentional Scope Cuts)
- **Authentication / Authorization Code:** Assumed handled upstream by an API Gateway / OIDC Identity Provider (see Section 7 for the full production design).
- **Standalone `/availability` Search & `/cancel` Endpoints:** Real-time availability checking is performed atomically inside `POST /api/v1/appointments`. Keeping the API surface to 5 focused endpoints (`POST /api/v1/appointments`, `GET /api/v1/appointments/{id}`, `GET /api/v1/appointments`, `GET /health`, `GET /metrics`) maximizes depth on transactional correctness and concurrency testing.
- **Master-Data CRUD:** Workshops, customers, vehicles, service types, service bays, and technicians are seeded via SQL migrations so local environments are ready to run and test immediately.
- **Frontend UI & Heavy Local Infra:** No frontend app and no local Kafka/Redis/Prometheus/Grafana containers in `docker-compose.yml`; only the Go API and PostgreSQL 16 are required to run and verify everything cleanly.

---

## 3. Architecture & Component Responsibilities

### High-Level Architecture Diagram

```mermaid
flowchart LR
    Client["Client Stub\n(OpenAPI / cURL / Test Harness)"] -->|"HTTP/REST + Idempotency-Key"| MW["HTTP Middleware\n(RequestID, Slog, Metrics, Recovery,\nAuthN/AuthZ Plug-in in Prod)"]
    MW --> Handler["Inbound HTTP Adapter\n(Validation, DTO Mapping,\nError Mapping)"]
    Handler --> Service["Application Core\n(Scheduler Service + Port Interfaces)"]
    Service --> Domain["Domain Layer\n(Entities, TimeSlot Value Object,\nDomain Errors)"]
    Repo["Outbound PostgreSQL Adapter\n(Tx, Resource Query, Bounded Retry)"] -.->|"implements Ports"| Service
    Repo --> Domain
    Repo --> DB[("PostgreSQL 16\n(btree_gist Exclusion Constraints)")]
    MW -.->|"/health, /metrics"| Obs["Observability\n(JSON Logs, Prometheus Metrics)"]
```

### Component Roles

| Component / Package | Layer | Responsibility |
|---|---|---|
| `cmd/server` | Composition Root | Loads configuration, initializes `pgxpool`, wires domain `Clock`, PostgreSQL adapter, core `SchedulerService`, HTTP router/middleware, and graceful shutdown. |
| `internal/domain` | Domain (Pure Go) | Defines core entities (`Workshop`, `Customer`, `Vehicle`, `ServiceType`, `ServiceBay`, `Technician`, `Appointment`), the `TimeSlot` value object (business-hours and future-time invariants), and sentinel/typed domain errors. **Zero external dependencies.** |
| `internal/service` | Application Core | Defines outbound port interfaces (`AppointmentRepository`, `Clock`) and orchestrates `BookAppointment`, `GetAppointment`, and `ListAppointments` using domain rules. Handles request hashing and idempotency lookups before allocation and after conflicts. **Zero HTTP or SQL imports.** |
| `internal/adapter/http` | Inbound Adapter | Parses JSON/query/path params, validates request shapes, invokes core service use cases, maps domain errors to HTTP status codes, and exposes `/health` and `/metrics` alongside structured `slog` middleware. |
| `internal/adapter/postgres` | Outbound Adapter | Implements repository ports using `pgx/v5`. Selects resources and inserts appointments within a transaction, retries eligible transaction failures, and looks up committed appointments by key on the primary. |
| `PostgreSQL 16` | Persistent Store | Stores relational state and enforces absolute cross-replica non-overlap invariants via `btree_gist` exclusion constraints and partial unique indexes. |

### Architectural Rationale & Trade-Offs
- **Why Pragmatic Hexagonal + DDD-lite?**
  - **Testability:** Core booking logic (`internal/service` + `internal/domain`) is isolated from `net/http` and `pgx`, enabling fast unit tests with in-memory port stubs while keeping real PostgreSQL integration/concurrency tests cleanly scoped to `internal/adapter/postgres`.
  - **Extensibility:** Adding an Outbox event publisher, Redis cache, or gRPC transport only requires new adapters without modifying domain logic.
  - **AI Guardrails:** Enforcing dependency boundaries (core never imports HTTP or SQL packages) keeps generated code clean and prevents business rules from leaking into handlers or SQL strings.
- **Why PostgreSQL Exclusion Constraints?**
  - A PostgreSQL `SELECT ... FOR UPDATE` on a workshop row coordinates API instances that share the database. If every booking locks that row, bookings at the same workshop run one at a time, even when they use different resources.
  - Exclusion constraints enforce the overlap rules per bay, technician, and vehicle. Bookings with no overlapping use of those resources can proceed concurrently.

---

## 4. Data Model & Concurrency Design

### Entity-Relationship Diagram

```mermaid
erDiagram
    workshops ||--o{ service_bays : "has"
    workshops ||--o{ technicians : "employs"
    workshops ||--o{ appointments : "hosts"
    customers ||--o{ vehicles : "owns"
    customers ||--o{ appointments : "books"
    vehicles ||--o{ appointments : "serviced_in"
    service_types ||--o{ appointments : "defines"
    service_bays ||--o{ appointments : "allocated_to"
    technicians ||--o{ appointments : "assigned_to"

    workshops {
        uuid id PK
        text name
        text timezone
        time open_time
        time close_time
        timestamptz created_at
    }
    customers {
        uuid id PK
        text name
        text email
        text phone
        timestamptz created_at
    }
    vehicles {
        uuid id PK
        uuid customer_id FK
        text vin UK
        text make
        text model
        int year
        timestamptz created_at
    }
    service_types {
        uuid id PK
        text code UK
        text name
        int duration_minutes
        text required_skill
        text required_bay_type
        timestamptz created_at
    }
    service_bays {
        uuid id PK
        uuid workshop_id FK
        text code
        text bay_type
        boolean is_active
        timestamptz created_at
    }
    technicians {
        uuid id PK
        uuid workshop_id FK
        text name
        text_array skills
        boolean is_active
        timestamptz created_at
    }
    appointments {
        uuid id PK
        uuid workshop_id FK
        uuid customer_id FK
        uuid vehicle_id FK
        uuid service_type_id FK
        uuid service_bay_id FK
        uuid technician_id FK
        timestamptz start_time
        timestamptz end_time
        tstzrange time_range
        text status
        text idempotency_key
        text request_hash
        timestamptz created_at
        timestamptz updated_at
    }
```

### Key Schema Highlights
- `Primary Key IDs (UUIDv7)`: Application-generated primary keys use time-ordered UUIDv7 (`domain.NewID()`) for PostgreSQL B-tree index locality and reduced page splits compared to random UUIDv4.
- `service_bays`: `UNIQUE (workshop_id, code)` prevents duplicate bay codes inside a workshop.
- `technicians`: GIN index on `skills` (`TEXT[]`) accelerates qualification filtering (`skills @> ARRAY[$required_skill]`).
- `appointments`:
  - `time_range TSTZRANGE GENERATED ALWAYS AS (tstzrange(start_time, end_time, '[)')) STORED` ensures the half-open interval can never drift from `start_time` / `end_time`.
  - Supporting indexes on `(workshop_id, start_time)` and `(vehicle_id, start_time)` for list filtering and daily load counts.

### Booking Concurrency and Idempotency

Concurrent requests can select the same resources before either commits. PostgreSQL enforces the overlap rules when a booking is written.

1. **PostgreSQL Exclusion Constraints**
   - `appointments_no_bay_overlap`: `EXCLUDE USING gist (service_bay_id WITH =, time_range WITH &&) WHERE (status = 'CONFIRMED')`
   - `appointments_no_technician_overlap`: `EXCLUDE USING gist (technician_id WITH =, time_range WITH &&) WHERE (status = 'CONFIRMED')`
   - `appointments_no_vehicle_overlap`: `EXCLUDE USING gist (vehicle_id WITH =, time_range WITH &&) WHERE (status = 'CONFIRMED')`

2. **Transactional Selection and Bounded Retry**
   - In each `READ COMMITTED` transaction, select an eligible bay and technician at the requested workshop who are free for `[start_time, end_time)`. Order each search by the daily confirmed appointment count, then by `id`. Insert the booking and return it after commit.
   - On `23P01` from the bay or technician exclusion constraint, or on deadlock `40P01`, roll back and repeat resource selection and insertion in a new transaction. Allow **three attempts total**, including the initial attempt.
   - When the query finds no eligible free bay or technician, or `23P01` names the vehicle constraint, end allocation and map to `409` after any idempotency recheck. Use `NO_AVAILABLE_BAY`, `NO_QUALIFIED_TECHNICIAN`, or `VEHICLE_CONFLICT` as appropriate.
   - When the third attempt ends with a retryable database error, map the result to `503 BOOKING_BUSY` after any idempotency recheck.

3. **Idempotency-Key Replay**
   - `appointments` has a partial unique index: `CREATE UNIQUE INDEX uq_appointments_idempotency_key ON appointments (idempotency_key) WHERE idempotency_key IS NOT NULL`.
   - When `Idempotency-Key` is provided, compute `request_hash = SHA256(workshop_id + "|" + vehicle_id + "|" + service_type_id + "|" + start_time.UTC().Format(time.RFC3339Nano))` and look up the key on the primary before validating a new booking or selecting resources.
   - When a key is found, return `200 OK` with the existing `AppointmentDetail` and `X-Idempotency-Replayed: true` if the hash matches. A different hash returns `409 IDEMPOTENCY_KEY_MISMATCH`.
   - If the initial lookup misses, attempt the booking. Inside `AllocateAndCreate` (when `Idempotency-Key` is provided), immediately after `BEGIN READ COMMITTED` and **before** selecting a service bay or technician, acquire a transaction-scoped per-key lock via `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))` and recheck `appointments` for `idempotency_key`. This serializes concurrent same-key retries cleanly without blocking distinct keys and short-circuits immediately to primary replay/mismatch if an earlier holder committed.
   - For a request with a key, look up the key again on the primary after the allocation transaction closes if it ended with `23505` on `uq_appointments_idempotency_key` (or pre-allocation lock-protected `ErrIdempotencyKeyDuplicate`), a bay, technician, or vehicle conflict, or retry exhaustion. A matching record may have committed since the first lookup, including when allocation ended before `INSERT`.
   - Apply the same hash comparison to a record found in the second lookup. If the key is still absent, return the original booking conflict or `BOOKING_BUSY`. A key-specific `23505` with no stored record maps to `500 INTERNAL_ERROR`.

Verify replay with two same-key requests where the second request initially finds no key, the first request commits, and the second request then finds the slot full. Expect `201` and `200` with the same appointment ID and exactly one stored appointment. Verify that a deadlock retries in a fresh transaction and that three retryable failures return `503 BOOKING_BUSY` when no committed record can be replayed.

---

## 5. Data Flow (Booking Sequence)

```mermaid
sequenceDiagram
    autonumber
    participant C as Client Stub
    participant H as HTTP Adapter
    participant S as Scheduler Service
    participant R as Postgres Adapter
    participant DB as PostgreSQL 16

    C->>H: POST /api/v1/appointments (optional Idempotency-Key)
    H->>H: Validate JSON and UUID/RFC3339 syntax
    H->>S: BookAppointment(ctx, cmd)
    opt Idempotency-Key present
        S->>S: Compute canonical request hash
        S->>R: FindByIdempotencyKey(key)
        R->>DB: Look up the key on the primary
        R-->>S: Existing appointment or no row
    end
    alt Key found
        S-->>H: 200 replay if hash matches, otherwise 409 key mismatch
    else Key absent or no row
        S->>R: LoadBookingContext(workshop_id, vehicle_id, service_type_id)
        R->>DB: Fetch Workshop, Vehicle with customer_id, and ServiceType
        R-->>S: Booking context or missing entity
        S->>S: Validate context and time slot
        alt Missing entity or invalid time slot
            S-->>H: 404 or 422
        else Valid booking
            S->>R: AllocateAndCreate(workshop, vehicle, serviceType, slot, key, hash)
            loop Up to 3 attempts, repeat only on retryable transaction error
                R->>DB: BEGIN READ COMMITTED
                opt Idempotency-Key present
                    R->>DB: pg_advisory_xact_lock(key) + check idempotency_key exists
                end
                R->>DB: Find free bay and qualified technician for the entire time slot
                opt Eligible pair found
                    R->>DB: INSERT INTO appointments
                end
                alt Booking succeeds
                    R->>DB: COMMIT
                else No eligible pair or transaction error
                    R->>DB: ROLLBACK
                end
            end
            R-->>S: Committed appointment or final allocation outcome
            opt Key present and outcome is booking conflict, duplicate key, or retry exhaustion
                S->>R: FindByIdempotencyKey(key)
                R->>DB: Recheck the key on the primary after the transaction closes
                R-->>S: Existing appointment or no row
                S->>S: Apply replay rules if the key exists
            end
            S-->>H: Final outcome
        end
    end
    H-->>C: HTTP response with X-Request-ID
```

### API Error Mapping Summary

| Error Code | HTTP Status | Condition |
|---|---|---|
| `VALIDATION_ERROR` | `400 Bad Request` | Malformed JSON, unknown fields, missing required fields, invalid UUID/date/time format, or invalid pagination params. |
| `NOT_FOUND` | `404 Not Found` | `workshop_id`, `vehicle_id`, `service_type_id`, or `appointment_id` does not exist. |
| `NO_AVAILABLE_BAY` | `409 Conflict` | No active `ServiceBay` of `required_bay_type` is free for the entire `[start_time, end_time)` window. |
| `NO_QUALIFIED_TECHNICIAN` | `409 Conflict` | No active `Technician` with `required_skill` is free for the entire `[start_time, end_time)` window. |
| `VEHICLE_CONFLICT` | `409 Conflict` | The vehicle already has a `CONFIRMED` appointment overlapping `[start_time, end_time)`. |
| `IDEMPOTENCY_KEY_MISMATCH` | `409 Conflict` | `Idempotency-Key` was previously used with a different request payload. |
| `START_TIME_IN_PAST` | `422 Unprocessable Entity` | `start_time <= now`. |
| `OUTSIDE_BUSINESS_HOURS` | `422 Unprocessable Entity` | `[start_time, end_time]` falls outside the workshop's `open_time`–`close_time` in `workshop.timezone` or spans multiple local days. |
| `INTERNAL_ERROR` | `500 Internal Server Error` | Unexpected infrastructure or database failure. |
| `BOOKING_BUSY` | `503 Service Unavailable` | Three allocation attempts ended with retryable transaction errors and no committed appointment was found for replay. |

---

## 6. Technology Choices & Justifications

| Technology | Choice | Justification |
|---|---|---|
| **Language** | Go 1.27+ | Strong static typing, fast compilation, lightweight goroutines for true concurrent booking stress tests (`go test -race`), and first-class standard library support. |
| **HTTP Router & Logging** | `net/http` (stdlib) + `log/slog` | Go 1.22+ method/path routing (`POST /api/v1/appointments`, `GET /api/v1/appointments/{id}`) removes third-party router bloat; `log/slog` delivers zero-dependency structured JSON logs. |
| **PostgreSQL Driver** | `github.com/jackc/pgx/v5` | High-performance native PostgreSQL driver, `pgxpool` connection pooling, clean access to `pgconn.PgError` SQLSTATE codes (`23P01`, `23505`, `40P01`), and zero ORM magic hiding transaction boundaries. |
| **Database** | PostgreSQL 16 (`btree_gist` + `TSTZRANGE`) | Enforces non-overlapping intervals across Bay, Technician, and Vehicle directly in the storage engine, eliminating TOCTOU race conditions even across multiple API replicas. |
| **API Contract** | OpenAPI 3.0.3 (`api/openapi.yaml`) | Language-agnostic Single Source of Truth serving as the client stub contract alongside `scripts/demo.sh`. |
| **Local Runtime** | Docker Compose + Makefile | Single-command reproducibility (`make up`, `make test`) across local development and CI environments without host dependency drift. |

---

## 7. Security, AuthN/AuthZ & Multi-Tenancy (Production Design)

Authentication is intentionally handled outside this service (see Section 2) so local workflows and automated tests stay friction-free, while the production security architecture integrates cleanly at the Hexagonal boundary:

1. **Upstream AuthN & Perimeter Protection:**
   - An **API Gateway** terminates TLS, enforces IP/client rate limiting, and validates OIDC/OAuth2 JWTs against the Identity Provider's JWKS endpoint.
   - Verified identity claims (`sub`, `role`, `workshop_ids`, `customer_id`, `scopes`) are forwarded to the Scheduler Service over **mTLS** via signed internal headers or internal JWT assertions.
2. **RBAC / ABAC & Multi-Tenant Isolation:**
   - `CUSTOMER`: Permitted to create/view appointments **only for vehicles they own** (`vehicle.customer_id == actor.customer_id`), preventing **IDOR** (Insecure Direct Object Reference).
   - `SERVICE_ADVISOR` / `WORKSHOP_ADMIN`: Scoped strictly to their assigned `workshop_id` list, guaranteeing **multi-tenant isolation** across dealerships.
   - `B2B_PARTNER` (DMS integrations): Authorized via OAuth2 Client Credentials with explicit scopes (`appointments:write`, `appointments:read`) and tenant binding.
3. **Middleware Plug-In Point:**
   - The inbound HTTP chain is structured as `RequestID -> StructuredLogging & Metrics -> Recovery -> [AuthN/AuthZ Middleware in Prod] -> Handler`. Adding `AuthMiddleware` injects an `Actor` into `context.Context` without touching `internal/domain` or `internal/service` business logic.
4. **Security-by-Design Active in Current Implementation:**
   - **No Raw PII in Logs:** Structured JSON logs emit UUIDs only (`request_id`, `workshop_id`, `vehicle_id`, `customer_id`, `appointment_id`) and never log customer names, emails, phone numbers, or raw VINs (GDPR-aligned).
   - **Authoritative Ownership Derivation:** `customer_id` is always resolved from `vehicles.customer_id` on the server rather than trusted from client input.

---

## 8. Observability Strategy

### Implemented in This Service
- **Structured JSON Logging (`log/slog`):** Every HTTP request emits a single structured JSON log line containing `request_id`, `method`, `path`, `status`, `latency_ms`, `workshop_id`, `appointment_id`, and `outcome` (e.g., `confirmed`, `conflict`, `replayed`, `validation_error`). Correlation `X-Request-ID` is accepted from callers or generated per request and echoed in response headers.
- **Health Check (`GET /health`):** Executes a bounded-timeout `Ping` against `pgxpool`, returning `200 OK` (`{"status":"ok","database":"up"}`) when healthy and `503 Service Unavailable` (`{"status":"degraded","database":"down"}`) when PostgreSQL is unreachable.
- **Prometheus Metrics (`GET /metrics`):** Exposes Prometheus text format (`0.0.4`) counters and histograms tracking:
  - `http_requests_total{method,path,status}`
  - `http_request_duration_seconds{method,path}`
  - `appointments_booking_outcomes_total{outcome}` (`confirmed`, `replayed`, `no_available_bay`, `no_qualified_technician`, `vehicle_conflict`, `idempotency_mismatch`, `start_time_in_past`, `outside_business_hours`, `booking_busy`, `validation_error`, `not_found`, `internal_error`)

### Production Extension
- **Distributed Tracing:** Instrument HTTP middleware and `pgx` tracer hooks with **OpenTelemetry** (`otelhttp` + `otelpgx`), exporting spans via OTLP to Grafana Tempo or Jaeger with `trace_id` correlated into `slog` records.
- **SLOs & Alerting:** Scrape `/metrics` via Prometheus + Grafana dashboards with SLO alerts (e.g., 5xx error rate > 1% over 5 minutes, booking `p99` latency > 300ms, or sudden spikes in `no_available_bay` conflicts).

---

## 9. Future Evolution (Scalability, Reliability & Maintainability)

- **Asynchronous Notifications via Transactional Outbox:**
  - When SMS/email confirmation or DMS synchronization is added, insert an event row into an `outbox_events` table **within the same PostgreSQL transaction** as the `appointments` insert. A background relay worker publishes events to Kafka/SQS with at-least-once delivery—preventing dual-write inconsistencies without 2PC.
- **Read Scaling for Future Availability Search:**
  - Because `POST /appointments` is write-heavy and consistency-critical while a future `GET /availability` search typically sees 20–50x higher read traffic, read queries can route to PostgreSQL Read Replicas fronted by a short-TTL Redis cache keyed by `workshop_id:date` and invalidated via outbox events on booking.
- **Stateless Horizontal Scaling & Operational Resilience:**
  - All concurrency coordination lives in PostgreSQL (`btree_gist` + `uq_appointments_idempotency_key`), allowing multiple stateless Go API instances behind a load balancer.
  - Configured with bounded `pgxpool` sizes, per-request `context.WithTimeout` deadlines, and graceful HTTP server shutdown on `SIGTERM`/`SIGINT`.
- **Modular Monolith Evolution:**
  - As adjacent dealership domains (Inventory, Sales Leads, Document Management) grow, each bounded context can evolve independently behind explicit port contracts or extract cleanly into dedicated services.

---

## 10. GenAI-Assisted Design Workflow

This project uses a **Spec-First, Test-First** engineering workflow with AI coding tools acting as an implementation and design-review collaborator under explicit human ownership:

1. **Design Exploration & Trade-Off Analysis:**
   - GenAI was used to compare architectural patterns (Full Tactical DDD vs. Pragmatic Hexagonal + DDD-lite vs. Classic Layered) and concurrency mechanisms (application-level locks / `SELECT ... FOR UPDATE` vs. PostgreSQL `btree_gist` exclusion constraints).
   - **Engineering Decisions:** Kept concurrency enforcement in PostgreSQL `btree_gist` constraints with bounded transaction retries rather than locking an entire workshop row, standardized on `workshop_id` as the tenant unit, derived `customer_id` server-side from `vehicles`, kept service intervals as exact half-open ranges without extra buffer padding, and kept the HTTP surface focused on 5 endpoints with AuthN/AuthZ delegated to an upstream API Gateway.
2. **Contract-Driven Guardrails:**
   - Before generating any application code, `docs/SYSTEM_DESIGN.md` and `api/openapi.yaml` are locked as the **Single Source of Truth**.
   - Subsequent implementation proceeds in small, test-first vertical slices governed by repository rules (`AGENTS.md`), race-checked integration tests (`go test -race`), line-by-line `git diff` review, and an adversarial design/code audit.

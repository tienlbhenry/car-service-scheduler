-- Schema initialization for Car Service Scheduler
-- Requires PostgreSQL 16+ with btree_gist for multi-resource exclusion constraints.

CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE IF NOT EXISTS workshops (
    id         UUID PRIMARY KEY,
    name       TEXT NOT NULL,
    timezone   TEXT NOT NULL,
    open_time  TIME NOT NULL,
    close_time TIME NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT workshops_close_after_open CHECK (close_time > open_time)
);

CREATE TABLE IF NOT EXISTS customers (
    id         UUID PRIMARY KEY,
    name       TEXT NOT NULL,
    email      TEXT NOT NULL UNIQUE,
    phone      TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS vehicles (
    id          UUID PRIMARY KEY,
    customer_id UUID NOT NULL REFERENCES customers (id),
    vin         TEXT NOT NULL UNIQUE,
    make        TEXT NOT NULL,
    model       TEXT NOT NULL,
    year        INTEGER NOT NULL CHECK (year >= 1900 AND year <= 2100),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_vehicles_customer_id
    ON vehicles (customer_id);

CREATE TABLE IF NOT EXISTS service_types (
    id                UUID PRIMARY KEY,
    code              TEXT NOT NULL UNIQUE,
    name              TEXT NOT NULL,
    duration_minutes  INTEGER NOT NULL CHECK (duration_minutes > 0),
    required_skill    TEXT NOT NULL,
    required_bay_type TEXT NOT NULL CHECK (required_bay_type IN ('STANDARD', 'EV', 'HEAVY')),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS service_bays (
    id          UUID PRIMARY KEY,
    workshop_id UUID NOT NULL REFERENCES workshops (id),
    code        TEXT NOT NULL,
    bay_type    TEXT NOT NULL CHECK (bay_type IN ('STANDARD', 'EV', 'HEAVY')),
    is_active   BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_service_bays_workshop_code UNIQUE (workshop_id, code)
);

CREATE INDEX IF NOT EXISTS idx_service_bays_workshop_type_active
    ON service_bays (workshop_id, bay_type)
    WHERE is_active = TRUE;

CREATE TABLE IF NOT EXISTS technicians (
    id          UUID PRIMARY KEY,
    workshop_id UUID NOT NULL REFERENCES workshops (id),
    name        TEXT NOT NULL,
    skills      TEXT[] NOT NULL CHECK (cardinality(skills) > 0),
    is_active   BOOLEAN NOT NULL DEFAULT TRUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_technicians_workshop_active
    ON technicians (workshop_id)
    WHERE is_active = TRUE;

CREATE INDEX IF NOT EXISTS idx_technicians_skills
    ON technicians USING GIN (skills);

CREATE TABLE IF NOT EXISTS appointments (
    id              UUID PRIMARY KEY,
    workshop_id     UUID NOT NULL REFERENCES workshops (id),
    customer_id     UUID NOT NULL REFERENCES customers (id),
    vehicle_id      UUID NOT NULL REFERENCES vehicles (id),
    service_type_id UUID NOT NULL REFERENCES service_types (id),
    service_bay_id  UUID NOT NULL REFERENCES service_bays (id),
    technician_id   UUID NOT NULL REFERENCES technicians (id),
    start_time      TIMESTAMPTZ NOT NULL,
    end_time        TIMESTAMPTZ NOT NULL,
    time_range      TSTZRANGE GENERATED ALWAYS AS (tstzrange(start_time, end_time, '[)')) STORED,
    status          TEXT NOT NULL DEFAULT 'CONFIRMED' CHECK (status IN ('CONFIRMED')),
    idempotency_key TEXT,
    request_hash    TEXT,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT appointments_end_after_start CHECK (end_time > start_time),
    CONSTRAINT appointments_idempotency_pair CHECK (
        (idempotency_key IS NULL AND request_hash IS NULL)
        OR (idempotency_key IS NOT NULL AND request_hash IS NOT NULL)
    ),
    CONSTRAINT appointments_no_bay_overlap
        EXCLUDE USING gist (service_bay_id WITH =, time_range WITH &&)
        WHERE (status = 'CONFIRMED'),
    CONSTRAINT appointments_no_technician_overlap
        EXCLUDE USING gist (technician_id WITH =, time_range WITH &&)
        WHERE (status = 'CONFIRMED'),
    CONSTRAINT appointments_no_vehicle_overlap
        EXCLUDE USING gist (vehicle_id WITH =, time_range WITH &&)
        WHERE (status = 'CONFIRMED')
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_appointments_idempotency_key
    ON appointments (idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_appointments_workshop_start
    ON appointments (workshop_id, start_time);

CREATE INDEX IF NOT EXISTS idx_appointments_vehicle_start
    ON appointments (vehicle_id, start_time);

CREATE INDEX IF NOT EXISTS idx_appointments_bay_confirmed
    ON appointments (service_bay_id, start_time)
    WHERE status = 'CONFIRMED';

CREATE INDEX IF NOT EXISTS idx_appointments_tech_confirmed
    ON appointments (technician_id, start_time)
    WHERE status = 'CONFIRMED';

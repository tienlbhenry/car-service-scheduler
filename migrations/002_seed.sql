-- Deterministic idempotent seed data for local development and integration testing

INSERT INTO workshops (id, name, timezone, open_time, close_time) VALUES
    ('11111111-1111-1111-1111-111111111111', 'London Central Service Workshop', 'Europe/London', '08:00:00', '18:00:00'),
    ('11111111-1111-1111-1111-111111111112', 'Manchester North Service Workshop', 'Europe/London', '09:00:00', '17:00:00')
ON CONFLICT (id) DO NOTHING;

INSERT INTO customers (id, name, email, phone) VALUES
    ('aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa1', 'Alice Bennett', 'alice.bennett@example.com', '+44-20-7946-0101'),
    ('aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa2', 'Marcus Vance', 'marcus.vance@example.com', '+44-20-7946-0102'),
    ('aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa3', 'Claire Hughes', 'claire.hughes@example.com', '+44-161-496-0103')
ON CONFLICT (id) DO NOTHING;

INSERT INTO vehicles (id, customer_id, vin, make, model, year) VALUES
    ('22222222-2222-2222-2222-222222222222', 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa1', '1HGBH41JXMN109186', 'Volkswagen', 'Golf', 2023),
    ('22222222-2222-2222-2222-222222222223', 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa1', '5YJ3E1EA7PF123456', 'Tesla', 'Model 3', 2024),
    ('22222222-2222-2222-2222-222222222224', 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa2', 'WBAPH5C55BA123789', 'BMW', 'X5', 2022),
    ('22222222-2222-2222-2222-222222222225', 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa3', 'SALVA2BG8JH987654', 'Land Rover', 'Discovery', 2023)
ON CONFLICT (id) DO NOTHING;

INSERT INTO service_types (id, code, name, duration_minutes, required_skill, required_bay_type) VALUES
    ('33333333-3333-3333-3333-333333333333', 'OIL_CHANGE', 'Routine Oil & Filter Service', 60, 'GENERAL_MAINTENANCE', 'STANDARD'),
    ('33333333-3333-3333-3333-333333333334', 'EV_BATTERY_DIAG', 'EV High-Voltage Battery Diagnostics', 90, 'EV_CERTIFIED', 'EV'),
    ('33333333-3333-3333-3333-333333333335', 'HEAVY_BRAKE_OVERHAUL', 'Heavy-Duty Brake & Suspension Overhaul', 120, 'BRAKES_SUSPENSION', 'HEAVY')
ON CONFLICT (id) DO NOTHING;

INSERT INTO service_bays (id, workshop_id, code, bay_type, is_active) VALUES
    ('44444444-4444-4444-4444-444444444441', '11111111-1111-1111-1111-111111111111', 'BAY-STD-1', 'STANDARD', TRUE),
    ('44444444-4444-4444-4444-444444444442', '11111111-1111-1111-1111-111111111111', 'BAY-STD-2', 'STANDARD', TRUE),
    ('44444444-4444-4444-4444-444444444443', '11111111-1111-1111-1111-111111111111', 'BAY-EV-1', 'EV', TRUE),
    ('44444444-4444-4444-4444-444444444444', '11111111-1111-1111-1111-111111111111', 'BAY-HVY-1', 'HEAVY', TRUE),
    ('44444444-4444-4444-4444-444444444445', '11111111-1111-1111-1111-111111111111', 'BAY-EV-MAINT', 'EV', FALSE),
    ('44444444-4444-4444-4444-444444444446', '11111111-1111-1111-1111-111111111112', 'MCR-STD-1', 'STANDARD', TRUE),
    ('44444444-4444-4444-4444-444444444447', '11111111-1111-1111-1111-111111111112', 'MCR-EV-1', 'EV', TRUE)
ON CONFLICT (id) DO NOTHING;

INSERT INTO technicians (id, workshop_id, name, skills, is_active) VALUES
    ('55555555-5555-5555-5555-555555555551', '11111111-1111-1111-1111-111111111111', 'Daniel Mercer', ARRAY['GENERAL_MAINTENANCE', 'BRAKES_SUSPENSION'], TRUE),
    ('55555555-5555-5555-5555-555555555552', '11111111-1111-1111-1111-111111111111', 'Priya Patel', ARRAY['GENERAL_MAINTENANCE', 'EV_CERTIFIED'], TRUE),
    ('55555555-5555-5555-5555-555555555553', '11111111-1111-1111-1111-111111111111', 'Liam O''Connor', ARRAY['EV_CERTIFIED', 'BRAKES_SUSPENSION'], TRUE),
    ('55555555-5555-5555-5555-555555555554', '11111111-1111-1111-1111-111111111111', 'Hannah Cole', ARRAY['EV_CERTIFIED'], FALSE),
    ('55555555-5555-5555-5555-555555555555', '11111111-1111-1111-1111-111111111112', 'Oliver Grant', ARRAY['GENERAL_MAINTENANCE'], TRUE)
ON CONFLICT (id) DO NOTHING;

package postgres_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"car-service-scheduler/internal/adapter/postgres"
	"car-service-scheduler/internal/domain"
	"car-service-scheduler/internal/service"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	londonWorkshopID = "11111111-1111-1111-1111-111111111111"
	manchesterShopID = "11111111-1111-1111-1111-111111111112"
	aliceCustomerID  = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa1"
	golfVehicleID    = "22222222-2222-2222-2222-222222222222"
	teslaVehicleID   = "22222222-2222-2222-2222-222222222223"
	bmwVehicleID     = "22222222-2222-2222-2222-222222222224"
	oilChangeTypeID  = "33333333-3333-3333-3333-333333333333"
	evDiagTypeID     = "33333333-3333-3333-3333-333333333334"
	londonStdBay1ID  = "44444444-4444-4444-4444-444444444441"
	londonStdBay2ID  = "44444444-4444-4444-4444-444444444442"
	londonDanielID   = "55555555-5555-5555-5555-555555555551"
	londonPriyaID    = "55555555-5555-5555-5555-555555555552"
)

type fixedClock struct {
	now time.Time
}

func (c fixedClock) Now() time.Time {
	return c.now
}

func mustID(t *testing.T, raw string) domain.ID {
	t.Helper()
	id, err := domain.ParseID(raw)
	if err != nil {
		t.Fatalf("parse uuid %q: %v", raw, err)
	}
	return id
}

func TestMapPgError(t *testing.T) {
	tests := []struct {
		name          string
		err           error
		wantMapped    error
		wantRetryable bool
	}{
		{
			name:          "bay exclusion violation is retryable",
			err:           &pgconn.PgError{Code: "23P01", ConstraintName: "appointments_no_bay_overlap"},
			wantMapped:    domain.ErrNoAvailableBay,
			wantRetryable: true,
		},
		{
			name:          "technician exclusion violation is retryable",
			err:           &pgconn.PgError{Code: "23P01", ConstraintName: "appointments_no_technician_overlap"},
			wantMapped:    domain.ErrNoQualifiedTechnician,
			wantRetryable: true,
		},
		{
			name:          "vehicle exclusion violation fails fast",
			err:           &pgconn.PgError{Code: "23P01", ConstraintName: "appointments_no_vehicle_overlap"},
			wantMapped:    domain.ErrVehicleConflict,
			wantRetryable: false,
		},
		{
			name:          "deadlock 40P01 is retryable",
			err:           &pgconn.PgError{Code: "40P01"},
			wantMapped:    domain.ErrBookingBusy,
			wantRetryable: true,
		},
		{
			name:          "idempotency unique violation triggers duplicate key signal",
			err:           &pgconn.PgError{Code: "23505", ConstraintName: "uq_appointments_idempotency_key"},
			wantMapped:    domain.ErrIdempotencyKeyDuplicate,
			wantRetryable: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mapped, retryable := postgres.MapPgError(tc.err)
			if !errors.Is(mapped, tc.wantMapped) {
				t.Fatalf("expected mapped %v, got %v", tc.wantMapped, mapped)
			}
			if retryable != tc.wantRetryable {
				t.Fatalf("expected retryable=%v, got %v", tc.wantRetryable, retryable)
			}
		})
	}
}

func TestExecuteWithRetry(t *testing.T) {
	t.Run("deadlock on attempt 1 succeeds on attempt 2", func(t *testing.T) {
		attempts := 0
		res, err := postgres.ExecuteWithRetry(context.Background(), postgres.MaxBookingAttempts, func(_ context.Context, attempt int) (string, error) {
			attempts = attempt
			if attempt == 1 {
				return "", &pgconn.PgError{Code: "40P01"}
			}
			return "ok", nil
		})
		if err != nil || res != "ok" || attempts != 2 {
			t.Fatalf("expected ok in 2 attempts, got res=%q err=%v attempts=%d", res, err, attempts)
		}
	})

	t.Run("bay exclusion on attempts 1 and 2 succeeds on attempt 3", func(t *testing.T) {
		attempts := 0
		res, err := postgres.ExecuteWithRetry(context.Background(), postgres.MaxBookingAttempts, func(_ context.Context, attempt int) (string, error) {
			attempts = attempt
			if attempt < 3 {
				return "", &pgconn.PgError{Code: "23P01", ConstraintName: "appointments_no_bay_overlap"}
			}
			return "ok", nil
		})
		if err != nil || res != "ok" || attempts != 3 {
			t.Fatalf("expected ok in 3 attempts, got res=%q err=%v attempts=%d", res, err, attempts)
		}
	})

	t.Run("vehicle conflict fails fast in 1 attempt", func(t *testing.T) {
		attempts := 0
		_, err := postgres.ExecuteWithRetry(context.Background(), postgres.MaxBookingAttempts, func(_ context.Context, attempt int) (string, error) {
			attempts = attempt
			return "", &pgconn.PgError{Code: "23P01", ConstraintName: "appointments_no_vehicle_overlap"}
		})
		if !errors.Is(err, domain.ErrVehicleConflict) || attempts != 1 {
			t.Fatalf("expected ErrVehicleConflict in 1 attempt, got err=%v attempts=%d", err, attempts)
		}
	})

	t.Run("idempotency unique violation fails fast in 1 attempt", func(t *testing.T) {
		attempts := 0
		_, err := postgres.ExecuteWithRetry(context.Background(), postgres.MaxBookingAttempts, func(_ context.Context, attempt int) (string, error) {
			attempts = attempt
			return "", &pgconn.PgError{Code: "23505", ConstraintName: "uq_appointments_idempotency_key"}
		})
		if !errors.Is(err, domain.ErrIdempotencyKeyDuplicate) || attempts != 1 {
			t.Fatalf("expected ErrIdempotencyKeyDuplicate in 1 attempt, got err=%v attempts=%d", err, attempts)
		}
	})

	t.Run("three consecutive retryable errors return ErrBookingBusy", func(t *testing.T) {
		attempts := 0
		_, err := postgres.ExecuteWithRetry(context.Background(), postgres.MaxBookingAttempts, func(_ context.Context, attempt int) (string, error) {
			attempts = attempt
			if attempt == 2 {
				return "", &pgconn.PgError{Code: "40P01"}
			}
			return "", &pgconn.PgError{Code: "23P01", ConstraintName: "appointments_no_technician_overlap"}
		})
		if !errors.Is(err, domain.ErrBookingBusy) || attempts != 3 {
			t.Fatalf("expected ErrBookingBusy after 3 attempts, got err=%v attempts=%d", err, attempts)
		}
	})
}

func openTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping PostgreSQL integration tests in -short mode")
	}

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://scheduler:scheduler@localhost:5432/car_service_scheduler_test?sslmode=disable"
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("pgxpool.ParseConfig: %v", err)
	}
	if !strings.HasSuffix(cfg.ConnConfig.Database, "_test") {
		t.Fatalf("refusing to run destructive integration tests on non-test database %q (database name must end with _test)", cfg.ConnConfig.Database)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("pgxpool.NewWithConfig: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("postgres unavailable at %s: %v", dsn, err)
	}

	truncate := func() {
		c, cancelFn := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancelFn()
		if _, err := pool.Exec(c, "TRUNCATE TABLE appointments"); err != nil {
			t.Fatalf("truncate appointments: %v", err)
		}
	}

	truncate()
	t.Cleanup(func() {
		truncate()
		pool.Close()
	})
	return pool
}

func TestRepository_PingAndLoadBookingContext(t *testing.T) {
	pool := openTestPool(t)
	repo := postgres.NewRepository(pool)

	if err := repo.Ping(context.Background()); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}

	bctx, err := repo.LoadBookingContext(
		context.Background(),
		mustID(t, londonWorkshopID),
		mustID(t, golfVehicleID),
		mustID(t, oilChangeTypeID),
	)
	if err != nil {
		t.Fatalf("LoadBookingContext failed: %v", err)
	}
	if bctx.Customer.ID != mustID(t, aliceCustomerID) {
		t.Fatalf("expected derived customer %s, got %s", aliceCustomerID, bctx.Customer.ID)
	}

	_, err = repo.LoadBookingContext(context.Background(), domain.NewID(), mustID(t, golfVehicleID), mustID(t, oilChangeTypeID))
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown workshop, got %v", err)
	}
}

func TestRepository_AllocateGetListAndAdjacentSlots(t *testing.T) {
	pool := openTestPool(t)
	repo := postgres.NewRepository(pool)
	svc := service.NewSchedulerService(repo, fixedClock{now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)})

	wID := mustID(t, londonWorkshopID)
	vID := mustID(t, golfVehicleID)
	stID := mustID(t, oilChangeTypeID)

	slot1Start := time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC)
	slot2Start := time.Date(2027, 6, 15, 10, 0, 0, 0, time.UTC)

	res1, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
		WorkshopID: wID, VehicleID: vID, ServiceTypeID: stID, StartTime: slot1Start,
	})
	if err != nil {
		t.Fatalf("first booking failed: %v", err)
	}

	res2, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
		WorkshopID: wID, VehicleID: vID, ServiceTypeID: stID, StartTime: slot2Start,
	})
	if err != nil {
		t.Fatalf("adjacent back-to-back booking failed: %v", err)
	}

	got, err := repo.GetByID(context.Background(), res1.Appointment.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got.ID != res1.Appointment.ID || got.Vehicle.ID != vID || got.Customer.ID != mustID(t, aliceCustomerID) {
		t.Fatalf("unexpected GetByID result: %+v", got)
	}

	dateStr := "2027-06-15"
	list, err := repo.List(context.Background(), service.ListAppointmentsFilter{
		WorkshopID: &wID,
		VehicleID:  &vID,
		Date:       &dateStr,
		Limit:      1,
		Offset:     1,
	})
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if list.Total != 2 || len(list.Items) != 1 || list.Items[0].ID != res2.Appointment.ID {
		t.Fatalf("unexpected paginated list result: %+v", list)
	}
}

func TestRepository_ResourceConstraintsAndInactiveExclusion(t *testing.T) {
	pool := openTestPool(t)
	repo := postgres.NewRepository(pool)
	svc := service.NewSchedulerService(repo, fixedClock{now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)})

	start := time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC)

	// London has 1 active EV bay (and 1 inactive EV bay that must be ignored).
	_, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
		WorkshopID:    mustID(t, londonWorkshopID),
		VehicleID:     mustID(t, teslaVehicleID),
		ServiceTypeID: mustID(t, evDiagTypeID),
		StartTime:     start,
	})
	if err != nil {
		t.Fatalf("first EV booking failed: %v", err)
	}

	_, err = svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
		WorkshopID:    mustID(t, londonWorkshopID),
		VehicleID:     mustID(t, bmwVehicleID),
		ServiceTypeID: mustID(t, evDiagTypeID),
		StartTime:     start,
	})
	if !errors.Is(err, domain.ErrNoAvailableBay) {
		t.Fatalf("expected ErrNoAvailableBay when only inactive EV bay remains, got %v", err)
	}

	// Manchester has an active EV bay but no EV_CERTIFIED technician.
	_, err = svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
		WorkshopID:    mustID(t, manchesterShopID),
		VehicleID:     mustID(t, bmwVehicleID),
		ServiceTypeID: mustID(t, evDiagTypeID),
		StartTime:     start,
	})
	if !errors.Is(err, domain.ErrNoQualifiedTechnician) {
		t.Fatalf("expected ErrNoQualifiedTechnician at Manchester, got %v", err)
	}

	// Same vehicle overlapping another service slot triggers VEHICLE_CONFLICT.
	_, err = svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
		WorkshopID:    mustID(t, londonWorkshopID),
		VehicleID:     mustID(t, teslaVehicleID),
		ServiceTypeID: mustID(t, oilChangeTypeID),
		StartTime:     start.Add(30 * time.Minute),
	})
	if !errors.Is(err, domain.ErrVehicleConflict) {
		t.Fatalf("expected ErrVehicleConflict, got %v", err)
	}
}

func TestRepository_DeterministicLeastLoadedAssignment(t *testing.T) {
	pool := openTestPool(t)
	repo := postgres.NewRepository(pool)
	svc := service.NewSchedulerService(repo, fixedClock{now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)})

	start := time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC)

	res1, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
		WorkshopID:    mustID(t, londonWorkshopID),
		VehicleID:     mustID(t, golfVehicleID),
		ServiceTypeID: mustID(t, oilChangeTypeID),
		StartTime:     start,
	})
	if err != nil {
		t.Fatalf("booking 1 failed: %v", err)
	}
	if res1.Appointment.ServiceBay.ID != mustID(t, londonStdBay1ID) || res1.Appointment.Technician.ID != mustID(t, londonDanielID) {
		t.Fatalf("expected BAY-STD-1 + Daniel on booking 1, got bay=%s tech=%s", res1.Appointment.ServiceBay.ID, res1.Appointment.Technician.ID)
	}

	res2, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
		WorkshopID:    mustID(t, londonWorkshopID),
		VehicleID:     mustID(t, bmwVehicleID),
		ServiceTypeID: mustID(t, oilChangeTypeID),
		StartTime:     start,
	})
	if err != nil {
		t.Fatalf("booking 2 failed: %v", err)
	}
	if res2.Appointment.ServiceBay.ID != mustID(t, londonStdBay2ID) || res2.Appointment.Technician.ID != mustID(t, londonPriyaID) {
		t.Fatalf("expected BAY-STD-2 + Priya on booking 2, got bay=%s tech=%s", res2.Appointment.ServiceBay.ID, res2.Appointment.Technician.ID)
	}
}

func TestRepository_ConcurrentSingleBayContention(t *testing.T) {
	pool := openTestPool(t)
	repo := postgres.NewRepository(pool)
	svc := service.NewSchedulerService(repo, fixedClock{now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)})

	const workers = 15
	vehicleIDs := make([]domain.ID, workers)
	for i := range workers {
		vID := domain.NewID()
		vehicleIDs[i] = vID
		if _, err := pool.Exec(context.Background(),
			`INSERT INTO vehicles (id, customer_id, vin, make, model, year) VALUES ($1, $2, $3, 'Test', 'EV', 2026)`,
			vID, mustID(t, aliceCustomerID), "TESTVIN-"+vID.String()[:12],
		); err != nil {
			t.Fatalf("insert test vehicle: %v", err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM appointments")
		for _, vID := range vehicleIDs {
			_, _ = pool.Exec(context.Background(), "DELETE FROM vehicles WHERE id = $1", vID)
		}
	})

	start := time.Date(2027, 6, 16, 10, 0, 0, 0, time.UTC)
	ready := make(chan struct{})
	errs := make(chan error, workers)
	var wg sync.WaitGroup

	for i := range workers {
		wg.Add(1)
		go func(vID domain.ID) {
			defer wg.Done()
			<-ready
			_, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
				WorkshopID:    mustID(t, londonWorkshopID),
				VehicleID:     vID,
				ServiceTypeID: mustID(t, evDiagTypeID),
				StartTime:     start,
			})
			errs <- err
		}(vehicleIDs[i])
	}

	close(ready)
	wg.Wait()
	close(errs)

	successes := 0
	conflicts := 0
	for err := range errs {
		if err == nil {
			successes++
			continue
		}
		if errors.Is(err, domain.ErrNoAvailableBay) || errors.Is(err, domain.ErrBookingBusy) {
			conflicts++
			continue
		}
		t.Fatalf("unexpected concurrent error: %v", err)
	}

	if successes != 1 || conflicts != workers-1 {
		t.Fatalf("expected 1 success and %d conflicts, got successes=%d conflicts=%d", workers-1, successes, conflicts)
	}

	var stored int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM appointments").Scan(&stored); err != nil {
		t.Fatalf("count appointments: %v", err)
	}
	if stored != 1 {
		t.Fatalf("expected 1 appointment stored in DB, got %d", stored)
	}
}

func TestRepository_ConcurrentSameIdempotencyKeyReplay(t *testing.T) {
	pool := openTestPool(t)
	repo := postgres.NewRepository(pool)
	svc := service.NewSchedulerService(repo, fixedClock{now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)})

	const workers = 10
	start := time.Date(2027, 6, 17, 10, 0, 0, 0, time.UTC)
	key := "concurrent-idem-key-ev-1"
	ready := make(chan struct{})
	type outcome struct {
		res *service.BookAppointmentResult
		err error
	}
	results := make(chan outcome, workers)
	var wg sync.WaitGroup

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-ready
			res, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
				WorkshopID:     mustID(t, londonWorkshopID),
				VehicleID:      mustID(t, teslaVehicleID),
				ServiceTypeID:  mustID(t, evDiagTypeID),
				StartTime:      start,
				IdempotencyKey: key,
			})
			results <- outcome{res: res, err: err}
		}()
	}

	close(ready)
	wg.Wait()
	close(results)

	fresh := 0
	replayed := 0
	var apptID domain.ID
	for out := range results {
		if out.err != nil {
			t.Fatalf("unexpected idempotent race error: %v", out.err)
		}
		if apptID == (domain.ID{}) {
			apptID = out.res.Appointment.ID
		} else if out.res.Appointment.ID != apptID {
			t.Fatalf("mismatched appointment ID across replays: %v vs %v", out.res.Appointment.ID, apptID)
		}
		if out.res.Replayed {
			replayed++
		} else {
			fresh++
		}
	}

	if fresh != 1 || replayed != workers-1 {
		t.Fatalf("expected 1 fresh and %d replayed, got fresh=%d replayed=%d", workers-1, fresh, replayed)
	}

	var stored int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM appointments").Scan(&stored); err != nil {
		t.Fatalf("count appointments: %v", err)
	}
	if stored != 1 {
		t.Fatalf("expected 1 stored appointment, got %d", stored)
	}

	_, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
		WorkshopID:     mustID(t, londonWorkshopID),
		VehicleID:      mustID(t, teslaVehicleID),
		ServiceTypeID:  mustID(t, evDiagTypeID),
		StartTime:      start.Add(time.Hour),
		IdempotencyKey: key,
	})
	if !errors.Is(err, domain.ErrIdempotencyKeyMismatch) {
		t.Fatalf("expected ErrIdempotencyKeyMismatch on payload change, got %v", err)
	}
}

func TestRepository_IdempotencyKeyAdvisoryLockSerialization(t *testing.T) {
	pool := openTestPool(t)
	repo := postgres.NewRepository(pool)
	svc := service.NewSchedulerService(repo, fixedClock{now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)})

	ctx := context.Background()
	start := time.Date(2027, 6, 18, 10, 0, 0, 0, time.UTC)
	end := start.Add(90 * time.Minute)
	key := "advisory-lock-serialized-key"

	wID := mustID(t, londonWorkshopID)
	vID := mustID(t, teslaVehicleID)
	stID := mustID(t, evDiagTypeID)
	reqHash := service.ComputeRequestHash(wID, vID, stID, start)

	tx1, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		t.Fatalf("begin tx1: %v", err)
	}
	defer func() {
		_ = tx1.Rollback(ctx)
	}()

	if _, err := tx1.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		t.Fatalf("acquire advisory lock in tx1: %v", err)
	}

	type result struct {
		res *service.BookAppointmentResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := svc.BookAppointment(ctx, service.BookAppointmentCommand{
			WorkshopID:     wID,
			VehicleID:      vID,
			ServiceTypeID:  stID,
			StartTime:      start,
			IdempotencyKey: key,
		})
		done <- result{res: res, err: err}
	}()

	select {
	case out := <-done:
		t.Fatalf("expected concurrent same-key booking to wait for advisory lock, finished early: res=%+v err=%v", out.res, out.err)
	case <-time.After(100 * time.Millisecond):
	}

	committedID := domain.NewID()
	if _, err := tx1.Exec(ctx, `
		INSERT INTO appointments (
			id, workshop_id, customer_id, vehicle_id, service_type_id,
			service_bay_id, technician_id, start_time, end_time, status,
			idempotency_key, request_hash
		) VALUES (
			$1, $2, $3, $4, $5,
			$6, $7, $8, $9, 'CONFIRMED',
			$10, $11
		)`,
		committedID,
		wID,
		mustID(t, aliceCustomerID),
		vID,
		stID,
		mustID(t, "44444444-4444-4444-4444-444444444443"),
		mustID(t, londonPriyaID),
		start,
		end,
		key,
		reqHash,
	); err != nil {
		t.Fatalf("insert in tx1: %v", err)
	}
	if err := tx1.Commit(ctx); err != nil {
		t.Fatalf("commit tx1: %v", err)
	}

	select {
	case out := <-done:
		if out.err != nil {
			t.Fatalf("expected clean idempotent replay after lock release, got err=%v", out.err)
		}
		if !out.res.Replayed || out.res.Appointment.ID != committedID {
			t.Fatalf("expected Replayed=true with ID %v, got replayed=%v id=%v", committedID, out.res.Replayed, out.res.Appointment.ID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for serialized booking to replay")
	}

	var stored int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM appointments").Scan(&stored); err != nil {
		t.Fatalf("count appointments: %v", err)
	}
	if stored != 1 {
		t.Fatalf("expected 1 appointment stored, got %d", stored)
	}
}

func TestRepository_ExclusionConstraintsEnforcedAtDBLevel(t *testing.T) {
	pool := openTestPool(t)
	ctx := context.Background()

	baseStart := time.Date(2027, 6, 19, 9, 0, 0, 0, time.UTC)
	baseEnd := baseStart.Add(60 * time.Minute)

	insertAppt := func(customerID, vehicleID, bayID, techID string, start, end time.Time) error {
		_, err := pool.Exec(ctx, `
			INSERT INTO appointments (
				id, workshop_id, customer_id, vehicle_id, service_type_id,
				service_bay_id, technician_id, start_time, end_time, status
			) VALUES (
				$1, $2, $3, $4, $5,
				$6, $7, $8, $9, 'CONFIRMED'
			)`,
			domain.NewID(),
			mustID(t, londonWorkshopID),
			mustID(t, customerID),
			mustID(t, vehicleID),
			mustID(t, oilChangeTypeID),
			mustID(t, bayID),
			mustID(t, techID),
			start,
			end,
		)
		return err
	}

	if err := insertAppt(aliceCustomerID, golfVehicleID, londonStdBay1ID, londonDanielID, baseStart, baseEnd); err != nil {
		t.Fatalf("insert baseline appointment: %v", err)
	}

	overlapStart := baseStart.Add(30 * time.Minute)
	overlapEnd := baseEnd.Add(30 * time.Minute)
	const marcusCustomerID = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa2"

	tests := []struct {
		name           string
		customerID     string
		vehicleID      string
		bayID          string
		techID         string
		wantConstraint string
		wantDomainErr  error
		wantRetryable  bool
	}{
		{
			name:           "technician overlap rejected by appointments_no_technician_overlap",
			customerID:     marcusCustomerID,
			vehicleID:      bmwVehicleID,
			bayID:          londonStdBay2ID,
			techID:         londonDanielID,
			wantConstraint: "appointments_no_technician_overlap",
			wantDomainErr:  domain.ErrNoQualifiedTechnician,
			wantRetryable:  true,
		},
		{
			name:           "bay overlap rejected by appointments_no_bay_overlap",
			customerID:     marcusCustomerID,
			vehicleID:      bmwVehicleID,
			bayID:          londonStdBay1ID,
			techID:         londonPriyaID,
			wantConstraint: "appointments_no_bay_overlap",
			wantDomainErr:  domain.ErrNoAvailableBay,
			wantRetryable:  true,
		},
		{
			name:           "vehicle overlap rejected by appointments_no_vehicle_overlap",
			customerID:     aliceCustomerID,
			vehicleID:      golfVehicleID,
			bayID:          londonStdBay2ID,
			techID:         londonPriyaID,
			wantConstraint: "appointments_no_vehicle_overlap",
			wantDomainErr:  domain.ErrVehicleConflict,
			wantRetryable:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := insertAppt(tc.customerID, tc.vehicleID, tc.bayID, tc.techID, overlapStart, overlapEnd)
			if err == nil {
				t.Fatalf("expected PostgreSQL exclusion violation %s, got nil", tc.wantConstraint)
			}

			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) {
				t.Fatalf("expected *pgconn.PgError, got %T (%v)", err, err)
			}
			if pgErr.Code != "23P01" || pgErr.ConstraintName != tc.wantConstraint {
				t.Fatalf("expected 23P01 on %s, got code=%s constraint=%s", tc.wantConstraint, pgErr.Code, pgErr.ConstraintName)
			}

			mapped, retryable := postgres.MapPgError(err)
			if !errors.Is(mapped, tc.wantDomainErr) || retryable != tc.wantRetryable {
				t.Fatalf("expected (%v, %v), got (%v, %v)", tc.wantDomainErr, tc.wantRetryable, mapped, retryable)
			}
		})
	}
}

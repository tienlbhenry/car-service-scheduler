package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"car-service-scheduler/internal/domain"
	"car-service-scheduler/internal/service"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MaxBookingAttempts bounds the initial attempt plus retries on retryable conflicts or deadlocks.
const MaxBookingAttempts = 3

const (
	sqlStateExclusionViolation = "23P01"
	sqlStateUniqueViolation    = "23505"
	sqlStateDeadlockDetected   = "40P01"

	constraintBayOverlap        = "appointments_no_bay_overlap"
	constraintTechnicianOverlap = "appointments_no_technician_overlap"
	constraintVehicleOverlap    = "appointments_no_vehicle_overlap"
	constraintIdempotencyKey    = "uq_appointments_idempotency_key"
)

// Repository implements service.AppointmentRepository backed by PostgreSQL.
type Repository struct {
	pool *pgxpool.Pool
}

var _ service.AppointmentRepository = (*Repository)(nil)

// NewRepository constructs a PostgreSQL-backed Repository.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// Ping verifies PostgreSQL connectivity.
func (r *Repository) Ping(ctx context.Context) error {
	if r.pool == nil {
		return errors.New("postgres pool is not configured")
	}
	if err := r.pool.Ping(ctx); err != nil {
		return fmt.Errorf("postgres ping: %w", err)
	}
	return nil
}

// MapPgError translates a PostgreSQL driver error into a domain error and reports whether it is retryable.
func MapPgError(err error) (mapped error, retryable bool) {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err, false
	}

	switch pgErr.Code {
	case sqlStateExclusionViolation:
		switch pgErr.ConstraintName {
		case constraintBayOverlap:
			return fmt.Errorf("%w: %s", domain.ErrNoAvailableBay, pgErr.ConstraintName), true
		case constraintTechnicianOverlap:
			return fmt.Errorf("%w: %s", domain.ErrNoQualifiedTechnician, pgErr.ConstraintName), true
		case constraintVehicleOverlap:
			return fmt.Errorf("%w: %s", domain.ErrVehicleConflict, pgErr.ConstraintName), false
		}
	case sqlStateDeadlockDetected:
		return fmt.Errorf("%w: deadlock detected", domain.ErrBookingBusy), true
	case sqlStateUniqueViolation:
		if pgErr.ConstraintName == constraintIdempotencyKey {
			return fmt.Errorf("%w: %s", domain.ErrIdempotencyKeyDuplicate, pgErr.ConstraintName), false
		}
	}

	return err, false
}

// ExecuteWithRetry runs fn up to maxAttempts times while fn returns a retryable error.
func ExecuteWithRetry[T any](ctx context.Context, maxAttempts int, fn func(context.Context, int) (T, error)) (T, error) {
	var zero T
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}

		res, err := fn(ctx, attempt)
		if err == nil {
			return res, nil
		}

		mapped, retryable := MapPgError(err)
		if !retryable {
			return zero, mapped
		}
		if attempt == maxAttempts {
			return zero, fmt.Errorf("%w: exhausted %d attempts (%v)", domain.ErrBookingBusy, maxAttempts, mapped)
		}
	}

	return zero, domain.ErrBookingBusy
}

// FindByIdempotencyKey looks up a previously committed appointment by its Idempotency-Key.
func (r *Repository) FindByIdempotencyKey(ctx context.Context, key string) (*domain.Appointment, error) {
	query := appointmentBaseSelect + ` WHERE a.idempotency_key = $1`
	appt, err := scanAppointment(r.pool.QueryRow(ctx, query, key))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: appointment for idempotency key", domain.ErrNotFound)
		}
		return nil, fmt.Errorf("find appointment by idempotency key: %w", err)
	}
	return &appt, nil
}

// LoadBookingContext loads workshop, vehicle (with derived customer), and service type records.
func (r *Repository) LoadBookingContext(ctx context.Context, workshopID, vehicleID, serviceTypeID domain.ID) (*service.BookingContext, error) {
	var workshop domain.Workshop
	err := r.pool.QueryRow(ctx, `
		SELECT id, name, timezone, TO_CHAR(open_time, 'HH24:MI:SS'), TO_CHAR(close_time, 'HH24:MI:SS'), created_at
		FROM workshops
		WHERE id = $1`, workshopID,
	).Scan(&workshop.ID, &workshop.Name, &workshop.Timezone, &workshop.OpenTime, &workshop.CloseTime, &workshop.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: workshop not found", domain.ErrNotFound)
		}
		return nil, fmt.Errorf("load workshop: %w", err)
	}
	workshop.CreatedAt = workshop.CreatedAt.UTC()

	var vehicle domain.Vehicle
	var customer domain.Customer
	err = r.pool.QueryRow(ctx, `
		SELECT v.id, v.customer_id, v.vin, v.make, v.model, v.year, v.created_at,
		       c.id, c.name, c.email, c.phone, c.created_at
		FROM vehicles v
		JOIN customers c ON c.id = v.customer_id
		WHERE v.id = $1`, vehicleID,
	).Scan(
		&vehicle.ID, &vehicle.CustomerID, &vehicle.VIN, &vehicle.Make, &vehicle.Model, &vehicle.Year, &vehicle.CreatedAt,
		&customer.ID, &customer.Name, &customer.Email, &customer.Phone, &customer.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: vehicle not found", domain.ErrNotFound)
		}
		return nil, fmt.Errorf("load vehicle and customer: %w", err)
	}
	vehicle.CreatedAt = vehicle.CreatedAt.UTC()
	customer.CreatedAt = customer.CreatedAt.UTC()

	var serviceType domain.ServiceType
	err = r.pool.QueryRow(ctx, `
		SELECT id, code, name, duration_minutes, required_skill, required_bay_type, created_at
		FROM service_types
		WHERE id = $1`, serviceTypeID,
	).Scan(
		&serviceType.ID, &serviceType.Code, &serviceType.Name,
		&serviceType.DurationMinutes, &serviceType.RequiredSkill, &serviceType.RequiredBayType,
		&serviceType.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: service_type not found", domain.ErrNotFound)
		}
		return nil, fmt.Errorf("load service_type: %w", err)
	}
	serviceType.CreatedAt = serviceType.CreatedAt.UTC()

	return &service.BookingContext{
		Workshop:    workshop,
		Vehicle:     vehicle,
		Customer:    customer,
		ServiceType: serviceType,
	}, nil
}

// AllocateAndCreate reserves an eligible bay and technician and persists a confirmed appointment.
func (r *Repository) AllocateAndCreate(ctx context.Context, params service.AllocateAppointmentParams) (*domain.Appointment, error) {
	dayStartUTC, dayEndUTC, err := workshopDayBounds(params.Slot.Start, params.Workshop.Timezone)
	if err != nil {
		return nil, err
	}

	return ExecuteWithRetry(ctx, MaxBookingAttempts, func(ctx context.Context, _ int) (*domain.Appointment, error) {
		tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		if err != nil {
			return nil, fmt.Errorf("begin booking transaction: %w", err)
		}
		defer func() {
			_ = tx.Rollback(ctx)
		}()

		if params.IdempotencyKey != "" {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, params.IdempotencyKey); err != nil {
				return nil, fmt.Errorf("acquire idempotency advisory lock: %w", err)
			}

			var keyExists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM appointments WHERE idempotency_key = $1)`, params.IdempotencyKey).Scan(&keyExists); err != nil {
				return nil, fmt.Errorf("check idempotency key after lock: %w", err)
			}
			if keyExists {
				return nil, fmt.Errorf("%w: committed before resource allocation", domain.ErrIdempotencyKeyDuplicate)
			}
		}

		bay, err := selectAvailableBay(ctx, tx, params, dayStartUTC, dayEndUTC)
		if err != nil {
			return nil, err
		}

		tech, err := selectAvailableTechnician(ctx, tx, params, dayStartUTC, dayEndUTC)
		if err != nil {
			return nil, err
		}

		var idemKeyPtr, reqHashPtr *string
		if params.IdempotencyKey != "" {
			idemKey := params.IdempotencyKey
			reqHash := params.RequestHash
			idemKeyPtr = &idemKey
			reqHashPtr = &reqHash
		}

		apptID := domain.NewID()
		var startTime, endTime, createdAt, updatedAt time.Time
		err = tx.QueryRow(ctx, `
			INSERT INTO appointments (
				id, workshop_id, customer_id, vehicle_id, service_type_id,
				service_bay_id, technician_id, start_time, end_time, status,
				idempotency_key, request_hash
			) VALUES (
				$1, $2, $3, $4, $5,
				$6, $7, $8, $9, $10,
				$11, $12
			)
			RETURNING start_time, end_time, created_at, updated_at`,
			apptID,
			params.Workshop.ID,
			params.Customer.ID,
			params.Vehicle.ID,
			params.ServiceType.ID,
			bay.ID,
			tech.ID,
			params.Slot.Start.UTC(),
			params.Slot.End.UTC(),
			string(domain.AppointmentStatusConfirmed),
			idemKeyPtr,
			reqHashPtr,
		).Scan(&startTime, &endTime, &createdAt, &updatedAt)
		if err != nil {
			return nil, err
		}

		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}

		persistedHash := ""
		if params.IdempotencyKey != "" {
			persistedHash = params.RequestHash
		}

		return &domain.Appointment{
			ID:             apptID,
			Status:         domain.AppointmentStatusConfirmed,
			StartTime:      startTime.UTC(),
			EndTime:        endTime.UTC(),
			Workshop:       params.Workshop,
			Customer:       params.Customer,
			Vehicle:        params.Vehicle,
			ServiceType:    params.ServiceType,
			ServiceBay:     bay,
			Technician:     tech,
			IdempotencyKey: params.IdempotencyKey,
			RequestHash:    persistedHash,
			CreatedAt:      createdAt.UTC(),
			UpdatedAt:      updatedAt.UTC(),
		}, nil
	})
}

func selectAvailableBay(
	ctx context.Context,
	tx pgx.Tx,
	params service.AllocateAppointmentParams,
	dayStartUTC, dayEndUTC time.Time,
) (domain.ServiceBay, error) {
	var bay domain.ServiceBay
	err := tx.QueryRow(ctx, `
		SELECT b.id, b.workshop_id, b.code, b.bay_type, b.is_active, b.created_at
		FROM service_bays b
		LEFT JOIN appointments a
		  ON a.service_bay_id = b.id
		 AND a.status = 'CONFIRMED'
		 AND a.start_time >= $4
		 AND a.start_time < $5
		WHERE b.workshop_id = $1
		  AND b.bay_type = $2
		  AND b.is_active = TRUE
		  AND NOT EXISTS (
		      SELECT 1
		      FROM appointments c
		      WHERE c.service_bay_id = b.id
		        AND c.status = 'CONFIRMED'
		        AND c.time_range && tstzrange($3, $6, '[)')
		  )
		GROUP BY b.id, b.workshop_id, b.code, b.bay_type, b.is_active, b.created_at
		ORDER BY COUNT(a.id) ASC, b.id ASC
		LIMIT 1`,
		params.Workshop.ID,
		string(params.ServiceType.RequiredBayType),
		params.Slot.Start.UTC(),
		dayStartUTC,
		dayEndUTC,
		params.Slot.End.UTC(),
	).Scan(&bay.ID, &bay.WorkshopID, &bay.Code, &bay.BayType, &bay.IsActive, &bay.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ServiceBay{}, fmt.Errorf("%w: no active service bay available", domain.ErrNoAvailableBay)
		}
		return domain.ServiceBay{}, fmt.Errorf("select available bay: %w", err)
	}
	bay.CreatedAt = bay.CreatedAt.UTC()
	return bay, nil
}

func selectAvailableTechnician(
	ctx context.Context,
	tx pgx.Tx,
	params service.AllocateAppointmentParams,
	dayStartUTC, dayEndUTC time.Time,
) (domain.Technician, error) {
	var tech domain.Technician
	err := tx.QueryRow(ctx, `
		SELECT t.id, t.workshop_id, t.name, t.skills, t.is_active, t.created_at
		FROM technicians t
		LEFT JOIN appointments a
		  ON a.technician_id = t.id
		 AND a.status = 'CONFIRMED'
		 AND a.start_time >= $4
		 AND a.start_time < $5
		WHERE t.workshop_id = $1
		  AND t.is_active = TRUE
		  AND t.skills @> ARRAY[$2::text]
		  AND NOT EXISTS (
		      SELECT 1
		      FROM appointments c
		      WHERE c.technician_id = t.id
		        AND c.status = 'CONFIRMED'
		        AND c.time_range && tstzrange($3, $6, '[)')
		  )
		GROUP BY t.id, t.workshop_id, t.name, t.skills, t.is_active, t.created_at
		ORDER BY COUNT(a.id) ASC, t.id ASC
		LIMIT 1`,
		params.Workshop.ID,
		params.ServiceType.RequiredSkill,
		params.Slot.Start.UTC(),
		dayStartUTC,
		dayEndUTC,
		params.Slot.End.UTC(),
	).Scan(&tech.ID, &tech.WorkshopID, &tech.Name, &tech.Skills, &tech.IsActive, &tech.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Technician{}, fmt.Errorf("%w: no active qualified technician available", domain.ErrNoQualifiedTechnician)
		}
		return domain.Technician{}, fmt.Errorf("select available technician: %w", err)
	}
	if tech.Skills == nil {
		tech.Skills = []string{}
	}
	tech.CreatedAt = tech.CreatedAt.UTC()
	return tech, nil
}

// GetByID retrieves a full appointment record by ID.
func (r *Repository) GetByID(ctx context.Context, id domain.ID) (*domain.Appointment, error) {
	query := appointmentBaseSelect + ` WHERE a.id = $1`
	appt, err := scanAppointment(r.pool.QueryRow(ctx, query, id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: appointment not found", domain.ErrNotFound)
		}
		return nil, fmt.Errorf("get appointment by id: %w", err)
	}
	return &appt, nil
}

// List returns paginated confirmed appointments matching the supplied filters.
func (r *Repository) List(ctx context.Context, filter service.ListAppointmentsFilter) (*service.ListAppointmentsResult, error) {
	if filter.Limit <= 0 {
		filter.Limit = 20
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("begin list transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	conditions := []string{"a.status = 'CONFIRMED'"}
	args := make([]any, 0, 6)

	if filter.WorkshopID != nil {
		args = append(args, *filter.WorkshopID)
		conditions = append(conditions, fmt.Sprintf("a.workshop_id = $%d", len(args)))
	}
	if filter.VehicleID != nil {
		args = append(args, *filter.VehicleID)
		conditions = append(conditions, fmt.Sprintf("a.vehicle_id = $%d", len(args)))
	}
	if filter.Date != nil {
		parsedDate, err := time.Parse(time.DateOnly, *filter.Date)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid date filter", domain.ErrValidation)
		}

		loc := time.UTC
		if filter.WorkshopID != nil {
			var tz string
			err := tx.QueryRow(ctx, `SELECT timezone FROM workshops WHERE id = $1`, *filter.WorkshopID).Scan(&tz)
			if err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return &service.ListAppointmentsResult{
						Items:  make([]domain.Appointment, 0),
						Limit:  filter.Limit,
						Offset: filter.Offset,
						Total:  0,
					}, nil
				}
				return nil, fmt.Errorf("load workshop timezone for date filter: %w", err)
			}
			loc, err = time.LoadLocation(tz)
			if err != nil {
				return nil, fmt.Errorf("load workshop timezone %q: %w", tz, err)
			}
		}

		dayStart := time.Date(parsedDate.Year(), parsedDate.Month(), parsedDate.Day(), 0, 0, 0, 0, loc)
		dayEnd := dayStart.AddDate(0, 0, 1)

		args = append(args, dayStart.UTC())
		conditions = append(conditions, fmt.Sprintf("a.start_time >= $%d", len(args)))
		args = append(args, dayEnd.UTC())
		conditions = append(conditions, fmt.Sprintf("a.start_time < $%d", len(args)))
	}

	whereClause := " WHERE " + strings.Join(conditions, " AND ")

	var total int
	countQuery := "SELECT COUNT(*) FROM appointments a" + whereClause
	if err := tx.QueryRow(ctx, countQuery, args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("count appointments: %w", err)
	}

	limitPlaceholder := fmt.Sprintf("$%d", len(args)+1)
	offsetPlaceholder := fmt.Sprintf("$%d", len(args)+2)
	listArgs := append(append([]any{}, args...), filter.Limit, filter.Offset)

	listQuery := appointmentBaseSelect + whereClause +
		fmt.Sprintf(" ORDER BY a.start_time ASC, a.id ASC LIMIT %s OFFSET %s", limitPlaceholder, offsetPlaceholder)

	rows, err := tx.Query(ctx, listQuery, listArgs...)
	if err != nil {
		return nil, fmt.Errorf("list appointments: %w", err)
	}
	defer rows.Close()

	items := make([]domain.Appointment, 0)
	for rows.Next() {
		appt, err := scanAppointment(rows)
		if err != nil {
			return nil, fmt.Errorf("scan listed appointment: %w", err)
		}
		items = append(items, appt)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate listed appointments: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit list transaction: %w", err)
	}

	return &service.ListAppointmentsResult{
		Items:  items,
		Limit:  filter.Limit,
		Offset: filter.Offset,
		Total:  total,
	}, nil
}

const appointmentBaseSelect = `
	SELECT
		a.id, a.status, a.start_time, a.end_time,
		COALESCE(a.idempotency_key, ''), COALESCE(a.request_hash, ''),
		a.created_at, a.updated_at,
		w.id, w.name, w.timezone, TO_CHAR(w.open_time, 'HH24:MI:SS'), TO_CHAR(w.close_time, 'HH24:MI:SS'), w.created_at,
		c.id, c.name, c.email, c.phone, c.created_at,
		v.id, v.customer_id, v.vin, v.make, v.model, v.year, v.created_at,
		st.id, st.code, st.name, st.duration_minutes, st.required_skill, st.required_bay_type, st.created_at,
		sb.id, sb.workshop_id, sb.code, sb.bay_type, sb.is_active, sb.created_at,
		t.id, t.workshop_id, t.name, t.skills, t.is_active, t.created_at
	FROM appointments a
	JOIN workshops w ON w.id = a.workshop_id
	JOIN customers c ON c.id = a.customer_id
	JOIN vehicles v ON v.id = a.vehicle_id
	JOIN service_types st ON st.id = a.service_type_id
	JOIN service_bays sb ON sb.id = a.service_bay_id
	JOIN technicians t ON t.id = a.technician_id`

func scanAppointment(row pgx.Row) (domain.Appointment, error) {
	var appt domain.Appointment
	err := row.Scan(
		&appt.ID, &appt.Status, &appt.StartTime, &appt.EndTime,
		&appt.IdempotencyKey, &appt.RequestHash,
		&appt.CreatedAt, &appt.UpdatedAt,
		&appt.Workshop.ID, &appt.Workshop.Name, &appt.Workshop.Timezone, &appt.Workshop.OpenTime, &appt.Workshop.CloseTime, &appt.Workshop.CreatedAt,
		&appt.Customer.ID, &appt.Customer.Name, &appt.Customer.Email, &appt.Customer.Phone, &appt.Customer.CreatedAt,
		&appt.Vehicle.ID, &appt.Vehicle.CustomerID, &appt.Vehicle.VIN, &appt.Vehicle.Make, &appt.Vehicle.Model, &appt.Vehicle.Year, &appt.Vehicle.CreatedAt,
		&appt.ServiceType.ID, &appt.ServiceType.Code, &appt.ServiceType.Name, &appt.ServiceType.DurationMinutes, &appt.ServiceType.RequiredSkill, &appt.ServiceType.RequiredBayType, &appt.ServiceType.CreatedAt,
		&appt.ServiceBay.ID, &appt.ServiceBay.WorkshopID, &appt.ServiceBay.Code, &appt.ServiceBay.BayType, &appt.ServiceBay.IsActive, &appt.ServiceBay.CreatedAt,
		&appt.Technician.ID, &appt.Technician.WorkshopID, &appt.Technician.Name, &appt.Technician.Skills, &appt.Technician.IsActive, &appt.Technician.CreatedAt,
	)
	if err != nil {
		return domain.Appointment{}, err
	}

	appt.StartTime = appt.StartTime.UTC()
	appt.EndTime = appt.EndTime.UTC()
	appt.CreatedAt = appt.CreatedAt.UTC()
	appt.UpdatedAt = appt.UpdatedAt.UTC()
	appt.Workshop.CreatedAt = appt.Workshop.CreatedAt.UTC()
	appt.Customer.CreatedAt = appt.Customer.CreatedAt.UTC()
	appt.Vehicle.CreatedAt = appt.Vehicle.CreatedAt.UTC()
	appt.ServiceType.CreatedAt = appt.ServiceType.CreatedAt.UTC()
	appt.ServiceBay.CreatedAt = appt.ServiceBay.CreatedAt.UTC()
	appt.Technician.CreatedAt = appt.Technician.CreatedAt.UTC()
	if appt.Technician.Skills == nil {
		appt.Technician.Skills = []string{}
	}
	return appt, nil
}

func workshopDayBounds(instant time.Time, timezone string) (time.Time, time.Time, error) {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("load workshop timezone %q: %w", timezone, err)
	}
	local := instant.In(loc)
	y, m, d := local.Date()
	dayStart := time.Date(y, m, d, 0, 0, 0, 0, loc)
	dayEnd := dayStart.AddDate(0, 0, 1)
	return dayStart.UTC(), dayEnd.UTC(), nil
}

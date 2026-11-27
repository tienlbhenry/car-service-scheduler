package postgres

import (
	"context"

	"car-service-scheduler/internal/domain"
	"car-service-scheduler/internal/service"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MaxBookingAttempts bounds the initial attempt plus retries on retryable conflicts or deadlocks.
const MaxBookingAttempts = 3

// Repository implements service.AppointmentRepository backed by PostgreSQL.
type Repository struct {
	pool *pgxpool.Pool
}

var _ service.AppointmentRepository = (*Repository)(nil)

// NewRepository constructs a PostgreSQL-backed Repository.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// FindByIdempotencyKey looks up a previously committed appointment by its Idempotency-Key.
func (r *Repository) FindByIdempotencyKey(ctx context.Context, key string) (*domain.Appointment, error) {
	return nil, domain.ErrNotImplemented
}

// LoadBookingContext loads workshop, vehicle (with derived customer), and service type records.
func (r *Repository) LoadBookingContext(ctx context.Context, workshopID, vehicleID, serviceTypeID domain.ID) (*service.BookingContext, error) {
	return nil, domain.ErrNotImplemented
}

// AllocateAndCreate reserves an eligible bay and technician and persists a confirmed appointment.
func (r *Repository) AllocateAndCreate(ctx context.Context, params service.AllocateAppointmentParams) (*domain.Appointment, error) {
	return nil, domain.ErrNotImplemented
}

// GetByID retrieves a full appointment record by ID.
func (r *Repository) GetByID(ctx context.Context, id domain.ID) (*domain.Appointment, error) {
	return nil, domain.ErrNotImplemented
}

// List returns paginated confirmed appointments matching the supplied filters.
func (r *Repository) List(ctx context.Context, filter service.ListAppointmentsFilter) (*service.ListAppointmentsResult, error) {
	return nil, domain.ErrNotImplemented
}

// Ping verifies PostgreSQL connectivity.
func (r *Repository) Ping(ctx context.Context) error {
	return domain.ErrNotImplemented
}

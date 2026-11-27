package service

import (
	"context"
	"time"

	"car-service-scheduler/internal/domain"
)

// SchedulerService implements the core appointment scheduling use cases.
type SchedulerService struct {
	repo  AppointmentRepository
	clock Clock
}

var _ Scheduler = (*SchedulerService)(nil)

// NewSchedulerService constructs a SchedulerService with an optional Clock (defaults to SystemClock).
func NewSchedulerService(repo AppointmentRepository, clock Clock) *SchedulerService {
	if clock == nil {
		clock = SystemClock{}
	}
	return &SchedulerService{
		repo:  repo,
		clock: clock,
	}
}

// ComputeRequestHash produces the canonical SHA-256 hash used for Idempotency-Key payload verification.
func ComputeRequestHash(workshopID, vehicleID, serviceTypeID domain.ID, startTime time.Time) string {
	return ""
}

// BookAppointment validates domain rules, handles idempotency, and coordinates resource allocation.
func (s *SchedulerService) BookAppointment(ctx context.Context, cmd BookAppointmentCommand) (*BookAppointmentResult, error) {
	return nil, domain.ErrNotImplemented
}

// GetAppointment retrieves a confirmed appointment by ID.
func (s *SchedulerService) GetAppointment(ctx context.Context, id domain.ID) (*domain.Appointment, error) {
	return nil, domain.ErrNotImplemented
}

// ListAppointments lists confirmed appointments matching the given filter.
func (s *SchedulerService) ListAppointments(ctx context.Context, filter ListAppointmentsFilter) (*ListAppointmentsResult, error) {
	return nil, domain.ErrNotImplemented
}

// CheckHealth verifies downstream repository readiness.
func (s *SchedulerService) CheckHealth(ctx context.Context) error {
	return domain.ErrNotImplemented
}

package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"car-service-scheduler/internal/domain"
)

const (
	defaultListLimit = 20
	maxListLimit     = 100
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
	canonical := fmt.Sprintf(
		"%s|%s|%s|%s",
		workshopID.String(),
		vehicleID.String(),
		serviceTypeID.String(),
		startTime.UTC().Format(time.RFC3339Nano),
	)
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// BookAppointment validates domain rules, handles idempotency, and coordinates resource allocation.
func (s *SchedulerService) BookAppointment(ctx context.Context, cmd BookAppointmentCommand) (*BookAppointmentResult, error) {
	requestHash := ComputeRequestHash(cmd.WorkshopID, cmd.VehicleID, cmd.ServiceTypeID, cmd.StartTime)

	if cmd.IdempotencyKey != "" {
		replay, err := s.resolveIdempotencyReplay(ctx, cmd.IdempotencyKey, requestHash)
		if err != nil || replay != nil {
			return replay, err
		}
	}

	bctx, err := s.repo.LoadBookingContext(ctx, cmd.WorkshopID, cmd.VehicleID, cmd.ServiceTypeID)
	if err != nil {
		return nil, err
	}

	slot, err := domain.NewTimeSlot(cmd.StartTime, bctx.ServiceType.DurationMinutes)
	if err != nil {
		return nil, err
	}
	if err := slot.ValidateFuture(s.clock.Now()); err != nil {
		return nil, err
	}
	if err := slot.ValidateWorkshopHours(bctx.Workshop); err != nil {
		return nil, err
	}

	appt, err := s.repo.AllocateAndCreate(ctx, AllocateAppointmentParams{
		Workshop:       bctx.Workshop,
		Vehicle:        bctx.Vehicle,
		Customer:       bctx.Customer,
		ServiceType:    bctx.ServiceType,
		Slot:           slot,
		IdempotencyKey: cmd.IdempotencyKey,
		RequestHash:    requestHash,
	})
	if err == nil {
		return &BookAppointmentResult{
			Appointment: *appt,
			Replayed:    false,
		}, nil
	}

	if cmd.IdempotencyKey != "" && shouldRecheckIdempotency(err) {
		replay, recheckErr := s.resolveIdempotencyReplay(ctx, cmd.IdempotencyKey, requestHash)
		if recheckErr != nil {
			return nil, recheckErr
		}
		if replay != nil {
			return replay, nil
		}
		if errors.Is(err, domain.ErrIdempotencyKeyDuplicate) {
			return nil, errors.New("idempotency key conflict without committed record")
		}
	}

	return nil, err
}

func (s *SchedulerService) resolveIdempotencyReplay(ctx context.Context, key, requestHash string) (*BookAppointmentResult, error) {
	existing, err := s.repo.FindByIdempotencyKey(ctx, key)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("lookup idempotency key: %w", err)
	}
	if existing == nil {
		return nil, nil
	}
	if existing.RequestHash != requestHash {
		return nil, fmt.Errorf("%w: idempotency key was already used with a different booking payload", domain.ErrIdempotencyKeyMismatch)
	}
	return &BookAppointmentResult{
		Appointment: *existing,
		Replayed:    true,
	}, nil
}

func shouldRecheckIdempotency(err error) bool {
	return errors.Is(err, domain.ErrIdempotencyKeyDuplicate) ||
		errors.Is(err, domain.ErrNoAvailableBay) ||
		errors.Is(err, domain.ErrNoQualifiedTechnician) ||
		errors.Is(err, domain.ErrVehicleConflict) ||
		errors.Is(err, domain.ErrBookingBusy)
}

// GetAppointment retrieves a confirmed appointment by ID.
func (s *SchedulerService) GetAppointment(ctx context.Context, id domain.ID) (*domain.Appointment, error) {
	return s.repo.GetByID(ctx, id)
}

// ListAppointments lists confirmed appointments matching the given filter.
func (s *SchedulerService) ListAppointments(ctx context.Context, filter ListAppointmentsFilter) (*ListAppointmentsResult, error) {
	if filter.Limit == 0 {
		filter.Limit = defaultListLimit
	}
	if filter.Limit < 1 || filter.Limit > maxListLimit {
		return nil, fmt.Errorf("%w: limit must be between 1 and %d", domain.ErrValidation, maxListLimit)
	}
	if filter.Offset < 0 {
		return nil, fmt.Errorf("%w: offset must be non-negative", domain.ErrValidation)
	}
	if filter.Date != nil {
		if _, err := time.Parse(time.DateOnly, *filter.Date); err != nil {
			return nil, fmt.Errorf("%w: date must be in YYYY-MM-DD format", domain.ErrValidation)
		}
	}

	return s.repo.List(ctx, filter)
}

// CheckHealth verifies downstream repository readiness.
func (s *SchedulerService) CheckHealth(ctx context.Context) error {
	return s.repo.Ping(ctx)
}

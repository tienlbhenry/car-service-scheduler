package service

import (
	"context"
	"time"

	"car-service-scheduler/internal/domain"
)

// Clock abstracts time retrieval so domain and service time checks are deterministic in tests.
type Clock interface {
	Now() time.Time
}

// SystemClock implements Clock using the current UTC wall-clock time.
type SystemClock struct{}

// Now returns the current UTC time.
func (SystemClock) Now() time.Time {
	return time.Now().UTC()
}

// BookingContext bundles the authoritative master entities needed to validate and allocate a booking.
type BookingContext struct {
	Workshop    domain.Workshop
	Vehicle     domain.Vehicle
	Customer    domain.Customer
	ServiceType domain.ServiceType
}

// AllocateAppointmentParams carries validated inputs for transactional resource allocation and insert.
type AllocateAppointmentParams struct {
	Workshop       domain.Workshop
	Vehicle        domain.Vehicle
	Customer       domain.Customer
	ServiceType    domain.ServiceType
	Slot           domain.TimeSlot
	IdempotencyKey string
	RequestHash    string
}

// ListAppointmentsFilter defines optional filters and pagination for listing appointments.
type ListAppointmentsFilter struct {
	WorkshopID *domain.ID
	VehicleID  *domain.ID
	Date       *string
	Limit      int
	Offset     int
}

// ListAppointmentsResult holds a page of appointments along with pagination metadata.
type ListAppointmentsResult struct {
	Items  []domain.Appointment
	Limit  int
	Offset int
	Total  int
}

// AppointmentRepository defines the outbound persistence port for appointment scheduling.
type AppointmentRepository interface {
	FindByIdempotencyKey(ctx context.Context, key string) (*domain.Appointment, error)
	LoadBookingContext(ctx context.Context, workshopID, vehicleID, serviceTypeID domain.ID) (*BookingContext, error)
	AllocateAndCreate(ctx context.Context, params AllocateAppointmentParams) (*domain.Appointment, error)
	GetByID(ctx context.Context, id domain.ID) (*domain.Appointment, error)
	List(ctx context.Context, filter ListAppointmentsFilter) (*ListAppointmentsResult, error)
	Ping(ctx context.Context) error
}

// BookAppointmentCommand represents a client request to schedule a service appointment.
type BookAppointmentCommand struct {
	WorkshopID     domain.ID
	VehicleID      domain.ID
	ServiceTypeID  domain.ID
	StartTime      time.Time
	IdempotencyKey string
}

// BookAppointmentResult returns the confirmed appointment and whether it came from an idempotent replay.
type BookAppointmentResult struct {
	Appointment domain.Appointment
	Replayed    bool
}

// Scheduler defines the inbound application use-case port.
type Scheduler interface {
	BookAppointment(ctx context.Context, cmd BookAppointmentCommand) (*BookAppointmentResult, error)
	GetAppointment(ctx context.Context, id domain.ID) (*domain.Appointment, error)
	ListAppointments(ctx context.Context, filter ListAppointmentsFilter) (*ListAppointmentsResult, error)
	CheckHealth(ctx context.Context) error
}

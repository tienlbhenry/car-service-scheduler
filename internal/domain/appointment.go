package domain

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ID is the canonical identifier type across domain entities.
type ID = uuid.UUID

// NewID generates a time-ordered UUIDv7 (falling back to UUIDv4 if entropy fails).
func NewID() ID {
	id, err := uuid.NewV7()
	if err != nil {
		return uuid.New()
	}
	return id
}

// ParseID parses a string representation of a UUID.
func ParseID(raw string) (ID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return ID{}, fmt.Errorf("%w: invalid uuid", ErrValidation)
	}
	return id, nil
}

// BayType categorizes service bays by vehicle and equipment capability.
type BayType string

const (
	BayTypeStandard BayType = "STANDARD"
	BayTypeEV       BayType = "EV"
	BayTypeHeavy    BayType = "HEAVY"
)

// AppointmentStatus represents the lifecycle state of an appointment.
type AppointmentStatus string

const (
	AppointmentStatusConfirmed AppointmentStatus = "CONFIRMED"
)

// Workshop represents a dealership service location with local operating hours.
type Workshop struct {
	ID        ID
	Name      string
	Timezone  string
	OpenTime  string
	CloseTime string
	CreatedAt time.Time
}

// Customer represents the vehicle owner linked to an appointment.
type Customer struct {
	ID        ID
	Name      string
	Email     string
	Phone     string
	CreatedAt time.Time
}

// Vehicle represents a customer-owned vehicle scheduled for service.
type Vehicle struct {
	ID         ID
	CustomerID ID
	VIN        string
	Make       string
	Model      string
	Year       int
	CreatedAt  time.Time
}

// ServiceType defines duration and resource qualification requirements.
type ServiceType struct {
	ID              ID
	Code            string
	Name            string
	DurationMinutes int
	RequiredSkill   string
	RequiredBayType BayType
	CreatedAt       time.Time
}

// ServiceBay represents a physical bay inside a workshop.
type ServiceBay struct {
	ID         ID
	WorkshopID ID
	Code       string
	BayType    BayType
	IsActive   bool
	CreatedAt  time.Time
}

// Technician represents a service technician assigned to a workshop.
type Technician struct {
	ID         ID
	WorkshopID ID
	Name       string
	Skills     []string
	IsActive   bool
	CreatedAt  time.Time
}

// Appointment represents a confirmed vehicle service booking with assigned resources.
type Appointment struct {
	ID             ID
	Status         AppointmentStatus
	StartTime      time.Time
	EndTime        time.Time
	Workshop       Workshop
	Customer       Customer
	Vehicle        Vehicle
	ServiceType    ServiceType
	ServiceBay     ServiceBay
	Technician     Technician
	IdempotencyKey string
	RequestHash    string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

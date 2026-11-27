package domain

import "errors"

var (
	// ErrValidation indicates malformed or syntactically invalid input.
	ErrValidation = errors.New("validation error")
	// ErrNotFound indicates a referenced entity does not exist.
	ErrNotFound = errors.New("not found")
	// ErrNoAvailableBay indicates no active service bay of the required type is free.
	ErrNoAvailableBay = errors.New("no available bay")
	// ErrNoQualifiedTechnician indicates no active technician with the required skill is free.
	ErrNoQualifiedTechnician = errors.New("no qualified technician")
	// ErrVehicleConflict indicates the vehicle already has an overlapping confirmed appointment.
	ErrVehicleConflict = errors.New("vehicle conflict")
	// ErrIdempotencyKeyMismatch indicates an Idempotency-Key was reused with a different payload.
	ErrIdempotencyKeyMismatch = errors.New("idempotency key mismatch")
	// ErrIdempotencyKeyDuplicate signals a unique-index collision on uq_appointments_idempotency_key.
	ErrIdempotencyKeyDuplicate = errors.New("idempotency key duplicate")
	// ErrStartTimeInPast indicates the requested start time is not strictly in the future.
	ErrStartTimeInPast = errors.New("start time in past")
	// ErrOutsideBusinessHours indicates the slot exceeds workshop operating hours or spans days.
	ErrOutsideBusinessHours = errors.New("outside business hours")
	// ErrBookingBusy indicates retryable allocation contention exhausted all attempts.
	ErrBookingBusy = errors.New("booking busy")
	// ErrNotImplemented indicates a contract stub whose implementation has not been added yet.
	ErrNotImplemented = errors.New("not implemented")
)

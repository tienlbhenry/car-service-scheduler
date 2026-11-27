package domain

import "time"

// TimeSlot models a half-open appointment interval [Start, End).
type TimeSlot struct {
	Start time.Time
	End   time.Time
}

// NewTimeSlot constructs a half-open TimeSlot from a start timestamp and duration in minutes.
func NewTimeSlot(start time.Time, durationMinutes int) (TimeSlot, error) {
	return TimeSlot{}, ErrNotImplemented
}

// Overlaps reports whether two half-open intervals [Start, End) intersect.
func (ts TimeSlot) Overlaps(other TimeSlot) bool {
	return false
}

// ValidateFuture verifies that the slot starts strictly after the given reference instant.
func (ts TimeSlot) ValidateFuture(now time.Time) error {
	return ErrNotImplemented
}

// ValidateWorkshopHours verifies that [Start, End] fits within workshop operating hours on one local calendar day.
func (ts TimeSlot) ValidateWorkshopHours(workshop Workshop) error {
	return ErrNotImplemented
}

// WorkshopLocalDate returns the YYYY-MM-DD calendar date of the slot start in the workshop's timezone.
func (ts TimeSlot) WorkshopLocalDate(workshop Workshop) (string, error) {
	return "", ErrNotImplemented
}

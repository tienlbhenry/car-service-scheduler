package domain

import (
	"fmt"
	"time"
)

// TimeSlot models a half-open appointment interval [Start, End) normalized to UTC.
type TimeSlot struct {
	Start time.Time
	End   time.Time
}

// NewTimeSlot constructs a half-open TimeSlot from a start timestamp and duration in minutes.
func NewTimeSlot(start time.Time, durationMinutes int) (TimeSlot, error) {
	if start.IsZero() {
		return TimeSlot{}, fmt.Errorf("%w: start_time is required", ErrValidation)
	}
	if durationMinutes <= 0 {
		return TimeSlot{}, fmt.Errorf("%w: duration_minutes must be positive", ErrValidation)
	}

	startUTC := start.UTC()
	return TimeSlot{
		Start: startUTC,
		End:   startUTC.Add(time.Duration(durationMinutes) * time.Minute),
	}, nil
}

// Overlaps reports whether two half-open intervals [Start, End) intersect.
func (ts TimeSlot) Overlaps(other TimeSlot) bool {
	if !ts.Start.Before(ts.End) || !other.Start.Before(other.End) {
		return false
	}
	return ts.Start.Before(other.End) && other.Start.Before(ts.End)
}

// ValidateFuture verifies that the slot starts strictly after the given reference instant.
func (ts TimeSlot) ValidateFuture(now time.Time) error {
	if !ts.Start.After(now) {
		return fmt.Errorf("%w: start_time must be in the future", ErrStartTimeInPast)
	}
	return nil
}

// ValidateWorkshopHours verifies that [Start, End] fits within workshop operating hours on one local calendar day.
func (ts TimeSlot) ValidateWorkshopHours(workshop Workshop) error {
	loc, err := loadWorkshopLocation(workshop.Timezone)
	if err != nil {
		return err
	}

	openClock, err := parseClockOfDay(workshop.OpenTime)
	if err != nil {
		return fmt.Errorf("invalid workshop open_time %q: %w", workshop.OpenTime, err)
	}
	closeClock, err := parseClockOfDay(workshop.CloseTime)
	if err != nil {
		return fmt.Errorf("invalid workshop close_time %q: %w", workshop.CloseTime, err)
	}

	localStart := ts.Start.In(loc)
	localEnd := ts.End.In(loc)

	year, month, day := localStart.Date()
	openInstant := time.Date(year, month, day, openClock.Hour(), openClock.Minute(), openClock.Second(), 0, loc)
	closeInstant := time.Date(year, month, day, closeClock.Hour(), closeClock.Minute(), closeClock.Second(), 0, loc)
	if !closeInstant.After(openInstant) {
		return fmt.Errorf("invalid workshop operating hours: close_time %q must be after open_time %q", workshop.CloseTime, workshop.OpenTime)
	}

	if localStart.Before(openInstant) || localEnd.After(closeInstant) {
		return fmt.Errorf("%w: appointment slot must fall within %s-%s (%s) on a single local day",
			ErrOutsideBusinessHours, workshop.OpenTime, workshop.CloseTime, workshop.Timezone)
	}
	return nil
}

// WorkshopLocalDate returns the YYYY-MM-DD calendar date of the slot start in the workshop's timezone.
func (ts TimeSlot) WorkshopLocalDate(workshop Workshop) (string, error) {
	loc, err := loadWorkshopLocation(workshop.Timezone)
	if err != nil {
		return "", err
	}
	return ts.Start.In(loc).Format(time.DateOnly), nil
}

func loadWorkshopLocation(timezone string) (*time.Location, error) {
	if timezone == "" {
		return nil, fmt.Errorf("workshop timezone is required")
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return nil, fmt.Errorf("load workshop timezone %q: %w", timezone, err)
	}
	return loc, nil
}

func parseClockOfDay(raw string) (time.Time, error) {
	for _, layout := range []string{"15:04:05", "15:04"} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("expected HH:MM:SS or HH:MM")
}

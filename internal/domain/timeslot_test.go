package domain

import (
	"errors"
	"testing"
	"time"
)

func TestNewTimeSlot(t *testing.T) {
	start := time.Date(2027, 6, 15, 10, 0, 0, 0, time.FixedZone("BST", 3600))

	tests := []struct {
		name            string
		start           time.Time
		durationMinutes int
		wantStartUTC    time.Time
		wantEndUTC      time.Time
		wantErr         error
	}{
		{
			name:            "normalizes start and end to UTC",
			start:           start,
			durationMinutes: 60,
			wantStartUTC:    time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC),
			wantEndUTC:      time.Date(2027, 6, 15, 10, 0, 0, 0, time.UTC),
		},
		{
			name:            "zero start time rejected",
			start:           time.Time{},
			durationMinutes: 60,
			wantErr:         ErrValidation,
		},
		{
			name:            "zero duration rejected",
			start:           start,
			durationMinutes: 0,
			wantErr:         ErrValidation,
		},
		{
			name:            "negative duration rejected",
			start:           start,
			durationMinutes: -30,
			wantErr:         ErrValidation,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			slot, err := NewTimeSlot(tc.start, tc.durationMinutes)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected error %v, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !slot.Start.Equal(tc.wantStartUTC) || slot.Start.Location() != time.UTC {
				t.Fatalf("unexpected start: got %v (%v), want %v (UTC)", slot.Start, slot.Start.Location(), tc.wantStartUTC)
			}
			if !slot.End.Equal(tc.wantEndUTC) || slot.End.Location() != time.UTC {
				t.Fatalf("unexpected end: got %v (%v), want %v (UTC)", slot.End, slot.End.Location(), tc.wantEndUTC)
			}
		})
	}
}

func TestTimeSlotOverlaps(t *testing.T) {
	base := time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC)
	slot9to10 := TimeSlot{Start: base, End: base.Add(60 * time.Minute)}

	tests := []struct {
		name  string
		other TimeSlot
		want  bool
	}{
		{
			name:  "identical interval overlaps",
			other: TimeSlot{Start: base, End: base.Add(60 * time.Minute)},
			want:  true,
		},
		{
			name:  "partial overlap",
			other: TimeSlot{Start: base.Add(30 * time.Minute), End: base.Add(90 * time.Minute)},
			want:  true,
		},
		{
			name:  "contained interval overlaps",
			other: TimeSlot{Start: base.Add(15 * time.Minute), End: base.Add(45 * time.Minute)},
			want:  true,
		},
		{
			name:  "adjacent half-open interval after does not overlap",
			other: TimeSlot{Start: base.Add(60 * time.Minute), End: base.Add(120 * time.Minute)},
			want:  false,
		},
		{
			name:  "adjacent half-open interval before does not overlap",
			other: TimeSlot{Start: base.Add(-60 * time.Minute), End: base},
			want:  false,
		},
		{
			name:  "disjoint interval does not overlap",
			other: TimeSlot{Start: base.Add(180 * time.Minute), End: base.Add(240 * time.Minute)},
			want:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := slot9to10.Overlaps(tc.other); got != tc.want {
				t.Fatalf("Overlaps() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTimeSlotValidateFuture(t *testing.T) {
	now := time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		start   time.Time
		wantErr error
	}{
		{
			name:    "strictly in the future passes",
			start:   now.Add(time.Second),
			wantErr: nil,
		},
		{
			name:    "equal to now fails",
			start:   now,
			wantErr: ErrStartTimeInPast,
		},
		{
			name:    "before now fails",
			start:   now.Add(-time.Minute),
			wantErr: ErrStartTimeInPast,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			slot := TimeSlot{Start: tc.start, End: tc.start.Add(60 * time.Minute)}
			err := slot.ValidateFuture(now)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected %v, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestTimeSlotValidateWorkshopHours(t *testing.T) {
	london := Workshop{
		ID:        NewID(),
		Name:      "London Workshop",
		Timezone:  "Europe/London",
		OpenTime:  "08:00:00",
		CloseTime: "18:00:00",
	}
	hcm := Workshop{
		ID:        NewID(),
		Name:      "Ho Chi Minh Workshop",
		Timezone:  "Asia/Ho_Chi_Minh",
		OpenTime:  "08:00:00",
		CloseTime: "18:00:00",
	}

	tests := []struct {
		name      string
		workshop  Workshop
		start     time.Time
		duration  time.Duration
		wantErr   error
		expectAny bool
	}{
		{
			name:     "london winter exact open",
			workshop: london,
			start:    time.Date(2027, 1, 15, 8, 0, 0, 0, time.UTC),
			duration: 60 * time.Minute,
		},
		{
			name:     "london winter exact close",
			workshop: london,
			start:    time.Date(2027, 1, 15, 17, 0, 0, 0, time.UTC),
			duration: 60 * time.Minute,
		},
		{
			name:     "london winter before open",
			workshop: london,
			start:    time.Date(2027, 1, 15, 7, 59, 0, 0, time.UTC),
			duration: 60 * time.Minute,
			wantErr:  ErrOutsideBusinessHours,
		},
		{
			name:     "london winter past close",
			workshop: london,
			start:    time.Date(2027, 1, 15, 17, 30, 0, 0, time.UTC),
			duration: 60 * time.Minute,
			wantErr:  ErrOutsideBusinessHours,
		},
		{
			name:     "london winter spanning midnight",
			workshop: london,
			start:    time.Date(2027, 1, 15, 23, 30, 0, 0, time.UTC),
			duration: 60 * time.Minute,
			wantErr:  ErrOutsideBusinessHours,
		},
		{
			name:     "london summer BST exact open (07:00Z = 08:00 BST)",
			workshop: london,
			start:    time.Date(2027, 7, 15, 7, 0, 0, 0, time.UTC),
			duration: 60 * time.Minute,
		},
		{
			name:     "london summer BST exact close (16:00Z = 17:00 BST)",
			workshop: london,
			start:    time.Date(2027, 7, 15, 16, 0, 0, 0, time.UTC),
			duration: 60 * time.Minute,
		},
		{
			name:     "london summer BST past close (17:30Z = 18:30 BST)",
			workshop: london,
			start:    time.Date(2027, 7, 15, 17, 30, 0, 0, time.UTC),
			duration: 60 * time.Minute,
			wantErr:  ErrOutsideBusinessHours,
		},
		{
			name:     "ho chi minh valid UTC+7 morning (02:00Z = 09:00+07)",
			workshop: hcm,
			start:    time.Date(2027, 6, 15, 2, 0, 0, 0, time.UTC),
			duration: 60 * time.Minute,
		},
		{
			name:     "ho chi minh past close (11:30Z = 18:30+07)",
			workshop: hcm,
			start:    time.Date(2027, 6, 15, 11, 30, 0, 0, time.UTC),
			duration: 60 * time.Minute,
			wantErr:  ErrOutsideBusinessHours,
		},
		{
			name:      "invalid IANA timezone returns error",
			workshop:  Workshop{ID: NewID(), Timezone: "Mars/Olympus", OpenTime: "08:00:00", CloseTime: "18:00:00"},
			start:     time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC),
			duration:  60 * time.Minute,
			expectAny: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			slot := TimeSlot{Start: tc.start, End: tc.start.Add(tc.duration)}
			err := slot.ValidateWorkshopHours(tc.workshop)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected %v, got %v", tc.wantErr, err)
				}
				return
			}
			if tc.expectAny {
				if err == nil {
					t.Fatal("expected error for invalid timezone, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestTimeSlotWorkshopLocalDate(t *testing.T) {
	hcm := Workshop{Timezone: "Asia/Ho_Chi_Minh"}
	slot := TimeSlot{
		Start: time.Date(2027, 3, 10, 23, 30, 0, 0, time.UTC),
		End:   time.Date(2027, 3, 11, 0, 30, 0, 0, time.UTC),
	}

	got, err := slot.WorkshopLocalDate(hcm)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "2027-03-11" {
		t.Fatalf("WorkshopLocalDate() = %q, want %q", got, "2027-03-11")
	}
}

package service_test

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"car-service-scheduler/internal/domain"
	"car-service-scheduler/internal/service"
)

type fixedClock struct {
	now time.Time
}

func (c fixedClock) Now() time.Time {
	return c.now
}

type fakeRepository struct {
	findResults     []*domain.Appointment
	findErrors      []error
	findCalls       int
	loadCtxResult   *service.BookingContext
	loadCtxErr      error
	loadCtxCalls    int
	allocateResult  *domain.Appointment
	allocateErr     error
	allocateCalls   int
	lastAllocParams service.AllocateAppointmentParams
	getByIDResult   *domain.Appointment
	getByIDErr      error
	listResult      *service.ListAppointmentsResult
	listErr         error
	lastListFilter  service.ListAppointmentsFilter
	listCalls       int
	pingErr         error
}

func (f *fakeRepository) FindByIdempotencyKey(_ context.Context, _ string) (*domain.Appointment, error) {
	idx := f.findCalls
	f.findCalls++
	var appt *domain.Appointment
	var err error
	if idx < len(f.findResults) {
		appt = f.findResults[idx]
	}
	if idx < len(f.findErrors) {
		err = f.findErrors[idx]
	}
	return appt, err
}

func (f *fakeRepository) LoadBookingContext(_ context.Context, _, _, _ domain.ID) (*service.BookingContext, error) {
	f.loadCtxCalls++
	return f.loadCtxResult, f.loadCtxErr
}

func (f *fakeRepository) AllocateAndCreate(_ context.Context, params service.AllocateAppointmentParams) (*domain.Appointment, error) {
	f.allocateCalls++
	f.lastAllocParams = params
	return f.allocateResult, f.allocateErr
}

func (f *fakeRepository) GetByID(_ context.Context, _ domain.ID) (*domain.Appointment, error) {
	return f.getByIDResult, f.getByIDErr
}

func (f *fakeRepository) List(_ context.Context, filter service.ListAppointmentsFilter) (*service.ListAppointmentsResult, error) {
	f.listCalls++
	f.lastListFilter = filter
	return f.listResult, f.listErr
}

func (f *fakeRepository) Ping(_ context.Context) error {
	return f.pingErr
}

func mustID(t *testing.T, raw string) domain.ID {
	t.Helper()
	id, err := domain.ParseID(raw)
	if err != nil {
		t.Fatalf("parse uuid %q: %v", raw, err)
	}
	return id
}

func sampleBookingContext(t *testing.T) *service.BookingContext {
	t.Helper()
	workshopID := mustID(t, "11111111-1111-1111-1111-111111111111")
	customerID := mustID(t, "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa1")
	vehicleID := mustID(t, "22222222-2222-2222-2222-222222222222")
	serviceTypeID := mustID(t, "33333333-3333-3333-3333-333333333333")

	return &service.BookingContext{
		Workshop: domain.Workshop{
			ID:        workshopID,
			Name:      "London Central Service Workshop",
			Timezone:  "Europe/London",
			OpenTime:  "08:00:00",
			CloseTime: "18:00:00",
		},
		Customer: domain.Customer{
			ID:    customerID,
			Name:  "Alice Bennett",
			Email: "alice@example.com",
			Phone: "+44-20-7946-0101",
		},
		Vehicle: domain.Vehicle{
			ID:         vehicleID,
			CustomerID: customerID,
			VIN:        "1HGBH41JXMN109186",
			Make:       "Volkswagen",
			Model:      "Golf",
			Year:       2023,
		},
		ServiceType: domain.ServiceType{
			ID:              serviceTypeID,
			Code:            "OIL_CHANGE",
			Name:            "Routine Oil & Filter Service",
			DurationMinutes: 60,
			RequiredSkill:   "GENERAL_MAINTENANCE",
			RequiredBayType: domain.BayTypeStandard,
		},
	}
}

func TestComputeRequestHash(t *testing.T) {
	wID := domain.NewID()
	vID := domain.NewID()
	sID := domain.NewID()
	tUTC := time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC)
	tBST := time.Date(2027, 6, 15, 10, 0, 0, 0, time.FixedZone("BST", 3600))

	h1 := service.ComputeRequestHash(wID, vID, sID, tUTC)
	h2 := service.ComputeRequestHash(wID, vID, sID, tBST)

	if ok, _ := regexp.MatchString(`^[0-9a-f]{64}$`, h1); !ok {
		t.Fatalf("expected 64-char lowercase hex SHA-256, got %q", h1)
	}
	if h1 != h2 {
		t.Fatalf("expected equivalent instants in different offsets to produce identical hashes: %q vs %q", h1, h2)
	}
	if service.ComputeRequestHash(domain.NewID(), vID, sID, tUTC) == h1 {
		t.Fatal("expected different workshopID to change hash")
	}
	if service.ComputeRequestHash(wID, domain.NewID(), sID, tUTC) == h1 {
		t.Fatal("expected different vehicleID to change hash")
	}
	if service.ComputeRequestHash(wID, vID, domain.NewID(), tUTC) == h1 {
		t.Fatal("expected different serviceTypeID to change hash")
	}
	if service.ComputeRequestHash(wID, vID, sID, tUTC.Add(time.Minute)) == h1 {
		t.Fatal("expected different startTime to change hash")
	}
}

func TestBookAppointment_HappyPath(t *testing.T) {
	bctx := sampleBookingContext(t)
	start := time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC)
	clock := fixedClock{now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)}
	expectedAppt := &domain.Appointment{
		ID:          domain.NewID(),
		Status:      domain.AppointmentStatusConfirmed,
		StartTime:   start,
		EndTime:     start.Add(60 * time.Minute),
		Workshop:    bctx.Workshop,
		Customer:    bctx.Customer,
		Vehicle:     bctx.Vehicle,
		ServiceType: bctx.ServiceType,
	}

	repo := &fakeRepository{
		loadCtxResult:  bctx,
		allocateResult: expectedAppt,
	}
	svc := service.NewSchedulerService(repo, clock)

	res, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
		WorkshopID:     bctx.Workshop.ID,
		VehicleID:      bctx.Vehicle.ID,
		ServiceTypeID:  bctx.ServiceType.ID,
		StartTime:      start,
		IdempotencyKey: "req-key-1",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Replayed {
		t.Fatal("expected Replayed=false for new booking")
	}
	if res.Appointment.ID != expectedAppt.ID {
		t.Fatalf("unexpected appointment ID: got %v, want %v", res.Appointment.ID, expectedAppt.ID)
	}
	if res.Appointment.Customer.ID != bctx.Vehicle.CustomerID {
		t.Fatalf("expected customer derived from vehicle")
	}
	if repo.allocateCalls != 1 {
		t.Fatalf("expected AllocateAndCreate called once, got %d", repo.allocateCalls)
	}
	wantHash := service.ComputeRequestHash(bctx.Workshop.ID, bctx.Vehicle.ID, bctx.ServiceType.ID, start)
	if repo.lastAllocParams.RequestHash == "" || repo.lastAllocParams.RequestHash != wantHash {
		t.Fatalf("expected canonical RequestHash %q, got %q", wantHash, repo.lastAllocParams.RequestHash)
	}
}

func TestBookAppointment_ValidationAndNotFound(t *testing.T) {
	bctx := sampleBookingContext(t)
	clock := fixedClock{now: time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC)}

	t.Run("missing context entity returns ErrNotFound", func(t *testing.T) {
		repo := &fakeRepository{loadCtxErr: domain.ErrNotFound}
		svc := service.NewSchedulerService(repo, clock)

		_, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
			WorkshopID:    bctx.Workshop.ID,
			VehicleID:     bctx.Vehicle.ID,
			ServiceTypeID: bctx.ServiceType.ID,
			StartTime:     time.Date(2027, 6, 16, 9, 0, 0, 0, time.UTC),
		})
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
		if repo.allocateCalls != 0 {
			t.Fatalf("expected AllocateAndCreate not called, got %d", repo.allocateCalls)
		}
	})

	t.Run("start time not in future returns ErrStartTimeInPast", func(t *testing.T) {
		repo := &fakeRepository{loadCtxResult: bctx}
		svc := service.NewSchedulerService(repo, clock)

		_, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
			WorkshopID:    bctx.Workshop.ID,
			VehicleID:     bctx.Vehicle.ID,
			ServiceTypeID: bctx.ServiceType.ID,
			StartTime:     clock.Now(),
		})
		if !errors.Is(err, domain.ErrStartTimeInPast) {
			t.Fatalf("expected ErrStartTimeInPast, got %v", err)
		}
		if repo.allocateCalls != 0 {
			t.Fatalf("expected AllocateAndCreate not called, got %d", repo.allocateCalls)
		}
	})

	t.Run("outside workshop business hours returns ErrOutsideBusinessHours", func(t *testing.T) {
		repo := &fakeRepository{loadCtxResult: bctx}
		svc := service.NewSchedulerService(repo, clock)

		_, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
			WorkshopID:    bctx.Workshop.ID,
			VehicleID:     bctx.Vehicle.ID,
			ServiceTypeID: bctx.ServiceType.ID,
			StartTime:     time.Date(2027, 6, 16, 17, 30, 0, 0, time.UTC),
		})
		if !errors.Is(err, domain.ErrOutsideBusinessHours) {
			t.Fatalf("expected ErrOutsideBusinessHours, got %v", err)
		}
		if repo.allocateCalls != 0 {
			t.Fatalf("expected AllocateAndCreate not called, got %d", repo.allocateCalls)
		}
	})
}

func TestBookAppointment_IdempotencyInitialLookup(t *testing.T) {
	bctx := sampleBookingContext(t)
	start := time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC)
	hash := service.ComputeRequestHash(bctx.Workshop.ID, bctx.Vehicle.ID, bctx.ServiceType.ID, start)
	existing := &domain.Appointment{
		ID:             domain.NewID(),
		Status:         domain.AppointmentStatusConfirmed,
		IdempotencyKey: "key-1",
		RequestHash:    hash,
	}

	t.Run("matching hash replays without allocation", func(t *testing.T) {
		repo := &fakeRepository{findResults: []*domain.Appointment{existing}}
		svc := service.NewSchedulerService(repo, fixedClock{now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)})

		res, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
			WorkshopID:     bctx.Workshop.ID,
			VehicleID:      bctx.Vehicle.ID,
			ServiceTypeID:  bctx.ServiceType.ID,
			StartTime:      start,
			IdempotencyKey: "key-1",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !res.Replayed || res.Appointment.ID != existing.ID {
			t.Fatalf("expected replay of %v, got replayed=%v id=%v", existing.ID, res.Replayed, res.Appointment.ID)
		}
		if repo.loadCtxCalls != 0 || repo.allocateCalls != 0 {
			t.Fatalf("expected no context load or allocation on initial hit")
		}
	})

	t.Run("mismatched hash returns ErrIdempotencyKeyMismatch", func(t *testing.T) {
		mismatched := *existing
		mismatched.RequestHash = "different-hash"
		repo := &fakeRepository{findResults: []*domain.Appointment{&mismatched}}
		svc := service.NewSchedulerService(repo, fixedClock{now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)})

		_, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
			WorkshopID:     bctx.Workshop.ID,
			VehicleID:      bctx.Vehicle.ID,
			ServiceTypeID:  bctx.ServiceType.ID,
			StartTime:      start,
			IdempotencyKey: "key-1",
		})
		if !errors.Is(err, domain.ErrIdempotencyKeyMismatch) {
			t.Fatalf("expected ErrIdempotencyKeyMismatch, got %v", err)
		}
		if repo.loadCtxCalls != 0 || repo.allocateCalls != 0 {
			t.Fatalf("expected no context load or allocation on mismatch")
		}
	})
}

func TestBookAppointment_IdempotencyPostAllocationRecheck(t *testing.T) {
	bctx := sampleBookingContext(t)
	start := time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC)
	clock := fixedClock{now: time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)}
	hash := service.ComputeRequestHash(bctx.Workshop.ID, bctx.Vehicle.ID, bctx.ServiceType.ID, start)
	committed := &domain.Appointment{
		ID:             domain.NewID(),
		Status:         domain.AppointmentStatusConfirmed,
		IdempotencyKey: "race-key",
		RequestHash:    hash,
	}

	t.Run("initial miss then ErrNoAvailableBay rechecks primary and replays", func(t *testing.T) {
		repo := &fakeRepository{
			findResults:   []*domain.Appointment{nil, committed},
			findErrors:    []error{domain.ErrNotFound, nil},
			loadCtxResult: bctx,
			allocateErr:   domain.ErrNoAvailableBay,
		}
		svc := service.NewSchedulerService(repo, clock)

		res, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
			WorkshopID:     bctx.Workshop.ID,
			VehicleID:      bctx.Vehicle.ID,
			ServiceTypeID:  bctx.ServiceType.ID,
			StartTime:      start,
			IdempotencyKey: "race-key",
		})
		if err != nil {
			t.Fatalf("expected replay after conflict recheck, got err=%v", err)
		}
		if !res.Replayed || res.Appointment.ID != committed.ID {
			t.Fatalf("expected Replayed=true and ID=%v, got replayed=%v id=%v", committed.ID, res.Replayed, res.Appointment.ID)
		}
		if repo.findCalls != 2 {
			t.Fatalf("expected 2 primary key lookups, got %d", repo.findCalls)
		}
	})

	t.Run("ErrIdempotencyKeyDuplicate with matching hash replays", func(t *testing.T) {
		repo := &fakeRepository{
			findResults:   []*domain.Appointment{nil, committed},
			findErrors:    []error{domain.ErrNotFound, nil},
			loadCtxResult: bctx,
			allocateErr:   domain.ErrIdempotencyKeyDuplicate,
		}
		svc := service.NewSchedulerService(repo, clock)

		res, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
			WorkshopID:     bctx.Workshop.ID,
			VehicleID:      bctx.Vehicle.ID,
			ServiceTypeID:  bctx.ServiceType.ID,
			StartTime:      start,
			IdempotencyKey: "race-key",
		})
		if err != nil || !res.Replayed || res.Appointment.ID != committed.ID {
			t.Fatalf("expected replay on duplicate key recheck, got res=%+v err=%v", res, err)
		}
	})

	t.Run("ErrIdempotencyKeyDuplicate with mismatched hash returns mismatch", func(t *testing.T) {
		wrong := *committed
		wrong.RequestHash = "other-hash"
		repo := &fakeRepository{
			findResults:   []*domain.Appointment{nil, &wrong},
			findErrors:    []error{domain.ErrNotFound, nil},
			loadCtxResult: bctx,
			allocateErr:   domain.ErrIdempotencyKeyDuplicate,
		}
		svc := service.NewSchedulerService(repo, clock)

		_, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
			WorkshopID:     bctx.Workshop.ID,
			VehicleID:      bctx.Vehicle.ID,
			ServiceTypeID:  bctx.ServiceType.ID,
			StartTime:      start,
			IdempotencyKey: "race-key",
		})
		if !errors.Is(err, domain.ErrIdempotencyKeyMismatch) {
			t.Fatalf("expected ErrIdempotencyKeyMismatch, got %v", err)
		}
	})

	t.Run("ErrIdempotencyKeyDuplicate with no stored record returns internal error", func(t *testing.T) {
		repo := &fakeRepository{
			findResults:   []*domain.Appointment{nil, nil},
			findErrors:    []error{domain.ErrNotFound, domain.ErrNotFound},
			loadCtxResult: bctx,
			allocateErr:   domain.ErrIdempotencyKeyDuplicate,
		}
		svc := service.NewSchedulerService(repo, clock)

		_, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
			WorkshopID:     bctx.Workshop.ID,
			VehicleID:      bctx.Vehicle.ID,
			ServiceTypeID:  bctx.ServiceType.ID,
			StartTime:      start,
			IdempotencyKey: "race-key",
		})
		if err == nil {
			t.Fatal("expected internal error, got nil")
		}
		if errors.Is(err, domain.ErrIdempotencyKeyDuplicate) || errors.Is(err, domain.ErrIdempotencyKeyMismatch) || errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("expected generic internal error without leaking domain sentinel, got %v", err)
		}
	})

	t.Run("ErrBookingBusy or ErrVehicleConflict without stored key preserves original error", func(t *testing.T) {
		for _, allocErr := range []error{domain.ErrBookingBusy, domain.ErrVehicleConflict} {
			repo := &fakeRepository{
				findResults:   []*domain.Appointment{nil, nil},
				findErrors:    []error{domain.ErrNotFound, domain.ErrNotFound},
				loadCtxResult: bctx,
				allocateErr:   allocErr,
			}
			svc := service.NewSchedulerService(repo, clock)

			_, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
				WorkshopID:     bctx.Workshop.ID,
				VehicleID:      bctx.Vehicle.ID,
				ServiceTypeID:  bctx.ServiceType.ID,
				StartTime:      start,
				IdempotencyKey: "race-key",
			})
			if !errors.Is(err, allocErr) {
				t.Fatalf("expected %v, got %v", allocErr, err)
			}
		}
	})

	t.Run("without IdempotencyKey skips FindByIdempotencyKey", func(t *testing.T) {
		repo := &fakeRepository{
			loadCtxResult: bctx,
			allocateErr:   domain.ErrNoAvailableBay,
		}
		svc := service.NewSchedulerService(repo, clock)

		_, err := svc.BookAppointment(context.Background(), service.BookAppointmentCommand{
			WorkshopID:    bctx.Workshop.ID,
			VehicleID:     bctx.Vehicle.ID,
			ServiceTypeID: bctx.ServiceType.ID,
			StartTime:     start,
		})
		if !errors.Is(err, domain.ErrNoAvailableBay) {
			t.Fatalf("expected ErrNoAvailableBay, got %v", err)
		}
		if repo.findCalls != 0 {
			t.Fatalf("expected 0 FindByIdempotencyKey calls, got %d", repo.findCalls)
		}
	})
}

func TestGetListAndHealth(t *testing.T) {
	t.Run("GetAppointment propagates ErrNotFound", func(t *testing.T) {
		repo := &fakeRepository{getByIDErr: domain.ErrNotFound}
		svc := service.NewSchedulerService(repo, fixedClock{now: time.Now().UTC()})

		_, err := svc.GetAppointment(context.Background(), domain.NewID())
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})

	t.Run("ListAppointments defaults limit and validates inputs", func(t *testing.T) {
		repo := &fakeRepository{
			listResult: &service.ListAppointmentsResult{Limit: 20, Offset: 0, Total: 0},
		}
		svc := service.NewSchedulerService(repo, fixedClock{now: time.Now().UTC()})

		res, err := svc.ListAppointments(context.Background(), service.ListAppointmentsFilter{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.Limit != 20 || repo.lastListFilter.Limit != 20 {
			t.Fatalf("expected default limit 20, got res=%d filter=%d", res.Limit, repo.lastListFilter.Limit)
		}

		badDate := "15-06-2027"
		for _, bad := range []service.ListAppointmentsFilter{
			{Limit: -1},
			{Limit: 101},
			{Offset: -1},
			{Date: &badDate},
		} {
			if _, err := svc.ListAppointments(context.Background(), bad); !errors.Is(err, domain.ErrValidation) {
				t.Fatalf("expected ErrValidation for filter %+v, got %v", bad, err)
			}
		}
	})

	t.Run("CheckHealth delegates to repo.Ping", func(t *testing.T) {
		want := errors.New("db down")
		repo := &fakeRepository{pingErr: want}
		svc := service.NewSchedulerService(repo, fixedClock{now: time.Now().UTC()})

		if err := svc.CheckHealth(context.Background()); !errors.Is(err, want) {
			t.Fatalf("expected %v, got %v", want, err)
		}
	})
}

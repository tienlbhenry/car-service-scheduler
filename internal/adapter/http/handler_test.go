package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	httpadapter "car-service-scheduler/internal/adapter/http"
	"car-service-scheduler/internal/domain"
	"car-service-scheduler/internal/service"
)

type fakeScheduler struct {
	bookFn  func(ctx context.Context, cmd service.BookAppointmentCommand) (*service.BookAppointmentResult, error)
	getFn   func(ctx context.Context, id domain.ID) (*domain.Appointment, error)
	listFn  func(ctx context.Context, filter service.ListAppointmentsFilter) (*service.ListAppointmentsResult, error)
	healthE error
}

func (f *fakeScheduler) BookAppointment(ctx context.Context, cmd service.BookAppointmentCommand) (*service.BookAppointmentResult, error) {
	if f.bookFn != nil {
		return f.bookFn(ctx, cmd)
	}
	return nil, domain.ErrNotImplemented
}

func (f *fakeScheduler) GetAppointment(ctx context.Context, id domain.ID) (*domain.Appointment, error) {
	if f.getFn != nil {
		return f.getFn(ctx, id)
	}
	return nil, domain.ErrNotImplemented
}

func (f *fakeScheduler) ListAppointments(ctx context.Context, filter service.ListAppointmentsFilter) (*service.ListAppointmentsResult, error) {
	if f.listFn != nil {
		return f.listFn(ctx, filter)
	}
	return nil, domain.ErrNotImplemented
}

func (f *fakeScheduler) CheckHealth(_ context.Context) error {
	return f.healthE
}

func sampleAppointment() domain.Appointment {
	wID, _ := domain.ParseID("11111111-1111-1111-1111-111111111111")
	cID, _ := domain.ParseID("aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa1")
	vID, _ := domain.ParseID("22222222-2222-2222-2222-222222222222")
	stID, _ := domain.ParseID("33333333-3333-3333-3333-333333333333")
	bayID, _ := domain.ParseID("44444444-4444-4444-4444-444444444441")
	techID, _ := domain.ParseID("55555555-5555-5555-5555-555555555551")
	apptID, _ := domain.ParseID("66666666-6666-6666-6666-666666666666")
	start := time.Date(2027, 6, 15, 9, 0, 0, 0, time.UTC)

	return domain.Appointment{
		ID:        apptID,
		Status:    domain.AppointmentStatusConfirmed,
		StartTime: start,
		EndTime:   start.Add(60 * time.Minute),
		Workshop: domain.Workshop{
			ID:        wID,
			Name:      "London Central Service Workshop",
			Timezone:  "Europe/London",
			OpenTime:  "08:00:00",
			CloseTime: "18:00:00",
		},
		Customer: domain.Customer{
			ID:    cID,
			Name:  "Alice Secret",
			Email: "alice.secret@example.com",
			Phone: "+44-9999-8888",
		},
		Vehicle: domain.Vehicle{
			ID:         vID,
			CustomerID: cID,
			VIN:        "1HGBH41JXMN109186",
			Make:       "Volkswagen",
			Model:      "Golf",
			Year:       2023,
		},
		ServiceType: domain.ServiceType{
			ID:              stID,
			Code:            "OIL_CHANGE",
			Name:            "Routine Oil & Filter Service",
			DurationMinutes: 60,
			RequiredSkill:   "GENERAL_MAINTENANCE",
			RequiredBayType: domain.BayTypeStandard,
		},
		ServiceBay: domain.ServiceBay{
			ID:         bayID,
			WorkshopID: wID,
			Code:       "BAY-STD-1",
			BayType:    domain.BayTypeStandard,
			IsActive:   true,
		},
		Technician: domain.Technician{
			ID:         techID,
			WorkshopID: wID,
			Name:       "Daniel Mercer",
			Skills:     []string{"GENERAL_MAINTENANCE", "BRAKES_SUSPENSION"},
			IsActive:   true,
		},
		CreatedAt: start.Add(-time.Hour),
	}
}

func validBookingBody() string {
	return `{
		"workshop_id": "11111111-1111-1111-1111-111111111111",
		"vehicle_id": "22222222-2222-2222-2222-222222222222",
		"service_type_id": "33333333-3333-3333-3333-333333333333",
		"start_time": "2027-06-15T09:00:00Z"
	}`
}

func TestCreateAppointment_Created201(t *testing.T) {
	appt := sampleAppointment()
	sched := &fakeScheduler{
		bookFn: func(_ context.Context, cmd service.BookAppointmentCommand) (*service.BookAppointmentResult, error) {
			return &service.BookAppointmentResult{Appointment: appt, Replayed: false}, nil
		},
	}
	h := httpadapter.NewHandler(sched, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/appointments", strings.NewReader(validBookingBody()))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Fatal("expected X-Request-ID response header")
	}
	if rec.Header().Get("X-Idempotency-Replayed") != "" {
		t.Fatalf("did not expect X-Idempotency-Replayed on fresh booking")
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid JSON response: %v", err)
	}
	for _, field := range []string{"id", "status", "start_time", "end_time", "workshop", "customer", "vehicle", "service_type", "service_bay", "technician", "created_at"} {
		if _, ok := payload[field]; !ok {
			t.Fatalf("missing field %q in AppointmentDetail response", field)
		}
	}
}

func TestCreateAppointment_IdempotencyReplay200(t *testing.T) {
	appt := sampleAppointment()
	sched := &fakeScheduler{
		bookFn: func(_ context.Context, cmd service.BookAppointmentCommand) (*service.BookAppointmentResult, error) {
			if cmd.IdempotencyKey != "idem-123" {
				t.Fatalf("expected IdempotencyKey=idem-123, got %q", cmd.IdempotencyKey)
			}
			return &service.BookAppointmentResult{Appointment: appt, Replayed: true}, nil
		},
	}
	h := httpadapter.NewHandler(sched, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

	req := httptest.NewRequest(http.MethodPost, "/api/v1/appointments", strings.NewReader(validBookingBody()))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "idem-123")
	req.Header.Set("X-Request-ID", "req-custom-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 on replay, got %d", rec.Code)
	}
	if rec.Header().Get("X-Idempotency-Replayed") != "true" {
		t.Fatalf("expected X-Idempotency-Replayed=true, got %q", rec.Header().Get("X-Idempotency-Replayed"))
	}
	if rec.Header().Get("X-Request-ID") != "req-custom-1" {
		t.Fatalf("expected echoed X-Request-ID req-custom-1, got %q", rec.Header().Get("X-Request-ID"))
	}
}

func TestCreateAppointment_Validation400(t *testing.T) {
	sched := &fakeScheduler{}
	h := httpadapter.NewHandler(sched, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

	tests := []struct {
		name           string
		body           string
		idempotencyKey string
	}{
		{
			name: "malformed json",
			body: `{bad`,
		},
		{
			name: "unknown field customer_id rejected",
			body: `{
				"workshop_id": "11111111-1111-1111-1111-111111111111",
				"customer_id": "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaa1",
				"vehicle_id": "22222222-2222-2222-2222-222222222222",
				"service_type_id": "33333333-3333-3333-3333-333333333333",
				"start_time": "2027-06-15T09:00:00Z"
			}`,
		},
		{
			name: "missing required service_type_id",
			body: `{
				"workshop_id": "11111111-1111-1111-1111-111111111111",
				"vehicle_id": "22222222-2222-2222-2222-222222222222",
				"start_time": "2027-06-15T09:00:00Z"
			}`,
		},
		{
			name: "invalid uuid",
			body: `{
				"workshop_id": "not-a-uuid",
				"vehicle_id": "22222222-2222-2222-2222-222222222222",
				"service_type_id": "33333333-3333-3333-3333-333333333333",
				"start_time": "2027-06-15T09:00:00Z"
			}`,
		},
		{
			name: "invalid rfc3339 start_time",
			body: `{
				"workshop_id": "11111111-1111-1111-1111-111111111111",
				"vehicle_id": "22222222-2222-2222-2222-222222222222",
				"service_type_id": "33333333-3333-3333-3333-333333333333",
				"start_time": "2027-06-15 09:00:00"
			}`,
		},
		{
			name:           "idempotency key exceeds 128 chars",
			body:           validBookingBody(),
			idempotencyKey: strings.Repeat("a", 129),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/appointments", strings.NewReader(tc.body))
			if tc.idempotencyKey != "" {
				req.Header.Set("Idempotency-Key", tc.idempotencyKey)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d (body: %s)", rec.Code, rec.Body.String())
			}
			var errResp struct {
				Error struct {
					Code      string `json:"code"`
					Message   string `json:"message"`
					RequestID string `json:"request_id"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
				t.Fatalf("expected JSON error body, got %v", err)
			}
			if errResp.Error.Code != "VALIDATION_ERROR" || errResp.Error.RequestID == "" {
				t.Fatalf("unexpected error payload: %+v", errResp)
			}
		})
	}
}

func TestCreateAppointment_AllErrorMappings(t *testing.T) {
	tests := []struct {
		name       string
		svcErr     error
		wantStatus int
		wantCode   string
	}{
		{"validation", domain.ErrValidation, http.StatusBadRequest, "VALIDATION_ERROR"},
		{"not found", domain.ErrNotFound, http.StatusNotFound, "NOT_FOUND"},
		{"no available bay", domain.ErrNoAvailableBay, http.StatusConflict, "NO_AVAILABLE_BAY"},
		{"no qualified tech", domain.ErrNoQualifiedTechnician, http.StatusConflict, "NO_QUALIFIED_TECHNICIAN"},
		{"vehicle conflict", domain.ErrVehicleConflict, http.StatusConflict, "VEHICLE_CONFLICT"},
		{"idempotency mismatch", domain.ErrIdempotencyKeyMismatch, http.StatusConflict, "IDEMPOTENCY_KEY_MISMATCH"},
		{"start time in past", domain.ErrStartTimeInPast, http.StatusUnprocessableEntity, "START_TIME_IN_PAST"},
		{"outside business hours", domain.ErrOutsideBusinessHours, http.StatusUnprocessableEntity, "OUTSIDE_BUSINESS_HOURS"},
		{"booking busy", domain.ErrBookingBusy, http.StatusServiceUnavailable, "BOOKING_BUSY"},
		{"internal error hides details", errors.New("sql: secret connection string leaked"), http.StatusInternalServerError, "INTERNAL_ERROR"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sched := &fakeScheduler{
				bookFn: func(_ context.Context, _ service.BookAppointmentCommand) (*service.BookAppointmentResult, error) {
					return nil, tc.svcErr
				},
			}
			h := httpadapter.NewHandler(sched, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

			req := httptest.NewRequest(http.MethodPost, "/api/v1/appointments", strings.NewReader(validBookingBody()))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("expected HTTP %d, got %d (body: %s)", tc.wantStatus, rec.Code, rec.Body.String())
			}
			var errResp struct {
				Error struct {
					Code      string `json:"code"`
					Message   string `json:"message"`
					RequestID string `json:"request_id"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
				t.Fatalf("invalid error JSON: %v", err)
			}
			if errResp.Error.Code != tc.wantCode {
				t.Fatalf("expected error code %q, got %q", tc.wantCode, errResp.Error.Code)
			}
			if tc.wantCode == "INTERNAL_ERROR" && strings.Contains(rec.Body.String(), "secret connection string") {
				t.Fatalf("internal error message leaked raw cause: %s", rec.Body.String())
			}
		})
	}
}

func TestGetAppointmentByID(t *testing.T) {
	appt := sampleAppointment()
	sched := &fakeScheduler{
		getFn: func(_ context.Context, id domain.ID) (*domain.Appointment, error) {
			if id == appt.ID {
				return &appt, nil
			}
			return nil, domain.ErrNotFound
		},
	}
	h := httpadapter.NewHandler(sched, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

	t.Run("200 found", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/appointments/"+appt.ID.String(), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
	})

	t.Run("400 invalid uuid", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/appointments/not-a-uuid", nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
	})

	t.Run("404 missing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/appointments/"+domain.NewID().String(), nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", rec.Code)
		}
	})
}

func TestListAppointments(t *testing.T) {
	appt := sampleAppointment()
	sched := &fakeScheduler{
		listFn: func(_ context.Context, filter service.ListAppointmentsFilter) (*service.ListAppointmentsResult, error) {
			return &service.ListAppointmentsResult{
				Items:  []domain.Appointment{appt},
				Limit:  20,
				Offset: 0,
				Total:  1,
			}, nil
		},
	}
	h := httpadapter.NewHandler(sched, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

	t.Run("200 returns data and pagination", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/appointments?workshop_id=11111111-1111-1111-1111-111111111111&date=2027-06-15", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		var body struct {
			Data       []map[string]any `json:"data"`
			Pagination map[string]any   `json:"pagination"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("invalid list JSON: %v", err)
		}
		if len(body.Data) != 1 || body.Pagination["total"] != float64(1) {
			t.Fatalf("unexpected list response: %+v", body)
		}
	})

	for _, query := range []string{
		"workshop_id=bad",
		"vehicle_id=bad",
		"date=2027/06/15",
		"limit=0",
		"limit=101",
		"offset=-1",
	} {
		t.Run("400 invalid query "+query, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/appointments?"+query, nil))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 for %s, got %d", query, rec.Code)
			}
		})
	}
}

func TestHealthEndpoint(t *testing.T) {
	t.Run("200 ok when db up", func(t *testing.T) {
		h := httpadapter.NewHandler(&fakeScheduler{}, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"up"`) {
			t.Fatalf("expected 200 up, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("503 degraded when db down", func(t *testing.T) {
		h := httpadapter.NewHandler(&fakeScheduler{healthE: errors.New("ping failed")}, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"degraded"`) {
			t.Fatalf("expected 503 degraded, got %d (%s)", rec.Code, rec.Body.String())
		}
	})
}

func TestObservabilityMetricsAndNoPIILogs(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	appt := sampleAppointment()
	sched := &fakeScheduler{
		bookFn: func(_ context.Context, _ service.BookAppointmentCommand) (*service.BookAppointmentResult, error) {
			return &service.BookAppointmentResult{Appointment: appt, Replayed: false}, nil
		},
	}
	h := httpadapter.NewHandler(sched, logger, httpadapter.NewMetrics()).Routes()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/appointments", strings.NewReader(validBookingBody())))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec.Code)
	}

	rawLogs := logBuf.String()
	for _, pii := range []string{"Alice Secret", "alice.secret@example.com", "+44-9999-8888", "1HGBH41JXMN109186"} {
		if strings.Contains(rawLogs, pii) {
			t.Fatalf("log output leaked PII %q: %s", pii, rawLogs)
		}
	}

	var logRecord map[string]any
	firstLine := strings.Split(strings.TrimSpace(rawLogs), "\n")[0]
	if err := json.Unmarshal([]byte(firstLine), &logRecord); err != nil {
		t.Fatalf("expected structured JSON log, got %v (%q)", err, rawLogs)
	}
	for _, key := range []string{"request_id", "method", "path", "status", "latency_ms", "workshop_id", "appointment_id", "outcome"} {
		if _, ok := logRecord[key]; !ok {
			t.Fatalf("missing structured log field %q in %v", key, logRecord)
		}
	}

	metricsRec := httptest.NewRecorder()
	h.ServeHTTP(metricsRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if metricsRec.Code != http.StatusOK {
		t.Fatalf("expected /metrics 200, got %d", metricsRec.Code)
	}
	if ct := metricsRec.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("expected text/plain metrics content-type, got %q", ct)
	}
	body := metricsRec.Body.String()
	for _, metric := range []string{
		"http_requests_total",
		"http_request_duration_seconds",
		`appointments_booking_outcomes_total{outcome="confirmed"}`,
	} {
		if !strings.Contains(body, metric) {
			t.Fatalf("expected %q in /metrics output:\n%s", metric, body)
		}
	}
}

func TestRegression_AuditHardening(t *testing.T) {
	t.Run("unmatched route uses fixed label and does not leak raw path", func(t *testing.T) {
		var logBuf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
		h := httpadapter.NewHandler(&fakeScheduler{}, logger, httpadapter.NewMetrics()).Routes()

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/unknown/secret-vin-123", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected 404, got %d", rec.Code)
		}

		metricsRec := httptest.NewRecorder()
		h.ServeHTTP(metricsRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if strings.Contains(metricsRec.Body.String(), "secret-vin-123") {
			t.Fatalf("metrics leaked unmatched path: %s", metricsRec.Body.String())
		}
		if !strings.Contains(metricsRec.Body.String(), `path="unmatched"`) {
			t.Fatalf("expected fixed path=\"unmatched\" label in metrics:\n%s", metricsRec.Body.String())
		}
		if strings.Contains(logBuf.String(), "secret-vin-123") {
			t.Fatalf("log leaked unmatched path: %s", logBuf.String())
		}
	})

	t.Run("control characters in X-Request-ID are replaced", func(t *testing.T) {
		h := httpadapter.NewHandler(&fakeScheduler{}, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.Header.Set("X-Request-ID", "bad\tid\x00value")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		gotID := rec.Header().Get("X-Request-ID")
		if gotID == "" || strings.ContainsAny(gotID, "\t\x00") || gotID == "bad\tid\x00value" {
			t.Fatalf("expected sanitized generated X-Request-ID, got %q", gotID)
		}
	})

	t.Run("explicitly empty Idempotency-Key and empty date query return 400", func(t *testing.T) {
		h := httpadapter.NewHandler(&fakeScheduler{}, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

		req := httptest.NewRequest(http.MethodPost, "/api/v1/appointments", strings.NewReader(validBookingBody()))
		req.Header.Set("Idempotency-Key", "")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for empty Idempotency-Key header, got %d", rec.Code)
		}

		listRec := httptest.NewRecorder()
		h.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, "/api/v1/appointments?date=", nil))
		if listRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for empty date query param, got %d", listRec.Code)
		}
	})

	t.Run("sub-second RFC3339Nano precision is preserved in responses", func(t *testing.T) {
		appt := sampleAppointment()
		appt.StartTime = time.Date(2027, 6, 15, 9, 0, 0, 500_000_000, time.UTC)
		appt.EndTime = appt.StartTime.Add(60 * time.Minute)
		sched := &fakeScheduler{
			bookFn: func(_ context.Context, _ service.BookAppointmentCommand) (*service.BookAppointmentResult, error) {
				return &service.BookAppointmentResult{Appointment: appt}, nil
			},
		}
		h := httpadapter.NewHandler(sched, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/appointments", strings.NewReader(validBookingBody())))
		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "2027-06-15T09:00:00.5Z") || !strings.Contains(rec.Body.String(), "2027-06-15T10:00:00.5Z") {
			t.Fatalf("expected sub-second RFC3339Nano timestamps, got %s", rec.Body.String())
		}
	})

	t.Run("non-standard HTTP method is normalized to OTHER in metrics", func(t *testing.T) {
		h := httpadapter.NewHandler(&fakeScheduler{}, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("CUSTOM_METHOD_999", "/api/v1/appointments", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected 405, got %d", rec.Code)
		}

		metricsRec := httptest.NewRecorder()
		h.ServeHTTP(metricsRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		body := metricsRec.Body.String()
		if strings.Contains(body, "CUSTOM_METHOD_999") {
			t.Fatalf("metrics leaked arbitrary HTTP method: %s", body)
		}
		if !strings.Contains(body, `method="OTHER"`) {
			t.Fatalf("expected method=\"OTHER\" in metrics:\n%s", body)
		}
	})

	t.Run("malformed percent-encoding in list query returns 400", func(t *testing.T) {
		h := httpadapter.NewHandler(&fakeScheduler{}, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

		req := httptest.NewRequest(http.MethodGet, "/api/v1/appointments", nil)
		req.URL.RawQuery = "workshop_id=%ZZ"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for malformed query encoding, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
			t.Fatalf("expected VALIDATION_ERROR in response, got %s", rec.Body.String())
		}
	})

	t.Run("JSON responses include nosniff and no-store security headers", func(t *testing.T) {
		h := httpadapter.NewHandler(&fakeScheduler{}, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("expected X-Content-Type-Options=nosniff, got %q", got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("expected Cache-Control=no-store, got %q", got)
		}
	})

	t.Run("duplicate query parameters in list request return 400", func(t *testing.T) {
		h := httpadapter.NewHandler(&fakeScheduler{}, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)), httpadapter.NewMetrics()).Routes()

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/appointments?workshop_id=11111111-1111-1111-1111-111111111111&workshop_id=11111111-1111-1111-1111-111111111112", nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for duplicate workshop_id, got %d (body: %s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
			t.Fatalf("expected VALIDATION_ERROR in response, got %s", rec.Body.String())
		}
	})
}

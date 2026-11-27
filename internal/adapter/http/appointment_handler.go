package http

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"car-service-scheduler/internal/domain"
	"car-service-scheduler/internal/service"
)

const (
	maxIdempotencyKeyLen = 128
	requestTimeout       = 10 * time.Second
)

func (h *Handler) createAppointment(w http.ResponseWriter, r *http.Request) {
	meta := getRequestMeta(r.Context())

	idempotencyKey := ""
	if vals := r.Header.Values("Idempotency-Key"); len(vals) > 0 {
		if len(vals) > 1 {
			h.recordBookingFailure(meta, "validation_error")
			writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", "only one Idempotency-Key header is allowed", meta.RequestID)
			return
		}
		trimmed := strings.TrimSpace(vals[0])
		if trimmed == "" || len(vals[0]) > maxIdempotencyKeyLen {
			h.recordBookingFailure(meta, "validation_error")
			writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", "Idempotency-Key must be between 1 and 128 non-whitespace characters", meta.RequestID)
			return
		}
		idempotencyKey = trimmed
	}

	var req createAppointmentRequest
	if err := decodeStrictJSON(w, r, &req); err != nil {
		h.recordBookingFailure(meta, "validation_error")
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), meta.RequestID)
		return
	}

	workshopID, err := parseRequiredUUID(req.WorkshopID, "workshop_id")
	if err != nil {
		h.recordBookingFailure(meta, "validation_error")
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), meta.RequestID)
		return
	}
	meta.WorkshopID = workshopID.String()

	vehicleID, err := parseRequiredUUID(req.VehicleID, "vehicle_id")
	if err != nil {
		h.recordBookingFailure(meta, "validation_error")
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), meta.RequestID)
		return
	}

	serviceTypeID, err := parseRequiredUUID(req.ServiceTypeID, "service_type_id")
	if err != nil {
		h.recordBookingFailure(meta, "validation_error")
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), meta.RequestID)
		return
	}

	if strings.TrimSpace(req.StartTime) == "" {
		h.recordBookingFailure(meta, "validation_error")
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", "start_time is required", meta.RequestID)
		return
	}
	startTime, err := time.Parse(time.RFC3339Nano, req.StartTime)
	if err != nil {
		h.recordBookingFailure(meta, "validation_error")
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", "start_time must be a valid RFC3339 timestamp", meta.RequestID)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	res, err := h.scheduler.BookAppointment(ctx, service.BookAppointmentCommand{
		WorkshopID:     workshopID,
		VehicleID:      vehicleID,
		ServiceTypeID:  serviceTypeID,
		StartTime:      startTime,
		IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		status, code, msg, outcome := mapDomainError(err)
		if status == http.StatusInternalServerError {
			h.logger.ErrorContext(r.Context(), "create appointment failed",
				slog.String("request_id", meta.RequestID),
				slog.String("workshop_id", meta.WorkshopID),
				slog.String("error", err.Error()),
			)
		}
		h.recordBookingFailure(meta, outcome)
		writeErrorJSON(w, status, code, msg, meta.RequestID)
		return
	}

	meta.AppointmentID = res.Appointment.ID.String()
	status := http.StatusCreated
	outcome := "confirmed"
	if res.Replayed {
		w.Header().Set("X-Idempotency-Replayed", "true")
		status = http.StatusOK
		outcome = "replayed"
	}
	meta.Outcome = outcome
	h.metrics.RecordBookingOutcome(outcome)

	writeJSON(w, status, toAppointmentDetailResponse(res.Appointment))
}

func (h *Handler) getAppointmentByID(w http.ResponseWriter, r *http.Request) {
	meta := getRequestMeta(r.Context())

	id, err := domain.ParseID(r.PathValue("id"))
	if err != nil {
		meta.Outcome = "validation_error"
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", "id must be a valid UUID", meta.RequestID)
		return
	}
	meta.AppointmentID = id.String()

	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	appt, err := h.scheduler.GetAppointment(ctx, id)
	if err != nil {
		status, code, msg, outcome := mapDomainError(err)
		if status == http.StatusInternalServerError {
			h.logger.ErrorContext(r.Context(), "get appointment failed",
				slog.String("request_id", meta.RequestID),
				slog.String("appointment_id", meta.AppointmentID),
				slog.String("error", err.Error()),
			)
		}
		meta.Outcome = outcome
		writeErrorJSON(w, status, code, msg, meta.RequestID)
		return
	}

	meta.WorkshopID = appt.Workshop.ID.String()
	meta.Outcome = "ok"
	writeJSON(w, http.StatusOK, toAppointmentDetailResponse(*appt))
}

func (h *Handler) listAppointments(w http.ResponseWriter, r *http.Request) {
	meta := getRequestMeta(r.Context())
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		meta.Outcome = "validation_error"
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid query string encoding", meta.RequestID)
		return
	}

	var filter service.ListAppointmentsFilter

	if raw, ok, err := singleQueryParam(q, "workshop_id"); err != nil {
		meta.Outcome = "validation_error"
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), meta.RequestID)
		return
	} else if ok {
		id, err := domain.ParseID(raw)
		if err != nil {
			meta.Outcome = "validation_error"
			writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", "workshop_id must be a valid UUID", meta.RequestID)
			return
		}
		filter.WorkshopID = &id
		meta.WorkshopID = id.String()
	}

	if raw, ok, err := singleQueryParam(q, "vehicle_id"); err != nil {
		meta.Outcome = "validation_error"
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), meta.RequestID)
		return
	} else if ok {
		id, err := domain.ParseID(raw)
		if err != nil {
			meta.Outcome = "validation_error"
			writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", "vehicle_id must be a valid UUID", meta.RequestID)
			return
		}
		filter.VehicleID = &id
	}

	if raw, ok, err := singleQueryParam(q, "date"); err != nil {
		meta.Outcome = "validation_error"
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), meta.RequestID)
		return
	} else if ok {
		if _, err := time.Parse(time.DateOnly, raw); err != nil {
			meta.Outcome = "validation_error"
			writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", "date must be in YYYY-MM-DD format", meta.RequestID)
			return
		}
		filter.Date = &raw
	}

	filter.Limit = 20
	if raw, ok, err := singleQueryParam(q, "limit"); err != nil {
		meta.Outcome = "validation_error"
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), meta.RequestID)
		return
	} else if ok {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 100 {
			meta.Outcome = "validation_error"
			writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", "limit must be between 1 and 100", meta.RequestID)
			return
		}
		filter.Limit = limit
	}

	if raw, ok, err := singleQueryParam(q, "offset"); err != nil {
		meta.Outcome = "validation_error"
		writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", err.Error(), meta.RequestID)
		return
	} else if ok {
		offset, err := strconv.Atoi(raw)
		if err != nil || offset < 0 {
			meta.Outcome = "validation_error"
			writeErrorJSON(w, http.StatusBadRequest, "VALIDATION_ERROR", "offset must be a non-negative integer", meta.RequestID)
			return
		}
		filter.Offset = offset
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	res, err := h.scheduler.ListAppointments(ctx, filter)
	if err != nil {
		status, code, msg, outcome := mapDomainError(err)
		if status == http.StatusInternalServerError {
			h.logger.ErrorContext(r.Context(), "list appointments failed",
				slog.String("request_id", meta.RequestID),
				slog.String("workshop_id", meta.WorkshopID),
				slog.String("error", err.Error()),
			)
		}
		meta.Outcome = outcome
		writeErrorJSON(w, status, code, msg, meta.RequestID)
		return
	}

	items := make([]appointmentDetailResponse, 0, len(res.Items))
	for _, appt := range res.Items {
		items = append(items, toAppointmentDetailResponse(appt))
	}

	meta.Outcome = "ok"
	writeJSON(w, http.StatusOK, appointmentListResponse{
		Data: items,
		Pagination: paginationResponse{
			Limit:  res.Limit,
			Offset: res.Offset,
			Total:  res.Total,
		},
	})
}

func (h *Handler) recordBookingFailure(meta *requestMeta, outcome string) {
	meta.Outcome = outcome
	h.metrics.RecordBookingOutcome(outcome)
}

func singleQueryParam(q url.Values, name string) (string, bool, error) {
	vals, ok := q[name]
	if !ok {
		return "", false, nil
	}
	if len(vals) > 1 {
		return "", true, errors.New("only one " + name + " query parameter is allowed")
	}
	return vals[0], true, nil
}

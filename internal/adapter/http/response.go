package http

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"car-service-scheduler/internal/domain"
)

const maxRequestBodyBytes = 1 << 20

type errorResponse struct {
	Error errorDetailResponse `json:"error"`
}

type errorDetailResponse struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid JSON request body")
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func parseRequiredUUID(raw, field string) (domain.ID, error) {
	if strings.TrimSpace(raw) == "" {
		return domain.ID{}, errors.New(field + " is required")
	}
	id, err := domain.ParseID(raw)
	if err != nil {
		return domain.ID{}, errors.New(field + " must be a valid UUID")
	}
	return id, nil
}

func mapDomainError(err error) (status int, code string, message string, outcome string) {
	switch {
	case errors.Is(err, domain.ErrValidation):
		return http.StatusBadRequest, "VALIDATION_ERROR", "request validation failed", "validation_error"
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound, "NOT_FOUND", "requested resource not found", "not_found"
	case errors.Is(err, domain.ErrNoAvailableBay):
		return http.StatusConflict, "NO_AVAILABLE_BAY", "no active service bay of required type is available for the requested time slot", "no_available_bay"
	case errors.Is(err, domain.ErrNoQualifiedTechnician):
		return http.StatusConflict, "NO_QUALIFIED_TECHNICIAN", "no active technician with the required skill is available for the requested time slot", "no_qualified_technician"
	case errors.Is(err, domain.ErrVehicleConflict):
		return http.StatusConflict, "VEHICLE_CONFLICT", "vehicle already has a confirmed appointment during the requested time slot", "vehicle_conflict"
	case errors.Is(err, domain.ErrIdempotencyKeyMismatch):
		return http.StatusConflict, "IDEMPOTENCY_KEY_MISMATCH", "idempotency key was already used with a different booking payload", "idempotency_mismatch"
	case errors.Is(err, domain.ErrStartTimeInPast):
		return http.StatusUnprocessableEntity, "START_TIME_IN_PAST", "start_time must be in the future", "start_time_in_past"
	case errors.Is(err, domain.ErrOutsideBusinessHours):
		return http.StatusUnprocessableEntity, "OUTSIDE_BUSINESS_HOURS", "appointment slot must fall within workshop operating hours on a single local day", "outside_business_hours"
	case errors.Is(err, domain.ErrBookingBusy):
		return http.StatusServiceUnavailable, "BOOKING_BUSY", "booking is temporarily busy, please retry", "booking_busy"
	default:
		return http.StatusInternalServerError, "INTERNAL_ERROR", "an unexpected error occurred", "internal_error"
	}
}

func writeErrorJSON(w http.ResponseWriter, status int, code, message, requestID string) {
	writeJSON(w, status, errorResponse{
		Error: errorDetailResponse{
			Code:      code,
			Message:   message,
			RequestID: requestID,
		},
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

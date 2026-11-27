package http

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"car-service-scheduler/internal/domain"
)

const maxRequestIDLength = 128

type requestMetaKey struct{}

type requestMeta struct {
	RequestID     string
	WorkshopID    string
	AppointmentID string
	Outcome       string
}

func getRequestMeta(ctx context.Context) *requestMeta {
	if meta, ok := ctx.Value(requestMetaKey{}).(*requestMeta); ok && meta != nil {
		return meta
	}
	return &requestMeta{}
}

type responseRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (rr *responseRecorder) WriteHeader(code int) {
	if rr.wroteHeader {
		return
	}
	rr.status = code
	rr.wroteHeader = true
	rr.ResponseWriter.WriteHeader(code)
}

func (rr *responseRecorder) Write(p []byte) (int, error) {
	if !rr.wroteHeader {
		rr.WriteHeader(http.StatusOK)
	}
	return rr.ResponseWriter.Write(p)
}

func (h *Handler) withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if !isValidRequestID(reqID) {
			reqID = domain.NewID().String()
		}

		meta := &requestMeta{RequestID: reqID}
		w.Header().Set("X-Request-ID", reqID)
		ctx := context.WithValue(r.Context(), requestMetaKey{}, meta)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func isValidRequestID(s string) bool {
	if len(s) == 0 || len(s) > maxRequestIDLength {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

func (h *Handler) withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(http.ErrAbortHandler)
				}
				meta := getRequestMeta(r.Context())
				pathLabel := normalizedRoutePattern(r)
				if meta.Outcome == "" {
					meta.Outcome = "internal_error"
				}
				if r.Method == http.MethodPost && pathLabel == "/api/v1/appointments" {
					h.metrics.RecordBookingOutcome("internal_error")
				}
				h.logger.ErrorContext(r.Context(), "panic recovered",
					slog.String("request_id", meta.RequestID),
					slog.String("method", r.Method),
					slog.String("path", pathLabel),
				)
				if rr, ok := w.(*responseRecorder); ok && rr.wroteHeader {
					return
				}
				writeErrorJSON(w, http.StatusInternalServerError, "INTERNAL_ERROR", "an unexpected error occurred", meta.RequestID)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) withObservability(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}

		next.ServeHTTP(rec, r)

		duration := time.Since(start)
		methodLabel := normalizedHTTPMethod(r.Method)
		pathLabel := normalizedRoutePattern(r)
		h.metrics.RecordHTTPRequest(methodLabel, pathLabel, rec.status, duration)

		meta := getRequestMeta(r.Context())
		outcome := meta.Outcome
		if outcome == "" {
			if rec.status >= http.StatusBadRequest {
				outcome = "error"
			} else {
				outcome = "ok"
			}
		}

		h.logger.InfoContext(r.Context(), "http request",
			slog.String("request_id", meta.RequestID),
			slog.String("method", methodLabel),
			slog.String("path", pathLabel),
			slog.Int("status", rec.status),
			slog.Float64("latency_ms", float64(duration.Microseconds())/1000.0),
			slog.String("workshop_id", meta.WorkshopID),
			slog.String("appointment_id", meta.AppointmentID),
			slog.String("outcome", outcome),
		)
	})
}

func normalizedHTTPMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodHead, http.MethodOptions:
		return method
	default:
		return "OTHER"
	}
}

func normalizedRoutePattern(r *http.Request) string {
	if r.Pattern != "" {
		if _, path, ok := strings.Cut(r.Pattern, " "); ok && path != "" {
			return path
		}
		return r.Pattern
	}
	return "unmatched"
}

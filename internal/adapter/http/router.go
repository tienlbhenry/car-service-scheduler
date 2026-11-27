package http

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"car-service-scheduler/internal/service"
)

const healthCheckTimeout = 3 * time.Second

// Handler exposes the REST API endpoints over net/http.
type Handler struct {
	scheduler service.Scheduler
	logger    *slog.Logger
	metrics   *Metrics
}

// NewHandler constructs an HTTP Handler wired to the core Scheduler service.
func NewHandler(scheduler service.Scheduler, logger *slog.Logger, metrics *Metrics) *Handler {
	if logger == nil {
		logger = slog.Default()
	}
	if metrics == nil {
		metrics = NewMetrics()
	}
	return &Handler{
		scheduler: scheduler,
		logger:    logger,
		metrics:   metrics,
	}
}

// Routes registers all 5 API endpoints on a standard library ServeMux wrapped with observability middleware.
func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/appointments", h.createAppointment)
	mux.HandleFunc("GET /api/v1/appointments", h.listAppointments)
	mux.HandleFunc("GET /api/v1/appointments/{id}", h.getAppointmentByID)
	mux.HandleFunc("GET /health", h.health)
	mux.Handle("GET /metrics", h.metrics)
	return h.withRequestID(h.withObservability(h.withRecovery(mux)))
}

type healthResponse struct {
	Status   string `json:"status"`
	Database string `json:"database"`
}

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	meta := getRequestMeta(r.Context())

	ctx, cancel := context.WithTimeout(r.Context(), healthCheckTimeout)
	defer cancel()

	if err := h.scheduler.CheckHealth(ctx); err != nil {
		meta.Outcome = "degraded"
		h.logger.WarnContext(r.Context(), "health check failed",
			slog.String("request_id", meta.RequestID),
			slog.String("error", err.Error()),
		)
		writeJSON(w, http.StatusServiceUnavailable, healthResponse{
			Status:   "degraded",
			Database: "down",
		})
		return
	}

	meta.Outcome = "ok"
	writeJSON(w, http.StatusOK, healthResponse{
		Status:   "ok",
		Database: "up",
	})
}

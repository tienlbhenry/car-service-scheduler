package http

import (
	"log/slog"
	"net/http"

	"car-service-scheduler/internal/service"
)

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

// Routes registers all 5 API endpoints on a standard library ServeMux.
func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/appointments", h.notImplemented)
	mux.HandleFunc("GET /api/v1/appointments", h.notImplemented)
	mux.HandleFunc("GET /api/v1/appointments/{id}", h.notImplemented)
	mux.HandleFunc("GET /health", h.notImplemented)
	mux.Handle("GET /metrics", h.metrics)
	return mux
}

func (h *Handler) notImplemented(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, http.StatusText(http.StatusNotImplemented), http.StatusNotImplemented)
}

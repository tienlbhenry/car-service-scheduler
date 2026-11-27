package http

import "net/http"

// Metrics records and renders HTTP and booking-outcome metrics in Prometheus text format.
type Metrics struct{}

// NewMetrics creates a new Metrics registry.
func NewMetrics() *Metrics {
	return &Metrics{}
}

// ServeHTTP writes Prometheus text exposition metrics.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	http.Error(w, http.StatusText(http.StatusNotImplemented), http.StatusNotImplemented)
}

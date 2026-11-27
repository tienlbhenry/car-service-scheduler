package http

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}

type requestKey struct {
	method string
	path   string
	status int
}

type routeKey struct {
	method string
	path   string
}

type histogramSeries struct {
	buckets []uint64
	sum     float64
	count   uint64
}

// Metrics records and renders HTTP and booking-outcome metrics in Prometheus text format.
type Metrics struct {
	mu              sync.Mutex
	httpRequests    map[requestKey]uint64
	httpDurations   map[routeKey]*histogramSeries
	bookingOutcomes map[string]uint64
}

// NewMetrics creates a new Metrics registry.
func NewMetrics() *Metrics {
	return &Metrics{
		httpRequests:    make(map[requestKey]uint64),
		httpDurations:   make(map[routeKey]*histogramSeries),
		bookingOutcomes: make(map[string]uint64),
	}
}

// RecordHTTPRequest increments request counters and observes request duration in seconds.
func (m *Metrics) RecordHTTPRequest(method, path string, status int, duration time.Duration) {
	if m == nil {
		return
	}

	secs := duration.Seconds()

	m.mu.Lock()
	defer m.mu.Unlock()

	m.httpRequests[requestKey{method: method, path: path, status: status}]++

	rk := routeKey{method: method, path: path}
	series, ok := m.httpDurations[rk]
	if !ok {
		series = &histogramSeries{buckets: make([]uint64, len(durationBuckets))}
		m.httpDurations[rk] = series
	}
	for i, bound := range durationBuckets {
		if secs <= bound {
			series.buckets[i]++
		}
	}
	series.sum += secs
	series.count++
}

// RecordBookingOutcome increments the booking outcome counter for the given outcome label.
func (m *Metrics) RecordBookingOutcome(outcome string) {
	if m == nil || outcome == "" {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.bookingOutcomes[outcome]++
}

// ServeHTTP writes Prometheus text exposition metrics.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	reqKeys := make([]requestKey, 0, len(m.httpRequests))
	for k := range m.httpRequests {
		reqKeys = append(reqKeys, k)
	}
	sort.Slice(reqKeys, func(i, j int) bool {
		if reqKeys[i].method != reqKeys[j].method {
			return reqKeys[i].method < reqKeys[j].method
		}
		if reqKeys[i].path != reqKeys[j].path {
			return reqKeys[i].path < reqKeys[j].path
		}
		return reqKeys[i].status < reqKeys[j].status
	})
	reqSnapshot := make(map[requestKey]uint64, len(reqKeys))
	for _, k := range reqKeys {
		reqSnapshot[k] = m.httpRequests[k]
	}

	durKeys := make([]routeKey, 0, len(m.httpDurations))
	for k := range m.httpDurations {
		durKeys = append(durKeys, k)
	}
	sort.Slice(durKeys, func(i, j int) bool {
		if durKeys[i].method != durKeys[j].method {
			return durKeys[i].method < durKeys[j].method
		}
		return durKeys[i].path < durKeys[j].path
	})
	durSnapshot := make(map[routeKey]histogramSeries, len(durKeys))
	for _, k := range durKeys {
		s := m.httpDurations[k]
		bucketsCopy := make([]uint64, len(s.buckets))
		copy(bucketsCopy, s.buckets)
		durSnapshot[k] = histogramSeries{buckets: bucketsCopy, sum: s.sum, count: s.count}
	}

	outcomeKeys := make([]string, 0, len(m.bookingOutcomes))
	for k := range m.bookingOutcomes {
		outcomeKeys = append(outcomeKeys, k)
	}
	sort.Strings(outcomeKeys)
	outcomeSnapshot := make(map[string]uint64, len(outcomeKeys))
	for _, k := range outcomeKeys {
		outcomeSnapshot[k] = m.bookingOutcomes[k]
	}
	m.mu.Unlock()

	var b strings.Builder

	b.WriteString("# HELP http_requests_total Total number of HTTP requests processed.\n")
	b.WriteString("# TYPE http_requests_total counter\n")
	for _, k := range reqKeys {
		fmt.Fprintf(&b, "http_requests_total{method=\"%s\",path=\"%s\",status=\"%s\"} %d\n",
			promEscapeLabel(k.method), promEscapeLabel(k.path), strconv.Itoa(k.status), reqSnapshot[k])
	}

	b.WriteString("# HELP http_request_duration_seconds HTTP request latency in seconds.\n")
	b.WriteString("# TYPE http_request_duration_seconds histogram\n")
	for _, k := range durKeys {
		s := durSnapshot[k]
		methodEsc := promEscapeLabel(k.method)
		pathEsc := promEscapeLabel(k.path)
		for i, bound := range durationBuckets {
			fmt.Fprintf(&b, "http_request_duration_seconds_bucket{method=\"%s\",path=\"%s\",le=\"%s\"} %d\n",
				methodEsc, pathEsc, strconv.FormatFloat(bound, 'g', -1, 64), s.buckets[i])
		}
		fmt.Fprintf(&b, "http_request_duration_seconds_bucket{method=\"%s\",path=\"%s\",le=\"+Inf\"} %d\n",
			methodEsc, pathEsc, s.count)
		fmt.Fprintf(&b, "http_request_duration_seconds_sum{method=\"%s\",path=\"%s\"} %s\n",
			methodEsc, pathEsc, strconv.FormatFloat(s.sum, 'f', 6, 64))
		fmt.Fprintf(&b, "http_request_duration_seconds_count{method=\"%s\",path=\"%s\"} %d\n",
			methodEsc, pathEsc, s.count)
	}

	b.WriteString("# HELP appointments_booking_outcomes_total Total booking request outcomes.\n")
	b.WriteString("# TYPE appointments_booking_outcomes_total counter\n")
	for _, k := range outcomeKeys {
		fmt.Fprintf(&b, "appointments_booking_outcomes_total{outcome=\"%s\"} %d\n",
			promEscapeLabel(k), outcomeSnapshot[k])
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

func promEscapeLabel(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

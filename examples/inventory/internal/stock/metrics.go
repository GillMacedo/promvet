// Package stock is a made-up inventory service whose metrics are all
// correct. promvet must stay quiet on it.
package stock

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var requestLabels = []string{"route", "code"}

const namespace = "inventory"

// Metrics holds the service's metrics, registered on one registry.
type Metrics struct {
	requests *prometheus.CounterVec
	latency  *prometheus.HistogramVec
	reserved prometheus.Gauge
	retries  prometheus.Counter
}

// NewMetrics creates the metrics and registers them on reg.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	f := promauto.With(reg)
	m := &Metrics{
		requests: f.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "requests_total",
			Help:      "Requests by route and status code.",
		}, requestLabels),
		latency: f.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "request_duration_seconds",
			Help:      "Request latency.",
		}, []string{"route"}),
		reserved: f.NewGauge(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "reserved_items",
			Help:      "Items held for open orders.",
		}),
		retries: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "supplier_retries_total",
			Help:      "Supplier calls retried.",
		}),
	}
	reg.MustRegister(m.retries)
	return m
}

// Handle records one request.
func (m *Metrics) Handle(route, code string, seconds float64) {
	m.requests.WithLabelValues(route, code).Inc()
	m.requests.With(prometheus.Labels{"route": route, "code": code})
	m.latency.WithLabelValues(route).Observe(seconds)
}

// Reserve changes the number of reserved items.
func (m *Metrics) Reserve(n int) { m.reserved.Add(float64(n)) }

// Retry counts a supplier retry.
func (m *Metrics) Retry() { m.retries.Inc() }

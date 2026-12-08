// Package orders is a made-up checkout service used to show what promvet
// reports. Every metric below has a mistake that the Go compiler accepts.
package orders

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	requests = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "checkout",
		Name:      "requests_total",
		Help:      "Checkout requests by route and status code.",
	}, []string{"route", "code"})

	// "le" is reserved for histogram buckets.
	latency = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "checkout",
		Name:      "request_duration_seconds",
		Help:      "Checkout request latency.",
	}, []string{"route", "le"})

	// Created but never registered.
	retries = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: "checkout",
		Name:      "payment_retries_total",
		Help:      "Payment calls retried.",
	})

	// Registered but never set.
	queueDepth = promauto.NewGauge(prometheus.GaugeOpts{
		Namespace: "checkout",
		Name:      "queue_depth",
		Help:      "Orders waiting for payment.",
	})
)

// Handle records one request. The error path forgets the status code.
func Handle(route string, code string, err error) {
	if err != nil {
		requests.WithLabelValues(route).Inc()
		return
	}
	requests.WithLabelValues(route, code).Inc()
}

// Refund records a refund request without its status code.
func Refund() {
	requests.With(prometheus.Labels{"route": "/refund"}).Inc()
}

// Observe records a latency, with the latency bucket name as a label.
func Observe(route string, seconds float64) {
	latency.WithLabelValues(route, "fast").Observe(seconds)
}

// Retry counts a payment retry.
func Retry() {
	retries.Inc()
}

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
		H
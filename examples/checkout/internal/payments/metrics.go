// Package payments is part of the made-up checkout service.
package payments

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// The same name as orders' requests counter, with other labels.
var requests = promauto.NewCounterVec(prometheus.CounterOpts{
	Namespace: "checkout",
	Name:      "requests_total",
	Help:      "Payment provider requests.",
}, []string{"provider"})

var balanceDesc = prometheus.NewDesc(
	"checkout_provider_balance",
	"Balance held at each payment provider.",
	[]string{"provider", "currency"}, nil,
)

// Charge records one provider request.
func Charge(provider string) {
	requests.WithLabelValues(provider).Inc()
}

// BalanceCollector reports provider balances when /metrics is scraped.
type BalanceCollector struct {
	Balances map[string]float64
}

// Describe implements prometheus.Collector.
func (c BalanceCollector) Describe(ch chan<- *prometheus.Desc) { ch <- balanceDesc }

// Collect implements prometheus.Collector. It forgets the currency.
func (c BalanceCollector) Collect(ch chan<- prometheus.Metric) {
	for provider, v := range c.Balances {
		ch <- prometheus.MustNewConstMetric(balanceDesc, prometheus.GaugeValue, v, provider)
	}
}

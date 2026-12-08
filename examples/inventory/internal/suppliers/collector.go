// Package suppliers reports supplier stock levels when scraped.
package suppliers

import "github.com/prometheus/client_golang/prometheus"

var levelDesc = prometheus.NewDesc(
	prometheus.BuildFQName("inventory", "supplier", "stock_level"),
	"Items in stock at each supplier warehouse.",
	[]string{"supplier", "warehouse"}, nil,
)

// Collector reports stock levels.
type Collector struct {
	Levels map[[2]string]float64
}

// Describe implements prometheus.Collector.
func (c Collector) Describe(ch chan<- *prometheus.Desc) { ch <- levelDesc }

// Collect implements prometheus.Collector.
func (c Collector) Collect(ch chan<- prometheus.Metric) {
	for k, v := range c.Levels {
		ch <- prometheus.MustNewConstMetric(levelDesc, prometheus.GaugeValue, v, k[0], k[1])
	}
}

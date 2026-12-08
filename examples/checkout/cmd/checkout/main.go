// Command checkout serves the made-up checkout service's metrics.
package main

import (
	"fmt"
	"net/http"
	"os"

	"example.com/checkout/internal/orders"
	"example.com/checkout/internal/payments"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	prometheus.MustRegister(payments.BalanceCollector{Balances: map[string]float64{"acme": 10}})
	orders.Handle("/pay", "200", nil)
	payments.Charge("acme")
	if len(os.Args) > 1 && os.Args[1] == "-check" {
		fmt.Println("checkout: metrics registered")
		return
	}
	http.Handle("/metrics", promhttp.Handler())
	_ = http.ListenAndServe(":8080", nil)
}

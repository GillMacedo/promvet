// Command inventory serves the made-up inventory service's metrics.
package main

import (
	"fmt"
	"net/http"
	"os"

	"example.com/inventory/internal/stock"
	"example.com/inventory/internal/suppliers"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	reg := prometheus.NewRegistry()
	m := stock.NewMetrics(reg)
	reg.MustRegister(suppliers.Collector{Levels: map[[2]string]float64{{"acme", "east"}: 40}})
	m.Handle("/items", "200", 0.02)
	m.Reserve(3)
	m.Retry()
	if len(os.Args) > 1 && os.Args[1] == "-check" {
		mfs, err := reg.Gather()
		if err != nil {
			fmt.Println("inventory:", err)
			os.Exit(1)
		}
		for _, mf := range mfs {
			fmt.Printf("%s %d series\n", mf.GetName(), len(mf.GetMetric()))
		}
		return
	}
	http.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	_ = http.ListenAndServe(":8081", nil)
}

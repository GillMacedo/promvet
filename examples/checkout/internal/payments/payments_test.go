package payments

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// Scraping a registry that holds the collector crashes the process:
// Collect panics in a goroutine that Gather starts, so nothing can recover
// it. The test runs the scrape in a child process.
func TestCollectCrashes(t *testing.T) {
	if os.Getenv("CHECKOUT_SCRAPE") == "1" {
		reg := prometheus.NewRegistry()
		reg.MustRegister(BalanceCollector{Balances: map[string]float64{"acme": 10}})
		_, _ = reg.Gather()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCollectCrashes$")
	cmd.Env = append(os.Environ(), "CHECKOUT_SCRAPE=1")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("scrape didn't crash:\n%s", out)
	}
	if !strings.Contains(string(out), "inconsistent label cardinality") {
		t.Fatalf("crash without the expected panic:\n%s", out)
	}
	t.Logf("child process: %s", strings.SplitN(string(out), "\n", 2)[0])
}

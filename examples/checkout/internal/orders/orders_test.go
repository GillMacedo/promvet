package orders

import (
	"errors"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// These tests show that each mistake promvet reports in this package
// really happens with client_golang. promvet skips _test.go files.

func mustPanic(t *testing.T, want string, f func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("no panic, want one containing %q", want)
		}
		msg := ""
		if err, ok := r.(error); ok {
			msg = err.Error()
		} else {
			msg, _ = r.(string)
		}
		if !strings.Contains(msg, want) {
			t.Fatalf("panic %q, want one containing %q", msg, want)
		}
		t.Logf("panic: %s", msg)
	}()
	f()
}

func TestErrorPathPanics(t *testing.T) {
	Handle("/pay", "200", nil)
	mustPanic(t, "inconsistent label cardinality", func() { Handle("/pay", "", errors.New("declined")) })
}

func TestRefundPanics(t *testing.T) {
	mustPanic(t, "inconsistent label cardinality", Refund)
}

func TestLeLabelPanics(t *testing.T) {
	mustPanic(t, `"le" is not allowed as label name in histograms`, func() { Observe("/pay", 0.1) })
}

func exported(t *testing.T) map[string]bool {
	t.Helper()
	mfs, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, mf := range mfs {
		names[mf.GetName()] = len(mf.GetMetric()) > 0
	}
	return names
}

func TestRetriesNeverExported(t *testing.T) {
	Retry()
	if _, ok := exported(t)["checkout_payment_retries_total"]; ok {
		t.Fatal("checkout_payment_retries_total is exported")
	}
}

func TestQueueDepthAlwaysZero(t *testing.T) {
	mfs, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, mf := range mfs {
		if mf.GetName() == "checkout_queue_depth" {
			if v := mf.GetMetric()[0].GetGauge().GetValue(); v != 0 {
				t.Fatalf("queue depth %v", v)
			}
			return
		}
	}
	t.Fatal("checkout_queue_depth not exported")
}

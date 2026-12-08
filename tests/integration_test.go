// Package tests runs the promvet binary on the examples and checks the
// runtime behavior of the example services with the real client_golang.
package tests

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "promvet-it")
	if err != nil {
		panic(err)
	}
	name := "promvet"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin = filepath.Join(dir, name)
	cmd := exec.Command("go", "build", "-o", bin, "../plugin/scripts")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type finding struct {
	Kind, Effect, File, Metric, Message string
	Line                                int
}

type report struct {
	Trusted   bool
	Untrusted []string
	Findings  []finding
}

func promvet(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = ".."
	out, err := cmd.CombinedOutput()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return string(out), code
}

func promvetJSON(t *testing.T, args ...string) (report, int) {
	t.Helper()
	out, code := promvet(t, append([]string{"-json"}, args...)...)
	var r report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("exit %d, bad JSON: %v\n%s", code, err, out)
	}
	return r, code
}

func TestCheckoutFindings(t *testing.T) {
	r, code := promvetJSON(t, "-fail", "examples/checkout")
	if code != 1 || !r.Trusted {
		t.Fatalf("exit %d trusted %v", code, r.Trusted)
	}
	want := []string{
		"BAD-LABELS examples/checkout/internal/orders/metrics.go:18",
		"UNREGISTERED examples/checkout/internal/orders/metrics.go:25",
		"NEVER-SET examples/checkout/internal/orders/metrics.go:32",
		"LABELS examples/checkout/internal/orders/metrics.go:42",
		"LABELS examples/checkout/internal/orders/metrics.go:50",
		"DUPLICATE examples/checkout/internal/payments/metrics.go:10",
		"LABELS examples/checkout/internal/payments/metrics.go:38",
	}
	var got []string
	for _, f := range r.Findings {
		got = append(got, f.Kind+" "+filepath.ToSlash(f.File)+":"+itoa(f.Line))
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestHealthyExamplesStayQuiet(t *testing.T) {
	for _, dir := range []string{"examples/inventory", "examples/s3_exporter-fixed"} {
		out, code := promvet(t, "-fail", dir)
		if code != 0 || !strings.Contains(out, "No problems found.") {
			t.Fatalf("%s: exit %d\n%s", dir, code, out)
		}
	}
}

func TestS3ExporterRealBug(t *testing.T) {
	r, code := promvetJSON(t, "-fail", "examples/s3_exporter")
	if code != 1 || len(r.Findings) != 1 {
		t.Fatalf("exit %d %+v", code, r.Findings)
	}
	f := r.Findings[0]
	if f.Kind != "LABELS" || f.Line != 112 || f.Metric != "s3_list_success" || f.Effect != "panic" {
		t.Fatalf("%+v", f)
	}
}

// copyTree copies the Go files and go.mod of an example.
func copyTree(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.Walk(filepath.Join("..", src), func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(filepath.Join("..", src), p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func goFiles(t *testing.T, dir string) []string {
	var out []string
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
			out = append(out, p)
		}
		return nil
	})
	if len(out) == 0 {
		t.Fatal("no Go files")
	}
	return out
}

// Every Go file of the healthy and buggy examples, damaged one at a time
// with the others real, must give exit 3 and no result, with and without
// -fail.
func TestDamagedRealFiles(t *testing.T) {
	buildLog := "# example.com/inventory/internal/stock\ninternal/stock/metrics.go:12:2: undefined: prometheus\nFAIL\n"
	damage := map[string]func([]byte) []byte{
		"empty":     func([]byte) []byte { return nil },
		"garbage":   func([]byte) []byte { return []byte{0x7f, 'E', 'L', 'F', 0, 0, 0xff, '{'} },
		"cut":       func(b []byte) []byte { return b[:len(b)/2] },
		"build log": func([]byte) []byte { return []byte(buildLog) },
	}
	for _, example := range []string{"examples/inventory", "examples/checkout", "examples/s3_exporter-fixed"} {
		base := copyTree(t, example)
		for _, file := range goFiles(t, base) {
			orig, _ := os.ReadFile(file)
			for name, f := range damage {
				if err := os.WriteFile(file, f(orig), 0o644); err != nil {
					t.Fatal(err)
				}
				for _, fail := range []string{"", "-fail"} {
					args := []string{base}
					if fail != "" {
						args = []string{fail, base}
					}
					out, code := promvet(t, args...)
					if code != 3 || strings.Contains(out, "No problems") || !strings.Contains(out, "can't check") {
						t.Errorf("%s %s %s %s: exit %d\n%s", example, filepath.Base(file), name, fail, code, out)
					}
				}
			}
			os.WriteFile(file, orig, 0o644)
		}
	}
}

func TestBuildLogAsArgument(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "build.log")
	os.WriteFile(log, []byte("go: downloading github.com/prometheus/client_golang v1.20.5\nbuild failed\n"), 0o644)
	for _, args := range [][]string{{log}, {"-fail", log}, {"-fail", "examples/inventory", log}} {
		out, code := promvet(t, args...)
		if code != 3 {
			t.Fatalf("%v: exit %d\n%s", args, code, out)
		}
	}
}

func TestCutExampleFile(t *testing.T) {
	out, code := promvet(t, "-fail", "examples/testdata/cut")
	if code != 3 || !strings.Contains(out, "doesn't parse") {
		t.Fatalf("exit %d\n%s", code, out)
	}
}

func TestRunScriptKeepsExitCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("run.sh needs a POSIX shell")
	}
	for dir, want := range map[string]int{"examples/inventory": 0, "examples/checkout": 1, "examples/testdata/cut": 3} {
		cmd := exec.Command("sh", "plugin/scripts/run.sh", "-fail", dir)
		cmd.Dir = ".."
		err := cmd.Run()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if code != want {
			t.Fatalf("%s: exit %d, want %d", dir, code, want)
		}
	}
}

// The example modules need github.com/prometheus/client_golang. CI sets
// PROMVET_RUNTIME=1 so a failed download fails the test instead of
// skipping it.
func needModules(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("go", "mod", "download")
	cmd.Dir = filepath.Join("..", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		if os.Getenv("PROMVET_RUNTIME") == "1" {
			t.Fatalf("go mod download: %v\n%s", err, out)
		}
		t.Skipf("client_golang not available (no network or module cache): %s", bytes.TrimSpace(out))
	}
}

func goCmd(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = filepath.Join("..", dir)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// Each finding in examples/checkout happens at run time: its own tests
// show the panics, the unexported counter and the zero gauge, and the
// binary panics at startup on the duplicate name.
func TestCheckoutRuntime(t *testing.T) {
	needModules(t, "examples/checkout")
	if out, err := goCmd(t, "examples/checkout", "test", "-count=1", "-v", "./..."); err != nil {
		t.Fatalf("example tests: %v\n%s", err, out)
	} else {
		for _, want := range []string{"inconsistent label cardinality", `"le" is not allowed as label name in histograms`, "--- PASS: TestRetriesNeverExported", "--- PASS: TestQueueDepthAlwaysZero", "--- PASS: TestCollectCrashes"} {
			if !strings.Contains(out, want) {
				t.Errorf("example test output lacks %q:\n%s", want, out)
			}
		}
	}
	out, err := goCmd(t, "examples/checkout", "run", "./cmd/checkout", "-check")
	if err == nil || !strings.Contains(out, `same fully-qualified name as Desc{fqName: "checkout_requests_total"`) {
		t.Fatalf("checkout should panic at startup: %v\n%s", err, out)
	}
}

func TestInventoryRuntime(t *testing.T) {
	needModules(t, "examples/inventory")
	out, err := goCmd(t, "examples/inventory", "run", "./cmd/inventory", "-check")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, name := range []string{"inventory_requests_total", "inventory_request_duration_seconds", "inventory_reserved_items", "inventory_supplier_retries_total", "inventory_supplier_stock_level"} {
		if !strings.Contains(out, name+" 1 series") {
			t.Errorf("%s not exported:\n%s", name, out)
		}
	}
}

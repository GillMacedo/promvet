package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const header = `package app

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var _ = promauto.NewCounter
`

// writeTree writes files under a new module directory.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if _, ok := files["go.mod"]; !ok {
		files["go.mod"] = "module example.com/app\n\ngo 1.22\n"
	}
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runJSON(t *testing.T, args ...string) (report, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(append([]string{"-json"}, args...), &out, &errb)
	var r report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("bad JSON (exit %d): %v\n%s\n%s", code, err, out.String(), errb.String())
	}
	return r, code
}

func kinds(r report) []string {
	var k []string
	for _, f := range r.Findings {
		k = append(k, f.Kind)
	}
	return k
}

func check(t *testing.T, src string, want ...string) report {
	t.Helper()
	dir := writeTree(t, map[string]string{"app.go": header + src})
	r, code := runJSON(t, dir)
	if code != exitOK || !r.Trusted {
		t.Fatalf("exit %d, trusted %v: %v", code, r.Trusted, r.Untrusted)
	}
	got := strings.Join(kinds(r), ",")
	if got != strings.Join(want, ",") {
		for _, f := range r.Findings {
			t.Logf("%s line %d: %s", f.Kind, f.Line, f.Message)
		}
		t.Fatalf("findings %q, want %q", got, strings.Join(want, ","))
	}
	return r
}

func TestWithLabelValuesCount(t *testing.T) {
	r := check(t, `
var reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: "reqs_total", Help: "h"}, []string{"route", "code"})

func ok(route, code string) { reqs.WithLabelValues(route, code).Inc() }
func bad(route string)      { reqs.WithLabelValues(route).Inc() }
`, "LABELS")
	if f := r.Findings[0]; f.Effect != "panic" || f.Metric != "reqs_total" || f.Line != 13 {
		t.Fatalf("%+v", f)
	}
}

func TestWithMapKeys(t *testing.T) {
	check(t, `
var reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: "reqs_total", Help: "h"}, []string{"route", "code"})

func ok()    { reqs.With(prometheus.Labels{"route": "/", "code": "200"}).Inc() }
func wrong() { reqs.With(prometheus.Labels{"route": "/", "status": "200"}).Inc() }
func few()   { reqs.With(map[string]string{"route": "/"}).Inc() }
`, "LABELS", "LABELS")
}

func TestOtherLabelMethods(t *testing.T) {
	r := check(t, `
var reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: "reqs_total", Help: "h"}, []string{"route", "code"})

func f() {
	reqs.WithLabelValues("a", "b").Inc()
	reqs.DeleteLabelValues("a")
	_, _ = reqs.GetMetricWithLabelValues("a", "b", "c")
}
`, "LABELS", "LABELS")
	if r.Findings[0].Effect != "noop" || r.Findings[1].Effect != "error" {
		t.Fatalf("%+v", r.Findings)
	}
}

func TestLabelsFromConstsAndVars(t *testing.T) {
	check(t, `
const routeLabel = "route"

var names = []string{routeLabel, "code"}

var reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: "reqs_total", Help: "h"}, names)

func f() {
	vals := []string{"a", "b"}
	reqs.WithLabelValues(vals...).Inc()
	reqs.WithLabelValues("a").Inc()
}
`, "LABELS")
}

func TestChangedLabelListIsNotChecked(t *testing.T) {
	r := check(t, `
var names = []string{"route"}

func init() { names = append(names, "code") }

var reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: "reqs_total", Help: "h"}, names)

func f() { reqs.WithLabelValues("a", "b").Inc() }
`)
	if r.Stats.LabelSkipped != 1 {
		t.Fatalf("skipped %d", r.Stats.LabelSkipped)
	}
}

func TestSpreadOfUnknownSliceIsNotChecked(t *testing.T) {
	check(t, `
var reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: "reqs_total", Help: "h"}, []string{"a", "b"})

func f(vals []string) { reqs.WithLabelValues(vals...).Inc() }
`)
}

func TestCurriedVecIsNotChecked(t *testing.T) {
	check(t, `
var reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: "reqs_total", Help: "h"}, []string{"a", "b"})

func f() {
	c := reqs.MustCurryWith(prometheus.Labels{"a": "x"})
	c.WithLabelValues("y").Inc()
	reqs.WithLabelValues("y").Inc()
}
`)
}

func TestStructFields(t *testing.T) {
	check(t, `
type metrics struct {
	reqs *prometheus.CounterVec
	errs prometheus.Counter
}

func newMetrics(reg prometheus.Registerer) *metrics {
	m := &metrics{
		reqs: promauto.With(reg).NewCounterVec(prometheus.CounterOpts{Name: "reqs_total", Help: "h"}, []string{"route"}),
	}
	m.errs = prometheus.NewCounter(prometheus.CounterOpts{Name: "errs_total", Help: "h"})
	reg.MustRegister(m.errs)
	return m
}

func (m *metrics) handle() {
	m.reqs.WithLabelValues("/", "200").Inc()
	m.errs.Inc()
}
`, "LABELS")
}

func TestFieldSetElsewhereIsNotChecked(t *testing.T) {
	check(t, `
type a struct{ reqs *prometheus.CounterVec }
type b struct{ reqs *prometheus.CounterVec }

func newA() *a {
	return &a{reqs: promauto.NewCounterVec(prometheus.CounterOpts{Name: "a_total", Help: "h"}, []string{"x"})}
}

func newB(v *prometheus.CounterVec) *b { return &b{reqs: v} }

func (x *b) f() { x.reqs.WithLabelValues("1", "2").Inc() }
func (x *a) f() { x.reqs.WithLabelValues("1").Inc() }
`)
}

func TestLocalShadowsPackageVar(t *testing.T) {
	check(t, `
var reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: "reqs_total", Help: "h"}, []string{"a"})

func f(reqs *prometheus.CounterVec) { reqs.WithLabelValues("1", "2").Inc() }
func g()                            { reqs.WithLabelValues("1").Inc() }
`)
}

func TestReservedAndDuplicateLabels(t *testing.T) {
	check(t, `
var h = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "h_seconds", Help: "h"}, []string{"le"})
var s = promauto.NewSummaryVec(prometheus.SummaryOpts{Name: "s_seconds", Help: "h"}, []string{"quantile"})
var d = promauto.NewCounterVec(prometheus.CounterOpts{Name: "d_total", Help: "h"}, []string{"a", "a"})
var c = promauto.NewCounterVec(prometheus.CounterOpts{Name: "c_total", Help: "h", ConstLabels: prometheus.Labels{"a": "1"}}, []string{"a"})
var g = promauto.NewGaugeVec(prometheus.GaugeOpts{Name: "g", Help: "h"}, []string{"le", "quantile"})

func f() {
	h.WithLabelValues("1").Observe(1)
	s.WithLabelValues("1").Observe(1)
	d.WithLabelValues("1", "2").Inc()
	c.WithLabelValues("1").Inc()
	g.WithLabelValues("1", "2").Set(1)
}
`, "BAD-LABELS", "BAD-LABELS", "BAD-LABELS", "BAD-LABELS")
}

func TestNoName(t *testing.T) {
	check(t, `
var a = promauto.NewCounter(prometheus.CounterOpts{Help: "h"})
var b = promauto.With(nil).NewCounter(prometheus.CounterOpts{})
var c = prometheus.NewCounter(prometheus.CounterOpts{})
var d = prometheus.NewCounter(prometheus.CounterOpts{Namespace: "x"})

func init() { prometheus.MustRegister(d) }

func f() { a.Inc(); b.Inc(); c.Inc(); d.Inc() }
`, "NO-NAME", "UNREGISTERED", "NO-NAME")
}

func TestUnregisteredAndNeverSet(t *testing.T) {
	check(t, `
var lost = prometheus.NewCounter(prometheus.CounterOpts{Name: "lost_total", Help: "h"})
var idle = promauto.NewGauge(prometheus.GaugeOpts{Name: "idle", Help: "h"})
var idleVec = promauto.NewGaugeVec(prometheus.GaugeOpts{Name: "idle_vec", Help: "h"}, []string{"a"})
var fine = prometheus.NewCounter(prometheus.CounterOpts{Name: "fine_total", Help: "h"})
var viaCollector = prometheus.NewCounter(prometheus.CounterOpts{Name: "via_total", Help: "h"})
var fn = promauto.NewGaugeFunc(prometheus.GaugeOpts{Name: "fn", Help: "h"}, func() float64 { return 1 })
var noop = promauto.With(nil).NewCounter(prometheus.CounterOpts{Name: "noop_total", Help: "h"})

type col struct{}

func (col) Describe(ch chan<- *prometheus.Desc) { viaCollector.Describe(ch) }
func (col) Collect(ch chan<- prometheus.Metric) { ch <- viaCollector }

func init() { prometheus.MustRegister(fine, col{}) }

func f() { lost.Inc(); fine.Inc(); viaCollector.Inc() }
`, "UNREGISTERED", "NEVER-SET", "NEVER-SET")
}

func TestConstMetrics(t *testing.T) {
	check(t, `
var desc = prometheus.NewDesc("up", "h", []string{"a", "b"}, nil)
var v2desc = prometheus.V2.NewDesc("v2", "h", prometheus.UnconstrainedLabels{"a"}, nil)

func collect(ch chan<- prometheus.Metric) {
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, 1, "x", "y")
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, 1, "x")
	m, _ := prometheus.NewConstMetric(v2desc, prometheus.GaugeValue, 1, "x", "y")
	ch <- m
	ch <- prometheus.MustNewConstHistogram(desc, 1, 1, nil, "x", "y")
	ch <- prometheus.MustNewConstMetric(prometheus.NewDesc("inline", "h", nil, nil), prometheus.GaugeValue, 1, "x")
}
`, "LABELS", "LABELS", "LABELS")
}

func TestV2Vec(t *testing.T) {
	check(t, `
var reqs = prometheus.V2.NewCounterVec(prometheus.CounterVecOpts{
	CounterOpts:    prometheus.CounterOpts{Name: "reqs_total", Help: "h"},
	VariableLabels: prometheus.ConstrainedLabels{{Name: "a"}, {Name: "b"}},
})

func init() { prometheus.MustRegister(reqs) }

func f() { reqs.WithLabelValues("1").Inc() }
`, "LABELS")
}

func TestDuplicateSamePackage(t *testing.T) {
	r := check(t, `
const ns = "shop"

var a = promauto.NewCounter(prometheus.CounterOpts{Namespace: ns, Name: "orders_total", Help: "h"})
var b = prometheus.NewCounter(prometheus.CounterOpts{Name: prometheus.BuildFQName(ns, "", "orders_total"), Help: "h"})
var c = promauto.NewCounter(prometheus.CounterOpts{Namespace: ns, Name: "other_total", Help: "h"})

func init() { prometheus.MustRegister(b) }

func f() { a.Inc(); b.Inc(); c.Inc() }

func later() {
	d := promauto.NewCounter(prometheus.CounterOpts{Namespace: ns, Name: "other_total", Help: "h"})
	d.Inc()
}
`, "DUPLICATE")
	if r.Findings[0].Metric != "shop_orders_total" {
		t.Fatalf("%+v", r.Findings[0])
	}
}

func TestDuplicateAcrossPackages(t *testing.T) {
	m := func(name string) string {
		return `package ` + name + `

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var Reqs = promauto.NewCounter(prometheus.CounterOpts{Name: "reqs_total", Help: "h"})
`
	}
	files := map[string]string{
		"a/a.go":           m("a"),
		"b/b.go":           m("b"),
		"c/c.go":           m("c"),
		"cmd/both/main.go": "package main\n\nimport (\n\t\"example.com/app/a\"\n\t\"example.com/app/b\"\n)\n\nfunc main() { a.Reqs.Inc(); b.Reqs.Inc() }\n",
		"cmd/one/main.go":  "package main\n\nimport \"example.com/app/c\"\n\nfunc main() { c.Reqs.Inc() }\n",
	}
	r, _ := runJSON(t, writeTree(t, files))
	if got := strings.Join(kinds(r), ","); got != "DUPLICATE" {
		t.Fatalf("got %q: %+v", got, r.Findings)
	}
	if !strings.Contains(r.Findings[0].Message, "example.com/app/cmd/both") {
		t.Fatal(r.Findings[0].Message)
	}
}

func TestBuildTaggedAlternativesAreNotDuplicates(t *testing.T) {
	src := func(tag string) string {
		return "//go:build " + tag + "\n\n" + header + `
var reqs = promauto.NewCounter(prometheus.CounterOpts{Name: "reqs_total", Help: "h"})

func f() { reqs.Inc() }
`
	}
	dir := writeTree(t, map[string]string{"a.go": src("linux"), "b.go": src("!linux"), "c_windows.go": header + "\nvar other = promauto.NewCounter(prometheus.CounterOpts{Name: \"reqs_total\", Help: \"h\"})\n\nfunc g() { other.Inc() }\n"})
	r, code := runJSON(t, dir)
	if code != 0 || len(r.Findings) != 0 {
		t.Fatalf("exit %d %+v", code, r.Findings)
	}
}

func TestExportedNeedsWholeModule(t *testing.T) {
	files := map[string]string{
		"metrics/m.go": "package metrics\n\nimport \"github.com/prometheus/client_golang/prometheus/promauto\"\nimport \"github.com/prometheus/client_golang/prometheus\"\n\nvar Reqs = promauto.NewCounter(prometheus.CounterOpts{Name: \"reqs_total\", Help: \"h\"})\n",
		"main.go":      "package main\n\nimport \"example.com/app/metrics\"\n\nfunc main() { metrics.Reqs.Inc() }\n",
	}
	dir := writeTree(t, files)
	r, _ := runJSON(t, dir)
	if len(r.Findings) != 0 {
		t.Fatalf("whole module: %+v", r.Findings)
	}
	r, _ = runJSON(t, filepath.Join(dir, "metrics"))
	if len(r.Findings) != 0 || len(r.Notes) == 0 {
		t.Fatalf("subdirectory: %+v %v", r.Findings, r.Notes)
	}
}

func TestTestFilesSkippedByDefault(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"app.go":      header + "\nvar reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: \"reqs_total\", Help: \"h\"}, []string{\"a\"})\n\nfunc f() { reqs.WithLabelValues(\"1\").Inc() }\n",
		"app_test.go": "package app\n\nfunc g() { reqs.WithLabelValues() }\n",
	})
	r, _ := runJSON(t, dir)
	if len(r.Findings) != 0 {
		t.Fatalf("%+v", r.Findings)
	}
	r, _ = runJSON(t, "-tests", dir)
	if got := strings.Join(kinds(r), ","); got != "LABELS" {
		t.Fatalf("with -tests: %q", got)
	}
}

func TestFailFlag(t *testing.T) {
	dir := writeTree(t, map[string]string{"app.go": header + "\nvar reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: \"reqs_total\", Help: \"h\"}, []string{\"a\"})\n\nfunc f() { reqs.WithLabelValues().Inc() }\n"})
	var out bytes.Buffer
	if code := run([]string{dir}, &out, &out); code != exitOK {
		t.Fatalf("without -fail: %d", code)
	}
	if code := run([]string{"-fail", dir}, &out, &out); code != exitFindings {
		t.Fatalf("with -fail: %d", code)
	}
	clean := writeTree(t, map[string]string{"app.go": header + "\nvar reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: \"reqs_total\", Help: \"h\"}, []string{\"a\"})\n\nfunc f() { reqs.WithLabelValues(\"x\").Inc() }\n"})
	out.Reset()
	if code := run([]string{"-fail", clean}, &out, &out); code != exitOK {
		t.Fatalf("clean with -fail: %d\n%s", code, out.String())
	}
	if !strings.Contains(out.String(), "No problems found") {
		t.Fatal(out.String())
	}
}

const good = header + `
var reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: "reqs_total", Help: "h"}, []string{"a"})

func f() { reqs.WithLabelValues("x").Inc() }
`

// Inputs that can't be trusted must never give a clean result or exit 0,
// with or without -fail.
func TestUntrustedInputs(t *testing.T) {
	build := "# example.com/app\n./app.go:12:2: undefined: reqs\nFAIL\texample.com/app [build failed]\n"
	cases := map[string]func(t *testing.T) []string{
		"empty file": func(t *testing.T) []string {
			return []string{writeTree(t, map[string]string{"app.go": good, "empty.go": ""})}
		},
		"garbage": func(t *testing.T) []string {
			return []string{writeTree(t, map[string]string{"app.go": good, "junk.go": "\x00\x01\xff not go at all {{{"})}
		},
		"cut off": func(t *testing.T) []string {
			return []string{writeTree(t, map[string]string{"app.go": good[:len(good)-12]})}
		},
		"cut off second file": func(t *testing.T) []string {
			return []string{writeTree(t, map[string]string{"app.go": good, "more.go": good[:len(header)+40]})}
		},
		"build log saved as go": func(t *testing.T) []string {
			return []string{writeTree(t, map[string]string{"app.go": good, "out.go": build})}
		},
		"build log as argument": func(t *testing.T) []string {
			dir := writeTree(t, map[string]string{"build.log": build})
			return []string{filepath.Join(dir, "build.log")}
		},
		"build log as argument with a real dir": func(t *testing.T) []string {
			dir := writeTree(t, map[string]string{"app.go": good, "build.log": build})
			return []string{dir, filepath.Join(dir, "build.log")}
		},
		"missing path": func(t *testing.T) []string {
			return []string{filepath.Join(t.TempDir(), "nope")}
		},
		"empty dir": func(t *testing.T) []string {
			return []string{t.TempDir()}
		},
		"no client_golang": func(t *testing.T) []string {
			return []string{writeTree(t, map[string]string{"app.go": "package app\n\nfunc f() {}\n"})}
		},
		"imports but no metrics": func(t *testing.T) []string {
			return []string{writeTree(t, map[string]string{"app.go": "package app\n\nimport \"github.com/prometheus/client_golang/prometheus\"\n\nvar _ prometheus.Collector\n"})}
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			args := mk(t)
			for _, fail := range []bool{false, true} {
				a := args
				if fail {
					a = append([]string{"-fail"}, args...)
				}
				var out, errb bytes.Buffer
				code := run(a, &out, &errb)
				if code != exitUntrusted {
					t.Fatalf("fail=%v: exit %d, want 3\n%s", fail, code, out.String())
				}
				if strings.Contains(out.String(), "No problems") || !strings.Contains(out.String(), "can't check") {
					t.Fatalf("fail=%v: output claims a result:\n%s", fail, out.String())
				}
				r, code := runJSON(t, a...)
				if code != exitUntrusted || r.Trusted || len(r.Untrusted) == 0 || len(r.Findings) != 0 {
					t.Fatalf("fail=%v JSON: exit %d %+v", fail, code, r)
				}
			}
		})
	}
}

func TestUsage(t *testing.T) {
	var out bytes.Buffer
	if code := run([]string{"-nope"}, &out, &out); code != exitUsage {
		t.Fatalf("exit %d", code)
	}
}

func TestCutThatStillParses(t *testing.T) {
	two := good + "\n// Handle records a request.\nfunc Handle() { reqs.WithLabelValues(\"x\").Inc() }\n"
	cases := map[string]map[string]string{
		"inside a comment":   {"app.go": two[:strings.Index(two, "records a")+3]},
		"inside a type name": {"app.go": good + "\ntype Collector st"},
		"declaration used by another file": {
			"app.go": header + "\nvar reqs = promauto.NewCounterVec(prometheus.CounterOpts{Name: \"reqs_total\", Help: \"h\"}, []string{\"a\"})\n",
			"use.go": "package app\n\nfunc f() { reqs.WithLabelValues(\"x\").Inc(); g() }\n",
		},
		"declaration used by another package": {
			"lib/lib.go": header[:len("package app")] + "\n",
			"app.go":     strings.Replace(good, "import (", "import (\n\t\"example.com/app/lib\"", 1) + "\nfunc g() { lib.Run() }\n",
		},
	}
	cases["declaration used by another package"]["lib/lib.go"] = "package lib\n"
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			dir := writeTree(t, files)
			for _, args := range [][]string{{dir}, {"-fail", dir}} {
				r, code := runJSON(t, args...)
				if code != exitUntrusted || r.Trusted {
					t.Fatalf("%v: exit %d %+v", args, code, r)
				}
			}
		})
	}
}

func TestImportNamesAndPlatformFiles(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"app.go": strings.Replace(good, "import (", "import (\n\t\"gopkg.in/yaml.v3\"\n\t\"math/rand/v2\"\n\t\"github.com/Masterminds/semver/v3\"\n\t\"github.com/dustin/go-humanize\"", 1) +
			"\nfunc g() { _ = yaml.Marshal; _ = rand.Int; _ = semver.New; _ = humanize.Bytes }\n",
		"lock_plan9.go": "package app\n\nfunc lock(name string) { _ = path }\n",
	})
	r, code := runJSON(t, dir)
	if code != exitOK || !r.Trusted {
		t.Fatalf("exit %d %+v", code, r.Untrusted)
	}
	if len(r.Notes) == 0 || !strings.Contains(r.Notes[0], "lock_plan9.go") {
		t.Fatalf("notes %v", r.Notes)
	}
}

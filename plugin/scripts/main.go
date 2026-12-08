// Command promvet finds Prometheus client_golang metrics in Go source that
// panic at run time (label values that don't match the declared labels,
// reserved or repeated label names, the same name registered twice) or
// that never reach /metrics (never registered, never set).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/token"
	"io"
	"os"
	"strings"
)

const version = "0.1.0"

const (
	exitOK        = 0
	exitFindings  = 1
	exitUsage     = 2
	exitUntrusted = 3
)

type report struct {
	Version   string    `json:"version"`
	Roots     []string  `json:"roots"`
	Trusted   bool      `json:"trusted"`
	Untrusted []string  `json:"untrusted,omitempty"`
	Stats     stats     `json:"stats"`
	Findings  []Finding `json:"findings"`
	Notes     []string  `json:"notes,omitempty"`
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("promvet", flag.ContinueOnError)
	fs.SetOutput(stderr)
	jsonOut := fs.Bool("json", false, "print the report as JSON")
	fail := fs.Bool("fail", false, "exit 1 when there are findings")
	tests := fs.Bool("tests", false, "also check _test.go files")
	showVersion := fs.Bool("version", false, "print the version")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "usage: promvet [-json] [-fail] [-tests] [dir or file.go ...]\n\n")
		fmt.Fprintf(stderr, "Checks Go source that uses github.com/prometheus/client_golang for metrics that\npanic at run time or never reach /metrics. Directories are scanned recursively,\nskipping vendor, testdata and hidden directories. The default is \".\".\n\n")
		fs.PrintDefaults()
		fmt.Fprintf(stderr, "\nExit codes: 0 done, 1 findings with -fail, 2 bad usage, 3 input can't be trusted.\n")
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return exitOK
		}
		return exitUsage
	}
	if *showVersion {
		fmt.Fprintln(stdout, "promvet", version)
		return exitOK
	}
	roots := fs.Args()
	if len(roots) == 0 {
		roots = []string{"."}
	}
	for i, r := range roots {
		roots[i] = strings.TrimSuffix(r, "/...")
		if roots[i] == "" {
			roots[i] = "."
		}
	}

	fset := token.NewFileSet()
	lr := loadWith(fset, roots, *tests)
	rep := report{Version: version, Roots: roots, Findings: []Finding{}}
	rep.Untrusted = lr.untrusted
	var a *analysis
	if len(rep.Untrusted) == 0 {
		switch {
		case lr.files == 0:
			rep.Untrusted = append(rep.Untrusted, "no Go files found, so nothing was checked")
		default:
			a = analyze(lr, fset)
			rep.Stats = a.stats
			if a.stats.PromFiles == 0 && a.stats.DotImports == 0 {
				rep.Untrusted = append(rep.Untrusted, fmt.Sprintf("none of the %s imports github.com/prometheus/client_golang/prometheus or promauto, so nothing was checked", plural(lr.files, "Go file", "Go files")))
			} else if a.stats.Metrics+a.stats.Descs == 0 {
				rep.Untrusted = append(rep.Untrusted, "client_golang is imported but no metric or Desc constructor was found, so nothing was checked")
			}
		}
	} else {
		rep.Stats.Files = lr.files
		rep.Stats.Packages = len(lr.pkgs)
	}
	if len(rep.Untrusted) == 0 {
		rep.Trusted = true
		rep.Findings = a.check()
		rep.Stats = a.stats
		rep.Notes = append(lr.notes, a.notes...)
	}

	if *jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(rep); err != nil {
			fmt.Fprintln(stderr, "promvet:", err)
			return exitUntrusted
		}
	} else {
		printText(stdout, &rep)
	}
	if !rep.Trusted {
		return exitUntrusted
	}
	if *fail && len(rep.Findings) > 0 {
		return exitFindings
	}
	return exitOK
}

func printText(w io.Writer, r *report) {
	if !r.Trusted {
		fmt.Fprintf(w, "promvet: can't check %s. No result:\n", strings.Join(r.Roots, " "))
		for _, u := range r.Untrusted {
			fmt.Fprintf(w, "  %s\n", u)
		}
		return
	}
	s := r.Stats
	head := fmt.Sprintf("promvet: %s in %s; %s import client_golang. Found %s and %s. Checked %s.",
		plural(s.Files, "Go file", "Go files"), plural(s.Packages, "package", "packages"),
		plural(s.PromFiles, "file", "files"),
		plural(s.Metrics, "metric", "metrics"), plural(s.Descs, "Desc", "Descs"),
		plural(s.LabelChecked, "label call", "label calls"))
	if len(r.Findings) == 0 {
		head += " No problems found."
	} else {
		head += " " + plural(len(r.Findings), "problem", "problems") + "."
	}
	fmt.Fprintln(w, wrap(head, 80, ""))
	for _, f := range r.Findings {
		fmt.Fprintln(w)
		name := ""
		if f.Metric != "" {
			name = "  " + f.Metric
		}
		fmt.Fprintf(w, "%s  %s:%d%s\n", f.Kind, f.File, f.Line, name)
		fmt.Fprintln(w, wrap(f.Message, 80, "  "))
	}
	for _, n := range r.Notes {
		fmt.Fprintln(w)
		fmt.Fprintln(w, wrap("NOTE: "+n, 80, ""))
	}
}

func wrap(s string, width int, indent string) string {
	var lines []string
	line := indent
	for _, word := range strings.Fields(s) {
		if len(line) > len(indent) && len(line)+1+len(word) > width {
			lines = append(lines, line)
			line = indent
		}
		if len(line) > len(indent) {
			line += " "
		}
		line += word
	}
	lines = append(lines, line)
	return strings.Join(lines, "\n")
}

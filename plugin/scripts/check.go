package main

import (
	"fmt"
	"go/ast"
	"sort"
	"strings"
)

// Finding is one problem promvet reports.
type Finding struct {
	Kind    string   `json:"kind"`
	Effect  string   `json:"effect"`
	File    string   `json:"file"`
	Line    int      `json:"line"`
	Metric  string   `json:"metric,omitempty"`
	Message string   `json:"message"`
	Related []string `json:"related,omitempty"`
}

func loc(d *def) string { return fmt.Sprintf("%s:%d", d.posn.Filename, d.posn.Line) }

func shortLoc(d *def, from string) string {
	if d.posn.Filename == from {
		return fmt.Sprintf("line %d", d.posn.Line)
	}
	return loc(d)
}

func metricName(d *def) string {
	if d.fqKnown && d.fq != "" {
		return d.fq
	}
	return ""
}

func (a *analysis) check() []Finding {
	var out []Finding
	notChecked := map[string]int{}

	// Problems visible at the definition.
	for _, d := range a.defs {
		if d.emptyName && !a.registered(d) {
			continue
		}
		if f, ok := badLabels(d); ok {
			out = append(out, f)
		}
	}

	for _, k := range sortedKeys(a.keys) {
		ki := a.keys[k]
		if len(ki.defs) == 0 {
			continue
		}
		labels, ok := sameLabels(ki.defs)
		label := func(u use, got string, kind string, effect string) {
			d := ki.defs[0]
			what := "the vec"
			if d.desc {
				what = "the Desc"
			}
			msg := fmt.Sprintf("%s passes %s, but %s declares %s at %s.", u.method, got, what, plural(len(labels), "label", "labels")+labelSuffix(labels), shortLoc(d, u.posn.Filename))
			switch effect {
			case "panic":
				if _, isMap := mapMethods[u.method]; isMap {
					msg += " client_golang panics here (\"label name ... missing in label map\" or \"inconsistent label cardinality\")."
				} else {
					msg += " client_golang panics here with \"inconsistent label cardinality\"."
				}
			case "error":
				msg += " It returns an error and no metric."
			case "noop":
				msg += " It never matches a series, so it deletes nothing."
			}
			out = append(out, Finding{Kind: kind, Effect: effect, File: u.posn.Filename, Line: u.posn.Line, Metric: metricName(d), Message: msg})
		}
		// Label values on a vec.
		for _, u := range ki.uses {
			effect, byValues := valuesMethods[u.method]
			effectMap, byMap := mapMethods[u.method]
			if !byValues && !byMap {
				continue
			}
			if !ok || ki.ambiguous || ki.curried || !ki.defs[0].spec.vec {
				a.stats.LabelSkipped++
				notChecked[skipReason(ok, ki)]++
				continue
			}
			if byValues {
				n, known := countValues(u.ctx, u.call, 0)
				if !known {
					a.stats.LabelSkipped++
					notChecked["values aren't a fixed list"]++
					continue
				}
				a.stats.LabelChecked++
				if n != len(labels) {
					label(u, plural(n, "value", "values"), "LABELS", effect)
				}
				continue
			}
			if len(u.call.Args) != 1 {
				continue
			}
			keys, known := u.ctx.labelKeys(u.call.Args[0], 0)
			if !known {
				a.stats.LabelSkipped++
				notChecked["label map isn't a literal"]++
				continue
			}
			a.stats.LabelChecked++
			if missing, extra := diffSets(labels, keys); len(missing)+len(extra) > 0 {
				got := "labels " + quoteList(keys)
				if len(keys) == 0 {
					got = "no labels"
				}
				var parts []string
				if len(missing) > 0 {
					parts = append(parts, "missing "+quoteList(missing))
				}
				if len(extra) > 0 {
					parts = append(parts, "not declared "+quoteList(extra))
				}
				label(u, got+" ("+strings.Join(parts, "; ")+")", "LABELS", effectMap)
			}
		}
		// Label values on a const metric built from a stored Desc.
		for _, u := range ki.descUses {
			if !ok || ki.ambiguous {
				a.stats.LabelSkipped++
				notChecked[skipReason(ok, ki)]++
				continue
			}
			n, known := countValues(u.ctx, u.call, u.start)
			if !known {
				a.stats.LabelSkipped++
				notChecked["values aren't a fixed list"]++
				continue
			}
			a.stats.LabelChecked++
			if n != len(labels) {
				effect := "error"
				if strings.HasPrefix(u.method, "Must") {
					effect = "panic"
				}
				label(u, plural(n, "label value", "label values"), "LABELS", effect)
			}
		}
		if f, ok := a.unusedOrUnregistered(k, ki); ok {
			out = append(out, f)
		}
	}

	// Const metrics with the Desc written inline.
	for _, u := range a.inline {
		inner := unparen(u.call.Args[0]).(*ast.CallExpr)
		labels, ok := u.ctx.strList(inner.Args[2], 0)
		n, known := countValues(u.ctx, u.call, u.start)
		if !ok || !known {
			a.stats.LabelSkipped++
			notChecked["values aren't a fixed list"]++
			continue
		}
		a.stats.LabelChecked++
		if n != len(labels) {
			effect := "error"
			if strings.HasPrefix(u.method, "Must") {
				effect = "panic"
			}
			name, _ := u.ctx.str(inner.Args[0], 0)
			msg := fmt.Sprintf("%s passes %s, but its NewDesc declares %s.", u.method, plural(n, "label value", "label values"), plural(len(labels), "label", "labels")+labelSuffix(labels))
			if effect == "panic" {
				msg += " client_golang panics here with \"inconsistent label cardinality\"."
			} else {
				msg += " It returns an error and no metric."
			}
			out = append(out, Finding{Kind: "LABELS", Effect: effect, File: u.posn.Filename, Line: u.posn.Line, Metric: name, Message: msg})
		}
	}

	out = append(out, a.duplicates()...)

	reasons := make([]string, 0, len(notChecked))
	for r := range notChecked {
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)
	if len(reasons) > 0 {
		var parts []string
		for _, r := range reasons {
			parts = append(parts, fmt.Sprintf("%d because %s", notChecked[r], r))
		}
		a.notes = append(a.notes, fmt.Sprintf("%s not checked: %s.", plural(a.stats.LabelSkipped, "label call", "label calls"), strings.Join(parts, ", ")))
	}
	if a.stats.MetricsNoKey > 0 {
		a.notes = append(a.notes, fmt.Sprintf("%s stored where promvet can't follow them (a map, slice, return value or call argument), so their uses aren't checked.", plural(a.stats.MetricsNoKey, "metric is", "metrics are")))
	}
	if a.stats.DotImports > 0 {
		a.notes = append(a.notes, fmt.Sprintf("%s client_golang with a dot import; promvet doesn't follow dot imports.", plural(a.stats.DotImports, "file imports", "files import")))
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Line < out[j].Line
	})
	return out
}

// registered reports whether a metric is registered when it's created
// (promauto with a registerer) or later through Register or MustRegister.
func (a *analysis) registered(d *def) bool {
	switch d.reg {
	case "default", "registry":
		return true
	case "manual":
		if !d.tracked {
			return false
		}
		ki := a.keys[d.key]
		return ki != nil && len(ki.regs) > 0
	}
	return false
}

func labelSuffix(l []string) string {
	if len(l) == 0 {
		return ""
	}
	return " (" + quoteList(l) + ")"
}

func skipReason(ok bool, ki *keyInfo) string {
	switch {
	case ki.curried:
		return "the vec is curried"
	case ki.ambiguous:
		return "the variable or field is also set from code promvet doesn't follow"
	case !ok:
		return "the label names aren't a fixed list, or differ between definitions"
	}
	return "the metric isn't a vec"
}

// sameLabels returns the label names when every definition stored under a
// key declares the same known list.
func sameLabels(defs []*def) ([]string, bool) {
	var first []string
	for i, d := range defs {
		if !d.labelsOK || d.desc != defs[0].desc || d.spec.vec != defs[0].spec.vec {
			return nil, false
		}
		if i == 0 {
			first = d.labels
			continue
		}
		if strings.Join(d.labels, "\x00") != strings.Join(first, "\x00") {
			return nil, false
		}
	}
	return first, true
}

// countValues counts label value arguments from index start.
func countValues(c *walkCtx, call *ast.CallExpr, start int) (int, bool) {
	if len(call.Args) < start {
		return 0, false
	}
	if call.Ellipsis.IsValid() {
		if len(call.Args) != start+1 {
			return 0, false
		}
		l, ok := c.strListAny(call.Args[start])
		return len(l), ok
	}
	return len(call.Args) - start, true
}

// strListAny resolves a []string literal whose elements may be any
// expressions; only the length matters.
func (c *walkCtx) strListAny(e ast.Expr) ([]string, bool) {
	switch x := unparen(e).(type) {
	case *ast.CompositeLit:
		if !c.isStringSliceType(x.Type) {
			return nil, false
		}
		for _, el := range x.Elts {
			if _, ok := el.(*ast.KeyValueExpr); ok {
				return nil, false
			}
		}
		return make([]string, len(x.Elts)), true
	case *ast.Ident, *ast.SelectorExpr:
		v, vc, ok := c.valueOf(x)
		if ok {
			return vc.strListAny(v)
		}
	}
	return nil, false
}

func diffSets(want, got []string) (missing, extra []string) {
	w := map[string]bool{}
	for _, s := range want {
		w[s] = true
	}
	g := map[string]bool{}
	for _, s := range got {
		g[s] = true
		if !w[s] {
			extra = append(extra, s)
		}
	}
	for _, s := range want {
		if !g[s] {
			missing = append(missing, s)
		}
	}
	return
}

// badLabels reports label sets and names that client_golang rejects.
func badLabels(d *def) (Finding, bool) {
	f := Finding{Kind: "BAD-LABELS", Effect: "panic", File: d.posn.Filename, Line: d.posn.Line, Metric: metricName(d)}
	if d.emptyName {
		f.Kind = "NO-NAME"
		if d.reg == "manual" {
			f.Message = fmt.Sprintf("%s has no Name, so its descriptor is invalid, and the code registers it. MustRegister panics and Register returns an error: \"\" is not a valid metric name.", d.ctor)
		} else {
			f.Message = fmt.Sprintf("%s has no Name, so its descriptor is invalid. promauto registers it on creation and panics: \"\" is not a valid metric name.", d.ctor)
		}
		return f, true
	}
	if !d.labelsOK {
		return f, false
	}
	seen := map[string]bool{}
	for _, l := range d.labels {
		if seen[l] {
			f.Message = fmt.Sprintf("%s declares the label %q twice. The descriptor is invalid, so registering it panics or fails with \"duplicate label names\".", d.ctor, l)
			if d.desc {
				f.Message = fmt.Sprintf("NewDesc declares the label %q twice. Every metric built from this Desc fails with \"duplicate label names\" (Must* functions panic).", l)
			}
			return f, true
		}
		seen[l] = true
	}
	if d.constsOK {
		for _, l := range d.consts {
			if seen[l] {
				f.Message = fmt.Sprintf("%s has %q both as a variable label and in ConstLabels. The descriptor is invalid (\"duplicate label names in constant and variable labels\").", d.ctor, l)
				return f, true
			}
		}
	}
	all := append(append([]string{}, d.labels...), d.consts...)
	for _, l := range all {
		if d.spec.family == "histogram" && l == "le" && !d.desc {
			f.Message = fmt.Sprintf("%s uses the label \"le\", which histograms reserve for buckets. client_golang panics when it creates a histogram with this label (\"le\" is not allowed as label name in histograms).", d.ctor)
			return f, true
		}
		if d.spec.family == "summary" && l == "quantile" && !d.desc {
			f.Message = fmt.Sprintf("%s uses the label \"quantile\", which summaries reserve. client_golang panics when it creates a summary with this label (\"quantile\" is not allowed as label name in summaries).", d.ctor)
			return f, true
		}
	}
	return f, false
}

func (a *analysis) exportedOutside(k keyT, d *def) bool {
	if strings.HasPrefix(k.scope, "field:*") {
		return true
	}
	return strings.HasPrefix(k.scope, "var:") && ast.IsExported(k.name)
}

// unusedOrUnregistered reports metrics that never reach /metrics with data.
func (a *analysis) unusedOrUnregistered(k keyT, ki *keyInfo) (Finding, bool) {
	d := ki.defs[0]
	if d.desc || ki.ambiguous || ki.escapes > 0 {
		return Finding{}, false
	}
	for _, x := range ki.defs {
		if x.reg != d.reg || x.spec.fn {
			return Finding{}, false
		}
	}
	if a.exportedOutside(k, d) && !a.load.modRoots[d.pkg.modDir] {
		a.noteOnce("exported", "Exported metrics aren't checked for NEVER-SET or UNREGISTERED unless the scan starts at the module root, because other packages may use them.")
		return Finding{}, false
	}
	updated := false
	for _, u := range ki.uses {
		if updateMethods[u.method] {
			updated = true
		}
	}
	f := Finding{File: d.posn.Filename, Line: d.posn.Line, Metric: metricName(d), Effect: "silent"}
	if d.reg == "manual" && len(ki.regs) == 0 {
		f.Kind = "UNREGISTERED"
		f.Message = fmt.Sprintf("%s is created with prometheus.%s and never passed to Register or MustRegister, so it never appears on /metrics.", describe(k, d), d.ctor)
		if updated {
			f.Message += " The code updates it, but nothing reads the values."
		}
		return f, true
	}
	if !updated && d.reg != "none" {
		f.Kind = "NEVER-SET"
		what := "so it always reports 0"
		if d.spec.vec {
			what = "and it's a vec, so it exports no series at all"
		}
		f.Message = fmt.Sprintf("%s is registered but nothing calls a method that records a value on it, %s.", describe(k, d), what)
		return f, true
	}
	return Finding{}, false
}

func describe(k keyT, d *def) string {
	switch {
	case strings.HasPrefix(k.scope, "field:"):
		return "Field " + k.name
	case strings.HasPrefix(k.scope, "local:"):
		return "Local variable " + k.name
	}
	return "Variable " + k.name
}

func (a *analysis) noteOnce(id, msg string) {
	for _, n := range a.notes {
		if n == msg {
			return
		}
	}
	a.notes = append(a.notes, msg)
}

// duplicates finds metric names registered twice with the default
// registry by code that runs when a package loads.
func (a *analysis) duplicates() []Finding {
	type reg struct {
		d   *def
		why string
	}
	byName := map[string][]reg{}
	for _, k := range sortedKeys(a.keys) {
		ki := a.keys[k]
		if len(ki.defs) != 1 {
			continue
		}
		d := ki.defs[0]
		if d.desc || !d.fqKnown || d.fq == "" || d.file.constrained || !strings.HasPrefix(k.scope, "var:") {
			continue
		}
		if d.reg == "default" && d.pkgLevel {
			byName[d.fq] = append(byName[d.fq], reg{d, "promauto"})
			continue
		}
		if d.reg == "manual" && d.pkgLevel {
			for _, r := range ki.regs {
				if r.defaultRg && r.atInit {
					byName[d.fq] = append(byName[d.fq], reg{d, fmt.Sprintf("prometheus.MustRegister at %s:%d", r.posn.Filename, r.posn.Line)})
					break
				}
			}
		}
	}
	// Package-level promauto calls that aren't stored are registered too.
	for _, d := range a.defs {
		if !d.tracked && d.reg == "default" && !d.desc && d.fqKnown && d.fq != "" && !d.file.constrained && d.pkgLevel {
			byName[d.fq] = append(byName[d.fq], reg{d, "promauto"})
		}
	}
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)
	closures := a.mainClosures()
	var out []Finding
	for _, n := range names {
		rs := byName[n]
		if len(rs) < 2 {
			continue
		}
		for i := 1; i < len(rs); i++ {
			first, second := rs[0], rs[i]
			where := ""
			if first.d.pkg != second.d.pkg {
				for _, mc := range closures {
					if mc.set[first.d.pkg] && mc.set[second.d.pkg] {
						where = mc.main.importPath
						if where == "" {
							where = mc.main.dir
						}
						break
					}
				}
				if where == "" {
					continue
				}
			}
			msg := fmt.Sprintf("%q is also registered with the default registry at %s (%s). Both run when the package loads, so the second registration panics at startup (\"duplicate metrics collector registration attempted\", or \"a previously registered descriptor with the same fully-qualified name\" when labels or help differ).", n, loc(first.d), first.why)
			if where != "" {
				msg = fmt.Sprintf("%q is also registered with the default registry at %s (%s). %s links both packages, so it panics at startup (\"duplicate metrics collector registration attempted\", or \"a previously registered descriptor with the same fully-qualified name\" when labels or help differ).", n, loc(first.d), first.why, where)
			}
			out = append(out, Finding{Kind: "DUPLICATE", Effect: "panic", File: second.d.posn.Filename, Line: second.d.posn.Line, Metric: n, Message: msg})
		}
	}
	return out
}

type mainClosure struct {
	main *pkg
	set  map[*pkg]bool
}

func (a *analysis) mainClosures() []mainClosure {
	var out []mainClosure
	for _, p := range a.load.pkgs {
		if p.name != "main" {
			continue
		}
		set := map[*pkg]bool{}
		var visit func(q *pkg)
		visit = func(q *pkg) {
			if set[q] {
				return
			}
			set[q] = true
			ips := make([]string, 0, len(q.imports))
			for ip := range q.imports {
				ips = append(ips, ip)
			}
			sort.Strings(ips)
			for _, ip := range ips {
				if t := a.load.byPath[ip]; t != nil {
					visit(t)
				}
			}
		}
		visit(p)
		out = append(out, mainClosure{p, set})
	}
	return out
}

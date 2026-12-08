package main

import (
	"go/ast"
	"go/token"
	"sort"
	"strings"
)

type ctorSpec struct {
	family string // counter, gauge, histogram, summary, untyped
	vec    bool
	fn     bool
}

var metricCtors = map[string]ctorSpec{
	"NewCounter":      {"counter", false, false},
	"NewCounterVec":   {"counter", true, false},
	"NewCounterFunc":  {"counter", false, true},
	"NewGauge":        {"gauge", false, false},
	"NewGaugeVec":     {"gauge", true, false},
	"NewGaugeFunc":    {"gauge", false, true},
	"NewHistogram":    {"histogram", false, false},
	"NewHistogramVec": {"histogram", true, false},
	"NewSummary":      {"summary", false, false},
	"NewSummaryVec":   {"summary", true, false},
	"NewUntypedFunc":  {"untyped", false, true},
}

// constMetricArgs is the index of the first label value argument of the
// functions that build a metric from a Desc.
var constMetricArgs = map[string]int{
	"NewConstMetric":                            3,
	"MustNewConstMetric":                        3,
	"NewConstMetricWithCreatedTimestamp":        4,
	"MustNewConstMetricWithCreatedTimestamp":    4,
	"NewConstHistogram":                         4,
	"MustNewConstHistogram":                     4,
	"NewConstHistogramWithCreatedTimestamp":     5,
	"MustNewConstHistogramWithCreatedTimestamp": 5,
	"NewConstSummary":                           4,
	"MustNewConstSummary":                       4,
	"NewConstSummaryWithCreatedTimestamp":       5,
	"MustNewConstSummaryWithCreatedTimestamp":   5,
	"NewConstNativeHistogram":                   9,
	"MustNewConstNativeHistogram":               9,
}

// Methods that take label values in declaration order, and what a wrong
// count does.
var valuesMethods = map[string]string{
	"WithLabelValues":          "panic",
	"GetMetricWithLabelValues": "error",
	"DeleteLabelValues":        "noop",
}

var mapMethods = map[string]string{
	"With":          "panic",
	"GetMetricWith": "error",
	"Delete":        "noop",
}

var updateMethods = map[string]bool{
	"Inc": true, "Add": true, "Dec": true, "Sub": true, "Set": true, "SetToCurrentTime": true,
	"Observe": true, "AddWithExemplar": true, "ObserveWithExemplar": true,
	"WithLabelValues": true, "GetMetricWithLabelValues": true, "With": true, "GetMetricWith": true,
	"CurryWith": true, "MustCurryWith": true,
}

type def struct {
	key       keyT
	tracked   bool
	pkg       *pkg
	file      *srcFile
	posn      token.Position
	ctor      string
	spec      ctorSpec
	desc      bool
	reg       string // manual, default, registry, none, unknown
	fq        string
	fqKnown   bool
	labels    []string
	labelsOK  bool
	consts    []string
	constsOK  bool
	emptyName bool
	pkgLevel  bool
}

type use struct {
	file   *srcFile
	posn   token.Position
	method string
	call   *ast.CallExpr
	ctx    *walkCtx
	start  int // first label value argument, for const metrics
}

type regRef struct {
	posn      token.Position
	defaultRg bool
	atInit    bool
}

type keyInfo struct {
	defs      []*def
	uses      []use
	regs      []regRef
	escapes   int
	ambiguous bool
	curried   bool
	descUses  []use
}

type analysis struct {
	fset      *token.FileSet
	load      *loadResult
	keys      map[keyT]*keyInfo
	factories map[keyT]string
	mutated   map[string]map[string]bool
	defs      []*def
	inline    []use // const metric calls with an inline NewDesc
	stats     stats
	notes     []string
}

type stats struct {
	Packages     int `json:"packages"`
	Files        int `json:"files"`
	PromFiles    int `json:"files_importing_client_golang"`
	Metrics      int `json:"metrics"`
	Descs        int `json:"descs"`
	LabelChecked int `json:"label_calls_checked"`
	LabelSkipped int `json:"label_calls_not_checked"`
	MetricsNoKey int `json:"metrics_not_followed"`
	DotImports   int `json:"dot_imports"`
}

// inspect walks n, passing each node's ancestors.
func inspect(n ast.Node, fn func(n ast.Node, stack []ast.Node) bool) {
	var stack []ast.Node
	ast.Inspect(n, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return false
		}
		if !fn(n, stack) {
			return false
		}
		stack = append(stack, n)
		return true
	})
}

// funcLocals lists every name declared inside a function, including
// parameters and the names of nested function literals.
func funcLocals(scope ast.Node) map[string]bool {
	out := map[string]bool{}
	addFields := func(fl *ast.FieldList) {
		if fl == nil {
			return
		}
		for _, f := range fl.List {
			for _, n := range f.Names {
				out[n.Name] = true
			}
		}
	}
	ast.Inspect(scope, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			addFields(x.Recv)
			addFields(x.Type.Params)
			addFields(x.Type.Results)
		case *ast.FuncLit:
			addFields(x.Type.Params)
			addFields(x.Type.Results)
		case *ast.AssignStmt:
			if x.Tok == token.DEFINE {
				for _, l := range x.Lhs {
					if id, ok := l.(*ast.Ident); ok {
						out[id.Name] = true
					}
				}
			}
		case *ast.ValueSpec:
			for _, id := range x.Names {
				out[id.Name] = true
			}
		case *ast.RangeStmt:
			if x.Tok == token.DEFINE {
				if id, ok := x.Key.(*ast.Ident); ok {
					out[id.Name] = true
				}
				if id, ok := x.Value.(*ast.Ident); ok {
					out[id.Name] = true
				}
			}
		case *ast.TypeSpec:
			out[x.Name.Name] = true
		}
		return true
	})
	delete(out, "_")
	return out
}

// eachNode walks every file with a context that tracks the enclosing
// top-level function.
func (a *analysis) eachNode(fn func(c *walkCtx, n ast.Node, stack []ast.Node) bool) {
	localsCache := map[ast.Node]map[string]bool{}
	for _, p := range a.load.pkgs {
		for _, f := range p.files {
			c := &walkCtx{a: a, p: p, f: f, locals: map[string]bool{}}
			inspect(f.ast, func(n ast.Node, stack []ast.Node) bool {
				var scope ast.Node
				init := false
				for _, s := range stack {
					if fd, ok := s.(*ast.FuncDecl); ok {
						scope = fd
						init = fd.Recv == nil && fd.Name.Name == "init"
						break
					}
					if fl, ok := s.(*ast.FuncLit); ok {
						scope = fl
						break
					}
				}
				if scope != c.scope {
					c = &walkCtx{a: a, p: p, f: f, scope: scope, inInit: init}
					if scope == nil {
						c.locals = map[string]bool{}
					} else {
						l, ok := localsCache[scope]
						if !ok {
							l = funcLocals(scope)
							localsCache[scope] = l
						}
						c.locals = l
					}
				}
				return fn(c, n, stack)
			})
		}
	}
}

func analyze(lr *loadResult, fset *token.FileSet) *analysis {
	a := &analysis{fset: fset, load: lr, keys: map[keyT]*keyInfo{}, factories: map[keyT]string{}, mutated: map[string]map[string]bool{}}
	a.stats.Packages = len(lr.pkgs)
	a.stats.Files = lr.files
	for _, p := range lr.pkgs {
		for _, f := range p.files {
			if f.promAlias != "" || f.autoAlias != "" {
				a.stats.PromFiles++
			}
			if f.dotImport {
				a.stats.DotImports++
			}
		}
	}
	a.findMutations()
	a.findFactories()
	a.findDefs()
	a.findRefs()
	return a
}

// findMutations records package-level names that are assigned, have their
// address taken or are changed in place after their declaration.
func (a *analysis) findMutations() {
	a.eachNode(func(c *walkCtx, n ast.Node, stack []ast.Node) bool {
		mark := func(e ast.Expr) {
			name := base(e)
			if name == "" || c.locals[name] {
				return
			}
			if a.mutated[c.p.id] == nil {
				a.mutated[c.p.id] = map[string]bool{}
			}
			a.mutated[c.p.id][name] = true
			// x.pkgvar = ... from another package
			if sel, ok := e.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && c.isPkgName(id) {
					if tp := a.load.byPath[c.f.imports[id.Name]]; tp != nil {
						if a.mutated[tp.id] == nil {
							a.mutated[tp.id] = map[string]bool{}
						}
						a.mutated[tp.id][sel.Sel.Name] = true
					}
				}
			}
		}
		switch x := n.(type) {
		case *ast.AssignStmt:
			if c.scope != nil {
				for _, l := range x.Lhs {
					if x.Tok == token.DEFINE {
						if _, ok := l.(*ast.Ident); ok {
							continue
						}
					}
					mark(l)
				}
			}
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				mark(x.X)
			}
		case *ast.IncDecStmt:
			mark(x.X)
		case *ast.CallExpr:
			if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "delete" && len(x.Args) > 0 {
				mark(x.Args[0])
			}
		}
		return true
	})
}

// binding finds where the value of call is stored.
func (a *analysis) binding(c *walkCtx, call ast.Expr, stack []ast.Node) (keyT, bool, bool) {
	var child ast.Node = call
	i := len(stack) - 1
	for i >= 0 {
		switch p := stack[i].(type) {
		case *ast.ParenExpr:
			child = p
			i--
			continue
		case *ast.UnaryExpr:
			if p.Op == token.AND {
				child = p
				i--
				continue
			}
		}
		break
	}
	if i < 0 {
		return keyT{}, false, false
	}
	switch p := stack[i].(type) {
	case *ast.ValueSpec:
		for j, v := range p.Values {
			if v == child && len(p.Values) == len(p.Names) {
				if c.scope == nil {
					return keyT{"var:" + c.p.id, p.Names[j].Name}, true, true
				}
				return keyT{"local:" + c.scopeID(), p.Names[j].Name}, true, false
			}
		}
	case *ast.AssignStmt:
		if len(p.Lhs) != len(p.Rhs) {
			return keyT{}, false, false
		}
		for j, v := range p.Rhs {
			if v != child {
				continue
			}
			k, ok := c.resolveKey(p.Lhs[j])
			if !ok {
				return keyT{}, false, false
			}
			if _, isIdx := unparen(p.Lhs[j]).(*ast.IndexExpr); isIdx {
				return keyT{}, false, false
			}
			return k, true, c.inInit && strings.HasPrefix(k.scope, "var:")
		}
	case *ast.KeyValueExpr:
		if p.Value == child && i > 0 {
			if _, ok := stack[i-1].(*ast.CompositeLit); ok {
				if id, ok := p.Key.(*ast.Ident); ok {
					scope := "field:" + c.p.id
					if ast.IsExported(id.Name) {
						scope = "field:*"
					}
					return keyT{scope, id.Name}, true, false
				}
			}
		}
	}
	return keyT{}, false, false
}

// factoryReg returns how a promauto.With call registers: "none" for a nil
// registerer.
func (c *walkCtx) factoryReg(call *ast.CallExpr) (string, bool) {
	sel, ok := unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || !c.isAuto(sel.X) || sel.Sel.Name != "With" || len(call.Args) != 1 {
		return "", false
	}
	if id, ok := unparen(call.Args[0]).(*ast.Ident); ok && id.Name == "nil" {
		return "none", true
	}
	return "registry", true
}

func (a *analysis) findFactories() {
	a.eachNode(func(c *walkCtx, n ast.Node, stack []ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		reg, ok := c.factoryReg(call)
		if !ok {
			return true
		}
		if k, ok, _ := a.binding(c, call, stack); ok {
			if old, seen := a.factories[k]; seen && old != reg {
				reg = "unknown"
			}
			a.factories[k] = reg
		}
		return true
	})
}

// metricCtor reports whether call constructs a metric, and how the metric
// is registered.
func (c *walkCtx) metricCtor(call *ast.CallExpr) (string, ctorSpec, string, bool, bool) {
	sel, ok := unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return "", ctorSpec{}, "", false, false
	}
	name := sel.Sel.Name
	spec, isCtor := metricCtors[name]
	if !isCtor {
		return "", ctorSpec{}, "", false, false
	}
	x := unparen(sel.X)
	if c.isProm(x) {
		return name, spec, "manual", false, true
	}
	if c.isAuto(x) {
		return name, spec, "default", false, true
	}
	if s, ok := x.(*ast.SelectorExpr); ok && s.Sel.Name == "V2" && c.isProm(s.X) && spec.vec {
		return name, spec, "manual", true, true
	}
	if inner, ok := x.(*ast.CallExpr); ok {
		if reg, ok := c.factoryReg(inner); ok {
			return name, spec, reg, false, true
		}
	}
	if k, ok := c.resolveKey(x); ok {
		if reg, ok := c.a.factories[k]; ok {
			return name, spec, reg, false, true
		}
	}
	return "", ctorSpec{}, "", false, false
}

// descCtor reports whether call is prometheus.NewDesc or V2.NewDesc.
func (c *walkCtx) descCtor(call *ast.CallExpr) bool {
	sel, ok := unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "NewDesc" || len(call.Args) < 3 {
		return false
	}
	x := unparen(sel.X)
	if c.isProm(x) {
		return true
	}
	if s, ok := x.(*ast.SelectorExpr); ok && s.Sel.Name == "V2" && c.isProm(s.X) {
		return true
	}
	return false
}

func (c *walkCtx) constMetricCall(call *ast.CallExpr) (string, int, bool) {
	sel, ok := unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || !c.isProm(sel.X) {
		return "", 0, false
	}
	start, ok := constMetricArgs[sel.Sel.Name]
	return sel.Sel.Name, start, ok
}

func (a *analysis) info(k keyT) *keyInfo {
	ki := a.keys[k]
	if ki == nil {
		ki = &keyInfo{}
		a.keys[k] = ki
	}
	return ki
}

func (a *analysis) findDefs() {
	a.eachNode(func(c *walkCtx, n ast.Node, stack []ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if name, spec, reg, v2, ok := c.metricCtor(call); ok {
			d := &def{pkg: c.p, file: c.f, posn: a.fset.Position(call.Pos()), ctor: name, spec: spec, reg: reg}
			a.fillMetric(c, d, call, v2)
			d.key, d.tracked, d.pkgLevel = a.binding(c, call, stack)
			a.addDef(d)
			return true
		}
		if c.descCtor(call) {
			d := &def{pkg: c.p, file: c.f, posn: a.fset.Position(call.Pos()), ctor: "NewDesc", desc: true}
			d.fq, d.fqKnown = c.str(call.Args[0], 0)
			d.labels, d.labelsOK = c.strList(call.Args[2], 0)
			if len(call.Args) > 3 {
				d.consts, d.constsOK = c.labelKeys(call.Args[3], 0)
			} else {
				d.consts, d.constsOK = []string{}, true
			}
			d.key, d.tracked, d.pkgLevel = a.binding(c, call, stack)
			a.addDef(d)
		}
		return true
	})
}

func (a *analysis) addDef(d *def) {
	a.defs = append(a.defs, d)
	if d.desc {
		a.stats.Descs++
	} else {
		a.stats.Metrics++
	}
	if !d.tracked {
		if !d.desc {
			a.stats.MetricsNoKey++
		}
		return
	}
	ki := a.info(d.key)
	ki.defs = append(ki.defs, d)
}

func (a *analysis) fillMetric(c *walkCtx, d *def, call *ast.CallExpr, v2 bool) {
	if len(call.Args) == 0 {
		return
	}
	opts, oc := c.optsLit(call.Args[0])
	if v2 {
		if opts != nil {
			if lv, ok := field(opts, "VariableLabels"); ok {
				d.labels, d.labelsOK = oc.strList(lv, 0)
			} else if keyedOnly(opts) {
				d.labels, d.labelsOK = []string{}, true
			}
			// The embedded options carry the name.
			embedded := map[string]string{"counter": "CounterOpts", "gauge": "GaugeOpts", "histogram": "HistogramOpts", "summary": "SummaryOpts"}[d.spec.family]
			if inner, ok := field(opts, embedded); ok {
				opts, oc = oc.optsLit(inner)
			} else {
				opts = nil
			}
		}
	} else if d.spec.vec {
		if len(call.Args) > 1 {
			d.labels, d.labelsOK = c.strList(call.Args[1], 0)
		}
	} else {
		d.labels, d.labelsOK = []string{}, true
	}
	if opts == nil || !keyedOnly(opts) {
		return
	}
	var parts [3]string
	known := true
	for i, f := range []string{"Namespace", "Subsystem", "Name"} {
		if v, ok := field(opts, f); ok {
			s, ok := oc.str(v, 0)
			if !ok {
				known = false
				continue
			}
			parts[i] = s
		}
	}
	if known {
		d.fq, d.fqKnown = buildFQName(parts[0], parts[1], parts[2]), true
		d.emptyName = d.fq == ""
	}
	if v, ok := field(opts, "ConstLabels"); ok {
		d.consts, d.constsOK = oc.labelKeys(v, 0)
	} else {
		d.consts, d.constsOK = []string{}, true
	}
}

func isRegisterCall(c *walkCtx, call *ast.CallExpr) (bool, bool) {
	switch f := unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		if f.Sel.Name == "MustRegister" || f.Sel.Name == "Register" {
			return true, c.isProm(f.X)
		}
	case *ast.Ident:
		if f.Name == "MustRegister" || f.Name == "Register" {
			return true, false
		}
	}
	return false, false
}

func isDefCall(c *walkCtx, e ast.Expr) bool {
	call, ok := unparen(e).(*ast.CallExpr)
	if !ok {
		if u, ok := unparen(e).(*ast.UnaryExpr); ok && u.Op == token.AND {
			return isDefCall(c, u.X)
		}
		return false
	}
	if _, _, _, _, ok := c.metricCtor(call); ok {
		return true
	}
	if c.descCtor(call) {
		return true
	}
	if _, ok := c.factoryReg(call); ok {
		return true
	}
	return false
}

func (a *analysis) findRefs() {
	a.eachNode(func(c *walkCtx, n ast.Node, stack []ast.Node) bool {
		// Inline descriptors: prometheus.MustNewConstMetric(prometheus.NewDesc(...), ...)
		if call, ok := n.(*ast.CallExpr); ok {
			if name, start, ok := c.constMetricCall(call); ok && len(call.Args) > 0 {
				if inner, ok := unparen(call.Args[0]).(*ast.CallExpr); ok && c.descCtor(inner) {
					a.inline = append(a.inline, use{file: c.f, posn: a.fset.Position(call.Pos()), method: name, call: call, ctx: c, start: start})
				}
			}
		}
		// A struct field set in a composite literal from something other
		// than a constructor makes the field's contents unknown.
		if kv, ok := n.(*ast.KeyValueExpr); ok && len(stack) > 0 {
			if _, ok := stack[len(stack)-1].(*ast.CompositeLit); ok {
				if id, ok := kv.Key.(*ast.Ident); ok && !isDefCall(c, kv.Value) {
					scope := "field:" + c.p.id
					if ast.IsExported(id.Name) {
						scope = "field:*"
					}
					if ki := a.keys[keyT{scope, id.Name}]; ki != nil {
						ki.ambiguous = true
					}
				}
			}
		}
		var expr ast.Expr
		switch x := n.(type) {
		case *ast.Ident, *ast.SelectorExpr:
			expr = x.(ast.Expr)
		default:
			return true
		}
		var parent ast.Node
		if len(stack) > 0 {
			parent = stack[len(stack)-1]
		}
		if id, ok := expr.(*ast.Ident); ok {
			switch p := parent.(type) {
			case *ast.SelectorExpr:
				if p.Sel == id {
					return false
				}
			case *ast.KeyValueExpr:
				if p.Key == id {
					return false
				}
			case *ast.Field, *ast.ValueSpec, *ast.FuncDecl, *ast.LabeledStmt, *ast.BranchStmt, *ast.ImportSpec, *ast.TypeSpec:
				return false
			case *ast.AssignStmt:
				if p.Tok == token.DEFINE {
					for _, l := range p.Lhs {
						if l == id {
							return false
						}
					}
				}
			}
		}
		k, ok := c.resolveKey(expr)
		if !ok {
			return true
		}
		ki := a.keys[k]
		if ki == nil {
			return true
		}
		a.classify(c, ki, expr, stack)
		return false
	})
}

// classify records how a reference to a stored metric or descriptor is
// used.
func (a *analysis) classify(c *walkCtx, ki *keyInfo, expr ast.Expr, stack []ast.Node) {
	var child ast.Node = expr
	i := len(stack) - 1
	for i >= 0 {
		if pe, ok := stack[i].(*ast.ParenExpr); ok {
			child = pe
			i--
			continue
		}
		if se, ok := stack[i].(*ast.StarExpr); ok {
			child = se
			i--
			continue
		}
		break
	}
	if i < 0 {
		ki.escapes++
		return
	}
	switch p := stack[i].(type) {
	case *ast.SelectorExpr:
		if p.X == child && i > 0 {
			if call, ok := stack[i-1].(*ast.CallExpr); ok && call.Fun == p {
				m := p.Sel.Name
				if m == "CurryWith" || m == "MustCurryWith" {
					ki.curried = true
				}
				if m == "Describe" || m == "Collect" {
					ki.escapes++
				}
				ki.uses = append(ki.uses, use{file: c.f, posn: a.fset.Position(p.Sel.Pos()), method: m, call: call, ctx: c})
				return
			}
		}
		ki.escapes++
	case *ast.CallExpr:
		if name, start, ok := c.constMetricCall(p); ok && len(p.Args) > 0 && p.Args[0] == child {
			ki.descUses = append(ki.descUses, use{file: c.f, posn: a.fset.Position(p.Pos()), method: name, call: p, ctx: c, start: start})
			return
		}
		if reg, dflt := isRegisterCall(c, p); reg {
			for _, arg := range p.Args {
				if arg == child {
					ki.regs = append(ki.regs, regRef{posn: a.fset.Position(p.Pos()), defaultRg: dflt, atInit: c.scope == nil || c.inInit})
					return
				}
			}
		}
		if sel, ok := unparen(p.Fun).(*ast.SelectorExpr); ok && sel.Sel.Name == "Unregister" {
			return
		}
		ki.escapes++
	case *ast.AssignStmt:
		for j, l := range p.Lhs {
			if l == child {
				if len(p.Lhs) == len(p.Rhs) && isDefCall(c, p.Rhs[j]) {
					return
				}
				ki.ambiguous = true
				ki.escapes++
				return
			}
		}
		ki.escapes++
	case *ast.BinaryExpr:
		// nil checks
		if p.Op == token.EQL || p.Op == token.NEQ {
			return
		}
		ki.escapes++
	default:
		ki.escapes++
	}
}

func sortedKeys(m map[keyT]*keyInfo) []keyT {
	out := make([]keyT, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].scope != out[j].scope {
			return out[i].scope < out[j].scope
		}
		return out[i].name < out[j].name
	})
	return out
}

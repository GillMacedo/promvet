package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

// keyT names where a metric or descriptor is stored: a package-level
// variable, a struct field (by name, per package or module-wide when
// exported) or a local variable of one top-level function.
type keyT struct{ scope, name string }

func (k keyT) String() string { return k.scope + "." + k.name }

// walkCtx is the position of a node: its package, file and enclosing
// top-level function.
type walkCtx struct {
	a      *analysis
	p      *pkg
	f      *srcFile
	scope  ast.Node // FuncDecl or outermost FuncLit, nil at package level
	locals map[string]bool
	inInit bool
}

func unparen(e ast.Expr) ast.Expr {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		default:
			return e
		}
	}
}

func (c *walkCtx) scopeID() string {
	if c.scope == nil {
		return ""
	}
	return c.p.id + "@" + c.a.fset.Position(c.scope.Pos()).String()
}

// isPkgName reports whether id refers to an imported package in this file.
func (c *walkCtx) isPkgName(id *ast.Ident) bool {
	if c.locals[id.Name] || c.p.valueCount[id.Name] > 0 {
		return false
	}
	_, ok := c.f.imports[id.Name]
	return ok
}

func (c *walkCtx) isProm(e ast.Expr) bool {
	id, ok := unparen(e).(*ast.Ident)
	return ok && c.f.promAlias != "" && id.Name == c.f.promAlias && c.isPkgName(id)
}

func (c *walkCtx) isAuto(e ast.Expr) bool {
	id, ok := unparen(e).(*ast.Ident)
	return ok && c.f.autoAlias != "" && id.Name == c.f.autoAlias && c.isPkgName(id)
}

// resolveKey maps an expression to the storage it names, if any.
func (c *walkCtx) resolveKey(e ast.Expr) (keyT, bool) {
	switch x := unparen(e).(type) {
	case *ast.StarExpr:
		return c.resolveKey(x.X)
	case *ast.Ident:
		if x.Name == "_" {
			return keyT{}, false
		}
		if c.locals[x.Name] {
			return keyT{"local:" + c.scopeID(), x.Name}, true
		}
		if c.p.valueCount[x.Name] > 0 && !c.p.consts[x.Name] {
			return keyT{"var:" + c.p.id, x.Name}, true
		}
		return keyT{}, false
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && c.isPkgName(id) {
			if tp := c.a.load.byPath[c.f.imports[id.Name]]; tp != nil {
				if tp.valueCount[x.Sel.Name] > 0 && !tp.consts[x.Sel.Name] {
					return keyT{"var:" + tp.id, x.Sel.Name}, true
				}
			}
			return keyT{}, false
		}
		if ast.IsExported(x.Sel.Name) {
			return keyT{"field:*", x.Sel.Name}, true
		}
		return keyT{"field:" + c.p.id, x.Sel.Name}, true
	}
	return keyT{}, false
}

// localDefs finds the single definition of a local variable in the
// current function and reports whether the variable is changed anywhere
// after it, in a way that could change its contents.
func (c *walkCtx) localDef(name string) (ast.Expr, bool) {
	if c.scope == nil || !c.locals[name] {
		return nil, false
	}
	var def ast.Expr
	defs := 0
	changed := false
	ast.Inspect(c.scope, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			for i, l := range x.Lhs {
				if base(l) == name {
					if id, ok := l.(*ast.Ident); ok && id.Name == name && len(x.Lhs) == len(x.Rhs) && (x.Tok == token.DEFINE || x.Tok == token.ASSIGN) && defs == 0 {
						def = x.Rhs[i]
						defs++
					} else {
						changed = true
					}
				}
			}
		case *ast.ValueSpec:
			for i, n := range x.Names {
				if n.Name == name {
					defs++
					if len(x.Values) == len(x.Names) {
						def = x.Values[i]
					}
				}
			}
		case *ast.UnaryExpr:
			if x.Op == token.AND && base(x.X) == name {
				changed = true
			}
		case *ast.IncDecStmt:
			if base(x.X) == name {
				changed = true
			}
		case *ast.RangeStmt:
			if base(x.Key) == name || base(x.Value) == name {
				changed = true
			}
		case *ast.CallExpr:
			if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "delete" && len(x.Args) > 0 && base(x.Args[0]) == name {
				changed = true
			}
		}
		return true
	})
	if defs != 1 || changed || def == nil {
		return nil, false
	}
	return def, true
}

// base returns the root identifier name of x, x.f, x[i], *x.
func base(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			return x.Name
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		default:
			return ""
		}
	}
}

// valueOf follows an identifier to the expression it was set to, when it
// is set once and never changed.
func (c *walkCtx) valueOf(e ast.Expr) (ast.Expr, *walkCtx, bool) {
	switch x := unparen(e).(type) {
	case *ast.Ident:
		if c.locals[x.Name] {
			v, ok := c.localDef(x.Name)
			return v, c, ok
		}
		if c.p.valueCount[x.Name] == 1 && !c.a.mutated[c.p.id][x.Name] {
			v, ok := c.p.values[x.Name]
			if !ok {
				return nil, nil, false
			}
			return v, c.pkgCtx(c.p, c.fileOf(c.p, v)), true
		}
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok && c.isPkgName(id) {
			tp := c.a.load.byPath[c.f.imports[id.Name]]
			if tp != nil && tp.valueCount[x.Sel.Name] == 1 && !c.a.mutated[tp.id][x.Sel.Name] {
				v, ok := tp.values[x.Sel.Name]
				if !ok {
					return nil, nil, false
				}
				return v, c.pkgCtx(tp, c.fileOf(tp, v)), true
			}
		}
	}
	return nil, nil, false
}

func (c *walkCtx) fileOf(p *pkg, e ast.Expr) *srcFile {
	for _, f := range p.files {
		if f.ast.Pos() <= e.Pos() && e.End() <= f.ast.End() {
			return f
		}
	}
	return p.files[0]
}

func (c *walkCtx) pkgCtx(p *pkg, f *srcFile) *walkCtx {
	return &walkCtx{a: c.a, p: p, f: f, locals: map[string]bool{}}
}

// str resolves a constant string expression.
func (c *walkCtx) str(e ast.Expr, depth int) (string, bool) {
	if depth > 8 {
		return "", false
	}
	switch x := unparen(e).(type) {
	case *ast.BasicLit:
		if x.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(x.Value)
		return s, err == nil
	case *ast.BinaryExpr:
		if x.Op != token.ADD {
			return "", false
		}
		a, ok1 := c.str(x.X, depth+1)
		b, ok2 := c.str(x.Y, depth+1)
		return a + b, ok1 && ok2
	case *ast.CallExpr:
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok && c.isProm(sel.X) && sel.Sel.Name == "BuildFQName" && len(x.Args) == 3 {
			var parts [3]string
			for i := range parts {
				s, ok := c.str(x.Args[i], depth+1)
				if !ok {
					return "", false
				}
				parts[i] = s
			}
			return buildFQName(parts[0], parts[1], parts[2]), true
		}
		if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "string" && len(x.Args) == 1 {
			return c.str(x.Args[0], depth+1)
		}
	case *ast.Ident, *ast.SelectorExpr:
		v, vc, ok := c.valueOf(x)
		if ok {
			return vc.str(v, depth+1)
		}
	}
	return "", false
}

func buildFQName(ns, sub, name string) string {
	if name == "" {
		return ""
	}
	var parts []string
	for _, p := range []string{ns, sub, name} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "_")
}

// strList resolves a label name list.
func (c *walkCtx) strList(e ast.Expr, depth int) ([]string, bool) {
	if depth > 8 {
		return nil, false
	}
	switch x := unparen(e).(type) {
	case *ast.Ident:
		if x.Name == "nil" && !c.locals["nil"] && c.p.valueCount["nil"] == 0 {
			return []string{}, true
		}
		v, vc, ok := c.valueOf(x)
		if ok {
			return vc.strList(v, depth+1)
		}
	case *ast.SelectorExpr:
		v, vc, ok := c.valueOf(x)
		if ok {
			return vc.strList(v, depth+1)
		}
	case *ast.CallExpr:
		// prometheus.UnconstrainedLabels(x) conversion
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok && c.isProm(sel.X) && sel.Sel.Name == "UnconstrainedLabels" && len(x.Args) == 1 {
			return c.strList(x.Args[0], depth+1)
		}
	case *ast.CompositeLit:
		if !c.isStringSliceType(x.Type) {
			return nil, false
		}
		constrained := false
		if sel, ok := x.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "ConstrainedLabels" {
			constrained = true
		}
		out := []string{}
		for _, el := range x.Elts {
			if constrained {
				cl, ok := el.(*ast.CompositeLit)
				if !ok {
					return nil, false
				}
				name, found := "", false
				for _, f := range cl.Elts {
					kv, ok := f.(*ast.KeyValueExpr)
					if !ok {
						return nil, false
					}
					if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Name" {
						s, ok := c.str(kv.Value, depth+1)
						if !ok {
							return nil, false
						}
						name, found = s, true
					}
				}
				if !found {
					return nil, false
				}
				out = append(out, name)
				continue
			}
			if _, ok := el.(*ast.KeyValueExpr); ok {
				return nil, false
			}
			s, ok := c.str(el, depth+1)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	return nil, false
}

func (c *walkCtx) isStringSliceType(t ast.Expr) bool {
	switch x := t.(type) {
	case *ast.ArrayType:
		id, ok := x.Elt.(*ast.Ident)
		return ok && x.Len == nil && id.Name == "string"
	case *ast.SelectorExpr:
		return c.isProm(x.X) && (x.Sel.Name == "UnconstrainedLabels" || x.Sel.Name == "ConstrainedLabels")
	}
	return false
}

// labelKeys resolves the keys of a prometheus.Labels or map[string]string
// literal.
func (c *walkCtx) labelKeys(e ast.Expr, depth int) ([]string, bool) {
	if depth > 8 {
		return nil, false
	}
	switch x := unparen(e).(type) {
	case *ast.Ident:
		if x.Name == "nil" && !c.locals["nil"] && c.p.valueCount["nil"] == 0 {
			return []string{}, true
		}
		v, vc, ok := c.valueOf(x)
		if ok {
			return vc.labelKeys(v, depth+1)
		}
	case *ast.SelectorExpr:
		v, vc, ok := c.valueOf(x)
		if ok {
			return vc.labelKeys(v, depth+1)
		}
	case *ast.CompositeLit:
		ok := false
		switch t := x.Type.(type) {
		case *ast.SelectorExpr:
			ok = c.isProm(t.X) && t.Sel.Name == "Labels"
		case *ast.MapType:
			k, ok1 := t.Key.(*ast.Ident)
			v, ok2 := t.Value.(*ast.Ident)
			ok = ok1 && ok2 && k.Name == "string" && v.Name == "string"
		}
		if !ok {
			return nil, false
		}
		out := []string{}
		for _, el := range x.Elts {
			kv, ok := el.(*ast.KeyValueExpr)
			if !ok {
				return nil, false
			}
			s, ok := c.str(kv.Key, depth+1)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	return nil, false
}

// optsLit finds the composite literal for a metric's options.
func (c *walkCtx) optsLit(e ast.Expr) (*ast.CompositeLit, *walkCtx) {
	e = unparen(e)
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
		e = unparen(u.X)
	}
	switch x := e.(type) {
	case *ast.CompositeLit:
		return x, c
	case *ast.Ident, *ast.SelectorExpr:
		v, vc, ok := c.valueOf(x)
		if ok {
			return vc.optsLit(v)
		}
	}
	return nil, nil
}

func field(cl *ast.CompositeLit, name string) (ast.Expr, bool) {
	for _, el := range cl.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if k, ok := kv.Key.(*ast.Ident); ok && k.Name == name {
			return kv.Value, true
		}
	}
	return nil, false
}

func keyedOnly(cl *ast.CompositeLit) bool {
	for _, el := range cl.Elts {
		if _, ok := el.(*ast.KeyValueExpr); !ok {
			return false
		}
	}
	return true
}

func quoteList(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	q := make([]string, len(l))
	for i, s := range l {
		q[i] = strconv.Quote(s)
	}
	return strings.Join(q, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

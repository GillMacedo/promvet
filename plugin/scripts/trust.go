package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"sort"
)

// A Go file cut at a line end, or inside a comment or a type name, can
// still parse. These checks look for what such a cut leaves behind:
// a missing final newline, and names that are used but declared nowhere.

var universe = map[string]bool{}

func init() {
	for _, n := range []string{
		"true", "false", "nil", "iota", "_",
		"append", "cap", "clear", "close", "complex", "copy", "delete", "imag", "len", "make", "max", "min", "new", "panic", "print", "println", "real", "recover",
		"any", "bool", "byte", "comparable", "complex64", "complex128", "error", "float32", "float64",
		"int", "int8", "int16", "int32", "int64", "rune", "string", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
	} {
		universe[n] = true
	}
}

// pkgDecls lists the names a package declares at top level, and the type
// parameter names of its generic types.
func pkgDecls(p *pkg) map[string]bool {
	out := map[string]bool{}
	for _, f := range p.files {
		for _, d := range f.ast.Decls {
			switch x := d.(type) {
			case *ast.FuncDecl:
				if x.Recv == nil {
					out[x.Name.Name] = true
				}
			case *ast.GenDecl:
				for _, s := range x.Specs {
					switch sp := s.(type) {
					case *ast.TypeSpec:
						out[sp.Name.Name] = true
						if sp.TypeParams != nil {
							for _, fl := range sp.TypeParams.List {
								for _, n := range fl.Names {
									out[n.Name] = true
								}
							}
						}
					case *ast.ValueSpec:
						for _, n := range sp.Names {
							out[n.Name] = true
						}
					}
				}
			}
		}
	}
	return out
}

// scopeNames lists the names declared inside a function, including type
// parameters and those a generic receiver declares.
func scopeNames(scope ast.Node) map[string]bool {
	out := funcLocals(scope)
	add := func(fl *ast.FieldList) {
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
			add(x.Type.TypeParams)
			if x.Recv != nil {
				for _, f := range x.Recv.List {
					t := f.Type
					if s, ok := t.(*ast.StarExpr); ok {
						t = s.X
					}
					switch ix := t.(type) {
					case *ast.IndexExpr:
						if id, ok := ix.Index.(*ast.Ident); ok {
							out[id.Name] = true
						}
					case *ast.IndexListExpr:
						for _, e := range ix.Indices {
							if id, ok := e.(*ast.Ident); ok {
								out[id.Name] = true
							}
						}
					}
				}
			}
		case *ast.FuncLit:
			add(x.Type.TypeParams)
		case *ast.TypeSpec:
			add(x.TypeParams)
		}
		return true
	})
	return out
}

func (lr *loadResult) checkComplete(fset *token.FileSet, src map[*srcFile][]byte) {
	decls := map[*pkg]map[string]bool{}
	for _, p := range lr.pkgs {
		decls[p] = pkgDecls(p)
	}
	var problems []string
	for _, p := range lr.pkgs {
		dot := false
		for _, f := range p.files {
			b := src[f]
			if len(b) > 0 && b[len(b)-1] != '\n' {
				problems = append(problems, fmt.Sprintf("%s: doesn't end with a newline, so it may be cut off", f.path))
			}
			for _, im := range f.ast.Imports {
				if im.Name != nil && im.Name.Name == "." {
					dot = true
				}
			}
		}
		for _, f := range p.files {
			if dot {
				break
			}
			if msg, ok := undeclared(fset, lr, p, f, decls); ok {
				if f.constrained {
					// Files for other platforms or tags often go unbuilt
					// for years; one that doesn't compile is common.
					lr.notes = append(lr.notes, msg+". The file has a build constraint or platform suffix, so promvet checked the rest.")
					continue
				}
				problems = append(problems, msg)
			}
		}
	}
	sort.Strings(problems)
	lr.untrusted = append(lr.untrusted, problems...)
}

// undeclared returns the first name a file uses that nothing declares.
func undeclared(fset *token.FileSet, lr *loadResult, p *pkg, f *srcFile, decls map[*pkg]map[string]bool) (string, bool) {
	cache := map[ast.Node]map[string]bool{}
	var msg string
	inspect(f.ast, func(n ast.Node, stack []ast.Node) bool {
		if msg != "" {
			return false
		}
		var parent ast.Node
		if len(stack) > 0 {
			parent = stack[len(stack)-1]
		}
		// pkg.Name where pkg is another package that was scanned.
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				if ip, ok := f.imports[id.Name]; ok && !p.locallyDeclared(id.Name, stack, cache) && !decls[p][id.Name] {
					if tp := lr.byPath[ip]; tp != nil && tp != p && !decls[tp][sel.Sel.Name] {
						msg = fmt.Sprintf("%s: uses %s.%s, which %s doesn't declare, so the code doesn't build or a file is cut off", fset.Position(sel.Pos()), id.Name, sel.Sel.Name, tp.dir)
						return false
					}
				}
			}
			return true
		}
		id, ok := n.(*ast.Ident)
		if !ok || id.Name == "_" {
			return true
		}
		switch pp := parent.(type) {
		case *ast.SelectorExpr:
			if pp.Sel == id {
				return true
			}
		case *ast.KeyValueExpr:
			if pp.Key == id {
				return true
			}
		case *ast.Field, *ast.ValueSpec, *ast.FuncDecl, *ast.LabeledStmt, *ast.BranchStmt, *ast.ImportSpec, *ast.TypeSpec, *ast.File:
			return true
		}
		if universe[id.Name] || decls[p][id.Name] {
			return true
		}
		if _, ok := f.imports[id.Name]; ok {
			return true
		}
		if id.Name == "C" {
			return true
		}
		if p.locallyDeclared(id.Name, stack, cache) {
			return true
		}
		if sel, ok := parent.(*ast.SelectorExpr); ok && sel.X == id && f.guessed {
			// Probably an import whose package name differs from its path.
			return true
		}
		msg = fmt.Sprintf("%s: uses %s, which nothing declares, so the code doesn't build or a file is cut off", fset.Position(id.Pos()), id.Name)
		return false
	})
	return msg, msg != ""
}

func (p *pkg) locallyDeclared(name string, stack []ast.Node, cache map[ast.Node]map[string]bool) bool {
	for _, s := range stack {
		switch s.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			names, ok := cache[s]
			if !ok {
				names = scopeNames(s)
				cache[s] = names
			}
			return names[name]
		}
	}
	return false
}

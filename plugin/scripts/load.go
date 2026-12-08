package main

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	promPath = "github.com/prometheus/client_golang/prometheus"
	autoPath = "github.com/prometheus/client_golang/prometheus/promauto"
)

// srcFile is one parsed Go file.
type srcFile struct {
	path        string // path shown to the user
	ast         *ast.File
	imports     map[string]string // local name -> import path
	promAlias   string            // local name of the prometheus package, "" if not imported
	autoAlias   string            // local name of the promauto package
	dotImport   bool              // client_golang imported with "."
	guessed     bool              // some import names are guessed from their paths
	constrained bool              // a build constraint or a GOOS/GOARCH file name suffix
	test        bool
}

// pkg is the files of one directory that share a package clause.
type pkg struct {
	id         string
	dir        string
	name       string
	importPath string
	modDir     string
	files      []*srcFile
	imports    map[string]bool
	values     map[string]ast.Expr // package-level var and const initializers
	valueCount map[string]int      // how many package-level declarations use the name
	consts     map[string]bool
}

type loadResult struct {
	pkgs      []*pkg
	byPath    map[string]*pkg
	files     int
	untrusted []string
	notes     []string
	modRoots  map[string]bool // module directories whose whole tree was scanned
}

var skipDirs = map[string]bool{"vendor": true, "testdata": true, "node_modules": true}

func loadWith(fset *token.FileSet, roots []string, withTests bool) *loadResult {
	res := &loadResult{byPath: map[string]*pkg{}, modRoots: map[string]bool{}}
	byID := map[string]*pkg{}
	cwd, _ := os.Getwd()
	seen := map[string]bool{}
	sources := map[*srcFile][]byte{}
	modCache := map[string][2]string{}

	addFile := func(abs string) {
		if seen[abs] {
			return
		}
		seen[abs] = true
		test := strings.HasSuffix(abs, "_test.go")
		if test && !withTests {
			return
		}
		show := abs
		if rel, err := filepath.Rel(cwd, abs); err == nil && !strings.HasPrefix(rel, "..") {
			show = rel
		}
		res.files++
		src, err := os.ReadFile(abs)
		if err != nil {
			res.untrusted = append(res.untrusted, fmt.Sprintf("%s: can't read: %v", show, err))
			return
		}
		f, err := parser.ParseFile(fset, show, src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			res.untrusted = append(res.untrusted, fmt.Sprintf("%s: doesn't parse as Go: %s", show, firstLine(err.Error())))
			return
		}
		sf := &srcFile{path: show, ast: f, imports: map[string]string{}, test: test}
		sources[sf] = src
		sf.constrained = hasConstraint(f) || hasPlatformSuffix(filepath.Base(abs))
		for _, im := range f.Imports {
			p, _ := strconv.Unquote(im.Path.Value)
			name := p[strings.LastIndex(p, "/")+1:]
			if im.Name != nil {
				name = im.Name.Name
			} else if p != promPath && p != autoPath {
				// The package name of a module outside the standard
				// library isn't always the last path element.
				if first := strings.SplitN(p, "/", 2)[0]; strings.Contains(first, ".") || guessNames(p)[0] != name {
					sf.guessed = true
					for _, g := range guessNames(p) {
						sf.imports[g] = p
					}
				}
			}
			if name == "." && (p == promPath || p == autoPath) {
				sf.dotImport = true
				continue
			}
			if name == "_" || name == "." {
				continue
			}
			sf.imports[name] = p
			switch p {
			case promPath:
				sf.promAlias = name
			case autoPath:
				sf.autoAlias = name
			}
		}
		dir := filepath.Dir(abs)
		pname := f.Name.Name
		id := dir + "|" + pname
		p := byID[id]
		if p == nil {
			mod, ok := modCache[dir]
			if !ok {
				mod[0], mod[1] = findModule(dir)
				modCache[dir] = mod
			}
			p = &pkg{id: id, dir: dir, name: pname, modDir: mod[1], imports: map[string]bool{},
				values: map[string]ast.Expr{}, valueCount: map[string]int{}, consts: map[string]bool{}}
			if mod[0] != "" {
				rel, _ := filepath.Rel(mod[1], dir)
				p.importPath = mod[0]
				if rel != "." {
					p.importPath += "/" + filepath.ToSlash(rel)
				}
				if strings.HasSuffix(pname, "_test") {
					p.importPath += "_test"
				}
			}
			byID[id] = p
		}
		p.files = append(p.files, sf)
		for _, ip := range sf.imports {
			p.imports[ip] = true
		}
	}

	for _, root := range roots {
		abs, err := filepath.Abs(root)
		if err != nil {
			res.untrusted = append(res.untrusted, fmt.Sprintf("%s: %v", root, err))
			continue
		}
		st, err := os.Stat(abs)
		if err != nil {
			res.untrusted = append(res.untrusted, fmt.Sprintf("%s: %v", root, err))
			continue
		}
		if !st.IsDir() {
			if !strings.HasSuffix(abs, ".go") {
				res.untrusted = append(res.untrusted, fmt.Sprintf("%s: not a directory or a .go file", root))
				continue
			}
			// A file is checked with the rest of its package.
			abs = filepath.Dir(abs)
		}
		if _, err := os.Stat(filepath.Join(abs, "go.mod")); err == nil {
			res.modRoots[abs] = true
		} else if _, mdir := findModule(abs); mdir != "" && mdir == abs {
			res.modRoots[abs] = true
		}
		err = filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				res.untrusted = append(res.untrusted, fmt.Sprintf("%s: %v", path, err))
				return nil
			}
			name := d.Name()
			if d.IsDir() {
				if path != abs && (skipDirs[name] || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
					return filepath.SkipDir
				}
				if path != abs {
					if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
						// A nested module is scanned too, as its own module.
						res.modRoots[path] = true
					}
				}
				return nil
			}
			if strings.HasSuffix(name, ".go") && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_") && d.Type().IsRegular() {
				addFile(path)
			}
			return nil
		})
		if err != nil {
			res.untrusted = append(res.untrusted, fmt.Sprintf("%s: %v", root, err))
		}
	}

	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		p := byID[id]
		res.pkgs = append(res.pkgs, p)
		if p.importPath != "" {
			// A directory with a main file behind "//go:build ignore" has
			// two packages; the library is the one others import.
			if old := res.byPath[p.importPath]; old == nil || (old.name == "main" && p.name != "main") {
				res.byPath[p.importPath] = p
			}
		}
		collectValues(p)
	}
	// Imports of scanned packages get the package's real name.
	for _, p := range res.pkgs {
		for _, f := range p.files {
			for _, im := range f.ast.Imports {
				if im.Name != nil {
					continue
				}
				ip, _ := strconv.Unquote(im.Path.Value)
				if t := res.byPath[ip]; t != nil {
					f.imports[t.name] = ip
				}
			}
		}
	}
	res.checkComplete(fset, sources)
	return res
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " (and more)"
	}
	return s
}

// findModule returns the module path and directory of the nearest go.mod.
func findModule(dir string) (string, string) {
	for d := dir; ; {
		f, err := os.Open(filepath.Join(d, "go.mod"))
		if err == nil {
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if strings.HasPrefix(line, "module") {
					m := strings.TrimSpace(strings.TrimPrefix(line, "module"))
					if i := strings.Index(m, "//"); i >= 0 {
						m = strings.TrimSpace(m[:i])
					}
					f.Close()
					return strings.Trim(m, `"`), d
				}
			}
			f.Close()
			return "", d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", ""
		}
		d = parent
	}
}

func hasConstraint(f *ast.File) bool {
	for _, cg := range f.Comments {
		if cg.Pos() >= f.Package {
			break
		}
		for _, c := range cg.List {
			if strings.HasPrefix(c.Text, "//go:build") || strings.HasPrefix(c.Text, "// +build") {
				return true
			}
		}
	}
	return false
}

var knownOS = map[string]bool{"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true, "hurd": true, "illumos": true, "ios": true, "js": true, "linux": true, "nacl": true, "netbsd": true, "openbsd": true, "plan9": true, "solaris": true, "wasip1": true, "windows": true, "zos": true}
var knownArch = map[string]bool{"386": true, "amd64": true, "arm": true, "arm64": true, "loong64": true, "mips": true, "mipsle": true, "mips64": true, "mips64le": true, "ppc64": true, "ppc64le": true, "riscv64": true, "s390x": true, "wasm": true}

func hasPlatformSuffix(name string) bool {
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".go"), "_test")
	parts := strings.Split(name, "_")
	if len(parts) < 2 {
		return false
	}
	last := parts[len(parts)-1]
	if knownOS[last] || knownArch[last] {
		return true
	}
	return false
}

func collectValues(p *pkg) {
	for _, f := range p.files {
		for _, d := range f.ast.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || (gd.Tok != token.VAR && gd.Tok != token.CONST) {
				continue
			}
			var last []ast.Expr // const blocks repeat the previous expression
			for _, s := range gd.Specs {
				vs := s.(*ast.ValueSpec)
				vals := vs.Values
				if gd.Tok == token.CONST && len(vals) == 0 {
					vals = last
				} else {
					last = vals
				}
				for i, n := range vs.Names {
					p.valueCount[n.Name]++
					if gd.Tok == token.CONST {
						p.consts[n.Name] = true
					}
					if len(vals) == len(vs.Names) {
						p.values[n.Name] = vals[i]
					}
				}
			}
		}
	}
}

// guessNames lists likely package names for an import path:
// gopkg.in/yaml.v3 is yaml, github.com/x/semver/v3 is semver, and
// github.com/x/go-humanize is humanize.
func guessNames(path string) []string {
	parts := strings.Split(path, "/")
	last := parts[len(parts)-1]
	if len(parts) > 1 && len(last) > 1 && last[0] == 'v' && strings.Trim(last[1:], "0123456789") == "" {
		last = parts[len(parts)-2]
	}
	if i := strings.Index(last, ".v"); i > 0 {
		last = last[:i]
	}
	out := []string{last}
	for _, v := range []string{strings.TrimPrefix(last, "go-"), strings.TrimSuffix(last, "-go"), strings.TrimSuffix(last, "-golang"), strings.ReplaceAll(last, "-", ""), strings.ReplaceAll(last, "-", "_")} {
		out = append(out, strings.TrimSuffix(strings.TrimPrefix(v, "go-"), "-go"))
	}
	return out
}

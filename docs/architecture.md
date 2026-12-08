# Architecture

    directories --> load.go: walk, parse each .go file with go/parser, group by directory and package
                             map import paths to scanned packages through go.mod
                --> trust.go: parse errors, no final newline, names nothing declares --> exit 3
                --> analyze.go:
                      1. package-level names that are assigned or changed after declaration
                      2. promauto.With(...) factories and where they are stored
                      3. metric and Desc constructors: kind, labels, name, how registered, where stored
                      4. every reference to that storage: method calls, Register calls, const metric
                         calls, other uses (escapes), reassignments (ambiguous)
                --> check.go: findings and notes

- **Source only.** promvet never builds the code or loads its dependencies, so it works on any checkout with Go installed. The price is no type information: identity comes from names (see below), and anything promvet can't follow is skipped and counted in a note.
- **Storage keys.** A metric is identified by where it is stored: a package variable (`var:` plus the package), an unexported struct field (`field:` plus the package and field name), an exported field (`field:*` plus the name, module-wide) or a local variable (`local:` plus the enclosing top-level function). Locals shadow package variables; `pkg.Name` resolves to a scanned package's variable.
- **Resolving values.** Label lists, label maps, names and options are read from literals, string constants, `BuildFQName`, and variables set once and never changed (`valueOf` and `localDef` in `resolve.go`). Anything else is unknown.
- **Ambiguity.** If a key holds definitions with different labels, or is also set from something that isn't a constructor (an assignment or a composite literal field), label checks on it are skipped. If a key is used in any way other than a method call, a Register call or a nil check, it "escapes", and UNREGISTERED and NEVER-SET are not reported for it.
- **Duplicates.** Only package-level metrics registered with the default registry (promauto, or `prometheus.MustRegister` at package level or in `init`) with a fully known name, in files without build constraints. Two in different packages count only when one `main` package's import closure contains both.
- **Trust.** gofmt ends every file with a newline, so a file without one is treated as cut off. A file cut at a line end usually removes a declaration something else uses, so a name that nothing declares (locals, package scope, imports, builtins) makes the input untrusted. Import names of packages outside the scan are guessed from their paths, and selector bases in files with guessed imports are not checked. Files with build constraints get a note instead, since files for other platforms often don't compile.
- **Exit codes.** 0 done, 1 with `-fail` when there are findings, 2 usage, 3 any input that can't be trusted.

Key choices are in `decisions/`.

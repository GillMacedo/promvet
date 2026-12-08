# promvet

Claude Code skill and Go CLI that reads Go source using github.com/prometheus/client_golang and reports metrics that panic at run time (label values that don't match the declaration, reserved or repeated label names, a missing name, the same name registered twice) or never reach /metrics (never registered, never set).

## Architecture
`plugin/scripts/` holds the tool, standard library only, built by `run.sh` or `go run ./plugin/scripts`. `load.go` walks the directories, parses each Go file with `go/parser`, groups files into packages and maps import paths to scanned packages through go.mod. `trust.go` refuses input that can't be trusted: files that don't parse or don't end with a newline, and names used but declared nowhere. `resolve.go` maps expressions to where a metric is stored (package variable, struct field, local variable) and resolves constant strings and label lists. `analyze.go` finds metric and Desc constructors, where each is stored, and every reference to that storage. `check.go` turns those into findings. `main.go` has flags, exit codes and text output. `plugin/skills/checking-prometheus-metrics/SKILL.md` tells Claude how to use it. See `docs/architecture.md`.

## Commands
- `make test`: gofmt, vet, unit tests and integration tests in `tests/`. The runtime tests in `tests/` need client_golang for the example modules; they skip without network unless `PROMVET_RUNTIME=1`
- `make lint`: plugin and marketplace validation
- `make demo`: run on the examples

## Conventions
- Standard library only. The tool never builds, runs or downloads the code it checks, and never uses the network.
- Unknown is never clean: a file that doesn't parse, doesn't end with a newline, a name nothing declares, no Go files, no client_golang import or no metrics exits 3 with no result. Every new input needs tests for empty, garbage, cut-off and build-log versions.
- When promvet can't tell what a variable or field holds, it skips the check and counts it in a note. It never guesses a finding.
- The findings in `examples/checkout` are shown to happen with client_golang by tests in that module, and `examples/inventory` must stay quiet. New kinds get the same.
- Real code in `examples/` keeps its license file and is described in `examples/README.md`.
- Exit codes are part of the interface: 0, 1 with `-fail`, 2 usage, 3 untrusted.

## Do and don't
- Do quote client_golang's own panic or error text in messages.
- Don't claim a finding on a real project in the README without checking it by hand.

## Definition of done
`make test` and `make lint` pass, and `ROADMAP.md`, `CHANGELOG.md` and docs are updated when relevant.

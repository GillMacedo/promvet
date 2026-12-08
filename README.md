# promvet: find Prometheus metrics in Go code that panic at run time or never reach /metrics

[![CI](https://github.com/GillMacedo/promvet/actions/workflows/ci.yml/badge.svg)](https://github.com/GillMacedo/promvet/actions/workflows/ci.yml) [![MIT license](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

**A Claude Code skill and Go CLI for Go services and exporters that use `github.com/prometheus/client_golang`. It reads the Go source and reports `WithLabelValues`, `With` and `MustNewConstMetric` calls whose labels don't match the declaration ("inconsistent label cardinality" panics), reserved or repeated label names, metric names registered twice ("duplicate metrics collector registration attempted"), and metrics that are never registered or never set.**

client_golang checks labels when the code runs. A call with one label value too few compiles, passes tests that don't reach it, and panics in production, often on an error path. When the call is inside a collector's `Collect`, the panic happens in a goroutine that `Gather` starts, so the whole exporter crashes on the next scrape. Other mistakes never panic: a counter made with `prometheus.NewCounter` and never registered, or a gauge nothing sets, just shows up as No data or 0 on a dashboard.

`promvet` parses the Go files of a module with the standard library's `go/parser`. It doesn't build or run the code and needs none of the module's dependencies. It finds each metric and `Desc`, works out its label names when they are written in the source, follows the variable or struct field it is stored in, and checks every call on it. If a Go file doesn't parse, looks cut off, or uses a name nothing declares, it says so and exits 3 instead of reporting that all is well.

## What you can ask Claude

- "Our exporter crashed with `panic: inconsistent label cardinality`. Which call is it?"
- "Review this PR that adds Prometheus metrics to the payments service."
- "Why does `checkout_payment_retries_total` show No data in Grafana?"
- "Will this service panic at startup with a duplicate metric registration?"
- "Which of our metrics are registered but never updated?"

## Install

As a Claude Code plugin:

    claude plugin marketplace add GillMacedo/promvet
    claude plugin install promvet@promvet-marketplace

Or as a CLI with Go 1.22 or newer. It has no dependencies:

    go run github.com/GillMacedo/promvet/plugin/scripts@v0.1.0 path/to/module

From a clone, use `go run ./plugin/scripts`, or `sh plugin/scripts/run.sh` from any folder.

## Example

`examples/checkout` is a made-up service with one of each mistake. Its own tests (`go test ./...` in that folder) show each one happen with client_golang v1.20.5: the three label panics, the counter that never appears in `Gather`, the gauge that stays at 0, and the collector that crashes a scrape. Its binary panics at startup on the duplicate name.

    $ go run ./plugin/scripts examples/checkout
    promvet: 3 Go files in 3 packages; 3 files import client_golang. Found 5 metrics
    and 1 Desc. Checked 6 label calls. 7 problems.

    BAD-LABELS  examples/checkout/internal/orders/metrics.go:18  checkout_request_duration_seconds
      NewHistogramVec uses the label "le", which histograms reserve for buckets.
      client_golang panics when it creates a histogram with this label ("le" is not
      allowed as label name in histograms).

    UNREGISTERED  examples/checkout/internal/orders/metrics.go:25  checkout_payment_retries_total
      Variable retries is created with prometheus.NewCounter and never passed to
      Register or MustRegister, so it never appears on /metrics. The code updates
      it, but nothing reads the values.

    NEVER-SET  examples/checkout/internal/orders/metrics.go:32  checkout_queue_depth
      Variable queueDepth is registered but nothing calls a method that records a
      value on it, so it always reports 0.

    LABELS  examples/checkout/internal/orders/metrics.go:42  checkout_requests_total
      WithLabelValues passes 1 value, but the vec declares 2 labels ("route",
      "code") at line 11. client_golang panics here with "inconsistent label
      cardinality".

    LABELS  examples/checkout/internal/orders/metrics.go:50  checkout_requests_total
      With passes labels "route" (missing "code"), but the vec declares 2 labels
      ("route", "code") at line 11. client_golang panics here ("label name ...
      missing in label map" or "inconsistent label cardinality").

    DUPLICATE  examples/checkout/internal/payments/metrics.go:10  checkout_requests_total
      "checkout_requests_total" is also registered with the default registry at
      examples/checkout/internal/orders/metrics.go:11 (promauto).
      example.com/checkout/cmd/checkout links both packages, so it panics at startup
      ("duplicate metrics collector registration attempted", or "a previously
      registered descriptor with the same fully-qualified name" when labels or help
      differ).

    LABELS  examples/checkout/internal/payments/metrics.go:38  checkout_provider_balance
      MustNewConstMetric passes 1 label value, but the Desc declares 2 labels
      ("provider", "currency") at line 16. client_golang panics here with
      "inconsistent label cardinality".

### A real exporter

`examples/s3_exporter` is `s3_exporter.go` from [ribbybibby/s3_exporter](https://github.com/ribbybibby/s3_exporter) at commit `d5fe50c`, its default branch on 2026-12-08 (Apache-2.0, license included):

    $ go run ./plugin/scripts examples/s3_exporter
    promvet: 1 Go file in 1 package; 1 file import client_golang. Found 0 metrics
    and 8 Descs. Checked 9 label calls. 1 problem.

    LABELS  examples/s3_exporter/s3_exporter.go:112  s3_list_success
      MustNewConstMetric passes 2 label values, but the Desc declares 3 labels
      ("bucket", "prefix", "delimiter") at line 26. client_golang panics here with
      "inconsistent label cardinality".

The line runs only when the S3 list call fails. I built the exporter at that commit, pointed it at an endpoint with no credentials, and requested `/probe?bucket=demo&prefix=x`. It logged the S3 error, then the process exited with `panic: inconsistent label cardinality: expected 3 label values but got 2 in []string{"demo", "x"}` from `s3_exporter.go:112`. Pull request 39 in that repository adds the missing value and is still open. `examples/s3_exporter-fixed` has that change applied; built the same way, it answered the probe with `s3_list_success{bucket="demo",delimiter="",prefix="x"} 0` and kept running.

### Healthy code stays quiet

`examples/inventory` uses the same patterns correctly: a struct of metrics made with `promauto.With(reg)`, a label list in a variable, a counter registered by hand, and a collector built on a `Desc`. Its binary exports all five metrics. With the fixed exporter, `-fail` exits 0. `go run` turns every failing exit code into 1, so these use `run.sh` to show the real one:

    $ sh plugin/scripts/run.sh -fail examples/s3_exporter-fixed examples/inventory; echo "exit $?"
    promvet: 4 Go files in 4 packages; 4 files import client_golang. Found 4 metrics
    and 9 Descs. Checked 13 label calls. No problems found.
    exit 0

### Input it can't trust

A Go file cut off partway gives no result and exit 3, with or without `-fail`:

    $ sh plugin/scripts/run.sh -fail examples/testdata/cut; echo "exit $?"
    promvet: can't check examples/testdata/cut. No result:
      examples/testdata/cut/metrics.go: doesn't parse as Go: examples/testdata/cut/metrics.go:28:4: missing ',' before newline in composite literal
    exit 3

A cut inside a comment or a name can still parse, so promvet also refuses a Go file that doesn't end with a newline (gofmt always writes one), and a package that uses a name nothing declares, which is what a cut at a line end usually leaves behind.

## Usage

    promvet [-fail] [-json] [-tests] [DIR or FILE.go ...]

- With no argument it checks `.` recursively. `./...` works too. It skips `vendor`, `testdata`, `node_modules` and directories starting with `.` or `_`. A `.go` file argument checks the file's whole directory.
- `-tests` also reads `_test.go` files. They are skipped by default, since tests often build odd metrics on purpose.
- `-fail` exits 1 when there are findings. Notes never fail the run.
- `-json` prints the counts, every finding with its kind, effect, file, line and metric name, the notes, and the reasons when the input can't be trusted.
- Exit code 2 means bad usage. **Exit code 3 means the input can't be trusted**, with or without `-fail`: a path that doesn't exist or isn't a directory or `.go` file, a Go file that doesn't parse or doesn't end with a newline, a name used but declared nowhere, no Go files, no file importing client_golang, or no metric found. It prints why and no result.

## What it reports

| Kind | Effect | Meaning |
|---|---|---|
| LABELS | panic, error or nothing | `WithLabelValues`, `GetMetricWithLabelValues` or `DeleteLabelValues` gets a different number of values than the vec declares, `With`, `GetMetricWith` or `Delete` gets different label names, or a `NewConstMetric`, `NewConstHistogram` or `NewConstSummary` call (and their `Must` and created-timestamp forms) gets a different number than its `Desc`. `With`, `WithLabelValues` and the `Must` forms panic, `GetMetricWith...` and `NewConst...` return an error, `Delete...` deletes nothing |
| BAD-LABELS | panic | A label name twice, the same name in ConstLabels and the variable labels, `le` on a histogram, or `quantile` on a summary |
| NO-NAME | panic | A metric with no Name that is registered, by promauto or by `MustRegister` |
| DUPLICATE | panic at startup | Two package-level metrics with the same full name registered with the default registry, in one package, or in two packages one `main` package links |
| UNREGISTERED | never on /metrics | Made with `prometheus.NewX`, never passed to `Register` or `MustRegister`, and not used in any way promvet can't follow |
| NEVER-SET | always 0, or no series | Registered, and nothing calls `Inc`, `Add`, `Set`, `Observe`, `WithLabelValues`, `With` or a similar method on it |

All kinds count for `-fail`. It understands `prometheus.NewX`, `promauto.NewX`, `promauto.With(reg).NewX` and factories stored in a variable, `prometheus.V2.NewXVec` with `UnconstrainedLabels` or `ConstrainedLabels`, `NewDesc` and `V2.NewDesc`, `BuildFQName`, and string constants from the same or another scanned package. Metrics can be stored in package variables, local variables or struct fields, set in a composite literal or by assignment.

## Limits

- **Only what the source spells out.** Label lists and values must be literals, constants, or variables set once and not changed. Exporters that build label names from config at run time (the `opensips_exporter` and `gitlab-ci-pipelines-exporter` panics reported in their issue trackers are of this kind) aren't checked. The NOTE lines count the label calls skipped and why.
- **Struct fields are matched by name.** A field is followed across the package, or across the module when exported. If two fields with the same name hold metrics with different labels, or one is set from code promvet can't follow, their calls are skipped rather than guessed.
- **No type checking.** promvet doesn't load dependencies, so it can't see through interfaces, helper functions that create metrics, or metrics stored in maps and slices. Those are counted in a note and skipped. A struct literal without field names isn't followed.
- **DUPLICATE covers package-level registration only.** Metrics created inside a function that runs twice also panic, and promvet doesn't report that. Files with build constraints aren't compared, since they may never be built together.
- **UNREGISTERED and NEVER-SET for exported metrics** are reported only when the scan starts at the module root, and say nothing about other modules that import the package.
- **A cut at a line end that leaves valid Go and only removes code nobody else references can't be seen.** promvet then reports on what is there, which can include a NEVER-SET for a metric whose updates were cut.
- **Files for other platforms.** A file with a build constraint that uses an undeclared name gets a note instead of exit 3. Prometheus's `tsdb/fileutil/flock_plan9.go` at commit `c696e94` is one: it uses `path` where its parameter is `fileName`.

## FAQ

**What causes `panic: inconsistent label cardinality` in Go?** A call that passes a different number of label values than the metric or `Desc` declares, such as `WithLabelValues` with two values on a vec with three labels, or `MustNewConstMetric` with too few values. promvet points at the call and the declaration.

**How do I fix "duplicate metrics collector registration attempted"?** Find the two registrations of the same name. promvet reports pairs of package-level metrics registered with the default registry. Rename one, register them on separate registries, or make the second one reuse the first.

**Why does my Prometheus metric show No data?** If it was made with `prometheus.NewCounter` (not promauto) it has to be registered. If it's a vec, it has no series until code calls `WithLabelValues` or `With`. promvet reports both cases when it can see the metric's uses.

**Can I use `le` as a label on a histogram?** No. client_golang reserves `le` for histogram buckets and `quantile` for summary quantiles, and panics when it creates one with that label.

**Does it replace tests or `go vet`?** No. go vet has no client_golang checks, and promlinter, which golangci-lint includes, checks metric naming conventions. promvet checks how the metrics are used, and works alongside both.

**Is it an MCP server?** No. It's a skill with Go source and a CLI, so Go is all it needs.

## Tested on

- **client_golang itself:** the checkout example's tests confirm each finding with client_golang v1.20.5, and I confirmed the panic messages with v1.25.0. `tests/` runs those tests and both example binaries when the module can be downloaded; CI requires it.
- **Real projects, 2026-12-08,** at their default branches: alertmanager `4409c7b`, argo-cd `1dab61a`, blackbox_exporter `2cd1344`, coredns `e43865c`, cortex `8d1a5ff`, elasticsearch_exporter `bb9412a`, etcd `948fbeb`, gitlab-ci-pipelines-exporter `ef8b2da`, jaeger `147fa03`, kube-state-metrics `d43da89`, loki `12f7cd5f`, mysqld_exporter `f40ffa8`, node_exporter `bc4cd4e`, opensips_exporter `0f7e5c1`, postgres_exporter `bbb366c`, prometheus `c696e94`, s3_exporter `d5fe50c`, tempo `f9acbe53`, thanos `a260a9b` and traefik `43b2775`. Thirteen had no findings. s3_exporter had the LABELS panic above, confirmed by running it. The other 13 findings are NEVER-SET or UNREGISTERED, and I checked each one by searching the repository for the variable or field: etcd's `snapMarshallingSec`, `snapSaveSec` and `snapFsyncSec` are registered and never observed, and its `readFailedCounter` and `writeFailedCounter` are incremented and never registered; Prometheus's `queryLogFailures` is registered and its only `Inc` is commented out; thanos (3), loki (2), cortex (1) and tempo (1) have registered metrics nothing sets. I didn't run those projects to watch the metrics.
- **False positives found and fixed on the way:** node_exporter has two structs with an unexported field `cpu` holding different Descs, which first produced 10 wrong LABELS findings; alertmanager and thanos create unnamed metrics they never register, which first produced NO-NAME findings; and import names that differ from their path (`gopkg.in/yaml.v3`, `math/rand/v2`, `semver/v3`) first made most repositories exit 3. Each case is now a unit test.
- **Bad input exits 3:** every Go file of `examples/checkout`, `examples/inventory` and `examples/s3_exporter-fixed`, one at a time with the others real, replaced by an empty file, binary garbage, its first half, and a build log, with and without `-fail`. A cut inside a comment, a cut inside a type name, a cut that removes a declaration another file uses, a build log passed as the argument, a missing path, an empty directory, a module without client_golang, and one that imports it with no metrics. These are unit tests in `plugin/scripts` and integration tests in `tests/`.
- The unit and integration tests pass with Go 1.27.4 and Go 1.22.12 on Linux arm64.

Not tested: Windows and macOS, Go versions between 1.22 and 1.27 other than those two, other client_golang versions for the panic messages, a fresh Claude session using the skill, and `go run ...@v0.1.0`, which needs the published tag.

## Contributing

Contributions are welcome, from people and from people working with AI agents. See [CONTRIBUTING.md](CONTRIBUTING.md). Good first issues are [listed here](https://github.com/GillMacedo/promvet/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22).

### How pull requests work

1. **Open a PR.** Fork the repo, work on a branch, and keep it to one change. Write a title that says what changes for users, because it becomes the changelog line: `feat:` goes under Added and `fix:` under Fixed.
2. **Automatic check.** Code changes need tests, and `make test` must pass. Changes over 30 lines need a linked open issue (`Closes #<number>`), and a PR can have at most 800 changed lines. If something is missing, a comment tells you what to fix.
3. **Review.** Claude reviews each PR automatically. Code PRs also get a security review and are tested in a sandbox. The review then merges the PR or asks for changes, and a small problem may become a follow-up issue instead. A PR with no new commit 14 days after a change request is closed, and you can reopen it. PRs that change CI, agent settings, npm or Python dependencies, vendored code or build files can't be merged this way, and a comment says so. The same goes for anything the security review doesn't clear.
4. **Release.** A merge that changes what users install becomes a new version within about two hours, with a GitHub Release and, if the project has one, its npm package. Docs and CI changes wait for the next release.

## AI disclosure

This project was largely generated with Claude Code and reviewed by its maintainer.

## About me

I'm Giulliano Macedo, and I build developer tools at GoTech Solutions. Follow along or get in touch:

- GitHub: [GillMacedo](https://github.com/GillMacedo)
- LinkedIn: [giulliano](https://www.linkedin.com/in/giulliano/)
- X: [@giumacedo](https://x.com/giumacedo)

If `promvet` saved you some prompts, a star helps others find it.

---

Built by [Giulliano Macedo](https://github.com/GillMacedo), GoTech Solutions · [LinkedIn](https://www.linkedin.com/in/giulliano/) · [X](https://x.com/giumacedo)

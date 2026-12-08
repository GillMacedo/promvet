---
name: checking-prometheus-metrics
description: Finds Prometheus client_golang metrics in Go source that panic at run time or never reach /metrics. Use when the user asks why a Go service or exporter panics with "inconsistent label cardinality", "label name missing in label map", "duplicate metrics collector registration attempted", or "is not allowed as label name"; why a metric shows No data or always 0; or wants a review of Go code or a pull request that adds or changes prometheus.NewCounterVec, promauto, WithLabelValues, With, NewDesc or MustNewConstMetric.
---

# Checking Prometheus metrics in Go code

client_golang checks label values when the code runs, not when it compiles. `WithLabelValues` with the wrong number of values, `With` with a missing or extra label, or `MustNewConstMetric` with a different count than its `Desc` all compile and then panic, often on an error path that tests don't reach. A collector that panics inside `Collect` crashes the whole process during a scrape. Other mistakes never panic and just leave a metric off `/metrics`: a metric created with `prometheus.NewX` and never registered, or one that nothing updates.

## Run the tool

From the module directory, or with directories as arguments:

    sh "${CLAUDE_PLUGIN_ROOT}/scripts/run.sh" path/to/module

It parses Go files only. It doesn't build the code, run it, or download anything, so it works without the module's dependencies. It skips `_test.go` files unless you pass `-tests`, and skips `vendor`, `testdata` and hidden directories. Add `-json` for structured output. Scan from the module root: exported metrics are only checked for NEVER-SET and UNREGISTERED when the whole module is scanned.

Exit codes: 0 done, 1 with `-fail` when there are findings, 2 bad usage, 3 the input can't be trusted. With exit 3, show the user the reason (a Go file that doesn't parse, a file that doesn't end with a newline, a name used but declared nowhere, no client_golang import) and stop. Never report a clean result from an exit 3 run.

## Read the result

- `LABELS` (panic, error or no-op): a label call passes a different number of values, or different label names, than the metric or Desc declares. The message names the declaration's line.
- `BAD-LABELS` (panic): a label name repeated, in both ConstLabels and the variable labels, `le` on a histogram, or `quantile` on a summary.
- `NO-NAME` (panic): a registered metric with no Name.
- `DUPLICATE` (panic at startup): two package-level metrics with the same full name registered with the default registry, in one package or in two packages that one `main` package links.
- `UNREGISTERED` (silent): created with `prometheus.NewX`, never passed to `Register` or `MustRegister`, and not used in a way promvet can't follow. It never appears on /metrics.
- `NEVER-SET` (silent): registered, but nothing calls `Inc`, `Add`, `Set`, `Observe`, `WithLabelValues` or `With` on it. A plain metric always reports 0; a vec exports no series.
- `NOTE` lines say what wasn't checked and why: label lists that aren't literals, values passed as `xs...`, curried vecs, fields set from code promvet can't follow.

## Then

1. For each LABELS finding, open the line and the declaration it names, and say which label is missing or extra. Check whether the call sits on an error path or in `Collect`.
2. For DUPLICATE, say which two packages register the name and which `main` package links both.
3. For UNREGISTERED and NEVER-SET, grep the repository for the variable or field before suggesting a fix: code in other modules, generated files or reflection may use it. Suggest registering it, updating it, or deleting it.
4. To confirm a finding, write a small test that calls the code path and recovers the panic, or gathers the registry and looks for the metric.

## Don't

- Don't edit the code unless the user asks.
- Don't say the code is free of label panics because promvet found nothing. It checks only label lists and values it can read from the source: literal slices, constants, and variables set once. Labels built at run time, as in exporters that read their label names from config, aren't checked. The NOTE lines count what was skipped.

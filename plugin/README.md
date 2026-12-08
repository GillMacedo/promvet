# promvet plugin

This plugin adds the `checking-prometheus-metrics` skill to Claude Code. When you ask why a Go service panics with "inconsistent label cardinality" or "duplicate metrics collector registration attempted", why a metric shows No data, or ask for a review of code that defines Prometheus metrics, Claude runs the bundled `scripts/run.sh`, which builds promvet from the Go files next to it. promvet parses the Go source, without building or running it, and reports client_golang metrics that panic at run time or never reach /metrics. It needs Go 1.22 or newer. See the repository README for examples and limits.

Install it with:

    claude plugin marketplace add GillMacedo/promvet
    claude plugin install promvet@promvet-marketplace

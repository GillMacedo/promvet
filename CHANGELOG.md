# Changelog

All notable changes are documented here, in [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) format. This project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.0] - 2026-12-08
### Added
- Reads Go source with `go/parser`, without building it, and finds client_golang metrics made with `prometheus.NewX`, `promauto.NewX`, `promauto.With(reg).NewX`, factories in variables and `prometheus.V2.NewXVec`, and Descs made with `NewDesc` and `V2.NewDesc`
- `LABELS` for `WithLabelValues`, `With`, `GetMetricWith...`, `Delete...` and `NewConst...` calls whose label values or names don't match the declaration
- `BAD-LABELS` for repeated label names, labels in both ConstLabels and the variable labels, `le` on histograms and `quantile` on summaries, and `NO-NAME` for registered metrics without a name
- `DUPLICATE` for package-level metrics with the same name registered with the default registry in one binary
- `UNREGISTERED` and `NEVER-SET` for metrics that never reach /metrics with data
- Exit code 3 for input that can't be trusted: Go files that don't parse or don't end with a newline, names used but declared nowhere, no Go files, no client_golang import, or no metrics
- `-fail`, `-json` and `-tests` options
- Claude Code plugin with the `checking-prometheus-metrics` skill

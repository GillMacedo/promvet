# Examples

- `checkout/`: a made-up service with one of each mistake promvet reports. Its tests (`cd examples/checkout && go test ./...`) show each one with client_golang v1.20.5, and `go run ./cmd/checkout -check` panics at startup on the duplicate name.
- `inventory/`: a made-up service using the same patterns correctly. promvet must stay quiet on it, and `go run ./cmd/inventory -check` lists all five metrics with one series each.
- `s3_exporter/`: `s3_exporter.go` and `go.mod` from https://github.com/ribbybibby/s3_exporter at commit d5fe50c, unchanged, under the Apache License 2.0 (its `LICENSE` is included). Line 112 passes two label values to a Desc with three; the exporter crashes when an S3 list call fails.
- `s3_exporter-fixed/`: the same files with the change from that repository's pull request 39 applied, which adds the missing value. promvet stays quiet on it.
- `testdata/cut/`: the first 900 bytes of `checkout/internal/orders/metrics.go`, to show exit 3 on a file cut off partway. Go tools ignore `testdata`, so it doesn't break the build.

Each example except `testdata` has its own go.mod, so the root module's `go test ./...` doesn't build them.

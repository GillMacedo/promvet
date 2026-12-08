Add this case to what promvet reports: $ARGUMENTS

1. Reproduce it with client_golang first: add the mistake to `examples/checkout` with a test in that module that shows the panic, the missing metric or the zero value, and run `go test ./...` there.
2. Change `plugin/scripts/analyze.go` or `plugin/scripts/check.go`, with a message that says what client_golang does, quoting its panic text when there is one.
3. Add a unit test in `plugin/scripts/promvet_test.go`, including a healthy version that must stay quiet, and update the expected findings in `tests/integration_test.go`.
4. Run promvet on a few large open-source Go projects and check every new finding by hand before claiming it in the README.
5. Add the kind to the README table and to `CHANGELOG.md`, then run `make test`.

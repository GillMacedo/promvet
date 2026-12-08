# Roadmap

## Next
- Follow metrics returned by small constructor functions (`func newReqs() *prometheus.CounterVec { return ... }`) and stored in maps with literal keys
- Report metrics created with promauto or the default registry inside a function that can run more than once, which panics on the second call
- A Markdown output for pull request comments, listing only findings in changed lines

## Later
- Read `go list -json` output when it's available, to follow types through interfaces and helper packages
- The same checks for `k8s.io/component-base/metrics`, which wraps client_golang

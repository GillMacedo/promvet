# 2. Parse the source instead of type-checking it

Status: accepted, 2026-12-08

Type-checking with `go/packages` would follow metrics through interfaces and helpers, but it needs every dependency downloaded and the module to build, and it adds a dependency to the tool. Exporters are often checked in CI jobs or by an agent in a fresh clone. promvet parses files only, identifies metrics by where they are stored, and skips what it can't follow instead of guessing. On 20 real projects this gave no false positives after the fixes listed in the README.

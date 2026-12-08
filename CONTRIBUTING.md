# Contributing

Thanks for helping. Fork the repo, make your change on a branch, and open a pull request. Only the maintainer merges to `main`.

## Setup

    make test

You need Go 1.22 or newer. `make test` runs the unit tests with `-race`, which needs cgo on some platforms. The runtime tests in `tests/` download github.com/prometheus/client_golang for the example modules and are skipped when that fails, unless `PROMVET_RUNTIME=1` is set, as it is in CI. `make lint` also needs Node and Claude Code. The dev container in `.devcontainer/` sets up all three.

## Pull requests
- PRs go through an automatic check before a person reads them: changes over 30 lines need a linked open issue (`Closes #<number>`), code changes need tests, `make test` must pass, and a PR can have at most 800 changed lines.
- Keep each one to a single change, with tests.
- A new finding needs a test in `examples/checkout` that shows client_golang really panics, errors or leaves the metric off, a unit test with a healthy version that stays quiet, and a run on a few real projects with every new finding checked by hand.
- A new input needs tests that its empty, garbage, cut-off and build-log versions exit 3.
- Real code in `examples/` comes from open-source projects, with the license kept and noted in `examples/README.md`, never from private code.
- Update `ROADMAP.md` and docs when relevant.
- Releases are automatic: a merge that changes what users install becomes a new version with its changelog line taken from the PR title, so write a title that says what changed for users. Edit `CHANGELOG.md` yourself only if you want different wording. Docs and CI changes wait for the next one.

## Working with AI agents
Agents are welcome. `CLAUDE.md` and `AGENTS.md` have the project's instructions, and `.claude/commands/` has common tasks. Say in your PR that an agent helped, and review the result yourself before submitting. You're responsible for what you submit.

By contributing, you agree that your work is licensed under the MIT License.

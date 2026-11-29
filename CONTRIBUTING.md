# Contributing

[AGENTS.md](AGENTS.md) holds the rules for changing this repo: the layout, the
commands, and what a change must not do. [README.md](README.md) and the pages
it links under `docs/` are the user guide, and [docs/design.md](docs/design.md)
the design; read the relevant part of the design before changing behaviour,
and keep both in step with the code.

For a bug, open an issue with the bug report form. For a security problem, see
[SECURITY.md](SECURITY.md) instead.

## Build and check

Develop with a linked checkout, as
[docs/install.md](docs/install.md#develop-with-a-linked-checkout) describes.

```sh
make build         # bin/multiroot
make test          # unit tests with -race
make integration   # against an isolated herdr server; MULTIROOT_TEST_HERDR=/path/to/herdr to pick one
make lint          # go vet + golangci-lint
make fmt           # gofumpt + goimports
make fmt-check tidy-check   # what CI checks besides the above
make vuln          # govulncheck
```

Run `make lint test` before you open a pull request, and `make integration`
when the change touches herdr calls, the popup, or start and finish. Write the
failing test first.

The integration tests need herdr 0.9.1 or newer; CI runs them against 0.9.1
and 0.9.5.

Tests never touch your herdr session, real repos or `~/.config`: unit tests
fake herdr, and the integration tests start their own herdr server under
`~/.cache/mrit-*` with every inherited `HERDR_*` variable unset, and a fake
`claude`, so they never touch your agent configs either. The test server runs
with herdr's update and manifest checks off: applying a fetched
agent-detection manifest resets herdr's detection, and a fake agent that had
exited just before (before herdr's next probe) was never seen to exit and
stayed listed.

Commands are typed into the tab's shell, quoted so that POSIX shells, bash, zsh
and fish read them the same way. Keep that in mind when you change what
multiroot types into a pane.

No new dependencies without asking first in an issue, and no change to the
`go` directive or toolchain.

## Pull requests

Work on a branch and open a pull request to `main`. `main` requires the
`ci-ok` check and linear history, so rebase rather than merge `main` into
your branch.

One change per commit. A commit message is a subject line only, specific and
leading with the goal, for example:

```
Keep a start's task and worktrees when its tab cannot be closed
```

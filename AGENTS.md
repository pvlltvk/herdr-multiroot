# AGENTS.md

herdr-multiroot is a [herdr](https://herdr.dev) plugin in Go: named groups of
git repos (workspaces) and one coding agent per task, each in its own herdr
tab, optionally in per-repo worktrees. `README.md` is the overview and
`docs/` the user guide (`install.md`, `usage.md`, `configuration.md`,
`agents.md`, `troubleshooting.md`); `docs/design.md` is the design, including
what was verified about herdr, Claude and Codex. Read the relevant part of the
design before changing behaviour, and keep the guide and the design in step
with what ships.

## Layout

- `cmd/multiroot` — the CLI (cobra); with no arguments it runs the popup UI.
- `internal/task` — the task manager: start, reopen, finish, open, status, overview,
  workspace edit/remove, sidebar tokens. Holds the ordering and undo rules.
- `internal/ui` — Bubble Tea v2 popup: the tree, details, forms.
- `internal/herdr` — client for the herdr CLI (JSON over `herdr …`).
- `internal/workspace` — workspace files (TOML) and their validation.
- `internal/gitx`, `internal/adapter`, `internal/xdg` — git, agent launch
  commands, plugin directories.
- `internal/itest` — integration tests against a real, isolated herdr server
  (`//go:build integration`).
- `herdr-plugin.toml`, `scripts/build.sh` — the plugin manifest and its build.

## Commands

```sh
make build         # bin/multiroot
make test          # unit tests with -race; COVER=cover.out for coverage
make integration   # needs herdr; MULTIROOT_TEST_HERDR=/path/to/herdr to pick one
make lint          # go vet + golangci-lint (strict config in .golangci.yml)
make fmt           # gofumpt + goimports
make fmt-check tidy-check   # what CI checks besides the above
```

Run `make lint test` before calling a change done, and `make integration`
when it touches herdr calls, the popup or finish/start. CI
(`.github/workflows/ci.yml`) runs all of them; integration runs against
herdr 0.9.1 (the minimum in `herdr-plugin.toml`) and 0.9.5.

## Rules

- Tests never touch the user's herdr session, real repos or `~/.config`.
  Unit tests fake herdr (`herdr.NewWithRunner`); itests start their own server
  under `~/.cache/mrit-*` and unset every inherited `HERDR_*` variable, since
  `HERDR_SOCKET_PATH` in a herdr pane would otherwise reach the live server.
- Write the failing test first, and see it fail for the right reason.
- Nothing slow runs on the Bubble Tea goroutine: herdr and git calls go in a
  `tea.Cmd` with a timeout.
- An operation that changes state never ends its own caller halfway: herdr
  closes a tab's panes, and a popup, with the tab, so a command run inside the
  tab it closes leaves that tab for last (see `Manager.CallerTab`). ctrl+c in
  the popup waits for anything that changes state.
- Multi-step changes (rename: file, state, herdr label) undo earlier steps
  when a later one fails, and an undo must not fail for reasons the forward
  step already passed.
- Fix lint findings in the code; `//nolint:<linter> // <reason>` only for a
  real false positive. Review `--fix` diffs: `dupword` rewrites string
  literals.
- No new dependencies without asking. Do not change the `go` directive or
  toolchain.
- Comments explain why, not what. Error messages are lower-case, name the
  thing (`task shop/fix-auth: …`) and say what to do when the user can act.

## Commits

Subject only, specific and leading with the goal (see `git log`), one change
per commit. Work on a branch and open a pull request; `main` requires the
`ci-ok` check and linear history.

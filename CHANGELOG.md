# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.2] - 2026-12-21

### Changed

- Reopening a task into a workspace that multiroot had to recreate now closes
  the idle `home` tab too, as the first `start` does, instead of leaving it
  beside the task.

## [0.2.1] - 2026-12-20

### Changed

- The first `start` in a workspace that multiroot opened now closes the idle
  `home` tab, so the workspace holds only task tabs. The tab stays when you
  start from inside it, or when you renamed or split it. Finishing the last
  task now leaves the workspace without tabs, and herdr removes it; opening it
  or starting a task creates it again.

## [0.2.0] - 2026-12-20

### Added

- The popup shows each task's agent name in bold and, for `claude`, `codex` and
  `omp`, in its own colour. The configuration guide shows how to colour the
  agent in herdr's sidebar too.
- omp (`omp`, oh-my-pi) as a third agent: `default_agent = "omp"` or
  `start --agent omp`. It needs omp 19.5.1 or newer; the workspace notes are
  sent again on every resume.
- Live status for omp tasks (idle, working, blocked) and their resume
  registration, both from a small per-task extension passed with `omp -e`:
  herdr drops a resume command registered before omp runs, so it is registered
  from inside omp. Do not install `herdr integration install omp` for these
  tasks, as it takes the pane first.

## [0.1.3] - 2026-12-16

### Changed

- When multiroot cannot register a Codex task's resume command, the log now says
  why (the `codex --version` check failed, Codex is too old, no session id, no
  directories). A failed `codex --version` is retried once.

### Known issues

- A Codex task started by multiroot cannot be connected to from the Codex mobile
  app, which says the session is already connected to another device.

## [0.1.2] - 2026-12-13

### Added

- `multiroot backups [workspace] [--json]` lists the work that a forced finish
  saved under `refs/multiroot-backup/` in the workspace's repos (or all
  workspaces), newest first, and prints the git commands to inspect, restore a
  file from, branch from or delete a backup.

### Changed

- The popup footer lists only the keys that work on the selected row. `F` and
  `R` on a workspace row now say to select a task instead of doing nothing.
- Dependencies: bubbletea 2.2.0 (with x/ansi 0.12.0). Built with Go 1.27.5,
  which fixes a memory-use problem in `encoding/json` (GO-2026-7038) that
  govulncheck reports in 1.27.4.

### Fixed

- Finishing an isolated task no longer deletes gitignored files outside the
  repo's `copy` entries without a word. `finish` refuses and lists them;
  `finish --force` deletes them and says how many, and does not copy them into
  a backup, since they are the files most likely to hold secrets. A worktree
  with `node_modules` or `dist` therefore needs `--force`, or its ignored files
  moved out, to finish.

## [0.1.1] - 2026-12-01

### Fixed

- Running tasks survive an upgrade. herdr installs each version of the plugin
  in a new directory and removes the old one, so a task's relaunch after a
  herdr restart and its agent's session hook pointed at a binary that was
  gone. multiroot now keeps a copy of itself at
  `~/.local/share/herdr/plugins/multiroot/bin/multiroot` (under
  `XDG_DATA_HOME` when set), records that path instead, and updates the copy
  whenever herdr runs a different version. Tasks started under 0.1.0 need one
  reopen after the upgrade; see
  [docs/install.md](docs/install.md#upgrading-from-010).

### Changed

- Link the stable copy onto your `PATH` instead of the plugin directory's
  `bin/multiroot`; the link then survives upgrades.
- Dependencies: bubbles 2.2.2 and bubbletea 2.1.2, with the updates they
  bring in (lipgloss 2.0.6, go-humanize 1.1.0, go-runewidth 0.0.31, uniseg).

## [0.1.0] - 2026-11-29

First release.

### Added

- Workspaces: named groups of git repos, kept in TOML files, with a default
  agent per workspace. Import a VS Code `.code-workspace` file with
  `multiroot ws import`.
- A popup in herdr that shows workspaces and their tasks as a tree, with details
  and forms to add, edit and remove workspaces and to start, reopen and finish
  tasks.
- Tasks: one Claude Code or Codex agent per task, in its own herdr tab, started
  in the workspace's primary repo with the other repos added to its context.
- Isolated tasks (`--isolate`): a git worktree per repo on its own branch, with
  per-repo setup commands and files copied in. Finishing a task is safe: it
  refuses to lose unmerged work and keeps backups.
- herdr sidebar tokens `$repos` and `$task`: every repo's branch, and an
  isolated task's commits and uncommitted work per repo.
- Resume and reopen: `multiroot reopen` brings back a closed or stopped task
  with its agent session; on herdr 0.9.2 and newer, agents relaunch by
  themselves after a herdr restart.
- CLI commands `ws add`, `ws import`, `ws list`, `ws rm`, `start`, `ls`,
  `open`, `reopen` and `finish`.
- Prebuilt binaries for Linux and macOS, on amd64 and arm64, installed with
  `herdr plugin install pvlltvk/herdr-multiroot --ref v0.1.0` and checked
  against the release's `SHA256SUMS`.

[0.2.2]: https://github.com/pvlltvk/herdr-multiroot/releases/tag/v0.2.2
[0.2.1]: https://github.com/pvlltvk/herdr-multiroot/releases/tag/v0.2.1
[0.2.0]: https://github.com/pvlltvk/herdr-multiroot/releases/tag/v0.2.0
[0.1.3]: https://github.com/pvlltvk/herdr-multiroot/releases/tag/v0.1.3
[0.1.2]: https://github.com/pvlltvk/herdr-multiroot/releases/tag/v0.1.2
[0.1.1]: https://github.com/pvlltvk/herdr-multiroot/releases/tag/v0.1.1
[0.1.0]: https://github.com/pvlltvk/herdr-multiroot/releases/tag/v0.1.0

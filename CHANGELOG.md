# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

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
- A CLI for everything the popup does: `ws add`, `ws import`, `ws list`,
  `ws rm`, `start`, `ls`, `open`, `reopen` and `finish`.
- Prebuilt binaries for Linux and macOS, on amd64 and arm64, installed with
  `herdr plugin install pvlltvk/herdr-multiroot --ref v0.1.0` and checked
  against the release's `SHA256SUMS`.

[0.1.0]: https://github.com/pvlltvk/herdr-multiroot/releases/tag/v0.1.0

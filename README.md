# herdr-multiroot

[![CI](https://github.com/pvlltvk/herdr-multiroot/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/pvlltvk/herdr-multiroot/actions/workflows/ci.yml)
[![Vulnerability scan](https://github.com/pvlltvk/herdr-multiroot/actions/workflows/vuln.yml/badge.svg)](https://github.com/pvlltvk/herdr-multiroot/actions/workflows/vuln.yml)
[![Release](https://img.shields.io/github/v/release/pvlltvk/herdr-multiroot)](https://github.com/pvlltvk/herdr-multiroot/releases/latest)
[![Tests](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Fpvlltvk%2Fherdr-multiroot%2Fbadges%2Ftests.json)](https://github.com/pvlltvk/herdr-multiroot/actions/workflows/ci.yml)
[![Coverage](https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2Fpvlltvk%2Fherdr-multiroot%2Fbadges%2Fcoverage.json)](https://github.com/pvlltvk/herdr-multiroot/actions/workflows/ci.yml)
[![Go](https://img.shields.io/github/go-mod/go-version/pvlltvk/herdr-multiroot)](go.mod)
[![herdr](https://img.shields.io/badge/herdr-%E2%89%A5%200.9.1-blue)](docs/install.md)
[![Platforms](https://img.shields.io/badge/platforms-linux%20%7C%20macOS-lightgrey)](docs/install.md)
[![License: MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE)

Multi-repo workspaces for [herdr](https://herdr.dev). A workspace is a named
group of git repositories, like a VS Code multi-root workspace. Each task in a
workspace is one coding agent running in its own herdr tab, started in the
primary repo with the other repos added to its context, and optionally in its
own git worktree per repo. herdr tracks every agent's status and lets you
switch between them; herdr-multiroot adds the groups of repos and the task
lifecycle, and brings tasks back in their conversation after a closed tab or a
herdr restart.

`prefix+m` opens a tree of your workspaces and their tasks with their live
status, starting at the workspace you are in:

```
  infra (3 repos)                    · not open │ shop · 2 repos · open
> shop (2 repos)                      ● blocked │ api  ~/code/shop-api  main *
    ├ fix-auth  claude  isolated      ● blocked │ web  ~/code/shop-web  feat/login
    └ add-cache  codex                   ○ idle │
```

## Features

- Workspaces kept as TOML files: create them in the popup or from a shell, or
  import a VS Code `.code-workspace` file.
- One [Claude Code](https://claude.com/claude-code) or
  [Codex](https://github.com/openai/codex) or
  [omp](https://github.com/can1357/oh-my-pi) agent per task, each in its own
  herdr tab.
- Isolated tasks: a git worktree per repo on one task branch, with files to
  copy in and setup commands to run before the agent starts.
- A careful finish: it refuses while a worktree has uncommitted or untracked
  work, ignored files included, and backs it up before a forced finish, which
  deletes the ignored files without a backup (see [docs/usage.md](docs/usage.md#finish-a-task)).
- Resume and reopen: a task comes back in its conversation, by itself after a
  herdr restart.
- herdr sidebar fields with every repo's branch and an isolated task's work.

## Requirements

- herdr 0.9.1 or newer; 0.9.2 or newer for agents to come back by themselves
  after a herdr restart
- git 2.36 or newer (Ubuntu 22.04 ships 2.34: install a newer git, for
  example from the git-core PPA)
- Linux or macOS, on amd64 or arm64, for the prebuilt binary; Go 1.27 only to
  build from source (see [docs/install.md](docs/install.md#what-the-install-needs))
- Claude Code (`claude`), the Codex CLI (`codex`) or omp (`omp`) on `PATH`; Codex
  tasks resume only on Codex 0.167 or newer, omp tasks on omp 19.5.1 or newer
- One herdr session (see
  [troubleshooting](docs/troubleshooting.md#tasks-show-in-the-wrong-workspace-or-tab))

## Install

```sh
herdr plugin install pvlltvk/herdr-multiroot --ref v0.2.2
```

herdr fetches that tag and builds the plugin, which downloads the release's
prebuilt `multiroot` and checks it against the release's checksums. Go is not
needed.

Plugins cannot declare key bindings, so add one to `~/.config/herdr/config.toml`
and reload herdr's config (`herdr server reload-config`):

Pick any free key: binding one of herdr's own keys (such as `prefix+w`, its
workspace picker) replaces herdr's action.

```toml
[[keys.command]]
key = "prefix+m"
type = "plugin_action"
command = "multiroot.open"
description = "multiroot workspaces"
```

To use the CLI outside the popup, link multiroot's stable copy onto your
`PATH` (see [docs/install.md](docs/install.md#put-multiroot-on-your-path)). Upgrading,
installing from source, developing with a linked checkout and uninstalling are
in [docs/install.md](docs/install.md) too.

## Quick start

1. Press `prefix+m` and then `n` for a new workspace. The repo of the focused
   pane is filled in; add more repos, then press Enter on an empty path to
   save. The first repo is primary: agents start there. From a shell:
   `multiroot ws add shop ~/code/shop-api ~/code/shop-web`.
2. Press `s` to start a task: name it, pick an agent and whether to isolate it
   in worktrees. From a shell: `multiroot start shop fix-auth --isolate`.
3. Press Enter on a task to go to its tab. A task whose tab you closed, or
   whose agent stopped, comes back in its conversation
   (`multiroot reopen shop fix-auth`).
4. Press `F` to finish a task when you are done
   (`multiroot finish shop fix-auth`). It closes the tab and removes the task's
   worktrees, keeping a branch that has commits.

## Documentation

- [Install](docs/install.md): requirements, how the build works, upgrades,
  installing from source, development and uninstall.
- [Usage](docs/usage.md): the popup and its keys, workspaces, tasks, finish,
  resume and reopen, and every CLI command.
- [Configuration](docs/configuration.md): the workspace file, where multiroot
  keeps its files, and the herdr sidebar fields.
- [Agents](docs/agents.md): how Claude Code, Codex and omp are started, the session
  hook, resume limits and herdr's optional agent integrations.
- [Troubleshooting](docs/troubleshooting.md): install failures, tasks that do
  not come back, and other problems.
- [Design](docs/design.md): the design, and what was verified about herdr,
  Claude Code and Codex.

## Status

0.x. Commands, the workspace file and the state format may still change
between releases; [CHANGELOG.md](CHANGELOG.md) says what changed.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Report security problems privately, as
[SECURITY.md](SECURITY.md) describes.

## License

MIT, see [LICENSE](LICENSE).

# herdr-multiroot

Multi-repo workspaces for [herdr](https://herdr.dev). A workspace is a named
group of git repositories, like a VS Code multi-root workspace. Each task in a
workspace is one coding agent running in its own herdr tab, started in the
primary repo with the other repos added to its context. herdr tracks every
agent's status and lets you switch between them; herdr-multiroot adds the groups of repos
and the task lifecycle.

Status: early. Resume after a herdr restart and the Codex adapter are not
there yet.

## Requirements

- herdr 0.9.1 or newer
- git 2.20 or newer
- Go 1.27 to build (the toolchain directive fetches go1.27.3 automatically)
- [Claude Code](https://claude.com/claude-code) (`claude`) on `PATH`
- One herdr session: multiroot keeps one state for all of them, so with several
  named sessions (`herdr --session`) its tasks can be matched to the wrong
  workspace or tab

## Install

```sh
git clone https://github.com/pvlltvk/herdr-multiroot.git
cd herdr-multiroot
make build                  # builds bin/multiroot
herdr plugin link "$PWD"    # registers the plugin with herdr
```

Once the repo is published, `herdr plugin install pvlltvk/herdr-multiroot` will do the same
from GitHub.

Put `bin/multiroot` on your `PATH` too (for example `ln -s "$PWD/bin/multiroot" ~/.local/bin/multiroot`)
to use the CLI outside the popup.

Plugins cannot declare key bindings, so add one to `~/.config/herdr/config.toml`
and reload herdr's config (`herdr server reload-config`):

```toml
[[keys.command]]
key = "prefix+w"
type = "plugin_action"
command = "multiroot.open"
description = "multiroot workspaces"
```

## Use

`prefix+w` opens a tree of your workspaces and their tasks with their live
status, starting at the workspace you are in:

```
  infra (3 repos)                    · not open │ shop · 2 repos · open
> shop (2 repos)                      ● blocked │ api  ~/code/shop-api  main *
    ├ fix-auth  claude  isolated      ● blocked │ web  ~/code/shop-web  feat/login
    └ add-cache  codex                   ○ idle │
```

Beside it (below it in a narrow popup) are the selected row's details: a
workspace's repos with their branch and `*` for uncommitted changes, or a task's
branch, directories and the last lines of its agent's screen. Keys:

| Key | |
|-----|-|
| `Enter` | open the workspace in herdr, or go to the task's tab |
| `s` | start a task in the workspace |
| `n` / `i` | new workspace / import a `.code-workspace` file |
| `e` | edit the workspace: repos, default agent, isolation; the name only while it has no tasks |
| `d` | delete the workspace (after y/N; not while it has tasks; its repos are not touched) |
| `F` | finish the task (after y/N; when it refuses, offers to force it after a backup) |
| `?` | all keys; `q` or `Esc` closes the popup, agents keep running |

Define a workspace (the first repo is primary: the agent starts there) with `n`:
the repo of the focused pane is filled in, Tab completes paths for more repos,
ctrl+d removes one, ctrl+g picks the default agent, ctrl+t whether tasks are
isolated, and Enter on an empty path (or ctrl+s) saves. `i` fills the same form
from a VS Code workspace file. From a shell:

```sh
multiroot ws add shop ~/code/shop-api ~/code/shop-web
multiroot ws import ~/code/shop.code-workspace     # or from a VS Code workspace file
multiroot ws list
```

Start tasks from the popup with `s` (name the task, pick an agent, choose
whether to isolate it), or from any shell:

```sh
multiroot start shop fix-auth       # opens tab "fix-auth" in herdr workspace "shop"
multiroot start shop fix-auth --isolate              # in its own worktrees
multiroot start shop fix-auth --isolate --base main  # worktrees start from main, not HEAD
multiroot ls                        # tasks with their live status
multiroot finish shop fix-auth      # closes the tab; --force if the agent is busy
```

`multiroot open shop` opens the workspace in herdr (with a `home` tab in the primary
repo) without starting a task. Switch between agents with herdr's sidebar and
agent list.

By default a task works in the repos' own checkouts, so two tasks in one workspace
edit the same files; herdr-multiroot warns when that happens. An isolated task
gets a git worktree per repo instead, all on branch `multiroot/<workspace>/<task>`,
under `$XDG_DATA_HOME/herdr/plugins/multiroot/worktrees/`. Each repo's `copy` files
are copied in and its `setup` commands run in the task's tab before the agent
starts; if setup fails, the agent does not start and the tab shows why. Claude
asks once per new worktree whether to trust it.

Closing a task's tab only stops its agent; the task and its worktrees stay, and
the tree shows it as `closed`. Finish it with `F` in the popup or
`multiroot finish`. Finishing an isolated task removes its worktrees. A branch with
commits is kept (finish says so); a branch with nothing new is deleted. Finish
refuses while a worktree has uncommitted work: changed or new files (copied
files count once they differ from the original, even when git ignores them) or
commits on a detached HEAD. Forcing it (`--force`, or answering y to the popup's
second question) finishes anyway after saving that work as
a commit under `refs/multiroot-backup/<workspace>/<task>/<time>` in the repo
(`git for-each-ref refs/multiroot-backup` lists them; `git branch <name> <ref>`
gets one back). It never deletes a branch with commits.

### Workspace file

Workspaces live in `$XDG_CONFIG_HOME/herdr/plugins/config/multiroot/workspaces/<name>.toml`
(`herdr plugin config-dir multiroot` prints the directory):

```toml
name = "shop"
default_agent = "claude"
isolate = false                 # default for new tasks: own worktrees or not
notes = "~/notes/shop.md"       # passed to the agent as extra system prompt
env = { FOO = "bar" }           # set in every task's tab

[[repos]]
path = "~/code/shop-api"
copy = [".env"]                 # isolated tasks: files copied into the worktree
setup = ["npm ci"]              # isolated tasks: run in the worktree with sh, before the agent

[[repos]]
path = "~/code/shop-web"
name = "web"                    # folder name; needed when basenames clash
```

Task state is kept in `$XDG_STATE_HOME/herdr/plugins/multiroot/state.json`.

### herdr sidebar

herdr's sidebar shows a workspace's branch and ahead/behind counts (`branch`,
`git_status`) from its first repo only. herdr-multiroot reports two extra fields
that you can place in the sidebar rows of `~/.config/herdr/config.toml` (herdr
calls them tokens):

- `$repos`, under a workspace: each repo with its branch, e.g.
  `api main · web feat/login`;
- `$task`, under an isolated task's agent: per repo, commits on the task branch
  and `*` for uncommitted work, e.g. `api +2* · web +1` (hidden while there is
  nothing).

```toml
[ui.sidebar.spaces]
rows = [
  ["state_icon", "workspace"],
  ["$repos"],
  ["git_status"],
]

[ui.sidebar.agents]
rows = [
  ["state_icon", "workspace", "tab"],
  ["agent"],
  ["$task"],
]
```

Rows with nothing to show disappear: `git_status` shows only when the first repo
is ahead of or behind its upstream, and other workspaces show no `$repos` row;
to keep herdr's branch for them, add `["branch"]` as another row (multiroot
workspaces then show the first repo's branch twice).

herdr updates its own `branch` and `git_status` by itself. herdr-multiroot has no
background process; it refreshes its fields when herdr starts, when an agent's
status changes (an agent that edits, commits or switches branches is covered),
when a workspace gets focus, and after `open`, `start` and `finish`. A change you
make by hand in a shell shows at the next of these, or right away with
`multiroot plugin sidebar`.

### herdr integrations

herdr detects Claude Code from the screen. Its optional integration
(`herdr integration install claude`) makes status detection more reliable;
herdr-multiroot does not install it.

## Develop

```sh
make test          # unit tests
make integration   # against an isolated herdr server (needs herdr ≥ 0.9.2)
make lint          # go vet + golangci-lint
make fmt           # gofumpt + goimports; CI runs make fmt-check tidy-check
```

Integration tests start their own herdr server under `~/.cache/mrit-*` and a
fake `claude`; they never touch your herdr session or agent configs.

Commands are typed into the tab's shell, quoted for POSIX shells and zsh; fish
may hit quoting edge cases.

Design notes: [docs/design.md](docs/design.md).

## License

MIT, see [LICENSE](LICENSE).

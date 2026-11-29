# herdr-multiroot

Multi-repo workspaces for [herdr](https://herdr.dev). A workspace is a named
group of git repositories, like a VS Code multi-root workspace. Each task in a
workspace is one coding agent running in its own herdr tab, started in the
primary repo with the other repos added to its context. herdr tracks every
agent's status and lets you switch between them; herdr-multiroot adds the groups of repos
and the task lifecycle.

Status: 0.x. Commands, the workspace file and the state format may still
change between releases; [CHANGELOG.md](CHANGELOG.md) says what changed.

## Requirements

- herdr 0.9.1 or newer; 0.9.2 or newer for agents to come back by themselves
  after a herdr restart
- git 2.20 or newer
- Linux or macOS, on amd64 or arm64, for the prebuilt binary, with `curl` or
  `wget` and `sha256sum` or `shasum`
- Go 1.27 only to build from source (the toolchain line in `go.mod` fetches
  go1.27.4 automatically)
- [Claude Code](https://claude.com/claude-code) (`claude`) or the
  [Codex CLI](https://github.com/openai/codex) (`codex`) on `PATH`; Codex tasks
  resume only on Codex 0.167 or newer
- One herdr session: multiroot keeps one state for all of them, so with several
  named sessions (`herdr --session`) its tasks can be matched to the wrong
  workspace or tab

## Install

```sh
herdr plugin install pvlltvk/herdr-multiroot --ref v0.1.0
```

herdr fetches that tag and runs `scripts/build.sh`, which downloads the
release's prebuilt `multiroot` for your OS and CPU, checks it against the
release's `SHA256SUMS` and installs it as `bin/multiroot`. Go is not needed.

To upgrade, run the same command with the new tag in `--ref`. `herdr plugin
update` (herdr 0.9.4 and newer; 0.9.1 has none) fetches the ref you installed
again, so it keeps a pinned install on the same tag.

herdr 0.9.5 installs each version in a new directory, so `plugin_root`
changes, and removes the old one once nothing uses it. A task that was running
during the upgrade registered the old directory's `bin/multiroot` to relaunch
its agent and run its hooks, so it may not come back after a herdr restart.
After upgrading, quit the agent in each running task and reopen it (`Enter` in
the popup, or `multiroot reopen <workspace> <task>`), and point the `PATH`
link below at the new `plugin_root`.

From source: a plain `herdr plugin install pvlltvk/herdr-multiroot` fetches
`main`. Unless `main` is exactly at a release, the build runs `go build` and
needs Go 1.27. Run the same command again to update it.

For development, link a checkout instead. herdr never runs the build for a
linked plugin, so run `make build` after each change:

```sh
git clone https://github.com/pvlltvk/herdr-multiroot.git
cd herdr-multiroot
make build                  # builds bin/multiroot
herdr plugin link "$PWD"    # registers the plugin with herdr
```

herdr does not replace a linked plugin with an install: run `herdr plugin
unlink multiroot` before installing from GitHub.

Put `bin/multiroot` on your `PATH` too, to use the CLI outside the popup.
`herdr plugin list --json` shows the plugin's directory as `plugin_root`; link
the binary from there (for a checkout, `ln -s "$PWD/bin/multiroot"
~/.local/bin/multiroot`), and check the link again after an upgrade.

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
| `Enter` | open the workspace in herdr, or go to the task's tab; a task whose tab is closed or whose agent has stopped is reopened, in its conversation when it is known |
| `R` | reopen the task with a fresh agent |
| `s` | start a task in the workspace |
| `n` / `i` | new workspace / import a `.code-workspace` file |
| `e` | edit the workspace: repos, default agent, isolation; the name only while it has no tasks |
| `d` | delete the workspace (after y/N; not while it has tasks; its repos are not touched) |
| `F` | finish the task (after y/N; when it refuses, offers to force it after a backup) |
| `↑`/`↓`, `j`/`k` | move |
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
multiroot start shop add-cache --agent codex         # Codex instead of the workspace default
multiroot ls                        # tasks with their live status
multiroot reopen shop fix-auth      # brings a closed or stopped task back; --fresh for a new agent
multiroot finish shop fix-auth      # closes the tab; --force if the agent is busy
```

`start` types one command into the new tab's shell: `multiroot hook relaunch
<task>`, after the `setup` commands of an isolated task. It works out the agent's
command and runs it, as reopen and a herdr restart do, so repo paths, notes and
the workspace env stay out of your shell history.

`multiroot open shop` opens the workspace in herdr (with a `home` tab in the primary
repo) without starting a task. Switch between agents with herdr's sidebar and
agent list.

By default a task works in the repos' own checkouts, so two tasks in one workspace
edit the same files; herdr-multiroot warns when that happens. An isolated task
gets a git worktree per repo instead, all on branch `multiroot/<workspace>/<task>`,
under `$XDG_DATA_HOME/herdr/plugins/multiroot/worktrees/`. Each repo's `copy` files
are copied in and its `setup` commands run in the task's tab before the agent
starts; if setup fails, the agent does not start and the tab shows why. Claude
asks once per new worktree whether to trust it, and Codex once per directory
it has not trusted yet (a task shows `blocked` until you answer in its tab).

Closing a task's tab only stops its agent; the task and its worktrees stay, and
the tree shows it as `closed` (see "Resume and reopen"). Finish it with `F` in the popup or
`multiroot finish`. Finishing an isolated task removes its worktrees. A branch with
commits is kept (finish says so); a branch with nothing new is deleted. Finish
refuses while a worktree has uncommitted work: changed or new files (copied
files count once they differ from the original, even when git ignores them) or
commits on a detached HEAD. Forcing it (`--force`, or answering y to the popup's
second question) finishes anyway after saving that work as
a commit under `refs/multiroot-backup/<workspace>/<task>/<time>` in the repo
(`git for-each-ref refs/multiroot-backup` lists them; `git branch <name> <ref>`
gets one back). It never deletes a branch with commits.

### Resume and reopen

Each agent multiroot starts runs a session hook that tells multiroot which
conversation it is in, again after `/clear` or a resume. With herdr 0.9.2 or
newer, multiroot also registers `multiroot hook relaunch <task>` with herdr, so
after a herdr restart each task comes back by itself in its own tab, in the
same conversation, with all its repos and the workspace env. The relaunch works
out the agent's command when it runs, so the workspace env stays out of herdr's
session file and of shell history.

A task whose tab was closed shows as `closed`; one whose agent exited (or that
herdr could not relaunch) shows as `stopped`. `Enter` in the popup or
`multiroot reopen <workspace> <task>` brings it back: in a new tab for a closed
task, in its own pane for a stopped one, resuming the conversation when its
session is known and starting a new agent otherwise. A task whose agent runs is
only focused. `R` or `--fresh` always starts a new agent. Setup commands are not
run again. Reopen refuses a task whose workspace file is gone, and an isolated
task whose worktree directory is gone (finish it instead). From the popup, the
task's tab gets focus as the popup closes, after you have read any warnings.

Limits:

- The hook lives in multiroot's own files (`claude --settings
  <state>/claude-hooks.json` for Claude, `-c hooks=…` for Codex); nothing is
  written to `~/.claude` or `~/.codex`. It never stops the agent: it prints
  nothing, always succeeds, and logs problems to `hook.log` in multiroot's state
  directory (`$XDG_STATE_HOME/herdr/plugins/multiroot`), which is emptied once it
  passes 1 MiB.
- A conversation is resumed only while its transcript exists. Claude saves one
  once you send the first message and deletes old ones (`cleanupPeriodDays`,
  30 days by default); a task without one starts a new agent, with a warning
  (in `hook.log` after a herdr restart).
- Codex is given its hook only on 0.167 or newer. On an older one the task
  starts with a warning, and reopening it starts a new agent. The hook relies on
  Codex internals; if a newer Codex asks you to review multiroot's hook, it
  changed them. A review prompt for herdr's Codex integration is a different
  matter (see "herdr integrations").
- A resumed Codex keeps the workspace notes it started with; notes edited later
  reach it only with a fresh agent.
- Codex 0.169 and newer (checked up to 0.172) run its hook with your next message, not when it opens. A Codex
  task reopened in a new tab is registered at once; one reopened in its own
  pane is relaunched after a herdr restart only once you have sent a message.
  `Enter` reopens it either way.
- Codex 0.169 and newer say "Running without the shared background server" when
  given `-c` options, as every multiroot task is. That is expected.
- herdr refuses a resume command with an apostrophe in it, so with multiroot
  installed under such a path tasks are not relaunched after a restart; `Enter`
  still reopens them.
- herdr 0.9.1 cannot relaunch agents: tasks show `stopped` after a restart until
  you reopen them.
- The agent, its hook and the relaunch run in herdr's panes and find multiroot's
  state through `HOME` and `XDG_*` there. Run `multiroot` with the same values
  as the herdr server (from a herdr pane they are the same); a CLI started with
  another `XDG_STATE_HOME` saves tasks the agent cannot find.

### Workspace file

Workspaces live in `$XDG_CONFIG_HOME/herdr/plugins/config/multiroot/workspaces/<name>.toml`
(`herdr plugin config-dir multiroot` prints the directory):

```toml
name = "shop"
default_agent = "claude"        # or "codex"
isolate = false                 # default for new tasks: own worktrees or not
notes = "~/notes/shop.md"       # passed to the agent as extra instructions (Codex: after your own developer_instructions)
env = { FOO = "bar" }           # set in every task's tab

[[repos]]
path = "~/code/shop-api"
copy = [".env"]                 # isolated tasks: files copied into the worktree
setup = ["npm ci"]              # isolated tasks: run in the worktree with sh, before the agent

[[repos]]
path = "~/code/shop-web"
name = "web"                    # folder name; needed when basenames clash
```

A workspace file is refused, when it is loaded, imported, added with `ws add` or
saved from the form, if it has:

- a control character (tab, newline, escape…) in a repo's `path`, `name` or
  `copy` entries, in `notes` or in `default_agent`;
- a `notes` path that is not absolute or `~/…`;
- NUL in a `setup` line or an env value (other control characters are fine
  there: setup lines are typed escaped, so none acts as a key in the pane);
- an env key that is not a plain name (letters, digits and `_`, not starting
  with a digit), or one multiroot or herdr sets for a task: `HOME`,
  `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_DATA_HOME`, `HERDR_*`, `MULTIROOT_*`;
- a `name` other than the file's own (`shop.toml` is `shop`), or a file name
  that is not a valid workspace name.

The error names the workspace, the repo and the field; for env and setup it
names the key or the line number, not the value, which may be a secret.

`env` can hold secrets. multiroot writes workspace files readable only by you
(0600, in a 0700 directory when it creates one); a file you wrote yourself keeps
its mode until multiroot next saves it. The values are also briefly visible to
other users of the machine in the process list while herdr creates a task's tab
(`herdr tab create --env`).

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
when a workspace gets focus, and after `open`, `start`, `reopen` and `finish`. A change you
make by hand in a shell shows at the next of these, or right away with
`multiroot plugin sidebar`.

### herdr integrations

herdr detects Claude Code and Codex, and their status, from the screen, with or
without its optional integrations (`herdr integration install claude|codex`).
herdr-multiroot neither needs nor installs them, and works with them installed
(checked with herdr 0.9.5, Claude integration v11, Codex integration v10 and
Codex 0.172). Each integration adds one `SessionStart` hook that tells herdr the
agent's session id, from which herdr can build a plain `<agent> --resume <id>`.
multiroot keeps its own hook, which registers `multiroot hook relaunch <task>`
instead: that brings back the task's repos, env and notes. On herdr 0.9.1 the
hook only records the session, so that `reopen` can resume it. herdr keeps
both, the integration's session id and multiroot's resume command, so a
restored task keeps its repos and env.

Codex asks you to review a hook it has not trusted. After installing the Codex
integration, run plain `codex` once and trust its hook; until then every
multiroot Codex task stops at "Hooks need review" when it starts or is reopened
(herdr shows it `blocked`). multiroot's own hook is trusted through its `-c`
option and is never shown for review.

## Uninstall

Finish your tasks first (`multiroot ls`, then `multiroot finish <workspace>
<task>`): finishing an isolated task removes its worktrees from git and
deletes its branch when it has no new commits. Then:

```sh
herdr plugin uninstall multiroot    # or herdr plugin unlink multiroot for a checkout
```

herdr keeps the plugin's config and state directories, and does not know
about multiroot's data directory. With the default XDG locations (use your
`XDG_CONFIG_HOME`, `XDG_STATE_HOME` and `XDG_DATA_HOME` when they are set):

| Directory | Holds |
|-----------|-------|
| `~/.config/herdr/plugins/config/multiroot` | `workspaces/*.toml`, your workspace files |
| `~/.local/state/herdr/plugins/multiroot` | `state.json` (tasks), `hook.log`, `claude-hooks.json`, lock files |
| `~/.local/share/herdr/plugins/multiroot` | `worktrees/`, isolated tasks' worktrees |

Remove the config and state directories with `rm -rf` once you no longer need
the workspace files. Remove `worktrees/` only once every isolated task is
finished, or after you copied what you want to keep out of its worktrees: a
worktree can hold uncommitted and untracked work that is in no repo, and `git
worktree prune` only cleans up git's records of removed worktrees, not the
work. If you removed worktrees of unfinished tasks, run `git worktree prune`
in each repo. Task branches that finish kept (`git branch --list 'multiroot/*'`)
and the backups of forced finishes (`git for-each-ref refs/multiroot-backup`)
stay in your repos. Remove the key binding from
`~/.config/herdr/config.toml` and the `PATH` link too.

## Troubleshooting

**The install fails because Go is missing.** The build found no prebuilt
binary to use, and building from source needs Go 1.27. A plain install from
`main` usually builds from source: install a release tag instead (`herdr
plugin install pvlltvk/herdr-multiroot --ref v0.1.0`), or install Go.

**The build fell back to Go, or failed, with a tag.** `build.sh` runs `go
build` when the release for the manifest version is missing, when its
`COMMIT` file names another commit than the one herdr fetched, when a
download fails, when neither `curl` nor `wget` is installed, when the only
`wget` is BusyBox's, or on a platform without a prebuilt binary. Downloads use
HTTPS only and time out, so a stalled download fails and falls back too. It
says why on stderr; without Go the install then fails. Fix the cause (often
network access to github.com) and install again.

**The install fails on a checksum.** The downloaded binary did not match the
release's `SHA256SUMS`. The build stops, installs nothing and does not fall
back to Go, since the download may have been tampered with. Do not work around
it: report it (see [SECURITY.md](SECURITY.md)). The build also stops when
neither `sha256sum` nor `shasum` is installed; install one and retry.

**A task did not come back after a herdr restart, or reopened without its
conversation.** Look in `hook.log` in the state directory
(`~/.local/state/herdr/plugins/multiroot/hook.log`). Each line starts with a
UTC time and says what the agent's session hook did: `stored session … for
task …`, `registered <task> <pane> seq=<n>`, or `resume not registered:
<reason>`; `relaunch <task>: …` lines are the warnings of a relaunch, such as
a conversation whose transcript is gone. On herdr 0.9.1 every session ends
with `resume not registered: herdr cannot relaunch agents before 0.9.2`; that
is expected. The file is emptied once it passes 1 MiB. It holds task names,
paths and session ids: remove anything private before you share it.

**A Codex task stops at "Hooks need review".** If the hook under review is
herdr's Codex integration, run plain `codex` once and trust it (see "herdr
integrations"). If it runs `multiroot hook codex-session`, the Codex release
changed the internals multiroot relies on: open an issue with your Codex
version.

**Tasks show in the wrong workspace or tab.** multiroot keeps one state for all
herdr sessions, so use it in one session only (not with several `herdr
--session` names). Run `multiroot` with the same `HOME` and `XDG_*` values as
the herdr server too: a CLI with another `XDG_STATE_HOME` saves tasks the agent
cannot find.

## Develop

```sh
make test          # unit tests
make integration   # against an isolated herdr server (herdr ≥ 0.9.1; CI runs 0.9.1 and 0.9.5)
make lint          # go vet + golangci-lint
make vuln          # govulncheck
make fmt           # gofumpt + goimports; CI runs make fmt-check tidy-check
```

Integration tests start their own herdr server under `~/.cache/mrit-*` and a
fake `claude`; they never touch your herdr session or agent configs. The test
server runs with herdr's update and manifest checks off: applying a fetched
agent-detection manifest resets herdr's detection, and a fake agent that had
exited just before (before herdr's next probe) was never seen to exit and stayed
listed.

Commands are typed into the tab's shell, quoted so that POSIX shells, bash, zsh
and fish read them the same way.

Design notes: [docs/design.md](docs/design.md).

## License

MIT, see [LICENSE](LICENSE).

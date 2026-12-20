# Configuration

This page covers the workspace file, where multiroot keeps its files, and the
fields multiroot adds to herdr's sidebar. Creating and editing workspaces from
the popup or a shell is in [usage.md](usage.md#workspaces).

## The workspace file

Workspaces live in `$XDG_CONFIG_HOME/herdr/plugins/config/multiroot/workspaces/<name>.toml`
(`herdr plugin config-dir multiroot` prints the directory that holds
`workspaces/`), one file per workspace:

```toml
name = "shop"
default_agent = "claude"        # or "codex", "omp"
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

You can edit the file by hand. The popup's edit form keeps the fields it does
not show.

### Fields

| Field | Default | Meaning |
|-------|---------|---------|
| `name` | the file name | The workspace name; it must be the file's own (`shop.toml` is `shop`). Up to 64 lower-case letters, digits and dashes, starting with a letter or digit. |
| `default_agent` | `claude` | The agent for new tasks: `claude`, `codex` or `omp`. `start --agent` and the start form override it. |
| `isolate` | `false` | Whether new tasks get their own worktrees. `start --isolate`/`--no-isolate` and the start form override it. |
| `notes` | none | A file passed to the agent as extra instructions: absolute or `~/…`. It must exist when a task starts, is reopened or is relaunched after a herdr restart. See [agents.md](agents.md#how-a-task-starts-its-agent) for how each agent gets it. |
| `env` | none | Variables set in every task's tab; also passed to herdr when multiroot creates the workspace with its `home` tab (the first `start` closes that tab). A relaunch after a herdr restart sets them again. |
| `[[repos]]` | | At least one. The first is primary: the agent starts there, and the others are added to its context. |
| `path` | required | The repo: absolute or `~/…`, an existing git repo. |
| `name` | the path's last element | The repo's folder name in an isolated task's worktree directory, and its name in the popup and the sidebar. Needed when two repos' basenames clash. |
| `copy` | none | Isolated tasks: files or directories, relative to the repo, copied from the repo's checkout into the new worktree when they exist. What the worktree already has, such as tracked files, is left as it is. |
| `setup` | none | Isolated tasks: commands run in the worktree with `sh`, one line at a time, before the agent starts (see [usage.md](usage.md#setup-commands-and-copied-files)). |

### Validation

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
  that is not a valid workspace name;
- no repos, a repo `path` that is not absolute or `~/…`, a repo folder name
  (`name`, or the path's last element) that is empty, `.`, `..` or contains
  `/`, two repos with the same folder name, or a `copy` entry that is empty,
  absolute or not inside the repo.

Importing, `ws add` and saving from the form also check that every repo path
exists and is a git repo.

The error names the workspace, the repo and the field; for env and setup it
names the key or the line number, not the value, which may be a secret.

### Secrets in env

`env` can hold secrets. multiroot writes workspace files readable only by you
(0600, in a 0700 directory when it creates one); a file you wrote yourself keeps
its mode until multiroot next saves it. The values are also briefly visible to
other users of the machine in the process list while herdr creates a task's tab
or the workspace (`herdr tab create --env`, `herdr workspace create --env`).

## Where files live

| What | Where |
|------|-------|
| Workspace files | `$XDG_CONFIG_HOME/herdr/plugins/config/multiroot/workspaces/` (`herdr plugin config-dir multiroot` prints the directory above it) |
| Task state | `$XDG_STATE_HOME/herdr/plugins/multiroot/state.json` |
| Session hook log, Claude hook settings, lock files | `$XDG_STATE_HOME/herdr/plugins/multiroot/` (`hook.log`, `claude-hooks.json`, `*.lock`) |
| Isolated tasks' worktrees | `$XDG_DATA_HOME/herdr/plugins/multiroot/worktrees/<workspace>/<task>/<repo>` |

Unset (or relative) XDG variables mean `~/.config`, `~/.local/state` and
`~/.local/share`. The agents find these files through the `HOME` and `XDG_*`
values in herdr's panes; see
[troubleshooting](troubleshooting.md#tasks-show-in-the-wrong-workspace-or-tab)
for a CLI that uses other values. Removing these directories is covered in
[install.md](install.md#uninstall).

## herdr sidebar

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

To tell agents apart in herdr's sidebar, colour its built-in `agent` token per
agent with a token inline table and `rules`:

```toml
[ui.sidebar.agents]
rows = [
  ["state_icon", "workspace", "tab"],
  [{ token = "agent", bold = true, rules = [
    { equals = "claude", fg = "#d97757" },
    { equals = "codex",  fg = "#10a37f" },
    { equals = "omp",    fg = "#89b4fa" } ] }],
  ["$task"],
]
```

These colours live in your herdr config: multiroot's tokens carry text only, no
colour. `fg` takes a hex colour only. This snippet comes from herdr's
documentation and has not been run by the herdr-multiroot project; check it with
`herdr config check`. The popup colours agent names by itself.

Rows with nothing to show disappear: `git_status` shows only when the first repo
is ahead of or behind its upstream, and other workspaces show no `$repos` row;
to keep herdr's branch for them, add `["branch"]` as another row (multiroot
workspaces then show the first repo's branch twice).

A value is cut to 80 characters, herdr's limit, by shortening the longest
branch names first. `$repos` shows `?` for a repo it cannot read, and `$task`
shows `gone` for a missing worktree.

herdr updates its own `branch` and `git_status` by itself. herdr-multiroot has no
background process; it refreshes its fields when herdr starts, when an agent's
status changes (an agent that edits, commits or switches branches is covered),
when a workspace gets focus, and after `open`, `start`, `reopen`, `finish` and
saving an edited workspace. A change you make by hand in a shell shows at the
next of these, or right away with `multiroot plugin sidebar`.

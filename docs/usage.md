# Usage

This page covers the popup, workspaces, tasks and every CLI command. The
workspace file itself is described in [configuration.md](configuration.md),
and how Claude Code and Codex are started in [agents.md](agents.md).

## The popup

`prefix+m` (the key binding from the [README](../README.md#install)) opens a
tree of your workspaces and their tasks with their live status, starting at
the workspace you are in. `multiroot` with no arguments, run in a terminal,
shows the same tree. A task's agent name is bold and, for `claude`, `codex` and
`omp`, coloured (yellow, green, blue); the name is always shown as text too, and
`multiroot ls` prints plain text.

Beside it (below it in a narrow popup) are the selected row's details: a
workspace's repos with their branch and `*` for uncommitted changes, or a
task's branch, directories and the last lines of its agent's screen.

A task's status is its agent's status in herdr (`blocked`, `done`, `working`,
`idle`), or one multiroot adds: `stopped` when the agent has exited and
`closed` when its tab is gone (see [Resume and reopen](#resume-and-reopen)). A
workspace row shows the most urgent status of its tasks, `○ open` when it is
open in herdr without tasks, `· not open`, or `! missing` when tasks still
refer to a workspace file that is gone; finish those tasks.

### Keys

The footer lists the keys that work on the selected row; `F` and `R` on a workspace row only say to select a task.

| Key | |
|-----|-|
| `Enter` | open the workspace in herdr, or go to the task's tab; a task whose tab is closed or whose agent has stopped is reopened, in its conversation when it is known |
| `R` | reopen a closed or stopped task with a fresh agent; a running one is only focused |
| `s` | start a task in the workspace |
| `n` / `i` | new workspace / import a `.code-workspace` file |
| `e` | edit the workspace: repos, default agent, isolation; the name only while it has no tasks |
| `d` | delete the workspace (after y/N; not while it has tasks; its repos are not touched) |
| `F` | finish the task (after y/N; when it refuses, offers to force it after a backup, which leaves out ignored files) |
| `↑`/`↓`, `j`/`k` | move |
| `?` | all keys; `q` or `Esc` closes the popup, agents keep running |

## Workspaces

A workspace is a named group of git repos. The first repo is primary: the
agent starts there. Names use up to 64 lower-case letters, digits and dashes,
starting with a letter or digit; task names follow the same rule.

### Create a workspace

Press `n` in the popup. The repo of the focused pane is filled in, and the
name is taken from its folder. In the form:

- Tab completes paths for more repos, and Enter adds the path you typed;
- `↑` moves into the list of repos, where ctrl+d removes one;
- ctrl+g picks the default agent and ctrl+t whether tasks are isolated;
- Enter on an empty path, or ctrl+s, saves; `Esc` goes back.

Each repo must be an existing git repo, and no two repos may share a folder
name (set `name` in the workspace file when basenames clash). From a shell:

```sh
multiroot ws add shop ~/code/shop-api ~/code/shop-web
multiroot ws list
```

`ws add` saves `default_agent = "claude"`. Fields the form and `ws add` do
not set, such as `notes`, `env`, `copy` and `setup`, go in the
[workspace file](configuration.md#the-workspace-file).

### Import a VS Code workspace

`i` fills the same form from a VS Code workspace file. From a shell:

```sh
multiroot ws import ~/code/shop.code-workspace     # or --name shop
```

Each folder becomes a repo, in order, with relative paths resolved against
the file's directory and a folder's `name` kept as the repo's name. The
workspace is named after the file unless you pass `--name`. Folders given by
`uri` are not supported.

### Edit a workspace

`e` opens the form for the selected workspace: its repos, default agent and
isolation. The name can change only while the workspace has no tasks; a
rename also relabels the workspace in herdr. Fields the form does not show
are saved as they are. Tasks keep the directories they started with; `env`
and `notes` are read again whenever a task's agent is started, reopened or
relaunched.

### Delete a workspace

`d` (after y/N), or `multiroot ws rm <name>`, deletes the workspace file. It
refuses while the workspace has tasks. Its repos are not touched,
and a workspace open in herdr stays open.

## Tasks

### Start a task

Start tasks from the popup with `s` (pick the workspace, name the task, pick
an agent, choose whether to isolate it), or from any shell:

```sh
multiroot start shop fix-auth       # opens tab "fix-auth" in herdr workspace "shop"
multiroot start shop fix-auth --isolate              # in its own worktrees
multiroot start shop fix-auth --isolate --base main  # worktrees start from main, not HEAD
multiroot start shop add-cache --agent codex         # Codex instead of the workspace default
multiroot ls                        # tasks with their live status
```

The agent is the one you pick, else the workspace's `default_agent`, else
`claude`. A task is isolated when you say so, else when the workspace's
`isolate` is set. `--base` is for isolated tasks only and is not in the popup.

### Shared checkouts and isolated worktrees

By default a task works in the repos' own checkouts, so two tasks in one
workspace edit the same files; herdr-multiroot warns when that happens.

An isolated task gets a git worktree per repo instead, all on branch
`multiroot/<workspace>/<task>`, under
`$XDG_DATA_HOME/herdr/plugins/multiroot/worktrees/<workspace>/<task>/`.
Each worktree starts from the repo's `HEAD`, or from `--base`. Before it
creates anything, start checks every repo: the task branch and the worktree
path must not exist yet, and the repo must have a commit to start from. If a
later step fails, start removes what it created. It warns when a repo's
checkout has uncommitted changes outside its `copy` entries, since its
worktree starts without them.

### Setup commands and copied files

Each repo's `copy` files are copied into an isolated task's worktree, and its
`setup` commands run in the task's tab before the agent starts. Setup runs in
`sh`, in each worktree, line by line, printing each line before it runs it,
with `PAGER` and `GIT_PAGER` set to `cat`. Setup stops at the first line that
fails; the agent then does not start and the tab shows why. The fields are
described in [configuration.md](configuration.md#fields).

### Trust prompts

Claude asks once per new worktree whether to trust it, and Codex once per
directory it has not trusted yet. A task shows `blocked` until you answer in
its tab.

### What start types into the shell

`start` types one command into the new tab's shell: `multiroot hook relaunch
<task-id>`, after the `setup` commands of an isolated task. It works out the
agent's command and runs it, as reopen and a herdr restart do, so the agent's
command line, the notes and the workspace env stay out of your shell history.
An isolated task's setup commands, and the worktree paths they run in, are
typed as they are.

### Open a workspace

`Enter` on a workspace, or `multiroot open shop`, opens the workspace in herdr
(with a `home` shell tab in the primary repo) without starting a task, or goes
to it when it is open. The first task you start in a workspace multiroot opened
closes the `home` tab, so the workspace holds only task tabs; it stays when you
start from inside it, or when you renamed or split it. Reopening a task
into a workspace multiroot had to recreate does the same. Switch between agents
with herdr's sidebar and agent list.

### Finish a task

Closing a task's tab only stops its agent; the task and its worktrees stay,
and the tree shows it as `closed` (see [Resume and reopen](#resume-and-reopen)).
Finish it with `F` in the popup or `multiroot finish <workspace> <task>`. You
can finish a task from its own tab: its tab is closed last. Finishing the last
task leaves the workspace without tabs, and herdr then removes it; opening it
or starting a task creates it again.

Finishing an isolated task removes its worktrees. A branch with commits is
kept (finish says so); a branch with nothing new is deleted. If a worktree
cannot be removed, the task is kept so that finish can run again.

Finish refuses while the agent is working or blocked, and, for an isolated
task, while a worktree has uncommitted work: changed or new files, files git
ignores (copied files count once they differ from the original), or commits
on a detached HEAD. It lists them, marking ignored files `(ignored)`.

Forcing it (`--force`, or answering y to the popup's second question)
finishes anyway after saving that work as a commit under
`refs/multiroot-backup/<workspace>/<task>/<time>` in the repo. `multiroot
backups [<workspace>]` lists them, newest first, with the number of files each
holds, and prints the git commands to look at one, restore a file or a branch
from it, and delete it. A backup that keeps only commits shows `commits only`.
It never deletes a branch with commits.

Files git ignores, such as an ignored `.env.local`, a local database or
`node_modules`, make finish refuse too, but `--force` does not back them up:
they are likely to hold secrets, so they are not copied into the repo. It
deletes them with the worktree and says how many (`deleted 3 ignored files in
api's worktree (not backed up)`). To keep them, move them out of the worktree
or copy them elsewhere first, or commit them (`git add -f`). `git clean -fdX`
deletes them too.

## Resume and reopen

Each agent multiroot starts runs a session hook that tells multiroot which
conversation it is in, again after `/clear` or a resume (see
[agents.md](agents.md#the-session-hook)). With herdr 0.9.2 or newer, multiroot
also registers `multiroot hook relaunch <task-id>` with herdr, so after a herdr
restart each task comes back by itself in its own tab, in the same
conversation, with all its repos and the workspace env. The relaunch works out
the agent's command when it runs, so the workspace env stays out of herdr's
session file and of shell history.

A task whose tab was closed shows as `closed`; one whose agent exited (or that
herdr could not relaunch) shows as `stopped`. `Enter` in the popup or
`multiroot reopen <workspace> <task>` brings it back: in a new tab for a closed
task, in its own pane for a stopped one, resuming the conversation when its
session is known and starting a new agent otherwise. A task whose agent runs is
only focused, even with `R` or `--fresh`. For a closed or stopped task, `R` or
`--fresh` always starts a new agent; to restart a running task fresh, quit its
agent first. Setup commands are not run again. From the popup, the task's tab
gets focus as the popup closes, after you have read any warnings.

Reopen refuses a task whose workspace file is gone, and an isolated task whose
worktree directory is gone (finish it instead). It also refuses a stopped task
whose tab is open but whose root pane is gone: close the tab or finish the
task.

When a task does not come back in its conversation, see
[agents.md](agents.md#resume-limits) and
[troubleshooting](troubleshooting.md#a-task-did-not-come-back-after-a-herdr-restart-or-reopened-without-its-conversation).

## CLI reference

Run `multiroot <command> --help` for the same in the terminal.
`multiroot --version` prints the version.

| Command | |
|---------|-|
| `multiroot` | the popup's tree, when run in a terminal; otherwise the help |
| `multiroot ws list` | list workspaces: name, number of repos, default agent, primary repo |
| `multiroot ws add <name> <repo-path>...` | add a workspace; the first repo is primary; relative paths are resolved against the current directory |
| `multiroot ws import <file.code-workspace>` | add a workspace from a VS Code workspace file |
| `multiroot ws rm <name>` | remove a workspace without tasks; its repos are not touched |
| `multiroot open <workspace>` | open a workspace in herdr, creating it if needed |
| `multiroot start <workspace> <task>` | start a task: open a tab and run the agent in it |
| `multiroot ls` | list tasks with their live status, most urgent first |
| `multiroot backups [<workspace>]` | list the work saved by forced finishes in the repos of a workspace, or of all workspaces, with the git commands to use it |
| `multiroot reopen <workspace> <task>` | bring back a closed or stopped task, resuming its conversation when known |
| `multiroot finish <workspace> <task>` | finish a task: close its tab, remove its worktrees and forget it |
| `multiroot plugin sidebar` | refresh multiroot's [sidebar fields](configuration.md#herdr-sidebar) now |

Flags:

| Command | Flag | |
|---------|------|-|
| `ws import` | `--name <name>` | workspace name (default: derived from the file name) |
| `start` | `--agent <agent>` | `claude` or `codex` (default: the workspace default, then `claude`) |
| `start` | `--isolate` | give the task its own worktree in every repo (default: the workspace's `isolate`) |
| `start` | `--no-isolate` | run the task on the shared checkouts; not with `--isolate` |
| `start` | `--base <ref>` | ref every worktree starts from (default: each repo's `HEAD`); isolated tasks only |
| `start` | `--no-focus` | do not focus the new tab |
| `ls` | `--json` | print tasks as a JSON array, with each task's id, workspace, task, agent, status, isolated, branch and herdr ids |
| `backups` | `--json` | print backups as a JSON array, with each one's repo, dir, workspace, task, time, files, commits_only and ref |
| `reopen` | `--fresh` | start a new agent even when the task's conversation could be resumed; a task whose agent runs is only focused |
| `reopen` | `--no-focus` | do not focus the task's tab |
| `finish` | `--force` | finish even if the agent is working or blocked, or its worktrees have uncommitted work (saved under `refs/multiroot-backup/` first) |

`start` and `reopen` print warnings on stderr. `multiroot hook …` and the
rest of `multiroot plugin …` are run by herdr and the agents, not by you.

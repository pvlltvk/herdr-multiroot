# herdr-multiroot — multi-repo workspaces for herdr: MVP spec

Working name: `herdr-multiroot` (the CLI is `multiroot`). This document is meant to be handed to a coding agent for implementation.

## Goal

Run several independent coding agents (Claude Code and Codex CLI out of the box, others through adapters) in parallel, each bound to a task inside a **workspace**, with a live status for every agent and fast switching between them.

A **workspace** means what it means in VS Code / Cursor: a named group of folders (here, git repositories). An agent started in a workspace can read and edit all of its repos. Optionally, a task runs in isolated git worktrees — one per repo of the group, all on the same branch.

herdr-multiroot is a **plugin for [herdr](https://herdr.dev)**, a terminal multiplexer for coding agents. herdr already provides persistent sessions, agent status detection (`idle` / `working` / `blocked` / `done` / `unknown`) rolled up per workspace and per tab, an agents list, switching, and agent resume after a restart. herdr-multiroot adds what herdr lacks: groups of repositories, multi-repo worktrees, and the task lifecycle on top of them.

Platforms: Linux and macOS. A single static Go binary plus a `herdr-plugin.toml` manifest.

## Concept mapping

| herdr-multiroot | herdr | Notes |
| --- | --- | --- |
| Workspace (group of repos) | Workspace, label = workspace name | Created when the workspace is opened; its directory is the primary repo |
| — | Tab `home` in that workspace | Plain shell in the primary repo, created with the workspace; the first `start` (or a `reopen` into a recreated workspace) closes it, `open` keeps it |
| Task (one agent) | Tab in the workspace, label = task name | Tab directory is the primary repo or its worktree; the agent runs in the tab's root pane |
| Task status | Tab `agent_status`, rolled up to the workspace | Read from herdr; herdr-multiroot does not detect status itself |

What the user sees in herdr's sidebar:

```
spaces                      tabs: fix-auth │ add-cache
● shop        ← blocked if any of its agents is blocked
· infra
agents (grouped)
● shop · fix-auth    claude
○ shop · add-cache   codex
```

herdr-multiroot's own UI (a popup pane) is where workspaces and tasks are created, opened and finished. herdr's sidebar is where status is tracked and agents are switched between.

## Stack

- Go (latest stable). Do not use go-git; call `git` through `os/exec`.
- TUI: Bubble Tea + Bubbles + Lip Gloss; forms via `huh`.
- `.code-workspace` parsing (JSON with comments): `github.com/tailscale/hujson`.
- TOML: `github.com/BurntSushi/toml` (or `pelletier/go-toml/v2`).
- herdr is driven only through its CLI (`$HERDR_BIN_PATH`, falling back to `herdr` in `PATH`); every command used returns JSON. No direct socket access.
- Runtime dependencies: herdr ≥ 0.9.1, git ≥ 2.36 (Ubuntu 22.04's git 2.34 rejects `git worktree list --porcelain -z`), `claude`, `codex` and/or `omp` in `PATH`. Every herdr command herdr-multiroot uses works on 0.9.1 except registering a resume command, which needs ≥ 0.9.2; herdr-multiroot checks `herdr --version` and skips resume registration on older versions.

## Storage

herdr-multiroot keeps its files in herdr's per-plugin directories, so `herdr plugin config-dir multiroot` prints where the config lives. When herdr runs the plugin it passes `HERDR_PLUGIN_CONFIG_DIR` and `HERDR_PLUGIN_STATE_DIR`; the CLI uses them only when `HERDR_PLUGIN_ID` is `multiroot`, and otherwise computes the same paths from XDG, so it also works outside herdr. herdr has no plugin data dir, so worktrees go under XDG data. On macOS use the same paths with fallback to `~/.config`, `~/.local/state`, `~/.local/share`.

- `$XDG_CONFIG_HOME/herdr/plugins/config/multiroot/config.toml` — global settings and custom adapters.
- `$XDG_CONFIG_HOME/herdr/plugins/config/multiroot/workspaces/<name>.toml` — one file per workspace, written 0600 (its `env` can hold secrets), in a directory created 0700. A file the user wrote keeps its mode until multiroot next saves it.
- `$XDG_STATE_HOME/herdr/plugins/multiroot/state.json` — tasks and herdr ids; written under a file lock (`flock`), atomic rename.
- `$XDG_DATA_HOME/herdr/plugins/multiroot/worktrees/<workspace>/<task>/<repo-name>/` — isolated worktrees.
- `$XDG_DATA_HOME/herdr/plugins/multiroot/bin/multiroot` — the stable copy of the binary, written `<abs multiroot>` in this document.

**The stable copy.** herdr installs each plugin version in a new directory and removes the old one (see "Installs and upgrades"), so a path recorded for later — herdr's resume command, Claude's settings layer, Codex's `-c` hook, the user's `PATH` link — must not point into an install. multiroot records the copy instead (`selfPath` in `cmd/multiroot`, `internal/selfcopy`):

- Runs herdr starts for the plugin (`HERDR_PLUGIN_ID=multiroot`: the popup, the `open` action, `[[events]]` and `[[startup]]` hooks) **sync** it from their own executable: a copy whose size, bytes or mode (0755) differ is replaced by a temp file in the same dir renamed over it, so a running copy keeps its file, readers never see a partial one, and macOS sees a new file. The installed or linked plugin always wins, downgrades included.
- Every other run (the CLI, `hook relaunch`, the session hooks) only **seeds** a missing copy, publishing by hard link so it never replaces a copy another run made meanwhile; a build run by hand never replaces the plugin's.
- The copy is used only when its path passes the resume-argv rules (no apostrophe or control character); otherwise, or when it cannot be written, multiroot records its own executable as before and logs why (stderr, or `hook.log` for hooks and relaunch).
- A run from an older install that overlaps an upgrade can publish its binary after the new one; the copy stays a complete binary, and the new install's next run replaces it.
- Old recorded commands are run by newer copies, so `hook claude-session`, `hook codex-session` and `hook relaunch [--fresh] <id>` are a stable interface.

## Core entities

### Workspace

```toml
name = "shop"                 # slug [a-z0-9-], unique
default_agent = "claude"      # claude | codex | omp | <custom adapter>
isolate = false               # default for the "isolate in worktrees" flag at task start
notes = "~/notes/shop.md"     # optional: how the repos relate; passed to the agent at launch
env = { FOO = "bar" }         # optional: env for every agent in the workspace

[[repos]]                     # the first repo is primary (the agent's working directory)
path = "~/code/shop-api"
name = "api"                  # optional, defaults to the directory basename; unique within the workspace
copy = [".env", ".env.local"] # optional: untracked files copied into a new worktree
setup = ["npm ci"]            # optional: commands run in a new worktree, in order

[[repos]]
path = "~/code/shop-web"
```

`name` is the folder name under the task's worktree directory, so two repos with the same basename need explicit names.

Validation, on load, import, `ws add` and the form (import and the form save through `Store.Create`/`Update`, which run `Validate`): no control character (`unicode.IsControl`, so C1 too) in a repo's `path`, `name` or `copy` entries or in `notes`, since start and reopen type paths into a pane; no NUL in `setup` lines or env values, which may otherwise hold control characters; env keys match `^[A-Za-z_][A-Za-z0-9_]*$` and are not `HOME`, `XDG_CONFIG_HOME`, `XDG_STATE_HOME`, `XDG_DATA_HOME`, `HERDR_*` or `MULTIROOT_*`: the task's tab passes the workspace env to `hook relaunch`, which finds its state through these, and `HERDR_*` would send herdr calls to another server. A file's `name`, when set, must be a valid name and equal the file stem. `notes` must be absolute or start with `~/`: start used to read it from the CLI's directory, but `hook relaunch` reads it from the pane's (the primary repo). `default_agent` has no control character (`ws list` prints it). A file stem must be a valid name, so `List` refuses `Foo Bar.toml` as `Get` would. Errors name the workspace, the repo and the field, with the value quoted, except for env values and setup lines, which may be secrets: those name the key or the 1-based line number. Workspace env values are visible in the process list while `herdr tab create --env` runs.

### Task

Stored in `state.json`. A task outlives its tab: closing the tab or restarting herdr does not delete it; only "finish" does.

- `id` — short unique id.
- `workspace`, `task` (slug, unique within the workspace), `agent` (adapter name).
- `isolated` (bool), `branch` = `multiroot/<workspace>/<task>` (if isolated), `base` — base ref per repo.
- `dirs` — the primary dir and extra dirs the agent was launched with (repos or worktrees).
- `agent_session_id` — last session id reported by the agent's session hook (Claude, Codex), used for resume.
- `agent_transcript` — the transcript path reported with that id; a session whose transcript does not exist is not resumed.
- `herdr` — `{workspace_id, tab_id, pane_id}` of the open tab, empty when closed.
- `created_at`, `updated_at`.

Per workspace, state also holds the herdr `workspace_id` once the workspace has been opened.

**Identity rule:** map tasks to herdr by stored ids (verified stable across closing other workspaces and across a herdr restart), with the labels `<workspace>` / `<task>` as a fallback for reconciliation. A stored workspace id counts only while herdr lists it with the workspace's name as its label: after a restart herdr hands out the ids of closed workspaces again (verified on 0.9.5: close `w3`, restart, the next new workspace is `w3`), so an id alone can point to an unrelated workspace. When multiroot creates a new herdr workspace for a workspace, the stored tab and pane ids of its tasks are cleared, since their tabs went with the old one. Never rely on env vars inside panes: herdr does not restore them after a restart.

## Starting a task

Form: task name (required, slug, unique within the workspace), adapter (default: the workspace's `default_agent`), "isolate in worktrees" (default: the workspace's `isolate`, re-preset when the workspace selection changes). Base ref: CLI only (`--base <ref>`, one ref for every repo; default: each repo's HEAD; isolated tasks only).

1. **Worktrees (if isolated).** Preflight, before anything is created, for every repo: a git work tree with a commit to branch from, the base resolves, branch `multiroot/<ws>/<task>` does not exist, the worktree path `<wt_root>/<ws>/<task>/<repo-name>` does not exist. Then for each repo: `git -C <repo> worktree add -b multiroot/<ws>/<task> <path> <base sha>`, then copy the `copy` entries that exist (files, directories, symlinks and modes kept; whatever the worktree already has, such as tracked files, is left as it is and existing directories are merged into; writes cannot leave the worktree through a symlink). If any later step fails — another repo, a copy, the herdr workspace or tab, saving state, the pane command, or the deadline — remove what this attempt created and show the error with the failing command's output. A repo counts as created when a worktree is registered on the task branch at its path (git can fail in a hook after creating both); a branch without that worktree belongs to someone else and stays, as does a worktree of another branch at that path. `setup` does not run here (see Launch).
2. **Warn on shared checkouts.** If not isolated and another task in the same workspace is also not isolated, warn that both agents will edit the same checkouts; allow continuing. An isolated start warns instead for each repo whose checkout has uncommitted changes outside its `copy` entries, since its worktree starts without them.
3. **Open the workspace** if it isn't open (see below).
4. **Create the tab:** `herdr tab create --workspace <ws_id> --cwd <primary_dir> --label <task> --env MULTIROOT_TASK_ID=<id> --env K=V… --no-focus`; read `tab.tab_id` and `root_pane.pane_id` from the JSON result.
5. **Save the task** with its herdr ids. The pane's command reads it, and the ops lock stays held until start returns, so the session hook's worker waits for the saved task. If the save fails, the tab is closed and nothing is typed.
6. **Launch:** `herdr pane run <pane_id> "<abs multiroot> hook relaunch <id>"` (see "Relaunch"), which works out the adapter's start command and execs it, so start, reopen and herdr's restart share one launch path and repo paths and notes stay out of shell history. The adapter's start command is still computed in start, for its warnings, its env on the tab and its launch files. If typing fails, the tab is closed and the task removed from state again with its worktrees (kept when the tab cannot be closed, see "Typed text"). The pane is the user's shell, so the user is back at a prompt when the agent exits. For an isolated task whose repos have `setup`, the command is `sh -c 'export PAGER=cat GIT_PAGER=cat; set -e; mr_run() { … }; mr_run "cd <wt1>"; mr_run "<setup1>"; …' && <abs multiroot> hook relaunch <id>`, where `mr_run` prints a line as `+ <line>` and `eval`s it, so each setup line is parsed on its own (a `#` comment or a trailing `;` ends with its line; since the command is typed as one line, a line with a control character is passed through `printf %b` with each byte of every control character as `\0ooo` and `\` as `\\`, so a C1 character comes back as its two UTF-8 bytes; a trailing newline survives the command substitution through an `x` that `mr_runx` strips; NUL is refused, by workspace validation and before start creates anything): setup runs visibly, in POSIX sh whatever the user's shell is (PATH and env are inherited; aliases are not), without a pager (the pane is a terminal, so `git log` would otherwise wait for a key; the agent keeps the user's pager), and a failing line stops it before the agent starts. The task and its worktrees stay; the user fixes it in the pane.
7. Focus the tab (`herdr tab focus`) unless started from the CLI with `--no-focus`.
8. **Close the `home` tab.** herdr always creates a first tab with a workspace, and multiroot renames it `home`, so a workspace would otherwise keep an idle shell beside its tasks and, after the last task, hold only that shell. The workspace's stored `home_tab_id` (set when multiroot created the workspace, so a workspace opened by an older version has none and keeps its tab) marks it. After the task is saved and typed, start lists the workspace's tabs and closes the tab only when there are exactly two, the stored one (still labelled `home`, number 1, one pane) and the new task tab. Anything else (renamed, split, not first, other tabs open, already gone) is left alone and forgotten for good. It is also left, but kept for a later start, when the caller runs in it (`multiroot start` from the home shell, or the popup opened there), since closing it would end the caller. A failure to list or close is a warning and the start stands; a failed start never closes it. After a close the id is cleared, so later starts do not look again. `open` never closes it, as it has no task to replace it. A reopen into a new tab runs the same check after the task's tab is saved, so a workspace multiroot had to recreate does not keep an idle `home` shell either (its warnings say "task reopened"); a reopen in the root pane of a stopped task does not look.

**Typed text.** Nothing typed into a pane may hold a control character, since the pane would read it as a key. Start builds the full text it will type right after planning the worktrees and refuses it (`ErrControlCharacter`) before launch files, worktrees, the herdr workspace or the tab exist; reopen does the same for its text before anything changes. Every text typed into a pane then goes through `Manager.typeInPane`, which refuses it once more, as a last guard. Words are quoted by `adapter.ShellJoin` so that POSIX shells, bash, zsh and fish read them alike: fish treats `\'` and `\\` as escapes even inside single quotes, so a path such as `a\'; echo x; #` broke out of POSIX quoting there; `'` and `\` now go in double quotes (`"'"`, `"\\"`), the rest in single quotes. If typing fails, start closes the tab and removes the task and its worktrees; if the tab cannot be closed either, herdr may have typed the command and the agent may run, so the task and its worktrees are kept and the error says to finish it.

Git calls drop `GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE`, `GIT_COMMON_DIR`, `GIT_OBJECT_DIRECTORY`, `GIT_ALTERNATE_OBJECT_DIRECTORIES` and `GIT_NAMESPACE` from their environment: a `finish` run in a task's tab inherits the workspace env, and these would point git at another repository than `-C` names.

New worktree paths trigger the agent's folder-trust prompt (Claude and Codex). herdr shows it as `blocked`; the user accepts it once per task. Codex asks the same for any repo it has not trusted yet, shared checkouts included, and saves the answer in `~/.codex/config.toml` itself; after that, start and resume run without it. herdr-multiroot does not pre-trust paths in the MVP. (`-c 'projects."<path>".trust_level="trusted"'` was tried earlier and did not skip the prompt; in the 0.167.0 experiment the table form `-c 'projects={"<path>"={trust_level="trusted"}}'` did, but it is not used.)

## Resume after a herdr restart

herdr relaunches a pane's agent after a restart if a reporter registered a resume command for it. Rules (herdr ≥ 0.9.2, verified on 0.9.5):

- The reporter must **hold the pane**: register with `herdr pane report-agent <pane> --source multiroot --agent <name> --state <state> --seq <n> [--agent-session-id <id>] -- <resume argv>`. `report-agent-session` with a resume argv is rejected (`resume_not_accepted`) unless the source already holds the pane.
- Holding the pane does **not** override status: herdr keeps detecting the state from the screen (verified: herdr-multiroot reported `working` while the screen showed a trust prompt; status stayed `blocked`).
- `--seq` must increase with every report from the source, across restarts too: use Unix time in nanoseconds.
- A registration is cleared when the pane returns to an idle shell (the user quit the agent) or on `release-agent`. Claiming before the agent process is running is therefore useless: it is cleared immediately.
- Resume argv: first word a plain command on `PATH`, no apostrophes or control characters, ≤ 64 args, ≤ 8 KiB. herdr keeps it in `~/.config/herdr/session.json` (mode 0644). Env is not restored, so herdr-multiroot registers `env <abs multiroot> hook relaunch <task-id>`, which adds the env itself (see "Relaunch"); `env` makes the first word a plain command.
- herdr's own integrations (Claude v11, Codex v10 on herdr 0.9.5) each install one `SessionStart` hook that reports only the session id and transcript path (`pane.report_agent_session`, source `herdr:claude` / `herdr:codex`): no status and no resume argv. herdr keeps them apart in `session.json`: `agent_session` (identity) from the integration, `agent_resume` (argv) from herdr-multiroot. Verified with the Claude integration (2026-11-16): multiroot's argv survives start, messages, `/clear` and a herdr restart, and herdr-multiroot's argv with `--add-dir` ran after a restart although the integration had reported first. Verified with the Codex integration (2026-11-29, Codex 0.172.0): both hooks run, `agent_resume` stays multiroot's after a reopen and when an integration report arrives after multiroot's registration.

**Session hook (both agents).** Each agent runs `<abs multiroot> hook <agent>-session` on `SessionStart`, inside the pane, so it inherits `HERDR_PANE_ID`, `HERDR_SOCKET_PATH` and `MULTIROOT_TASK_ID`. It fires when a session starts, on `/clear` and other session switches, and on resume, so the stored id and the registration follow the conversation.

- The foreground part reads the payload from stdin (at most 1 MiB), starts a detached worker (`hook worker`, its own session, stdin `/dev/null`, output appended to `<state>/hook.log`, which is emptied when it is over 1 MiB) and exits 0 without printing anything. The agent never waits on it, and a failure never reaches the agent: Codex shows "Hook failed" for a non-zero exit and turns plain stdout into model context.
- The worker takes the ops lock first. `start` and `reopen` hold it until the task is saved, and Claude's hook can fire before that; waiting on the lock means the id is never dropped as an unknown task, and nothing deadlocks, since `start` never waits on the hook.
- It stores `session_id` and `transcript_path` on the task, unless the task is unknown (finished meanwhile, or a start that failed), the agent or pane differ, the payload has no `transcript_path`, its `cwd` is not the task's primary dir, or the id does not match `^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$` (it ends up on command lines, so it must not read as an option or hold shell syntax). The last two rule out Codex's background memories session, which fires the same hook with the task's env, `cwd` `~/.codex/memories` and `transcript_path: null` (verified on 0.167.0).
- About 1 s later, on herdr ≥ 0.9.2 (`herdr --version`), it registers `env <abs multiroot> hook relaunch <task-id>` with `report-agent` as above, `--state idle`, `--agent-session-id <id>`, once the adapter confirms it can resume the session. Only an apostrophe or control character in both the stable copy's path and multiroot's own breaks herdr's argv rules; that is logged and not registered, and reopen still works. The worker logs `registered <task> <pane> seq=<n>` or `<agent>: resume not registered: <reason>`, one line per entry: payload values are quoted, and an entry that is not valid UTF-8 or has a character `strconv.IsPrint` rejects (control, format such as U+202E, line separators) is escaped whole, so a payload cannot forge lines or reach a terminal. The foreground passes values as `--flag=value` words, so a value starting with `-` is never read as a flag. On herdr 0.9.1 it only stores the id.

**Relaunch.** `multiroot hook relaunch [--fresh] <task-id>` loads the task and its workspace (no herdr call), picks the command as reopen does (the adapter's resume command when a session is stored, its transcript exists, the adapter can resume and `--fresh` is not given, else its start command), writes the agent's launch files, and execs the agent in the primary dir with `MULTIROOT_TASK_ID`, the workspace env and the adapter's env set over its own environment (each variable once; the task's `PATH`, if any, is used to find the agent). Start, reopen and herdr's resume after a restart all run it, so the workspace env never lands in herdr's session file or in shell history, and herdr's 64-word and 8 KiB limits no longer depend on the env or the number of repos. Errors (task finished, workspace file or notes file gone, worktree gone) name the task and nothing is run; when reopen typed the command, the pane is left at its shell. Warnings go to `hook.log`, since after a herdr restart nothing shows them.

**A session without a transcript.** Claude reports a session id when it opens but writes the transcript only with the first message, and deletes old transcripts (`cleanupPeriodDays`, 30 days by default); `--resume` of such a session exits with "No conversation found", and every reopen or relaunch would repeat it. So a stored session whose transcript path does not exist starts a new agent, with a warning naming the session (verified in the smoke, 2026-11-15, on a task that never got a message). Only a missing file counts: any other error reading it leaves the resume to the agent. Tasks stored without a path resume as before.

**Claude Code:** the hook comes from an extra settings layer, `claude --settings <state>/claude-hooks.json …`, with one `SessionStart` hook and no matcher. multiroot writes the file (mode 0600) at start and at every relaunch, and rewrites it when the binary path changes. Hooks passed through `--settings` were verified to fire per launch without touching `~/.claude`. Resume: `claude --settings … [--append-system-prompt-file <notes>] --resume <id> --add-dir …`. To land after herdr's own integration (both hooks fire on `SessionStart`, order undefined), the registration waits ~1 s. With the integration installed (v11, 2026-11-16) the ordering held; the delay stays, as it costs nothing.

**Codex:** Codex takes hooks only from its config, and asks the user to review a hook it has not trusted. A `-c` override is config too, so herdr-multiroot passes the hook and its trust record in one `-c`, leaving `~/.codex` alone:

```
-c 'hooks={SessionStart=[{hooks=[{type="command",command="<multiroot> hook codex-session"}]}],state={"/<session-flags>/config.toml:session_start:0:0"={trusted_hash="sha256:<H>"}}}'
```

H is the sha256 of the compact JSON, keys sorted and no HTML escaping, of `{"event_name":"session_start","hooks":[{"async":false,"command":…,"timeout":600,"type":"command"}]}`, as Codex computes it (reproduced against the fixtures in Codex's `core/tests/suite/hooks.rs`). The key and hash are internals of Codex, so the hook is passed only when `codex --version` is 0.167 or newer (major above 0, or minor at least 167; a suffix on the patch is ignored), checked once per process; an older or unreadable version starts without it, with a warning, and reopens fresh. Newer releases get the hook by default, since an exact match turned resume off with every Codex upgrade; a release that changed the key or hash shows the hook for review on every launch, which the smoke of a new release catches. The `codex-rs/hooks` crate, which holds both, is unchanged from 0.167.1 to 0.169.0 apart from a fixture tool.

- Verified on 0.167.0 and 0.167.1 through multiroot: no review prompt, the stored id is the rollout's id, the hook adds nothing to the conversation, `/clear` stores the new id, a failing hook does not block the turn, and `~/.codex/config.toml` is unchanged (sha256 before and after). On 0.167.1 the hook fires at session start, before the first turn. On 0.169.0 (smoke, 2026-11-14) Codex queues it when the session opens and runs it at the start of the next turn (`core/src/session/turn.rs`): a resumed session registers only once the user sends a message, even one the usage limit then rejects. With `-c` options 0.169 and newer run without the shared background server and say so; the session then cannot be connected to from the Codex mobile app, which says it is already connected to another device. Checked on 0.172.0 (2026-11-29): the hook still runs at the start of the next turn and needs no review.
- herdr's Codex integration adds a hook in `~/.codex/hooks.json`. Codex merges multiroot's `-c hooks=…` (with its `state`) with the user's hooks and `[hooks.state]` rather than replacing them (`/hooks`: SessionStart installed 2). Until the user trusts the integration's hook, every start and reopen stops at "Hooks need review" (herdr: `blocked`), as plain `codex` does; once it is trusted in plain `codex`, a multiroot task shows no prompt and both hooks run (verified 2026-11-29). multiroot does not write that trust itself, since it would mean editing `~/.codex`. Codex runs hooks with `$SHELL -lc`; a login shell that prints something on startup would reach the model as context.
- Resume: `codex resume <id> -C <primary> --add-dir … -c <hook>`, without `developer_instructions`. Codex keeps the developer message of the session it resumes, so the notes persist; notes edited later reach only a fresh agent. Verified after a herdr restart: the conversation, the extra dirs and the notes came back in the task's pane.

## Opening a workspace

If the stored herdr `workspace_id` still exists with the workspace's name as its label, focus it. Otherwise `herdr workspace create --cwd <primary_repo> --label <name> --env K=V…`, rename its first tab to `home` (`herdr tab rename <tab_id> home`), store the id and the home tab's id. If the rename or storing the id fails, the new workspace is closed again, so a retry does not leave a second one behind.

## Finishing a task

Finish works from the task's state (worktree paths, branch, bases), so a repo dropped from the workspace file does not block it. Nor does a repo whose checkout is gone along with the task's worktree: finish forgets that worktree and names the branch to delete there by hand, and `$task` shows the repo as `gone`.

1. For each worktree (if isolated), before anything changes: uncommitted files from `git status --porcelain=v1 -z --untracked-files=all` outside the `copy` entries, the files git ignores outside the `copy` entries (`git ls-files --others --ignored --exclude-standard`; listed as `(ignored)`), plus the files under the `copy` entries (`git ls-files --others`, ignored ones included, since copies such as `.env` are usually ignored) that differ from the copy in the repo's checkout from the workspace file; and commits reachable only from the worktree's HEAD (`git rev-list HEAD --not --branches --tags --remotes`, as after commits on a detached HEAD). Any of these → refuse without `--force`, listing up to 10 files per repo. With `--force`, first save them (all but the ignored files, below), as Worktrunk's `wt remove --force` does: a commit on top of HEAD holding the work tree (a temporary index: tracked changes, untracked files, and the changed copies, ignored or not) at `refs/multiroot-backup/<ws>/<task>/<UTC time>`, or HEAD itself when only commits are at stake; finish names each ref, and `multiroot backups` lists them later. The ignored files outside `copy` are not saved, since they are the likeliest to hold secrets and a hidden ref in the repo's object store is no place for them; they go with the worktree, and finish says `deleted N ignored files in <repo>'s worktree (not backed up)`. The refusal says so too. No y/N prompt. Also before anything changes: each branch's commit and its commits beyond the base (`git rev-list --count <base>..refs/heads/<branch>`, so a same-named tag cannot stand in); a base that no longer resolves keeps the branch (`its base is unknown`).
2. Close the tab if open (`herdr tab close`), unless finish runs inside it: herdr ends a tab's panes with it, and a popup with the tab it was opened from, so that would kill finish halfway. The caller's tab is the popup's `HERDR_PLUGIN_CONTEXT_JSON` → `tab_id`, else the tab of `HERDR_PANE_ID` (`herdr pane list`). Then finish skips this step, and the caller closes the tab after step 4: `multiroot finish` once it has printed its notes, the popup when a key dismisses them.
3. Remove the worktrees (`git worktree remove --force`, after the check above; a worktree whose directory is gone is pruned). Git runs in the repo's common git dir, so worktrees of a bare repo or a separate git dir work too. Delete the branch only if it had no commits beyond the base, with `git update-ref -d refs/heads/<branch> <commit from step 1>` so a branch that moved meanwhile is kept (that repo fails and finish can run again); otherwise keep it and say `kept branch … in <repo> (N commits)`. `--force` never deletes a branch with commits. Every repo is tried; if one fails, the errors are reported and the task stays so finish can run again.
4. Remove the task from state.

Because the first start closes the `home` tab, the last task's tab is usually the workspace's only one, and herdr removes a workspace when its last tab closes (verified on herdr 0.9.5: `workspace list` is then empty). The stored workspace id no longer matches a listed workspace, so the next `open`, `start` or `reopen` creates the workspace again, with a new `home` tab. The caller's tab is still closed last, after step 4, so finish completes before the workspace goes.

## Reopening a task

A task whose tab is gone shows as `closed`. A task whose tab exists but has no agent (the user quit it, or herdr restarted without a registered resume) shows as `stopped`. `Manager.Reopen`, used by `multiroot reopen` and by `Enter`/`R` in the popup, runs under the ops lock and decides from the live status, not from what the popup showed:

- Refusals, before anything changes: an unknown task; a workspace file that is gone (its env and notes are needed); an isolated task with a missing worktree dir (`finish it`); a stopped task whose root pane is gone while its tab exists (`close the tab or finish the task`). The notes file must exist, as at start.
- The command: `<abs multiroot> hook relaunch [--fresh] <id>` (see "Relaunch"), which runs the adapter's resume command when a session id is stored, its transcript exists and the adapter can resume (Codex only on 0.167 or newer), else its start command, with a warning when the transcript is gone. Reopen makes the same choice up front, for its result and the tab's env. `--fresh`/`R` always start, and keep the stored id until the new session's hook replaces it. Setup commands are not run again. The full text reopen will type (with `cd <primary>` for a stopped task) is checked for control characters before anything changes (see "Typed text").
- **closed:** open the herdr workspace if needed (as `open`, without focus), create a tab labelled with the task in its primary dir with `MULTIROOT_TASK_ID`, the workspace env and the adapter's env, run the command there, then save the new tab and pane ids. If the run or the save fails, the new tab is closed and the task stays as it was, so reopen can run again; a herdr workspace that had to be created stays, with its id saved (as `start`). A resumed task is then registered for its new pane (`RegisterResume`), since Codex 0.169 runs its hook only with the next message; herdr before 0.9.2 is skipped silently, any other failure is a warning that the agent will not come back after a herdr restart until it reports its session.
- **stopped:** type `cd <primary> && <abs multiroot> hook relaunch [--fresh] <id>` into the root pane: its shell may be elsewhere, and after a herdr restart it no longer has the tab's env, which relaunch adds. Stored state does not change. Run from inside that pane, the command waits in the shell's input until `multiroot reopen` exits (verified by itest).
- **an agent is running** (any other status): focus only.
- Then focus the workspace and the tab, unless `--no-focus`. A focus failure after a relaunch is a warning.
- The popup reopens and starts without focus and focuses the task (`FocusTask`) as it closes: at once when there is nothing to read, else when the key that dismisses the report is pressed. herdr hides a popup when another tab gets focus and then refuses to open a new one, so focusing first left the report unseen and the popup stuck. A start whose focus fails says so before closing; a reopen just closes.

## Reconciliation

Whenever the UI opens and on every refresh: load `herdr workspace list`, `herdr tab list --workspace <id>` for multiroot workspaces, and `herdr agent list`.

- Stored workspace id missing → workspace is not open.
- Stored tab id missing → task is `closed`.
- Tab present, no agent in its pane → task is `stopped`, unless the tab's rolled-up `agent_status` is `blocked`, `done` or `working` (an agent in a split pane), which is shown instead.
- Tab present with an agent in its root pane → status = that agent's status, or the tab's rolled-up `agent_status` when it is more urgent (an agent in a split pane is blocked or working).
- `finish` closes the whole tab, so it refuses without `--force` when the root agent or the tab's rolled-up status is `working` or `blocked`, whatever the shown status is (`done` ranks above `working` for attention, so it can hide a working split pane).
- herdr workspaces or tabs not created by herdr-multiroot are ignored.

## Agent statuses

herdr-multiroot shows herdr's statuses as they are: `blocked` (needs input or approval), `working`, `done` (finished, not yet seen), `idle`, `unknown`, plus herdr-multiroot's own `stopped` and `closed`. Sort order in the UI: `blocked`, `done`, `working`, `idle`, `unknown`, `stopped`, `closed`.

herdr detects Claude Code and Codex, and their status, from the screen without any integration installed (verified). herdr's optional integrations (`herdr integration install claude|codex`) report only the session id, not the status (see "Resume after a herdr restart"), so they change nothing herdr-multiroot shows; it neither needs nor installs them, and works with them installed.

## Sidebar tokens

herdr's own `branch` and `git_status` on a workspace row come from the workspace's cwd, the primary repo only. herdr-multiroot reports display-only tokens (source `multiroot`) that the user places in their herdr config; it never edits that config. [configuration.md](configuration.md#herdr-sidebar) shows the rows:

- `$repos` on every herdr workspace that belongs to a multiroot workspace: each repo in workspace order as `<name> <branch>`, joined with ` · `, e.g. `api main · web feat/login`. A detached HEAD shows its short id, a branch without commits its name, a missing or non-git repo `<name> ?`. It shows no uncommitted changes, like herdr's own `branch`: on a main checkout they are mostly local config and build output, and reading them takes a `git status` per repo on every refresh.
- `$task` on the root pane of every isolated task: per repo with something, `+N` commits on the task branch beyond its base (`+?` when the base no longer resolves), `*` for what finish would call uncommitted (changed files, edited copies, commits not on any branch), or `gone` for a missing worktree, e.g. `api +2* · web +1`. A repo with nothing is left out; with nothing at all the token is cleared and herdr hides the row. Shared-checkout tasks get no token.

Both fit herdr's 80 characters: the longest branch is shortened from the left (`…` + its tail, down to 8 characters), then only the names (with `$task`'s `*`) are kept, then the text is cut with `…`.

`multiroot plugin sidebar` refreshes the tokens. It reads the workspace files, the state (without the lock: it changes nothing) and git, matches herdr workspaces by stored id and label as `open` does, and skips a workspace that is not open and a task whose pane is gone. Run by an event hook it refreshes only the event's workspace (`HERDR_WORKSPACE_ID`); run by the startup hook or by hand, every open workspace. Every report of one run carries the same `--seq`, the Unix time in ms when it started, so herdr ignores an older, slower run that finishes later. A failure for one workspace or task does not stop the others; the command then exits 1 and herdr's plugin log has the error.

It runs:

- from the plugin's `[[startup]]` hook, because herdr forgets tokens when its server restarts;
- from `[[events]]` hooks on `pane.agent_status_changed` (an agent finishing a turn has usually committed or edited) and `workspace.focused`;
- at the end of `open`, `start` and `finish` (CLI and popup), for their workspace, after the state lock is released, with a 5 s limit; a failure there is ignored, the command already succeeded.

There is no periodic refresh and no background process. herdr refreshes its own `branch` live (a branch switch shows within ~0.8 s, measured on 0.9.1 and 0.9.5), but it cannot refresh a plugin's tokens; a refresher of our own would mean a long-lived process polling git. Agents make most of the changes these tokens show, and an agent that edits, commits or switches branches changes its status when it finishes its turn, which runs the hook. Changes made by hand in a plain shell show up at the next trigger.

All git calls run with `--no-optional-locks`: `git status` would otherwise lock and rewrite the index to refresh its cached file info, and an agent's `git add` or `git commit` in that repo at the same moment would fail on `index.lock`.

## UI (popup pane)

One screen with a tree, not separate screens (`internal/ui/tree.go`):

```
shop  (2 repos)                    ● blocked
  ├ fix-auth   claude  isolated    ● blocked
  └ add-cache  codex               ○ idle
infra (3 repos)                    · not open
```

The agent name is bold, and coloured for the built-in agents with ANSI 16 colours (`agentStyle`), so any terminal theme maps them to readable ones. It is styled after the row is cut and padded, since both count runes, and a name the cut went through stays plain; the cursor is marked by `>`, not a background, so the style never fights a highlight. Bubble Tea downsamples the colours to the terminal's profile and drops them under `NO_COLOR`. The model styles only when `RunTree` turns it on, so tests compare plain text.

Workspaces are sorted by name (a workspace whose file is gone but that still has tasks shows as `! missing`), tasks most urgent first as in `multiroot ls`. A workspace row shows `· not open`, `○ open` (no tasks) or its most urgent task status. The row of the herdr workspace the popup was opened from (`HERDR_PLUGIN_CONTEXT_JSON` → `workspace_id`) is selected first. Statuses reload every 2 s (`Manager.Overview`); a failed reload keeps the rows and shows the error; the selection follows its row when rows move.

Details of the selected row sit beside the tree when the popup is at least 100 columns wide, below it otherwise (the tree then takes the lines its rows need, up to half): for a workspace, its repos with path, branch, `*` for uncommitted changes or `missing` (`task.RepoStates`, read when the row is selected, not polled); for a task, agent, isolation, status, branch, dirs and the last lines of its root pane (`herdr pane read <pane> --lines 20`), read every second for the selected task only. A closed task shows `tab closed — Enter to reopen · R fresh · F to finish`, a stopped one `agent stopped — Enter to reopen · R fresh` above its pane preview. Everything fits the popup: the tree and the forms scroll with `↑/↓ more` markers.

The footer lists the keys that work on the selected row (workspace, live task, closed or stopped task, workspace whose file is gone, no workspaces), dropping keys from its end on a narrow popup before `? help · q quit` is cut. `F` and `R` on a workspace row show a notice (select one of its tasks, or it has none) and never act on all of its tasks.

Keys:

- `Enter` — workspace: open/focus it (`multiroot open`); task: `Manager.Reopen` (see "Reopening a task"), which focuses a running task and brings back a closed or stopped one, so a row shown as running whose agent has exited meanwhile is reopened rather than focused on a bare shell. While it runs the popup shows `Reopening <task>…`; success focuses the task and closes the popup, warnings are shown until a key (which focuses the task and closes it), an error is shown and the popup stays.
- `R` — task: reopen with a fresh agent (`Fresh`).
- `s` — the start form with the row's workspace chosen and the cursor on the task name; Esc goes back to the tree; a started task closes the popup.
- `n` — new workspace (form: name, repos with path completion, default agent with ctrl+g, isolate with ctrl+t); the first repo is pre-filled from the focused pane's git root. The start form also keeps its `+ New workspace…` / `+ Import .code-workspace…` entries.
- `i` — import from `.code-workspace`: parse `folders[].path` (resolve relative to the file) and `folders[].name`; preview; save.
- `e` — edit workspace in the same form, keeping what it does not show (`notes`, `env`, per-repo `name`, `copy`, `setup`). The name changes only while the workspace has no tasks; a rename moves the file, then the state entry, then relabels an open herdr workspace (`herdr workspace rename`), undoing the earlier steps when a later one fails so the stored id keeps matching (`Manager.UpdateWorkspace`).
- `d` — delete workspace after `y/N`; refused while it has tasks, as `ws rm` (`Manager.RemoveWorkspace`, which `ws rm` uses too). An open herdr workspace stays open; its `$repos` token is cleared.
- `F` — finish task after `y/N` (see "Finishing a task"). When finish refuses (agent busy, uncommitted work) the reasons are shown with `Force: back up work, delete ignored files, finish? y/N`; the notes (kept branches, backup refs) are shown until a key. A task finished from the popup opened in its own tab ends with `Press any key to close its tab and this popup.`; the key closes the tab (`herdr tab close`), and the popup with it; if the close fails, the error is shown and the next key tries again.
- `?` — help; `q`/`Esc` — close the popup (agents keep running); `ctrl+c` closes it from any screen except while a start, reopen, finish, workspace save or delete is running; on the notes of a task finished from its own tab it closes that tab, as any key does.

Every herdr and git call of the tree, the details, the actions and saving a form runs in a `tea.Cmd` with a timeout. The workspace form's checks when a repo is added (local `git rev-parse`, 2 s) run in place. Not built: `/` filter.

## herdr integration

Plugin manifest (`herdr-plugin.toml`):

```toml
id = "multiroot"
name = "multiroot"
version = "0.1.0"
min_herdr_version = "0.9.1"
platforms = ["linux", "macos"]

[[build]]
command = ["sh", "scripts/build.sh"]

[[actions]]
id = "open"
title = "multiroot: workspaces"
contexts = ["workspace"]
command = ["bin/multiroot", "plugin", "open-ui"]   # runs `$HERDR_BIN_PATH plugin pane open --plugin $HERDR_PLUGIN_ID --entrypoint ui`

[[panes]]
id = "ui"
title = "multiroot"
placement = "popup"
width = "90%"
height = "90%"
command = ["bin/multiroot"]

[[startup]]
command = ["bin/multiroot", "plugin", "sidebar"]

[[events]]
on = "pane.agent_status_changed"
command = ["bin/multiroot", "plugin", "sidebar"]

[[events]]
on = "workspace.focused"
command = ["bin/multiroot", "plugin", "sidebar"]
```

Build: `[[build]]` takes `command` (argv) and optional `platforms`; it runs on `herdr plugin install` from GitHub and on `herdr plugin update` (herdr 0.9.4 and newer) when the stored ref resolves to a different commit, in the fetched checkout; `update` returns early ("already up to date") when the commit is unchanged. It never runs on `herdr plugin link`, and gets no herdr env and no stdin. `scripts/build.sh` (POSIX `sh`) reads `version` from the manifest and maps `uname -s`/`uname -m` to `linux|darwin` and `amd64|arm64` (`x86_64` and `aarch64` included). On a supported platform with `curl` or a non-BusyBox `wget`, it fetches `COMMIT` from the GitHub release `v<version>`. Only when that equals `git rev-parse HEAD` does it download `multiroot_<os>_<arch>` and `SHA256SUMS` into a temp dir, check the binary with `sha256sum` or `shasum -a 256`, and move it to `bin/multiroot` (0755) once it matches. Every download is HTTPS only and has timeouts, so a stalled download fails instead of hanging the install. Matching on the commit rather than the version keeps an install from `main` between releases, which still carries the last release's version, from getting that release's binary instead of its own code.

- A checksum mismatch, no line for the asset in `SHA256SUMS`, or neither checksum tool fails the install, leaves no `bin/multiroot` and does not fall back to `go build`: a bad checksum is a signal, not a hiccup.
- A missing release, a different `COMMIT`, a failed or timed-out download, neither `curl` nor `wget`, only BusyBox's `wget`, or an unsupported platform falls back to `go build -o bin/multiroot ./cmd/multiroot` (Go 1.27; the `toolchain` line fetches go1.27.4), saying why on stderr.
- With no Go either, it fails with a message that a plain install needs Go 1.27 and that `herdr plugin install pvlltvk/herdr-multiroot --ref v<version>` gets a prebuilt binary.

For local development (`plugin link`) the developer runs `make build`.

Installs and upgrades: `herdr plugin install owner/repo [--ref REF]` fetches the default branch's HEAD or REF. `herdr plugin update` exists from herdr 0.9.4 and re-fetches the stored ref, so a `--ref v0.1.1` install stays on v0.1.1; 0.9.1 has no `update`. Upgrading a pinned install means installing again with the new tag. herdr 0.9.5 installs each version in a new directory (`…/github-installations/<pid>-<n>/checkout`, so `plugin_root` changes) and removes the old one: at once when no server runs, otherwise at the server's next start (verified 2026-12-01 in a throwaway HOME), which is when it resumes the panes too. Startup, event and action processes get `HERDR_PLUGIN_ID` and `HERDR_PLUGIN_ROOT`. Tasks therefore record the stable copy (see "Storage"), which survives the removal; `TestUpgradeKeepsRunningTasks` restarts herdr with the old install removed and nothing from the new one run yet. Tasks started under 0.1.0 recorded the install's own `bin/multiroot` and need one reopen ([install.md](install.md#upgrading-from-010)). herdr refuses to replace a linked plugin with a GitHub install (`herdr plugin unlink multiroot` first), and `herdr plugin uninstall` keeps the plugin's config and state dirs.

Keybinding: plugins cannot declare keys (a `[[keys.command]]` in the manifest is ignored); the [README](../README.md#install) tells the user to add to `~/.config/herdr/config.toml` (verified: key → action → popup opens):

```toml
[[keys.command]]
key = "prefix+m"
type = "plugin_action"
command = "multiroot.open"
description = "multiroot workspaces"
```

Facts the implementation relies on (verified on herdr 0.9.5):

- Actions run without a TTY; all UI must run in a pane. Popup panes get a real TTY.
- Plugin processes (actions and popup panes) get `HERDR_PLUGIN_CONTEXT_JSON` with `workspace_id`, `tab_id`, `focused_pane_id` and `focused_pane_cwd` (the pane's exact directory); there is no `HERDR_ACTIVE_PANE_CWD`. A popup's own cwd is the plugin root (verified on 0.9.5).
- Plugin commands receive `HERDR_BIN_PATH`, `HERDR_SESSION`, `HERDR_SOCKET_PATH`, `HERDR_PLUGIN_CONTEXT_JSON` (workspace/tab/pane ids and cwd) and, for actions, `HERDR_WORKSPACE_ID` / `HERDR_TAB_ID` / `HERDR_PANE_ID`. Calls through `HERDR_BIN_PATH` reach the right session.
- Only one popup can be open; opening another returns `ui_busy`.
- `workspace create` / `tab create` accept `--cwd`, `--label`, `--env`, `--no-focus` and return the new ids as JSON.
- Workspace status rolls up from its tabs (`blocked` wins over `idle`); every tab has its own `agent_status`.
- After a herdr restart, workspaces, tabs, labels, ids and cwd are restored; processes are not; env vars are not; a pane with a registered resume command relaunches it. Ids of workspaces closed before the restart are handed out again; tab numbers within a surviving workspace keep counting up.
- Linked plugins are global to the user (all herdr sessions).
- A newly started agent appears in `agent list` only after a moment; poll briefly instead of treating "no agent yet" as an error.
- On herdr 0.9.1 all commands above work (`workspace`/`tab` create, rename, list, focus, close; `pane run`/`read`; `agent list`; plugin link, action invoke, popup pane open) except a resume argv in `report-agent-session`.
- For isolated tests, run herdr with `XDG_CONFIG_HOME`/`XDG_STATE_HOME` pointing to a short temp dir: config, plugins, state and socket all move there.
- Sidebar tokens: `herdr workspace report-metadata <id> --source <src> [--seq N] --token k=v | --clear-token k` and the same for `pane`; the id must come before the flags. Values over 80 characters are cut without an error. `herdr api snapshot` shows them as `workspaces[].tokens` and `panes[].tokens`. Tokens are gone after a server restart. herdr 0.9.1 has both commands.
- Hooks: `[[startup]]` runs once after the server restored the session, also after a restart (not on `plugin link`). `[[events]]` hooks get `HERDR_PLUGIN_EVENT` (the event name), `HERDR_PLUGIN_EVENT_JSON` (`{"event":"workspace_focused","data":{...}}`) and `HERDR_WORKSPACE_ID`/`HERDR_TAB_ID`/`HERDR_PANE_ID` of the event; the startup hook gets `HERDR_PLUGIN_EVENT=startup` and the ids of the focused workspace. `workspace.focused` hooks ran for every explicit `workspace focus` a few hundred ms apart, but none for two focus changes made right after `multiroot open` (cause not known; the next hook catches up). An unknown event name links with a warning. Each run is listed by `herdr plugin log list --plugin multiroot`. Same on herdr 0.9.1.
- herdr ≥ 0.9.5 has its own `herdr worktree create|open|list|remove`. It creates one herdr workspace per worktree of a single repo, which does not fit herdr-multiroot's model (one workspace for a group of repos, one tab per task), so herdr-multiroot keeps its own `git worktree` calls.

### Releases

A release is a tag `v<version>` on `main`, built and published by `.github/workflows/release.yml`. Its assets are an interface: every released tag's `build.sh` depends on them, so they never change.

- `multiroot_<os>_<arch>` for `linux|darwin` × `amd64|arm64`: raw binaries, built with `CGO_ENABLED=0 go build -trimpath`;
- `SHA256SUMS`, in `sha256sum` format, one line per binary;
- `COMMIT`, the 40-hex SHA of the tagged commit (a trailing newline is allowed);
- the tag format `v<version>`.

The workflow refuses to build unless the tag equals `v` + the manifest `version` + `version` in `cmd/multiroot/root.go`, the tagged commit is on `main`, `CHANGELOG.md` has a section for that version, and unit tests and govulncheck pass. It publishes the release with that CHANGELOG section as its notes; only the publishing job can write to the repo. A smoke job then installs the tag with `herdr plugin install pvlltvk/herdr-multiroot --ref <tag> -y` on a clean HOME and XDG dirs, without Go, and checks that `bin/multiroot --version` prints the version: on ubuntu with herdr 0.9.1 and 0.9.5, and on macOS with 0.9.5.

Cutting a release: a pull request that bumps `version` in `herdr-plugin.toml` and `cmd/multiroot/root.go` (a unit test keeps the two equal) and adds the version's section to `CHANGELOG.md`; once it is on `main`, push the tag `v<version>`.

## Agent adapters

Everything agent-specific is behind an interface; the core knows nothing about particular agents.

```go
type Spec struct {
    TaskID    string
    Dirs      []string // primary first
    Notes     string   // the notes file, "" without notes
    NotesText string   // its content, for agents that take the text
    Self      string   // the multiroot binary the session hook runs
    StateDir  string   // where launch files go
}

type Launch struct {
    Argv     []string
    Env      []string
    Files    map[string][]byte // written by the manager before the launch (Claude's hooks file)
    Warnings []string          // shown to the user (Codex: older than 0.167, no hook)
    SessionID string           // the session the launcher chose (omp); "" when the agent picks its own
}

type Adapter interface {
    Name() string
    // A new session, with the session hook when the adapter can resume.
    Start(s Spec) (Launch, error)
    // The session's resume command; ok=false if unsupported.
    Resume(sessionID string, s Spec) (Launch, bool)
}
```

| | Claude Code | Codex CLI |
| --- | --- | --- |
| Start | `claude --settings <hooks.json> [--append-system-prompt-file <notes>] --add-dir <dir>…` | `codex [-c developer_instructions=<notes as TOML string>] [-c <hook>] --add-dir <dir>…`, in the primary dir |
| Extra repos | `--add-dir` (verified) | `--add-dir` (verified, codex-cli 0.166 and 0.167) |
| Workspace notes | `--append-system-prompt-file <notes>` | `-c developer_instructions="…"` (verified with `codex debug prompt-input`: a separate developer message; the global `AGENTS.md` still loads). It replaces a `developer_instructions` the user set in `~/.codex/config.toml`; if one is set, herdr-multiroot prepends it to the notes |
| Session id | from the `SessionStart` hook payload | from the `SessionStart` hook payload, on 0.167 or newer (see "Resume") |
| Resume | `claude --settings … --resume <id> --add-dir <dir>…` (verified after a herdr restart) | `codex resume <id> -C <primary> --add-dir <dir>… -c <hook>` (verified after a herdr restart) |
| Env | `CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1` so repo `CLAUDE.md` files of extra dirs load | — |

Notes are passed at launch and never written into a repository.

**omp** (oh-my-pi 19.7.0, verified): `omp -e <state>/omp-hook.ts [--append-system-prompt <notes text>] --session-id <uuid> --add-dir <dir>…`, in the primary dir. `--session-id <lowercase uuid>` starts a session under that id or reopens it from any directory, restoring its recorded cwd and extra dirs; it exists since 19.4.2 and older versions exit 2, and `-e <file>` (an extension for this run only) was verified from 19.5.1, so `omp --version` (`omp/X.Y.Z`, a pre-release suffix ignored) is checked once per process, retried once, and a version below 19.5.1 or an unreadable one starts without `--session-id` and `-e`, with a warning, and cannot resume. `--append-system-prompt` takes literal text, so the notes are passed as text (a path would be taken as text) and, since omp does not keep them on resume, again on every resume. omp has no session hook, so `Launch.SessionID` is the uuid the adapter chose, and `Relaunch`, which builds the real command in the pane, stores it as the task's `agent_session_id` (and clears the transcript path) before running it, so a task closed before omp reports can still be resumed. `Relaunch` does not register the resume command with herdr: **verified, herdr drops a registration made while the pane has no omp in it, as soon as it detects the omp process, and keeps one made after omp runs.** The registration therefore comes from the extension, a TypeScript file the adapter writes (mode 0600, `<state>/omp-hook.ts`, one file for all tasks, as its only variable is the binary path) and passes with `-e`; it loads for that run only. The extension holds no logic: on `session_start` and `session_switch` (idle), `agent_start` (working), `agent_end` (idle, unless `willContinue`), `tool_approval_requested` (blocked) and `tool_approval_resolved` (working again, or idle) it spawns `<self> hook omp <state> <session id>` (argv array, no shell, stdio ignored, errors swallowed), one after the other since the binary numbers reports by the clock, and only when `HERDR_PANE_ID` is set and the session has a UI. `hook omp` takes the task from `MULTIROOT_TASK_ID` and the pane from `HERDR_PANE_ID`, ignores the report when either differs from the task's, stores the session id on the task when it changed (a `/new` in omp), and reports state, session and, on herdr 0.9.2 or newer, `env <self> hook relaunch <task>` with source `multiroot` through the same code as `RegisterResume` (herdr 0.9.1 gets the state alone). Only `idle` reports are logged, success or failure, so a failing registration shows once per turn. A reopen of a resumed omp task does not register before it runs, for the reason above. `herdr integration install omp` adds an extension that reports as source `herdr:omp` and takes the pane first: multiroot's registration is then refused (`resume_not_accepted`) and herdr resumes with plain `omp --resume`. The extension is not exercised by the tests, which run `hook omp` from a fake omp; the extension's TypeScript itself is checked only by running a real omp by hand. Nothing is written to omp's config; `OMP_SKIP_SETUP` is not set, so a first-ever omp launch shows its setup wizard.

Custom adapters without code: `[[agents]]` in `config.toml` with `name`, `cmd` (argv), `add_dir_flag` (empty = only the primary dir is visible; herdr-multiroot warns), `env`, optional `resume` (argv template with `{session_id}`). Status for a custom agent comes from herdr, so it is `unknown` unless herdr recognizes that agent.

## CLI

The same binary is the CLI. Outside herdr it uses `herdr` from `PATH` (default session).

- `multiroot` — the tree of workspaces and tasks (used by the popup pane).
- `multiroot ws list | add <name> <paths...> | import <file.code-workspace> [--name] | rm <name>`
- `multiroot open <workspace>`
- `multiroot start <workspace> <task> [--isolate|--no-isolate] [--agent <name>] [--base <ref>] [--no-focus]`
- `multiroot ls [--json]` — tasks with status; the table has an `ISOLATED` column, the JSON `isolated` and `branch`.
- `multiroot finish <workspace> <task> [--force]`
- `multiroot backups [<workspace>] [--json]` — read-only: `git for-each-ref refs/multiroot-backup/` in each repo of the workspace (or of every workspace), newest first. The files are `git diff-tree` of the ref against its parent; a ref whose commit is not multiroot's snapshot (subject `multiroot: work left in …`) is HEAD itself, kept for its commits, and shows `commits only`. A repo that is missing or not a git repo is a warning on stderr, not a failure; a ref that does not parse as `<ws>/<task>/<time>` is listed with `-` for task and time.
- `multiroot reopen <workspace> <task> [--fresh] [--no-focus]` — see "Reopening a task"; prints whether it resumed, started a new agent or only focused.
- `multiroot plugin open-ui` — internal, used by the plugin action.
- `multiroot plugin sidebar` — internal, used by the plugin's hooks: refreshes the sidebar tokens (see "Sidebar tokens").
- `multiroot hook claude-session`, `multiroot hook codex-session` — internal, the agents' `SessionStart` hooks; `multiroot hook worker` — internal, the detached worker that stores the session id and registers the resume command; `multiroot hook relaunch [--fresh] <task-id>` — internal, runs the task's agent in the current pane (see "Resume after a herdr restart").

## Project layout

- `cmd/multiroot/` — entry point (cobra or standard `flag`).
- `internal/workspace/` — model, TOML load/save, `.code-workspace` import.
- `internal/task/` — model, `state.json` store with locking, lifecycle (start, finish, reopen, reconcile).
- `internal/adapter/` — interface, `claude`, `codex`, `omp`, custom adapters from config.
- `internal/herdr/` — typed wrapper over the herdr CLI (JSON in, structs out).
- `internal/gitx/` — git CLI wrapper: worktree add/remove/list, status, ahead counts.
- `internal/ui/` — Bubble Tea: tree, details, forms, styles.
- `herdr-plugin.toml` — plugin manifest.

## Quality requirements

- The UI never blocks: all herdr and git calls run in `tea.Cmd` with timeouts.
- Unit tests: `.code-workspace` parsing (comments, trailing commas, relative paths, `name`), slug and name validation, adapter command building (quoting, notes, env in resume argv), reconciliation against canned herdr JSON, worktree rollback logic with a fake git runner.
- Integration tests behind a build tag: real git repos in a temp dir and a fully isolated herdr server (`XDG_CONFIG_HOME`/`XDG_STATE_HOME` set to a short temp dir, `herdr server` in the background, `[update] version_check = false` and `manifest_check = false` in its config), removed afterwards. herdr (0.9.1 and 0.9.5) fetches agent-detection manifests at startup, and applying one resets per-pane detection without a log line. An agent that exits between herdr's last probe and the reset (a window of up to ~0.3 s) is then never seen to exit: the probe after the reset finds no agent and, with no previous one, reports no change, so the pane stays listed for good. That made the stopped-task itests flake on CI (2026-11-18; mechanism and repro 2026-11-29). `herdr pane release-agent` and `server reload-agent-manifests` reset detection the same way. Keep the socket path short — herdr fails if it exceeds `sun_path`. Pass `--env XDG_CONFIG_HOME=…` etc. to created workspaces so panes get the real values back.
- Clean `golangci-lint`.
- User docs: the README (what it is, requirements, the `--ref` install line and keybinding snippet, a quick start) and the pages under `docs/`: [install.md](install.md) (the build, upgrades, from source, `link`, uninstall), [usage.md](usage.md) (popup, tasks, CLI reference), [configuration.md](configuration.md) (example workspace, sidebar tokens), [agents.md](agents.md) (hooks, resume limits, optional herdr integrations) and [troubleshooting.md](troubleshooting.md).

## Open items (verify during implementation)

None.

Resolved (2026-11-16, 2026-11-29): ordering of herdr-multiroot's `SessionStart` hook vs herdr's Claude and Codex integrations — herdr keeps the integration's `agent_session` and multiroot's `agent_resume` (see "Resume after a herdr restart").

Resolved (2026-10-31): herdr 0.9.1 compatibility, the `plugin_action` key binding, Codex notes (`developer_instructions`), integration precedence, `[[build]]` fields — see the sections above.

Resolved (2026-11-11): Codex resume, through a `SessionStart` hook passed with `-c` together with its own trust record (verified on 0.167.0 and 0.167.1, see "Resume after a herdr restart"); the hook and `start` share the ops lock without deadlock (the worker waits for it); herdr relaunches a task with multiroot's registered argv after a restart (itest for Claude and Codex with fake agents, and by hand with real Codex).

## Out of MVP scope

- Pre-trusting worktree paths in Claude/Codex configs.
- Installing herdr integrations from herdr-multiroot.
- Built-in adapters beyond Claude Code and Codex (custom adapters in config only).
- Diff view, PR creation, Obsidian sync, Docker/Podman sandbox.
- Remote machines (`herdr --machine`).
- Several herdr sessions (`herdr --session <name>`): there is one `state.json` for all of them, and herdr ids such as `w1` repeat across sessions, so tasks of one session can be matched to another session's workspace and tab. Use multiroot from one herdr session until state is kept per session.

## Appendix: standalone option (not chosen)

The earlier alternative was a standalone TUI on top of tmux: own agents screen, `capture-pane` previews, status via agent hooks writing to a socket or state file, state recovery from `tmux list-sessions`. It was dropped because herdr already provides persistent sessions, status detection, rollups, switching and resume, which made up most of that work. The workspace model, multi-repo worktree logic and adapter launch commands above are independent of the host and would carry over.

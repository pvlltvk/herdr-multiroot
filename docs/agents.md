# Agents

herdr-multiroot runs [Claude Code](https://claude.com/claude-code) (`claude`)
the [Codex CLI](https://github.com/openai/codex) (`codex`) or
[omp](https://github.com/can1357/oh-my-pi) (`omp`), whichever is on `PATH` in
herdr's panes. This page covers how a task starts its agent, the
session hook that makes resume work, its limits, and herdr's optional agent
integrations. Starting, reopening and finishing tasks is in
[usage.md](usage.md#tasks).

## How a task starts its agent

The agent runs in the task's tab, in the primary repo (or its worktree), with
the other repos added through `--add-dir`. The tab has `MULTIROOT_TASK_ID` and
the workspace's `env` set. Nothing is written to `~/.claude` or `~/.codex`.

Claude Code is started as:

```sh
claude --settings <state>/claude-hooks.json \
  --append-system-prompt-file <notes> --add-dir <repo>...
```

`<state>` is multiroot's state directory
(`$XDG_STATE_HOME/herdr/plugins/multiroot`). `claude-hooks.json` is an extra
settings layer that holds only the session hook, so your own Claude settings
apply as usual. `CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1` is set, so
Claude also reads the `CLAUDE.md` files of the added repos. A resume adds
`--resume <session>`.

Codex is started as:

```sh
codex -c developer_instructions=… -c hooks=… --add-dir <repo>...
```

A `-c` value replaces the setting from your Codex config, so
`developer_instructions` holds your own `developer_instructions` from
`$CODEX_HOME/config.toml` (`~/.codex/config.toml` by default) followed by the
workspace notes. The `hooks` option adds the session hook and marks it
trusted, so Codex runs it without asking you to review it. A resume runs
`codex resume <session> -C <primary repo> --add-dir <repo>...` with the same
`hooks` option and without the notes.

A Codex task started by multiroot cannot be connected to from the Codex mobile
app, which says the session is already connected to another device.

omp is started as:

```sh
omp -e <state>/omp-hook.ts --append-system-prompt <notes text> --session-id <uuid> --add-dir <repo>...
```

multiroot picks the session id itself and stores it on the task. It needs omp
19.5.1 or newer; on an older omp (or when `omp --version` fails) the task
starts without `--session-id` and the extension, with a warning, and cannot be
resumed. A resume runs `omp -e <state>/omp-hook.ts --session-id <session>
--add-dir <repo>...`, with the notes text passed again: omp does not keep them
with the session, so notes edited later reach a resumed agent. The notes are
passed as text, not as a path. Your own omp settings apply as usual. The first
time omp ever runs on a machine it shows its setup wizard in the task's tab;
answer it once.

`-e` loads a small extension, written by multiroot for this launch (mode 0600,
in the state directory) and nothing in `~/.omp`. It forwards omp's events to
`multiroot hook omp <state> <session>`, which tells herdr whether the task is
`idle`, `working` or `blocked` (waiting for a tool approval), so omp tasks show
live status in the sidebar, and, on herdr 0.9.2 or newer, registers the relaunch
command for the session omp is in now, `/new` included. It does this from
inside omp because herdr drops a registration made before omp runs. Like the
other hooks it never stops the agent and logs problems to `hook.log`: one line
for each report of `idle`, which comes once per turn.

multiroot runs whatever `omp` is on `PATH`. A wrapper that sandboxes omp, so
that the extra repos are hidden or `--session-id` and `--add-dir` are rejected,
will not work.

The `notes` option is left out when the workspace has none. What `start`
types into the tab to run these is in
[usage.md](usage.md#what-start-types-into-the-shell), and the trust prompts
both agents show for new directories in
[usage.md](usage.md#trust-prompts).

## The session hook

Claude Code and Codex run a session hook, `multiroot hook
claude-session` or `multiroot hook codex-session`, that tells multiroot which
conversation it is in, again after `/clear` or a resume. multiroot stores the
session on the task, and on herdr 0.9.2 or newer registers the task's relaunch
command with herdr (see [usage.md](usage.md#resume-and-reopen)).

The hook lives in multiroot's own files (`claude --settings
<state>/claude-hooks.json` for Claude, `-c hooks=…` for Codex); nothing is
written to `~/.claude` or `~/.codex`. It never stops the agent: it prints
nothing, always succeeds, and logs problems to `hook.log` in multiroot's state
directory (`$XDG_STATE_HOME/herdr/plugins/multiroot`), which is emptied once it
passes 1 MiB. How to read the log is in
[troubleshooting](troubleshooting.md#a-task-did-not-come-back-after-a-herdr-restart-or-reopened-without-its-conversation).

## Resume limits

- A conversation is resumed only while its transcript exists. Claude saves one
  once you send the first message and deletes old ones (`cleanupPeriodDays`,
  30 days by default); a task without one starts a new agent, with a warning
  (in `hook.log` after a herdr restart).
- Codex is given its hook only on 0.167 or newer. On an older one the task
  starts with a warning, and reopening it starts a new agent. The hook relies on
  Codex internals; if a newer Codex asks you to review multiroot's hook, it
  changed them (see
  [troubleshooting](troubleshooting.md#a-codex-task-stops-at-hooks-need-review)).
  A review prompt for herdr's Codex integration is a different matter (see
  [herdr's agent integrations](#herdrs-agent-integrations)).
- A Codex task cannot be connected to from the Codex mobile app (see above).
- A resumed Codex keeps the workspace notes it started with; notes edited later
  reach it only with a fresh agent.
- Codex 0.169 and newer (checked up to 0.172) run its hook with your next
  message, not when it opens. A Codex task reopened in a new tab is registered
  at once; one reopened in its own pane is relaunched after a herdr restart
  only once you have sent a message. `Enter` reopens it either way.
- omp is resumed only on omp 19.5.1 or newer. Its extension registers the task
  for relaunch once omp is running, so a task closed before omp shows its first
  screen is reopened with its stored session but not relaunched by herdr after
  a restart.
- herdr refuses a resume command with an apostrophe in it. multiroot records
  its [stable copy](install.md#put-multiroot-on-your-path), or its own path
  when the copy's path has an apostrophe (with a warning); when both have one,
  tasks are not relaunched after a restart. `Enter` still reopens them.
- herdr 0.9.1 cannot relaunch agents: tasks show `stopped` after a restart until
  you reopen them.
- The agent, its hook and the relaunch find multiroot's state through the
  `HOME` and `XDG_*` values in herdr's panes (see
  [troubleshooting](troubleshooting.md#tasks-show-in-the-wrong-workspace-or-tab)).

## herdr's agent integrations

herdr detects Claude Code and Codex, and their status, from the screen, with or
without its optional integrations (`herdr integration install claude|codex`).
herdr-multiroot neither needs nor installs them, and works with them installed
(checked with herdr 0.9.5, Claude integration v11, Codex integration v10 and
Codex 0.172). Each integration adds one `SessionStart` hook that tells herdr the
agent's session id, from which herdr can build a plain `<agent> --resume <id>`.
multiroot keeps its own hook, which registers `multiroot hook relaunch <task-id>`
instead: that brings back the task's repos, env and notes. On herdr 0.9.1 the
hook only records the session, so that `reopen` can resume it. herdr keeps
both, the integration's session id and multiroot's resume command, so a
restored task keeps its repos and env.

omp has an integration too (`herdr integration install omp`), an extension in
`~/.omp` that reports the status. Do not install it for tasks multiroot
starts: its extension takes the pane first, so herdr refuses multiroot's resume
registration (`resume_not_accepted`, in `hook.log`), and after a herdr restart
herdr resumes the task with plain `omp --resume`, which brings back neither the
extra repos nor the notes. multiroot's own extension gives the same live status.

Codex asks you to review a hook it has not trusted. After installing the Codex
integration, run plain `codex` once and trust its hook; until then every
multiroot Codex task stops at "Hooks need review" when it starts or is reopened
(herdr shows it `blocked`). multiroot's own hook is trusted through its `-c`
option and is never shown for review.

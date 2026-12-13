# Troubleshooting

When something here does not match what you see, open an issue with the bug
report form. Report a security problem privately instead (see
[SECURITY.md](../SECURITY.md)).

## The install fails because Go is missing

The build found no prebuilt binary to use, and building from source needs Go
1.27. A plain install from `main` usually builds from source: install a release
tag instead (`herdr plugin install pvlltvk/herdr-multiroot --ref v0.1.2`), or
install Go.

## The build fell back to Go, or failed, with a tag

The build runs `go build` when it cannot use the release's binary; the cases
are listed in [install.md](install.md#how-the-build-works). It says why on
stderr; without Go the install then fails. Fix the cause (often network access
to github.com) and install again.

## The install fails on a checksum

The downloaded binary did not match the release's `SHA256SUMS`, or
`SHA256SUMS` had no checksum for it. The build stops, installs nothing and
does not fall back to Go, since the download may have been tampered with. Do
not work around it: report it (see [SECURITY.md](../SECURITY.md)). The build
also stops when neither `sha256sum` nor `shasum` is installed; install one and
retry.

## A task did not come back after a herdr restart, or reopened without its conversation

Look in `hook.log` in the state directory
(`~/.local/state/herdr/plugins/multiroot/hook.log`). Each line starts with a
UTC time, then the agent (`claude:` or `codex:`), and says what the agent's
session hook did: `stored session <session> for task <task-id>`, `registered
<task-id> <pane> seq=<n>`, or `resume not registered: <reason>`. Lines that
start with `relaunch <task-id>:` instead are the warnings of a relaunch, such
as a conversation whose transcript is gone. The task id is the `id` that
`multiroot ls --json` shows. For example:

```
2026-11-29T10:15:02Z claude: registered 3f9a1c2e w1:p2 seq=1764411302041127000
```
 On herdr 0.9.1 every session ends
with `resume not registered: herdr cannot relaunch agents before 0.9.2`; that
is expected. The file is emptied once it passes 1 MiB. It holds task names,
paths and session ids: remove anything private before you share it.

A relaunch also fails when the workspace file or its `notes` file is gone.
The other usual causes are in [agents.md](agents.md#resume-limits): a transcript
that is gone, a Codex older than 0.167, a Codex task that has not had a
message since it was reopened in its pane, an apostrophe in multiroot's
paths, or herdr 0.9.1. A task started under 0.1.0 may not come back after an
upgrade either; see [install.md](install.md#upgrading-from-010). In every case,
`Enter` in the popup or `multiroot reopen <workspace> <task>` brings the task
back.

## A Codex task stops at "Hooks need review"

If the hook under review is herdr's Codex integration, run plain `codex` once
and trust it (see [agents.md](agents.md#herdrs-agent-integrations)). If it runs
`multiroot hook codex-session`, the Codex release changed the internals
multiroot relies on: open an issue with your Codex version.

## Codex says "Running without the shared background server"

Codex 0.169 and newer say this when given `-c` options, as every multiroot
task is (see [agents.md](agents.md#how-a-task-starts-its-agent)). That is
expected. The cost is that such a session cannot be attached from the Codex
mobile app, which reports that the session is already connected to another
device. This is a known limitation under investigation; plain `codex` started
outside multiroot is not affected.

## Tasks show in the wrong workspace or tab

multiroot keeps one state for all herdr sessions, so use it in one session only
(not with several `herdr --session` names): with several, its tasks can be
matched to the wrong workspace or tab.

The agent, its hook and the relaunch run in herdr's panes and find multiroot's
state through `HOME` and `XDG_*` there. Run `multiroot` with the same values
as the herdr server (from a herdr pane they are the same); a CLI started with
another `XDG_STATE_HOME` saves tasks the agent cannot find.

## The popup or `ws list` shows an error naming a workspace file

multiroot reads every workspace file to list them, and stops at one it
refuses. The error names the file and what is wrong with it; the rules are in
[configuration.md](configuration.md#validation). Fix the file, or move it out
of the workspaces directory.

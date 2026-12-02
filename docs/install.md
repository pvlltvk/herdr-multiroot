# Install

The short version is in the [README](../README.md#install). This page covers
what the install needs and does, upgrades, installing from source, developing
with a linked checkout, and removing the plugin.

## What the install needs

- herdr 0.9.1 or newer (the minimum in `herdr-plugin.toml`)
- For the prebuilt binary: Linux or macOS, on amd64 or arm64, with `curl` or
  `wget` (not BusyBox's) and `sha256sum` or `shasum`
- Go 1.27 only to build from source; the toolchain line in `go.mod` fetches
  go1.27.4 automatically

The README lists what multiroot needs to run:
[Requirements](../README.md#requirements).

## Install a release

```sh
herdr plugin install pvlltvk/herdr-multiroot --ref v0.1.1
```

herdr fetches that tag and runs the plugin's build, `scripts/build.sh`, which
installs the release's prebuilt binary as `bin/multiroot`. Then add the key
binding from the [README](../README.md#install), and
[put multiroot on your `PATH`](#put-multiroot-on-your-path) if you want the
CLI.

## How the build works

`scripts/build.sh` reads the version from `herdr-plugin.toml` and looks at the
release with that tag. It downloads the release's `COMMIT` file and uses the
prebuilt binary only when that names the commit herdr fetched. It then
downloads `multiroot_<os>_<arch>` and `SHA256SUMS`, checks the binary against
its checksum and installs it as `bin/multiroot`.

Downloads use HTTPS only, time out, have a size limit with `curl`, and ignore
your `curl` and `wget` config, so a stalled download fails instead of hanging.

The build runs `go build` instead, and needs Go, when:

- the release for the manifest version is missing (its `COMMIT` cannot be
  downloaded);
- the release's `COMMIT` names another commit than the one herdr fetched, as
  for a plain install from `main`;
- a download fails or times out;
- neither `curl` nor `wget` is installed, or the only `wget` is BusyBox's;
- the platform has no prebuilt binary.

It says why on stderr. Without Go the install then fails, and names the
`--ref` command that installs a prebuilt binary.

The build stops, installs nothing and does not fall back to Go when the
binary does not match its checksum, or `SHA256SUMS` has no checksum for it,
since the download may have been tampered with. It also stops when neither
`sha256sum` nor `shasum` is installed. See
[Troubleshooting](troubleshooting.md#the-install-fails-on-a-checksum).

## Key binding

Plugins cannot declare key bindings. Add the `[[keys.command]]` entry from the
[README](../README.md#install) to `~/.config/herdr/config.toml`, then run
`herdr server reload-config`. The README suggests `prefix+m`; pick any free
key, since binding one of herdr's own keys (such as `prefix+w`, its workspace
picker) replaces herdr's action.

## Put multiroot on your PATH

herdr installs each version of the plugin in a new directory, so multiroot
keeps a copy of itself where upgrades do not move it:
`~/.local/share/herdr/plugins/multiroot/bin/multiroot`, or under
`XDG_DATA_HOME` when it is set. Every time herdr runs the plugin (the popup,
the key binding's action, its event hooks), the copy is updated to the
installed version. Your agents' session hooks and herdr's relaunch after a
restart run that copy too.

To use the CLI outside the popup, link the copy onto your `PATH`. `-f`
replaces a link you made for an earlier version:

```sh
ln -sfn "${XDG_DATA_HOME:-$HOME/.local/share}/herdr/plugins/multiroot/bin/multiroot" ~/.local/bin/multiroot
```

The copy appears the first time herdr runs the plugin, for example when you
open the popup. Link the copy rather than `bin/multiroot` in the plugin's
directory (`plugin_root` in `herdr plugin list --json`): that directory
changes with every upgrade.

## Upgrade

Run the install command again with the new tag in `--ref`. `herdr plugin
update` (herdr 0.9.4 and newer; 0.9.1 has none) fetches the ref you installed
again, so it keeps a pinned install on the same tag.

Running tasks keep working. herdr removes the old version's directory (at
once, or when its server next starts if it is running), but tasks record the
[stable copy](#put-multiroot-on-your-path), which the new version replaces the
first time herdr runs it. A task that relaunches before that, such as right
after a herdr restart, runs the previous version once, which works the same.

### Upgrading from 0.1.0

0.1.0 recorded its own directory for relaunching agents and running their
hooks, so its tasks may not come back after the herdr restart that removes
that directory. Once, after upgrading from 0.1.0:

1. Quit the agent in each running task, then reopen the task (`Enter` in the
   popup, or `multiroot reopen <workspace> <task>`). Reopen only focuses an
   agent that is still running, so quit it first. A Codex task reopened in its
   own pane registers again with your next message.
2. Point your [`PATH` link](#put-multiroot-on-your-path) at the stable copy.

### Going back to an older version

Installing an older tag works the same way: the copy follows the installed
version. 0.1.0 does not know about the copy, though. It records its own
directory again and leaves the copy as it was, so tasks you started under the
newer version keep running the newer copy's hooks until you reopen them.

Reopen those tasks from the popup, which runs 0.1.0. Your
[`PATH` link](#put-multiroot-on-your-path) still runs the newer copy, which
records itself again; to use 0.1.0 from a shell too, point the link at
`bin/multiroot` in its directory (`plugin_root` in `herdr plugin list --json`)
until you upgrade again.

## Install from source

A plain `herdr plugin install pvlltvk/herdr-multiroot` fetches `main`. Unless
`main` is exactly at a release, the build runs `go build` and needs Go 1.27.
Run the same command again to update it.

## Develop with a linked checkout

For development, link a checkout instead. herdr never runs the build for a
linked plugin, so run `make build` after each change. The
[stable copy](#put-multiroot-on-your-path) follows your build the next time
herdr runs the plugin; running `./bin/multiroot` by hand does not replace it.

```sh
git clone https://github.com/pvlltvk/herdr-multiroot.git
cd herdr-multiroot
make build                  # builds bin/multiroot
herdr plugin link "$PWD"    # registers the plugin with herdr
```

herdr does not replace a linked plugin with an install: run `herdr plugin
unlink multiroot` before installing from GitHub. The checks to run before a
pull request are in [CONTRIBUTING.md](../CONTRIBUTING.md).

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
| `~/.local/share/herdr/plugins/multiroot` | `bin/multiroot`, the stable copy; `worktrees/`, isolated tasks' worktrees |

Remove the config and state directories with `rm -rf` once you no longer need
the workspace files, the data directory's `bin` once no task runs, and your
`PATH` link.

> [!WARNING]
> Remove `worktrees/` only once every isolated task is finished, or after you
> copied what you want to keep out of its worktrees: a worktree can hold
> uncommitted and untracked work that is in no repo, and `git worktree prune`
> only cleans up git's records of removed worktrees, not the work.

If you removed worktrees of unfinished tasks, run `git worktree prune` in each
repo. Task branches that finish kept (`git branch --list 'multiroot/*'`) and
the backups of forced finishes (`git for-each-ref refs/multiroot-backup`) stay
in your repos. Remove the key binding from `~/.config/herdr/config.toml` and
the `PATH` link too.

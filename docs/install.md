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
herdr plugin install pvlltvk/herdr-multiroot --ref v0.1.0
```

herdr fetches that tag and runs the plugin's build, `scripts/build.sh`, which
installs the release's prebuilt binary as `bin/multiroot`. Then add the key
binding from the [README](../README.md#install), and put `bin/multiroot` on
your `PATH` if you want the CLI.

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

The popup runs the plugin's own `bin/multiroot`. To use the CLI outside the
popup, put that binary on your `PATH` too. `herdr plugin list --json` shows
the plugin's directory as `plugin_root`; link the binary from there, for
example:

```sh
ln -s "<plugin_root>/bin/multiroot" ~/.local/bin/multiroot
```

For a linked checkout, link `"$PWD/bin/multiroot"` from the checkout. Check
the link again after an upgrade: `plugin_root` can change.

## Upgrade

Run the install command again with the new tag in `--ref`. `herdr plugin
update` (herdr 0.9.4 and newer; 0.9.1 has none) fetches the ref you installed
again, so it keeps a pinned install on the same tag.

### Running tasks after an upgrade

herdr 0.9.5 installs each version in a new directory, so `plugin_root`
changes, and removes the old one once nothing uses it. A task that was running
during the upgrade registered the old directory's `bin/multiroot` to relaunch
its agent and run its hooks, so it may not come back after a herdr restart.
After upgrading, quit the agent in each running task and reopen it (`Enter` in
the popup, or `multiroot reopen <workspace> <task>`), and point the
[`PATH` link](#put-multiroot-on-your-path) at the new `plugin_root`.

## Install from source

A plain `herdr plugin install pvlltvk/herdr-multiroot` fetches `main`. Unless
`main` is exactly at a release, the build runs `go build` and needs Go 1.27.
Run the same command again to update it.

## Develop with a linked checkout

For development, link a checkout instead. herdr never runs the build for a
linked plugin, so run `make build` after each change:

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
| `~/.local/share/herdr/plugins/multiroot` | `worktrees/`, isolated tasks' worktrees |

Remove the config and state directories with `rm -rf` once you no longer need
the workspace files.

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

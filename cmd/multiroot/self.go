package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/selfcopy"
	"github.com/pvlltvk/herdr-multiroot/internal/xdg"
)

// selfPath is the multiroot binary to record for later runs: herdr's resume
// command and the agents' session hooks. herdr installs each version in a
// new directory and removes the old one, so this is a stable copy of the
// binary rather than the binary itself. Runs herdr starts for the plugin
// keep the copy current, downgrades included; any other run only creates a
// missing one, so a build run by hand never replaces the installed plugin.
// When the copy cannot be used, it returns this binary and the reason as
// a warning for the caller to log.
func selfPath() (path string, warning, err error) {
	exe, err := os.Executable()
	if err != nil {
		return "", nil, fmt.Errorf("find the multiroot binary for agents' session hooks: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	data, err := xdg.DataDir()
	if err != nil {
		return exe, fmt.Errorf("no stable copy of multiroot, using %s: %w", exe, err), nil
	}
	dst := selfcopy.Path(data)
	if err := herdr.CheckResumeArgv([]string{"env", dst}); err != nil {
		return exe, fmt.Errorf("no stable copy of multiroot at %s, using %s: %w", dst, exe, err), nil
	}
	keep := selfcopy.Seed
	if os.Getenv("HERDR_PLUGIN_ID") == xdg.PluginID {
		keep = selfcopy.Sync
	}
	if err := keep(exe, dst); err != nil {
		return exe, fmt.Errorf("no stable copy of multiroot at %s, using %s: %w", dst, exe, err), nil
	}
	return dst, nil, nil
}

//go:build integration

package itest

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

// linkPlugin installs the manifest and the built binary as a linked plugin.
func (e *env) linkPlugin() {
	e.t.Helper()
	e.linkPluginAt(e.path("plugin"), binPath)
}

// linkPluginAt installs the manifest and the binary at bin as a plugin
// linked from dir; the binary runs as dir/bin/multiroot.real.
func (e *env) linkPluginAt(dir, bin string) {
	e.t.Helper()
	e.writePlugin(dir, bin, "")
	e.herdrCmd("plugin", "link", dir)
}

// writePlugin lays out a plugin dir with the manifest and the binary at bin,
// behind a wrapper that logs each run and, while a file exists at gate, holds
// it before the binary starts.
func (e *env) writePlugin(dir, bin, gate string) {
	t := e.t
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(repoRoot, "herdr-plugin.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "herdr-plugin.toml"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "multiroot.real"), content, 0o755); err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/sh\necho \"args=$*\" >> '" + e.pluginLog() + "'\n"
	if gate != "" {
		wrapper += "while [ -e '" + gate + "' ]; do sleep 0.1; done\n"
	}
	wrapper += "exec \"$0.real\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "bin", "multiroot"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
}

// pluginLog lists the arguments of every run of the linked plugin binary,
// one "args=..." line per run.
func (e *env) pluginLog() string {
	return e.path("plugin-runs.log")
}

func (e *env) pluginRuns() []string {
	b, err := os.ReadFile(e.pluginLog())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		e.t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// Popup panes are not listed by `pane list` or the session snapshot, so the
// popup is detected by herdr running the ui pane command (the plugin binary
// without arguments) and refusing a second popup with ui_busy. The action
// runs asynchronously, so probing with a second open before the ui pane runs
// could open the popup itself.
func TestPlugin(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) *env {
		t.Helper()
		e := newEnv(t)
		if _, err := e.herdr.CreateWorkspace(ctx, herdr.CreateOpts{Cwd: e.dir, Label: "x", Focus: true}); err != nil {
			t.Fatal(err)
		}
		e.linkPlugin()
		return e
	}

	t.Run("no popup without the action", func(t *testing.T) {
		e := setup(t)
		if err := e.herdr.OpenPluginPane(ctx, "multiroot", "ui"); err != nil {
			t.Fatalf("first popup: %v", err)
		}
	})

	t.Run("action opens the popup", func(t *testing.T) {
		e := setup(t)
		e.herdrCmd("plugin", "action", "invoke", "multiroot.open")
		eventually(t, 5*time.Second, "the action to run the ui pane", func() bool {
			return slices.Contains(e.pluginRuns(), "args=")
		})
		if runs := e.pluginRuns(); !slices.Equal(runs, []string{"args=plugin open-ui", "args="}) {
			t.Errorf("plugin runs = %q, want the action then the ui pane", runs)
		}
		if err := e.herdr.OpenPluginPane(ctx, "multiroot", "ui"); !errors.Is(err, herdr.ErrUIBusy) {
			t.Fatalf("second popup: err = %v, want ui_busy", err)
		}
	})
}

// Popups cannot be read through the CLI, so the tree and the start form are
// checked in a regular pane, which gets the same environment as plugin panes.
func TestPluginForm(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	api := e.gitRepo("api")
	web := e.gitRepo("web")
	e.mustMultiroot("ws", "add", "shop", api, web)

	ws, err := e.herdr.CreateWorkspace(ctx, herdr.CreateOpts{Cwd: e.dir, Label: "x", Focus: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.herdr.RunInPane(ctx, ws.RootPane.ID, binPath); err != nil {
		t.Fatal(err)
	}
	var screen string
	eventually(t, 10*time.Second, "the tree to list shop", func() bool {
		screen, err = e.herdr.ReadPane(ctx, ws.RootPane.ID, 40)
		return err == nil && strings.Contains(screen, "shop (2 repos)")
	})
	e.herdrCmd("pane", "send-text", ws.RootPane.ID, "s")
	eventually(t, 10*time.Second, "the start form", func() bool {
		screen, err = e.herdr.ReadPane(ctx, ws.RootPane.ID, 40)
		return err == nil && strings.Contains(screen, "start a task")
	})
	if !strings.Contains(screen, "Task name") {
		t.Errorf("form lacks the task name field:\n%s", screen)
	}
}

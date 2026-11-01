//go:build integration

package itest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

// linkPlugin installs the manifest and the built binary as a linked plugin.
func (e *env) linkPlugin() {
	t := e.t
	t.Helper()
	dir := e.path("plugin")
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
	bin, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "multiroot"), bin, 0o755); err != nil {
		t.Fatal(err)
	}
	e.herdrCmd("plugin", "link", dir)
}

// Popup panes are not listed by `pane list` or the session snapshot, and
// herdr allows one popup at a time, so the popup is detected by herdr
// refusing a second one with ui_busy.
func TestPlugin(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) *env {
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
		eventually(t, 5*time.Second, "popup to open", func() bool {
			return errors.Is(e.herdr.OpenPluginPane(ctx, "multiroot", "ui"), herdr.ErrUIBusy)
		})
	})
}

// Popups cannot be read through the CLI, so the form is checked in a regular
// pane, which gets the same environment as plugin panes.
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
	eventually(t, 10*time.Second, "the start form to list shop", func() bool {
		screen, err = e.herdr.ReadPane(ctx, ws.RootPane.ID, 40)
		return err == nil && strings.Contains(screen, "shop (2 repos)")
	})
	if !strings.Contains(screen, "Task name") {
		t.Errorf("form lacks the task name field:\n%s", screen)
	}
}

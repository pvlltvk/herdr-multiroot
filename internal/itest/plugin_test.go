//go:build integration

package itest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pvlltvk/wsm/internal/herdr"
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
	bin, err := os.ReadFile(wsmBin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "wsm"), bin, 0o755); err != nil {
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
		if err := e.herdr.OpenPluginPane(ctx, "wsm", "ui"); err != nil {
			t.Fatalf("first popup: %v", err)
		}
	})

	t.Run("action opens the popup", func(t *testing.T) {
		e := setup(t)
		e.herdrCmd("plugin", "action", "invoke", "wsm.open")
		eventually(t, 5*time.Second, "popup to open", func() bool {
			return errors.Is(e.herdr.OpenPluginPane(ctx, "wsm", "ui"), herdr.ErrUIBusy)
		})
	})
}

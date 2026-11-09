//go:build integration

package itest

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// TestPluginWorkspaceCreate drives the popup UI in a regular pane (popups
// cannot be read through the CLI) with the plugin context herdr gives popup
// panes, as the user would: create a workspace from the focused repo in the
// tree, then start a task in it.
func TestPluginWorkspaceCreate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	api := e.gitRepo("api")
	sub := filepath.Join(api, "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	ws, err := e.herdr.CreateWorkspace(ctx, herdr.CreateOpts{Cwd: e.dir, Label: "x", Focus: true})
	if err != nil {
		t.Fatal(err)
	}
	pane := ws.RootPane.ID
	pluginCtx, err := json.Marshal(map[string]string{"focused_pane_cwd": sub})
	if err != nil {
		t.Fatal(err)
	}
	cmd := adapter.ShellJoin([]string{"env", "HERDR_PLUGIN_CONTEXT_JSON=" + string(pluginCtx), binPath})
	if err := e.herdr.RunInPane(ctx, pane, cmd); err != nil {
		t.Fatal(err)
	}

	screen := func() string {
		s, err := e.herdr.ReadPane(ctx, pane, 40)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	waitFor := func(what string, want ...string) {
		t.Helper()
		var last string
		deadline := time.Now().Add(10 * time.Second)
		for {
			last = screen()
			ok := true
			for _, w := range want {
				ok = ok && strings.Contains(last, w)
			}
			if ok {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s; screen:\n%s", what, last)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	waitFor("the empty tree", "No workspaces yet")
	e.herdrCmd("pane", "send-text", pane, "n")
	waitFor("the pre-filled workspace form", "multiroot · new workspace", "1. ", "✓")
	e.herdrCmd("pane", "send-keys", pane, "ctrl+s")
	waitFor("the tree with the new workspace", "> api (1 repo)")

	w, err := workspace.NewStore(e.workspacesDir()).Get("api")
	if err != nil {
		t.Fatalf("workspace api not saved: %v", err)
	}
	if dir, err := w.Primary().Dir(); err != nil || dir != api || len(w.Repos) != 1 {
		t.Fatalf("saved repos = %+v (primary dir %q, %v), want only %s", w.Repos, dir, err, api)
	}

	e.herdrCmd("pane", "send-text", pane, "s")
	waitFor("the start form", "start a task")
	e.herdrCmd("pane", "send-text", pane, "t1")
	e.herdrCmd("pane", "send-keys", pane, "enter")
	e.herdrCmd("pane", "send-keys", pane, "enter")
	waitFor("the isolate field", "Isolate in worktrees")
	e.herdrCmd("pane", "send-keys", pane, "enter")
	eventually(t, 10*time.Second, "task t1 in workspace api", func() bool {
		return e.state().Find("api", "t1") != nil
	})
}

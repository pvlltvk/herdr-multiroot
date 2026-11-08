//go:build integration

package itest

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

// sidebarTokens returns the tokens herdr holds for workspaces and panes,
// by id, from the live session snapshot.
func (e *env) sidebarTokens() (workspaces, panes map[string]map[string]string) {
	e.t.Helper()
	var body struct {
		Result struct {
			Snapshot struct {
				Workspaces []struct {
					ID     string            `json:"workspace_id"`
					Tokens map[string]string `json:"tokens"`
				} `json:"workspaces"`
				Panes []struct {
					ID     string            `json:"pane_id"`
					Tokens map[string]string `json:"tokens"`
				} `json:"panes"`
			} `json:"snapshot"`
		} `json:"result"`
	}
	if err := json.Unmarshal(e.herdrCmd("api", "snapshot"), &body); err != nil {
		e.t.Fatal(err)
	}
	workspaces, panes = map[string]map[string]string{}, map[string]map[string]string{}
	for _, w := range body.Result.Snapshot.Workspaces {
		workspaces[w.ID] = w.Tokens
	}
	for _, p := range body.Result.Snapshot.Panes {
		panes[p.ID] = p.Tokens
	}
	return workspaces, panes
}

func (e *env) reposToken(workspaceID string) string {
	ws, _ := e.sidebarTokens()
	return ws[workspaceID]["repos"]
}

func (e *env) taskToken(paneID string) string {
	_, panes := e.sidebarTokens()
	return panes[paneID]["task"]
}

func TestSidebarTokens(t *testing.T) {
	e := newEnv(t)
	api, web := e.repoWithCommit("api"), e.repoWithCommit("web")
	branch := e.git(api, "symbolic-ref", "--short", "HEAD")
	e.mustMultiroot("ws", "add", "shop", api, web)

	e.mustMultiroot("open", "shop")
	id := e.state().Workspaces["shop"].HerdrWorkspaceID
	if got, want := e.reposToken(id), "api "+branch+" · web "+branch; got != want {
		t.Errorf("repos after open = %q, want %q", got, want)
	}

	e.mustMultiroot("start", "shop", "t1", "--isolate", "--no-focus")
	task := e.state().Find("shop", "t1")
	if got := e.taskToken(task.Herdr.PaneID); got != "" {
		t.Errorf("task token of a new task = %q, want none", got)
	}
	wt := filepath.Join(e.path("d"), "herdr", "plugins", "multiroot", "worktrees", "shop", "t1", "api")
	e.git(wt, "commit", "-q", "--allow-empty", "-m", "work")
	e.git(web, "checkout", "-q", "-b", "feat/login")

	e.mustMultiroot("plugin", "sidebar")

	if got, want := e.reposToken(id), "api "+branch+" · web feat/login"; got != want {
		t.Errorf("repos after a branch switch = %q, want %q", got, want)
	}
	if got := e.taskToken(task.Herdr.PaneID); got != "api +1" {
		t.Errorf("task token after a commit in its worktree = %q, want %q", got, "api +1")
	}
}

// pluginLogEntry is one run in `herdr plugin log list`.
type pluginLogEntry struct {
	Event  string `json:"event"`
	Status string `json:"status"`
}

func TestSidebarHooks(t *testing.T) {
	e := newEnv(t)
	api := e.repoWithCommit("api")
	branch := e.git(api, "symbolic-ref", "--short", "HEAD")
	e.mustMultiroot("ws", "add", "shop", api)
	e.linkPlugin()
	e.mustMultiroot("open", "shop")
	id := e.state().Workspaces["shop"].HerdrWorkspaceID
	if got := e.reposToken(id); got != "api "+branch {
		t.Fatalf("repos after open = %q, want %q", got, "api "+branch)
	}

	e.git(api, "checkout", "-q", "-b", "feat/hooks")
	// workspace.focused fires on a change of focus only, and a workspace
	// created with focus does not fire it, so focus away first.
	other, err := e.herdr.CreateWorkspace(t.Context(), herdr.CreateOpts{Cwd: api, Label: "other"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.herdr.FocusWorkspace(t.Context(), other.Workspace.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.herdr.FocusWorkspace(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "the focus hook to refresh repos", func() bool { return e.reposToken(id) == "api feat/hooks" })

	e.git(api, "checkout", "-q", "-b", "feat/restart")
	e.restartServer()
	eventually(t, 10*time.Second, "the startup hook to report repos", func() bool { return e.reposToken(id) == "api feat/restart" })
	var logs struct {
		Result struct {
			Logs []pluginLogEntry `json:"logs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(e.herdrCmd("plugin", "log", "list", "--plugin", "multiroot"), &logs); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(logs.Result.Logs, func(l pluginLogEntry) bool { return l.Event == "startup" && l.Status == "succeeded" }) {
		t.Errorf("plugin logs = %+v, want a succeeded startup hook", logs.Result.Logs)
	}
}

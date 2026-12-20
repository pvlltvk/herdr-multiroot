//go:build integration

package itest

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

// dirtyIsolatedTask starts shop/t1 in its own worktree and leaves a file
// there that only a forced finish takes.
func (e *env) dirtyIsolatedTask() task.Task {
	e.t.Helper()
	e.mustMultiroot("ws", "add", "shop", e.repoWithCommit("api"))
	e.mustMultiroot("start", "shop", "t1", "--isolate", "--no-focus")
	tk := e.state().Find("shop", "t1")
	if tk == nil || len(tk.Dirs) != 1 {
		e.t.Fatalf("task = %+v, want one isolated worktree", tk)
	}
	if err := os.WriteFile(filepath.Join(tk.Dirs[0], "smoke.txt"), []byte("x\n"), 0o644); err != nil {
		e.t.Fatal(err)
	}
	return *tk
}

// splitTaskTab adds a shell pane to the task's tab and returns its id.
func (e *env) splitTaskTab(tk task.Task) string {
	e.t.Helper()
	e.herdrCmd("pane", "split", tk.Herdr.PaneID, "--direction", "down")
	panes, err := e.herdr.ListPanes(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	for _, p := range panes {
		if p.TabID == tk.Herdr.TabID && p.ID != tk.Herdr.PaneID {
			return p.ID
		}
	}
	e.t.Fatalf("no new pane in tab %s: %+v", tk.Herdr.TabID, panes)
	return ""
}

func (e *env) assertFinishedForGood(tk task.Task) {
	e.t.Helper()
	eventually(e.t, 15*time.Second, "t1 to be gone from state", func() bool {
		return e.state().Find("shop", "t1") == nil
	})
	if _, err := os.Stat(tk.Dirs[0]); !os.IsNotExist(err) {
		e.t.Errorf("worktree %s still there: %v", tk.Dirs[0], err)
	}
	// t1 is the workspace's only tab, so closing it takes the workspace too.
	eventually(e.t, 10*time.Second, "t1's tab to be closed", func() bool {
		tabs, err := e.herdr.ListTabs(context.Background(), tk.Herdr.WorkspaceID)
		if err != nil {
			return true
		}
		for _, tab := range tabs {
			if tab.ID == tk.Herdr.TabID {
				return false
			}
		}
		return true
	})
}

func TestFinishFromTheTasksOwnTabCompletes(t *testing.T) {
	e := newEnv(t)
	tk := e.dirtyIsolatedTask()
	pane := e.splitTaskTab(tk)

	if err := e.herdr.RunInPane(context.Background(), pane, adapter.ShellJoin([]string{binPath, "finish", "shop", "t1", "--force"})); err != nil {
		t.Fatal(err)
	}

	e.assertFinishedForGood(tk)
}

func TestTreeFinishFromTheTasksOwnTabCompletes(t *testing.T) {
	e := newEnv(t)
	tk := e.dirtyIsolatedTask()
	pane := e.splitTaskTab(tk)
	pluginCtx, err := json.Marshal(map[string]string{"workspace_id": tk.Herdr.WorkspaceID, "tab_id": tk.Herdr.TabID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.herdr.RunInPane(context.Background(), pane, adapter.ShellJoin([]string{"env", "HERDR_PLUGIN_CONTEXT_JSON=" + string(pluginCtx), binPath})); err != nil {
		t.Fatal(err)
	}
	p := &treePane{e: e, pane: pane}

	p.waitFor("the tree with t1", "└ t1")
	p.text("j")
	p.waitFor("t1 selected", ">   └ t1")
	p.text("F")
	p.waitFor("the confirmation", "Finish t1? y/N")
	p.text("y")
	p.waitFor("the force offer", "Force: back up work, delete ignored files, finish? y/N")
	p.text("y")
	p.waitFor("the notes", "Finished t1.", "refs/multiroot-backup/shop/t1/", "Press any key to close its tab and this popup.")
	if e.state().Find("shop", "t1") != nil {
		t.Fatal("t1 is still in state while its notes are shown")
	}
	p.text("x")

	e.assertFinishedForGood(tk)
}

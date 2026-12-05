//go:build integration

package itest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// treePane runs the popup UI in a pane of a new herdr workspace x, since
// popups cannot be read through the CLI.
type treePane struct {
	e    *env
	pane string
}

func (e *env) runTree() *treePane {
	e.t.Helper()
	ws, err := e.herdr.CreateWorkspace(context.Background(), herdr.CreateOpts{Cwd: e.dir, Label: "x", Focus: true})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.herdr.RunInPane(context.Background(), ws.RootPane.ID, binPath); err != nil {
		e.t.Fatal(err)
	}
	return &treePane{e: e, pane: ws.RootPane.ID}
}

func (p *treePane) text(s string) { p.e.herdrCmd("pane", "send-text", p.pane, s) }
func (p *treePane) keys(k string) { p.e.herdrCmd("pane", "send-keys", p.pane, k) }
func (p *treePane) screen() string {
	return string(p.e.herdrCmd("pane", "read", p.pane, "--lines", "40"))
}

func (p *treePane) waitFor(what string, want ...string) {
	p.e.t.Helper()
	var last string
	deadline := time.Now().Add(10 * time.Second)
	for {
		last = p.screen()
		ok := true
		for _, w := range want {
			ok = ok && strings.Contains(last, w)
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			p.e.t.Fatalf("timed out waiting for %s; screen:\n%s", what, last)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (e *env) tabsOf(ws string) []herdr.Tab {
	e.t.Helper()
	tabs, err := e.herdr.ListTabs(context.Background(), e.state().Workspaces[ws].HerdrWorkspaceID)
	if err != nil {
		e.t.Fatal(err)
	}
	return tabs
}

func TestTreeEnterGoesToTheTasksTab(t *testing.T) {
	e := newEnv(t)
	e.mustMultiroot("ws", "add", "shop", e.gitRepo("api"))
	e.mustMultiroot("start", "shop", "t1", "--no-focus")
	p := e.runTree()

	p.waitFor("the tree with t1", "shop (1 repo)", "└ t1")
	p.text("j")
	p.waitFor("t1 selected", ">   └ t1")
	p.keys("enter")

	eventually(t, 10*time.Second, "t1's tab to have the focus", func() bool {
		for _, tab := range e.tabsOf("shop") {
			if tab.Label == "t1" {
				return tab.Focused
			}
		}
		return false
	})
}

func TestTreeEnterReopensClosedTask(t *testing.T) {
	e := newEnv(t)
	tk, _, out := e.startedWithSession()
	e.herdrCmd("tab", "close", tk.Herdr.TabID)
	eventually(t, 10*time.Second, "t1 to become closed", func() bool { return e.statusOf("t1") == "closed" })
	p := e.runTree()

	p.waitFor("the tree with t1", "└ t1")
	p.text("j")
	p.waitFor("t1 selected", ">   └ t1", "Enter to reopen")
	p.keys("enter")

	kv, _ := e.relaunched(out)
	if !containsPair(kv["arg"], "--resume", tk.AgentSessionID) {
		t.Errorf("claude args = %q, want --resume %s", kv["arg"], tk.AgentSessionID)
	}
	eventually(t, 10*time.Second, "t1's new tab to have the focus", func() bool {
		now := e.state().Find("shop", "t1")
		for _, tab := range e.tabsOf("shop") {
			if tab.ID == now.Herdr.TabID && tab.ID != tk.Herdr.TabID {
				return tab.Focused
			}
		}
		return false
	})
}

func TestTreeFinishesWithForceAfterARefusal(t *testing.T) {
	e := newEnv(t)
	api := e.repoWithCommit("api")
	e.mustMultiroot("ws", "add", "shop", api)
	e.mustMultiroot("start", "shop", "t1", "--isolate", "--no-focus")
	tk := e.state().Find("shop", "t1")
	if tk == nil || len(tk.Dirs) != 1 {
		t.Fatalf("task = %+v, want one isolated worktree", tk)
	}
	if err := os.WriteFile(filepath.Join(tk.Dirs[0], "wip.txt"), []byte("not committed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := e.runTree()

	p.waitFor("the tree with t1", "└ t1")
	p.text("j")
	p.waitFor("t1 selected", ">   └ t1")
	p.text("F")
	p.waitFor("the confirmation", "Finish t1? y/N")
	p.text("y")
	p.waitFor("the force offer", "Could not finish t1", "Force: back up work, delete ignored files, finish? y/N")
	p.text("y")
	p.waitFor("the notes", "Finished t1.", "refs/multiroot-backup/shop/t1/")

	if e.state().Find("shop", "t1") != nil {
		t.Error("t1 is still in state")
	}
	if refs := e.git(api, "for-each-ref", "--format=%(refname)", "refs/multiroot-backup/"); !strings.Contains(refs, "refs/multiroot-backup/shop/t1/") {
		t.Errorf("backup refs = %q, want one for shop/t1", refs)
	}
	if _, err := os.Stat(tk.Dirs[0]); !os.IsNotExist(err) {
		t.Errorf("worktree %s still there: %v", tk.Dirs[0], err)
	}
}

func TestTreeRenameRelabelsTheOpenWorkspace(t *testing.T) {
	e := newEnv(t)
	e.mustMultiroot("ws", "add", "shop", e.gitRepo("api"))
	e.mustMultiroot("open", "shop")
	id := e.state().Workspaces["shop"].HerdrWorkspaceID
	p := e.runTree()

	p.waitFor("the tree with shop", "> shop (1 repo)")
	p.text("e")
	p.waitFor("the edit form", "multiroot · edit workspace")
	p.keys("shift+tab")
	for range len("shop") {
		p.keys("backspace")
	}
	p.text("store")
	p.keys("ctrl+s")
	p.waitFor("the tree with store", "store (1 repo)")

	if got := e.state().Workspaces["store"].HerdrWorkspaceID; got != id {
		t.Errorf("state has store at %q, want the id %q of shop", got, id)
	}
	list, err := e.herdr.ListWorkspaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	relabelled := false
	for _, w := range list {
		relabelled = relabelled || (w.ID == id && w.Label == "store")
	}
	if !relabelled {
		t.Errorf("herdr workspaces = %+v, want %s labelled store", list, id)
	}
	if _, err := workspace.NewStore(e.workspacesDir()).Get("store"); err != nil {
		t.Errorf("workspace file store: %v", err)
	}
}

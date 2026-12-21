//go:build integration

package itest

import (
	"testing"
	"time"
)

func TestFinish(t *testing.T) {
	e := newEnv(t)
	api := e.gitRepo("api")
	e.mustMultiroot("ws", "add", "shop", api)
	e.mustMultiroot("start", "shop", "t1", "--no-focus")
	e.mustMultiroot("start", "shop", "t2", "--no-focus")
	eventually(t, 10*time.Second, "t1 agent to appear", func() bool { return e.statusOf("t1") == "unknown" })

	st := e.state()
	wsID := st.Workspaces["shop"].HerdrWorkspaceID

	e.mustMultiroot("finish", "shop", "t1")
	if tabs := e.tabsByLabel(wsID); len(tabs["t1"]) != 0 {
		t.Errorf("t1 tab still open: %+v", tabs)
	}
	if e.state().Find("shop", "t1") != nil {
		t.Error("t1 still in state after finish")
	}
	for _, en := range e.ls() {
		if en.Task == "t1" {
			t.Errorf("ls still lists t1: %+v", en)
		}
	}
	if _, err := e.herdr.ListTabs(t.Context(), wsID); err != nil {
		t.Fatalf("workspace gone after finishing one task: %v", err)
	}

	t2 := e.state().Find("shop", "t2")
	e.herdrCmd("tab", "close", t2.Herdr.TabID)
	eventually(t, 10*time.Second, "t2 to become closed", func() bool { return e.statusOf("t2") == "closed" })
	e.mustMultiroot("finish", "shop", "t2")
	if e.state().Find("shop", "t2") != nil {
		t.Error("closed t2 still in state after finish")
	}

	if _, _, err := e.multiroot("finish", "shop", "nope"); err == nil {
		t.Error("finishing an unknown task should fail")
	}
}

func TestFirstStartClosesHomeTabAndLastFinishEndsTheWorkspace(t *testing.T) {
	e := newEnv(t)
	api := e.gitRepo("api")
	e.mustMultiroot("ws", "add", "shop", api)

	e.mustMultiroot("start", "shop", "t1", "--no-focus")
	wsID := e.state().Workspaces["shop"].HerdrWorkspaceID
	tabs := e.tabsByLabel(wsID)
	if len(tabs) != 1 || len(tabs["t1"]) != 1 {
		t.Fatalf("tabs after the first start = %+v, want only t1", tabs)
	}
	if got := e.state().Workspaces["shop"].HomeTabID; got != "" {
		t.Errorf("home tab id = %q, want it forgotten once closed", got)
	}

	e.mustMultiroot("finish", "shop", "t1")
	list, err := e.herdr.ListWorkspaces(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Errorf("workspaces after finishing the last task = %+v, want none", list)
	}
	if e.state().Find("shop", "t1") != nil {
		t.Error("t1 still in state after finish")
	}

	e.mustMultiroot("start", "shop", "t2", "--no-focus")
	if newID := e.state().Workspaces["shop"].HerdrWorkspaceID; newID == "" {
		t.Fatal("no workspace stored after starting again")
	} else if tabs := e.tabsByLabel(newID); len(tabs) != 1 || len(tabs["t2"]) != 1 {
		t.Errorf("tabs after starting in the emptied workspace = %+v, want only t2", tabs)
	}
}

func TestReopenIntoRecreatedWorkspaceClosesItsHomeTab(t *testing.T) {
	e := newEnv(t)
	api := e.gitRepo("api")
	e.mustMultiroot("ws", "add", "shop", api)
	e.mustMultiroot("start", "shop", "t1", "--no-focus")
	if err := e.herdr.CloseWorkspace(t.Context(), e.state().Workspaces["shop"].HerdrWorkspaceID); err != nil {
		t.Fatal(err)
	}

	e.mustMultiroot("reopen", "shop", "t1", "--no-focus")

	wsID := e.state().Workspaces["shop"].HerdrWorkspaceID
	if tabs := e.tabsByLabel(wsID); len(tabs) != 1 || len(tabs["t1"]) != 1 {
		t.Errorf("tabs after reopening into a recreated workspace = %+v, want only t1", tabs)
	}
	if got := e.state().Workspaces["shop"].HomeTabID; got != "" {
		t.Errorf("home tab id = %q, want it forgotten once closed", got)
	}
}

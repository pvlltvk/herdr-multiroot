//go:build integration

package itest

import (
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

func TestReusedWorkspaceIDAfterRestart(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	api := e.gitRepo("api")
	e.mustMultiroot("ws", "add", "shop", api)
	e.mustMultiroot("start", "shop", "t1", "--no-focus")
	oldID := e.state().Workspaces["shop"].HerdrWorkspaceID

	if err := e.herdr.CloseWorkspace(ctx, oldID); err != nil {
		t.Fatal(err)
	}
	e.restartServer()
	decoy, err := e.herdr.CreateWorkspace(ctx, herdr.CreateOpts{Cwd: api, Label: "decoy"})
	if err != nil {
		t.Fatal(err)
	}
	if decoy.Workspace.ID != oldID {
		t.Fatalf("precondition: herdr gave the new workspace %q, want the closed id %q reused", decoy.Workspace.ID, oldID)
	}
	if _, err := e.herdr.CreateTab(ctx, oldID, herdr.CreateOpts{Cwd: api, Label: "decoy-tab"}); err != nil {
		t.Fatal(err)
	}

	if got := e.statusOf("t1"); got != "closed" {
		t.Errorf("t1 status = %q, want closed", got)
	}

	e.mustMultiroot("start", "shop", "t2", "--no-focus")
	newID := e.state().Workspaces["shop"].HerdrWorkspaceID
	if newID == oldID {
		t.Fatalf("start reused the decoy workspace %q", oldID)
	}
	if t1 := e.state().Find("shop", "t1"); t1 == nil || t1.Herdr != (task.HerdrRef{}) {
		t.Errorf("t1 = %+v, want kept with its herdr ids cleared", t1)
	}

	e.mustMultiroot("finish", "shop", "t1")
	if tabs := e.tabsByLabel(oldID); len(tabs) != 2 {
		t.Errorf("decoy tabs after finishing t1 = %+v, want both kept", tabs)
	}
	if tabs := e.tabsByLabel(newID); len(tabs["t2"]) != 1 {
		t.Errorf("shop tabs = %+v, want t2 still open", tabs)
	}
}

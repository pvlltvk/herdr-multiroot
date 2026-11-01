//go:build integration

package itest

import (
	"context"
	"testing"
)

func TestOpen(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	api := e.gitRepo("api")
	web := e.gitRepo("web")
	e.mustMultiroot("ws", "add", "shop", api, web)

	e.mustMultiroot("open", "shop")
	id := e.state().Workspaces["shop"].HerdrWorkspaceID
	if id == "" {
		t.Fatal("no herdr workspace id stored")
	}

	e.mustMultiroot("open", "shop")
	if again := e.state().Workspaces["shop"].HerdrWorkspaceID; again != id {
		t.Fatalf("second open stored %q, want the same id %q", again, id)
	}
	list, err := e.herdr.ListWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var shops int
	for _, w := range list {
		if w.Label == "shop" {
			shops++
			if w.ID != id {
				t.Errorf("workspace labelled shop has id %q, want %q", w.ID, id)
			}
		}
	}
	if shops != 1 {
		t.Fatalf("%d workspaces labelled shop, want 1: %+v", shops, list)
	}

	tabs, err := e.herdr.ListTabs(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(tabs) != 1 || tabs[0].Label != "home" {
		t.Fatalf("tabs = %+v, want a single tab labelled home", tabs)
	}
	panes, err := e.herdr.ListPanes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var cwd string
	for _, p := range panes {
		if p.TabID == tabs[0].ID {
			cwd = p.Cwd
		}
	}
	if cwd != api {
		t.Errorf("home tab cwd = %q, want primary repo %q", cwd, api)
	}

	if err := e.herdr.CloseWorkspace(ctx, id); err != nil {
		t.Fatal(err)
	}
	e.mustMultiroot("open", "shop")
	reopened := e.state().Workspaces["shop"].HerdrWorkspaceID
	if reopened == "" || reopened == id {
		t.Fatalf("after closing, open stored %q, want a new id (old %q)", reopened, id)
	}
	list, err = e.herdr.ListWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != reopened || list[0].Label != "shop" {
		t.Errorf("workspaces after reopen = %+v, want only shop with id %q", list, reopened)
	}
}

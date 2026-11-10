package task

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestFinish_LeavesTheCallersOwnTabForTheCallerToClose(t *testing.T) {
	f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), []statusAgent{{pane: "w1:p2", status: "idle"}})
	m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
	m.CallerTab = "w1:t2"
	before := loadState(t, store)

	res, err := m.Finish(context.Background(), "shop", "fix-auth", false)
	if err != nil {
		t.Fatal(err)
	}

	assertNoTabClose(t, f)
	assertTaskRemoved(t, store, before, "shop", "fix-auth")
	if res.OwnTab != "w1:t2" {
		t.Errorf("OwnTab = %q, want w1:t2", res.OwnTab)
	}
}

func TestFinish_FindsTheCallersTabFromItsPane(t *testing.T) {
	tests := []struct {
		name    string
		pane    string
		wantOwn string
	}{
		{"a pane in the task's tab", "w1:p5", "w1:t2"},
		{"a pane in another tab", "w1:p9", ""},
		{"a pane herdr does not list", "w7:p1", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), []statusAgent{{pane: "w1:p2", status: "idle"}})
			f.handlers["pane list"] = replyWith(paneListJSON(t, "w1:p2=w1:t2", "w1:p5=w1:t2", "w1:p9=w1:t3"))
			m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
			m.CallerPane = tc.pane
			before := loadState(t, store)

			res, err := m.Finish(context.Background(), "shop", "fix-auth", false)
			if err != nil {
				t.Fatal(err)
			}

			if tc.wantOwn != "" {
				assertNoTabClose(t, f)
			} else {
				assertTabClosed(t, f, "w1:t2")
			}
			assertTaskRemoved(t, store, before, "shop", "fix-auth")
			if res.OwnTab != tc.wantOwn {
				t.Errorf("OwnTab = %q, want %q", res.OwnTab, tc.wantOwn)
			}
		})
	}
}

func TestFinish_ChangesNothing_WhenTheCallersPaneCannotBeLookedUp(t *testing.T) {
	f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), []statusAgent{{pane: "w1:p2", status: "idle"}})
	f.handlers["pane list"] = func([]string) ([]byte, error) { return nil, errors.New("pane list failed") }
	m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
	m.CallerPane = "w1:p5"
	before := loadState(t, store)

	if _, err := m.Finish(context.Background(), "shop", "fix-auth", false); err == nil {
		t.Fatal("Finish succeeded, want the pane lookup error")
	}

	assertNoTabClose(t, f)
	if after := loadState(t, store); after.Find("shop", "fix-auth") == nil || len(after.Tasks) != len(before.Tasks) {
		t.Errorf("state changed: %+v", after.Tasks)
	}
}

func TestFinish_IgnoresTheCallersTab_WhenTheTaskIsClosed(t *testing.T) {
	f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), nil)
	m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t9", "w1:p9"))
	m.CallerPane = "w1:p5"
	before := loadState(t, store)

	res, err := m.Finish(context.Background(), "shop", "fix-auth", false)
	if err != nil {
		t.Fatal(err)
	}

	assertNoTabClose(t, f)
	assertTaskRemoved(t, store, before, "shop", "fix-auth")
	if res.OwnTab != "" {
		t.Errorf("OwnTab = %q, want none for a closed task", res.OwnTab)
	}
}

func TestFinishIsolated_FromItsOwnTabRemovesTheWorktreesAndLeavesTheTab(t *testing.T) {
	e := twoRepoEnv(t)
	writeFile(t, filepath.Join(e.wt(0), "smoke.txt"), "x\n")
	e.m.CallerTab = "w1:t2"

	res, err := e.finish(true)
	if err != nil {
		t.Fatal(err)
	}

	assertCleanedUp(t, e, e.ws.Repos[0], false)
	assertCleanedUp(t, e, e.ws.Repos[1], false)
	assertTaskGone(t, e)
	assertNoTabClose(t, e.herdr)
	if res.OwnTab != "w1:t2" {
		t.Errorf("OwnTab = %q, want w1:t2", res.OwnTab)
	}
}

func TestFinishIsolated_FromItsOwnTabKeepsTheTabOpen_WhenRemovalFails(t *testing.T) {
	e := twoRepoEnv(t)
	e.m.CallerTab = "w1:t2"
	runGit(t, e.ws.Repos[0].Path, "worktree", "lock", e.wt(0))

	res, err := e.finish(false)
	if err == nil {
		t.Fatal("Finish succeeded, want the removal error")
	}

	assertTaskKept(t, e)
	assertNoTabClose(t, e.herdr)
	if res.OwnTab != "" {
		t.Errorf("OwnTab = %q, want none when the task is kept", res.OwnTab)
	}
}

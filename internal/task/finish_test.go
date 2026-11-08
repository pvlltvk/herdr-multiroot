package task

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

func finishHerdr(t *testing.T, workspaces []byte, agents []statusAgent) *fakeHerdr {
	t.Helper()
	f := newStatusHerdr(
		workspaces,
		agentListJSON(t, agents...),
		map[string][]byte{"w1": tabListJSON(t, "w1", "w1:t2", "w1:t3")},
	)
	f.handlers["tab close"] = replyWith(herdrFixture(t, "tab-close.json"))
	return f
}

func finishManager(t *testing.T, f *fakeHerdr, tasks ...Task) (*Manager, *Store) {
	t.Helper()
	m, store := newOpenManager(t, f, shopWorkspace())
	err := store.Update(func(st *State) error {
		st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
		st.Workspaces["blog"] = WorkspaceState{HerdrWorkspaceID: "w2"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range tasks {
		tasks[i].Isolated, tasks[i].Branch, tasks[i].Base, tasks[i].Dirs = false, "", nil, nil
	}
	seedTasks(t, store, tasks...)
	return m, store
}

func tabCloseCalls(f *fakeHerdr) [][]string {
	var calls [][]string
	for _, c := range f.calls {
		if len(c) >= 2 && c[0] == "tab" && c[1] == "close" {
			calls = append(calls, c)
		}
	}
	return calls
}

func assertTabClosed(t *testing.T, f *fakeHerdr, tabID string) {
	t.Helper()
	calls := tabCloseCalls(f)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0][:2], []string{"tab", "close"}) || !strings.Contains(strings.Join(calls[0], " "), tabID) {
		t.Fatalf("tab close calls = %q, want exactly one for %s", calls, tabID)
	}
}

func assertNoTabClose(t *testing.T, f *fakeHerdr) {
	t.Helper()
	if calls := tabCloseCalls(f); len(calls) != 0 {
		t.Fatalf("tab close calls = %q, want none", calls)
	}
}

func assertTaskRemoved(t *testing.T, store *Store, before *State, workspace, name string) {
	t.Helper()
	after := loadState(t, store)
	if after.Find(workspace, name) != nil {
		t.Fatalf("task %s/%s is still in state", workspace, name)
	}
	want := *before
	want.Tasks = []Task{}
	for _, tk := range before.Tasks {
		if tk.Workspace != workspace || tk.Name != name {
			want.Tasks = append(want.Tasks, tk)
		}
	}
	if !reflect.DeepEqual(*after, want) {
		t.Fatalf("state = %+v, want %+v", *after, want)
	}
}

func TestFinish_ReturnsErrTaskNotFound_WhenTaskIsNotInState(t *testing.T) {
	f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), nil)
	m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
	before := loadState(t, store)

	_, err := m.Finish(context.Background(), "shop", "missing", false)

	if !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("err = %v, want ErrTaskNotFound", err)
	}
	f.assertCalls(t)
	assertStateUnchanged(t, store, before)
}

func TestFinish_ReturnsErrTaskNotFound_WhenTaskBelongsToAnotherWorkspace(t *testing.T) {
	f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), nil)
	m, store := finishManager(t, f, statusTask("blog", "fix-auth", "w1", "w1:t2", "w1:p2"))
	before := loadState(t, store)

	_, err := m.Finish(context.Background(), "shop", "fix-auth", false)

	if !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("err = %v, want ErrTaskNotFound", err)
	}
	f.assertCalls(t)
	assertStateUnchanged(t, store, before)
}

func TestFinish_RefusesBusyAgent_WithoutForce(t *testing.T) {
	for _, status := range []string{"working", "blocked"} {
		t.Run(status, func(t *testing.T) {
			f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), []statusAgent{{pane: "w1:p2", status: status}})
			m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
			before := loadState(t, store)

			_, err := m.Finish(context.Background(), "shop", "fix-auth", false)

			if !errors.Is(err, ErrAgentBusy) {
				t.Fatalf("err = %v, want ErrAgentBusy", err)
			}
			if !strings.Contains(err.Error(), "--force") {
				t.Errorf("err = %q, want it to mention --force", err)
			}
			assertNoTabClose(t, f)
			assertStateUnchanged(t, store, before)
		})
	}
}

func TestFinish_ClosesTabAndRemovesTask_WhenBusyAgentIsForced(t *testing.T) {
	for _, status := range []string{"working", "blocked"} {
		t.Run(status, func(t *testing.T) {
			f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), []statusAgent{{pane: "w1:p2", status: status}})
			m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
			before := loadState(t, store)

			if _, err := m.Finish(context.Background(), "shop", "fix-auth", true); err != nil {
				t.Fatal(err)
			}

			assertTabClosed(t, f, "w1:t2")
			assertTaskRemoved(t, store, before, "shop", "fix-auth")
		})
	}
}

func TestFinish_ClosesTabAndRemovesTask_WhenAgentIsNotBusy(t *testing.T) {
	tests := []struct {
		name   string
		agents []statusAgent
	}{
		{"idle", []statusAgent{{pane: "w1:p2", status: "idle"}}},
		{"done", []statusAgent{{pane: "w1:p2", status: "done"}}},
		{"unknown", []statusAgent{{pane: "w1:p2", status: "unknown"}}},
		{"stopped", nil},
		{"stopped with another pane's agent", []statusAgent{{pane: "w1:p3", status: "working"}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), tc.agents)
			m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
			before := loadState(t, store)

			if _, err := m.Finish(context.Background(), "shop", "fix-auth", false); err != nil {
				t.Fatal(err)
			}

			assertTabClosed(t, f, "w1:t2")
			assertTaskRemoved(t, store, before, "shop", "fix-auth")
		})
	}
}

func TestFinish_RefusesWithoutForce_WhenAnotherPaneInTheTabIsBusy(t *testing.T) {
	tests := []struct {
		name string
		root []statusAgent
		tab  string
	}{
		{"root idle", []statusAgent{{pane: "w1:p2", status: "idle"}}, "working"},
		{"root done, which outranks working in ls", []statusAgent{{pane: "w1:p2", status: "done"}}, "working"},
		{"root done, split blocked", []statusAgent{{pane: "w1:p2", status: "done"}}, "blocked"},
		{"root agent gone", nil, "working"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), tc.root)
			f.handlers["tab list"] = replyWith(listJSON(t, "tabs", []map[string]any{{"tab_id": "w1:t2", "workspace_id": "w1", "agent_status": tc.tab}}))
			m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
			before := loadState(t, store)

			_, err := m.Finish(context.Background(), "shop", "fix-auth", false)

			if !errors.Is(err, ErrAgentBusy) {
				t.Fatalf("err = %v, want ErrAgentBusy", err)
			}
			assertNoTabClose(t, f)
			assertStateUnchanged(t, store, before)
		})
	}
}

func TestFinish_RemovesTaskWithoutClosingTab_WhenTaskIsClosed(t *testing.T) {
	tests := []struct {
		name       string
		workspaces []byte
		task       Task
	}{
		{"tab missing from tab list", workspaceListJSON(t, "w1=shop"), statusTask("shop", "fix-auth", "w1", "w1:t9", "w1:p9")},
		{"herdr workspace not listed", workspaceListJSON(t, "w7=shop"), statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2")},
		{"herdr workspace id reused by another workspace", workspaceListJSON(t, "w1=blog"), statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2")},
		{"empty herdr ids", workspaceListJSON(t, "w1=shop"), statusTask("shop", "fix-auth", "", "", "")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := finishHerdr(t, tc.workspaces, []statusAgent{{pane: "w1:p2", status: "working"}})
			m, store := finishManager(t, f, tc.task)
			before := loadState(t, store)

			if _, err := m.Finish(context.Background(), "shop", "fix-auth", false); err != nil {
				t.Fatal(err)
			}

			assertNoTabClose(t, f)
			assertTaskRemoved(t, store, before, "shop", "fix-auth")
		})
	}
}

func TestFinish_RemovesTask_WhenTabVanishesBeforeClose(t *testing.T) {
	f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), []statusAgent{{pane: "w1:p2", status: "idle"}})
	f.handlers["tab close"] = failWith(herdrFixture(t, "tab-close-missing.stderr"))
	m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
	before := loadState(t, store)

	if _, err := m.Finish(context.Background(), "shop", "fix-auth", false); err != nil {
		t.Fatal(err)
	}

	assertTabClosed(t, f, "w1:t2")
	assertTaskRemoved(t, store, before, "shop", "fix-auth")
}

func TestFinish_KeepsTask_WhenTabCloseFailsOtherwise(t *testing.T) {
	f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), []statusAgent{{pane: "w1:p2", status: "idle"}})
	f.handlers["tab close"] = failWith(herdrFixture(t, "ui-busy.stderr"))
	m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
	before := loadState(t, store)

	_, err := m.Finish(context.Background(), "shop", "fix-auth", false)

	if err == nil {
		t.Fatal("err = nil, want the tab close failure")
	}
	assertStateUnchanged(t, store, before)
}

func TestFinish_ReturnsErrServerUnreachable_WhenHerdrIsDown(t *testing.T) {
	f := finishHerdr(t, nil, nil)
	f.handlers["workspace list"] = failWith(herdrFixture(t, "server-down.stderr"))
	m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
	before := loadState(t, store)

	_, err := m.Finish(context.Background(), "shop", "fix-auth", true)

	if !errors.Is(err, herdr.ErrServerUnreachable) {
		t.Fatalf("err = %v, want herdr.ErrServerUnreachable", err)
	}
	assertNoTabClose(t, f)
	assertStateUnchanged(t, store, before)
}

func TestFinish_LeavesOtherTasksAndWorkspacesUntouched(t *testing.T) {
	f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), []statusAgent{{pane: "w1:p2", status: "idle"}})
	m, store := finishManager(t, f,
		statusTask("shop", "add-cache", "w1", "w1:t3", "w1:p3"),
		statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"),
		statusTask("blog", "fix-auth", "w2", "w2:t2", "w2:p2"),
		statusTask("shop", "zzz", "w1", "w1:t4", "w1:p4"),
	)
	before := loadState(t, store)

	if _, err := m.Finish(context.Background(), "shop", "fix-auth", false); err != nil {
		t.Fatal(err)
	}

	assertTabClosed(t, f, "w1:t2")
	assertTaskRemoved(t, store, before, "shop", "fix-auth")
	after := loadState(t, store)
	if len(after.Tasks) != 3 || after.Find("blog", "fix-auth") == nil {
		t.Fatalf("tasks = %+v, want the other three kept", after.Tasks)
	}
	if !reflect.DeepEqual(after.Workspaces, before.Workspaces) {
		t.Fatalf("workspaces = %+v, want %+v", after.Workspaces, before.Workspaces)
	}
}

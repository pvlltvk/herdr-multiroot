package task

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func homeTab(label string, number, panes int) map[string]any {
	return map[string]any{"tab_id": "w1:t1", "workspace_id": "w1", "label": label, "number": number, "pane_count": panes}
}

func taskTab() map[string]any {
	return map[string]any{"tab_id": "w1:t2", "workspace_id": "w1", "label": "t1", "number": 2, "pane_count": 1}
}

func hasCall(f *fakeHerdr, want ...string) bool {
	return slices.ContainsFunc(f.calls, func(c []string) bool { return slices.Equal(c, want) })
}

func TestStart_ClosesHomeTab_WhenItCreatedTheWorkspace(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))

	res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err != nil {
		t.Fatal(err)
	}

	assertTabClosed(t, f, "w1:t1")
	if len(res.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", res.Warnings)
	}
	st := loadState(t, store)
	if got := st.Workspaces["shop"].HomeTabID; got != "" {
		t.Errorf("stored home tab = %q, want none once closed", got)
	}
	if st.Find("shop", "t1") == nil {
		t.Error("task shop/t1 was not stored")
	}
}

func TestStart_ClosesHomeTabAfterTheAgentCommandIsTyped(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, _ := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err != nil {
		t.Fatal(err)
	}

	run := slices.IndexFunc(f.calls, func(c []string) bool { return c[0] == "pane" && c[1] == "run" })
	closed := slices.IndexFunc(f.calls, func(c []string) bool { return c[0] == "tab" && c[1] == "close" })
	if run < 0 || closed < run {
		t.Fatalf("pane run at %d, tab close at %d in %q, want the close after the run", run, closed, f.calls)
	}
}

func TestStart_KeepsHomeTab_WhenCallerRunsInIt(t *testing.T) {
	tests := []struct {
		name string
		set  func(m *Manager, f *fakeHerdr)
	}{
		{"caller tab", func(m *Manager, _ *fakeHerdr) { m.CallerTab = "w1:t1" }},
		{"caller pane", func(m *Manager, f *fakeHerdr) {
			m.CallerPane = "w1:p1"
			f.handlers["pane list"] = replyWith(paneListJSON(t, "w1:p1=w1:t1"))
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeHerdr{handlers: startHandlers(t)}
			m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
			tc.set(m, f)

			res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
			if err != nil {
				t.Fatal(err)
			}

			assertNoTabClose(t, f)
			if len(res.Warnings) != 0 {
				t.Errorf("warnings = %q, want none", res.Warnings)
			}
			if got := loadState(t, store).Workspaces["shop"].HomeTabID; got != "w1:t1" {
				t.Errorf("stored home tab = %q, want it kept for a later start", got)
			}
		})
	}
}

func TestStart_WarnsAndKeepsTask_WhenHomeTabCloseFails(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	f.handlers["tab close"] = failWith([]byte(`{"id":"cli:tab:close","error":{"code":"internal","message":"boom"}}`))
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))

	res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err != nil {
		t.Fatal(err)
	}

	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "home tab") {
		t.Errorf("warnings = %q, want one about the home tab", res.Warnings)
	}
	st := loadState(t, store)
	if st.Find("shop", "t1") == nil {
		t.Error("task shop/t1 was not kept")
	}
	if got := st.Workspaces["shop"].HomeTabID; got != "w1:t1" {
		t.Errorf("stored home tab = %q, want it kept so a later start retries", got)
	}
}

func TestStart_DoesNotLookForHomeTabAgain_WhenSecondTask(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, _ := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err != nil {
		t.Fatal(err)
	}
	f.calls = nil

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t2"}); err != nil {
		t.Fatal(err)
	}

	assertNoTabClose(t, f)
	if hasCall(f, "tab", "list", "--workspace", "w1") {
		t.Errorf("second start listed tabs: %q", f.calls)
	}
}

func TestStart_LeavesTabAlone_WhenItIsNotAnIdleHomeShell(t *testing.T) {
	tests := []struct {
		name string
		tabs []map[string]any
	}{
		{"renamed", []map[string]any{homeTab("notes", 1, 1), taskTab()}},
		{"split into panes", []map[string]any{homeTab("home", 1, 2), taskTab()}},
		{"not the first tab", []map[string]any{homeTab("home", 2, 1), taskTab()}},
		{"other tabs exist", []map[string]any{homeTab("home", 1, 1), {"tab_id": "w1:t9", "label": "scratch", "number": 3, "pane_count": 1}, taskTab()}},
		{"already gone", []map[string]any{taskTab()}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeHerdr{handlers: startHandlers(t)}
			f.handlers["tab list"] = replyWith(listJSON(t, "tabs", tc.tabs))
			m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))

			res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
			if err != nil {
				t.Fatal(err)
			}

			assertNoTabClose(t, f)
			if len(res.Warnings) != 0 {
				t.Errorf("warnings = %q, want none", res.Warnings)
			}
			if got := loadState(t, store).Workspaces["shop"].HomeTabID; got != "" {
				t.Errorf("stored home tab = %q, want it forgotten", got)
			}
		})
	}
}

func TestStart_LeavesUnknownHomeTabAlone_WhenWorkspaceWasOpenedBefore(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	err := store.Update(func(st *State) error {
		st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err != nil {
		t.Fatal(err)
	}

	assertNoTabClose(t, f)
	if hasCall(f, "tab", "list", "--workspace", "w1") {
		t.Errorf("listed tabs without a known home tab: %q", f.calls)
	}
}

func TestStart_KeepsHomeTab_WhenTypingTheCommandFails(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	f.handlers["pane run"] = failWith([]byte(`{"id":"cli:pane:run","error":{"code":"internal","message":"boom"}}`))
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err == nil {
		t.Fatal("expected error")
	}

	if hasCall(f, "tab", "close", "w1:t1") {
		t.Errorf("closed the home tab of a failed start: %q", f.calls)
	}
	if got := loadState(t, store).Workspaces["shop"].HomeTabID; got != "w1:t1" {
		t.Errorf("stored home tab = %q, want w1:t1", got)
	}
}

func TestOpen_StoresHomeTabID(t *testing.T) {
	f := &fakeHerdr{handlers: createHandlers(t)}
	m, store := newOpenManager(t, f, shopWorkspace())

	if _, err := m.Open(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}

	if got := loadState(t, store).Workspaces["shop"].HomeTabID; got != "w1:t1" {
		t.Errorf("stored home tab = %q, want w1:t1", got)
	}
	if hasCall(f, "tab", "close", "w1:t1") {
		t.Errorf("open closed the home tab: %q", f.calls)
	}
}

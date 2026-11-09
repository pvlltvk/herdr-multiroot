package task

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func seedWorkspaceIDs(t *testing.T, s *Store, ids map[string]string) {
	t.Helper()
	err := s.Update(func(st *State) error {
		for name, id := range ids {
			st.Workspaces[name] = WorkspaceState{HerdrWorkspaceID: id}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func viewsByName(views []WorkspaceView) map[string]WorkspaceView {
	m := map[string]WorkspaceView{}
	for _, v := range views {
		m[v.Workspace.Name] = v
	}
	return m
}

func taskNames(v WorkspaceView) []string {
	var names []string
	for _, ts := range v.Tasks {
		names = append(names, ts.Name)
	}
	return names
}

func overviewManager(t *testing.T, f *fakeHerdr, names ...string) (*Manager, *Store) {
	t.Helper()
	m, store := newOpenManager(t, f, shopWorkspace())
	files := mapWorkspaces{}
	for _, n := range names {
		files[n] = workspace.Workspace{Name: n, Repos: []workspace.Repo{{Path: "/src/" + n}}}
	}
	m.Workspaces = files
	return m, store
}

func TestOverview_ListsWorkspacesSortedByName(t *testing.T) {
	f := newStatusHerdr(workspaceListJSON(t), agentListJSON(t), map[string][]byte{})
	m, _ := overviewManager(t, f, "shop", "blog", "infra")

	got, err := m.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, v := range got {
		names = append(names, v.Workspace.Name)
	}
	if want := []string{"blog", "infra", "shop"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %q, want %q", names, want)
	}
	for _, v := range got {
		if v.Missing || v.Open || v.Status != "" || len(v.Tasks) != 0 {
			t.Fatalf("view = %+v, want a closed workspace file without tasks", v)
		}
	}
}

func TestOverview_MarksOpen_WhenStoredIDIsListedWithWorkspaceLabel(t *testing.T) {
	tests := []struct {
		name   string
		listed []string
		stored map[string]string
		want   bool
	}{
		{"stored id listed with its label", []string{"w1=shop"}, map[string]string{"shop": "w1"}, true},
		{"no stored id", []string{"w1=shop"}, nil, false},
		{"stored id listed under another label", []string{"w1=blog"}, map[string]string{"shop": "w1"}, false},
		{"stored id not listed", []string{"w2=shop"}, map[string]string{"shop": "w1"}, false},
		{"nothing listed", nil, map[string]string{"shop": "w1"}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newStatusHerdr(workspaceListJSON(t, tc.listed...), agentListJSON(t), map[string][]byte{})
			m, store := overviewManager(t, f, "shop")
			seedWorkspaceIDs(t, store, tc.stored)

			got, err := m.Overview(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0].Open != tc.want {
				t.Fatalf("views = %+v, want one with Open = %v", got, tc.want)
			}
			if wantID := map[bool]string{true: "w1"}[tc.want]; got[0].HerdrID != wantID {
				t.Errorf("HerdrID = %q, want %q", got[0].HerdrID, wantID)
			}
		})
	}
}

func TestOverview_ShowsMissingRowWithOnlyName_WhenWorkspaceFileIsGone(t *testing.T) {
	f := newStatusHerdr(workspaceListJSON(t), agentListJSON(t), map[string][]byte{})
	m, store := overviewManager(t, f, "shop")
	seedTasks(t, store, statusTask("ghost", "a", "w9", "w9:t1", "w9:p1"))

	got, err := m.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	byName := viewsByName(got)
	if len(got) != 2 {
		t.Fatalf("views = %+v, want shop and ghost", got)
	}
	ghost := byName["ghost"]
	if !ghost.Missing {
		t.Fatalf("ghost = %+v, want Missing", ghost)
	}
	if want := (workspace.Workspace{Name: "ghost"}); !reflect.DeepEqual(ghost.Workspace, want) {
		t.Fatalf("ghost workspace = %+v, want only the name", ghost.Workspace)
	}
	if !reflect.DeepEqual(taskNames(ghost), []string{"a"}) || ghost.Status != StatusClosed {
		t.Fatalf("ghost = %+v, want task a with status closed", ghost)
	}
	if byName["shop"].Missing {
		t.Fatalf("shop = %+v, want not Missing", byName["shop"])
	}
}

func TestOverview_OrdersTasksByUrgencyThenNameAndTakesMostUrgentStatus(t *testing.T) {
	f := newStatusHerdr(
		workspaceListJSON(t, "w1=shop", "w2=infra"),
		agentListJSON(t,
			statusAgent{"w1:p1", "idle"},
			statusAgent{"w1:p2", "blocked"},
			statusAgent{"w1:p3", "working"},
			statusAgent{"w1:p4", "blocked"},
			statusAgent{"w2:p5", "working"},
			statusAgent{"w2:p6", "idle"},
		),
		map[string][]byte{
			"w1": tabListJSON(t, "w1", "w1:t1", "w1:t2", "w1:t3", "w1:t4"),
			"w2": tabListJSON(t, "w2", "w2:t5", "w2:t6"),
		},
	)
	m, store := overviewManager(t, f, "shop", "infra", "empty")
	seedWorkspaceIDs(t, store, map[string]string{"shop": "w1", "infra": "w2"})
	seedTasks(t, store,
		statusTask("shop", "idle", "w1", "w1:t1", "w1:p1"),
		statusTask("shop", "zed", "w1", "w1:t2", "w1:p2"),
		statusTask("shop", "working", "w1", "w1:t3", "w1:p3"),
		statusTask("shop", "amy", "w1", "w1:t4", "w1:p4"),
		statusTask("infra", "build", "w2", "w2:t5", "w2:p5"),
		statusTask("infra", "docs", "w2", "w2:t6", "w2:p6"),
	)

	got, err := m.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	byName := viewsByName(got)
	shop, infra, empty := byName["shop"], byName["infra"], byName["empty"]
	if want := []string{"amy", "zed", "working", "idle"}; !reflect.DeepEqual(taskNames(shop), want) {
		t.Fatalf("shop tasks = %q, want %q", taskNames(shop), want)
	}
	if shop.Status != "blocked" {
		t.Fatalf("shop status = %q, want blocked", shop.Status)
	}
	if want := []string{"build", "docs"}; !reflect.DeepEqual(taskNames(infra), want) {
		t.Fatalf("infra tasks = %q, want %q", taskNames(infra), want)
	}
	if infra.Status != "working" {
		t.Fatalf("infra status = %q, want working", infra.Status)
	}
	if empty.Status != "" || len(empty.Tasks) != 0 {
		t.Fatalf("empty = %+v, want no status and no tasks", empty)
	}
	if shop.Tasks[0].Status != "blocked" || shop.Tasks[3].Status != "idle" {
		t.Fatalf("shop tasks = %+v, want live statuses kept", shop.Tasks)
	}
}

func TestOverview_ReturnsError_WhenWorkspaceListFails(t *testing.T) {
	f := &fakeHerdr{handlers: map[string]herdrHandler{
		"workspace list": failWith(herdrFixture(t, "server-down.stderr")),
	}}
	m, store := overviewManager(t, f, "shop")
	seedWorkspaceIDs(t, store, map[string]string{"shop": "w1"})
	seedTasks(t, store, statusTask("shop", "a", "w1", "w1:t1", "w1:p1"))

	got, err := m.Overview(context.Background())
	if !errors.Is(err, herdr.ErrServerUnreachable) {
		t.Fatalf("err = %v, want herdr.ErrServerUnreachable", err)
	}
	if got != nil {
		t.Fatalf("views = %+v, want nil", got)
	}
}

func focusHerdr(t *testing.T, workspaces []byte, tabs map[string][]byte) *fakeHerdr {
	t.Helper()
	f := newStatusHerdr(workspaces, agentListJSON(t), tabs)
	f.handlers["workspace focus"] = replyWith(herdrFixture(t, "tab-focus.json"))
	f.handlers["tab focus"] = replyWith(herdrFixture(t, "tab-focus.json"))
	return f
}

func assertNoFocusCalls(t *testing.T, f *fakeHerdr) {
	t.Helper()
	for _, c := range f.calls {
		if len(c) >= 2 && c[1] == "focus" {
			t.Fatalf("unexpected focus call %q in %q", c, f.calls)
		}
	}
}

func TestFocusTask_FocusesWorkspaceThenTab_WhenTaskIsOpen(t *testing.T) {
	f := focusHerdr(t,
		workspaceListJSON(t, "w1=shop"),
		map[string][]byte{"w1": tabListJSON(t, "w1", "w1:t1", "w1:t2")},
	)
	m, store := newOpenManager(t, f, shopWorkspace())
	seedWorkspaceIDs(t, store, map[string]string{"shop": "w1"})
	seedTasks(t, store, statusTask("shop", "a", "w1", "w1:t2", "w1:p2"))

	if err := m.FocusTask(context.Background(), "shop", "a"); err != nil {
		t.Fatal(err)
	}

	if len(f.calls) < 2 {
		t.Fatalf("herdr calls = %q, want the two focus calls", f.calls)
	}
	want := [][]string{{"workspace", "focus", "w1"}, {"tab", "focus", "w1:t2"}}
	if got := f.calls[len(f.calls)-2:]; !reflect.DeepEqual(got, want) {
		t.Fatalf("last herdr calls = %q, want %q", got, want)
	}
}

func TestFocusTask_ReturnsErrTabClosed_WhenTaskCannotBeFocused(t *testing.T) {
	tests := []struct {
		name       string
		workspaces []byte
		tabs       map[string][]byte
	}{
		{
			"tab gone from the workspace",
			workspaceListJSON(t, "w1=shop"),
			map[string][]byte{"w1": tabListJSON(t, "w1", "w1:t1")},
		},
		{
			"workspace id reused by another label",
			workspaceListJSON(t, "w1=blog"),
			map[string][]byte{"w1": tabListJSON(t, "w1", "w1:t2")},
		},
		{
			"workspace not listed",
			workspaceListJSON(t, "w2=shop"),
			map[string][]byte{"w2": tabListJSON(t, "w2", "w2:t2")},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := focusHerdr(t, tc.workspaces, tc.tabs)
			m, store := newOpenManager(t, f, shopWorkspace())
			seedWorkspaceIDs(t, store, map[string]string{"shop": "w1"})
			seedTasks(t, store, statusTask("shop", "a", "w1", "w1:t2", "w1:p2"))

			err := m.FocusTask(context.Background(), "shop", "a")
			if !errors.Is(err, ErrTabClosed) {
				t.Fatalf("err = %v, want ErrTabClosed", err)
			}
			assertNoFocusCalls(t, f)
		})
	}
}

func TestFocusTask_ReturnsErrTaskNotFound_WhenTaskIsUnknown(t *testing.T) {
	f := focusHerdr(t, workspaceListJSON(t, "w1=shop"), map[string][]byte{"w1": tabListJSON(t, "w1", "w1:t2")})
	m, store := newOpenManager(t, f, shopWorkspace())
	seedWorkspaceIDs(t, store, map[string]string{"shop": "w1"})
	seedTasks(t, store, statusTask("shop", "a", "w1", "w1:t2", "w1:p2"))

	for _, name := range []string{"nope", ""} {
		err := m.FocusTask(context.Background(), "shop", name)
		if !errors.Is(err, ErrTaskNotFound) {
			t.Fatalf("task %q: err = %v, want ErrTaskNotFound", name, err)
		}
	}
	err := m.FocusTask(context.Background(), "other", "a")
	if !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("other workspace: err = %v, want ErrTaskNotFound", err)
	}
	assertNoFocusCalls(t, f)
}

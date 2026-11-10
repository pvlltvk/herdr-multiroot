package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func repos(n int) []workspace.Repo {
	r := make([]workspace.Repo, n)
	for i := range r {
		r[i] = workspace.Repo{Path: fmt.Sprintf("/src/repo%d", i)}
	}
	return r
}

func taskStatus(ws, name, agent string, isolated bool, status string) task.Status {
	return task.Status{Workspace: ws, Name: name, Agent: agent, Isolated: isolated, Status: status}
}

// treeViews is the tree from the design doc: shop open with two tasks,
// infra not open.
func treeViews() []task.WorkspaceView {
	return []task.WorkspaceView{
		{
			Workspace: workspace.Workspace{Name: "infra", Repos: repos(3)},
		},
		{
			Workspace: workspace.Workspace{Name: "shop", Repos: repos(2)},
			Open:      true, HerdrID: "w1", Status: "blocked",
			Tasks: []task.Status{
				taskStatus("shop", "fix-auth", "claude", true, "blocked"),
				taskStatus("shop", "add-cache", "codex", false, "idle"),
			},
		},
	}
}

func newTestTree(t *testing.T, o TreeOptions, views []task.WorkspaceView, width, height int) *treeModel {
	t.Helper()
	if o.Overview == nil {
		o.Overview = func(context.Context) ([]task.WorkspaceView, error) { return views, nil }
	}
	m := newTree(o)
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m.Update(overviewMsg{views: views})
	return m
}

func keyCode(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

func ctrlC() tea.KeyPressMsg { return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl} }

func lines(m tea.Model) []string {
	return strings.Split(strings.TrimRight(view(m), "\n"), "\n")
}

// line returns the rendered line that starts with prefix after the cursor
// column.
func line(t *testing.T, m tea.Model, prefix string) string {
	t.Helper()
	for _, l := range lines(m) {
		if len(l) >= 2 && strings.HasPrefix(l[2:], prefix) {
			return l
		}
	}
	t.Fatalf("no line starting with %q in\n%s", prefix, view(m))
	return ""
}

func selected(t *testing.T, m tea.Model) string {
	t.Helper()
	for _, l := range lines(m) {
		if strings.HasPrefix(l, "> ") {
			return strings.TrimSpace(l[2:])
		}
	}
	t.Fatalf("no selected row in\n%s", view(m))
	return ""
}

func assertFitsIn(t *testing.T, m tea.Model, width, height int) {
	t.Helper()
	ls := lines(m)
	if len(ls) > height {
		t.Errorf("%d lines, want at most %d:\n%s", len(ls), height, view(m))
	}
	for _, l := range ls {
		if n := utf8.RuneCountInString(l); n > width {
			t.Errorf("line %q is %d wide, want at most %d", l, n, width)
		}
	}
}

func TestTreeRendersWorkspacesAndTasks(t *testing.T) {
	m := newTestTree(t, TreeOptions{}, treeViews(), 80, 24)

	rows := []struct{ left, right string }{
		{"infra (3 repos)", "· not open"},
		{"shop (2 repos)", "● blocked"},
		{"  ├ fix-auth  claude  isolated", "● blocked"},
		{"  └ add-cache  codex", "○ idle"},
	}
	for _, r := range rows {
		l := line(t, m, r.left)
		if !strings.HasSuffix(l, r.right) {
			t.Errorf("row %q = %q, want it to end with %q", r.left, l, r.right)
		}
	}
	if got := selected(t, m); !strings.HasPrefix(got, "infra") {
		t.Errorf("selected %q, want the first row", got)
	}
	assertFitsIn(t, m, 80, 24)
}

func TestTreeRowStatuses(t *testing.T) {
	views := []task.WorkspaceView{
		{Workspace: workspace.Workspace{Name: "a", Repos: repos(1)}, Open: true, HerdrID: "w1"},
		{Workspace: workspace.Workspace{Name: "b"}, Missing: true, Status: "closed", Tasks: []task.Status{taskStatus("b", "gone", "claude", false, "closed")}},
		{Workspace: workspace.Workspace{Name: "c", Repos: repos(1)}, Open: true, HerdrID: "w3", Status: "working", Tasks: []task.Status{
			taskStatus("c", "w", "claude", false, "working"),
			taskStatus("c", "d", "claude", false, "done"),
			taskStatus("c", "s", "claude", false, "stopped"),
		}},
	}
	m := newTestTree(t, TreeOptions{}, views, 80, 24)

	for left, right := range map[string]string{
		"a (1 repo)": "○ open",
		"b":          "! missing",
		"  └ gone":   "· closed",
		"c (1 repo)": "● working",
		"  ├ w  ":    "● working",
		"  ├ d  ":    "● done",
		"  └ s  ":    "○ stopped",
	} {
		if l := line(t, m, left); !strings.HasSuffix(l, right) {
			t.Errorf("row %q = %q, want it to end with %q", left, l, right)
		}
	}
}

func TestTreeSelectsTheFocusedWorkspace(t *testing.T) {
	views := treeViews()
	m := newTestTree(t, TreeOptions{FocusedHerdrWorkspace: "w1"}, views, 80, 24)
	if got := selected(t, m); !strings.HasPrefix(got, "shop") {
		t.Errorf("selected %q, want shop", got)
	}

	m = newTestTree(t, TreeOptions{FocusedHerdrWorkspace: "w9"}, views, 80, 24)
	if got := selected(t, m); !strings.HasPrefix(got, "infra") {
		t.Errorf("selected %q, want the first row when the focused workspace is not multiroot's", got)
	}
}

func TestTreeMovesTheSelection(t *testing.T) {
	m := newTestTree(t, TreeOptions{}, treeViews(), 80, 24)

	steps := []struct {
		key  tea.KeyPressMsg
		want string
	}{
		{press("j"), "shop"},
		{keyCode(tea.KeyDown), "├ fix-auth"},
		{press("j"), "└ add-cache"},
		{press("j"), "└ add-cache"},
		{press("k"), "├ fix-auth"},
		{keyCode(tea.KeyUp), "shop"},
		{press("k"), "infra"},
		{press("k"), "infra"},
	}
	for i, s := range steps {
		m.Update(s.key)
		if got := selected(t, m); !strings.HasPrefix(got, s.want) {
			t.Fatalf("after step %d (%s): selected %q, want %q", i, s.key, got, s.want)
		}
	}
}

func TestTreeShowsAHintWithoutWorkspaces(t *testing.T) {
	m := newTestTree(t, TreeOptions{}, nil, 80, 24)

	out := view(m)
	for _, want := range []string{"No workspaces yet", "n", "new workspace", "i", "import"} {
		if !strings.Contains(out, want) {
			t.Errorf("view does not contain %q:\n%s", want, out)
		}
	}
}

func TestTreeScrollsToKeepTheSelectionVisible(t *testing.T) {
	var views []task.WorkspaceView
	for i := range 10 {
		name := fmt.Sprintf("ws%02d", i)
		views = append(views, task.WorkspaceView{
			Workspace: workspace.Workspace{Name: name, Repos: repos(1)},
			Open:      true, HerdrID: name, Status: "idle",
			Tasks: []task.Status{taskStatus(name, "task", "claude", false, "idle")},
		})
	}
	m := newTestTree(t, TreeOptions{}, views, 40, 12)

	assertFitsIn(t, m, 40, 12)
	if !strings.Contains(view(m), "↓") {
		t.Errorf("no marker for rows below:\n%s", view(m))
	}
	for i := range 19 {
		m.Update(press("j"))
		assertFitsIn(t, m, 40, 12)
		want := fmt.Sprintf("ws%02d", (i+1)/2)
		if i%2 == 0 {
			want = "└ task"
		}
		if got := selected(t, m); !strings.HasPrefix(got, want) {
			t.Fatalf("after %d moves: selected %q, want %q:\n%s", i+1, got, want, view(m))
		}
	}
	if !strings.Contains(view(m), "↑") {
		t.Errorf("no marker for rows above:\n%s", view(m))
	}
	if got := selected(t, m); !strings.HasPrefix(got, "└ task") {
		t.Errorf("selected %q, want the last task", got)
	}
}

func TestTreeHelp(t *testing.T) {
	m := newTestTree(t, TreeOptions{}, treeViews(), 80, 24)

	m.Update(press("?"))
	out := view(m)
	for _, want := range []string{"enter", "start", "new", "import", "edit", "delete", "finish", "quit"} {
		if !strings.Contains(out, want) {
			t.Errorf("help does not mention %q:\n%s", want, out)
		}
	}
	if _, cmd := m.Update(press("esc")); isQuit(cmd) {
		t.Fatal("esc in the help quit the popup, want it to close the help")
	}
	if strings.Contains(view(m), "finish") && !strings.Contains(view(m), "infra") {
		t.Errorf("help still shown after esc:\n%s", view(m))
	}
	selected(t, m)
}

func TestTreeQuits(t *testing.T) {
	for name, k := range map[string]tea.KeyPressMsg{"q": press("q"), "esc": press("esc"), "ctrl+c": ctrlC()} {
		t.Run(name, func(t *testing.T) {
			m := newTestTree(t, TreeOptions{}, treeViews(), 80, 24)
			if _, cmd := m.Update(k); !isQuit(cmd) {
				t.Errorf("%s did not quit", name)
			}
		})
	}
}

func TestTreeFitsAPopupWithRoomForTwoRowsOrFewer(t *testing.T) {
	var views []task.WorkspaceView
	for i := range 4 {
		views = append(views, task.WorkspaceView{Workspace: workspace.Workspace{Name: fmt.Sprintf("ws%02d", i), Repos: repos(1)}})
	}
	for _, h := range []int{5, 6, 7} {
		t.Run(strconv.Itoa(h), func(t *testing.T) {
			m := newTestTree(t, TreeOptions{}, views, 40, h)
			for range views {
				assertFitsIn(t, m, 40, h)
				m.Update(press("j"))
			}
			assertFitsIn(t, m, 40, h)
		})
	}
}

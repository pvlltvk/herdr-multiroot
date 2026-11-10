package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// paneReader answers ReadPane with "<pane> line N" lines and records the
// panes read.
type paneReader struct {
	mu    sync.Mutex
	panes []string
	lines []int
	n     int // lines in each answer
}

func (r *paneReader) read(_ context.Context, pane string, lines int) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.panes = append(r.panes, pane)
	r.lines = append(r.lines, lines)
	n := r.n
	if n == 0 {
		n = 3
	}
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s line %d", pane, i+1)
	}
	return strings.Join(out, "\n"), nil
}

func (r *paneReader) read0() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.panes)
}

func repoStates(_ context.Context, w workspace.Workspace) []task.RepoState {
	if w.Name != "shop" {
		return []task.RepoState{{Name: "infra", Path: "/src/infra", Branch: "main"}}
	}
	return []task.RepoState{
		{Name: "api", Path: "~/src/api", Branch: "main", Dirty: true},
		{Name: "web", Path: "~/src/web", Missing: true},
	}
}

// detailViews is treeViews with panes, dirs and a branch for the tasks.
func detailViews() []task.WorkspaceView {
	views := treeViews()
	fix := &views[1].Tasks[0]
	fix.Branch = "multiroot/shop/fix-auth"
	fix.Dirs = []string{"/data/worktrees/shop/fix-auth/api", "/data/worktrees/shop/fix-auth/web"}
	fix.Herdr = task.HerdrRef{WorkspaceID: "w1", TabID: "w1:t2", PaneID: "w1:p2"}
	cache := &views[1].Tasks[1]
	cache.Dirs = []string{"/src/api", "/src/web"}
	cache.Herdr = task.HerdrRef{WorkspaceID: "w1", TabID: "w1:t3", PaneID: "w1:p3"}
	return views
}

func detailTree(t *testing.T, r *paneReader, width, height int) *treeModel {
	t.Helper()
	return newTestTree(t, TreeOptions{RepoStates: repoStates, ReadPane: r.read, PreviewEvery: time.Millisecond}, detailViews(), width, height)
}

func TestDetailsShowTheSelectedWorkspacesRepos(t *testing.T) {
	m := detailTree(t, &paneReader{}, 120, 30)

	_, cmd := m.Update(press("j"))
	m.Update(runUntil[reposMsg](t, cmd))
	out := view(m)
	for _, want := range []string{"api", "~/src/api", "main *", "web", "~/src/web", "missing"} {
		if !strings.Contains(out, want) {
			t.Errorf("shop's details do not contain %q:\n%s", want, out)
		}
	}

	_, cmd = m.Update(press("k"))
	m.Update(runUntil[reposMsg](t, cmd))
	out = view(m)
	if !strings.Contains(out, "/src/infra") || strings.Contains(out, "~/src/api") {
		t.Errorf("infra's details not shown in place of shop's:\n%s", out)
	}
}

func TestDetailsShowTheSelectedTaskAndReadOnlyItsPane(t *testing.T) {
	r := &paneReader{}
	m := detailTree(t, r, 120, 30)
	m.Update(press("j"))

	_, cmd := m.Update(press("j"))
	m.Update(runUntil[previewMsg](t, cmd))

	out := view(m)
	for _, want := range []string{"fix-auth", "claude", "isolated", "blocked", "multiroot/shop/fix-auth", "/data/worktrees/shop/fix-auth/api", "w1:p2 line 3"} {
		if !strings.Contains(out, want) {
			t.Errorf("details do not contain %q:\n%s", want, out)
		}
	}
	if got := r.read0(); !slices.Equal(got, []string{"w1:p2"}) || r.lines[0] != 20 {
		t.Errorf("panes read = %q (lines %v), want only w1:p2, 20 lines", got, r.lines)
	}
}

func TestDetailsDropAPreviewOfAPreviouslySelectedTask(t *testing.T) {
	r := &paneReader{}
	m := detailTree(t, r, 120, 30)
	m.Update(press("j"))
	_, cmd := m.Update(press("j"))
	stale := runUntil[previewMsg](t, cmd)

	_, cmd = m.Update(press("j"))
	_, next := m.Update(stale)
	if next != nil {
		t.Error("a stale preview scheduled another read")
	}
	if strings.Contains(view(m), "w1:p2 line") {
		t.Errorf("stale preview of fix-auth shown for add-cache:\n%s", view(m))
	}
	m.Update(runUntil[previewMsg](t, cmd))
	if !strings.Contains(view(m), "w1:p3 line 1") {
		t.Errorf("add-cache's preview not shown:\n%s", view(m))
	}
}

func TestDetailsRefreshThePreviewOfTheSelectedTask(t *testing.T) {
	r := &paneReader{}
	m := detailTree(t, r, 120, 30)
	m.Update(press("j"))
	_, cmd := m.Update(press("j"))

	_, cmd = m.Update(runUntil[previewMsg](t, cmd))
	tick := runUntil[previewTickMsg](t, cmd)
	_, cmd = m.Update(tick)
	runUntil[previewMsg](t, cmd)

	if got := r.read0(); !slices.Equal(got, []string{"w1:p2", "w1:p2"}) {
		t.Errorf("panes read = %q, want w1:p2 twice", got)
	}

	m.Update(press("k"))
	if _, cmd := m.Update(tick); cmd != nil {
		t.Error("a preview tick for a task no longer selected started a read")
	}
}

func TestDetailsOfAClosedTask(t *testing.T) {
	r := &paneReader{}
	views := detailViews()
	views[1].Tasks[0].Status = task.StatusClosed
	m := newTestTree(t, TreeOptions{RepoStates: repoStates, ReadPane: r.read, PreviewEvery: time.Millisecond}, views, 120, 30)
	m.Update(press("j"))

	_, cmd := m.Update(press("j"))

	if cmd != nil {
		if msg := cmd(); msg != nil {
			if _, ok := msg.(previewMsg); ok {
				t.Error("read the pane of a closed task")
			}
		}
	}
	if !strings.Contains(view(m), "tab closed — F to finish") {
		t.Errorf("no closed hint:\n%s", view(m))
	}
	if len(r.read0()) != 0 {
		t.Errorf("panes read = %q, want none", r.read0())
	}
}

func treeLineIndex(t *testing.T, m *treeModel, text string) int {
	t.Helper()
	for i, l := range lines(m) {
		if strings.Contains(l, text) {
			return i
		}
	}
	t.Fatalf("no line contains %q:\n%s", text, view(m))
	return -1
}

func TestDetailsSitBesideTheTreeWhenWideAndBelowOtherwise(t *testing.T) {
	r := &paneReader{}
	wide := detailTree(t, r, 120, 30)
	wide.Update(press("j"))
	_, cmd := wide.Update(press("j"))
	wide.Update(runUntil[previewMsg](t, cmd))
	if i, j := treeLineIndex(t, wide, "infra (3 repos)"), treeLineIndex(t, wide, "multiroot/shop/fix-auth"); i > j+1 || !strings.Contains(lines(wide)[j], "│") {
		t.Errorf("at 120 columns details are not beside the tree:\n%s", view(wide))
	}
	assertFitsIn(t, wide, 120, 30)

	narrow := detailTree(t, r, 80, 30)
	narrow.Update(press("j"))
	_, cmd = narrow.Update(press("j"))
	narrow.Update(runUntil[previewMsg](t, cmd))
	if last, d := treeLineIndex(t, narrow, "└ add-cache"), treeLineIndex(t, narrow, "multiroot/shop/fix-auth"); d <= last {
		t.Errorf("at 80 columns details are not below the tree:\n%s", view(narrow))
	}
	assertFitsIn(t, narrow, 80, 30)
}

func TestTreeWithDetailsFitsASmallPopup(t *testing.T) {
	var views []task.WorkspaceView
	for i := range 10 {
		name := fmt.Sprintf("ws%02d", i)
		ts := taskStatus(name, "a-task-with-a-rather-long-name", "claude", true, "working")
		ts.Branch = "multiroot/" + name + "/a-task-with-a-rather-long-name"
		ts.Dirs = []string{"/home/someone/.local/share/herdr/plugins/multiroot/worktrees/" + name + "/a-task/api"}
		ts.Herdr = task.HerdrRef{WorkspaceID: name, TabID: name + ":t1", PaneID: name + ":p1"}
		views = append(views, task.WorkspaceView{
			Workspace: workspace.Workspace{Name: name, Repos: repos(1)}, Open: true, HerdrID: name, Status: "working",
			Tasks: []task.Status{ts},
		})
	}
	r := &paneReader{n: 30}
	m := newTestTree(t, TreeOptions{RepoStates: repoStates, ReadPane: r.read, PreviewEvery: time.Millisecond}, views, 40, 12)
	m.Update(overviewMsg{err: fmt.Errorf("herdr did not answer in time: %s", strings.Repeat("x", 60))})

	var cmd tea.Cmd
	for range 13 {
		_, cmd = m.Update(press("j"))
	}
	m.Update(runUntil[previewMsg](t, cmd))

	assertFitsIn(t, m, 40, 12)
	if got := selected(t, m); !strings.HasPrefix(got, "└ a-task") {
		t.Errorf("selected %q, want the seventh task:\n%s", got, view(m))
	}
}

func TestDetailsReadTheReposAgainAfterAnEdit(t *testing.T) {
	var reads []string
	read := func(ctx context.Context, w workspace.Workspace) []task.RepoState {
		reads = append(reads, w.Name)
		return repoStates(ctx, w)
	}
	m := newTestTree(t, TreeOptions{RepoStates: read}, detailViews(), 120, 30)
	_, cmd := m.Update(press("j"))
	m.Update(runUntil[reposMsg](t, cmd))

	m.screen = newWorkspaceForm(wsFormOptions{Title: "edit workspace"})
	_, cmd = m.Update(workspaceSavedMsg{w: workspace.Workspace{Name: "shop"}})
	_, cmd = m.Update(runUntil[overviewMsg](t, cmd))
	runUntil[reposMsg](t, cmd)

	if want := []string{"shop", "shop"}; !slices.Equal(reads, want) {
		t.Errorf("repo reads = %q, want shop read again after its edit", reads)
	}
}

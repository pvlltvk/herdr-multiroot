package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

// overviewRecorder answers Overview with views or err and counts the calls.
type overviewRecorder struct {
	mu        sync.Mutex
	calls     int
	views     []task.WorkspaceView
	err       error
	deadlines []time.Duration
}

func (r *overviewRecorder) overview(ctx context.Context) ([]task.WorkspaceView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if d, ok := ctx.Deadline(); ok {
		r.deadlines = append(r.deadlines, time.Until(d))
	}
	return r.views, r.err
}

func (r *overviewRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// runUntil runs cmd and the commands it returns until it yields a message
// of type T; tea.Batch is searched in order.
func runUntil[T tea.Msg](t *testing.T, cmd tea.Cmd) T {
	t.Helper()
	var zero T
	if cmd == nil {
		t.Fatalf("no command, want one yielding %T", zero)
	}
	msg := cmd()
	if m, ok := msg.(T); ok {
		return m
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if c == nil {
				continue
			}
			if m, ok := c().(T); ok {
				return m
			}
		}
	}
	t.Fatalf("command did not yield %T", zero)
	return zero
}

func TestTreeLoadsWithATimeout(t *testing.T) {
	r := &overviewRecorder{views: treeViews()}
	m := newTree(TreeOptions{Overview: r.overview})

	msg := runUntil[overviewMsg](t, m.Init())

	if r.count() != 1 || len(msg.views) != 2 {
		t.Fatalf("calls = %d, views = %d; want one load of two workspaces", r.count(), len(msg.views))
	}
	if d := r.deadlines[0]; d <= 0 || d > loadTimeout {
		t.Errorf("load deadline in %s, want within %s", d, loadTimeout)
	}
}

func TestTreeRefreshesAfterEachLoad(t *testing.T) {
	r := &overviewRecorder{views: treeViews()}
	m := newTree(TreeOptions{Overview: r.overview, RefreshEvery: time.Millisecond})

	_, cmd := m.Update(runUntil[overviewMsg](t, m.Init()))
	tick := runUntil[refreshMsg](t, cmd)
	_, cmd = m.Update(tick)
	runUntil[overviewMsg](t, cmd)

	if r.count() != 2 {
		t.Errorf("calls = %d, want the first load and one refresh", r.count())
	}
}

func TestTreeKeepsTheRowsWhenARefreshFails(t *testing.T) {
	m := newTestTree(t, TreeOptions{RefreshEvery: time.Millisecond}, treeViews(), 80, 24)
	m.Update(press("j"))

	_, cmd := m.Update(overviewMsg{err: errors.New("herdr is not running")})

	out := view(m)
	if !strings.Contains(out, "herdr is not running") {
		t.Errorf("no error line:\n%s", out)
	}
	if got := selected(t, m); !strings.HasPrefix(got, "shop") {
		t.Errorf("selected %q, want the selection kept", got)
	}
	runUntil[refreshMsg](t, cmd)

	m.Update(overviewMsg{views: treeViews()})
	if strings.Contains(view(m), "herdr is not running") {
		t.Errorf("error line still shown after a good load:\n%s", view(m))
	}
}

func TestTreeKeepsTheSelectedRowAcrossRefreshes(t *testing.T) {
	m := newTestTree(t, TreeOptions{}, treeViews(), 80, 24)
	m.Update(press("j"))
	m.Update(press("j"))
	m.Update(press("j"))

	views := treeViews()
	views[1].Tasks[0], views[1].Tasks[1] = views[1].Tasks[1], views[1].Tasks[0]
	m.Update(overviewMsg{views: views})

	if got := selected(t, m); !strings.HasPrefix(got, "├ add-cache") {
		t.Errorf("selected %q, want add-cache, which moved up", got)
	}
}

func TestTreeNeverLoadsOnTheUIGoroutine(t *testing.T) {
	r := &overviewRecorder{views: treeViews()}
	m := newTree(TreeOptions{Overview: r.overview, RefreshEvery: time.Millisecond})
	_, cmd := m.Update(overviewMsg{views: treeViews()})
	tick := runUntil[refreshMsg](t, cmd)

	_, cmd = m.Update(tick)
	if cmd == nil {
		t.Fatal("a refresh tick started no load")
	}
	m.Update(press("j"))
	m.Update(press("j"))

	if r.count() != 0 {
		t.Errorf("Overview ran %d times inside Update, want only in commands", r.count())
	}
	if got := selected(t, m); !strings.HasPrefix(got, "├ fix-auth") {
		t.Errorf("selected %q, want keys handled while the load runs", got)
	}
	if _, cmd := m.Update(tick); cmd != nil {
		t.Error("a second tick while a load runs started another load")
	}
}

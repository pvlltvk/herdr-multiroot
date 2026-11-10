package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

// actionRecorder records the tree's open and focus calls.
type actionRecorder struct {
	mu        sync.Mutex
	calls     []string
	err       error
	deadlines []time.Duration
}

func (r *actionRecorder) record(ctx context.Context, call string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
	if d, ok := ctx.Deadline(); ok {
		r.deadlines = append(r.deadlines, time.Until(d))
	}
	return r.err
}

func (r *actionRecorder) open(ctx context.Context, name string) error {
	return r.record(ctx, "open "+name)
}

func (r *actionRecorder) focus(ctx context.Context, ws, name string) error {
	return r.record(ctx, "focus "+ws+"/"+name)
}

func (r *actionRecorder) closeTab(ctx context.Context, id string) error {
	return r.record(ctx, "close "+id)
}

func (r *actionRecorder) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func enterTree(t *testing.T, r *actionRecorder, views []task.WorkspaceView) *treeModel {
	t.Helper()
	return newTestTree(t, TreeOptions{OpenWorkspace: r.open, FocusTask: r.focus}, views, 80, 24)
}

func TestTreeEnterOpensTheWorkspaceAndQuits(t *testing.T) {
	r := &actionRecorder{}
	m := enterTree(t, r, treeViews())

	_, cmd := m.Update(press("enter"))
	if len(r.list()) != 0 {
		t.Fatalf("calls = %q inside Update, want them in the command", r.list())
	}
	_, quit := m.Update(runUntil[actionDoneMsg](t, cmd))

	if got := r.list(); !slices.Equal(got, []string{"open infra"}) {
		t.Errorf("calls = %q, want open infra", got)
	}
	if d := r.deadlines[0]; d <= 0 || d > actionTimeout {
		t.Errorf("deadline in %s, want within %s", d, actionTimeout)
	}
	if !isQuit(quit) {
		t.Error("did not quit after opening the workspace")
	}
}

func TestTreeEnterFocusesTheTasksTabAndQuits(t *testing.T) {
	r := &actionRecorder{}
	m := enterTree(t, r, treeViews())
	m.Update(press("j"))
	m.Update(press("j"))

	_, cmd := m.Update(press("enter"))
	_, quit := m.Update(runUntil[actionDoneMsg](t, cmd))

	if got := r.list(); !slices.Equal(got, []string{"focus shop/fix-auth"}) {
		t.Errorf("calls = %q, want focus shop/fix-auth", got)
	}
	if !isQuit(quit) {
		t.Error("did not quit after focusing the tab")
	}
}

func TestTreeEnterOnAClosedTaskDoesNothing(t *testing.T) {
	r := &actionRecorder{}
	views := treeViews()
	views[1].Tasks[0].Status = task.StatusClosed
	m := enterTree(t, r, views)
	m.Update(press("j"))
	m.Update(press("j"))

	_, cmd := m.Update(press("enter"))

	if cmd != nil {
		if _, ok := cmd().(actionDoneMsg); ok {
			t.Error("enter on a closed task ran an action")
		}
	}
	if len(r.list()) != 0 {
		t.Errorf("calls = %q, want none", r.list())
	}
}

func TestTreeEnterShowsAFailureAndStays(t *testing.T) {
	for name, err := range map[string]error{
		"open failed":    errors.New("herdr is not running"),
		"tab now closed": task.ErrTabClosed,
	} {
		t.Run(name, func(t *testing.T) {
			r := &actionRecorder{err: err}
			m := enterTree(t, r, treeViews())
			if name == "tab now closed" {
				m.Update(press("j"))
				m.Update(press("j"))
			}

			_, cmd := m.Update(press("enter"))
			_, next := m.Update(runUntil[actionDoneMsg](t, cmd))

			if isQuit(next) {
				t.Fatal("quit after a failed enter")
			}
			if !strings.Contains(view(m), err.Error()) {
				t.Errorf("failure not shown:\n%s", view(m))
			}
		})
	}
}

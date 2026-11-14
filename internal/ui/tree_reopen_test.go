package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

// reopenRecorder records the reopens and answers each with res and err.
type reopenRecorder struct {
	mu        sync.Mutex
	calls     []task.ReopenOpts
	deadlines []time.Duration
	res       task.ReopenResult
	err       error
	block     chan struct{}
}

func (r *reopenRecorder) reopen(ctx context.Context, o task.ReopenOpts) (task.ReopenResult, error) {
	r.mu.Lock()
	r.calls = append(r.calls, o)
	if d, ok := ctx.Deadline(); ok {
		r.deadlines = append(r.deadlines, time.Until(d))
	}
	res, err := r.res, r.err
	r.mu.Unlock()
	if r.block != nil {
		<-r.block
	}
	return res, err
}

func (r *reopenRecorder) list() []task.ReopenOpts {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

// reopenTree selects shop's fix-auth, shown with the given status.
func reopenTree(t *testing.T, r *reopenRecorder, focus *actionRecorder, status string) *treeModel {
	t.Helper()
	views := treeViews()
	views[1].Tasks[0].Status = status
	m := newTestTree(t, TreeOptions{Reopen: r.reopen, FocusTask: focus.focus, OpenWorkspace: focus.open}, views, 80, 24)
	m.Update(press("j"))
	m.Update(press("j"))
	return m
}

// runCmd runs the command and returns its message, failing when there is none.
func runCmd(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("no command")
	}
	return cmd()
}

var fixAuthReopen = task.ReopenOpts{Workspace: "shop", Task: "fix-auth"}

func TestTreeReopenEnterReopensATaskOfAnyStatus(t *testing.T) {
	for _, status := range []string{task.StatusClosed, task.StatusStopped, "idle", "working", "blocked", "done", "running"} {
		t.Run(status, func(t *testing.T) {
			r := &reopenRecorder{}
			focus := &actionRecorder{}
			m := reopenTree(t, r, focus, status)

			_, cmd := m.Update(press("enter"))
			if len(r.list()) != 0 {
				t.Fatalf("calls = %v inside Update, want them in the command", r.list())
			}
			runCmd(t, cmd)

			if got := r.list(); !slices.Equal(got, []task.ReopenOpts{fixAuthReopen}) {
				t.Errorf("reopens = %+v, want %+v", got, fixAuthReopen)
			}
			if len(r.deadlines) != 1 || r.deadlines[0] <= 0 || r.deadlines[0] > actionTimeout {
				t.Errorf("deadlines = %v, want one within %s", r.deadlines, actionTimeout)
			}
			if got := focus.list(); len(got) != 0 {
				t.Errorf("focus calls = %q, want none", got)
			}
		})
	}
}

func TestTreeReopenEnterOnAWorkspaceStillOpensIt(t *testing.T) {
	r := &reopenRecorder{}
	focus := &actionRecorder{}
	m := newTestTree(t, TreeOptions{Reopen: r.reopen, FocusTask: focus.focus, OpenWorkspace: focus.open}, treeViews(), 80, 24)

	_, cmd := m.Update(press("enter"))
	_, quit := m.Update(runUntil[actionDoneMsg](t, cmd))

	if got := focus.list(); !slices.Equal(got, []string{"open infra"}) {
		t.Errorf("calls = %q, want open infra", got)
	}
	if len(r.list()) != 0 {
		t.Errorf("reopens = %+v, want none", r.list())
	}
	if !isQuit(quit) {
		t.Error("did not quit after opening the workspace")
	}
}

func TestTreeReopenFreshKeyReopensWithFresh(t *testing.T) {
	r := &reopenRecorder{}
	m := reopenTree(t, r, &actionRecorder{}, task.StatusClosed)

	_, cmd := m.Update(press("R"))
	if len(r.list()) != 0 {
		t.Fatalf("calls = %v inside Update, want them in the command", r.list())
	}
	runCmd(t, cmd)

	want := task.ReopenOpts{Workspace: "shop", Task: "fix-auth", Fresh: true}
	if got := r.list(); !slices.Equal(got, []task.ReopenOpts{want}) {
		t.Errorf("reopens = %+v, want %+v", got, want)
	}
	if len(r.deadlines) != 1 || r.deadlines[0] <= 0 || r.deadlines[0] > actionTimeout {
		t.Errorf("deadlines = %v, want one within %s", r.deadlines, actionTimeout)
	}
}

func TestTreeReopenFreshKeyOnAWorkspaceDoesNothing(t *testing.T) {
	r := &reopenRecorder{}
	m := newTestTree(t, TreeOptions{Reopen: r.reopen}, treeViews(), 80, 24)

	_, cmd := m.Update(press("R"))
	if cmd != nil {
		cmd()
	}

	if len(r.list()) != 0 {
		t.Errorf("reopens = %+v, want none", r.list())
	}
	if strings.Contains(view(m), "Reopening") {
		t.Errorf("notice shown for a workspace row:\n%s", view(m))
	}
}

func TestTreeReopenShowsANoticeWhileRunning(t *testing.T) {
	for _, status := range []string{task.StatusClosed, task.StatusStopped, "idle", "working"} {
		for _, key := range []string{"enter", "R"} {
			t.Run(status+"/"+key, func(t *testing.T) {
				r := &reopenRecorder{}
				m := reopenTree(t, r, &actionRecorder{}, status)

				m.Update(press(key))

				if !strings.Contains(view(m), "Reopening fix-auth…") {
					t.Errorf("no notice:\n%s", view(m))
				}
			})
		}
	}
}

func TestTreeReopenFocusesTheTaskThenQuits_WhenDoneWithoutWarnings(t *testing.T) {
	for _, action := range []task.ReopenAction{task.ReopenResumed, task.ReopenStarted, task.ReopenFocused} {
		t.Run(string(action), func(t *testing.T) {
			r := &reopenRecorder{res: task.ReopenResult{Action: action}}
			focus := &actionRecorder{}
			m := reopenTree(t, r, focus, task.StatusClosed)

			_, cmd := m.Update(press("enter"))
			_, next := m.Update(runCmd(t, cmd))

			if !drive(t, m, next) {
				t.Fatal("did not quit after a reopen without warnings")
			}
			if got := focus.list(); !slices.Equal(got, []string{"focus shop/fix-auth"}) {
				t.Errorf("focus calls = %q, want focus shop/fix-auth before the quit", got)
			}
			if len(focus.deadlines) != 1 || focus.deadlines[0] <= 0 || focus.deadlines[0] > actionTimeout {
				t.Errorf("focus deadlines = %v, want one within %s", focus.deadlines, actionTimeout)
			}
		})
	}
}

func TestTreeReopenQuits_WhenFocusFailsWithoutWarnings(t *testing.T) {
	r := &reopenRecorder{res: task.ReopenResult{Action: task.ReopenResumed}}
	focus := &actionRecorder{err: errors.New("tab is gone")}
	m := reopenTree(t, r, focus, task.StatusClosed)

	_, cmd := m.Update(press("enter"))
	_, next := m.Update(runCmd(t, cmd))

	if !drive(t, m, next) {
		t.Error("did not quit after the focus failed")
	}
	if got := focus.list(); !slices.Equal(got, []string{"focus shop/fix-auth"}) {
		t.Errorf("focus calls = %q, want one", got)
	}
}

func TestTreeReopenShowsWarningsUntilAKeyThenFocusesAndQuits(t *testing.T) {
	for name, key := range map[string]tea.KeyPressMsg{"any key": press("x"), "ctrl+c": ctrlC()} {
		t.Run(name, func(t *testing.T) {
			r := &reopenRecorder{res: task.ReopenResult{
				Action:   task.ReopenStarted,
				Warnings: []string{"no session stored; started a new conversation", "setup not run again"},
			}}
			focus := &actionRecorder{}
			m := reopenTree(t, r, focus, task.StatusClosed)

			_, cmd := m.Update(press("enter"))
			_, next := m.Update(runCmd(t, cmd))

			if drive(t, m, next) {
				t.Fatal("quit before the warnings were read")
			}
			if got := focus.list(); len(got) != 0 {
				t.Fatalf("focus calls = %q before the report was read, want none", got)
			}
			out := view(m)
			for _, want := range []string{
				"Reopened fix-auth.",
				"warning: no session stored; started a new conversation",
				"warning: setup not run again",
				"Press any key to close.",
			} {
				if !strings.Contains(out, want) {
					t.Errorf("view lacks %q:\n%s", want, out)
				}
			}

			_, dismiss := m.Update(key)
			if !drive(t, m, dismiss) {
				t.Error("the key did not close the popup")
			}
			if got := focus.list(); !slices.Equal(got, []string{"focus shop/fix-auth"}) {
				t.Errorf("focus calls = %q, want focus shop/fix-auth after the report", got)
			}
		})
	}
}

func TestTreeReopenQuits_WhenFocusFailsAfterTheReport(t *testing.T) {
	r := &reopenRecorder{res: task.ReopenResult{Action: task.ReopenStarted, Warnings: []string{"setup not run again"}}}
	focus := &actionRecorder{err: errors.New("tab is gone")}
	m := reopenTree(t, r, focus, task.StatusClosed)
	_, cmd := m.Update(press("enter"))
	_, next := m.Update(runCmd(t, cmd))
	drive(t, m, next)

	_, dismiss := m.Update(press("x"))

	if !drive(t, m, dismiss) {
		t.Error("did not quit after the focus failed")
	}
	if got := focus.list(); !slices.Equal(got, []string{"focus shop/fix-auth"}) {
		t.Errorf("focus calls = %q, want one", got)
	}
}

func TestTreeReopenShowsAFailureReloadsAndStays(t *testing.T) {
	r := &reopenRecorder{err: errors.New("task shop/fix-auth: the task's worktree is gone; finish the task")}
	focus := &actionRecorder{}
	m := reopenTree(t, r, focus, task.StatusClosed)

	_, cmd := m.Update(press("enter"))
	_, next := m.Update(runCmd(t, cmd))

	if isQuit(next) {
		t.Fatal("quit after a failed reopen")
	}
	if got := focus.list(); len(got) != 0 {
		t.Errorf("focus calls = %q after a failed reopen, want none", got)
	}
	if !strings.Contains(view(m), "! "+r.err.Error()) {
		t.Errorf("failure not shown:\n%s", view(m))
	}
	runUntil[overviewMsg](t, next)
}

func TestTreeReopenIgnoresKeysAndCtrlCWhileRunning(t *testing.T) {
	r := &reopenRecorder{block: make(chan struct{})}
	t.Cleanup(func() { close(r.block) })
	focus := &actionRecorder{}
	m := reopenTree(t, r, focus, task.StatusClosed)
	_, cmd := m.Update(press("enter"))
	if cmd == nil {
		t.Fatal("no command")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()

	if _, c := m.Update(ctrlC()); c != nil {
		t.Errorf("ctrl+c while the reopen runs returned a command, quit = %v", isQuit(c))
	}
	for _, k := range []string{"R", "enter", "F", "j", "q"} {
		if _, c := m.Update(press(k)); c != nil {
			t.Errorf("key %q while the reopen runs returned a command", k)
		}
	}
	if len(focus.list()) != 0 {
		t.Errorf("focus calls = %q, want none", focus.list())
	}
	select {
	case <-time.After(50 * time.Millisecond):
	case <-done:
		t.Fatal("the reopen finished while blocked")
	}
	if got := len(r.list()); got != 1 {
		t.Errorf("reopens = %d, want only the first", got)
	}
}

func TestTreeReopenCtrlCQuitsAgainOnceDone(t *testing.T) {
	r := &reopenRecorder{err: errors.New("herdr is not running")}
	m := reopenTree(t, r, &actionRecorder{}, task.StatusClosed)
	_, cmd := m.Update(press("enter"))

	m.Update(runCmd(t, cmd))
	if _, c := m.Update(ctrlC()); !isQuit(c) {
		t.Error("ctrl+c after the reopen finished did not quit")
	}
}

func TestDetailsClosedTaskWithReopenOffersReopen(t *testing.T) {
	r := &paneReader{}
	views := detailViews()
	views[1].Tasks[0].Status = task.StatusClosed
	m := newTestTree(t, TreeOptions{Reopen: (&reopenRecorder{}).reopen, RepoStates: repoStates, ReadPane: r.read, PreviewEvery: time.Millisecond}, views, 120, 30)
	m.Update(press("j"))
	m.Update(press("j"))

	if !strings.Contains(view(m), "tab closed — Enter to reopen · R fresh · F to finish") {
		t.Errorf("no reopen hint:\n%s", view(m))
	}
	if len(r.read0()) != 0 {
		t.Errorf("panes read = %q, want none", r.read0())
	}
}

func TestDetailsStoppedTaskWithReopenOffersReopenAndKeepsThePreview(t *testing.T) {
	r := &paneReader{}
	views := detailViews()
	views[1].Tasks[0].Status = task.StatusStopped
	m := newTestTree(t, TreeOptions{Reopen: (&reopenRecorder{}).reopen, RepoStates: repoStates, ReadPane: r.read, PreviewEvery: time.Millisecond}, views, 120, 30)
	m.Update(press("j"))

	_, cmd := m.Update(press("j"))
	m.Update(runUntil[previewMsg](t, cmd))

	out := view(m)
	if !strings.Contains(out, "agent stopped — Enter to reopen · R fresh") {
		t.Errorf("no stopped hint:\n%s", out)
	}
	if !strings.Contains(out, "w1:p2 line 3") {
		t.Errorf("no pane preview:\n%s", out)
	}
}

func TestDetailsRunningTaskWithReopenShowsNoReopenLine(t *testing.T) {
	for _, status := range []string{"idle", "working", "blocked", "done"} {
		t.Run(status, func(t *testing.T) {
			r := &paneReader{}
			views := detailViews()
			views[1].Tasks[0].Status = status
			m := newTestTree(t, TreeOptions{Reopen: (&reopenRecorder{}).reopen, RepoStates: repoStates, ReadPane: r.read, PreviewEvery: time.Millisecond}, views, 120, 30)
			m.Update(press("j"))
			_, cmd := m.Update(press("j"))
			m.Update(runUntil[previewMsg](t, cmd))

			out := view(m)
			if strings.Contains(out, "to reopen") || strings.Contains(out, "tab closed") || strings.Contains(out, "agent stopped") {
				t.Errorf("reopen line shown for a %s task:\n%s", status, out)
			}
		})
	}
}

func TestTreeReopenHelpListsTheFreshKey(t *testing.T) {
	m := newTestTree(t, TreeOptions{Reopen: (&reopenRecorder{}).reopen}, treeViews(), 100, 40)

	m.Update(press("?"))

	var found string
	for _, l := range lines(m) {
		if strings.Contains(l, "fresh") {
			found = l
		}
	}
	if found == "" || !strings.Contains(found, "R") {
		t.Errorf("help has no line with R and fresh:\n%s", view(m))
	}
}

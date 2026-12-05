package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

type finishReply struct {
	res task.FinishResult
	err error
}

// finishRecorder answers each finish with the next reply and records the
// calls.
type finishRecorder struct {
	mu      sync.Mutex
	calls   []string
	replies []finishReply
	block   chan struct{}
}

func (r *finishRecorder) finish(_ context.Context, ws, name string, force bool) (task.FinishResult, error) {
	r.mu.Lock()
	r.calls = append(r.calls, fmt.Sprintf("%s/%s force=%v", ws, name, force))
	var reply finishReply
	if len(r.replies) > 0 {
		reply, r.replies = r.replies[0], r.replies[1:]
	}
	r.mu.Unlock()
	if r.block != nil {
		<-r.block
	}
	return reply.res, reply.err
}

func (r *finishRecorder) list() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

// finishTree selects shop's fix-auth.
func finishTree(t *testing.T, r *finishRecorder) *treeModel {
	t.Helper()
	m := newTestTree(t, TreeOptions{Finish: r.finish}, treeViews(), 80, 24)
	m.Update(press("j"))
	m.Update(press("j"))
	return m
}

func uncommitted() error {
	return fmt.Errorf("%w; commit it on the task branch, or finish with --force, which saves it under refs/multiroot-backup/ first:\napi:\n  README.md", task.ErrUncommitted)
}

func TestTreeFinishAsksFirst(t *testing.T) {
	r := &finishRecorder{}
	m := finishTree(t, r)

	m.Update(press("F"))
	if !strings.Contains(view(m), "Finish fix-auth? y/N") {
		t.Fatalf("no confirmation:\n%s", view(m))
	}
	_, cmd := m.Update(press("n"))

	if cmd != nil {
		if _, ok := cmd().(finishDoneMsg); ok {
			t.Fatal("n finished the task")
		}
	}
	if len(r.list()) != 0 {
		t.Errorf("calls = %q, want none", r.list())
	}
}

func TestTreeFinishShowsTheNotesUntilAKey(t *testing.T) {
	r := &finishRecorder{replies: []finishReply{{res: task.FinishResult{Notes: []string{"kept branch multiroot/shop/fix-auth in api (2 commits)"}}}}}
	m := finishTree(t, r)

	m.Update(press("F"))
	_, cmd := m.Update(press("y"))
	m.Update(runUntil[finishDoneMsg](t, cmd))

	if got := r.list(); !slices.Equal(got, []string{"shop/fix-auth force=false"}) {
		t.Errorf("calls = %q, want one finish without force", got)
	}
	out := view(m)
	if !strings.Contains(out, "Finished fix-auth") || !strings.Contains(out, "kept branch multiroot/shop/fix-auth in api (2 commits)") {
		t.Errorf("notes not shown:\n%s", out)
	}
	_, reload := m.Update(press("x"))
	if strings.Contains(view(m), "kept branch") {
		t.Errorf("notes still shown after a key:\n%s", view(m))
	}
	runUntil[overviewMsg](t, reload)
}

func TestTreeFinishOffersForceWhenRefused(t *testing.T) {
	for name, refusal := range map[string]error{
		"uncommitted work": uncommitted(),
		"busy agent":       fmt.Errorf("task shop/fix-auth is working: %w", task.ErrAgentBusy),
	} {
		t.Run(name, func(t *testing.T) {
			r := &finishRecorder{replies: []finishReply{
				{err: refusal},
				{res: task.FinishResult{Notes: []string{"saved uncommitted work of api at refs/multiroot-backup/shop/fix-auth/20261109T120000Z"}}},
			}}
			m := finishTree(t, r)

			m.Update(press("F"))
			_, cmd := m.Update(press("y"))
			m.Update(runUntil[finishDoneMsg](t, cmd))

			out := view(m)
			if !strings.Contains(out, refusal.Error()[:20]) || !strings.Contains(out, "Force: back up work, delete ignored files, finish? y/N") {
				t.Fatalf("refusal and force offer not shown:\n%s", out)
			}
			_, cmd = m.Update(press("y"))
			m.Update(runUntil[finishDoneMsg](t, cmd))

			if got := r.list(); !slices.Equal(got, []string{"shop/fix-auth force=false", "shop/fix-auth force=true"}) {
				t.Errorf("calls = %q, want a finish, then one with force", got)
			}
			if !strings.Contains(view(m), "refs/multiroot-backup/shop/fix-auth/") {
				t.Errorf("backup ref not shown:\n%s", view(m))
			}
		})
	}
}

func TestTreeFinishNoAtTheForcePromptChangesNothing(t *testing.T) {
	r := &finishRecorder{replies: []finishReply{{err: uncommitted()}}}
	m := finishTree(t, r)
	m.Update(press("F"))
	_, cmd := m.Update(press("y"))
	m.Update(runUntil[finishDoneMsg](t, cmd))

	_, cmd = m.Update(press("n"))

	if cmd != nil {
		if _, ok := cmd().(finishDoneMsg); ok {
			t.Fatal("n at the force prompt finished the task")
		}
	}
	if got := r.list(); !slices.Equal(got, []string{"shop/fix-auth force=false"}) {
		t.Errorf("calls = %q, want only the refused finish", got)
	}
}

func TestTreeFinishShowsOtherErrorsWithoutForce(t *testing.T) {
	r := &finishRecorder{replies: []finishReply{{err: errors.New("api: git worktree remove: permission denied")}}}
	m := finishTree(t, r)
	m.Update(press("F"))
	_, cmd := m.Update(press("y"))

	m.Update(runUntil[finishDoneMsg](t, cmd))

	out := view(m)
	if !strings.Contains(out, "permission denied") || strings.Contains(out, "Force") {
		t.Errorf("want the error shown and no force offer:\n%s", out)
	}
}

func TestTreeFinishNeedsATask(t *testing.T) {
	r := &finishRecorder{}
	m := newTestTree(t, TreeOptions{Finish: r.finish}, treeViews(), 80, 24)

	m.Update(press("F"))

	if strings.Contains(view(m), "y/N") || len(r.list()) != 0 {
		t.Errorf("F on a workspace row asked or finished:\n%s", view(m))
	}
}

func TestTreeFinishCtrlC(t *testing.T) {
	t.Run("at the first prompt", func(t *testing.T) {
		m := finishTree(t, &finishRecorder{})
		m.Update(press("F"))
		if _, cmd := m.Update(ctrlC()); !isQuit(cmd) {
			t.Error("did not quit")
		}
	})
	t.Run("at the force prompt", func(t *testing.T) {
		m := finishTree(t, &finishRecorder{replies: []finishReply{{err: uncommitted()}}})
		m.Update(press("F"))
		_, cmd := m.Update(press("y"))
		m.Update(runUntil[finishDoneMsg](t, cmd))
		if _, cmd := m.Update(ctrlC()); !isQuit(cmd) {
			t.Error("did not quit")
		}
	})
	t.Run("while finishing", func(t *testing.T) {
		r := &finishRecorder{block: make(chan struct{})}
		t.Cleanup(func() { close(r.block) })
		m := finishTree(t, r)
		m.Update(press("F"))
		m.Update(press("y"))
		if _, cmd := m.Update(ctrlC()); isQuit(cmd) {
			t.Error("ctrl+c while finish runs closed the popup")
		}
	})
}

func TestTreeFinishFromItsOwnTabClosesTheTabAfterTheNotes(t *testing.T) {
	r := &finishRecorder{replies: []finishReply{{res: task.FinishResult{
		Notes:  []string{"saved work from api's worktree as refs/multiroot-backup/shop/fix-auth/20261110T063932Z"},
		OwnTab: "w1:t2",
	}}}}
	closer := &actionRecorder{}
	m := newTestTree(t, TreeOptions{Finish: r.finish, CloseTab: closer.closeTab}, treeViews(), 80, 24)
	m.Update(press("j"))
	m.Update(press("j"))

	m.Update(press("F"))
	_, cmd := m.Update(press("y"))
	m.Update(runUntil[finishDoneMsg](t, cmd))

	out := view(m)
	if !strings.Contains(out, "refs/multiroot-backup/shop/fix-auth/") || !strings.Contains(out, "Press any key to close its tab and this popup.") {
		t.Fatalf("notes or the closing hint not shown:\n%s", out)
	}
	if len(closer.list()) != 0 {
		t.Fatalf("closed the tab before the notes were read: %q", closer.list())
	}

	_, cmd = m.Update(press("x"))
	_, cmd = m.Update(runUntil[ownTabClosedMsg](t, cmd))

	if got := closer.list(); !slices.Equal(got, []string{"close w1:t2"}) {
		t.Errorf("calls = %q, want the task's tab closed", got)
	}
	if !isQuit(cmd) {
		t.Error("the popup stayed open after closing its tab")
	}
}

// ownTabTree has finished fix-auth from inside its own tab and shows the
// notes.
func ownTabTree(t *testing.T, closer *actionRecorder) *treeModel {
	t.Helper()
	r := &finishRecorder{replies: []finishReply{{res: task.FinishResult{OwnTab: "w1:t2"}}}}
	m := newTestTree(t, TreeOptions{Finish: r.finish, CloseTab: closer.closeTab}, treeViews(), 80, 24)
	m.Update(press("j"))
	m.Update(press("j"))
	m.Update(press("F"))
	_, cmd := m.Update(press("y"))
	m.Update(runUntil[finishDoneMsg](t, cmd))
	return m
}

func TestTreeFinishFromItsOwnTabCtrlCAlsoClosesTheTab(t *testing.T) {
	closer := &actionRecorder{}
	m := ownTabTree(t, closer)

	_, cmd := m.Update(ctrlC())
	_, cmd = m.Update(runUntil[ownTabClosedMsg](t, cmd))

	if got := closer.list(); !slices.Equal(got, []string{"close w1:t2"}) || !isQuit(cmd) {
		t.Errorf("calls = %q, quit = %v; want the tab closed, then the popup", got, isQuit(cmd))
	}
}

func TestTreeFinishFromItsOwnTabRetriesAFailedClose(t *testing.T) {
	closer := &actionRecorder{err: errors.New("server busy")}
	m := ownTabTree(t, closer)

	_, cmd := m.Update(press("x"))
	_, cmd = m.Update(runUntil[ownTabClosedMsg](t, cmd))
	if isQuit(cmd) || !strings.Contains(view(m), "server busy") {
		t.Fatalf("want the close error shown and the popup kept:\n%s", view(m))
	}
	closer.err = nil
	_, cmd = m.Update(press("x"))
	_, cmd = m.Update(runUntil[ownTabClosedMsg](t, cmd))

	if got := closer.list(); !slices.Equal(got, []string{"close w1:t2", "close w1:t2"}) || !isQuit(cmd) {
		t.Errorf("calls = %q, quit = %v; want a second close, then the popup closed", got, isQuit(cmd))
	}
}

package task

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
)

// stubSelf makes the manager's multiroot binary a script that runs body, so
// a pane command can be run for real: it stands in for `hook relaunch`.
func stubSelf(t *testing.T, e *isolateEnv, body string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "multiroot")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	e.m.Self = p
}

func stubRelaunch(e *isolateEnv, id string) string {
	return adapter.ShellJoin([]string{e.m.Self, "hook", "relaunch", id})
}

// tabCreateTaskID is the task id start gave the tab it created.
func tabCreateTaskID(t *testing.T, f *fakeHerdr) string {
	t.Helper()
	for _, c := range f.calls {
		if len(c) >= 2 && c[0] == "tab" && c[1] == "create" {
			for _, a := range c {
				if id, ok := strings.CutPrefix(a, "MULTIROOT_TASK_ID="); ok {
					return id
				}
			}
		}
	}
	t.Fatalf("no tab create with MULTIROOT_TASK_ID in %q", f.calls)
	return ""
}

func hasPaneRun(f *fakeHerdr) bool {
	return slices.ContainsFunc(f.calls, func(c []string) bool {
		return len(c) >= 2 && c[0] == "pane" && c[1] == "run"
	})
}

// onPaneRun wraps the fake's pane run handler: before runs first, with the
// state as saved at that moment.
func onPaneRun(t *testing.T, f *fakeHerdr, store *Store, before func(st *State)) {
	t.Helper()
	next := f.handlers["pane run"]
	f.handlers["pane run"] = func(args []string) ([]byte, error) {
		before(loadState(t, store))
		return next(args)
	}
}

func lockAndDenyWrites(t *testing.T, s *Store) {
	t.Helper()
	skipIfRoot(t)
	unlock, err := s.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.dir, 0o700) })
}

func TestStart_TypesOnlyTheRelaunchCommand_WhenShared(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	fake := newFakeAdapter("claude")
	fake.launch.Argv = []string{"claude", "--add-dir", "/secret/path", "--prompt", "note text"}
	m, store := newStartManager(t, f, startWorkspace(), fake)

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err != nil {
		t.Fatal(err)
	}

	id := loadState(t, store).Find("shop", "t1").ID
	if got, want := paneCommand(t, f), "/opt/multiroot hook relaunch "+id; got != want {
		t.Fatalf("pane command = %q, want %q", got, want)
	}
}

func TestStartIsolated_TypesSetupThenRelaunch(t *testing.T) {
	ws := isolateWorkspace(false, initRepo(t, "api"), initRepo(t, "web"))
	ws.Repos[0].Setup = []string{"echo a", "echo b"}
	ws.Repos[1].Setup = []string{"echo c"}
	e := newIsolateEnv(t, ws)
	e.m.Self = "/opt/multiroot"

	res, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)})
	if err != nil {
		t.Fatal(err)
	}

	wts := []worktree{
		{path: e.worktree("t1", ws.Repos[0]), setup: ws.Repos[0].Setup},
		{path: e.worktree("t1", ws.Repos[1]), setup: ws.Repos[1].Setup},
	}
	want := launchCommand(wts, []string{"/opt/multiroot", "hook", "relaunch", res.Task.ID})
	if got := paneCommand(t, e.herdr); got != want {
		t.Fatalf("pane command = %q, want %q", got, want)
	}
	if !strings.HasPrefix(want, "sh -c ") || !strings.HasSuffix(want, " && /opt/multiroot hook relaunch "+res.Task.ID) {
		t.Fatalf("want = %q, not of the form sh -c <setup> && <multiroot> hook relaunch <id>", want)
	}
}

func TestStart_SavesTheTaskBeforeTypingIt(t *testing.T) {
	tests := []struct {
		name    string
		isolate bool
	}{
		{"shared", false},
		{"isolated", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newIsolateEnv(t, isolateWorkspace(false, initRepo(t, "api")))
			var seen *Task
			onPaneRun(t, e.herdr, e.store, func(st *State) {
				if tk := st.Find("shop", "t1"); tk != nil {
					seen = new(*tk)
				}
			})

			res, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: &tt.isolate})
			if err != nil {
				t.Fatal(err)
			}

			if seen == nil {
				t.Fatal("task shop/t1 was not in state when pane run was called")
			}
			if !reflect.DeepEqual(*seen, res.Task) || seen.Herdr.TabID != "w1:t2" || seen.Herdr.PaneID != "w1:p2" {
				t.Fatalf("task in state at pane run = %+v, want the started task %+v with tab w1:t2 and pane w1:p2", *seen, res.Task)
			}
		})
	}
}

func TestStart_TypesNothingAndClosesTab_WhenSaveFails(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	err := store.Update(func(st *State) error {
		st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	lockAndDenyWrites(t, store)

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err == nil {
		t.Fatal("expected error")
	}
	if hasPaneRun(f) {
		t.Fatalf("herdr calls = %q, want no pane run when the task could not be saved", f.calls)
	}
	if last := f.calls[len(f.calls)-1]; !reflect.DeepEqual(last, []string{"tab", "close", "w1:t2"}) {
		t.Fatalf("last herdr call = %q, want tab close w1:t2", last)
	}
}

func TestStartIsolated_TypesNothingAndUndoes_WhenSaveFails(t *testing.T) {
	r := newRollbackEnv(t, true)
	lockAndDenyWrites(t, r.store)

	if err := r.start(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	if hasPaneRun(r.herdr) {
		t.Fatalf("herdr calls = %q, want no pane run when the task could not be saved", r.herdr.calls)
	}
	r.assertNothingLeft(t)
	r.assertTabClosed(t)
}

func TestStart_RemovesTheSavedTaskAndClosesTab_WhenPaneRunFails(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	f.handlers["pane run"] = failWith([]byte(`{"id":"cli:pane:run","error":{"code":"pane_not_found","message":"pane w1:p2 not found"}}`))
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	err := store.Update(func(st *State) error {
		st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	before := loadState(t, store)
	var saved bool
	onPaneRun(t, f, store, func(st *State) { saved = st.Find("shop", "t1") != nil })

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err == nil {
		t.Fatal("expected error")
	}
	if !saved {
		t.Fatal("task was not saved when pane run was called, so there was nothing to undo")
	}
	assertStateUnchanged(t, store, before)
	if last := f.calls[len(f.calls)-1]; !reflect.DeepEqual(last, []string{"tab", "close", "w1:t2"}) {
		t.Fatalf("last herdr call = %q, want tab close w1:t2", last)
	}
}

func TestStartIsolated_RemovesTheSavedTaskAndWorktrees_WhenPaneRunFails(t *testing.T) {
	r := newRollbackEnv(t, true)
	r.herdr.handlers["pane run"] = failWith([]byte(`{"id":"cli:pane:run","error":{"code":"pane_not_found","message":"pane w1:p2 not found"}}`))
	var saved bool
	onPaneRun(t, r.herdr, r.store, func(st *State) { saved = st.Find("shop", "t1") != nil })

	if err := r.start(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	if !saved {
		t.Fatal("task was not saved when pane run was called, so there was nothing to undo")
	}
	r.assertNothingLeft(t)
	r.assertTabClosed(t)
}

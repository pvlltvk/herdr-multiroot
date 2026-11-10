package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func deleteTree(t *testing.T, r *actionRecorder) *treeModel {
	t.Helper()
	return newTestTree(t, TreeOptions{RemoveWorkspace: r.open}, treeViews(), 80, 24)
}

func TestTreeDeleteAsksFirst(t *testing.T) {
	r := &actionRecorder{}
	m := deleteTree(t, r)

	m.Update(press("d"))
	out := view(m)
	if !strings.Contains(out, "Delete workspace infra?") || !strings.Contains(out, "y/N") {
		t.Fatalf("no confirmation:\n%s", out)
	}
	if !strings.Contains(out, "repos are not touched") {
		t.Errorf("confirmation does not say the repos stay:\n%s", out)
	}

	_, cmd := m.Update(press("n"))
	if cmd != nil {
		if _, ok := cmd().(actionDoneMsg); ok {
			t.Fatal("n deleted the workspace")
		}
	}
	if len(r.list()) != 0 || strings.Contains(view(m), "y/N") {
		t.Errorf("calls = %q, view:\n%s\nwant no call and the prompt gone", r.list(), view(m))
	}
}

func TestTreeDeletesAfterYes(t *testing.T) {
	r := &actionRecorder{}
	m := deleteTree(t, r)

	m.Update(press("d"))
	_, cmd := m.Update(press("y"))
	_, reload := m.Update(runUntil[actionDoneMsg](t, cmd))

	if got := r.list(); !slices.Equal(got, []string{"open infra"}) {
		t.Errorf("calls = %q, want infra removed", got)
	}
	if !strings.Contains(view(m), "Deleted infra") {
		t.Errorf("no confirmation that it was deleted:\n%s", view(m))
	}
	runUntil[overviewMsg](t, reload)
}

func TestTreeDeleteRefusesAWorkspaceWithTasks(t *testing.T) {
	r := &actionRecorder{}
	m := deleteTree(t, r)
	m.Update(press("j"))

	m.Update(press("d"))

	out := view(m)
	if strings.Contains(out, "y/N") || !strings.Contains(out, "2 tasks") {
		t.Errorf("want a refusal naming its 2 tasks and no prompt:\n%s", out)
	}
	if len(r.list()) != 0 {
		t.Errorf("calls = %q, want none", r.list())
	}
}

func TestTreeDeleteShowsAFailure(t *testing.T) {
	r := &actionRecorder{err: errors.New("permission denied")}
	m := deleteTree(t, r)

	m.Update(press("d"))
	_, cmd := m.Update(press("y"))
	m.Update(runUntil[actionDoneMsg](t, cmd))

	if !strings.Contains(view(m), "permission denied") {
		t.Errorf("failure not shown:\n%s", view(m))
	}
}

func TestTreeCtrlCQuitsAtThePrompt(t *testing.T) {
	m := deleteTree(t, &actionRecorder{})
	m.Update(press("d"))

	if _, cmd := m.Update(ctrlC()); !isQuit(cmd) {
		t.Error("ctrl+c at the prompt did not quit")
	}
}

func TestTreeCtrlCWaitsForARunningDelete(t *testing.T) {
	m := deleteTree(t, &actionRecorder{})
	m.Update(press("d"))
	_, cmd := m.Update(press("y"))

	if _, c := m.Update(ctrlC()); isQuit(c) {
		t.Fatal("ctrl+c while a delete runs closed the popup")
	}
	m.Update(runUntil[actionDoneMsg](t, cmd))
	if _, c := m.Update(ctrlC()); !isQuit(c) {
		t.Error("ctrl+c after the delete did not quit")
	}
}

package ui

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

var cmdType = reflect.TypeFor[tea.Cmd]()

// drive runs cmd and feeds m every message that results, in order, the way
// the Bubble Tea runtime would. It stops at the first quit and reports
// whether there was one, so whatever has to happen before the quit must
// already have happened. Timer commands do not return at once and are dropped.
func drive(t *testing.T, m tea.Model, cmd tea.Cmd) bool {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for i := 0; len(queue) > 0; i++ {
		if i == 100 {
			t.Fatal("drive: the model keeps producing commands")
		}
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		done := make(chan tea.Msg, 1)
		go func() { done <- c() }()
		var msg tea.Msg
		select {
		case msg = <-done:
		case <-time.After(100 * time.Millisecond):
			continue
		}
		if _, ok := msg.(tea.QuitMsg); ok {
			return true
		}
		if v := reflect.ValueOf(msg); v.Kind() == reflect.Slice && v.Type().Elem() == cmdType {
			var sub []tea.Cmd
			for j := range v.Len() {
				sub = append(sub, v.Index(j).Interface().(tea.Cmd))
			}
			queue = append(sub, queue...)
			continue
		}
		if msg == nil {
			continue
		}
		_, next := m.Update(msg)
		queue = append([]tea.Cmd{next}, queue...)
	}
	return false
}

func TestStartFormStartsWithoutFocus(t *testing.T) {
	r := &startRecorder{}
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start, FocusTask: (&actionRecorder{}).focus})
	m.ws, m.name = "shop", "t1"

	runStart(t, m.submit())

	if r.count() != 1 || r.calls[0].Focus {
		t.Fatalf("start calls = %+v, want one with Focus false", r.calls)
	}
}

func TestStartFormFocusTaskGetsADeadline(t *testing.T) {
	r := &startRecorder{}
	focus := &actionRecorder{}
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start, FocusTask: focus.focus})
	m.ws, m.name = "shop", "t1"
	_, cmd := m.Update(runStart(t, m.submit()))

	drive(t, m, cmd)

	if len(focus.deadlines) != 1 || focus.deadlines[0] <= 0 || focus.deadlines[0] > actionTimeout {
		t.Errorf("focus deadlines = %v, want one within %s", focus.deadlines, actionTimeout)
	}
}

func TestStartFormShowsStartedReportAndFocusesAfterAKey_WhenWarnings(t *testing.T) {
	r := &startRecorder{res: task.StartResult{Warnings: []string{"setup failed in api"}}}
	focus := &actionRecorder{}
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start, FocusTask: focus.focus})
	m.ws, m.name = "shop", "t1"
	_, cmd := m.Update(runStart(t, m.submit()))

	if drive(t, m, cmd) {
		t.Fatal("quit before the warnings were read")
	}

	out := view(m)
	for _, want := range []string{"Started t1 in shop.", "setup failed in api", "Press any key to close."} {
		if !strings.Contains(out, want) {
			t.Errorf("view lacks %q:\n%s", want, out)
		}
	}
	if len(focus.list()) != 0 {
		t.Fatalf("focus calls = %q before the key, want none", focus.list())
	}
	_, cmd = m.Update(press("x"))
	if !drive(t, m, cmd) {
		t.Error("the key did not close the popup")
	}
	if got := focus.list(); !slices.Equal(got, []string{"focus shop/t1"}) {
		t.Errorf("focus calls = %q, want focus shop/t1", got)
	}
}

func TestStartFormReportsFocusFailure_WhenStartedWithoutWarnings(t *testing.T) {
	r := &startRecorder{}
	focus := &actionRecorder{err: errors.New("tab is gone")}
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start, FocusTask: focus.focus})
	m.ws, m.name = "shop", "t1"
	_, cmd := m.Update(runStart(t, m.submit()))

	if drive(t, m, cmd) {
		t.Fatal("quit without telling the user the task was not focused")
	}

	if v := view(m); !strings.Contains(v, "could not be focused") {
		t.Errorf("view lacks the focus failure:\n%s", v)
	}
	_, cmd = m.Update(press("x"))
	if !drive(t, m, cmd) {
		t.Error("the next key did not close the popup")
	}
}

func TestTreeStartFormGetsFocusTask(t *testing.T) {
	r := &startRecorder{}
	focus := &actionRecorder{}
	m := newTestTree(t, TreeOptions{Agents: []string{"claude"}, Start: r.start, FocusTask: focus.focus}, treeViews(), 80, 24)
	m.Update(press("j"))
	m.Update(press("s"))
	sf := m.screen.(*startScreen)
	sf.name = "t1"

	_, cmd := m.Update(runStart(t, sf.submit()))

	if !drive(t, m, cmd) {
		t.Error("did not quit after the start")
	}
	if got := focus.list(); !slices.Equal(got, []string{"focus shop/t1"}) {
		t.Errorf("focus calls = %q, want focus shop/t1", got)
	}
}

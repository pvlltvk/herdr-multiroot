package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

type startRecorder struct {
	mu    sync.Mutex
	calls []task.StartOpts
	res   task.StartResult
	err   error
	block chan struct{}
}

func (r *startRecorder) start(ctx context.Context, o task.StartOpts) (task.StartResult, error) {
	r.mu.Lock()
	r.calls = append(r.calls, o)
	r.mu.Unlock()
	if r.block != nil {
		<-r.block
	}
	return r.res, r.err
}

func (r *startRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func shop() []workspace.Workspace {
	return []workspace.Workspace{
		{Name: "shop", DefaultAgent: "claude", Repos: []workspace.Repo{{Path: "/src/api"}, {Path: "/src/web"}}},
		{Name: "ops", Isolate: true, Repos: []workspace.Repo{{Path: "/src/infra"}}},
	}
}

func press(s string) tea.KeyPressMsg {
	switch s {
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	}
	r, _ := utf8.DecodeRuneInString(s)
	return tea.KeyPressMsg{Code: r, Text: s}
}

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func view(m tea.Model) string {
	return m.View().Content
}

func TestStartFormListsCreateEntriesAfterWorkspaces(t *testing.T) {
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: (&startRecorder{}).start})
	m.Init()
	v := view(m)
	order := []string{"shop", "ops", "+ New workspace…", "+ Import .code-workspace…"}
	last := -1
	for _, want := range order {
		i := strings.Index(v, want)
		if i <= last {
			t.Fatalf("view lacks %q after the previous entries:\n%s", want, v)
		}
		last = i
	}
}

func TestStartFormWithoutWorkspacesOffersOnlyCreateEntries(t *testing.T) {
	r := &startRecorder{}
	m := newStartForm(StartFormOptions{Agents: []string{"claude"}, Start: r.start})
	m.Init()
	v := view(m)
	if !strings.Contains(v, "+ New workspace…") || !strings.Contains(v, "+ Import .code-workspace…") {
		t.Errorf("view lacks the create entries:\n%s", v)
	}
	if strings.Contains(v, "multiroot ws add") {
		t.Errorf("view still shows the CLI hint:\n%s", v)
	}
	m.Update(key("enter"))
	if !strings.Contains(view(m), "multiroot · new workspace") {
		t.Errorf("enter on the first entry did not open the workspace form:\n%s", view(m))
	}
	if r.count() != 0 {
		t.Error("start called")
	}
}

func TestStartFormOpensSubForms(t *testing.T) {
	tests := []struct {
		downs int
		title string
	}{
		{2, "multiroot · new workspace"},
		{3, "multiroot · import .code-workspace"},
	}
	for _, tt := range tests {
		t.Run(tt.title, func(t *testing.T) {
			r := &startRecorder{}
			m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start})
			m.Init()
			for range tt.downs {
				m.Update(key("down"))
			}
			m.Update(key("enter"))
			if v := view(m); !strings.Contains(v, tt.title) {
				t.Errorf("view does not show %q:\n%s", tt.title, v)
			}
			if r.count() != 0 {
				t.Error("start called")
			}
		})
	}
}

func TestStartFormReturnsWithSavedWorkspaceSelected(t *testing.T) {
	e := newFormEnv(t)
	api := e.repo(t, "src/api")
	r := &startRecorder{}
	m := newStartForm(StartFormOptions{
		Workspaces: shop(), Agents: []string{"claude"}, Start: r.start,
		Create: e.store.Create, Dir: api, Home: e.home,
	})
	m.Init()
	m.Update(key("down"))
	m.Update(key("down"))
	m.Update(key("enter"))

	_, cmd := m.Update(key("ctrl+s"))
	saved := msgOf(cmd)
	if _, ok := saved.(workspaceSavedMsg); !ok {
		t.Fatalf("ctrl+s in the workspace form returned %#v", saved)
	}
	m.Update(saved)

	if v := view(m); !strings.Contains(v, "api (1 repos)") || !strings.Contains(v, "start a task") {
		t.Fatalf("start form does not list the new workspace:\n%s", v)
	}
	if m.ws != "api" {
		t.Errorf("selected workspace = %q, want api", m.ws)
	}
	if got := m.form.GetFocusedField().GetKey(); got != "task" {
		t.Errorf("focused field = %q, want task", got)
	}

	m.name = "t1"
	runStart(t, m.submit())
	want := task.StartOpts{Workspace: "api", Task: "t1", Isolate: new(bool)}
	if r.count() != 1 || !sameOpts(r.calls[0], want) {
		t.Fatalf("start calls = %+v, want [%+v]", r.calls, want)
	}
}

func TestStartFormEscFromSubFormRestoresStartForm(t *testing.T) {
	for downs, entry := range map[int]string{2: newWorkspaceEntry, 3: importWorkspaceEntry} {
		e := newFormEnv(t)
		r := &startRecorder{}
		m := newStartForm(StartFormOptions{
			Workspaces: shop(), Agents: []string{"claude"}, Start: r.start,
			Create: e.store.Create, Dir: e.home, Home: e.home,
		})
		m.Init()
		m.name = "half-typed"
		for range downs {
			m.Update(key("down"))
		}
		m.Update(key("enter"))

		_, cmd := m.Update(key("esc"))
		back := msgOf(cmd)
		if _, ok := back.(formBackMsg); !ok {
			t.Fatalf("esc in the sub-form returned %#v", back)
		}
		if _, cmd := m.Update(back); isQuit(cmd) {
			t.Fatal("leaving a sub-form closed the popup")
		}
		if v := view(m); !strings.Contains(v, "start a task") {
			t.Fatalf("not back on the start form:\n%s", v)
		}
		if m.ws != entry || m.name != "half-typed" {
			t.Errorf("selection %q, task name %q: want the picked entry and the typed name kept", m.ws, m.name)
		}
		if files := e.files(t); len(files) != 0 || r.count() != 0 {
			t.Errorf("files %q, start calls %d: want none", files, r.count())
		}
	}
}

func TestStartFormListsWorkspaces(t *testing.T) {
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: (&startRecorder{}).start})
	m.Init()
	v := view(m)
	for _, want := range []string{"shop", "ops"} {
		if !strings.Contains(v, want) {
			t.Errorf("form view lacks workspace %q:\n%s", want, v)
		}
	}
}

func TestStartFormEscCancels(t *testing.T) {
	r := &startRecorder{}
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start})
	m.Init()
	_, cmd := m.Update(press("esc"))
	if _, back := msgOf(cmd).(formBackMsg); !back {
		t.Fatal("esc should go back to the tree")
	}
	if r.count() != 0 {
		t.Error("esc must not start a task")
	}
}

func TestStartFormSubmitStartsWithFormValues(t *testing.T) {
	r := &startRecorder{res: task.StartResult{Task: task.Task{Name: "t1"}}}
	focus := &actionRecorder{}
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start, FocusTask: focus.focus})
	m.ws, m.name, m.agent = "shop", "t1", ""
	cmd := m.submit()
	if !strings.Contains(view(m), "t1") {
		t.Errorf("starting view should name the task: %q", view(m))
	}
	msg := runStart(t, cmd)
	want := task.StartOpts{Workspace: "shop", Task: "t1", Agent: "", Isolate: new(bool)}
	if r.count() != 1 || !sameOpts(r.calls[0], want) {
		t.Fatalf("start calls = %+v, want [%+v]", r.calls, want)
	}
	if len(focus.list()) != 0 {
		t.Fatalf("focus calls = %q before the start finished, want none", focus.list())
	}
	_, cmd = m.Update(msg)
	if !drive(t, m, cmd) {
		t.Error("a successful start without warnings should close the popup")
	}
	if got := focus.list(); len(got) != 1 || got[0] != "focus shop/t1" {
		t.Errorf("focus calls = %q, want focus shop/t1 before the quit", got)
	}
}

// The start function returns before the deadline, so the result must win
// however late the command reaches its select.
func TestStartFormResultBeatsTimeout(t *testing.T) {
	for range 200 {
		r := &startRecorder{err: errors.New("task \"t1\" already exists")}
		m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start})
		m.ws, m.name = "shop", "t1"
		if _, ok := runStart(t, m.submit()).(startedMsg); !ok {
			t.Fatal("an instant start error was reported as a timeout")
		}
	}
}

func TestStartFormErrorStaysUntilKey(t *testing.T) {
	r := &startRecorder{err: errors.New("task \"t1\" already exists")}
	focus := &actionRecorder{}
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start, FocusTask: focus.focus})
	m.ws, m.name = "shop", "t1"
	msg := runStart(t, m.submit())
	if _, cmd := m.Update(msg); isQuit(cmd) {
		t.Fatal("an error must stay on screen")
	}
	if v := view(m); !strings.Contains(v, "already exists") {
		t.Errorf("view %q should show the error", v)
	}
	_, cmd := m.Update(press("x"))
	if !drive(t, m, cmd) {
		t.Error("a key should close the error view")
	}
	if got := focus.list(); len(got) != 0 {
		t.Errorf("focus calls = %q after a failed start, want none", got)
	}
}

func TestStartFormWarningsStayUntilKey(t *testing.T) {
	r := &startRecorder{res: task.StartResult{Warnings: []string{"checkouts are shared with other task(s) t0"}}}
	focus := &actionRecorder{}
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start, FocusTask: focus.focus})
	m.ws, m.name = "shop", "t1"
	msg := runStart(t, m.submit())
	_, cmd := m.Update(msg)
	if drive(t, m, cmd) {
		t.Fatal("warnings must stay on screen")
	}
	if v := view(m); !strings.Contains(v, "shared") {
		t.Errorf("view %q should show the warning", v)
	}
	if got := focus.list(); len(got) != 0 {
		t.Fatalf("focus calls = %q before the warnings were read, want none", got)
	}
	_, cmd = m.Update(press("x"))
	if !drive(t, m, cmd) {
		t.Error("a key should close the warning view")
	}
	if got := focus.list(); len(got) != 1 || got[0] != "focus shop/t1" {
		t.Errorf("focus calls = %q, want focus shop/t1 after the warnings", got)
	}
}

func TestStartFormStalledStartTimesOut(t *testing.T) {
	var returned atomic.Bool
	start := func(ctx context.Context, o task.StartOpts) (task.StartResult, error) {
		<-ctx.Done()
		time.Sleep(200 * time.Millisecond) // rolling back
		returned.Store(true)
		return task.StartResult{}, ctx.Err()
	}
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: start, Timeout: 50 * time.Millisecond})
	m.ws, m.name = "shop", "t1"
	cmd := m.submit()

	if _, c := m.Update(press("x")); isQuit(c) {
		t.Fatal("keys while starting must not close the popup")
	}
	_, next := m.Update(runStart(t, cmd))
	if v := view(m); !strings.Contains(v, "cancelling") {
		t.Errorf("after the timeout the view should say it is cancelling: %q", v)
	}
	if _, c := m.Update(press("x")); isQuit(c) {
		t.Fatal("keys while cancelling must not close the popup")
	}
	msg := runStart(t, next)
	if !returned.Load() {
		t.Fatal("the timeout was reported before the start returned")
	}
	if _, c := m.Update(msg); isQuit(c) {
		t.Fatal("a timeout must stay on screen")
	}
	if v := view(m); !strings.Contains(v, "timed out") {
		t.Errorf("view %q should report the timeout", v)
	}
}

func TestStartFormCtrlCLeavesWhileCancelling(t *testing.T) {
	r := &startRecorder{block: make(chan struct{})}
	t.Cleanup(func() { close(r.block) })
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start, Timeout: 50 * time.Millisecond})
	m.ws, m.name = "shop", "t1"
	m.Update(runStart(t, m.submit()))
	if _, c := m.Update(key("ctrl+c")); !isQuit(c) {
		t.Error("ctrl+c while cancelling should leave the popup")
	}
}

func TestStartFormIsolatePresetFollowsWorkspace(t *testing.T) {
	r := &startRecorder{}
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: r.start})
	pump(m, m.Init())
	if !strings.Contains(view(m), "Isolate in worktrees") {
		t.Fatalf("the form has no isolate field:\n%s", view(m))
	}
	if m.ws != "shop" || m.isolate {
		t.Fatalf("on shop (isolate = false): ws %q, isolate %v", m.ws, m.isolate)
	}
	pump(m, cmdOf(key("down")))
	if m.ws != "ops" || !m.isolate {
		t.Errorf("after selecting ops (isolate = true): ws %q, isolate %v", m.ws, m.isolate)
	}
	pump(m, cmdOf(key("up")))
	if m.ws != "shop" || m.isolate {
		t.Errorf("back on shop: ws %q, isolate %v", m.ws, m.isolate)
	}

	pump(m, cmdOf(key("down")))
	m.name = "t1"
	runStart(t, m.submit())
	if r.count() != 1 || r.calls[0].Isolate == nil || !*r.calls[0].Isolate {
		t.Errorf("start calls = %+v, want Isolate = true for ops", r.calls)
	}
}

func TestStartFormIsolatedStartsGetTheLongerTimeout(t *testing.T) {
	for _, isolate := range []bool{false, true} {
		var left time.Duration
		start := func(ctx context.Context, o task.StartOpts) (task.StartResult, error) {
			d, _ := ctx.Deadline()
			left = time.Until(d)
			return task.StartResult{}, nil
		}
		m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: start, Timeout: time.Second, IsolatedTimeout: time.Hour})
		m.ws, m.name, m.isolate = "shop", "t1", isolate
		runStart(t, m.submit())
		if long := left > time.Minute; long != isolate {
			t.Errorf("isolate %v: start had %s left, want the %s timeout", isolate, left, map[bool]string{false: "shared", true: "isolated"}[isolate])
		}
	}
}

func sameOpts(a, b task.StartOpts) bool {
	if (a.Isolate == nil) != (b.Isolate == nil) || a.Isolate != nil && *a.Isolate != *b.Isolate {
		return false
	}
	a.Isolate, b.Isolate = nil, nil
	return a == b
}

func TestStartFormTaskNameErrors(t *testing.T) {
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude"}, Start: (&startRecorder{}).start})
	pump(m, m.Init())
	focused := func() string { return m.form.GetFocusedField().GetKey() }

	pump(m, cmdOf(key("enter")))
	pump(m, cmdOf(key("shift+tab")))
	if v := view(m); focused() != "workspace" || strings.Contains(v, "invalid name") || strings.Contains(v, "enter a task name") {
		t.Fatalf("moving back past an empty task name: focus %q, view:\n%s", focused(), v)
	}

	pump(m, cmdOf(key("enter")))
	pump(m, cmdOf(key("enter")))
	if v := view(m); focused() != "task" || !strings.Contains(v, "enter a task name") || strings.Contains(v, `invalid name ""`) {
		t.Fatalf("moving on without a task name: focus %q, view:\n%s", focused(), v)
	}

	for _, r := range "Bad" {
		pump(m, cmdOf(key(string(r))))
	}
	pump(m, cmdOf(key("shift+tab")))
	if v := view(m); !strings.Contains(v, `invalid name "Bad"`) {
		t.Errorf("moving back past an invalid task name hides its error:\n%s", v)
	}
}

func cmdOf(msg tea.Msg) tea.Cmd { return func() tea.Msg { return msg } }

// pump runs cmd and sends the start form every message that results, the
// way the Bubble Tea runtime would, so huh's focus changes take effect.
// Timer commands (cursor blink) do not return at once and are dropped.
func pump(m *startForm, cmd tea.Cmd) {
	queue := quickMsgs(cmd)
	for i := 0; len(queue) > 0; i++ {
		if i == 100 {
			panic("pump: the form keeps producing messages")
		}
		_, next := m.Update(queue[0])
		queue = append(queue[1:], quickMsgs(next)...)
	}
}

func quickMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		switch msg := msg.(type) {
		case nil:
			return nil
		case tea.BatchMsg:
			var out []tea.Msg
			for _, c := range msg {
				out = append(out, quickMsgs(c)...)
			}
			return out
		}
		return []tea.Msg{msg}
	case <-time.After(20 * time.Millisecond):
		return nil
	}
}

// runStart runs the start command and returns its result message, failing if
// it does not return promptly.
func runStart(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("submit returned no command")
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- findStarted(cmd) }()
	select {
	case msg := <-done:
		return msg
	case <-time.After(5 * time.Second):
		t.Fatal("start command did not return")
		return nil
	}
}

// findStarted runs cmd, descending into batches, and returns the startedMsg.
func findStarted(cmd tea.Cmd) tea.Msg {
	switch msg := cmd().(type) {
	case startedMsg, startTimedOutMsg:
		return msg
	case tea.BatchMsg:
		for _, c := range msg {
			if c == nil {
				continue
			}
			if m, ok := findStartedNoTick(c); ok {
				return m
			}
		}
	}
	return nil
}

func findStartedNoTick(cmd tea.Cmd) (tea.Msg, bool) {
	switch msg := cmd().(type) {
	case startedMsg, startTimedOutMsg:
		return msg, true
	}
	return nil, false
}

func TestStartFormPicksCodexAndStartsWithIt(t *testing.T) {
	r := &startRecorder{}
	m := newStartForm(StartFormOptions{Workspaces: shop(), Agents: []string{"claude", "codex"}, Start: r.start})
	pump(m, m.Init())
	focused := func() string { return m.form.GetFocusedField().GetKey() }

	pump(m, cmdOf(key("enter")))
	for _, c := range "t1" {
		pump(m, cmdOf(key(string(c))))
	}
	pump(m, cmdOf(key("enter")))
	if focused() != "agent" {
		t.Fatalf("focus = %q, want agent", focused())
	}
	pump(m, cmdOf(key("down")))
	pump(m, cmdOf(key("down")))
	pump(m, cmdOf(key("enter")))
	if m.agent != "codex" {
		t.Fatalf("agent = %q, want codex", m.agent)
	}
	if focused() != "isolate" {
		t.Fatalf("focus = %q, want isolate", focused())
	}
	pump(m, cmdOf(key("enter")))
	if r.count() != 1 || r.calls[0].Agent != "codex" {
		t.Fatalf("start calls = %+v, want one with Agent codex", r.calls)
	}
}

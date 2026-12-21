package task

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

const reopenPanesWithoutRoot = `{"id":"cli:pane:list","result":{"panes":[{"agent_status":"unknown","cwd":"/x","focused":true,"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1"}],"type":"pane_list"}}`

const reopenHomeTabOnly = `{"id":"cli:tab:list","result":{"tabs":[{"agent_status":"unknown","focused":false,"label":"home","number":1,"pane_count":1,"tab_id":"w1:t1","workspace_id":"w1"}],"type":"tab_list"}}`

const reopenNoWorkspaces = `{"id":"cli:workspace:list","result":{"workspaces":[],"type":"workspace_list"}}`

type reopenEnv struct {
	f     *fakeHerdr
	m     *Manager
	store *Store
	ad    *fakeAdapter
	ws    mapWorkspaces
	task  Task
}

// newReopenEnv seeds one shared task shop/t1 in workspace w1, tab w1:t2,
// pane w1:p2. status is closed, stopped, or the herdr agent status of the
// task's pane. A tab created by reopen is w1:t5 with root pane w1:p7.
func newReopenEnv(t *testing.T, status string) *reopenEnv {
	t.Helper()
	h := startHandlers(t)
	newTab := bytes.ReplaceAll(herdrFixture(t, "tab-create.json"), []byte("w1:t2"), []byte("w1:t5"))
	newTab = bytes.ReplaceAll(newTab, []byte("w1:p2"), []byte("w1:p7"))
	h["tab create"] = replyWith(newTab)
	h["tab list"] = replyWith(herdrFixture(t, "tab-list.json"))
	h["agent list"] = replyWith(herdrFixture(t, "agent-list-empty.json"))
	h["pane list"] = replyWith(herdrFixture(t, "pane-list.json"))
	h["--version"] = replyWith([]byte("herdr 0.9.5\n"))
	h["pane report-agent"] = replyWith(nil)
	switch status {
	case StatusClosed:
		h["tab list"] = replyWith([]byte(reopenHomeTabOnly))
	case StatusStopped:
	default:
		agents := bytes.ReplaceAll(herdrFixture(t, "agent-list.json"), []byte(`"agent_status":"unknown"`), []byte(`"agent_status":"`+status+`"`))
		h["agent list"] = replyWith(agents)
	}

	f := &fakeHerdr{handlers: h}
	ad := newFakeAdapter("claude")
	ws := mapWorkspaces{"shop": startWorkspace()}
	store := NewStore(t.TempDir())
	m := &Manager{
		Store:      store,
		Workspaces: ws,
		Herdr:      f.client(),
		Now:        func() time.Time { return startNow },
		Adapters:   map[string]adapter.Adapter{"claude": ad},
		Self:       "/opt/multiroot",
	}
	task := sampleTask("aaaa1111")
	task.Name = "t1"
	task.Isolated = false
	task.Branch = ""
	task.Base = nil
	task.Dirs = []string{"/src/shop", "/src/shop-api"}
	err := store.Update(func(st *State) error {
		st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
		st.Tasks = append(st.Tasks, task)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return &reopenEnv{f: f, m: m, store: store, ad: ad, ws: ws, task: task}
}

func (e *reopenEnv) reopen(o ReopenOpts) (ReopenResult, error) {
	o.Workspace, o.Task = "shop", "t1"
	return e.m.Reopen(context.Background(), o)
}

func (e *reopenEnv) stored(t *testing.T) Task {
	t.Helper()
	got := loadState(t, e.store).Find("shop", "t1")
	if got == nil {
		t.Fatal("task shop/t1 is not stored")
	}
	return *got
}

func (e *reopenEnv) reopened(ref HerdrRef) Task {
	t := e.task
	t.Herdr = ref
	t.UpdatedAt = startNow
	return t
}

var (
	liveCalls = [][]string{
		{"workspace", "list"},
		{"tab", "list", "--workspace", "w1"},
		{"agent", "list"},
	}
	newTabRef = HerdrRef{WorkspaceID: "w1", TabID: "w1:t5", PaneID: "w1:p7"}
)

func calls(parts ...[]string) [][]string { return parts }

func assertNothingChangedInHerdr(t *testing.T, f *fakeHerdr) {
	t.Helper()
	for _, c := range f.calls {
		switch strings.Join(c[:min(2, len(c))], " ") {
		case "tab create", "tab close", "tab rename", "tab focus", "pane run", "workspace create", "workspace close", "workspace focus":
			t.Fatalf("herdr changed something: %q in %q", c, f.calls)
		}
	}
}

func assertLastCalls(t *testing.T, f *fakeHerdr, want ...[]string) {
	t.Helper()
	if len(f.calls) < len(want) {
		t.Fatalf("herdr calls = %q, want them to end with %q", f.calls, want)
	}
	if got := f.calls[len(f.calls)-len(want):]; !reflect.DeepEqual(got, want) {
		t.Fatalf("last herdr calls = %q, want %q", got, want)
	}
}

func relaunchCommand(id string, fresh bool) string {
	argv := []string{"/opt/multiroot", "hook", "relaunch"}
	if fresh {
		argv = append(argv, "--fresh")
	}
	return adapter.ShellJoin(append(argv, id))
}

func stoppedCommand(dir, id string, fresh bool) string {
	return adapter.ShellJoin([]string{"cd", dir}) + " && " + relaunchCommand(id, fresh)
}

func paneRunCalls(f *fakeHerdr) [][]string {
	var runs [][]string
	for _, c := range f.calls {
		if len(c) >= 2 && c[0] == "pane" && c[1] == "run" {
			runs = append(runs, c)
		}
	}
	return runs
}

func TestReopen_ChangesNothing_WhenContextDoneAfterLock(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	before := loadState(t, e.store)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := e.m.Reopen(ctx, ReopenOpts{Workspace: "shop", Task: "t1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	e.f.assertCalls(t)
	if len(e.ad.specs) != 0 {
		t.Fatalf("adapter called: %+v", e.ad.specs)
	}
	assertStateUnchanged(t, e.store, before)
}

func TestReopen_RefusesUnknownTask(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	before := loadState(t, e.store)

	_, err := e.m.Reopen(context.Background(), ReopenOpts{Workspace: "shop", Task: "nope"})
	if !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("err = %v, want ErrTaskNotFound", err)
	}
	e.f.assertCalls(t)
	assertStateUnchanged(t, e.store, before)
}

func TestReopen_RefusesBeforeHerdr_WhenWorkspaceFileGone(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	delete(e.ws, "shop")
	before := loadState(t, e.store)

	_, err := e.reopen(ReopenOpts{})
	if !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("err = %v, want workspace.ErrNotFound", err)
	}
	e.f.assertCalls(t)
	if len(e.ad.specs) != 0 {
		t.Fatalf("adapter called: %+v", e.ad.specs)
	}
	assertStateUnchanged(t, e.store, before)
}

func TestReopen_RefusesBeforeHerdr_WhenIsolatedWorktreeGone(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	root := t.TempDir()
	e.task.Isolated = true
	e.task.Dirs = []string{root, filepath.Join(root, "gone")}
	if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
		t.Fatal(err)
	}
	before := loadState(t, e.store)

	_, err := e.reopen(ReopenOpts{})
	if !errors.Is(err, ErrWorktreeGone) {
		t.Fatalf("err = %v, want ErrWorktreeGone", err)
	}
	e.f.assertCalls(t)
	if len(e.ad.specs) != 0 {
		t.Fatalf("adapter called: %+v", e.ad.specs)
	}
	assertStateUnchanged(t, e.store, before)
}

func TestReopen_ReopensIsolatedTask_WhenWorktreesExist(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	root := t.TempDir()
	e.task.Isolated = true
	e.task.Dirs = []string{root, t.TempDir()}
	if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
		t.Fatal(err)
	}

	res, err := e.reopen(ReopenOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Task.Herdr != newTabRef {
		t.Fatalf("Herdr = %+v, want %+v", res.Task.Herdr, newTabRef)
	}
	assertLastCalls(t, e.f, []string{"pane", "run", "w1:p7", relaunchCommand("aaaa1111", false)})
}

func TestReopen_DoesNotCheckDirs_WhenTaskIsShared(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.task.Dirs = []string{filepath.Join(t.TempDir(), "missing")}
	if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
		t.Fatal(err)
	}

	if _, err := e.reopen(ReopenOpts{}); err != nil {
		t.Fatalf("err = %v, want a shared task reopened whatever its dirs", err)
	}
}

func TestReopen_RefusesStoppedTask_WhenRootPaneGone(t *testing.T) {
	e := newReopenEnv(t, StatusStopped)
	e.f.handlers["pane list"] = replyWith([]byte(reopenPanesWithoutRoot))
	before := loadState(t, e.store)

	_, err := e.reopen(ReopenOpts{Focus: true})
	if !errors.Is(err, ErrRootPaneGone) {
		t.Fatalf("err = %v, want ErrRootPaneGone", err)
	}
	e.f.assertCalls(t, append(slices.Clone(liveCalls), []string{"pane", "list"})...)
	if len(e.ad.specs) != 0 {
		t.Fatalf("adapter called: %+v", e.ad.specs)
	}
	assertStateUnchanged(t, e.store, before)
}

func TestReopen_OnlyFocuses_WhenAgentRunning(t *testing.T) {
	for _, status := range []string{"idle", "working", "done", "blocked", "unknown"} {
		t.Run(status, func(t *testing.T) {
			e := newReopenEnv(t, status)
			before := loadState(t, e.store)

			res, err := e.reopen(ReopenOpts{Focus: true, Fresh: true})
			if err != nil {
				t.Fatal(err)
			}
			if res.Action != ReopenFocused {
				t.Fatalf("Action = %q, want %q", res.Action, ReopenFocused)
			}
			if !reflect.DeepEqual(res.Task, e.task) {
				t.Fatalf("Task = %+v, want %+v", res.Task, e.task)
			}
			e.f.assertCalls(t, append(slices.Clone(liveCalls), []string{"workspace", "focus", "w1"}, []string{"tab", "focus", "w1:t2"})...)
			if len(e.ad.specs) != 0 {
				t.Fatalf("adapter called: %+v", e.ad.specs)
			}
			assertStateUnchanged(t, e.store, before)
		})
	}
}

func TestReopen_MakesNoFurtherCalls_WhenAgentRunningAndNoFocus(t *testing.T) {
	e := newReopenEnv(t, "idle")
	before := loadState(t, e.store)

	res, err := e.reopen(ReopenOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ReopenFocused {
		t.Fatalf("Action = %q, want %q", res.Action, ReopenFocused)
	}
	e.f.assertCalls(t, liveCalls...)
	if len(e.ad.specs) != 0 {
		t.Fatalf("adapter called: %+v", e.ad.specs)
	}
	assertStateUnchanged(t, e.store, before)
}

func TestReopen_ReturnsFocusError_WhenAgentRunning(t *testing.T) {
	for _, cmd := range []string{"workspace focus", "tab focus"} {
		t.Run(cmd, func(t *testing.T) {
			e := newReopenEnv(t, "idle")
			e.f.handlers[cmd] = failWith([]byte(`{"id":"x","error":{"code":"not_found","message":"gone"}}`))
			before := loadState(t, e.store)

			if _, err := e.reopen(ReopenOpts{Focus: true}); err == nil {
				t.Fatal("expected error")
			}
			if last := lastCall(e.f); strings.Join(last[:2], " ") != cmd {
				t.Fatalf("last herdr call = %q, want the failing %s", last, cmd)
			}
			assertStateUnchanged(t, e.store, before)
		})
	}
}

func TestReopen_UsesLiveStatus_WhenTaskWasShownAsRunning(t *testing.T) {
	for _, status := range []string{StatusStopped, StatusClosed} {
		t.Run(status, func(t *testing.T) {
			e := newReopenEnv(t, status)

			res, err := e.reopen(ReopenOpts{})
			if err != nil {
				t.Fatal(err)
			}
			if res.Action == ReopenFocused {
				t.Fatalf("Action = %q, want the task relaunched", res.Action)
			}
			if got := paneCommand(t, e.f); !strings.Contains(got, "hook relaunch aaaa1111") {
				t.Fatalf("pane command = %q, want the relaunch command", got)
			}
		})
	}
}

func TestReopen_ClosedTask_CreatesTabAndRunsStart_WhenNoSessionStored(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.task.AgentSessionID = ""
	if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
		t.Fatal(err)
	}
	e.ad.launch.Env = []string{"ADAPTER_ONE=1"}

	res, err := e.reopen(ReopenOpts{})
	if err != nil {
		t.Fatal(err)
	}

	e.f.assertCalls(t, append(slices.Clone(liveCalls),
		[]string{"workspace", "list"},
		[]string{
			"tab", "create", "--workspace", "w1", "--cwd", "/src/shop", "--label", "t1", "--no-focus",
			"--env", "MULTIROOT_TASK_ID=aaaa1111", "--env", "A=1", "--env", "B=2", "--env", "ADAPTER_ONE=1",
		},
		[]string{"pane", "run", "w1:p7", relaunchCommand("aaaa1111", false)},
	)...)
	if res.Action != ReopenStarted {
		t.Fatalf("Action = %q, want %q", res.Action, ReopenStarted)
	}
	if len(e.ad.resumed) != 0 {
		t.Fatalf("Resume asked for %q, want no call without a stored session", e.ad.resumed)
	}
	want := e.reopened(newTabRef)
	if got := e.stored(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored task = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(res.Task, want) {
		t.Fatalf("result task = %+v, want %+v", res.Task, want)
	}
}

func TestReopen_ResumedOmpIsNotRegisteredBeforeItRuns(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	ad := newFakeAdapter("omp")
	ad.resume = &adapter.Launch{Argv: []string{"omp", "--session-id", "sess-aaaa1111"}}
	e.m.Adapters = map[string]adapter.Adapter{"omp": ad}
	e.task.Agent = "omp"
	if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
		t.Fatal(err)
	}

	res, err := e.reopen(ReopenOpts{})
	if err != nil {
		t.Fatal(err)
	}

	if res.Action != ReopenResumed {
		t.Fatalf("Action = %q, want %q", res.Action, ReopenResumed)
	}
	assertNoReport(t, e.f)
}

func TestReopen_ClosedTask_Resumes_WhenSessionStored(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}, Env: []string{"R=1"}}

	res, err := e.reopen(ReopenOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != ReopenResumed {
		t.Fatalf("Action = %q, want %q", res.Action, ReopenResumed)
	}
	if len(e.ad.resumed) == 0 || slices.ContainsFunc(e.ad.resumed, func(id string) bool { return id != "sess-aaaa1111" }) {
		t.Fatalf("resumed = %q, want only sess-aaaa1111", e.ad.resumed)
	}
	create := []string{
		"tab", "create", "--workspace", "w1", "--cwd", "/src/shop", "--label", "t1", "--no-focus",
		"--env", "MULTIROOT_TASK_ID=aaaa1111", "--env", "A=1", "--env", "B=2", "--env", "R=1",
	}
	assertLastCalls(t, e.f,
		create,
		[]string{"pane", "run", "w1:p7", relaunchCommand("aaaa1111", false)},
		[]string{"--version"},
		[]string{
			"pane", "report-agent", "w1:p7",
			"--source", "multiroot", "--agent", "claude", "--state", "idle",
			"--seq", strconv.FormatInt(startNow.UnixNano(), 10),
			"--agent-session-id", "sess-aaaa1111",
			"--", "env", "/opt/multiroot", "hook", "relaunch", "aaaa1111",
		},
	)
	if len(res.Warnings) != 0 {
		t.Fatalf("Warnings = %q, want none", res.Warnings)
	}
	want := e.reopened(newTabRef)
	if got := e.stored(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored task = %+v, want %+v (session id kept)", got, want)
	}
}

func TestReopen_Starts_WhenAdapterCannotResume(t *testing.T) {
	for _, status := range []string{StatusClosed, StatusStopped} {
		t.Run(status, func(t *testing.T) {
			e := newReopenEnv(t, status)

			res, err := e.reopen(ReopenOpts{})
			if err != nil {
				t.Fatal(err)
			}
			if res.Action != ReopenStarted {
				t.Fatalf("Action = %q, want %q", res.Action, ReopenStarted)
			}
			if !reflect.DeepEqual(e.ad.resumed, []string{"sess-aaaa1111"}) {
				t.Fatalf("resumed = %q, want Resume tried with the stored session", e.ad.resumed)
			}
			if got := paneCommand(t, e.f); !strings.Contains(got, relaunchCommand("aaaa1111", false)) {
				t.Fatalf("pane command = %q, want the relaunch command", got)
			}
			assertNoReport(t, e.f)
			if got := e.stored(t).AgentSessionID; got != "sess-aaaa1111" {
				t.Fatalf("AgentSessionID = %q, want it kept", got)
			}
		})
	}
}

func TestReopen_StartsFresh_WhenFreshAndSessionStored(t *testing.T) {
	for _, status := range []string{StatusClosed, StatusStopped} {
		t.Run(status, func(t *testing.T) {
			e := newReopenEnv(t, status)
			e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}}

			res, err := e.reopen(ReopenOpts{Fresh: true})
			if err != nil {
				t.Fatal(err)
			}
			if res.Action != ReopenStarted {
				t.Fatalf("Action = %q, want %q", res.Action, ReopenStarted)
			}
			if len(e.ad.resumed) != 0 {
				t.Fatalf("Resume asked for %q, want none with Fresh", e.ad.resumed)
			}
			if got := paneCommand(t, e.f); !strings.Contains(got, relaunchCommand("aaaa1111", true)) {
				t.Fatalf("pane command = %q, want the relaunch command with --fresh", got)
			}
			assertNoReport(t, e.f)
			if got := e.stored(t).AgentSessionID; got != "sess-aaaa1111" {
				t.Fatalf("AgentSessionID = %q, want it kept until the new hook replaces it", got)
			}
		})
	}
}

func TestReopen_PassesSpecToAdapter(t *testing.T) {
	for _, resume := range []bool{false, true} {
		name := "start"
		if resume {
			name = "resume"
		}
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			notes := filepath.Join(home, "notes.md")
			if err := os.WriteFile(notes, []byte("# notes\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			e := newReopenEnv(t, StatusClosed)
			w := e.ws["shop"]
			w.Notes = "~/notes.md"
			e.ws["shop"] = w
			if resume {
				e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "x"}}
			}

			if _, err := e.reopen(ReopenOpts{}); err != nil {
				t.Fatal(err)
			}
			want := adapter.Spec{
				TaskID: "aaaa1111", Dirs: e.task.Dirs, Notes: notes, NotesText: "# notes\n",
				Self: "/opt/multiroot", StateDir: e.store.Dir(),
			}
			if got := e.ad.specs[0]; !reflect.DeepEqual(got, want) {
				t.Fatalf("Spec = %+v, want %+v", got, want)
			}
		})
	}
}

func TestReopen_PassesEmptyNotes_WhenWorkspaceHasNone(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)

	if _, err := e.reopen(ReopenOpts{}); err != nil {
		t.Fatal(err)
	}
	last := e.ad.specs[len(e.ad.specs)-1]
	if last.Notes != "" || last.NotesText != "" {
		t.Fatalf("Spec notes = %q / %q, want empty", last.Notes, last.NotesText)
	}
}

func TestReopen_ChangesNothing_WhenNotesFileMissing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, status := range []string{StatusClosed, StatusStopped} {
		t.Run(status, func(t *testing.T) {
			e := newReopenEnv(t, status)
			w := e.ws["shop"]
			w.Notes = "~/notes.md"
			e.ws["shop"] = w
			before := loadState(t, e.store)

			if _, err := e.reopen(ReopenOpts{}); err == nil || !strings.Contains(err.Error(), "notes file") {
				t.Fatalf("err = %v, want the missing notes file", err)
			}
			assertNothingChangedInHerdr(t, e.f)
			assertStateUnchanged(t, e.store, before)
		})
	}
}

func TestReopen_ChangesNothing_WhenAdapterStartFails(t *testing.T) {
	for _, status := range []string{StatusClosed, StatusStopped} {
		t.Run(status, func(t *testing.T) {
			e := newReopenEnv(t, status)
			boom := errors.New("boom")
			e.ad.err = boom
			before := loadState(t, e.store)

			if _, err := e.reopen(ReopenOpts{}); !errors.Is(err, boom) {
				t.Fatalf("err = %v, want boom", err)
			}
			assertNothingChangedInHerdr(t, e.f)
			assertStateUnchanged(t, e.store, before)
		})
	}
}

func TestReopen_ReportsLaunchWarnings(t *testing.T) {
	for _, status := range []string{StatusClosed, StatusStopped} {
		t.Run(status, func(t *testing.T) {
			e := newReopenEnv(t, status)
			e.ad.resume = &adapter.Launch{
				Argv:     []string{"claude", "--resume", "x"},
				Warnings: []string{"untested codex"},
			}

			res, err := e.reopen(ReopenOpts{})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(res.Warnings, []string{"untested codex"}) {
				t.Fatalf("Warnings = %q, want the launch warning", res.Warnings)
			}
		})
	}
}

func TestReopen_NeverRunsSetupCommands(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	w := e.ws["shop"]
	w.Repos = []workspace.Repo{{Path: "/src/shop", Setup: []string{"make deps"}}, {Path: "/src/shop-api"}}
	e.ws["shop"] = w

	if _, err := e.reopen(ReopenOpts{}); err != nil {
		t.Fatal(err)
	}
	runs := paneRunCalls(e.f)
	want := calls([]string{"pane", "run", "w1:p7", relaunchCommand("aaaa1111", false)})
	if !reflect.DeepEqual(runs, want) {
		t.Fatalf("pane run calls = %q, want only the agent: %q", runs, want)
	}
}

func TestReopen_ClosedTask_FocusesNewTab_WhenFocus(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.task.AgentSessionID = ""
	if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
		t.Fatal(err)
	}

	if _, err := e.reopen(ReopenOpts{Focus: true}); err != nil {
		t.Fatal(err)
	}
	assertLastCalls(t, e.f,
		[]string{"pane", "run", "w1:p7", relaunchCommand("aaaa1111", false)},
		[]string{"workspace", "focus", "w1"},
		[]string{"tab", "focus", "w1:t5"},
	)
}

func TestReopen_WarnsOnly_WhenFocusFails(t *testing.T) {
	for _, status := range []string{StatusClosed, StatusStopped} {
		t.Run(status, func(t *testing.T) {
			e := newReopenEnv(t, status)
			e.f.handlers["tab focus"] = failWith([]byte(`{"id":"x","error":{"code":"not_found","message":"gone"}}`))

			res, err := e.reopen(ReopenOpts{Focus: true})
			if err != nil {
				t.Fatalf("err = %v, want a warning only", err)
			}
			if len(res.Warnings) != 1 {
				t.Fatalf("Warnings = %q, want one about the focus", res.Warnings)
			}
			if res.Action == ReopenFocused {
				t.Fatalf("Action = %q, want the agent launched", res.Action)
			}
		})
	}
}

func TestReopen_ClosedTask_CreatesWorkspaceAndClearsRefs_WhenWorkspaceGone(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.f.handlers["workspace list"] = replyWith([]byte(reopenNoWorkspaces))
	moved := bytes.ReplaceAll(herdrFixture(t, "workspace-create.json"), []byte("w1"), []byte("w9"))
	e.f.handlers["workspace create"] = replyWith(moved)
	newTab := bytes.ReplaceAll(herdrFixture(t, "tab-create.json"), []byte("w1:t2"), []byte("w9:t5"))
	newTab = bytes.ReplaceAll(newTab, []byte("w1:p2"), []byte("w9:p7"))
	newTab = bytes.ReplaceAll(newTab, []byte(`"workspace_id":"w1"`), []byte(`"workspace_id":"w9"`))
	e.f.handlers["tab create"] = replyWith(newTab)
	other := sampleTask("bbbb2222")
	other.Name = "other"
	seedTasks(t, e.store, other)

	res, err := e.reopen(ReopenOpts{})
	if err != nil {
		t.Fatal(err)
	}

	e.f.assertCalls(t,
		[]string{"workspace", "list"},
		[]string{"agent", "list"},
		[]string{"workspace", "list"},
		[]string{"workspace", "create", "--cwd", "/src/shop", "--label", "shop", "--no-focus", "--env", "A=1", "--env", "B=2"},
		[]string{"tab", "rename", "w9:t1", "home"},
		[]string{
			"tab", "create", "--workspace", "w9", "--cwd", "/src/shop", "--label", "t1", "--no-focus",
			"--env", "MULTIROOT_TASK_ID=aaaa1111", "--env", "A=1", "--env", "B=2",
		},
		[]string{"pane", "run", "w9:p7", relaunchCommand("aaaa1111", false)},
		[]string{"tab", "list", "--workspace", "w9"},
	)
	st := loadState(t, e.store)
	if got := st.Workspaces["shop"].HerdrWorkspaceID; got != "w9" {
		t.Fatalf("stored workspace id = %q, want w9", got)
	}
	if got := st.Find("shop", "other").Herdr; got != (HerdrRef{}) {
		t.Fatalf("other task's Herdr = %+v, want it cleared", got)
	}
	want := e.reopened(HerdrRef{WorkspaceID: "w9", TabID: "w9:t5", PaneID: "w9:p7"})
	if got := e.stored(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored task = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(res.Task, want) {
		t.Fatalf("result task = %+v, want %+v", res.Task, want)
	}
}

func TestReopen_ClosedTask_ClosesNewTab_WhenPaneRunFails(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.f.handlers["pane run"] = failWith([]byte(`{"id":"x","error":{"code":"pane_not_found","message":"gone"}}`))
	before := loadState(t, e.store)

	if _, err := e.reopen(ReopenOpts{Focus: true}); err == nil {
		t.Fatal("expected error")
	}
	assertLastCalls(t, e.f,
		[]string{"pane", "run", "w1:p7", relaunchCommand("aaaa1111", false)},
		[]string{"tab", "close", "w1:t5"},
	)
	assertStateUnchanged(t, e.store, before)
}

func TestReopen_ClosedTask_KeepsNewWorkspace_WhenPaneRunFailsAfterReconciliation(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.f.handlers["workspace list"] = replyWith([]byte(reopenNoWorkspaces))
	e.f.handlers["workspace create"] = replyWith(bytes.ReplaceAll(herdrFixture(t, "workspace-create.json"), []byte("w1"), []byte("w9")))
	e.f.handlers["pane run"] = failWith([]byte(`{"id":"x","error":{"code":"pane_not_found","message":"gone"}}`))
	other := sampleTask("bbbb2222")
	other.Name = "other"
	seedTasks(t, e.store, other)
	before := loadState(t, e.store)

	if _, err := e.reopen(ReopenOpts{}); err == nil {
		t.Fatal("expected error")
	}
	assertLastCalls(t, e.f, []string{"tab", "close", "w1:t5"})
	for _, c := range e.f.calls {
		if c[0] == "workspace" && c[1] == "close" {
			t.Fatalf("workspace closed: %q", e.f.calls)
		}
	}
	want := before
	want.Workspaces = map[string]WorkspaceState{"shop": {HerdrWorkspaceID: "w9", HomeTabID: "w9:t1"}}
	want.Tasks = slices.Clone(before.Tasks)
	for i := range want.Tasks {
		want.Tasks[i].Herdr = HerdrRef{}
	}
	if after := loadState(t, e.store); !reflect.DeepEqual(after, want) {
		t.Fatalf("state = %+v, want %+v (workspace saved, refs cleared, nothing else)", after, want)
	}
}

func TestReopen_ClosedTask_ClosesNewTab_WhenSavingStateFails(t *testing.T) {
	skipIfRoot(t)
	e := newReopenEnv(t, StatusClosed)
	unlock, err := e.store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	before := loadState(t, e.store)
	if err := os.Chmod(e.store.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(e.store.dir, 0o700) })

	if _, err := e.reopen(ReopenOpts{}); err == nil {
		t.Fatal("expected error")
	}
	assertLastCalls(t, e.f,
		[]string{"pane", "run", "w1:p7", relaunchCommand("aaaa1111", false)},
		[]string{"tab", "close", "w1:t5"},
	)
	assertStateUnchanged(t, e.store, before)
}

func TestReopen_StoppedTask_RunsAgentInRootPane(t *testing.T) {
	e := newReopenEnv(t, StatusStopped)
	e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "it's"}, Env: []string{"R=1", "S=2"}}
	before := loadState(t, e.store)

	res, err := e.reopen(ReopenOpts{})
	if err != nil {
		t.Fatal(err)
	}

	cmd := stoppedCommand("/src/shop", "aaaa1111", false)
	e.f.assertCalls(t, append(slices.Clone(liveCalls),
		[]string{"pane", "list"},
		[]string{"pane", "run", "w1:p2", cmd},
	)...)
	if res.Action != ReopenResumed {
		t.Fatalf("Action = %q, want %q", res.Action, ReopenResumed)
	}
	if !reflect.DeepEqual(res.Task, e.task) {
		t.Fatalf("Task = %+v, want the stored task %+v", res.Task, e.task)
	}
	assertStateUnchanged(t, e.store, before)
}

func TestReopen_StoppedTask_FocusesItsTab_WhenFocus(t *testing.T) {
	e := newReopenEnv(t, StatusStopped)

	if _, err := e.reopen(ReopenOpts{Focus: true}); err != nil {
		t.Fatal(err)
	}
	assertLastCalls(t, e.f,
		[]string{"pane", "run", "w1:p2", stoppedCommand("/src/shop", "aaaa1111", false)},
		[]string{"workspace", "focus", "w1"},
		[]string{"tab", "focus", "w1:t2"},
	)
}

func TestReopen_StoppedTask_ReturnsError_WhenPaneRunFails(t *testing.T) {
	e := newReopenEnv(t, StatusStopped)
	e.f.handlers["pane run"] = failWith([]byte(`{"id":"x","error":{"code":"pane_not_found","message":"gone"}}`))
	before := loadState(t, e.store)

	if _, err := e.reopen(ReopenOpts{Focus: true}); err == nil {
		t.Fatal("expected error")
	}
	for _, c := range e.f.calls {
		if c[0] == "tab" && (c[1] == "close" || c[1] == "create") {
			t.Fatalf("unexpected call %q in %q", c, e.f.calls)
		}
	}
	assertLastCalls(t, e.f, []string{"pane", "run", "w1:p2", stoppedCommand("/src/shop", "aaaa1111", false)})
	assertStateUnchanged(t, e.store, before)
}

func lastCall(f *fakeHerdr) []string {
	if len(f.calls) == 0 {
		return []string{"", ""}
	}
	return f.calls[len(f.calls)-1]
}

func TestReopen_StoppedTask_TypesRelaunchWithFresh_WhenFresh(t *testing.T) {
	e := newReopenEnv(t, StatusStopped)

	if _, err := e.reopen(ReopenOpts{Fresh: true}); err != nil {
		t.Fatal(err)
	}

	assertLastCalls(t, e.f, []string{"pane", "run", "w1:p2", stoppedCommand("/src/shop", "aaaa1111", true)})
}

func TestReopen_ClosedTask_TypesRelaunchWithFresh_WhenFresh(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)

	if _, err := e.reopen(ReopenOpts{Fresh: true}); err != nil {
		t.Fatal(err)
	}

	assertLastCalls(t, e.f, []string{"pane", "run", "w1:p7", relaunchCommand("aaaa1111", true)})
}

func TestReopen_TypesNoEnvValues(t *testing.T) {
	for _, status := range []string{StatusClosed, StatusStopped} {
		t.Run(status, func(t *testing.T) {
			e := newReopenEnv(t, status)
			w := e.ws["shop"]
			w.Env = map[string]string{"API_TOKEN": "s3cr3t-value"}
			e.ws["shop"] = w
			e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "x"}, Env: []string{"LAUNCH_TOKEN=l4unch-value"}}

			if _, err := e.reopen(ReopenOpts{}); err != nil {
				t.Fatal(err)
			}

			runs := paneRunCalls(e.f)
			if len(runs) != 1 {
				t.Fatalf("pane run calls = %q, want one", runs)
			}
			for _, leaked := range []string{"s3cr3t-value", "l4unch-value", "API_TOKEN", "LAUNCH_TOKEN"} {
				if strings.Contains(strings.Join(runs[0], " "), leaked) {
					t.Errorf("pane run %q contains %q", runs[0], leaked)
				}
			}
		})
	}
}

func TestReopen_RefusesControlCharacterInTypedWords(t *testing.T) {
	tests := []struct {
		name   string
		status string
		mutate func(t *testing.T, e *reopenEnv)
	}{
		{"stopped task's primary dir", StatusStopped, func(t *testing.T, e *reopenEnv) {
			t.Helper()
			e.task.Dirs = []string{"/src/sh\x15op", "/src/shop-api"}
			if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
				t.Fatal(err)
			}
		}},
		{"multiroot path of a stopped task", StatusStopped, func(_ *testing.T, e *reopenEnv) { e.m.Self = "/opt/multi\x03root" }},
		{"multiroot path of a closed task", StatusClosed, func(_ *testing.T, e *reopenEnv) { e.m.Self = "/opt/multi\x03root" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReopenEnv(t, tt.status)
			tt.mutate(t, e)
			before := loadState(t, e.store)

			_, err := e.reopen(ReopenOpts{})

			if !errors.Is(err, ErrControlCharacter) {
				t.Fatalf("err = %v, want ErrControlCharacter", err)
			}
			assertNothingChangedInHerdr(t, e.f)
			assertStateUnchanged(t, e.store, before)
		})
	}
}

func TestReopen_ClosedResume_RegistersNothingAndWarnsNothing_WhenHerdrOlderThan092(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}}
	e.f.handlers["--version"] = replyWith([]byte("herdr 0.9.1\n"))

	res, err := e.reopen(ReopenOpts{})
	if err != nil {
		t.Fatal(err)
	}

	if res.Action != ReopenResumed {
		t.Fatalf("Action = %q, want %q", res.Action, ReopenResumed)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("Warnings = %q, want none on herdr 0.9.1", res.Warnings)
	}
	if got := reportAgentCalls(e.f); len(got) != 0 {
		t.Fatalf("report-agent calls = %q, want none", got)
	}
	if got := e.stored(t).Herdr; got != newTabRef {
		t.Fatalf("stored Herdr = %+v, want %+v", got, newTabRef)
	}
}

func TestReopen_ClosedResume_WarnsAboutHerdrRestart_WhenRegistrationFails(t *testing.T) {
	tests := []struct {
		name   string
		handle func(e *reopenEnv)
	}{
		{"report-agent fails", func(e *reopenEnv) {
			e.f.handlers["pane report-agent"] = failWith([]byte(`{"id":"x","error":{"code":"pane_not_found","message":"gone"}}`))
		}},
		{"version unreadable", func(e *reopenEnv) {
			e.f.handlers["--version"] = replyWith([]byte("not herdr"))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReopenEnv(t, StatusClosed)
			e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}}
			tt.handle(e)

			res, err := e.reopen(ReopenOpts{})
			if err != nil {
				t.Fatalf("err = %v, want the reopen to succeed", err)
			}

			if res.Action != ReopenResumed {
				t.Fatalf("Action = %q, want %q", res.Action, ReopenResumed)
			}
			if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "herdr restart") {
				t.Fatalf("Warnings = %q, want one mentioning a herdr restart", res.Warnings)
			}
			want := e.reopened(newTabRef)
			if got := e.stored(t); !reflect.DeepEqual(got, want) {
				t.Fatalf("stored task = %+v, want %+v", got, want)
			}
		})
	}
}

func TestReopen_RegistersNothing_WhenNotAResumedClosedTask(t *testing.T) {
	resumable := &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}}
	tests := []struct {
		name   string
		status string
		opts   ReopenOpts
		noSess bool
	}{
		{"stopped task resumed", StatusStopped, ReopenOpts{}, false},
		{"closed task fresh", StatusClosed, ReopenOpts{Fresh: true}, false},
		{"closed task without a stored session", StatusClosed, ReopenOpts{}, true},
		{"running task", "idle", ReopenOpts{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReopenEnv(t, tt.status)
			e.ad.resume = resumable
			if tt.noSess {
				e.task.AgentSessionID = ""
				if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
					t.Fatal(err)
				}
			}

			res, err := e.reopen(tt.opts)
			if err != nil {
				t.Fatal(err)
			}

			if got := reportAgentCalls(e.f); len(got) != 0 {
				t.Errorf("report-agent calls = %q, want none", got)
			}
			if len(res.Warnings) != 0 {
				t.Errorf("Warnings = %q, want none", res.Warnings)
			}
		})
	}
}

// withTranscript stores a session transcript path on the seeded task and
// returns it.
func (e *reopenEnv) withTranscript(t *testing.T, path string) {
	t.Helper()
	e.task.AgentTranscript = path
	if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
		t.Fatal(err)
	}
}

func existingTranscript(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sess-aaaa1111.jsonl")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func missingTranscript(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "gone", "sess-aaaa1111.jsonl")
}

func assertOneNewAgentWarning(t *testing.T, warnings []string) {
	t.Helper()
	if len(warnings) != 1 || !strings.Contains(warnings[0], "sess-aaaa1111") || !strings.Contains(warnings[0], "started a new agent") {
		t.Fatalf("Warnings = %q, want one naming sess-aaaa1111 and saying a new agent was started", warnings)
	}
}

func TestReopen_StartsNewAgentWithWarning_WhenTranscriptIsGone(t *testing.T) {
	for _, status := range []string{StatusClosed, StatusStopped} {
		t.Run(status, func(t *testing.T) {
			e := newReopenEnv(t, status)
			e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}}
			e.withTranscript(t, missingTranscript(t))

			res, err := e.reopen(ReopenOpts{})
			if err != nil {
				t.Fatal(err)
			}

			if res.Action != ReopenStarted {
				t.Fatalf("Action = %q, want %q", res.Action, ReopenStarted)
			}
			assertOneNewAgentWarning(t, res.Warnings)
			if len(e.ad.resumed) != 0 {
				t.Fatalf("resumed = %q, want Resume not tried", e.ad.resumed)
			}
			if got := reportAgentCalls(e.f); len(got) != 0 {
				t.Fatalf("report-agent calls = %q, want none for a started agent", got)
			}
		})
	}
}

func TestReopen_Resumes_WhenTranscriptExists(t *testing.T) {
	for _, status := range []string{StatusClosed, StatusStopped} {
		t.Run(status, func(t *testing.T) {
			e := newReopenEnv(t, status)
			e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}}
			e.withTranscript(t, existingTranscript(t))

			res, err := e.reopen(ReopenOpts{})
			if err != nil {
				t.Fatal(err)
			}

			if res.Action != ReopenResumed {
				t.Fatalf("Action = %q, want %q", res.Action, ReopenResumed)
			}
			if len(res.Warnings) != 0 {
				t.Fatalf("Warnings = %q, want none", res.Warnings)
			}
			if len(e.ad.resumed) == 0 || slices.ContainsFunc(e.ad.resumed, func(id string) bool { return id != "sess-aaaa1111" }) {
				t.Fatalf("resumed = %q, want only sess-aaaa1111", e.ad.resumed)
			}
		})
	}
}

func TestReopen_StartsFreshWithoutWarning_WhenFreshAndTranscriptIsGone(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}}
	e.withTranscript(t, missingTranscript(t))

	res, err := e.reopen(ReopenOpts{Fresh: true})
	if err != nil {
		t.Fatal(err)
	}

	if res.Action != ReopenStarted {
		t.Fatalf("Action = %q, want %q", res.Action, ReopenStarted)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("Warnings = %q, want none for a fresh start", res.Warnings)
	}
}

func reopenIntoRecreatedWorkspace(t *testing.T) *reopenEnv {
	t.Helper()
	e := newReopenEnv(t, StatusClosed)
	e.f.handlers["workspace list"] = replyWith([]byte(reopenNoWorkspaces))
	e.f.handlers["workspace create"] = replyWith(bytes.ReplaceAll(herdrFixture(t, "workspace-create.json"), []byte("w1"), []byte("w9")))
	newTab := bytes.ReplaceAll(herdrFixture(t, "tab-create.json"), []byte("w1:t2"), []byte("w9:t5"))
	newTab = bytes.ReplaceAll(newTab, []byte("w1:p2"), []byte("w9:p7"))
	e.f.handlers["tab create"] = replyWith(bytes.ReplaceAll(newTab, []byte(`"workspace_id":"w1"`), []byte(`"workspace_id":"w9"`)))
	tabs := `{"id":"cli:tab:list","result":{"tabs":[` +
		`{"agent_status":"unknown","focused":false,"label":"home","number":1,"pane_count":1,"tab_id":"w9:t1","workspace_id":"w9"},` +
		`{"agent_status":"unknown","focused":false,"label":"t1","number":2,"pane_count":1,"tab_id":"w9:t5","workspace_id":"w9"}],"type":"tab_list"}}`
	e.f.handlers["tab list"] = func(args []string) ([]byte, error) {
		if slices.Contains(args, "w9") {
			return []byte(tabs), nil
		}
		return []byte(reopenHomeTabOnly), nil
	}
	return e
}

func TestReopen_ClosedTask_ClosesHomeTab_WhenItRecreatedTheWorkspace(t *testing.T) {
	e := reopenIntoRecreatedWorkspace(t)

	res, err := e.reopen(ReopenOpts{})
	if err != nil {
		t.Fatal(err)
	}

	assertTabClosed(t, e.f, "w9:t1")
	if len(res.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", res.Warnings)
	}
	if got := loadState(t, e.store).Workspaces["shop"].HomeTabID; got != "" {
		t.Errorf("stored home tab = %q, want none once closed", got)
	}
}

func TestReopen_ClosedTask_KeepsHomeTab_WhenCallerRunsInIt(t *testing.T) {
	e := reopenIntoRecreatedWorkspace(t)
	e.m.CallerTab = "w9:t1"

	if _, err := e.reopen(ReopenOpts{}); err != nil {
		t.Fatal(err)
	}

	assertNoTabClose(t, e.f)
}

func TestReopen_ClosedTask_WarnsAndKeepsTab_WhenHomeTabCloseFails(t *testing.T) {
	e := reopenIntoRecreatedWorkspace(t)
	e.f.handlers["tab close"] = failWith([]byte(`{"id":"cli:tab:close","error":{"code":"internal","message":"boom"}}`))

	res, err := e.reopen(ReopenOpts{})
	if err != nil {
		t.Fatal(err)
	}

	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "task reopened, but the home tab could not be closed") {
		t.Errorf("warnings = %q, want one about the home tab", res.Warnings)
	}
	if got := e.stored(t).Herdr.TabID; got != "w9:t5" {
		t.Errorf("stored tab = %q, want the task kept in its new tab", got)
	}
}

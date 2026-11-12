package task

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

func stoppedCommand(dir, id string, env, argv []string) string {
	envArgv := append([]string{"env", "MULTIROOT_TASK_ID=" + id}, env...)
	envArgv = append(envArgv, argv...)
	return adapter.ShellJoin([]string{"cd", dir}) + " && " + adapter.ShellJoin(envArgv)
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
	assertLastCalls(t, e.f, []string{"pane", "run", "w1:p7", adapter.ShellJoin(e.ad.launch.Argv)})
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
			if got := paneCommand(t, e.f); !strings.Contains(got, "claude") {
				t.Fatalf("pane command = %q, want the agent launched", got)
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
		[]string{"pane", "run", "w1:p7", adapter.ShellJoin(e.ad.launch.Argv)},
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
	if !reflect.DeepEqual(e.ad.resumed, []string{"sess-aaaa1111"}) {
		t.Fatalf("resumed = %q, want sess-aaaa1111", e.ad.resumed)
	}
	create := []string{
		"tab", "create", "--workspace", "w1", "--cwd", "/src/shop", "--label", "t1", "--no-focus",
		"--env", "MULTIROOT_TASK_ID=aaaa1111", "--env", "A=1", "--env", "B=2", "--env", "R=1",
	}
	assertLastCalls(t, e.f, create, []string{"pane", "run", "w1:p7", adapter.ShellJoin(e.ad.resume.Argv)})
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
			if !strings.Contains(paneCommand(t, e.f), adapter.ShellJoin(e.ad.launch.Argv)) {
				t.Fatalf("pane command = %q, want the start argv", paneCommand(t, e.f))
			}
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
			if strings.Contains(paneCommand(t, e.f), "--resume") {
				t.Fatalf("pane command = %q, want the start argv", paneCommand(t, e.f))
			}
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
			last := e.ad.specs[len(e.ad.specs)-1]
			if !reflect.DeepEqual(last, want) {
				t.Fatalf("Spec = %+v, want %+v", last, want)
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

func TestReopen_WritesLaunchFilesAndReportsWarnings(t *testing.T) {
	for _, status := range []string{StatusClosed, StatusStopped} {
		t.Run(status, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state", "claude-hooks.json")
			e := newReopenEnv(t, status)
			e.ad.resume = &adapter.Launch{
				Argv:     []string{"claude", "--resume", "x"},
				Files:    map[string][]byte{path: []byte("hook\n")},
				Warnings: []string{"untested codex"},
			}

			res, err := e.reopen(ReopenOpts{})
			if err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != "hook\n" {
				t.Fatalf("launch file = %q, %v, want its content written", b, err)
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
	var runs [][]string
	for _, c := range e.f.calls {
		if len(c) >= 2 && c[0] == "pane" && c[1] == "run" {
			runs = append(runs, c)
		}
	}
	want := calls([]string{"pane", "run", "w1:p7", adapter.ShellJoin(e.ad.launch.Argv)})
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
		[]string{"pane", "run", "w1:p7", adapter.ShellJoin(e.ad.launch.Argv)},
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
		[]string{"pane", "run", "w9:p7", adapter.ShellJoin(e.ad.launch.Argv)},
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
		[]string{"pane", "run", "w1:p7", adapter.ShellJoin(e.ad.launch.Argv)},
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
	want.Workspaces = map[string]WorkspaceState{"shop": {HerdrWorkspaceID: "w9"}}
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
		[]string{"pane", "run", "w1:p7", adapter.ShellJoin(e.ad.launch.Argv)},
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

	cmd := stoppedCommand("/src/shop", "aaaa1111", []string{"A=1", "B=2", "R=1", "S=2"}, e.ad.resume.Argv)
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
		[]string{"pane", "run", "w1:p2", stoppedCommand("/src/shop", "aaaa1111", []string{"A=1", "B=2"}, e.ad.launch.Argv)},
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
	assertLastCalls(t, e.f, []string{"pane", "run", "w1:p2", stoppedCommand("/src/shop", "aaaa1111", []string{"A=1", "B=2"}, e.ad.launch.Argv)})
	assertStateUnchanged(t, e.store, before)
}

func lastCall(f *fakeHerdr) []string {
	if len(f.calls) == 0 {
		return []string{"", ""}
	}
	return f.calls[len(f.calls)-1]
}

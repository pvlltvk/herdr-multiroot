package task

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

var startNow = time.Date(2026, 11, 1, 15, 4, 5, 0, time.UTC)

type fakeAdapter struct {
	name   string
	launch adapter.Launch
	err    error
	specs  []adapter.Spec
	// resume is returned by Resume when set; resumed records the ids asked.
	resume  *adapter.Launch
	resumed []string
}

func (a *fakeAdapter) Name() string { return a.name }

func (a *fakeAdapter) Start(s adapter.Spec) (adapter.Launch, error) {
	a.specs = append(a.specs, s)
	return a.launch, a.err
}

func (a *fakeAdapter) Resume(sessionID string, s adapter.Spec) (adapter.Launch, bool) {
	a.specs = append(a.specs, s)
	a.resumed = append(a.resumed, sessionID)
	if a.resume == nil {
		return adapter.Launch{}, false
	}
	return *a.resume, true
}

func newFakeAdapter(name string) *fakeAdapter {
	return &fakeAdapter{name: name, launch: adapter.Launch{Argv: []string{name, "--prompt", "it's here"}}}
}

func startHandlers(t *testing.T) map[string]herdrHandler {
	t.Helper()
	h := createHandlers(t)
	h["tab create"] = replyWith(herdrFixture(t, "tab-create.json"))
	h["tab focus"] = replyWith(herdrFixture(t, "tab-focus.json"))
	h["tab close"] = replyWith(herdrFixture(t, "tab-close.json"))
	h["tab list"] = replyWith(herdrFixture(t, "tab-list.json"))
	h["pane run"] = replyWith(herdrFixture(t, "tab-focus.json"))
	return h
}

func newStartManager(t *testing.T, f *fakeHerdr, ws workspace.Workspace, adapters ...adapter.Adapter) (*Manager, *Store) {
	t.Helper()
	m, store := newOpenManager(t, f, ws)
	m.Now = func() time.Time { return startNow }
	m.Self = "/opt/multiroot"
	m.Adapters = map[string]adapter.Adapter{}
	for _, a := range adapters {
		m.Adapters[a.Name()] = a
	}
	return m, store
}

func seedTasks(t *testing.T, s *Store, tasks ...Task) {
	t.Helper()
	err := s.Update(func(st *State) error {
		st.Tasks = append(st.Tasks, tasks...)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func startWorkspace() workspace.Workspace {
	ws := shopWorkspace()
	ws.Env = map[string]string{"B": "2", "A": "1"}
	return ws
}

func TestStart_RejectsInvalidTaskName(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	before := loadState(t, store)

	_, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "Bad Name"})
	if err == nil || !strings.Contains(err.Error(), "Bad Name") {
		t.Fatalf("err = %v, want error naming Bad Name", err)
	}
	f.assertCalls(t)
	assertStateUnchanged(t, store, before)
}

func TestStart_RejectsUnknownAgent(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	before := loadState(t, store)

	_, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Agent: "nosuchagent"})
	if err == nil || !strings.Contains(err.Error(), "nosuchagent") {
		t.Fatalf("err = %v, want error naming nosuchagent", err)
	}
	f.assertCalls(t)
	assertStateUnchanged(t, store, before)
}

func TestStart_RejectsDuplicateTaskName_WhenSameWorkspace(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	existing := sampleTask("aaaa1111")
	existing.Name = "t1"
	seedTasks(t, store, existing)
	before := loadState(t, store)

	_, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err == nil || !strings.Contains(err.Error(), "t1") {
		t.Fatalf("err = %v, want error naming t1", err)
	}
	f.assertCalls(t)
	assertStateUnchanged(t, store, before)
}

func TestStart_AllowsSameTaskName_WhenOtherWorkspace(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	other := sampleTask("aaaa1111")
	other.Workspace = "blog"
	other.Name = "t1"
	seedTasks(t, store, other)

	res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings = %q, want none", res.Warnings)
	}
	if got := loadState(t, store).Find("shop", "t1"); got == nil {
		t.Fatal("task shop/t1 was not stored")
	}
}

func TestStart_ReturnsLookupError_WhenWorkspaceUnknown(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	before := loadState(t, store)

	_, err := m.Start(context.Background(), StartOpts{Workspace: "missing", Task: "t1"})
	if !errors.Is(err, errWorkspaceMissing) {
		t.Fatalf("err = %v, want errWorkspaceMissing", err)
	}
	f.assertCalls(t)
	assertStateUnchanged(t, store, before)
}

func TestStart_FailsBeforeHerdr_WhenNotesFileMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	f := &fakeHerdr{handlers: startHandlers(t)}
	ws := startWorkspace()
	ws.Notes = "~/notes.md"
	m, store := newStartManager(t, f, ws, newFakeAdapter("claude"))
	before := loadState(t, store)

	_, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err == nil {
		t.Fatal("expected error")
	}
	f.assertCalls(t)
	assertStateUnchanged(t, store, before)
}

func TestStart_PassesExpandedNotesPath_WhenNotesFileExists(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	notes := filepath.Join(home, "notes.md")
	if err := os.WriteFile(notes, []byte("# notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeHerdr{handlers: startHandlers(t)}
	ws := startWorkspace()
	ws.Notes = "~/notes.md"
	fake := newFakeAdapter("claude")
	m, _ := newStartManager(t, f, ws, fake)

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err != nil {
		t.Fatal(err)
	}
	if len(fake.specs) != 1 || fake.specs[0].Notes != notes {
		t.Fatalf("specs = %+v, want one with Notes %q", fake.specs, notes)
	}
}

func TestStart_RunsAgentInNewTab_WhenNoStoredWorkspaceID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	f := &fakeHerdr{handlers: startHandlers(t)}
	ws := startWorkspace()
	ws.Repos = []workspace.Repo{{Path: "~/code/shop"}, {Path: "/src/shop-api"}}
	fake := newFakeAdapter("claude")
	fake.launch.Env = []string{"ADAPTER_ONE=1", "ADAPTER_TWO=2"}
	m, store := newStartManager(t, f, ws, fake)

	res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Focus: true})
	if err != nil {
		t.Fatal(err)
	}

	stored := loadState(t, store).Find("shop", "t1")
	if stored == nil {
		t.Fatal("task shop/t1 was not stored")
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}$`).MatchString(stored.ID) {
		t.Fatalf("ID = %q, want 8 lowercase hex characters", stored.ID)
	}
	primary := filepath.Join(home, "code", "shop")
	f.assertCalls(t,
		[]string{"workspace", "create", "--cwd", primary, "--label", "shop", "--no-focus", "--env", "A=1", "--env", "B=2"},
		[]string{"tab", "rename", "w1:t1", "home"},
		[]string{
			"tab", "create", "--workspace", "w1", "--cwd", primary, "--label", "t1", "--no-focus",
			"--env", "MULTIROOT_TASK_ID=" + stored.ID, "--env", "A=1", "--env", "B=2",
			"--env", "ADAPTER_ONE=1", "--env", "ADAPTER_TWO=2",
		},
		[]string{"pane", "run", "w1:p2", relaunchCommand(stored.ID, false)},
		[]string{"tab", "focus", "w1:t2"},
		[]string{"tab", "list", "--workspace", "w1"},
		[]string{"tab", "close", "w1:t1"},
	)

	wantDirs := []string{primary, "/src/shop-api"}
	if len(fake.specs) != 1 {
		t.Fatalf("adapter called %d times, want 1", len(fake.specs))
	}
	spec := fake.specs[0]
	if spec.TaskID != stored.ID {
		t.Fatalf("Spec.TaskID = %q, want %q", spec.TaskID, stored.ID)
	}
	if !reflect.DeepEqual(spec.Dirs, wantDirs) {
		t.Fatalf("Spec.Dirs = %q, want %q", spec.Dirs, wantDirs)
	}
	if spec.Notes != "" {
		t.Fatalf("Spec.Notes = %q, want empty", spec.Notes)
	}

	want := Task{
		ID:        stored.ID,
		Workspace: "shop",
		Name:      "t1",
		Agent:     "claude",
		Isolated:  false,
		Dirs:      wantDirs,
		Herdr:     HerdrRef{WorkspaceID: "w1", TabID: "w1:t2", PaneID: "w1:p2"},
		CreatedAt: startNow,
		UpdatedAt: startNow,
	}
	if !reflect.DeepEqual(*stored, want) {
		t.Fatalf("stored task = %+v, want %+v", *stored, want)
	}
	if !reflect.DeepEqual(res.Task, *stored) {
		t.Fatalf("result task = %+v, want %+v", res.Task, *stored)
	}
	if got := loadState(t, store).Workspaces["shop"].HerdrWorkspaceID; got != "w1" {
		t.Fatalf("stored workspace id = %q, want w1", got)
	}
}

func TestStart_DoesNotFocusTab_WhenFocusFalse(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, _ := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		if len(c) >= 2 && c[0] == "tab" && c[1] == "focus" {
			t.Fatalf("unexpected tab focus call: %q", c)
		}
	}
}

func TestStart_ReusesListedWorkspace_WhenStoredIDStillListed(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	fake := newFakeAdapter("claude")
	m, store := newStartManager(t, f, startWorkspace(), fake)
	err := store.Update(func(st *State) error {
		st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"}); err != nil {
		t.Fatal(err)
	}
	id := loadState(t, store).Find("shop", "t1").ID
	f.assertCalls(t,
		[]string{"workspace", "list"},
		[]string{
			"tab", "create", "--workspace", "w1", "--cwd", "/src/shop", "--label", "t1", "--no-focus",
			"--env", "MULTIROOT_TASK_ID=" + id, "--env", "A=1", "--env", "B=2",
		},
		[]string{"pane", "run", "w1:p2", relaunchCommand(id, false)},
	)
}

func TestStart_SavesNothing_WhenTabCreateFails(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	f.handlers["tab create"] = failWith([]byte(`{"id":"cli:tab:create","error":{"code":"workspace_not_found","message":"workspace w1 not found"}}`))
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	err := store.Update(func(st *State) error {
		st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	before := loadState(t, store)

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Focus: true}); err == nil {
		t.Fatal("expected error")
	}
	for _, c := range f.calls {
		if c[0] == "pane" {
			t.Fatalf("unexpected pane call after tab create failed: %q", c)
		}
	}
	assertStateUnchanged(t, store, before)
}

func TestStart_ClosesTab_WhenPaneRunFails(t *testing.T) {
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

	if _, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Focus: true}); err == nil {
		t.Fatal("expected error")
	}
	n := len(f.calls)
	if n < 2 {
		t.Fatalf("herdr calls = %q, want pane run followed by tab close", f.calls)
	}
	if !reflect.DeepEqual(f.calls[n-2], []string{"pane", "run", "w1:p2", relaunchCommand(tabCreateTaskID(t, f), false)}) ||
		!reflect.DeepEqual(f.calls[n-1], []string{"tab", "close", "w1:t2"}) {
		t.Fatalf("last herdr calls = %q, want pane run then tab close w1:t2", f.calls[n-2:])
	}
	assertStateUnchanged(t, store, before)
}

func TestStart_ClosesTab_WhenContextEndsDuringPaneRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &fakeHerdr{handlers: startHandlers(t)}
	f.handlers["pane run"] = func([]string) ([]byte, error) {
		cancel()
		return nil, context.Canceled
	}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	err := store.Update(func(st *State) error {
		st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	before := loadState(t, store)

	_, err = m.Start(ctx, StartOpts{Workspace: "shop", Task: "t1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if strings.Contains(err.Error(), "close new tab") {
		t.Fatalf("err = %v, want the new tab closed despite the cancelled context", err)
	}
	if last := f.calls[len(f.calls)-1]; !reflect.DeepEqual(last, []string{"tab", "close", "w1:t2"}) {
		t.Fatalf("last herdr call = %q, want tab close w1:t2", last)
	}
	assertStateUnchanged(t, store, before)
}

func TestStart_WarnsAboutSharedCheckouts_WhenWorkspaceHasOtherTask(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	running := sampleTask("aaaa1111")
	running.Name = "billing"
	running.Isolated = false
	seedTasks(t, store, running)

	res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 1 {
		t.Fatalf("warnings = %q, want exactly one", res.Warnings)
	}
	if !strings.Contains(res.Warnings[0], "billing") || !strings.Contains(res.Warnings[0], "shared") {
		t.Fatalf("warning = %q, want it to name billing and say the checkouts are shared", res.Warnings[0])
	}
	if loadState(t, store).Find("shop", "t1") == nil {
		t.Fatal("task shop/t1 was not stored")
	}
}

func TestStart_NoWarning_WhenOtherTaskInDifferentWorkspace(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	m, store := newStartManager(t, f, startWorkspace(), newFakeAdapter("claude"))
	other := sampleTask("aaaa1111")
	other.Workspace = "blog"
	seedTasks(t, store, other)

	res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings = %q, want none", res.Warnings)
	}
}

func TestStart_UsesWorkspaceDefaultAgent_WhenAgentEmpty(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	ws := startWorkspace()
	ws.DefaultAgent = "codexish"
	claude, codexish := newFakeAdapter("claude"), newFakeAdapter("codexish")
	m, store := newStartManager(t, f, ws, claude, codexish)

	res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(codexish.specs) != 1 || len(claude.specs) != 0 {
		t.Fatalf("adapter calls: codexish=%d claude=%d, want 1 and 0", len(codexish.specs), len(claude.specs))
	}
	if res.Task.Agent != "codexish" || loadState(t, store).Find("shop", "t1").Agent != "codexish" {
		t.Fatalf("Agent = %q, want codexish", res.Task.Agent)
	}
}

func TestStart_UsesClaude_WhenAgentAndDefaultAgentEmpty(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	claude := newFakeAdapter("claude")
	m, _ := newStartManager(t, f, startWorkspace(), claude)

	res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(claude.specs) != 1 {
		t.Fatalf("claude adapter called %d times, want 1", len(claude.specs))
	}
	if res.Task.Agent != "claude" {
		t.Fatalf("Agent = %q, want claude", res.Task.Agent)
	}
}

func TestStart_PassesNotesTextToCodexNotThePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	notes := filepath.Join(home, "notes.md")
	if err := os.WriteFile(notes, []byte("don't stop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &fakeHerdr{handlers: startHandlers(t)}
	ws := startWorkspace()
	ws.Notes = "~/notes.md"
	codex := adapter.NewCodex(
		func() (string, error) { return "codex-cli 0.167.0", nil },
		func() (string, error) { return "be terse", nil },
	)
	m, _ := newStartManager(t, f, ws, codex)

	res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Agent: "codex"})
	if err != nil {
		t.Fatal(err)
	}

	if got, want := paneCommand(t, f), relaunchCommand(res.Task.ID, false); got != want {
		t.Fatalf("pane command = %q, want %q", got, want)
	}
	// The agent's argv is worked out when the relaunch command runs.
	rl, err := m.Relaunch(context.Background(), res.Task.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	cmd := strings.Join(rl.Argv, " ")
	if !strings.Contains(cmd, "developer_instructions") || !strings.Contains(cmd, `don\u0027t stop`) || !strings.Contains(cmd, "be terse") {
		t.Fatalf("relaunch argv = %q, want developer_instructions with the user's instructions and the notes text", cmd)
	}
	if strings.Contains(cmd, notes) {
		t.Fatalf("relaunch argv = %q, want the notes text and not the path %q", cmd, notes)
	}
}

func TestStart_ReportsLaunchWarnings(t *testing.T) {
	f := &fakeHerdr{handlers: startHandlers(t)}
	fake := newFakeAdapter("codex")
	fake.launch.Warnings = []string{"codex 0.168.0 is untested: this task cannot be resumed"}
	m, _ := newStartManager(t, f, startWorkspace(), fake)

	res, err := m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Agent: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Warnings, fake.launch.Warnings) {
		t.Fatalf("Warnings = %q, want %q", res.Warnings, fake.launch.Warnings)
	}
}

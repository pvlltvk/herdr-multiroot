package task

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
)

func (e *reopenEnv) relaunch(fresh bool) (Relaunch, error) {
	return e.m.Relaunch(context.Background(), "aaaa1111", fresh)
}

func TestRelaunch_ReturnsResumeCommand_WhenSessionStored(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}, Env: []string{"R=1", "S=2"}}
	before := loadState(t, e.store)

	got, err := e.relaunch(false)
	if err != nil {
		t.Fatal(err)
	}

	want := Relaunch{
		Dir:    "/src/shop",
		Argv:   []string{"claude", "--resume", "sess-aaaa1111"},
		Env:    []string{"MULTIROOT_TASK_ID=aaaa1111", "A=1", "B=2", "R=1", "S=2"},
		Action: ReopenResumed,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Relaunch = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(e.ad.resumed, []string{"sess-aaaa1111"}) {
		t.Fatalf("resumed = %q, want sess-aaaa1111", e.ad.resumed)
	}
	e.f.assertCalls(t)
	assertStateUnchanged(t, e.store, before)
}

func TestRelaunch_ReturnsStartCommand(t *testing.T) {
	tests := []struct {
		name   string
		fresh  bool
		resume *adapter.Launch
		noSess bool
		asked  []string
	}{
		{"fresh with a stored session", true, &adapter.Launch{Argv: []string{"claude", "--resume", "x"}}, false, nil},
		{"no stored session", false, &adapter.Launch{Argv: []string{"claude", "--resume", "x"}}, true, nil},
		{"adapter cannot resume", false, nil, false, []string{"sess-aaaa1111"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReopenEnv(t, StatusClosed)
			e.ad.resume = tt.resume
			e.ad.launch.Env = []string{"ADAPTER_ONE=1"}
			if tt.noSess {
				e.task.AgentSessionID = ""
				if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
					t.Fatal(err)
				}
			}

			got, err := e.relaunch(tt.fresh)
			if err != nil {
				t.Fatal(err)
			}

			want := Relaunch{
				Dir:    "/src/shop",
				Argv:   e.ad.launch.Argv,
				Env:    []string{"MULTIROOT_TASK_ID=aaaa1111", "A=1", "B=2", "ADAPTER_ONE=1"},
				Action: ReopenStarted,
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("Relaunch = %+v, want %+v", got, want)
			}
			if !reflect.DeepEqual(e.ad.resumed, tt.asked) {
				t.Fatalf("resumed = %q, want %q", e.ad.resumed, tt.asked)
			}
		})
	}
}

func TestRelaunch_WritesLaunchFiles(t *testing.T) {
	for _, resume := range []bool{false, true} {
		name := "start"
		if resume {
			name = "resume"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state", "claude-hooks.json")
			e := newReopenEnv(t, StatusClosed)
			files := map[string][]byte{path: []byte("hook\n")}
			if resume {
				e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "x"}, Files: files}
			} else {
				e.ad.launch.Files = files
			}

			if _, err := e.relaunch(false); err != nil {
				t.Fatal(err)
			}

			if b, err := os.ReadFile(path); err != nil || string(b) != "hook\n" {
				t.Fatalf("launch file = %q, %v, want its content written", b, err)
			}
		})
	}
}

func TestRelaunch_PassesSpecToAdapter(t *testing.T) {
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

	if _, err := e.relaunch(true); err != nil {
		t.Fatal(err)
	}

	want := adapter.Spec{
		TaskID: "aaaa1111", Dirs: e.task.Dirs, Notes: notes, NotesText: "# notes\n",
		Self: "/opt/multiroot", StateDir: e.store.Dir(),
	}
	if len(e.ad.specs) != 1 || !reflect.DeepEqual(e.ad.specs[0], want) {
		t.Fatalf("Specs = %+v, want [%+v]", e.ad.specs, want)
	}
}

func TestRelaunch_Fails_WhenTaskCannotBeLaunched(t *testing.T) {
	tests := []struct {
		name   string
		taskID string
		mutate func(e *reopenEnv)
		check  func(t *testing.T, err error)
	}{
		{"unknown task", "ffffffff", func(*reopenEnv) {}, func(t *testing.T, err error) {
			t.Helper()
			if !errors.Is(err, ErrTaskNotFound) {
				t.Fatalf("err = %v, want ErrTaskNotFound", err)
			}
		}},
		{"workspace file gone", "aaaa1111", func(e *reopenEnv) { delete(e.ws, "shop") }, func(t *testing.T, err error) {
			t.Helper()
			if err == nil || !strings.Contains(err.Error(), "shop/t1") {
				t.Fatalf("err = %v, want an error naming shop/t1", err)
			}
		}},
		{"notes file missing", "aaaa1111", func(e *reopenEnv) {
			t.Setenv("HOME", t.TempDir())
			w := e.ws["shop"]
			w.Notes = "~/notes.md"
			e.ws["shop"] = w
		}, func(t *testing.T, err error) {
			t.Helper()
			if err == nil || !strings.Contains(err.Error(), "notes file") {
				t.Fatalf("err = %v, want the missing notes file", err)
			}
		}},
		{"isolated worktree gone", "aaaa1111", func(e *reopenEnv) {
			root := t.TempDir()
			e.task.Isolated = true
			e.task.Dirs = []string{root, filepath.Join(root, "gone")}
			if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
				t.Fatal(err)
			}
		}, func(t *testing.T, err error) {
			t.Helper()
			if !errors.Is(err, ErrWorktreeGone) {
				t.Fatalf("err = %v, want ErrWorktreeGone", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newReopenEnv(t, StatusClosed)
			tt.mutate(e)
			before := loadState(t, e.store)

			_, err := e.m.Relaunch(context.Background(), tt.taskID, false)

			tt.check(t, err)
			e.f.assertCalls(t)
			assertStateUnchanged(t, e.store, before)
		})
	}
}

func TestRelaunch_StartsFreshAgent_WhenTranscriptIsGone(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}}
	e.ad.launch.Env = []string{"ADAPTER_ONE=1"}
	e.withTranscript(t, missingTranscript(t))

	got, err := e.relaunch(false)
	if err != nil {
		t.Fatal(err)
	}

	if got.Action != ReopenStarted {
		t.Fatalf("Action = %q, want %q", got.Action, ReopenStarted)
	}
	if !reflect.DeepEqual(got.Argv, e.ad.launch.Argv) {
		t.Fatalf("Argv = %q, want the start command %q", got.Argv, e.ad.launch.Argv)
	}
	if !reflect.DeepEqual(got.Env, []string{"MULTIROOT_TASK_ID=aaaa1111", "A=1", "B=2", "ADAPTER_ONE=1"}) {
		t.Fatalf("Env = %q, want the start launch's env", got.Env)
	}
	assertOneNewAgentWarning(t, got.Warnings)
	if len(e.ad.resumed) != 0 {
		t.Fatalf("resumed = %q, want Resume not tried", e.ad.resumed)
	}
}

func TestRelaunch_ResumesWithoutWarning_WhenTranscriptExists(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}}
	e.withTranscript(t, existingTranscript(t))

	got, err := e.relaunch(false)
	if err != nil {
		t.Fatal(err)
	}

	if got.Action != ReopenResumed || !reflect.DeepEqual(got.Argv, e.ad.resume.Argv) {
		t.Fatalf("Relaunch = %+v, want the resume command", got)
	}
	if len(got.Warnings) != 0 {
		t.Fatalf("Warnings = %q, want none", got.Warnings)
	}
}

func TestRelaunch_Resumes_WhenNoTranscriptStored(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}}

	got, err := e.relaunch(false)
	if err != nil {
		t.Fatal(err)
	}

	if got.Action != ReopenResumed || len(got.Warnings) != 0 {
		t.Fatalf("Action = %q, Warnings = %q, want a resume without warnings", got.Action, got.Warnings)
	}
}

func TestRelaunch_StartsWithoutWarning_WhenFreshAndTranscriptIsGone(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	e.ad.resume = &adapter.Launch{Argv: []string{"claude", "--resume", "sess-aaaa1111"}}
	e.withTranscript(t, missingTranscript(t))

	got, err := e.relaunch(true)
	if err != nil {
		t.Fatal(err)
	}

	if got.Action != ReopenStarted || len(got.Warnings) != 0 {
		t.Fatalf("Action = %q, Warnings = %q, want a start without warnings", got.Action, got.Warnings)
	}
}

func TestRelaunch_StoresSessionIDOfNewLaunch(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		t.Run(map[bool]string{false: "stored session cannot resume", true: "fresh"}[fresh], func(t *testing.T) {
			e := newReopenEnv(t, StatusClosed)
			e.ad.launch.SessionID = "new-session"
			e.task.AgentTranscript = "/old/transcript.jsonl"
			if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
				t.Fatal(err)
			}

			if _, err := e.relaunch(fresh); err != nil {
				t.Fatal(err)
			}

			got := loadState(t, e.store).Tasks[0]
			if got.AgentSessionID != "new-session" || got.AgentTranscript != "" {
				t.Fatalf("session = %q, transcript = %q, want new-session and no transcript", got.AgentSessionID, got.AgentTranscript)
			}
		})
	}
}

func TestRelaunch_KeepsStoredSessionWhenLaunchChoseNone(t *testing.T) {
	e := newReopenEnv(t, StatusClosed)
	before := loadState(t, e.store)

	if _, err := e.relaunch(true); err != nil {
		t.Fatal(err)
	}

	assertStateUnchanged(t, e.store, before)
}

func TestRelaunch_ResumedOmpGetsNotesText(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, "notes.md"), []byte("# notes\nline two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := newReopenEnv(t, StatusClosed)
	e.m.Adapters = map[string]adapter.Adapter{"omp": adapter.NewOmp(
		func() (string, error) { return "omp/19.7.0", nil },
		func() string { return "unused" },
	)}
	w := e.ws["shop"]
	w.Notes = "~/notes.md"
	e.ws["shop"] = w
	e.task.Agent, e.task.AgentSessionID = "omp", "1111-session"
	if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
		t.Fatal(err)
	}

	got, err := e.relaunch(false)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"omp", "--session-id", "1111-session", "--append-system-prompt", "# notes\nline two\n", "--add-dir", "/src/shop-api"}
	if got.Action != ReopenResumed || !reflect.DeepEqual(got.Argv, want) {
		t.Fatalf("Relaunch = %v %q, want resumed %q", got.Action, got.Argv, want)
	}
}

func newOmpRelaunchEnv(t *testing.T) *reopenEnv {
	t.Helper()
	e := newReopenEnv(t, StatusClosed)
	ad := newFakeAdapter("omp")
	ad.launch.SessionID = "new-session"
	ad.resume = &adapter.Launch{Argv: []string{"omp", "--session-id", "new-session"}}
	e.ad = ad
	e.m.Adapters = map[string]adapter.Adapter{"omp": ad}
	e.task.Agent, e.task.AgentSessionID = "omp", ""
	if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestRelaunch_RegistersResume_WhenLaunchChoseSession(t *testing.T) {
	e := newOmpRelaunchEnv(t)

	got, err := e.relaunch(false)
	if err != nil {
		t.Fatal(err)
	}

	if len(got.Warnings) != 0 {
		t.Fatalf("Warnings = %q, want none", got.Warnings)
	}
	calls := reportAgentCalls(e.f)
	if len(calls) != 1 {
		t.Fatalf("report-agent calls = %q, want one", calls)
	}
	call := strings.Join(calls[0], " ")
	for _, want := range []string{
		"pane report-agent w1:p2", "--agent omp", "--agent-session-id new-session",
		"env /opt/multiroot hook relaunch aaaa1111",
	} {
		if !strings.Contains(call, want) {
			t.Errorf("report-agent = %q, lacks %q", call, want)
		}
	}
}

func TestRelaunch_DoesNotRegisterResume(t *testing.T) {
	tests := []struct {
		name   string
		launch func(e *reopenEnv)
	}{
		{"launch chose no session", func(*reopenEnv) {}},
		{"resumed session", func(e *reopenEnv) {
			e.ad.launch.SessionID = ""
			e.task.AgentSessionID = "old-session"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newOmpRelaunchEnv(t)
			e.ad.launch.SessionID = ""
			tt.launch(e)
			if err := e.store.Update(func(st *State) error { st.Tasks[0] = e.task; return nil }); err != nil {
				t.Fatal(err)
			}

			if _, err := e.relaunch(false); err != nil {
				t.Fatal(err)
			}

			assertNoReport(t, e.f)
		})
	}
}

func TestRelaunch_Returns_WhenRegisteringFails(t *testing.T) {
	tests := []struct {
		name    string
		version herdrHandler
		warning bool
	}{
		{"herdr cannot relaunch agents", replyWith([]byte("herdr 0.9.1\n")), false},
		{"herdr is down", failWith([]byte("no server")), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newOmpRelaunchEnv(t)
			e.f.handlers["--version"] = tt.version

			got, err := e.relaunch(false)
			if err != nil {
				t.Fatal(err)
			}

			if len(got.Argv) == 0 || (len(got.Warnings) != 0) != tt.warning {
				t.Fatalf("Relaunch = %+v, want its command and warning = %v", got, tt.warning)
			}
			if s := loadState(t, e.store).Tasks[0].AgentSessionID; s != "new-session" {
				t.Fatalf("stored session = %q, want new-session", s)
			}
			assertNoReport(t, e.f)
		})
	}
}

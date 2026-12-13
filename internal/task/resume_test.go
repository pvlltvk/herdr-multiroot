package task

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

const resumeTaskID = "aaaa1111"

func versionHandlers(t *testing.T, version string) map[string]herdrHandler {
	t.Helper()
	return map[string]herdrHandler{
		"--version":         replyWith([]byte("herdr " + version + "\n")),
		"pane report-agent": replyWith(nil),
	}
}

func resumeLaunch() *adapter.Launch {
	return &adapter.Launch{
		Argv: []string{"claude", "--resume", "sess-" + resumeTaskID, "--add-dir", "/wt/web"},
		Env:  []string{"CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1"},
	}
}

func resumeFixture(t *testing.T, version string) (*Manager, *Store, *fakeHerdr, *fakeAdapter) {
	t.Helper()
	f := &fakeHerdr{handlers: versionHandlers(t, version)}
	ad := newFakeAdapter("claude")
	ad.resume = resumeLaunch()
	m, store := newStartManager(t, f, startWorkspace(), ad)
	m.Self = "/opt/multiroot"
	seedTasks(t, store, sampleTask(resumeTaskID))
	return m, store, f, ad
}

func reportAgentCalls(f *fakeHerdr) [][]string {
	var calls [][]string
	for _, c := range f.calls {
		if len(c) >= 2 && c[0] == "pane" && c[1] == "report-agent" {
			calls = append(calls, c)
		}
	}
	return calls
}

func assertNoReport(t *testing.T, f *fakeHerdr) {
	t.Helper()
	if calls := reportAgentCalls(f); len(calls) != 0 {
		t.Fatalf("report-agent called: %q", calls)
	}
}

func TestRegisterResume_ReportsResumeCommand_WhenHerdrSupportsIt(t *testing.T) {
	m, _, f, ad := resumeFixture(t, "0.9.5")

	got, err := m.RegisterResume(context.Background(), resumeTaskID)
	if err != nil {
		t.Fatal(err)
	}

	seq := startNow.UnixNano()
	if want := (ResumeRegistration{PaneID: "w1:p2", Seq: seq}); got != want {
		t.Fatalf("registration = %+v, want %+v", got, want)
	}
	f.assertCalls(t,
		[]string{"--version"},
		[]string{
			"pane", "report-agent", "w1:p2",
			"--source", "multiroot", "--agent", "claude", "--state", "idle",
			"--seq", strconv.FormatInt(seq, 10),
			"--agent-session-id", "sess-" + resumeTaskID,
			"--",
			"env", "/opt/multiroot", "hook", "relaunch", resumeTaskID,
		},
	)
	if len(ad.resumed) != 1 || ad.resumed[0] != "sess-"+resumeTaskID {
		t.Fatalf("adapter resumed ids = %q, want sess-%s", ad.resumed, resumeTaskID)
	}
}

func TestRegisterResume_PassesTaskSpecToAdapter(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	f := &fakeHerdr{handlers: versionHandlers(t, "0.9.5")}
	ad := newFakeAdapter("claude")
	ad.resume = resumeLaunch()
	ws := startWorkspace()
	ws.Notes = "~/notes.md"
	m, store := newStartManager(t, f, ws, ad)
	m.Self = "/opt/multiroot"
	seedTasks(t, store, sampleTask(resumeTaskID))

	if _, err := m.RegisterResume(context.Background(), resumeTaskID); err != nil {
		t.Fatal(err)
	}

	want := adapter.Spec{
		TaskID:   resumeTaskID,
		Dirs:     []string{"/wt/api", "/wt/web"},
		Notes:    filepath.Join(home, "notes.md"),
		Self:     "/opt/multiroot",
		StateDir: store.Dir(),
	}
	if len(ad.specs) != 1 || !specEqual(ad.specs[0], want) {
		t.Fatalf("specs = %+v, want [%+v]", ad.specs, want)
	}
}

func specEqual(a, b adapter.Spec) bool {
	return a.TaskID == b.TaskID && strings.Join(a.Dirs, "\x00") == strings.Join(b.Dirs, "\x00") &&
		a.Notes == b.Notes && a.Self == b.Self && a.StateDir == b.StateDir
}

func TestRegisterResume_UsesBuiltinClaudeAdapter_WhenAdaptersNil(t *testing.T) {
	m, _, f, _ := resumeFixture(t, "0.9.5")
	m.Adapters = nil

	if _, err := m.RegisterResume(context.Background(), resumeTaskID); err != nil {
		t.Fatal(err)
	}

	calls := reportAgentCalls(f)
	if len(calls) != 1 {
		t.Fatalf("report-agent calls = %q, want 1", calls)
	}
	argv := strings.Join(calls[0], " ")
	for _, want := range []string{"--agent claude", "--agent-session-id sess-" + resumeTaskID, "-- env /opt/multiroot hook relaunch " + resumeTaskID} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv %q lacks %q", argv, want)
		}
	}
}

func TestRegisterResume_KeepsEnvAndAgentCommandOutOfTheArgv(t *testing.T) {
	m, _, f, _ := resumeFixture(t, "0.9.5")
	ws := startWorkspace()
	ws.Env = map[string]string{"API_TOKEN": "it's-s3cr3t", "A": strings.Repeat("x", 9000)}
	m.Workspaces = mapWorkspaces{ws.Name: ws}
	m.Adapters["claude"].(*fakeAdapter).resume.Env = []string{"LAUNCH_SECRET=l4unch"}

	if _, err := m.RegisterResume(context.Background(), resumeTaskID); err != nil {
		t.Fatalf("err = %v, want workspace env values to play no part in the registered argv", err)
	}

	calls := reportAgentCalls(f)
	if len(calls) != 1 {
		t.Fatalf("report-agent calls = %q, want 1", calls)
	}
	joined := strings.Join(calls[0], " ")
	for _, leaked := range []string{"s3cr3t", "API_TOKEN", "l4unch", "claude --resume", "xxxx"} {
		if strings.Contains(joined, leaked) {
			t.Errorf("report-agent call %q contains %q", joined, leaked)
		}
	}
}

func TestRegisterResume_DoesNotWriteLaunchFiles(t *testing.T) {
	m, store, _, ad := resumeFixture(t, "0.9.5")
	path := filepath.Join(store.Dir(), "claude-hooks.json")
	ad.resume.Files = map[string][]byte{path: []byte("hook\n")}

	if _, err := m.RegisterResume(context.Background(), resumeTaskID); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat %s = %v, want no launch file written by registering", path, err)
	}
}

func TestRegisterResume_ReturnsErrResumeUnsupported_WhenHerdr091(t *testing.T) {
	m, _, f, _ := resumeFixture(t, "0.9.1")

	_, err := m.RegisterResume(context.Background(), resumeTaskID)

	if !errors.Is(err, ErrResumeUnsupported) {
		t.Fatalf("err = %v, want ErrResumeUnsupported", err)
	}
	f.assertCalls(t, []string{"--version"})
}

func TestRegisterResume_RefusesArgvHerdrRejects(t *testing.T) {
	tests := []struct {
		name string
		self string
	}{
		{"apostrophe in the multiroot path", "/opt/it's/multiroot"},
		{"control character in the multiroot path", "/opt/multi\x03root"},
		{"over 8 KiB", "/opt/" + strings.Repeat("x", 9000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, store, f, _ := resumeFixture(t, "0.9.5")
			m.Self = tt.self
			err := m.RecordSession(context.Background(), SessionReport{
				Agent: "claude", TaskID: resumeTaskID, PaneID: "w1:p2", SessionID: "sess-stored",
				Cwd: "/wt/api", Transcript: "/t.jsonl",
			})
			if err != nil {
				t.Fatal(err)
			}

			_, err = m.RegisterResume(context.Background(), resumeTaskID)

			if !errors.Is(err, herdr.ErrResumeArgv) {
				t.Fatalf("err = %v, want herdr.ErrResumeArgv", err)
			}
			assertNoReport(t, f)
			if got := storedTask(t, store, resumeTaskID).AgentSessionID; got != "sess-stored" {
				t.Fatalf("AgentSessionID = %q, want sess-stored kept", got)
			}
		})
	}
}

func TestRegisterResume_ReturnsErrSessionIgnored_WhenTaskUnknown(t *testing.T) {
	m, _, f, _ := resumeFixture(t, "0.9.5")

	_, err := m.RegisterResume(context.Background(), "ffffffff")

	if !errors.Is(err, ErrSessionIgnored) {
		t.Fatalf("err = %v, want ErrSessionIgnored", err)
	}
	f.assertCalls(t)
}

func TestRegisterResume_Fails_WhenNothingCanBeRegistered(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(m *Manager, store *Store, ad *fakeAdapter)
	}{
		{"no stored session id", func(_ *Manager, store *Store, _ *fakeAdapter) {
			err := store.Update(func(st *State) error {
				st.Tasks[0].AgentSessionID = ""
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}},
		{"workspace file gone", func(m *Manager, _ *Store, _ *fakeAdapter) {
			m.Workspaces = mapWorkspaces{}
		}},
		{"adapter cannot resume", func(_ *Manager, _ *Store, ad *fakeAdapter) {
			ad.resume = nil
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, store, f, ad := resumeFixture(t, "0.9.5")
			tt.mutate(m, store, ad)

			_, err := m.RegisterResume(context.Background(), resumeTaskID)

			if err == nil {
				t.Fatal("err = nil, want an error")
			}
			assertNoReport(t, f)
		})
	}
}

func TestRegisterResume_ReportsIncreasingSeq_WhenNowAdvances(t *testing.T) {
	m, _, _, _ := resumeFixture(t, "0.9.5")

	first, err := m.RegisterResume(context.Background(), resumeTaskID)
	if err != nil {
		t.Fatal(err)
	}
	m.Now = func() time.Time { return startNow.Add(time.Second) }
	second, err := m.RegisterResume(context.Background(), resumeTaskID)
	if err != nil {
		t.Fatal(err)
	}

	if first.Seq != startNow.UnixNano() || second.Seq <= first.Seq {
		t.Fatalf("seqs = %d then %d, want %d then a larger one", first.Seq, second.Seq, startNow.UnixNano())
	}
}

func codexResumeFixture(t *testing.T, codexVersion string) (*Manager, *fakeHerdr) {
	t.Helper()
	f := &fakeHerdr{handlers: versionHandlers(t, "0.9.5")}
	ad := adapter.NewCodex(
		func() (string, error) { return codexVersion + "\n", nil },
		func() (string, error) { return "", nil },
	)
	m, store := newStartManager(t, f, startWorkspace(), ad)
	m.Self = "/opt/multiroot"
	tk := sampleTask(resumeTaskID)
	tk.Agent = "codex"
	seedTasks(t, store, tk)
	return m, f
}

func TestRegisterResume_CodexReportsRelaunchCommand_WhenCodexIsTested(t *testing.T) {
	m, f := codexResumeFixture(t, "codex-cli 0.167.0")

	got, err := m.RegisterResume(context.Background(), resumeTaskID)
	if err != nil {
		t.Fatal(err)
	}

	seq := startNow.UnixNano()
	if want := (ResumeRegistration{PaneID: "w1:p2", Seq: seq}); got != want {
		t.Fatalf("registration = %+v, want %+v", got, want)
	}
	calls := reportAgentCalls(f)
	if len(calls) != 1 {
		t.Fatalf("report-agent calls = %q, want 1", calls)
	}
	call := calls[0]
	wantHead := []string{
		"pane", "report-agent", "w1:p2",
		"--source", "multiroot", "--agent", "codex", "--state", "idle",
		"--seq", strconv.FormatInt(seq, 10),
		"--agent-session-id", "sess-" + resumeTaskID,
		"--",
		"env", "/opt/multiroot", "hook", "relaunch", resumeTaskID,
	}
	if !slices.Equal(call, wantHead) {
		t.Fatalf("argv = %q, want %q (the relaunch command, not the codex argv)", call, wantHead)
	}
}

func TestRegisterResume_CodexFails_WhenCodexIsTooOld(t *testing.T) {
	m, f := codexResumeFixture(t, "codex-cli 0.166.4")

	_, err := m.RegisterResume(context.Background(), resumeTaskID)

	if err == nil {
		t.Fatal("err = nil, want an error")
	}
	if !strings.Contains(err.Error(), "0.166.4") {
		t.Errorf("err = %q, want it to name the codex version", err)
	}
	assertNoReport(t, f)
}

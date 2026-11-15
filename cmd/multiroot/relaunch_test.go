package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

type execCall struct {
	dir  string
	argv []string
	env  []string
}

// captureExec replaces execAgent with a recorder that does not exec.
func captureExec(t *testing.T) *[]execCall {
	t.Helper()
	var calls []execCall
	orig := execAgent
	execAgent = func(dir string, argv, env []string) error {
		calls = append(calls, execCall{dir: dir, argv: argv, env: env})
		return nil
	}
	t.Cleanup(func() { execAgent = orig })
	return &calls
}

// relaunchEnv writes workspace shop (env A=1, B=2, and the given extra
// TOML) and stores a shared task shop/fix-auth with two dirs, and makes every
// herdr call fail, since relaunch must not need herdr.
func relaunchEnv(t *testing.T, session, extraToml string) {
	t.Helper()
	e := newTestEnv(t)
	repo := gitRepo(t, filepath.Join(t.TempDir(), "shop"))
	body := "name = \"shop\"\n" + extraToml + "[env]\nB = \"2\"\nA = \"1\"\n[[repos]]\npath = \"" + repo + "\"\n"
	if err := os.MkdirAll(filepath.Dir(e.workspaceFile("shop")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.workspaceFile("shop"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	tk := lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2")
	tk.Dirs = []string{"/src/shop", "/src/web"}
	tk.AgentSessionID = session
	err := task.NewStore(e.stateDir()).Update(func(st *task.State) error {
		st.Workspaces["shop"] = task.WorkspaceState{HerdrWorkspaceID: "w1"}
		st.Tasks = append(st.Tasks, tk)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	fakeHerdrBin(t, `echo "herdr must not be called: $*" >&2; exit 2`)
}

func envValues(env []string, key string) []string {
	var values []string
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			values = append(values, v)
		}
	}
	return values
}

func TestHookRelaunch_ExecsResumeInPrimaryDirWithTaskEnv(t *testing.T) {
	relaunchEnv(t, "sess-1", "")
	t.Setenv("MULTIROOT_TASK_ID", "stale")
	t.Setenv("A", "inherited")
	t.Setenv("KEEP_ME", "yes")
	calls := captureExec(t)

	if _, _, err := runMultiroot(t, "hook", "relaunch", "aaaa1111"); err != nil {
		t.Fatal(err)
	}

	if len(*calls) != 1 {
		t.Fatalf("execAgent calls = %d, want 1", len(*calls))
	}
	got := (*calls)[0]
	if got.dir != "/src/shop" {
		t.Errorf("dir = %q, want the primary dir /src/shop", got.dir)
	}
	if len(got.argv) == 0 || got.argv[0] != "claude" {
		t.Fatalf("argv = %q, want the claude command", got.argv)
	}
	i := slices.Index(got.argv, "--resume")
	if i < 0 || i+1 >= len(got.argv) || got.argv[i+1] != "sess-1" {
		t.Errorf("argv = %q, want --resume sess-1", got.argv)
	}
	if !slices.Contains(got.argv, "/src/web") {
		t.Errorf("argv = %q, want the second dir added", got.argv)
	}
	for key, want := range map[string]string{
		"MULTIROOT_TASK_ID": "aaaa1111",
		"A":                 "1",
		"B":                 "2",
		"KEEP_ME":           "yes",
		"CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD": "1",
	} {
		if values := envValues(got.env, key); !slices.Equal(values, []string{want}) {
			t.Errorf("env %s = %q, want exactly [%q]", key, values, want)
		}
	}
}

func TestHookRelaunch_StartsFreshAgent_WhenFreshOrNoSession(t *testing.T) {
	tests := []struct {
		name    string
		session string
		args    []string
	}{
		{"fresh flag", "sess-1", []string{"hook", "relaunch", "--fresh", "aaaa1111"}},
		{"no stored session", "", []string{"hook", "relaunch", "aaaa1111"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			relaunchEnv(t, tt.session, "")
			calls := captureExec(t)

			if _, _, err := runMultiroot(t, tt.args...); err != nil {
				t.Fatal(err)
			}

			if len(*calls) != 1 {
				t.Fatalf("execAgent calls = %d, want 1", len(*calls))
			}
			argv := (*calls)[0].argv
			if len(argv) == 0 || argv[0] != "claude" || slices.Contains(argv, "--resume") {
				t.Errorf("argv = %q, want the claude start command without --resume", argv)
			}
			if (*calls)[0].dir != "/src/shop" {
				t.Errorf("dir = %q, want /src/shop", (*calls)[0].dir)
			}
		})
	}
}

func TestHookRelaunch_FailsNamingTask_WithoutExec(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T)
		id    string
	}{
		{"unknown task", func(t *testing.T) { t.Helper(); relaunchEnv(t, "sess-1", "") }, "ffff9999"},
		{"workspace file gone", func(t *testing.T) {
			t.Helper()
			relaunchEnv(t, "sess-1", "")
			if err := os.Remove(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "herdr", "plugins", "config", "multiroot", "workspaces", "shop.toml")); err != nil {
				t.Fatal(err)
			}
		}, "aaaa1111"},
		{"notes file missing", func(t *testing.T) {
			t.Helper()
			relaunchEnv(t, "sess-1", "notes = \"~/missing-notes.md\"\n")
		}, "aaaa1111"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t)
			calls := captureExec(t)

			_, _, err := runMultiroot(t, "hook", "relaunch", tt.id)

			if err == nil {
				t.Fatal("err = nil, want an error")
			}
			if tt.name != "notes file missing" && !strings.Contains(err.Error(), tt.id) {
				t.Errorf("err = %v, want it to name %s", err, tt.id)
			}
			if len(*calls) != 0 {
				t.Errorf("execAgent called %d times, want none", len(*calls))
			}
		})
	}
}

func TestHookRelaunch_NeedsExactlyOneTaskID(t *testing.T) {
	relaunchEnv(t, "sess-1", "")
	calls := captureExec(t)

	for _, args := range [][]string{{"hook", "relaunch"}, {"hook", "relaunch", "aaaa1111", "extra"}} {
		if _, _, err := runMultiroot(t, args...); err == nil || !strings.Contains(err.Error(), "arg") {
			t.Errorf("%q: err = %v, want an argument count error", args, err)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("execAgent called %d times, want none", len(*calls))
	}
}

// setTranscript stores a transcript path on the task relaunchEnv seeded.
func setTranscript(t *testing.T, path string) {
	t.Helper()
	store := task.NewStore(testEnv{state: os.Getenv("XDG_STATE_HOME")}.stateDir())
	err := store.Update(func(st *task.State) error {
		st.Tasks[0].AgentTranscript = path
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func readHookLog(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(testEnv{state: os.Getenv("XDG_STATE_HOME")}.stateDir(), "hook.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestHookRelaunch_StartsFreshAgent_WhenTranscriptIsGone(t *testing.T) {
	relaunchEnv(t, "sess-1", "")
	setTranscript(t, filepath.Join(t.TempDir(), "gone", "sess-1.jsonl"))
	calls := captureExec(t)

	if _, _, err := runMultiroot(t, "hook", "relaunch", "aaaa1111"); err != nil {
		t.Fatal(err)
	}

	if len(*calls) != 1 {
		t.Fatalf("execAgent calls = %d, want 1", len(*calls))
	}
	argv := (*calls)[0].argv
	if len(argv) == 0 || argv[0] != "claude" || slices.Contains(argv, "--resume") {
		t.Errorf("argv = %q, want the claude start command without --resume", argv)
	}
	var logged []string
	for line := range strings.SplitSeq(readHookLog(t), "\n") {
		if strings.Contains(line, "aaaa1111") && strings.Contains(line, "sess-1") && strings.Contains(line, "started a new agent") {
			logged = append(logged, line)
		}
	}
	if len(logged) != 1 {
		t.Errorf("hook.log = %q, want one line naming aaaa1111 and sess-1 and saying a new agent was started", readHookLog(t))
	}
}

func TestHookRelaunch_ExecsResumeAndLogsNothing_WhenTranscriptExists(t *testing.T) {
	relaunchEnv(t, "sess-1", "")
	transcript := filepath.Join(t.TempDir(), "sess-1.jsonl")
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	setTranscript(t, transcript)
	calls := captureExec(t)

	if _, _, err := runMultiroot(t, "hook", "relaunch", "aaaa1111"); err != nil {
		t.Fatal(err)
	}

	if len(*calls) != 1 || !slices.Contains((*calls)[0].argv, "--resume") {
		t.Fatalf("execAgent calls = %+v, want one with --resume", *calls)
	}
	if log := readHookLog(t); log != "" {
		t.Errorf("hook.log = %q, want it empty", log)
	}
}

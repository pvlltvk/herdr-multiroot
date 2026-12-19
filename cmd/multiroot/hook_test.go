package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

const (
	hookTaskID = "aaaa1111"
	hookPane   = "w1:p2"
)

type hookFixture struct {
	env     testEnv
	store   *task.Store
	primary string
}

func newHookFixture(t *testing.T) hookFixture {
	t.Helper()
	return newHookFixtureFor(t, "claude")
}

func newHookFixtureFor(t *testing.T, agent string) hookFixture {
	t.Helper()
	e := newTestEnv(t)
	t.Setenv(asMainEnv, "1")
	t.Setenv("MULTIROOT_TASK_ID", hookTaskID)
	t.Setenv("HERDR_PANE_ID", hookPane)

	primary := t.TempDir()
	store := task.NewStore(e.stateDir())
	at := time.Date(2026, 11, 1, 12, 30, 0, 0, time.UTC)
	err := store.Update(func(st *task.State) error {
		st.Tasks = append(st.Tasks, task.Task{
			ID:        hookTaskID,
			Workspace: "shop",
			Name:      "fix-auth",
			Agent:     agent,
			Dirs:      []string{primary},
			Herdr:     task.HerdrRef{WorkspaceID: "w1", TabID: "w1:t2", PaneID: hookPane},
			CreatedAt: at,
			UpdatedAt: at,
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hookFixture{env: e, store: store, primary: primary}
}

func (f hookFixture) payload(sessionID string) string {
	b, _ := json.Marshal(map[string]any{
		"session_id":      sessionID,
		"transcript_path": "/home/u/.claude/projects/x/" + sessionID + ".jsonl",
		"cwd":             f.primary,
		"hook_event_name": "SessionStart",
		"source":          "startup",
	})
	return string(b)
}

func (f hookFixture) sessionID(t *testing.T) string {
	t.Helper()
	st, err := f.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return st.Tasks[0].AgentSessionID
}

func (f hookFixture) hookLog() string {
	b, _ := os.ReadFile(filepath.Join(f.env.stateDir(), "hook.log"))
	return string(b)
}

func (f hookFixture) assertStateUnchanged(t *testing.T, before *task.State) {
	t.Helper()
	after, err := f.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("state changed: got %+v, want %+v", after, before)
	}
}

func (f hookFixture) snapshot(t *testing.T) *task.State {
	t.Helper()
	st, err := f.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func runHook(t *testing.T, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := newRootCmd()
	var out, errb bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	cmd.SetIn(strings.NewReader(stdin))
	cmd.SetArgs(append([]string{"hook"}, args...))
	err = cmd.ExecuteContext(context.Background())
	return out.String(), errb.String(), err
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func assertSilentSuccess(t *testing.T, stdout, stderr string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if stdout != "" || stderr != "" {
		t.Fatalf("stdout = %q, stderr = %q, want both empty", stdout, stderr)
	}
}

func TestHookCmd_StoresSessionID_WhenPayloadIsGood(t *testing.T) {
	f := newHookFixture(t)

	stdout, stderr, err := runHook(t, f.payload("sess-1"), "claude-session")
	assertSilentSuccess(t, stdout, stderr, err)

	waitFor(t, "the worker to store the session id", func() bool { return f.sessionID(t) == "sess-1" })
	waitFor(t, "the worker to log its outcome", func() bool { return f.hookLog() != "" })
}

func TestHookCmd_CodexStoresSessionID_WhenPayloadIsGood(t *testing.T) {
	f := newHookFixtureFor(t, "codex")

	stdout, stderr, err := runHook(t, f.payload("sess-cx"), "codex-session")
	assertSilentSuccess(t, stdout, stderr, err)

	waitFor(t, "the worker to store the session id", func() bool { return f.sessionID(t) == "sess-cx" })
	waitFor(t, "the worker to log its outcome", func() bool { return strings.Contains(f.hookLog(), "codex: stored session sess-cx") })
}

func TestHookCmd_CodexIgnoresPayload_WhenItIsABackgroundSession(t *testing.T) {
	f := newHookFixtureFor(t, "codex")
	before := f.snapshot(t)
	home := os.Getenv("HOME")
	payload := `{"session_id":"bg-1","transcript_path":null,"cwd":` +
		jsonString(filepath.Join(home, ".codex", "memories")) +
		`,"hook_event_name":"SessionStart","source":"startup"}`

	stdout, stderr, err := runHook(t, payload, "codex-session")
	assertSilentSuccess(t, stdout, stderr, err)

	waitFor(t, "the worker to log its outcome", func() bool { return strings.Contains(f.hookLog(), "ignored") })
	f.assertStateUnchanged(t, before)
}

func TestHookCmd_LogsAndChangesNothing_WhenPayloadIsNotJSON(t *testing.T) {
	f := newHookFixture(t)
	before := f.snapshot(t)

	stdout, stderr, err := runHook(t, "this is not json", "claude-session")
	assertSilentSuccess(t, stdout, stderr, err)

	waitFor(t, "hook.log to get an entry", func() bool { return f.hookLog() != "" })
	f.assertStateUnchanged(t, before)
}

func TestHookCmd_LogsAndChangesNothing_WhenTaskIDMissingFromEnv(t *testing.T) {
	f := newHookFixture(t)
	t.Setenv("MULTIROOT_TASK_ID", "")
	before := f.snapshot(t)

	stdout, stderr, err := runHook(t, f.payload("sess-1"), "claude-session")
	assertSilentSuccess(t, stdout, stderr, err)

	waitFor(t, "hook.log to get an entry", func() bool { return f.hookLog() != "" })
	f.assertStateUnchanged(t, before)
}

func TestHookCmd_IgnoresPayload_WhenItIsACodexBackgroundSession(t *testing.T) {
	f := newHookFixture(t)
	before := f.snapshot(t)
	home := os.Getenv("HOME")
	payload := `{"session_id":"bg-1","transcript_path":null,"cwd":` +
		jsonString(filepath.Join(home, ".codex", "memories")) +
		`,"hook_event_name":"SessionStart","source":"startup"}`

	stdout, stderr, err := runHook(t, payload, "claude-session")
	assertSilentSuccess(t, stdout, stderr, err)

	waitFor(t, "the worker to log its outcome", func() bool { return strings.Contains(f.hookLog(), "ignored") })
	f.assertStateUnchanged(t, before)
}

func TestHookCmd_ReturnsFast_WhenOpsLockIsHeld_ThenStoresAfterUnlock(t *testing.T) {
	f := newHookFixture(t)
	unlock, err := f.store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	unlocked := false
	defer func() {
		if !unlocked {
			_ = unlock()
		}
	}()

	start := time.Now()
	stdout, stderr, err := runHook(t, f.payload("sess-late"), "claude-session")
	elapsed := time.Since(start)
	assertSilentSuccess(t, stdout, stderr, err)
	if elapsed > 500*time.Millisecond {
		t.Fatalf("foreground took %v while the ops lock was held, want under 500ms", elapsed)
	}
	if got := f.sessionID(t); got != "" {
		t.Fatalf("session id = %q while the ops lock was held, want none", got)
	}

	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	unlocked = true
	waitFor(t, "the worker to store the session id", func() bool { return f.sessionID(t) == "sess-late" })
}

func TestHookCmd_LogsAndChangesNothing_WhenStdinExceedsOneMiB(t *testing.T) {
	f := newHookFixture(t)
	before := f.snapshot(t)
	good := f.payload("sess-big")
	payload := `{"pad":"` + strings.Repeat("A", 2<<20) + `",` + good[1:]

	stdout, stderr, err := runHook(t, payload, "claude-session")
	assertSilentSuccess(t, stdout, stderr, err)

	waitFor(t, "hook.log to get an entry", func() bool { return f.hookLog() != "" })
	time.Sleep(300 * time.Millisecond)
	f.assertStateUnchanged(t, before)
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestHookCmd_TruncatesLog_WhenItIsOverOneMiB(t *testing.T) {
	f := newHookFixture(t)
	path := filepath.Join(f.env.stateDir(), "hook.log")
	if err := os.WriteFile(path, bytes.Repeat([]byte("old line\n"), 1<<17), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _, err := runHook(t, "not json", "claude-session")
	if err != nil {
		t.Fatal(err)
	}

	log := f.hookLog()
	if strings.Contains(log, "old line") || !strings.Contains(log, "parse payload") {
		t.Errorf("hook.log = %d bytes starting %.80q, want only the new line", len(log), log)
	}
}

func TestHookWorker_RegistersResumeWithHerdr(t *testing.T) {
	f := newHookFixture(t)
	delay := hookReportDelay
	hookReportDelay = 0
	t.Cleanup(func() { hookReportDelay = delay })
	if err := os.MkdirAll(filepath.Dir(f.env.workspaceFile("shop")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.env.workspaceFile("shop"), []byte("name = \"shop\"\n[[repos]]\npath = \""+f.primary+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(t.TempDir(), "calls.log")
	fakeHerdrBin(t, `printf '%s\n' "$*" >> '`+calls+`'
case "$1" in
--version) echo "herdr 0.9.5";;
pane) echo '{"id":"cli:ok","result":{"type":"ok"}}';;
*) echo "unexpected: $*" >&2; exit 2;;
esac
`)

	out, _, err := runHook(t, "", "worker", "--agent", "claude", "--task", hookTaskID, "--pane", hookPane,
		"--session", "sess-1", "--cwd", f.primary, "--transcript", "/home/u/.claude/projects/x/sess-1.jsonl")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out, "registered "+hookTaskID+" "+hookPane+" seq=") {
		t.Errorf("worker log = %q, want the registration", out)
	}
	b, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	want := "pane report-agent " + hookPane + " --source multiroot --agent claude --state idle --seq "
	if !strings.Contains(string(b), want) || !strings.Contains(string(b), "--agent-session-id sess-1 -- ") {
		t.Errorf("herdr calls = %q, want report-agent for %s with session sess-1", b, hookPane)
	}
}

var hookLogLine = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ `)

func (f hookFixture) payloadWith(sessionID, cwd, transcript string) string {
	b, _ := json.Marshal(map[string]any{
		"session_id":      sessionID,
		"transcript_path": transcript,
		"cwd":             cwd,
		"hook_event_name": "SessionStart",
		"source":          "startup",
	})
	return string(b)
}

func assertEveryLineIsStamped(t *testing.T, log string) {
	t.Helper()
	for line := range strings.SplitSeq(strings.TrimSuffix(log, "\n"), "\n") {
		if !hookLogLine.MatchString(line) {
			t.Errorf("hook.log has line %q without a timestamp, want a payload value never to start a line", line)
		}
	}
}

func TestHookCmd_LogsOneLine_WhenCwdHasANewline(t *testing.T) {
	f := newHookFixture(t)
	forged := "/elsewhere\n2026-11-15T10:00:00Z claude: stored session forged for task " + hookTaskID

	stdout, stderr, err := runHook(t, f.payloadWith("sess-1", forged, "/home/u/t.jsonl"), "claude-session")
	assertSilentSuccess(t, stdout, stderr, err)

	waitFor(t, "the worker to log its outcome", func() bool { return strings.HasSuffix(f.hookLog(), "\n") })
	log := f.hookLog()
	if n := strings.Count(log, "\n"); n != 1 {
		t.Errorf("hook.log has %d lines, want 1: %q", n, log)
	}
	if !strings.Contains(log, `/elsewhere\n2026-11-15`) {
		t.Errorf("hook.log = %q, want the cwd quoted with its newline escaped", log)
	}
	assertEveryLineIsStamped(t, log)
}

func TestHookCmd_LogsOnlyStampedLines_WhenTranscriptHasANewline(t *testing.T) {
	f := newHookFixture(t)
	delay := hookReportDelay
	hookReportDelay = 0
	t.Cleanup(func() { hookReportDelay = delay })
	forged := "/home/u/t.jsonl\n2026-11-15T10:00:00Z claude: registered forged"

	stdout, stderr, err := runHook(t, f.payloadWith("sess-1", f.primary, forged), "claude-session")
	assertSilentSuccess(t, stdout, stderr, err)

	waitFor(t, "the worker to store the session", func() bool { return f.sessionID(t) == "sess-1" })
	waitFor(t, "the worker to finish logging", func() bool {
		return strings.Contains(f.hookLog(), "resume not registered") || strings.Contains(f.hookLog(), " registered ")
	})
	log := f.hookLog()
	assertEveryLineIsStamped(t, log)
	if strings.Contains(log, "\nclaude: registered forged") || strings.Contains(log, "Z claude: registered forged") {
		t.Errorf("hook.log = %q, want the forged line absent or quoted into its own line", log)
	}
}

func TestHookCmd_PassesEveryValueAsOneFlagEqualsWord_WhenSpawningTheWorker(t *testing.T) {
	f := newHookFixture(t)
	argvPath := filepath.Join(t.TempDir(), "argv.json")
	t.Setenv(argvEnv, argvPath)
	cwd, transcript := "-x", "-y/t.jsonl"

	stdout, stderr, err := runHook(t, f.payloadWith("sess-1", cwd, transcript), "claude-session")
	assertSilentSuccess(t, stdout, stderr, err)

	var got []string
	waitFor(t, "the worker to record its argv", func() bool {
		b, err := os.ReadFile(argvPath)
		return err == nil && json.Unmarshal(b, &got) == nil
	})
	want := []string{
		"--agent=claude", "--task=" + hookTaskID, "--pane=" + hookPane,
		"--session=sess-1", "--cwd=" + cwd, "--transcript=" + transcript,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("worker argv = %q, want %q", got, want)
	}
	waitFor(t, "the worker to log its outcome", func() bool { return strings.HasSuffix(f.hookLog(), "\n") })
	if log := f.hookLog(); !strings.Contains(log, "-x") || strings.Contains(log, "unknown") {
		t.Errorf("hook.log = %q, want the worker to take -x as the cwd value", log)
	}
}

func TestHookWorker_AcceptsFlagEqualsValue_AndQuotesPayloadValues(t *testing.T) {
	newHookFixture(t)
	delay := hookReportDelay
	hookReportDelay = 0
	t.Cleanup(func() { hookReportDelay = delay })

	out, _, err := runHook(t, "", "worker", "--agent=claude", "--task="+hookTaskID, "--pane="+hookPane,
		"--session=sess-1", "--cwd=/elsewhere\nforged", "--transcript=/home/u/t.jsonl")
	if err != nil {
		t.Fatal(err)
	}

	if n := strings.Count(out, "\n"); n != 1 {
		t.Errorf("worker log has %d lines, want 1: %q", n, out)
	}
	if !strings.Contains(out, `/elsewhere\nforged`) {
		t.Errorf("worker log = %q, want the cwd quoted with its newline escaped", out)
	}
}

func newOmpHookFixture(t *testing.T, herdrBody string) (f hookFixture, calls string) {
	t.Helper()
	f = newHookFixtureFor(t, "omp")
	if err := os.MkdirAll(filepath.Dir(f.env.workspaceFile("shop")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.env.workspaceFile("shop"), []byte("name = \"shop\"\n[[repos]]\npath = \""+f.primary+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "omp"), []byte("#!/bin/sh\necho omp/19.7.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	calls = filepath.Join(t.TempDir(), "calls.log")
	fakeHerdrBin(t, `printf '%s\n' "$*" >> '`+calls+`'
case "$1" in
--version) echo "herdr 0.9.5";;
pane) `+herdrBody+`;;
*) echo "unexpected: $*" >&2; exit 2;;
esac
`)
	return f, calls
}

const herdrPaneOK = `echo '{"id":"cli:ok","result":{"type":"ok"}}'`

func TestHookOmp_ReportsStateAndStoresSession(t *testing.T) {
	tests := []struct {
		state     string
		logsLine  bool
		wantState string
	}{
		{"idle", true, "--state idle"},
		{"working", false, "--state working"},
		{"blocked", false, "--state blocked"},
	}
	for _, tt := range tests {
		t.Run(tt.state, func(t *testing.T) {
			f, calls := newOmpHookFixture(t, herdrPaneOK)

			stdout, stderr, err := runHook(t, "", "omp", tt.state, "sess-2")

			assertSilentSuccess(t, stdout, stderr, err)
			b, err := os.ReadFile(calls)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"pane report-agent " + hookPane + " --source multiroot --agent omp " + tt.wantState + " --seq ", "--agent-session-id sess-2 -- env "} {
				if !strings.Contains(string(b), want) {
					t.Errorf("herdr calls = %q, lack %q", b, want)
				}
			}
			if !strings.HasSuffix(strings.TrimSpace(string(b)), " hook relaunch "+hookTaskID) {
				t.Errorf("herdr calls = %q, want the relaunch command last", b)
			}
			if got := f.sessionID(t); got != "sess-2" {
				t.Errorf("stored session = %q, want sess-2", got)
			}
			log := f.hookLog()
			if has := strings.Contains(log, "omp: registered "+hookTaskID+" "+hookPane+" seq="); has != tt.logsLine {
				t.Errorf("hook log = %q, registration line = %v, want %v", log, has, tt.logsLine)
			}
		})
	}
}

func TestHookOmp_LogsAFailure_WhenItReportsIdle(t *testing.T) {
	f, _ := newOmpHookFixture(t, `echo '{"id":"x","error":{"code":"resume_not_accepted","message":"pane is owned"}}'; exit 1`)

	stdout, stderr, err := runHook(t, "", "omp", "idle", "sess-2")

	assertSilentSuccess(t, stdout, stderr, err)
	if log := f.hookLog(); !strings.Contains(log, "omp: state not reported:") {
		t.Errorf("hook log = %q, want the failure", log)
	}
}

func TestHookOmp_LogsAndChangesNothing_WhenEnvIsMissing(t *testing.T) {
	f, calls := newOmpHookFixture(t, herdrPaneOK)
	t.Setenv("HERDR_PANE_ID", "")
	before := f.snapshot(t)

	stdout, stderr, err := runHook(t, "", "omp", "idle", "sess-2")

	assertSilentSuccess(t, stdout, stderr, err)
	f.assertStateUnchanged(t, before)
	if _, err := os.Stat(calls); err == nil {
		t.Error("herdr was called")
	}
	if log := f.hookLog(); !strings.Contains(log, "HERDR_PANE_ID is not set") {
		t.Errorf("hook log = %q, want the missing variable", log)
	}
}

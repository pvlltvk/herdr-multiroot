package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

// reopenEnv writes workspace shop, stores its herdr workspace w1 and the
// given task, and fakes a herdr whose shop workspace has tabs w1:t1 (no
// agent) and w1:t2 (a working agent). It returns the herdr call log.
func reopenEnv(t *testing.T, tk task.Task) (e testEnv, log string) {
	t.Helper()
	e = newTestEnv(t)
	repo := gitRepo(t, filepath.Join(t.TempDir(), "shop"))
	if err := os.MkdirAll(filepath.Dir(e.workspaceFile("shop")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.workspaceFile("shop"), []byte("name = \"shop\"\n[[repos]]\npath = \""+repo+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := task.NewStore(e.stateDir()).Update(func(st *task.State) error {
		st.Workspaces["shop"] = task.WorkspaceState{HerdrWorkspaceID: "w1"}
		st.Tasks = append(st.Tasks, tk)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	log = filepath.Join(t.TempDir(), "calls.log")
	fakeHerdrBin(t, `printf '%s\n' "$*" >> '`+log+`'
case "$1 $2" in
"workspace list") cat <<'EOF_JSON'
`+lsWorkspaceList+`
EOF_JSON
;;
"tab list") cat <<'EOF_JSON'
`+lsTabList+`
EOF_JSON
;;
"agent list") cat <<'EOF_JSON'
`+lsAgentList+`
EOF_JSON
;;
"pane list") echo '{"id":"cli:pane:list","result":{"type":"pane_list","panes":[{"pane_id":"w1:p1","tab_id":"w1:t1","workspace_id":"w1"},{"pane_id":"w1:p2","tab_id":"w1:t2","workspace_id":"w1"}]}}';;
"tab create") echo '{"id":"cli:tab:create","result":{"type":"tab_created","tab":{"tab_id":"w1:t5","workspace_id":"w1","label":"fix-auth"},"root_pane":{"pane_id":"w1:p7","tab_id":"w1:t5","workspace_id":"w1"}}}';;
"--version "*) echo "herdr 0.9.5";;
"pane report-agent") echo '{"id":"cli:ok","result":{"type":"ok"}}';;
"pane run"|"tab focus"|"workspace focus") echo '{"id":"cli:ok","result":{"type":"ok"}}';;
*) echo "unexpected: $*" >&2; exit 2;;
esac
`)
	return e, log
}

func herdrCalls(t *testing.T, log, prefix string) []string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var lines []string
	for l := range strings.SplitSeq(string(b), "\n") {
		if l != "" && strings.HasPrefix(l, prefix) {
			lines = append(lines, l)
		}
	}
	return lines
}

// relaunchCommand is what reopen types for the task, as the test binary is the
// multiroot binary here.
func relaunchCommand(t *testing.T, args ...string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return adapter.ShellJoin(append([]string{self, "hook", "relaunch"}, args...))
}

func withSession(tk task.Task, id string) task.Task {
	tk.AgentSessionID = id
	return tk
}

func TestReopenClosedTask_ResumesStoredSessionAndFocuses(t *testing.T) {
	e, log := reopenEnv(t, withSession(lsTask("aaaa1111", "shop", "fix-auth", "w1:t9", "w1:p9"), "sess-1"))

	out, _, err := runMultiroot(t, "reopen", "shop", "fix-auth")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out, "Resumed task fix-auth in workspace shop") {
		t.Errorf("output = %q, want it to say the task was resumed", out)
	}
	runs := herdrCalls(t, log, "pane run")
	if want := "pane run w1:p7 " + relaunchCommand(t, "aaaa1111"); len(runs) != 1 || runs[0] != want {
		t.Errorf("pane run calls = %q, want [%q]", runs, want)
	}
	reports := herdrCalls(t, log, "pane report-agent")
	if len(reports) != 1 || !strings.HasPrefix(reports[0], "pane report-agent w1:p7 ") ||
		!strings.HasSuffix(reports[0], "--agent-session-id sess-1 -- env "+relaunchCommand(t, "aaaa1111")) {
		t.Errorf("report-agent calls = %q, want the resume registered for the new pane w1:p7", reports)
	}
	if got := herdrCalls(t, log, "tab focus"); len(got) != 1 || got[0] != "tab focus w1:t5" {
		t.Errorf("tab focus calls = %q, want the new tab focused", got)
	}
	got := stateTasks(t, e)
	if len(got) != 1 || got[0].Herdr != (task.HerdrRef{WorkspaceID: "w1", TabID: "w1:t5", PaneID: "w1:p7"}) {
		t.Errorf("tasks = %+v, want the new tab's ids stored", got)
	}
}

func TestReopenFresh_StartsAgentWithoutResume(t *testing.T) {
	_, log := reopenEnv(t, withSession(lsTask("aaaa1111", "shop", "fix-auth", "w1:t9", "w1:p9"), "sess-1"))

	out, _, err := runMultiroot(t, "reopen", "shop", "fix-auth", "--fresh")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out, "Started a new agent for task fix-auth in workspace shop") {
		t.Errorf("output = %q, want it to say a new agent was started", out)
	}
	runs := herdrCalls(t, log, "pane run")
	if want := "pane run w1:p7 " + relaunchCommand(t, "--fresh", "aaaa1111"); len(runs) != 1 || runs[0] != want {
		t.Errorf("pane run calls = %q, want [%q]", runs, want)
	}
	if got := herdrCalls(t, log, "pane report-agent"); len(got) != 0 {
		t.Errorf("report-agent calls = %q, want none for a fresh reopen", got)
	}
}

func TestReopenNoFocus_LeavesFocusAlone(t *testing.T) {
	_, log := reopenEnv(t, lsTask("aaaa1111", "shop", "fix-auth", "w1:t9", "w1:p9"))

	if _, _, err := runMultiroot(t, "reopen", "shop", "fix-auth", "--no-focus"); err != nil {
		t.Fatal(err)
	}

	if got := append(herdrCalls(t, log, "tab focus"), herdrCalls(t, log, "workspace focus")...); len(got) != 0 {
		t.Errorf("focus calls = %q, want none", got)
	}
	if got := herdrCalls(t, log, "pane run"); len(got) != 1 {
		t.Errorf("pane run calls = %q, want one", got)
	}
}

func TestReopenStoppedTask_RunsAgentInItsRootPane(t *testing.T) {
	_, log := reopenEnv(t, lsTask("aaaa1111", "shop", "fix-auth", "w1:t1", "w1:p1"))

	out, _, err := runMultiroot(t, "reopen", "shop", "fix-auth")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out, "Started a new agent for task fix-auth in workspace shop") {
		t.Errorf("output = %q, want it to say a new agent was started", out)
	}
	runs := herdrCalls(t, log, "pane run")
	if want := "pane run w1:p1 cd /src/shop && " + relaunchCommand(t, "aaaa1111"); len(runs) != 1 || runs[0] != want {
		t.Errorf("pane run calls = %q, want [%q]", runs, want)
	}
	if got := herdrCalls(t, log, "tab create"); len(got) != 0 {
		t.Errorf("tab create calls = %q, want none", got)
	}
}

func TestReopenRunningTask_OnlyFocuses(t *testing.T) {
	_, log := reopenEnv(t, withSession(lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2"), "sess-1"))

	out, _, err := runMultiroot(t, "reopen", "shop", "fix-auth")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out, "Task fix-auth in workspace shop is running; focused its tab") {
		t.Errorf("output = %q, want it to say the running task was focused", out)
	}
	if got := herdrCalls(t, log, "pane run"); len(got) != 0 {
		t.Errorf("pane run calls = %q, want none", got)
	}
	if got := herdrCalls(t, log, "tab focus"); len(got) != 1 || got[0] != "tab focus w1:t2" {
		t.Errorf("tab focus calls = %q, want w1:t2", got)
	}
}

func TestReopenRunningTask_NoFocus_SaysItIsRunning(t *testing.T) {
	_, log := reopenEnv(t, lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2"))

	out, _, err := runMultiroot(t, "reopen", "shop", "fix-auth", "--no-focus")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(out, "Task fix-auth in workspace shop is already running") {
		t.Errorf("output = %q, want it to say the task is running", out)
	}
	if got := herdrCalls(t, log, "tab focus"); len(got) != 0 {
		t.Errorf("tab focus calls = %q, want none", got)
	}
}

func TestReopenFailsNamingTask_WhenTaskIsUnknown(t *testing.T) {
	_, log := reopenEnv(t, lsTask("aaaa1111", "shop", "fix-auth", "w1:t9", "w1:p9"))

	_, _, err := runMultiroot(t, "reopen", "shop", "nope")

	if err == nil || !strings.Contains(err.Error(), "shop/nope") {
		t.Fatalf("err = %v, want error naming shop/nope", err)
	}
	if got := herdrCalls(t, log, ""); len(got) != 0 {
		t.Errorf("herdr calls = %q, want none", got)
	}
}

func TestReopenNeedsWorkspaceAndTask(t *testing.T) {
	newTestEnv(t)
	fakeHerdrBin(t, `echo "herdr must not be called: $*" >&2; exit 2`)

	for _, args := range [][]string{{"reopen"}, {"reopen", "shop"}, {"reopen", "shop", "t1", "extra"}} {
		if _, _, err := runMultiroot(t, args...); err == nil || !strings.Contains(err.Error(), "arg") {
			t.Errorf("%q: err = %v, want an argument count error", args, err)
		}
	}
}

func TestReopenPrintsWarnings(t *testing.T) {
	_, _ = reopenEnv(t, lsTask("aaaa1111", "shop", "fix-auth", "w1:t9", "w1:p9"))
	// tab focus fails, which reopen reports as a warning.
	path := os.Getenv("HERDR_BIN_PATH")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(string(b), `"pane run"|"tab focus"|`, `"tab focus") echo boom >&2; exit 1;;
"pane run"|`, 1)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	_, stderr, err := runMultiroot(t, "reopen", "shop", "fix-auth")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(stderr, "warning: ") || !strings.Contains(stderr, "focused") {
		t.Errorf("stderr = %q, want the focus warning", stderr)
	}
}

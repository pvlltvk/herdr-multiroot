package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

func finishHerdrBin(t *testing.T, agentStatus string) string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "calls.log")
	agents := strings.Replace(lsAgentList, `"agent_status":"working"`, `"agent_status":"`+agentStatus+`"`, 1)
	fakeHerdrBin(t, `echo "$*" >> '`+log+`'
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
`+agents+`
EOF_JSON
;;
"tab close") echo '{"id":"cli:tab:close","result":{"type":"ok"}}';;
*) echo "unexpected: $*" >&2; exit 2;;
esac
`)
	return log
}

func tabCloseLines(t *testing.T, log string) []string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "tab close") {
			lines = append(lines, l)
		}
	}
	return lines
}

func stateTasks(t *testing.T, e testEnv) []task.Task {
	t.Helper()
	st, err := task.NewStore(e.stateDir()).Load()
	if err != nil {
		t.Fatal(err)
	}
	return st.Tasks
}

func TestFinishRefusesBusyAgent_WithoutForce(t *testing.T) {
	e := newTestEnv(t)
	log := finishHerdrBin(t, "working")
	seedLsTasks(t, e, lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2"))

	_, _, err := runMultiroot(t, "finish", "shop", "fix-auth")

	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("err = %v, want error mentioning --force", err)
	}
	if lines := tabCloseLines(t, log); len(lines) != 0 {
		t.Errorf("tab close calls = %q, want none", lines)
	}
	if got := stateTasks(t, e); len(got) != 1 {
		t.Errorf("tasks = %+v, want the task kept", got)
	}
}

func TestFinishForce_ClosesTabAndRemovesTask(t *testing.T) {
	e := newTestEnv(t)
	log := finishHerdrBin(t, "working")
	seedLsTasks(t, e,
		lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2"),
		lsTask("bbbb2222", "shop", "add-cache", "w1:t1", "w1:p1"),
	)

	out, _, err := runMultiroot(t, "finish", "shop", "fix-auth", "--force")
	if err != nil {
		t.Fatal(err)
	}

	if lines := tabCloseLines(t, log); len(lines) != 1 || !strings.Contains(lines[0], "w1:t2") {
		t.Errorf("tab close calls = %q, want one for w1:t2", lines)
	}
	got := stateTasks(t, e)
	if len(got) != 1 || got[0].Name != "add-cache" {
		t.Errorf("tasks = %+v, want only add-cache", got)
	}
	if !strings.Contains(out, "fix-auth") {
		t.Errorf("output %q does not name the task", out)
	}
}

func TestFinish_ClosesIdleAgentWithoutForce(t *testing.T) {
	e := newTestEnv(t)
	log := finishHerdrBin(t, "idle")
	seedLsTasks(t, e, lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2"))

	out, _, err := runMultiroot(t, "finish", "shop", "fix-auth")
	if err != nil {
		t.Fatal(err)
	}

	if lines := tabCloseLines(t, log); len(lines) != 1 {
		t.Errorf("tab close calls = %q, want one", lines)
	}
	if got := stateTasks(t, e); len(got) != 0 {
		t.Errorf("tasks = %+v, want none", got)
	}
	if !strings.Contains(out, "fix-auth") {
		t.Errorf("output %q does not name the task", out)
	}
}

func TestFinishFailsNamingTask_WhenTaskIsUnknown(t *testing.T) {
	e := newTestEnv(t)
	finishHerdrBin(t, "idle")
	seedLsTasks(t, e, lsTask("aaaa1111", "shop", "fix-auth", "w1:t2", "w1:p2"))

	_, _, err := runMultiroot(t, "finish", "shop", "nope")

	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v, want error naming the task", err)
	}
	if got := stateTasks(t, e); len(got) != 1 {
		t.Errorf("tasks = %+v, want the task kept", got)
	}
}

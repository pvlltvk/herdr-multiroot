//go:build integration

package itest

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

// startedWithSession starts shop/t1 with the fake claude and waits until
// its hook has stored the session and the worker is done with herdr, so a
// late registration cannot race what the test does next. It returns the
// task, its primary dir and the fake claude's output file, already moved
// aside so the next launch writes a new one.
func (e *env) startedWithSession() (tk task.Task, api, out string) {
	e.t.Helper()
	api = e.gitRepo("api")
	out = e.path("claude.out")
	e.writeWorkspace("shop", fmt.Sprintf(`name = "shop"
env = { FOO = "bar baz", FAKE_CLAUDE_OUT = %q }

[[repos]]
path = %q
`, out, api))
	e.mustMultiroot("start", "shop", "t1", "--no-focus")
	// herdr before 0.9.2 cannot take the registration; the worker is done
	// either way.
	eventually(e.t, 15*time.Second, "the hook worker to finish", func() bool {
		log := e.hookLog()
		return strings.Contains(log, " seq=") || strings.Contains(log, "resume not registered: ")
	})
	tk = *e.state().Find("shop", "t1")
	if tk.AgentSessionID == "" {
		e.t.Fatalf("no session id stored; hook log:\n%s", e.hookLog())
	}
	eventually(e.t, 10*time.Second, "the first launch's output", func() bool {
		_, err := os.Stat(out)
		return err == nil
	})
	if err := os.Rename(out, out+".first"); err != nil {
		e.t.Fatal(err)
	}
	return tk, api, out
}

func (e *env) stopAgent(tk task.Task) {
	e.t.Helper()
	e.herdrCmd("pane", "send-keys", tk.Herdr.PaneID, "C-c")
	if within(10*time.Second, func() bool { return e.statusOf("t1") == "stopped" }) {
		return
	}
	ps, _ := exec.Command("ps", "-eo", "pid,ppid,pgid,tpgid,stat,etime,args").Output()
	serverLog, _ := os.ReadFile(e.path("c", "herdr", "herdr-server.log"))
	var detected []string
	for line := range strings.Lines(string(serverLog)) {
		if strings.Contains(line, "agent changed") {
			detected = append(detected, line)
		}
	}
	e.t.Fatalf("timed out waiting for t1 to become stopped (status %q)\n%s$ ps\n%s\nhook log:\n%s\nherdr's agent detection:\n%s",
		e.statusOf("t1"),
		e.diagnose(
			[]string{"agent", "list"},
			[]string{"pane", "process-info", "--pane", tk.Herdr.PaneID},
			[]string{"pane", "read", tk.Herdr.PaneID, "--source", "recent", "--lines", "20"},
		),
		ps, e.hookLog(), strings.Join(detected, ""))
}

// relaunched waits for the fake claude to run again and returns what it
// recorded, with env as a set.
func (e *env) relaunched(out string) (kv map[string][]string, env map[string]bool) {
	e.t.Helper()
	eventually(e.t, 15*time.Second, "the fake claude to run again", func() bool {
		got, err := readKV(out)
		kv = got
		return err == nil
	})
	env = map[string]bool{}
	for _, v := range kv["env"] {
		env[v] = true
	}
	return kv, env
}

func TestReopenClosedTaskResumes(t *testing.T) {
	e := newEnv(t)
	tk, api, out := e.startedWithSession()
	e.herdrCmd("tab", "close", tk.Herdr.TabID)
	eventually(t, 10*time.Second, "t1 to become closed", func() bool { return e.statusOf("t1") == "closed" })

	if got := e.mustMultiroot("reopen", "shop", "t1", "--no-focus"); !strings.Contains(got, "Resumed task t1") {
		t.Errorf("reopen output = %q, want it to say the task was resumed", got)
	}

	kv, env := e.relaunched(out)
	if !containsPair(kv["arg"], "--resume", tk.AgentSessionID) {
		t.Errorf("claude args = %q, want --resume %s", kv["arg"], tk.AgentSessionID)
	}
	if c := kv["cwd"]; len(c) != 1 || c[0] != api {
		t.Errorf("claude cwd = %q, want %q", c, api)
	}
	now := *e.state().Find("shop", "t1")
	if now.Herdr.TabID == "" || now.Herdr.TabID == tk.Herdr.TabID {
		t.Fatalf("stored tab = %q, want a new one (old %q)", now.Herdr.TabID, tk.Herdr.TabID)
	}
	if !slices.ContainsFunc(e.tabsOf("shop"), func(tab herdr.Tab) bool { return tab.ID == now.Herdr.TabID && tab.Label == "t1" }) {
		t.Errorf("tabs of shop = %+v, want %s labelled t1", e.tabsOf("shop"), now.Herdr.TabID)
	}
	for _, want := range []string{"HERDR_PANE_ID=" + now.Herdr.PaneID, "MULTIROOT_TASK_ID=" + tk.ID, "FOO=bar baz"} {
		if !env[want] {
			t.Errorf("claude env lacks %q", want)
		}
	}
	if now.AgentSessionID != tk.AgentSessionID {
		t.Errorf("session id = %q, want %q kept", now.AgentSessionID, tk.AgentSessionID)
	}
}

func TestReopenStoppedTask(t *testing.T) {
	e := newEnv(t)
	tk, api, out := e.startedWithSession()
	e.stopAgent(tk)
	// As after a herdr restart: the shell is elsewhere and lacks the tab env.
	if err := e.herdr.RunInPane(t.Context(), tk.Herdr.PaneID, "cd / && unset MULTIROOT_TASK_ID FOO"); err != nil {
		t.Fatal(err)
	}

	if got := e.mustMultiroot("reopen", "shop", "t1", "--no-focus"); !strings.Contains(got, "Resumed task t1") {
		t.Errorf("reopen output = %q, want it to say the task was resumed", got)
	}

	kv, env := e.relaunched(out)
	if c := kv["cwd"]; len(c) != 1 || c[0] != api {
		t.Errorf("claude cwd = %q, want %q", c, api)
	}
	for _, want := range []string{"HERDR_PANE_ID=" + tk.Herdr.PaneID, "MULTIROOT_TASK_ID=" + tk.ID, "FOO=bar baz"} {
		if !env[want] {
			t.Errorf("claude env lacks %q", want)
		}
	}
	if !containsPair(kv["arg"], "--resume", tk.AgentSessionID) {
		t.Errorf("claude args = %q, want --resume %s", kv["arg"], tk.AgentSessionID)
	}
	if now := e.state().Find("shop", "t1"); now.Herdr != tk.Herdr {
		t.Errorf("stored ids = %+v, want %+v unchanged", now.Herdr, tk.Herdr)
	}
}

func TestReopenFromTheStoppedTasksOwnPane(t *testing.T) {
	e := newEnv(t)
	tk, _, out := e.startedWithSession()
	e.stopAgent(tk)

	if err := e.herdr.RunInPane(t.Context(), tk.Herdr.PaneID, adapter.ShellJoin([]string{binPath, "reopen", "shop", "t1"})); err != nil {
		t.Fatal(err)
	}

	_, env := e.relaunched(out)
	if !env["HERDR_PANE_ID="+tk.Herdr.PaneID] {
		t.Errorf("claude did not run in the task's root pane %s", tk.Herdr.PaneID)
	}
}

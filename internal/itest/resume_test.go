//go:build integration

package itest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

var resumeSupport = herdr.Version{Major: 0, Minor: 9, Patch: 2}

func (e *env) hookLog() string {
	b, _ := os.ReadFile(filepath.Join(e.stateDir(), "hook.log"))
	return string(b)
}

func TestClaudeResumesAfterRestart(t *testing.T) {
	e := newEnv(t)
	v, err := e.herdr.Version(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !v.AtLeast(resumeSupport) {
		t.Skipf("herdr %s cannot relaunch agents before %s", v, resumeSupport)
	}
	api := e.gitRepo("api")
	web := e.gitRepo("web")
	out := e.path("claude.out")
	e.writeWorkspace("shop", fmt.Sprintf(`name = "shop"
env = { FOO = "bar baz", FAKE_CLAUDE_OUT = %q }

[[repos]]
path = %q

[[repos]]
path = %q
`, out, api, web))

	e.mustMultiroot("start", "shop", "t1", "--no-focus")
	tk := e.state().Tasks[0]
	registered := fmt.Sprintf("registered %s %s seq=", tk.ID, tk.Herdr.PaneID)
	eventually(t, 15*time.Second, "the worker to register the resume command", func() bool {
		return strings.Contains(e.hookLog(), registered)
	})
	stored := e.state().Tasks[0].AgentSessionID
	if stored == "" {
		t.Fatal("no session id stored once the resume command is registered")
	}

	if err := os.Rename(out, out+".first"); err != nil {
		t.Fatal(err)
	}
	e.restartServer()

	hooks := filepath.Join(e.stateDir(), "claude-hooks.json")
	var got map[string][]string
	eventually(t, 20*time.Second, "herdr to relaunch claude with --resume", func() bool {
		kv, err := readKV(out)
		if err != nil {
			return false
		}
		got = kv
		return true
	})

	args := got["arg"]
	for _, want := range [][]string{{"--resume", stored}, {"--settings", hooks}, {"--add-dir", web}} {
		if !containsPair(args, want[0], want[1]) {
			t.Errorf("claude args = %q, lack %q", args, want)
		}
	}
	if c := got["cwd"]; len(c) != 1 || c[0] != api {
		t.Errorf("claude cwd = %q, want %q", c, api)
	}
	env := map[string]bool{}
	for _, kv := range got["env"] {
		env[kv] = true
	}
	for _, kv := range []string{"MULTIROOT_TASK_ID=" + tk.ID, "FOO=bar baz", "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1"} {
		if !env[kv] {
			t.Errorf("claude env lacks %q", kv)
		}
	}

	panes, err := e.herdr.ListPanes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var paneID string
	for _, kv := range got["env"] {
		if id, ok := strings.CutPrefix(kv, "HERDR_PANE_ID="); ok {
			paneID = id
		}
	}
	if !slices.ContainsFunc(panes, func(p herdr.Pane) bool { return p.ID == paneID && p.TabID == tk.Herdr.TabID }) {
		t.Errorf("claude ran in pane %q, want a pane of the task's tab %s; panes = %+v", paneID, tk.Herdr.TabID, panes)
	}
}

func containsPair(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

func TestHookStoresIDWithoutResumeOn091(t *testing.T) {
	e := newEnv(t)
	v, err := e.herdr.Version(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if v.AtLeast(resumeSupport) {
		t.Skipf("herdr %s registers resume commands; this test is for herdr before %s", v, resumeSupport)
	}
	api := e.gitRepo("api")
	e.mustMultiroot("ws", "add", "shop", api)
	e.mustMultiroot("start", "shop", "t1", "--no-focus")

	eventually(t, 15*time.Second, "the hook to store the session id", func() bool {
		return e.state().Tasks[0].AgentSessionID != ""
	})
	eventually(t, 15*time.Second, "the worker to give up registering", func() bool {
		return strings.Contains(e.hookLog(), "resume not registered: ")
	})
	if log := e.hookLog(); strings.Contains(log, " seq=") {
		t.Errorf("hook.log registered a resume command on herdr %s:\n%s", v, log)
	}
}

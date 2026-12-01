//go:build integration

package itest

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCodexTaskStoresSessionAndResumes(t *testing.T) {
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
	out := e.path("codex.out")
	e.writeWorkspace("shop", fmt.Sprintf(`name = "shop"
env = { FAKE_CODEX_OUT = %q }

[[repos]]
path = %q

[[repos]]
path = %q
`, out, api, web))

	e.mustMultiroot("start", "shop", "c1", "--agent", "codex", "--no-focus")
	tk := e.state().Tasks[0]
	registered := fmt.Sprintf("registered %s %s seq=", tk.ID, tk.Herdr.PaneID)
	eventually(t, 15*time.Second, "the worker to register the resume command", func() bool {
		return strings.Contains(e.hookLog(), registered)
	})
	stored := e.state().Tasks[0].AgentSessionID
	if stored == "" {
		t.Fatal("no session id stored once the resume command is registered")
	}

	first, err := readKV(out)
	if err != nil {
		t.Fatal(err)
	}
	if !hasFlagWithPrefix(first["arg"], "-c", "hooks=") || !containsPair(first["arg"], "--add-dir", web) || slices.Contains(first["arg"], "-C") {
		t.Errorf("first codex args = %q, want -c hooks=…, --add-dir %s and no -C", first["arg"], web)
	}

	e.assertCodexHook(first["arg"])
	if c := first["cwd"]; len(c) != 1 || c[0] != api {
		t.Errorf("first codex cwd = %q, want %q", c, api)
	}
	if !slices.Contains(first["env"], "MULTIROOT_TASK_ID="+tk.ID) {
		t.Errorf("first codex env lacks MULTIROOT_TASK_ID=%s", tk.ID)
	}

	if err := os.Rename(out, out+".first"); err != nil {
		t.Fatal(err)
	}
	e.restartServer()

	var got map[string][]string
	eventually(t, 20*time.Second, "herdr to relaunch codex with resume", func() bool {
		kv, err := readKV(out)
		if err != nil {
			return false
		}
		got = kv
		return true
	})

	args := got["arg"]
	if len(args) < 4 || !slices.Equal(args[:4], []string{"resume", stored, "-C", api}) {
		t.Errorf("codex args = %q, want them to start with resume %s -C %s", args, stored, api)
	}
	if !containsPair(args, "--add-dir", web) {
		t.Errorf("codex args = %q, lack --add-dir %s", args, web)
	}
	if !hasFlagWithPrefix(args, "-c", "hooks=") {
		t.Errorf("codex args = %q, lack a -c hooks=… word", args)
	}
	e.assertCodexHook(args)
	if !slices.Contains(got["env"], "MULTIROOT_TASK_ID="+tk.ID) {
		t.Errorf("codex env lacks MULTIROOT_TASK_ID=%s", tk.ID)
	}
}

func hasFlagWithPrefix(args []string, flag, prefix string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && strings.HasPrefix(args[i+1], prefix) {
			return true
		}
	}
	return false
}

// assertCodexHook checks that the hook Codex got through -c runs the stable
// copy's session hook.
func (e *env) assertCodexHook(args []string) {
	e.t.Helper()
	want := `command="` + e.stableCopy() + ` hook codex-session"`
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-c" && strings.HasPrefix(args[i+1], "hooks=") && strings.Contains(args[i+1], want) {
			return
		}
	}
	e.t.Errorf("codex args = %q, want a -c hooks=… word with %s", args, want)
}

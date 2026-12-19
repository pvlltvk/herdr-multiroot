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
)

func TestOmpTaskStoresTheSessionIDItWasStartedWith(t *testing.T) {
	e := newEnv(t)
	api := e.gitRepo("api")
	web := e.gitRepo("web")
	out := e.path("omp.out")
	e.writeWorkspace("shop", fmt.Sprintf(`name = "shop"
env = { FAKE_OMP_OUT = %q }

[[repos]]
path = %q

[[repos]]
path = %q
`, out, api, web))

	e.mustMultiroot("start", "shop", "o1", "--agent", "omp", "--no-focus")

	var got map[string][]string
	eventually(t, 15*time.Second, "omp to be started", func() bool {
		kv, err := readKV(out)
		if err != nil {
			return false
		}
		got = kv
		return true
	})
	args := got["arg"]
	i := slices.Index(args, "--session-id")
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("omp args = %q, want --session-id <id>", args)
	}
	if !containsPair(args, "--add-dir", web) {
		t.Errorf("omp args = %q, lack --add-dir %s", args, web)
	}
	if c := got["cwd"]; len(c) != 1 || c[0] != api {
		t.Errorf("omp cwd = %q, want %q", c, api)
	}
	eventually(t, 5*time.Second, "the session id to be stored", func() bool {
		return e.state().Tasks[0].AgentSessionID == args[i+1]
	})
}

func TestOmpTaskIsRegisteredForRelaunchByItsExtension(t *testing.T) {
	e := newEnv(t)
	v, err := e.herdr.Version(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !v.AtLeast(resumeSupport) {
		t.Skipf("herdr %s cannot relaunch agents before %s", v, resumeSupport)
	}
	api := e.gitRepo("api")
	out := e.path("omp.out")
	e.writeWorkspace("shop", fmt.Sprintf("name = \"shop\"\nenv = { FAKE_OMP_OUT = %q }\n\n[[repos]]\npath = %q\n", out, api))

	e.mustMultiroot("start", "shop", "o1", "--agent", "omp", "--no-focus")

	tk := e.state().Tasks[0]
	registered := fmt.Sprintf("omp: registered %s %s seq=", tk.ID, tk.Herdr.PaneID)
	eventually(t, 15*time.Second, "the extension to register the resume command", func() bool {
		return strings.Contains(e.hookLog(), registered)
	})
	kv, err := readKV(out)
	if err != nil {
		t.Fatal(err)
	}
	ext := filepath.Join(e.stateDir(), "omp-hook.ts")
	if !containsPair(kv["arg"], "-e", ext) {
		t.Errorf("omp args = %q, want -e %s", kv["arg"], ext)
	}
	if fi, err := os.Stat(ext); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("extension file: %v, %v; want mode 0600", fi, err)
	}
	e.stop()
	if argvs, want := e.resumeArgvs(), []string{"env", e.stableCopy(), "hook", "relaunch", tk.ID}; !slices.ContainsFunc(argvs, func(a []string) bool { return slices.Equal(a, want) }) {
		t.Fatalf("herdr's resume commands = %q, want %q", argvs, want)
	}
}

func TestOmpStatusFollowsTheExtensionsReports(t *testing.T) {
	e := newEnv(t)
	api := e.gitRepo("api")
	out := e.path("omp.out")
	state := e.path("omp.state")
	e.writeWorkspace("shop", fmt.Sprintf("name = \"shop\"\nenv = { FAKE_OMP_OUT = %q, FAKE_OMP_STATE = %q }\n\n[[repos]]\npath = %q\n", out, state, api))

	e.mustMultiroot("start", "shop", "o1", "--agent", "omp", "--no-focus")

	eventually(t, 15*time.Second, "the extension's first report to show", func() bool {
		return e.statusOf("o1") == "idle"
	})
	// herdr shows an agent that finished while nobody looked as done.
	for _, step := range []struct{ report, want, alt string }{
		{"working", "working", "working"},
		{"blocked", "blocked", "blocked"},
		{"idle", "idle", "done"},
	} {
		if err := os.WriteFile(state, []byte(step.report), 0o600); err != nil {
			t.Fatal(err)
		}
		eventually(t, 15*time.Second, "the task to be "+step.want, func() bool {
			s := e.statusOf("o1")
			return s == step.want || s == step.alt
		})
	}
}

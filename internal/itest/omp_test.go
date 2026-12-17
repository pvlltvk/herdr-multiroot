//go:build integration

package itest

import (
	"fmt"
	"slices"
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

func TestOmpTaskIsRegisteredForRelaunchWhenStarted(t *testing.T) {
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

	// The pane registers before it runs omp.
	eventually(t, 15*time.Second, "omp to be started", func() bool {
		_, err := readKV(out)
		return err == nil
	})
	tk := e.state().Tasks[0]
	e.stop()
	if argvs, want := e.resumeArgvs(), []string{"env", e.stableCopy(), "hook", "relaunch", tk.ID}; !slices.ContainsFunc(argvs, func(a []string) bool { return slices.Equal(a, want) }) {
		t.Fatalf("herdr's resume commands = %q, want %q", argvs, want)
	}
}

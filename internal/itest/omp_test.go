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

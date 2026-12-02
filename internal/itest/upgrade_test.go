//go:build integration

package itest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// sameBytes reports whether the files at a and b hold the same bytes.
func sameBytes(a, b string) bool {
	x, errA := os.ReadFile(a)
	y, errB := os.ReadFile(b)
	return errA == nil && errB == nil && bytes.Equal(x, y)
}

func assertSameFile(t *testing.T, got, want string) {
	t.Helper()
	if !sameBytes(got, want) {
		t.Errorf("%s does not hold the bytes of %s", got, want)
	}
}

// buildVariant builds multiroot again with another build id: other bytes,
// the same behaviour, as a newer release would be.
func buildVariant(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "multiroot")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-ldflags=-buildid=itest-b", "-o", path, "./cmd/multiroot")
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build multiroot B: %v\n%s", err, out)
	}
	if sameBytes(path, binPath) {
		t.Fatal("multiroot B has the bytes of A")
	}
	return path
}

// resumeArgvs lists the resume commands herdr saved in its session file.
func (e *env) resumeArgvs() [][]string {
	e.t.Helper()
	b, err := os.ReadFile(e.path("c", "herdr", "session.json"))
	if err != nil {
		e.t.Fatal(err)
	}
	var session struct {
		Workspaces []struct {
			Tabs []struct {
				Panes map[string]struct {
					AgentResume *struct {
						Argv []string `json:"argv"`
					} `json:"agent_resume"`
				} `json:"panes"`
			} `json:"tabs"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(b, &session); err != nil {
		e.t.Fatalf("session.json: %v", err)
	}
	var argvs [][]string
	for _, w := range session.Workspaces {
		for _, tab := range w.Tabs {
			for _, p := range tab.Panes {
				if p.AgentResume != nil {
					argvs = append(argvs, p.AgentResume.Argv)
				}
			}
		}
	}
	return argvs
}

// TestUpgradeKeepsRunningTasks upgrades the plugin under a running task the
// way herdr 0.9.5 does when its server runs: install B replaces install A,
// whose directory herdr removes when it starts again and resumes the task's
// agent. B's runs are held until the agent has resumed, so the relaunch
// works from A's copy, as it does when it comes before B's first run.
func TestUpgradeKeepsRunningTasks(t *testing.T) {
	e := newEnv(t)
	v, err := e.herdr.Version(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !v.AtLeast(resumeSupport) {
		t.Skipf("herdr %s cannot relaunch agents before %s", v, resumeSupport)
	}
	binB := buildVariant(t)
	api := e.gitRepo("api")
	out := e.path("claude.out")
	clearFile := e.path("claude.clear")
	e.writeWorkspace("shop", fmt.Sprintf(`name = "shop"
env = { FAKE_CLAUDE_OUT = %q, FAKE_CLAUDE_CLEAR = %q }

[[repos]]
path = %q
`, out, clearFile, api))

	installA := e.path("installA")
	e.linkPluginAt(installA, binPath)
	// Started from install A by hand, as a PATH link into it would.
	start := exec.CommandContext(t.Context(), filepath.Join(installA, "bin", "multiroot.real"), "start", "shop", "t1", "--no-focus")
	start.Env, start.Dir = e.vars, e.dir
	if b, err := start.CombinedOutput(); err != nil {
		t.Fatalf("start from install A: %v\n%s", err, b)
	}
	tk := e.state().Tasks[0]
	registered := fmt.Sprintf("registered %s %s seq=", tk.ID, tk.Herdr.PaneID)
	eventually(t, 15*time.Second, "the worker to register the resume command", func() bool {
		return strings.Contains(e.hookLog(), registered)
	})
	registrations := strings.Count(e.hookLog(), registered)
	stored := e.state().Tasks[0].AgentSessionID
	if stored == "" {
		t.Fatal("no session id stored once the resume command is registered")
	}
	assertSameFile(t, e.stableCopy(), binPath)

	e.stop()
	if argvs, want := e.resumeArgvs(), []string{"env", e.stableCopy(), "hook", "relaunch", tk.ID}; !slices.ContainsFunc(argvs, func(a []string) bool { return slices.Equal(a, want) }) {
		t.Fatalf("herdr's resume commands = %q, want %q", argvs, want)
	}
	// herdr records an upgrade as the plugin's new root in its registry;
	// with the server down, nothing from B can run before the restart.
	installB := e.path("installB")
	gate := e.path("hold-b")
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(gate) })
	e.writePlugin(installB, binB, gate)
	registry := e.path("c", "herdr", "plugins.json")
	b, err := os.ReadFile(registry)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(installA)) {
		t.Fatalf("plugins.json does not name install A:\n%s", b)
	}
	if err := os.WriteFile(registry, bytes.ReplaceAll(b, []byte(installA), []byte(installB)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(installA); err != nil {
		t.Fatal(err)
	}
	assertSameFile(t, e.stableCopy(), binPath)
	if err := os.Rename(out, out+".first"); err != nil {
		t.Fatal(err)
	}
	e.startServer()

	var got map[string][]string
	eventually(t, 20*time.Second, "herdr to relaunch claude", func() bool {
		got, err = readKV(out)
		return err == nil
	})
	if !containsPair(got["arg"], "--resume", stored) {
		t.Errorf("claude args = %q, want --resume %s", got["arg"], stored)
	}
	eventually(t, 15*time.Second, "the worker to register the resumed session", func() bool {
		return strings.Count(e.hookLog(), registered) > registrations
	})
	resumedSeq := lastSeq(t, e.hookLog(), registered)
	assertSameFile(t, e.stableCopy(), binPath)

	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, "B's runs to sync the stable copy", func() bool {
		return sameBytes(e.stableCopy(), binB)
	})

	if err := os.WriteFile(clearFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	eventually(t, 20*time.Second, "the hook to store the session after /clear", func() bool {
		return strings.HasPrefix(e.state().Tasks[0].AgentSessionID, "clear-")
	})
	eventually(t, 15*time.Second, "the worker to register the session after /clear", func() bool {
		log := e.hookLog()
		i := strings.Index(log, "stored session clear-")
		return i >= 0 && strings.Contains(log[i:], registered)
	})
	if seq := lastSeq(t, e.hookLog(), registered); seq <= resumedSeq {
		t.Errorf("the session after /clear registered with seq=%d, want more than the resumed session's %d", seq, resumedSeq)
	}
}

// lastSeq is the seq of the last line in log that has prefix, which ends
// in "seq=".
func lastSeq(t *testing.T, log, prefix string) int {
	t.Helper()
	i := strings.LastIndex(log, prefix)
	if i < 0 {
		t.Fatalf("no %q in the hook log", prefix)
	}
	rest, _, _ := strings.Cut(log[i+len(prefix):], "\n")
	seq, err := strconv.Atoi(strings.TrimSpace(rest))
	if err != nil {
		t.Fatalf("hook log line %q: %v", prefix+rest, err)
	}
	return seq
}

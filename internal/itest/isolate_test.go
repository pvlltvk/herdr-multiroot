//go:build integration

package itest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// git runs git with a fixed identity, failing the test on error.
func (e *env) git(dir string, args ...string) string {
	e.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
	if err != nil {
		e.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// repoWithCommit creates a repo whose first commit ignores the marker files
// the setup commands below write.
func (e *env) repoWithCommit(name string) string {
	e.t.Helper()
	dir := e.gitRepo(name)
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("done*\n"), 0o644); err != nil {
		e.t.Fatal(err)
	}
	e.git(dir, "add", ".gitignore")
	e.git(dir, "commit", "-q", "-m", "init")
	return dir
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestIsolated(t *testing.T) {
	e := newEnv(t)
	api, web := e.repoWithCommit("api"), e.repoWithCommit("web")
	if err := os.WriteFile(filepath.Join(api, ".env"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := e.path("claude.out")
	// web's setup needs api's to have run, so the agent seeing done2 proves
	// the order: api's setup, web's setup, then the agent.
	e.writeWorkspace("shop", fmt.Sprintf(`name = "shop"
env = { FOO = "bar baz", FAKE_CLAUDE_OUT = %q }

[[repos]]
path = %q
copy = [".env"]
setup = ["touch done1"]

[[repos]]
path = %q
setup = ["test -f ../api/done1 && touch ../api/done2"]
`, out, api, web))

	e.mustMultiroot("start", "shop", "t1", "--isolate", "--no-focus")
	eventually(t, 10*time.Second, "fake claude to start", func() bool { _, err := os.Stat(out); return err == nil })
	got, err := readKV(out)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(e.path("d"), "herdr", "plugins", "multiroot", "worktrees", "shop", "t1")
	wtAPI, wtWeb := filepath.Join(root, "api"), filepath.Join(root, "web")
	if c := got["cwd"]; len(c) != 1 || realPath(t, c[0]) != realPath(t, wtAPI) {
		t.Errorf("claude cwd = %q, want %s", c, wtAPI)
	}
	hooks := filepath.Join(e.stateDir(), "claude-hooks.json")
	if a := got["arg"]; len(a) != 4 || a[0] != "--settings" || a[1] != hooks || a[2] != "--add-dir" || realPath(t, a[3]) != realPath(t, wtWeb) {
		t.Errorf("claude args = %q, want --settings %s --add-dir %s", a, hooks, wtWeb)
	}
	for _, f := range []string{"done1", "done2", ".env"} {
		if !slices.Contains(got["file"], f) {
			t.Errorf("files the agent saw = %q, want %s (setup must finish before the agent)", got["file"], f)
		}
	}
	if b, err := os.ReadFile(filepath.Join(wtAPI, ".env")); err != nil || string(b) != "SECRET=1\n" {
		t.Errorf("copied .env = %q, %v", b, err)
	}
	tk := e.state().Find("shop", "t1")
	if tk == nil || !tk.Isolated || tk.Branch != "multiroot/shop/t1" {
		t.Fatalf("task = %+v, want isolated on multiroot/shop/t1", tk)
	}
	for _, kv := range []string{"MULTIROOT_TASK_ID=" + tk.ID, "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1", "FOO=bar baz"} {
		if !slices.Contains(got["env"], kv) {
			t.Errorf("claude env lacks %q", kv)
		}
	}

	// Finish refuses on the ignored markers too.
	for _, f := range []string{"done1", "done2"} {
		if err := os.Remove(filepath.Join(wtAPI, f)); err != nil {
			t.Fatal(err)
		}
	}
	e.git(wtWeb, "commit", "-q", "--allow-empty", "-m", "work")
	stdout := e.mustMultiroot("finish", "shop", "t1")
	if !strings.Contains(stdout, "kept branch multiroot/shop/t1 in web (1 commit)") {
		t.Errorf("finish output %q lacks the kept-branch note", stdout)
	}
	for _, p := range []string{wtAPI, wtWeb, root} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists after finish", p)
		}
	}
	if b := e.git(api, "branch", "--list", "multiroot/*"); b != "" {
		t.Errorf("api still has %q; a branch without commits should be deleted", b)
	}
	if b := e.git(web, "branch", "--list", "multiroot/*"); !strings.Contains(b, "multiroot/shop/t1") {
		t.Errorf("web branches = %q, want multiroot/shop/t1 kept", b)
	}
	if e.state().Find("shop", "t1") != nil {
		t.Error("t1 still in state after finish")
	}
}

func TestIsolatedSetupFailureLeavesTaskStopped(t *testing.T) {
	e := newEnv(t)
	api := e.repoWithCommit("api")
	out := e.path("claude.out")
	e.writeWorkspace("shop", fmt.Sprintf(`name = "shop"
env = { FAKE_CLAUDE_OUT = %q }

[[repos]]
path = %q
setup = ["echo setup-ran", "false"]
`, out, api))

	e.mustMultiroot("start", "shop", "t2", "--isolate", "--no-focus")
	tk := e.state().Find("shop", "t2")
	if tk == nil {
		t.Fatal("task t2 not saved")
	}
	eventually(t, 10*time.Second, "setup to fail in the pane", func() bool {
		screen, err := e.herdr.ReadPane(t.Context(), tk.Herdr.PaneID, 40)
		return err == nil && strings.Contains(screen, "+ false")
	})
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("the agent ran after a failing setup (%s exists)", out)
	}
	if s := e.statusOf("t2"); s != "stopped" {
		t.Errorf("status = %q, want stopped", s)
	}
	if _, err := os.Stat(tk.Dirs[0]); err != nil {
		t.Errorf("worktree gone after a failing setup: %v", err)
	}
}

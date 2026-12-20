//go:build integration

package itest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

// writeWorkspace writes a workspace file directly, for fields `multiroot ws add`
// does not take (notes, env).
func (e *env) writeWorkspace(name, body string) {
	e.t.Helper()
	dir := e.workspacesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".toml"), []byte(body), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) tabsByLabel(workspaceID string) map[string][]herdr.Tab {
	e.t.Helper()
	tabs, err := e.herdr.ListTabs(context.Background(), workspaceID)
	if err != nil {
		e.t.Fatal(err)
	}
	m := map[string][]herdr.Tab{}
	for _, t := range tabs {
		m[t.Label] = append(m[t.Label], t)
	}
	return m
}

func TestStart(t *testing.T) {
	e := newEnv(t)
	api := e.gitRepo("api")
	web := e.gitRepo("web")
	notes := e.path("notes.md")
	if err := os.WriteFile(notes, []byte("api serves web\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := e.path("claude.out")
	e.writeWorkspace("shop", fmt.Sprintf(`name = "shop"
notes = %q
env = { FOO = "bar baz", FAKE_CLAUDE_OUT = %q }

[[repos]]
path = %q

[[repos]]
path = %q
`, notes, out, api, web))

	e.mustMultiroot("start", "shop", "t1")
	eventually(t, 10*time.Second, "fake claude to start", func() bool { _, err := os.Stat(out); return err == nil })
	got, err := readKV(out)
	if err != nil {
		t.Fatal(err)
	}

	st := e.state()
	if len(st.Tasks) != 1 {
		t.Fatalf("tasks = %+v, want 1", st.Tasks)
	}
	tk := st.Tasks[0]
	hooks := filepath.Join(e.stateDir(), "claude-hooks.json")
	wantArgs := []string{"--settings", hooks, "--append-system-prompt-file", notes, "--add-dir", web}
	if strings.Join(got["arg"], "\x00") != strings.Join(wantArgs, "\x00") {
		t.Errorf("claude args = %q, want %q", got["arg"], wantArgs)
	}
	e.assertClaudeHooksFile(hooks)
	if c := got["cwd"]; len(c) != 1 || c[0] != api {
		t.Errorf("claude cwd = %q, want %q", c, api)
	}
	env := map[string]bool{}
	for _, kv := range got["env"] {
		env[kv] = true
	}
	for _, kv := range []string{"MULTIROOT_TASK_ID=" + tk.ID, "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1", "FOO=bar baz"} {
		if !env[kv] {
			t.Errorf("claude env lacks %q", kv)
		}
	}

	wsID := st.Workspaces["shop"].HerdrWorkspaceID
	if tk.Name != "t1" || tk.Workspace != "shop" || tk.Agent != "claude" || tk.Herdr.WorkspaceID != wsID {
		t.Errorf("task = %+v", tk)
	}
	tabs := e.tabsByLabel(wsID)
	if len(tabs["t1"]) != 1 || tabs["t1"][0].ID != tk.Herdr.TabID {
		t.Fatalf("tabs = %+v, want one t1 tab with id %q", tabs, tk.Herdr.TabID)
	}
	if !tabs["t1"][0].Focused {
		t.Errorf("t1 is not focused after start")
	}

	_, stderr, err := e.multiroot("start", "shop", "t2", "--no-focus")
	if err != nil {
		t.Fatalf("second start: %v\n%s", err, stderr)
	}
	if !strings.Contains(stderr, "t1") {
		t.Errorf("stderr %q should warn about sharing checkouts with t1", stderr)
	}
	tabs = e.tabsByLabel(wsID)
	if len(tabs["t2"]) != 1 || tabs["t2"][0].Focused || !tabs["t1"][0].Focused {
		t.Errorf("after --no-focus start, tabs = %+v; want t2 present and t1 still focused", tabs)
	}

	if _, _, err := e.multiroot("start", "shop", "t1"); err == nil {
		t.Error("duplicate task name should fail")
	}
	_, stderr, err = e.multiroot("start", "shop", "t3", "--isolate")
	if err == nil || !strings.Contains(stderr, "has no commits") {
		t.Errorf("--isolate on repos without commits: err = %v, stderr = %q; want a 'has no commits' failure", err, stderr)
	}
	tabs = e.tabsByLabel(wsID)
	if len(tabs["t1"]) != 1 || len(tabs["t3"]) != 0 || len(e.state().Tasks) != 2 {
		t.Errorf("failed starts changed herdr or state: tabs = %+v, tasks = %+v", tabs, e.state().Tasks)
	}
}

// assertClaudeHooksFile checks that the settings layer Claude got runs the
// session hook of the stable copy of this build, and that nothing was
// written to the agent's own config under HOME.
func (e *env) assertClaudeHooksFile(path string) {
	e.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		e.t.Fatal(err)
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct{ Type, Command string } `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(b, &settings); err != nil {
		e.t.Fatalf("%s: %v\n%s", path, err, b)
	}
	groups := settings.Hooks["SessionStart"]
	if want := e.stableCopy() + " hook claude-session"; len(settings.Hooks) != 1 || len(groups) != 1 || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Command != want {
		e.t.Errorf("%s = %s, want one SessionStart hook running %q", path, b, want)
	}
	assertSameFile(e.t, e.stableCopy(), binPath)
	if _, err := os.Stat(e.path("home", ".claude")); !os.IsNotExist(err) {
		e.t.Errorf("$HOME/.claude exists or cannot be checked: %v", err)
	}
}

func TestStartConcurrent(t *testing.T) {
	e := newEnv(t)
	api := e.gitRepo("api")
	e.mustMultiroot("ws", "add", "shop", api)

	parallel := func(names ...string) []error {
		errs := make([]error, len(names))
		var wg sync.WaitGroup
		for i, n := range names {
			wg.Go(func() {
				_, stderr, err := e.multiroot("start", "shop", n, "--no-focus")
				if err != nil {
					errs[i] = fmt.Errorf("%w: %s", err, stderr)
				}
			})
		}
		wg.Wait()
		return errs
	}

	for _, err := range parallel("a", "b") {
		if err != nil {
			t.Fatalf("parallel start: %v", err)
		}
	}
	list, err := e.herdr.ListWorkspaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Label != "shop" {
		t.Fatalf("workspaces = %+v, want exactly one shop", list)
	}
	tabs := e.tabsByLabel(list[0].ID)
	if len(tabs["a"]) != 1 || len(tabs["b"]) != 1 || len(tabs) != 2 {
		t.Errorf("tabs = %+v, want a and b once each and no home tab", tabs)
	}
	if n := len(e.state().Tasks); n != 2 {
		t.Errorf("%d tasks in state, want 2", n)
	}

	errs := parallel("c", "c")
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Errorf("same-name starts: errors = %v, want exactly one failure", errs)
	}
	if n := len(e.tabsByLabel(list[0].ID)["c"]); n != 1 {
		t.Errorf("%d tabs labelled c, want 1", n)
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/selfcopy"
	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/xdg"
)

// stableCopy is where multiroot keeps its stable copy in the test env.
func stableCopy(t *testing.T) string {
	t.Helper()
	data, err := xdg.DataDir()
	if err != nil {
		t.Fatal(err)
	}
	return selfcopy.Path(data)
}

// thisBinary is the running test binary, which plays multiroot here.
func thisBinary(t *testing.T) (path string, content []byte) {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// selfPath resolves symlinks, as macOS's /var -> /private/var needs.
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	content, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, content
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// claudeHookCommand is the SessionStart command in the claude-hooks.json
// that relaunch wrote.
func claudeHookCommand(t *testing.T) string {
	t.Helper()
	state, err := xdg.StateDir()
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct{ Command string } `json:"hooks"`
		} `json:"hooks"`
	}
	b := readFile(t, filepath.Join(state, "claude-hooks.json"))
	if err := json.Unmarshal(b, &settings); err != nil {
		t.Fatalf("claude-hooks.json: %v\n%s", err, b)
	}
	groups := settings.Hooks["SessionStart"]
	if len(groups) != 1 || len(groups[0].Hooks) != 1 {
		t.Fatalf("claude-hooks.json = %s, want one SessionStart hook", b)
	}
	return groups[0].Hooks[0].Command
}

func hookLogText(t *testing.T) string {
	t.Helper()
	state, err := xdg.StateDir()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(state, "hook.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func TestOpenUISyncsTheCopyOnlyWhenHerdrRunsIt(t *testing.T) {
	for _, tt := range []struct {
		name, pluginID string
		synced         bool
	}{
		{"run by herdr for multiroot", xdg.PluginID, true},
		{"run by herdr for another plugin", "other", false},
		{"run by hand", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			newTestEnv(t)
			fakeHerdrBin(t, `echo '{"id":"cli:ok","result":{"type":"ok"}}'`)
			if tt.pluginID != "" {
				t.Setenv("HERDR_PLUGIN_ID", tt.pluginID)
			}
			dst := stableCopy(t)
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dst, []byte("multiroot from an older install"), 0o755); err != nil {
				t.Fatal(err)
			}

			if _, stderr, err := runMultiroot(t, "plugin", "open-ui"); err != nil {
				t.Fatalf("open-ui: %v\n%s", err, stderr)
			}

			_, want := thisBinary(t)
			if synced := bytes.Equal(readFile(t, dst), want); synced != tt.synced {
				t.Errorf("copy synced = %v, want %v", synced, tt.synced)
			}
		})
	}
}

func TestHookRelaunchRecordsTheStableCopy(t *testing.T) {
	relaunchEnv(t, "sess-1", "")
	captureExec(t)

	if _, stderr, err := runMultiroot(t, "hook", "relaunch", "aaaa1111"); err != nil {
		t.Fatalf("relaunch: %v\n%s", err, stderr)
	}

	dst := stableCopy(t)
	if got, want := claudeHookCommand(t), adapter.ShellJoin([]string{dst, "hook", "claude-session"}); got != want {
		t.Errorf("Claude's SessionStart hook = %q, want %q", got, want)
	}
	if _, want := thisBinary(t); !bytes.Equal(readFile(t, dst), want) {
		t.Error("the stable copy is not this multiroot")
	}
}

func TestHookRelaunchRecordsTheStableCopyForCodex(t *testing.T) {
	relaunchEnv(t, "", "")
	state, err := xdg.StateDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := task.NewStore(state).Update(func(st *task.State) error {
		st.Tasks[0].Agent = "codex"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\necho 'codex-cli 0.167.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	calls := captureExec(t)

	if _, stderr, err := runMultiroot(t, "hook", "relaunch", "aaaa1111"); err != nil {
		t.Fatalf("relaunch: %v\n%s", err, stderr)
	}

	if len(*calls) != 1 {
		t.Fatalf("execAgent calls = %d, want 1", len(*calls))
	}
	argv := (*calls)[0].argv
	want := adapter.ShellJoin([]string{stableCopy(t), "hook", "codex-session"})
	if !slices.ContainsFunc(argv, func(a string) bool { return strings.HasPrefix(a, "hooks=") && strings.Contains(a, want) }) {
		t.Errorf("codex argv = %q, want a hooks= override running %q", argv, want)
	}
}

// unusableDataDirs are XDG_DATA_HOME values under which no stable copy can
// be used: one cannot be written, the other holds an apostrophe, which
// herdr refuses in a resume command.
func unusableDataDirs(t *testing.T) map[string]string {
	t.Helper()
	dirs := map[string]string{}
	if os.Geteuid() != 0 {
		ro := filepath.Join(t.TempDir(), "read-only")
		if err := os.MkdirAll(ro, 0o555); err != nil {
			t.Fatal(err)
		}
		dirs["not writable"] = ro
	}
	dirs["apostrophe"] = filepath.Join(t.TempDir(), "it's")
	return dirs
}

func TestReopenFallsBackToThisBinary(t *testing.T) {
	for name, data := range unusableDataDirs(t) {
		t.Run(name, func(t *testing.T) {
			_, log := reopenEnv(t, withSession(lsTask("aaaa1111", "shop", "fix-auth", "w1:t9", "w1:p9"), "sess-1"))
			t.Setenv("XDG_DATA_HOME", data)
			dst := stableCopy(t)

			_, stderr, err := runMultiroot(t, "reopen", "shop", "fix-auth")
			if err != nil {
				t.Fatalf("reopen: %v\n%s", err, stderr)
			}

			self, _ := thisBinary(t)
			want := "pane run w1:p7 " + adapter.ShellJoin([]string{self, "hook", "relaunch", "aaaa1111"})
			if runs := herdrCalls(t, log, "pane run"); len(runs) != 1 || runs[0] != want {
				t.Errorf("pane run calls = %q, want [%q]", runs, want)
			}
			if !strings.Contains(stderr, "warning: ") || !strings.Contains(stderr, dst) {
				t.Errorf("stderr = %q, want a warning naming %s", stderr, dst)
			}
			if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Errorf("a copy exists at %s or cannot be checked: %v", dst, err)
			}
		})
	}
}

func TestHookRelaunchFallsBackToThisBinary(t *testing.T) {
	for name, data := range unusableDataDirs(t) {
		t.Run(name, func(t *testing.T) {
			relaunchEnv(t, "sess-1", "")
			t.Setenv("XDG_DATA_HOME", data)
			dst := stableCopy(t)
			captureExec(t)

			if _, stderr, err := runMultiroot(t, "hook", "relaunch", "aaaa1111"); err != nil {
				t.Fatalf("relaunch: %v\n%s", err, stderr)
			}

			self, _ := thisBinary(t)
			if got, want := claudeHookCommand(t), adapter.ShellJoin([]string{self, "hook", "claude-session"}); got != want {
				t.Errorf("Claude's SessionStart hook = %q, want %q", got, want)
			}
			if log := hookLogText(t); !strings.Contains(log, dst) {
				t.Errorf("hook.log = %q, want the reason naming %s", log, dst)
			}
		})
	}
}

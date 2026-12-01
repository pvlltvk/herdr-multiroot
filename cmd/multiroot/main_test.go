package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/xdg"
)

type testEnv struct {
	config string
	state  string
}

func newTestEnv(t *testing.T) testEnv {
	t.Helper()
	base := t.TempDir()
	e := testEnv{config: filepath.Join(base, "config"), state: filepath.Join(base, "state")}
	// Run from a herdr pane, the tests would otherwise see its pane as the
	// caller and, under HERDR_PLUGIN_ID, the plugin's real dirs.
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "HERDR_") {
			t.Setenv(k, "")
			if err := os.Unsetenv(k); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("XDG_CONFIG_HOME", e.config)
	t.Setenv("XDG_STATE_HOME", e.state)
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "data"))
	// Tests that need herdr point this at a fake; the rest must never reach a real one.
	t.Setenv("HERDR_BIN_PATH", filepath.Join(base, "no-herdr"))
	return e
}

func TestNewTestEnvDropsInheritedHerdrEnv(t *testing.T) {
	plugin := t.TempDir()
	t.Setenv("HERDR_PANE_ID", "w9:p9")
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(plugin, "herdr.sock"))
	t.Setenv("HERDR_PLUGIN_ID", xdg.PluginID)
	t.Setenv("HERDR_PLUGIN_CONFIG_DIR", filepath.Join(plugin, "config"))
	t.Setenv("HERDR_PLUGIN_STATE_DIR", filepath.Join(plugin, "state"))

	e := newTestEnv(t)

	for _, k := range []string{"HERDR_PANE_ID", "HERDR_SOCKET_PATH", "HERDR_PLUGIN_ID", "HERDR_PLUGIN_CONFIG_DIR", "HERDR_PLUGIN_STATE_DIR"} {
		if v, ok := os.LookupEnv(k); ok {
			t.Errorf("%s = %q after newTestEnv, want it unset", k, v)
		}
	}
	if dir, err := xdg.ConfigDir(); err != nil || !strings.HasPrefix(dir, e.config+string(filepath.Separator)) {
		t.Errorf("xdg.ConfigDir() = %q, %v; want a dir under %s", dir, err, e.config)
	}
	if dir, err := xdg.StateDir(); err != nil || !strings.HasPrefix(dir, e.state+string(filepath.Separator)) {
		t.Errorf("xdg.StateDir() = %q, %v; want a dir under %s", dir, err, e.state)
	}
}

func (e testEnv) workspaceFile(name string) string {
	return filepath.Join(e.config, "herdr", "plugins", "config", "multiroot", "workspaces", name+".toml")
}

func (e testEnv) stateDir() string {
	return filepath.Join(e.state, "herdr", "plugins", "multiroot")
}

func runMultiroot(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := newRootCmd()
	var out, errb bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errb)
	cmd.SetIn(&bytes.Buffer{})
	cmd.SetArgs(args)
	err = cmd.ExecuteContext(context.Background())
	return out.String(), errb.String(), err
}

func gitRepo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	return dir
}

package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

type testEnv struct {
	config string
	state  string
}

func newTestEnv(t *testing.T) testEnv {
	t.Helper()
	base := t.TempDir()
	e := testEnv{config: filepath.Join(base, "config"), state: filepath.Join(base, "state")}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("XDG_CONFIG_HOME", e.config)
	t.Setenv("XDG_STATE_HOME", e.state)
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "data"))
	// Tests that need herdr point this at a fake; the rest must never reach a real one.
	t.Setenv("HERDR_BIN_PATH", filepath.Join(base, "no-herdr"))
	return e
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

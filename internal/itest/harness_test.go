//go:build integration

package itest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

var (
	herdrBin string
	binPath  string
	repoRoot string
)

// The fake agent must not exec another program: herdr detects agents by
// process name, and an exec'd `sleep` is not recognised as claude.
const fakeClaude = `#!/bin/sh
if [ -n "$FAKE_CLAUDE_OUT" ]; then
  {
    echo "cwd=$(pwd)"
    for a in "$@"; do echo "arg=$a"; done
    ls -A | sed 's/^/file=/'
    env | sed 's/^/env=/'
  } > "$FAKE_CLAUDE_OUT.tmp" && mv "$FAKE_CLAUDE_OUT.tmp" "$FAKE_CLAUDE_OUT"
fi
settings=""
session="fake-$$"
prev=""
for a in "$@"; do
  [ "$prev" = "--settings" ] && settings="$a"
  [ "$prev" = "--resume" ] && session="$a"
  prev="$a"
done
fire() {
  [ -n "$settings" ] || return 0
  hook=$(sed -n 's/.*"command": *"\(.*\)".*/\1/p' "$settings")
  transcript="$HOME/transcripts/$session.jsonl"
  mkdir -p "$HOME/transcripts" && : >> "$transcript"
  printf '{"session_id":"%s","cwd":"%s","transcript_path":"%s","hook_event_name":"SessionStart","source":"%s"}' "$session" "$(pwd)" "$transcript" "$1" | sh -c "$hook"
}
fire startup
echo "fake claude ready"
# A file at FAKE_CLAUDE_CLEAR acts as /clear: a new session, and the hook again.
while :; do
  sleep 1
  if [ -n "$FAKE_CLAUDE_CLEAR" ] && [ -f "$FAKE_CLAUDE_CLEAR" ]; then
    rm -f "$FAKE_CLAUDE_CLEAR"
    session="clear-$$"
    fire clear
  fi
done
`

// fakeCodex runs the SessionStart hook Codex is given through `-c hooks=…`,
// like the real one; under the same no-exec rule as fakeClaude.
const fakeCodex = `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "codex-cli 0.167.0"
  exit 0
fi
if [ -n "$FAKE_CODEX_OUT" ]; then
  {
    echo "cwd=$(pwd)"
    for a in "$@"; do echo "arg=$a"; done
    env | sed 's/^/env=/'
  } > "$FAKE_CODEX_OUT.tmp" && mv "$FAKE_CODEX_OUT.tmp" "$FAKE_CODEX_OUT"
fi
session="fake-$$"
dir=$(pwd)
hooks=""
prev=""
for a in "$@"; do
  [ "$prev" = "resume" ] && session="$a"
  [ "$prev" = "-C" ] && dir="$a"
  if [ "$prev" = "-c" ]; then
    case "$a" in hooks=*) hooks="$a" ;; esac
  fi
  prev="$a"
done
if [ -n "$hooks" ]; then
  hook=$(printf '%s' "$hooks" | sed -n 's/.*command="\([^"]*\)".*/\1/p')
  transcript="$HOME/transcripts/$session.jsonl"
  mkdir -p "$HOME/transcripts" && : >> "$transcript"
  printf '{"session_id":"%s","cwd":"%s","transcript_path":"%s","hook_event_name":"SessionStart","source":"startup"}' "$session" "$dir" "$transcript" | sh -c "$hook"
fi
echo "fake codex ready"
while :; do sleep 1; done
`

// fakeOmp records how it was run and does what the extension it is given
// with -e does: it runs the `hook omp` command the extension spawns, which
// it reads from the file's `const self`. The TypeScript itself is not run
// here. A state written to FAKE_OMP_STATE is reported like an omp event.
const fakeOmp = `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "omp/19.7.0"
  exit 0
fi
if [ -n "$FAKE_OMP_OUT" ]; then
  {
    echo "cwd=$(pwd)"
    for a in "$@"; do echo "arg=$a"; done
  } > "$FAKE_OMP_OUT.tmp" && mv "$FAKE_OMP_OUT.tmp" "$FAKE_OMP_OUT"
fi
ext=""
session=""
prev=""
for a in "$@"; do
  [ "$prev" = "-e" ] && ext="$a"
  [ "$prev" = "--session-id" ] && session="$a"
  prev="$a"
done
self=""
[ -n "$ext" ] && self=$(sed -n 's/^const self = "\(.*\)";$/\1/p' "$ext")
report() {
  [ -n "$self" ] && "$self" hook omp "$1" "$session"
}
report idle
echo "fake omp ready"
while :; do
  sleep 1
  if [ -n "$FAKE_OMP_STATE" ] && [ -f "$FAKE_OMP_STATE" ]; then
    state=$(cat "$FAKE_OMP_STATE")
    rm -f "$FAKE_OMP_STATE"
    report "$state"
  fi
done
`

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	herdrBin = os.Getenv("MULTIROOT_TEST_HERDR")
	if herdrBin == "" {
		fmt.Fprintln(os.Stderr, "MULTIROOT_TEST_HERDR must point to the real herdr binary (make integration sets it)")
		return 1
	}
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	repoRoot = filepath.Join(wd, "..", "..")
	dir, err := os.MkdirTemp("", "mr-itest-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	binPath = filepath.Join(dir, "multiroot")
	build := exec.Command("go", "build", "-o", binPath, "./cmd/multiroot")
	build.Dir = repoRoot
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build multiroot: %v\n%s", err, out)
		return 1
	}
	return m.Run()
}

// env is one isolated herdr server plus multiroot config, removed after the test.
type env struct {
	t       *testing.T
	dir     string
	fakeBin string
	vars    []string
	herdr   *herdr.Client
	stop    func()
}

func newEnv(t *testing.T) *env {
	t.Helper()
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	// herdr's socket lives under XDG_CONFIG_HOME and must fit in sun_path,
	// so the base dir has to stay short (TMPDIR may be long).
	dir, err := os.MkdirTemp(cache, "mrit-") //nolint:usetesting // t.TempDir is too long for the herdr socket path
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, dir: dir, fakeBin: filepath.Join(dir, "bin")}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	for _, d := range []string{"c", "s", "d", "bin", "home"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// herdr fetches agent-detection manifests at startup, and applying one
	// silently resets detection in panes: a fake agent that exits after that
	// is never seen to exit, and herdr keeps listing it.
	if err := os.MkdirAll(e.path("c", "herdr"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.path("c", "herdr", "config.toml"), []byte("[update]\nversion_check = false\nmanifest_check = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.fakeBin, "claude"), []byte(fakeClaude), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(e.fakeBin, "codex"), []byte(fakeCodex), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(e.fakeBin, "omp"), []byte(fakeOmp), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "HERDR_") || strings.HasPrefix(k, "XDG_") || k == "SHELL" || k == "PATH" || k == "HOME" || k == "MULTIROOT_TASK_ID" {
			continue
		}
		e.vars = append(e.vars, kv)
	}
	e.vars = append(e.vars,
		"XDG_CONFIG_HOME="+filepath.Join(dir, "c"),
		"XDG_STATE_HOME="+filepath.Join(dir, "s"),
		"XDG_DATA_HOME="+filepath.Join(dir, "d"),
		// Agents' configs live under HOME; nothing multiroot does may
		// write there.
		"HOME="+filepath.Join(dir, "home"),
		// The user's interactive shell may rewrite PATH in its rc files and
		// pick up the real claude instead of the fake.
		"SHELL=/bin/sh",
		"PATH="+e.fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"HERDR_BIN_PATH="+herdrBin,
	)
	e.herdr = herdr.NewWithRunner(envRunner{env: e.vars})
	e.startServer()
	return e
}

func (e *env) path(parts ...string) string {
	return filepath.Join(append([]string{e.dir}, parts...)...)
}

func (e *env) workspacesDir() string {
	return e.path("c", "herdr", "plugins", "config", "multiroot", "workspaces")
}

// stableCopy is where multiroot keeps the copy of itself that resume
// commands and agent hooks run.
func (e *env) stableCopy() string {
	return e.path("d", "herdr", "plugins", "multiroot", "bin", "multiroot")
}

func (e *env) stateDir() string {
	return e.path("s", "herdr", "plugins", "multiroot")
}

func (e *env) startServer() {
	t := e.t
	server := exec.Command(herdrBin, "server")
	server.Env = e.vars
	server.Dir = e.dir
	server.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	logf, err := os.OpenFile(e.path("server.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	server.Stdout, server.Stderr = logf, logf
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	e.stop = func() {
		once.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			stop := exec.CommandContext(ctx, herdrBin, "server", "stop")
			stop.Env = e.vars
			_ = stop.Run()
			done := make(chan struct{})
			go func() { _ = server.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				_ = syscall.Kill(-server.Process.Pid, syscall.SIGKILL)
				<-done
			}
			_ = logf.Close()
		})
	}
	t.Cleanup(e.stop)
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, err := e.herdr.ListWorkspaces(context.Background())
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			log, _ := os.ReadFile(e.path("server.log"))
			t.Fatalf("herdr server did not start: %v\n%s", err, log)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// restartServer stops the herdr server and starts it again on the same
// session, as after a reboot.
func (e *env) restartServer() {
	e.stop()
	e.startServer()
}

// multiroot runs the built multiroot binary in the isolated environment.
func (e *env) multiroot(args ...string) (stdout, stderr string, err error) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Env = e.vars
	cmd.Dir = e.dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	return out.String(), errb.String(), err
}

// mustMultiroot runs multiroot and fails the test on a non-zero exit.
func (e *env) mustMultiroot(args ...string) string {
	e.t.Helper()
	out, errOut, err := e.multiroot(args...)
	if err != nil {
		e.t.Fatalf("multiroot %s: %v\nstdout: %s\nstderr: %s", strings.Join(args, " "), err, out, errOut)
	}
	return out
}

// gitRepo creates an empty git repository under the env dir.
func (e *env) gitRepo(name string) string {
	e.t.Helper()
	dir := e.path("repos", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		e.t.Fatalf("git init: %v\n%s", err, out)
	}
	return dir
}

// state reads multiroot's state.json from the isolated state dir.
func (e *env) state() *task.State {
	e.t.Helper()
	st, err := task.NewStore(e.stateDir()).Load()
	if err != nil {
		e.t.Fatal(err)
	}
	return st
}

// herdrCmd runs a raw herdr command in the isolated environment.
func (e *env) herdrCmd(args ...string) []byte {
	e.t.Helper()
	out, err := envRunner{env: e.vars}.Run(context.Background(), args...)
	if err != nil {
		if exitErr, ok := errors.AsType[*herdr.ExitError](err); ok {
			e.t.Fatalf("herdr %s: %v\n%s", strings.Join(args, " "), err, exitErr.Stderr)
		}
		e.t.Fatalf("herdr %s: %v", strings.Join(args, " "), err)
	}
	return out
}

// eventually polls cond until it returns true or the timeout passes.
func eventually(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	if !within(timeout, cond) {
		t.Fatalf("timed out waiting for %s", what)
	}
}

// within polls cond until it returns true or the timeout passes, and
// reports whether it did.
func within(timeout time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
	return true
}

// diagnose returns the output of each herdr command, or its error, for a
// failure message; it never fails the test itself.
func (e *env) diagnose(cmds ...[]string) string {
	var b strings.Builder
	for _, args := range cmds {
		fmt.Fprintf(&b, "$ herdr %s\n", strings.Join(args, " "))
		out, err := envRunner{env: e.vars}.Run(context.Background(), args...)
		if exitErr, ok := errors.AsType[*herdr.ExitError](err); ok {
			fmt.Fprintf(&b, "error: %v\n%s\n", err, exitErr.Stderr)
			continue
		}
		if err != nil {
			fmt.Fprintf(&b, "error: %v\n", err)
			continue
		}
		fmt.Fprintf(&b, "%s\n", out)
	}
	return b.String()
}

type envRunner struct{ env []string }

func (r envRunner) Run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, herdrBin, args...)
	cmd.Env = r.env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &herdr.ExitError{Stderr: stderr.Bytes(), Err: err}
	}
	return stdout.Bytes(), nil
}

// readKV reads a file of key=value lines written by a pane probe or the fake agent.
func readKV(path string) (map[string][]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	kv := map[string][]string{}
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		k, v, _ := strings.Cut(line, "=")
		kv[k] = append(kv[k], v)
	}
	return kv, nil
}

func TestHarness(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ws, err := e.herdr.CreateWorkspace(ctx, herdr.CreateOpts{Cwd: e.dir, Label: "probe"})
	if err != nil {
		t.Fatal(err)
	}
	probe := e.path("probe.out")
	cmd := fmt.Sprintf(`{ echo "XDG_CONFIG_HOME=$XDG_CONFIG_HOME"; echo "XDG_STATE_HOME=$XDG_STATE_HOME"; echo "XDG_DATA_HOME=$XDG_DATA_HOME"; echo "claude=$(command -v claude)"; } > %[1]s.tmp && mv %[1]s.tmp %[1]s`, probe)
	if err := e.herdr.RunInPane(ctx, ws.RootPane.ID, cmd); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "probe output", func() bool { _, err := os.Stat(probe); return err == nil })
	kv, err := readKV(probe)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"XDG_CONFIG_HOME": e.path("c"),
		"XDG_STATE_HOME":  e.path("s"),
		"XDG_DATA_HOME":   e.path("d"),
		"claude":          filepath.Join(e.fakeBin, "claude"),
	}
	for k, v := range want {
		if got := kv[k]; len(got) != 1 || got[0] != v {
			t.Errorf("pane %s = %q, want %q", k, got, v)
		}
	}
}

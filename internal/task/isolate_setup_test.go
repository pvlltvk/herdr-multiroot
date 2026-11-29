package task

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// paneCommand returns the command the start typed into the task's pane.
func paneCommand(t *testing.T, f *fakeHerdr) string {
	t.Helper()
	for _, c := range f.calls {
		if len(c) >= 4 && c[0] == "pane" && c[1] == "run" {
			return c[3]
		}
	}
	t.Fatalf("no pane run call in %q", f.calls)
	return ""
}

func TestStartIsolated_SetupRunsInPaneBeforeAgent(t *testing.T) {
	api, web, infra := initRepo(t, "api"), initRepo(t, "web"), initRepo(t, "infra")
	ws := isolateWorkspace(false, api, web, infra)
	ws.Repos[0].Setup = []string{"echo a >> ../order", "false || echo a2 >> ../order"}
	ws.Repos[2].Setup = []string{"test -f ../web/.git && echo c >> ../order"}
	e := newIsolateEnv(t, ws)
	stubSelf(t, e, "cat ../order")

	res, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	cmd := paneCommand(t, e.herdr)
	if !strings.HasPrefix(cmd, "sh -c ") || !strings.HasSuffix(cmd, " && "+stubRelaunch(e, res.Task.ID)) {
		t.Fatalf("pane command = %q, want sh -c '<setup>' && <relaunch>", cmd)
	}

	// Run it as the pane would: from the primary worktree.
	run := exec.Command("sh", "-c", cmd)
	run.Dir = e.worktree("t1", ws.Repos[0])
	out, err := run.Output()
	if err != nil {
		t.Fatalf("running the pane command: %v", err)
	}
	if got := string(out); got != "a\na2\nc\n" {
		t.Errorf("agent saw %q, want setup output a, a2, c in repo order before it ran", got)
	}
}

func TestStartIsolated_SetupKeepsEachLineWhole(t *testing.T) {
	ws := isolateWorkspace(false, initRepo(t, "api"))
	ws.Repos[0].Setup = []string{
		"echo a >> ../order # a comment ends with its line",
		"echo b >> ../order;",
		"printf '%s\\n' 'c\\d' >> ../order\necho e >> ../order",
		"false",
		"echo after-failure >> ../order",
	}
	e := newIsolateEnv(t, ws)
	marker := filepath.Join(t.TempDir(), "agent-ran")
	stubSelf(t, e, "touch "+marker)

	if _, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)}); err != nil {
		t.Fatal(err)
	}
	cmd := paneCommand(t, e.herdr)
	if strings.Contains(cmd, "\n") {
		t.Fatalf("pane command = %q, want one line: herdr types it into the shell", cmd)
	}
	run := exec.Command("sh", "-c", cmd)
	run.Dir = e.worktree("t1", ws.Repos[0])
	var trace strings.Builder
	run.Stderr = &trace
	if err := run.Run(); err == nil {
		t.Error("pane command succeeded despite a failing setup line")
	}
	order, _ := os.ReadFile(filepath.Join(filepath.Dir(run.Dir), "order"))
	if got, want := string(order), "a\nb\nc\\d\ne\n"; got != want {
		t.Errorf("setup wrote %q, want %q", got, want)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Error("the agent ran after a failing setup line")
	}
	for _, want := range []string{"+ cd " + run.Dir + "\n", "+ echo a >> ../order # a comment ends with its line\n", "+ false\n"} {
		if !strings.Contains(trace.String(), want) {
			t.Errorf("trace = %q, want it to show %q", trace.String(), want)
		}
	}
}

func TestStartIsolated_SetupEscapesControlCharactersByteForByte(t *testing.T) {
	ws := isolateWorkspace(false, initRepo(t, "api"))
	controls := []string{"\t", "\r", "\x1b", "\x7f", "\u0085", "\\\t"}
	var lines, want []string
	for i, c := range controls {
		content := "pre" + c + "post"
		lines = append(lines, "printf '%s' '"+content+"' > ../out-"+strconv.Itoa(i))
		want = append(want, content)
	}
	ws.Repos[0].Setup = lines
	e := newIsolateEnv(t, ws)
	marker := filepath.Join(t.TempDir(), "agent-ran")
	stubSelf(t, e, "touch "+marker)

	if _, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)}); err != nil {
		t.Fatal(err)
	}
	cmd := paneCommand(t, e.herdr)
	for _, r := range cmd {
		if unicode.IsControl(r) {
			t.Fatalf("pane command = %q, contains control character %U: herdr types it into the terminal", cmd, r)
		}
	}
	run := exec.Command("sh", "-c", cmd)
	run.Dir = e.worktree("t1", ws.Repos[0])
	var trace strings.Builder
	run.Stderr = &trace
	if err := run.Run(); err != nil {
		t.Fatalf("running the pane command: %v", err)
	}
	for i, w := range want {
		got, err := os.ReadFile(filepath.Join(filepath.Dir(run.Dir), "out-"+strconv.Itoa(i)))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != w {
			t.Errorf("out-%d = %q, want %q", i, got, w)
		}
		if line := "+ " + lines[i] + "\n"; !strings.Contains(trace.String(), line) {
			t.Errorf("trace = %q, want it to show %q", trace.String(), line)
		}
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the agent did not run after the setup: %v", err)
	}
}

func TestStartIsolated_SetupRefusesNUL(t *testing.T) {
	ws := isolateWorkspace(false, initRepo(t, "api"))
	ws.Repos[0].Setup = []string{"echo ok", "echo a\x00b"}
	e := newIsolateEnv(t, ws)

	_, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)})
	if err == nil {
		t.Fatal("Start succeeded with a NUL in a setup line")
	}
	for _, want := range []string{"api", "nul"} {
		if !strings.Contains(strings.ToLower(err.Error()), want) {
			t.Errorf("error = %q, want it to mention %q", err, want)
		}
	}
	for _, c := range e.herdr.calls {
		if len(c) >= 2 && c[0] == "pane" && c[1] == "run" {
			t.Errorf("herdr calls = %q, want no pane run after a refused setup", e.herdr.calls)
			break
		}
	}
}

func TestStartIsolated_SetupRunsWithoutPager(t *testing.T) {
	ws := isolateWorkspace(false, initRepo(t, "api"))
	ws.Repos[0].Setup = []string{`echo "setup: $PAGER $GIT_PAGER"`}
	e := newIsolateEnv(t, ws)
	stubSelf(t, e, "printenv PAGER")

	if _, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)}); err != nil {
		t.Fatal(err)
	}
	run := exec.Command("sh", "-c", paneCommand(t, e.herdr))
	run.Dir = e.worktree("t1", ws.Repos[0])
	run.Env = append(os.Environ(), "PAGER=less", "GIT_PAGER=less")
	out, err := run.Output()
	if err != nil {
		t.Fatalf("running the pane command: %v", err)
	}
	if got, want := string(out), "setup: cat cat\nless\n"; got != want {
		t.Errorf("output = %q, want %q: setup must not page, the agent keeps the user's pager", got, want)
	}
}

func TestStartIsolated_SetupFailureStopsAgent(t *testing.T) {
	api := initRepo(t, "api")
	ws := isolateWorkspace(false, api)
	ws.Repos[0].Setup = []string{"false", "touch ran-after-failure"}
	e := newIsolateEnv(t, ws)
	marker := filepath.Join(t.TempDir(), "agent-ran")
	stubSelf(t, e, "touch "+marker)

	if _, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)}); err != nil {
		t.Fatal(err)
	}
	run := exec.Command("sh", "-c", paneCommand(t, e.herdr))
	run.Dir = e.worktree("t1", ws.Repos[0])
	if err := run.Run(); err == nil {
		t.Error("pane command succeeded despite a failing setup")
	}
	for _, p := range []string{marker, filepath.Join(e.worktree("t1", ws.Repos[0]), "ran-after-failure")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s exists after a failing setup", p)
		}
	}
	if loadState(t, e.store).Find("shop", "t1") == nil {
		t.Error("the task was not saved; a failing setup must leave it for the user to fix")
	}
}

func TestStartIsolated_SetupNoneRunsAgentOnly(t *testing.T) {
	e := newIsolateEnv(t, isolateWorkspace(false, initRepo(t, "api")))
	res, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := paneCommand(t, e.herdr), relaunchCommand(res.Task.ID, false); got != want {
		t.Errorf("pane command = %q, want just the relaunch %q", got, want)
	}
}

func TestStart_SharedSetupIsNotRun(t *testing.T) {
	ws := isolateWorkspace(false, initRepo(t, "api"))
	ws.Repos[0].Setup = []string{"npm ci"}
	e := newIsolateEnv(t, ws)
	res, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := paneCommand(t, e.herdr), relaunchCommand(res.Task.ID, false); got != want {
		t.Errorf("shared task pane command = %q, want just the relaunch %q", got, want)
	}
}

func TestStart_NoSharedWarn_WhenOtherTaskIsIsolated(t *testing.T) {
	e := newIsolateEnv(t, isolateWorkspace(false, initRepo(t, "api")))
	other := sampleTask("aaaa1111")
	other.Name = "billing"
	seedTasks(t, e.store, other)

	res, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("warnings = %q, want none: the other task has its own worktrees", res.Warnings)
	}
}

func TestStartIsolated_NoSharedWarn_WhenOtherTaskIsShared(t *testing.T) {
	e := newIsolateEnv(t, isolateWorkspace(false, initRepo(t, "api")))
	other := sampleTask("aaaa1111")
	other.Name, other.Isolated = "billing", false
	seedTasks(t, e.store, other)

	res, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("warnings = %q, want none for an isolated start", res.Warnings)
	}
}

func TestStartIsolated_WarnsAboutUncommittedSourceChanges(t *testing.T) {
	api, web := initRepo(t, "api"), initRepo(t, "web")
	commitFile(t, api, "main.go", "package main\n")
	writeFile(t, filepath.Join(api, "main.go"), "package main // edited\n")
	writeFile(t, filepath.Join(api, ".env"), "SECRET=1\n")
	writeFile(t, filepath.Join(web, ".env"), "SECRET=1\n")
	ws := isolateWorkspace(false, api, web)
	ws.Repos[0].Copy = []string{".env"}
	ws.Repos[1].Copy = []string{".env"}
	e := newIsolateEnv(t, ws)

	res, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	want := "api has uncommitted changes; its worktree starts from " + headSHA(t, api)[:7] + " without them"
	if len(res.Warnings) != 1 || res.Warnings[0] != want {
		t.Errorf("warnings = %q, want only %q (web's only change is a copied file)", res.Warnings, want)
	}
}

func TestStartIsolated_SetupRefusesNULWithoutPrintingTheLine(t *testing.T) {
	ws := isolateWorkspace(false, initRepo(t, "api"))
	ws.Repos[0].Setup = []string{"echo ok", "deploy --token=tok-SECRET-9f3 \x00"}
	e := newIsolateEnv(t, ws)

	_, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)})
	if err == nil {
		t.Fatal("Start succeeded with a NUL in a setup line")
	}
	for _, want := range []string{"api", "line 2"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to mention %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "tok-SECRET-9f3") {
		t.Errorf("error = %q, want the setup line's text left out: it can hold a token", err)
	}
}

func TestLaunchCommand_SetupKeepsTrailingNewlines(t *testing.T) {
	for _, tail := range []string{"\n", "\n\n"} {
		t.Run(strconv.Quote(tail), func(t *testing.T) {
			line := "printf '%s' foo\\" + tail
			want, err := exec.Command("sh", "-c", line).Output()
			if err != nil {
				t.Fatal(err)
			}
			if string(want) != "foo" {
				t.Fatalf("sh -c of the line printed %q, want foo: the test's premise is wrong", want)
			}
			dir := t.TempDir()
			typed := launchCommand([]worktree{{path: dir, setup: []string{line}}}, []string{"true"})

			run := exec.Command("sh", "-c", typed)
			var trace strings.Builder
			run.Stderr = &trace
			got, err := run.Output()
			if err != nil {
				t.Fatalf("running %q: %v", typed, err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("typed setup printed %q, want %q as sh -c of the line prints", got, want)
			}
			if wantTrace := "+ " + line + "\n"; !strings.Contains(trace.String(), wantTrace) {
				t.Errorf("trace = %q, want it to show %q", trace.String(), wantTrace)
			}
		})
	}
}

func TestLaunchCommand_HostileWorktreePathStaysOneWordInEveryShell(t *testing.T) {
	for _, name := range []string{"sh", "bash", "zsh", "fish"} {
		t.Run(name, func(t *testing.T) {
			path, err := exec.LookPath(name)
			if err != nil {
				t.Skipf("%s not available: %v", name, err)
			}
			dir := t.TempDir() + string(filepath.Separator) + `a\'; echo INJECTED; #`
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			typed := launchCommand(
				[]worktree{{path: dir, setup: []string{"printf '%s' ran-setup"}}},
				[]string{"printf", "%s", "-then-agent"})

			args := []string{"-c", typed}
			switch name {
			case "zsh":
				args = []string{"-f", "-c", typed}
			case "fish":
				args = []string{"--no-config", "-c", typed}
			}
			run := exec.Command(path, args...)
			run.Dir = t.TempDir()
			out, err := run.Output()
			if err != nil {
				t.Fatalf("%s running %q: %v", name, typed, err)
			}
			if got, want := string(out), "ran-setup-then-agent"; got != want {
				t.Errorf("%s printed %q, want %q: the path must reach cd as one word and run no command", name, got, want)
			}
		})
	}
}

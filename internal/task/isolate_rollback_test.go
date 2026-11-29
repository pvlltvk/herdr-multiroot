package task

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
)

const rollbackBranch = "multiroot/shop/t1"

type rollbackEnv struct {
	*isolateEnv
	api, web string
	before   gitSnapshot
	state    *State
}

func newRollbackEnv(t *testing.T, seedWorkspaceID bool) *rollbackEnv {
	t.Helper()
	api, web := initRepo(t, "api"), initRepo(t, "web")
	return finishRollbackEnv(t, newIsolateEnv(t, isolateWorkspace(false, api, web)), api, web, seedWorkspaceID)
}

func finishRollbackEnv(t *testing.T, e *isolateEnv, api, web string, seedWorkspaceID bool) *rollbackEnv {
	t.Helper()
	if seedWorkspaceID {
		err := e.store.Update(func(st *State) error {
			st.Workspaces["shop"] = WorkspaceState{HerdrWorkspaceID: "w1"}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	r := &rollbackEnv{isolateEnv: e, api: api, web: web}
	r.snapshot(t)
	return r
}

func (r *rollbackEnv) snapshot(t *testing.T) {
	t.Helper()
	r.before = r.snap(t)
	r.state = loadState(t, r.store)
}

func (r *rollbackEnv) snap(t *testing.T) gitSnapshot {
	t.Helper()
	s := snapshotGit(t, r.isolateEnv)
	s.tree = slices.DeleteFunc(s.tree, func(p string) bool {
		return p == r.root || p == filepath.Join(r.root, "shop")
	})
	if len(s.tree) == 0 {
		s.tree = nil
	}
	return s
}

func (r *rollbackEnv) start(ctx context.Context) error {
	_, err := r.m.Start(ctx, StartOpts{Workspace: "shop", Task: "t1", Isolate: new(true)})
	return err
}

func (r *rollbackEnv) assertNothingLeft(t *testing.T) {
	t.Helper()
	after := r.snap(t)
	if !reflect.DeepEqual(after, r.before) {
		t.Fatalf("repos or worktree root changed by the failed start:\n got %+v\nwant %+v", after, r.before)
	}
	if _, err := os.Lstat(filepath.Join(r.root, "shop", "t1")); !os.IsNotExist(err) {
		t.Fatalf("task directory: err = %v, want not exist", err)
	}
	for _, repo := range []string{r.api, r.web} {
		if out := runGit(t, repo, "branch", "--list", rollbackBranch); out != "" {
			t.Fatalf("%s still has branch %q", filepath.Base(repo), out)
		}
		if out := runGit(t, repo, "worktree", "list", "--porcelain"); strings.Count(out, "worktree ") != 1 {
			t.Fatalf("%s worktrees = %q, want the main checkout only", filepath.Base(repo), out)
		}
	}
	assertStateUnchanged(t, r.store, r.state)
}

func (r *rollbackEnv) assertTabClosed(t *testing.T) {
	t.Helper()
	if !slices.ContainsFunc(r.herdr.calls, func(c []string) bool {
		return reflect.DeepEqual(c, []string{"tab", "close", "w1:t2"})
	}) {
		t.Fatalf("herdr calls = %q, want tab close w1:t2", r.herdr.calls)
	}
}

func (r *rollbackEnv) assertNoTabClose(t *testing.T) {
	t.Helper()
	for _, c := range r.herdr.calls {
		if len(c) >= 2 && c[0] == "tab" && c[1] == "close" {
			t.Fatalf("unexpected tab close: %q", c)
		}
	}
}

func installHook(t *testing.T, repo, name, script string) {
	t.Helper()
	hooks := filepath.Join(repo, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func skipIfRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("file permissions do not stop root")
	}
}

func TestStartIsolated_RollbackWhenWorktreeAddFailsInRepo2(t *testing.T) {
	r := newRollbackEnv(t, false)
	installHook(t, r.web, "post-checkout", "echo 'hook refuses checkout' >&2\nexit 1")

	err := r.start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "hook refuses checkout") {
		t.Fatalf("err = %v, want it to carry the hook's stderr", err)
	}
	r.assertNothingLeft(t)
	r.herdr.assertCalls(t)
}

func TestStartIsolated_RollbackKeepsBranchThatAppearedInRepo2(t *testing.T) {
	r := newRollbackEnv(t, false)
	installHook(t, r.api, "reference-transaction", "unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_PREFIX\n"+
		"git -C '"+r.web+"' branch "+rollbackBranch+" >/dev/null 2>&1\nexit 0")
	racing := headSHA(t, r.web)

	err := r.start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err = %v, want git's 'already exists' stderr", err)
	}

	if got := runGit(t, r.web, "rev-parse", rollbackBranch); got != racing {
		t.Fatalf("web branch sha = %s, want the racing branch kept at %s", got, racing)
	}
	after := r.snap(t)
	webRefs := strings.Split(after.repos[r.web][0], "\n")
	webRefs = slices.DeleteFunc(webRefs, func(l string) bool { return strings.HasSuffix(l, "refs/heads/"+rollbackBranch) })
	after.repos[r.web] = [2]string{strings.Join(webRefs, "\n"), after.repos[r.web][1]}
	if !reflect.DeepEqual(after, r.before) {
		t.Fatalf("changed beyond the racing branch:\n got %+v\nwant %+v", after, r.before)
	}
	if out := runGit(t, r.api, "branch", "--list", rollbackBranch); out != "" {
		t.Fatalf("api still has branch %q", out)
	}
	if _, err := os.Lstat(filepath.Join(r.root, "shop", "t1")); !os.IsNotExist(err) {
		t.Fatalf("task directory: err = %v, want not exist", err)
	}
	assertStateUnchanged(t, r.store, r.state)
	r.herdr.assertCalls(t)
}

func TestStartIsolated_RollbackLeavesAnotherBranchsWorktreeAtThePath(t *testing.T) {
	r := newRollbackEnv(t, false)
	webPath := r.worktree("t1", r.ws.Repos[1])
	// Between preflight and web's worktree add, something else puts a
	// worktree of web on another branch at web's planned path.
	installHook(t, r.api, "post-checkout",
		"unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_PREFIX\n"+
			adapter.ShellJoin([]string{"git", "-C", r.web, "worktree", "add", "--quiet", "-b", "other", webPath}))

	err := r.start(context.Background())

	if err == nil || !strings.Contains(err.Error(), "left "+webPath+" as it is") {
		t.Fatalf("err = %v, want it to say %s was left alone", err, webPath)
	}
	if out := runGit(t, r.web, "worktree", "list", "--porcelain"); !strings.Contains(out, "branch refs/heads/other") {
		t.Errorf("web worktrees = %q, want the other branch's worktree kept", out)
	}
	if _, err := os.Stat(filepath.Join(webPath, "README.md")); err != nil {
		t.Errorf("other branch's worktree files: %v, want them kept", err)
	}
	if out := runGit(t, r.api, "branch", "--list", rollbackBranch); out != "" {
		t.Errorf("api still has branch %q", out)
	}
	assertOnlyMainWorktree(t, r.api)
}

func TestStartIsolated_RollbackWhenCopyFails(t *testing.T) {
	skipIfRoot(t)
	api, web := initRepo(t, "api"), initRepo(t, "web")
	secret := filepath.Join(web, "secret.txt")
	writeFile(t, secret, "x")
	if err := os.Chmod(secret, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(secret, 0o600) })
	ws := isolateWorkspace(false, api, web)
	ws.Repos[1].Copy = []string{"secret.txt"}
	r := finishRollbackEnv(t, newIsolateEnv(t, ws), api, web, false)

	err := r.start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "secret.txt") {
		t.Fatalf("err = %v, want error naming secret.txt", err)
	}
	r.assertNothingLeft(t)
	r.herdr.assertCalls(t)
}

func TestStartIsolated_RollbackWhenCopyWouldLeaveWorktree(t *testing.T) {
	outside := t.TempDir()
	api, web := initRepo(t, "api"), initRepo(t, "web")
	commitSymlink(t, web, "config", outside)
	if err := os.Remove(filepath.Join(web, "config")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(web, "config", "local.json"), "{}")
	ws := isolateWorkspace(false, api, web)
	ws.Repos[1].Copy = []string{"config/local.json"}
	r := finishRollbackEnv(t, newIsolateEnv(t, ws), api, web, false)

	err := r.start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "config/local.json") {
		t.Fatalf("err = %v, want error naming config/local.json", err)
	}
	if got := treeListing(t, outside); !reflect.DeepEqual(got, []string{outside}) {
		t.Errorf("outside directory = %q, want it empty", got)
	}
	r.assertNothingLeft(t)
	r.herdr.assertCalls(t)
}

func TestStartIsolated_RollbackWhenOpeningWorkspaceFails(t *testing.T) {
	r := newRollbackEnv(t, false)
	r.herdr.handlers["workspace create"] = failWith([]byte(`{"id":"cli:workspace:create","error":{"code":"boom","message":"cannot create workspace"}}`))

	if err := r.start(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	r.assertNothingLeft(t)
	r.assertNoTabClose(t)
}

func TestStartIsolated_RollbackWhenTabCreateFails(t *testing.T) {
	r := newRollbackEnv(t, true)
	r.herdr.handlers["tab create"] = failWith([]byte(`{"id":"cli:tab:create","error":{"code":"workspace_not_found","message":"workspace w1 not found"}}`))

	if err := r.start(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	r.assertNothingLeft(t)
	r.assertNoTabClose(t)
}

func TestStartIsolated_RollbackWhenPaneRunFails(t *testing.T) {
	r := newRollbackEnv(t, true)
	r.herdr.handlers["pane run"] = failWith([]byte(`{"id":"cli:pane:run","error":{"code":"pane_not_found","message":"pane w1:p2 not found"}}`))

	if err := r.start(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	r.assertNothingLeft(t)
	r.assertTabClosed(t)
}

func TestStartIsolated_RollbackWhenStateSaveFails(t *testing.T) {
	skipIfRoot(t)
	r := newRollbackEnv(t, true)
	unlock, err := r.store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(r.store.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(r.store.dir, 0o700) })

	if err := r.start(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	r.assertNothingLeft(t)
	r.assertTabClosed(t)
}

func TestStartIsolated_RollbackWhenContextEndsDuringWorktreeAdd(t *testing.T) {
	r := newRollbackEnv(t, false)
	installHook(t, r.web, "post-checkout", "sleep 5")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	began := time.Now()
	if err := r.start(ctx); err == nil {
		t.Fatal("expected error")
	}
	// The killed git leaves the hook's sleep holding its output pipes; a
	// cancelled start must not wait for it.
	if took := time.Since(began); took > 4*time.Second {
		t.Errorf("Start returned %s after the deadline passed; want it to stop waiting for the killed git", took-time.Second)
	}
	r.assertNothingLeft(t)
	r.herdr.assertCalls(t)
}

func TestStartIsolated_RollbackCreatesNothingWhenContextAlreadyDone(t *testing.T) {
	r := newRollbackEnv(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := r.start(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	r.assertNothingLeft(t)
	r.herdr.assertCalls(t)
}

func TestStartIsolated_KeepsWorktreesWhenTypingAndClosingTheTabBothFail(t *testing.T) {
	r := newRollbackEnv(t, true)
	r.herdr.handlers["pane run"] = failWith([]byte(`{"id":"cli:pane:run","error":{"code":"pane_not_found","message":"pane w1:p2 not found"}}`))
	r.herdr.handlers["tab close"] = failWith([]byte(`{"id":"cli:tab:close","error":{"code":"tab_not_found","message":"tab w1:t2 not found"}}`))

	err := r.start(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
	r.assertTabClosed(t)
	paths := []string{r.worktree("t1", r.ws.Repos[0]), r.worktree("t1", r.ws.Repos[1])}
	for _, p := range paths {
		if _, statErr := os.Stat(p); statErr != nil {
			t.Errorf("worktree %s: %v, want it kept: an agent may already run in it", p, statErr)
		}
	}
	for _, repo := range []string{r.api, r.web} {
		if out := runGit(t, repo, "branch", "--list", rollbackBranch); out == "" {
			t.Errorf("%s lost branch %s, want it kept with its worktree", filepath.Base(repo), rollbackBranch)
		}
	}
	if !strings.Contains(err.Error(), "kept") || !strings.Contains(err.Error(), paths[0]) {
		t.Errorf("err = %v, want it to say the worktrees were kept and where (%s)", err, paths[0])
	}
}

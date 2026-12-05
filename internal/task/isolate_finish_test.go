package task

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

const finishTaskName = "fix-auth"

func startIsolatedTask(t *testing.T, e *isolateEnv) {
	t.Helper()
	if _, err := e.m.Start(context.Background(), StartOpts{Workspace: "shop", Task: finishTaskName, Isolate: new(true)}); err != nil {
		t.Fatal(err)
	}
	f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), nil)
	e.herdr.handlers = f.handlers
	e.herdr.calls = nil
}

func newFinishEnv(t *testing.T, ws workspace.Workspace) *isolateEnv {
	t.Helper()
	e := newIsolateEnv(t, ws)
	startIsolatedTask(t, e)
	return e
}

func (e *isolateEnv) wt(i int) string { return e.worktree(finishTaskName, e.ws.Repos[i]) }

func (e *isolateEnv) finish(force bool) (FinishResult, error) {
	return e.m.Finish(context.Background(), "shop", finishTaskName, force)
}

func commitN(t *testing.T, wt string, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		commitFile(t, wt, fmt.Sprintf("change-%d.txt", i), "x\n")
	}
}

func keptNote(repo string, n int) string {
	noun := "commits"
	if n == 1 {
		noun = "commit"
	}
	return fmt.Sprintf("kept branch multiroot/shop/%s in %s (%d %s)", finishTaskName, repo, n, noun)
}

func assertGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("%s: err = %v, want not exist", path, err)
	}
}

func assertOnlyMainWorktree(t *testing.T, repo string) {
	t.Helper()
	if out := runGit(t, repo, "worktree", "list", "--porcelain"); strings.Count(out, "worktree ") != 1 {
		t.Errorf("%s worktrees = %q, want the main checkout only", filepath.Base(repo), out)
	}
}

func assertBranch(t *testing.T, repo string, want bool) {
	t.Helper()
	got := runGit(t, repo, "branch", "--list", "multiroot/shop/"+finishTaskName) != ""
	if got != want {
		t.Errorf("%s has branch = %v, want %v", filepath.Base(repo), got, want)
	}
}

func assertCleanedUp(t *testing.T, e *isolateEnv, repo workspace.Repo, wantBranch bool) {
	t.Helper()
	assertGone(t, e.worktree(finishTaskName, repo))
	assertOnlyMainWorktree(t, repo.Path)
	assertBranch(t, repo.Path, wantBranch)
}

func assertTaskDirGone(t *testing.T, e *isolateEnv) {
	t.Helper()
	assertGone(t, filepath.Join(e.root, "shop", finishTaskName))
}

func assertTaskKept(t *testing.T, e *isolateEnv) {
	t.Helper()
	if loadState(t, e.store).Find("shop", finishTaskName) == nil {
		t.Error("task is no longer in state, want it kept for a retry")
	}
}

func assertTaskGone(t *testing.T, e *isolateEnv) {
	t.Helper()
	if loadState(t, e.store).Find("shop", finishTaskName) != nil {
		t.Error("task is still in state")
	}
}

func assertNote(t *testing.T, res FinishResult, want string) {
	t.Helper()
	if !slices.Contains(res.Notes, want) {
		t.Errorf("notes = %q, want one equal to %q", res.Notes, want)
	}
}

func lockDir(t *testing.T, dir string) {
	t.Helper()
	skipIfRoot(t)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

func unlockDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func twoRepoEnv(t *testing.T) *isolateEnv {
	t.Helper()
	return newFinishEnv(t, isolateWorkspace(false, initRepo(t, "api"), initRepo(t, "web")))
}

func TestFinishIsolated_CleanRemovesWorktreesAndKeepsBranchWithCommits(t *testing.T) {
	e := twoRepoEnv(t)
	api, web := e.ws.Repos[0], e.ws.Repos[1]
	commitN(t, e.wt(0), 3)
	wantSHA := headSHA(t, e.wt(0))

	res, err := e.finish(false)
	if err != nil {
		t.Fatal(err)
	}

	assertCleanedUp(t, e, api, true)
	assertCleanedUp(t, e, web, false)
	assertTaskDirGone(t, e)
	if got := runGit(t, api.Path, "rev-parse", "multiroot/shop/"+finishTaskName); got != wantSHA {
		t.Errorf("kept branch sha = %s, want %s", got, wantSHA)
	}
	assertNote(t, res, keptNote("api", 3))
	if len(res.Notes) != 1 {
		t.Errorf("notes = %q, want only the kept-branch line", res.Notes)
	}
	assertTaskGone(t, e)
	assertTabClosed(t, e.herdr, "w1:t2")
}

func TestFinishIsolated_CleanNotesSingularForOneCommit(t *testing.T) {
	e := twoRepoEnv(t)
	commitN(t, e.wt(1), 1)

	res, err := e.finish(false)
	if err != nil {
		t.Fatal(err)
	}

	assertNote(t, res, keptNote("web", 1))
	assertCleanedUp(t, e, e.ws.Repos[0], false)
	assertCleanedUp(t, e, e.ws.Repos[1], true)
}

func copyEnv(t *testing.T) *isolateEnv {
	t.Helper()
	api, web := initRepo(t, "api"), initRepo(t, "web")
	commitFile(t, api, ".gitignore", ".env\n*.out\nbuild/\n")
	writeFile(t, filepath.Join(api, ".env"), "SECRET=1\n")
	writeFile(t, filepath.Join(api, "config", "a.json"), `{"a":1}`)
	if err := os.Symlink(".env", filepath.Join(api, "link")); err != nil {
		t.Fatal(err)
	}
	ws := isolateWorkspace(false, api, web)
	ws.Repos[0].Copy = []string{".env", "config", "link", "missing.txt"}
	return newFinishEnv(t, ws)
}

func TestFinishIsolated_CleanTreatsUnchangedCopiedFilesAsClean(t *testing.T) {
	e := copyEnv(t)
	for _, rel := range []string{".env", "config/a.json", "link"} {
		if _, err := os.Lstat(filepath.Join(e.wt(0), rel)); err != nil {
			t.Fatalf("test setup: %s was not copied: %v", rel, err)
		}
	}

	if _, err := e.finish(false); err != nil {
		t.Fatal(err)
	}

	assertCleanedUp(t, e, e.ws.Repos[0], false)
	assertCleanedUp(t, e, e.ws.Repos[1], false)
	assertTaskDirGone(t, e)
	assertTaskGone(t, e)
}

func TestFinishIsolated_CleanKeepsBranchWithCommitsWhenATagHasItsName(t *testing.T) {
	e := twoRepoEnv(t)
	api := e.ws.Repos[0]
	runGit(t, api.Path, "tag", "multiroot/shop/"+finishTaskName, "HEAD")
	commitN(t, e.wt(0), 1)

	res, err := e.finish(false)
	if err != nil {
		t.Fatal(err)
	}

	assertNote(t, res, keptNote("api", 1))
	assertCleanedUp(t, e, api, true)
}

func TestFinishIsolated_CleanKeepsBranchWhoseBaseNoLongerResolves(t *testing.T) {
	e := twoRepoEnv(t)
	err := e.store.Update(func(st *State) error {
		st.Find("shop", finishTaskName).Base["api"] = strings.Repeat("0", 40)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := e.finish(false)
	if err != nil {
		t.Fatal(err)
	}

	assertNote(t, res, "kept branch multiroot/shop/"+finishTaskName+" in api (its base is unknown)")
	assertCleanedUp(t, e, e.ws.Repos[0], true)
	assertCleanedUp(t, e, e.ws.Repos[1], false)
	assertTaskGone(t, e)
}

func TestFinishIsolated_BranchThatMovesAfterInspectionIsKept(t *testing.T) {
	e := twoRepoEnv(t)
	task := *loadState(t, e.store).Find("shop", finishTaskName)
	wts, _, err := e.m.inspectWorktrees(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	commitN(t, e.wt(0), 1)
	moved := headSHA(t, e.wt(0))

	_, err = e.m.removeWorktrees(context.Background(), task, wts)

	if err == nil || !strings.Contains(err.Error(), "api") {
		t.Fatalf("err = %v, want an error naming api", err)
	}
	if got := runGit(t, e.ws.Repos[0].Path, "rev-parse", "multiroot/shop/"+finishTaskName); got != moved {
		t.Errorf("branch = %s, want it kept at %s", got, moved)
	}
	assertCleanedUp(t, e, e.ws.Repos[1], false)
}

func TestFinishIsolated_CleanRemovesWorktreesOfReposWithoutAMainCheckout(t *testing.T) {
	tests := []struct {
		name string
		repo func(t *testing.T) string
	}{
		{"worktree of a bare repo", func(t *testing.T) string {
			t.Helper()
			src := initRepo(t, "src")
			bare := filepath.Join(t.TempDir(), "api.git")
			runGit(t, src, "clone", "-q", "--bare", src, bare)
			checkout := filepath.Join(t.TempDir(), "api")
			runGit(t, bare, "worktree", "add", "--quiet", checkout, "main")
			return checkout
		}},
		{"separate git dir", func(t *testing.T) string {
			t.Helper()
			checkout := filepath.Join(t.TempDir(), "api")
			if err := os.MkdirAll(checkout, 0o755); err != nil {
				t.Fatal(err)
			}
			runGit(t, checkout, "init", "-q", "-b", "main", "--separate-git-dir", filepath.Join(t.TempDir(), "api.git"))
			commitFile(t, checkout, "README.md", "api\n")
			return checkout
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checkout := tc.repo(t)
			writeFile(t, filepath.Join(checkout, ".env"), "SECRET=1\n")
			ws := isolateWorkspace(false, checkout)
			ws.Repos[0].Copy = []string{".env"}
			e := newFinishEnv(t, ws)

			if _, err := e.finish(false); err != nil {
				t.Fatal(err)
			}

			assertGone(t, e.wt(0))
			assertBranch(t, checkout, false)
			if out := runGit(t, checkout, "worktree", "list", "--porcelain"); strings.Contains(out, e.wt(0)) {
				t.Errorf("worktrees = %q, want the task's worktree gone", out)
			}
			assertTaskDirGone(t, e)
			assertTaskGone(t, e)
		})
	}
}

func TestFinishIsolated_CleanComparesCopiesWithTheConfiguredCheckout(t *testing.T) {
	main := initRepo(t, "main")
	writeFile(t, filepath.Join(main, ".env"), "MAIN=1\n")
	checkout := filepath.Join(t.TempDir(), "api")
	runGit(t, main, "worktree", "add", "--quiet", "-b", "dev", checkout)
	writeFile(t, filepath.Join(checkout, ".env"), "LINKED=1\n")
	ws := isolateWorkspace(false, checkout)
	ws.Repos[0].Copy = []string{".env"}
	e := newFinishEnv(t, ws)

	if _, err := e.finish(false); err != nil {
		t.Fatal(err)
	}

	assertGone(t, e.wt(0))
	assertBranch(t, checkout, false)
	assertTaskGone(t, e)
}

func TestFinishIsolated_DirtyRefusesAndChangesNothing(t *testing.T) {
	const oddName = `new "q" 'x' file.txt`
	tests := []struct {
		name   string
		change func(t *testing.T, wt string)
		file   string
	}{
		{"tracked edit", func(t *testing.T, wt string) { t.Helper(); writeFile(t, filepath.Join(wt, "README.md"), "edited\n") }, "README.md"},
		{"untracked file next to a copied file", func(t *testing.T, wt string) { t.Helper(); writeFile(t, filepath.Join(wt, ".env.local"), "x\n") }, ".env.local"},
		{"new file in a copied directory", func(t *testing.T, wt string) { t.Helper(); writeFile(t, filepath.Join(wt, "config", "new.json"), "{}") }, "config/new.json"},
		{"edited copied file that git ignores", func(t *testing.T, wt string) { t.Helper(); writeFile(t, filepath.Join(wt, ".env"), "SECRET=2\n") }, ".env"},
		{"ignored file outside the copy entries", func(t *testing.T, wt string) { t.Helper(); writeFile(t, filepath.Join(wt, "web", "data.out"), "x\n") }, "web/data.out (ignored)"},
		{"edited copied file in a copied directory", func(t *testing.T, wt string) { t.Helper(); writeFile(t, filepath.Join(wt, "config", "a.json"), "{}") }, "config/a.json"},
		{"commit on a detached HEAD", func(t *testing.T, wt string) {
			t.Helper()
			runGit(t, wt, "checkout", "-q", "--detach")
			runGit(t, wt, "commit", "-q", "--allow-empty", "-m", "detached")
		}, "1 commit not on any branch"},
		{"file name with spaces and quotes", func(t *testing.T, wt string) { t.Helper(); writeFile(t, filepath.Join(wt, oddName), "x\n") }, oddName},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := copyEnv(t)
			tc.change(t, e.wt(0))
			before := snapshotGit(t, e)
			state := loadState(t, e.store)

			_, err := e.finish(false)

			if !errors.Is(err, ErrUncommitted) {
				t.Fatalf("err = %v, want ErrUncommitted", err)
			}
			msg := err.Error()
			if !strings.Contains(msg, "api") {
				t.Errorf("err = %q, want it to name the repo api", msg)
			}
			if !strings.Contains(msg, tc.file) && !strings.Contains(msg, strconv.Quote(tc.file)) {
				t.Errorf("err = %q, want it to list %q", msg, tc.file)
			}
			if !strings.Contains(msg, "--force") {
				t.Errorf("err = %q, want it to mention --force", msg)
			}
			assertNoTabClose(t, e.herdr)
			if after := snapshotGit(t, e); !reflect.DeepEqual(after, before) {
				t.Errorf("repos or worktree root changed:\n got %+v\nwant %+v", after, before)
			}
			assertStateUnchanged(t, e.store, state)
		})
	}
}

func TestFinishIsolated_DirtyListsAtMostTenFilesPerRepo(t *testing.T) {
	e := twoRepoEnv(t)
	for i := 1; i <= 13; i++ {
		writeFile(t, filepath.Join(e.wt(0), fmt.Sprintf("file-%02d.txt", i)), "x\n")
	}

	_, err := e.finish(false)

	if err == nil {
		t.Fatal("err = nil, want a refusal")
	}
	msg := err.Error()
	for i := 1; i <= 10; i++ {
		if name := fmt.Sprintf("file-%02d.txt", i); !strings.Contains(msg, name) {
			t.Errorf("err = %q, want it to list %s", msg, name)
		}
	}
	for i := 11; i <= 13; i++ {
		if name := fmt.Sprintf("file-%02d.txt", i); strings.Contains(msg, name) {
			t.Errorf("err = %q, want %s left out", msg, name)
		}
	}
	if !strings.Contains(msg, "… and 3 more") {
		t.Errorf("err = %q, want %q", msg, "… and 3 more")
	}
	assertNoTabClose(t, e.herdr)
	assertTaskKept(t, e)
}

func TestFinishIsolated_DirtyForceRemovesWorktreesAndKeepsBranchWithCommits(t *testing.T) {
	e := twoRepoEnv(t)
	commitN(t, e.wt(0), 2)
	writeFile(t, filepath.Join(e.wt(0), "README.md"), "edited\n")
	writeFile(t, filepath.Join(e.wt(1), "scratch.txt"), "x\n")

	res, err := e.finish(true)
	if err != nil {
		t.Fatal(err)
	}

	assertCleanedUp(t, e, e.ws.Repos[0], true)
	assertCleanedUp(t, e, e.ws.Repos[1], false)
	assertTaskDirGone(t, e)
	assertNote(t, res, keptNote("api", 2))
	assertTaskGone(t, e)
	assertTabClosed(t, e.herdr, "w1:t2")
}

func backupRefs(t *testing.T, repo string) []string {
	t.Helper()
	out := runGit(t, repo, "for-each-ref", "--format=%(refname)", "refs/multiroot-backup/")
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

func TestFinishIsolated_ForceSavesWhatItDiscardsUnderABackupRef(t *testing.T) {
	e := copyEnv(t)
	wt := e.wt(0)
	runGit(t, wt, "checkout", "-q", "--detach")
	commitFile(t, wt, "detached.txt", "on no branch\n")
	detached := headSHA(t, wt)
	writeFile(t, filepath.Join(wt, "README.md"), "edited\n")
	writeFile(t, filepath.Join(wt, "new.txt"), "new\n")
	writeFile(t, filepath.Join(wt, ".env"), "SECRET=2\n")
	writeFile(t, filepath.Join(wt, "build", "data.js"), "ignored\n")
	writeFile(t, filepath.Join(wt, "build", "more.js"), "ignored\n")

	res, err := e.finish(true)
	if err != nil {
		t.Fatal(err)
	}

	refs := backupRefs(t, e.ws.Repos[0].Path)
	if len(refs) != 1 || !strings.HasPrefix(refs[0], "refs/multiroot-backup/shop/"+finishTaskName+"/") {
		t.Fatalf("api backup refs = %q, want one under refs/multiroot-backup/shop/%s/", refs, finishTaskName)
	}
	ref := refs[0]
	if got := runGit(t, e.ws.Repos[0].Path, "rev-parse", ref+"^"); got != detached {
		t.Errorf("backup parent = %s, want the detached commit %s", got, detached)
	}
	for path, want := range map[string]string{"README.md": "edited", "new.txt": "new", ".env": "SECRET=2", "detached.txt": "on no branch"} {
		if got := runGit(t, e.ws.Repos[0].Path, "show", ref+":"+path); got != want {
			t.Errorf("%s in backup = %q, want %q", path, got, want)
		}
	}
	if out := runGit(t, e.ws.Repos[0].Path, "ls-tree", "-r", "--name-only", ref); strings.Contains(out, "build/") {
		t.Errorf("backup lists ignored files:\n%s", out)
	}
	assertNote(t, res, "saved work from api's worktree as "+ref)
	assertNote(t, res, "deleted 2 ignored files in api's worktree (not backed up)")
	if refs := backupRefs(t, e.ws.Repos[1].Path); refs != nil {
		t.Errorf("web backup refs = %q, want none: it had nothing to lose", refs)
	}
	assertCleanedUp(t, e, e.ws.Repos[0], false)
	assertTaskGone(t, e)
}

func TestFinishIsolated_IgnoredFilesRefusalSaysForceDeletesThem(t *testing.T) {
	e := copyEnv(t)
	writeFile(t, filepath.Join(e.wt(0), "build", "data.js"), "x\n")

	_, err := e.finish(false)

	if !errors.Is(err, ErrUncommitted) {
		t.Fatalf("err = %v, want ErrUncommitted", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "deletes the ignored files without a backup") {
		t.Errorf("err = %q, want it to say --force deletes ignored files without a backup", msg)
	}
}

func TestFinishIsolated_ForceWithOnlyIgnoredFilesSavesNothing(t *testing.T) {
	e := copyEnv(t)
	writeFile(t, filepath.Join(e.wt(0), "build", "data.js"), "x\n")

	res, err := e.finish(true)
	if err != nil {
		t.Fatal(err)
	}

	if refs := backupRefs(t, e.ws.Repos[0].Path); refs != nil {
		t.Errorf("backup refs = %q, want none: only ignored files were at stake", refs)
	}
	assertNote(t, res, "deleted 1 ignored file in api's worktree (not backed up)")
	assertTaskGone(t, e)
}

func TestFinishIsolated_ForceSavesDetachedCommitsWithoutChanges(t *testing.T) {
	e := twoRepoEnv(t)
	runGit(t, e.wt(1), "checkout", "-q", "--detach")
	commitN(t, e.wt(1), 1)
	detached := headSHA(t, e.wt(1))

	res, err := e.finish(true)
	if err != nil {
		t.Fatal(err)
	}

	refs := backupRefs(t, e.ws.Repos[1].Path)
	if len(refs) != 1 {
		t.Fatalf("web backup refs = %q, want one", refs)
	}
	if got := runGit(t, e.ws.Repos[1].Path, "rev-parse", refs[0]); got != detached {
		t.Errorf("backup = %s, want the detached commit %s itself", got, detached)
	}
	assertNote(t, res, "saved work from web's worktree as "+refs[0])
}

func TestFinishIsolated_MissingWorktreeDirIsPrunedAndBranchHandledAsUsual(t *testing.T) {
	e := twoRepoEnv(t)
	commitN(t, e.wt(0), 2)
	if err := os.RemoveAll(e.wt(0)); err != nil {
		t.Fatal(err)
	}

	res, err := e.finish(false)
	if err != nil {
		t.Fatal(err)
	}

	assertCleanedUp(t, e, e.ws.Repos[0], true)
	assertCleanedUp(t, e, e.ws.Repos[1], false)
	assertTaskDirGone(t, e)
	assertNote(t, res, keptNote("api", 2))
	assertTaskGone(t, e)
}

func TestFinishIsolated_MissingWorktreeDirWithoutCommitsDeletesBranch(t *testing.T) {
	e := twoRepoEnv(t)
	if err := os.RemoveAll(e.wt(1)); err != nil {
		t.Fatal(err)
	}

	if _, err := e.finish(false); err != nil {
		t.Fatal(err)
	}

	assertCleanedUp(t, e, e.ws.Repos[0], false)
	assertCleanedUp(t, e, e.ws.Repos[1], false)
	assertTaskGone(t, e)
}

func TestFinishIsolated_MissingWorktreeDirAndCheckoutAreForgotten(t *testing.T) {
	e := twoRepoEnv(t)
	for _, dir := range []string{e.wt(1), e.ws.Repos[1].Path} {
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}

	res, err := e.finish(false)
	if err != nil {
		t.Fatal(err)
	}

	assertCleanedUp(t, e, e.ws.Repos[0], false)
	assertTaskDirGone(t, e)
	assertNote(t, res, "could not find the repo of web; delete branch multiroot/shop/"+finishTaskName+" there by hand if it is not needed")
	assertTaskGone(t, e)
}

func TestFinishIsolated_RemovedRepoIsStillCleanedUp(t *testing.T) {
	e := twoRepoEnv(t)
	commitN(t, e.wt(1), 2)
	e.m.Workspaces = mapWorkspaces{"shop": isolateWorkspace(false, e.ws.Repos[0].Path)}

	res, err := e.finish(false)
	if err != nil {
		t.Fatal(err)
	}

	assertCleanedUp(t, e, e.ws.Repos[0], false)
	assertCleanedUp(t, e, e.ws.Repos[1], true)
	assertTaskDirGone(t, e)
	assertNote(t, res, keptNote("web", 2))
	assertTaskGone(t, e)
}

func TestFinishIsolated_RemovedWorkspaceFileDoesNotBlock(t *testing.T) {
	e := twoRepoEnv(t)
	e.m.Workspaces = mapWorkspaces{}

	if _, err := e.finish(false); err != nil {
		t.Fatal(err)
	}

	assertCleanedUp(t, e, e.ws.Repos[0], false)
	assertCleanedUp(t, e, e.ws.Repos[1], false)
	assertTaskDirGone(t, e)
	assertTaskGone(t, e)
}

func TestFinishIsolated_RetryAfterWorktreeRemovalFails(t *testing.T) {
	e := twoRepoEnv(t)
	api := e.ws.Repos[0]
	commitN(t, e.wt(1), 1)
	runGit(t, api.Path, "worktree", "lock", e.wt(0))

	res, err := e.finish(false)

	if err == nil {
		t.Fatal("err = nil, want the failed worktree removal")
	}
	if !strings.Contains(err.Error(), "api") {
		t.Errorf("err = %q, want it to name api", err)
	}
	assertCleanedUp(t, e, e.ws.Repos[1], true)
	assertNote(t, res, keptNote("web", 1))
	if _, err := os.Lstat(e.wt(0)); err != nil {
		t.Errorf("api worktree: %v, want it intact", err)
	}
	assertBranch(t, api.Path, true)
	assertTaskKept(t, e)

	runGit(t, api.Path, "worktree", "unlock", e.wt(0))
	if _, err := e.finish(false); err != nil {
		t.Fatalf("retry: %v", err)
	}

	assertCleanedUp(t, e, api, false)
	assertCleanedUp(t, e, e.ws.Repos[1], true)
	assertTaskDirGone(t, e)
	assertTaskGone(t, e)
}

func TestFinishIsolated_RetryAfterBranchDeletionFails(t *testing.T) {
	skipIfRoot(t)
	e := twoRepoEnv(t)
	api := e.ws.Repos[0]
	refs := filepath.Join(api.Path, ".git", "refs", "heads", "multiroot", "shop")
	lockDir(t, refs)

	_, err := e.finish(false)

	if err == nil {
		t.Fatal("err = nil, want the failed branch deletion")
	}
	if !strings.Contains(err.Error(), "api") {
		t.Errorf("err = %q, want it to name api", err)
	}
	assertGone(t, e.wt(0))
	assertOnlyMainWorktree(t, api.Path)
	assertCleanedUp(t, e, e.ws.Repos[1], false)
	assertTaskKept(t, e)

	unlockDir(t, refs)
	if _, err := e.finish(false); err != nil {
		t.Fatalf("retry: %v", err)
	}

	assertCleanedUp(t, e, api, false)
	assertTaskDirGone(t, e)
	assertTaskGone(t, e)
}

func TestFinishIsolated_SharedTaskLeavesGitAlone(t *testing.T) {
	repo := initRepo(t, "api")
	writeFile(t, filepath.Join(repo, "scratch.txt"), "x\n")
	refs := runGit(t, repo, "for-each-ref")
	f := finishHerdr(t, workspaceListJSON(t, "w1=shop"), nil)
	m, store := finishManager(t, f, statusTask("shop", "fix-auth", "w1", "w1:t2", "w1:p2"))
	m.WorktreeRoot = filepath.Join(t.TempDir(), "worktrees")
	before := loadState(t, store)

	res, err := m.Finish(context.Background(), "shop", "fix-auth", false)
	if err != nil {
		t.Fatal(err)
	}

	if len(res.Notes) != 0 {
		t.Errorf("notes = %q, want none", res.Notes)
	}
	assertTabClosed(t, f, "w1:t2")
	assertTaskRemoved(t, store, before, "shop", "fix-auth")
	if got := runGit(t, repo, "for-each-ref"); got != refs {
		t.Errorf("refs = %q, want %q", got, refs)
	}
	if _, err := os.Stat(filepath.Join(repo, "scratch.txt")); err != nil {
		t.Errorf("scratch.txt: %v", err)
	}
	assertGone(t, m.WorktreeRoot)
}

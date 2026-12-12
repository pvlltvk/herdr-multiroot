package gitx

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func gitInit(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return dir
}

func TestIsWorkTree(t *testing.T) {
	repo := gitInit(t)
	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		dir  string
		want bool
	}{
		{"repository root", repo, true},
		{"subdirectory of a repository", sub, true},
		{"plain directory", t.TempDir(), false},
		{"missing path", filepath.Join(t.TempDir(), "nope"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := IsWorkTree(context.Background(), tt.dir)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("IsWorkTree(%q) = %v, want %v", tt.dir, got, tt.want)
			}
		})
	}
}

func TestTopLevel(t *testing.T) {
	repo := gitInit(t)
	sub := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{repo, sub} {
		got, err := TopLevel(context.Background(), dir)
		if err != nil {
			t.Fatalf("TopLevel(%s): %v", dir, err)
		}
		if got != want {
			t.Errorf("TopLevel(%s) = %q, want %q", dir, got, want)
		}
	}
	for _, dir := range []string{t.TempDir(), filepath.Join(t.TempDir(), "nope")} {
		if got, err := TopLevel(context.Background(), dir); err == nil {
			t.Errorf("TopLevel(%s) = %q, want an error", dir, got)
		}
	}
}

// git runs a git command in dir with a fixed identity, failing the test on error.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func repoWithCommit(t *testing.T) string {
	t.Helper()
	repo := gitInit(t)
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "init")
	return repo
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolveCommit(t *testing.T) {
	ctx := context.Background()
	repo := repoWithCommit(t)
	head := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "tag", "v1")

	for _, ref := range []string{"HEAD", "v1"} {
		got, err := ResolveCommit(ctx, repo, ref)
		if err != nil || got != head {
			t.Errorf("ResolveCommit(%s) = %q, %v; want %s", ref, got, err, head)
		}
	}
	if _, err := ResolveCommit(ctx, repo, "nope"); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Errorf("unknown ref: err = %v, want an error naming it", err)
	}
	if _, err := ResolveCommit(ctx, gitInit(t), "HEAD"); err == nil {
		t.Error("HEAD of a repo without commits resolved")
	}
}

func TestWorktreeLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := repoWithCommit(t)
	base := git(t, repo, "rev-parse", "HEAD")
	wt := filepath.Join(t.TempDir(), "wt", "api")

	if ok, err := BranchExists(ctx, repo, "mr/t1"); err != nil || ok {
		t.Fatalf("BranchExists before add = %v, %v", ok, err)
	}
	if err := AddWorktree(ctx, repo, wt, "mr/t1", base); err != nil {
		t.Fatal(err)
	}
	if got := git(t, wt, "rev-parse", "HEAD"); got != base {
		t.Errorf("worktree HEAD = %s, want %s", got, base)
	}
	if branch, ok, err := WorktreeAt(ctx, repo, wt); err != nil || !ok || branch != "mr/t1" {
		t.Errorf("WorktreeAt = %q, %v, %v; want mr/t1, true", branch, ok, err)
	}
	if ok, err := BranchExists(ctx, repo, "mr/t1"); err != nil || !ok {
		t.Errorf("BranchExists after add = %v, %v", ok, err)
	}
	if got, err := CommonDir(ctx, wt); err != nil || got != filepath.Join(realPath(t, repo), ".git") {
		t.Errorf("CommonDir = %q, %v; want %s/.git", got, err, repo)
	}

	if n, err := CountCommits(ctx, repo, base, "mr/t1"); err != nil || n != 0 {
		t.Errorf("CountCommits before commits = %d, %v", n, err)
	}
	git(t, wt, "commit", "-q", "--allow-empty", "-m", "one")
	git(t, wt, "commit", "-q", "--allow-empty", "-m", "two")
	if n, err := CountCommits(ctx, repo, base, "mr/t1"); err != nil || n != 2 {
		t.Errorf("CountCommits after two commits = %d, %v", n, err)
	}
	git(t, repo, "tag", "mr/t1", base)
	if n, err := CountCommits(ctx, repo, base, "mr/t1"); err != nil || n != 2 {
		t.Errorf("CountCommits with a tag of the branch's name at base = %d, %v; want 2", n, err)
	}
	git(t, repo, "tag", "-d", "mr/t1")

	err := AddWorktree(ctx, repo, filepath.Join(t.TempDir(), "other"), "mr/t1", base)
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("second add of the branch: err = %v, want git's 'already exists'", err)
	}

	// A plain `git worktree remove` refuses untracked files; RemoveWorktree must not.
	write(t, filepath.Join(wt, "new.txt"), "x")
	if err := RemoveWorktree(ctx, repo, wt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree dir still there: %v", err)
	}
	if _, ok, err := WorktreeAt(ctx, repo, wt); err != nil || ok {
		t.Errorf("WorktreeAt after remove = %v, %v", ok, err)
	}
	if err := DeleteBranch(ctx, repo, "mr/t1"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := BranchExists(ctx, repo, "mr/t1"); ok {
		t.Error("branch still exists after DeleteBranch")
	}
}

// git 2.56 runs post-checkout after creating the worktree and the branch, and
// a failing hook fails the add but leaves both behind; rollback relies on
// finding them.
func TestAddWorktreeFailingHookLeavesWorktree(t *testing.T) {
	ctx := context.Background()
	repo := repoWithCommit(t)
	write(t, filepath.Join(repo, ".git", "hooks", "post-checkout"), "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(filepath.Join(repo, ".git", "hooks", "post-checkout"), 0o755); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(t.TempDir(), "api")

	if err := AddWorktree(ctx, repo, wt, "mr/t1", "HEAD"); err == nil {
		t.Fatal("add with a failing post-checkout hook succeeded")
	}
	if branch, ok, err := WorktreeAt(ctx, repo, wt); err != nil || !ok || branch != "mr/t1" {
		t.Errorf("WorktreeAt after the failed add = %q, %v, %v; want mr/t1, true", branch, ok, err)
	}
	if ok, _ := BranchExists(ctx, repo, "mr/t1"); !ok {
		t.Error("branch missing after the failed add")
	}
}

func TestPruneWorktrees(t *testing.T) {
	ctx := context.Background()
	repo := repoWithCommit(t)
	wt := filepath.Join(t.TempDir(), "api")
	if err := AddWorktree(ctx, repo, wt, "mr/t1", "HEAD"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	if err := PruneWorktrees(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := WorktreeAt(ctx, repo, wt); err != nil || ok {
		t.Errorf("WorktreeAt after prune = %v, %v; want not registered", ok, err)
	}
}

func TestStatusChanges(t *testing.T) {
	ctx := context.Background()
	repo := gitInit(t)
	write(t, filepath.Join(repo, "tracked.txt"), "a")
	write(t, filepath.Join(repo, "old.txt"), "old")
	write(t, filepath.Join(repo, ".gitignore"), ".env\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "init")

	if got, err := StatusChanges(ctx, repo); err != nil || len(got.Tracked)+len(got.Untracked) != 0 {
		t.Fatalf("clean repo: %+v, %v", got, err)
	}

	write(t, filepath.Join(repo, "tracked.txt"), "b")
	git(t, repo, "mv", "old.txt", "new.txt")
	write(t, filepath.Join(repo, ".env"), "secret")
	write(t, filepath.Join(repo, "dir", "one.txt"), "1")
	write(t, filepath.Join(repo, "dir", "two.txt"), "2")
	odd := "a \"b\"\nc.txt"
	write(t, filepath.Join(repo, odd), "odd")

	got, err := StatusChanges(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	wantTracked := []string{"new.txt", "tracked.txt"}
	wantUntracked := []string{odd, "dir/one.txt", "dir/two.txt"}
	slices.Sort(got.Tracked)
	slices.Sort(got.Untracked)
	if !slices.Equal(got.Tracked, wantTracked) || !slices.Equal(got.Untracked, wantUntracked) {
		t.Errorf("StatusChanges = %+v, want tracked %q untracked %q", got, wantTracked, wantUntracked)
	}
}

func TestStatusChangesLeavesTheIndexAlone(t *testing.T) {
	repo := repoIgnoringEnv(t)
	index := filepath.Join(repo, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(repo, "tracked.txt"), later, later); err != nil {
		t.Fatal(err)
	}

	if _, err := StatusChanges(context.Background(), repo); err != nil {
		t.Fatal(err)
	}

	after, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("StatusChanges rewrote the index")
	}
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func repoIgnoringEnv(t *testing.T) string {
	t.Helper()
	repo := repoWithCommit(t)
	write(t, filepath.Join(repo, ".gitignore"), ".env\n*.log\n")
	write(t, filepath.Join(repo, "tracked.txt"), "committed\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "files")
	return repo
}

func TestUntrackedFiles(t *testing.T) {
	repo := repoIgnoringEnv(t)
	write(t, filepath.Join(repo, ".env"), "x")
	write(t, filepath.Join(repo, "config", "a.json"), "{}")
	write(t, filepath.Join(repo, "other.txt"), "x")

	got, err := UntrackedFiles(context.Background(), repo, []string{".env", "config", "missing", "*", "tracked.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".env", "config/a.json"}; !slices.Equal(got, want) {
		t.Errorf("UntrackedFiles = %q, want %q (ignored included, patterns taken literally)", got, want)
	}
}

func TestIgnoredFiles(t *testing.T) {
	repo := repoIgnoringEnv(t)
	write(t, filepath.Join(repo, ".env"), "x")
	write(t, filepath.Join(repo, "a", "b.log"), "x")
	write(t, filepath.Join(repo, "other.txt"), "x")

	got, err := IgnoredFiles(context.Background(), repo)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".env", "a/b.log"}; !slices.Equal(got, want) {
		t.Errorf("IgnoredFiles = %q, want %q (each file, untracked ones left out)", got, want)
	}
}

func TestUnbranchedCommits(t *testing.T) {
	ctx := context.Background()
	repo := repoWithCommit(t)
	if n, err := UnbranchedCommits(ctx, repo); err != nil || n != 0 {
		t.Errorf("on a branch: %d, %v; want 0", n, err)
	}
	git(t, repo, "checkout", "-q", "--detach")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "detached")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "detached 2")
	if n, err := UnbranchedCommits(ctx, repo); err != nil || n != 2 {
		t.Errorf("two commits on a detached HEAD: %d, %v; want 2", n, err)
	}
}

func TestSnapshot(t *testing.T) {
	ctx := context.Background()
	repo := repoIgnoringEnv(t)
	head := git(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(repo, "tracked.txt"), "edited\n")
	write(t, filepath.Join(repo, "new.txt"), "new\n")
	write(t, filepath.Join(repo, ".env"), "SECRET=2\n")
	write(t, filepath.Join(repo, "build.log"), "noise\n")
	status := git(t, repo, "status", "--porcelain")

	sha, err := Snapshot(ctx, repo, []string{".env"}, "backup")
	if err != nil {
		t.Fatal(err)
	}

	if got := git(t, repo, "rev-parse", sha+"^"); got != head {
		t.Errorf("snapshot parent = %s, want HEAD %s", got, head)
	}
	for path, want := range map[string]string{"tracked.txt": "edited", "new.txt": "new", ".env": "SECRET=2"} {
		if got := git(t, repo, "show", sha+":"+path); got != want {
			t.Errorf("%s in snapshot = %q, want %q", path, got, want)
		}
	}
	if files := git(t, repo, "ls-tree", "-r", "--name-only", sha); strings.Contains(files, "build.log") {
		t.Errorf("snapshot has an ignored file that was not asked for: %q", files)
	}
	if got := git(t, repo, "status", "--porcelain"); got != status {
		t.Errorf("status after snapshot = %q, want it unchanged %q", got, status)
	}
	if got := git(t, repo, "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD moved to %s", got)
	}
}

func TestDeleteBranchAt(t *testing.T) {
	ctx := context.Background()
	repo := repoWithCommit(t)
	base := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "branch", "mr/t1")
	git(t, repo, "config", "branch.mr/t1.remote", "origin")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "other")
	other := git(t, repo, "rev-parse", "HEAD")

	if err := DeleteBranchAt(ctx, repo, "mr/t1", other); err == nil {
		t.Error("deleted a branch that is not at the expected commit")
	}
	if ok, _ := BranchExists(ctx, repo, "mr/t1"); !ok {
		t.Fatal("branch gone after a refused delete")
	}
	if err := DeleteBranchAt(ctx, repo, "mr/t1", base); err != nil {
		t.Fatal(err)
	}
	if ok, _ := BranchExists(ctx, repo, "mr/t1"); ok {
		t.Error("branch still there")
	}
	if out, err := exec.Command("git", "-C", repo, "config", "--get-regexp", `^branch\.mr/t1\.`).Output(); err == nil {
		t.Errorf("branch config left behind: %s", out)
	}
}

func TestHeadName(t *testing.T) {
	ctx := context.Background()

	unborn := gitInit(t)
	git(t, unborn, "symbolic-ref", "HEAD", "refs/heads/trunk")
	if got, err := HeadName(ctx, unborn); err != nil || got != "trunk" {
		t.Errorf("unborn branch: %q, %v; want trunk", got, err)
	}

	repo := repoWithCommit(t)
	git(t, repo, "checkout", "-q", "-b", "feat/login")
	if got, err := HeadName(ctx, repo); err != nil || got != "feat/login" {
		t.Errorf("on a branch: %q, %v; want feat/login", got, err)
	}

	git(t, repo, "tag", "feat/login")
	if got, err := HeadName(ctx, repo); err != nil || got != "feat/login" {
		t.Errorf("branch with a tag of the same name: %q, %v; want feat/login", got, err)
	}

	git(t, repo, "checkout", "-q", "--detach")
	short := git(t, repo, "rev-parse", "--short", "HEAD")
	if got, err := HeadName(ctx, repo); err != nil || got != short {
		t.Errorf("detached: %q, %v; want %q", got, err, short)
	}

	if _, err := HeadName(ctx, t.TempDir()); err == nil {
		t.Error("not a repository: want an error")
	}
}

func TestGit_IgnoresInheritedRepositoryLocation(t *testing.T) {
	ctx := context.Background()
	other := gitInit(t)
	git(t, other, "commit", "-q", "--allow-empty", "-m", "init")
	git(t, other, "checkout", "-q", "-b", "other-branch")
	repo := gitInit(t)
	write(t, filepath.Join(repo, "f.txt"), "f")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "init")
	git(t, repo, "checkout", "-q", "-b", "repo-branch")
	plain := t.TempDir()

	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_COMMON_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(other, ".git", "objects"))
	t.Setenv("GIT_ALTERNATE_OBJECT_DIRECTORIES", filepath.Join(other, ".git", "objects"))
	t.Setenv("GIT_NAMESPACE", "ns")

	if got, err := IsWorkTree(ctx, plain); err != nil || got {
		t.Errorf("IsWorkTree(plain dir) = %v, %v; want false, nil", got, err)
	}
	if got, err := IsWorkTree(ctx, repo); err != nil || !got {
		t.Errorf("IsWorkTree(repo) = %v, %v; want true, nil", got, err)
	}
	if got, err := TopLevel(ctx, repo); err != nil || got != realPath(t, repo) {
		t.Errorf("TopLevel(repo) = %q, %v; want %q", got, err, realPath(t, repo))
	}
	if got, err := HeadName(ctx, repo); err != nil || got != "repo-branch" {
		t.Errorf("HeadName(repo) = %q, %v; want repo-branch", got, err)
	}
	if got, err := CommonDir(ctx, repo); err != nil || got != filepath.Join(realPath(t, repo), ".git") {
		t.Errorf("CommonDir(repo) = %q, %v; want the repo's own .git", got, err)
	}
	if got, err := StatusChanges(ctx, repo); err != nil || len(got.Tracked)+len(got.Untracked) != 0 {
		t.Errorf("StatusChanges(clean repo) = %+v, %v; want no changes", got, err)
	}
}

func TestRefs(t *testing.T) {
	ctx := context.Background()
	repo := repoWithCommit(t)
	head := git(t, repo, "rev-parse", "HEAD")
	git(t, repo, "update-ref", "refs/multiroot-backup/shop/t1/20261101T120000Z", head)
	git(t, repo, "update-ref", "refs/multiroot-backup/shop/t2/20261102T120000Z", head)
	git(t, repo, "update-ref", "refs/other/x", head)

	got, err := Refs(ctx, repo, "refs/multiroot-backup/")
	if err != nil {
		t.Fatal(err)
	}

	want := []Ref{
		{Name: "refs/multiroot-backup/shop/t1/20261101T120000Z", Subject: "init"},
		{Name: "refs/multiroot-backup/shop/t2/20261102T120000Z", Subject: "init"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Refs = %+v, want %+v", got, want)
	}
	if got, err := Refs(ctx, repo, "refs/nothing/"); err != nil || len(got) != 0 {
		t.Errorf("Refs(refs/nothing/) = %+v, %v; want none", got, err)
	}
}

func TestChangedFiles(t *testing.T) {
	ctx := context.Background()
	repo := repoWithCommit(t)
	write(t, filepath.Join(repo, "a.txt"), "a\n")
	write(t, filepath.Join(repo, "dir", "b.txt"), "b\n")
	sha, err := Snapshot(ctx, repo, nil, "backup")
	if err != nil {
		t.Fatal(err)
	}

	if got, err := ChangedFiles(ctx, repo, "HEAD", sha); err != nil || got != 2 {
		t.Errorf("ChangedFiles(HEAD, snapshot) = %d, %v; want 2", got, err)
	}
	if got, err := ChangedFiles(ctx, repo, "HEAD", "HEAD"); err != nil || got != 0 {
		t.Errorf("ChangedFiles(HEAD, HEAD) = %d, %v; want 0", got, err)
	}
	if _, err := ChangedFiles(ctx, repo, "HEAD", "no-such-ref"); err == nil {
		t.Error("ChangedFiles with an unknown ref succeeded")
	}
}

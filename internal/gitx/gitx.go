// Package gitx runs the git CLI.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// IsWorkTree reports whether dir exists and is inside a git work tree.
func IsWorkTree(ctx context.Context, dir string) (bool, error) {
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	out, err := plain(ctx, "-C", dir, "rev-parse", "--is-inside-work-tree").Output()
	if err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); ok {
			return false, nil
		}
		return false, err
	}
	return strings.TrimSpace(string(out)) == "true", nil
}

// TopLevel returns the root of the git work tree that contains dir.
func TopLevel(ctx context.Context, dir string) (string, error) {
	out, err := plain(ctx, "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		if _, ok := errors.AsType[*exec.ExitError](err); ok {
			return "", fmt.Errorf("%s is not in a git repository", dir)
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// waitDelay bounds the wait for a killed git's output pipes, which a child
// such as a hook's sleep can hold open long after git is gone.
const waitDelay = 500 * time.Millisecond

// command runs git without optional locks: git status would otherwise lock and
// rewrite the index, failing an agent's git commit in the same repo meanwhile.
func command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := plain(ctx, append([]string{"--no-optional-locks", "-C", dir}, args...)...)
	cmd.WaitDelay = waitDelay
	return cmd
}

// repoLocation are the variables that point git at another repository than
// the one -C names; a task's tab can carry them from the workspace env.
var repoLocation = []string{
	"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR",
	"GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE",
}

// plain is git with args, in multiroot's environment without repoLocation.
func plain(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(repoLocation, k)
	})
	return cmd
}

// output runs git in dir and returns its stdout. A failure names the
// command and carries git's stderr.
func output(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return outputEnv(ctx, dir, nil, args...)
}

// outputEnv is output with env added to git's environment.
func outputEnv(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := command(ctx, dir, args...)
	if env != nil {
		cmd.Env = append(cmd.Env, env...)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
		}
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

func run(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := output(ctx, dir, args...)
	return strings.TrimSpace(string(out)), err
}

// ResolveCommit returns the full hash of the commit ref names in dir.
func ResolveCommit(ctx context.Context, dir, ref string) (string, error) {
	sha, err := run(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil || sha == "" {
		return "", fmt.Errorf("%s does not name a commit in %s", ref, dir)
	}
	return sha, nil
}

// BranchExists reports whether the local branch exists in dir.
func BranchExists(ctx context.Context, dir, branch string) (bool, error) {
	err := command(ctx, dir, "show-ref", "--verify", "--quiet", "refs/heads/"+branch).Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("git show-ref refs/heads/%s in %s: %w", branch, dir, err)
	}
	return true, nil
}

// AddWorktree creates a worktree of repo at path on a new branch starting at
// base.
func AddWorktree(ctx context.Context, repo, path, branch, base string) error {
	_, err := run(ctx, repo, "worktree", "add", "--quiet", "-b", branch, path, base)
	return err
}

// WorktreeAt reports whether repo has a worktree registered at path, and its
// branch. A registered worktree whose directory is gone still counts.
func WorktreeAt(ctx context.Context, repo, path string) (branch string, ok bool, err error) {
	out, err := output(ctx, repo, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", false, err
	}
	want := resolvePath(path)
	found := false
	for field := range strings.SplitSeq(string(out), "\x00") {
		switch {
		case strings.HasPrefix(field, "worktree "):
			if found {
				return branch, true, nil
			}
			found = resolvePath(strings.TrimPrefix(field, "worktree ")) == want
		case found && strings.HasPrefix(field, "branch "):
			branch = strings.TrimPrefix(field, "branch refs/heads/")
		}
	}
	return branch, found, nil
}

// resolvePath resolves symlinks in the longest existing prefix of p, so a
// path compares equal to git's real path even after its directory is gone.
func resolvePath(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(resolvePath(parent), filepath.Base(p))
}

// RemoveWorktree removes the worktree at path, discarding untracked and
// modified files; callers check for changes first.
func RemoveWorktree(ctx context.Context, repo, path string) error {
	_, err := run(ctx, repo, "worktree", "remove", "--force", path)
	return err
}

// PruneWorktrees forgets worktrees of repo whose directories are gone.
func PruneWorktrees(ctx context.Context, repo string) error {
	_, err := run(ctx, repo, "worktree", "prune")
	return err
}

// DeleteBranch deletes the local branch whether or not it is merged.
func DeleteBranch(ctx context.Context, repo, branch string) error {
	_, err := run(ctx, repo, "branch", "-D", branch)
	return err
}

// DeleteBranchAt deletes the local branch only if it still points at sha,
// in one step, so a commit made meanwhile is never lost.
func DeleteBranchAt(ctx context.Context, repo, branch, sha string) error {
	if _, err := run(ctx, repo, "update-ref", "-d", "refs/heads/"+branch, sha); err != nil {
		return err
	}
	// Unlike branch -D, update-ref leaves the branch's settings; most
	// branches have none, so git failing to find the section is expected.
	_, _ = run(ctx, repo, "config", "--remove-section", "branch."+branch)
	return nil
}

// SetRef points ref at sha.
func SetRef(ctx context.Context, repo, ref, sha string) error {
	_, err := run(ctx, repo, "update-ref", ref, sha)
	return err
}

// IgnoredFiles lists the files in dir that git ignores, one path per file.
func IgnoredFiles(ctx context.Context, dir string) ([]string, error) {
	out, err := output(ctx, dir, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	return splitNUL(out), nil
}

func splitNUL(out []byte) []string {
	var files []string
	for f := range strings.SplitSeq(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	return files
}

// UntrackedFiles lists the untracked files under paths in dir, ignored
// ones included. Paths are taken literally, not as patterns.
func UntrackedFiles(ctx context.Context, dir string, paths []string) ([]string, error) {
	args := make([]string, 0, 4+len(paths))
	args = append(args, "ls-files", "-z", "--others", "--")
	for _, p := range paths {
		args = append(args, ":(literal)"+p)
	}
	out, err := output(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	return splitNUL(out), nil
}

// UnbranchedCommits counts the commits reachable from dir's HEAD but from no
// branch, tag or remote-tracking branch, as after commits on a detached HEAD.
func UnbranchedCommits(ctx context.Context, dir string) (int, error) {
	out, err := run(ctx, dir, "rev-list", "--count", "HEAD", "--not", "--branches", "--tags", "--remotes")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// Snapshot commits the work tree of dir on top of its HEAD and returns the
// commit: tracked changes, untracked files, and the ignored files named in
// ignored. The index, HEAD and the files are left as they are.
func Snapshot(ctx context.Context, dir string, ignored []string, message string) (string, error) {
	tmp, err := os.MkdirTemp("", "multiroot-snapshot-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	env := []string{
		"GIT_INDEX_FILE=" + filepath.Join(tmp, "index"),
		"GIT_AUTHOR_NAME=multiroot", "GIT_AUTHOR_EMAIL=multiroot@localhost",
		"GIT_COMMITTER_NAME=multiroot", "GIT_COMMITTER_EMAIL=multiroot@localhost",
	}
	steps := [][]string{{"read-tree", "HEAD"}, {"add", "--all"}}
	if len(ignored) > 0 {
		add := []string{"add", "--force", "--"}
		for _, p := range ignored {
			add = append(add, ":(literal)"+p)
		}
		steps = append(steps, add)
	}
	for _, args := range steps {
		if _, err := outputEnv(ctx, dir, env, args...); err != nil {
			return "", err
		}
	}
	tree, err := outputEnv(ctx, dir, env, "write-tree")
	if err != nil {
		return "", err
	}
	sha, err := outputEnv(ctx, dir, env, "commit-tree", "--no-gpg-sign", strings.TrimSpace(string(tree)), "-p", "HEAD", "-m", message)
	return strings.TrimSpace(string(sha)), err
}

// Changes are the uncommitted changes of a work tree, one path per file.
type Changes struct {
	Tracked   []string
	Untracked []string
}

// StatusChanges lists the uncommitted changes in dir; ignored files are not
// included.
func StatusChanges(ctx context.Context, dir string) (Changes, error) {
	out, err := output(ctx, dir, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return Changes{}, err
	}
	var c Changes
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		entry := fields[i]
		if len(entry) < 4 {
			continue
		}
		code, path := entry[:2], entry[3:]
		if code == "??" {
			c.Untracked = append(c.Untracked, path)
			continue
		}
		c.Tracked = append(c.Tracked, path)
		// A rename or copy is followed by its source path.
		if strings.ContainsAny(code, "RC") {
			i++
		}
	}
	return c, nil
}

// HeadName returns the branch checked out in dir, also when it has no commits
// yet, or the short commit id of a detached HEAD.
func HeadName(ctx context.Context, dir string) (string, error) {
	// Not --short: it qualifies a branch as heads/<name> when a tag shares the name.
	if ref, err := run(ctx, dir, "symbolic-ref", "--quiet", "HEAD"); err == nil {
		return strings.TrimPrefix(ref, "refs/heads/"), nil
	}
	return run(ctx, dir, "rev-parse", "--short", "HEAD")
}

// CountCommits counts the commits on branch that are not reachable from base.
func CountCommits(ctx context.Context, dir, base, branch string) (int, error) {
	out, err := run(ctx, dir, "rev-list", "--count", base+"..refs/heads/"+branch)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(out)
}

// CommonDir returns the git directory shared by all worktrees of dir's
// repository. Git commands for the repository work there even when it has no
// main work tree, as with a bare repository.
func CommonDir(ctx context.Context, dir string) (string, error) {
	return run(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
}

// Ref is a ref with the subject line of the commit it points at.
type Ref struct {
	Name    string
	Subject string
}

// Refs lists the refs in dir whose names start with prefix, sorted by name.
func Refs(ctx context.Context, dir, prefix string) ([]Ref, error) {
	out, err := output(ctx, dir, "for-each-ref", "--format=%(refname)%09%(subject)", "--", prefix)
	if err != nil {
		return nil, err
	}
	var refs []Ref
	for line := range strings.Lines(string(out)) {
		name, subject, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		refs = append(refs, Ref{Name: name, Subject: subject})
	}
	return refs, nil
}

// ChangedFiles counts the files that differ between the commits from and to.
func ChangedFiles(ctx context.Context, dir, from, to string) (int, error) {
	out, err := output(ctx, dir, "diff-tree", "-r", "-z", "--no-commit-id", "--name-only", from, to, "--")
	if err != nil {
		return 0, err
	}
	return len(splitNUL(out)), nil
}

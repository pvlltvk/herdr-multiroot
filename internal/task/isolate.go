package task

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/pvlltvk/herdr-multiroot/internal/gitx"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// taskBranch is the branch every repo of an isolated task works on.
func taskBranch(ws, task string) string {
	return "multiroot/" + ws + "/" + task
}

// worktree is one repo's checkout for an isolated task.
type worktree struct {
	name string // the repo's DirName
	repo string // the source checkout
	path string
	base string // commit the branch starts at
	copy []string
}

func (m *Manager) taskDir(ws, task string) string {
	return filepath.Join(m.WorktreeRoot, ws, task)
}

// planWorktrees checks, without creating anything, that every repo can get
// a worktree for the task: a work tree with a commit to start from, no task
// branch yet and a free worktree path.
func (m *Manager) planWorktrees(ctx context.Context, w workspace.Workspace, task, base string) ([]worktree, error) {
	if m.WorktreeRoot == "" {
		return nil, errors.New("isolated tasks need a worktree directory")
	}
	branch := taskBranch(w.Name, task)
	wts := make([]worktree, 0, len(w.Repos))
	for _, r := range w.Repos {
		name := r.DirName()
		dir, err := r.Dir()
		if err != nil {
			return nil, err
		}
		ok, err := gitx.IsWorkTree(ctx, dir)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if !ok {
			return nil, fmt.Errorf("%s: %s is not a git repository", name, dir)
		}
		sha, err := gitx.ResolveCommit(ctx, dir, cmp.Or(base, "HEAD"))
		if err != nil {
			if base == "" {
				return nil, fmt.Errorf("%s: %s has no commits to branch from", name, dir)
			}
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		exists, err := gitx.BranchExists(ctx, dir, branch)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if exists {
			return nil, fmt.Errorf("%s: branch %s already exists; delete it or use another task name", name, branch)
		}
		path := filepath.Join(m.taskDir(w.Name, task), name)
		if _, err := os.Lstat(path); err == nil {
			return nil, fmt.Errorf("%s: %s already exists; remove it or use another task name", name, path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		wts = append(wts, worktree{name: name, repo: dir, path: path, base: sha, copy: r.Copy})
	}
	return wts, nil
}

// createWorktrees creates the planned worktrees and copies each repo's copy
// entries into them. On failure it removes what it created.
func (m *Manager) createWorktrees(ctx context.Context, wts []worktree, ws, task string) error {
	branch := taskBranch(ws, task)
	for i, wt := range wts {
		err := gitx.AddWorktree(ctx, wt.repo, wt.path, branch, wt.base)
		if err == nil {
			err = copyEntries(wt)
		}
		if err != nil {
			err = fmt.Errorf("%s: %w", wt.name, err)
			return errors.Join(err, m.removeCreated(ctx, wts[:i+1], ws, task))
		}
	}
	return nil
}

// removeCreated undoes createWorktrees for a failed start. It runs even when
// ctx has ended. A repo counts as created when git registered a worktree on
// the task branch at its path; git can fail after creating both (in a hook),
// and a branch without that worktree belongs to someone else.
func (m *Manager) removeCreated(ctx context.Context, wts []worktree, ws, task string) error {
	ctx = context.WithoutCancel(ctx)
	branch := taskBranch(ws, task)
	var errs []error
	for _, wt := range wts {
		got, registered, err := gitx.WorktreeAt(ctx, wt.repo, wt.path)
		if err != nil {
			errs = append(errs, fmt.Errorf("roll back %s: %w", wt.name, err))
			continue
		}
		if registered && got == branch {
			if err := gitx.RemoveWorktree(ctx, wt.repo, wt.path); err != nil {
				errs = append(errs, fmt.Errorf("roll back %s: %w", wt.name, err))
				continue
			}
			if err := gitx.DeleteBranch(ctx, wt.repo, branch); err != nil {
				errs = append(errs, fmt.Errorf("roll back %s: %w", wt.name, err))
			}
			continue
		}
		// The path was free before this start, so whatever is there now is
		// left over from an add that died before git registered it.
		if err := os.RemoveAll(wt.path); err != nil {
			errs = append(errs, fmt.Errorf("roll back %s: %w", wt.name, err))
		}
	}
	m.removeEmptyDirs(ws, task)
	return errors.Join(errs...)
}

// removeEmptyDirs removes the task's and the workspace's directories under
// the worktree root once they are empty.
func (m *Manager) removeEmptyDirs(ws, task string) {
	_ = os.Remove(m.taskDir(ws, task))
	_ = os.Remove(filepath.Join(m.WorktreeRoot, ws))
}

// copyEntries copies the repo's copy entries that exist in the source
// checkout into the worktree, replacing tracked files there.
func copyEntries(wt worktree) error {
	for _, c := range wt.copy {
		src := filepath.Join(wt.repo, c)
		if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := copyTree(src, filepath.Join(wt.path, c)); err != nil {
			return fmt.Errorf("copy %s: %w", c, err)
		}
	}
	return nil
}

// copyTree copies a file, symlink or directory tree, keeping file modes and
// symlink targets.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm())
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if err := os.RemoveAll(target); err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			return copyFile(path, target, info.Mode().Perm())
		}
		return fmt.Errorf("%s is not a file, directory or symlink", path)
	})
}

func copyFile(src, dst string, perm fs.FileMode) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	// OpenFile applies the umask and keeps an existing file's mode.
	return out.Chmod(perm)
}

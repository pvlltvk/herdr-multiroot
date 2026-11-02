package task

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/pvlltvk/herdr-multiroot/internal/gitx"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// maxListed caps the uncommitted files listed per repo when finish refuses.
const maxListed = 10

// taskWorktree is one worktree of an isolated task as finish finds it.
type taskWorktree struct {
	name    string // the repo's DirName
	path    string
	repo    string // the source checkout; empty when it cannot be found
	exists  bool
	changed []string // uncommitted files, unchanged copied files left out
}

// inspectWorktrees finds each worktree's repo and uncommitted changes
// without changing anything. It works from the task's state, so a repo
// dropped from the workspace file is still found through its worktree.
func (m *Manager) inspectWorktrees(ctx context.Context, t Task) ([]taskWorktree, []string, error) {
	repos := map[string]workspace.Repo{}
	if w, err := m.Workspaces.Get(t.Workspace); err == nil {
		for _, r := range w.Repos {
			repos[r.DirName()] = r
		}
	}
	var notes []string
	wts := make([]taskWorktree, 0, len(t.Dirs))
	for _, dir := range t.Dirs {
		wt := taskWorktree{name: filepath.Base(dir), path: dir}
		r, known := repos[wt.name]
		_, err := os.Lstat(dir)
		switch {
		case err == nil:
			wt.exists = true
			if wt.repo, err = gitx.MainRepo(ctx, dir); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", wt.name, err)
			}
			if wt.changed, err = changedFiles(ctx, wt, r.Copy); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", wt.name, err)
			}
		case !errors.Is(err, fs.ErrNotExist):
			return nil, nil, fmt.Errorf("%s: %w", wt.name, err)
		case known:
			if wt.repo, err = r.Dir(); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", wt.name, err)
			}
		default:
			notes = append(notes, fmt.Sprintf("could not find the repo of %s; delete branch %s there by hand if it is not needed", wt.name, t.Branch))
		}
		wts = append(wts, wt)
	}
	return wts, notes, nil
}

// changedFiles lists the worktree's uncommitted files. Files multiroot
// copied in at start count only once they differ from the source checkout.
func changedFiles(ctx context.Context, wt taskWorktree, copied []string) ([]string, error) {
	changes, err := gitx.StatusChanges(ctx, wt.path)
	if err != nil {
		return nil, err
	}
	files := changes.Tracked
	for _, p := range changes.Untracked {
		if underCopyEntry(p, copied) && sameFile(filepath.Join(wt.repo, p), filepath.Join(wt.path, p)) {
			continue
		}
		files = append(files, p)
	}
	return files, nil
}

// sameFile reports whether two paths are both symlinks to the same target
// or both regular files with the same content.
func sameFile(a, b string) bool {
	ia, errA := os.Lstat(a)
	ib, errB := os.Lstat(b)
	if errA != nil || errB != nil || ia.Mode().Type() != ib.Mode().Type() {
		return false
	}
	switch {
	case ia.Mode()&fs.ModeSymlink != 0:
		ta, errA := os.Readlink(a)
		tb, errB := os.Readlink(b)
		return errA == nil && errB == nil && ta == tb
	case ia.Mode().IsRegular():
		if ia.Size() != ib.Size() {
			return false
		}
		ca, errA := os.ReadFile(a)
		cb, errB := os.ReadFile(b)
		return errA == nil && errB == nil && bytes.Equal(ca, cb)
	}
	return false
}

// uncommittedError lists the uncommitted files per repo, or returns nil
// when every worktree is clean.
func uncommittedError(wts []taskWorktree) error {
	var b strings.Builder
	for _, wt := range wts {
		if len(wt.changed) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n%s:", wt.name)
		for i, f := range wt.changed {
			if i == maxListed {
				fmt.Fprintf(&b, "\n  … and %d more", len(wt.changed)-maxListed)
				break
			}
			fmt.Fprintf(&b, "\n  %s", displayName(f))
		}
	}
	if b.Len() == 0 {
		return nil
	}
	return fmt.Errorf("uncommitted changes in the task's worktrees; commit them, or finish with --force to discard them:%s", b.String())
}

func displayName(path string) string {
	if strings.ContainsFunc(path, unicode.IsControl) {
		return strconv.Quote(path)
	}
	return path
}

// removeWorktrees removes the task's worktrees and the branches that have
// no commits beyond their base. Every repo is tried; the errors of all of
// them are returned together.
func (m *Manager) removeWorktrees(ctx context.Context, t Task, wts []taskWorktree) ([]string, error) {
	var notes []string
	var errs []error
	for _, wt := range wts {
		if wt.repo == "" {
			continue
		}
		var err error
		if wt.exists {
			err = gitx.RemoveWorktree(ctx, wt.repo, wt.path)
		} else {
			err = gitx.PruneWorktrees(ctx, wt.repo)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", wt.name, err))
			continue
		}
		note, err := settleBranch(ctx, t, wt)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", wt.name, err))
		}
		if note != "" {
			notes = append(notes, note)
		}
	}
	removeTaskDirs(t)
	return notes, errors.Join(errs...)
}

// settleBranch deletes the task branch in the worktree's repo when it has no
// commits beyond the task's base there, and otherwise says it was kept.
func settleBranch(ctx context.Context, t Task, wt taskWorktree) (string, error) {
	exists, err := gitx.BranchExists(ctx, wt.repo, t.Branch)
	if err != nil || !exists {
		return "", err
	}
	base, ok := t.Base[wt.name]
	if !ok {
		return fmt.Sprintf("kept branch %s in %s (its base is unknown)", t.Branch, wt.name), nil
	}
	n, err := gitx.CountCommits(ctx, wt.repo, base, t.Branch)
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", gitx.DeleteBranch(ctx, wt.repo, t.Branch)
	}
	noun := "commits"
	if n == 1 {
		noun = "commit"
	}
	return fmt.Sprintf("kept branch %s in %s (%d %s)", t.Branch, wt.name, n, noun), nil
}

// removeTaskDirs removes the task's directory and its workspace's directory
// in the worktree root when they are empty.
func removeTaskDirs(t Task) {
	if len(t.Dirs) == 0 {
		return
	}
	taskDir := filepath.Dir(t.Dirs[0])
	_ = os.Remove(taskDir)
	_ = os.Remove(filepath.Dir(taskDir))
}

package task

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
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
	git     string // where git runs for the repo; empty when it cannot be found
	exists  bool
	changed []string // uncommitted files, unchanged copied files left out
	copies  []string // the changed files under the repo's copy entries
	ignored []string // files git ignores outside the copy entries
	loose   int      // commits reachable from the worktree's HEAD only
	tip     string   // the task branch's commit; empty when there is no branch
	commits int      // the branch's commits beyond its base; -1 when the base is unknown
}

// inspectWorktrees finds each worktree's repo, uncommitted changes and
// branch without changing anything. It works from the task's state, so a
// repo dropped from the workspace file is still found through its worktree.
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
			if wt.git, err = gitx.CommonDir(ctx, dir); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", wt.name, err)
			}
			if wt.changed, wt.copies, wt.ignored, err = changedFiles(ctx, wt, r); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", wt.name, err)
			}
			if wt.loose, err = gitx.UnbranchedCommits(ctx, dir); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", wt.name, err)
			}
		case !errors.Is(err, fs.ErrNotExist):
			return nil, nil, fmt.Errorf("%s: %w", wt.name, err)
		case known && repoDirExists(r):
			if wt.git, err = r.Dir(); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", wt.name, err)
			}
		default:
			notes = append(notes, fmt.Sprintf("could not find the repo of %s; delete branch %s there by hand if it is not needed", wt.name, t.Branch))
		}
		if wt.git != "" {
			if err := inspectBranch(ctx, t, &wt); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", wt.name, err)
			}
		}
		wts = append(wts, wt)
	}
	return wts, notes, nil
}

// repoDirExists reports false only when the repo's directory is known to be
// gone; any other failure is left for the git commands to report.
func repoDirExists(r workspace.Repo) bool {
	dir, err := r.Dir()
	if err != nil {
		return true
	}
	_, err = os.Stat(dir)
	return !errors.Is(err, fs.ErrNotExist)
}

// inspectBranch records the task branch's commit and how many commits it
// has beyond the task's base. A base that no longer resolves counts as
// unknown, so the branch is kept rather than finish failing for good.
func inspectBranch(ctx context.Context, t Task, wt *taskWorktree) error {
	exists, err := gitx.BranchExists(ctx, wt.git, t.Branch)
	if err != nil || !exists {
		return err
	}
	if wt.tip, err = gitx.ResolveCommit(ctx, wt.git, "refs/heads/"+t.Branch); err != nil {
		return err
	}
	base, ok := t.Base[wt.name]
	if ok {
		_, err := gitx.ResolveCommit(ctx, wt.git, base)
		ok = err == nil
	}
	if !ok {
		wt.commits = -1
		return nil
	}
	wt.commits, err = gitx.CountCommits(ctx, wt.git, base, t.Branch)
	return err
}

// changedFiles lists the worktree's uncommitted files, and separately the
// ones under the repo's copy entries and the ignored ones outside them.
// Copied files count only once they differ from the repo's checkout; they
// are compared whether or not git ignores them, since git status does not
// show ignored files.
func changedFiles(ctx context.Context, wt taskWorktree, r workspace.Repo) (files, copies, ignored []string, err error) {
	changes, err := gitx.StatusChanges(ctx, wt.path)
	if err != nil {
		return nil, nil, nil, err
	}
	files = changes.Tracked
	for _, p := range changes.Untracked {
		if !underCopyEntry(p, r.Copy) {
			files = append(files, p)
		}
	}
	all, err := gitx.IgnoredFiles(ctx, wt.path)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, p := range all {
		if !underCopyEntry(p, r.Copy) {
			ignored = append(ignored, p)
		}
	}
	files = append(files, ignored...)
	if len(r.Copy) == 0 {
		return files, nil, ignored, nil
	}
	source, err := r.Dir()
	if err != nil {
		return nil, nil, nil, err
	}
	untracked, err := gitx.UntrackedFiles(ctx, wt.path, r.Copy)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, p := range untracked {
		if !sameFile(filepath.Join(source, p), filepath.Join(wt.path, p)) {
			copies = append(copies, p)
		}
	}
	return append(files, copies...), copies, ignored, nil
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

// uncommittedError lists the uncommitted files and loose commits per repo,
// or returns nil when no worktree has any.
func uncommittedError(wts []taskWorktree) error {
	var b strings.Builder
	var anyIgnored bool
	for _, wt := range wts {
		if len(wt.changed) == 0 && wt.loose == 0 {
			continue
		}
		anyIgnored = anyIgnored || len(wt.ignored) > 0
		fmt.Fprintf(&b, "\n%s:", wt.name)
		if wt.loose > 0 {
			fmt.Fprintf(&b, "\n  %s not on any branch", commitCount(wt.loose))
		}
		for i, f := range wt.changed {
			if i == maxListed {
				fmt.Fprintf(&b, "\n  … and %d more", len(wt.changed)-maxListed)
				break
			}
			fmt.Fprintf(&b, "\n  %s", displayName(f))
			if slices.Contains(wt.ignored, f) {
				b.WriteString(" (ignored)")
			}
		}
	}
	if b.Len() == 0 {
		return nil
	}
	if anyIgnored {
		return fmt.Errorf("%w; commit it on the task branch, or finish with --force, which saves it under %s first but deletes the ignored files without a backup (move them out of the worktree, or commit or copy them, to keep them):%s", ErrUncommitted, backupRefPrefix, b.String())
	}
	return fmt.Errorf("%w; commit it on the task branch, or finish with --force, which saves it under %s first:%s", ErrUncommitted, backupRefPrefix, b.String())
}

func pluralFiles(n int) string {
	if n == 1 {
		return "file"
	}
	return "files"
}

func commitCount(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return fmt.Sprintf("%d commits", n)
}

const (
	backupRefPrefix = "refs/multiroot-backup/"
	backupSubject   = "multiroot: work left in "
)

// backupWorktrees saves what a forced finish discards from each worktree,
// its uncommitted files and commits on no branch, as one commit under
// refs/multiroot-backup/<workspace>/<task>/<time>. Ignored files outside the
// copy entries are not saved: they are the likeliest to hold secrets.
func backupWorktrees(ctx context.Context, t Task, wts []taskWorktree, now time.Time) ([]string, error) {
	var notes []string
	ref := fmt.Sprintf("%s%s/%s/%s", backupRefPrefix, t.Workspace, t.Name, now.UTC().Format("20060102T150405Z"))
	for _, wt := range wts {
		saved := len(wt.changed) - len(wt.ignored)
		if !wt.exists || saved == 0 && wt.loose == 0 {
			continue
		}
		var sha string
		var err error
		if saved > 0 {
			sha, err = gitx.Snapshot(ctx, wt.path, wt.copies, backupSubject+t.Workspace+"/"+t.Name)
		} else {
			sha, err = gitx.ResolveCommit(ctx, wt.path, "HEAD")
		}
		if err == nil {
			err = gitx.SetRef(ctx, wt.path, ref, sha)
		}
		if err != nil {
			return notes, fmt.Errorf("%s: back up the worktree: %w", wt.name, err)
		}
		notes = append(notes, fmt.Sprintf("saved work from %s's worktree as %s", wt.name, ref))
	}
	return notes, nil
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
		if wt.git == "" {
			continue
		}
		var err error
		if wt.exists {
			err = gitx.RemoveWorktree(ctx, wt.git, wt.path)
		} else {
			err = gitx.PruneWorktrees(ctx, wt.git)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", wt.name, err))
			continue
		}
		if n := len(wt.ignored); wt.exists && n > 0 {
			notes = append(notes, fmt.Sprintf("deleted %d ignored %s in %s's worktree (not backed up)", n, pluralFiles(n), wt.name))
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

// settleBranch deletes the task branch when inspection found no commits
// beyond the task's base, and otherwise says it was kept. The delete only
// happens while the branch is still where inspection found it.
func settleBranch(ctx context.Context, t Task, wt taskWorktree) (string, error) {
	switch {
	case wt.tip == "":
		return "", nil
	case wt.commits < 0:
		return fmt.Sprintf("kept branch %s in %s (its base is unknown)", t.Branch, wt.name), nil
	case wt.commits > 0:
		return fmt.Sprintf("kept branch %s in %s (%s)", t.Branch, wt.name, commitCount(wt.commits)), nil
	}
	return "", gitx.DeleteBranchAt(ctx, wt.git, t.Branch, wt.tip)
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

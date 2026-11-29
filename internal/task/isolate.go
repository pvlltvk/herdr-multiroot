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
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/gitx"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// taskBranch is the branch every repo of an isolated task works on.
func taskBranch(ws, task string) string {
	return "multiroot/" + ws + "/" + task
}

// worktree is one repo's checkout for an isolated task.
type worktree struct {
	name  string // the repo's DirName
	repo  string // the source checkout
	path  string
	base  string // commit the branch starts at
	copy  []string
	setup []string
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
		for i, line := range r.Setup {
			if strings.ContainsRune(line, 0) {
				return nil, fmt.Errorf("%s: setup line %d has a NUL character, which a shell cannot run; remove it from the workspace file", name, i+1)
			}
		}
		path := filepath.Join(m.taskDir(w.Name, task), name)
		if _, err := os.Lstat(path); err == nil {
			return nil, fmt.Errorf("%s: %s already exists; remove it or use another task name", name, path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		wts = append(wts, worktree{name: name, repo: dir, path: path, base: sha, copy: r.Copy, setup: r.Setup})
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
// and a branch without that worktree belongs to someone else, as does a
// worktree of another branch at that path.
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
		if registered && got != branch {
			errs = append(errs, fmt.Errorf("roll back %s: left %s as it is: another worktree of the repo is registered there", wt.name, wt.path))
			continue
		}
		if registered {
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
// checkout into the worktree. What the worktree already has, such as tracked
// files, is left as it is. Every write goes through an os.Root, so a tracked
// symlink cannot lead it out of the worktree.
func copyEntries(wt worktree) (err error) {
	root, err := os.OpenRoot(wt.path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := root.Close(); err == nil {
			err = cerr
		}
	}()
	for _, c := range wt.copy {
		src := filepath.Join(wt.repo, c)
		if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := copyTree(root, src, filepath.Clean(c)); err != nil {
			return fmt.Errorf("copy %s: %w", c, err)
		}
	}
	return nil
}

// copyTree copies a file, symlink or directory tree to dst in root, keeping
// modes and symlink targets. It merges into existing directories and skips
// any other path that exists.
func copyTree(root *os.Root, src, dst string) error {
	if err := root.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	type dir struct {
		path string
		perm fs.FileMode
	}
	var created []dir
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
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
		mode := info.Mode()
		if !mode.IsDir() && !mode.IsRegular() && mode&fs.ModeSymlink == 0 {
			return fmt.Errorf("%s is not a file, directory or symlink", path)
		}
		if have, err := root.Lstat(target); err == nil {
			if mode.IsDir() && !have.IsDir() {
				return fs.SkipDir
			}
			return nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		switch {
		case mode.IsDir():
			// Owner access until the walk is done; the source mode is set after.
			if err := root.Mkdir(target, 0o700); err != nil {
				return err
			}
			created = append(created, dir{target, mode.Perm()})
			return nil
		case mode&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return root.Symlink(link, target)
		default:
			return copyFile(root, path, target, mode.Perm())
		}
	})
	if err != nil {
		return err
	}
	for _, d := range slices.Backward(created) {
		if err := root.Chmod(d.path, d.perm); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(root *os.Root, src, dst string, perm fs.FileMode) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := root.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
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
	// OpenFile applies the umask.
	return out.Chmod(perm)
}

// launchCommand is what the task's pane runs: the repos' setup commands, each
// in its worktree, then the agent if they all succeed. Setup runs in sh so
// it behaves the same whatever the user's shell is, and without a pager:
// the pane is a terminal, so git would page and wait for a key.
func launchCommand(wts []worktree, agent []string) string {
	var script []string
	for _, wt := range wts {
		if len(wt.setup) == 0 {
			continue
		}
		script = append(script, setupStep(adapter.ShellJoin([]string{"cd", wt.path})))
		for _, line := range wt.setup {
			script = append(script, setupStep(line))
		}
	}
	if len(script) == 0 {
		return adapter.ShellJoin(agent)
	}
	// Each line is evaluated on its own, so a comment or a trailing ";" ends
	// with its line; mr_run prints it first, as set -x would.
	setup := `export PAGER=cat GIT_PAGER=cat; set -e; mr_run() { printf '+ %s\n' "$1" >&2; eval "$1"; }; mr_runx() { mr_run "${1%x}"; }; ` + strings.Join(script, "; ")
	return adapter.ShellJoin([]string{"sh", "-c", setup}) + " && " + adapter.ShellJoin(agent)
}

// setupStep runs one setup line through mr_run. The pane command is typed
// into the shell as one line, so a control character would act as a key: a
// line with one is passed escaped and printf restores it. Each byte of a
// control character is escaped on its own, since %b's octal escape makes one
// byte and a C1 character takes two in UTF-8.
func setupStep(line string) string {
	if !strings.ContainsFunc(line, unicode.IsControl) {
		return "mr_run " + adapter.ShellJoin([]string{line})
	}
	var b strings.Builder
	for i := 0; i < len(line); {
		r, size := utf8.DecodeRuneInString(line[i:])
		switch {
		case r == '\\':
			b.WriteString(`\\`)
		case unicode.IsControl(r):
			for _, c := range []byte(line[i : i+size]) {
				fmt.Fprintf(&b, `\0%03o`, c)
			}
		default:
			b.WriteString(line[i : i+size])
		}
		i += size
	}
	// Command substitution drops trailing newlines, so printf adds an x after
	// them, which mr_runx strips.
	return `mr_runx "$(printf '%bx' ` + adapter.ShellJoin([]string{b.String()}) + `)"`
}

// uncommittedWarnings names the repos whose source checkouts have changes
// their new worktrees do not get. Files the repo copies into the worktree
// do not count.
func uncommittedWarnings(ctx context.Context, wts []worktree) []string {
	var warnings []string
	for _, wt := range wts {
		changes, err := gitx.StatusChanges(ctx, wt.repo)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("could not check %s for uncommitted changes: %v", wt.name, err))
			continue
		}
		dirty := len(changes.Tracked) > 0
		for _, p := range changes.Untracked {
			dirty = dirty || !underCopyEntry(p, wt.copy)
		}
		if dirty {
			warnings = append(warnings, fmt.Sprintf("%s has uncommitted changes; its worktree starts from %s without them", wt.name, wt.base[:7]))
		}
	}
	return warnings
}

func underCopyEntry(path string, entries []string) bool {
	for _, c := range entries {
		c = filepath.Clean(c)
		if path == c || strings.HasPrefix(path, c+"/") {
			return true
		}
	}
	return false
}

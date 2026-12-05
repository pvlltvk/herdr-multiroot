package task

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/gitx"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

const backupTimeLayout = "20060102T150405Z"

// Backup is one ref a forced finish saved in a repo.
type Backup struct {
	Repo string // the repo's folder name in a task's worktree directory
	Dir  string // the repo's directory
	Ref  string
	// Workspace, Task and Time are what the ref name says; empty when it does
	// not follow refs/multiroot-backup/<workspace>/<task>/<time>.
	Workspace string
	Task      string
	Time      time.Time
	Files     int
	// CommitsOnly is set when the ref keeps commits that were on no branch
	// and no uncommitted work, so there are no files to restore from it.
	CommitsOnly bool
}

// BackupList is the backups of some repos, newest first, and a warning for
// each repo that could not be read.
type BackupList struct {
	Backups  []Backup
	Warnings []string
}

// Backups lists the backups a forced finish saved in the repos of workspace
// ws, or of every workspace when ws is empty. It only reads.
func (m *Manager) Backups(ctx context.Context, ws string) (BackupList, error) {
	var files []workspace.Workspace
	if ws == "" {
		var err error
		if files, err = m.Workspaces.List(); err != nil {
			return BackupList{}, err
		}
	} else {
		w, err := m.Workspaces.Get(ws)
		if err != nil {
			return BackupList{}, err
		}
		files = []workspace.Workspace{w}
	}

	var list BackupList
	seen := map[string]bool{}
	for _, w := range files {
		for _, r := range w.Repos {
			dir, err := r.Dir()
			if err != nil {
				list.Warnings = append(list.Warnings, fmt.Sprintf("repo %s: %v", r.DirName(), err))
				continue
			}
			if seen[dir] {
				continue
			}
			seen[dir] = true
			found, err := repoBackups(ctx, r.DirName(), dir)
			if err != nil {
				list.Warnings = append(list.Warnings, fmt.Sprintf("repo %s: %v", r.DirName(), err))
				continue
			}
			list.Backups = append(list.Backups, found...)
		}
	}
	slices.SortStableFunc(list.Backups, func(a, b Backup) int {
		if c := b.Time.Compare(a.Time); c != 0 {
			return c
		}
		return strings.Compare(a.Ref, b.Ref)
	})
	return list, nil
}

func repoBackups(ctx context.Context, name, dir string) ([]Backup, error) {
	if ok, err := gitx.IsWorkTree(ctx, dir); err != nil {
		return nil, err
	} else if !ok {
		return nil, fmt.Errorf("%s is missing or not a git repository", dir)
	}
	refs, err := gitx.Refs(ctx, dir, backupRefPrefix)
	if err != nil {
		return nil, err
	}
	backups := make([]Backup, 0, len(refs))
	for _, r := range refs {
		b := parseBackupRef(r.Name)
		b.Repo, b.Dir = name, dir
		b.CommitsOnly = !strings.HasPrefix(r.Subject, backupSubject)
		if !b.CommitsOnly {
			if b.Files, err = gitx.ChangedFiles(ctx, dir, r.Name+"^", r.Name); err != nil {
				return nil, err
			}
		}
		backups = append(backups, b)
	}
	return backups, nil
}

// parseBackupRef reads the workspace, task and time out of ref; they stay
// empty when ref is not of the form refs/multiroot-backup/<workspace>/<task>/<time>.
func parseBackupRef(ref string) Backup {
	b := Backup{Ref: ref}
	parts := strings.Split(strings.TrimPrefix(ref, backupRefPrefix), "/")
	if len(parts) != 3 {
		return b
	}
	at, err := time.Parse(backupTimeLayout, parts[2])
	if err != nil {
		return b
	}
	b.Workspace, b.Task, b.Time = parts[0], parts[1], at
	return b
}

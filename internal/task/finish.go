package task

import (
	"context"
	"errors"
	"fmt"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

var (
	// ErrTaskNotFound is returned when the workspace has no task of that name.
	ErrTaskNotFound = errors.New("task not found")
	// ErrAgentBusy is returned when finishing a task whose agent is working or blocked.
	ErrAgentBusy = errors.New("agent is busy; use --force to finish anyway")
	// ErrUncommitted is returned when finishing an isolated task whose
	// worktrees have work that is not on a branch yet.
	ErrUncommitted = errors.New("uncommitted work in the task's worktrees")
)

// FinishResult is what the user should know after a finish.
type FinishResult struct {
	Notes []string
}

// Finish closes the task's tab, removes an isolated task's worktrees and its
// branches that have nothing new, and removes the task from state. A working
// or blocked agent, or uncommitted work in a worktree, are only finished with
// force, which first saves that work under a backup ref; a branch with
// commits is always kept.
func (m *Manager) Finish(ctx context.Context, workspace, name string, force bool) (FinishResult, error) {
	res, err := m.finish(ctx, workspace, name, force)
	if err == nil {
		m.refreshSidebar(ctx, workspace)
	}
	return res, err
}

func (m *Manager) finish(ctx context.Context, workspace, name string, force bool) (FinishResult, error) {
	unlock, err := m.Store.Lock()
	if err != nil {
		return FinishResult{}, err
	}
	defer func() { _ = unlock() }()

	st, err := m.Store.Load()
	if err != nil {
		return FinishResult{}, err
	}
	t := st.Find(workspace, name)
	if t == nil {
		return FinishResult{}, fmt.Errorf("%w: %s/%s", ErrTaskNotFound, workspace, name)
	}

	live, err := m.liveStatuses(ctx, []Task{*t})
	if err != nil {
		return FinishResult{}, err
	}
	status := live[0].Status
	if busy := live[0].busy; !force && busy != "" {
		return FinishResult{}, fmt.Errorf("task %s/%s is %s: %w", workspace, name, busy, ErrAgentBusy)
	}

	var res FinishResult
	var wts []taskWorktree
	if t.Isolated {
		if wts, res.Notes, err = m.inspectWorktrees(ctx, *t); err != nil {
			return FinishResult{}, err
		}
		if !force {
			if err := uncommittedError(wts); err != nil {
				return FinishResult{}, err
			}
		}
		notes, err := backupWorktrees(ctx, *t, wts, m.now())
		res.Notes = append(res.Notes, notes...)
		if err != nil {
			return FinishResult{}, err
		}
	}

	if status != StatusClosed {
		if err := m.Herdr.CloseTab(ctx, t.Herdr.TabID); err != nil && !errors.Is(err, herdr.ErrTabNotFound) {
			return FinishResult{}, err
		}
	}
	if t.Isolated {
		notes, err := m.removeWorktrees(ctx, *t, wts)
		res.Notes = append(res.Notes, notes...)
		if err != nil {
			return res, fmt.Errorf("finish %s/%s: the task is kept so finish can run again: %w", workspace, name, err)
		}
	}
	return res, m.Store.Update(func(st *State) error {
		var kept []Task
		for _, o := range st.Tasks {
			if o.Workspace != workspace || o.Name != name {
				kept = append(kept, o)
			}
		}
		st.Tasks = kept
		return nil
	})
}

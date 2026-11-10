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
	// OwnTab is the task's tab when the caller runs in it: finish left it
	// open, and the caller closes it once it has shown the notes.
	OwnTab string
}

// Finish closes the task's tab, removes an isolated task's worktrees and its
// branches that have nothing new, and removes the task from state. A working
// or blocked agent, or uncommitted work in a worktree, are only finished with
// force, which first saves that work under a backup ref; a branch with
// commits is always kept. Run from inside the task's tab, finish leaves the
// tab open and returns it as OwnTab: closing it would end the caller before
// the rest is done.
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
	ownTab := false
	if status != StatusClosed {
		if ownTab, err = m.inCallersTab(ctx, t.Herdr.TabID); err != nil {
			return FinishResult{}, err
		}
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

	if status != StatusClosed && !ownTab {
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
	err = m.Store.Update(func(st *State) error {
		var kept []Task
		for _, o := range st.Tasks {
			if o.Workspace != workspace || o.Name != name {
				kept = append(kept, o)
			}
		}
		st.Tasks = kept
		return nil
	})
	if err == nil && ownTab {
		res.OwnTab = t.Herdr.TabID
	}
	return res, err
}

// inCallersTab reports whether the caller runs in tab.
func (m *Manager) inCallersTab(ctx context.Context, tab string) (bool, error) {
	if m.CallerTab != "" {
		return m.CallerTab == tab, nil
	}
	if m.CallerPane == "" {
		return false, nil
	}
	panes, err := m.Herdr.ListPanes(ctx)
	if err != nil {
		return false, err
	}
	for _, p := range panes {
		if p.ID == m.CallerPane {
			return p.TabID == tab, nil
		}
	}
	return false, nil
}

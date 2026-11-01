package task

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

var (
	// ErrTaskNotFound is returned when the workspace has no task of that name.
	ErrTaskNotFound = errors.New("task not found")
	// ErrAgentBusy is returned when finishing a task whose agent is working or blocked.
	ErrAgentBusy = errors.New("agent is busy; use --force to finish anyway")
)

// Finish closes the task's tab and removes the task from state. A working or
// blocked agent is only finished with force.
func (m *Manager) Finish(ctx context.Context, workspace, name string, force bool) error {
	unlock, err := m.Store.Lock()
	if err != nil {
		return err
	}
	defer func() { _ = unlock() }()

	st, err := m.Store.Load()
	if err != nil {
		return err
	}
	t := st.Find(workspace, name)
	if t == nil {
		return fmt.Errorf("%w: %s/%s", ErrTaskNotFound, workspace, name)
	}

	live, err := m.liveStatuses(ctx, []Task{*t})
	if err != nil {
		return err
	}
	status := live[0].Status
	if !force && slices.Contains([]string{"working", "blocked"}, status) {
		return fmt.Errorf("task %s/%s is %s: %w", workspace, name, status, ErrAgentBusy)
	}

	if status != StatusClosed {
		if err := m.Herdr.CloseTab(ctx, t.Herdr.TabID); err != nil && !errors.Is(err, herdr.ErrTabNotFound) {
			return err
		}
	}
	return m.Store.Update(func(st *State) error {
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

package task

import (
	"context"
	"fmt"
	"slices"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
)

// RemoveWorkspace deletes a workspace that has no tasks: its file and what
// multiroot remembers about it. Its repos are not touched, and an open herdr
// workspace stays open. Herdr may be nil; clearing the $repos token is best
// effort, so a workspace can be removed while herdr is not running.
func (m *Manager) RemoveWorkspace(ctx context.Context, name string) error {
	id, err := m.removeWorkspace(name)
	if err != nil {
		return err
	}
	m.clearReposToken(ctx, name, id)
	return nil
}

func (m *Manager) removeWorkspace(name string) (string, error) {
	unlock, err := m.Store.Lock()
	if err != nil {
		return "", err
	}
	defer func() { _ = unlock() }()
	st, err := m.Store.Load()
	if err != nil {
		return "", err
	}
	if n := len(st.TasksIn(name)); n > 0 {
		return "", fmt.Errorf("workspace %s has %d task(s); finish them first", name, n)
	}
	if err := m.Workspaces.Remove(name); err != nil {
		return "", err
	}
	id := st.Workspaces[name].HerdrWorkspaceID
	err = m.Store.Update(func(st *State) error {
		delete(st.Workspaces, name)
		return nil
	})
	return id, err
}

func (m *Manager) clearReposToken(ctx context.Context, name, id string) {
	if m.Herdr == nil || id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sidebarTimeout)
	defer cancel()
	listed, err := m.Herdr.ListWorkspaces(ctx)
	if err != nil || !slices.ContainsFunc(listed, func(l herdr.Workspace) bool { return ownedBy(l, name, id) }) {
		return
	}
	_ = m.Herdr.ReportWorkspaceToken(ctx, id, sidebarSource, m.now().UnixMilli(), "repos", "")
}

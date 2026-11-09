package task

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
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

// UpdateWorkspace saves an edited workspace. Tasks keep the dirs they started
// with. A rename is refused while the workspace has tasks; it moves the file,
// then the state entry, then relabels an open herdr workspace, and undoes the
// earlier steps when a later one fails, so the stored herdr id keeps matching.
func (m *Manager) UpdateWorkspace(ctx context.Context, oldName string, w workspace.Workspace) error {
	if err := m.updateWorkspace(ctx, oldName, w); err != nil {
		return err
	}
	m.refreshSidebar(ctx, w.Name)
	return nil
}

func (m *Manager) updateWorkspace(ctx context.Context, oldName string, w workspace.Workspace) error {
	unlock, err := m.Store.Lock()
	if err != nil {
		return err
	}
	defer func() { _ = unlock() }()
	if w.Name == oldName {
		return m.Workspaces.Update(ctx, oldName, w)
	}
	st, err := m.Store.Load()
	if err != nil {
		return err
	}
	if n := len(st.TasksIn(oldName)); n > 0 {
		return fmt.Errorf("workspace %s has %d task(s); finish them before renaming it", oldName, n)
	}
	original, err := m.Workspaces.Get(oldName)
	if err != nil {
		return err
	}
	if err := m.Workspaces.Update(ctx, oldName, w); err != nil {
		return err
	}
	undoFile := func(err error) error {
		return errors.Join(err, m.Workspaces.Update(ctx, w.Name, original))
	}
	entry, ok := st.Workspaces[oldName]
	if !ok {
		return nil
	}
	if err := m.moveWorkspaceState(oldName, w.Name); err != nil {
		return undoFile(err)
	}
	if err := m.relabel(ctx, oldName, w.Name, entry.HerdrWorkspaceID); err != nil {
		return undoFile(errors.Join(err, m.moveWorkspaceState(w.Name, oldName)))
	}
	return nil
}

func (m *Manager) moveWorkspaceState(from, to string) error {
	return m.Store.Update(func(st *State) error {
		st.Workspaces[to] = st.Workspaces[from]
		delete(st.Workspaces, from)
		return nil
	})
}

// relabel renames the herdr workspace id from oldName to newName if it is
// open.
func (m *Manager) relabel(ctx context.Context, oldName, newName, id string) error {
	if id == "" {
		return nil
	}
	if m.Herdr == nil {
		return errors.New("renaming an opened workspace needs herdr")
	}
	listed, err := m.Herdr.ListWorkspaces(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(listed, func(l herdr.Workspace) bool { return ownedBy(l, oldName, id) }) {
		return nil
	}
	return m.Herdr.RenameWorkspace(ctx, id, newName)
}

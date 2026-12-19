package task

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

const homeTabLabel = "home"

// WorkspaceSource is satisfied by *workspace.Store.
type WorkspaceSource interface {
	List() ([]workspace.Workspace, error)
	Get(name string) (workspace.Workspace, error)
	Update(ctx context.Context, oldName string, w workspace.Workspace) error
	Restore(current string, w workspace.Workspace) error
	Remove(name string) error
}

// Manager runs task lifecycle operations against herdr and the task store.
type Manager struct {
	Store      *Store
	Workspaces WorkspaceSource
	Herdr      *herdr.Client
	Now        func() time.Time           // nil means time.Now
	Adapters   map[string]adapter.Adapter // nil means adapter.Builtin()
	// WorktreeRoot holds isolated tasks' worktrees as <workspace>/<task>/<repo>.
	WorktreeRoot string
	// Sidebar makes Open, Start, Reopen and Finish refresh herdr's sidebar tokens
	// for the workspace they changed.
	Sidebar bool
	// CallerTab, or else the tab of CallerPane, is the herdr tab the caller
	// runs in. Finish leaves it for the caller to close, since closing it
	// ends the caller.
	CallerTab  string
	CallerPane string
	// Self is the multiroot binary that agents' session hooks run.
	Self string
}

// Open makes sure the herdr workspace for name exists and focuses it. It
// returns the herdr workspace id.
func (m *Manager) Open(ctx context.Context, name string) (string, error) {
	id, err := m.open(ctx, name)
	if err == nil {
		m.refreshSidebar(ctx, name)
	}
	return id, err
}

func (m *Manager) open(ctx context.Context, name string) (string, error) {
	unlock, err := m.Store.Lock()
	if err != nil {
		return "", err
	}
	defer func() { _ = unlock() }()

	w, err := m.Workspaces.Get(name)
	if err != nil {
		return "", err
	}
	return m.ensureWorkspace(ctx, w, true)
}

// ensureWorkspace returns the id of the herdr workspace for w, creating it
// when it is not stored or not listed under w's name. It focuses the
// workspace only when focus is true. The caller must hold the ops lock.
func (m *Manager) ensureWorkspace(ctx context.Context, w workspace.Workspace, focus bool) (string, error) {
	st, err := m.Store.Load()
	if err != nil {
		return "", err
	}
	if id := st.Workspaces[w.Name].HerdrWorkspaceID; id != "" {
		listed, err := m.Herdr.ListWorkspaces(ctx)
		if err != nil {
			return "", err
		}
		if slices.ContainsFunc(listed, func(l herdr.Workspace) bool { return ownedBy(l, w.Name, id) }) {
			if focus {
				if err := m.Herdr.FocusWorkspace(ctx, id); err != nil {
					return "", err
				}
			}
			return id, nil
		}
	}
	return m.createWorkspace(ctx, w, focus)
}

func (m *Manager) createWorkspace(ctx context.Context, w workspace.Workspace, focus bool) (string, error) {
	dir, err := w.Primary().Dir()
	if err != nil {
		return "", err
	}
	created, err := m.Herdr.CreateWorkspace(ctx, herdr.CreateOpts{Cwd: dir, Label: w.Name, Env: envList(w.Env), Focus: focus})
	if err != nil {
		return "", err
	}
	id := created.Workspace.ID
	// A workspace whose id is not saved would be left open and unknown, and
	// the next open would create another.
	closeOnError := func(err error) error {
		if closeErr := m.Herdr.CloseWorkspace(context.WithoutCancel(ctx), id); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close new workspace: %w", closeErr))
		}
		return err
	}
	if err := m.Herdr.RenameTab(ctx, created.Tab.ID, homeTabLabel); err != nil {
		return "", closeOnError(err)
	}
	err = m.Store.Update(func(st *State) error {
		st.Workspaces[w.Name] = WorkspaceState{HerdrWorkspaceID: id, HomeTabID: created.Tab.ID}
		for i := range st.Tasks {
			if st.Tasks[i].Workspace == w.Name {
				st.Tasks[i].Herdr = HerdrRef{}
			}
		}
		return nil
	})
	if err != nil {
		return "", closeOnError(err)
	}
	return id, nil
}

// ownedBy reports whether the listed herdr workspace is the one stored for
// workspace name. herdr hands out the ids of closed workspaces again after a
// restart, so the label must match as well.
func ownedBy(l herdr.Workspace, name, id string) bool {
	return id != "" && l.ID == id && l.Label == name
}

// envList renders env as KEY=value entries sorted by key.
func envList(env map[string]string) []string {
	keys := slices.Sorted(maps.Keys(env))
	list := make([]string, len(keys))
	for i, k := range keys {
		list[i] = k + "=" + env[k]
	}
	return list
}

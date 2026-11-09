package task

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/pvlltvk/herdr-multiroot/internal/gitx"
	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

// ErrTabClosed is returned when focusing a task whose tab is gone or whose
// herdr workspace is no longer the task's.
var ErrTabClosed = errors.New("the task's tab is closed")

// WorkspaceView is a workspace with its tasks, as the popup's tree shows it.
type WorkspaceView struct {
	Workspace workspace.Workspace // only Name is set when Missing
	Missing   bool                // tasks refer to it, but its file is gone
	Open      bool                // its herdr workspace exists
	HerdrID   string              // that herdr workspace's id, set when Open
	Status    string              // the most urgent status of its tasks, "" without tasks
	Tasks     []TaskStatus        // most urgent first, then by name
}

// Overview lists every workspace by name with its tasks and their live
// statuses, including workspaces whose file is gone but which still have
// tasks. It only reads, so it does not take the ops lock.
func (m *Manager) Overview(ctx context.Context) ([]WorkspaceView, error) {
	st, err := m.Store.Load()
	if err != nil {
		return nil, err
	}
	files, err := m.Workspaces.List()
	if err != nil {
		return nil, err
	}
	listed, err := m.Herdr.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	statuses, err := m.liveStatuses(ctx, st.Tasks)
	if err != nil {
		return nil, err
	}

	views := make([]WorkspaceView, 0, len(files))
	for _, w := range files {
		views = append(views, WorkspaceView{Workspace: w})
	}
	for _, ts := range statuses {
		i := slices.IndexFunc(views, func(v WorkspaceView) bool { return v.Workspace.Name == ts.Workspace })
		if i < 0 {
			views = append(views, WorkspaceView{Workspace: workspace.Workspace{Name: ts.Workspace}, Missing: true})
			i = len(views) - 1
		}
		views[i].Tasks = append(views[i].Tasks, ts)
	}
	slices.SortFunc(views, func(a, b WorkspaceView) int { return strings.Compare(a.Workspace.Name, b.Workspace.Name) })
	for i := range views {
		v := &views[i]
		name := v.Workspace.Name
		if id := st.Workspaces[name].HerdrWorkspaceID; isOwned(listed, name, id) {
			v.Open, v.HerdrID = true, id
		}
		slices.SortFunc(v.Tasks, byUrgency)
		if len(v.Tasks) > 0 {
			v.Status = v.Tasks[0].Status
		}
	}
	return views, nil
}

// FocusTask focuses the task's herdr workspace and then its tab, after
// checking that both are still the task's: a row in the popup may be older
// than the tab it shows.
func (m *Manager) FocusTask(ctx context.Context, workspace, name string) error {
	st, err := m.Store.Load()
	if err != nil {
		return err
	}
	t := st.Find(workspace, name)
	if t == nil {
		return fmt.Errorf("%w: %s/%s", ErrTaskNotFound, workspace, name)
	}
	listed, err := m.Herdr.ListWorkspaces(ctx)
	if err != nil {
		return err
	}
	h := t.Herdr
	if !isOwned(listed, t.Workspace, h.WorkspaceID) {
		return fmt.Errorf("task %s/%s: %w", workspace, name, ErrTabClosed)
	}
	tabs, err := m.Herdr.ListTabs(ctx, h.WorkspaceID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(tabs, func(tab herdr.Tab) bool { return tab.ID == h.TabID }) {
		return fmt.Errorf("task %s/%s: %w", workspace, name, ErrTabClosed)
	}
	if err := m.Herdr.FocusWorkspace(ctx, h.WorkspaceID); err != nil {
		return err
	}
	return m.Herdr.FocusTab(ctx, h.TabID)
}

func isOwned(listed []herdr.Workspace, name, id string) bool {
	return slices.ContainsFunc(listed, func(l herdr.Workspace) bool { return ownedBy(l, name, id) })
}

// RepoState is a workspace's repo as the popup's details show it.
type RepoState struct {
	Name, Path string
	Missing    bool // the path is gone or not a git repository
	Branch     string
	Dirty      bool // uncommitted changes, ignored files left out
}

// RepoStates reads each repo's branch and whether it has uncommitted
// changes. It runs git status once per repo, so the popup calls it for the
// selected workspace only.
func RepoStates(ctx context.Context, w workspace.Workspace) []RepoState {
	states := make([]RepoState, 0, len(w.Repos))
	for _, r := range w.Repos {
		head := readRepoHead(ctx, r)
		s := RepoState{Name: head.name, Path: r.Path, Branch: head.branch, Missing: head.branch == ""}
		if dir, err := r.Dir(); err == nil && !s.Missing {
			c, err := gitx.StatusChanges(ctx, dir)
			s.Dirty = err == nil && len(c.Tracked)+len(c.Untracked) > 0
		}
		states = append(states, s)
	}
	return states
}

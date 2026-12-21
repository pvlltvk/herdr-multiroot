package task

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

const defaultAgent = "claude"

// StartOpts selects the task to start.
type StartOpts struct {
	Workspace string
	Task      string
	Agent     string // empty means the workspace default, then claude
	Isolate   *bool  // nil means the workspace's isolate setting
	Base      string // isolated tasks only; empty means each repo's HEAD
	Focus     bool
}

// StartResult is the started task and any warnings for the user.
type StartResult struct {
	Task     Task
	Warnings []string
}

// Start opens a tab in the workspace and runs the agent in it, on the shared
// checkouts or, for an isolated task, in a new worktree per repo. Everything
// that can be checked without changing anything is checked first, and a
// failure removes what the start created.
func (m *Manager) Start(ctx context.Context, o StartOpts) (StartResult, error) {
	res, err := m.start(ctx, o)
	if err == nil {
		m.refreshSidebar(ctx, o.Workspace)
	}
	return res, err
}

func (m *Manager) start(ctx context.Context, o StartOpts) (StartResult, error) {
	if err := workspace.ValidName(o.Task); err != nil {
		return StartResult{}, fmt.Errorf("task: %w", err)
	}
	unlock, err := m.Store.Lock()
	if err != nil {
		return StartResult{}, err
	}
	defer func() { _ = unlock() }()
	// The lock does not watch ctx; a start that waited past its deadline
	// must not go on to create anything.
	if err := ctx.Err(); err != nil {
		return StartResult{}, err
	}

	w, err := m.Workspaces.Get(o.Workspace)
	if err != nil {
		return StartResult{}, err
	}
	isolate := w.Isolate
	if o.Isolate != nil {
		isolate = *o.Isolate
	}
	if o.Base != "" && !isolate {
		return StartResult{}, fmt.Errorf("base %q needs an isolated task", o.Base)
	}
	agent := cmp.Or(o.Agent, w.DefaultAgent, defaultAgent)
	a, err := m.adapter(agent)
	if err != nil {
		return StartResult{}, err
	}
	st, err := m.Store.Load()
	if err != nil {
		return StartResult{}, err
	}
	if st.Find(w.Name, o.Task) != nil {
		return StartResult{}, fmt.Errorf("task %q already exists in workspace %q", o.Task, w.Name)
	}

	dirs := make([]string, len(w.Repos))
	for i, r := range w.Repos {
		if dirs[i], err = r.Dir(); err != nil {
			return StartResult{}, err
		}
	}
	notes, err := notesPath(w)
	if err != nil {
		return StartResult{}, err
	}
	var notesText []byte
	if notes != "" {
		if notesText, err = os.ReadFile(notes); err != nil {
			return StartResult{}, fmt.Errorf("notes file: %w", err)
		}
	}

	var wts []worktree
	if isolate {
		if wts, err = m.planWorktrees(ctx, w, o.Task, o.Base); err != nil {
			return StartResult{}, err
		}
		for i, wt := range wts {
			dirs[i] = wt.path
		}
	}

	id := NewID()
	typed := launchCommand(wts, m.relaunchArgv(id, false))
	if err := checkTyped(typed); err != nil {
		return StartResult{}, fmt.Errorf("task %s/%s: %w", w.Name, o.Task, err)
	}
	launch, err := a.Start(adapter.Spec{TaskID: id, Dirs: dirs, Notes: notes, NotesText: string(notesText), Self: m.Self, StateDir: m.Store.Dir()})
	if err != nil {
		return StartResult{}, err
	}
	if err := writeLaunchFiles(launch.Files); err != nil {
		return StartResult{}, err
	}
	env := append([]string{"MULTIROOT_TASK_ID=" + id}, envList(w.Env)...)
	env = append(env, launch.Env...)

	if isolate {
		if err := m.createWorktrees(ctx, wts, w.Name, o.Task); err != nil {
			return StartResult{}, err
		}
	}
	// fail undoes the worktrees once they exist; the tab is closed by
	// closeAfter.
	fail := func(err error) error {
		if isolate {
			err = errors.Join(err, m.removeCreated(ctx, wts, w.Name, o.Task))
		}
		return err
	}

	wsID, err := m.ensureWorkspace(ctx, w, false)
	if err != nil {
		return StartResult{}, fail(err)
	}
	tab, err := m.Herdr.CreateTab(ctx, wsID, herdr.CreateOpts{Cwd: dirs[0], Label: o.Task, Env: env})
	if err != nil {
		return StartResult{}, fail(err)
	}

	now := m.now()
	t := Task{
		ID:        id,
		Workspace: w.Name,
		Name:      o.Task,
		Agent:     agent,
		Isolated:  isolate,
		Dirs:      dirs,
		Herdr:     HerdrRef{WorkspaceID: wsID, TabID: tab.Tab.ID, PaneID: tab.RootPane.ID},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if isolate {
		t.Branch = taskBranch(w.Name, o.Task)
		t.Base = make(map[string]string, len(wts))
		for _, wt := range wts {
			t.Base[wt.name] = wt.base
		}
	}
	// The pane runs hook relaunch, which finds the task in the state, so it is
	// saved before anything is typed.
	err = m.Store.Update(func(st *State) error {
		st.Tasks = append(st.Tasks, t)
		return nil
	})
	if err != nil {
		return StartResult{}, fail(m.closeAfter(ctx, t.Herdr.TabID, err))
	}
	if err := m.typeInPane(ctx, t.Herdr.PaneID, typed); err != nil {
		return StartResult{}, m.undoTyped(ctx, t, err, fail)
	}

	res := StartResult{Task: t, Warnings: launch.Warnings}
	if o.Focus {
		if err := m.Herdr.FocusTab(ctx, t.Herdr.TabID); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("task started, but its tab could not be focused: %v", err))
		}
	}
	if warning := m.closeHomeTab(ctx, "started", w.Name, wsID, t.Herdr.TabID); warning != "" {
		res.Warnings = append(res.Warnings, warning)
	}
	if isolate {
		res.Warnings = append(res.Warnings, uncommittedWarnings(ctx, wts)...)
		return res, nil
	}
	var shared []string
	for _, other := range st.TasksIn(w.Name) {
		if !other.Isolated {
			shared = append(shared, other.Name)
		}
	}
	if len(shared) > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"checkouts are shared with other task(s) %s; agents edit the same files", strings.Join(shared, ", ")))
	}
	return res, nil
}

// closeHomeTab closes the tab herdr created with the workspace once the
// workspace's first task tab exists, so the workspace holds only task tabs.
// It leaves the tab when the caller runs in it, and for good when it is not
// the idle shell multiroot made: renamed, split, not first, or not alone
// besides the task's tab. A failure is only a warning, since the task
// already runs; did is the caller's verb in those warnings. The caller must
// hold the ops lock.
func (m *Manager) closeHomeTab(ctx context.Context, did, name, wsID, taskTab string) string {
	st, err := m.Store.Load()
	if err != nil {
		return fmt.Sprintf("task %s, but its workspace's home tab was not checked: %v", did, err)
	}
	homeTab := st.Workspaces[name].HomeTabID
	if homeTab == "" {
		return ""
	}
	own, err := m.inCallersTab(ctx, homeTab)
	if err != nil {
		return fmt.Sprintf("task %s, but the home tab was left open: %v", did, err)
	}
	if own {
		return ""
	}
	tabs, err := m.Herdr.ListTabs(ctx, wsID)
	if err != nil {
		return fmt.Sprintf("task %s, but the home tab was left open: %v", did, err)
	}
	// A herdr restart can hand out a closed tab's id again, so the id alone
	// does not prove this is still the tab multiroot created.
	idle := len(tabs) == 2 && slices.ContainsFunc(tabs, func(tab herdr.Tab) bool {
		return tab.ID == homeTab && tab.Label == homeTabLabel && tab.Number == 1 && tab.PaneCount == 1
	}) && slices.ContainsFunc(tabs, func(tab herdr.Tab) bool { return tab.ID == taskTab })
	if idle {
		if err := m.Herdr.CloseTab(ctx, homeTab); err != nil && !errors.Is(err, herdr.ErrTabNotFound) {
			return fmt.Sprintf("task %s, but the home tab could not be closed: %v", did, err)
		}
	}
	err = m.Store.Update(func(st *State) error {
		ws := st.Workspaces[name]
		ws.HomeTabID = ""
		st.Workspaces[name] = ws
		return nil
	})
	if err != nil {
		return fmt.Sprintf("task %s, but the home tab was not forgotten: %v", did, err)
	}
	return ""
}

// undoTyped undoes a start whose command could not be typed. herdr may have
// typed it before failing, so the agent may run in the tab: while the tab
// stays open, so do the task and its worktrees, for finish to clean up.
func (m *Manager) undoTyped(ctx context.Context, t Task, err error, fail func(error) error) error {
	if closeErr := m.Herdr.CloseTab(context.WithoutCancel(ctx), t.Herdr.TabID); closeErr != nil {
		err = errors.Join(err, fmt.Errorf("close new tab: %w", closeErr))
		if t.Isolated {
			return fmt.Errorf("task %s/%s: kept with its worktrees %s, since its tab is still open; finish it: %w", t.Workspace, t.Name, strings.Join(t.Dirs, ", "), err)
		}
		return fmt.Errorf("task %s/%s: kept, since its tab is still open; finish it: %w", t.Workspace, t.Name, err)
	}
	unsave := m.Store.Update(func(st *State) error {
		st.Tasks = slices.DeleteFunc(st.Tasks, func(other Task) bool { return other.ID == t.ID })
		return nil
	})
	if unsave != nil {
		err = errors.Join(err, fmt.Errorf("remove task from state: %w", unsave))
	}
	return fail(err)
}

// closeAfter closes a tab created by a failed start and returns err, joined
// with the close failure if there was one. The close runs even when ctx has
// ended (the failure may be its deadline); the client's per-call timeout
// still bounds it.
func (m *Manager) closeAfter(ctx context.Context, tabID string, err error) error {
	if closeErr := m.Herdr.CloseTab(context.WithoutCancel(ctx), tabID); closeErr != nil {
		return errors.Join(err, fmt.Errorf("close new tab: %w", closeErr))
	}
	return err
}

func (m *Manager) adapter(name string) (adapter.Adapter, error) {
	adapters := m.Adapters
	if adapters == nil {
		adapters = adapter.Builtin()
	}
	a, ok := adapters[name]
	if !ok {
		return nil, fmt.Errorf("unknown agent %q", name)
	}
	return a, nil
}

// notesPath is the workspace's notes file, which must exist, or "" when it
// has none.
func notesPath(w workspace.Workspace) (string, error) {
	if w.Notes == "" {
		return "", nil
	}
	notes, err := workspace.ExpandPath(w.Notes)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(notes); err != nil {
		return "", fmt.Errorf("notes file: %w", err)
	}
	return notes, nil
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

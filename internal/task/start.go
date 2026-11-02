package task

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

const defaultAgent = "claude"

// ErrIsolationUnsupported is returned when a task asks for its own worktrees.
var ErrIsolationUnsupported = errors.New("isolated tasks are not supported yet")

// StartOpts selects the task to start.
type StartOpts struct {
	Workspace string
	Task      string
	Agent     string // empty means the workspace default, then claude
	Isolate   bool
	Focus     bool
}

// StartResult is the started task and any warnings for the user.
type StartResult struct {
	Task     Task
	Warnings []string
}

// Start opens a tab in the workspace and runs the agent in it on the shared
// checkouts. Everything that can be checked without herdr is checked first.
func (m *Manager) Start(ctx context.Context, o StartOpts) (StartResult, error) {
	if err := workspace.ValidName(o.Task); err != nil {
		return StartResult{}, fmt.Errorf("task: %w", err)
	}
	if o.Isolate {
		return StartResult{}, ErrIsolationUnsupported
	}

	unlock, err := m.Store.Lock()
	if err != nil {
		return StartResult{}, err
	}
	defer func() { _ = unlock() }()

	w, err := m.Workspaces.Get(o.Workspace)
	if err != nil {
		return StartResult{}, err
	}
	agent := cmp.Or(o.Agent, w.DefaultAgent, defaultAgent)
	adapters := m.Adapters
	if adapters == nil {
		adapters = adapter.Builtin()
	}
	a, ok := adapters[agent]
	if !ok {
		return StartResult{}, fmt.Errorf("unknown agent %q", agent)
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
	var notes string
	if w.Notes != "" {
		if notes, err = workspace.ExpandPath(w.Notes); err != nil {
			return StartResult{}, err
		}
		if _, err := os.Stat(notes); err != nil {
			return StartResult{}, fmt.Errorf("notes file: %w", err)
		}
	}

	id := NewID()
	launch, err := a.Start(adapter.Spec{TaskID: id, Dirs: dirs, Notes: notes})
	if err != nil {
		return StartResult{}, err
	}
	env := append([]string{"MULTIROOT_TASK_ID=" + id}, envList(w.Env)...)
	env = append(env, launch.Env...)

	wsID, err := m.ensureWorkspace(ctx, w, false)
	if err != nil {
		return StartResult{}, err
	}
	tab, err := m.Herdr.CreateTab(ctx, wsID, herdr.CreateOpts{Cwd: dirs[0], Label: o.Task, Env: env})
	if err != nil {
		return StartResult{}, err
	}

	now := m.now()
	t := Task{
		ID:        id,
		Workspace: w.Name,
		Name:      o.Task,
		Agent:     agent,
		Dirs:      dirs,
		Herdr:     HerdrRef{WorkspaceID: wsID, TabID: tab.Tab.ID, PaneID: tab.RootPane.ID},
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := m.Herdr.RunInPane(ctx, t.Herdr.PaneID, adapter.ShellJoin(launch.Argv)); err != nil {
		return StartResult{}, m.closeAfter(ctx, t.Herdr.TabID, err)
	}
	err = m.Store.Update(func(st *State) error {
		st.Tasks = append(st.Tasks, t)
		return nil
	})
	if err != nil {
		return StartResult{}, m.closeAfter(ctx, t.Herdr.TabID, err)
	}

	res := StartResult{Task: t}
	if o.Focus {
		if err := m.Herdr.FocusTab(ctx, t.Herdr.TabID); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("task started, but its tab could not be focused: %v", err))
		}
	}
	if others := st.TasksIn(w.Name); len(others) > 0 {
		names := make([]string, len(others))
		for i, other := range others {
			names[i] = other.Name
		}
		res.Warnings = append(res.Warnings, fmt.Sprintf(
			"checkouts are shared with other task(s) %s; agents edit the same files", strings.Join(names, ", ")))
	}
	return res, nil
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

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

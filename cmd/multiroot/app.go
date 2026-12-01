package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
	"github.com/pvlltvk/herdr-multiroot/internal/xdg"
)

// app holds the stores every command works with.
type app struct {
	workspaces *workspace.Store
	tasks      *task.Store
}

func newApp() (*app, error) {
	config, err := xdg.ConfigDir()
	if err != nil {
		return nil, err
	}
	state, err := xdg.StateDir()
	if err != nil {
		return nil, err
	}
	return &app{
		workspaces: workspace.NewStore(filepath.Join(config, "workspaces")),
		tasks:      task.NewStore(state),
	}, nil
}

// manager builds the task manager. herdr is looked up here rather than in
// newApp so commands that do not need it work without herdr installed.
// A warning from selfPath, such as the stable copy being unusable, goes to
// warn: the manager still works, with this binary's own path.
func (a *app) manager(warn io.Writer) (*task.Manager, error) {
	h, err := herdr.New()
	if err != nil {
		return nil, err
	}
	data, err := xdg.DataDir()
	if err != nil {
		return nil, err
	}
	self, warning, err := selfPath()
	if err != nil {
		return nil, err
	}
	if warning != nil {
		_, _ = fmt.Fprintf(warn, "warning: %v\n", warning)
	}
	return &task.Manager{Store: a.tasks, Workspaces: a.workspaces, Herdr: h, WorktreeRoot: filepath.Join(data, "worktrees"), Sidebar: true, CallerPane: os.Getenv("HERDR_PANE_ID"), Self: self}, nil
}

// localManager is a task manager for commands that work without herdr; its
// Herdr is nil when herdr is not installed.
func (a *app) localManager() *task.Manager {
	h, _ := herdr.New()
	return &task.Manager{Store: a.tasks, Workspaces: a.workspaces, Herdr: h}
}

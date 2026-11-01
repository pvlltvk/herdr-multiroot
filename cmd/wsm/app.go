package main

import (
	"path/filepath"

	"github.com/pvlltvk/wsm/internal/task"
	"github.com/pvlltvk/wsm/internal/workspace"
	"github.com/pvlltvk/wsm/internal/xdg"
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

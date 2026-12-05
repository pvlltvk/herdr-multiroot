package main

import (
	"context"
	"maps"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/ui"
)

const version = "0.1.1"

func newRootCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "multiroot",
		Short:         "Multi-repo workspaces for herdr",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !isTerminal(os.Stdin) {
				return cmd.Help()
			}
			return runUI(cmd)
		},
	}
	cmd.SetVersionTemplate("multiroot {{.Version}}\n")
	cmd.AddCommand(newWsCmd(), newOpenCmd(), newStartCmd(), newLsCmd(), newBackupsCmd(), newFinishCmd(), newReopenCmd(), newPluginCmd(), newHookCmd())
	return cmd
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// runUI shows the tree of workspaces and tasks; it is what herdr's popup
// pane runs.
func runUI(cmd *cobra.Command) error {
	a, err := newApp()
	if err != nil {
		return err
	}
	m, err := a.manager(cmd.ErrOrStderr())
	if err != nil {
		return err
	}
	m.CallerTab = ui.ContextTabID(os.Getenv)
	home, _ := os.UserHomeDir()
	return ui.RunTree(ui.TreeOptions{
		Overview:              m.Overview,
		FocusedHerdrWorkspace: ui.ContextWorkspaceID(os.Getenv),
		RepoStates:            task.RepoStates,
		ReadPane:              m.Herdr.ReadPane,
		OpenWorkspace: func(ctx context.Context, name string) error {
			_, err := m.Open(ctx, name)
			return err
		},
		FocusTask:       m.FocusTask,
		Reopen:          m.Reopen,
		UpdateWorkspace: m.UpdateWorkspace,
		RemoveWorkspace: m.RemoveWorkspace,
		Finish:          m.Finish,
		CloseTab:        m.Herdr.CloseTab,
		Agents:          slices.Sorted(maps.Keys(adapter.Builtin())),
		Start:           m.Start,
		Create:          a.workspaces.Create,
		Dir:             ui.ContextDir(os.Getenv, os.Getwd),
		Home:            home,
	})
}

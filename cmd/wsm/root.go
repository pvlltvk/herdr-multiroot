package main

import (
	"context"
	"maps"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/pvlltvk/wsm/internal/adapter"
	"github.com/pvlltvk/wsm/internal/task"
	"github.com/pvlltvk/wsm/internal/ui"
)

const version = "0.1.0"

func newRootCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "wsm",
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
	cmd.SetVersionTemplate("wsm {{.Version}}\n")
	cmd.AddCommand(newWsCmd(), newOpenCmd(), newStartCmd(), newLsCmd(), newFinishCmd(), newPluginCmd())
	return cmd
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// runUI shows the start form; it is what herdr's popup pane runs.
func runUI(_ *cobra.Command) error {
	a, err := newApp()
	if err != nil {
		return err
	}
	list, err := a.workspaces.List()
	if err != nil {
		return err
	}
	return ui.RunStartForm(ui.StartFormOptions{
		Workspaces: list,
		Agents:     slices.Sorted(maps.Keys(adapter.Builtin())),
		Start: func(ctx context.Context, o task.StartOpts) (task.StartResult, error) {
			m, err := a.manager()
			if err != nil {
				return task.StartResult{}, err
			}
			return m.Start(ctx, o)
		},
	})
}

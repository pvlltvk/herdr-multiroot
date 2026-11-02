package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

func newStartCmd() *cobra.Command {
	var o task.StartOpts
	var noFocus, isolate bool
	cmd := &cobra.Command{
		Use:   "start <workspace> <task>",
		Short: "Start a task: open a tab and run the agent in it",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			m, err := a.manager()
			if err != nil {
				return err
			}
			o.Workspace, o.Task, o.Focus = args[0], args[1], !noFocus
			if isolate {
				o.Isolate = &isolate
			}
			res, err := m.Start(cmd.Context(), o)
			if err != nil {
				return err
			}
			for _, w := range res.Warnings {
				if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", w); err != nil {
					return err
				}
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Started task %s in workspace %s\n", o.Task, o.Workspace)
			return err
		},
	}
	cmd.Flags().StringVar(&o.Agent, "agent", "", "agent to run (default: the workspace default, then claude)")
	cmd.Flags().BoolVar(&isolate, "isolate", false, "give the task its own worktree in every repo")
	cmd.Flags().BoolVar(&noFocus, "no-focus", false, "do not focus the new tab")
	return cmd
}

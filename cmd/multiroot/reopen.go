package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

func newReopenCmd() *cobra.Command {
	var o task.ReopenOpts
	var noFocus bool
	cmd := &cobra.Command{
		Use:   "reopen <workspace> <task>",
		Short: "Bring back a task whose tab is closed or whose agent has stopped, resuming its conversation when known",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			m, err := a.manager(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			o.Workspace, o.Task, o.Focus = args[0], args[1], !noFocus
			res, err := m.Reopen(cmd.Context(), o)
			if err != nil {
				return err
			}
			for _, w := range res.Warnings {
				if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", w); err != nil {
					return err
				}
			}
			var msg string
			switch {
			case res.Action == task.ReopenResumed:
				msg = "Resumed task %s in workspace %s\n"
			case res.Action == task.ReopenStarted:
				msg = "Started a new agent for task %s in workspace %s\n"
			case o.Focus:
				msg = "Task %s in workspace %s is running; focused its tab\n"
			default:
				msg = "Task %s in workspace %s is already running\n"
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), msg, o.Task, o.Workspace)
			return err
		},
	}
	cmd.Flags().BoolVar(&o.Fresh, "fresh", false, "start a new agent even when the task's conversation could be resumed")
	cmd.Flags().BoolVar(&noFocus, "no-focus", false, "do not focus the task's tab")
	return cmd
}

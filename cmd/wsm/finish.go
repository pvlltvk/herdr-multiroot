package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newFinishCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "finish <workspace> <task>",
		Short: "Finish a task: close its tab and forget it",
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
			if err := m.Finish(cmd.Context(), args[0], args[1], force); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Finished task %s in workspace %s\n", args[1], args[0])
			return err
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "finish even if the agent is working or blocked")
	return cmd
}

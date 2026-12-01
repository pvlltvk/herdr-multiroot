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
			m, err := a.manager(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			res, err := m.Finish(cmd.Context(), args[0], args[1], force)
			for _, n := range res.Notes {
				if _, werr := fmt.Fprintln(cmd.OutOrStdout(), n); werr != nil {
					return werr
				}
			}
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Finished task %s in workspace %s\n", args[1], args[0]); err != nil {
				return err
			}
			if res.OwnTab == "" {
				return nil
			}
			return m.Herdr.CloseTab(cmd.Context(), res.OwnTab)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "finish even if the agent is working or blocked, or its worktrees have uncommitted work (saved under refs/multiroot-backup/ first)")
	return cmd
}

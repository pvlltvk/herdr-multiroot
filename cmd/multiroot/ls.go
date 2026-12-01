package main

import (
	"encoding/json"
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

type lsEntry struct {
	ID        string  `json:"id"`
	Workspace string  `json:"workspace"`
	Task      string  `json:"task"`
	Agent     string  `json:"agent"`
	Status    string  `json:"status"`
	Isolated  bool    `json:"isolated"`
	Branch    string  `json:"branch"`
	Herdr     lsHerdr `json:"herdr"`
}

type lsHerdr struct {
	WorkspaceID string `json:"workspace_id"`
	TabID       string `json:"tab_id"`
	PaneID      string `json:"pane_id"`
}

func newLsCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List tasks with their live status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			m, err := a.manager(cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			list, err := m.Status(cmd.Context())
			if err != nil {
				return err
			}
			if asJSON {
				return printLsJSON(cmd, list)
			}
			return printLsTable(cmd, list)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print tasks as a JSON array")
	return cmd
}

func printLsJSON(cmd *cobra.Command, list []task.Status) error {
	entries := make([]lsEntry, 0, len(list))
	for _, s := range list {
		entries = append(entries, lsEntry{
			ID: s.ID, Workspace: s.Workspace, Task: s.Name, Agent: s.Agent, Status: s.Status,
			Isolated: s.Isolated, Branch: s.Branch,
			Herdr: lsHerdr{WorkspaceID: s.Herdr.WorkspaceID, TabID: s.Herdr.TabID, PaneID: s.Herdr.PaneID},
		})
	}
	b, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(b))
	return err
}

func printLsTable(cmd *cobra.Command, list []task.Status) error {
	if len(list) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "No tasks yet. Start one with: multiroot start <workspace> <task>")
		return err
	}
	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "WORKSPACE\tTASK\tAGENT\tISOLATED\tSTATUS")
	for _, s := range list {
		isolated := ""
		if s.Isolated {
			isolated = "yes"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", s.Workspace, s.Name, s.Agent, isolated, s.Status)
	}
	return tw.Flush()
}

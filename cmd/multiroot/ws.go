package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/pvlltvk/herdr-multiroot/internal/task"
	"github.com/pvlltvk/herdr-multiroot/internal/workspace"
)

func newWsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ws",
		Short: "Manage workspaces (groups of repositories)",
	}
	cmd.AddCommand(newWsListCmd(), newWsAddCmd(), newWsImportCmd(), newWsRmCmd())
	return cmd
}

func newWsListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List workspaces",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			list, err := a.workspaces.List()
			if err != nil {
				return err
			}
			if len(list) == 0 {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), "No workspaces yet. Add one with: multiroot ws add <name> <repo-path>...")
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tREPOS\tAGENT\tPRIMARY")
			for _, w := range list {
				fmt.Fprintf(tw, "%s\t%d\t%s\t%s\n", w.Name, len(w.Repos), w.DefaultAgent, w.Primary().Path)
			}
			return tw.Flush()
		},
	}
}

func newWsAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <name> <repo-path>...",
		Short: "Add a workspace; the first repo is primary",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			w := workspace.Workspace{Name: args[0]}
			for _, p := range args[1:] {
				if !filepath.IsAbs(p) && p != "~" && !strings.HasPrefix(p, "~/") {
					if p, err = filepath.Abs(p); err != nil {
						return err
					}
				}
				w.Repos = append(w.Repos, workspace.Repo{Path: p})
			}
			return createWorkspace(cmd, a, w)
		},
	}
}

func newWsImportCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "import <file.code-workspace>",
		Short: "Add a workspace from a VS Code .code-workspace file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			w, err := workspace.Import(args[0], name)
			if err != nil {
				return err
			}
			return createWorkspace(cmd, a, w)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "workspace name (default: derived from the file name)")
	return cmd
}

func createWorkspace(cmd *cobra.Command, a *app, w workspace.Workspace) error {
	if err := a.workspaces.Create(cmd.Context(), w); err != nil {
		return err
	}
	_, err := fmt.Fprintf(cmd.OutOrStdout(), "Added workspace %s: %d repo(s), primary %s\n", w.Name, len(w.Repos), w.Primary().Path)
	return err
}

func newWsRmCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rm <name>",
		Short: "Remove a workspace (its repos are not touched)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			name := args[0]
			unlock, err := a.tasks.Lock()
			if err != nil {
				return err
			}
			defer func() { _ = unlock() }()
			st, err := a.tasks.Load()
			if err != nil {
				return err
			}
			if n := len(st.TasksIn(name)); n > 0 {
				return fmt.Errorf("workspace %s has %d task(s); finish them first", name, n)
			}
			if err := a.workspaces.Remove(name); err != nil {
				return err
			}
			err = a.tasks.Update(func(st *task.State) error {
				delete(st.Workspaces, name)
				return nil
			})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Removed workspace %s\n", name)
			return err
		},
	}
}

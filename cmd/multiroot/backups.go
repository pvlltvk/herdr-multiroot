package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/pvlltvk/herdr-multiroot/internal/adapter"
	"github.com/pvlltvk/herdr-multiroot/internal/task"
)

type backupEntry struct {
	Repo        string `json:"repo"`
	Dir         string `json:"dir"`
	Workspace   string `json:"workspace"`
	Task        string `json:"task"`
	Time        string `json:"time"`
	Files       int    `json:"files"`
	CommitsOnly bool   `json:"commits_only"`
	Ref         string `json:"ref"`
}

func newBackupsCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "backups [workspace]",
		Short: "List the work that forced finishes saved in the repos of a workspace, or of all",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			var ws string
			if len(args) > 0 {
				ws = args[0]
			}
			list, err := a.localManager().Backups(cmd.Context(), ws)
			if err != nil {
				return err
			}
			for _, w := range list.Warnings {
				if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", w); err != nil {
					return err
				}
			}
			if asJSON {
				return printBackupsJSON(cmd, list.Backups)
			}
			return printBackupsTable(cmd, list.Backups)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print backups as a JSON array")
	return cmd
}

func printBackupsJSON(cmd *cobra.Command, list []task.Backup) error {
	entries := make([]backupEntry, 0, len(list))
	for _, b := range list {
		e := backupEntry{
			Repo: b.Repo, Dir: b.Dir, Workspace: b.Workspace, Task: b.Task,
			Files: b.Files, CommitsOnly: b.CommitsOnly, Ref: b.Ref,
		}
		if !b.Time.IsZero() {
			e.Time = b.Time.Format("2006-01-02T15:04:05Z")
		}
		entries = append(entries, e)
	}
	out, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(out))
	return err
}

func printBackupsTable(cmd *cobra.Command, list []task.Backup) error {
	if len(list) == 0 {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), "no backups")
		return err
	}
	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "REPO\tTASK\tTIME\tFILES\tREF")
	for _, b := range list {
		name, at := b.Task, b.Time.Format("2006-01-02 15:04 UTC")
		if b.Time.IsZero() {
			name, at = "-", "-"
		}
		files := strconv.Itoa(b.Files)
		if b.CommitsOnly {
			files += " (commits only)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", b.Repo, name, at, files, b.Ref)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	git := adapter.ShellJoin([]string{"git", "-C", list[0].Dir})
	ref := adapter.ShellJoin([]string{list[0].Ref})
	_, err := fmt.Fprintf(cmd.OutOrStdout(), `
To use a backup, for example the first one:
  %[1]s show %[2]s --stat
  %[1]s checkout %[2]s -- <path>   restore one file into the work tree
  %[1]s branch <name> %[2]s
  %[1]s update-ref -d %[2]s   delete the backup
`, git, ref)
	return err
}

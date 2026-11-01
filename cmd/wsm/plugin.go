package main

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/pvlltvk/wsm/internal/herdr"
)

func newPluginCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "plugin",
		Short:  "Commands run by herdr",
		Hidden: true,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "open-ui",
		Short: "Open the wsm popup pane (the wsm.open action)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := herdr.New()
			if err != nil {
				return err
			}
			id := os.Getenv("HERDR_PLUGIN_ID")
			if id == "" {
				id = "wsm"
			}
			return c.OpenPluginPane(cmd.Context(), id, "ui")
		},
	})
	return cmd
}

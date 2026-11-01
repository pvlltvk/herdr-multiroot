package main

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/pvlltvk/herdr-multiroot/internal/herdr"
	"github.com/pvlltvk/herdr-multiroot/internal/xdg"
)

func newPluginCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "plugin",
		Short:  "Commands run by herdr",
		Hidden: true,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "open-ui",
		Short: "Open the multiroot popup pane (the multiroot.open action)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := herdr.New()
			if err != nil {
				return err
			}
			id := os.Getenv("HERDR_PLUGIN_ID")
			if id == "" {
				id = xdg.PluginID
			}
			return c.OpenPluginPane(cmd.Context(), id, "ui")
		},
	})
	return cmd
}

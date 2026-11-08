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
	cmd.AddCommand(&cobra.Command{
		Use:   "sidebar",
		Short: "Refresh multiroot's tokens in herdr's sidebar (run by the plugin's hooks)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := newApp()
			if err != nil {
				return err
			}
			m, err := a.manager()
			if err != nil {
				return err
			}
			return m.RefreshSidebar(cmd.Context(), hookWorkspace())
		},
	})
	return cmd
}

// hookWorkspace is the herdr workspace an event hook runs for. The startup
// hook, and a run by hand, get "" and refresh every workspace: herdr sets
// HERDR_WORKSPACE_ID for them too, to the focused one.
func hookWorkspace() string {
	if event := os.Getenv("HERDR_PLUGIN_EVENT"); event == "" || event == "startup" {
		return ""
	}
	return os.Getenv("HERDR_WORKSPACE_ID")
}

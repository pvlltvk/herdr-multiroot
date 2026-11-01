package main

import "github.com/spf13/cobra"

const version = "0.1.0"

func newRootCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "wsm",
		Short:         "Multi-repo workspaces for herdr",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	cmd.SetVersionTemplate("wsm {{.Version}}\n")
	return cmd
}

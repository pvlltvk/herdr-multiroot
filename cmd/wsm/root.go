package main

import (
	"bufio"
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

const version = "0.1.0"

func newRootCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "wsm",
		Short:         "Multi-repo workspaces for herdr",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !isTerminal(os.Stdin) {
				return cmd.Help()
			}
			return runUI(cmd)
		},
	}
	cmd.SetVersionTemplate("wsm {{.Version}}\n")
	cmd.AddCommand(newWsCmd(), newOpenCmd(), newStartCmd(), newLsCmd(), newFinishCmd(), newPluginCmd())
	return cmd
}

func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// runUI is a placeholder until the start form lands.
func runUI(cmd *cobra.Command) error {
	if _, err := fmt.Fprintln(cmd.OutOrStdout(), "wsm: press Enter to close"); err != nil {
		return err
	}
	_, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	return err
}

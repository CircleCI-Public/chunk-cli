package cmd

import (
	"github.com/spf13/cobra"
)

func newFactoryCmd() *cobra.Command {
	// Unknown flags are not whitelisted here: a flag meant for a subcommand
	// but written before it would consume the next word as its value, and
	// print help with exit code 0 instead of reporting the mistake.
	cmd := &cobra.Command{
		Use:   "factory",
		Short: "Plan changes and build them in factory",
		Long:  "Plan changes and build them in factory.\n\nFollow every plan live with 'chunk ui'.",
		RunE:  groupRunE,
	}
	cmd.AddCommand(newFactoryPlanCmd())
	cmd.AddCommand(newFactoryBootstrapCmd())
	cmd.AddCommand(newFactoryEnvironmentCmd())
	return cmd
}

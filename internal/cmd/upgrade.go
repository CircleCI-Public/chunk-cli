package cmd

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/CircleCI-Public/chunk-cli/internal/factorybin"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/upgrade"
)

// newUpgradeCmd builds `chunk upgrade`, which updates a stored factory and then
// chunk itself. A nil factoryCfg turns the factory step off.
func newUpgradeCmd(factoryCfg *factorybin.Config) *cobra.Command {
	return &cobra.Command{
		Use:   "upgrade",
		Short: "Upgrade chunk to the latest version",
		RunE: func(cmd *cobra.Command, _ []string) error {
			streams := iostream.FromCmd(cmd)

			apiBase := os.Getenv("GITHUB_API_URL")
			if apiBase == "" {
				apiBase = "https://api.github.com"
			}

			installPath := os.Getenv("CHUNK_INSTALL_PATH")
			if installPath == "" {
				execPath, err := os.Executable()
				if err != nil {
					return fmt.Errorf("find executable: %w", err)
				}
				execPath, err = filepath.EvalSymlinks(execPath)
				if err != nil {
					return fmt.Errorf("resolve executable path: %w", err)
				}
				installPath = execPath
			}

			// Both updates run and each failure is reported by name: factory's
			// first, then chunk's, so a failed one does not hide the other.
			var errs []error
			if factoryCfg != nil {
				version, changed, err := factorybin.Update(cmd.Context(), *factoryCfg)
				switch {
				case err != nil:
					errs = append(errs, fmt.Errorf("update factory: %w", err))
				case version != "" && changed:
					_, _ = fmt.Fprintf(streams.Out, "Updated factory to %s\n", version)
				case version != "":
					_, _ = fmt.Fprintf(streams.Out, "factory is up to date (%s)\n", version)
				}
			}
			if err := upgrade.Run(streams.Out, http.DefaultClient, apiBase, installPath); err != nil {
				errs = append(errs, fmt.Errorf("upgrade chunk: %w", err))
			}
			return errors.Join(errs...)
		},
	}
}

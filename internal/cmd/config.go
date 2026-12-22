package cmd

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/ui"
)

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:                "config",
		Short:              "Manage configuration",
		RunE:               groupRunE,
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
	}
	cmd.AddCommand(newConfigShowCmd())
	cmd.AddCommand(newConfigSetCmd())
	cmd.AddCommand(newConfigUnsetCmd())
	return cmd
}

func newConfigShowCmd() *cobra.Command {
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "show",
		Short: "Display resolved configuration",
		RunE: func(cmd *cobra.Command, _ []string) error {
			io := iostream.FromCmd(cmd)
			insecureStorage, _ := cmd.Flags().GetBool("insecure-storage")
			rc, resolveErr := config.Resolve("", "", insecureStorage)
			if resolveErr != nil {
				io.ErrPrintln(ui.Warning(fmt.Sprintf("Could not load config: %v", resolveErr)))
			}

			workDir, wdErr := os.Getwd()
			if wdErr != nil {
				return wdErr
			}
			orgID, orgIDSource := config.ResolveOrgID(workDir)

			userCfg, userCfgErr := config.Load()
			if userCfgErr != nil {
				io.ErrPrintln(ui.Warning(fmt.Sprintf("Could not load config: %v", userCfgErr)))
			}
			telemetryEnabled := config.IsTelemetry(userCfg)

			if jsonOut {
				type configEntry struct {
					Value  string `json:"value"`
					Source string `json:"source,omitempty"`
				}
				type configOutput struct {
					Model            configEntry `json:"model"`
					AnthropicAPIKey  configEntry `json:"anthropicAPIKey"`
					CircleCIToken    configEntry `json:"circleCIToken"`
					GitHubToken      configEntry `json:"gitHubToken"`
					OrgID            configEntry `json:"orgID"`
					Telemetry        bool        `json:"telemetry"`
					Notifications    bool        `json:"notifications"`
					AutoLaunchDaemon bool        `json:"autoLaunchDaemon"`
				}
				maskOrEmpty := func(key string) string {
					if key == "" {
						return ""
					}
					return config.MaskKey(key)
				}
				return iostream.PrintJSON(io.Out, configOutput{
					Model:            configEntry{Value: rc.Model, Source: rc.ModelSource},
					AnthropicAPIKey:  configEntry{Value: maskOrEmpty(rc.AnthropicAPIKey), Source: rc.AnthropicAPIKeySource},
					CircleCIToken:    configEntry{Value: maskOrEmpty(rc.CircleCIToken), Source: rc.CircleCITokenSource},
					GitHubToken:      configEntry{Value: maskOrEmpty(rc.GitHubToken), Source: rc.GitHubTokenSource},
					OrgID:            configEntry{Value: orgID, Source: orgIDSource},
					Telemetry:        telemetryEnabled,
					Notifications:    userCfg.Notifications,
					AutoLaunchDaemon: userCfg.AutoLaunchDaemon,
				})
			}

			w := 20
			io.Printf("%s %s %s\n", ui.Label("model:", w), rc.Model, ui.Dim("("+rc.ModelSource+")"))

			if rc.AnthropicAPIKey != "" {
				io.Printf("%s %s %s\n", ui.Label("anthropicAPIKey:", w), config.MaskKey(rc.AnthropicAPIKey), ui.Dim("("+rc.AnthropicAPIKeySource+")"))
			} else {
				io.Printf("%s %s\n", ui.Label("anthropicAPIKey:", w), ui.Dim("(not set)"))
			}

			if rc.CircleCIToken != "" {
				io.Printf("%s %s %s\n", ui.Label("circleCIToken:", w), config.MaskKey(rc.CircleCIToken), ui.Dim("("+rc.CircleCITokenSource+")"))
			} else {
				io.Printf("%s %s\n", ui.Label("circleCIToken:", w), ui.Dim("(not set)"))
			}

			if rc.GitHubToken != "" {
				io.Printf("%s %s %s\n", ui.Label("gitHubToken:", w), config.MaskKey(rc.GitHubToken), ui.Dim("("+rc.GitHubTokenSource+")"))
			} else {
				io.Printf("%s %s\n", ui.Label("gitHubToken:", w), ui.Dim("(not set)"))
			}

			if orgID != "" {
				io.Printf("%s %s %s\n", ui.Label("orgID:", w), orgID, ui.Dim("("+orgIDSource+")"))
			} else {
				io.Printf("%s %s\n", ui.Label("orgID:", w), ui.Dim("(not set)"))
			}

			io.Printf("%s %v\n", ui.Label("telemetry:", w), telemetryEnabled)
			io.Printf("%s %v\n", ui.Label("notifications:", w), userCfg.Notifications)
			io.Printf("%s %v\n", ui.Label("autoLaunchDaemon:", w), userCfg.AutoLaunchDaemon)

			return nil
		},
	}

	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output as JSON")

	return cmd
}

func newConfigSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Set a config value",
		Long: "Set a config value. Use 'chunk auth set <provider>' to store credentials with validation.\n\n" +
			"User keys: model, useSSHIdentityFile, telemetry, notifications, autoLaunchDaemon\n" +
			"Project keys: orgID, validation.sidecarImage, asyncValidate, asyncValidateMaxLines,\n" +
			"asyncValidateWorktree, asyncValidateInert, asyncValidateBlocking\n\n" +
			"The two rule lists are comma-separated, each entry an extension (\".sql\") or an\n" +
			"exact file name (\"NOTICE\"). Pass an empty string to clear one.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			io := iostream.FromCmd(cmd)
			key, value := args[0], args[1]

			if config.ValidProjectConfigKeys[key] {
				workDir, err := os.Getwd()
				if err != nil {
					return err
				}
				projCfg, err := config.LoadProjectConfig(workDir)
				if err != nil {
					projCfg = &config.ProjectConfig{}
				}
				switch key {
				case "orgID":
					projCfg.OrgID = value
				case "validation.sidecarImage":
					if projCfg.Validation == nil {
						projCfg.Validation = &config.ValidationConfig{}
					}
					projCfg.Validation.SidecarImage = value
				case "asyncValidate":
					if !validAsyncValidateModes[value] {
						return &userError{
							msg:    fmt.Sprintf("%q is not a background validation mode.", value),
							detail: "Supported modes: auto, always, never.",
							errMsg: fmt.Sprintf("invalid asyncValidate %q", value),
						}
					}
					projCfg.AsyncValidate = value
				case "asyncValidateMaxLines":
					n, convErr := strconv.Atoi(value)
					if convErr != nil || n < 0 {
						return &userError{
							msg:    fmt.Sprintf("%q is not a line count.", value),
							detail: "Pass a whole number of lines, or 0 for the built-in default.",
							errMsg: fmt.Sprintf("invalid asyncValidateMaxLines %q", value),
						}
					}
					projCfg.AsyncValidateMaxLines = n
				case "asyncValidateWorktree":
					b, convErr := strconv.ParseBool(value)
					if convErr != nil {
						return &userError{
							msg:    fmt.Sprintf("%q is not true or false.", value),
							errMsg: fmt.Sprintf("invalid asyncValidateWorktree %q", value),
						}
					}
					projCfg.AsyncValidateWorktree = b
				case "asyncValidateInert":
					projCfg.AsyncValidateInert = splitRuleList(value)
				case "asyncValidateBlocking":
					projCfg.AsyncValidateBlocking = splitRuleList(value)
				default:
					return fmt.Errorf("internal: unhandled project config key %q", key)
				}
				// Checked here so a rejected rule reads as the mistake it is, rather
				// than arriving wrapped in a save failure that suggests looking at
				// file permissions.
				if invalid := projCfg.Validate(); invalid != nil {
					return &userError{
						msg:    fmt.Sprintf("Could not set %s.", key),
						detail: invalid.Error(),
						errMsg: invalid.Error(),
					}
				}
				if err := config.SaveProjectConfig(workDir, projCfg); err != nil {
					return &userError{msg: "Could not save project configuration.", suggestion: configFilePermHint, err: err}
				}
				io.Printf("%s\n", ui.Success(fmt.Sprintf("Set %s to %s", key, value)))
				return nil
			}

			if !config.ValidConfigKeys[key] {
				return &userError{
					msg:    fmt.Sprintf("Unknown config key: %q.", key),
					detail: "Supported keys: model, useSSHIdentityFile, telemetry, notifications, autoLaunchDaemon, orgID, validation.sidecarImage, asyncValidate, asyncValidateMaxLines, asyncValidateWorktree, asyncValidateInert, asyncValidateBlocking.",
					errMsg: fmt.Sprintf("unknown config key %q", key),
				}
			}

			cfg, err := config.Load()
			if err != nil {
				return &userError{msg: msgCouldNotLoadConfig, suggestion: configFilePermHint, err: err}
			}

			switch key {
			case "model":
				cfg.Model = value
			case "telemetry":
				b, err := parseBoolValue("telemetry", value)
				if err != nil {
					return err
				}
				cfg.Telemetry = &b
			case "notifications":
				b, err := parseBoolValue("notifications", value)
				if err != nil {
					return err
				}
				cfg.Notifications = b
			case "autoLaunchDaemon":
				b, err := parseBoolValue("autoLaunchDaemon", value)
				if err != nil {
					return err
				}
				cfg.AutoLaunchDaemon = b
			}

			if err := config.Save(cfg); err != nil {
				return &userError{msg: "Could not save configuration.", suggestion: configFilePermHint, err: err}
			}

			io.Printf("%s\n", ui.Success(fmt.Sprintf("Set %s to %s", key, value)))
			return nil
		},
	}
}

func newConfigUnsetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "unset <key>",
		Short: "Remove a project config value",
		Long: "Remove a key from .chunk/config.json, leaving every other key as it is.\n" +
			"Removing a key that is not set does nothing.\n\n" +
			"Keys: " + projectConfigKeyList(),
		Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			io := iostream.FromCmd(cmd)
			key := args[0]
			if config.ValidConfigKeys[key] {
				return &userError{
					code:     "command.invalid_args",
					msg:      fmt.Sprintf("%s is a user setting, which config unset does not remove.", key),
					detail:   "Supported keys: " + projectConfigKeyList() + ".",
					exitCode: ExitBadArgs,
					errMsg:   fmt.Sprintf("config key %q is not a project key", key),
				}
			}
			if !config.ValidProjectConfigKeys[key] {
				return &userError{
					code:     "command.invalid_args",
					msg:      fmt.Sprintf("Unknown config key: %q.", key),
					detail:   "Supported keys: " + projectConfigKeyList() + ".",
					exitCode: ExitBadArgs,
					errMsg:   fmt.Sprintf("unknown config key %q", key),
				}
			}
			workDir, err := os.Getwd()
			if err != nil {
				return err
			}
			removed, err := config.UnsetProjectConfigKey(workDir, key)
			if err != nil {
				return &userError{msg: "Could not update .chunk/config.json.", detail: err.Error(), err: err}
			}
			if !removed {
				io.Printf("%s is not set in .chunk/config.json\n", key)
				return nil
			}
			io.Printf("%s\n", ui.Success("Unset "+key))
			return nil
		},
	}
}

// projectConfigKeyList names the keys config unset accepts.
func projectConfigKeyList() string {
	return strings.Join(slices.Sorted(maps.Keys(config.ValidProjectConfigKeys)), ", ")
}

func parseBoolValue(key, value string) (bool, error) {
	switch value {
	case "true", "1":
		return true, nil
	case "false", "0":
		return false, nil
	default:
		return false, &userError{
			msg:    fmt.Sprintf("Invalid value %q for %s.", value, key),
			detail: "Accepted values: true, false.",
			errMsg: fmt.Sprintf("invalid boolean value %q", value),
		}
	}
}

// validAsyncValidateModes are the values "config set asyncValidate" accepts.
var validAsyncValidateModes = map[string]bool{
	config.AsyncValidateAuto:   true,
	config.AsyncValidateAlways: true,
	config.AsyncValidateNever:  true,
}

// splitRuleList parses a comma-separated inert or blocking list. An empty value
// clears the list, which is the only way to undo one from the CLI.
func splitRuleList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	rules := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			rules = append(rules, p)
		}
	}
	return rules
}

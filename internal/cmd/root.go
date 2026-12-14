package cmd

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/spf13/cobra"

	"github.com/CircleCI-Public/chunk-cli/internal/chunkd"
	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/factorybin"
	"github.com/CircleCI-Public/chunk-cli/internal/session"
	"github.com/CircleCI-Public/chunk-cli/internal/telemetry"
	"github.com/CircleCI-Public/chunk-cli/internal/upgrade"
	"github.com/CircleCI-Public/chunk-cli/internal/version"
)

type updateCheckKey struct{}

// writeKey is the Segment write key for chunk-cli's usage telemetry. Segment write keys are not secret; they only allow sending
// events, not reading data, so checking it into git, as circleci-cli does
// (see internal/cmd/root/root.go there), is safe.
//
// Events sent with this key are tagged as chunk-cli invocations via
// Meta.toContext's App.Name ("chunk-cli") in internal/telemetry/telemetry.go,
// so they stay distinguishable from circleci-cli's own telemetry even if
// both ever land in the same Segment workspace.
const writeKey = "AbgkrgN4cbRhAVEwlzMkHbwvrXnxHh35"

// NewRootCmd builds the chunk command tree. factoryCfg configures the factory
// step of the update check and `chunk upgrade`; a nil pointer turns that step
// off, which is what tests pass so they never touch a stored factory or S3.
func NewRootCmd(version string, factoryCfg *factorybin.Config) *cobra.Command {
	cobra.EnableTraverseRunHooks = true

	rootCmd := &cobra.Command{
		Use:           "chunk",
		Short:         "Hand work to agents and review it before you push",
		Version:       version,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			if id := session.IDFromEnv(); id != "" && session.IDFromCtx(cmd.Context()) == "" {
				cmd.SetContext(session.WithID(cmd.Context(), id))
			}
			if err := setupTelemetry(cmd, version); err != nil {
				return err
			}
			startUpdateCheck(cmd, factoryCfg)
			return maybeAutoLaunchDaemon(cmd)
		},
		// Telemetry is flushed by ExecuteRoot, not here: cobra skips the
		// post-run hooks when RunE returns an error.
		PersistentPostRunE: func(cmd *cobra.Command, _ []string) error {
			printUpdateNotice(cmd)
			return nil
		},
	}
	rootCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return newUserError(err.Error()).
			withCode("command.invalid_flags").
			withExitCode(ExitBadArgs).
			withoutDetail()
	})

	rootCmd.SetHelpTemplate(`{{if .HasParent}}{{with (or .Long .Short)}}{{. | trimTrailingWhitespaces}}

{{end}}{{if or .Runnable .HasSubCommands}}{{.UsageString}}{{end}}{{else}}{{.Short}}

Start here
  chunk init                 Set up this project (config, sandbox, review prompts)
  chunk factory plan         Plan a change with Claude; factory then builds it
  chunk ui                   Plan and follow your factory flows. Keep it open.

Other commands
{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}  {{rpad .Name .NamePadding}} {{.Short}}
{{end}}{{end}}
Run 'chunk commands' to list every command.

Usage:
  {{.CommandPath}} [command]

Flags:
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}
{{end}}
Environment Variables:
  CIRCLECI_TOKEN                  CircleCI API token (also: CIRCLE_TOKEN)
  ANTHROPIC_API_KEY               Anthropic API key
  GITHUB_TOKEN                    GitHub personal access token
  CIRCLECI_ORG_ID                 CircleCI organization ID
  CODE_REVIEW_CLI_MODEL           Claude model override
  CIRCLECI_BASE_URL               CircleCI API URL [default: https://circleci.com]
  ANTHROPIC_BASE_URL              Anthropic API URL [default: https://api.anthropic.com]
  GITHUB_API_URL                  GitHub API URL [default: https://api.github.com]
  CHUNK_SESSION_ID                Agent session identity; keeps parallel sessions on separate sidecar pools
                                  (read from CLAUDE_CODE_SESSION_ID when unset)
  NO_COLOR                        Disable colored output
  CI                              Disable interactive prompts (set by most CI systems); also disables telemetry
  CHUNK_NO_TELEMETRY              Disable usage telemetry (any non-empty value)
  NO_ANALYTICS                    Disable usage telemetry (any non-empty value)
  DO_NOT_TRACK                    Disable usage telemetry (any non-empty value)

Configuration:
  ~/.config/chunk/config.json     User credentials and settings ($XDG_CONFIG_HOME/chunk/config.json)
  .chunk/config.json              Project settings (per repository)
  .chunk/run.json                 Task run configuration (chunk task config)
`)

	rootCmd.AddCommand(newInitCmd())
	rootCmd.AddCommand(newAuthCmd())
	rootCmd.AddCommand(newOrgCmd())
	rootCmd.AddCommand(newConfigCmd())
	rootCmd.AddCommand(newSkillCmd())
	rootCmd.AddCommand(newCompletionCmd())
	rootCmd.AddCommand(newManCmd())
	rootCmd.AddCommand(newSidecarCmd())
	rootCmd.AddCommand(newPruneCmd())
	rootCmd.AddCommand(newTaskCmd())
	rootCmd.AddCommand(newValidateCmd())
	rootCmd.AddCommand(newSignoffCmd())
	rootCmd.AddCommand(newMutateCmd())
	rootCmd.AddCommand(newReviewCmd())
	rootCmd.AddCommand(newFactoryCmd())
	rootCmd.AddCommand(newConflictsCmd())
	rootCmd.AddCommand(newUpgradeCmd())
	rootCmd.AddCommand(newReceiveTelemetryCmd())
	rootCmd.AddCommand(newUICmd())
	rootCmd.AddCommand(newDaemonCmd())

	rootCmd.AddCommand(newCommandsCmd())

	rootCmd.PersistentFlags().Bool("insecure-storage", false, "do not use the system's secure storage for storing tokens")
	_ = rootCmd.PersistentFlags().MarkHidden("insecure-storage")

	rootCmd.PersistentFlags().Bool("daemon", false, "auto-launch the chunk daemon for this run even if autoLaunchDaemon is disabled")
	rootCmd.PersistentFlags().Bool("no-daemon", false, "skip the chunk daemon for this run even if autoLaunchDaemon is enabled")

	telemetry.RecordForSubcommands(rootCmd)

	return rootCmd
}

// agentExtra returns a non-nil Extra map only when a coding agent is detected,
// so that no "agent" trait is forwarded for users not running inside one.
func agentExtra() map[string]any {
	agent := telemetry.DetectCodingAgent()
	if agent == "" {
		return nil
	}
	return map[string]any{"agent": agent}
}

// ExecuteRoot runs rootCmd and flushes buffered telemetry whether or not the
// command succeeds.
//
// The flush cannot live in PersistentPostRunE: cobra returns as soon as RunE
// reports an error and never reaches its post-run hooks, so every failed
// invocation would drop the events it buffered. A lost command_invocation is
// only a missing row, but an auth flow prompted mid-command also buffers the
// identify that joins the user's pre-auth events to them — and that is sent
// once, on the run that logs in. If the command then fails, nothing re-sends
// it and the anonymous half of the journey stays orphaned for good.
func ExecuteRoot(rootCmd *cobra.Command) error {
	// The sender lives on the context of the command cobra actually resolved,
	// which ExecuteC returns; rootCmd's own context does not carry it.
	executed, err := rootCmd.ExecuteC()
	if executed == nil {
		executed = rootCmd
	}
	if ctx := executed.Context(); ctx != nil {
		_ = telemetry.FromContext(ctx).Close()
	}
	return err
}

// setupTelemetry resolves the user's telemetry preference and attaches a
// telemetry.Sender to cmd's context so RecordNow can report a
// command_invocation event once the command finishes.
func setupTelemetry(cmd *cobra.Command, version string) error {
	if telemetry.IsTelemetryDisabled(cmd) {
		return nil
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	optedIn := config.IsTelemetry(cfg)
	// testing.Testing() guards against re-exec'ing os.Executable() as a
	// "receive-telemetry" subprocess when the running binary is a `go test`
	// binary: that binary has no such subcommand, so it silently re-runs its
	// entire test suite instead, which can itself trigger more sends and
	// spawn runaway recursive subprocesses.
	send := optedIn && writeKey != "" && !testing.Testing()

	var instanceID uuid.UUID
	var sessionTrackingID uuid.UUID
	if optedIn {
		instanceID, err = config.EnsureInstanceID()
		if err != nil {
			return err
		}
		if sid := session.IDFromEnv(); sid != "" {
			sessionTrackingID = config.SessionTrackingID(sid)
		}
	}

	executable, err := os.Executable()
	if err != nil {
		executable = "chunk"
	}

	// Only gather host info when telemetry will actually be sent. Skipping
	// it for telemetry-disabled commands (e.g. completion generation) avoids
	// gopsutil's ioreg lookup, which fails under a restricted PATH such as
	// Homebrew's sanitized completion-generation environment.
	var osName, osVersion, kernelArch, platformFamily string
	if optedIn && !telemetry.IsTelemetryDisabled(cmd) {
		if info, _ := host.InfoWithContext(cmd.Context()); info != nil {
			osName, osVersion, kernelArch, platformFamily = info.OS, info.PlatformVersion, info.KernelArch, info.PlatformFamily
		}
	}

	tc, err := telemetry.NewSender(telemetry.Config{
		Send:     send,
		Log:      optedIn && os.Getenv("CHUNK_TELEMETRY_LOG") != "",
		WriteKey: writeKey,
		Binary:   executable,
		Metadata: telemetry.Meta{
			Version:           version,
			InstanceID:        instanceID,
			SessionTrackingID: sessionTrackingID,
			UserID:            config.GetUserID(),
			OSName:            osName,
			OSVersion:         osVersion,
			KernelArch:        kernelArch,
			PlatformFamily:    platformFamily,
			Extra:             agentExtra(),
		},
	})
	if err != nil {
		return err
	}

	cmd.SetContext(telemetry.WithSender(cmd.Context(), tc))
	return nil
}

// noUpdateCheckCommands are commands that must not run the update check.
// Completion helpers run on every TAB press and receive-telemetry is re-execed
// by every chunk invocation, so checking there would burn through GitHub's
// unauthenticated rate limit; upgrade would compare against the version it is
// replacing; watch renders its own notice in the TUI footer; and the daemon
// has no terminal to print one to.
var noUpdateCheckCommands = map[string]bool{
	cobra.ShellCompRequestCmd:       true,
	cobra.ShellCompNoDescRequestCmd: true,
	"completion":                    true,
	"receive-telemetry":             true,
	"upgrade":                       true,
	uiCmdName:                       true,
	chunkd.DaemonSubcommand:         true,
}

// skipUpdateCheck reports whether cmd, or any command it is nested under, is
// in noUpdateCheckCommands.
func skipUpdateCheck(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if noUpdateCheckCommands[c.Name()] {
			return true
		}
	}
	return false
}

// startUpdateCheck launches a background goroutine to check for a newer
// version. The result is sent on a buffered channel stored in the context so
// printUpdateNotice can read it after the command completes.
//
// With a factory config it also starts factory's daily check in a goroutine of
// its own. That one prints its ready line itself if it finishes first, and is
// simply cut off if the command exits first: the retry window it claimed lets
// the next command try again.
func startUpdateCheck(cmd *cobra.Command, factoryCfg *factorybin.Config) {
	if skipUpdateCheck(cmd) {
		return
	}
	ch := make(chan string, 1)
	cmd.SetContext(context.WithValue(cmd.Context(), updateCheckKey{}, ch))

	go func() { ch <- upgrade.Check() }()
	if factoryCfg != nil {
		ctx, stderr := cmd.Context(), cmd.ErrOrStderr()
		go func() { _ = factorybin.CheckDaily(ctx, *factoryCfg, stderr) }()
	}
}

// noAutoLaunchCommands lists commands for which the auto-launch daemon check is
// skipped: completion helpers (called on every TAB press), the daemon itself,
// and commands that manage the daemon directly (watch starts it on its own).
var noAutoLaunchCommands = map[string]bool{
	cobra.ShellCompRequestCmd:       true,
	cobra.ShellCompNoDescRequestCmd: true,
	"completion":                    true,
	"receive-telemetry":             true,
	uiCmdName:                       true,
	chunkd.DaemonSubcommand:         true,
}

// shouldAutoLaunch reports whether the chunk daemon should be auto-launched
// for cmd. It checks (in order): the skip list, --no-daemon, --daemon, and
// finally the autoLaunchDaemon user setting.
func shouldAutoLaunch(cmd *cobra.Command) bool {
	for c := cmd; c != nil; c = c.Parent() {
		if noAutoLaunchCommands[c.Name()] {
			return false
		}
	}
	if noDaemon, err := cmd.Flags().GetBool("no-daemon"); err == nil && noDaemon {
		return false
	}
	if daemon, err := cmd.Flags().GetBool("daemon"); err == nil && daemon {
		return true
	}
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	return cfg.AutoLaunchDaemon
}

// maybeAutoLaunchDaemon starts the chunk daemon if autoLaunchDaemon is
// configured (or --daemon is passed) and the command is not excluded. When
// --daemon was passed explicitly, a startup failure is returned so the user
// sees it; otherwise errors are silently ignored because the daemon is an
// optimization and every command works correctly without it.
func maybeAutoLaunchDaemon(cmd *cobra.Command) error {
	if !shouldAutoLaunch(cmd) {
		return nil
	}
	err := chunkd.EnsureRunning()
	if err == nil {
		return nil
	}
	if daemon, flagErr := cmd.Flags().GetBool("daemon"); flagErr == nil && daemon {
		return fmt.Errorf("start chunk daemon: %w", err)
	}
	return nil
}

// printUpdateNotice prints a notice to stderr if the background check has
// already found a newer version. It never waits: with a warm cache the check is
// a single file read and has long since finished, and on the once-a-day fetch
// the notice is worth less than the delay it would cost every command. A fetch
// still in flight is simply dropped — it claims the cache window before making
// its request, so the notice lands on a later invocation instead.
func printUpdateNotice(cmd *cobra.Command) {
	ch, ok := cmd.Context().Value(updateCheckKey{}).(chan string)
	if !ok {
		return
	}
	var latest string
	select {
	case latest = <-ch:
	default:
		return
	}
	if latest == "" {
		return
	}

	// Release tags carry a "v" and the ldflags version does not, so the running
	// version gets one to read as the same kind of thing as the tag beside it.
	current := "v" + strings.TrimPrefix(version.Value, "v")
	w := cmd.ErrOrStderr()
	_, _ = fmt.Fprintf(w, "\nA new version of chunk is available: %s → %s\n", current, latest)
	if notes := upgrade.NoticeChangelog(latest); notes != "" {
		_, _ = fmt.Fprintf(w, "\nWhat's new:\n%s\n", notes)
	}
	_, _ = fmt.Fprintf(w, "\nRun: %s\nFull changelog: %s\n", upgrade.SelfUpgradeCommand(), upgrade.ReleaseURL(latest))
}

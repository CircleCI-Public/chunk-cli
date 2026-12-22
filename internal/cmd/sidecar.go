package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"

	petname "github.com/dustinkirkland/golang-petname"
	"github.com/spf13/cobra"

	"github.com/CircleCI-Public/chunk-cli/envbuilder"
	"github.com/CircleCI-Public/chunk-cli/internal/chunkd"
	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/eventlog"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/sidecar"
	"github.com/CircleCI-Public/chunk-cli/internal/telemetry"
	"github.com/CircleCI-Public/chunk-cli/internal/ui"
)

func randomSidecarName() string {
	return petname.Generate(3, "-")
}

const cmdList = "list"

func newSidecarCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:                "sidecar",
		Short:              "Manage sidecars",
		PersistentPreRunE:  refuseEmptySidecarID,
		RunE:               groupRunE,
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
	}

	cmd.AddCommand(newSidecarListCmd())
	cmd.AddCommand(newSidecarCreateCmd())
	cmd.AddCommand(newSidecarDeleteCmd())
	cmd.AddCommand(newSidecarExecCmd())
	cmd.AddCommand(newSidecarLogsCmd())
	cmd.AddCommand(newSidecarAddSSHKeyCmd())
	cmd.AddCommand(newSidecarSSHCmd())
	cmd.AddCommand(newSidecarSyncCmd())
	cmd.AddCommand(newSidecarEnvCmd())
	cmd.AddCommand(newSidecarBuildCmd())
	cmd.AddCommand(newSidecarUseCmd())
	cmd.AddCommand(newSidecarCurrentCmd())
	cmd.AddCommand(newSidecarForgetCmd())
	cmd.AddCommand(newSidecarSnapshotCmd())
	cmd.AddCommand(newSidecarSetupCmd())

	return cmd
}

// refuseEmptySidecarID refuses --sidecar-id "" on every command under sidecar,
// where it would otherwise read as "the active sidecar": it is usually an unset
// shell variable.
func refuseEmptySidecarID(cmd *cobra.Command, _ []string) error {
	f := cmd.Flags().Lookup("sidecar-id")
	if f == nil || !f.Changed || f.Value.String() != "" {
		return nil
	}
	return newUserError("--sidecar-id is empty.").
		withCode("command.invalid_args").
		withSuggestion("Pass a sidecar ID, or leave --sidecar-id out to use the active sidecar.").
		withExitCode(ExitBadArgs).
		withoutDetail()
}

// resolveSidecarID fills in sidecarID from the active sidecar file if it is empty.
func resolveSidecarID(ctx context.Context, sidecarID *string) error {
	if *sidecarID != "" {
		return nil
	}
	active, err := sidecar.LoadActive(ctx)
	if err != nil {
		return &userError{msg: msgCouldNotLoadSidecar, suggestion: configFilePermHint, err: err}
	}
	if active == nil {
		return &userError{
			msg:        "No active sidecar is set.",
			suggestion: "Pass --sidecar-id, or run 'chunk sidecar use <id>' or 'chunk sidecar create'.",
			errMsg:     "no active sidecar and --sidecar-id not provided",
		}
	}
	*sidecarID = active.ID()
	return nil
}

func shortSessionID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// resolveOrgID returns orgID from the flag, then delegates to
// config.ResolveOrgID for the env-vs-project-config precedence, and finally
// calls pickOrg as a last resort (e.g. to present a TUI picker).
func resolveOrgID(orgID, workDir string, pickOrg func() (string, error)) (string, error) {
	if orgID != "" {
		return orgID, nil
	}
	if v, _ := config.ResolveOrgID(workDir); v != "" {
		return v, nil
	}
	return pickOrg()
}

// orgSource names where resolveOrgID would have taken the org ID from, for use
// in error messages. It mirrors resolveOrgID's precedence and must be kept in
// step with it. An empty result means the picker supplied the value, which for
// a single-collaboration account happens without prompting.
func orgSource(orgID, workDir string) string {
	if orgID != "" {
		return "--org-id"
	}
	_, source := config.ResolveOrgID(workDir)
	return source
}

func orgPicker(ctx context.Context, client *circleci.Client, tokenSource string, streams iostream.Streams) func() (string, error) {
	return func() (string, error) {
		collabs, err := client.ListCollaborations(ctx)
		if err != nil {
			if err := notAuthorized("list organizations", tokenSource, err); err != nil {
				return "", err
			}
			return "", &userError{
				msg:        msgListOrgsFailed,
				suggestion: "Pass --org-id or check your network connection.",
				err:        err,
			}
		}
		if len(collabs) == 0 {
			return createFirstOrg(ctx, client, tokenSource, streams)
		}
		if len(collabs) == 1 {
			return collabs[0].ID, nil
		}
		if nonInteractive() {
			return "", &userError{
				msg:        msgOrgNoTTY,
				suggestion: "Run 'chunk org list' to find your org ID, then set it with 'chunk config set orgID <id>' or pass --org-id.",
				err:        ui.ErrNoTTY,
			}
		}
		labels := make([]string, len(collabs))
		for i, c := range collabs {
			labels[i] = fmt.Sprintf("%s/%s", c.VcsType, c.Name)
		}
		idx, err := ui.SelectFromList("Select an organization:", labels)
		if err != nil {
			if errors.Is(err, ui.ErrNoTTY) {
				// hideDetail: the wrapped error is "no interactive terminal
				// available", which the message already says in full.
				return "", &userError{
					msg:        msgOrgNoTTY,
					suggestion: "Run 'chunk org list' to find your org ID, then set it with 'chunk config set orgID <id>' or pass --org-id.",
					err:        err,
					hideDetail: true,
				}
			}
			return "", &userError{msg: "Could not select an organization.", suggestion: "Pass --org-id instead.", err: err}
		}
		return collabs[idx].ID, nil
	}
}

func newSidecarListCmd() *cobra.Command {
	var orgID string
	var all bool
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   cmdList,
		Short: "List sidecars",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			io := iostream.FromCmd(cmd)
			insecureStorage := insecureStorageFlag(cmd)
			rc, _ := config.Resolve("", "", insecureStorage)
			client, err := ensureCircleCIClient(cmd.Context(), cmd, rc, io, ui.PromptHidden)
			if err != nil {
				return err
			}
			cwd, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("get working directory: %w", err)
			}
			resolvedOrgID, err := resolveOrgID(orgID, cwd, orgPicker(cmd.Context(), client, rc.CircleCITokenSource, io))
			if err != nil {
				return err
			}
			sidecars, err := client.ListSidecars(cmd.Context(), resolvedOrgID, all)
			if err != nil {
				if errors.Is(err, circleci.ErrNotAuthorized) {
					if all {
						return newUserError("Not authorized to list all sidecars.").
							withCode("auth.not_authorized").
							withDetail(tokenSourceDetail(rc.CircleCITokenSource)).
							withSuggestion("Listing all sidecars requires org admin privileges.").
							withExitCode(ExitAuthError).
							wrap(err)
					}
					return notAuthorized("list sidecars", rc.CircleCITokenSource, err)
				}
				return &userError{
					msg:        "Could not list sidecars.",
					suggestion: suggestionNetworkRetry,
					err:        err,
				}
			}
			if jsonOut {
				return iostream.PrintJSON(io.Out, sidecars)
			}
			if len(sidecars) == 0 {
				io.ErrPrintln(ui.Dim("No sidecars found"))
				return nil
			}
			for _, s := range sidecars {
				io.Printf("%s  %s\n", s.Name, s.ID)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&orgID, "org-id", "", "Organization ID")
	cmd.Flags().BoolVar(&all, "all", false, "List all sidecars in the org (requires org admin)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output as JSON")

	return cmd
}

func newSidecarCreateCmd() *cobra.Command {
	var orgID, name, image, size string

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a sidecar",
		Long: "Create a sidecar.\n\n" +
			"It does not run the project's .chunk/setup: the first 'chunk sidecar sync' does.\n\n" +
			"--size makes it larger or smaller than the default (large):\n\n" +
			"  Without --image, it boots the default image (cimg-base) at that size. It ignores\n" +
			"  validation.sidecarImage and the org snapshot chunk would otherwise pick.\n\n" +
			"  With --image, the image must be a system image, such as cimg-go:1.27-claude, not a snapshot.\n\n" +
			"A snapshot keeps the size of the sidecar it was taken from. For one at another size, create the\n" +
			"sidecar at that size, then snapshot it.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if size != "" && !sidecar.ValidSize(size) {
				return newUserError(fmt.Sprintf("Unknown size %q.", size)).
					withSuggestion("Use one of: " + strings.Join(sidecar.Sizes, ", ") + ".").
					withoutDetail()
			}
			io := iostream.FromCmd(cmd)
			insecureStorage := insecureStorageFlag(cmd)
			rc, _ := config.Resolve("", "", insecureStorage)
			client, err := ensureCircleCIClient(cmd.Context(), cmd, rc, io, ui.PromptHidden)
			if err != nil {
				return err
			}
			if name == "" {
				name = randomSidecarName()
			}
			cwd, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("get working directory: %w", err)
			}
			resolvedOrgID, err := resolveOrgID(orgID, cwd, orgPicker(cmd.Context(), client, rc.CircleCITokenSource, io))
			if err != nil {
				return err
			}
			// Where the image came from, for the error if it is rejected. Left
			// empty when chunk picks one itself: a rejected image the caller
			// chose is a mistake worth explaining, while a rejected one chunk
			// chose is not something the caller can act on.
			var imageSource string
			// A recorded or auto-picked image is an org snapshot, which has no
			// size to choose, so with --size only --image names the image and
			// otherwise the API makes its default one at that size.
			switch {
			case image != "":
				imageSource = "--image"
			case size == "":
				cfg, _ := config.LoadProjectConfig(cwd)
				if cfg.HasSidecarImage() {
					image = cfg.Validation.SidecarImage
					imageSource = config.SourceProjectConfig
				}
			}
			// Still unset: fall back to whichever of the org's snapshots fits
			// this repo, so an unconfigured project gets a prepared environment
			// instead of a bare image.
			if image == "" && size == "" {
				image = autoSelectSnapshotImage(cmd.Context(), client, resolvedOrgID, cwd, newStatusFunc(io), io)
			}
			sb, err := sidecar.Create(cmd.Context(), client, resolvedOrgID, name, image, size)
			if err != nil {
				if err := notAuthorized("create sidecars", rc.CircleCITokenSource, err); err != nil {
					return err
				}
				if err := sidecarSizeRejected(msgCouldNotCreateSidecar, size, image, err); err != nil {
					return err
				}
				if err := sidecarCreateRejected(msgCouldNotCreateSidecar, resolvedOrgID, orgSource(orgID, cwd), image, imageSource, err); err != nil {
					return err
				}
				return &userError{
					msg:        msgCouldNotCreateSidecar,
					suggestion: suggestionNetworkRetry,
					err:        err,
				}
			}
			io.ErrPrintf("%s\n", ui.Success(fmt.Sprintf("Created sidecar %s (%s)", sb.Name, sb.ID)))
			if err := sidecar.SaveActive(cmd.Context(), sidecar.ActiveSidecar{SidecarIDs: []string{sb.ID}, Name: sb.Name, OrgID: resolvedOrgID}); err != nil {
				io.ErrPrintf("warning: could not save active sidecar: %v\n", err)
			} else {
				io.ErrPrintf("Set %s as active sidecar\n", sb.ID)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&orgID, "org-id", "", "Organization ID")
	cmd.Flags().StringVar(&name, "name", "", "Sidecar name (auto-generated if not provided)")
	cmd.Flags().StringVar(&image, "image", "", "Snapshot ID (from 'chunk sidecar snapshot create'), or a system image name")
	cmd.Flags().StringVar(&size, "size", "", "Size: "+strings.Join(sidecar.Sizes, ", ")+" (default large; not with a snapshot)")

	return cmd
}

func newSidecarDeleteCmd() *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "delete <sidecar-id>",
		Short: "Delete a sidecar",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			io := iostream.FromCmd(cmd)
			sidecarID := args[0]
			insecureStorage := insecureStorageFlag(cmd)
			rc, _ := config.Resolve("", "", insecureStorage)
			client, err := ensureCircleCIClient(cmd.Context(), cmd, rc, io, ui.PromptHidden)
			if err != nil {
				return err
			}
			if !force {
				if nonInteractive() {
					return errNoForce("delete sidecar")
				}
				confirmed, err := ui.Confirm(fmt.Sprintf("Delete sidecar %s?", sidecarID), false)
				if errors.Is(err, ui.ErrNoTTY) {
					return errNoForce("delete sidecar")
				}
				if err != nil || !confirmed {
					io.ErrPrintln("Cancelled.")
					return nil
				}
			}
			if err := client.DeleteSidecar(cmd.Context(), sidecarID); err != nil {
				if err := notAuthorized("delete sidecars", rc.CircleCITokenSource, err); err != nil {
					return err
				}
				if err := sidecarUnavailable(sidecarID, err); err != nil {
					return err
				}
				return &userError{
					msg:        "Could not delete the sidecar.",
					suggestion: suggestionNetworkRetry,
					err:        err,
				}
			}
			io.ErrPrintf("%s\n", ui.Success(fmt.Sprintf("Deleted sidecar %s", sidecarID)))

			if cleared, cerr := sidecar.RemoveActiveSidecar(cmd.Context(), sidecarID); cerr != nil {
				io.ErrPrintf("Warning: could not clear active sidecar state: %v\n", cerr)
			} else if cleared {
				io.ErrPrintln("Active sidecar cleared")
			}
			return nil
		},
	}

	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip confirmation prompt")

	return cmd
}

func newSidecarExecCmd() *cobra.Command {
	var sidecarID, command string
	var execArgs []string

	cmd := &cobra.Command{
		Use:   "exec [-- args...]",
		Short: "Execute a command in a sidecar",
		Long: `Execute a command in a sidecar.

Arguments to the remote command can be passed as positional arguments (after --)
or via the repeatable --args flag. Positional arguments are appended after any
--args values.`,
		Example: `  # Pass arguments after --
  chunk sidecar exec --command sh -- -c "echo hello"

  # Pass arguments with the repeatable --args flag
  chunk sidecar exec --command sh --args="-c" --args="echo hello"`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			io := iostream.FromCmd(cmd)
			if err := resolveSidecarID(cmd.Context(), &sidecarID); err != nil {
				return err
			}
			insecureStorage := insecureStorageFlag(cmd)
			rc, _ := config.Resolve("", "", insecureStorage)
			client, err := ensureCircleCIClient(cmd.Context(), cmd, rc, io, ui.PromptHidden)
			if err != nil {
				return err
			}
			// Combine --args flag values with positional args
			allArgs := make([]string, 0, len(execArgs)+len(args))
			allArgs = append(allArgs, execArgs...)
			allArgs = append(allArgs, args...)
			// Raw bytes, not lines: writing the command's own bytes through
			// unchanged is what lets carriage-return redraws and ANSI colour
			// render as the remote terminal intended.
			onOutput := func(stream string, data []byte) {
				w := io.Out
				if stream == circleci.StreamStderr {
					w = io.Err
				}
				_, _ = w.Write(data)
			}
			// Registered like a validate run, so a command run by hand is as
			// readable afterwards as one a hook fired. The project root is only an
			// attribution key for the dashboard; cwd is the right answer even when
			// it is not a repo, and an empty one simply groups under no project.
			projectRoot, _ := os.Getwd()
			resp, err := submitAndStream(cmd.Context(), client, sidecarID,
				&chunkd.CommandReg{
					SidecarID:   sidecarID,
					ProjectRoot: projectRoot,
					Op:          string(eventlog.OpExec),
					Name:        execCommandLabel(command, allArgs),
				},
				command, allArgs, onOutput)
			if err != nil {
				if err := notAuthorized("execute commands", rc.CircleCITokenSource, err); err != nil {
					return err
				}
				if err := sidecarUnavailable(sidecarID, err); err != nil {
					return err
				}
				if err := outdatedSidecarAPI(err); err != nil {
					return err
				}
				return err
			}
			// A remote command that failed must fail locally too, otherwise
			// scripts and CI cannot tell success from failure. The command's own
			// output has already been written, so exit silently with its code.
			if resp.ExitCode != 0 {
				if resp.Signal != "" {
					io.ErrPrintf("Command killed by signal: %s\n", resp.Signal)
				}
				return &silentExitError{code: resp.ExitCode}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&sidecarID, "sidecar-id", "", "Sidecar ID (defaults to active sidecar)")
	cmd.Flags().StringVar(&command, "command", "", "Command to execute")
	cmd.Flags().StringArrayVar(&execArgs, "args", nil, "Command argument (repeatable; comma-separated values are NOT split)")
	_ = cmd.MarkFlagRequired("command")

	return cmd
}

func newSidecarAddSSHKeyCmd() *cobra.Command {
	var sidecarID, publicKey, publicKeyFile string

	cmd := &cobra.Command{
		Use:   "add-ssh-key",
		Short: "Add an SSH public key to a sidecar",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			io := iostream.FromCmd(cmd)
			if err := resolveSidecarID(cmd.Context(), &sidecarID); err != nil {
				return err
			}
			insecureStorage := insecureStorageFlag(cmd)
			rc, _ := config.Resolve("", "", insecureStorage)
			client, err := ensureCircleCIClient(cmd.Context(), cmd, rc, io, ui.PromptHidden)
			if err != nil {
				return err
			}
			resp, err := sidecar.AddSSHKey(cmd.Context(), client, sidecarID, publicKey, publicKeyFile)
			if err != nil {
				if err := notAuthorized("add SSH keys", rc.CircleCITokenSource, err); err != nil {
					return err
				}
				if err := sidecarUnavailable(sidecarID, err); err != nil {
					return err
				}
				switch {
				case errors.Is(err, sidecar.ErrPrivateKeyProvided):
					return &userError{
						msg:        "The provided key is a private key.",
						suggestion: "Provide a public key instead.",
						err:        err,
					}
				case errors.Is(err, sidecar.ErrMutuallyExclusiveKeys):
					return &userError{
						msg: "--public-key and --public-key-file are mutually exclusive.",
						err: err,
					}
				case errors.Is(err, sidecar.ErrPublicKeyRequired):
					return &userError{
						msg:        "A public key is required.",
						suggestion: "Pass --public-key or --public-key-file.",
						err:        err,
					}
				}
				return err
			}
			io.ErrPrintf("%s\n", ui.Success(fmt.Sprintf("SSH key added. Sidecar URL: %s", resp.URL)))
			return nil
		},
	}

	cmd.Flags().StringVar(&sidecarID, "sidecar-id", "", "Sidecar ID (defaults to active sidecar)")
	cmd.Flags().StringVar(&publicKey, "public-key", "", "SSH public key string")
	cmd.Flags().StringVar(&publicKeyFile, "public-key-file", "", "Path to SSH public key file")

	return cmd
}

// commandStdin returns os.Stdin when the process stdin is a pipe or a file, so
// a remote command can read piped input, and nil when it is a terminal.
//
// The return type is io.Reader rather than *os.File on purpose: a
// (*os.File)(nil) stored in an interface is not nil, so the SSH session would
// accept it as a stdin source and then fail the whole exec with "invalid
// argument" on the first read.
func commandStdin() io.Reader {
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice != 0 {
		return nil
	}
	return os.Stdin
}

func newSidecarSSHCmd() *cobra.Command {
	var sidecarID, envFile string
	var envVarsFlag []string

	cmd := &cobra.Command{
		Use:   "ssh [flags] [-- command...]",
		Short: "SSH into a sidecar",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			io := iostream.FromCmd(cmd)
			if err := resolveSidecarID(cmd.Context(), &sidecarID); err != nil {
				return err
			}
			insecureStorage := insecureStorageFlag(cmd)
			rc, _ := config.Resolve("", "", insecureStorage)
			client, err := ensureCircleCIClient(cmd.Context(), cmd, rc, io, ui.PromptHidden)
			if err != nil {
				return err
			}
			cwd, err := os.Getwd()
			if err != nil {
				return &userError{msg: "Could not determine the current directory.", err: err}
			}
			envVars, err := resolveEnvVars(cmd.Context(), cwd, envFile, envVarsFlag)
			if err != nil {
				return err
			}
			err = sidecar.SSH(cmd.Context(), client, sidecarID, args, envVars, io, commandStdin())
			if err != nil {
				// The remote command's output has already been written; exit
				// with its status as ssh does, so scripts see the real code.
				if e, ok := errors.AsType[*sidecar.RemoteExitError](err); ok {
					if e.Signal != "" {
						io.ErrPrintf("Command killed by signal: %s\n", e.Signal)
					}
					return &silentExitError{code: e.Code}
				}
				if err := sshSessionError(err); err != nil {
					return err
				}
				if err := notAuthorized("connect via SSH", rc.CircleCITokenSource, err); err != nil {
					return err
				}
				if err := sidecarUnavailable(sidecarID, err); err != nil {
					return err
				}
				return err
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&sidecarID, "sidecar-id", "", "Sidecar ID (defaults to active sidecar)")
	cmd.Flags().StringArrayVarP(&envVarsFlag, "env", "e", nil, "KEY=VALUE pairs to set in the remote session (repeatable)")
	cmd.Flags().StringVar(&envFile, "env-file", defaultEnvFile, "Env file to load (default: .env.local; pass a path to override)")

	return cmd
}

func newSidecarSyncCmd() *cobra.Command {
	var sidecarID, workdir string

	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Sync files to a sidecar",
		Long: "Sync files to a sidecar, then run the project's .chunk/setup there.\n\n" +
			"The script runs when this sidecar has not run it yet, or when it, a lockfile or a version pin\n" +
			"changed. If it fails, so does the sync.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			io := iostream.FromCmd(cmd)
			if err := resolveSidecarID(cmd.Context(), &sidecarID); err != nil {
				return err
			}
			insecureStorage := insecureStorageFlag(cmd)
			rc, _ := config.Resolve("", "", insecureStorage)
			client, err := ensureCircleCIClient(cmd.Context(), cmd, rc, io, ui.PromptHidden)
			if err != nil {
				return err
			}
			cwd, cwdErr := os.Getwd()
			if cwdErr != nil {
				return fmt.Errorf("sync: %w", cwdErr)
			}
			syncFn := newStatusFunc(io)
			if dataDir, dirErr := sidecar.StateDir(); dirErr == nil {
				scName := ""
				if as, _ := sidecar.LoadActive(cmd.Context()); as != nil && as.ID() == sidecarID {
					scName = as.Name
				}
				syncFn = eventlog.Record(dataDir, syncFn, eventlog.OpSync, sidecarID, scName, sidecar.CurrentBranch(cwd)).Status
			}
			err = sidecar.RsyncSync(cmd.Context(), client, sidecarID, workdir, cwd, syncFn)
			if err != nil {
				if err := sidecarUnavailable(sidecarID, err); err != nil {
					return err
				}
				if err := chunkSetupUserError(err); err != nil {
					return err
				}
				if err := sshSessionError(err); err != nil {
					return err
				}
				if err := notAuthorized("sync files", rc.CircleCITokenSource, err); err != nil {
					return err
				}
				return &userError{
					msg: "The sync operation failed.",
					err: err,
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&sidecarID, "sidecar-id", "", "Sidecar ID (defaults to active sidecar)")
	cmd.Flags().StringVar(&workdir, "workdir", "", "Destination path on sidecar (defaults to /home/user/<basename> when omitted)")

	return cmd
}

func newSidecarUseCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "use <sidecar-id>",
		Short: "Set the active sidecar for this project",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			io := iostream.FromCmd(cmd)
			if err := sidecar.SaveActive(cmd.Context(), sidecar.ActiveSidecar{SidecarIDs: []string{args[0]}}); err != nil {
				return &userError{msg: "Could not save the active sidecar.", suggestion: configFilePermHint, err: err}
			}
			io.ErrPrintf("Set %s as active sidecar\n", args[0])
			return nil
		},
	}
}

func newSidecarCurrentCmd() *cobra.Command {
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "current",
		Short: "Show the active sidecar",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			io := iostream.FromCmd(cmd)
			active, err := sidecar.LoadActive(cmd.Context())
			if err != nil {
				return &userError{msg: msgCouldNotLoadSidecar, suggestion: configFilePermHint, err: err}
			}
			if active == nil {
				if jsonOut {
					return iostream.PrintJSON(io.Out, struct{}{})
				}
				io.ErrPrintln("No active sidecar")
				return nil
			}
			if jsonOut {
				return iostream.PrintJSON(io.Out, active)
			}
			line := active.ID()
			if active.Name != "" {
				line = active.Name + "  " + active.ID()
			}
			if active.SessionID != "" {
				line += "  session " + shortSessionID(active.SessionID)
			}
			io.Printf("%s\n", line)
			return nil
		},
	}

	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output as JSON")

	return cmd
}

func newSidecarForgetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "forget",
		Short: "Clear the active sidecar",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			io := iostream.FromCmd(cmd)
			if err := sidecar.ClearActive(cmd.Context()); err != nil {
				return &userError{msg: "Could not clear the active sidecar.", suggestion: configFilePermHint, err: err}
			}
			io.ErrPrintln("Active sidecar cleared")
			return nil
		},
	}
}

var validDockerTag = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/\-]*(:[a-zA-Z0-9._\-]+)?$`)

func newSidecarEnvCmd() *cobra.Command {
	var dir string
	var noSave bool

	cmd := &cobra.Command{
		Use:   "env",
		Short: "Detect tech stack and print environment spec as JSON",
		Long: `Analyse the repository at --dir, detect its tech stack, and print
a JSON environment spec to stdout. Pipe this into 'chunk sidecar build' to
generate a Dockerfile and build a test image.

By default the detected environment is saved to .chunk/config.json so that
'chunk sidecar setup' can reuse it without re-detecting. Pass --no-save to
print only without writing.

The saved copy omits the detected test command: it is an input to the test
image's CMD, not a step that runs during setup. Pipe stdout into
'chunk sidecar build' rather than reusing the saved spec.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			io := iostream.FromCmd(cmd)
			if _, err := os.Stat(dir); err != nil {
				return &userError{
					msg:        fmt.Sprintf("Directory %q not found.", dir),
					suggestion: "Check the --dir path and try again.",
					err:        err,
				}
			}
			io.ErrPrintf("Detecting environment in %s...\n", dir)

			env, err := envbuilder.DetectEnvironment(cmd.Context(), dir)
			if err != nil {
				return &userError{
					msg:        "Could not detect the environment.",
					suggestion: "Check the directory contains a supported project.",
					err:        err,
				}
			}

			if !noSave {
				cfg, loadErr := config.LoadProjectConfig(dir)
				if loadErr != nil {
					cfg = &config.ProjectConfig{}
				}
				// Save without the test step: it is only an input to the
				// Dockerfile CMD, which is generated from the spec printed to
				// stdout below, not from the saved copy.
				cfg.Environment = env.ForConfig()
				if saveErr := config.SaveProjectConfig(dir, cfg); saveErr != nil {
					io.ErrPrintf("Warning: could not save environment to config: %v\n", saveErr)
				}
			}

			out, err := json.MarshalIndent(env, "", "  ")
			if err != nil {
				return &userError{msg: "Could not encode the environment spec.", err: err}
			}
			io.Printf("%s\n", out)
			return nil
		},
	}

	cmd.Flags().StringVar(&dir, "dir", ".", "Directory to detect environment in")
	cmd.Flags().BoolVar(&noSave, "no-save", false, "Print only without saving to .chunk/config.json")

	return cmd
}

func newSidecarBuildCmd() *cobra.Command {
	var dir, tag string

	cmd := &cobra.Command{
		Use:   "build",
		Short: "Generate a Dockerfile from an environment spec and build a test image",
		Long: `Read a JSON environment spec from stdin (produced by 'chunk sidecar env'),
write Dockerfile.test to --dir, and build a Docker test image from it.

Example:
  chunk sidecar env --dir . | chunk sidecar build --dir .`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if tag != "" && !validDockerTag.MatchString(tag) {
				return &userError{
					msg:        fmt.Sprintf("Invalid image tag %q.", tag),
					suggestion: "Use a tag like 'myapp:latest'.",
					errMsg:     fmt.Sprintf("invalid docker tag %q", tag),
				}
			}

			streams := iostream.FromCmd(cmd)

			// Guard against interactive use: if stdin is a terminal (not a pipe),
			// fail fast with a helpful message rather than blocking silently.
			// Check cmd.InOrStdin() so injected readers (e.g. in tests) are not blocked.
			if f, ok := cmd.InOrStdin().(*os.File); ok {
				if fi, err := f.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
					return &userError{
						msg:        "No input on stdin.",
						suggestion: "Pipe a JSON env spec, for example: chunk sidecar env | chunk sidecar build",
						errMsg:     "no input on stdin",
					}
				}
			}

			raw, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				return &userError{msg: "Could not read the environment spec from stdin.", err: err}
			}
			var env envbuilder.Environment
			if err := json.Unmarshal(raw, &env); err != nil {
				return &userError{
					msg:        "Invalid environment spec.",
					suggestion: "Pipe the output of 'chunk sidecar env' into this command.",
					err:        err,
				}
			}

			dockerfilePath, err := envbuilder.WriteDockerfile(dir, &env)
			if err != nil {
				return &userError{
					msg:        "Could not write the Dockerfile.",
					suggestion: "Check directory permissions and try again.",
					err:        err,
				}
			}
			streams.ErrPrintf("Wrote %s\n", dockerfilePath)

			streams.ErrPrintf("Building Docker image in %s...\n", dir)

			args := []string{"build", "-f", "Dockerfile.test"}
			if tag != "" {
				args = append(args, "-t", tag)
			}
			args = append(args, ".")

			dockerCmd := exec.CommandContext(cmd.Context(), "docker", args...)
			dockerCmd.Dir = dir
			dockerCmd.Stdout = streams.Out
			dockerCmd.Stderr = streams.Err
			if err := dockerCmd.Run(); err != nil {
				return &userError{msg: "Docker build failed.", suggestion: "Check the build output above for details.", err: err}
			}

			streams.ErrPrintf("%s\n", ui.Success("Docker image built successfully"))
			return nil
		},
	}

	cmd.Flags().StringVar(&dir, "dir", ".", "Directory to write Dockerfile.test and build from")
	cmd.Flags().StringVar(&tag, "tag", "", "Image tag (e.g. myapp:latest)")

	return cmd
}

func newSidecarSnapshotCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:                "snapshot",
		Short:              "Manage sidecar snapshots",
		RunE:               groupRunE,
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
	}
	cmd.AddCommand(newSidecarSnapshotCreateCmd())
	cmd.AddCommand(newSidecarSnapshotGetCmd())
	cmd.AddCommand(newSidecarSnapshotListCmd())
	return cmd
}

func newSidecarSnapshotCreateCmd() *cobra.Command {
	var sidecarID, name string
	var skipConfig bool

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a snapshot of a sidecar and delete the source sidecar",
		Long: `Create a snapshot of a sidecar and delete the source sidecar.

The snapshot is recorded as validation.sidecarImage in .chunk/config.json, so
chunk validate and factory's build sidecars start from it. When the project
already has a different image recorded, you are asked before it is replaced;
without a terminal it is kept. --skip-config leaves the config alone.

Once the snapshot is captured, the source sidecar is deleted to avoid
leaking the build instance. If the deleted sidecar belonged to the active pool,
the member is removed from local active-pool state. Launch a new pool member
from the snapshot with 'chunk sidecar create --image <snapshot-id>'.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			io := iostream.FromCmd(cmd)
			if len(name) > 255 {
				return fmt.Errorf("snapshot name must be 255 characters or fewer (got %d)", len(name))
			}
			if err := resolveSidecarID(cmd.Context(), &sidecarID); err != nil {
				return err
			}
			insecureStorage := insecureStorageFlag(cmd)
			rc, _ := config.Resolve("", "", insecureStorage)
			client, err := ensureCircleCIClient(cmd.Context(), cmd, rc, io, ui.PromptHidden)
			if err != nil {
				return err
			}
			snap, err := client.CreateSnapshot(cmd.Context(), sidecarID, name)
			if err != nil {
				return err
			}
			io.ErrPrintf("%s\n", ui.Success(fmt.Sprintf("Created snapshot %s", snap.ID)))
			if err := sidecar.SaveActiveSnapshot(cmd.Context(), sidecar.ActiveSnapshot{ID: snap.ID, Name: name}); err != nil {
				io.ErrPrintf("Warning: could not save active snapshot: %v\n", err)
			}
			if !skipConfig {
				if workDir, err := os.Getwd(); err == nil {
					recordSnapshotImage(workDir, snap.ID, io, ui.Confirm)
				}
			}

			if err := client.DeleteSidecar(cmd.Context(), sidecarID); err != nil {
				io.ErrPrintf("Warning: could not delete sidecar %s: %v\n", sidecarID, err)
				io.ErrPrintf("Delete the sidecar manually, or wait for it to expire.\n")
				return nil
			}
			io.ErrPrintf("%s\n", ui.Success(fmt.Sprintf("Deleted sidecar %s", sidecarID)))

			if _, cerr := sidecar.RemoveActiveSidecar(cmd.Context(), sidecarID); cerr != nil {
				io.ErrPrintf("Warning: could not clear active sidecar state: %v\n", cerr)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&sidecarID, "sidecar-id", "", "Sidecar ID (defaults to active sidecar)")
	cmd.Flags().StringVar(&name, "name", "", "Snapshot name (max 255 characters)")
	cmd.Flags().BoolVar(&skipConfig, "skip-config", false, "Don't record the snapshot as validation.sidecarImage")
	_ = cmd.MarkFlagRequired("name")

	return cmd
}

// recordSnapshotImage records snapshotID as the project's sidecar image, which
// is the only image chunk factory reads. A project with no image takes it; one
// with a different image keeps it unless the user agrees to the replacement.
// Recording is housekeeping, so a failure is reported rather than returned.
func recordSnapshotImage(workDir, snapshotID string, streams iostream.Streams, confirm confirmFunc) {
	setHint := ui.Dim("  To use it: chunk config set validation.sidecarImage " + snapshotID)
	cfg, err := config.LoadProjectConfig(workDir)
	if errors.Is(err, os.ErrNotExist) {
		// Not a chunk project, or not its root: there is no config to record in.
		streams.ErrPrintln(setHint)
		return
	}
	if err != nil {
		streams.ErrPrintf("Warning: could not record the snapshot in .chunk/config.json: %v\n", err)
		streams.ErrPrintln(setHint)
		return
	}

	current := ""
	if cfg.Validation != nil {
		current = cfg.Validation.SidecarImage
	}
	if current == snapshotID {
		return
	}
	if current != "" {
		ok, err := confirm(fmt.Sprintf("Replace validation.sidecarImage %s with %s?", current, snapshotID), true)
		if err != nil || !ok {
			streams.ErrPrintln("Kept validation.sidecarImage " + current)
			streams.ErrPrintln(setHint)
			return
		}
	}

	if cfg.Validation == nil {
		cfg.Validation = &config.ValidationConfig{}
	}
	cfg.Validation.SidecarImage = snapshotID
	if err := config.SaveProjectConfig(workDir, cfg); err != nil {
		streams.ErrPrintf("Warning: could not record the snapshot in .chunk/config.json: %v\n", err)
		streams.ErrPrintln(setHint)
		return
	}
	streams.ErrPrintf("%s\n", ui.Success("Recorded "+snapshotID+" as validation.sidecarImage in .chunk/config.json"))
	streams.ErrPrintln(ui.Dim("  chunk validate and chunk factory now start sidecars from it, and validate runs every command there."))
}

func newSidecarSnapshotGetCmd() *cobra.Command {
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "get <snapshot-id>",
		Short: "Get a snapshot by ID",
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			io := iostream.FromCmd(cmd)
			insecureStorage := insecureStorageFlag(cmd)
			rc, _ := config.Resolve("", "", insecureStorage)
			client, err := ensureCircleCIClient(cmd.Context(), cmd, rc, io, ui.PromptHidden)
			if err != nil {
				return err
			}
			snap, err := client.GetSnapshot(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if jsonOut {
				return iostream.PrintJSON(io.Out, snap)
			}
			if snap.Name != "" {
				io.Printf("%s  %s\n", snap.Name, snap.ID)
			} else {
				io.Printf("%s\n", snap.ID)
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output as JSON")

	return cmd
}

func newSidecarSnapshotListCmd() *cobra.Command {
	var orgID string
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   cmdList,
		Short: "List snapshots",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			io := iostream.FromCmd(cmd)
			insecureStorage := insecureStorageFlag(cmd)
			rc, _ := config.Resolve("", "", insecureStorage)
			client, err := ensureCircleCIClient(cmd.Context(), cmd, rc, io, ui.PromptHidden)
			if err != nil {
				return err
			}
			cwd, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("get working directory: %w", err)
			}
			resolvedOrgID, err := resolveOrgID(orgID, cwd, orgPicker(cmd.Context(), client, rc.CircleCITokenSource, io))
			if err != nil {
				return err
			}
			snapshots, err := client.ListSnapshots(cmd.Context(), resolvedOrgID)
			if err != nil {
				return &userError{
					msg:        "Could not list snapshots.",
					suggestion: suggestionNetworkRetry,
					err:        err,
				}
			}
			if jsonOut {
				return iostream.PrintJSON(io.Out, snapshots)
			}
			if len(snapshots) == 0 {
				io.ErrPrintln(ui.Dim("No snapshots found"))
				return nil
			}
			for _, s := range snapshots {
				io.Printf("%s  %s\n", s.Name, s.ID)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&orgID, "org-id", "", "Organization ID")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output as JSON")

	return cmd
}

func newSidecarSetupCmd() *cobra.Command {
	var dir, sidecarID, orgID, name, envFile string
	var skipSync, force bool
	var envVarsFlag []string

	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Detect environment, run install in a sidecar, and snapshot",
		Long: `Detect the tech stack in --dir, sync files, run the setup commands
in a sidecar, and create a snapshot of the prepared environment.

The detected environment is saved to .chunk/config.json on first run.
Subsequent runs reuse the saved environment and skip detection unless
--force is passed.

If no active sidecar is set, pass --org-id and --name to create one first.

Example:
  chunk sidecar setup --dir .
  chunk sidecar setup --dir . --name my-sidecar --org-id <org-id>
  chunk sidecar setup --dir . --force`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			streams := iostream.FromCmd(cmd)
			status := newStatusFunc(streams)

			rc, _ := config.Resolve("", "", insecureStorageFlag(cmd))
			client, err := ensureCircleCIClient(ctx, cmd, rc, streams, ui.PromptHidden)
			if err != nil {
				return err
			}

			// Load project config (best-effort; start fresh when absent).
			cfg, loadErr := config.LoadProjectConfig(dir)
			if loadErr != nil {
				cfg = &config.ProjectConfig{}
			}

			env, envCached, runErr := func() (*envbuilder.Environment, bool, error) {
				env, envCached, err := loadEnvironment(ctx, dir, cfg, force, status)
				if err != nil {
					return nil, false, err
				}
				if envCached {
					streams.ErrPrintln(msgUsingSavedEnvironment)
				} else {
					saveConfigOrWarn(dir, cfg, status)
				}

				err = provisionSidecar(ctx, env, sidecar.ProvisionOptions{
					Dir:      dir,
					Client:   client,
					SkipSync: skipSync,
					Streams:  streams,
					Status:   status,
					Sidecar: func(ctx context.Context) (string, error) {
						if sidecarID != "" {
							return sidecarID, nil
						}
						id, _, err := sidecarSetupResolveSidecar(ctx, client, orgID, name, dir, rc.CircleCITokenSource, status, streams)
						return id, err
					},
				}, envFile, envVarsFlag)
				if err != nil {
					return env, envCached, err
				}

				if cfg.MarkRemoteCommandsForSidecarSetup() && saveConfigOrWarn(dir, cfg, status) {
					// Plain and flush left, as it was before the steps moved; no
					// status level prints that.
					streams.ErrPrintln("Marked install and gate commands as remote in .chunk/config.json")
				}
				streams.ErrPrintf("\nSetup complete. Verify the sidecar is working correctly, then snapshot it\n")
				streams.ErrPrintf("to record it as the project's sidecar image:\n")
				streams.ErrPrintf("  chunk sidecar snapshot create --name <snapshot-name>\n")
				streams.ErrPrintf("  chunk sidecar snapshot list              # list snapshot IDs for your org\n\n")
				return env, envCached, nil
			}()
			runErr = sidecarSetupError(ctx, runErr, rc.CircleCITokenSource)

			outcome := "success"
			if runErr != nil {
				outcome = "failure"
			}
			setupStepTotal := 0
			var stack string
			if env != nil {
				stack = env.Stack
				// Count only the steps that actually ran on the sidecar; the test
				// step is skipped (see sidecar.Provision).
				setupStepTotal = env.ProvisioningSteps()
			}
			_ = telemetry.FromContext(ctx).Track("chunk_sidecar_setup", map[string]any{
				"stack":            stack,
				"setup_step_total": setupStepTotal,
				"env_cached":       envCached,
				"outcome":          outcome,
			})

			return runErr
		},
	}

	cmd.Flags().StringVar(&dir, "dir", ".", "Directory to detect environment in")
	cmd.Flags().StringVar(&sidecarID, "sidecar-id", "", "Sidecar ID (defaults to active sidecar)")
	cmd.Flags().StringVar(&orgID, "org-id", "", "Organization ID (used when creating a new sidecar)")
	cmd.Flags().StringVar(&name, "name", "", "Sidecar name (used when creating a new sidecar)")
	cmd.Flags().BoolVar(&skipSync, "skip-sync", false, "Skip syncing files to the sidecar, and running .chunk/setup")
	cmd.Flags().BoolVar(&force, "force", false, "Re-detect environment even if cached in .chunk/config.json")
	cmd.Flags().StringArrayVarP(&envVarsFlag, "env", "e", nil, "KEY=VALUE pairs to set in remote sidecar session (repeatable)")
	cmd.Flags().StringVar(&envFile, "env-file", defaultEnvFile, "Env file to load (default: .env.local; pass a path to override)")

	return cmd
}

// msgUsingSavedEnvironment notes that the environment saved in
// .chunk/config.json was used rather than detected.
const msgUsingSavedEnvironment = "Using environment from .chunk/config.json"

// loadEnvironment returns the environment saved in cfg, or detects one in dir
// and records it in cfg when there is none or force is set. cached reports
// whether the saved one was used; when it was not, cfg has changed and the
// caller should save it. The caller notes that the saved one was used, as a
// plain flush-left line, which none of the status levels prints.
func loadEnvironment(ctx context.Context, dir string, cfg *config.ProjectConfig, force bool, status iostream.StatusFunc) (env *envbuilder.Environment, cached bool, err error) {
	if cfg.Environment != nil && !force {
		return cfg.Environment, true, nil
	}
	status(iostream.LevelStep, fmt.Sprintf("Detecting environment in %s...", dir))
	env, err = envbuilder.DetectEnvironment(ctx, dir)
	if err != nil {
		return nil, false, &userError{
			msg:        "Could not detect the environment.",
			suggestion: "Check the directory contains a supported project.",
			err:        err,
		}
	}
	cfg.Environment = env.ForConfig()
	status(iostream.LevelInfo, "stack: "+env.Stack)
	return env, false, nil
}

// provisionSidecar resolves the env vars the setup steps run with, then
// provisions the sidecar with them.
func provisionSidecar(
	ctx context.Context,
	env *envbuilder.Environment,
	opts sidecar.ProvisionOptions,
	envFile string,
	envVarsFlag []string,
) error {
	envVars, err := resolveEnvVars(ctx, opts.Dir, envFile, envVarsFlag)
	if err != nil {
		return err
	}
	opts.EnvVars = envVars
	return sidecar.Provision(ctx, opts, env)
}

// saveConfigOrWarn saves cfg as the project's config, warning rather than
// failing when it cannot. It reports whether the config was saved.
func saveConfigOrWarn(dir string, cfg *config.ProjectConfig, status iostream.StatusFunc) bool {
	if err := config.SaveProjectConfig(dir, cfg); err != nil {
		status(iostream.LevelWarn, fmt.Sprintf("Could not save config: %v", err))
		return false
	}
	return true
}

// sidecarSetupError phrases an error from sidecar setup for the user. Errors
// that are already phrased, such as from resolving the sidecar, pass through,
// as do errors from a cancelled ctx, so a Ctrl-C reads as one.
func sidecarSetupError(ctx context.Context, err error, tokenSource string) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*userError](err); ok {
		return err
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return err
	}
	if ue := chunkSetupUserError(err); ue != nil {
		return ue
	}
	if ue := sshSessionError(err); ue != nil {
		return ue
	}
	if errors.Is(err, sidecar.ErrSSHKey) {
		return &userError{msg: "Could not prepare the SSH key.", err: err}
	}
	syncFailed := errors.Is(err, sidecar.ErrSync)
	action := "run setup steps"
	if syncFailed {
		action = "sync files"
	}
	if ue := notAuthorized(action, tokenSource, err); ue != nil {
		return ue
	}
	if e, ok := errors.AsType[*sidecar.SetupStepError](err); ok {
		return &userError{
			msg:        fmt.Sprintf("Setup step %q exited with status %d.", e.Step, e.ExitCode),
			suggestion: "Check the output above for details.",
			err:        err,
		}
	}
	if syncFailed {
		return &userError{msg: "Could not sync files to the sidecar.", err: err}
	}
	return &userError{msg: "Could not set up the sidecar.", err: err}
}

func sidecarSetupResolveSidecar(
	ctx context.Context,
	client *circleci.Client,
	orgID, name, workDir string,
	tokenSource string,
	status iostream.StatusFunc,
	streams iostream.Streams,
) (id, displayName string, err error) {
	active, err := sidecar.LoadActive(ctx)
	if err != nil {
		return "", "", &userError{msg: msgCouldNotLoadSidecar, suggestion: configFilePermHint, err: err}
	}
	if active != nil {
		status(iostream.LevelInfo, fmt.Sprintf("using active sidecar %s", active.ID()))
		return active.ID(), active.Name, nil
	}
	if name == "" {
		name = randomSidecarName()
	}
	resolvedOrgID, err := resolveOrgID(orgID, workDir, orgPicker(ctx, client, tokenSource, streams))
	if err != nil {
		return "", "", err
	}
	status(iostream.LevelStep, fmt.Sprintf("Creating sidecar %q...", name))
	sc, err := sidecar.Create(ctx, client, resolvedOrgID, name, "", "")
	if err != nil {
		if authErr := notAuthorized("create sidecars", tokenSource, err); authErr != nil {
			return "", "", authErr
		}
		return "", "", &userError{
			msg:        msgCouldNotCreateSidecar,
			suggestion: suggestionNetworkRetry,
			err:        err,
		}
	}
	if saveErr := sidecar.SaveActive(ctx, sidecar.ActiveSidecar{SidecarIDs: []string{sc.ID}, Name: sc.Name, OrgID: resolvedOrgID}); saveErr != nil {
		streams.ErrPrintf("warning: could not save active sidecar: %v\n", saveErr)
	}
	status(iostream.LevelDone, fmt.Sprintf("Created sidecar %s (%s)", sc.Name, sc.ID))
	return sc.ID, sc.Name, nil
}

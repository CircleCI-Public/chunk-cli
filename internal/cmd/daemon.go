package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/CircleCI-Public/chunk-cli/internal/authprompt"
	"github.com/CircleCI-Public/chunk-cli/internal/chunkd"
	"github.com/CircleCI-Public/chunk-cli/internal/chunkd/server"
	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/envctx"
	"github.com/CircleCI-Public/chunk-cli/internal/github"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/session"
	"github.com/CircleCI-Public/chunk-cli/internal/ui"
	"github.com/CircleCI-Public/chunk-cli/internal/version"
)

// formatRunnerError is what a run inside the daemon prints for err: the message
// and suggestion of an error about a named sidecar or a failed .chunk/setup, the
// bare text of any other.
func formatRunnerError(err error) string {
	if ue, ok := errors.AsType[*userError](err); ok {
		switch ue.ErrorCode() {
		case "sidecar.not_found", "sidecar.paused", "sidecar.out_of_date", "sidecar.chunk_setup_failed":
			return ui.FormatError(ue.UserMessage(), ue.Detail(), ue.Suggestion())
		}
	}
	return err.Error() + "\n"
}

// newDaemonCmd returns the hidden command the chunk daemon runs as. Its name is
// chunkd's, because chunkd is what launches it.
func newDaemonCmd() *cobra.Command {
	return &cobra.Command{
		Use:    chunkd.DaemonSubcommand,
		Short:  "Run the chunk daemon (internal use only)",
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Resolved here, once, rather than on demand inside the daemon:
			// reading the keychain can be slow, and the daemon would otherwise
			// be doing it behind a mutex on the path a hook is blocked on.
			// Failing is not fatal — the daemon still records commands, and the
			// dashboard reports why their output is missing.
			//
			// This process is detached with no terminal, so resolution must not
			// prompt. ResolveCircleCIClient returns ErrNeedsAuth instead of
			// asking; prompting is `chunk ui`'s job, in the parent process.
			var client *circleci.Client
			rc, err := config.ResolveCircleCI(false)
			if err == nil {
				client, err = authprompt.ResolveCircleCIClient(rc, nil)
			}

			// Resolve the GitHub client for PR monitoring. Failure is not fatal:
			// PR monitoring is advisory and the daemon runs fine without it.
			var ghClient *github.Client
			fullRC, rcErr := config.Resolve("", "", false)
			if rcErr == nil && fullRC.GitHubToken != "" {
				ghClient, _ = github.New(github.Config{
					Token:   fullRC.GitHubToken,
					BaseURL: fullRC.GitHubAPIURL,
				})
			}

			return server.RunDaemon(cmd.Context(), client, authMessage(err), makeValidateRunner(), ghClient, server.WithImagePicker(makeImagePicker(client)))
		},
	}
}

// authMessage renders a credential-resolution failure for the dashboard. An
// empty logs pane with no explanation sends people hunting the wrong fault.
//
// It lives here rather than in chunkd because ErrNeedsAuth is authprompt's, and
// the daemon has no business importing the auth flow to tell one failure from
// another — this is the layer that already holds the error.
func authMessage(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, authprompt.ErrNeedsAuth) {
		return "not authenticated to CircleCI — command output unavailable (run: chunk auth login)"
	}
	return "could not authenticate to CircleCI — command output unavailable: " + err.Error()
}

// makeValidateRunner returns a ValidateRunner that executes validate commands
// in-process by running a fresh cobra root command with the caller's env and
// session ID seeded into the context.
func makeValidateRunner() server.ValidateRunner {
	return func(ctx context.Context, projectRoot, workDir string, args []string, env []string, stdout, stderr io.Writer) int {
		// Seed the context with the caller's session ID before cobra's
		// PersistentPreRunE runs, so IDFromEnv (which reads the daemon's own env)
		// does not overwrite it.
		if id := session.IDFromCtx(ctx); id == "" {
			if id := session.IDFromSlice(env); id != "" {
				ctx = session.WithID(ctx, id)
			}
		}
		ctx = envctx.WithEnv(ctx, env)

		// A validate run is not the user's command, so it has no factory step.
		rootCmd := NewRootCmd(version.Value, nil)
		rootCmd.SetOut(stdout)
		rootCmd.SetErr(stderr)
		// Append --no-daemon so the in-process call skips daemon re-delegation.
		runArgs := append(append([]string(nil), args...), "--no-daemon")
		// And --project, so the run resolves the repo the request was about rather
		// than falling through to resolveWorkDir's os.Getwd(). The daemon's cwd is
		// wherever it was launched from — one arbitrary repo out of every repo the
		// user-global socket serves — so without this a run started from repo B
		// validates repo A and reports A's exit code as B's answer. It goes last
		// because cobra takes the final value, and the caller's own --project is
		// already what the client resolved this from.
		//
		// Use workDir (the caller's original working directory) rather than
		// projectRoot (the git top-level used for state keying) so the subprocess
		// loads .chunk/config.json from the right location when the project's
		// .chunk directory sits below the git root. Fall back to projectRoot for
		// requests from older clients that did not send workDir.
		target := workDir
		if target == "" {
			target = projectRoot
		}
		if target != "" {
			runArgs = append(runArgs, "--project", target)
		}
		rootCmd.SetArgs(runArgs)
		rootCmd.SetContext(ctx)
		if err := ExecuteRoot(rootCmd); err != nil {
			if ec, ok := err.(interface{ ExitCode() int }); ok {
				return ec.ExitCode()
			}
			// A user error keeps its exit code, as it would inline. For a usage error
			// that is ExitBadArgs, and collapsing it to 1 matters under a hook: 1 does
			// not block, so a run this build could not even parse would pass a commit
			// gate having checked nothing, and say nothing about why.
			if ue, ok := err.(interface{ UserExitCode() int }); ok {
				_, _ = fmt.Fprint(stderr, formatRunnerError(err))
				return ue.UserExitCode()
			}
			return 1
		}
		return 0
	}
}

// makeImagePicker returns the snapshot selection the daemon picks a temporary
// sidecar's image with, the one a run outside the daemon uses.
func makeImagePicker(client *circleci.Client) server.ImagePicker {
	return func(ctx context.Context, orgID, workDir string, stderr io.Writer) string {
		streams := iostream.Streams{Out: io.Discard, Err: stderr}
		return autoSelectSnapshotImage(ctx, client, orgID, workDir, newStatusFunc(streams), streams)
	}
}

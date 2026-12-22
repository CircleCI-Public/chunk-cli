package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/sidecar"
	"github.com/CircleCI-Public/chunk-cli/internal/telemetry"
	"github.com/CircleCI-Public/chunk-cli/internal/ui"
)

// Exit codes for specific failure modes. Commands should return errors that
// carry one of these codes so scripts can distinguish failure categories.
const (
	ExitGeneral   = 1 // unclassified error
	ExitBadArgs   = 2 // bad arguments or flag misuse
	ExitAuthError = 3 // authentication failure
	ExitAPIError  = 4 // API call failure
	ExitNotFound  = 5 // resource not found
)

const suggestionReauth = "Check your CircleCI token and try again."

// silentExitError carries an exit code. main.go detects ExitCode() and calls
// os.Exit directly, skipping further error printing. Use after writing your
// own message to stderr.
type silentExitError struct{ code int }

func (e *silentExitError) Error() string { return "" }
func (e *silentExitError) ExitCode() int { return e.code }

func notAuthorized(action, tokenSource string, err error) error {
	if !errors.Is(err, circleci.ErrNotAuthorized) {
		return nil
	}
	return newUserError(fmt.Sprintf("Not authorized to %s.", action)).
		withCode("auth.not_authorized").
		withDetail(tokenSourceDetail(tokenSource)).
		withSuggestion(suggestionReauth).
		withExitCode(ExitAuthError).
		wrap(err)
}

// tokenSourceDetail formats a token source string for use as an error detail.
// Returns "" when source is empty, which leaves the detail field unset.
func tokenSourceDetail(source string) string {
	if source == "" {
		return ""
	}
	return "Token from: " + source + "."
}

// cannotCreateSidecar phrases a rejected sidecar creation, or returns nil when
// err is not an authorization failure.
//
// The generic notAuthorized() says to check the token, which is the wrong lead
// here: the token is usually fine and the org is the problem. An org ID reaches
// Create from four places — a flag, an env var, .chunk/config.json, or a silent
// auto-pick when the account has exactly one collaboration — and nothing on
// screen says which one was used. Naming the org and its source makes "chunk
// tried the wrong org" a visible possibility rather than a guess.
func cannotCreateSidecar(orgID, source string, err error) error {
	if !errors.Is(err, circleci.ErrNotAuthorized) {
		return nil
	}
	detail := fmt.Sprintf("Org %s rejected the request", orgID)
	if source != "" {
		detail += " (org ID from " + source + ")"
	}
	return newUserError("Not authorized to create sidecars in this organization.").
		withCode("sidecar.not_authorized").
		withDetail(detail + ".").
		withSuggestion("Confirm this is the right org: 'chunk org list' shows the ones you belong to, and " +
			"'chunk config set orgID <id>' records the one this repo should use.\n" +
			"If the org is correct, it may not have sidecars enabled yet, or your token may lack access to it.").
		withExitCode(ExitAuthError).
		wrap(err)
}

// sidecarCreateRejected phrases a sidecar creation the API refused as not
// found or invalid, or returns nil for any other failure.
//
// Either the org or the snapshot image is the culprit, and both are often read
// from .chunk/config.json rather than typed: a repo configured for one org,
// cloned by someone who belongs only to another, 404s with nothing on screen
// saying where either value came from. Naming both sources points at the file
// to fix. An empty imageSource means chunk picked the image itself, which the
// caller cannot have got wrong, so only the org is questioned.
func sidecarCreateRejected(msg, orgID, orgSource, image, imageSource string, err error) error {
	var se *circleci.StatusError
	if !errors.As(err, &se) || (se.StatusCode != http.StatusBadRequest && se.StatusCode != http.StatusNotFound) {
		return nil
	}
	detail := "Org " + orgID
	if orgSource != "" {
		detail += " (from " + orgSource + ")"
	}
	if image != "" && imageSource != "" {
		detail += ", snapshot " + image + " (from " + imageSource + ")"
	}
	suggestion := "Confirm this is the right org: 'chunk org list' shows the ones you belong to, and " +
		"'chunk config set orgID <id>' records the one this repo should use."
	switch {
	case image == "" || imageSource == "":
	case imageSource == "--image":
		suggestion += "\n--image requires a snapshot ID from this org. List them with 'chunk sidecar snapshot list', " +
			"or create one with 'chunk sidecar snapshot create'."
	default:
		suggestion += "\nThe snapshot must belong to this org. List them with 'chunk sidecar snapshot list', " +
			"and record one with 'chunk config set validation.sidecarImage <id>'."
	}
	exitCode := ExitAPIError
	if se.StatusCode == http.StatusNotFound {
		exitCode = ExitNotFound
	}
	return newUserError(msg).
		withCode("sidecar.create_rejected").
		withDetail(detail + ".").
		withSuggestion(suggestion).
		withExitCode(exitCode).
		wrap(err)
}

// sidecarSizeRejected phrases a sidecar creation the API refused while a size
// was asked for, or returns nil when none was or the failure is another kind.
//
// A 400 with a size is almost always about the size, not the org: the image
// has not been built at that size, or it is a snapshot, which has none to
// choose. The generic rejection would send the developer to check their org.
func sidecarSizeRejected(msg, size, image string, err error) error {
	var se *circleci.StatusError
	if size == "" || !errors.As(err, &se) || se.StatusCode != http.StatusBadRequest {
		return nil
	}
	suggestion := "--size needs a system image (such as cimg-go:1.27-claude) that has been built at that size. " +
		"A snapshot keeps the size of the sidecar it was taken from: create the sidecar at the size you want, then snapshot it."
	if image == "" {
		suggestion = "The default image may not be built at " + size + " yet. Pass a system image with --image."
	}
	detail := "Size " + size
	if image != "" {
		detail += ", image " + image
	}
	if se.ServerMessage != "" {
		detail += ": " + se.ServerMessage
	}
	return newUserError(msg).
		withCode("sidecar.size_rejected").
		withDetail(detail + ".").
		withSuggestion(suggestion).
		withExitCode(ExitAPIError).
		wrap(err)
}

// outdatedSidecarAPI maps an unsupported output format to guidance that points
// the right way. The API is behind this binary, not ahead of it, so telling
// someone to upgrade chunk would send them in exactly the wrong direction —
// there is nothing newer to install, and installing it again would not help.
func outdatedSidecarAPI(err error) error {
	if !errors.Is(err, circleci.ErrOutputFormatUnsupported) {
		return nil
	}
	return newUserError("This build of chunk needs a newer CircleCI sidecar API.").
		withCode("sidecar.output_format_unsupported").
		withDetail("The API streamed command output in a format this build no longer reads.").
		withSuggestion("The API has not been updated yet. Install the latest release with 'chunk upgrade', " +
			"or if you built this from source, switch back to a released build until the API catches up.").
		wrap(err)
}

// namedSidecarError maps a failure to use the sidecar the user named with
// --sidecar-id: it is gone, paused or out of date. nil for any other failure.
func namedSidecarError(sidecarID string, err error) error {
	if unavailable := sidecarUnavailable(sidecarID, err); unavailable != nil {
		return unavailable
	}
	return GoneError(err)
}

// sidecarUnavailable maps the two conditions the API reports about a sidecar
// itself, rather than about the request, into guidance that names it: the
// sidecar no longer exists, or it is paused. Both leave a bare status code
// otherwise, and "409 Conflict" tells nobody that their sidecar went to sleep.
//
// Only call this on errors from requests addressed at a specific sidecar; see
// circleci.SidecarGone.
func sidecarUnavailable(sidecarID string, err error) error {
	switch {
	case circleci.SidecarGone(err):
		return newUserError(fmt.Sprintf("Sidecar %s no longer exists.", sidecarID)).
			withCode("sidecar.not_found").
			withSuggestion("See what you have with: chunk sidecar list\nOr create a new one with: chunk sidecar create").
			withExitCode(ExitNotFound).
			withoutDetail().
			wrap(err)
	case circleci.SidecarPaused(err):
		return newUserError(fmt.Sprintf("Sidecar %s is paused.", sidecarID)).
			withCode("sidecar.paused").
			withSuggestion(fmt.Sprintf("Sidecars pause when left idle. Running a command on it wakes it: "+
				"chunk sidecar exec --sidecar-id %s --command true", sidecarID)).
			withExitCode(ExitAPIError).
			withoutDetail().
			wrap(err)
	}
	return nil
}

func unreachableSidecar(sidecarID, commands string, err error) error {
	return newUserError(fmt.Sprintf("Could not reach sidecar %s.", sidecarID)).
		withCode("sidecar.unreachable").
		withDetail(fmt.Sprintf("Did not run: %s. Remote commands are not run locally.", commands)).
		withSuggestion("Check its state with 'chunk sidecar list', or provision a replacement with 'chunk sidecar create'.").
		withExitCode(ExitAPIError).
		wrap(err)
}

func missingWorkspace(sidecarID, dest, commands string, err error) error {
	return newUserError(fmt.Sprintf("Workspace not found on sidecar %s.", sidecarID)).
		withCode("sidecar.workspace_missing").
		withDetail(fmt.Sprintf("Expected it at %q. Did not run: %s. Remote commands are not run locally.", dest, commands)).
		withSuggestion("Run 'chunk sidecar setup' to prepare the workspace.").
		withExitCode(ExitNotFound).
		wrap(err)
}

// chunkSetupUserError phrases a *sidecar.ChunkSetupError, like sshSessionError,
// and returns nil for any other error. Its Error is the script's failure alone,
// for the callers that print that.
func chunkSetupUserError(err error) error {
	e, ok := errors.AsType[*sidecar.ChunkSetupError](err)
	if !ok {
		return nil
	}
	return newUserError(e.Message).
		withCode("sidecar.chunk_setup_failed").
		withSuggestion(e.Hint).
		withoutDetail().
		wrap(e)
}

// loneChunkSetupError returns the error chunkSetupUserError made when it is all
// that err joins, so that its message and suggestion are shown: errors.Join
// hides them. Any other err is returned as it is.
func loneChunkSetupError(err error) error {
	e := err
	for {
		joined, ok := e.(interface{ Unwrap() []error })
		if !ok {
			break
		}
		errs := joined.Unwrap()
		if len(errs) != 1 {
			return err
		}
		e = errs[0]
	}
	if ue, ok := errors.AsType[*userError](e); ok && ue.ErrorCode() == "sidecar.chunk_setup_failed" {
		return ue
	}
	return err
}

func sshSessionError(err error) error {
	if e, ok := errors.AsType[*sidecar.PublicKeyNotFoundError](err); ok {
		return newUserError(fmt.Sprintf("SSH public key not found: %s", e.KeyPath)).
			withCode("ssh.public_key_not_found").
			withSuggestion(fmt.Sprintf("Delete %s* and chunk will regenerate the pair on the next run.", e.IdentityFile)).
			withExitCode(ExitBadArgs).
			wrap(err)
	}
	if e, ok := errors.AsType[*sidecar.EncryptedKeyError](err); ok {
		return newUserError(fmt.Sprintf("SSH key is passphrase protected: %s", e.Path)).
			withCode("ssh.key_passphrase_protected").
			withSuggestion(fmt.Sprintf(
				"Remove the passphrase with: ssh-keygen -p -N \"\" -f %s (or delete %s* and chunk will regenerate an unprotected pair).",
				e.Path, e.Path)).
			withExitCode(ExitBadArgs).
			wrap(err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &userError{
			msg:        "Request timed out.",
			suggestion: "Try again. This request may time out on initial key registration.",
			err:        err,
		}
	}
	return nil
}

// userError is a structured error with a user-facing message, optional
// detail/suggestion, a namespaced code for machine parsing, and a specific
// exit code for script use. Construct with newUserError() and chain builder
// methods, or use struct literals within this package.
type userError struct {
	code       string // namespaced identifier, e.g. "auth.token_missing"
	msg        string
	detail     string
	suggestion string
	exitCode   int    // 0 means ExitGeneral
	errMsg     string // used only when err == nil
	err        error  // when set, Error() delegates to err.Error()
	hideDetail bool   // suppress the detail line entirely, see withoutDetail
	blocked    bool   // the user cannot proceed until they fix something, see TelemetryOutcome
}

// newUserError creates a userError with the given user-facing message.
// Chain builder methods to set additional fields.
func newUserError(msg string) *userError {
	return &userError{msg: msg}
}

func (e *userError) withCode(code string) *userError     { e.code = code; return e }
func (e *userError) withDetail(detail string) *userError { e.detail = detail; return e }
func (e *userError) withSuggestion(s string) *userError  { e.suggestion = s; return e }
func (e *userError) withExitCode(code int) *userError    { e.exitCode = code; return e }
func (e *userError) wrap(err error) *userError           { e.err = err; return e }
func (e *userError) wrapMsg(msg string) *userError       { e.errMsg = msg; return e }

// withoutDetail states that the message and suggestion say everything, so no
// detail line should be shown. Without it an empty detail falls back to the
// wrapped error, which leaks Go-level wrapping like "exec: 410 Gone — ..." and,
// when the message was translated from that same error, repeats itself.
func (e *userError) withoutDetail() *userError { e.hideDetail = true; return e }

// TelemetryOutcome satisfies telemetry.Classified. An error the user can fix
// (bad arguments, auth, a missing resource, or a project that is not set up)
// is a blocked run, not a chunk failure; API and unclassified errors stay
// failures.
func (e *userError) TelemetryOutcome() string {
	switch {
	case e.blocked, e.exitCode == ExitBadArgs, e.exitCode == ExitAuthError, e.exitCode == ExitNotFound:
		return telemetry.OutcomeBlocked
	}
	return telemetry.OutcomeFailure
}

func (e *userError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	if e.errMsg != "" {
		return e.errMsg
	}
	return e.msg
}

func (e *userError) UserMessage() string { return e.msg }
func (e *userError) Detail() string      { return e.detail }
func (e *userError) Suggestion() string  { return e.suggestion }
func (e *userError) Unwrap() error       { return e.err }

// HideDetail reports that this error is fully described by its message and
// suggestion, so the display must not fall back to the wrapped error.
func (e *userError) HideDetail() bool { return e.hideDetail }

// ErrorCode returns the namespaced error code, e.g. "auth.token_missing".
// Empty string means no code was set.
func (e *userError) ErrorCode() string { return e.code }

// warnUserError reports err as a warning, for commands that carry on after a
// failure instead of returning it. A userError is shown the way the root
// command shows one: message, then detail unless hidden, then suggestion.
func warnUserError(streams iostream.Streams, prefix string, err error) {
	var ue *userError
	if !errors.As(err, &ue) {
		streams.ErrPrintln(ui.ErrWarning(prefix + err.Error()))
		return
	}
	streams.ErrPrintln(ui.ErrWarning(prefix + ue.msg))
	detail := ue.detail
	if detail == "" {
		detail = ue.Error()
	}
	if !ue.hideDetail && detail != "" {
		streams.ErrPrintln(ui.Dim(detail))
	}
	if ue.suggestion != "" {
		streams.ErrPrintln("Suggestion: " + ue.suggestion)
	}
}

// UserExitCode returns the specific exit code for this error.
// Distinct from ExitCode() (the silent-exit interface).
func (e *userError) UserExitCode() int {
	if e.exitCode != 0 {
		return e.exitCode
	}
	return ExitGeneral
}

// groupRunE is the RunE for group (parent) commands that have no action of
// their own. It shows help when invoked with no arguments and returns a
// structured error for unknown subcommands.
func groupRunE(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		if err := cmd.Help(); err != nil {
			return fmt.Errorf("show help: %w", err)
		}
		return nil
	}
	return newUserError(fmt.Sprintf("%q is not a %s command. Run '%s --help' for available commands.", args[0], cmd.Name(), cmd.CommandPath())).
		withCode("command.unknown").
		withExitCode(ExitBadArgs)
}

// noArgs refuses arguments, as cobra.NoArgs does, with the exit code for bad
// arguments and without the usage text.
func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	cmd.SilenceUsage = true
	return newUserError(fmt.Sprintf("%s takes no arguments, got %q.", cmd.CommandPath(), args[0])).
		withCode("command.invalid_args").
		withSuggestion(fmt.Sprintf("Run '%s --help' to see its flags.", cmd.CommandPath())).
		withExitCode(ExitBadArgs).
		withoutDetail()
}

// errNoForce returns a structured error for when a confirmation prompt cannot
// be shown (no TTY / CI environment) and --force was not passed.
func errNoForce(action string) error {
	return newUserError(fmt.Sprintf("Cannot confirm %q without an interactive terminal.", action)).
		withCode("interactivity.no_force").
		withSuggestion("Pass --force to bypass this confirmation.").
		withExitCode(ExitBadArgs)
}

// exactArgs refuses any number of arguments but n, as cobra.ExactArgs does, with
// the exit code for bad arguments and without the usage text. It refuses an
// empty argument too: that is usually an unset shell variable.
func exactArgs(n int) cobra.PositionalArgs { //nolint:unparam // every caller takes one argument today
	return func(cmd *cobra.Command, args []string) error {
		var msg string
		switch {
		case len(args) != n:
			msg = fmt.Sprintf("%s takes exactly %d argument(s), got %d.", cmd.CommandPath(), n, len(args))
		case slices.Contains(args, ""):
			msg = fmt.Sprintf("%s got an empty argument.", cmd.CommandPath())
		default:
			return nil
		}
		cmd.SilenceUsage = true
		return newUserError(msg).
			withCode("command.invalid_args").
			withSuggestion("Run it as: " + cmd.UseLine()).
			withExitCode(ExitBadArgs).
			withoutDetail()
	}
}

// GoneError returns a formatted error when err contains a 410 Gone status, which
// the API uses for two distinct conditions: this CLI being too old for the API,
// and a sidecar being too old for the API. Returns nil for any other error. Use
// at the top of main's error path to intercept 410s before generic handling.
func GoneError(err error) error {
	var se *circleci.StatusError
	if !errors.As(err, &se) || se.StatusCode != http.StatusGone {
		return nil
	}

	// A 410 covers two unrelated conditions with opposite remedies, told apart by
	// the server's wording; see circleci.SidecarOutOfDate. The server's message
	// already names the remedy, so it is shown rather than replaced with a guess.
	if circleci.SidecarOutOfDate(err) {
		// Deliberately no detail. The server's message states the condition and
		// the remedy, both of which are already the message and the suggestion
		// here, so including it says the same thing three times over.
		return newUserError("This sidecar is out of date.").
			withCode("sidecar.out_of_date").
			withSuggestion("Recreate it with: chunk sidecar create").
			withExitCode(ExitAPIError).
			withoutDetail().
			wrap(err)
	}

	detail := se.ServerMessage
	if detail == "" {
		detail = "This server no longer supports this version of chunk CLI."
	}
	return newUserError("chunk CLI is out of date.").
		withCode("cli.upgrade_required").
		withDetail(detail).
		withSuggestion("Run `chunk upgrade` to get the latest version.").
		withExitCode(ExitAPIError).
		wrap(err)
}

// nonInteractive reports whether the process is running in a CI/CD environment.
// CI is set by most CI/CD systems to indicate non-interactive pipeline execution.
func nonInteractive() bool {
	return os.Getenv("CI") != ""
}

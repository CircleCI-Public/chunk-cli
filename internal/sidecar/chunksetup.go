package sidecar

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/gitexec"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
)

// ChunkSetupError reports that .chunk/setup was due and did not succeed.
type ChunkSetupError struct {
	SidecarID string
	Message   string
	Hint      string // what to do about it, shown as the suggestion
	Err       error  // the exec request's error, if that is what failed
}

func (e *ChunkSetupError) Error() string { return e.Message }

func (e *ChunkSetupError) Unwrap() error { return e.Err }

const (
	chunkSetupPath = ".chunk/setup"
	// chunkSetupTimeout is how long the script may run: factory's own limit.
	chunkSetupTimeout = 15 * time.Minute
	// chunkSetupLockWait outlasts a run that takes the whole of
	// chunkSetupTimeout.
	chunkSetupLockWait = 16 * time.Minute
	// chunkSetupLog is chunkSetupStateDir's log as messages show it.
	chunkSetupLog = "~/.local/state/chunk/setup.log"
	// setupLockedCode is chunkSetupScript's exit status when another run held
	// the lock for all of chunkSetupLockWait.
	setupLockedCode = 75
)

// setupInputs are the base names, as path.Match patterns, of the lockfiles and
// version pins a .chunk/setup installs from.
var setupInputs = []string{
	"pnpm-lock.yaml", "package-lock.json", "npm-shrinkwrap.json", "yarn.lock",
	"bun.lock", "bun.lockb", "go.mod", "go.sum", "uv.lock", "poetry.lock",
	"Pipfile.lock", "requirements*.txt", "Gemfile.lock", "Cargo.lock",
	"composer.lock", ".nvmrc", ".node-version", ".tool-versions",
	".python-version", ".ruby-version", "rust-toolchain", "rust-toolchain.toml",
	"mise.toml",
}

// setupScript says whether a sync of a directory has a .chunk/setup to run.
type setupScript int

const (
	setupNone     setupScript = iota
	setupRuns                 // the synced directory has one
	setupIgnored              // it has one, which git ignores
	setupRootOnly             // only the git root above it has one
)

// findChunkSetup looks for the .chunk/setup a sync of cwd would run. gitRoot is
// "" outside a git repo.
func findChunkSetup(ctx context.Context, cwd, gitRoot string) setupScript {
	if isFile(filepath.Join(cwd, chunkSetupPath)) {
		if gitRoot != "" && gitIgnores(ctx, cwd, chunkSetupPath) {
			return setupIgnored
		}
		return setupRuns
	}
	if gitRoot != "" && gitRoot != cwd && isFile(filepath.Join(gitRoot, chunkSetupPath)) &&
		!gitIgnores(ctx, gitRoot, chunkSetupPath) {
		return setupRootOnly
	}
	return setupNone
}

// warnChunkSetupSkipped says that .chunk/setup was not run because files were
// not synced, when a sync of dir would have run it or warned about it.
func warnChunkSetupSkipped(ctx context.Context, dir string, status iostream.StatusFunc) {
	cwd, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	gitRoot, _ := findGitRootFrom(cwd)
	switch findChunkSetup(ctx, cwd, gitRoot) {
	case setupRuns, setupRootOnly:
		status(iostream.LevelWarn, ".chunk/setup was not run because of --skip-sync.")
	case setupNone, setupIgnored:
	}
}

// gitIgnores reports whether git ignores the file at rel in dir. A tracked file
// is not ignored, whatever the ignore rules say.
func gitIgnores(ctx context.Context, dir, rel string) bool {
	return (gitexec.Runner{Dir: dir}).Run(ctx, "check-ignore", "-q", rel) == nil
}

// chunkSetupFor reports whether a sync of cwd has a .chunk/setup to run, and
// the record line that says the sidecar already ran it. The line is empty when
// the script has to run on every sync.
func chunkSetupFor(ctx context.Context, sidecarID, workspace, cwd, gitRoot string, status iostream.StatusFunc) (bool, string) {
	switch findChunkSetup(ctx, cwd, gitRoot) {
	case setupNone:
		return false, ""
	case setupIgnored:
		status(iostream.LevelWarn, ".chunk/setup was not run: git ignores it, so it is not synced.")
		return false, ""
	case setupRootOnly:
		status(iostream.LevelWarn, fmt.Sprintf(".chunk/setup at %s was not run: only %s is synced.", gitRoot, cwd))
		return false, ""
	case setupRuns:
	}
	digest, err := setupDigest(ctx, cwd)
	if err != nil {
		status(iostream.LevelWarn, fmt.Sprintf("Could not tell whether .chunk/setup already ran, so it runs again: %v", err))
		return true, ""
	}
	if gitRoot != "" && hasNestedRepo(ctx, cwd) {
		return true, ""
	}
	return true, sidecarID + " " + digest + " " + workspace
}

// isFile reports whether name is a regular file.
func isFile(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.Mode().IsRegular()
}

// hasNestedRepo reports whether dir holds a submodule or another nested git repo
// with a .git inside. It says true when git cannot tell.
func hasNestedRepo(ctx context.Context, dir string) bool {
	repos, err := nestedRepos(ctx, gitexec.Runner{Dir: dir})
	if err != nil {
		return true
	}
	for _, rel := range repos {
		if _, err := os.Stat(filepath.Join(dir, rel, ".git")); err == nil {
			return true
		}
	}
	return false
}

// chunkSetupStateDir is where a sidecar keeps the record and log of .chunk/setup.
func chunkSetupStateDir() string {
	return sidecarHome() + "/.local/state/chunk"
}

// isSetupInput reports whether a file with this base name is a lockfile or
// version pin.
func isSetupInput(base string) bool {
	return slices.ContainsFunc(setupInputs, func(pattern string) bool {
		ok, _ := path.Match(pattern, base)
		return ok
	})
}

// chunkSetupScript is the command that runs .chunk/setup in workspace, unless
// rec is already the sidecar's record. It prints "running" when it starts the
// script, and gives the script's own exit status. When it cannot start the
// script it prints no "running" and gives a status of its own: setupLockedCode
// when another run held the lock, another non-zero one otherwise, such as when
// bash or timeout is missing.
func chunkSetupScript(workspace, rec string) string {
	return fmt.Sprintf(`cd %[1]s && [ -f .chunk/setup ] || { echo ".chunk/setup is not in the synced workspace" >&2; exit 1; }
state=%[2]s
mkdir -p "$state" || exit 1
rec=%[3]s
done_already() { [ -n "$rec" ] && grep -qxF -- "$rec" "$state/setup-done" 2>/dev/null; }
done_already && exit 0
if command -v flock >/dev/null; then
  exec 9>"$state/setup.lock"
  flock -w %[4]d 9 || { echo "another .chunk/setup is still running" >&2; exit %[6]d; }
  done_already && exit 0
fi
for c in bash timeout; do command -v "$c" >/dev/null || { echo "$c is not installed" >&2; exit 127; }; done
rm -f "$state/setup-done"
echo running
timeout -k 5 %[5]d bash .chunk/setup >"$state/setup.log" 2>&1 </dev/null 9>&-
code=$?
if [ "$code" -eq 0 ]; then [ -z "$rec" ] || echo "$rec" >"$state/setup-done"; exit 0; fi
tail -n 200 "$state/setup.log" >&2
exit "$code"
`, ShellEscape(workspace), ShellEscape(chunkSetupStateDir()), ShellEscape(rec),
		int(chunkSetupLockWait.Seconds()), int(chunkSetupTimeout.Seconds()), setupLockedCode)
}

// setupDigest is the sha256 over .chunk/setup, the lockfiles and version pins
// of cwd, and cwd's path relative to the git root. In a git repo those files
// count at any depth under cwd unless git ignores them; outside one, only those
// directly in cwd do.
func setupDigest(ctx context.Context, cwd string) (string, error) {
	gitRoot, err := findGitRootFrom(cwd)
	if err != nil {
		return "", fmt.Errorf("find git root: %w", err)
	}
	rel := "."
	var listed []string
	if gitRoot == "" {
		entries, err := os.ReadDir(cwd)
		if err != nil {
			return "", fmt.Errorf("list files: %w", err)
		}
		for _, e := range entries {
			if !e.IsDir() {
				listed = append(listed, e.Name())
			}
		}
	} else {
		if rel, err = filepath.Rel(gitRoot, cwd); err != nil {
			return "", fmt.Errorf("locate %s in its repo: %w", cwd, err)
		}
		out, err := (gitexec.Runner{Dir: cwd}).Output(ctx, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		if err != nil {
			return "", fmt.Errorf("list files: %w", err)
		}
		listed = splitZ(string(out))
	}
	inputs := []string{chunkSetupPath}
	for _, p := range listed {
		if isSetupInput(path.Base(p)) {
			inputs = append(inputs, p)
		}
	}
	slices.Sort(inputs)

	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00", filepath.ToSlash(rel))
	for _, p := range slices.Compact(inputs) {
		data, err := os.ReadFile(filepath.Join(cwd, filepath.FromSlash(p)))
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted, but not yet in the index
		}
		if err != nil {
			return "", fmt.Errorf("read setup input: %w", err)
		}
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", p, len(data))
		_, _ = h.Write(data)
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// preSyncCommand makes the workspace before a sync, and drops the record of
// .chunk/setup unless it is rec. With a script to run it also lists what git
// ignores in the workspace, for the sync to keep, and drops the record when git
// cannot say.
func preSyncCommand(workspace string, hasScript bool, rec string) string {
	ws, record := ShellEscape(workspace), ShellEscape(chunkSetupStateDir()+"/setup-done")
	if !hasScript {
		return "mkdir -p " + ws + " && rm -f " + record
	}
	return strings.Join([]string{
		"mkdir -p " + ws + " || exit 1",
		"rec=" + ShellEscape(rec),
		`{ [ -n "$rec" ] && grep -qxF -- "$rec" ` + record + ` 2>/dev/null; } || rm -f ` + record + ` || exit 1`,
		"[ -e " + ws + "/.git ] && git -C " + ws + " ls-files -z --others --ignored --exclude-standard --directory || rm -f " + record,
	}, "\n")
}

// runChunkSetup runs the synced tree's .chunk/setup on the sidecar unless this
// sidecar's record is already rec. rec is the record line to match and write,
// when it is empty the script always runs and is not recorded. It returns a *ChunkSetupError
// when the script was due and did not succeed.
func runChunkSetup(ctx context.Context, client *circleci.Client, sidecarID, workspace, rec string, status iostream.StatusFunc) error {
	var stdout, stderr strings.Builder
	var started time.Time
	onOutput := func(stream string, data []byte) {
		if stream == circleci.StreamStderr {
			_, _ = stderr.Write(data)
			return
		}
		_, _ = stdout.Write(data)
		if started.IsZero() && strings.HasPrefix(stdout.String(), "running\n") {
			started = time.Now()
			status(iostream.LevelInfo, fmt.Sprintf("running .chunk/setup on sidecar %s...", sidecarID))
		}
	}
	code, err := ClientExec(ctx, &PoolEntry{ID: sidecarID, Client: client}, chunkSetupScript(workspace, rec), nil, onOutput, nil)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		failure := &ChunkSetupError{
			SidecarID: sidecarID,
			Message:   fmt.Sprintf(".chunk/setup failed on sidecar %s: %v", sidecarID, err),
			Hint:      "Run again; .chunk/setup is retried on the next sync.",
			Err:       err,
		}
		// Gone or out of date is the sidecar's failure, not the script's.
		if !isStaleSyncError(err) {
			status(iostream.LevelError, failure.Message)
		}
		return failure
	}
	if code == 0 {
		if !started.IsZero() {
			status(iostream.LevelDone, fmt.Sprintf(".chunk/setup finished on sidecar %s in %s", sidecarID, time.Since(started).Round(time.Second)))
		}
		return nil
	}

	var ran time.Duration
	if !started.IsZero() {
		ran = max(time.Since(started), 1)
	}
	failure := chunkSetupFailure(sidecarID, code, ran)
	line := strings.TrimSuffix(failure.Message, ".")
	if ran > 0 {
		line += ". Log on the sidecar: " + chunkSetupLog
	}
	if out := strings.TrimRight(stderr.String(), "\n"); out != "" && (ran > 0 || code != setupLockedCode) {
		line += "\n" + out
	}
	status(iostream.LevelError, line)
	return failure
}

// chunkSetupFailure phrases a non-zero exit of chunkSetupScript. ran is how long
// .chunk/setup ran, 0 when it never started: only then are the script's own
// exit statuses the wrapper's.
func chunkSetupFailure(sidecarID string, code int, ran time.Duration) *ChunkSetupError {
	switch {
	case ran == 0 && code == setupLockedCode:
		return &ChunkSetupError{
			SidecarID: sidecarID,
			Message:   fmt.Sprintf("another .chunk/setup is still running on sidecar %s after %d minutes.", sidecarID, int(chunkSetupLockWait.Minutes())),
			Hint:      "Wait for the other run to finish, then run again.",
		}
	case ran == 0:
		return &ChunkSetupError{
			SidecarID: sidecarID,
			Message:   fmt.Sprintf(".chunk/setup could not start on sidecar %s (exit status %d).", sidecarID, code),
			Hint:      "See the error above. The sidecar image needs bash, timeout and a writable home directory.",
		}
	}
	reason := fmt.Sprintf("exit status %d", code)
	// timeout exits 124, or 137 when it had to kill the script. 137 before the
	// limit is something else killing it, such as running out of memory.
	if code == 124 || code == 137 && ran >= chunkSetupTimeout {
		reason = fmt.Sprintf("timed out after %s", chunkSetupTimeout)
	}
	return &ChunkSetupError{
		SidecarID: sidecarID,
		Message:   fmt.Sprintf(".chunk/setup failed on sidecar %s (%s).", sidecarID, reason),
		Hint:      "See its output above. Fix .chunk/setup and run again; it is retried on the next sync.",
	}
}

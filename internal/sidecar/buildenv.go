package sidecar

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
)

// SetupScriptPath is where a repo keeps the script that sets up its
// environment, relative to the repo's root.
const SetupScriptPath = ".chunk/setup"

// DefaultCloneRoot is where factory keeps its clones on a sidecar, one at
// DefaultCloneRoot/OWNER/NAME. The build clones there so that a session
// sidecar's factory fetches the clone in the snapshot rather than cloning
// afresh.
const DefaultCloneRoot = "$HOME/.factory/headless/repos"

// envRepoDir names the variable holding the repo's clone dir on the sidecar,
// set for each build step about the repo, setup scripts included.
const envRepoDir = "CHUNK_REPO_DIR"

// BuildEnvOptions are the inputs to BuildEnv.
type BuildEnvOptions struct {
	Client    *circleci.Client
	SidecarID string
	// Repos are the environment's repos, each OWNER/NAME, cloned and set up
	// in order.
	Repos []string
	// Setups overrides a repo's committed .chunk/setup with a script's
	// contents, by OWNER/NAME, so a script can be tried before it is
	// committed.
	Setups map[string][]byte
	// CloneRoot is the sidecar dir the repos are cloned under, a shell word
	// the sidecar expands; DefaultCloneRoot when "".
	CloneRoot string
	// SkipClaude leaves Claude Code as the image has it.
	SkipClaude bool
	Streams    iostream.Streams
	Status     iostream.StatusFunc
}

// RepoBuild is what BuildEnv did for one repo.
type RepoBuild struct {
	Repo string
	// Commit is the commit the repo was set up at.
	Commit string
	// Setup is the sha256 of the setup script that ran, "" when the repo has
	// none. A change to it is what makes a snapshot stale.
	Setup string
	// Override is set when the script came from Setups, not the repo.
	Override bool
}

// BuildStepError is a build step that ran on the sidecar and failed.
type BuildStepError struct {
	Step     string
	ExitCode int
}

func (e *BuildStepError) Error() string {
	return fmt.Sprintf("build step %q exited with status %d", e.Step, e.ExitCode)
}

// BuildEnv sets up an environment's repos on a sidecar with no secrets: it
// clones each repo, runs its .chunk/setup in the clone, and brings Claude Code
// up to date, so a snapshot of the sidecar starts sessions already set up.
func BuildEnv(ctx context.Context, opts BuildEnvOptions) ([]RepoBuild, error) {
	if err := ensureSSHKey(opts.Status); err != nil {
		return nil, err
	}
	root := opts.CloneRoot
	if root == "" {
		root = DefaultCloneRoot
	}
	// The root goes to each step in an env var, which nothing expands, so
	// expand it on the sidecar once here.
	expanded, err := capture(ctx, opts, `eval "printf %s "`+ShellEscape(root), nil)
	if err != nil {
		return nil, fmt.Errorf("expand clone root %q: %w", root, err)
	}
	if !strings.HasPrefix(expanded, "/") {
		return nil, fmt.Errorf("clone root %q expands to %q on the sidecar, not an absolute path", root, expanded)
	}
	root = expanded

	builds := make([]RepoBuild, 0, len(opts.Repos))
	for _, repo := range opts.Repos {
		b, err := buildRepo(ctx, opts, root, repo)
		if err != nil {
			return builds, err
		}
		builds = append(builds, b)
	}

	if !opts.SkipClaude {
		opts.Status(iostream.LevelStep, "Updating Claude Code...")
		if err := runStep(ctx, opts, "claude", claudeScript, nil); err != nil {
			return builds, err
		}
	}

	opts.Status(iostream.LevelStep, "Cleaning up...")
	if err := runStep(ctx, opts, "cleanup", cleanupScript, nil); err != nil {
		return builds, err
	}
	return builds, nil
}

func buildRepo(ctx context.Context, opts BuildEnvOptions, root, repo string) (RepoBuild, error) {
	b := RepoBuild{Repo: repo}
	dir := root + "/" + repo

	opts.Status(iostream.LevelStep, "Cloning "+repo+"...")
	clone := fmt.Sprintf(cloneScript, ShellEscape("https://github.com/"+repo+".git"))
	if err := runStep(ctx, opts, "clone "+repo, clone, map[string]string{envRepoDir: dir}); err != nil {
		return b, err
	}
	commit, err := capture(ctx, opts, `git -C "$CHUNK_REPO_DIR" rev-parse HEAD`, map[string]string{envRepoDir: dir})
	if err != nil {
		return b, err
	}
	b.Commit = strings.TrimSpace(commit)

	script, override := opts.Setups[repo]
	b.Override = override
	if !override {
		// The committed script, if any. Its contents are read back so the
		// build records the hash of what ran.
		out, err := capture(ctx, opts, `cd "$CHUNK_REPO_DIR" && if [ -f `+SetupScriptPath+` ]; then cat `+SetupScriptPath+`; fi`, map[string]string{envRepoDir: dir})
		if err != nil {
			return b, err
		}
		script = []byte(out)
	}
	if len(bytes.TrimSpace(script)) == 0 {
		opts.Status(iostream.LevelInfo, repo+" has no "+SetupScriptPath+"; skipping setup")
		return b, nil
	}
	sum := sha256.Sum256(script)
	b.Setup = hex.EncodeToString(sum[:])

	source := SetupScriptPath
	if override {
		source = "local override"
	}
	opts.Status(iostream.LevelStep, fmt.Sprintf("Running %s setup (%s, sha256 %s)...", repo, source, b.Setup[:12]))
	env := map[string]string{"CHUNK_REPO": repo, envRepoDir: dir}
	// The script goes over stdin to a file outside the clone, so an override
	// leaves the clone as origin has it.
	run := `set -e; f=$(mktemp /tmp/chunk-setup.XXXXXX); cat > "$f"; chmod +x "$f"; cd "$CHUNK_REPO_DIR"; ` +
		`rc=0; bash -l "$f" || rc=$?; rm -f "$f"; exit $rc`
	if err := runStepStdin(ctx, opts, "setup "+repo, "bash -c "+ShellEscape(run), env, bytes.NewReader(script)); err != nil {
		return b, err
	}
	opts.Status(iostream.LevelDone, repo+" set up")
	return b, nil
}

// cloneScript clones %s to $CHUNK_REPO_DIR as factory does, or fetches and
// resets a clone already there to origin's default branch.
const cloneScript = `set -euo pipefail
if [ -d "$CHUNK_REPO_DIR/.git" ]; then
  git -C "$CHUNK_REPO_DIR" fetch --quiet origin
  git -C "$CHUNK_REPO_DIR" checkout --quiet --detach origin/HEAD
else
  mkdir -p "$(dirname "$CHUNK_REPO_DIR")"
  git clone --quiet %s "$CHUNK_REPO_DIR"
fi
git -C "$CHUNK_REPO_DIR" config fetch.prune false
git -C "$CHUNK_REPO_DIR" config remote.origin.prune false
git -C "$CHUNK_REPO_DIR" log -1 --format='%%h %%s'
`

// claudeScript brings Claude Code up to date, installing it when the image
// has none.
const claudeScript = `set -euo pipefail
export PATH="$HOME/.local/bin:$PATH"
if command -v claude >/dev/null 2>&1; then
  claude update || true
else
  curl -fsSL https://claude.ai/install.sh | bash
fi
# The update installs to ~/.local/bin, ahead of the image's copy on PATH;
# forget where bash found claude before it.
hash -r
command -v claude
claude --version
`

// cleanupScript removes what the build leaves behind that a snapshot should
// not keep.
const cleanupScript = `rm -f /tmp/chunk-setup.* ~/.bash_history
sudo rm -rf /var/lib/apt/lists/* 2>/dev/null || true
df -h / | tail -1
`

func runStep(ctx context.Context, opts BuildEnvOptions, step, script string, env map[string]string) error {
	return runStepStdin(ctx, opts, step, "bash -l -c "+ShellEscape(script), env, nil)
}

func runStepStdin(ctx context.Context, opts BuildEnvOptions, step, command string, env map[string]string, stdin io.Reader) error {
	session, err := OpenSession(ctx, opts.Client, opts.SidecarID, false)
	if err != nil {
		return fmt.Errorf("open a session on the sidecar: %w", err)
	}
	code, _, err := StreamOverSSH(ctx, session, command, stdin, env, opts.Streams.Out, opts.Streams.Err)
	if err != nil {
		return fmt.Errorf("run build step %q: %w", step, err)
	}
	if code != 0 {
		return &BuildStepError{Step: step, ExitCode: code}
	}
	return nil
}

func capture(ctx context.Context, opts BuildEnvOptions, script string, env map[string]string) (string, error) {
	session, err := OpenSession(ctx, opts.Client, opts.SidecarID, false)
	if err != nil {
		return "", fmt.Errorf("open a session on the sidecar: %w", err)
	}
	res, err := ExecOverSSH(ctx, session, "bash -c "+ShellEscape(script), nil, env)
	if err != nil {
		return "", err
	}
	if res.ExitCode != 0 {
		return "", fmt.Errorf("%s: exit %d: %s", script, res.ExitCode, strings.TrimSpace(res.Stderr))
	}
	return res.Stdout, nil
}

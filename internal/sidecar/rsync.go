package sidecar

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/gitexec"
	"github.com/CircleCI-Public/chunk-cli/internal/gitremote"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
)

// proxyErrDrainTimeout bounds how long a failed rsync waits for the SSH proxy
// goroutine to report why it gave up. Long enough for an in-flight WebSocket
// dial to resolve after the proxy is cancelled, short enough not to be felt.
const proxyErrDrainTimeout = 200 * time.Millisecond

// RsyncSync syncs the local working tree (rooted at cwd) to a sidecar using
// rsync over an SSH-over-WebSocket tunnel. Files git ignores are excluded;
// outside a git repo, files a .gitignore lists are. In a normal checkout,
// .git is copied so the remote has a fully functional git repo. In a git
// worktree, .git is a local pointer file that
// would be broken on the sidecar, so it is excluded and a fresh git repo is
// initialised on the remote instead. workdir overrides the destination path;
// defaults to /home/user/<repo name from git remote>.
func RsyncSync(ctx context.Context,
	client *circleci.Client, sidecarID, workdir, cwd string,
	status iostream.StatusFunc) error {

	_, err := rsyncTo(ctx, client, sidecarID, workdir, cwd, true, false, status)
	return err
}

// RsyncSyncEphemeral syncs like RsyncSync but neither reads nor writes the
// active sidecar file. workdir is required.
func RsyncSyncEphemeral(ctx context.Context,
	client *circleci.Client, sidecarID, workdir, cwd string,
	status iostream.StatusFunc) error {

	if workdir == "" {
		return fmt.Errorf("rsync: workdir is required for an ephemeral sync")
	}
	_, err := rsyncTo(ctx, client, sidecarID, workdir, cwd, false, false, status)
	return err
}

// rsyncPoolSidecar syncs the local tree at cwd to one pool member's repoPath.
// retryOn404 tolerates a sidecar that was only just created and is not yet
// reachable. Pool members are driven concurrently, so nothing is persisted to
// the shared active-sidecar file.
func rsyncPoolSidecar(ctx context.Context, client *circleci.Client,
	sidecarID string, retryOn404 bool, repoPath, cwd string,
	status iostream.StatusFunc) error {

	_, err := rsyncTo(ctx, client, sidecarID, repoPath, cwd, false, retryOn404, status)
	return err
}

// rsyncTo syncs cwd to the sidecar and returns the workspace it synced to.
func rsyncTo(ctx context.Context, client *circleci.Client,
	sidecarID, workdir, cwd string, persist, retryOn404 bool,
	status iostream.StatusFunc) (string, error) {

	sess, err := OpenSession(ctx, client, sidecarID, retryOn404)
	if err != nil {
		return "", fmt.Errorf("rsync: open session: %w", err)
	}

	// Detect a git worktree by walking up from cwd to find the git root, then
	// checking whether .git there is a file (worktree pointer) or a directory
	// (normal checkout). Walking up ensures detection works when chunk is run
	// from a subdirectory of the worktree.
	gitRoot, _ := findGitRootFrom(cwd)
	var isWorktree bool
	if gitRoot != "" {
		if gitInfo, statErr := os.Stat(filepath.Join(gitRoot, ".git")); statErr == nil {
			isWorktree = !gitInfo.IsDir()
		}
	}

	// In a worktree, fetch the origin URL once; it is used for workspace
	// resolution (to parse the repo name) and to configure the remote on the
	// sidecar after init.
	var worktreeOriginURL string
	if isWorktree {
		originURL, execErr := gitremote.URL(ctx, gitRoot, "origin")
		if execErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return "", fmt.Errorf("rsync: read git remote origin: %w", ctxErr)
			}
			status(iostream.LevelWarn, fmt.Sprintf("Could not read git remote origin: %v", execErr))
		} else {
			worktreeOriginURL = originURL
		}
	}

	repoPath := workdir
	if persist {
		repoPath, err = rsyncWorkspace(ctx, workdir, cwd, worktreeOriginURL, isWorktree, status)
		if err != nil {
			return "", err
		}
		if err := persistWorkspace(ctx, repoPath); err != nil {
			status(iostream.LevelWarn, fmt.Sprintf("Could not save workspace: %v", err))
		}
	}

	status(iostream.LevelInfo, fmt.Sprintf("Syncing workspace %s...", repoPath))

	if err := ensureRemoteRsync(ctx, sess); err != nil {
		return "", err
	}

	// The script is looked for from an absolute path, or no git root is found
	// above a relative one. The files are still picked by cwd as given: knowing
	// the root would change which ones are left out.
	setupDir, err := filepath.Abs(cwd)
	if err != nil {
		return "", fmt.Errorf("rsync: %w", err)
	}
	setupRoot, _ := findGitRootFrom(setupDir)
	hasScript, rec := chunkSetupFor(ctx, sidecarID, repoPath, setupDir, setupRoot, status) // gives the warnings
	preSync := "sh -c " + ShellEscape(preSyncCommand(repoPath, hasScript, rec))
	result, err := ExecOverSSH(ctx, sess, preSync, nil, nil)
	if err != nil {
		return "", fmt.Errorf("rsync: mkdir: %w", err)
	} else if result.ExitCode != 0 {
		return "", fmt.Errorf("rsync: mkdir %s: %s", repoPath, result.Stderr)
	}
	var sidecarIgnored []string
	if hasScript {
		sidecarIgnored = splitZ(result.Stdout)
	}

	flags, keptAll, cleanup, err := syncFilterFlags(ctx, cwd, gitRoot, sidecarIgnored)
	if err != nil {
		return "", err
	}
	defer cleanup()
	if !keptAll {
		rec = "" // the sync may delete what the script installed
	}
	if isWorktree {
		// Exclude the .git pointer file: rsync --delete does not remove excluded
		// destination files, so a stale pointer from a previous run stays on the
		// sidecar. We clean it up and rebuild a proper git repo after the sync.
		flags = append(flags, "--exclude=/.git")
	}
	src := strings.TrimRight(cwd, "/") + "/"
	if err := runRsync(ctx, sess, flags, src, remotePath(repoPath)); err != nil {
		return "", err
	}

	if isWorktree {
		if err := initWorktreeGitRepo(ctx, sess, repoPath, worktreeOriginURL); err != nil {
			return "", fmt.Errorf("rsync: %w", err)
		}
	}

	if hasScript {
		if err := runChunkSetup(ctx, client, sidecarID, repoPath, rec, status); err != nil {
			return "", fmt.Errorf("run .chunk/setup: %w", err)
		}
	}

	status(iostream.LevelDone, "Synced")
	return repoPath, nil
}

// RsyncPull copies a sidecar's workspace at repoPath into localDir, the reverse
// of RsyncSyncEphemeral: localDir ends up mirroring the workspace's files,
// minus files git ignores there. The workspace must be a git repo, and so must
// localDir. No .git, at any depth, is copied and localDir's own is left alone,
// so a sidecar's git config and hooks never reach this machine. Files localDir
// tracks but git ignores are left alone too: the workspace may not have them,
// so their absence there is no reason to delete them. Anything else in
// localDir that is not in the workspace is deleted, so localDir must be a
// directory chunk owns.
func RsyncPull(ctx context.Context,
	client *circleci.Client, sidecarID, repoPath, localDir string,
	status iostream.StatusFunc) error {

	if repoPath == "" || localDir == "" {
		return fmt.Errorf("rsync pull: workspace and local directory are required")
	}
	sess, err := OpenSession(ctx, client, sidecarID, false)
	if err != nil {
		return fmt.Errorf("rsync pull: open session: %w", err)
	}
	if err := ensureRemoteRsync(ctx, sess); err != nil {
		return err
	}

	status(iostream.LevelInfo, fmt.Sprintf("Pulling workspace %s...", repoPath))
	excludes, err := ignoredPaths(ctx, sess, repoPath)
	if err != nil {
		return err
	}
	tracked, err := trackedIgnoredPaths(ctx, localDir)
	if err != nil {
		return err
	}
	excludeFile, err := writeExcludeFile(append(excludes, tracked...))
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(excludeFile) }()

	// Excluding every .git, not just the root's, keeps a nested repo's config
	// and hooks on the sidecar too. An excluded path is also protected from
	// --delete, which is what keeps localDir's own .git.
	flags := []string{"--archive", "--delete", "--exclude=.git", "--exclude-from=" + excludeFile}
	src := strings.TrimRight(repoPath, "/") + "/"
	dst := strings.TrimRight(localDir, "/") + "/"
	if err := runRsync(ctx, sess, flags, remotePath(src), dst); err != nil {
		return err
	}
	status(iostream.LevelDone, "Pulled")
	return nil
}

// ignoredPaths asks git on the sidecar which paths in repoPath it ignores,
// each anchored to the workspace root so it excludes that path alone. Git
// answers rather than rsync reading .gitignore itself: rsync's merge only
// approximates git's rules, missing .git/info/exclude and the global excludes
// file, and the sidecar's rsync would have to parse it as the sender.
func ignoredPaths(ctx context.Context, sess *Session, repoPath string) ([]string, error) {
	cmd := "git -C " + ShellEscape(repoPath) + " ls-files -z --others --ignored --exclude-standard --directory"
	result, err := ExecOverSSH(ctx, sess, cmd, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("rsync pull: list ignored files: %w", err)
	}
	if result.ExitCode != 0 {
		return nil, fmt.Errorf("rsync pull: list ignored files: exit %d: %s", result.ExitCode, result.Stderr)
	}
	return anchoredPaths(splitZ(result.Stdout)), nil
}

// gitIgnoredPaths lists what git ignores under dir, then does the same in
// each submodule and untracked nested repo under dir, each path relative to
// dir. git ls-files never looks inside a nested repo, so each answers for
// itself. A submodule with no .git, one never initialized, holds nothing
// to list.
func gitIgnoredPaths(ctx context.Context, dir string) ([]string, error) {
	git := gitexec.Runner{Dir: dir}
	ignored, err := git.Output(ctx, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, fmt.Errorf("list ignored files: %w", err)
	}
	paths := splitZ(string(ignored))

	nested, err := nestedRepos(ctx, git)
	if err != nil {
		return nil, err
	}
	for _, rel := range nested {
		if _, err := os.Stat(filepath.Join(dir, rel, ".git")); err != nil {
			continue // uninitialized submodule
		}
		sub, err := gitIgnoredPaths(ctx, filepath.Join(dir, rel))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rel, err)
		}
		for _, p := range sub {
			paths = append(paths, path.Join(rel, p)+trailingSlash(p))
		}
	}
	return paths, nil
}

// nestedRepos lists, relative to git's Dir, each submodule (a gitlink, mode
// 160000) and each untracked directory git shows as a nested repo (an entry
// ending in "/", as git ls-files lists a directory holding its own .git).
func nestedRepos(ctx context.Context, git gitexec.Runner) ([]string, error) {
	staged, err := git.Output(ctx, "ls-files", "-z", "--stage")
	if err != nil {
		return nil, fmt.Errorf("list nested repos: %w", err)
	}
	var repos []string
	for _, entry := range splitZ(string(staged)) {
		meta, p, ok := strings.Cut(entry, "\t")
		if ok && strings.HasPrefix(meta, "160000 ") {
			repos = append(repos, p)
		}
	}

	others, err := git.Output(ctx, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("list nested repos: %w", err)
	}
	for _, p := range splitZ(string(others)) {
		if dir, ok := strings.CutSuffix(p, "/"); ok {
			repos = append(repos, dir)
		}
	}
	return repos, nil
}

// splitZ splits git's -z output into its paths. -z keeps git from quoting
// paths with unusual characters, which would then match nothing.
func splitZ(out string) []string {
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// trailingSlash keeps the slash git marks a directory with, which path.Join
// drops, so the exclude matches only that directory.
func trailingSlash(p string) string {
	if strings.HasSuffix(p, "/") {
		return "/"
	}
	return ""
}

// anchoredPaths turns git's paths into rsync excludes, each anchored to the
// transfer's root so it excludes that path alone.
func anchoredPaths(paths []string) []string {
	anchored := make([]string, 0, len(paths))
	for _, p := range paths {
		anchored = append(anchored, "/"+escapeRsyncPattern(p))
	}
	return anchored
}

// trackedIgnoredPaths lists the files git tracks in localDir that its ignore
// rules match, each anchored like ignoredPaths' paths. A sidecar's workspace
// may not have them, so a pull must not delete them.
func trackedIgnoredPaths(ctx context.Context, localDir string) ([]string, error) {
	out, err := (gitexec.Runner{Dir: localDir}).Output(ctx, "ls-files", "-z", "--cached", "--ignored", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("rsync pull: list tracked ignored files: %w", err)
	}
	return anchoredPaths(splitZ(string(out))), nil
}

// escapeRsyncPattern makes rsync match path literally. rsync reads an exclude
// containing *, ? or [ as a wildcard pattern, where a backslash escapes the
// next character; without one of those, a backslash is literal.
func escapeRsyncPattern(path string) string {
	if !strings.ContainsAny(path, "*?[") {
		return path
	}
	var b strings.Builder
	for _, r := range path {
		if strings.ContainsRune(`*?[\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// writeExcludeFile writes patterns, one per line, to a temporary file for
// rsync's --exclude-from and returns its path.
func writeExcludeFile(patterns []string) (string, error) {
	f, err := os.CreateTemp("", "chunk-rsync-exclude-")
	if err != nil {
		return "", fmt.Errorf("rsync: create exclude file: %w", err)
	}
	_, werr := f.WriteString(strings.Join(patterns, "\n") + "\n")
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("rsync: write exclude file: %w", err)
	}
	return f.Name(), nil
}

// gitignoreFilter has rsync read each directory's .gitignore itself. It reads
// every line as an exclude, so a "!" negation excludes a file of that name
// rather than re-including one.
const gitignoreFilter = "--filter=:- .gitignore"

// mirrorFlags make an rsync destination an exact copy of the source, minus
// what the caller excludes.
func mirrorFlags() []string {
	return []string{"--archive", "--delete"}
}

// keepSidecarIgnored picks, from the paths git ignores on the sidecar, the ones
// a sync has to exclude to keep: those that are not in the local tree at cwd.
// One that is there is synced, or is in local, the paths git ignores here, and
// so excluded already. keptAll is false when the sync goes into a directory
// that git ignores as a whole on the sidecar but not here, such as one holding a
// tracked file: what only the sidecar has in there is deleted.
func keepSidecarIgnored(cwd string, local, sidecar []string) (keep []string, keptAll bool) {
	keptAll = true
	for _, p := range sidecar {
		if _, err := os.Lstat(filepath.Join(cwd, filepath.FromSlash(p))); err != nil {
			keep = append(keep, p)
			continue
		}
		if strings.HasSuffix(p, "/") && !slices.ContainsFunc(local, func(l string) bool {
			return l == p || strings.HasSuffix(l, "/") && strings.HasPrefix(p, l)
		}) {
			keptAll = false
		}
	}
	return keep, keptAll
}

// syncFilterFlags are the rsync flags for a sync of cwd. In a git repo they
// exclude the paths git ignores under cwd, including inside submodules and
// nested repos. Git answers rather than rsync reading .gitignore: rsync reads a
// "!" negation as one more exclude, macOS's openrsync drops a last line with no
// newline, and rsync never reads .git/info/exclude or the global excludes file.
// Excluded paths are also kept on the sidecar, so what it builds there, such as
// its own .venv, survives the next sync. sidecarIgnored are paths to keep there
// too; keptAll is false when the sync may delete under one. cleanup removes the
// exclude file and is never nil.
func syncFilterFlags(ctx context.Context, cwd, gitRoot string, sidecarIgnored []string) (flags []string, keptAll bool, cleanup func(), err error) {
	flags = mirrorFlags()
	if gitRoot == "" {
		return append(flags, gitignoreFilter), len(sidecarIgnored) == 0, func() {}, nil
	}
	paths, err := gitIgnoredPaths(ctx, cwd)
	if err != nil {
		return nil, false, nil, fmt.Errorf("rsync: %w", err)
	}
	keep, keptAll := keepSidecarIgnored(cwd, paths, sidecarIgnored)
	excludeFile, err := writeExcludeFile(anchoredPaths(append(paths, keep...)))
	if err != nil {
		return nil, false, nil, err
	}
	return append(flags, "--exclude-from="+excludeFile), keptAll, func() { _ = os.Remove(excludeFile) }, nil
}

// remotePath addresses path on the sidecar for rsync. The host is always the
// local end of the tunnel startSSHProxy opens; runRsync supplies the port.
func remotePath(path string) string {
	return fmt.Sprintf("%s@127.0.0.1:%s", defaultSSHUser, path)
}

// ensureRemoteRsync installs rsync on the sidecar when its image lacks it.
func ensureRemoteRsync(ctx context.Context, sess *Session) error {
	check, err := ExecOverSSH(ctx, sess, "which rsync", nil, nil)
	if err != nil {
		return fmt.Errorf("rsync: check remote rsync: %w", err)
	}
	if check.ExitCode == 0 {
		return nil
	}
	if result, err := ExecOverSSH(ctx, sess, "sudo apt-get update -qq", nil, nil); err != nil {
		return fmt.Errorf("rsync: apt-get update: %w", err)
	} else if result.ExitCode != 0 {
		return fmt.Errorf("rsync: apt-get update: exit %d: %s", result.ExitCode, result.Stderr)
	}
	if result, err := ExecOverSSH(ctx, sess, "sudo apt-get install -y -qq rsync", nil, nil); err != nil {
		return fmt.Errorf("rsync: install rsync on sidecar: %w", err)
	} else if result.ExitCode != 0 {
		return fmt.Errorf("rsync: install rsync on sidecar: exit %d: %s", result.ExitCode, result.Stderr)
	}
	return nil
}

// runRsync runs rsync with flags from src to dst through an SSH tunnel to the
// sidecar. Either src or dst addresses the sidecar, via remotePath.
func runRsync(ctx context.Context, sess *Session, flags []string, src, dst string) error {
	localAddr, stopProxy, proxyErr, err := startSSHProxy(ctx, sess)
	if err != nil {
		return fmt.Errorf("rsync: start SSH proxy: %w", err)
	}
	defer stopProxy()

	_, port, err := net.SplitHostPort(localAddr)
	if err != nil {
		return fmt.Errorf("rsync: parse proxy addr: %w", err)
	}

	args := append(append([]string{}, flags...), "-e", sshCommand(sess, port), src, dst)
	cmd := exec.CommandContext(ctx, "rsync", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := rsyncErrDetail(stderr.String())
		// Stop the proxy before reading proxyErr. bridgeConn only sends once
		// its WebSocket dial resolves, so a non-blocking read here would drop
		// the proxy error whenever rsync exited for an unrelated reason (its
		// own timeout, a signal) while the dial was still in flight.
		stopProxy()
		var proxyDetail string
		select {
		case pe := <-proxyErr:
			proxyDetail = pe.Error()
		case <-time.After(proxyErrDrainTimeout):
		}
		switch {
		case detail != "" && proxyDetail != "":
			return fmt.Errorf("rsync: %w\n%s\nproxy: %s", err, detail, proxyDetail)
		case proxyDetail != "":
			return fmt.Errorf("rsync: %w\nproxy: %s", err, proxyDetail)
		case detail != "":
			return fmt.Errorf("rsync: %w\n%s", err, detail)
		default:
			return fmt.Errorf("rsync: %w", err)
		}
	}
	return nil
}

// rsyncWorkspace determines the sidecar workspace path for a sync. In a git
// worktree with no --workdir override it derives the path from the origin URL,
// deliberately skipping the saved workspace: older versions recorded the
// worktree directory name there, which no other code path agrees with.
// Otherwise it defers to ResolveWorkspace.
func rsyncWorkspace(ctx context.Context, workdir, cwd, originURL string, isWorktree bool,
	status iostream.StatusFunc) (string, error) {

	inWorktree := isWorktree && workdir == ""
	if inWorktree {
		if ws, ok := worktreeWorkspace(originURL); ok {
			return ws, nil
		}
		// Empty or unusable origin URL — fall through to normal resolution.
	}

	repo, repoErr := gitremote.RepoName(ctx, cwd)
	if repoErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", fmt.Errorf("rsync: detect repo: %w", ctxErr)
		}
		repo = filepath.Base(cwd)
		if inWorktree {
			// The worktree directory name is not the repo name, so this path will
			// not match the one other code paths use. Say so rather than silently
			// syncing to the wrong workspace.
			status(iostream.LevelWarn, fmt.Sprintf(
				"Could not determine the repo name from git; using the directory name %q as the sidecar workspace.", repo))
		}
	}
	repoPath, err := ResolveWorkspace(ctx, workdir, repo)
	if err != nil {
		return "", fmt.Errorf("rsync: resolve workspace: %w", err)
	}
	return repoPath, nil
}

// worktreeWorkspace returns the sidecar workspace path for a git worktree by
// parsing the repo name from originURL. Returns ("", false) when the URL is
// empty or yields no usable repo name, so the caller can fall back to
// ResolveWorkspace.
func worktreeWorkspace(originURL string) (string, bool) {
	repo, err := gitremote.ParseRepoName(originURL)
	if err != nil {
		return "", false
	}
	return DefaultWorkspace(repo), true
}

// initWorktreeGitRepo sets up a minimal git repo in repoPath on the sidecar
// after an rsync that excluded the .git pointer file. On the first sync it
// removes any stale .git entry and runs git init; on subsequent syncs the
// existing .git directory is reused. The origin URL is set (or updated) each
// time so that git remote detection works inside the workspace.
func initWorktreeGitRepo(ctx context.Context, sess *Session, repoPath, originURL string) error {
	// Only initialise if there is no .git directory yet. This avoids rebuilding
	// sidecar-side git state on every sync.
	check, err := ExecOverSSH(ctx, sess, "test -d "+ShellEscape(repoPath+"/.git"), nil, nil)
	if err != nil {
		return fmt.Errorf("check .git on sidecar: %w", err)
	}
	if check.ExitCode != 0 {
		// No .git directory — remove any stale pointer file left by a previous sync
		// and initialise a fresh repo.
		if result, err := ExecOverSSH(ctx, sess, "rm -rf "+ShellEscape(repoPath+"/.git"), nil, nil); err != nil {
			return fmt.Errorf("remove stale .git on sidecar: %w", err)
		} else if result.ExitCode != 0 {
			return fmt.Errorf("remove stale .git on sidecar: exit %d: %s", result.ExitCode, result.Stderr)
		}
		if result, err := ExecOverSSH(ctx, sess, "git -C "+ShellEscape(repoPath)+" init -q", nil, nil); err != nil {
			return fmt.Errorf("git init on sidecar: %w", err)
		} else if result.ExitCode != 0 {
			return fmt.Errorf("git init on sidecar: exit %d: %s", result.ExitCode, result.Stderr)
		}
	}
	if originURL == "" {
		return nil
	}
	// git config remote.origin.url is idempotent: creates or updates the URL.
	setURL := "git -C " + ShellEscape(repoPath) + " config remote.origin.url " + ShellEscape(originURL)
	if result, err := ExecOverSSH(ctx, sess, setURL, nil, nil); err != nil {
		return fmt.Errorf("set remote origin on sidecar: %w", err)
	} else if result.ExitCode != 0 {
		return fmt.Errorf("set remote origin on sidecar: exit %d: %s", result.ExitCode, result.Stderr)
	}
	return nil
}

// rsyncErrDetail trims ssh's stderr down to what is worth showing the user.
//
// UserKnownHostsFile=/dev/null means ssh never remembers the proxy host, so it
// announces "Warning: Permanently added ..." on every connection. Dropping it
// stops an expected notice from fronting the real cause of an rsync failure.
func rsyncErrDetail(stderr string) string {
	lines := strings.Split(stderr, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "Warning: Permanently added ") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// sshCommand builds the command rsync passes to -e in order to reach the
// sidecar through the local proxy listening on port.
//
// A user ssh_config cannot override what we pass here: command-line options are
// parsed first, so -p and every -o below win. Only options we do not set can leak
// in, and just three can redirect this hop — ProxyCommand, ProxyJump and the
// ControlMaster socket — so they are pinned individually rather than discarding
// the whole config with -F /dev/null. That keeps /etc/ssh/ssh_config and settings
// like UseKeychain intact, which a passphrase-protected key needs in order to
// authenticate instead of blocking on a prompt inside the rsync child.
//
// -q is deliberately absent so ssh diagnostics reach the rsync error.
func sshCommand(sess *Session, port string) string {
	return strings.Join([]string{"ssh", "-p", port,
		"-o", "StrictHostKeyChecking=no",
		"-o", "UserKnownHostsFile=/dev/null",
		"-o", "ProxyCommand=none",
		"-o", "ProxyJump=none",
		"-o", "ControlPath=none",
		// rsync drives ssh over pipes; a config "RequestTTY yes" only adds a
		// "Pseudo-terminal will not be allocated" notice to the error detail.
		"-o", "RequestTTY=no",
		// IdentitiesOnly=yes keeps ssh from falling through to the default
		// ~/.ssh/id_* keys, which the sidecar has never been told about.
		"-o", "IdentitiesOnly=yes",
		// Pass the path directly — rsync tokenizes -e by whitespace and calls
		// execve, so shell quoting (ShellEscape) would embed literal quote
		// characters in the filename and cause ssh to reject it.
		"-i", sess.IdentityFile,
	}, " ")
}

// startSSHProxy starts a local TCP listener on a random port and bridges each
// incoming connection to the sidecar's WebSocket SSH tunnel. Returns the local
// address, a stop function, and a channel that receives the first proxy-level
// error (non-blocking send, capacity 1).
func startSSHProxy(ctx context.Context, sess *Session) (addr string, stop func(), proxyErr <-chan error, err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, nil, fmt.Errorf("listen: %w", err)
	}

	errCh := make(chan error, 1)
	proxyCtx, cancel := context.WithCancel(ctx)

	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go bridgeConn(proxyCtx, conn, sess, errCh)
		}
	}()

	return ln.Addr().String(), func() {
		cancel()
		_ = ln.Close()
	}, errCh, nil
}

// bridgeConn forwards a TCP connection transparently to the sidecar's
// WebSocket SSH tunnel, enabling standard SSH clients (and rsync --rsh) to
// connect without WebSocket awareness. Dial failures are sent to errCh so
// callers can include them in error messages instead of seeing a silent close.
func bridgeConn(ctx context.Context, tcpConn net.Conn, sess *Session, errCh chan<- error) {
	defer func() { _ = tcpConn.Close() }()

	wsURL, _, err := toWebSocketURL(sess.URL)
	if err != nil {
		select {
		case errCh <- fmt.Errorf("build WebSocket URL: %w", err):
		default:
		}
		return
	}

	dialOpts := &websocket.DialOptions{}
	if strings.HasPrefix(wsURL, "wss://") {
		dialOpts.HTTPClient = wssHTTPClient()
	}

	wsConn, resp, err := websocket.Dial(ctx, wsURL, dialOpts)
	if err != nil {
		if resp != nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}
		select {
		case errCh <- fmt.Errorf("websocket connect to %s: %w", wsURL, err):
		default:
		}
		return
	}

	wsNetConn := websocket.NetConn(ctx, wsConn, websocket.MessageBinary)
	defer func() { _ = wsNetConn.Close() }()

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = io.Copy(wsNetConn, tcpConn)
	}()
	_, _ = io.Copy(tcpConn, wsNetConn)
	<-done
}

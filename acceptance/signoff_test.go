package acceptance

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/chunk-cli/internal/testing/env"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakes"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/gitrepo"
)

const signoffKeyPattern = `^github\.com/test-org/test-repo@tree:[0-9a-f]{40}$`

// signoffLocalEnv is the variable that runs the commands on this machine.
const signoffLocalEnv = "CHUNK_SIGNOFF_LOCAL"

// signoffProject is a repository, a fake CircleCI recording the check runs
// posted to it, and the environment to run the binary against both.
type signoffProject struct {
	env     *testenv.TestEnv
	cci     *fakes.FakeCircleCI
	ssh     *fakes.SSHServer
	workDir string
}

func newSignoffProject(t *testing.T) *signoffProject {
	t.Helper()
	return newSignoffProjectOn(t, true)
}

// newLocalSignoffProject is a project run with CHUNK_SIGNOFF_LOCAL=1, which has
// no sidecar to reach: no SSH server stands behind it.
func newLocalSignoffProject(t *testing.T) *signoffProject {
	t.Helper()
	p := newSignoffProjectOn(t, false)
	p.env.Extra[signoffLocalEnv] = "1"
	return p
}

func newSignoffProjectOn(t *testing.T, withSidecar bool) *signoffProject {
	t.Helper()
	env := testenv.NewTestEnv(t)
	env.Extra["CIRCLECI_ORG_ID"] = "org-aaa"

	cci := fakes.NewFakeCircleCI()
	var sshSrv *fakes.SSHServer
	if withSidecar {
		sshDir := filepath.Join(env.HomeDir, ".ssh")
		err := os.MkdirAll(sshDir, 0o700)
		assert.NilError(t, err)
		pubKey := fakes.GenerateSSHKeypairAt(t, filepath.Join(sshDir, "chunk_ai"))
		sshSrv = fakes.NewSSHServer(t, pubKey)
		useLocalSidecar(t, env, sshSrv)
		cci.AddKeyURL = sshSrv.Addr()
	}
	// The commands really run, in the synced checkout, so their exit codes and
	// what they see are the sidecar's.
	cci.ExecRunsLocally = true
	srv := httptest.NewServer(cci)
	t.Cleanup(srv.Close)
	env.CircleCIURL = srv.URL

	workDir := gitrepo.SetupGitRepo(t, "test-org", "test-repo")
	chunkDir := filepath.Join(workDir, ".chunk")
	err := os.MkdirAll(chunkDir, 0o755)
	assert.NilError(t, err)
	// The org is configured, so the first run does not save it into config.json
	// and change the very tree it signs off.
	cfg := `{"orgID":"org-aaa","signoff":true,"commands":[{"name":"lint","run":"test -f tracked.txt","remote":true},{"name":"format","run":"true","role":"autofix"}]}`
	err = os.WriteFile(filepath.Join(chunkDir, "config.json"), []byte(cfg), 0o644)
	assert.NilError(t, err)
	err = os.WriteFile(filepath.Join(workDir, "tracked.txt"), []byte("one\n"), 0o644)
	assert.NilError(t, err)
	signoffGit(t, workDir, nil, "add", "-A")
	signoffGit(t, workDir, nil, "commit", "-m", "add tracked.txt")

	return &signoffProject{env: env, cci: cci, ssh: sshSrv, workDir: workDir}
}

// signoff runs `chunk signoff` in the project.
func (p *signoffProject) signoff(t *testing.T, args ...string) binary.CLIResult {
	t.Helper()
	return binary.RunCLI(t, append([]string{"signoff"}, args...), p.env, p.workDir)
}

// setCommands replaces the project's config with one that names these commands
// (a JSON array) and the same org, so the tree changes by nothing else.
func (p *signoffProject) setCommands(t *testing.T, commands string) {
	t.Helper()
	cfg := `{"orgID":"org-aaa","signoff":true,"commands":` + commands + `}`
	err := os.WriteFile(filepath.Join(p.workDir, ".chunk", "config.json"), []byte(cfg), 0o644)
	assert.NilError(t, err)
}

// ran reports whether the sidecar was asked to run a script containing script.
func (p *signoffProject) ran(script string) bool {
	for _, c := range p.cci.ExecScripts() {
		if strings.Contains(c, script) {
			return true
		}
	}
	return false
}

// assertSidecarUntouched checks that nothing was synced to the sidecar or run
// on it.
func (p *signoffProject) assertSidecarUntouched(t *testing.T) {
	t.Helper()
	sshCommands := p.ssh.Commands()
	assert.Check(t, cmp.Len(sshCommands, 0), "synced to the sidecar")
	execScripts := p.cci.ExecScripts()
	assert.Check(t, cmp.Len(execScripts, 0), "ran on the sidecar")
}

// worktrees lists the paths git knows as worktrees of dir.
func worktrees(t *testing.T, dir string) []string {
	t.Helper()
	var paths []string
	for _, line := range strings.Split(signoffGit(t, dir, nil, "worktree", "list", "--porcelain"), "\n") {
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			paths = append(paths, path)
		}
	}
	return paths
}

// signoffGit runs git in dir with extra environment and returns its stdout.
func signoffGit(t *testing.T, dir string, extraEnv []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(gitrepo.GitEnv(dir), extraEnv...)
	out, err := cmd.Output()
	assert.NilError(t, err, "git %v", args)
	return string(out)
}

// headSHA returns the full SHA of dir's HEAD.
func headSHA(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(signoffGit(t, dir, nil, "rev-parse", "HEAD"))
}

// treeKey returns the tree SHA in a posted key.
func treeKey(t *testing.T, key string) string {
	t.Helper()
	_, tree, ok := strings.Cut(key, "@tree:")
	assert.Assert(t, ok, "key %q has no @tree:", key)
	return tree
}

func TestSignoff(t *testing.T) {
	t.Parallel()

	t.Run("posts one run per validation command", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Equal(runs[0].Name, "lint"))
		assert.Check(t, cmp.Equal(runs[0].Outcome, "succeeded"))
		assert.Check(t, cmp.Regexp(signoffKeyPattern, runs[0].Key))
		assert.Check(t, cmp.Equal(runs[0].OrgID, "org-aaa"))
		assert.Check(t, cmp.Equal(runs[0].Repo, "test-org/test-repo"))
		assert.Check(t, cmp.Equal(runs[0].FlowID, ""))
		head := headSHA(t, p.workDir)
		assert.Check(t, cmp.Equal(runs[0].CommitSHA, head))
		startedFirst := runs[0].StartedAt.Before(runs[0].EndedAt)
		assert.Check(t, startedFirst, "started_at %s, ended_at %s", runs[0].StartedAt, runs[0].EndedAt)
		for _, r := range runs {
			assert.Check(t, r.Name != "format", "autofix command was posted")
		}
	})

	t.Run("a failing .chunk/setup posts nothing", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		err := os.WriteFile(filepath.Join(p.workDir, ".chunk", "setup"), []byte("exit 1\n"), 0o755)
		assert.NilError(t, err)
		signoffGit(t, p.workDir, nil, "add", "-A")
		signoffGit(t, p.workDir, nil, "commit", "-m", "add .chunk/setup")

		result := p.signoff(t)

		assert.Check(t, cmp.Equal(result.ExitCode, 1), "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "Error: .chunk/setup failed on sidecar sidecar-new-1 (exit status 1)."))
		assert.Check(t, cmp.Contains(result.Stderr, "Fix .chunk/setup and run again"))
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
	})

	t.Run("keys on the working tree's content", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		err := os.WriteFile(filepath.Join(p.workDir, "tracked.txt"), []byte("edited\n"), 0o644)
		assert.NilError(t, err)
		err = os.WriteFile(filepath.Join(p.workDir, "untracked.txt"), []byte("new\n"), 0o644)
		assert.NilError(t, err)

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Regexp(signoffKeyPattern, runs[0].Key))

		// The same state, staged into a throwaway index.
		index := filepath.Join(t.TempDir(), "index")
		scratch := []string{"GIT_INDEX_FILE=" + index}
		signoffGit(t, p.workDir, scratch, "add", "-A")
		want := strings.TrimSpace(signoffGit(t, p.workDir, scratch, "write-tree"))
		got := treeKey(t, runs[0].Key)
		assert.Check(t, cmp.Equal(got, want))
	})

	t.Run("an uncommitted edit is signed off under its own tree", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		firstHead := headSHA(t, p.workDir)

		first := p.signoff(t)
		assert.Equal(t, first.ExitCode, 0, "stdout: %s\nstderr: %s", first.Stdout, first.Stderr)

		err := os.WriteFile(filepath.Join(p.workDir, "tracked.txt"), []byte("edited\n"), 0o644)
		assert.NilError(t, err)
		edited := p.signoff(t)
		assert.Equal(t, edited.ExitCode, 0, "stdout: %s\nstderr: %s", edited.Stdout, edited.Stderr)

		signoffGit(t, p.workDir, nil, "commit", "-am", "edit tracked.txt")
		committed := p.signoff(t)
		assert.Equal(t, committed.ExitCode, 0, "stdout: %s\nstderr: %s", committed.Stdout, committed.Stderr)

		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 2)) // gate: runs[0..1] below
		assert.Check(t, runs[1].Key != runs[0].Key, "an edit kept the key %s", runs[0].Key)
		assert.Check(t, cmp.Equal(runs[0].CommitSHA, firstHead))
		// The edited tree is not HEAD's, so its run names no commit.
		assert.Check(t, cmp.Equal(runs[1].CommitSHA, ""))
		// Committing the edit leaves the tree, and so the key, unchanged: the
		// edited tree's run is reused.
		assert.Check(t, cmp.Contains(committed.Stdout, "earlier run"))
	})

	t.Run("an unchanged tree reuses its runs", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)

		first := p.signoff(t)
		assert.Equal(t, first.ExitCode, 0, "stdout: %s\nstderr: %s", first.Stdout, first.Stderr)
		second := p.signoff(t)

		assert.Equal(t, second.ExitCode, 0, "stdout: %s\nstderr: %s", second.Stdout, second.Stderr)
		assert.Check(t, cmp.Regexp(`lint +succeeded +earlier run`, second.Stdout))
		assert.Check(t, cmp.Contains(second.Stdout, "signed off 1 of 1 (1 from an earlier run)"))
		ranNote := strings.Contains(second.Stdout, "ran on a clean checkout")
		assert.Check(t, !ranNote, "stdout: %s", second.Stdout)
		runs := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(runs, 1))
		ranTwice := 0
		for _, s := range p.cci.ExecScripts() {
			if strings.Contains(s, "test -f tracked.txt") {
				ranTwice++
			}
		}
		assert.Check(t, cmp.Equal(ranTwice, 1))
	})

	t.Run("a command whose newest run failed runs again", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		first := p.signoff(t)
		assert.Equal(t, first.ExitCode, 0, "stdout: %s\nstderr: %s", first.Stdout, first.Stderr)
		passed := p.cci.CheckRuns()[0]
		failed := passed
		failed.ID, failed.Outcome = "", "failed"
		p.cci.AddCheckRun(failed)

		second := p.signoff(t)

		assert.Equal(t, second.ExitCode, 0, "stdout: %s\nstderr: %s", second.Stdout, second.Stderr)
		reused := strings.Contains(second.Stdout, "earlier run")
		assert.Check(t, !reused, "stdout: %s", second.Stdout)
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 3)) // gate: runs[2] below
		assert.Check(t, cmp.Equal(runs[2].Outcome, "succeeded"))
	})

	t.Run("--force runs every command", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)

		first := p.signoff(t)
		assert.Equal(t, first.ExitCode, 0, "stdout: %s\nstderr: %s", first.Stdout, first.Stderr)
		forced := p.signoff(t, "--force")

		assert.Equal(t, forced.ExitCode, 0, "stdout: %s\nstderr: %s", forced.Stdout, forced.Stderr)
		reused := strings.Contains(forced.Stdout, "earlier run")
		assert.Check(t, !reused, "stdout: %s", forced.Stdout)
		runs := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(runs, 2))
	})

	t.Run("a failed lookup runs every command", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.cci.CheckRunListStatus = http.StatusInternalServerError

		for range 2 {
			result := p.signoff(t)
			assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
			assert.Check(t, cmp.Contains(result.Stderr, "could not look up earlier check runs"))
		}

		runs := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(runs, 2))
	})

	t.Run("reuses one sidecar named for the project", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)

		for range 2 {
			result := p.signoff(t, "--force")
			assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		}

		// The checkout is a temp directory, so a name taken from it would differ
		// run to run; the project's own name keeps the pool state, and with it
		// the sidecar, the same across runs.
		sidecars := p.cci.Sidecars
		assert.Assert(t, cmp.Len(sidecars, 1)) // gate: sidecars[0] below
		project := filepath.Base(p.workDir)
		fromProject := strings.HasPrefix(sidecars[0].Name, project)
		assert.Check(t, fromProject, "sidecar name %q does not come from project %q", sidecars[0].Name, project)
		fromCheckout := strings.Contains(sidecars[0].Name, "chunk-shadow")
		assert.Check(t, !fromCheckout, "sidecar name %q comes from the checkout", sidecars[0].Name)
	})

	t.Run("leaves the working tree alone", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		err := os.WriteFile(filepath.Join(p.workDir, "tracked.txt"), []byte("staged\n"), 0o644)
		assert.NilError(t, err)
		signoffGit(t, p.workDir, nil, "add", "tracked.txt")
		err = os.WriteFile(filepath.Join(p.workDir, "tracked.txt"), []byte("staged then edited\n"), 0o644)
		assert.NilError(t, err)
		err = os.WriteFile(filepath.Join(p.workDir, "untracked.txt"), []byte("new\n"), 0o644)
		assert.NilError(t, err)

		status := signoffGit(t, p.workDir, nil, "status", "--porcelain")
		stash := signoffGit(t, p.workDir, nil, "stash", "list")
		index := signoffGit(t, p.workDir, nil, "ls-files", "--stage")

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		statusAfter := signoffGit(t, p.workDir, nil, "status", "--porcelain")
		stashAfter := signoffGit(t, p.workDir, nil, "stash", "list")
		indexAfter := signoffGit(t, p.workDir, nil, "ls-files", "--stage")
		assert.Check(t, cmp.Equal(statusAfter, status))
		assert.Check(t, cmp.Equal(stashAfter, stash))
		assert.Check(t, cmp.Equal(indexAfter, index))
		paths := worktrees(t, p.workDir)
		assert.Check(t, cmp.Len(paths, 1), "worktrees: %v", paths)
	})

	t.Run("a failing command does not stop the rest", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.setCommands(t, `[{"name":"a","run":"false","remote":true},{"name":"b","run":"true","remote":true}]`)

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stdout, "not signed off"))
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 2)) // gate: runs[0..1] below
		assert.Check(t, cmp.Equal(runs[0].Name, "a"))
		assert.Check(t, cmp.Equal(runs[0].Outcome, "failed"))
		assert.Check(t, cmp.Equal(runs[1].Name, "b"))
		assert.Check(t, cmp.Equal(runs[1].Outcome, "succeeded"))

		again := p.signoff(t)

		assert.Check(t, again.ExitCode != 0, "stdout: %s\nstderr: %s", again.Stdout, again.Stderr)
		assert.Check(t, cmp.Regexp(`b +succeeded +earlier run`, again.Stdout))
		assert.Check(t, cmp.Contains(again.Stdout, "not signed off: 1 of 2 passed (1 from an earlier run)"))
		assert.Check(t, cmp.Contains(again.Stdout, "ran on a clean checkout"))
		runsAgain := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runsAgain, 3)) // gate: runsAgain[2] below
		assert.Check(t, cmp.Equal(runsAgain[2].Name, "a"))
		assert.Check(t, cmp.Equal(runsAgain[2].Outcome, "failed"))
	})

	t.Run("a command past its timeout is timed_out", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.setCommands(t, `[{"name":"slow","run":"sleep 5","remote":true,"timeout":1}]`)

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stdout, "timed_out"))
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Equal(runs[0].Outcome, "timed_out"))
	})

	t.Run("runs a parallel command's shards at once on its own pool", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.setCommands(t, `[{"name":"lint","run":"test -f tracked.txt","remote":true},{"name":"test","run":"test \"$CIRCLE_PARALLEL_TOTAL\" = 2","remote":true,"parallelism":2,"sidecarImage":"test-image"}]`)

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		// test's pool is made from test's own sidecarImage.
		var poolImages []string
		for _, r := range filterByPath(p.cci.Recorder.AllRequests(), "/api/v3/sidecar/instances") {
			var body struct {
				Data struct {
					Attributes struct {
						Name  string `json:"name"`
						Image string `json:"image"`
					} `json:"attributes"`
				} `json:"data"`
			}
			if r.Method != http.MethodPost || json.Unmarshal(r.Body, &body) != nil {
				continue
			}
			if strings.HasPrefix(body.Data.Attributes.Name, "validate-test-9f86d081-") {
				poolImages = append(poolImages, body.Data.Attributes.Image)
			}
		}
		assert.Assert(t, len(poolImages) > 0, "no sidecar made for test's pool") // gate: poolImages[0] below
		assert.Check(t, cmp.Equal(poolImages[0], "test-image"))
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 2)) // gate: runs[0..1] below
		assert.Check(t, cmp.Equal(runs[0].Name, "lint"))
		assert.Check(t, cmp.Equal(runs[1].Name, "test"))
		assert.Check(t, cmp.Equal(runs[1].Outcome, "succeeded"))
		var indexes []string
		for _, script := range p.cci.ExecScripts() {
			if _, rest, ok := strings.Cut(script, "export CIRCLE_PARALLEL_TOTAL=2 CIRCLE_PARALLEL_INDEX="); ok {
				indexes = append(indexes, rest[:1])
			}
		}
		slices.Sort(indexes)
		assert.Check(t, cmp.DeepEqual(indexes, []string{"0", "1"}))
		created := createdNamesWithPrefix(p.cci.Recorder.AllRequests(), "validate-test-9f86d081-")
		assert.Assert(t, len(created) > 0, "no sidecar made for test's pool") // gate: created[0] below
		assert.Check(t, cmp.Equal(created[0], "validate-test-9f86d081-0"))
		assert.Check(t, cmp.Contains(result.Stderr, "test: preparing a pool of 2 sidecars"))
		assert.Check(t, cmp.Regexp(`(?m)^  test \[2/2\] +succeeded`, result.Stdout))
	})

	t.Run("only parallel commands boot no shared sidecar", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.setCommands(t, `[{"name":"test","run":"exit $CIRCLE_PARALLEL_INDEX","remote":true,"parallelism":2}]`)

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Equal(runs[0].Outcome, "failed"))
		names := createdNamesWithPrefix(p.cci.Recorder.AllRequests(), "")
		assert.Assert(t, len(names) > 0, "no sidecar made")
		for _, name := range names {
			assert.Check(t, strings.HasPrefix(name, "validate-test-9f86d081-"), "unexpected sidecar %s", name)
		}
	})

	t.Run("a reused non-parallel command boots no shared sidecar", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.setCommands(t, `[{"name":"lint","run":"true","remote":true},{"name":"test","run":"exit $CIRCLE_PARALLEL_INDEX","remote":true,"parallelism":2}]`)
		// The first signoff runs locally, so it makes no sidecar: lint succeeds
		// and is reused below, test fails and runs again.
		p.env.Extra[signoffLocalEnv] = "1"
		first := p.signoff(t)
		delete(p.env.Extra, signoffLocalEnv)
		assert.Check(t, first.ExitCode != 0, "stdout: %s\nstderr: %s", first.Stdout, first.Stderr)

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Regexp(`lint +succeeded +earlier run`, result.Stdout))
		names := createdNamesWithPrefix(p.cci.Recorder.AllRequests(), "")
		assert.Assert(t, len(names) > 0, "no sidecar made")
		for _, name := range names {
			assert.Check(t, strings.HasPrefix(name, "validate-test-9f86d081-"), "unexpected sidecar %s", name)
		}
	})

	t.Run("a pool sidecar that does not come up only delays its shard", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		// The fake fails every sidecar create after the second, so one of the
		// pool's two sidecars never comes up; both shards must still run and
		// the signoff must post one succeeded check run for test.
		p.cci.CreateErrorAfter = 2
		p.setCommands(t, `[{"name":"test","run":"test \"$CIRCLE_PARALLEL_TOTAL\" = 2","remote":true,"parallelism":2}]`)

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		var indexes []string
		for _, script := range p.cci.ExecScripts() {
			if _, rest, ok := strings.Cut(script, "export CIRCLE_PARALLEL_TOTAL=2 CIRCLE_PARALLEL_INDEX="); ok {
				indexes = append(indexes, rest[:1])
			}
		}
		slices.Sort(indexes)
		assert.Check(t, cmp.DeepEqual(indexes, []string{"0", "1"}))
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Equal(runs[0].Name, "test"))
		assert.Check(t, cmp.Equal(runs[0].Outcome, "succeeded"))
	})

	t.Run("a parallel command whose pool cannot be built posts nothing", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.cci.CreateStatusCode = http.StatusInternalServerError
		p.setCommands(t, `[{"name":"test","run":"true","remote":true,"parallelism":2}]`)

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Len(p.cci.CheckRuns(), 0))
		assert.Check(t, cmp.Contains(result.Stderr, "create sidecar"))
		assert.Check(t, cmp.Contains(result.Stdout, "not signed off: 0 of 1 passed"))
	})

	t.Run("nothing to do is a no-op", func(t *testing.T) {
		t.Parallel()
		const (
			off     = "signoff is off"
			nothing = "nothing to sign off"
		)
		const withCommands = `{"orgID":"org-aaa","commands":[{"name":"lint","run":"true","remote":true}]}`
		const autofixOnly = `{"orgID":"org-aaa","signoff":true,"commands":[{"name":"format","run":"true","role":"autofix"}]}`
		for _, tc := range []struct {
			name   string
			config string // the whole .chunk/config.json
			args   []string
			local  bool // CHUNK_SIGNOFF_LOCAL=1
			want   string
		}{
			{
				name:   "no signoff key",
				config: withCommands,
				want:   off,
			},
			{
				name:   "signoff false",
				config: `{"orgID":"org-aaa","signoff":false,"commands":[{"name":"lint","run":"true","remote":true}]}`,
				want:   off,
			},
			{
				name:   "off with force",
				config: withCommands,
				args:   []string{"--force"},
				want:   off,
			},
			{
				name:   "off with signoff local",
				config: withCommands,
				local:  true,
				want:   off,
			},
			{
				name:   "only autofix",
				config: autofixOnly,
				want:   nothing,
			},
			{
				name:   "empty commands",
				config: `{"orgID":"org-aaa","signoff":true,"commands":[]}`,
				want:   nothing,
			},
			{
				name:   "no commands key",
				config: `{"orgID":"org-aaa","signoff":true}`,
				want:   nothing,
			},
			{
				name:   "only local",
				config: `{"orgID":"org-aaa","signoff":true,"commands":[{"name":"lint","run":"true","local":true}]}`,
				want:   nothing,
			},
			{
				name:   "only templated",
				config: `{"orgID":"org-aaa","signoff":true,"commands":[{"name":"lint","run":"echo {{.Files}}","remote":true}]}`,
				want:   nothing,
			},
			{
				name:   "nothing with force",
				config: autofixOnly,
				args:   []string{"--force"},
				want:   nothing,
			},
			{
				name:   "nothing with signoff local",
				config: autofixOnly,
				local:  true,
				want:   nothing,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				p := newSignoffProject(t)
				p.env.CircleToken = "" // needs no token
				if tc.local {
					p.env.Extra[signoffLocalEnv] = "1"
				}
				err := os.WriteFile(filepath.Join(p.workDir, ".chunk", "config.json"), []byte(tc.config), 0o644)
				assert.NilError(t, err)

				result := p.signoff(t, tc.args...)

				assert.Check(t, cmp.Equal(result.ExitCode, 0), "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
				assert.Check(t, cmp.Contains(result.Stdout, tc.want))
				posted := p.cci.CheckRuns()
				assert.Check(t, cmp.Len(posted, 0))
				p.assertSidecarUntouched(t)
			})
		}
	})

	t.Run("no config is an error", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		err := os.Remove(filepath.Join(p.workDir, ".chunk", "config.json"))
		assert.NilError(t, err)

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "no commands to sign off"))
		posted := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(posted, 0))
		p.assertSidecarUntouched(t)
	})

	t.Run("no CircleCI token", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.env.CircleToken = ""

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "CircleCI token required"))
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
		p.assertSidecarUntouched(t)
	})

	t.Run("no org configured takes the only one", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		delete(p.env.Extra, "CIRCLECI_ORG_ID")
		p.cci.Collaborations = []fakes.Collaboration{{ID: "org-solo", Name: "solo", VCSType: "github"}}
		cfg := `{"signoff":true,"commands":[{"name":"lint","run":"test -f tracked.txt","remote":true}]}`
		err := os.WriteFile(filepath.Join(p.workDir, ".chunk", "config.json"), []byte(cfg), 0o644)
		assert.NilError(t, err)

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Equal(runs[0].OrgID, "org-solo"))
		sidecars := p.cci.Sidecars
		assert.Assert(t, cmp.Len(sidecars, 1)) // gate: sidecars[0] below
		assert.Check(t, cmp.Equal(sidecars[0].OrgID, "org-solo"))
	})

	t.Run("creating a sidecar saves the org into config.json", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name  string
			setup func(p *signoffProject)
			org   string
		}{
			{
				name:  "org from the environment",
				setup: func(p *signoffProject) {},
				org:   "org-aaa",
			},
			{
				name: "org from the picker",
				setup: func(p *signoffProject) {
					delete(p.env.Extra, "CIRCLECI_ORG_ID")
					p.cci.Collaborations = []fakes.Collaboration{{ID: "org-solo", Name: "solo", VCSType: "github"}}
				},
				org: "org-solo",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				p := newSignoffProject(t)
				tc.setup(p)
				cfg := `{"signoff":true,"commands":[{"name":"lint","run":"test -f tracked.txt","remote":true}]}`
				cfgPath := filepath.Join(p.workDir, ".chunk", "config.json")
				err := os.WriteFile(cfgPath, []byte(cfg), 0o644)
				assert.NilError(t, err)
				signoffGit(t, p.workDir, nil, "add", "-A")
				signoffGit(t, p.workDir, nil, "commit", "-m", "config without an org")

				first := p.signoff(t)
				assert.Equal(t, first.ExitCode, 0, "stdout: %s\nstderr: %s", first.Stdout, first.Stderr)

				sidecars := p.cci.Sidecars
				assert.Assert(t, cmp.Len(sidecars, 1)) // gate: sidecars[0] below
				assert.Check(t, cmp.Equal(sidecars[0].OrgID, tc.org))
				got, err := os.ReadFile(cfgPath)
				assert.NilError(t, err)
				var saved struct {
					OrgID   string `json:"orgID"`
					Signoff bool   `json:"signoff"`
				}
				err = json.Unmarshal(got, &saved)
				assert.NilError(t, err)
				assert.Check(t, cmp.Equal(saved.OrgID, tc.org))
				assert.Check(t, saved.Signoff, "the save dropped signoff")

				// The save changed the tree the first run keyed, so the next signoff
				// keys a new tree and reuses nothing.
				second := p.signoff(t)
				assert.Equal(t, second.ExitCode, 0, "stdout: %s\nstderr: %s", second.Stdout, second.Stderr)
				reused := strings.Contains(second.Stdout, "earlier run")
				assert.Check(t, !reused, "stdout: %s", second.Stdout)
				runs := p.cci.CheckRuns()
				assert.Assert(t, cmp.Len(runs, 2)) // gate: runs[0..1] below
				assert.Check(t, runs[1].Key != runs[0].Key, "the key did not change: %s", runs[0].Key)
				assert.Check(t, cmp.Equal(runs[0].OrgID, tc.org))
				assert.Check(t, cmp.Equal(runs[1].OrgID, tc.org))
			})
		}
	})

	t.Run("no org configured, several to pick from and no terminal", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		delete(p.env.Extra, "CIRCLECI_ORG_ID")
		p.cci.Collaborations = []fakes.Collaboration{
			{ID: "org-one", Name: "one", VCSType: "github"},
			{ID: "org-two", Name: "two", VCSType: "github"},
		}
		cfg := `{"signoff":true,"commands":[{"name":"lint","run":"test -f tracked.txt","remote":true}]}`
		err := os.WriteFile(filepath.Join(p.workDir, ".chunk", "config.json"), []byte(cfg), 0o644)
		assert.NilError(t, err)

		result := p.signoff(t)

		assert.Check(t, cmp.Equal(result.ExitCode, 2), "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "CIRCLECI_ORG_ID"))
		assert.Check(t, cmp.Contains(result.Stderr, "chunk config set orgID"))
		leaked := strings.Contains(result.Stderr, "--org-id")
		assert.Check(t, !leaked, "stderr: %s", result.Stderr)
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
		p.assertSidecarUntouched(t)
	})

	t.Run("no org configured and no organizations", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		delete(p.env.Extra, "CIRCLECI_ORG_ID")
		p.cci.Collaborations = nil
		cfg := `{"signoff":true,"commands":[{"name":"lint","run":"test -f tracked.txt","remote":true}]}`
		err := os.WriteFile(filepath.Join(p.workDir, ".chunk", "config.json"), []byte(cfg), 0o644)
		assert.NilError(t, err)

		result := p.signoff(t)

		assert.Check(t, cmp.Equal(result.ExitCode, 2), "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "CIRCLECI_ORG_ID"))
		assert.Check(t, cmp.Contains(result.Stderr, "chunk org create"))
		leaked := strings.Contains(result.Stderr, "--org-id")
		assert.Check(t, !leaked, "stderr: %s", result.Stderr)
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
		p.assertSidecarUntouched(t)
	})

	t.Run("no org configured and listing organizations fails", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		delete(p.env.Extra, "CIRCLECI_ORG_ID")
		p.cci.CollaborationsStatusCode = http.StatusInternalServerError
		cfg := `{"signoff":true,"commands":[{"name":"lint","run":"test -f tracked.txt","remote":true}]}`
		err := os.WriteFile(filepath.Join(p.workDir, ".chunk", "config.json"), []byte(cfg), 0o644)
		assert.NilError(t, err)

		result := p.signoff(t)

		assert.Check(t, cmp.Equal(result.ExitCode, 1), "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "Check your network connection"))
		leaked := strings.Contains(result.Stderr, "--org-id")
		assert.Check(t, !leaked, "stderr: %s", result.Stderr)
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
		p.assertSidecarUntouched(t)
	})

	t.Run("no origin", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		signoffGit(t, p.workDir, nil, "remote", "remove", "origin")

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "origin remote"))
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
		p.assertSidecarUntouched(t)
	})

	t.Run("a hostless origin", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		signoffGit(t, p.workDir, nil, "remote", "set-url", "origin", "/srv/git/x.git")

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "origin remote has no host"))
		assert.Check(t, cmp.Contains(result.Stderr, "/srv/git/x.git"))
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
		p.assertSidecarUntouched(t)
	})

	t.Run("a non-GitHub origin", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		signoffGit(t, p.workDir, nil, "remote", "set-url", "origin", "git@gitlab.com:test-org/test-repo.git")

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "not on GitHub"))
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
		p.assertSidecarUntouched(t)
	})

	t.Run("not a git repo", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)

		result := binary.RunCLI(t, []string{"signoff"}, p.env, t.TempDir())

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "Not in a git repository"))
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
		p.assertSidecarUntouched(t)
	})

	t.Run("a failed post fails signoff", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			status int
			want   string
		}{
			{
				status: http.StatusBadRequest,
				want:   "API error",
			},
			{
				status: http.StatusNotFound,
				want:   "API error",
			},
			{
				status: http.StatusInternalServerError,
				want:   "API error",
			},
			{
				status: http.StatusUnauthorized,
				want:   "Not authorized",
			},
		} {
			t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
				t.Parallel()
				p := newSignoffProject(t)
				p.setCommands(t, `[{"name":"a","run":"echo ran-a","remote":true},{"name":"b","run":"echo ran-b","remote":true}]`)
				p.cci.CheckRunStatus = tc.status

				result := p.signoff(t)

				assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
				assert.Check(t, cmp.Contains(result.Stderr, tc.want))
				ranA := p.ran("echo ran-a")
				assert.Check(t, ranA, "a did not run")
				ranB := p.ran("echo ran-b")
				assert.Check(t, ranB, "b did not run after a's post failed")
				signedOff := strings.Contains(result.Stdout, "signed off 2")
				assert.Check(t, !signedOff, "stdout: %s", result.Stdout)
				assert.Check(t, cmp.Contains(result.Stdout, "not signed off"))
				checkRuns := p.cci.CheckRuns()
				assert.Check(t, cmp.Len(checkRuns, 0))
			})
		}
	})

	t.Run("--flow-id names the flow on each run", func(t *testing.T) {
		t.Parallel()
		const want = "658226e8-4b94-4751-9896-654c4bf78e66"
		for _, tc := range []struct {
			name string
			flag string
		}{
			{
				name: "canonical",
				flag: "658226e8-4b94-4751-9896-654c4bf78e66",
			},
			{
				name: "uppercase",
				flag: "658226E8-4B94-4751-9896-654C4BF78E66",
			},
			{
				name: "urn",
				flag: "urn:uuid:658226e8-4b94-4751-9896-654c4bf78e66",
			},
			{
				name: "32 hex",
				flag: "658226e84b9447519896654c4bf78e66",
			},
			{
				name: "braced",
				flag: "{658226e8-4b94-4751-9896-654c4bf78e66}",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				p := newSignoffProject(t)

				result := p.signoff(t, "--flow-id="+tc.flag)

				assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
				runs := p.cci.CheckRuns()
				assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
				assert.Check(t, cmp.Equal(runs[0].FlowID, want))
				head := headSHA(t, p.workDir)
				assert.Check(t, cmp.Equal(runs[0].CommitSHA, head))
			})
		}
	})

	t.Run("a bad --flow-id is refused before anything runs", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			arg  string
		}{
			{
				name: "too short",
				arg:  "--flow-id=658226e8",
			},
			{
				name: "empty",
				arg:  "--flow-id=",
			},
			{
				name: "not a uuid",
				arg:  "--flow-id=not-a-uuid",
			},
			{
				name: "nil uuid",
				arg:  "--flow-id=00000000-0000-0000-0000-000000000000",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				p := newSignoffProject(t)

				result := p.signoff(t, tc.arg)

				assert.Check(t, cmp.Equal(result.ExitCode, 2), "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
				assert.Check(t, cmp.Contains(result.Stderr, "--flow-id"))
				checkRuns := p.cci.CheckRuns()
				assert.Check(t, cmp.Len(checkRuns, 0))
				p.assertSidecarUntouched(t)
			})
		}
	})

	t.Run("a change only to ignored files names HEAD's commit", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		err := os.WriteFile(filepath.Join(p.workDir, ".gitignore"), []byte("secret.env\n"), 0o644)
		assert.NilError(t, err)
		signoffGit(t, p.workDir, nil, "add", ".gitignore")
		signoffGit(t, p.workDir, nil, "commit", "-m", "ignore secret.env")
		err = os.WriteFile(filepath.Join(p.workDir, "secret.env"), []byte("TOKEN=1\n"), 0o644)
		assert.NilError(t, err)

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		head := headSHA(t, p.workDir)
		assert.Check(t, cmp.Equal(runs[0].CommitSHA, head))
	})

	t.Run("gitignored files stay out", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.setCommands(t, `[{"name":"clean","run":"test ! -e secret.env","remote":true}]`)
		err := os.WriteFile(filepath.Join(p.workDir, ".gitignore"), []byte("secret.env\n"), 0o644)
		assert.NilError(t, err)
		err = os.WriteFile(filepath.Join(p.workDir, "secret.env"), []byte("TOKEN=1\n"), 0o644)
		assert.NilError(t, err)

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Equal(runs[0].Outcome, "succeeded"))
	})

	t.Run("a dirty submodule warns", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		sub := gitrepo.SetupGitRepo(t, "test-org", "sub-repo")
		err := os.WriteFile(filepath.Join(sub, "lib.txt"), []byte("lib\n"), 0o644)
		assert.NilError(t, err)
		signoffGit(t, sub, nil, "add", "-A")
		signoffGit(t, sub, nil, "commit", "-m", "add lib.txt")
		signoffGit(t, p.workDir, nil, "-c", "protocol.file.allow=always", "submodule", "add", sub, "vendor/sub")
		signoffGit(t, p.workDir, nil, "commit", "-am", "add submodule")
		err = os.WriteFile(filepath.Join(p.workDir, "vendor", "sub", "lib.txt"), []byte("edited\n"), 0o644)
		assert.NilError(t, err)

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "vendor/sub"))
		checkRuns := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(checkRuns, 1)) // gate: checkRuns[0] below
		head := headSHA(t, p.workDir)
		assert.Check(t, cmp.Equal(checkRuns[0].CommitSHA, head))
	})

	t.Run("a submodule at another commit names no commit", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		sub := gitrepo.SetupGitRepo(t, "test-org", "sub-repo")
		err := os.WriteFile(filepath.Join(sub, "lib.txt"), []byte("lib\n"), 0o644)
		assert.NilError(t, err)
		signoffGit(t, sub, nil, "add", "-A")
		signoffGit(t, sub, nil, "commit", "-m", "add lib.txt")
		signoffGit(t, p.workDir, nil, "-c", "protocol.file.allow=always", "submodule", "add", sub, "vendor/sub")
		signoffGit(t, p.workDir, nil, "commit", "-am", "add submodule")
		subDir := filepath.Join(p.workDir, "vendor", "sub")
		err = os.WriteFile(filepath.Join(subDir, "lib.txt"), []byte("edited\n"), 0o644)
		assert.NilError(t, err)
		signoffGit(t, subDir, nil, "add", "-A")
		signoffGit(t, subDir, nil, "commit", "-m", "edit lib.txt")

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Equal(runs[0].CommitSHA, ""))
	})

	t.Run("a clean submodule does not warn", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		sub := gitrepo.SetupGitRepo(t, "test-org", "sub-repo")
		signoffGit(t, p.workDir, nil, "-c", "protocol.file.allow=always", "submodule", "add", sub, "vendor/sub")
		signoffGit(t, p.workDir, nil, "commit", "-am", "add submodule")

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		warned := strings.Contains(result.Stderr, "vendor/sub")
		assert.Check(t, !warned, "stderr: %s", result.Stderr)
	})

	t.Run("the checkout is removed after a failure", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.setCommands(t, `[{"name":"a","run":"false","remote":true}]`)

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		paths := worktrees(t, p.workDir)
		assert.Check(t, cmp.Len(paths, 1), "worktrees: %v", paths)
	})

	t.Run("a failed snapshot posts nothing", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("root reads files whatever their mode")
		}
		p := newSignoffProject(t)
		unreadable := filepath.Join(p.workDir, "unreadable.txt")
		err := os.WriteFile(unreadable, []byte("x\n"), 0o644)
		assert.NilError(t, err)
		err = os.Chmod(unreadable, 0o000)
		assert.NilError(t, err)

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "unreadable.txt"))
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
		p.assertSidecarUntouched(t)
	})

	t.Run("a stale worktree entry is pruned", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		// What a SIGKILLed run leaves behind: a registered worktree whose
		// directory is gone.
		stale := filepath.Join(t.TempDir(), "stale")
		signoffGit(t, p.workDir, nil, "worktree", "add", "--detach", stale)
		err := os.RemoveAll(stale)
		assert.NilError(t, err)
		before := worktrees(t, p.workDir)
		assert.Assert(t, cmp.Len(before, 2))

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		paths := worktrees(t, p.workDir)
		assert.Check(t, cmp.Len(paths, 1), "worktrees: %v", paths)
	})

	t.Run("Ctrl-C removes the checkout", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.setCommands(t, `[{"name":"wait","run":"sleep 30","remote":true},{"name":"after","run":"echo ran-after","remote":true}]`)

		cmd := exec.Command(binary.Path(), "--insecure-storage", "signoff")
		cmd.Dir = p.workDir
		cmd.Env = p.env.Environ()
		var stdout, stderr strings.Builder
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Start()
		assert.NilError(t, err)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		t.Cleanup(func() { _ = cmd.Process.Kill() })

		deadline := time.Now().Add(20 * time.Second)
		for !p.ran("sleep 30") {
			if time.Now().After(deadline) {
				t.Fatalf("the command never started\nstdout: %s\nstderr: %s", stdout.String(), stderr.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
		err = cmd.Process.Signal(syscall.SIGINT)
		assert.NilError(t, err)

		select {
		case err := <-done:
			assert.Check(t, err != nil, "signoff exited 0 after Ctrl-C")
		case <-time.After(20 * time.Second):
			t.Fatalf("signoff did not exit after Ctrl-C\nstdout: %s\nstderr: %s", stdout.String(), stderr.String())
		}
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
		ranA := p.ran("echo ran-after")
		assert.Check(t, !ranA, "a command ran after Ctrl-C")
		paths := worktrees(t, p.workDir)
		assert.Check(t, cmp.Len(paths, 1), "worktrees: %v", paths)
	})

	t.Run("a repo with no commits", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		err := os.RemoveAll(filepath.Join(p.workDir, ".git"))
		assert.NilError(t, err)
		signoffGit(t, p.workDir, nil, "init")
		signoffGit(t, p.workDir, nil, "remote", "add", "origin", "git@github.com:test-org/test-repo.git")

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Regexp(signoffKeyPattern, runs[0].Key))
		assert.Check(t, cmp.Equal(runs[0].CommitSHA, ""))
		index := filepath.Join(t.TempDir(), "index")
		scratch := []string{"GIT_INDEX_FILE=" + index}
		signoffGit(t, p.workDir, scratch, "add", "-A")
		want := strings.TrimSpace(signoffGit(t, p.workDir, scratch, "write-tree"))
		got := treeKey(t, runs[0].Key)
		assert.Check(t, cmp.Equal(got, want))
	})

	t.Run("local mode runs in the checkout and posts each", func(t *testing.T) {
		t.Parallel()
		p := newLocalSignoffProject(t)
		p.setCommands(t, `[{"name":"lint","run":"test -f tracked.txt","remote":true},{"name":"fail","run":"false","remote":true}]`)

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 2)) // gate: runs[0..1] below
		assert.Check(t, cmp.Regexp(signoffKeyPattern, runs[0].Key))
		assert.Check(t, cmp.Equal(runs[1].Key, runs[0].Key))
		assert.Check(t, cmp.Equal(runs[0].Name, "lint"))
		assert.Check(t, cmp.Equal(runs[0].Outcome, "succeeded"))
		assert.Check(t, cmp.Equal(runs[1].Name, "fail"))
		assert.Check(t, cmp.Equal(runs[1].Outcome, "failed"))
		sidecars := p.cci.Sidecars
		assert.Check(t, cmp.Len(sidecars, 0), "a sidecar was created")
		execScripts := p.cci.ExecScripts()
		assert.Check(t, cmp.Len(execScripts, 0), "ran on the sidecar")
		assert.Check(t, cmp.Contains(result.Stdout, "locally"))
	})

	t.Run("local mode runs a parallel command's shards in turn and posts one run", func(t *testing.T) {
		t.Parallel()
		p := newLocalSignoffProject(t)
		// The caller's index is overridden by each shard's own.
		p.env.Extra["CIRCLE_PARALLEL_INDEX"] = "9"
		shards := filepath.Join(t.TempDir(), "shards")
		p.setCommands(t, `[{"name":"test","run":"echo $CIRCLE_PARALLEL_INDEX/$CIRCLE_PARALLEL_TOTAL >> `+shards+`","remote":true,"parallelism":3}]`)

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		got, err := os.ReadFile(shards)
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(string(got), "0/3\n1/3\n2/3\n"))
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Equal(runs[0].Name, "test"))
		assert.Check(t, cmp.Equal(runs[0].Outcome, "succeeded"))
		assert.Check(t, cmp.Regexp(`(?m)^  test \[1/3\] +succeeded`, result.Stdout))
		assert.Check(t, cmp.Regexp(`(?m)^  test \[3/3\] +succeeded`, result.Stdout))
		assert.Check(t, cmp.Regexp(`(?m)^  test +succeeded`, result.Stdout))
		assert.Check(t, cmp.Contains(result.Stdout, "signed off 1 of 1"))

		again := p.signoff(t)

		assert.Equal(t, again.ExitCode, 0, "stdout: %s\nstderr: %s", again.Stdout, again.Stderr)
		assert.Check(t, cmp.Regexp(`test +succeeded +earlier run`, again.Stdout))
		gotAgain, err := os.ReadFile(shards)
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(string(gotAgain), "0/3\n1/3\n2/3\n"), "a shard ran again")
		assert.Check(t, cmp.Len(p.cci.CheckRuns(), 1))
	})

	t.Run("local mode posts one outcome for a parallel command's shards", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, run string
			timeout   int
			want      string
		}{
			{
				name: "a failing shard fails it",
				run:  `exit $CIRCLE_PARALLEL_INDEX`,
				want: "failed",
			},
			{
				// Shard 0 fails, shard 1 passes its timeout: timed_out wins.
				name:    "a shard past its timeout times it out",
				run:     `if [ $CIRCLE_PARALLEL_INDEX = 1 ]; then sleep 5; fi; exit 1`,
				timeout: 1,
				want:    "timed_out",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				p := newLocalSignoffProject(t)
				shards := filepath.Join(t.TempDir(), "shards")
				p.setCommands(t, `[{"name":"test","run":"echo $CIRCLE_PARALLEL_INDEX >> `+shards+`; `+tc.run+`","remote":true,"parallelism":2,"timeout":`+strconv.Itoa(tc.timeout)+`}]`)

				result := p.signoff(t)

				assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
				assert.Check(t, cmp.Contains(result.Stdout, "not signed off: 0 of 1 passed"))
				got, err := os.ReadFile(shards)
				assert.NilError(t, err)
				assert.Check(t, cmp.Equal(string(got), "0\n1\n"), "every shard runs to its end")
				runs := p.cci.CheckRuns()
				assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
				assert.Check(t, cmp.Equal(runs[0].Name, "test"))
				assert.Check(t, cmp.Equal(runs[0].Outcome, tc.want))
			})
		}
	})

	t.Run("local mode Ctrl-C skips the shards not yet started", func(t *testing.T) {
		t.Parallel()
		p := newLocalSignoffProject(t)
		shards := filepath.Join(t.TempDir(), "shards")
		p.setCommands(t, `[{"name":"test","run":"echo $CIRCLE_PARALLEL_INDEX >> `+shards+`; if [ $CIRCLE_PARALLEL_INDEX = 0 ]; then exec sleep 30; fi","remote":true,"parallelism":2}]`)

		cmd := exec.Command(binary.Path(), "--insecure-storage", "signoff")
		cmd.Dir = p.workDir
		cmd.Env = p.env.Environ()
		var stdout, stderr strings.Builder
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Start()
		assert.NilError(t, err)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		t.Cleanup(func() { _ = cmd.Process.Kill() })

		deadline := time.Now().Add(20 * time.Second)
		for {
			if got, _ := os.ReadFile(shards); string(got) == "0\n" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("shard 0 never started\nstdout: %s\nstderr: %s", stdout.String(), stderr.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
		err = cmd.Process.Signal(syscall.SIGINT)
		assert.NilError(t, err)

		select {
		case err := <-done:
			assert.Check(t, err != nil, "signoff exited 0 after Ctrl-C")
		case <-time.After(20 * time.Second):
			t.Fatalf("signoff did not exit after Ctrl-C\nstdout: %s\nstderr: %s", stdout.String(), stderr.String())
		}
		got, err := os.ReadFile(shards)
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(string(got), "0\n"), "shard 1 ran after Ctrl-C")
		assert.Check(t, cmp.Len(p.cci.CheckRuns(), 0))
		paths := worktrees(t, p.workDir)
		assert.Check(t, cmp.Len(paths, 1), "worktrees: %v", paths)
	})

	t.Run("local mode leaves gitignored files out", func(t *testing.T) {
		t.Parallel()
		p := newLocalSignoffProject(t)
		p.setCommands(t, `[{"name":"clean","run":"test ! -e secret.env","remote":true}]`)
		err := os.WriteFile(filepath.Join(p.workDir, ".gitignore"), []byte("secret.env\n"), 0o644)
		assert.NilError(t, err)
		err = os.WriteFile(filepath.Join(p.workDir, "secret.env"), []byte("TOKEN=1\n"), 0o644)
		assert.NilError(t, err)

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Equal(runs[0].Outcome, "succeeded"))
	})

	t.Run("local mode keys like the sidecar", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.env.Extra[signoffLocalEnv] = "1"
		local := p.signoff(t)
		assert.Equal(t, local.ExitCode, 0, "stdout: %s\nstderr: %s", local.Stdout, local.Stderr)

		delete(p.env.Extra, signoffLocalEnv)
		remote := p.signoff(t)
		assert.Equal(t, remote.ExitCode, 0, "stdout: %s\nstderr: %s", remote.Stdout, remote.Stderr)

		assert.Check(t, cmp.Regexp(`lint +succeeded +earlier run`, remote.Stdout))
		runs := p.cci.CheckRuns()
		assert.Assert(t, cmp.Len(runs, 1)) // gate: runs[0] below
		assert.Check(t, cmp.Regexp(signoffKeyPattern, runs[0].Key))
		head := headSHA(t, p.workDir)
		assert.Check(t, cmp.Equal(runs[0].CommitSHA, head))
		sidecars := p.cci.Sidecars
		assert.Check(t, cmp.Len(sidecars, 0))
		p.assertSidecarUntouched(t)
	})

	t.Run("other values use the sidecar", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.env.Extra[signoffLocalEnv] = "true"

		result := p.signoff(t)

		assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		sidecars := p.cci.Sidecars
		assert.Check(t, cmp.Len(sidecars, 1), "no sidecar was created")
		ranOnSidecar := p.ran("test -f tracked.txt")
		assert.Check(t, ranOnSidecar, "the command did not run on the sidecar")
		ranLocally := strings.Contains(result.Stdout, "locally")
		assert.Check(t, !ranLocally, "stdout: %s", result.Stdout)
	})

	t.Run("new sidecars boot the snapshot picked now, not a removed image", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.setCommands(t, `[{"name":"test","run":"true","remote":true,"parallelism":2,"sidecarImage":"snap-removed"}]`)
		first := p.signoff(t)
		assert.Equal(t, first.ExitCode, 0, "stdout: %s\nstderr: %s", first.Stdout, first.Stderr)
		before := len(createdImages(t, p.cci))

		p.cci.AddSnapshot(fakes.Snapshot{ID: "snap-repo", OrgID: "org-aaa", Name: "test-repo"})
		p.setCommands(t, `[{"name":"lint","run":"true","remote":true},{"name":"test","run":"true","remote":true,"parallelism":3}]`)
		second := p.signoff(t)

		assert.Equal(t, second.ExitCode, 0, "stdout: %s\nstderr: %s", second.Stdout, second.Stderr)
		// One for the shared sidecar, one for test's pool.
		assert.Check(t, cmp.DeepEqual(createdImages(t, p.cci)[before:], []string{"snap-repo", "snap-repo"}))
		assert.Check(t, cmp.Contains(second.Stderr, "creating a sidecar from image snap-repo"))
		assert.Check(t, cmp.Contains(second.Stderr, "test: keeping 2 sidecars; creating 1 more from image snap-repo"))
	})

	t.Run("no sidecar", func(t *testing.T) {
		t.Parallel()
		p := newSignoffProject(t)
		p.cci.CreateStatusCode = http.StatusInternalServerError

		result := p.signoff(t)

		assert.Check(t, result.ExitCode != 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
		assert.Check(t, result.Stderr != "")
		checkRuns := p.cci.CheckRuns()
		assert.Check(t, cmp.Len(checkRuns, 0))
		p.assertSidecarUntouched(t)
	})
}

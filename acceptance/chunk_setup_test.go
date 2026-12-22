package acceptance

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/sidecar"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/binary"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakes"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/gitrepo"
)

// setupProject is a project with a .chunk/setup, on fake sidecars that run
// commands on this machine. They share one home directory.
type setupProject struct {
	*parallelProject
	runs string // the file each run of the script adds its sidecar's ID to
}

// newSetupProject commits files, a config and a .chunk/setup that logs its run
// and then does script.
func newSetupProject(t *testing.T, config, script string, files map[string]string, setup ...func(*fakes.FakeCircleCI)) *setupProject {
	t.Helper()
	if _, err := exec.LookPath("timeout"); err != nil {
		t.Skip("timeout is not installed")
	}
	p := &setupProject{parallelProject: newParallelProject(t, config, true, setup...), runs: filepath.Join(t.TempDir(), "runs")}
	p.write(t, ".chunk/setup", "echo \"$FAKE_SIDECAR_ID\" >> '"+p.runs+"'\n"+script+"\n")
	for name, content := range files {
		p.write(t, name, content)
	}
	p.git(t, "add", ".")
	p.git(t, "commit", "-q", "-m", "add files")
	return p
}

// write writes a file under workDir, making its directory.
func (p *setupProject) write(t *testing.T, name, content string) {
	t.Helper()
	full := filepath.Join(p.workDir, filepath.FromSlash(name))
	err := os.MkdirAll(filepath.Dir(full), 0o755)
	assert.NilError(t, err)
	err = os.WriteFile(full, []byte(content), 0o755)
	assert.NilError(t, err)
}

// git runs git in workDir.
func (p *setupProject) git(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = p.workDir
	cmd.Env = gitrepo.GitEnv(p.workDir)
	out, err := cmd.CombinedOutput()
	assert.NilError(t, err, "git %v: %s", args, out)
}

// ranOn lists the sidecars each run of the script logged, nil when it never ran.
func (p *setupProject) ranOn(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(p.runs)
	if os.IsNotExist(err) {
		return nil
	}
	assert.NilError(t, err)
	return strings.Fields(string(data))
}

// onSidecar is name under the sidecars' shared home directory.
func (p *setupProject) onSidecar(name string) string {
	return filepath.Join(p.env.Extra["CHUNK_SIDECAR_HOME"], name)
}

// useActivePool writes the active state of the project's branch: a pool of
// these sidecars.
func (p *setupProject) useActivePool(t *testing.T, ids ...string) {
	t.Helper()
	dir := projectDataDir(t, p.env, p.workDir)
	err := os.MkdirAll(dir, 0o755)
	assert.NilError(t, err)
	quoted, err := json.Marshal(ids)
	assert.NilError(t, err)
	state := `{"sidecar_ids":` + string(quoted) + `,"org_id":"org-aaa"}`
	file := sidecar.StateFileName("", gitCurrentBranch(t, p.workDir))
	err = os.WriteFile(filepath.Join(dir, file), []byte(state), 0o644)
	assert.NilError(t, err)
}

// sync runs sidecar sync of dir on sidecar id.
func (p *setupProject) sync(t *testing.T, dir, id string) binary.CLIResult {
	t.Helper()
	return binary.RunCLI(t, []string{"sidecar", "sync", "--sidecar-id", id}, p.env, dir)
}

// The script runs on a sidecar's first sync and again only when it, a lockfile
// or the sidecar changes, and what it installs stays although the checkout has
// no copy of it.
func TestSidecarSyncRunsChunkSetup(t *testing.T) {
	p := newSetupProject(t, oneCommand, "mkdir -p node_modules && echo dep > node_modules/dep",
		map[string]string{".gitignore": "node_modules/\n", "pnpm-lock.yaml": "v1\n"})
	installed := p.onSidecar("test-repo/node_modules/dep")
	worktree := filepath.Join(t.TempDir(), "wt")
	p.git(t, "remote", "set-url", "origin", "https://github.com/test-org/test-repo.git")
	p.git(t, "worktree", "add", "-q", worktree)

	steps := []struct {
		name     string
		change   func()
		dir, id  string
		wantRuns int
	}{
		{
			name:     "first sync",
			dir:      p.workDir,
			id:       "sidecar-a",
			wantRuns: 1,
		},
		{
			name:     "nothing changed",
			dir:      p.workDir,
			id:       "sidecar-a",
			wantRuns: 1,
		},
		{
			name:     "source changed",
			change:   func() { p.write(t, "main.js", "x\n") },
			dir:      p.workDir,
			id:       "sidecar-a",
			wantRuns: 1,
		},
		{
			name:     "lockfile changed",
			change:   func() { p.write(t, "pnpm-lock.yaml", "v2\n") },
			dir:      p.workDir,
			id:       "sidecar-a",
			wantRuns: 2,
		},
		{
			name:     "another sidecar, from its snapshot",
			dir:      p.workDir,
			id:       "sidecar-b",
			wantRuns: 3,
		},
		{
			name:     "a worktree on the same sidecar",
			dir:      worktree,
			id:       "sidecar-b",
			wantRuns: 4,
		},
		{
			name:     "the worktree again",
			dir:      worktree,
			id:       "sidecar-b",
			wantRuns: 4,
		},
	}
	for _, step := range steps {
		if step.change != nil {
			step.change()
		}
		result := p.sync(t, step.dir, step.id)
		assert.Assert(t, cmp.Equal(result.ExitCode, 0), "%s: stderr: %s", step.name, result.Stderr)
		ran := p.ranOn(t)
		assert.Check(t, cmp.Len(ran, step.wantRuns), "%s: stderr: %s", step.name, result.Stderr)
		_, err := os.Stat(installed)
		assert.Check(t, err, "%s: what the script installed is gone", step.name)
	}
}

// The workspace of a subdirectory has no .git to say what the script installed,
// so the script runs on every sync.
func TestSidecarSyncOfASubdirectoryRerunsItsChunkSetup(t *testing.T) {
	p := newSetupProject(t, oneCommand, "true", nil)
	web := filepath.Join(p.workDir, "web")
	p.write(t, "web/.chunk/setup", "echo web >> '"+p.runs+"'\n")
	p.git(t, "add", ".")
	p.git(t, "commit", "-q", "-m", "add web")
	for range 2 {
		result := p.sync(t, web, "sidecar-a")
		assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	}
	ran := p.ranOn(t)
	assert.Check(t, cmp.DeepEqual(ran, []string{"web", "web"}))
}

func TestSidecarSyncsAtOnceRunChunkSetupOnce(t *testing.T) {
	if _, err := exec.LookPath("flock"); err != nil {
		t.Skip("flock is not installed")
	}
	// The background process outlives the script, and must not hold its lock.
	p := newSetupProject(t, oneCommand, "sleep 30 & sleep 2", nil)
	results := make(chan binary.CLIResult, 2)
	for range 2 {
		go func() { results <- p.sync(t, p.workDir, "sidecar-a") }()
	}
	for range 2 {
		result := <-results
		assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
	}
	ran := p.ranOn(t)
	assert.Check(t, cmp.Len(ran, 1))
}

func TestSidecarSyncFailsWhenChunkSetupFails(t *testing.T) {
	p := newSetupProject(t, oneCommand, "echo installing; echo boom >&2; exit 3", nil)

	for range 2 { // a failure is not recorded, so the next sync tries again
		result := p.sync(t, p.workDir, "sidecar-a")
		assert.Check(t, cmp.Equal(result.ExitCode, 1))
		for _, want := range []string{
			"running .chunk/setup on sidecar sidecar-a...",
			".chunk/setup failed on sidecar sidecar-a (exit status 3). Log on the sidecar: ~/.local/state/chunk/setup.log\ninstalling\nboom\n",
			"Error: .chunk/setup failed on sidecar sidecar-a (exit status 3).",
			"Suggestion: See its output above.",
		} {
			assert.Check(t, cmp.Contains(result.Stderr, want))
		}
		assert.Check(t, !strings.Contains(result.Stderr, "Synced"), "stderr: %s", result.Stderr)
	}
	ran := p.ranOn(t)
	assert.Check(t, cmp.DeepEqual(ran, []string{"sidecar-a", "sidecar-a"}))
}

func TestSidecarSyncWarnsAboutAChunkSetupItDoesNotRun(t *testing.T) {
	t.Run("git ignores it", func(t *testing.T) {
		p := newSetupProject(t, oneCommand, "true", nil)
		p.git(t, "rm", "-q", "--cached", ".chunk/setup")
		p.write(t, ".gitignore", ".chunk/setup\n")
		result := p.sync(t, p.workDir, "sidecar-a")
		assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, ".chunk/setup was not run: git ignores it, so it is not synced."))
		ran := p.ranOn(t)
		assert.Check(t, cmp.Len(ran, 0))
	})
	t.Run("only the git root has it", func(t *testing.T) {
		p := newSetupProject(t, oneCommand, "true", map[string]string{"web/index.js": "x\n"})
		web := filepath.Join(p.workDir, "web")
		result := p.sync(t, web, "sidecar-a")
		assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "was not run: only"))
		ran := p.ranOn(t)
		assert.Check(t, cmp.Len(ran, 0))

		// From the root it runs, and again after the subdirectory was synced.
		for _, dir := range []string{p.workDir, web, p.workDir} {
			result := p.sync(t, dir, "sidecar-a")
			assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
		}
		ran = p.ranOn(t)
		assert.Check(t, cmp.Len(ran, 2))
	})
	t.Run("sidecar setup from a subdirectory, and only the git root has it", func(t *testing.T) {
		// A saved environment with no steps: detected ones would run on this machine.
		p := newSetupProject(t, oneCommand, "true", map[string]string{
			"web/.chunk/config.json": `{"environment":{"stack":"unknown","setup":[]}}`,
		})
		result := binary.RunCLI(t, []string{"sidecar", "setup", "--sidecar-id", "sidecar-a"}, p.env, filepath.Join(p.workDir, "web"))
		assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "was not run: only"))
		ran := p.ranOn(t)
		assert.Check(t, cmp.Len(ran, 0))
	})
}

const twoCommands = `{"orgID":"org-aaa","commands":[{"name":"lint","run":"echo \"lint on $FAKE_SIDECAR_ID\""},{"name":"test","run":"echo \"test on $FAKE_SIDECAR_ID\""}]}`

func TestValidateRunsNoCommandOnAnUnpreparedSidecar(t *testing.T) {
	// The good sidecar's run is the slower, so the bad one has failed by the
	// time commands start.
	const failsOnBad = `if [ "$FAKE_SIDECAR_ID" = sidecar-bad ]; then exit 1; fi; sleep 1`

	t.Run("a new pool", func(t *testing.T) {
		p := newSetupProject(t, `{"orgID":"org-aaa","commands":[{"name":"test","run":"true","parallelism":3}]}`, "true", nil)
		result := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)
		assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
		// The seed alone: its clones boot from the snapshot taken after it.
		ran := p.ranOn(t)
		assert.Check(t, cmp.DeepEqual(ran, []string{"sidecar-new-1"}))
	})
	t.Run("it fails on one member", func(t *testing.T) {
		p := newSetupProject(t, twoCommands, failsOnBad, nil, func(cci *fakes.FakeCircleCI) {
			// Listed, or the run would drop them as deleted.
			cci.Sidecars = []fakes.Sidecar{{ID: "sidecar-good", OrgID: "org-aaa"}, {ID: "sidecar-bad", OrgID: "org-aaa"}}
		})
		p.useActivePool(t, "sidecar-good", "sidecar-bad")
		result := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)
		assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
		out := result.Stdout + result.Stderr
		assert.Check(t, cmp.Contains(out, "lint on sidecar-good"))
		assert.Check(t, cmp.Contains(out, "test on sidecar-good"))
		assert.Check(t, !strings.Contains(out, "on sidecar-bad\n"), "output: %s", out)
		ran := p.ranOn(t)
		slices.Sort(ran)
		assert.Check(t, cmp.DeepEqual(ran, []string{"sidecar-bad", "sidecar-good"}))
	})
	for _, daemon := range []bool{false, true} {
		name := "it fails on the named sidecar"
		if daemon {
			name += ", through the daemon"
		}
		t.Run(name, func(t *testing.T) {
			p := newSetupProject(t, twoCommands, failsOnBad, nil)
			if daemon {
				startDaemon(t, p.parallelProject)
			}
			result := binary.RunCLI(t, []string{"validate", "--sidecar-id", "sidecar-bad"}, p.env, p.workDir)
			assert.Check(t, cmp.Equal(result.ExitCode, 1), "stderr: %s", result.Stderr)
			assert.Check(t, cmp.Contains(result.Stderr, "Error: .chunk/setup failed on sidecar sidecar-bad (exit status 1)."))
			assert.Check(t, cmp.Contains(result.Stderr, "Fix .chunk/setup and run again"))
			assert.Check(t, !strings.Contains(result.Stdout+result.Stderr, "on sidecar-bad\n"))
			created := createdImages(t, p.cci)
			assert.Check(t, cmp.Len(created, 0))
			deleted := deletedSidecars(p.cci)
			assert.Check(t, cmp.Len(deleted, 0))
		})
	}
	t.Run("it fails on the seed of a parallel command's pool", func(t *testing.T) {
		p := newSetupProject(t, `{"orgID":"org-aaa","commands":[{"name":"test","run":"echo ran-it","parallelism":3}]}`, "exit 1", nil)
		result := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)
		assert.Check(t, cmp.Equal(result.ExitCode, 1), "stderr: %s", result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "Error: .chunk/setup failed on sidecar sidecar-new-1 (exit status 1)."))
		assert.Check(t, cmp.Contains(result.Stderr, "Fix .chunk/setup and run again"))
		deleted := deletedSidecars(p.cci)
		assert.Check(t, cmp.DeepEqual(deleted, []string{"sidecar-new-1"}))
		snapshots := filterByMethod(p.cci.Recorder.AllRequests(), "POST", "/api/v3/sidecar/snapshots")
		assert.Check(t, cmp.Len(snapshots, 0))
	})
	t.Run("it fails on a new sidecar", func(t *testing.T) {
		p := newSetupProject(t, twoCommands, "exit 1", nil)
		result := binary.RunCLI(t, []string{"validate", "--parallel", "1"}, p.env, p.workDir)
		assert.Check(t, cmp.Equal(result.ExitCode, 1), "stderr: %s", result.Stderr)
		assert.Check(t, cmp.Contains(result.Stderr, "Error: .chunk/setup failed on sidecar sidecar-new-1 (exit status 1)."))
	})
}

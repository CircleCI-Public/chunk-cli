package acceptance

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/sidecar"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/chunk-cli/internal/testing/env"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakes"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/gitrepo"
)

// factory is a public command group, so it and plan have to reach the user:
// listed by 'chunk commands', which skips hidden ones, and with help of their
// own. Neither help lists a command factory does not have.
func TestFactoryIsListedAndDocumented(t *testing.T) {
	env := testenv.NewTestEnv(t)

	list := binary.RunCLI(t, []string{"commands"}, env, env.HomeDir)
	assert.Equal(t, list.ExitCode, 0, "stderr: %s", list.Stderr)
	assert.Assert(t, strings.Contains(list.Stdout, "chunk factory plan"), "stdout: %s", list.Stdout)

	help := binary.RunCLI(t, []string{"factory", "--help"}, env, env.HomeDir)
	assert.Equal(t, help.ExitCode, 0, "stderr: %s", help.Stderr)
	for _, want := range []string{"Plan changes and build them in factory", "plan", "bootstrap", "environment"} {
		assert.Check(t, strings.Contains(help.Stdout, want), "missing %q in stdout: %s", want, help.Stdout)
	}
	for _, gone := range []string{"build [", "start", "pull", "eval"} {
		assert.Check(t, !strings.Contains(help.Stdout, gone), "%q in stdout: %s", gone, help.Stdout)
	}

	root := binary.RunCLI(t, []string{"--help"}, env, env.HomeDir)
	assert.Equal(t, root.ExitCode, 0, "stderr: %s", root.Stderr)
	assert.Check(t, strings.Contains(root.Stdout, "chunk factory plan"), "stdout: %s", root.Stdout)

	for _, args := range [][]string{{"--help"}, {"factory", "--help"}, {"watch", "--help"}} {
		result := binary.RunCLI(t, args, env, env.HomeDir)
		assert.Equal(t, result.ExitCode, 0, "%v stderr: %s", args, result.Stderr)
		for _, gone := range []string{"factory build", "factory start", "factory pull", "factory eval"} {
			assert.Check(t, !strings.Contains(result.Stdout, gone), "%v: %q in stdout: %s", args, gone, result.Stdout)
		}
	}
}

func TestFactoryWithoutASubcommandShowsHelp(t *testing.T) {
	env := testenv.NewTestEnv(t)

	result := binary.RunCLI(t, []string{"factory"}, env, env.HomeDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Assert(t, strings.Contains(result.Stdout, "Available Commands:"), "stdout: %s", result.Stdout)
	assert.Assert(t, strings.Contains(result.Stdout, "plan"), "stdout: %s", result.Stdout)
}

func TestFactoryRequiresASubcommand(t *testing.T) {
	env := testenv.NewTestEnv(t)

	result := binary.RunCLI(t, []string{"factory", "add a flag"}, env, env.HomeDir)

	assert.Equal(t, result.ExitCode, 2, "stderr: %s", result.Stderr)
	assert.Assert(t, strings.Contains(result.Stderr, `"add a flag" is not a factory command`), "stderr: %s", result.Stderr)
}

func TestFactoryOldCommandsAreGone(t *testing.T) {
	for _, name := range []string{"build", "start", "pull", "eval", "agent"} {
		t.Run(name, func(t *testing.T) {
			env := testenv.NewTestEnv(t)

			result := binary.RunCLI(t, []string{"factory", name}, env, env.HomeDir)

			assert.Check(t, cmp.Equal(result.ExitCode, 2), "stderr: %s", result.Stderr)
			assert.Check(t, cmp.Contains(result.Stderr, `"`+name+`" is not a factory command`))
		})
	}
}

// Bootstrap writes the config and sets up the sidecar image, neither of which
// needs GitHub, so a project with another origin, or none, and no GitHub
// token is set up all the same.
func TestFactoryBootstrapNeedsNoGitHubOrigin(t *testing.T) {
	tests := []struct {
		name string
		git  []string
	}{
		{
			name: "gitlab origin",
			git:  []string{"remote", "set-url", "origin", "https://gitlab.com/test-org/test-repo.git"},
		},
		{
			name: "no origin",
			git:  []string{"remote", "remove", "origin"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, _, workDir := setupReviewProject(t, nil)
			env.GithubToken = ""
			git := exec.Command("git", tt.git...)
			git.Dir = workDir
			git.Env = gitrepo.GitEnv(workDir)
			out, err := git.CombinedOutput()
			assert.NilError(t, err, string(out))
			err = os.Remove(filepath.Join(workDir, ".chunk", "config.json"))
			assert.NilError(t, err)

			result := binary.RunCLI(t, []string{"factory", "bootstrap", "--skip-sidecar"}, env, workDir)

			assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
			_, err = os.Stat(filepath.Join(workDir, ".chunk", "config.json"))
			assert.Check(t, err)
			// Narrowed to "needs a GitHub origin": detecting the VCS may warn
			// without a GitHub origin.
			assert.Check(t, !strings.Contains(result.Stderr, "needs a GitHub origin"), "stderr: %s", result.Stderr)
		})
	}
}

// A project with nothing left to set up is told it is ready for chunk
// factory, its review prompts are left as they are, and no sidecar boots to
// find that out.
func TestFactoryBootstrapSaysTheProjectIsAlreadySetUp(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		config map[string]interface{}
	}{
		{
			name:   "config and image",
			args:   []string{"factory", "bootstrap"},
			config: map[string]interface{}{"validation": map[string]interface{}{"sidecarImage": "snap-old"}},
		},
		{
			name: "config and --skip-sidecar",
			args: []string{"factory", "bootstrap", "--skip-sidecar"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cci, workDir := setupReviewProject(t, nil, "mine")
			writeChunkConfig(t, workDir, tt.config)

			result := binary.RunCLI(t, tt.args, env, workDir)

			assert.Check(t, result.ExitCode != 0, "expected non-zero exit code")
			assert.Check(t, cmp.Contains(result.Stderr, "This project is already set up for chunk factory."))
			assert.Check(t, cmp.Contains(result.Stderr, "chunk factory plan"))
			assert.Check(t, cmp.Len(filterVariantRequests(cci.Recorder.AllRequests(), "POST", "/api/v3/sidecar/instances"), 0))
			data, err := os.ReadFile(filepath.Join(workDir, ".chunk", "reviews", "mine.md"))
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(string(data), "review mine"))
		})
	}
}

// Flows and plans work from this machine, so chunk ui refuses a remote
// daemon, and says so before it needs a terminal.
func TestWatchRefusesARemoteDaemon(t *testing.T) {
	env := testenv.NewTestEnv(t)
	env.Extra["CHUNK_DAEMON_REMOTE_ADDR"] = "127.0.0.1:1"
	env.Extra["CHUNK_DAEMON_TCP_TOKEN"] = "tok"

	result := binary.RunCLI(t, []string{"watch"}, env, env.HomeDir)

	assert.Check(t, result.ExitCode != 0, "expected non-zero exit code")
	assert.Check(t, cmp.Contains(result.Stderr, "Unset CHUNK_DAEMON_REMOTE_ADDR"))
}

// chunk ui refuses arguments as bad arguments.
func TestWatchTakesNoDirectories(t *testing.T) {
	env := testenv.NewTestEnv(t)

	result := binary.RunCLI(t, []string{"watch", "some/dir"}, env, env.HomeDir)

	assert.Check(t, cmp.Equal(result.ExitCode, 2), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "chunk ui takes no arguments"))
}

// readProjectConfig reads .chunk/config.json from workDir.
func readProjectConfig(t *testing.T, workDir string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(workDir, ".chunk", "config.json"))
	assert.NilError(t, err)
	var cfg map[string]any
	err = json.Unmarshal(data, &cfg)
	assert.NilError(t, err)
	return cfg
}

// claudeOnSidecar answers the check for Claude Code on a sidecar, which would
// otherwise depend on whether this machine has it. It returns how many times
// the check was run.
func claudeOnSidecar(sshSrv *fakes.SSHServer, installed bool) *atomic.Int32 {
	var checks atomic.Int32
	sshSrv.OverrideLocally(func(command string) (string, int, bool) {
		if !strings.Contains(command, "command -v claude") {
			return "", 0, false
		}
		checks.Add(1)
		// A real sidecar runs the command without a shell, so a script not
		// handed to one fails there the way a missing program does.
		if !strings.HasPrefix(command, "bash -l -c ") {
			return "", 127, true
		}
		if installed {
			return "", 0, true
		}
		return "", 97, true
	})
	return &checks
}

// sidecarImages returns the image of each sidecar the CLI created.
func sidecarImages(t *testing.T, cci *fakes.FakeCircleCI) []string {
	t.Helper()
	var images []string
	for _, r := range filterVariantRequests(cci.Recorder.AllRequests(), "POST", "/api/v3/sidecar/instances") {
		if r.URL.Path != "/api/v3/sidecar/instances" {
			continue
		}
		var req struct {
			Data struct {
				Attributes struct {
					Image string `json:"image"`
				} `json:"attributes"`
			} `json:"data"`
		}
		err := json.Unmarshal(r.Body, &req)
		assert.NilError(t, err)
		images = append(images, req.Data.Attributes.Image)
	}
	return images
}

// Bootstrap sets the project's environment up on a sidecar of its own,
// snapshots it and records the snapshot, which is what chunk factory starts
// its sidecars from. Prompts the project has are left as they are.
func TestFactoryBootstrapRecordsTheSidecarImage(t *testing.T) {
	env, cci, sshSrv, workDir := setupReviewProjectWithSSH(t, nil, "mine")
	claudeOnSidecar(sshSrv, true)
	marker := filepath.Join(t.TempDir(), "setup-ran")
	writeChunkConfig(t, workDir, map[string]interface{}{
		"environment": map[string]any{
			"stack": "go",
			"setup": []map[string]any{{"name": "install", "command": "touch " + marker + " && echo installing"}},
		},
	})

	result := binary.RunCLI(t, []string{"factory", "bootstrap"}, env, workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	_, err := os.Stat(marker)
	assert.NilError(t, err, "the setup step did not run")
	cfg := readProjectConfig(t, workDir)
	assert.Equal(t, cfg["validation"].(map[string]any)["sidecarImage"], "snap-1")
	// With no --image, the sidecar starts from the image that has Claude
	// Code, which a plan's build runs on snapshots of.
	assert.DeepEqual(t, sidecarImages(t, cci), []string{"cimg-base:2026.09-claude"})

	snaps := filterByMethod(cci.Recorder.AllRequests(), "POST", "/api/v3/sidecar/snapshots")
	assert.Equal(t, len(snaps), 1)
	var body struct {
		Data struct {
			Attributes struct {
				Name string `json:"name"`
			} `json:"attributes"`
		} `json:"data"`
	}
	err = json.Unmarshal(snaps[0].Body, &body)
	assert.NilError(t, err)
	// Dated to the second, so a rerun on the same day gets a name of its own.
	assert.Assert(t, regexp.MustCompile(`^test-repo-\d{4}-\d{2}-\d{2}-\d{6}$`).MatchString(body.Data.Attributes.Name),
		"snapshot name: %s", body.Data.Attributes.Name)
	assert.Equal(t, len(filterVariantRequests(cci.Recorder.AllRequests(), "DELETE", "/api/v3/sidecar/instances/")), 1,
		"the sidecar that was snapshotted is deleted")

	// The setup steps' output is shown as they run, on stderr: stdout is for
	// the --json report.
	assert.Check(t, cmp.Contains(result.Stderr, "installing"))
	assert.Check(t, !strings.Contains(result.Stdout, "installing"), "stdout: %s", result.Stdout)
	assert.Check(t, cmp.Contains(result.Stderr, `chunk factory plan "<what to change>"`))
	// Bootstrap never touches the review prompts the project has.
	data, err := os.ReadFile(filepath.Join(workDir, ".chunk", "reviews", "mine.md"))
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(string(data), "review mine"))
}

// An environment with no setup steps has nothing for a snapshot to hold, so no
// sidecar is made and the default image stays.
func TestFactoryBootstrapRecordsNoImageWithoutSetupSteps(t *testing.T) {
	env, cci, workDir := setupReviewProject(t, nil, "mine")
	writeChunkConfig(t, workDir, map[string]interface{}{"environment": map[string]any{"stack": "unknown", "setup": []any{}}})

	result := binary.RunCLI(t, []string{"factory", "bootstrap"}, env, workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Assert(t, strings.Contains(result.Stderr, "No setup steps detected"), "stderr: %s", result.Stderr)
	assert.Equal(t, len(filterVariantRequests(cci.Recorder.AllRequests(), "POST", "/api/v3/sidecar/instances")), 0)
	_, hasValidation := readProjectConfig(t, workDir)["validation"]
	assert.Assert(t, !hasValidation, "no image is recorded")
}

// A project without .chunk/config.json gets one, as chunk init would write it,
// rather than being sent to run init first.
func TestFactoryBootstrapWritesTheConfig(t *testing.T) {
	for _, extra := range [][]string{{}, {"--json"}} {
		t.Run(strings.Join(append([]string{"bootstrap"}, extra...), " "), func(t *testing.T) {
			env, _, workDir := setupReviewProject(t, nil, "mine")
			err := os.Remove(filepath.Join(workDir, ".chunk", "config.json"))
			assert.NilError(t, err)

			result := binary.RunCLI(t, append([]string{"factory", "bootstrap", "--skip-sidecar"}, extra...), env, workDir)

			assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
			cfg := readProjectConfig(t, workDir)
			assert.Equal(t, cfg["orgID"], "org-aaa")
			vcs := cfg["vcs"].(map[string]any)
			assert.Equal(t, vcs["org"], "test-org")
			assert.Equal(t, vcs["repo"], "test-repo")
			// Bootstrap writes no agent settings.
			_, err = os.Stat(filepath.Join(workDir, ".claude", "settings.json"))
			assert.Assert(t, os.IsNotExist(err), "bootstrap wrote agent settings")
			if len(extra) == 0 {
				return
			}
			var report map[string]any
			err = json.Unmarshal([]byte(result.Stdout), &report)
			assert.NilError(t, err, result.Stdout)
			assert.Check(t, cmp.DeepEqual(report, map[string]any{"config_written": true, "sidecar_image": ""}))
		})
	}
}

// With --json, what the run made is reported even when the sidecar image
// could not be set up. A project with a config is used, since a fresh one's
// environment is detected rather than chosen, so its setup step cannot be
// made to fail; TestFactoryBootstrapWritesTheConfig covers config_written.
func TestFactoryBootstrapReportsAsJSONWhenTheImageFails(t *testing.T) {
	env, _, sshSrv, workDir := setupReviewProjectWithSSH(t, nil, "mine")
	claudeOnSidecar(sshSrv, true)
	writeChunkConfig(t, workDir, map[string]interface{}{
		"environment": map[string]any{"stack": "go", "setup": []map[string]any{{"name": "install", "command": "exit 3"}}},
	})

	result := binary.RunCLI(t, []string{"factory", "bootstrap", "--json"}, env, workDir)

	assert.Check(t, result.ExitCode != 0, "expected non-zero exit code")
	// With --json the error is JSON on stderr too, so its quotes are escaped.
	assert.Check(t, cmp.Contains(result.Stderr, `Setup step \"install\" exited with status 3`))
	var report map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &report)
	assert.NilError(t, err, result.Stdout)
	assert.Check(t, cmp.DeepEqual(report, map[string]any{"config_written": false, "sidecar_image": ""}))
}

// An --image without Claude Code is snapshotted and recorded, and no
// `command -v claude` check runs on the sidecar.
func TestFactoryBootstrapRecordsAnImageWithoutClaude(t *testing.T) {
	env, cci, sshSrv, workDir := setupReviewProjectWithSSH(t, nil, "mine")
	checks := claudeOnSidecar(sshSrv, false)
	writeChunkConfig(t, workDir, map[string]interface{}{
		"environment": map[string]any{"stack": "go", "setup": []map[string]any{{"name": "install", "command": "true"}}},
	})

	result := binary.RunCLI(t, []string{"factory", "bootstrap", "--image", "cimg-base:2026.09"}, env, workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.DeepEqual(sidecarImages(t, cci), []string{"cimg-base:2026.09"}))
	assert.Check(t, cmp.Len(filterByMethod(cci.Recorder.AllRequests(), "POST", "/api/v3/sidecar/snapshots"), 1))
	cfg := readProjectConfig(t, workDir)
	assert.Check(t, cmp.Equal(cfg["validation"].(map[string]any)["sidecarImage"], "snap-1"))
	assert.Check(t, cmp.Equal(checks.Load(), int32(0)), "bootstrap checked for Claude Code")
}

// Bootstrap's sidecar has a workspace of its own, which the setup steps run
// in, and the project's active sidecar is left as it was.
func TestFactoryBootstrapLeavesTheActiveSidecarAlone(t *testing.T) {
	env, _, sshSrv, workDir := setupReviewProjectWithSSH(t, nil, "mine")
	claudeOnSidecar(sshSrv, true)
	marker := filepath.Join(t.TempDir(), "setup-dir")
	writeChunkConfig(t, workDir, map[string]interface{}{
		"environment": map[string]any{
			"stack": "go",
			"setup": []map[string]any{{"name": "install", "command": "pwd -P > " + marker}},
		},
	})
	stateDir := projectDataDir(t, env, workDir)
	err := os.MkdirAll(stateDir, 0o755)
	assert.NilError(t, err)
	statePath := filepath.Join(stateDir, sidecar.StateFileName("", gitCurrentBranch(t, workDir)))
	state := []byte(`{"sidecar_ids":["sidecar-mine"],"workspace":"/home/user/mine"}`)
	err = os.WriteFile(statePath, state, 0o644)
	assert.NilError(t, err)

	result := binary.RunCLI(t, []string{"factory", "bootstrap"}, env, workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	ran, err := os.ReadFile(marker)
	assert.NilError(t, err, "the setup step did not run")
	want, err := filepath.EvalSymlinks(filepath.Join(env.Extra["CHUNK_SIDECAR_HOME"], "test-repo"))
	assert.NilError(t, err)
	assert.Equal(t, strings.TrimSpace(string(ran)), want)
	after, err := os.ReadFile(statePath)
	assert.NilError(t, err)
	assert.Equal(t, string(after), string(state))
}

// sidecarImageProject is a project with a saved environment, so a bootstrap
// run only sets up the sidecar image.
func sidecarImageProject(t *testing.T) (*testenv.TestEnv, *fakes.FakeCircleCI, string) {
	t.Helper()
	env, cci, sshSrv, workDir := setupReviewProjectWithSSH(t, nil, "mine")
	claudeOnSidecar(sshSrv, true)
	writeChunkConfig(t, workDir, map[string]interface{}{
		"environment": map[string]any{"stack": "go", "setup": []map[string]any{{"name": "install", "command": "true"}}},
	})
	return env, cci, workDir
}

// snapshotNames returns the name of each snapshot the CLI asked for.
func snapshotNames(t *testing.T, cci *fakes.FakeCircleCI) []string {
	t.Helper()
	var names []string
	for _, r := range filterByMethod(cci.Recorder.AllRequests(), "POST", "/api/v3/sidecar/snapshots") {
		var body struct {
			Data struct {
				Attributes struct {
					Name string `json:"name"`
				} `json:"attributes"`
			} `json:"data"`
		}
		err := json.Unmarshal(r.Body, &body)
		assert.NilError(t, err)
		names = append(names, body.Data.Attributes.Name)
	}
	return names
}

func TestFactoryBootstrapTakesNoSnapshotWhenChunkSetupFails(t *testing.T) {
	env, cci, workDir := sidecarImageProject(t)
	cci.ExecResponse = &fakes.ExecResponse{CommandID: "cmd-1", Stdout: "running\n", ExitCode: 1}
	err := os.WriteFile(filepath.Join(workDir, ".chunk", "setup"), []byte("exit 1\n"), 0o755)
	assert.NilError(t, err)

	result := binary.RunCLI(t, []string{"factory", "bootstrap"}, env, workDir)

	assert.Check(t, cmp.Equal(result.ExitCode, 1), "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "Error: .chunk/setup failed on sidecar sidecar-new-1 (exit status 1)."))
	assert.Check(t, cmp.Contains(result.Stderr, "Fix .chunk/setup and run again"))
	snapshots := filterByMethod(cci.Recorder.AllRequests(), "POST", "/api/v3/sidecar/snapshots")
	assert.Check(t, cmp.Len(snapshots, 0))
	deleted := deletedSidecars(cci)
	assert.Check(t, cmp.DeepEqual(deleted, []string{"sidecar-new-1"}))
}

func TestFactoryBootstrapNamesTheSnapshotAsAsked(t *testing.T) {
	env, cci, workDir := sidecarImageProject(t)

	result := binary.RunCLI(t, []string{"factory", "bootstrap", "--snapshot-name", "compass-env"}, env, workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.DeepEqual(t, snapshotNames(t, cci), []string{"compass-env"})
	assert.Equal(t, readProjectConfig(t, workDir)["validation"].(map[string]any)["sidecarImage"], "snap-1")
}

// The gate commands run on a sidecar from now on, which chunk validate does
// without being asked, so the run says it marked them.
func TestFactoryBootstrapSaysItMarkedTheGateCommandsRemote(t *testing.T) {
	env, _, sshSrv, workDir := setupReviewProjectWithSSH(t, nil, "mine")
	claudeOnSidecar(sshSrv, true)
	writeChunkConfig(t, workDir, map[string]interface{}{
		"commands":    []map[string]any{{"name": "lint", "run": "golangci-lint run", "role": "gate"}},
		"environment": map[string]any{"stack": "go", "setup": []map[string]any{{"name": "install", "command": "true"}}},
	})

	result := binary.RunCLI(t, []string{"factory", "bootstrap"}, env, workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Assert(t, strings.Contains(result.Stderr, "Marked install and gate commands as remote"), "stderr: %s", result.Stderr)
	commands := readProjectConfig(t, workDir)["commands"].([]any)
	assert.Equal(t, commands[0].(map[string]any)["remote"], true)
}

func TestFactoryBootstrapReportsTheSidecarImageAsJSON(t *testing.T) {
	env, _, workDir := sidecarImageProject(t)

	result := binary.RunCLI(t, []string{"factory", "bootstrap", "--json"}, env, workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	var report map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &report)
	assert.NilError(t, err, result.Stdout)
	// sidecarImageProject has a config, so none is written.
	assert.Check(t, cmp.DeepEqual(report, map[string]any{"config_written": false, "sidecar_image": "snap-1"}))
}

// A name the org already has is explained, with the ways out, rather than
// left as a bare conflict from the API, and before any sidecar is made for
// the setup steps to run on.
func TestFactoryBootstrapExplainsATakenSnapshotName(t *testing.T) {
	env, cci, workDir := sidecarImageProject(t)
	cci.AddSnapshot(fakes.Snapshot{ID: "snap-old", OrgID: "org-aaa", Name: "compass-env"})

	result := binary.RunCLI(t, []string{"factory", "bootstrap", "--snapshot-name", "compass-env"}, env, workDir)

	assert.Assert(t, result.ExitCode != 0, "expected non-zero exit code")
	assert.Assert(t, strings.Contains(result.Stderr, "A snapshot named compass-env already exists"), "stderr: %s", result.Stderr)
	assert.Assert(t, strings.Contains(result.Stderr, "--snapshot-name"), "stderr: %s", result.Stderr)
	assert.Assert(t, strings.Contains(result.Stderr, "chunk config set validation.sidecarImage snap-old"), "stderr: %s", result.Stderr)
	_, hasValidation := readProjectConfig(t, workDir)["validation"]
	assert.Assert(t, !hasValidation, "no image is recorded")
	assert.Equal(t, len(filterVariantRequests(cci.Recorder.AllRequests(), "POST", "/api/v3/sidecar/instances")), 0,
		"a sidecar was made for a name that is taken")
}

// A taken name the listing did not show is still explained when the snapshot
// call refuses it, and the sidecar that was made for it is deleted. The fake
// keeps names unique across orgs, so a snapshot filed under no org stands in
// for one created after the listing.
func TestFactoryBootstrapExplainsATakenSnapshotNameAtTheSnapshot(t *testing.T) {
	env, cci, workDir := sidecarImageProject(t)
	cci.AddSnapshot(fakes.Snapshot{ID: "snap-old", Name: "compass-env"})

	result := binary.RunCLI(t, []string{"factory", "bootstrap", "--snapshot-name", "compass-env"}, env, workDir)

	assert.Assert(t, result.ExitCode != 0, "expected non-zero exit code")
	assert.Assert(t, strings.Contains(result.Stderr, "A snapshot named compass-env already exists"), "stderr: %s", result.Stderr)
	assert.Assert(t, strings.Contains(result.Stderr, "--snapshot-name"), "stderr: %s", result.Stderr)
	assert.Assert(t, strings.Contains(result.Stderr, "chunk config set validation.sidecarImage"), "stderr: %s", result.Stderr)
	_, hasValidation := readProjectConfig(t, workDir)["validation"]
	assert.Assert(t, !hasValidation, "no image is recorded")
	assert.Equal(t, len(filterVariantRequests(cci.Recorder.AllRequests(), "DELETE", "/api/v3/sidecar/instances/")), 1,
		"the sidecar is deleted")
}

// Bootstrap never runs Claude, so it needs no Claude credential: a plan's
// build asks for its own when it starts.
func TestFactoryBootstrapNeedsNoClaudeCredential(t *testing.T) {
	env, _, workDir := sidecarImageProject(t)
	env.AnthropicKey = ""

	result := binary.RunCLI(t, []string{"factory", "bootstrap"}, env, workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, !strings.Contains(result.Stderr, "No Claude credential"), "stderr: %s", result.Stderr)
	cfg := readProjectConfig(t, workDir)
	assert.Check(t, cmp.Equal(cfg["validation"].(map[string]any)["sidecarImage"], "snap-1"))
}

// Bootstrap does not read .chunk/reviews, so one it cannot read changes
// nothing: a configured project is still set up already, and a fresh one
// still gets its config.
func TestFactoryBootstrapIgnoresTheReviewsDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads the directory whatever its mode")
	}
	unreadableReviews := func(t *testing.T, workDir string) {
		t.Helper()
		reviews := filepath.Join(workDir, ".chunk", "reviews")
		err := os.Chmod(reviews, 0o000)
		assert.NilError(t, err)
		t.Cleanup(func() { _ = os.Chmod(reviews, 0o755) })
	}

	t.Run("configured project", func(t *testing.T) {
		env, _, workDir := setupReviewProject(t, nil, "mine")
		unreadableReviews(t, workDir)

		result := binary.RunCLI(t, []string{"factory", "bootstrap", "--skip-sidecar"}, env, workDir)

		assert.Check(t, result.ExitCode != 0, "expected non-zero exit code")
		assert.Check(t, cmp.Contains(result.Stderr, "This project is already set up for chunk factory."))
		assert.Check(t, !strings.Contains(result.Stderr, ".chunk/reviews"), "stderr: %s", result.Stderr)
	})

	t.Run("fresh project", func(t *testing.T) {
		env, _, workDir := setupReviewProject(t, nil, "mine")
		err := os.Remove(filepath.Join(workDir, ".chunk", "config.json"))
		assert.NilError(t, err)
		unreadableReviews(t, workDir)

		result := binary.RunCLI(t, []string{"factory", "bootstrap", "--skip-sidecar"}, env, workDir)

		assert.Check(t, cmp.Equal(result.ExitCode, 0), "stderr: %s", result.Stderr)
		_, err = os.Stat(filepath.Join(workDir, ".chunk", "config.json"))
		assert.Check(t, err)
		assert.Check(t, !strings.Contains(result.Stderr, "Could not read .chunk/reviews"), "stderr: %s", result.Stderr)
	})
}

// A factory user in a GitHub repo creates the environment its plans run in.
// Without --repo, --name or --factory, create uses the origin repo, its name
// and the only factory of the org.
func TestFactoryEnvironmentCreateDefaultsToTheRepo(t *testing.T) {
	env, cci, workDir := setupReviewProject(t, nil)
	cci.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-aaa", Name: "acme"},
		fakes.FactoryFactory{ID: "fac-2", OrgID: "org-bbb", Name: "other"})

	result := binary.RunCLI(t, []string{"factory", "environment", "create", "--size", "medium", "--json"}, env, workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	var got map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &got)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(got["name"], "test-repo"))
	assert.Check(t, cmp.Equal(got["factory_id"], "fac-1"))
	assert.Check(t, cmp.DeepEqual(got["repos"], []any{"test-org/test-repo"}))
	assert.Check(t, cmp.Equal(got["size"], "medium"))
	assert.Check(t, cmp.Equal(got["snapshot_id"], ""))
	envs := cci.FactoryEnvironments()
	assert.Assert(t, cmp.Len(envs, 1))
	assert.Check(t, cmp.Equal(envs[0].ContextName, ""))
}

func TestFactoryEnvironmentCreatePrintsASummary(t *testing.T) {
	env, cci, workDir := setupReviewProject(t, nil)
	cci.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-aaa", Name: "acme"})

	result := binary.RunCLI(t, []string{"factory", "environment", "create"}, env, workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	for _, want := range []string{
		"Created environment test-repo (", ") in factory acme",
		"Repo:     test-org/test-repo", "Size:     default", "Context:  none",
		"Snapshot: none (default image; sessions run .chunk/setup)",
	} {
		assert.Check(t, cmp.Contains(result.Stdout, want))
	}
}

func TestFactoryEnvironmentCreateRefuses(t *testing.T) {
	const snapshot = "00000000-0000-4000-8000-0000000000aa"
	gitlab := []string{"remote", "set-url", "origin", "https://gitlab.com/test-org/test-repo.git"}
	acme := fakes.FactoryFactory{ID: "fac-1", OrgID: "org-aaa", Name: "acme"}
	tests := []struct {
		name      string
		args      []string
		git       []string
		factories []fakes.FactoryFactory
		setup     func(cci *fakes.FakeCircleCI)
		wantExit  int // 0 means any non-zero
		wantErr   []string
		wantEnvs  int
	}{
		{
			name:      "bad size",
			args:      []string{"--size", "huge"},
			factories: []fakes.FactoryFactory{acme},
			wantExit:  2,
			wantErr:   []string{"small, medium, large, xlarge, 2xlarge"},
		},
		{
			name:      "snapshot not a UUID",
			args:      []string{"--snapshot", "not-a-uuid"},
			factories: []fakes.FactoryFactory{acme},
			wantExit:  2,
			wantErr:   []string{`--snapshot must be a snapshot ID (a UUID), not "not-a-uuid".`},
		},
		{
			name:      "name taken",
			factories: []fakes.FactoryFactory{acme},
			setup: func(cci *fakes.FakeCircleCI) {
				cci.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-1", Name: "test-repo", Repos: []string{"test-org/test-repo"}})
			},
			wantErr:  []string{`already has an environment named "test-repo"`, "--name"},
			wantEnvs: 1,
		},
		{
			name: "several factories",
			factories: []fakes.FactoryFactory{
				acme,
				{
					ID:    "fac-3",
					OrgID: "org-aaa",
					Name:  "beta",
				},
			},
			wantExit: 2,
			wantErr:  []string{"acme (fac-1)", "beta (fac-3)", "--factory"},
		},
		{
			name:      "unknown --factory",
			args:      []string{"--factory", "nope"},
			factories: []fakes.FactoryFactory{acme},
			wantExit:  2,
			wantErr:   []string{"acme (fac-1)"},
		},
		{
			name:      "no GitHub origin",
			git:       gitlab,
			factories: []fakes.FactoryFactory{acme},
			wantExit:  2,
			wantErr:   []string{"--repo"},
		},
		{
			name:      "snapshot without name",
			args:      []string{"--snapshot", snapshot},
			git:       gitlab,
			factories: []fakes.FactoryFactory{acme},
			wantExit:  2,
			wantErr:   []string{"--name"},
		},
		{
			name:      "context not viewable",
			args:      []string{"--context", "nope"},
			factories: []fakes.FactoryFactory{acme},
			setup:     func(cci *fakes.FakeCircleCI) { cci.SetFactoryContexts("org-aaa", "factory-secrets") },
			wantErr:   []string{"no such context"},
		},
		{
			name: "no factory in org",
			factories: []fakes.FactoryFactory{
				{
					ID:    "fac-2",
					OrgID: "org-bbb",
					Name:  "other",
				},
			},
			wantExit: 2,
			wantErr:  []string{"other (fac-2)", "--factory"},
		},
		{
			name: "ambiguous --factory",
			args: []string{"--factory", "acme"},
			factories: []fakes.FactoryFactory{
				acme,
				{
					ID:    "fac-2",
					OrgID: "org-bbb",
					Name:  "other",
				},
				{
					ID:    "fac-3",
					OrgID: "org-bbb",
					Name:  "acme",
				},
			},
			wantExit: 2,
			wantErr:  []string{"acme (fac-1)", "acme (fac-3)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cci, workDir := setupReviewProject(t, nil)
			cci.SetFactories(tt.factories...)
			if tt.setup != nil {
				tt.setup(cci)
			}
			if tt.git != nil {
				git := exec.Command("git", tt.git...)
				git.Dir = workDir
				git.Env = gitrepo.GitEnv(workDir)
				out, err := git.CombinedOutput()
				assert.NilError(t, err, string(out))
			}

			args := append([]string{"factory", "environment", "create"}, tt.args...)
			result := binary.RunCLI(t, args, env, workDir)

			if tt.wantExit == 0 {
				assert.Check(t, result.ExitCode != 0, "stdout: %s", result.Stdout)
			} else {
				assert.Check(t, cmp.Equal(result.ExitCode, tt.wantExit), "stderr: %s", result.Stderr)
			}
			for _, want := range tt.wantErr {
				assert.Check(t, cmp.Contains(result.Stderr, want))
			}
			assert.Check(t, cmp.Len(cci.FactoryEnvironments(), tt.wantEnvs))
		})
	}
}

// list shows every environment of the factory, across pages, and show finds
// one by name.
func TestFactoryEnvironmentListAndShow(t *testing.T) {
	env, cci, workDir := setupReviewProject(t, nil)
	cci.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-aaa", Name: "acme"})
	cci.FactoryPageSize = 2
	for _, n := range []string{"a", "b", "c"} {
		cci.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-1", Name: n, Repos: []string{"test-org/" + n}})
	}

	list := binary.RunCLI(t, []string{"factory", "environment", "list", "--json"}, env, workDir)
	assert.Equal(t, list.ExitCode, 0, "stderr: %s", list.Stderr)
	var envs []map[string]any
	err := json.Unmarshal([]byte(list.Stdout), &envs)
	assert.NilError(t, err)
	assert.Check(t, cmp.Len(envs, 3))

	text := binary.RunCLI(t, []string{"factory", "environment", "list"}, env, workDir)
	assert.Equal(t, text.ExitCode, 0, "stderr: %s", text.Stderr)
	assert.Check(t, cmp.Contains(text.Stdout, "NAME"))
	assert.Check(t, cmp.Contains(text.Stdout, "test-org/c"))

	show := binary.RunCLI(t, []string{"factory", "environment", "show", "a"}, env, workDir)
	assert.Equal(t, show.ExitCode, 0, "stderr: %s", show.Stderr)
	assert.Check(t, cmp.Contains(show.Stdout, "test-org/a"))
	assert.Check(t, cmp.Contains(show.Stdout, "in factory acme"))

	missing := binary.RunCLI(t, []string{"factory", "environment", "show", "00000000-0000-4000-8000-000000000099"}, env, workDir)
	assert.Check(t, cmp.Equal(missing.ExitCode, 5))
	assert.Check(t, cmp.Contains(missing.Stderr, "00000000-0000-4000-8000-000000000099"))

	nope := binary.RunCLI(t, []string{"factory", "environment", "show", "nope"}, env, workDir)
	assert.Check(t, cmp.Equal(nope.ExitCode, 5))
	assert.Check(t, cmp.Contains(nope.Stderr, `"nope"`))
	assert.Check(t, cmp.Contains(nope.Stderr, "acme"))
}

func TestFactoryEnvironmentListWithNone(t *testing.T) {
	env, cci, workDir := setupReviewProject(t, nil)
	cci.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-aaa", Name: "acme"})

	result := binary.RunCLI(t, []string{"factory", "environment", "list"}, env, workDir)
	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stdout, "No environments"))
	assert.Check(t, cmp.Contains(result.Stdout, "chunk factory environment create"))

	asJSON := binary.RunCLI(t, []string{"factory", "environment", "list", "--json"}, env, workDir)
	assert.Equal(t, asJSON.ExitCode, 0, "stderr: %s", asJSON.Stderr)
	assert.Check(t, cmp.Equal(strings.TrimSpace(asJSON.Stdout), "[]"))
}

// update changes only what it is given: the context is added and the repo
// and size stay, though factory replaces every setting.
func TestFactoryEnvironmentUpdateKeepsWhatItIsNotGiven(t *testing.T) {
	env, cci, workDir := setupReviewProject(t, nil)
	cci.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-aaa", Name: "acme"})
	cci.SetFactoryContexts("org-aaa", "factory-secrets")
	cci.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-1", Name: "widgets", Repos: []string{"test-org/test-repo"}, Size: "medium"})

	result := binary.RunCLI(t, []string{"factory", "environment", "update", "widgets", "--context", "factory-secrets"}, env, workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stdout, "Updated environment widgets ("))
	envs := cci.FactoryEnvironments()
	assert.Assert(t, cmp.Len(envs, 1))
	assert.Check(t, cmp.Equal(envs[0].ContextName, "factory-secrets"))
	assert.Check(t, cmp.Equal(envs[0].Size, "medium"))
	assert.Check(t, cmp.DeepEqual(envs[0].Repos, []string{"test-org/test-repo"}))
}

func TestFactoryEnvironmentUpdate(t *testing.T) {
	const unknown = "00000000-0000-4000-8000-000000000099"
	tests := []struct {
		name     string
		args     []string
		wantExit int
		wantErr  []string
		notErr   string
		wantSize string
		wantName string
		wantPuts int
	}{
		{
			name:     "size empty resets",
			args:     []string{"--size", ""},
			wantSize: "",
			wantName: "widgets",
			wantPuts: 1,
		},
		{
			name:     "no flags",
			args:     nil,
			wantExit: 2,
			wantErr:  []string{"Pass at least one of"},
			wantSize: "medium",
			wantName: "widgets",
		},
		{
			name:     "leaves no repo or snapshot",
			args:     []string{"--repo", ""},
			wantExit: 2,
			wantErr:  []string{"repo or a snapshot"},
			wantSize: "medium",
			wantName: "widgets",
		},
		{
			name:     "name taken",
			args:     []string{"--name", "other"},
			wantExit: 4,
			wantErr:  []string{`already has an environment named "other"`, "Pass --name to pick another."},
			notErr:   "chunk factory environment update",
			wantSize: "medium",
			wantName: "widgets",
			wantPuts: 1,
		},
		{
			name:     "bad size",
			args:     []string{"--size", "huge"},
			wantExit: 2,
			wantErr:  []string{"small, medium, large, xlarge, 2xlarge"},
			wantSize: "medium",
			wantName: "widgets",
		},
		{
			name:     "bad snapshot",
			args:     []string{"--snapshot", "not-a-uuid"},
			wantExit: 2,
			wantErr:  []string{`--snapshot must be a snapshot ID (a UUID), not "not-a-uuid".`},
			wantSize: "medium",
			wantName: "widgets",
		},
		{
			name:     "unknown context",
			args:     []string{"--context", "no-such-context"},
			wantExit: 4,
			wantErr:  []string{"Could not update the environment."},
			notErr:   "create",
			wantSize: "medium",
			wantName: "widgets",
			wantPuts: 1,
		},
		{
			name:     "unknown id",
			args:     []string{unknown, "--size", "small"},
			wantExit: 5,
			wantErr:  []string{unknown},
			wantSize: "medium",
			wantName: "widgets",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cci, workDir := setupReviewProject(t, nil)
			cci.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-aaa", Name: "acme"})
			cci.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-1", Name: "widgets", Repos: []string{"test-org/test-repo"}, Size: "medium"})
			cci.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-1", Name: "other", Repos: []string{"test-org/other"}})
			target := "widgets"
			args := tt.args
			if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
				target, args = args[0], args[1:]
			}

			result := binary.RunCLI(t, append([]string{"factory", "environment", "update", target}, args...), env, workDir)

			assert.Check(t, cmp.Equal(result.ExitCode, tt.wantExit), "stderr: %s", result.Stderr)
			for _, want := range tt.wantErr {
				assert.Check(t, cmp.Contains(result.Stderr, want))
			}
			if tt.notErr != "" {
				assert.Check(t, !strings.Contains(result.Stderr, tt.notErr), "stderr: %s", result.Stderr)
			}
			envs := cci.FactoryEnvironments()
			assert.Assert(t, cmp.Len(envs, 2))
			assert.Check(t, cmp.Equal(envs[0].Size, tt.wantSize))
			assert.Check(t, cmp.Equal(envs[0].Name, tt.wantName))
			puts := 0
			for _, r := range cci.Recorder.AllRequests() {
				if r.Method == http.MethodPut {
					puts++
				}
			}
			assert.Check(t, cmp.Equal(puts, tt.wantPuts))
		})
	}
}

func TestFactoryEnvironmentDelete(t *testing.T) {
	const unknown = "00000000-0000-4000-8000-000000000099"
	tests := []struct {
		name     string
		args     []string
		setup    func(cci *fakes.FakeCircleCI, id string)
		wantExit int
		wantErr  []string
		wantOut  string
		wantEnvs int
	}{
		{
			name:     "forced",
			args:     []string{"widgets", "--force"},
			wantOut:  "Deleted environment widgets (",
			wantEnvs: 0,
		},
		{
			name:     "no tty without force",
			args:     []string{"widgets"},
			wantExit: 2,
			wantErr:  []string{"Pass --force"},
			wantEnvs: 1,
		},
		{
			name:     "in use",
			args:     []string{"widgets", "--force"},
			setup:    func(cci *fakes.FakeCircleCI, id string) { cci.SetFactoryEnvironmentInUse(id) },
			wantExit: 4,
			wantErr:  []string{"a plan's sidecar was made from it", "once that plan's sidecar is gone"},
			wantEnvs: 1,
		},
		{
			name:     "unknown id",
			args:     []string{unknown, "--force"},
			wantExit: 5,
			wantErr:  []string{unknown},
			wantEnvs: 1,
		},
		{
			name:     "forbidden",
			args:     []string{"widgets", "--force"},
			setup:    func(cci *fakes.FakeCircleCI, _ string) { cci.SetFactoryEnvironmentDeleteForbidden(true) },
			wantExit: 3,
			wantErr:  []string{"manage-org-access on factory acme's org"},
			wantEnvs: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cci, workDir := setupReviewProject(t, nil)
			cci.SetFactories(fakes.FactoryFactory{ID: "fac-1", OrgID: "org-aaa", Name: "acme"})
			id := cci.AddFactoryEnvironment(fakes.FactoryEnvironment{FactoryID: "fac-1", Name: "widgets", Repos: []string{"test-org/test-repo"}})
			if tt.setup != nil {
				tt.setup(cci, id)
			}

			result := binary.RunCLI(t, append([]string{"factory", "environment", "delete"}, tt.args...), env, workDir)

			assert.Check(t, cmp.Equal(result.ExitCode, tt.wantExit), "stderr: %s", result.Stderr)
			for _, want := range tt.wantErr {
				assert.Check(t, cmp.Contains(result.Stderr, want))
			}
			assert.Check(t, cmp.Contains(result.Stdout, tt.wantOut))
			assert.Check(t, cmp.Len(cci.FactoryEnvironments(), tt.wantEnvs))
		})
	}
}

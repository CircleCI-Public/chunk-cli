package acceptance

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/sidecar"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/binary"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakes"
)

// oneCommand has an org ID, which a run needs for the daemon to take it.
const oneCommand = `{"orgID":"org-aaa","commands":[{"name":"test","run":"true"}]}`

// startDaemon runs the chunk daemon for p until the test ends. Runs in p's
// environment are then handed to it.
func startDaemon(t *testing.T, p *parallelProject) {
	t.Helper()
	// Not t.TempDir(): a unix socket path is capped at 104 bytes on darwin.
	dir, err := os.MkdirTemp("", "cd")
	assert.NilError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	p.env.Extra["CHUNK_DAEMON_DIR"] = dir

	cmd := exec.Command(binary.Path(), "_daemon")
	cmd.Dir = t.TempDir()
	cmd.Env = p.env.Environ()
	err = cmd.Start()
	assert.NilError(t, err)
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		conn, err := net.Dial("unix", filepath.Join(dir, "daemon.sock"))
		if err == nil {
			_ = conn.Close()
			return
		}
		assert.Assert(t, time.Now().Before(deadline), "the daemon did not start: %v", err)
		time.Sleep(20 * time.Millisecond)
	}
}

// createdImages is the image of each sidecar create request, in order.
func createdImages(t *testing.T, cci *fakes.FakeCircleCI) []string {
	t.Helper()
	var images []string
	for _, r := range filterByPath(cci.Recorder.AllRequests(), "/api/v3/sidecar/instances") {
		if r.Method != http.MethodPost {
			continue
		}
		var body struct {
			Data struct {
				Attributes struct {
					Image string `json:"image"`
				} `json:"attributes"`
			} `json:"data"`
		}
		err := json.Unmarshal(r.Body, &body)
		assert.NilError(t, err)
		images = append(images, body.Data.Attributes.Image)
	}
	return images
}

func deletedSidecars(cci *fakes.FakeCircleCI) []string {
	var ids []string
	for _, r := range filterByPathPrefix(cci.Recorder.AllRequests(), "/api/v3/sidecar/instances/") {
		if r.Method == http.MethodDelete {
			ids = append(ids, strings.TrimPrefix(r.URL.Path, "/api/v3/sidecar/instances/"))
		}
	}
	return ids
}

// sidecarStates is the content of each active sidecar state file of p's project,
// by file name.
func sidecarStates(t *testing.T, p *parallelProject) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(projectDataDir(t, p.env, p.workDir), "sidecar*.json"))
	assert.NilError(t, err)
	states := map[string]string{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		assert.NilError(t, err)
		states[filepath.Base(path)] = string(data)
	}
	return states
}

// A sidecar named with --sidecar-id is used or the run fails: nothing is
// created, deleted or run in its place, with or without the daemon.
func TestValidateNamedSidecarIsNeverReplaced(t *testing.T) {
	const id = "sidecar-named"
	tests := []struct {
		name     string
		setup    func(*fakes.FakeCircleCI)
		active   string // the active sidecar state before the run, if any
		wantExit int
		wantErr  []string
	}{
		{
			name:     "gone",
			setup:    func(cci *fakes.FakeCircleCI) { cci.StaleIDs = map[string]bool{id: true} },
			wantExit: 5,
			wantErr:  []string{"Sidecar sidecar-named no longer exists.", "chunk sidecar list"},
		},
		{
			name: "gone, and a member of the active pool",
			setup: func(cci *fakes.FakeCircleCI) {
				cci.StaleIDs = map[string]bool{id: true}
				cci.Sidecars = []fakes.Sidecar{{ID: "sidecar-other", OrgID: "org-aaa", Name: "other"}}
			},
			active:   `{"sidecar_ids":["sidecar-named","sidecar-other"],"org_id":"org-aaa"}`,
			wantExit: 5,
			wantErr:  []string{"Sidecar sidecar-named no longer exists.", "chunk sidecar list"},
		},
		{
			name:     "out of date",
			setup:    func(cci *fakes.FakeCircleCI) { cci.OutdatedIDs = map[string]bool{id: true} },
			wantExit: 4,
			wantErr:  []string{"This sidecar is out of date.", "chunk sidecar create"},
		},
		{
			name:     "paused",
			setup:    func(cci *fakes.FakeCircleCI) { cci.PausedIDs = map[string]bool{id: true} },
			wantExit: 4,
			wantErr:  []string{"Sidecar sidecar-named is paused.", "--sidecar-id sidecar-named"},
		},
	}
	for _, tt := range tests {
		for _, daemon := range []bool{false, true} {
			name := tt.name
			if daemon {
				name += ", through the daemon"
			}
			t.Run(name, func(t *testing.T) {
				p := newParallelProject(t, oneCommand, false, tt.setup)
				if daemon {
					startDaemon(t, p)
				}
				if tt.active != "" {
					dir := projectDataDir(t, p.env, p.workDir)
					err := os.MkdirAll(dir, 0o755)
					assert.NilError(t, err)
					file := sidecar.StateFileName("", gitCurrentBranch(t, p.workDir))
					err = os.WriteFile(filepath.Join(dir, file), []byte(tt.active), 0o644)
					assert.NilError(t, err)
				}
				before := sidecarStates(t, p)

				result := binary.RunCLI(t, []string{"validate", "--sidecar-id", id}, p.env, p.workDir)

				assert.Check(t, cmp.Equal(result.ExitCode, tt.wantExit), "stderr: %s", result.Stderr)
				for _, want := range tt.wantErr {
					assert.Check(t, cmp.Contains(result.Stderr, want))
				}
				assert.Check(t, cmp.Len(createdImages(t, p.cci), 0))
				assert.Check(t, cmp.Len(deletedSidecars(p.cci), 0))
				assert.Check(t, cmp.Len(p.cci.ExecScripts(), 0))
				assert.Check(t, cmp.DeepEqual(sidecarStates(t, p), before))
				_, err := os.Stat(filepath.Join(projectDataDir(t, p.env, p.workDir), "pools", "validate.json"))
				assert.Check(t, os.IsNotExist(err), "the failed run saved pool state: %v", err)
			})
		}
	}
}

func TestValidateDaemonRunsOnTheNamedSidecar(t *testing.T) {
	p := newParallelProject(t, oneCommand, false)
	startDaemon(t, p)

	result := binary.RunCLI(t, []string{"validate", "--sidecar-id", "sidecar-named"}, p.env, p.workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "using sidecar sidecar-named for remote commands"))
	assert.Check(t, cmp.Len(createdImages(t, p.cci), 0))
}

// A remote daemon too old to know about named sidecars would run on one of its
// own, so it is not given the run: it happens here, on the named sidecar.
func TestValidateNamedSidecarIsNotSentToAnOlderRemoteDaemon(t *testing.T) {
	p := newParallelProject(t, oneCommand, false)
	var runs atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/ping", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "v0.0.1")
	})
	mux.HandleFunc("/validate", func(w http.ResponseWriter, _ *http.Request) {
		runs.Add(1)
		_, _ = io.WriteString(w, "{}")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	p.env.Extra["CHUNK_DAEMON_REMOTE_ADDR"] = srv.Listener.Addr().String()

	result := binary.RunCLI(t, []string{"validate", "--sidecar-id", "sidecar-named"}, p.env, p.workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "using sidecar sidecar-named for remote commands"))
	assert.Check(t, cmp.Equal(runs.Load(), int32(0)))

	// Without --sidecar-id the older daemon still gets the run.
	result = binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Equal(runs.Load(), int32(1)))
}

// Nobody named the daemon's own temporary sidecar, so a run whose temporary
// sidecar is gone goes on with a replacement.
func TestValidateDaemonReplacesItsOwnGoneSidecar(t *testing.T) {
	p := newParallelProject(t, oneCommand, false, func(cci *fakes.FakeCircleCI) {
		cci.StaleIDs = map[string]bool{"sidecar-new-1": true}
		cci.Snapshots = []fakes.Snapshot{{ID: "snap-repo", OrgID: "org-aaa", Name: "test-repo"}}
	})
	startDaemon(t, p)

	result := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stderr, "using sidecar sidecar-new-2 for remote commands"))
	// Once by the pool that replaces it and once by the daemon that made it. The
	// replacement is kept.
	assert.Check(t, cmp.DeepEqual(deletedSidecars(p.cci), []string{"sidecar-new-1", "sidecar-new-1"}))
	assert.Check(t, cmp.DeepEqual(createdImages(t, p.cci), []string{"snap-repo", "snap-repo"}))
	assert.Check(t, cmp.Contains(result.Stderr, "replacing sidecar-new-1 with a new one from image snap-repo"))
}

// The daemon's temporary sidecar boots the snapshot a run outside the daemon
// would pick, and the output says so.
func TestValidateDaemonPicksASnapshot(t *testing.T) {
	p := newParallelProject(t, oneCommand, false, func(cci *fakes.FakeCircleCI) {
		cci.Snapshots = []fakes.Snapshot{{ID: "snap-repo", OrgID: "org-aaa", Name: "test-repo"}}
	})
	startDaemon(t, p)

	result := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.DeepEqual(createdImages(t, p.cci), []string{"snap-repo"}))
	assert.Check(t, cmp.Contains(result.Stderr, "using snapshot test-repo (snap-repo)"))
	assert.Check(t, cmp.Contains(result.Stderr, "creating a temporary sidecar from image snap-repo"))
	assert.Check(t, cmp.DeepEqual(deletedSidecars(p.cci), []string{"sidecar-new-1"}))
}

func snapshotLists(cci *fakes.FakeCircleCI) []string {
	var lists []string
	for _, r := range filterByPath(cci.Recorder.AllRequests(), "/api/v3/sidecar/snapshots") {
		if r.Method == http.MethodGet {
			lists = append(lists, r.URL.String())
		}
	}
	return lists
}

// The image a pool remembers is not used once the config stops naming it: new
// members boot the snapshot picked now.
func TestValidateGrowsThePoolFromTheSnapshotPickedNow(t *testing.T) {
	p := newParallelProject(t, `{"validation":{"sidecarImage":"snap-removed"},"commands":[{"name":"a","run":"true"}]}`, false)
	first := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)
	assert.Equal(t, first.ExitCode, 0, "stderr: %s", first.Stderr)

	p.cci.AddSnapshot(fakes.Snapshot{ID: "snap-repo", OrgID: "org-aaa", Name: "test-repo"})
	config := `{"commands":[{"name":"a","run":"true"},{"name":"b","run":"true"},{"name":"c","run":"true"}]}`
	err := os.WriteFile(filepath.Join(p.workDir, ".chunk", "config.json"), []byte(config), 0o644)
	assert.NilError(t, err)
	second := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)

	assert.Equal(t, second.ExitCode, 0, "stderr: %s", second.Stderr)
	images := createdImages(t, p.cci)
	assert.Assert(t, len(images) == 4, "want the first run's sidecar, a seed and two clones, got %v", images)
	assert.Check(t, cmp.DeepEqual(images[:2], []string{"snap-removed", "snap-repo"}))
	assert.Check(t, cmp.Contains(first.Stderr, "creating a sidecar from image snap-removed"))
	assert.Check(t, cmp.Contains(second.Stderr, "keeping 1 sidecar; creating 2 more from image snap-repo"))

	// A run that only reuses sidecars lists no snapshots.
	listed := len(snapshotLists(p.cci))
	third := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)
	assert.Equal(t, third.ExitCode, 0, "stderr: %s", third.Stderr)
	assert.Check(t, cmp.Len(snapshotLists(p.cci), listed))
	assert.Check(t, !strings.Contains(third.Stderr, "keeping"), "stderr: %s", third.Stderr)
}

// With no image configured and the snapshots not listable, new members boot the
// default image, not the one the pool remembers.
func TestValidateUsesTheDefaultImageWhenSnapshotsCannotBeListed(t *testing.T) {
	p := newParallelProject(t, `{"validation":{"sidecarImage":"snap-removed"},"commands":[{"name":"a","run":"true"}]}`, false, func(cci *fakes.FakeCircleCI) {
		cci.ListSnapshotsStatusCode = http.StatusInternalServerError
	})
	first := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)
	assert.Equal(t, first.ExitCode, 0, "stderr: %s", first.Stderr)

	config := `{"commands":[{"name":"a","run":"true"},{"name":"b","run":"true"}]}`
	err := os.WriteFile(filepath.Join(p.workDir, ".chunk", "config.json"), []byte(config), 0o644)
	assert.NilError(t, err)
	second := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)

	assert.Equal(t, second.ExitCode, 0, "stderr: %s", second.Stderr)
	assert.Check(t, cmp.DeepEqual(createdImages(t, p.cci), []string{"snap-removed", ""}))
	assert.Check(t, cmp.Contains(second.Stderr, "could not list snapshots"))
	assert.Check(t, cmp.Contains(second.Stderr, "keeping 1 sidecar; creating 1 more from the default image"))
}

// The pool of a command with parallelism forgets a removed image too.
func TestValidateParallelPoolBootsTheSnapshotPickedNow(t *testing.T) {
	p := newParallelProject(t, `{"validation":{"sidecarImage":"snap-removed"},"commands":[{"name":"test","run":"true","parallelism":2}]}`, false)
	first := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)
	assert.Equal(t, first.ExitCode, 0, "stderr: %s", first.Stderr)
	before := len(createdImages(t, p.cci))

	p.cci.AddSnapshot(fakes.Snapshot{ID: "snap-repo", OrgID: "org-aaa", Name: "test-repo"})
	config := `{"commands":[{"name":"test","run":"true","parallelism":3}]}`
	err := os.WriteFile(filepath.Join(p.workDir, ".chunk", "config.json"), []byte(config), 0o644)
	assert.NilError(t, err)
	second := binary.RunCLI(t, []string{"validate"}, p.env, p.workDir)

	assert.Equal(t, second.ExitCode, 0, "stderr: %s", second.Stderr)
	assert.Check(t, cmp.DeepEqual(createdImages(t, p.cci)[before:], []string{"snap-repo"}))
	assert.Check(t, cmp.Contains(first.Stderr, "test: creating 2 sidecars from image snap-removed"))
	assert.Check(t, cmp.Contains(second.Stderr, "test: keeping 2 sidecars; creating 1 more from image snap-repo"))
}

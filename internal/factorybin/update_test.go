package factorybin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/factorybin"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakefactory"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakereleases"
	"github.com/CircleCI-Public/chunk-cli/internal/upgrade"
	"github.com/CircleCI-Public/chunk-cli/internal/version"
)

const newVersion = "1.0.2-test"

// newContent is what a newer release's binary holds, so an update is visible
// in the stored file.
var newContent = append([]byte("#!/bin/sh\n# newer\n"), fakefactory.Script()...)

const readyLine = "factory 1.0.2-test is ready; if the daemon is running, restart it: factory daemon restart\n"

// updateFixture stores the fake at 1.0.1-test and then publishes 1.0.2-test.
func updateFixture(t *testing.T) (*fakereleases.Server, factorybin.Config) {
	t.Helper()
	// This package runs in CI, where CI is set and the check would be off.
	t.Setenv(config.EnvCI, "")
	t.Setenv(config.EnvChunkNoUpdateCheck, "")

	srv := newServer(t)
	cfg := newConfig(t, srv)
	cfg.StateDir = t.TempDir()
	err := factorybin.Install(context.Background(), cfg, testVersion)
	assert.NilError(t, err)
	srv.SetRelease(newVersion, newContent)
	return srv, cfg
}

func storedState(t *testing.T, cfg factorybin.Config) (binary []byte, version string) {
	t.Helper()
	binary, err := os.ReadFile(filepath.Join(cfg.Dir, "factory"))
	assert.NilError(t, err)
	v, err := os.ReadFile(filepath.Join(cfg.Dir, "factory.version"))
	assert.NilError(t, err)
	return binary, string(v)
}

func countPaths(srv *fakereleases.Server, path string) int {
	n := 0
	for _, p := range srv.Paths() {
		if p == path {
			n++
		}
	}
	return n
}

func TestUpdateInstallsNewerRelease(t *testing.T) {
	setups := setupLog(t)
	_, cfg := updateFixture(t)

	v, changed, err := factorybin.Update(context.Background(), cfg)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(v, newVersion))
	assert.Check(t, changed)
	binary, stored := storedState(t, cfg)
	assert.Check(t, cmp.Equal(stored, newVersion))
	assert.Check(t, cmp.DeepEqual(binary, newContent))
	assert.Check(t, cmp.Equal(setups(), 0))
}

func TestUpdateSameVersionDoesNothing(t *testing.T) {
	srv, cfg := updateFixture(t)
	srv.SetRelease(testVersion, fakefactory.Script())

	v, changed, err := factorybin.Update(context.Background(), cfg)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(v, testVersion))
	assert.Check(t, !changed)
	// Only the install in the fixture and release.txt were requested.
	assert.Check(t, cmp.Equal(countPaths(srv, "/release.txt"), 1))
	assert.Check(t, cmp.Equal(countPaths(srv, srv.BinaryPath()), 1))
}

func TestUpdateRolledBackReleaseIsFollowed(t *testing.T) {
	srv, cfg := updateFixture(t)
	srv.SetRelease("1.0.0-test", newContent)

	v, changed, err := factorybin.Update(context.Background(), cfg)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(v, "1.0.0-test"))
	assert.Check(t, changed)
	_, stored := storedState(t, cfg)
	assert.Check(t, cmp.Equal(stored, "1.0.0-test"))
}

func TestUpdateFailureLeavesStoredFactory(t *testing.T) {
	srv, cfg := updateFixture(t)
	wantBinary, wantVersion := storedState(t, cfg)

	t.Run("corrupt download", func(t *testing.T) {
		srv.Corrupt = true
		_, _, err := factorybin.Update(context.Background(), cfg)
		assert.Check(t, err != nil)
		gotBinary, gotVersion := storedState(t, cfg)
		assert.Check(t, cmp.DeepEqual(gotBinary, wantBinary))
		assert.Check(t, cmp.Equal(gotVersion, wantVersion))
	})

	t.Run("503 on the binary", func(t *testing.T) {
		srv.Corrupt = false
		srv.Status[srv.BinaryPath()] = 503
		_, _, err := factorybin.Update(context.Background(), cfg)
		assert.Check(t, cmp.ErrorContains(err, "503"))
		gotBinary, gotVersion := storedState(t, cfg)
		assert.Check(t, cmp.DeepEqual(gotBinary, wantBinary))
		assert.Check(t, cmp.Equal(gotVersion, wantVersion))
		tmp, err := filepath.Glob(filepath.Join(cfg.Dir, "factory-*.tmp"))
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(len(tmp), 0))
	})
}

func TestUpdateNotStoredDoesNotDownload(t *testing.T) {
	srv := newServer(t)
	cfg := newConfig(t, srv)
	cfg.StateDir = t.TempDir()

	v, changed, err := factorybin.Update(context.Background(), cfg)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(v, ""))
	assert.Check(t, !changed)
	assert.Check(t, cmp.Equal(len(srv.Paths()), 0))
}

func TestUpdateBinaryOverrideIsNeverUpdated(t *testing.T) {
	srv, cfg := updateFixture(t)
	cfg.Binary = filepath.Join(t.TempDir(), "local-factory")
	fakefactory.WriteScript(t, cfg.Binary)
	before := len(srv.Paths())

	v, changed, err := factorybin.Update(context.Background(), cfg)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(v, ""))
	assert.Check(t, !changed)
	err = factorybin.CheckDaily(context.Background(), cfg, &bytes.Buffer{})
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(len(srv.Paths()), before), "a request was made")
}

func TestUpdateHoldsTheLock(t *testing.T) {
	srv, cfg := updateFixture(t)
	// Slow enough that the second Update reaches the lock while the first holds it.
	srv.BinaryDelay = 300 * time.Millisecond
	installs := countPaths(srv, srv.BinaryPath()) // the fixture's own, for 1.0.1

	var wg sync.WaitGroup
	changes := make(chan bool, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, changed, err := factorybin.Update(context.Background(), cfg)
			assert.Check(t, err == nil, "err: %v", err)
			assert.Check(t, v == newVersion, "version: %s", v)
			changes <- changed
		}()
	}
	wg.Wait()
	close(changes)

	updated := 0
	for changed := range changes {
		if changed {
			updated++
		}
	}
	assert.Check(t, cmp.Equal(updated, 1), "exactly one Update installs")
	assert.Check(t, cmp.Equal(countPaths(srv, srv.BinaryPath())-installs, 1), "one binary request for the new version")
}

func TestPrepareDailyCheckReleaseTxtTimeout(t *testing.T) {
	srv, cfg := updateFixture(t)
	srv.HangPath = "/release.txt"
	_, wantVersion := storedState(t, cfg)

	var stderr bytes.Buffer
	start := time.Now()
	path, err := factorybin.Prepare(context.Background(), cfg, []string{"plan"}, &stderr)
	elapsed := time.Since(start)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(path, filepath.Join(cfg.Dir, "factory")))
	assert.Check(t, elapsed < 5*time.Second, "took %s", elapsed)
	assert.Check(t, cmp.Equal(stderr.String(), ""))
	_, gotVersion := storedState(t, cfg)
	assert.Check(t, cmp.Equal(gotVersion, wantVersion))
}

func TestPrepareDailyCheckSlowBinaryStillUpdates(t *testing.T) {
	srv, cfg := updateFixture(t)
	// Longer than the 2 second limit on release.txt: the limit must not reach
	// the download that follows.
	srv.BinaryDelay = 3 * time.Second

	var stderr bytes.Buffer
	_, err := factorybin.Prepare(context.Background(), cfg, []string{"plan"}, &stderr)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(stderr.String(), readyLine))
	binary, stored := storedState(t, cfg)
	assert.Check(t, cmp.Equal(stored, newVersion))
	assert.Check(t, cmp.DeepEqual(binary, newContent))
}

func TestCheckDailyReadyLine(t *testing.T) {
	srv, cfg := updateFixture(t)

	var stderr bytes.Buffer
	err := factorybin.CheckDaily(context.Background(), cfg, &stderr)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(stderr.String(), readyLine))
	assert.Check(t, !upgrade.FactoryCheckDue(cfg.StateDir), "the check is recorded")

	requests := len(srv.Paths())
	stderr.Reset()
	err = factorybin.CheckDaily(context.Background(), cfg, &stderr)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(len(srv.Paths()), requests), "not due, so no request")
	assert.Check(t, cmp.Equal(stderr.String(), ""))

	err = upgrade.RecordFactoryCheck(cfg.StateDir, newVersion, time.Now().Add(-25*time.Hour))
	assert.NilError(t, err)
	err = factorybin.CheckDaily(context.Background(), cfg, &stderr)
	assert.NilError(t, err)
	assert.Check(t, len(srv.Paths()) > requests, "older than 24 hours, so it checks again")
	assert.Check(t, cmp.Equal(stderr.String(), ""), "already current: no ready line")
}

func TestCheckDailyFailureIsQuiet(t *testing.T) {
	// factory_checked_at as written to update-check.json.
	checkedAt := func(t *testing.T, cfg factorybin.Config) time.Time {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(cfg.StateDir, "update-check.json"))
		assert.NilError(t, err)
		var c struct {
			At time.Time `json:"factory_checked_at"`
		}
		err = json.Unmarshal(data, &c)
		assert.NilError(t, err)
		return c.At
	}

	for name, fail := range map[string]func(srv *fakereleases.Server){
		"a 503":           func(srv *fakereleases.Server) { srv.Status["/release.txt"] = 503 },
		"a closed server": func(srv *fakereleases.Server) { srv.Close() },
		"a 503 on the binary": func(srv *fakereleases.Server) {
			srv.Status[srv.BinaryPath()] = 503
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv, cfg := updateFixture(t)
			fail(srv)

			var stderr bytes.Buffer
			err := factorybin.CheckDaily(context.Background(), cfg, &stderr)
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(stderr.String(), ""))

			// The check did not finish, so it is not recorded as done: only the
			// short retry window is held, and the next check is due within minutes.
			age := time.Since(checkedAt(t, cfg))
			assert.Check(t, age > 23*time.Hour+50*time.Minute && age < 24*time.Hour, "age %s", age)
			assert.Check(t, !upgrade.FactoryCheckDue(cfg.StateDir), "held off within the retry window")
		})
	}
}

func TestCheckDailyUnresolvedDirsTurnItOff(t *testing.T) {
	srv, cfg := updateFixture(t)
	for name, mutate := range map[string]func(c *factorybin.Config){
		"no Dir":      func(c *factorybin.Config) { c.Dir = "" },
		"no StateDir": func(c *factorybin.Config) { c.StateDir = "" },
		"neither":     func(c *factorybin.Config) { c.Dir, c.StateDir = "", "" },
	} {
		t.Run(name, func(t *testing.T) {
			c := cfg
			mutate(&c)
			before := len(srv.Paths())
			var stderr bytes.Buffer
			err := factorybin.CheckDaily(context.Background(), c, &stderr)
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(len(srv.Paths()), before))
			assert.Check(t, cmp.Equal(stderr.String(), ""))
		})
	}

	t.Run("Update with no Dir", func(t *testing.T) {
		c := cfg
		c.Dir = ""
		v, changed, err := factorybin.Update(context.Background(), c)
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(v, ""))
		assert.Check(t, !changed)
	})
}

func TestCheckDailyDevChunkVersionStillRuns(t *testing.T) {
	assert.Equal(t, version.Value, "dev", "tests run as a dev build")
	_, cfg := updateFixture(t)

	var stderr bytes.Buffer
	err := factorybin.CheckDaily(context.Background(), cfg, &stderr)
	assert.NilError(t, err)
	assert.Check(t, strings.HasPrefix(stderr.String(), "factory 1.0.2-test is ready"), "stderr: %q", stderr.String())
}

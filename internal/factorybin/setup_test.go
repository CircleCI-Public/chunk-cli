package factorybin_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/factorybin"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakefactory"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakereleases"
)

// setupLog points the fake factory's setup log at a temp file and returns a
// function that counts the setup calls it holds.
func setupLog(t *testing.T) (count func() int) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "setup.log")
	t.Setenv("FAKE_FACTORY_LOG", log)
	return func() int {
		data, err := os.ReadFile(log)
		if os.IsNotExist(err) {
			return 0
		}
		assert.NilError(t, err)
		return strings.Count(string(data), "setup\n")
	}
}

func markerExists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "factory.setup"))
	return err == nil
}

func prepareArgs(t *testing.T, cfg factorybin.Config, args ...string) (stderr string, err error) {
	t.Helper()
	var sb strings.Builder
	_, err = factorybin.Prepare(context.Background(), cfg, args, &sb)
	return sb.String(), err
}

func TestPrepareRunsSetupOnceAfterDownloadWithTerminal(t *testing.T) {
	setups := setupLog(t)
	srv := newServer(t)
	cfg := newConfig(t, srv)
	cfg.Interactive = true

	_, err := prepareArgs(t, cfg, "plan")
	assert.NilError(t, err)
	got := setups()
	assert.Check(t, cmp.Equal(got, 1))
	assert.Check(t, markerExists(cfg.Dir))

	_, err = prepareArgs(t, cfg, "plan")
	assert.NilError(t, err)
	got = setups()
	assert.Check(t, cmp.Equal(got, 1), "setup ran again")
}

func TestPrepareSkipsSetupWithoutTerminal(t *testing.T) {
	setups := setupLog(t)
	srv := newServer(t)
	cfg := newConfig(t, srv)

	_, err := prepareArgs(t, cfg, "plan")
	assert.NilError(t, err)
	got := setups()
	assert.Check(t, cmp.Equal(got, 0))
	assert.Check(t, !markerExists(cfg.Dir))

	// Not marked done, so the first command with a terminal runs it.
	cfg.Interactive = true
	_, err = prepareArgs(t, cfg, "plan")
	assert.NilError(t, err)
	got = setups()
	assert.Check(t, cmp.Equal(got, 1))
	assert.Check(t, markerExists(cfg.Dir))
}

func TestPrepareSetupFailureStillRunsCommand(t *testing.T) {
	setups := setupLog(t)
	t.Setenv("FAKE_SETUP_EXIT", "3")
	srv := newServer(t)
	cfg := newConfig(t, srv)
	cfg.Interactive = true

	var sb strings.Builder
	path, err := factorybin.Prepare(context.Background(), cfg, []string{"plan"}, &sb)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(path, filepath.Join(cfg.Dir, "factory")))
	assert.Check(t, cmp.Contains(sb.String(), "factory setup failed"), "stderr: %s", sb.String())
	assert.Check(t, cmp.Contains(sb.String(), "run `factory setup` to try again"), "stderr: %s", sb.String())
	assert.Check(t, markerExists(cfg.Dir))
	got := setups()
	assert.Check(t, cmp.Equal(got, 1))

	_, err = prepareArgs(t, cfg, "plan")
	assert.NilError(t, err)
	got = setups()
	assert.Check(t, cmp.Equal(got, 1), "setup was retried")
}

func TestPrepareFirstCommandSetupIsNotRunTwice(t *testing.T) {
	setups := setupLog(t)
	srv := newServer(t)
	cfg := newConfig(t, srv)
	cfg.Interactive = true

	_, err := prepareArgs(t, cfg, "setup")
	assert.NilError(t, err)
	got := setups()
	assert.Check(t, cmp.Equal(got, 0), "chunk ran setup before the command that is setup")
	assert.Check(t, markerExists(cfg.Dir))
}

func TestPrepareBinaryOverrideNeverRunsSetup(t *testing.T) {
	setups := setupLog(t)
	cfg := factorybin.Config{Dir: t.TempDir(), Interactive: true}
	cfg.Binary = filepath.Join(t.TempDir(), "local-factory")
	fakefactory.WriteScript(t, cfg.Binary)

	_, err := prepareArgs(t, cfg, "plan")
	assert.NilError(t, err)
	got := setups()
	assert.Check(t, cmp.Equal(got, 0))
	assert.Check(t, !markerExists(cfg.Dir))
}

func TestPrepareSetupCancelledStillRecordsIt(t *testing.T) {
	started := filepath.Join(t.TempDir(), "setup-started")
	t.Setenv("FAKE_SETUP_STARTED", started)
	// A factory whose setup blocks, as when it waits at a prompt. exec makes
	// the cancel kill the sleep itself rather than orphan it.
	blocking := []byte("#!/bin/sh\nif [ \"$1\" = setup ]; then echo started > \"$FAKE_SETUP_STARTED\"; exec sleep 60; fi\n")
	srv := fakereleases.New(t, testVersion, "linux", "amd64", blocking)
	cfg := newConfig(t, srv)
	cfg.Interactive = true

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		// Cancel only once setup is running.
		for {
			if _, err := os.Stat(started); err == nil {
				cancel()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()

	var sb strings.Builder
	_, err := factorybin.Prepare(ctx, cfg, []string{"plan"}, &sb)
	assert.Check(t, errors.Is(err, context.Canceled), "err: %v", err)
	assert.Check(t, markerExists(cfg.Dir), "the next command would ask again")
	assert.Check(t, !strings.Contains(sb.String(), "factory setup failed"), "stderr: %s", sb.String())
}

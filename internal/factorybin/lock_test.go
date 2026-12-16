package factorybin_test

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/factorybin"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakefactory"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakereleases"
)

const helperLockDirEnv = "FACTORYBIN_TEST_HOLD_LOCK_DIR"

// TestHelperHoldLock is not a test: the tests below run it in a child process,
// which takes the lock, says so and waits to be killed.
func TestHelperHoldLock(t *testing.T) {
	dir := os.Getenv(helperLockDirEnv)
	if dir == "" {
		t.Skip("helper process")
	}
	fl := flock.New(filepath.Join(dir, "factory.lock"))
	if err := fl.Lock(); err != nil {
		t.Fatal(err)
	}
	_, _ = os.Stdout.WriteString("locked\n")
	time.Sleep(time.Minute)
}

// holdLockInChild starts a process that holds the lock on dir until killed.
func holdLockInChild(t *testing.T, dir string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldLock$")
	cmd.Env = append(os.Environ(), helperLockDirEnv+"="+dir)
	stdout, err := cmd.StdoutPipe()
	assert.NilError(t, err)
	err = cmd.Start()
	assert.NilError(t, err)
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(stdout).ReadString('\n')
	assert.NilError(t, err)
	assert.Equal(t, strings.TrimSpace(line), "locked")
	return cmd
}

type prepared struct {
	path   string
	stderr string
	err    error
}

// prepareConcurrently runs n Prepare calls at once against the same config.
func prepareConcurrently(t *testing.T, cfg factorybin.Config, n int) []prepared {
	t.Helper()
	results := make([]prepared, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i].path, results[i].stderr, results[i].err = prepare(t, cfg)
		}()
	}
	close(start)
	wg.Wait()
	return results
}

func TestPrepareConcurrentFirstUseDownloadsOnce(t *testing.T) {
	const n = 8

	t.Run("all succeed", func(t *testing.T) {
		srv := newServer(t)
		cfg := newConfig(t, srv)

		results := prepareConcurrently(t, cfg, n)
		setups := 0
		for _, r := range results {
			assert.NilError(t, r.err)
			assert.Check(t, cmp.Equal(r.path, filepath.Join(cfg.Dir, "factory")))
			if strings.Contains(r.stderr, "Setting up factory") {
				setups++
			}
		}
		assert.Check(t, cmp.Equal(setups, 1))
		assert.Check(t, cmp.DeepEqual(srv.Paths(), []string{
			"/release.txt",
			"/" + testVersion + "/checksums.txt",
			srv.BinaryPath(),
		}))
	})

	t.Run("first download fails", func(t *testing.T) {
		srv := newServer(t)
		srv.Fail503Once = true
		cfg := newConfig(t, srv)

		results := prepareConcurrently(t, cfg, n)
		failures := 0
		for _, r := range results {
			if r.err != nil {
				failures++
				assert.Check(t, cmp.ErrorContains(r.err, srv.URL+srv.BinaryPath()))
				assert.Check(t, cmp.ErrorContains(r.err, "503"))
				continue
			}
			// A waiter never gets a path to a file that is not there.
			info, err := os.Stat(r.path)
			assert.NilError(t, err)
			assert.Check(t, info.Mode().Perm()&0o111 != 0, "%s is not executable", r.path)
		}
		assert.Check(t, cmp.Equal(failures, 1))

		binaryRequests := 0
		for _, p := range srv.Paths() {
			if p == srv.BinaryPath() {
				binaryRequests++
			}
		}
		assert.Check(t, cmp.Equal(binaryRequests, 2), "the 503 and one success")
		_, ok := factorybin.Stored(cfg.Dir)
		assert.Check(t, ok)
	})
}

func TestPrepareLockReleasedWhenHolderDies(t *testing.T) {
	srv := newServer(t)
	cfg := newConfig(t, srv)
	holder := holdLockInChild(t, cfg.Dir)
	err := holder.Process.Signal(syscall.SIGKILL)
	assert.NilError(t, err)
	_ = holder.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	path, err := factorybin.Prepare(ctx, cfg, nil, &strings.Builder{})
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(path, filepath.Join(cfg.Dir, "factory")))
	got, err := os.ReadFile(path)
	assert.NilError(t, err)
	assert.Check(t, cmp.DeepEqual(got, fakefactory.Script()))
}

func TestPrepareWaitHonoursContext(t *testing.T) {
	srv := fakereleases.New(t, testVersion, "linux", "amd64", fakefactory.Script())
	cfg := newConfig(t, srv)
	holdLockInChild(t, cfg.Dir)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := factorybin.Prepare(ctx, cfg, nil, &strings.Builder{})
	assert.Check(t, errors.Is(err, context.DeadlineExceeded), "err: %v", err)
	assert.Check(t, cmp.Equal(len(srv.Paths()), 0))
	assertNothingInstalled(t, cfg.Dir)
}

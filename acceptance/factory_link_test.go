package acceptance

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/chunk-cli/internal/testing/env"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakefactory"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakereleases"
	"github.com/CircleCI-Public/chunk-cli/internal/upgrade"
)

// seedStoredFactory stores the fake factory where chunk keeps the one it
// manages, with its version and setup marker, and returns its path.
func seedStoredFactory(t *testing.T, env *testenv.TestEnv) string {
	t.Helper()
	bin := filepath.Join(env.HomeDir, ".local", "share", "chunk", "bin")
	err := os.MkdirAll(bin, 0o755)
	assert.NilError(t, err)
	path := filepath.Join(bin, "factory")
	fakefactory.WriteScript(t, path)
	err = os.WriteFile(filepath.Join(bin, "factory.version"), []byte("1.0.1-test"), 0o644)
	assert.NilError(t, err)
	err = os.WriteFile(filepath.Join(bin, "factory.setup"), nil, 0o644)
	assert.NilError(t, err)
	// Today's check is done, so a test does not reach for the real release
	// bucket unless it asks for a due check (seedDueCheck).
	err = upgrade.RecordFactoryCheck(stateDir(env), "1.0.1-test", time.Now())
	assert.NilError(t, err)
	return path
}

// stateDir is where chunk keeps its update-check cache for this environment.
func stateDir(env *testenv.TestEnv) string {
	return filepath.Join(env.HomeDir, ".local", "state", "chunk")
}

// seedDueCheck makes factory's daily check due.
func seedDueCheck(t *testing.T, env *testenv.TestEnv) {
	t.Helper()
	err := upgrade.RecordFactoryCheck(stateDir(env), "1.0.1-test", time.Now().Add(-25*time.Hour))
	assert.NilError(t, err)
}

func countRequests(srv *fakereleases.Server, path string) int {
	n := 0
	for _, p := range srv.Paths() {
		if p == path {
			n++
		}
	}
	return n
}

func TestFactoryLinkPassesArgsStdioAndExitCode(t *testing.T) {
	env := testenv.NewTestEnv(t)
	seedStoredFactory(t, env)

	t.Run("arguments are passed unparsed and in order", func(t *testing.T) {
		res := binary.RunAs(t, "factory", []string{"args", "--help", "-h", "help", "validate:x", "--json"}, env, env.HomeDir, nil)
		assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
		assert.Check(t, cmp.Equal(res.Stdout, "arg:--help\narg:-h\narg:help\narg:validate:x\narg:--json\n"))
	})

	t.Run("stdin reaches factory", func(t *testing.T) {
		res := binary.RunAs(t, "factory", []string{"cat"}, env, env.HomeDir, []byte("hello"))
		assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
		assert.Check(t, cmp.Equal(res.Stdout, "hello"))
	})

	t.Run("stderr stays stderr", func(t *testing.T) {
		res := binary.RunAs(t, "factory", []string{"err"}, env, env.HomeDir, nil)
		assert.Check(t, cmp.Equal(res.ExitCode, 0))
		assert.Check(t, cmp.Equal(res.Stdout, ""))
		assert.Check(t, cmp.Equal(res.Stderr, "to-stderr\n"))
	})

	t.Run("exit code is factory's", func(t *testing.T) {
		res := binary.RunAs(t, "factory", []string{"exit", "7"}, env, env.HomeDir, nil)
		assert.Check(t, cmp.Equal(res.ExitCode, 7))
	})

	t.Run("no arguments shows factory's help, not chunk's", func(t *testing.T) {
		res := binary.RunAs(t, "factory", nil, env, env.HomeDir, nil)
		assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
		assert.Check(t, cmp.Equal(res.Stdout, "fake factory \n"))
	})
}

func TestFactoryLinkRunAsChunkIsChunk(t *testing.T) {
	env := testenv.NewTestEnv(t)
	seedStoredFactory(t, env)

	want := binary.RunCLI(t, []string{"--version"}, env, env.HomeDir)
	assert.Check(t, cmp.Equal(want.ExitCode, 0), "stderr: %s", want.Stderr)
	assert.Check(t, cmp.Contains(want.Stdout, "chunk"), "stdout: %s", want.Stdout)

	for _, name := range []string{"chunk", "my-chunk"} {
		res := binary.RunAs(t, name, []string{"--version"}, env, env.HomeDir, nil)
		assert.Check(t, cmp.Equal(res.ExitCode, 0), "%s: stderr: %s", name, res.Stderr)
		assert.Check(t, cmp.Equal(res.Stdout, want.Stdout), name)
	}

	res := binary.RunCLI(t, []string{"factory", "plan", "--help"}, env, env.HomeDir)
	assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
	assert.Check(t, cmp.Contains(res.Stdout, "chunk factory plan"), "stdout: %s", res.Stdout)
	assert.Check(t, !strings.Contains(res.Stdout, "fake factory"), "stdout: %s", res.Stdout)
}

func TestFactoryLinkBinaryOverride(t *testing.T) {
	env := testenv.NewTestEnv(t)
	seedStoredFactory(t, env)
	dir := t.TempDir()

	t.Run("runs that file and ignores the stored one", func(t *testing.T) {
		local := filepath.Join(dir, "local-factory")
		err := os.WriteFile(local, []byte("#!/bin/sh\necho local build \"$@\"\n"), 0o755)
		assert.NilError(t, err)
		err = os.Chmod(local, 0o755)
		assert.NilError(t, err)
		env.Extra["CHUNK_FACTORY_BINARY"] = local
		t.Cleanup(func() { delete(env.Extra, "CHUNK_FACTORY_BINARY") })

		res := binary.RunAs(t, "factory", []string{"a", "--b"}, env, env.HomeDir, nil)
		assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
		assert.Check(t, cmp.Equal(res.Stdout, "local build a --b\n"))
	})

	failing := map[string]func(t *testing.T) string{
		"a path that does not exist": func(t *testing.T) string {
			return filepath.Join(dir, "missing")
		},
		"a file that is not executable": func(t *testing.T) string {
			p := filepath.Join(dir, "not-executable")
			err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o644)
			assert.NilError(t, err)
			err = os.Chmod(p, 0o644)
			assert.NilError(t, err)
			return p
		},
		"the link itself": func(t *testing.T) string {
			p := filepath.Join(dir, "factory")
			err := os.Symlink(binary.Path(), p)
			assert.NilError(t, err)
			return p
		},
	}
	for name, setup := range failing {
		t.Run(name, func(t *testing.T) {
			env.Extra["CHUNK_FACTORY_BINARY"] = setup(t)
			t.Cleanup(func() { delete(env.Extra, "CHUNK_FACTORY_BINARY") })

			res := binary.RunAs(t, "factory", []string{"args"}, env, env.HomeDir, nil)
			assert.Check(t, res.ExitCode != 0)
			assert.Check(t, cmp.Contains(res.Stderr, "CHUNK_FACTORY_BINARY"), "stderr: %s", res.Stderr)
			assert.Check(t, cmp.Equal(res.Stdout, ""))
		})
	}
}

func TestFactoryLinkDoesNotInheritIgnoredSIGPIPE(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc, which only linux has")
	}
	env := testenv.NewTestEnv(t)
	seedStoredFactory(t, env)

	res := binary.RunAs(t, "factory", []string{"sigign"}, env, env.HomeDir, nil)
	assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)

	mask, err := strconv.ParseUint(strings.TrimSpace(res.Stdout), 16, 64)
	assert.NilError(t, err, "stdout: %s", res.Stdout)
	const sigpipe = 0x1000 // bit for signal 13
	assert.Check(t, cmp.Equal(mask&sigpipe, uint64(0)), "SigIgn %x has SIGPIPE set", mask)
}

func TestFactoryLinkFirstUseDownloads(t *testing.T) {
	newEnv := func(t *testing.T, srv *fakereleases.Server) (*testenv.TestEnv, string) {
		t.Helper()
		env := testenv.NewTestEnv(t)
		log := filepath.Join(t.TempDir(), "setup.log")
		env.Extra["CHUNK_FACTORY_RELEASES_URL"] = srv.URL
		env.Extra["FAKE_FACTORY_LOG"] = log
		return env, log
	}
	newServer := func(t *testing.T) *fakereleases.Server {
		t.Helper()
		return fakereleases.New(t, "1.0.1-test", runtime.GOOS, runtime.GOARCH, fakefactory.Script())
	}
	storedBin := func(env *testenv.TestEnv) string {
		return filepath.Join(env.HomeDir, ".local", "share", "chunk", "bin")
	}

	t.Run("downloads, stores and runs the command", func(t *testing.T) {
		srv := newServer(t)
		env, _ := newEnv(t, srv)

		res := binary.RunAs(t, "factory", []string{"args", "a b"}, env, env.HomeDir, nil)
		assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
		assert.Check(t, cmp.Equal(res.Stdout, "arg:a b\n"))
		assert.Check(t, cmp.Contains(res.Stderr, "Setting up factory"), "stderr: %s", res.Stderr)
		assert.Check(t, !strings.Contains(strings.ToLower(res.Stderr), "download"), "stderr: %s", res.Stderr)

		version, err := os.ReadFile(filepath.Join(storedBin(env), "factory.version"))
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(string(version), "1.0.1-test"))

		// The second command runs the stored factory without a word from chunk.
		res = binary.RunAs(t, "factory", []string{"args", "again"}, env, env.HomeDir, nil)
		assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
		assert.Check(t, cmp.Equal(res.Stdout, "arg:again\n"))
		assert.Check(t, cmp.Equal(res.Stderr, ""))
	})

	failures := map[string]func(srv *fakereleases.Server){
		"a checksum that does not match": func(srv *fakereleases.Server) {
			// The request comes from another process, so change the knob under the server's lock.
			srv.Configure(func(s *fakereleases.Server) { s.Corrupt = true })
		},
		"a connection that is refused": func(srv *fakereleases.Server) { srv.Close() },
	}
	for name, fail := range failures {
		t.Run(name, func(t *testing.T) {
			srv := newServer(t)
			env, log := newEnv(t, srv)
			fail(srv)

			res := binary.RunAs(t, "factory", []string{"args", "a b"}, env, env.HomeDir, nil)
			assert.Check(t, res.ExitCode != 0)
			assert.Check(t, cmp.Contains(res.Stderr, srv.URL), "stderr: %s", res.Stderr)
			assert.Check(t, !strings.Contains(res.Stdout, "arg:"), "the command ran: %s", res.Stdout)
			_, err := os.Stat(log)
			assert.Check(t, os.IsNotExist(err), "the fake factory ran")
			_, err = os.Stat(filepath.Join(storedBin(env), "factory"))
			assert.Check(t, os.IsNotExist(err), "factory was installed")
			tmp, err := filepath.Glob(filepath.Join(storedBin(env), "factory-*.tmp"))
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(len(tmp), 0))
		})
	}
}

func TestFactoryLinkNoNetworkWhenStored(t *testing.T) {
	env := testenv.NewTestEnv(t)
	seedStoredFactory(t, env)
	srv := fakereleases.New(t, "1.0.2-test", runtime.GOOS, runtime.GOARCH, fakefactory.Script())
	env.Extra["CHUNK_FACTORY_RELEASES_URL"] = srv.URL
	srv.Close()

	res := binary.RunAs(t, "factory", []string{"args", "x"}, env, env.HomeDir, nil)
	assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
	assert.Check(t, cmp.Equal(res.Stdout, "arg:x\n"))
	assert.Check(t, cmp.Equal(res.Stderr, ""))
}

func TestFactoryLinkConcurrentFirstUse(t *testing.T) {
	srv := fakereleases.New(t, "1.0.1-test", runtime.GOOS, runtime.GOARCH, fakefactory.Script())
	env := testenv.NewTestEnv(t)
	env.Extra["CHUNK_FACTORY_RELEASES_URL"] = srv.URL

	const n = 3
	results := make([]binary.CLIResult, n)
	var g errgroup.Group
	for i := range results {
		g.Go(func() error {
			results[i] = binary.RunAs(t, "factory", []string{"args", "x"}, env, env.HomeDir, nil)
			return nil
		})
	}
	err := g.Wait()
	assert.NilError(t, err)

	for _, res := range results {
		assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
		assert.Check(t, cmp.Equal(res.Stdout, "arg:x\n"))
	}
	binaryRequests := 0
	for _, p := range srv.Paths() {
		if p == srv.BinaryPath() {
			binaryRequests++
		}
	}
	assert.Check(t, cmp.Equal(binaryRequests, 1))
}

func TestFactoryLinkSkipsSetupWithoutTerminal(t *testing.T) {
	srv := fakereleases.New(t, "1.0.1-test", runtime.GOOS, runtime.GOARCH, fakefactory.Script())
	env := testenv.NewTestEnv(t)
	log := filepath.Join(t.TempDir(), "setup.log")
	env.Extra["CHUNK_FACTORY_RELEASES_URL"] = srv.URL
	env.Extra["FAKE_FACTORY_LOG"] = log

	res := binary.RunAs(t, "factory", []string{"args", "x"}, env, env.HomeDir, nil)
	assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
	assert.Check(t, cmp.Equal(res.Stdout, "arg:x\n"))

	_, err := os.Stat(log)
	assert.Check(t, os.IsNotExist(err), "setup ran")
	_, err = os.Stat(filepath.Join(env.HomeDir, ".local", "share", "chunk", "bin", "factory.setup"))
	assert.Check(t, os.IsNotExist(err), "the setup marker was written")
}

func TestFactoryLinkDailyCheckUpdates(t *testing.T) {
	env := testenv.NewTestEnv(t)
	seedStoredFactory(t, env)
	seedDueCheck(t, env)
	srv := fakereleases.New(t, "1.0.2-test", runtime.GOOS, runtime.GOARCH, fakefactory.Script())
	env.Extra["CHUNK_FACTORY_RELEASES_URL"] = srv.URL

	res := binary.RunAs(t, "factory", []string{"args", "x"}, env, env.HomeDir, nil)
	assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
	assert.Check(t, cmp.Equal(res.Stdout, "arg:x\n"))
	assert.Check(t, cmp.Contains(res.Stderr,
		"factory 1.0.2-test is ready; if the daemon is running, restart it: factory daemon restart"), "stderr: %s", res.Stderr)
	assert.Check(t, !strings.Contains(strings.ToLower(res.Stderr), "download"), "stderr: %s", res.Stderr)

	version, err := os.ReadFile(filepath.Join(env.HomeDir, ".local", "share", "chunk", "bin", "factory.version"))
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(string(version), "1.0.2-test"))
}

func TestFactoryLinkDailyCheckNotDue(t *testing.T) {
	srv := fakereleases.New(t, "1.0.1-test", runtime.GOOS, runtime.GOARCH, fakefactory.Script())
	env := testenv.NewTestEnv(t)
	env.Extra["CHUNK_FACTORY_RELEASES_URL"] = srv.URL

	for range 2 {
		res := binary.RunAs(t, "factory", []string{"args", "x"}, env, env.HomeDir, nil)
		assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
	}
	// The first download counted as the day's check.
	assert.Check(t, cmp.Equal(countRequests(srv, "/release.txt"), 1))
}

func TestFactoryLinkDailyCheckOffline(t *testing.T) {
	env := testenv.NewTestEnv(t)
	seedStoredFactory(t, env)
	seedDueCheck(t, env)
	srv := fakereleases.New(t, "1.0.2-test", runtime.GOOS, runtime.GOARCH, fakefactory.Script())
	env.Extra["CHUNK_FACTORY_RELEASES_URL"] = srv.URL
	srv.Close()

	res := binary.RunAs(t, "factory", []string{"args", "x"}, env, env.HomeDir, nil)
	assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
	assert.Check(t, cmp.Equal(res.Stdout, "arg:x\n"))
	assert.Check(t, cmp.Equal(res.Stderr, ""))
}

func TestFactoryLinkDailyCheckOffInCI(t *testing.T) {
	env := testenv.NewTestEnv(t)
	seedStoredFactory(t, env)
	seedDueCheck(t, env)
	srv := fakereleases.New(t, "1.0.2-test", runtime.GOOS, runtime.GOARCH, fakefactory.Script())
	env.Extra["CHUNK_FACTORY_RELEASES_URL"] = srv.URL
	env.Extra["CI"] = "true"

	res := binary.RunAs(t, "factory", []string{"args", "x"}, env, env.HomeDir, nil)
	assert.Check(t, cmp.Equal(res.ExitCode, 0), "stderr: %s", res.Stderr)
	assert.Check(t, cmp.Equal(len(srv.Paths()), 0))
}

package acceptance

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sync/errgroup"
	"gotest.tools/v3/assert"

	"github.com/CircleCI-Public/chunk-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/chunk-cli/internal/testing/env"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakefactory"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakereleases"
)

// seedStoredFactory stores the fake factory where chunk keeps the one it
// manages, with its version and setup marker, and returns its path.
func seedStoredFactory(t *testing.T, env *testenv.TestEnv) string {
	t.Helper()
	bin := filepath.Join(env.HomeDir, ".local", "share", "chunk", "bin")
	assert.NilError(t, os.MkdirAll(bin, 0o755))
	path := filepath.Join(bin, "factory")
	fakefactory.WriteScript(t, path)
	assert.NilError(t, os.WriteFile(filepath.Join(bin, "factory.version"), []byte("1.0.1-test"), 0o644))
	assert.NilError(t, os.WriteFile(filepath.Join(bin, "factory.setup"), nil, 0o644))
	return path
}

func TestFactoryLinkPassesArgsStdioAndExitCode(t *testing.T) {
	env := testenv.NewTestEnv(t)
	seedStoredFactory(t, env)

	t.Run("arguments are passed unparsed and in order", func(t *testing.T) {
		res := binary.RunAs(t, "factory", []string{"args", "--help", "-h", "help", "validate:x", "--json"}, env, env.HomeDir, nil)
		assert.Equal(t, res.ExitCode, 0, "stderr: %s", res.Stderr)
		assert.Equal(t, res.Stdout, "arg:--help\narg:-h\narg:help\narg:validate:x\narg:--json\n")
	})

	t.Run("stdin reaches factory", func(t *testing.T) {
		res := binary.RunAs(t, "factory", []string{"cat"}, env, env.HomeDir, []byte("hello"))
		assert.Equal(t, res.ExitCode, 0, "stderr: %s", res.Stderr)
		assert.Equal(t, res.Stdout, "hello")
	})

	t.Run("stderr stays stderr", func(t *testing.T) {
		res := binary.RunAs(t, "factory", []string{"err"}, env, env.HomeDir, nil)
		assert.Equal(t, res.ExitCode, 0)
		assert.Equal(t, res.Stdout, "")
		assert.Equal(t, res.Stderr, "to-stderr\n")
	})

	t.Run("exit code is factory's", func(t *testing.T) {
		res := binary.RunAs(t, "factory", []string{"exit", "7"}, env, env.HomeDir, nil)
		assert.Equal(t, res.ExitCode, 7)
	})

	t.Run("no arguments shows factory's help, not chunk's", func(t *testing.T) {
		res := binary.RunAs(t, "factory", nil, env, env.HomeDir, nil)
		assert.Equal(t, res.ExitCode, 0, "stderr: %s", res.Stderr)
		assert.Equal(t, res.Stdout, "fake factory \n")
	})
}

func TestFactoryLinkRunAsChunkIsChunk(t *testing.T) {
	env := testenv.NewTestEnv(t)
	seedStoredFactory(t, env)

	want := binary.RunCLI(t, []string{"--version"}, env, env.HomeDir)
	assert.Equal(t, want.ExitCode, 0, "stderr: %s", want.Stderr)
	assert.Assert(t, strings.Contains(want.Stdout, "chunk"), "stdout: %s", want.Stdout)

	for _, name := range []string{"chunk", "my-chunk"} {
		res := binary.RunAs(t, name, []string{"--version"}, env, env.HomeDir, nil)
		assert.Equal(t, res.ExitCode, 0, "%s: stderr: %s", name, res.Stderr)
		assert.Equal(t, res.Stdout, want.Stdout, name)
	}

	res := binary.RunCLI(t, []string{"factory", "plan", "--help"}, env, env.HomeDir)
	assert.Equal(t, res.ExitCode, 0, "stderr: %s", res.Stderr)
	assert.Assert(t, strings.Contains(res.Stdout, "chunk factory plan"), "stdout: %s", res.Stdout)
	assert.Assert(t, !strings.Contains(res.Stdout, "fake factory"), "stdout: %s", res.Stdout)
}

func TestFactoryLinkBinaryOverride(t *testing.T) {
	env := testenv.NewTestEnv(t)
	seedStoredFactory(t, env)
	dir := t.TempDir()

	t.Run("runs that file and ignores the stored one", func(t *testing.T) {
		local := filepath.Join(dir, "local-factory")
		assert.NilError(t, os.WriteFile(local, []byte("#!/bin/sh\necho local build \"$@\"\n"), 0o755))
		assert.NilError(t, os.Chmod(local, 0o755))
		env.Extra["CHUNK_FACTORY_BINARY"] = local
		t.Cleanup(func() { delete(env.Extra, "CHUNK_FACTORY_BINARY") })

		res := binary.RunAs(t, "factory", []string{"a", "--b"}, env, env.HomeDir, nil)
		assert.Equal(t, res.ExitCode, 0, "stderr: %s", res.Stderr)
		assert.Equal(t, res.Stdout, "local build a --b\n")
	})

	failing := map[string]func(t *testing.T) string{
		"a path that does not exist": func(t *testing.T) string {
			return filepath.Join(dir, "missing")
		},
		"a file that is not executable": func(t *testing.T) string {
			p := filepath.Join(dir, "not-executable")
			assert.NilError(t, os.WriteFile(p, []byte("#!/bin/sh\n"), 0o644))
			assert.NilError(t, os.Chmod(p, 0o644))
			return p
		},
		"the link itself": func(t *testing.T) string {
			p := filepath.Join(dir, "factory")
			assert.NilError(t, os.Symlink(binary.Path(), p))
			return p
		},
	}
	for name, setup := range failing {
		t.Run(name, func(t *testing.T) {
			env.Extra["CHUNK_FACTORY_BINARY"] = setup(t)
			t.Cleanup(func() { delete(env.Extra, "CHUNK_FACTORY_BINARY") })

			res := binary.RunAs(t, "factory", []string{"args"}, env, env.HomeDir, nil)
			assert.Assert(t, res.ExitCode != 0)
			assert.Assert(t, strings.Contains(res.Stderr, "CHUNK_FACTORY_BINARY"), "stderr: %s", res.Stderr)
			assert.Equal(t, res.Stdout, "")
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
	assert.Equal(t, res.ExitCode, 0, "stderr: %s", res.Stderr)

	mask, err := strconv.ParseUint(strings.TrimSpace(res.Stdout), 16, 64)
	assert.NilError(t, err, "stdout: %s", res.Stdout)
	const sigpipe = 0x1000 // bit for signal 13
	assert.Equal(t, mask&sigpipe, uint64(0), "SigIgn %x has SIGPIPE set", mask)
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
		assert.Equal(t, res.ExitCode, 0, "stderr: %s", res.Stderr)
		assert.Equal(t, res.Stdout, "arg:a b\n")
		assert.Assert(t, strings.Contains(res.Stderr, "Setting up factory"), "stderr: %s", res.Stderr)
		assert.Assert(t, !strings.Contains(strings.ToLower(res.Stderr), "download"), "stderr: %s", res.Stderr)

		version, err := os.ReadFile(filepath.Join(storedBin(env), "factory.version"))
		assert.NilError(t, err)
		assert.Equal(t, string(version), "1.0.1-test")

		// The second command runs the stored factory without a word from chunk.
		res = binary.RunAs(t, "factory", []string{"args", "again"}, env, env.HomeDir, nil)
		assert.Equal(t, res.ExitCode, 0, "stderr: %s", res.Stderr)
		assert.Equal(t, res.Stdout, "arg:again\n")
		assert.Equal(t, res.Stderr, "")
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
			assert.Assert(t, res.ExitCode != 0)
			assert.Assert(t, strings.Contains(res.Stderr, srv.URL), "stderr: %s", res.Stderr)
			assert.Assert(t, !strings.Contains(res.Stdout, "arg:"), "the command ran: %s", res.Stdout)
			_, err := os.Stat(log)
			assert.Assert(t, os.IsNotExist(err), "the fake factory ran")
			_, err = os.Stat(filepath.Join(storedBin(env), "factory"))
			assert.Assert(t, os.IsNotExist(err), "factory was installed")
			tmp, err := filepath.Glob(filepath.Join(storedBin(env), "factory-*.tmp"))
			assert.NilError(t, err)
			assert.Equal(t, len(tmp), 0)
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
	assert.Equal(t, res.ExitCode, 0, "stderr: %s", res.Stderr)
	assert.Equal(t, res.Stdout, "arg:x\n")
	assert.Equal(t, res.Stderr, "")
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
	assert.NilError(t, g.Wait())

	for _, res := range results {
		assert.Equal(t, res.ExitCode, 0, "stderr: %s", res.Stderr)
		assert.Equal(t, res.Stdout, "arg:x\n")
	}
	binaryRequests := 0
	for _, p := range srv.Paths() {
		if p == srv.BinaryPath() {
			binaryRequests++
		}
	}
	assert.Equal(t, binaryRequests, 1)
}

func TestFactoryLinkSkipsSetupWithoutTerminal(t *testing.T) {
	srv := fakereleases.New(t, "1.0.1-test", runtime.GOOS, runtime.GOARCH, fakefactory.Script())
	env := testenv.NewTestEnv(t)
	log := filepath.Join(t.TempDir(), "setup.log")
	env.Extra["CHUNK_FACTORY_RELEASES_URL"] = srv.URL
	env.Extra["FAKE_FACTORY_LOG"] = log

	res := binary.RunAs(t, "factory", []string{"args", "x"}, env, env.HomeDir, nil)
	assert.Equal(t, res.ExitCode, 0, "stderr: %s", res.Stderr)
	assert.Equal(t, res.Stdout, "arg:x\n")

	_, err := os.Stat(log)
	assert.Assert(t, os.IsNotExist(err), "setup ran")
	_, err = os.Stat(filepath.Join(env.HomeDir, ".local", "share", "chunk", "bin", "factory.setup"))
	assert.Assert(t, os.IsNotExist(err), "the setup marker was written")
}

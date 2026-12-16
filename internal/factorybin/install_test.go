package factorybin_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/factorybin"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakefactory"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakereleases"
)

const testVersion = "1.0.1-test"

func newServer(t *testing.T) *fakereleases.Server {
	t.Helper()
	return fakereleases.New(t, testVersion, "linux", "amd64", fakefactory.Script())
}

func newConfig(t *testing.T, srv *fakereleases.Server) factorybin.Config {
	t.Helper()
	return factorybin.Config{
		ReleasesURL: srv.URL,
		Dir:         t.TempDir(),
		OS:          "linux",
		Arch:        "amd64",
	}
}

func prepare(t *testing.T, cfg factorybin.Config) (path, stderr string, err error) {
	t.Helper()
	var buf bytes.Buffer
	path, err = factorybin.Prepare(context.Background(), cfg, []string{"plan"}, &buf)
	return path, buf.String(), err
}

// assertNothingInstalled checks that nothing is stored and no temp file is left.
func assertNothingInstalled(t *testing.T, dir string) {
	t.Helper()
	_, ok := factorybin.Stored(dir)
	assert.Check(t, !ok, "factory is stored")
	for _, name := range []string{"factory", "factory.version"} {
		_, err := os.Stat(filepath.Join(dir, name))
		assert.Check(t, os.IsNotExist(err), "%s exists", name)
	}
	tmp, err := filepath.Glob(filepath.Join(dir, "factory-*.tmp"))
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(len(tmp), 0), "temp files left: %v", tmp)
}

func TestPrepareDownloadsAndStoresOnFirstUse(t *testing.T) {
	srv := newServer(t)
	cfg := newConfig(t, srv)

	path, stderr, err := prepare(t, cfg)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(path, filepath.Join(cfg.Dir, "factory")))
	assert.Check(t, cmp.Equal(stderr, "Setting up factory 1.0.1-test ...\n"))

	info, err := os.Stat(path)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(info.Mode().Perm(), os.FileMode(0o755)))
	got, err := os.ReadFile(path)
	assert.NilError(t, err)
	assert.Check(t, cmp.DeepEqual(got, fakefactory.Script()))
	version, err := os.ReadFile(filepath.Join(cfg.Dir, "factory.version"))
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(string(version), testVersion))

	requests := len(srv.Paths())
	assert.Check(t, requests > 0)
	path, stderr, err = prepare(t, cfg)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(path, filepath.Join(cfg.Dir, "factory")))
	assert.Check(t, cmp.Equal(stderr, ""))
	assert.Check(t, cmp.Equal(len(srv.Paths()), requests), "a stored factory makes no request")
}

func TestPrepareHashesTheDecodedBinary(t *testing.T) {
	srv := newServer(t)
	cfg := newConfig(t, srv)

	// The server always answers with Content-Encoding: gzip, and checksums.txt
	// lists the hash of the decoded bytes.
	path, _, err := prepare(t, cfg)
	assert.NilError(t, err)
	got, err := os.ReadFile(path)
	assert.NilError(t, err)
	assert.Check(t, cmp.DeepEqual(got, fakefactory.Script()))
}

func TestPrepareChecksumMismatch(t *testing.T) {
	srv := newServer(t)
	srv.Corrupt = true
	cfg := newConfig(t, srv)

	_, _, err := prepare(t, cfg)
	assert.Check(t, cmp.ErrorContains(err, srv.URL+srv.BinaryPath()))
	assert.Check(t, cmp.ErrorContains(err, srv.Sum()))
	assert.Check(t, cmp.ErrorContains(err, "checksum"))
	assertNothingInstalled(t, cfg.Dir)
}

func TestInstallChecksumMismatchLeavesStoredFactory(t *testing.T) {
	srv := newServer(t)
	cfg := newConfig(t, srv)
	err := factorybin.Install(context.Background(), cfg, testVersion)
	assert.NilError(t, err)

	srv.SetVersion("2.0.0")
	srv.Corrupt = true
	err = factorybin.Install(context.Background(), cfg, "2.0.0")
	assert.Check(t, cmp.ErrorContains(err, srv.URL+"/2.0.0/linux/amd64/factory"))

	version, ok := factorybin.Stored(cfg.Dir)
	assert.Check(t, ok)
	assert.Check(t, cmp.Equal(version, testVersion))
	got, err := os.ReadFile(filepath.Join(cfg.Dir, "factory"))
	assert.NilError(t, err)
	assert.Check(t, cmp.DeepEqual(got, fakefactory.Script()))
	tmp, err := filepath.Glob(filepath.Join(cfg.Dir, "factory-*.tmp"))
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(len(tmp), 0))
}

func TestPrepareNon200(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
	}{
		{
			name: "release.txt",
			path: "/release.txt",
		},
		{
			name: "checksums.txt",
			path: "/" + testVersion + "/checksums.txt",
		},
		{
			name: "binary",
			path: "/" + testVersion + "/linux/amd64/factory",
		},
	} {
		for _, code := range []int{404, 503} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, code), func(t *testing.T) {
				srv := newServer(t)
				srv.Status[tc.path] = code
				cfg := newConfig(t, srv)

				_, _, err := prepare(t, cfg)
				assert.Check(t, cmp.ErrorContains(err, srv.URL+tc.path))
				assert.Check(t, cmp.ErrorContains(err, statusText(code)))
				assertNothingInstalled(t, cfg.Dir)
			})
		}
	}
}

func statusText(code int) string {
	switch code {
	case 404:
		return "404 Not Found"
	default:
		return "503 Service Unavailable"
	}
}

func TestPrepareMalformedReleaseTxt(t *testing.T) {
	for name, body := range map[string]string{
		"empty":           "\n",
		"whitespace only": "  \t\n",
		"path in it":      "v1/../x\n",
		"space in it":     "1.0 beta\n",
		"several lines":   "1.0.1\n1.0.2\n",
	} {
		t.Run(name, func(t *testing.T) {
			srv := newServer(t)
			srv.ReleaseTxt = body
			cfg := newConfig(t, srv)

			_, _, err := prepare(t, cfg)
			assert.Check(t, cmp.ErrorContains(err, srv.URL+"/release.txt"))
			assert.Check(t, cmp.DeepEqual(srv.Paths(), []string{"/release.txt"}))
			assertNothingInstalled(t, cfg.Dir)
		})
	}
}

func TestPrepareConnectionRefused(t *testing.T) {
	srv := newServer(t)
	cfg := newConfig(t, srv)
	srv.Close()

	_, stderr, err := prepare(t, cfg)
	assert.Check(t, cmp.ErrorContains(err, srv.URL+"/release.txt"))
	assert.Check(t, cmp.Equal(stderr, ""))
	assertNothingInstalled(t, cfg.Dir)
}

func TestPrepareChecksumsHasNoLineForPlatform(t *testing.T) {
	srv := newServer(t)
	srv.Checksums = srv.Sum() + " *darwin/arm64/factory\n"
	cfg := newConfig(t, srv)

	_, _, err := prepare(t, cfg)
	assert.Check(t, cmp.ErrorContains(err, "linux/amd64"))
	assert.Check(t, cmp.ErrorContains(err, srv.URL+"/"+testVersion+"/checksums.txt"))
	assertNothingInstalled(t, cfg.Dir)
}

func TestPrepareUnsupportedPlatform(t *testing.T) {
	for _, p := range []struct {
		os   string
		arch string
	}{
		{
			os:   "windows",
			arch: "amd64",
		},
		{
			os:   "linux",
			arch: "386",
		},
		{
			os:   "freebsd",
			arch: "arm64",
		},
	} {
		t.Run(p.os+"/"+p.arch, func(t *testing.T) {
			srv := newServer(t)
			cfg := newConfig(t, srv)
			cfg.OS, cfg.Arch = p.os, p.arch

			_, _, err := prepare(t, cfg)
			assert.Check(t, cmp.ErrorContains(err, "factory is not available for "+p.os+"/"+p.arch))
			assert.Check(t, cmp.Equal(len(srv.Paths()), 0))
			assertNothingInstalled(t, cfg.Dir)
		})
	}
}

func TestPrepareDownloadTimeout(t *testing.T) {
	srv := newServer(t)
	srv.HangPath = srv.BinaryPath()
	cfg := newConfig(t, srv)
	cfg.Timeout = 200 * time.Millisecond

	_, _, err := prepare(t, cfg)
	assert.Check(t, cmp.ErrorContains(err, srv.URL+srv.HangPath))
	assert.Check(t, cmp.ErrorContains(err, "200ms"))
	assertNothingInstalled(t, cfg.Dir)
}

func TestPrepareInconsistentStateDownloadsAgain(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, dir string){
		"a version and no binary": func(t *testing.T, dir string) {
			err := os.WriteFile(filepath.Join(dir, "factory.version"), []byte("0.9.0"), 0o644)
			assert.NilError(t, err)
		},
		"a binary and no version": func(t *testing.T, dir string) {
			fakefactory.WriteScript(t, filepath.Join(dir, "factory"))
		},
		"a binary that is not executable": func(t *testing.T, dir string) {
			p := filepath.Join(dir, "factory")
			err := os.WriteFile(p, []byte("old"), 0o644)
			assert.NilError(t, err)
			err = os.Chmod(p, 0o644)
			assert.NilError(t, err)
			err = os.WriteFile(filepath.Join(dir, "factory.version"), []byte("0.9.0"), 0o644)
			assert.NilError(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newServer(t)
			cfg := newConfig(t, srv)
			setup(t, cfg.Dir)

			path, stderr, err := prepare(t, cfg)
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(stderr, "Setting up factory 1.0.1-test ...\n"))
			version, ok := factorybin.Stored(cfg.Dir)
			assert.Check(t, ok)
			assert.Check(t, cmp.Equal(version, testVersion))
			got, err := os.ReadFile(path)
			assert.NilError(t, err)
			assert.Check(t, cmp.DeepEqual(got, fakefactory.Script()))
		})
	}
}

func TestPrepareUnwritableDir(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	err := os.WriteFile(file, nil, 0o644)
	assert.NilError(t, err)

	for name, tc := range map[string]struct {
		dir  string
		want string
	}{
		"under a regular file": {
			dir:  filepath.Join(file, "bin"),
			want: filepath.Join(file, "bin"),
		},
		"unresolved": {
			dir:  "",
			want: "cannot resolve the directory factory is stored in",
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := newServer(t)
			cfg := newConfig(t, srv)
			cfg.Dir = tc.dir

			path, stderr, err := prepare(t, cfg)
			assert.Check(t, cmp.ErrorContains(err, tc.want))
			assert.Check(t, cmp.Equal(path, ""))
			assert.Check(t, cmp.Equal(stderr, ""))
			assert.Check(t, cmp.Equal(len(srv.Paths()), 0))
		})
	}

	t.Run("an empty Dir is checked before the platform", func(t *testing.T) {
		srv := newServer(t)
		cfg := newConfig(t, srv)
		cfg.Dir, cfg.OS = "", "windows"

		_, _, err := prepare(t, cfg)
		assert.Check(t, cmp.ErrorContains(err, "cannot resolve the directory factory is stored in"))
	})
}

func TestPrepareCleansStaleTempFiles(t *testing.T) {
	srv := newServer(t)
	cfg := newConfig(t, srv)
	stale := filepath.Join(cfg.Dir, "factory-123.tmp")
	err := os.WriteFile(stale, []byte("partial"), 0o644)
	assert.NilError(t, err)

	_, _, err = prepare(t, cfg)
	assert.NilError(t, err)
	_, err = os.Stat(stale)
	assert.Check(t, os.IsNotExist(err), "stale temp file is still there")
}

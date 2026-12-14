package acceptance

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/chunk-cli/internal/testing/env"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakefactory"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakereleases"
	"github.com/CircleCI-Public/chunk-cli/internal/upgrade"
)

func makeFakeArchive(t *testing.T) []byte {
	t.Helper()
	content := []byte("#!/bin/sh\necho chunk updated\n")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: "chunk", Mode: 0o755, Size: int64(len(content))}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func newUpgradeFakeServer(t *testing.T, archive []byte) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/releases/latest") {
			assetName := upgrade.PlatformAssetName()
			release := map[string]any{
				"tag_name": "v9.9.9",
				"assets": []map[string]any{
					{
						"name":                 assetName,
						"browser_download_url": srv.URL + "/download/" + assetName,
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(release)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/download/") {
			w.WriteHeader(http.StatusOK)
			w.Write(archive)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestUpgradeHappyPath(t *testing.T) {
	archive := makeFakeArchive(t)
	srv := newUpgradeFakeServer(t, archive)

	// Redirect the binary replacement to a temp file so we don't overwrite the test binary.
	installPath := filepath.Join(t.TempDir(), "chunk")
	if err := os.WriteFile(installPath, []byte("placeholder"), 0o755); err != nil {
		t.Fatal(err)
	}

	env := testenv.NewTestEnv(t)
	env.GithubURL = srv.URL
	env.Extra["CHUNK_INSTALL_PATH"] = installPath

	result := binary.RunCLI(t, []string{"upgrade"}, env, env.HomeDir)

	assert.Equal(t, result.ExitCode, 0,
		"expected successful upgrade, stdout: %s, stderr: %s", result.Stdout, result.Stderr)
	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "v9.9.9"),
		"expected version in output, got: %s", combined)

	// Verify the binary was actually replaced.
	got, err := os.ReadFile(installPath)
	assert.NilError(t, err)
	assert.Assert(t, !bytes.Equal(got, []byte("placeholder")),
		"expected install path to be overwritten")
}

func TestUpgradeBrewManaged(t *testing.T) {
	env := testenv.NewTestEnv(t)
	env.Extra["CHUNK_INSTALL_PATH"] = "/opt/homebrew/bin/chunk"

	result := binary.RunCLI(t, []string{"upgrade"}, env, env.HomeDir)

	assert.Assert(t, result.ExitCode != 0, "expected non-zero exit for brew-managed install")
	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "Homebrew"),
		"expected error mentioning Homebrew, got: %s", combined)
}

func TestUpgradeAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	env := testenv.NewTestEnv(t)
	env.GithubURL = srv.URL

	result := binary.RunCLI(t, []string{"upgrade"}, env, env.HomeDir)

	assert.Assert(t, result.ExitCode != 0, "expected non-zero exit on API error")
	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "fetch latest release"),
		"expected error about fetching release, got: %s", combined)
}

// upgradeFixture is a chunk release to upgrade to, a chunk install to replace,
// a stored factory at 1.0.1-test and a factory release at newVersion.
type upgradeFixture struct {
	env         *testenv.TestEnv
	installPath string
	releases    *fakereleases.Server
}

func newUpgradeFixture(t *testing.T, newVersion string) *upgradeFixture {
	t.Helper()
	srv := newUpgradeFakeServer(t, makeFakeArchive(t))
	installPath := filepath.Join(t.TempDir(), "chunk")
	err := os.WriteFile(installPath, []byte("placeholder"), 0o755)
	assert.NilError(t, err)

	env := testenv.NewTestEnv(t)
	env.GithubURL = srv.URL
	env.Extra["CHUNK_INSTALL_PATH"] = installPath
	// A not-due daily check: the upgrade updates factory whatever it last did.
	seedStoredFactory(t, env)
	releases := fakereleases.New(t, newVersion, runtime.GOOS, runtime.GOARCH, fakefactory.Script())
	env.Extra["CHUNK_FACTORY_RELEASES_URL"] = releases.URL
	return &upgradeFixture{env: env, installPath: installPath, releases: releases}
}

func (f *upgradeFixture) storedVersion(t *testing.T) string {
	t.Helper()
	v, err := os.ReadFile(filepath.Join(f.env.HomeDir, ".local", "share", "chunk", "bin", "factory.version"))
	assert.NilError(t, err)
	return string(v)
}

func (f *upgradeFixture) chunkReplaced(t *testing.T) bool {
	t.Helper()
	got, err := os.ReadFile(f.installPath)
	assert.NilError(t, err)
	return !bytes.Equal(got, []byte("placeholder"))
}

func TestUpgradeUpdatesStoredFactory(t *testing.T) {
	f := newUpgradeFixture(t, "1.0.2-test")

	result := binary.RunCLI(t, []string{"upgrade"}, f.env, f.env.HomeDir)

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stdout: %s, stderr: %s", result.Stdout, result.Stderr)
	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "v9.9.9"), "output: %s", combined)
	assert.Check(t, cmp.Contains(combined, "Updated factory to 1.0.2-test"), "output: %s", combined)
	stored := f.storedVersion(t)
	assert.Check(t, cmp.Equal(stored, "1.0.2-test"))
	replaced := f.chunkReplaced(t)
	assert.Check(t, replaced)
}

func TestUpgradeFactoryUpToDate(t *testing.T) {
	f := newUpgradeFixture(t, "1.0.1-test")

	result := binary.RunCLI(t, []string{"upgrade"}, f.env, f.env.HomeDir)

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stdout: %s, stderr: %s", result.Stdout, result.Stderr)
	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "factory is up to date (1.0.1-test)"), "output: %s", combined)
	assert.Check(t, !strings.Contains(combined, "Updated factory"), "output: %s", combined)
}

func TestUpgradeDoesNotDownloadFactory(t *testing.T) {
	f := newUpgradeFixture(t, "1.0.2-test")
	// Nothing stored: a user who never ran factory has not asked for it.
	err := os.RemoveAll(filepath.Join(f.env.HomeDir, ".local", "share", "chunk", "bin"))
	assert.NilError(t, err)

	result := binary.RunCLI(t, []string{"upgrade"}, f.env, f.env.HomeDir)

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stdout: %s, stderr: %s", result.Stdout, result.Stderr)
	combined := strings.ToLower(result.Stdout + result.Stderr)
	assert.Check(t, !strings.Contains(combined, "factory"), "output: %s", combined)
	assert.Check(t, cmp.Equal(len(f.releases.Paths()), 0))
	replaced := f.chunkReplaced(t)
	assert.Check(t, replaced)
}

func TestUpgradeBrewManagedStillUpdatesFactory(t *testing.T) {
	f := newUpgradeFixture(t, "1.0.2-test")
	f.env.Extra["CHUNK_INSTALL_PATH"] = "/opt/homebrew/bin/chunk"

	result := binary.RunCLI(t, []string{"upgrade"}, f.env, f.env.HomeDir)

	assert.Check(t, result.ExitCode != 0, "expected non-zero exit for brew-managed install")
	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "Updated factory to 1.0.2-test"), "output: %s", combined)
	assert.Check(t, cmp.Contains(combined, "Homebrew"), "output: %s", combined)
	stored := f.storedVersion(t)
	assert.Check(t, cmp.Equal(stored, "1.0.2-test"))
}

func TestUpgradeFactoryFailureNamesFactory(t *testing.T) {
	t.Run("factory fails, chunk is still upgraded", func(t *testing.T) {
		f := newUpgradeFixture(t, "1.0.2-test")
		// The request comes from another process, so change the knob under the
		// server's lock.
		f.releases.Configure(func(s *fakereleases.Server) { s.Corrupt = true })
		before, err := os.ReadFile(filepath.Join(f.env.HomeDir, ".local", "share", "chunk", "bin", "factory"))
		assert.NilError(t, err)

		result := binary.RunCLI(t, []string{"upgrade"}, f.env, f.env.HomeDir)

		assert.Check(t, result.ExitCode != 0, "stdout: %s, stderr: %s", result.Stdout, result.Stderr)
		combined := result.Stdout + result.Stderr
		assert.Check(t, cmp.Contains(combined, "update factory"), "output: %s", combined)
		assert.Check(t, cmp.Contains(combined, "checksum mismatch"), "output: %s", combined)
		stored := f.storedVersion(t)
		assert.Check(t, cmp.Equal(stored, "1.0.1-test"))
		after, err := os.ReadFile(filepath.Join(f.env.HomeDir, ".local", "share", "chunk", "bin", "factory"))
		assert.NilError(t, err)
		assert.Check(t, cmp.DeepEqual(after, before))
		replaced := f.chunkReplaced(t)
		assert.Check(t, replaced, "chunk itself was not upgraded")
	})

	t.Run("chunk fails, factory is still updated", func(t *testing.T) {
		f := newUpgradeFixture(t, "1.0.2-test")
		broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(broken.Close)
		f.env.GithubURL = broken.URL

		result := binary.RunCLI(t, []string{"upgrade"}, f.env, f.env.HomeDir)

		assert.Check(t, result.ExitCode != 0, "stdout: %s, stderr: %s", result.Stdout, result.Stderr)
		combined := result.Stdout + result.Stderr
		assert.Check(t, cmp.Contains(combined, "upgrade chunk"), "output: %s", combined)
		assert.Check(t, cmp.Contains(combined, "Updated factory to 1.0.2-test"), "output: %s", combined)
		stored := f.storedVersion(t)
		assert.Check(t, cmp.Equal(stored, "1.0.2-test"))
	})
}

func TestUpgradeBinaryOverrideSkipsFactory(t *testing.T) {
	f := newUpgradeFixture(t, "1.0.2-test")
	local := filepath.Join(t.TempDir(), "local-factory")
	fakefactory.WriteScript(t, local)
	f.env.Extra["CHUNK_FACTORY_BINARY"] = local

	result := binary.RunCLI(t, []string{"upgrade"}, f.env, f.env.HomeDir)

	assert.Check(t, cmp.Equal(result.ExitCode, 0), "stdout: %s, stderr: %s", result.Stdout, result.Stderr)
	assert.Check(t, !strings.Contains(strings.ToLower(result.Stdout+result.Stderr), "factory"),
		"output: %s", result.Stdout+result.Stderr)
	stored := f.storedVersion(t)
	assert.Check(t, cmp.Equal(stored, "1.0.1-test"))
	assert.Check(t, cmp.Equal(len(f.releases.Paths()), 0))
}

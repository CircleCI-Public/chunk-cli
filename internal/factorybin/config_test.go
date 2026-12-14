package factorybin

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
)

func TestConfigFromEnv(t *testing.T) {
	data := t.TempDir()
	t.Setenv(config.EnvXDGDataHome, data)
	t.Setenv(config.EnvChunkFactoryBinary, "/local/factory")
	t.Setenv(config.EnvChunkFactoryReleasesURL, "http://releases.test")

	cfg := ConfigFromEnv()
	assert.Check(t, cmp.Equal(cfg.Binary, "/local/factory"))
	assert.Check(t, cmp.Equal(cfg.ReleasesURL, "http://releases.test"))
	assert.Check(t, cmp.Equal(cfg.Dir, filepath.Join(data, "chunk", "bin")))
	assert.Check(t, cmp.Equal(cfg.OS, runtime.GOOS))
	assert.Check(t, cmp.Equal(cfg.Arch, runtime.GOARCH))
}

func TestConfigFromEnvDefaults(t *testing.T) {
	t.Setenv(config.EnvXDGDataHome, t.TempDir())
	t.Setenv(config.EnvChunkFactoryBinary, "")
	t.Setenv(config.EnvChunkFactoryReleasesURL, "")

	cfg := ConfigFromEnv()
	assert.Check(t, cmp.Equal(cfg.Binary, ""))
	assert.Check(t, cmp.Equal(cfg.ReleasesURL, defaultReleasesURL))
}

func TestStored(t *testing.T) {
	write := func(t *testing.T, dir, name, content string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(dir, name)
		err := os.WriteFile(path, []byte(content), mode)
		assert.NilError(t, err)
		err = os.Chmod(path, mode)
		assert.NilError(t, err)
	}

	t.Run("an executable binary and a version", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "factory", "#!/bin/sh\n", 0o755)
		write(t, dir, "factory.version", "1.0.1-test\n", 0o644)
		v, ok := Stored(dir)
		assert.Check(t, ok)
		assert.Check(t, cmp.Equal(v, "1.0.1-test"))
	})

	t.Run("nothing stored", func(t *testing.T) {
		_, ok := Stored(t.TempDir())
		assert.Check(t, !ok)
	})

	t.Run("a version with no binary", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "factory.version", "1.0.1-test", 0o644)
		_, ok := Stored(dir)
		assert.Check(t, !ok)
	})

	t.Run("a binary with no version", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "factory", "#!/bin/sh\n", 0o755)
		_, ok := Stored(dir)
		assert.Check(t, !ok)
	})

	t.Run("an empty version", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "factory", "#!/bin/sh\n", 0o755)
		write(t, dir, "factory.version", " \n", 0o644)
		_, ok := Stored(dir)
		assert.Check(t, !ok)
	})

	t.Run("a binary that is not executable", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, "factory", "#!/bin/sh\n", 0o644)
		write(t, dir, "factory.version", "1.0.1-test", 0o644)
		_, ok := Stored(dir)
		assert.Check(t, !ok)
	})

	t.Run("a directory named factory", func(t *testing.T) {
		dir := t.TempDir()
		err := os.Mkdir(filepath.Join(dir, "factory"), 0o755)
		assert.NilError(t, err)
		write(t, dir, "factory.version", "1.0.1-test", 0o644)
		_, ok := Stored(dir)
		assert.Check(t, !ok)
	})
}

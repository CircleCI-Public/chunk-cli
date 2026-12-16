package factorybin

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"
)

func prepare(t *testing.T, cfg Config) (string, error) {
	t.Helper()
	return Prepare(context.Background(), cfg, []string{"plan"}, io.Discard)
}

func writeExec(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode)
	assert.NilError(t, err)
	err = os.Chmod(path, mode)
	assert.NilError(t, err)
}

func TestPrepareStored(t *testing.T) {
	dir := t.TempDir()
	writeExec(t, filepath.Join(dir, "factory"), 0o755)
	err := os.WriteFile(filepath.Join(dir, "factory.version"), []byte("1.0.1-test"), 0o644)
	assert.NilError(t, err)

	path, err := prepare(t, Config{Dir: dir})
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(path, filepath.Join(dir, "factory")))
}

func TestPrepareNoDir(t *testing.T) {
	_, err := prepare(t, Config{})
	assert.Check(t, cmp.ErrorContains(err, "cannot resolve the directory factory is stored in"))
}

func TestPrepareBinaryOverride(t *testing.T) {
	dir := t.TempDir()

	t.Run("an executable file is run, whatever is stored", func(t *testing.T) {
		local := filepath.Join(dir, "local")
		writeExec(t, local, 0o755)
		path, err := prepare(t, Config{Binary: local, Dir: t.TempDir()})
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(path, local))
	})

	t.Run("a missing path", func(t *testing.T) {
		missing := filepath.Join(dir, "missing")
		_, err := prepare(t, Config{Binary: missing})
		assert.Check(t, cmp.ErrorContains(err, "CHUNK_FACTORY_BINARY="+missing))
	})

	t.Run("a file without an execute bit", func(t *testing.T) {
		plain := filepath.Join(dir, "plain")
		writeExec(t, plain, 0o644)
		_, err := prepare(t, Config{Binary: plain})
		assert.Check(t, cmp.ErrorContains(err, "CHUNK_FACTORY_BINARY="+plain))
	})

	t.Run("a directory", func(t *testing.T) {
		_, err := prepare(t, Config{Binary: dir})
		assert.Check(t, cmp.ErrorContains(err, "CHUNK_FACTORY_BINARY="+dir))
	})

	t.Run("this binary, through a link", func(t *testing.T) {
		self, err := os.Executable()
		assert.NilError(t, err)
		link := filepath.Join(dir, "factory")
		err = os.Symlink(self, link)
		assert.NilError(t, err)
		_, err = prepare(t, Config{Binary: link})
		assert.Check(t, cmp.ErrorContains(err, "CHUNK_FACTORY_BINARY="+link+" is this chunk binary"))
	})
}

package factorybin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/CircleCI-Public/chunk-cli/internal/upgrade"
)

// Prepare returns the path of the factory binary to run for args. It returns an
// error, never a path, when there is nothing safe to run. stderr receives
// chunk's own messages.
func Prepare(ctx context.Context, cfg Config, args []string, stderr io.Writer) (string, error) {
	if cfg.Binary != "" {
		return checkOverride(cfg.Binary)
	}
	if cfg.Dir == "" {
		return "", errors.New("cannot resolve the directory factory is stored in")
	}
	_, stored := Stored(cfg.Dir)
	if stored && (!cfg.Interactive || setupDone(cfg.Dir)) {
		// Once a day this asks release.txt for a newer factory, and installs it
		// before running the command, so the command runs the new one.
		_ = CheckDaily(ctx, cfg, stderr)
		return storedPath(cfg.Dir), nil
	}
	return install(ctx, cfg, stored, args, stderr)
}

// install takes the lock, downloads factory unless it is stored by then, and
// runs setup if it is due. The lock keeps concurrent first uses (a hook and an
// MCP server start together) to one download and one setup: the others wait,
// find the binary stored and the marker written, and skip both.
func install(ctx context.Context, cfg Config, stored bool, args []string, stderr io.Writer) (string, error) {
	if !stored && !supported(cfg.OS, cfg.Arch) {
		return "", fmt.Errorf("factory is not available for %s/%s", cfg.OS, cfg.Arch)
	}
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		return "", fmt.Errorf("cannot create %s: %w", cfg.Dir, err)
	}
	unlock, err := lock(ctx, cfg.Dir)
	if err != nil {
		return "", err
	}
	defer unlock()

	if _, ok := Stored(cfg.Dir); !ok {
		if err := download(ctx, cfg, stderr); err != nil {
			return "", err
		}
	}
	path := storedPath(cfg.Dir)
	if err := ensureSetup(ctx, cfg, path, args, stderr); err != nil {
		return "", err
	}
	return path, nil
}

// download installs the version release.txt names. The caller holds the lock.
func download(ctx context.Context, cfg Config, stderr io.Writer) error {
	// Under the lock, so it cannot remove the temp file of a download in progress.
	removeStaleTemps(cfg.Dir)
	version, err := latest(ctx, cfg)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stderr, "Setting up factory %s ...\n", version)
	if err := Install(ctx, cfg, version); err != nil {
		return err
	}
	// A first download counts as the day's check.
	if cfg.StateDir != "" {
		_ = upgrade.RecordFactoryCheck(cfg.StateDir, version, time.Now())
	}
	return nil
}

// checkOverride accepts a CHUNK_FACTORY_BINARY that is an executable file and
// not this chunk binary, which would exec itself in a loop.
func checkOverride(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("%s=%s: %w", envBinary, path, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s=%s: is a directory", envBinary, path)
	}
	if info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("%s=%s: not executable", envBinary, path)
	}
	// Stat follows links, so a link to chunk is the same file as chunk.
	if self, err := os.Executable(); err == nil {
		if selfInfo, err := os.Stat(self); err == nil && os.SameFile(info, selfInfo) {
			return "", fmt.Errorf("%s=%s is this chunk binary; point it at a factory build", envBinary, path)
		}
	}
	return path, nil
}

// Passthrough execs factory with args. It returns only on error.
func Passthrough(ctx context.Context, cfg Config, args []string) error {
	path, err := Prepare(ctx, cfg, args, os.Stderr)
	if err != nil {
		return err
	}
	return execFactory(path, args)
}

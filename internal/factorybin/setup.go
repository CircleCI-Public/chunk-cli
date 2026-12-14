package factorybin

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// setupMarkerName is the file in Config.Dir that records that setup has had its
// chance on this machine, whether it succeeded or not.
const setupMarkerName = "factory.setup"

func setupMarker(dir string) string { return filepath.Join(dir, setupMarkerName) }

func setupDone(dir string) bool {
	_, err := os.Stat(setupMarker(dir))
	return err == nil
}

// runSetup runs `<factory> setup` attached to the user's terminal.
func runSetup(ctx context.Context, path string) error {
	cmd := exec.CommandContext(ctx, path, "setup")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// ensureSetup runs setup when this machine has not had it and there is a
// terminal to ask on, then records that it did. With no terminal it does
// nothing and writes nothing, so the first command that has one runs it. When
// the command the user typed is `setup`, that command is the setup: the marker
// is written and chunk does not run it first. The marker is written whether
// setup succeeded, failed or was cancelled, so a user who cancelled a login is
// not asked again on every command; on a cancel the context's error is
// returned, so the command is not run. The caller holds the lock.
func ensureSetup(ctx context.Context, cfg Config, path string, args []string, stderr io.Writer) error {
	if !cfg.Interactive || setupDone(cfg.Dir) {
		return nil
	}
	var cancelled error
	if len(args) == 0 || args[0] != "setup" {
		if err := runSetup(ctx, path); err != nil {
			if ctx.Err() != nil {
				cancelled = ctx.Err()
			} else {
				_, _ = fmt.Fprintf(stderr, "factory setup failed: %v; run `factory setup` to try again\n", err)
			}
		}
	}
	if err := writeFileAtomic(setupMarker(cfg.Dir), nil); err != nil {
		return fmt.Errorf("record that setup ran: %w", err)
	}
	return cancelled
}

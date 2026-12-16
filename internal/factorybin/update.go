package factorybin

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/CircleCI-Public/chunk-cli/internal/upgrade"
)

// releaseCheckTimeout limits the release.txt request of the daily check, so a
// slow network barely delays a command. It does not limit the download that
// may follow.
const releaseCheckTimeout = 2 * time.Second

// Update installs the version release.txt names when a factory is stored and
// differs from it, under the lock. It returns the version now stored, "" when
// nothing is stored, and never installs from a failed download. A
// CHUNK_FACTORY_BINARY user is never updated.
func Update(ctx context.Context, cfg Config) (version string, changed bool, err error) {
	if cfg.Binary != "" || cfg.Dir == "" {
		return "", false, nil
	}
	if _, ok := Stored(cfg.Dir); !ok {
		return "", false, nil
	}
	latestVersion, err := latest(ctx, cfg)
	if err != nil {
		return "", false, err
	}
	return updateTo(ctx, cfg, latestVersion)
}

// updateTo installs version when it differs from the stored one. It takes the
// lock and compares under it, so two processes updating at once download once
// and nothing execs a half-renamed file.
func updateTo(ctx context.Context, cfg Config, version string) (string, bool, error) {
	unlock, err := lock(ctx, cfg.Dir)
	if err != nil {
		return "", false, err
	}
	defer unlock()

	// Equality, not ordering, so a rolled-back release is followed too.
	current, ok := Stored(cfg.Dir)
	if !ok {
		return "", false, nil
	}
	if current == version {
		return current, false, nil
	}
	if err := Install(ctx, cfg, version); err != nil {
		return "", false, err
	}
	return version, true, nil
}

// CheckDaily updates a stored factory once a day: when upgrade.FactoryCheckDue
// it installs the release named by release.txt if it differs, prints one ready
// line on a change, and records the check only after one that finished.
// Failures are logged with slog.Debug and return nil.
func CheckDaily(ctx context.Context, cfg Config, stderr io.Writer) error {
	if cfg.Binary != "" || cfg.Dir == "" || cfg.StateDir == "" {
		return nil
	}
	stored, ok := Stored(cfg.Dir)
	if !ok || !upgrade.FactoryCheckDue(cfg.StateDir) {
		return nil
	}

	// Claim a short window first, as chunk's own check does: a command that
	// exits mid-flight, or an offline machine, retries in a few minutes rather
	// than on every command, and rather than not until tomorrow.
	_ = upgrade.ClaimFactoryCheck(cfg.StateDir, stored)

	reqCtx, cancel := context.WithTimeout(ctx, releaseCheckTimeout)
	latestVersion, err := latest(reqCtx, cfg)
	cancel()
	if err != nil {
		slog.Debug("factory update check failed", "error", err)
		return nil
	}
	version, changed, err := updateTo(ctx, cfg, latestVersion)
	if err != nil {
		slog.Debug("factory update failed", "error", err)
		return nil
	}
	if version == "" {
		return nil // removed while we looked
	}
	if changed {
		_, _ = fmt.Fprintf(stderr, "factory %s is ready; if the daemon is running, restart it: factory daemon restart\n", version)
	}
	if err := upgrade.RecordFactoryCheck(cfg.StateDir, version, time.Now()); err != nil {
		slog.Debug("record the factory check", "error", err)
	}
	return nil
}

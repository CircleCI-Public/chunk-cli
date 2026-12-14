package factorybin

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

const lockName = "factory.lock"

// lock takes the exclusive OS lock on <dir>/factory.lock and returns its
// release. It is a flock, not a file's existence: a command killed mid-download
// releases it, so the next one never waits on a dead holder. It waits until ctx
// ends.
func lock(ctx context.Context, dir string) (unlock func(), err error) {
	path := filepath.Join(dir, lockName)
	fl := flock.New(path)
	ok, err := fl.TryLockContext(ctx, 100*time.Millisecond)
	if err != nil {
		return nil, fmt.Errorf("wait for the lock %s: %w", path, err)
	}
	if !ok {
		return nil, fmt.Errorf("wait for the lock %s: not taken", path)
	}
	return func() { _ = fl.Unlock() }, nil
}

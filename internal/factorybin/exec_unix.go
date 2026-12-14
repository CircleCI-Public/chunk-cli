//go:build !windows

package factorybin

import (
	"os"
	"syscall"
)

// execFactory replaces this process with factory, so its stdio, terminal,
// signals and exit code are factory's. argv[0] is "factory", as when it is run
// by name.
func execFactory(path string, args []string) error {
	return syscall.Exec(path, append([]string{"factory"}, args...), os.Environ())
}

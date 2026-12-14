// Package fakefactory writes a shell script that stands in for the factory
// binary chunk runs for the `factory` link.
package fakefactory

import (
	"os"
	"testing"
)

// script is the fake. Setup calls are logged to the file named by
// FAKE_FACTORY_LOG, and FAKE_SETUP_EXIT sets the exit code of `setup`.
const script = `#!/bin/sh
case "$1" in
  setup)   echo "setup" >> "$FAKE_FACTORY_LOG"; exit "${FAKE_SETUP_EXIT:-0}" ;;
  args)    shift; for a in "$@"; do echo "arg:$a"; done ;;
  cat)     cat ;;
  err)     echo "to-stderr" >&2 ;;
  exit)    exit "$2" ;;
  sigign)  awk '/^SigIgn/ {print $2}' /proc/$$/status ;;
  *)       echo "fake factory $*" ;;
esac
`

// Script returns the fake's content, for serving as a release.
func Script() []byte { return []byte(script) }

// WriteScript writes an executable fake of the factory binary to path.
func WriteScript(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, Script(), 0o755); err != nil {
		t.Fatalf("write fake factory: %v", err)
	}
	// WriteFile's mode is filtered by the umask and ignored for an existing file.
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatalf("chmod fake factory: %v", err)
	}
}

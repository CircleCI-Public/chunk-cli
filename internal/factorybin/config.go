// Package factorybin manages the factory binary chunk runs for the `factory`
// link: it finds the stored binary (or a local build) and execs it.
package factorybin

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
)

// Config holds the settings ConfigFromEnv gathers once, so the functions that
// use them take them as an argument.
type Config struct {
	Binary      string        // a local build to run; empty to use the stored one
	ReleasesURL string        // the base URL releases are fetched from
	Dir         string        // the directory factory is stored in
	StateDir    string        // chunk's state directory, where the daily check is cached
	OS          string        // the platform to download for
	Arch        string        // the architecture to download for
	Interactive bool          // stdin and stdout are terminals
	Timeout     time.Duration // the whole-download limit; zero means the default
}

const defaultReleasesURL = "https://circleci-binary-releases.s3.amazonaws.com/factory"

// File names inside Config.Dir.
const (
	binaryName  = "factory"
	versionName = "factory.version"
)

// envBinary names CHUNK_FACTORY_BINARY in error messages.
const envBinary = config.EnvChunkFactoryBinary

// storedPath is where the stored factory binary lives in dir.
func storedPath(dir string) string { return filepath.Join(dir, binaryName) }

// ConfigFromEnv reads the environment once into a Config. An empty Dir means
// the directory factory is stored in could not be resolved, and an empty
// StateDir the same for chunk's state directory.
func ConfigFromEnv() Config {
	cfg := Config{
		Binary:      os.Getenv(config.EnvChunkFactoryBinary),
		ReleasesURL: os.Getenv(config.EnvChunkFactoryReleasesURL),
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		Interactive: term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())),
	}
	if cfg.ReleasesURL == "" {
		cfg.ReleasesURL = defaultReleasesURL
	}
	if data, err := config.AppData(); err == nil {
		cfg.Dir = filepath.Join(data, "bin")
	}
	if state, err := config.AppState(); err == nil {
		cfg.StateDir = state
	}
	return cfg
}

// Stored reports the stored version: ok only when factory is an executable
// file and factory.version is non-empty (an inconsistent state is "not stored").
func Stored(dir string) (version string, ok bool) {
	info, err := os.Stat(storedPath(dir))
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", false
	}
	data, err := os.ReadFile(filepath.Join(dir, versionName))
	if err != nil {
		return "", false
	}
	version = strings.TrimSpace(string(data))
	return version, version != ""
}

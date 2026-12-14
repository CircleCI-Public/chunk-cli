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

// Config is everything the package reads from the process, gathered once by
// ConfigFromEnv so the functions that use it take it as an argument and tests
// build it by hand.
type Config struct {
	Binary      string        // CHUNK_FACTORY_BINARY: a local build to run; empty to use the stored one
	ReleasesURL string        // CHUNK_FACTORY_RELEASES_URL: overrides the S3 base, for tests
	Dir         string        // the directory factory is stored in; tests set a temp dir
	OS          string        // runtime.GOOS; tests override
	Arch        string        // runtime.GOARCH; tests override
	Interactive bool          // stdin and stdout are terminals (term.IsTerminal)
	Timeout     time.Duration // the whole-download limit, 5 minutes when zero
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
// the directory factory is stored in could not be resolved.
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

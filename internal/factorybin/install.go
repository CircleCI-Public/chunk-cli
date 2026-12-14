package factorybin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultTimeout = 5 * time.Minute
	// maxBinarySize and maxTextSize bound what a response may hold, so a wrong
	// answer cannot fill the disk or memory.
	maxBinarySize = 1 << 30
	maxTextSize   = 1 << 20
)

// tempPattern names the temp files a download is written to; a killed command
// leaves one behind, and the next download removes it.
const tempPattern = "factory-*.tmp"

func (c Config) timeout() time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return defaultTimeout
}

func (c Config) baseURL() string {
	if c.ReleasesURL != "" {
		return strings.TrimRight(c.ReleasesURL, "/")
	}
	return defaultReleasesURL
}

// supported reports whether factory publishes a binary for os and arch.
func supported(goos, goarch string) bool {
	return (goos == "darwin" || goos == "linux") && (goarch == "amd64" || goarch == "arm64")
}

// latest reads the version release.txt names.
func latest(ctx context.Context, cfg Config) (string, error) {
	u := cfg.baseURL() + "/release.txt"
	var sb strings.Builder
	if err := fetch(ctx, cfg, u, &sb, maxTextSize); err != nil {
		return "", err
	}
	v := strings.TrimSpace(sb.String())
	if v == "" || v == "." || v == ".." || strings.ContainsAny(v, "/\\ \t\r\n") {
		return "", fmt.Errorf("GET %s: malformed version %q", u, sb.String())
	}
	return v, nil
}

// checksumFor reads the sha256 checksums.txt lists for this platform's binary.
func checksumFor(ctx context.Context, cfg Config, version string) (string, error) {
	u := fmt.Sprintf("%s/%s/checksums.txt", cfg.baseURL(), version)
	var sb strings.Builder
	if err := fetch(ctx, cfg, u, &sb, maxTextSize); err != nil {
		return "", err
	}
	want := fmt.Sprintf("%s/%s/factory", cfg.OS, cfg.Arch)
	for _, line := range strings.Split(sb.String(), "\n") {
		sum, name, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || strings.TrimPrefix(strings.TrimSpace(name), "*") != want {
			continue
		}
		return strings.ToLower(sum), nil
	}
	return "", fmt.Errorf("GET %s: no checksum for %s/%s", u, cfg.OS, cfg.Arch)
}

// fetch GETs url into w, failing on a status other than 200 or a body over
// limit bytes.
func fetch(ctx context.Context, cfg Config, u string, w io.Writer, limit int64) error {
	timeout := cfg.timeout()
	// Accept-Encoding is left to net/http: it asks for gzip and decodes it, so
	// what w receives is the decoded stream, which is what checksums.txt hashes.
	client := &http.Client{Timeout: timeout} // for the whole exchange, body included
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fmt.Errorf("GET %s: %w", u, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fetchError(ctx, u, timeout, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return fetchError(ctx, u, timeout, err)
	}
	if n > limit {
		return fmt.Errorf("GET %s: more than %d bytes", u, limit)
	}
	return nil
}

// fetchError names the URL and, for a timeout, the limit. The URL is already in
// a *url.Error, so it is unwrapped to keep it from appearing twice.
func fetchError(ctx context.Context, u string, timeout time.Duration, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var ne net.Error
	if ctx.Err() == nil && (errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())) {
		return fmt.Errorf("GET %s: not finished within %s: %w", u, timeout, err)
	}
	return fmt.Errorf("GET %s: %w", u, err)
}

// Install downloads factory version into cfg.Dir, which must exist, checks it
// against checksums.txt and stores it. The binary is written to a temp file in
// the same directory and renamed into place, then factory.version is written
// the same way, so a failed download installs nothing and a running factory
// keeps its old file.
func Install(ctx context.Context, cfg Config, version string) error {
	sum, err := checksumFor(ctx, cfg, version)
	if err != nil {
		return err
	}
	u := fmt.Sprintf("%s/%s/%s/%s/factory", cfg.baseURL(), version, cfg.OS, cfg.Arch)

	tmp, err := os.CreateTemp(cfg.Dir, tempPattern)
	if err != nil {
		return fmt.Errorf("create a temp file in %s: %w", cfg.Dir, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // fails harmlessly once renamed

	h := sha256.New()
	err = fetch(ctx, cfg, u, io.MultiWriter(tmp, h), maxBinarySize)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("GET %s: checksum mismatch: checksums.txt lists %s, the download is %s", u, sum, got)
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return fmt.Errorf("make %s executable: %w", tmp.Name(), err)
	}
	if err := os.Rename(tmp.Name(), storedPath(cfg.Dir)); err != nil {
		return fmt.Errorf("store factory in %s: %w", cfg.Dir, err)
	}
	return writeFileAtomic(filepath.Join(cfg.Dir, versionName), []byte(version))
}

// writeFileAtomic writes data to path through a temp file and a rename.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), tempPattern)
	if err != nil {
		return fmt.Errorf("create a temp file for %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// removeStaleTemps removes the temp files a killed download left in dir.
func removeStaleTemps(dir string) {
	stale, _ := filepath.Glob(filepath.Join(dir, tempPattern))
	for _, p := range stale {
		_ = os.Remove(p)
	}
}

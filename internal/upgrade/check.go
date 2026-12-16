package upgrade

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Masterminds/semver/v3"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/version"
)

const (
	checkCacheTTL  = 24 * time.Hour
	checkRetryTTL  = 5 * time.Minute
	checkTimeout   = 5 * time.Second
	cacheFileName  = "update-check.json"
	defaultAPIBase = "https://api.github.com"
)

type updateCache struct {
	CheckedAt     time.Time `json:"checked_at"`
	LatestVersion string    `json:"latest_version"`
	Changelog     string    `json:"changelog,omitempty"`

	// Factory's own last check, kept in the same file so one 24 h TTL governs
	// both. Chunk's writes keep these fields as they found them.
	FactoryCheckedAt time.Time `json:"factory_checked_at,omitzero"`
	FactoryVersion   string    `json:"factory_version,omitempty"`
}

// Check reports the latest release tag if it is newer than the running binary,
// or "" if there is nothing to report. It is the entry point for the update
// notice on every surface that shows one, so the opt-out guards live here
// rather than at each call site. Test runs are covered by CheckForUpdate's
// "dev" guard: version.Value is only set from main.go, so it is always "dev"
// under test and nothing is fetched or written.
//
// Callers that need to inject a cache dir or API base — the tests below —
// should use CheckForUpdate instead.
func Check() string {
	if disabled() {
		return ""
	}
	stateDir, err := config.AppState()
	if err != nil {
		return ""
	}
	apiBase := os.Getenv(config.EnvGitHubAPIURL)
	if apiBase == "" {
		apiBase = defaultAPIBase
	}
	return CheckForUpdate(stateDir, apiBase, version.Value)
}

// disabled reports whether the update check is switched off: in CI, where
// nobody reads the notice, or by the user setting CHUNK_NO_UPDATE_CHECK. No
// request is made either way, not just no notice printed.
func disabled() bool {
	return os.Getenv(config.EnvCI) != "" || os.Getenv(config.EnvChunkNoUpdateCheck) != ""
}

// CheckForUpdate returns the latest release tag if it is strictly newer than
// current, or "" if up to date, the check fails, or current is "dev".
// Results are cached in cacheDir for 24 h to stay within GitHub's unauthenticated
// rate limit (60 req/hr) even for users running many commands. A cache entry
// with no version records that the window was used without a usable answer.
func CheckForUpdate(cacheDir, apiBase, current string) string {
	if current == "dev" || current == "" {
		return ""
	}

	cacheFile := filepath.Join(cacheDir, cacheFileName)

	if cached, ok := readCache(cacheFile); ok && time.Since(cached.CheckedAt) < checkCacheTTL {
		return newerTag(cached.LatestVersion, current)
	}

	// Claim a short window before the request. Short-lived commands kick this
	// off in a goroutine and may exit before the GitHub round trip finishes;
	// using a retry window rather than the full 24 h means an aborted fetch
	// is retried in a few minutes rather than suppressed until tomorrow.
	claim, _ := readCache(cacheFile)
	claim.CheckedAt = time.Now().Add(-checkCacheTTL + checkRetryTTL)
	claim.LatestVersion, claim.Changelog = "", ""
	_ = writeCache(cacheFile, claim)

	client := &http.Client{Timeout: checkTimeout}
	rel, err := fetchLatestRelease(client, apiBase)
	if err != nil {
		return ""
	}

	// Read again: the fetch took a while, and the factory step may have written
	// its fields since the claim.
	done, _ := readCache(cacheFile)
	done.CheckedAt = time.Now()
	done.LatestVersion = rel.TagName
	done.Changelog = formatChangelog(rel.Body, maxNoticeEntries)
	_ = writeCache(cacheFile, done)

	return newerTag(rel.TagName, current)
}

// FactoryCheckDue reports whether factory's daily check should run: not when
// the update check is disabled, and otherwise when the cache has no entry for
// it or the entry is older than 24 h.
func FactoryCheckDue(stateDir string) bool {
	if disabled() {
		return false
	}
	cached, ok := readCache(filepath.Join(stateDir, cacheFileName))
	if !ok || cached.FactoryCheckedAt.IsZero() {
		return true
	}
	return time.Since(cached.FactoryCheckedAt) >= checkCacheTTL
}

// RecordFactoryCheck records that factory was checked at the given time and
// names the version it found, keeping chunk's own fields in the file.
func RecordFactoryCheck(stateDir, version string, at time.Time) error {
	path := filepath.Join(stateDir, cacheFileName)
	cached, _ := readCache(path)
	cached.FactoryCheckedAt = at
	cached.FactoryVersion = version
	return writeCache(path, cached)
}

// ClaimFactoryCheck holds off factory's next check for the retry window, before
// a request that may not finish: a failed or aborted check is retried in
// minutes, not on every command and not tomorrow.
func ClaimFactoryCheck(stateDir, version string) error {
	return RecordFactoryCheck(stateDir, version, time.Now().Add(-checkCacheTTL+checkRetryTTL))
}

// NoticeChangelog returns the short changelog cached for the latest tag, or
// "" when there is none. It makes no request, so it is safe to call right
// after Check returns a tag. The tag is checked against the cache because any
// other chunk process may rewrite it in between, and entries for one release
// printed under another's heading would be worse than none.
func NoticeChangelog(latest string) string {
	stateDir, err := config.AppState()
	if err != nil {
		return ""
	}
	cached, _ := readCache(filepath.Join(stateDir, cacheFileName))
	if cached.LatestVersion != latest {
		return ""
	}
	return cached.Changelog
}

func newerTag(latest, current string) string {
	l, err := semver.NewVersion(latest)
	if err != nil {
		return ""
	}
	c, err := semver.NewVersion(current)
	if err != nil {
		return ""
	}
	if l.GreaterThan(c) {
		return latest
	}
	return ""
}

func readCache(path string) (updateCache, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return updateCache{}, false
	}
	var c updateCache
	if err := json.Unmarshal(data, &c); err != nil {
		return updateCache{}, false
	}
	return c, true
}

func writeCache(path string, c updateCache) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".update-check-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("atomic cache write: %w", err)
	}
	return nil
}

package upgrade

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
)

func TestDisabled(t *testing.T) {
	cases := []struct {
		name         string
		ci, noCheck  string
		wantDisabled bool
	}{
		{name: "enabled by default", wantDisabled: false},
		{name: "off in CI", ci: "true", wantDisabled: true},
		{name: "off when the user opts out", noCheck: "1", wantDisabled: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Set both every time: this suite itself runs in CI, where CI is
			// already set and would otherwise leak into the "enabled" case.
			t.Setenv(config.EnvCI, tc.ci)
			t.Setenv(config.EnvChunkNoUpdateCheck, tc.noCheck)
			if got := disabled(); got != tc.wantDisabled {
				t.Fatalf("disabled() = %v, want %v", got, tc.wantDisabled)
			}
		})
	}
}

func TestCheckForUpdate(t *testing.T) {
	t.Run("returns empty for dev version", func(t *testing.T) {
		dir := t.TempDir()
		got := CheckForUpdate(dir, "https://example.com", "dev")
		if got != "" {
			t.Fatalf("expected empty, got %q", got)
		}
	})

	t.Run("returns latest when newer", func(t *testing.T) {
		srv := releaseServer(t, "v2.0.0")
		dir := t.TempDir()
		got := CheckForUpdate(dir, srv.URL, "v1.0.0")
		if got != "v2.0.0" {
			t.Fatalf("expected v2.0.0, got %q", got)
		}
	})

	t.Run("returns empty when up to date", func(t *testing.T) {
		srv := releaseServer(t, "v1.0.0")
		dir := t.TempDir()
		got := CheckForUpdate(dir, srv.URL, "v1.0.0")
		if got != "" {
			t.Fatalf("expected empty, got %q", got)
		}
	})

	t.Run("uses cache when fresh", func(t *testing.T) {
		// Write a cache entry claiming v9.0.0 is latest; server would say v2.0.0
		dir := t.TempDir()
		cache := updateCache{
			CheckedAt:     time.Now(),
			LatestVersion: "v9.0.0",
		}
		data, _ := json.Marshal(cache)
		_ = os.WriteFile(filepath.Join(dir, cacheFileName), data, 0o600)

		hitCount := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hitCount++
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		got := CheckForUpdate(dir, srv.URL, "v1.0.0")
		if got != "v9.0.0" {
			t.Fatalf("expected v9.0.0 from cache, got %q", got)
		}
		if hitCount != 0 {
			t.Fatalf("expected no network calls, got %d", hitCount)
		}
	})

	t.Run("re-fetches when cache is stale", func(t *testing.T) {
		dir := t.TempDir()
		cache := updateCache{
			CheckedAt:     time.Now().Add(-25 * time.Hour),
			LatestVersion: "v1.5.0",
		}
		data, _ := json.Marshal(cache)
		_ = os.WriteFile(filepath.Join(dir, cacheFileName), data, 0o600)

		srv := releaseServer(t, "v2.0.0")
		got := CheckForUpdate(dir, srv.URL, "v1.0.0")
		if got != "v2.0.0" {
			t.Fatalf("expected v2.0.0 from fresh fetch, got %q", got)
		}
	})

	t.Run("returns empty on network error", func(t *testing.T) {
		dir := t.TempDir()
		got := CheckForUpdate(dir, "http://127.0.0.1:0", "v1.0.0")
		if got != "" {
			t.Fatalf("expected empty on error, got %q", got)
		}
	})

	t.Run("writes cache after fetch", func(t *testing.T) {
		dir := t.TempDir()
		srv := releaseServer(t, "v2.0.0")
		CheckForUpdate(dir, srv.URL, "v1.0.0")

		data, err := os.ReadFile(filepath.Join(dir, cacheFileName))
		if err != nil {
			t.Fatalf("cache file not written: %v", err)
		}
		var cached updateCache
		if err := json.Unmarshal(data, &cached); err != nil {
			t.Fatalf("cache file malformed: %v", err)
		}
		if cached.LatestVersion != "v2.0.0" {
			t.Fatalf("expected v2.0.0 in cache, got %q", cached.LatestVersion)
		}
		if time.Since(cached.CheckedAt) > 5*time.Second {
			t.Fatal("cache checked_at is too old")
		}
	})
}

func TestNewerTag(t *testing.T) {
	tests := []struct {
		latest  string
		current string
		want    string
	}{
		{"v2.0.0", "v1.0.0", "v2.0.0"},
		{"v1.0.0", "v1.0.0", ""},
		{"v1.0.0", "v2.0.0", ""},
		{"v1.10.0", "v1.9.0", "v1.10.0"},
		{"invalid", "v1.0.0", ""},
		{"v1.0.0", "invalid", ""},
	}
	for _, tt := range tests {
		got := newerTag(tt.latest, tt.current)
		if got != tt.want {
			t.Errorf("newerTag(%q, %q) = %q, want %q", tt.latest, tt.current, got, tt.want)
		}
	}
}

// releaseServer returns a test server that responds to the GitHub releases
// latest endpoint with a release tagged at tagName.
func releaseServer(t *testing.T, tagName string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := ghRelease{TagName: tagName}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(rel)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The cache window is claimed before the HTTP request, so a caller that exits
// without waiting for the fetch still suppresses checks for 24 h rather than
// sending every later invocation back to GitHub.
func TestCheckForUpdate_claimsCacheWindowBeforeFetch(t *testing.T) {
	dir := t.TempDir()

	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	if got := CheckForUpdate(dir, srv.URL, "v1.0.0"); got != "" {
		t.Fatalf("expected empty on a failed fetch, got %q", got)
	}
	if hits != 1 {
		t.Fatalf("expected 1 network call, got %d", hits)
	}

	cached, ok := readCache(filepath.Join(dir, cacheFileName))
	if !ok {
		t.Fatal("expected the failed fetch to still claim the cache window")
	}
	if cached.LatestVersion != "" {
		t.Fatalf("expected no version recorded, got %q", cached.LatestVersion)
	}
	// The claim uses a short TTL so aborted fetches are retried in minutes,
	// not suppressed for a full day. The timestamp should be near the start
	// of the retry window (roughly checkCacheTTL - checkRetryTTL ago).
	age := time.Since(cached.CheckedAt)
	if age < checkCacheTTL-checkRetryTTL-time.Minute || age > checkCacheTTL-checkRetryTTL+time.Minute {
		t.Fatalf("expected checked_at to be ~%v ago, got %v", checkCacheTTL-checkRetryTTL, age)
	}

	// The claimed window still holds off the next check within the retry window.
	if got := CheckForUpdate(dir, srv.URL, "v1.0.0"); got != "" {
		t.Fatalf("expected empty from the claimed window, got %q", got)
	}
	if hits != 1 {
		t.Fatalf("expected no further network calls, got %d", hits)
	}
}

// The cache is written by short-lived processes that can overlap — parallel
// agent sessions each running chunk — and a reader that catches a truncated
// file falls back to refetching, which is the rate-limit hole the claim
// window exists to close. writeCache renames a temp file into place, so a
// reader must only ever observe a complete record.
func TestWriteCache_concurrentReadersNeverSeePartialFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, cacheFileName)

	// Seed one good record so readers have something to find from the start.
	if err := writeCache(path, updateCache{CheckedAt: time.Now(), LatestVersion: "v1.0.0"}); err != nil {
		t.Fatalf("seed cache: %v", err)
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})

	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				// Vary the payload length so a torn write would be
				// visible rather than overwritten byte-for-byte.
				tag := fmt.Sprintf("v1.0.%d", i%100000)
				if err := writeCache(path, updateCache{CheckedAt: time.Now(), LatestVersion: tag}); err != nil {
					t.Errorf("writeCache: %v", err)
					return
				}
			}
		}()
	}

	var reads, misses int64
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				atomic.AddInt64(&reads, 1)
				if _, ok := readCache(path); !ok {
					atomic.AddInt64(&misses, 1)
				}
			}
		}()
	}

	time.Sleep(250 * time.Millisecond)
	close(stop)
	wg.Wait()

	if n := atomic.LoadInt64(&reads); n < 100 {
		t.Fatalf("only %d reads — too few to say anything about tearing", n)
	}
	if n := atomic.LoadInt64(&misses); n != 0 {
		t.Errorf("%d of %d reads saw a partial or empty cache file", n, atomic.LoadInt64(&reads))
	}
}

func TestNoticeChangelog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	state, err := config.AppState()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v2.0.0","body":"## Changelog\n* d12ac9bd638e1939d5608c31d3d2cf4487649aa Fix it\n"}`))
	}))
	t.Cleanup(srv.Close)
	if CheckForUpdate(state, srv.URL, "v1.0.0") != "v2.0.0" {
		t.Fatal("expected v2.0.0")
	}
	if got := NoticeChangelog("v2.0.0"); got != "  - Fix it" {
		t.Fatalf("got %q", got)
	}
}

// The cache is shared with every other chunk process, which may replace it
// between the check and the notice. Entries for one release under another's
// heading would mislead, so a mismatch reports nothing.
func TestNoticeChangelogIgnoresAnotherRelease(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	state, err := config.AppState()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v2.0.0","body":"## Changelog\n* d12ac9bd638e1939d5608c31d3d2cf4487649aa Fix it\n"}`))
	}))
	t.Cleanup(srv.Close)
	if CheckForUpdate(state, srv.URL, "v1.0.0") != "v2.0.0" {
		t.Fatal("expected v2.0.0")
	}
	if got := NoticeChangelog("v3.0.0"); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
}

func TestFactoryCheckDue(t *testing.T) {
	write := func(t *testing.T, dir string, c updateCache) {
		t.Helper()
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, cacheFileName), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name        string
		cache       *updateCache
		ci, noCheck string
		want        bool
	}{
		{
			name: "no cache file",
			want: true,
		},
		{
			name:  "no factory entry",
			cache: &updateCache{CheckedAt: time.Now()},
			want:  true,
		},
		{
			name:  "checked 25 hours ago",
			cache: &updateCache{FactoryCheckedAt: time.Now().Add(-25 * time.Hour)},
			want:  true,
		},
		{
			name:  "checked an hour ago",
			cache: &updateCache{FactoryCheckedAt: time.Now().Add(-time.Hour)},
			want:  false,
		},
		{
			name: "off in CI",
			ci:   "true",
			want: false,
		},
		{
			name:    "off when the user opts out",
			noCheck: "1",
			want:    false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Set both every time, as TestDisabled does: this suite runs in CI.
			t.Setenv(config.EnvCI, tc.ci)
			t.Setenv(config.EnvChunkNoUpdateCheck, tc.noCheck)
			dir := t.TempDir()
			if tc.cache != nil {
				write(t, dir, *tc.cache)
			}
			if got := FactoryCheckDue(dir); got != tc.want {
				t.Fatalf("FactoryCheckDue = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCheckForUpdateKeepsFactoryFields(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	if err := RecordFactoryCheck(dir, "1.0.2", t0); err != nil {
		t.Fatal(err)
	}

	srv := releaseServer(t, "v2.0.0")
	if got := CheckForUpdate(dir, srv.URL, "v1.0.0"); got != "v2.0.0" {
		t.Fatalf("expected v2.0.0, got %q", got)
	}
	cached, ok := readCache(filepath.Join(dir, cacheFileName))
	if !ok {
		t.Fatal("expected a cache file")
	}
	if cached.LatestVersion != "v2.0.0" {
		t.Fatalf("chunk's version = %q, want v2.0.0", cached.LatestVersion)
	}
	if !cached.FactoryCheckedAt.Equal(t0) || cached.FactoryVersion != "1.0.2" {
		t.Fatalf("factory fields = %v %q, want %v 1.0.2", cached.FactoryCheckedAt, cached.FactoryVersion, t0)
	}

	// And the other way round: recording a factory check keeps chunk's entry.
	if err := RecordFactoryCheck(dir, "1.0.3", time.Now()); err != nil {
		t.Fatal(err)
	}
	cached, _ = readCache(filepath.Join(dir, cacheFileName))
	if cached.LatestVersion != "v2.0.0" || cached.FactoryVersion != "1.0.3" {
		t.Fatalf("after RecordFactoryCheck: %+v", cached)
	}
}

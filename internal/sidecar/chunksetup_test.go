package sidecar

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakes"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/gitrepo"
)

func TestChunkSetupFailure(t *testing.T) {
	tests := []struct {
		name string
		code int
		ran  time.Duration // 0: it never started
		want string
	}{
		{
			name: "failed",
			code: 1,
			ran:  time.Second,
			want: ".chunk/setup failed on sidecar s (exit status 1).",
		},
		{
			name: "timed out",
			code: 124,
			ran:  15 * time.Minute,
			want: ".chunk/setup failed on sidecar s (timed out after 15m0s).",
		},
		{
			name: "force-killed at the limit",
			code: 137,
			ran:  15*time.Minute + 5*time.Second,
			want: ".chunk/setup failed on sidecar s (timed out after 15m0s).",
		},
		{
			name: "killed before the limit",
			code: 137,
			ran:  time.Minute,
			want: ".chunk/setup failed on sidecar s (exit status 137).",
		},
		{
			name: "exits 75 itself",
			code: 75,
			ran:  time.Second,
			want: ".chunk/setup failed on sidecar s (exit status 75).",
		},
		{
			name: "another run holds the lock",
			code: 75,
			want: "another .chunk/setup is still running on sidecar s after 16 minutes.",
		},
		{
			name: "no bash",
			code: 127,
			want: ".chunk/setup could not start on sidecar s (exit status 127).",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := chunkSetupFailure("s", tt.code, tt.ran).Error()
			assert.Check(t, cmp.Equal(got, tt.want))
		})
	}
}

// An exec request that fails is the script's failure, unless the sidecar is gone
// or the user interrupted: then the error says so and nothing is printed.
func TestRunChunkSetupWhenTheRequestFails(t *testing.T) {
	const failed = ".chunk/setup failed on sidecar s: "
	tests := []struct {
		name        string
		statusCode  int
		interrupted bool
		wantErr     string
		wantStale   bool
		wantPrinted bool
	}{
		{
			name:        "server error",
			statusCode:  http.StatusInternalServerError,
			wantErr:     failed,
			wantPrinted: true,
		},
		{
			name:       "the sidecar is gone",
			statusCode: http.StatusNotFound,
			wantErr:    failed,
			wantStale:  true,
		},
		{
			name:        "interrupted",
			interrupted: true,
			wantErr:     context.Canceled.Error(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cci := fakes.NewFakeCircleCI()
			cci.ExecStatusCode = tt.statusCode
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			if tt.interrupted {
				cancel()
			}
			var printed []string
			status := func(level iostream.Level, msg string) {
				assert.Check(t, cmp.Equal(level, iostream.LevelError))
				printed = append(printed, msg)
			}

			err := runChunkSetup(ctx, newProvisionClient(t, cci), "s", "/ws", "", status)

			assert.Assert(t, cmp.ErrorContains(err, tt.wantErr))
			_, isSetupErr := errors.AsType[*ChunkSetupError](err)
			assert.Check(t, cmp.Equal(isSetupErr, !tt.interrupted))
			assert.Check(t, cmp.Equal(errors.Is(err, context.Canceled), tt.interrupted))
			stale := isStaleSyncError(err)
			assert.Check(t, cmp.Equal(stale, tt.wantStale))
			var want []string
			if tt.wantPrinted {
				want = []string{err.Error()}
			}
			assert.Check(t, cmp.DeepEqual(printed, want))
		})
	}
}

// A change to the script, a lockfile or a version pin changes the digest.
func TestSetupDigest(t *testing.T) {
	dir := gitrepo.SetupGitRepo(t, "my-org", "my-repo")
	writeTree(t, dir, map[string]string{
		".chunk/setup":         "pnpm install\n",
		"web/yarn.lock":        "v1\n",
		"requirements-dev.txt": "x\n",
		"main.go":              "package main\n",
		".gitignore":           "vendor/\n",
		"vendor/go.sum":        "v1\n",
	})
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "init")

	digest := func(d string) string {
		t.Helper()
		got, err := setupDigest(t.Context(), d)
		assert.NilError(t, err)
		return got
	}
	tests := []struct {
		name    string
		change  func()
		changes bool
	}{
		{
			name:    "setup script",
			change:  func() { writeTree(t, dir, map[string]string{".chunk/setup": "pnpm i\n"}) },
			changes: true,
		},
		{
			name:    "nested lockfile",
			change:  func() { writeTree(t, dir, map[string]string{"web/yarn.lock": "v2\n"}) },
			changes: true,
		},
		{
			name:    "requirements-dev.txt",
			change:  func() { writeTree(t, dir, map[string]string{"requirements-dev.txt": "y\n"}) },
			changes: true,
		},
		{
			name:    "untracked .nvmrc",
			change:  func() { writeTree(t, dir, map[string]string{".nvmrc": "20\n"}) },
			changes: true,
		},
		{
			name: "deleted lockfile",
			change: func() {
				err := os.Remove(filepath.Join(dir, "web/yarn.lock"))
				assert.NilError(t, err)
			},
			changes: true,
		},
		{
			name:    "source file",
			change:  func() { writeTree(t, dir, map[string]string{"main.go": "package x\n"}) },
			changes: false,
		},
		{
			name:    "ignored lockfile",
			change:  func() { writeTree(t, dir, map[string]string{"vendor/go.sum": "v2\n"}) },
			changes: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := digest(dir)
			tt.change()
			after := digest(dir)
			assert.Check(t, cmp.Equal(before != after, tt.changes))
		})
	}

	t.Run("a subdirectory with the same script", func(t *testing.T) {
		writeTree(t, dir, map[string]string{"web/.chunk/setup": "pnpm i\n"})
		root, web := digest(dir), digest(filepath.Join(dir, "web"))
		assert.Check(t, root != web)
	})
}

func TestChunkSetupForNestedRepo(t *testing.T) {
	dir := gitrepo.SetupGitRepo(t, "my-org", "my-repo")
	writeTree(t, dir, map[string]string{".chunk/setup": "true\n"})
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "init")
	status := func(iostream.Level, string) {}

	ran, rec := chunkSetupFor(t.Context(), "s", "/ws", dir, dir, status)
	assert.Check(t, ran)
	assert.Check(t, rec != "")

	tool := filepath.Join(dir, "tools", "gen")
	err := os.MkdirAll(tool, 0o755)
	assert.NilError(t, err)
	gitIn(t, tool, "init", "-q")
	ran, rec = chunkSetupFor(t.Context(), "s", "/ws", dir, dir, status)
	assert.Check(t, ran)
	assert.Check(t, cmp.Equal(rec, ""))
}

package cmd

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/factorybin"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakefactory"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/fakereleases"
	"github.com/CircleCI-Public/chunk-cli/internal/upgrade"
	"github.com/CircleCI-Public/chunk-cli/internal/version"
)

func TestSkipUpdateCheck(t *testing.T) {
	root := NewRootCmd("v1.0.0", nil)

	// Cobra adds the __complete commands during Execute rather than up
	// front, so they are checked by name. It runs root's persistent hooks
	// for them, meaning the check would otherwise fire on every completion
	// TAB press.
	for _, name := range []string{cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd} {
		if !skipUpdateCheck(&cobra.Command{Use: name}) {
			t.Errorf("expected update check to be skipped for %q", name)
		}
	}

	// receive-telemetry is re-execed by every chunk invocation, and upgrade
	// and ui report versions themselves.
	for _, name := range []string{"completion", "receive-telemetry", "upgrade", "ui"} {
		cmd, _, err := root.Find([]string{name})
		if err != nil {
			t.Fatalf("find %q: %v", name, err)
		}
		// Find falls back to root for an unknown name, so this is what
		// catches a command being renamed out from under the skip map.
		if cmd.Name() != name {
			t.Fatalf("Find(%q) resolved to %q — command missing from the tree", name, cmd.Name())
		}
		if !skipUpdateCheck(cmd) {
			t.Errorf("expected update check to be skipped for %q", name)
		}
	}

	// The hidden "watch" alias must resolve to the same command and skip list
	// entry as "ui", so switching spelling does not lose the skip.
	cmd, _, err := root.Find([]string{"watch"})
	assert.NilError(t, err)
	assert.Assert(t, cmp.Equal(cmd.Name(), "ui"))
	assert.Check(t, skipUpdateCheck(cmd), "watch alias")

	// Subcommands of a skipped command are skipped too (completion has one
	// per shell).
	completion, _, err := root.Find([]string{"completion"})
	if err != nil {
		t.Fatalf("find completion: %v", err)
	}
	if len(completion.Commands()) == 0 {
		t.Fatal("expected completion to have per-shell subcommands")
	}
	for _, sub := range completion.Commands() {
		if !skipUpdateCheck(sub) {
			t.Errorf("expected update check to be skipped for %q", sub.CommandPath())
		}
	}

}

// --daemon is set so a skip-list miss returns true rather than being masked by
// the default config's autoLaunchDaemon being false.
func TestShouldAutoLaunchSkipsUIAndItsWatchAlias(t *testing.T) {
	root := NewRootCmd("v1.0.0", nil)
	for _, name := range []string{"ui", "watch"} {
		cmd, _, err := root.Find([]string{name})
		assert.NilError(t, err)
		assert.Assert(t, cmp.Equal(cmd.Name(), "ui"))
		err = cmd.ParseFlags([]string{"--daemon"})
		assert.NilError(t, err)
		assert.Check(t, !shouldAutoLaunch(cmd), "%q", name)
	}
}

func TestPrintUpdateNotice(t *testing.T) {
	newCmd := func(ch chan string) (*cobra.Command, *bytes.Buffer) {
		cmd := &cobra.Command{Use: "test"}
		var stderr bytes.Buffer
		cmd.SetErr(&stderr)
		ctx := context.Background()
		if ch != nil {
			ctx = context.WithValue(ctx, updateCheckKey{}, ch)
		}
		cmd.SetContext(ctx)
		return cmd, &stderr
	}

	t.Run("prints when a newer version is already available", func(t *testing.T) {
		ch := make(chan string, 1)
		ch <- "v9.9.9"
		cmd, stderr := newCmd(ch)

		printUpdateNotice(cmd)

		if !strings.Contains(stderr.String(), "v9.9.9") {
			t.Errorf("expected notice mentioning v9.9.9, got %q", stderr.String())
		}
	})

	t.Run("shows the running version and links the release notes", func(t *testing.T) {
		orig := version.Value
		version.Value = "1.2.3" // the ldflags form: no leading "v"
		t.Cleanup(func() { version.Value = orig })

		ch := make(chan string, 1)
		ch <- "v9.9.9"
		cmd, stderr := newCmd(ch)

		printUpdateNotice(cmd)

		for _, want := range []string{
			"v1.2.3 → v9.9.9",
			"https://github.com/CircleCI-Public/chunk-cli/releases/tag/v9.9.9",
		} {
			if !strings.Contains(stderr.String(), want) {
				t.Errorf("expected notice to contain %q, got %q", want, stderr.String())
			}
		}
	})

	// A fetch still in flight must not hold up the command: the check claims
	// its cache window before the request, so the notice lands on a later run.
	t.Run("does not wait on a check still in flight", func(t *testing.T) {
		cmd, stderr := newCmd(make(chan string, 1))

		done := make(chan struct{})
		go func() {
			printUpdateNotice(cmd)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("printUpdateNotice blocked on a pending check")
		}

		if stderr.String() != "" {
			t.Errorf("expected no output, got %q", stderr.String())
		}
	})

	t.Run("prints nothing when up to date", func(t *testing.T) {
		ch := make(chan string, 1)
		ch <- ""
		cmd, stderr := newCmd(ch)

		printUpdateNotice(cmd)

		if stderr.String() != "" {
			t.Errorf("expected no output, got %q", stderr.String())
		}
	})

	t.Run("prints nothing when the check never started", func(t *testing.T) {
		cmd, stderr := newCmd(nil)

		printUpdateNotice(cmd)

		if stderr.String() != "" {
			t.Errorf("expected no output, got %q", stderr.String())
		}
	})
}

func TestStartUpdateCheckRunsFactoryStepOnlyWithConfig(t *testing.T) {
	// This package's tests run in CI, where CI is set and the check would be off.
	t.Setenv(config.EnvCI, "")
	t.Setenv(config.EnvChunkNoUpdateCheck, "")

	const stored = "1.0.1-test"
	newServer := func(t *testing.T) *fakereleases.Server {
		t.Helper()
		return fakereleases.New(t, stored, "linux", "amd64", fakefactory.Script())
	}
	// A stored factory at the published version, and a due check.
	newConfig := func(t *testing.T, srv *fakereleases.Server) *factorybin.Config {
		t.Helper()
		cfg := &factorybin.Config{
			ReleasesURL: srv.URL, Dir: t.TempDir(), StateDir: t.TempDir(), OS: "linux", Arch: "amd64",
		}
		err := factorybin.Install(context.Background(), *cfg, stored)
		assert.NilError(t, err)
		return cfg
	}
	newCmd := func() (*cobra.Command, *bytes.Buffer) {
		cmd := &cobra.Command{Use: "test"}
		var stderr bytes.Buffer
		cmd.SetErr(&stderr)
		cmd.SetContext(context.Background())
		return cmd, &stderr
	}
	// chunk's own check reports back on the channel in the context.
	chunkResult := func(t *testing.T, cmd *cobra.Command) string {
		t.Helper()
		ch, ok := cmd.Context().Value(updateCheckKey{}).(chan string)
		assert.Assert(t, ok, "chunk's own check did not start")
		select {
		case got := <-ch:
			return got
		case <-time.After(5 * time.Second):
			t.Fatal("chunk's own check never finished")
			return ""
		}
	}
	releaseRequests := func(srv *fakereleases.Server) int {
		n := 0
		for _, p := range srv.Paths() {
			if p == "/release.txt" {
				n++
			}
		}
		return n
	}

	t.Run("a nil config makes no request", func(t *testing.T) {
		srv := newServer(t)
		_ = newConfig(t, srv)
		before := len(srv.Paths())
		cmd, _ := newCmd()

		startUpdateCheck(cmd, nil)
		got := chunkResult(t, cmd)
		assert.Check(t, cmp.Equal(got, ""))
		assert.Check(t, cmp.Equal(len(srv.Paths()), before))
	})

	t.Run("a config runs the daily check", func(t *testing.T) {
		srv := newServer(t)
		cfg := newConfig(t, srv)
		cmd, stderr := newCmd()

		startUpdateCheck(cmd, cfg)
		got := chunkResult(t, cmd)
		assert.Check(t, cmp.Equal(got, ""))
		// The factory step is its own goroutine; it records the check last.
		deadline := time.Now().Add(5 * time.Second)
		for upgrade.FactoryCheckDue(cfg.StateDir) && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		assert.Check(t, cmp.Equal(releaseRequests(srv), 1))
		assert.Check(t, cmp.Equal(stderr.String(), ""), "already current: nothing printed")
	})

	t.Run("a config with no directories does nothing and the command still succeeds", func(t *testing.T) {
		srv := newServer(t)
		_ = newConfig(t, srv)
		before := len(srv.Paths())
		cfg := &factorybin.Config{ReleasesURL: srv.URL, OS: "linux", Arch: "amd64"}
		cmd, _ := newCmd()

		startUpdateCheck(cmd, cfg)
		got := chunkResult(t, cmd)
		assert.Check(t, cmp.Equal(got, ""))
		// The goroutine's own call, run synchronously.
		err := factorybin.CheckDaily(cmd.Context(), *cfg, cmd.ErrOrStderr())
		assert.NilError(t, err)
		assert.Check(t, cmp.Equal(len(srv.Paths()), before))
	})
}

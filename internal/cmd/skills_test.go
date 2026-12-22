package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/ui"
)

// stubPromptAgents replaces the agents prompt for the duration of a test.
func stubPromptAgents(t *testing.T, fn func(choices, detected []string) ([]string, error)) {
	t.Helper()
	orig := promptAgents
	promptAgents = fn
	t.Cleanup(func() { promptAgents = orig })
}

// runSkillInstall runs `skill install` with args in dir, which is both the
// working directory and HOME, and returns its stdout.
func runSkillInstall(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	t.Chdir(dir)
	t.Setenv(config.EnvHome, dir)
	t.Setenv(config.EnvXDGConfigHome, "")

	cmd := newSkillInstallCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(append([]string{}, args...))
	err := cmd.Execute()
	return ansi.Strip(out.String()), err
}

func TestSkillInstallAsksForAgents(t *testing.T) {
	for _, tc := range []struct {
		name         string
		args         []string
		existing     []string
		answer       []string
		wantChoices  []string
		wantDetected []string
		wantOut      []string
		notWantOut   []string
	}{
		{
			name:         "project scope offers every agent",
			existing:     []string{".claude"},
			answer:       []string{"codex"},
			wantChoices:  []string{"claude", "codex", "opencode"},
			wantDetected: []string{"claude"},
			wantOut:      []string{"codex: installed chunk-review"},
			notWantOut:   []string{"claude:"},
		},
		{
			name:         "user scope offers only agents that are set up",
			args:         []string{"--user"},
			existing:     []string{".claude", ".agents"},
			answer:       []string{"claude"},
			wantChoices:  []string{"claude", "codex"},
			wantDetected: []string{"claude", "codex"},
			wantOut:      []string{"claude: installed chunk-review"},
			notWantOut:   []string{"codex:"},
		},
		{
			name:       "user scope with no agent set up asks nothing",
			args:       []string{"--user"},
			wantOut:    []string{"claude: skipped", "codex: skipped", "opencode: skipped"},
			notWantOut: []string{"installed chunk"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, d := range tc.existing {
				err := os.MkdirAll(filepath.Join(dir, d), 0o755)
				assert.NilError(t, err)
			}
			var choices, detected []string
			stubPromptAgents(t, func(c, d []string) ([]string, error) {
				choices, detected = c, d
				return tc.answer, nil
			})

			out, err := runSkillInstall(t, dir, append([]string{}, tc.args...)...)
			assert.NilError(t, err)
			assert.Check(t, cmp.DeepEqual(choices, tc.wantChoices))
			assert.Check(t, cmp.DeepEqual(detected, tc.wantDetected))
			for _, s := range tc.wantOut {
				assert.Check(t, cmp.Contains(out, s))
			}
			for _, s := range tc.notWantOut {
				assert.Check(t, !bytes.Contains([]byte(out), []byte(s)), "output has %q: %s", s, out)
			}
		})
	}

	t.Run("cancelling installs nothing", func(t *testing.T) {
		dir := t.TempDir()
		stubPromptAgents(t, func(_, _ []string) ([]string, error) { return nil, ui.ErrCancelled })

		_, err := runSkillInstall(t, dir)
		var ue *userError
		assert.Assert(t, errors.As(err, &ue), "error: %v", err)
		assert.Check(t, cmp.Equal(ue.UserMessage(), "No skills installed."))
		entries, readErr := os.ReadDir(dir)
		assert.NilError(t, readErr)
		assert.Check(t, cmp.Len(entries, 0))
	})
}

func TestSkillInstallJSONNeverPrompts(t *testing.T) {
	stubPromptAgents(t, func(_, _ []string) ([]string, error) {
		t.Error("prompted with --json")
		return nil, nil
	})

	_, err := runSkillInstall(t, t.TempDir(), "--json")
	assert.Check(t, cmp.ErrorIs(err, ui.ErrNoTTY))
}

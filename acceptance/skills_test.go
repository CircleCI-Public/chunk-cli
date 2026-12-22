package acceptance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/chunk-cli/internal/testing/env"
)

// skillNames lists every skill that "chunk skill install" installs.
var skillNames = []string{
	"chunk-review",
	"chunk-testing-gaps",
	"chunk-sidecar",
	"chunk-environment-setup",
	"debug-ci-failures",
}

func TestSkillsInstall(t *testing.T) {
	env := testenv.NewTestEnv(t)

	claudeDir := filepath.Join(env.HomeDir, ".claude")
	err := os.MkdirAll(claudeDir, 0o755)
	assert.NilError(t, err)

	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude"}, env, env.HomeDir)

	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	// Claude skills should be installed.
	assert.Assert(t, strings.Contains(combined, "claude:"),
		"expected per-agent output for claude, got: %s", combined)

	for _, name := range skillNames {
		skillFile := filepath.Join(claudeDir, "skills", name, "SKILL.md")
		info, err := os.Stat(skillFile)
		assert.NilError(t, err, "expected skill %s to exist", name)
		assert.Assert(t, info.Size() > 0, "expected skill %s to be non-empty", name)
	}

	content, err := os.ReadFile(filepath.Join(claudeDir, "skills", "chunk-environment-setup", "SKILL.md"))
	assert.NilError(t, err)
	assert.Check(t, strings.HasPrefix(string(content), "---\n"), "frontmatter")
	for _, s := range []string{"first time sidecar", "set up chunk sidecar", "set up a factory environment", "Bash(chunk sidecar:*)", "Bash(chunk factory environment:*)"} {
		assert.Check(t, cmp.Contains(string(content), s), "frontmatter missing %q", s)
	}
}

func TestSkillsInstallSkipsUnavailableAgent(t *testing.T) {
	env := testenv.NewTestEnv(t)

	// Only create .claude, not .agents.
	claudeDir := filepath.Join(env.HomeDir, ".claude")
	assert.NilError(t, os.MkdirAll(claudeDir, 0o755))

	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude,codex"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "codex: skipped"),
		"expected codex skipped message, got: %s", combined)

	// .agents dir should not have been created.
	_, err := os.Stat(filepath.Join(env.HomeDir, ".agents", "skills"))
	assert.Assert(t, os.IsNotExist(err), "should not create .agents/skills")
}

func TestSkillsInstallUpToDate(t *testing.T) {
	env := testenv.NewTestEnv(t)
	claudeDir := filepath.Join(env.HomeDir, ".claude")
	assert.NilError(t, os.MkdirAll(claudeDir, 0o755))

	// First install.
	binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude"}, env, env.HomeDir)

	// Second install should show "up to date".
	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "up to date"),
		"expected up-to-date message on second install, got: %s", combined)
}

func TestSkillsList(t *testing.T) {
	env := testenv.NewTestEnv(t)

	result := binary.RunCLI(t, []string{"skill", "list", "--user"}, env, env.HomeDir)

	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "chunk-review"),
		"expected 'chunk-review' in output, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "chunk-testing-gaps"),
		"expected 'chunk-testing-gaps' in output, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "debug-ci-failures"),
		"expected 'debug-ci-failures' in output, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "chunk-sidecar"),
		"expected 'chunk-sidecar' in output, got: %s", combined)
	assert.Check(t, cmp.Contains(combined, "chunk-environment-setup"))
	// Should show per-agent status.
	assert.Assert(t, strings.Contains(combined, "claude:"),
		"expected per-agent status for claude, got: %s", combined)
}

func TestSkillsListShowsDescriptions(t *testing.T) {
	env := testenv.NewTestEnv(t)

	result := binary.RunCLI(t, []string{"skill", "list", "--user"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0)

	combined := result.Stdout + result.Stderr
	// Check for a fragment from one of the descriptions.
	assert.Assert(t, strings.Contains(combined, "mutation test"),
		"expected skill description in output, got: %s", combined)
	assert.Check(t, cmp.Contains(combined, "first time sidecar"))
}

func TestSkillsInstallCodexPath(t *testing.T) {
	env := testenv.NewTestEnv(t)

	// Only create .agents, not .claude.
	codexDir := filepath.Join(env.HomeDir, ".agents")
	assert.NilError(t, os.MkdirAll(codexDir, 0o755))

	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude,codex"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "codex:"),
		"expected per-agent output for codex, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "claude: skipped"),
		"expected claude skipped, got: %s", combined)

	for _, name := range skillNames {
		skillFile := filepath.Join(codexDir, "skills", name, "SKILL.md")
		info, err := os.Stat(skillFile)
		assert.NilError(t, err, "expected skill %s to exist under .agents", name)
		assert.Assert(t, info.Size() > 0, "expected skill %s to be non-empty", name)
	}
}

func TestSkillsInstallAllAgents(t *testing.T) {
	env := testenv.NewTestEnv(t)

	claudeDir := filepath.Join(env.HomeDir, ".claude")
	codexDir := filepath.Join(env.HomeDir, ".agents")
	opencodeDir := filepath.Join(env.HomeDir, ".config", "opencode")
	assert.NilError(t, os.MkdirAll(claudeDir, 0o755))
	assert.NilError(t, os.MkdirAll(codexDir, 0o755))
	assert.NilError(t, os.MkdirAll(opencodeDir, 0o755))

	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude,codex,opencode"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "claude:"),
		"expected per-agent output for claude, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "codex:"),
		"expected per-agent output for codex, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "opencode:"),
		"expected per-agent output for opencode, got: %s", combined)
	// None should be skipped.
	assert.Assert(t, !strings.Contains(combined, "skipped"),
		"expected no skipped agents, got: %s", combined)

	// Verify files exist under all agent dirs.
	for _, dir := range []string{claudeDir, codexDir, opencodeDir} {
		for _, name := range skillNames {
			skillFile := filepath.Join(dir, "skills", name, "SKILL.md")
			_, err := os.Stat(skillFile)
			assert.NilError(t, err, "expected skill %s under %s", name, dir)
		}
	}
}

func TestSkillsInstallOpencodePath(t *testing.T) {
	env := testenv.NewTestEnv(t)

	// Only create .config/opencode, not .claude or .agents.
	opencodeDir := filepath.Join(env.HomeDir, ".config", "opencode")
	assert.NilError(t, os.MkdirAll(opencodeDir, 0o755))

	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude,opencode"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "opencode:"),
		"expected per-agent output for opencode, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "claude: skipped"),
		"expected claude skipped, got: %s", combined)

	for _, name := range skillNames {
		skillFile := filepath.Join(opencodeDir, "skills", name, "SKILL.md")
		info, err := os.Stat(skillFile)
		assert.NilError(t, err, "expected skill %s to exist under .config/opencode", name)
		assert.Assert(t, info.Size() > 0, "expected skill %s to be non-empty", name)
	}
}

func TestSkillsInstallProjectScopeOpencodePath(t *testing.T) {
	env := testenv.NewTestEnv(t)
	projectDir := t.TempDir()

	result := binary.RunCLI(t, []string{"skill", "install", "--project", "--agent", "opencode"}, env, projectDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	// Project scope must use .opencode/skills, not .config/opencode/skills.
	for _, name := range skillNames {
		skillFile := filepath.Join(projectDir, ".opencode", "skills", name, "SKILL.md")
		info, err := os.Stat(skillFile)
		assert.NilError(t, err, "expected skill %s under .opencode", name)
		assert.Assert(t, info.Size() > 0, "expected skill %s to be non-empty", name)
	}

	_, err := os.Stat(filepath.Join(projectDir, ".config"))
	assert.Assert(t, os.IsNotExist(err), "project scope should not create .config/opencode")
}

func TestSkillsInstallOutdatedUpdate(t *testing.T) {
	env := testenv.NewTestEnv(t)
	claudeDir := filepath.Join(env.HomeDir, ".claude")
	assert.NilError(t, os.MkdirAll(claudeDir, 0o755))

	// First install.
	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "first install failed: %s", result.Stderr)

	// Tamper with one skill file to make it outdated.
	tampered := filepath.Join(claudeDir, "skills", "chunk-review", "SKILL.md")
	assert.NilError(t, os.WriteFile(tampered, []byte("tampered content"), 0o644))

	// Re-run install: should detect outdated and update.
	result = binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "updated"),
		"expected 'updated' message for tampered skill, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "chunk-review"),
		"expected chunk-review in update output, got: %s", combined)

	// Verify file content is restored (no longer tampered).
	restored, err := os.ReadFile(tampered)
	assert.NilError(t, err)
	assert.Assert(t, string(restored) != "tampered content",
		"expected content to be restored after update")
	assert.Assert(t, len(restored) > 100,
		"expected restored skill file to have substantial content, got %d bytes", len(restored))
}

func TestSkillsInstallNoAgentDirs(t *testing.T) {
	env := testenv.NewTestEnv(t)

	// Don't create .claude, .agents, or .config/opencode.
	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude,codex,opencode"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "claude: skipped"),
		"expected claude skipped, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "codex: skipped"),
		"expected codex skipped, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "opencode: skipped"),
		"expected opencode skipped, got: %s", combined)
}

func TestSkillsInstallHomeNotSet(t *testing.T) {
	env := testenv.NewTestEnv(t)
	env.HomeDir = ""

	result := binary.RunCLI(t, []string{"skill", "install", "--user"}, env, os.TempDir())
	assert.Assert(t, result.ExitCode != 0,
		"expected non-zero exit code when HOME is not set, got exit %d", result.ExitCode)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "HOME environment variable is not set"),
		"expected 'HOME environment variable is not set' error, got: %s", combined)
}

func TestSkillsListStateLabels(t *testing.T) {
	env := testenv.NewTestEnv(t)
	claudeDir := filepath.Join(env.HomeDir, ".claude")
	assert.NilError(t, os.MkdirAll(claudeDir, 0o755))

	// Before install: .claude exists so skills should show "missing".
	result := binary.RunCLI(t, []string{"skill", "list", "--user"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0)
	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "missing"),
		"expected 'missing' state before install, got: %s", combined)

	// .agents does not exist, so codex should show "n/a".
	assert.Assert(t, strings.Contains(combined, "n/a"),
		"expected 'n/a' for codex (not installed), got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "codex:"),
		"expected codex agent in list output, got: %s", combined)

	// Install skills.
	result = binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "install failed: %s", result.Stderr)

	// After install: skills should show "current".
	result = binary.RunCLI(t, []string{"skill", "list", "--user"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0)
	combined = result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "current"),
		"expected 'current' state after install, got: %s", combined)

	// Tamper one skill to create "outdated" state.
	tampered := filepath.Join(claudeDir, "skills", "chunk-review", "SKILL.md")
	assert.NilError(t, os.WriteFile(tampered, []byte("tampered"), 0o644))

	result = binary.RunCLI(t, []string{"skill", "list", "--user"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0)
	combined = result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "outdated"),
		"expected 'outdated' state for tampered skill, got: %s", combined)
}

func TestSkillsListMixedStates(t *testing.T) {
	env := testenv.NewTestEnv(t)
	claudeDir := filepath.Join(env.HomeDir, ".claude")
	assert.NilError(t, os.MkdirAll(claudeDir, 0o755))

	// Install all skills first.
	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "install failed: %s", result.Stderr)

	// Tamper one skill to make it outdated.
	tampered := filepath.Join(claudeDir, "skills", "chunk-review", "SKILL.md")
	assert.NilError(t, os.WriteFile(tampered, []byte("tampered"), 0o644))

	// Delete another skill entirely to make it missing.
	assert.NilError(t, os.RemoveAll(filepath.Join(claudeDir, "skills", "debug-ci-failures")))

	// List should show current, outdated, and missing.
	result = binary.RunCLI(t, []string{"skill", "list", "--user"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0)
	combined := result.Stdout + result.Stderr

	assert.Assert(t, strings.Contains(combined, "current"),
		"expected 'current' for untouched skill, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "outdated"),
		"expected 'outdated' for tampered skill, got: %s", combined)
	assert.Assert(t, strings.Contains(combined, "missing"),
		"expected 'missing' for deleted skill, got: %s", combined)
}

func TestSkillsInstallDefaultScopeIsProject(t *testing.T) {
	env := testenv.NewTestEnv(t)
	projectDir := t.TempDir()

	// No --scope flag: should behave identically to --scope project.
	result := binary.RunCLI(t, []string{"skill", "install", "--agent", "claude"}, env, projectDir)

	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	for _, name := range skillNames {
		skillFile := filepath.Join(projectDir, ".claude", "skills", name, "SKILL.md")
		info, err := os.Stat(skillFile)
		assert.NilError(t, err, "expected default-scope skill %s to exist at %s", name, skillFile)
		assert.Assert(t, info.Size() > 0, "expected default-scope skill %s to be non-empty", name)
	}

	// Nothing should land in the user's home dir.
	_, err := os.Stat(filepath.Join(env.HomeDir, ".claude", "skills"))
	assert.Assert(t, os.IsNotExist(err), "default install should not touch user home skills dir")
}

func TestSkillsInstallProjectScope(t *testing.T) {
	env := testenv.NewTestEnv(t)
	projectDir := t.TempDir()

	// Project scope requires no pre-existing agent dirs.
	result := binary.RunCLI(t, []string{"skill", "install", "--project", "--agent", "claude"}, env, projectDir)

	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "claude:"),
		"expected per-agent output for claude, got: %s", combined)

	// Skills should be installed into the project dir, not the home dir.
	for _, name := range skillNames {
		skillFile := filepath.Join(projectDir, ".claude", "skills", name, "SKILL.md")
		info, err := os.Stat(skillFile)
		assert.NilError(t, err, "expected project-scope skill %s to exist at %s", name, skillFile)
		assert.Assert(t, info.Size() > 0, "expected project-scope skill %s to be non-empty", name)
	}

	// Nothing should be installed in the user's home dir.
	_, err := os.Stat(filepath.Join(env.HomeDir, ".claude", "skills"))
	assert.Assert(t, os.IsNotExist(err), "project-scope install should not touch user home skills dir")
}

func TestSkillsInstallProjectScopeUpToDate(t *testing.T) {
	env := testenv.NewTestEnv(t)
	projectDir := t.TempDir()

	// First install.
	binary.RunCLI(t, []string{"skill", "install", "--project", "--agent", "claude"}, env, projectDir)

	// Second install should show "up to date".
	result := binary.RunCLI(t, []string{"skill", "install", "--project", "--agent", "claude"}, env, projectDir)
	assert.Equal(t, result.ExitCode, 0)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "up to date"),
		"expected up-to-date message on second project-scope install, got: %s", combined)
}

func TestSkillsInstallProjectScopeNotIsolatedFromUserScope(t *testing.T) {
	env := testenv.NewTestEnv(t)
	projectDir := t.TempDir()

	// Install user-scope into home dir.
	claudeDir := filepath.Join(env.HomeDir, ".claude")
	assert.NilError(t, os.MkdirAll(claudeDir, 0o755))
	binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude"}, env, env.HomeDir)

	// Install project-scope from a different dir.
	result := binary.RunCLI(t, []string{"skill", "install", "--project", "--agent", "claude"}, env, projectDir)
	assert.Equal(t, result.ExitCode, 0, "project-scope install failed: %s", result.Stderr)

	// Both locations should have skills.
	for _, name := range []string{"chunk-review", "chunk-testing-gaps"} {
		userFile := filepath.Join(claudeDir, "skills", name, "SKILL.md")
		projectFile := filepath.Join(projectDir, ".claude", "skills", name, "SKILL.md")
		_, err := os.Stat(userFile)
		assert.NilError(t, err, "expected user-scope skill %s to still exist", name)
		_, err = os.Stat(projectFile)
		assert.NilError(t, err, "expected project-scope skill %s to exist", name)
	}
}

func TestSkillsListProjectScope(t *testing.T) {
	env := testenv.NewTestEnv(t)
	projectDir := t.TempDir()

	// Before install: project scope agents are always shown as available.
	result := binary.RunCLI(t, []string{"skill", "list", "--project"}, env, projectDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "claude:"),
		"expected per-agent status for claude, got: %s", combined)
	// Skills not yet installed should be missing.
	assert.Assert(t, strings.Contains(combined, "missing"),
		"expected 'missing' state before project-scope install, got: %s", combined)

	// Install and re-list.
	binary.RunCLI(t, []string{"skill", "install", "--project", "--agent", "claude"}, env, projectDir)

	result = binary.RunCLI(t, []string{"skill", "list", "--project"}, env, projectDir)
	assert.Equal(t, result.ExitCode, 0)
	combined = result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "current"),
		"expected 'current' state after project-scope install, got: %s", combined)
}

func TestSkillsInstallMutuallyExclusiveFlags(t *testing.T) {
	env := testenv.NewTestEnv(t)

	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--project"}, env, env.HomeDir)
	assert.Assert(t, result.ExitCode != 0,
		"expected non-zero exit when --user and --project both set, got: %d", result.ExitCode)

	combined := result.Stdout + result.Stderr
	assert.Assert(t, strings.Contains(combined, "mutually exclusive"),
		"expected 'mutually exclusive' error, got: %s", combined)
}

// TestSkillsListNoFlagsDefaultsToProjectScope verifies that "chunk skill list" with no
// flags resolves to project scope (i.e. uses the working directory, not the user home).
// A regression in resolveScope for the list subcommand would cause it to use user scope,
// which would show "n/a" for agents whose config dirs do not exist in the home dir,
// rather than "missing" (agents are always available in project scope).
func TestSkillsListNoFlagsDefaultsToProjectScope(t *testing.T) {
	env := testenv.NewTestEnv(t)
	projectDir := t.TempDir()

	// No agent dirs exist in either the project dir or the user home dir.
	// In project scope: agents are always available, so skills should show "missing".
	// In user scope:    agents would show "n/a" because ~/.claude and ~/.agents do not exist.
	result := binary.RunCLI(t, []string{"skill", "list"}, env, projectDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr

	// Project scope always treats agents as available — "n/a" would indicate user scope.
	assert.Assert(t, !strings.Contains(combined, "n/a"),
		"expected no 'n/a' entries — project scope always shows agents as available, got: %s", combined)

	// Skills not yet installed should appear as missing.
	assert.Assert(t, strings.Contains(combined, "missing"),
		"expected 'missing' state for uninstalled skills under project scope, got: %s", combined)

	// The claude agent entry must be present.
	assert.Assert(t, strings.Contains(combined, "claude:"),
		"expected claude agent in list output, got: %s", combined)

	// Install skills into the project dir using --project, then re-list with no flags.
	result = binary.RunCLI(t, []string{"skill", "install", "--project", "--agent", "claude"}, env, projectDir)
	assert.Equal(t, result.ExitCode, 0, "project install failed: %s", result.Stderr)

	result = binary.RunCLI(t, []string{"skill", "list"}, env, projectDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
	combined = result.Stdout + result.Stderr

	// After installing into the project dir, the no-flag list should see those skills as "current".
	assert.Assert(t, strings.Contains(combined, "current"),
		"expected 'current' state after project-scope install when listing with no flags, got: %s", combined)

	// Nothing should have been installed in the user home dir.
	_, err := os.Stat(filepath.Join(env.HomeDir, ".claude", "skills"))
	assert.Assert(t, os.IsNotExist(err),
		"default list should not have touched user home skills dir")
}

func TestSkillsInstallAgentFlag(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		wantDirs []string
		wantExit int
		wantErr  string
	}{
		{
			name:     "only the named agent",
			args:     []string{"--agent", "codex"},
			wantDirs: []string{".agents"},
		},
		{
			name:     "comma-separated and repeated",
			args:     []string{"--agent", "claude,claude", "--agent", "opencode"},
			wantDirs: []string{".claude", ".opencode"},
		},
		{
			name:     "unknown agent",
			args:     []string{"--agent", "claude,cursor"},
			wantExit: 2,
			wantErr:  `Unknown agent "cursor".`,
		},
		{
			name:     "empty value",
			args:     []string{"--agent", ""},
			wantExit: 2,
			wantErr:  "Supported agents: claude, codex, opencode.",
		},
		{
			name:     "no flag and no terminal",
			wantExit: 2,
			wantErr:  "Pass --agent with one or more of: claude, codex, opencode.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testenv.NewTestEnv(t)
			projectDir := t.TempDir()

			result := binary.RunCLI(t, append([]string{"skill", "install"}, tc.args...), env, projectDir)
			assert.Check(t, cmp.Equal(result.ExitCode, tc.wantExit), "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
			assert.Check(t, cmp.Contains(result.Stderr, tc.wantErr))

			entries, err := os.ReadDir(projectDir)
			assert.NilError(t, err)
			var dirs []string
			for _, e := range entries {
				dirs = append(dirs, e.Name())
			}
			assert.Check(t, cmp.DeepEqual(dirs, tc.wantDirs))
			for _, dir := range tc.wantDirs {
				_, err := os.Stat(filepath.Join(projectDir, dir, "skills", "chunk-review", "SKILL.md"))
				assert.Check(t, err)
			}
		})
	}
}

func TestSkillsInstallLeavesOtherAgentsAlone(t *testing.T) {
	env := testenv.NewTestEnv(t)
	projectDir := t.TempDir()

	result := binary.RunCLI(t, []string{"skill", "install", "--agent", "claude"}, env, projectDir)
	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	edited := filepath.Join(projectDir, ".claude", "skills", "chunk-review", "SKILL.md")
	err := os.WriteFile(edited, []byte("edited"), 0o644)
	assert.NilError(t, err)

	result = binary.RunCLI(t, []string{"skill", "install", "--agent", "codex"}, env, projectDir)
	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stdout, "codex: installed chunk-review"))
	assert.Check(t, !strings.Contains(result.Stdout, "claude:"), result.Stdout)
	got, err := os.ReadFile(edited)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(string(got), "edited"))
}

func TestSkillsInstallAgentFlagJSON(t *testing.T) {
	env := testenv.NewTestEnv(t)

	result := binary.RunCLI(t, []string{"skill", "install", "--json", "--agent", "codex"}, env, t.TempDir())
	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)

	var got []map[string]any
	err := json.Unmarshal([]byte(result.Stdout), &got)
	assert.NilError(t, err, result.Stdout)
	assert.Assert(t, cmp.Len(got, 1))
	assert.Check(t, cmp.Equal(got[0]["agent"], "codex"))
	assert.Check(t, cmp.Equal(got[0]["skipped"], false))
	assert.Check(t, cmp.Contains(got[0]["installed"], "chunk-review"))
	assert.Check(t, cmp.Len(got[0]["updated"], 0))
}

func TestSkillsInstallUserScopeNeedsAgentFlag(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing []string
	}{
		{
			name:     "claude set up",
			existing: []string{".claude"},
		},
		{
			name: "no agent set up",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testenv.NewTestEnv(t)
			for _, dir := range tc.existing {
				err := os.MkdirAll(filepath.Join(env.HomeDir, dir), 0o755)
				assert.NilError(t, err)
			}

			result := binary.RunCLI(t, []string{"skill", "install", "--user"}, env, t.TempDir())
			assert.Check(t, cmp.Equal(result.ExitCode, 2), "stdout: %s", result.Stdout)
			assert.Check(t, cmp.Contains(result.Stderr, "Pass --agent with one or more of: claude, codex, opencode."))
			for _, dir := range []string{".claude", ".agents", filepath.Join(".config", "opencode")} {
				_, err := os.Stat(filepath.Join(env.HomeDir, dir, "skills"))
				assert.Check(t, os.IsNotExist(err), "%s/skills was written", dir)
			}
		})
	}
}

// An install over an older chunk's skills removes the renamed setup skill, so
// the old and the new do not both answer "set up chunk sidecar".
func TestSkillsInstallRemovesTheRenamedSetupSkill(t *testing.T) {
	env := testenv.NewTestEnv(t)
	old := filepath.Join(env.HomeDir, ".claude", "skills", "chunk-sidecar-setup")
	err := os.MkdirAll(old, 0o755)
	assert.NilError(t, err)
	err = os.WriteFile(filepath.Join(old, "SKILL.md"), []byte("---\nname: chunk-sidecar-setup\ndescription: old\n---\n"), 0o644)
	assert.NilError(t, err)

	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude"}, env, env.HomeDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stdout, "claude: removed chunk-sidecar-setup"))
	_, err = os.Stat(old)
	assert.Check(t, os.IsNotExist(err))
}

// An agent whose only change is a removal does not say everything is up to date.
func TestSkillsInstallReportsRemovalOnly(t *testing.T) {
	env := testenv.NewTestEnv(t)
	err := os.MkdirAll(filepath.Join(env.HomeDir, ".claude"), 0o755)
	assert.NilError(t, err)
	first := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude"}, env, env.HomeDir)
	assert.Equal(t, first.ExitCode, 0, "stderr: %s", first.Stderr)

	old := filepath.Join(env.HomeDir, ".claude", "skills", "chunk-sidecar-setup")
	err = os.MkdirAll(old, 0o755)
	assert.NilError(t, err)
	err = os.WriteFile(filepath.Join(old, "SKILL.md"), []byte("---\nname: chunk-sidecar-setup\n---\n"), 0o644)
	assert.NilError(t, err)

	result := binary.RunCLI(t, []string{"skill", "install", "--user", "--agent", "claude"}, env, env.HomeDir)

	assert.Equal(t, result.ExitCode, 0, "stderr: %s", result.Stderr)
	assert.Check(t, cmp.Contains(result.Stdout, "claude: removed chunk-sidecar-setup"))
	assert.Check(t, !strings.Contains(result.Stdout, "claude: all skills up to date"), "stdout: %s", result.Stdout)
}

package acceptance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/binary"
	testenv "github.com/CircleCI-Public/chunk-cli/internal/testing/env"
	"github.com/CircleCI-Public/chunk-cli/internal/testing/gitrepo"
)

func TestConfigSetAndShow(t *testing.T) {
	env := testenv.NewTestEnv(t)

	setResult := binary.RunCLI(t, []string{"config", "set", "model", "claude-haiku-4-5-20251001"}, env, env.HomeDir)
	assert.Equal(t, setResult.ExitCode, 0, "config set failed\nstdout: %s\nstderr: %s", setResult.Stdout, setResult.Stderr)

	showResult := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, showResult.ExitCode, 0, "config show failed\nstdout: %s\nstderr: %s", showResult.Stdout, showResult.Stderr)

	combined := showResult.Stdout + showResult.Stderr
	assert.Check(t, cmp.Contains(combined, "claude-haiku-4-5-20251001"),
		"expected config show to contain model name")
}

func TestConfigShowDefaults(t *testing.T) {
	env := testenv.NewTestEnv(t)

	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)

	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "claude-sonnet-4-6"),
		"expected default model value in config show")
	assert.Check(t, cmp.Contains(combined, "Default"),
		"expected '(Default)' source annotation")
}

// anthropicAPIKey last 4 chars shown, not first 4
func TestConfigShowMasksLastFourChars(t *testing.T) {
	env := testenv.NewTestEnv(t)
	env.AnthropicKey = "sk-ant-api03-AAAA-middle-ZZZZ"

	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "ZZZZ"),
		"expected last 4 chars of API key to be visible")
	assert.Check(t, !strings.Contains(combined, "sk-a"),
		"expected first chars of API key to be masked, got: %s", combined)
}

// API key stored in config file (no env var) is resolved and shown
func TestConfigShowFromConfigFile(t *testing.T) {
	env := testenv.NewTestEnv(t)
	env.AnthropicKey = "" // no env var

	t.Setenv("XDG_CONFIG_HOME", filepath.Join(env.HomeDir, ".config"))
	err := config.Save(config.UserConfig{AnthropicAPIKey: "sk-ant-stored-key-ZZZZ"})
	assert.NilError(t, err)

	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "Config file ("),
		"expected apiKey source to include config file path")
	assert.Check(t, cmp.Contains(combined, "ZZZZ"),
		"expected last 4 chars of stored key visible")
}

// config show must not display analyzeModel or promptModel
func TestConfigShowNoModelConstants(t *testing.T) {
	env := testenv.NewTestEnv(t)

	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, !strings.Contains(combined, "analyzeModel"),
		"analyzeModel should not appear in config show, got: %s", combined)
	assert.Check(t, !strings.Contains(combined, "promptModel"),
		"promptModel should not appear in config show, got: %s", combined)
}

// config set rejects invalid keys
func TestConfigSetInvalidKey(t *testing.T) {
	env := testenv.NewTestEnv(t)

	result := binary.RunCLI(t, []string{"config", "set", "badkey", "somevalue"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 1, "expected exit code 1 for invalid key\nstdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t,
		strings.Contains(combined, "Unknown config key") || strings.Contains(combined, "not a recognized"),
		"expected error about invalid key, got: %s", combined)
}

// verify config file permissions are 0o600 and dir is 0o700
func TestConfigFilePermissions(t *testing.T) {
	env := testenv.NewTestEnv(t)

	result := binary.RunCLI(t, []string{"config", "set", "model", "test-model"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "config set failed\nstdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	configDir := filepath.Join(env.HomeDir, ".config", "chunk")
	configFile := filepath.Join(configDir, "config.json")

	dirInfo, err := os.Stat(configDir)
	assert.NilError(t, err, "config dir should exist at %s", configDir)
	dirPerm := dirInfo.Mode().Perm()
	assert.Check(t, cmp.Equal(dirPerm, os.FileMode(0o700)))

	fileInfo, err := os.Stat(configFile)
	assert.NilError(t, err, "config file should exist at %s", configFile)
	filePerm := fileInfo.Mode().Perm()
	assert.Check(t, cmp.Equal(filePerm, os.FileMode(0o600)))
}

func TestConfigShowModelFromEnvVar(t *testing.T) {
	env := testenv.NewTestEnv(t)
	env.Extra["CODE_REVIEW_CLI_MODEL"] = "claude-test-env-model"

	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "claude-test-env-model"),
		"expected model from env var")
	assert.Check(t, cmp.Contains(combined, "Environment variable"),
		"expected 'Environment variable' source")
}

func TestConfigShowAPIKeyEnvPrecedenceOverFile(t *testing.T) {
	env := testenv.NewTestEnv(t)

	t.Setenv("XDG_CONFIG_HOME", filepath.Join(env.HomeDir, ".config"))
	err := config.Save(config.UserConfig{AnthropicAPIKey: "sk-ant-file-key-FILE"})
	assert.NilError(t, err)

	env.AnthropicKey = "sk-ant-env-key-ENVK"
	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "ENVK"),
		"expected env key last 4 chars")
	assert.Check(t, !strings.Contains(combined, "FILE"),
		"file key should not appear when env var is set, got: %s", combined)
	assert.Check(t, cmp.Contains(combined, "Environment variable"),
		"expected env var source")
}

func TestConfigShowModelEnvPrecedenceOverFile(t *testing.T) {
	env := testenv.NewTestEnv(t)

	setResult := binary.RunCLI(t, []string{"config", "set", "model", "file-model"}, env, env.HomeDir)
	assert.Equal(t, setResult.ExitCode, 0, "config set failed")

	env.Extra["CODE_REVIEW_CLI_MODEL"] = "env-model"
	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "env-model"),
		"expected env model")
	assert.Check(t, !strings.Contains(combined, "file-model"),
		"file model should not appear when env var is set, got: %s", combined)
	assert.Check(t, !strings.Contains(combined, "Default"),
		"default source should not appear, got: %s", combined)
	assert.Check(t, cmp.Contains(combined, "Environment variable"),
		"expected env var source")
}

// --- Precedence tests: env > config file (remaining providers) ---

func TestConfigShowCircleCITokenEnvPrecedenceOverFile(t *testing.T) {
	env := testenv.NewTestEnv(t)
	env.CircleToken = "" // clear default

	t.Setenv("XDG_CONFIG_HOME", filepath.Join(env.HomeDir, ".config"))
	err := config.Save(config.UserConfig{CircleCIToken: "file-circle-token-FILE"})
	assert.NilError(t, err)

	env.CircleToken = "env-circle-token-ENVT"
	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "ENVT"),
		"expected env token last 4 chars")
	assert.Check(t, !strings.Contains(combined, "FILE"),
		"file token should not appear when env var is set, got: %s", combined)
	assert.Check(t, cmp.Contains(combined, "Environment variable"),
		"expected env var source")
}

func TestConfigShowCircleCITokenFromFile(t *testing.T) {
	env := testenv.NewTestEnv(t)
	env.CircleToken = "" // no env var

	t.Setenv("XDG_CONFIG_HOME", filepath.Join(env.HomeDir, ".config"))
	err := config.Save(config.UserConfig{CircleCIToken: "stored-circle-FTOK"})
	assert.NilError(t, err)

	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "FTOK"),
		"expected file token last 4 chars")
	assert.Check(t, cmp.Contains(combined, "Config file ("),
		"expected config file source to include path")
}

func TestConfigShowCircleTokenEnvPrecedenceOverCircleCIToken(t *testing.T) {
	env := testenv.NewTestEnv(t)
	env.CircleToken = "" // clear the default CIRCLE_TOKEN

	env.Extra["CIRCLE_TOKEN"] = "circle-token-CTOK"
	env.Extra["CIRCLECI_TOKEN"] = "circleci-token-CITK"

	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "CTOK"),
		"expected CIRCLE_TOKEN value")
	assert.Check(t, !strings.Contains(combined, "CITK"),
		"CIRCLECI_TOKEN should not win over CIRCLE_TOKEN, got: %s", combined)
	assert.Check(t, cmp.Contains(combined, "CIRCLE_TOKEN"),
		"expected CIRCLE_TOKEN source label")
}

func TestConfigShowGitHubTokenEnvPrecedenceOverFile(t *testing.T) {
	env := testenv.NewTestEnv(t)
	env.GithubToken = "" // clear default

	t.Setenv("XDG_CONFIG_HOME", filepath.Join(env.HomeDir, ".config"))
	err := config.Save(config.UserConfig{GitHubToken: "file-github-token-FILE"})
	assert.NilError(t, err)

	env.GithubToken = "env-github-token-ENVG"
	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "ENVG"),
		"expected env token last 4 chars")
	assert.Check(t, !strings.Contains(combined, "FILE"),
		"file token should not appear when env var is set, got: %s", combined)
	assert.Check(t, cmp.Contains(combined, "Environment variable"),
		"expected env var source")
}

func TestConfigShowGitHubTokenFromFile(t *testing.T) {
	env := testenv.NewTestEnv(t)
	env.GithubToken = "" // no env var

	t.Setenv("XDG_CONFIG_HOME", filepath.Join(env.HomeDir, ".config"))
	err := config.Save(config.UserConfig{GitHubToken: "stored-github-GHTK"})
	assert.NilError(t, err)

	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "GHTK"),
		"expected file token last 4 chars")
	assert.Check(t, cmp.Contains(combined, "Config file ("),
		"expected config file source to include path")
}

func TestConfigShowModelFileOverDefault(t *testing.T) {
	env := testenv.NewTestEnv(t)

	setResult := binary.RunCLI(t, []string{"config", "set", "model", "custom-file-model"}, env, env.HomeDir)
	assert.Equal(t, setResult.ExitCode, 0, "config set failed")

	result := binary.RunCLI(t, []string{"config", "show"}, env, env.HomeDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "custom-file-model"),
		"expected file model")
	assert.Check(t, !strings.Contains(combined, "Default"),
		"should not show Default source, got: %s", combined)
	assert.Check(t, cmp.Contains(combined, "user config"),
		"expected config file source")
}

func TestConfigSetMissingValue(t *testing.T) {
	env := testenv.NewTestEnv(t)

	// "config set model" with no value — cobra ExactArgs(2) should reject
	result := binary.RunCLI(t, []string{"config", "set", "model"}, env, env.HomeDir)
	assert.Assert(t, result.ExitCode != 0,
		"expected non-zero exit for missing value\nstdout: %s\nstderr: %s", result.Stdout, result.Stderr)
}

func TestConfigSetMissingKeyAndValue(t *testing.T) {
	env := testenv.NewTestEnv(t)

	// "config set" with no args — cobra ExactArgs(2) should reject
	result := binary.RunCLI(t, []string{"config", "set"}, env, env.HomeDir)
	assert.Assert(t, result.ExitCode != 0,
		"expected non-zero exit for missing args\nstdout: %s\nstderr: %s", result.Stdout, result.Stderr)
}

func TestConfigSetOrgID(t *testing.T) {
	workDir := gitrepo.SetupGitRepo(t, "test-org", "test-repo")
	env := testenv.NewTestEnv(t)

	setResult := binary.RunCLI(t, []string{"config", "set", "orgID", "org-xyz"}, env, workDir)
	assert.Equal(t, setResult.ExitCode, 0, "config set orgID failed\nstdout: %s\nstderr: %s", setResult.Stdout, setResult.Stderr)

	data, err := os.ReadFile(filepath.Join(workDir, ".chunk", "config.json"))
	assert.NilError(t, err)
	var cfg map[string]string
	err = json.Unmarshal(data, &cfg)
	assert.NilError(t, err)
	assert.Equal(t, cfg["orgID"], "org-xyz")
}

func TestConfigShowOrgIDFromProjectConfig(t *testing.T) {
	workDir := gitrepo.SetupGitRepo(t, "test-org", "test-repo")
	env := testenv.NewTestEnv(t)

	setResult := binary.RunCLI(t, []string{"config", "set", "orgID", "org-show-test"}, env, workDir)
	assert.Equal(t, setResult.ExitCode, 0, "config set orgID failed")

	showResult := binary.RunCLI(t, []string{"config", "show"}, env, workDir)
	assert.Equal(t, showResult.ExitCode, 0, "config show failed\nstdout: %s\nstderr: %s", showResult.Stdout, showResult.Stderr)

	combined := showResult.Stdout + showResult.Stderr
	assert.Check(t, cmp.Contains(combined, "org-show-test"))
	assert.Check(t, cmp.Contains(combined, "Project config"))
}

func TestConfigShowOrgIDEnvPrecedence(t *testing.T) {
	workDir := gitrepo.SetupGitRepo(t, "test-org", "test-repo")
	env := testenv.NewTestEnv(t)

	err := config.SaveProjectConfig(workDir, &config.ProjectConfig{OrgID: "org-from-file"})
	assert.NilError(t, err)

	env.Extra["CIRCLECI_ORG_ID"] = "org-from-env"
	result := binary.RunCLI(t, []string{"config", "show"}, env, workDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	combined := result.Stdout + result.Stderr
	assert.Check(t, cmp.Contains(combined, "org-from-env"))
	assert.Check(t, !strings.Contains(combined, "org-from-file"),
		"project orgID should not appear when env var is set, got: %s", combined)
	assert.Check(t, cmp.Contains(combined, "CIRCLECI_ORG_ID"))
}

// The point of these keys is that an agent can set them from a conversation
// rather than telling a developer to hand-edit JSON, so they are driven here
// the way an agent would drive them.
func TestConfigSetBackgroundValidationKeys(t *testing.T) {
	env := testenv.NewTestEnv(t)
	repoDir := gitrepo.SetupGitRepo(t, "test-org", "async-config")

	for _, args := range [][]string{
		{"config", "set", "asyncValidate", "auto"},
		{"config", "set", "asyncValidateMaxLines", "800"},
		{"config", "set", "asyncValidateBlocking", ".sql, db/../NOTICE"},
	} {
		result := binary.RunCLI(t, args, env, repoDir)
		if args[2] == "asyncValidateBlocking" {
			// A path is refused, and refused as a bad rule rather than as a
			// failure to write the file.
			assert.Assert(t, result.ExitCode != 0, "a path was accepted as a rule")
			assert.Check(t, cmp.Contains(result.Stdout+result.Stderr, "looks like a path"))
			continue
		}
		assert.Equal(t, result.ExitCode, 0, "%v failed\nstdout: %s\nstderr: %s", args, result.Stdout, result.Stderr)
	}

	result := binary.RunCLI(t, []string{"config", "set", "asyncValidateBlocking", ".sql,.tf"}, env, repoDir)
	assert.Equal(t, result.ExitCode, 0, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)

	data, err := os.ReadFile(filepath.Join(repoDir, ".chunk", "config.json"))
	assert.NilError(t, err)
	var cfg config.ProjectConfig
	assert.NilError(t, json.Unmarshal(data, &cfg))
	assert.Equal(t, cfg.AsyncValidate, config.AsyncValidateAuto)
	assert.Equal(t, cfg.AsyncValidateMaxLines, 800)
	assert.DeepEqual(t, cfg.AsyncValidateBlocking, []string{".sql", ".tf"})
}

// Compared as text, not parsed: the file is checked in to git, so a key that
// moves or a number that is rewritten shows up in somebody's diff.
func TestConfigUnset(t *testing.T) {
	for _, tc := range []struct {
		name       string
		key        string
		subdir     string // where to run, relative to the repo root
		before     string // "" means there is no config file
		after      string
		wantExit   int
		wantOutput string
	}{
		{
			name:       "keeps unknown keys and their order",
			key:        "validation.sidecarImage",
			before:     "{\n  \"stopHookMaxAttempts\": 3,\n  \"validation\": {\n    \"sidecarImage\": \"snap-123\"\n  },\n  \"orgID\": \"org-xyz\"\n}\n",
			after:      "{\n  \"stopHookMaxAttempts\": 3,\n  \"orgID\": \"org-xyz\"\n}\n",
			wantOutput: "Unset validation.sidecarImage",
		},
		{
			name:       "keeps the rest of validation",
			key:        "validation.sidecarImage",
			before:     `{"validation": {"sidecarImage": "snap-123", "future": 1.0}}`,
			after:      "{\n  \"validation\": {\n    \"future\": 1.0\n  }\n}\n",
			wantOutput: "Unset validation.sidecarImage",
		},
		{
			name:       "last key",
			key:        "orgID",
			before:     `{"orgID": "org-xyz"}`,
			after:      "{}\n",
			wantOutput: "Unset orgID",
		},
		{
			name:       "repairs a list chunk refuses to load",
			key:        "asyncValidateInert",
			before:     `{"asyncValidateInert": ["*.md"], "orgID": "org-xyz"}`,
			after:      "{\n  \"orgID\": \"org-xyz\"\n}\n",
			wantOutput: "Unset asyncValidateInert",
		},
		{
			name:       "key not set",
			key:        "validation.sidecarImage",
			before:     `{"orgID": "org-xyz"}`,
			after:      `{"orgID": "org-xyz"}`,
			wantOutput: "validation.sidecarImage is not set in .chunk/config.json",
		},
		{
			name:       "no config file",
			key:        "orgID",
			wantOutput: "orgID is not set in .chunk/config.json",
		},
		{
			name:       "config file in a parent directory",
			key:        "orgID",
			subdir:     "sub",
			before:     `{"orgID": "org-xyz"}`,
			after:      `{"orgID": "org-xyz"}`,
			wantOutput: "orgID is not set in .chunk/config.json",
		},
		{
			name:       "user key",
			key:        "model",
			before:     `{"orgID": "org-xyz"}`,
			after:      `{"orgID": "org-xyz"}`,
			wantExit:   2,
			wantOutput: "model is a user setting",
		},
		{
			name:       "key config set cannot set",
			key:        "signoff",
			before:     `{"signoff": true}`,
			after:      `{"signoff": true}`,
			wantExit:   2,
			wantOutput: `Unknown config key: "signoff"`,
		},
		{
			name:       "invalid JSON",
			key:        "orgID",
			before:     `{"orgID": "org-xyz",}`,
			after:      `{"orgID": "org-xyz",}`,
			wantExit:   1,
			wantOutput: "Could not update .chunk/config.json.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testenv.NewTestEnv(t)
			workDir := gitrepo.SetupGitRepo(t, "test-org", "test-repo")
			path := filepath.Join(workDir, ".chunk", "config.json")
			if tc.before != "" {
				err := os.MkdirAll(filepath.Dir(path), 0o755)
				assert.NilError(t, err)
				err = os.WriteFile(path, []byte(tc.before), 0o644)
				assert.NilError(t, err)
			}
			runDir := filepath.Join(workDir, tc.subdir)
			err := os.MkdirAll(runDir, 0o755)
			assert.NilError(t, err)

			result := binary.RunCLI(t, []string{"config", "unset", tc.key}, env, runDir)

			assert.Check(t, cmp.Equal(result.ExitCode, tc.wantExit), "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
			assert.Check(t, cmp.Contains(result.Stdout+result.Stderr, tc.wantOutput))
			data, err := os.ReadFile(path)
			if tc.before == "" {
				assert.Check(t, cmp.ErrorIs(err, os.ErrNotExist))
				return
			}
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(string(data), tc.after))
		})
	}
}

func TestConfigUnsetWrongArgCount(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args       []string
		wantOutput string
	}{
		{
			name:       "no key",
			args:       []string{"config", "unset"},
			wantOutput: "chunk config unset takes exactly 1 argument(s), got 0.",
		},
		{
			name:       "two keys",
			args:       []string{"config", "unset", "orgID", "asyncValidate"},
			wantOutput: "chunk config unset takes exactly 1 argument(s), got 2.",
		},
		{
			name:       "empty key",
			args:       []string{"config", "unset", ""},
			wantOutput: "chunk config unset got an empty argument.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testenv.NewTestEnv(t)
			workDir := gitrepo.SetupGitRepo(t, "test-org", "test-repo")
			path := filepath.Join(workDir, ".chunk", "config.json")
			err := os.MkdirAll(filepath.Dir(path), 0o755)
			assert.NilError(t, err)
			before := `{"orgID": "org-xyz", "asyncValidate": "auto"}`
			err = os.WriteFile(path, []byte(before), 0o644)
			assert.NilError(t, err)

			result := binary.RunCLI(t, tc.args, env, workDir)

			assert.Check(t, cmp.Equal(result.ExitCode, 2), "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
			assert.Check(t, cmp.Contains(result.Stderr, tc.wantOutput))
			assert.Check(t, !strings.Contains(result.Stdout+result.Stderr, "Usage:"), "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
			data, err := os.ReadFile(path)
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(string(data), before))
		})
	}
}

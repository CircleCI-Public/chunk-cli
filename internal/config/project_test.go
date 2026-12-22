package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"gotest.tools/v3/assert"
	"gotest.tools/v3/assert/cmp"

	"github.com/CircleCI-Public/chunk-cli/internal/envspec"
)

func writeProjectConfig(t *testing.T, workDir, data string) {
	t.Helper()
	chunkDir := filepath.Join(workDir, ".chunk")
	assert.NilError(t, os.MkdirAll(chunkDir, 0o700))
	assert.NilError(t, os.WriteFile(filepath.Join(chunkDir, "config.json"), []byte(data), 0o600))
}

// Configs written before the test command stopped being persisted still carry a
// "test" step; loading must drop it so it is never run as a setup step.
func TestLoadProjectConfigDropsTestStep(t *testing.T) {
	dir := t.TempDir()
	writeProjectConfig(t, dir, `{
	  "environment": {
	    "stack": "go",
	    "setup": [
	      {"name": "install", "command": "go mod download"},
	      {"name": "test", "command": "go test -p 1 ./..."}
	    ],
	    "image": "cimg/go",
	    "image_version": "1.26.2"
	  }
	}`)

	cfg, err := LoadProjectConfig(dir)
	assert.NilError(t, err)
	assert.Equal(t, len(cfg.Environment.Setup), 1)
	assert.Equal(t, cfg.Environment.Setup[0].Command, "go mod download")
	assert.Equal(t, cfg.Environment.SetupStep(envspec.StepTest), "")

	// And it is not written back out on the next save.
	assert.NilError(t, SaveProjectConfig(dir, cfg))
	reloaded, err := LoadProjectConfig(dir)
	assert.NilError(t, err)
	assert.Equal(t, len(reloaded.Environment.Setup), 1)
	assert.Equal(t, reloaded.Environment.ImageVersion, "1.26.2")
}

func TestLoadProjectConfigWithoutEnvironment(t *testing.T) {
	dir := t.TempDir()
	writeProjectConfig(t, dir, `{"commands":[{"name":"test","run":"task test"}]}`)

	cfg, err := LoadProjectConfig(dir)
	assert.NilError(t, err)
	assert.Assert(t, cfg.Environment == nil)
	assert.Equal(t, len(cfg.Commands), 1)
}

func TestCommandPlacementDefaultsRemote(t *testing.T) {
	assert.Assert(t, Command{}.RunsRemotely())
	assert.Assert(t, !Command{}.RunsLocally())
	assert.Assert(t, Command{Remote: true}.RunsRemotely())
	assert.Assert(t, Command{Local: true}.RunsLocally())
}

func TestLoadProjectConfigRejectsConflictingPlacement(t *testing.T) {
	dir := t.TempDir()
	writeProjectConfig(t, dir, `{"commands":[{"name":"test","run":"task test","local":true,"remote":true}]}`)

	_, err := LoadProjectConfig(dir)
	assert.ErrorContains(t, err, `command "test" cannot be both local and remote`)
}

func TestLoadProjectConfigRejectsNegativeParallelism(t *testing.T) {
	dir := t.TempDir()
	writeProjectConfig(t, dir, `{"commands":[{"name":"test","run":"task test","parallelism":-1}]}`)

	_, err := LoadProjectConfig(dir)
	assert.Check(t, cmp.ErrorContains(err, `command "test": parallelism cannot be negative`))
}

func TestSaveProjectConfigRejectsConflictingPlacement(t *testing.T) {
	err := SaveProjectConfig(t.TempDir(), &ProjectConfig{Commands: []Command{{Name: "test", Local: true, Remote: true}}})
	assert.ErrorContains(t, err, `command "test" cannot be both local and remote`)
}

func TestHasSidecarImage(t *testing.T) {
	assert.Assert(t, !(*ProjectConfig)(nil).HasSidecarImage())

	cfg := &ProjectConfig{}
	assert.Assert(t, !cfg.HasSidecarImage())

	cfg.Validation = &ValidationConfig{}
	assert.Assert(t, !cfg.HasSidecarImage())

	cfg.Validation.SidecarImage = "snap-123"
	assert.Assert(t, cfg.HasSidecarImage())
}

func TestMarkRemoteCommandsForSidecarSetup(t *testing.T) {
	cfg := &ProjectConfig{
		Commands: []Command{
			{Name: CmdInstall, Run: "npm ci"},
			{Name: "test", Run: "npm test", Role: RoleGate},
			{Name: "format", Run: "npm run format", Role: RoleAutofix},
			{Name: "lint", Run: "npm run lint"},
			{Name: "local-gate", Run: "npm test", Role: RoleGate, Local: true},
			{Name: "test-changed", Run: "npm test --changed", Role: RoleGate, Remote: true},
		},
	}

	changed := cfg.MarkRemoteCommandsForSidecarSetup()
	assert.Assert(t, changed)
	assert.Assert(t, cfg.FindCommand(CmdInstall).Remote)
	assert.Assert(t, cfg.FindCommand("test").Remote)
	assert.Assert(t, !cfg.FindCommand("format").Remote)
	assert.Assert(t, !cfg.FindCommand("lint").Remote)
	assert.Assert(t, !cfg.FindCommand("local-gate").Remote)
	assert.Assert(t, cfg.FindCommand("local-gate").Local)
	assert.Assert(t, cfg.FindCommand("test-changed").Remote)

	assert.Assert(t, !cfg.MarkRemoteCommandsForSidecarSetup())
}

func TestMarkCommandRemote(t *testing.T) {
	newCfg := func() *ProjectConfig {
		return &ProjectConfig{
			Commands: []Command{
				{Name: CmdInstall, Run: "npm ci"},
				{Name: "test", Run: "npm test", Role: RoleGate},
				{Name: "format", Run: "npm run format", Role: RoleAutofix},
				{Name: "lint", Run: "npm run lint", Remote: true},
			},
		}
	}

	t.Run("named command", func(t *testing.T) {
		cfg := newCfg()
		cfg.FindCommand("test").Local = true
		changed, err := cfg.MarkCommandRemote("test")
		assert.NilError(t, err)
		assert.DeepEqual(t, changed, []string{"test"})
		assert.Assert(t, cfg.FindCommand("test").Remote)
		assert.Assert(t, !cfg.FindCommand("test").Local)
		// Untargeted commands keep whatever they had.
		assert.Assert(t, !cfg.FindCommand(CmdInstall).Remote)
	})

	// A named autofix command is marked: the caller asked for that one by name.
	t.Run("named autofix command", func(t *testing.T) {
		cfg := newCfg()
		changed, err := cfg.MarkCommandRemote("format")
		assert.NilError(t, err)
		assert.DeepEqual(t, changed, []string{"format"})
		assert.Assert(t, cfg.FindCommand("format").Remote)
	})

	// The unnamed sweep skips autofix commands. A formatter running on the sidecar
	// rewrites files there and the edits never come back to the working tree.
	t.Run("empty name skips autofix", func(t *testing.T) {
		cfg := newCfg()
		changed, err := cfg.MarkCommandRemote("")
		assert.NilError(t, err)
		// "lint" is already remote, so it is not reported as changed.
		assert.DeepEqual(t, changed, []string{CmdInstall, "test"})
		assert.Assert(t, !cfg.FindCommand("format").Remote)
		assert.Assert(t, cfg.FindCommand("lint").Remote)
	})

	t.Run("already remote reports no change", func(t *testing.T) {
		cfg := newCfg()
		changed, err := cfg.MarkCommandRemote("lint")
		assert.NilError(t, err)
		assert.Equal(t, len(changed), 0)
	})

	t.Run("unknown name", func(t *testing.T) {
		cfg := newCfg()
		_, err := cfg.MarkCommandRemote("nope")
		assert.Assert(t, errors.Is(err, ErrNoSuchCommand))
		// Nothing is written when the name misses.
		assert.Assert(t, !cfg.FindCommand("test").Remote)
	})

	t.Run("nil config", func(t *testing.T) {
		var cfg *ProjectConfig
		_, err := cfg.MarkCommandRemote("test")
		assert.Assert(t, errors.Is(err, ErrNoSuchCommand))
	})
}

// A misspelt rule fails in the direction nobody checks: the project believes it
// is waiting for its migrations and nothing ever says otherwise. So each of
// these is reported rather than ignored.
func TestLoadProjectConfigRejectsUnusablePathRules(t *testing.T) {
	for name, tc := range map[string]struct{ json, want string }{
		"a path":       {`{"asyncValidateInert":["docs/api.md"]}`, "looks like a path"},
		"a glob":       {`{"asyncValidateInert":["*.md"]}`, "looks like a glob"},
		"empty entry":  {`{"asyncValidateBlocking":["  "]}`, "has an empty entry"},
		"a bare dot":   {`{"asyncValidateBlocking":["."]}`, "not an extension or a file name"},
		"bare ext":     {`{"asyncValidateInert":["sql"]}`, `looks like an extension missing its dot; write ".sql"`},
		"bare ext cap": {`{"asyncValidateBlocking":["SQL"]}`, "missing its dot"},
		"contradicted": {`{"asyncValidateInert":[".sql"],"asyncValidateBlocking":[".sql"]}`, "in both"},
		// Whitespace is invisible in a config file, so it must not be the thing
		// that carries an entry past a check it would otherwise fail.
		"padded bare ext": {`{"asyncValidateInert":["sql  "]}`, `write ".sql"`},
		"padded path":     {`{"asyncValidateInert":[" docs/api.md"]}`, "looks like a path"},
		"padded contra":   {`{"asyncValidateInert":[".sql"],"asyncValidateBlocking":[" .sql "]}`, "in both"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeProjectConfig(t, dir, tc.json)
			_, err := LoadProjectConfig(dir)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestLoadProjectConfigAcceptsPathRules(t *testing.T) {
	dir := t.TempDir()
	// mvnw has the shape of a bare extension and is a real file name, so it is
	// kept: the check names extensions rather than guessing at shapes.
	writeProjectConfig(t, dir, `{"asyncValidateInert":[".sql","NOTES"],"asyncValidateBlocking":[".md","Makefile","mvnw"]}`)

	cfg, err := LoadProjectConfig(dir)
	assert.NilError(t, err)
	assert.DeepEqual(t, cfg.AsyncValidateInert, []string{".sql", "NOTES"})
	assert.DeepEqual(t, cfg.AsyncValidateBlocking, []string{".md", "Makefile", "mvnw"})
}

// A padded entry is stored trimmed, so the rules the daemon matches against are
// the ones the project meant rather than names no file has.
func TestLoadProjectConfigTrimsPathRules(t *testing.T) {
	dir := t.TempDir()
	writeProjectConfig(t, dir, `{"asyncValidateInert":[" .sql","NOTES  "],"asyncValidateBlocking":["\t.md "]}`)

	cfg, err := LoadProjectConfig(dir)
	assert.NilError(t, err)
	assert.DeepEqual(t, cfg.AsyncValidateInert, []string{".sql", "NOTES"})
	assert.DeepEqual(t, cfg.AsyncValidateBlocking, []string{".md"})
}

// The trim reaches the saved file too: a config assembled in memory is written
// out normalised, not stored padded for the next load to clean up.
func TestSaveProjectConfigTrimsPathRules(t *testing.T) {
	dir := t.TempDir()
	err := SaveProjectConfig(dir, &ProjectConfig{AsyncValidateInert: []string{" .sql "}})
	assert.NilError(t, err)

	cfg, err := LoadProjectConfig(dir)
	assert.NilError(t, err)
	assert.DeepEqual(t, cfg.AsyncValidateInert, []string{".sql"})
}

// A config written while stopHookMaxAttempts was a field still loads.
func TestLoadProjectConfigIgnoresRemovedStopHookMaxAttempts(t *testing.T) {
	dir := t.TempDir()
	err := os.MkdirAll(filepath.Join(dir, ".chunk"), 0o755)
	assert.NilError(t, err)
	err = os.WriteFile(filepath.Join(dir, ".chunk", "config.json"),
		[]byte(`{"stopHookMaxAttempts": 3, "commands": [{"name": "test", "run": "go test ./..."}]}`), 0o644)
	assert.NilError(t, err)
	cfg, err := LoadProjectConfig(dir)
	assert.NilError(t, err)
	assert.Check(t, cmp.Len(cfg.Commands, 1))
}

// Hand-edited files a user would rarely have, so they are checked here rather
// than through the CLI.
func TestUnsetProjectConfigKey(t *testing.T) {
	for _, tc := range []struct {
		name        string
		key         string
		before      string
		after       string
		wantRemoved bool
		wantErr     string
	}{
		{
			name:        "every match whatever its case",
			key:         "orgID",
			before:      `{"orgid":"a","signoff":true,"orgID":"b"}`,
			after:       "{\n  \"signoff\": true\n}\n",
			wantRemoved: true,
		},
		{
			name:        "escapes and numbers as written",
			key:         "orgID",
			before:      `{"orgID":"a","<x>":"\u00e9 & <b>","n":1.50e3}`,
			after:       "{\n  \"<x>\": \"\\u00e9 & <b>\",\n  \"n\": 1.50e3\n}\n",
			wantRemoved: true,
		},
		{
			name:   "null file",
			key:    "orgID",
			before: `null`,
			after:  `null`,
		},
		{
			name:   "null validation",
			key:    "validation.sidecarImage",
			before: `{"validation":null}`,
			after:  `{"validation":null}`,
		},
		{
			name:    "file is not an object",
			key:     "orgID",
			before:  `[]`,
			after:   `[]`,
			wantErr: "parse config.json: not a JSON object",
		},
		{
			name:    "validation is not an object",
			key:     "validation.sidecarImage",
			before:  `{"validation":"x"}`,
			after:   `{"validation":"x"}`,
			wantErr: "parse config.json: validation: not a JSON object",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeProjectConfig(t, dir, tc.before)

			removed, err := UnsetProjectConfigKey(dir, tc.key)

			if tc.wantErr == "" {
				assert.Check(t, err)
			} else {
				assert.Check(t, cmp.Error(err, tc.wantErr))
			}
			assert.Check(t, cmp.Equal(removed, tc.wantRemoved))
			data, err := os.ReadFile(filepath.Join(dir, ".chunk", "config.json"))
			assert.NilError(t, err)
			assert.Check(t, cmp.Equal(string(data), tc.after))
		})
	}
}

func TestUnsetProjectConfigKey_ReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	dir := t.TempDir()
	writeProjectConfig(t, dir, `{"orgID":"a"}`)
	path := filepath.Join(dir, ".chunk", "config.json")
	err := os.Chmod(path, 0o400)
	assert.NilError(t, err)

	_, err = UnsetProjectConfigKey(dir, "orgID")

	assert.Check(t, cmp.ErrorIs(err, os.ErrPermission))
	data, err := os.ReadFile(path)
	assert.NilError(t, err)
	assert.Check(t, cmp.Equal(string(data), `{"orgID":"a"}`))
}

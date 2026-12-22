package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/skills"
)

// Scope determines where skills are installed.
type Scope string

const (
	// ScopeUser installs into the user's agent config directories (~/.claude, ~/.agents, $XDG_CONFIG_HOME/opencode or ~/.config/opencode).
	// Agents whose config directories do not exist are skipped.
	ScopeUser Scope = "user"
	// ScopeProject installs into the project's agent config directories (.claude, .agents, .opencode).
	// Directories are created as needed; no pre-existing config dir is required.
	ScopeProject Scope = "project"
)

// State describes the installation state of a skill for a specific agent.
type State string

// Skill installation states.
const (
	StateMissing  State = "missing"
	StateCurrent  State = "current"
	StateOutdated State = "outdated"
)

// Skill defines an embedded skill with its metadata.
type Skill struct {
	Name        string
	Description string
}

// retired are skills older chunks installed under names no longer bundled.
// Install removes each from the skills dir of each agent it installs for, and
// only a copy whose SKILL.md frontmatter names it.
var retired = []string{"chunk-sidecar-setup"}

// All is the ordered list of bundled skills.
var All = []Skill{
	{
		Name:        "chunk-testing-gaps",
		Description: `Use when asked to "find testing gaps", "chunk testing-gaps", "mutation test", "mutate this code", or "find surviving mutants". Runs a 4-stage mutation testing process.`,
	},
	{
		Name:        "chunk-review",
		Description: `Use when asked to "review recent changes", "chunk review", "review my diff", "review this PR", or "review my changes". Applies the project's review prompts in .chunk/reviews/, one reviewer per prompt.`,
	},
	{
		Name:        "debug-ci-failures",
		Description: `Debug CircleCI build failures, analyze test results, and identify flaky tests. Use when asked to "debug CI", "why is CI failing", "fix CI failures", "find flaky tests", or "check CircleCI".`,
	},
	{
		Name:        "chunk-sidecar",
		Description: `Run build/test/validate on a remote chunk sidecar instead of locally. Use when asked to "validate on the sidecar", "run tests on the sidecar", "sync to sidecar", "check this on the sidecar", "run smarter testing doctor", "diagnose smarter testing", or when edits need remote verification. Also covers creating sidecars, snapshots, and env customization.`,
	},
	{
		Name:        "chunk-validate-config",
		Description: `Read and set the asyncValidate* keys in .chunk/config.json, which decide whether the agent waits for validation or is told the answer on its next turn. Use when asked to "stop chunk blocking every turn", "run my tests in the background", "configure background validation", "always validate my migrations", "change the async validate threshold", or why a change blocked instead of being backgrounded.`,
	},
	{
		Name:        "chunk-environment-setup",
		Description: `Interactive wizard for setting up a repo's environment: the .chunk/setup script, tested on a chunk sidecar, then a snapshot or a factory environment. Use when asked to "set up chunk sidecar", "onboard to chunk", "first time sidecar", "configure sidecar from scratch", "walk me through sidecar setup", "I've never used a chunk sidecar before", "set up a factory environment", "create an environment for this repo", or "environment setup". Covers auth, orgID, sidecar creation, writing and testing .chunk/setup, then either creating a factory environment with chunk factory environment create or creating a snapshot and handing off to the dev loop.`,
	},
}

// Agent represents a target agent with its config directories.
type Agent struct {
	Name         string
	ConfigDir    string // parent config dir
	SkillsDir    string // where skill subdirectories live
	SkipIfAbsent bool   // when true, skip install if ConfigDir does not exist
}

// agents returns the list of supported agents for the given scope and base directory.
// For ScopeUser, baseDir is the user's home directory.
// For ScopeProject, baseDir is the project root directory.
func agents(scope Scope, baseDir string) []Agent {
	skipIfAbsent := scope == ScopeUser
	// opencode's config dir differs per scope: ~/.config/opencode at user
	// level (honouring XDG_CONFIG_HOME), .opencode at project level.
	opencodeConfigDir := filepath.Join(baseDir, ".opencode")
	if scope == ScopeUser {
		configHome := filepath.Join(baseDir, ".config")
		if v := os.Getenv(config.EnvXDGConfigHome); v != "" {
			configHome = v
		}
		opencodeConfigDir = filepath.Join(configHome, "opencode")
	}
	return []Agent{
		{
			Name:         "claude",
			ConfigDir:    filepath.Join(baseDir, ".claude"),
			SkillsDir:    filepath.Join(baseDir, ".claude", "skills"),
			SkipIfAbsent: skipIfAbsent,
		},
		{
			Name:         "codex",
			ConfigDir:    filepath.Join(baseDir, ".agents"),
			SkillsDir:    filepath.Join(baseDir, ".agents", "skills"),
			SkipIfAbsent: skipIfAbsent,
		},
		{
			Name:         "opencode",
			ConfigDir:    opencodeConfigDir,
			SkillsDir:    filepath.Join(opencodeConfigDir, "skills"),
			SkipIfAbsent: skipIfAbsent,
		},
	}
}

// SkillState checks the installation state of a skill for an agent.
func SkillState(skillsDir string, s Skill) State {
	path := filepath.Join(skillsDir, s.Name, "SKILL.md")
	existing, err := os.ReadFile(path)
	if err != nil {
		return StateMissing
	}
	embedded, err := skills.Content.ReadFile(filepath.Join(s.Name, "SKILL.md"))
	if err != nil {
		return StateMissing
	}
	if string(existing) == string(embedded) {
		return StateCurrent
	}
	return StateOutdated
}

// AgentInstallResult reports what happened for one agent during install.
type AgentInstallResult struct {
	Agent     string   `json:"agent"`
	Skipped   bool     `json:"skipped"`
	Installed []string `json:"installed"`
	Updated   []string `json:"updated"`
	Removed   []string `json:"removed"`
	Errors    []string `json:"errors,omitempty"`
}

// AgentNames lists the supported agents.
func AgentNames() []string {
	all := agents(ScopeProject, "")
	names := make([]string, len(all))
	for i, a := range all {
		names[i] = a.Name
	}
	return names
}

// DetectedAgents lists the agents whose config directory exists.
func DetectedAgents(scope Scope, baseDir string) []string {
	var names []string
	for _, a := range agents(scope, baseDir) {
		if _, err := os.Stat(a.ConfigDir); err == nil {
			names = append(names, a.Name)
		}
	}
	return names
}

// Install installs all embedded skills for the named agents.
// For ScopeUser, agents whose config dirs do not exist are skipped.
// For ScopeProject, dirs are created as needed.
func Install(scope Scope, baseDir string, agentNames []string) []AgentInstallResult {
	results := make([]AgentInstallResult, 0, len(agentNames))
	for _, agent := range agents(scope, baseDir) {
		if slices.Contains(agentNames, agent.Name) {
			results = append(results, installForAgent(agent, All))
		}
	}
	return results
}

// InstallByName installs the named skills, in the order given.
// Unknown names are ignored; returns nil if none of the names match.
func InstallByName(scope Scope, baseDir string, names ...string) []AgentInstallResult {
	subset := make([]Skill, 0, len(names))
	for _, name := range names {
		for i := range All {
			if All[i].Name == name {
				subset = append(subset, All[i])
				break
			}
		}
	}
	if len(subset) == 0 {
		return nil
	}
	all := agents(scope, baseDir)
	results := make([]AgentInstallResult, 0, len(all))
	for _, agent := range all {
		results = append(results, installForAgent(agent, subset))
	}
	return results
}

func installForAgent(agent Agent, subset []Skill) AgentInstallResult {
	if agent.SkipIfAbsent {
		if _, err := os.Stat(agent.ConfigDir); err != nil {
			return AgentInstallResult{Agent: agent.Name, Skipped: true, Installed: make([]string, 0), Updated: make([]string, 0), Removed: make([]string, 0)}
		}
	}

	result := AgentInstallResult{Agent: agent.Name, Installed: make([]string, 0), Updated: make([]string, 0), Removed: make([]string, 0)}

	for _, name := range retired {
		dir := filepath.Join(agent.SkillsDir, name)
		if !wroteByChunk(filepath.Join(dir, "SKILL.md"), name) {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("remove %s: %v", dir, err))
			continue
		}
		result.Removed = append(result.Removed, name)
	}

	for _, s := range subset {
		state := SkillState(agent.SkillsDir, s)
		if state == StateCurrent {
			continue
		}

		data, err := skills.Content.ReadFile(filepath.Join(s.Name, "SKILL.md"))
		if err != nil {
			continue
		}

		dir := filepath.Join(agent.SkillsDir, s.Name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("create dir %s: %v", dir, err))
			continue
		}
		dest := filepath.Join(dir, "SKILL.md")
		if err := os.WriteFile(dest, data, 0o644); err != nil {
			result.Errors = append(result.Errors, fmt.Sprintf("write %s: %v", dest, err))
			continue
		}

		if state == StateMissing {
			result.Installed = append(result.Installed, s.Name)
		} else {
			result.Updated = append(result.Updated, s.Name)
		}
	}
	return result
}

// wroteByChunk reports whether the SKILL.md at path has a frontmatter line
// `name: <name>`.
func wroteByChunk(path, name string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return false
	}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "---" {
			return false
		}
		if strings.TrimSpace(line) == "name: "+name {
			return true
		}
	}
	return false
}

// AgentSkillStatus describes the state of a single skill for an agent.
type AgentSkillStatus struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	State       State  `json:"state"`
}

// AgentStatus describes per-agent availability and skill states.
type AgentStatus struct {
	Agent     string             `json:"agent"`
	Available bool               `json:"available"`
	Skills    []AgentSkillStatus `json:"skills"`
}

// Status returns per-agent, per-skill installation state without modifying anything.
// For ScopeUser, an agent is available only when its config dir exists.
// For ScopeProject, agents are always considered available.
func Status(scope Scope, baseDir string) []AgentStatus {
	all := agents(scope, baseDir)
	results := make([]AgentStatus, 0, len(all))

	for _, agent := range all {
		available := true
		if agent.SkipIfAbsent {
			if _, err := os.Stat(agent.ConfigDir); err != nil {
				available = false
			}
		}

		ss := make([]AgentSkillStatus, 0, len(All))
		for _, s := range All {
			state := StateMissing
			if available {
				state = SkillState(agent.SkillsDir, s)
			}
			ss = append(ss, AgentSkillStatus{
				Name:        s.Name,
				Description: s.Description,
				State:       state,
			})
		}
		results = append(results, AgentStatus{
			Agent:     agent.Name,
			Available: available,
			Skills:    ss,
		})
	}
	return results
}

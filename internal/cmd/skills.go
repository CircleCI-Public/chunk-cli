package cmd

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/skills"
	"github.com/CircleCI-Public/chunk-cli/internal/ui"
)

func newSkillCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:                "skill",
		Short:              "Install and manage AI agent skills",
		RunE:               groupRunE,
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
	}

	cmd.AddCommand(newSkillInstallCmd())
	cmd.AddCommand(newSkillListCmd())
	return cmd
}

func newSkillInstallCmd() *cobra.Command {
	var jsonOut bool
	var userScope bool
	var projectScope bool
	var agentFlag []string

	cmd := &cobra.Command{
		Use:   "install",
		Short: "Install or update all skills for the agents you choose",
		RunE: func(cmd *cobra.Command, _ []string) error {
			scope, baseDir, err := resolveScope(userScope, projectScope)
			if err != nil {
				return err
			}
			var agentNames []string
			if cmd.Flags().Changed("agent") {
				agentNames, err = checkAgents(agentFlag)
			} else {
				agentNames, err = chooseAgents(scope, baseDir, jsonOut)
			}
			if err != nil {
				return err
			}
			io := iostream.FromCmd(cmd)
			results := skills.Install(scope, baseDir, agentNames)
			if jsonOut {
				if err := iostream.PrintJSON(io.Out, results); err != nil {
					return err
				}
				for _, r := range results {
					if len(r.Errors) > 0 {
						return fmt.Errorf("one or more skills failed to install")
					}
				}
				return nil
			}
			var installErr error
			for _, r := range results {
				if r.Skipped {
					io.Println(ui.Dim(r.Agent + ": skipped (not installed)"))
					continue
				}
				for _, msg := range r.Errors {
					io.ErrPrintln(ui.Warning(r.Agent + ": error: " + msg))
					installErr = fmt.Errorf("one or more skills failed to install")
				}
				if len(r.Installed) == 0 && len(r.Updated) == 0 && len(r.Removed) == 0 && len(r.Errors) == 0 {
					io.Println(r.Agent + ": " + ui.Green("all skills up to date"))
					continue
				}
				for _, name := range r.Installed {
					io.Println(r.Agent + ": " + ui.Green("installed "+name))
				}
				for _, name := range r.Updated {
					io.Println(r.Agent + ": " + ui.Yellow("updated "+name))
				}
				for _, name := range r.Removed {
					io.Println(r.Agent + ": " + ui.Dim("removed "+name))
				}
			}
			return installErr
		},
	}

	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output as JSON")
	cmd.Flags().BoolVar(&userScope, "user", false, "Install into user-level agent config directories (~/.claude/skills, ~/.agents/skills, ~/.config/opencode/skills)")
	cmd.Flags().BoolVar(&projectScope, "project", false, "Install into project-level agent config directories (.claude/skills, .agents/skills, .opencode/skills) [default]")
	cmd.Flags().StringSliceVar(&agentFlag, "agent", nil,
		"Agent to install for: "+strings.Join(skills.AgentNames(), ", ")+" (repeatable or comma-separated; required without a terminal)")

	return cmd
}

// promptAgents asks which agents to install for. Swapped out in tests.
var promptAgents = func(choices, detected []string) ([]string, error) {
	if nonInteractive() || !term.IsTerminal(int(os.Stdin.Fd())) || ui.RequireStdoutTTY() != nil {
		return nil, ui.ErrNoTTY
	}
	if len(choices) == 0 {
		return nil, nil
	}
	var checked []int
	for i, name := range choices {
		if slices.Contains(detected, name) {
			checked = append(checked, i)
		}
	}
	chosen, err := ui.MultiSelect("Install skills for which agents?", choices, checked)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(chosen))
	for i, idx := range chosen {
		names[i] = choices[idx]
	}
	return names, nil
}

// chooseAgents asks which agents to install for, and fails when it cannot ask.
func chooseAgents(scope skills.Scope, baseDir string, jsonOut bool) ([]string, error) {
	detected := skills.DetectedAgents(scope, baseDir)
	choices := skills.AgentNames()
	if scope == skills.ScopeUser {
		choices = detected // absent agents are skipped at user scope
	}

	var names []string
	err := ui.ErrNoTTY // --json owns stdout, where the prompt would draw
	if !jsonOut {
		names, err = promptAgents(choices, detected)
	}
	switch {
	case errors.Is(err, ui.ErrNoTTY):
		return nil, newUserError("Cannot ask which agents to install for.").
			withSuggestion("Pass --agent with one or more of: " + strings.Join(skills.AgentNames(), ", ") + ".").
			withCode("command.invalid_args").
			withExitCode(ExitBadArgs).
			withoutDetail().
			wrap(err)
	case errors.Is(err, ui.ErrCancelled):
		return nil, newUserError("No skills installed.").withoutDetail().wrap(err)
	case err != nil:
		return nil, fmt.Errorf("choose agents: %w", err)
	}
	if len(names) == 0 {
		return skills.AgentNames(), nil // no agent is set up
	}
	return names, nil
}

// checkAgents rejects names given to --agent that are not supported agents.
func checkAgents(names []string) ([]string, error) {
	supported := skills.AgentNames()
	if len(names) == 0 {
		names = []string{""}
	}
	for _, name := range names {
		if !slices.Contains(supported, name) {
			return nil, newUserError(fmt.Sprintf("Unknown agent %q.", name)).
				withSuggestion("Supported agents: " + strings.Join(supported, ", ") + ".").
				withCode("command.invalid_args").
				withExitCode(ExitBadArgs).
				withoutDetail()
		}
	}
	return names, nil
}

func newSkillListCmd() *cobra.Command {
	var jsonOut bool
	var userScope bool
	var projectScope bool

	cmd := &cobra.Command{
		Use:   cmdList,
		Short: "List bundled skills and their per-agent installation status",
		RunE: func(cmd *cobra.Command, _ []string) error {
			scope, baseDir, err := resolveScope(userScope, projectScope)
			if err != nil {
				return err
			}
			io := iostream.FromCmd(cmd)
			statuses := skills.Status(scope, baseDir)

			if jsonOut {
				return iostream.PrintJSON(io.Out, statuses)
			}

			skillDefs := skills.All
			io.Printf("\nBundled skills (%d):\n\n", len(skillDefs))

			for i, s := range skillDefs {
				io.Printf("  %s\n", ui.Green(s.Name))
				io.Printf("    %s\n", ui.Dim(s.Description))

				for _, agent := range statuses {
					skill := agent.Skills[i]
					if !agent.Available {
						io.Printf("      %s: %s\n", ui.Dim(agent.Agent), ui.Dim("n/a (agent not installed)"))
						continue
					}
					icon, label := stateDisplay(skill.State)
					io.Printf("      %s: %s %s\n", agent.Agent, icon, label)
				}
				io.Println()
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output as JSON")
	cmd.Flags().BoolVar(&userScope, "user", false, "List user-level skill installation status (~/.claude/skills, ~/.agents/skills, ~/.config/opencode/skills)")
	cmd.Flags().BoolVar(&projectScope, "project", false, "List project-level skill installation status (.claude/skills, .agents/skills, .opencode/skills) [default]")

	return cmd
}

// resolveScope picks a Scope and base directory from the --user / --project flags.
// Project scope is the default when neither flag is set.
func resolveScope(userFlag, projectFlag bool) (skills.Scope, string, error) {
	if userFlag && projectFlag {
		return "", "", &userError{msg: "--user and --project are mutually exclusive", errMsg: "mutually exclusive flags"}
	}
	if userFlag {
		home := os.Getenv(config.EnvHome)
		if home == "" {
			return "", "", &userError{msg: msgHomeNotSet, errMsg: errMsgHomeNotSet}
		}
		return skills.ScopeUser, home, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", "", fmt.Errorf("get working directory: %w", err)
	}
	return skills.ScopeProject, cwd, nil
}

func stateDisplay(state skills.State) (icon, label string) {
	switch state {
	case skills.StateCurrent:
		return ui.Green("✓"), ui.Green("current")
	case skills.StateOutdated:
		return ui.Yellow("⚠"), ui.Yellow("outdated")
	case skills.StateMissing:
		return ui.Dim("✗"), ui.Dim("missing")
	}
	return ui.Dim("?"), ui.Dim("unknown")
}

package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/CircleCI-Public/chunk-cli/internal/circleci"
	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/gitremote"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/ui"
)

// environmentSizes are the sizes factory accepts; "" is its default.
var environmentSizes = []string{"small", "medium", "large", "xlarge", "2xlarge"}

// environmentCreateUse is create's Use, a constant for the linter's count of the word.
const environmentCreateUse = "create"

const noSnapshot = "none (default image; sessions run .chunk/setup)"

func newFactoryEnvironmentCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "environment",
		Short: "Manage the environments factory makes plans' sidecars from",
		Long: `Manage the environments factory makes plans' sidecars from.

An environment is a repo (and optionally a sidecar snapshot), a size and a
context. With no snapshot, sidecars start from the default image and sessions
run .chunk/setup from the repo.`,
		RunE: groupRunE,
	}
	cmd.AddCommand(newFactoryEnvironmentCreateCmd())
	cmd.AddCommand(newFactoryEnvironmentListCmd())
	cmd.AddCommand(newFactoryEnvironmentShowCmd())
	cmd.AddCommand(newFactoryEnvironmentUpdateCmd())
	cmd.AddCommand(newFactoryEnvironmentDeleteCmd())
	return cmd
}

func newFactoryEnvironmentCreateCmd() *cobra.Command {
	var name, repo, size, contextName, snapshot, factoryFlag string
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   environmentCreateUse,
		Short: "Create an environment for this repo",
		Long: `Create an environment in a factory. With no flags it is for this repo:
the repo is the GitHub origin's OWNER/NAME, the name is the repo's NAME, with
no snapshot, the default size and no context.

The factory is --factory (an ID or a name), or else the only factory in your
org.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			streams := iostream.FromCmd(cmd)
			if err := checkEnvironmentSize(size); err != nil {
				return err
			}
			if err := checkEnvironmentSnapshot(snapshot); err != nil {
				return err
			}
			workDir, err := os.Getwd()
			if err != nil {
				return fmt.Errorf("determine working directory: %w", err)
			}
			settings, err := environmentSettingsToCreate(ctx, workDir, name, repo, size, contextName, snapshot)
			if err != nil {
				return err
			}
			api, err := factoryPlanClient()
			if err != nil {
				return err
			}
			orgID, _ := config.ResolveOrgID(workDir)
			fac, err := selectFactory(ctx, api, factoryFlag, orgID)
			if err != nil {
				return err
			}
			env, err := api.CreateEnvironment(ctx, fac.ID, settings)
			if err != nil {
				return environmentWriteError(
					fac, "create", settings.Name,
					fmt.Sprintf(
						"Pass --name to pick another, or change it with 'chunk factory environment update %s'.",
						settings.Name,
					),
					err,
				)
			}
			if jsonOut {
				return iostream.PrintJSON(streams.Out, env)
			}
			streams.Printf("Created environment %s (%s) in factory %s\n", env.Name, env.ID, fac.Name)
			printEnvironmentDetails(streams, *env)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "Environment name (default: the repo's NAME)")
	cmd.Flags().StringVar(&repo, "repo", "", "GitHub repo as OWNER/NAME (default: this repo's origin)")
	cmd.Flags().StringVar(&size, "size", "",
		"Sidecar size: "+strings.Join(environmentSizes, ", ")+" (default: factory's default)")
	cmd.Flags().StringVar(&contextName, "context", "", "CircleCI context name (default: none)")
	cmd.Flags().StringVar(&snapshot, "snapshot", "", "Sidecar snapshot ID (default: none)")
	cmd.Flags().StringVar(&factoryFlag, "factory", "", "Factory ID or name (default: the only factory in your org)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output as JSON")
	return cmd
}

func newFactoryEnvironmentListCmd() *cobra.Command {
	var factoryFlag string
	var jsonOut bool

	cmd := &cobra.Command{
		Use:          "list",
		Short:        "List the factory's environments",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			streams := iostream.FromCmd(cmd)
			api, orgID, err := environmentClient()
			if err != nil {
				return err
			}
			fac, err := selectFactory(ctx, api, factoryFlag, orgID)
			if err != nil {
				return err
			}
			envs, err := api.ListEnvironments(ctx, fac.ID)
			if err != nil {
				return environmentAPIError("list environments", err)
			}
			if jsonOut {
				return iostream.PrintJSON(streams.Out, envs)
			}
			if len(envs) == 0 {
				streams.Printf(
					"No environments in factory %s. Create one with 'chunk factory environment create'.\n",
					fac.Name)
				return nil
			}
			tw := tabwriter.NewWriter(streams.Out, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "NAME\tID\tREPO\tSIZE\tCONTEXT\tSNAPSHOT")
			for _, e := range envs {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
					e.Name, e.ID, orDash(strings.Join(e.Repos, ",")), sizeText(e.Size),
					contextText(e.ContextName), snapshotText(e.SnapshotID, true))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&factoryFlag, "factory", "", "Factory ID or name (default: the only factory in your org)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output as JSON")
	return cmd
}

func newFactoryEnvironmentShowCmd() *cobra.Command {
	var factoryFlag string
	var jsonOut bool

	cmd := &cobra.Command{
		Use:          "show ENV",
		Short:        "Show one environment, by ID or name",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			streams := iostream.FromCmd(cmd)
			api, orgID, err := environmentClient()
			if err != nil {
				return err
			}
			env, facName, err := findEnvironment(ctx, api, args[0], factoryFlag, orgID)
			if err != nil {
				return err
			}
			if jsonOut {
				return iostream.PrintJSON(streams.Out, env)
			}
			streams.Printf("Environment %s (%s) in factory %s\n", env.Name, env.ID, facName)
			printEnvironmentDetails(streams, *env)
			return nil
		},
	}
	cmd.Flags().StringVar(&factoryFlag, "factory", "",
		"Factory ID or name, to look ENV up by name (default: the only factory in your org)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output as JSON")
	return cmd
}

func newFactoryEnvironmentUpdateCmd() *cobra.Command {
	var name, repo, size, contextName, snapshot, factoryFlag string
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "update ENV",
		Short: "Change an environment's settings, by ID or name",
		Long: `Change the settings of an environment, by ID or name. Only the flags given
change; the rest stay as they are. An empty value clears a setting: --context ""
removes the context, --snapshot "" the snapshot, and --size "" resets the size
to factory's default. An environment keeps at least a repo or a snapshot.`,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			streams := iostream.FromCmd(cmd)
			flags := cmd.Flags()
			if !flags.Changed("name") && !flags.Changed("repo") && !flags.Changed("size") &&
				!flags.Changed("context") && !flags.Changed("snapshot") {
				return newUserError("Pass at least one of --name, --repo, --size, --context or --snapshot.").
					withCode("command.invalid_args").
					withExitCode(ExitBadArgs).
					withoutDetail()
			}
			if flags.Changed("size") {
				if err := checkEnvironmentSize(size); err != nil {
					return err
				}
			}
			if flags.Changed("snapshot") {
				if err := checkEnvironmentSnapshot(snapshot); err != nil {
					return err
				}
			}
			api, orgID, err := environmentClient()
			if err != nil {
				return err
			}
			env, facName, err := findEnvironment(ctx, api, args[0], factoryFlag, orgID)
			if err != nil {
				return err
			}
			settings := circleci.EnvironmentSettings{
				Name: env.Name, Repos: env.Repos, Size: env.Size,
				ContextName: env.ContextName, SnapshotID: env.SnapshotID,
			}
			if flags.Changed("name") {
				settings.Name = name
			}
			if flags.Changed("repo") {
				settings.Repos = nil
				if repo != "" {
					if err := checkEnvironmentRepo(repo); err != nil {
						return err
					}
					settings.Repos = []string{repo}
				}
			}
			if flags.Changed("size") {
				settings.Size = size
			}
			if flags.Changed("context") {
				settings.ContextName = contextName
			}
			if flags.Changed("snapshot") {
				settings.SnapshotID = snapshot
			}
			if len(settings.Repos) == 0 && settings.SnapshotID == "" {
				return newUserError(
					"An environment needs a repo or a snapshot; this change would leave it with neither.",
				).
					withCode("command.invalid_args").
					withSuggestion("Pass --repo OWNER/NAME or --snapshot ID along with it.").
					withExitCode(ExitBadArgs).
					withoutDetail()
			}
			updated, err := api.ReplaceEnvironment(ctx, *env, settings)
			if err != nil {
				return environmentWriteError(
					circleci.Factory{ID: env.FactoryID, Name: facName}, "update", settings.Name,
					"Pass --name to pick another.", err,
				)
			}
			if jsonOut {
				return iostream.PrintJSON(streams.Out, updated)
			}
			streams.Printf("Updated environment %s (%s) in factory %s\n", updated.Name, updated.ID, facName)
			printEnvironmentDetails(streams, *updated)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "New environment name")
	cmd.Flags().StringVar(&repo, "repo", "", "GitHub repo as OWNER/NAME (\"\" for none)")
	cmd.Flags().StringVar(
		&size, "size", "",
		"Sidecar size: "+strings.Join(environmentSizes, ", ")+" (\"\" for factory's default)",
	)
	cmd.Flags().StringVar(&contextName, "context", "", "CircleCI context name (\"\" for none)")
	cmd.Flags().StringVar(&snapshot, "snapshot", "", "Sidecar snapshot ID (\"\" for none)")
	cmd.Flags().StringVar(
		&factoryFlag, "factory", "",
		"Factory ID or name, to look ENV up by name (default: the only factory in your org)",
	)
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Output as JSON")
	return cmd
}

func newFactoryEnvironmentDeleteCmd() *cobra.Command {
	var factoryFlag string
	var force bool

	cmd := &cobra.Command{
		Use:          "delete ENV",
		Short:        "Delete an environment, by ID or name",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			streams := iostream.FromCmd(cmd)
			api, orgID, err := environmentClient()
			if err != nil {
				return err
			}
			env, facName, err := findEnvironment(ctx, api, args[0], factoryFlag, orgID)
			if err != nil {
				return err
			}
			if !force {
				const action = "delete environment"
				if nonInteractive() {
					return errNoForce(action)
				}
				confirmed, err := ui.Confirm(fmt.Sprintf("Delete environment %s (%s)?", env.Name, env.ID), false)
				if errors.Is(err, ui.ErrNoTTY) {
					return errNoForce(action)
				}
				if err != nil || !confirmed {
					streams.ErrPrintln("Cancelled.")
					return nil
				}
			}
			if err := api.DeleteEnvironment(ctx, env.ID); err != nil {
				return deleteEnvironmentError(env.Name, facName, err)
			}
			streams.Printf("Deleted environment %s (%s).\n", env.Name, env.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(
		&factoryFlag, "factory", "",
		"Factory ID or name, to look ENV up by name (default: the only factory in your org)",
	)
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip confirmation prompt")
	return cmd
}

// deleteEnvironmentError phrases a failed delete of environment name; facName
// is its factory's name (or ID).
func deleteEnvironmentError(name, facName string, err error) error {
	if errors.Is(err, circleci.ErrNotAuthorized) {
		return newUserError(
			fmt.Sprintf("Deleting an environment needs manage-org-access on factory %s's org.", facName),
		).
			withCode("auth.not_authorized").
			withExitCode(ExitAuthError).
			withoutDetail().
			wrap(err)
	}
	if se, ok := errors.AsType[*circleci.StatusError](err); ok && se.StatusCode == http.StatusConflict {
		return newUserError(
			fmt.Sprintf(
				"Environment %s is in use: a plan's sidecar was made from it. "+
					"Delete it once that plan's sidecar is gone.",
				name,
			),
		).
			withCode("factory.environment_in_use").
			withExitCode(ExitAPIError).
			withoutDetail().
			wrap(err)
	}
	return environmentAPIError("delete the environment", err)
}

// environmentClient is the factory client and the org ID of the working
// directory's project, "" when it has none.
func environmentClient() (*circleci.Client, string, error) {
	workDir, err := os.Getwd()
	if err != nil {
		return nil, "", fmt.Errorf("determine working directory: %w", err)
	}
	api, err := factoryPlanClient()
	if err != nil {
		return nil, "", err
	}
	orgID, _ := config.ResolveOrgID(workDir)
	return api, orgID, nil
}

// checkEnvironmentSize reports whether size is factory's default ("") or one
// of environmentSizes.
func checkEnvironmentSize(size string) error {
	if size == "" {
		return nil
	}
	for _, s := range environmentSizes {
		if s == size {
			return nil
		}
	}
	return newUserError(fmt.Sprintf("--size must be one of %s, not %q.", strings.Join(environmentSizes, ", "), size)).
		withCode("command.invalid_args").
		withExitCode(ExitBadArgs).
		withoutDetail()
}

// checkEnvironmentSnapshot returns a usage error unless snapshot is empty or
// a snapshot ID (a UUID).
func checkEnvironmentSnapshot(snapshot string) error {
	if snapshot == "" || uuid.Validate(snapshot) == nil {
		return nil
	}
	return newUserError(fmt.Sprintf("--snapshot must be a snapshot ID (a UUID), not %q.", snapshot)).
		withCode("command.invalid_args").
		withExitCode(ExitBadArgs).
		withoutDetail()
}

// checkEnvironmentRepo returns a usage error unless repo is OWNER/NAME.
func checkEnvironmentRepo(repo string) error {
	owner, name, ok := strings.Cut(repo, "/")
	if ok && owner != "" && name != "" && !strings.Contains(name, "/") {
		return nil
	}
	return newUserError(fmt.Sprintf("--repo must be OWNER/NAME, not %q.", repo)).
		withCode("command.invalid_args").
		withExitCode(ExitBadArgs).
		withoutDetail()
}

// environmentSettingsToCreate is the settings create sends, from its flags and
// the defaults the repo gives.
func environmentSettingsToCreate(
	ctx context.Context, workDir, name, repo, size, contextName, snapshot string,
) (circleci.EnvironmentSettings, error) {
	if repo == "" {
		if org, r, err := gitremote.DetectOrgAndRepoCtx(ctx, workDir); err == nil {
			repo = org + "/" + r
		}
	}
	if repo == "" && snapshot == "" {
		return circleci.EnvironmentSettings{}, newUserError(
			"This project has no GitHub origin; pass --repo OWNER/NAME.").
			withCode("command.invalid_args").
			withExitCode(ExitBadArgs).
			withoutDetail()
	}
	s := circleci.EnvironmentSettings{Name: name, Size: size, ContextName: contextName, SnapshotID: snapshot}
	if repo != "" {
		if err := checkEnvironmentRepo(repo); err != nil {
			return circleci.EnvironmentSettings{}, err
		}
		s.Repos = []string{repo}
		if s.Name == "" {
			_, s.Name, _ = strings.Cut(repo, "/")
		}
	}
	if s.Name == "" {
		return circleci.EnvironmentSettings{}, newUserError(
			"An environment with only a snapshot needs a name; pass --name.").
			withCode("command.invalid_args").
			withExitCode(ExitBadArgs).
			withoutDetail()
	}
	return s, nil
}

// environmentWriteError phrases a failed create or update (verb) in factory
// fac; conflictHint is the suggestion shown when the name is taken.
func environmentWriteError(fac circleci.Factory, verb, name, conflictHint string, err error) error {
	if authErr := notAuthorized(verb+" environments", "", err); authErr != nil {
		return authErr
	}
	if se, ok := errors.AsType[*circleci.StatusError](err); ok && se.StatusCode == http.StatusConflict {
		return newUserError(fmt.Sprintf("Factory %s already has an environment named %q.", fac.Name, name)).
			withCode("factory.environment_exists").
			withSuggestion(conflictHint).
			withExitCode(ExitAPIError).
			withoutDetail().
			wrap(err)
	}
	return environmentAPIError(verb+" the environment", err)
}

// environmentAPIError phrases a failed call, showing factory's own message.
func environmentAPIError(action string, err error) error {
	if authErr := notAuthorized(action, "", err); authErr != nil {
		return authErr
	}
	ue := newUserError(fmt.Sprintf("Could not %s.", action)).
		withCode("factory.environment_api_error").
		withExitCode(ExitAPIError).
		wrap(err)
	if se, ok := errors.AsType[*circleci.StatusError](err); ok && se.ServerMessage != "" {
		ue = ue.withDetail(se.ServerMessage)
	}
	return ue
}

// selectFactory returns the factory named by flag (an ID or a name), or else
// the one factory in the org orgID.
func selectFactory(ctx context.Context, api *circleci.Client, flag, orgID string) (circleci.Factory, error) {
	all, err := api.Factories(ctx)
	if err != nil {
		return circleci.Factory{}, environmentAPIError("list factories", err)
	}
	if flag != "" {
		var matches []circleci.Factory
		for _, f := range all {
			if f.ID == flag {
				return f, nil
			}
			if f.Name == flag {
				matches = append(matches, f)
			}
		}
		if len(matches) == 1 {
			return matches[0], nil
		}
		msg := fmt.Sprintf("No factory matches --factory %q.", flag)
		if len(matches) > 1 {
			msg = fmt.Sprintf("--factory %q matches several factories.", flag)
		} else if len(all) == 0 {
			return circleci.Factory{}, factoryChoiceError(msg+" You can view no factories.", nil)
		}
		return circleci.Factory{}, factoryChoiceError(msg, firstNonEmpty(matches, all))
	}
	candidates := all
	if orgID != "" {
		candidates = nil
		for _, f := range all {
			if f.OrgID == orgID {
				candidates = append(candidates, f)
			}
		}
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	switch {
	case len(candidates) == 0 && orgID != "":
		return circleci.Factory{}, factoryChoiceError(fmt.Sprintf("No factory in org %s.", orgID), all)
	case len(candidates) == 0:
		return circleci.Factory{}, factoryChoiceError("You can view no factories.", nil)
	}
	return circleci.Factory{}, factoryChoiceError("There is more than one factory to choose from.", candidates)
}

func firstNonEmpty(a, b []circleci.Factory) []circleci.Factory {
	if len(a) > 0 {
		return a
	}
	return b
}

// factoryChoiceError is a user error msg listing factories as "NAME (ID)".
func factoryChoiceError(msg string, factories []circleci.Factory) error {
	var b strings.Builder
	b.WriteString(msg)
	for _, f := range factories {
		fmt.Fprintf(&b, "\n  %s (%s)", f.Name, f.ID)
	}
	return newUserError(b.String()).
		withCode("command.invalid_args").
		withSuggestion("Pass --factory with the name or ID of the one to use.").
		withExitCode(ExitBadArgs).
		withoutDetail()
}

// findEnvironment returns the environment arg names, by ID or by name within
// the selected factory. It also returns a label for the environment's factory:
// the factory's name when arg is looked up by name, or the factory's ID when
// arg is a UUID (fetched directly, with no factory lookup).
func findEnvironment(
	ctx context.Context, api *circleci.Client, arg, factoryFlag, orgID string,
) (*circleci.Environment, string, error) {
	if uuid.Validate(arg) == nil {
		env, err := api.Environment(ctx, arg)
		if se, ok := errors.AsType[*circleci.StatusError](err); ok && se.StatusCode == http.StatusNotFound {
			return nil, "", newUserError(fmt.Sprintf("No environment with ID %s.", arg)).
				withCode("factory.environment_not_found").
				withSuggestion("List them with 'chunk factory environment list'.").
				withExitCode(ExitNotFound).
				withoutDetail().
				wrap(err)
		}
		if err != nil {
			return nil, "", environmentAPIError("get the environment", err)
		}
		return env, env.FactoryID, nil
	}
	fac, err := selectFactory(ctx, api, factoryFlag, orgID)
	if err != nil {
		return nil, "", err
	}
	envs, err := api.ListEnvironments(ctx, fac.ID)
	if err != nil {
		return nil, "", environmentAPIError("list environments", err)
	}
	for _, e := range envs {
		if e.Name == arg {
			return &e, fac.Name, nil
		}
	}
	return nil, "", newUserError(fmt.Sprintf("Factory %s has no environment named %q.", fac.Name, arg)).
		withCode("factory.environment_not_found").
		withSuggestion(
			"List them with 'chunk factory environment list', " +
				"or create one with 'chunk factory environment create'.").
		withExitCode(ExitNotFound).
		withoutDetail()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func sizeText(size string) string {
	if size == "" {
		return "default"
	}
	return size
}

func contextText(name string) string {
	if name == "" {
		return "none"
	}
	return name
}

// snapshotText is the snapshot column: its ID, or none; short drops the
// explanation of none that the detail block gives.
func snapshotText(id string, short bool) string {
	switch {
	case id != "":
		return id
	case short:
		return "none"
	}
	return noSnapshot
}

func printEnvironmentDetails(streams iostream.Streams, e circleci.Environment) {
	streams.Printf("  Repo:     %s\n", orDash(strings.Join(e.Repos, ", ")))
	streams.Printf("  Size:     %s\n", sizeText(e.Size))
	streams.Printf("  Context:  %s\n", contextText(e.ContextName))
	streams.Printf("  Snapshot: %s\n", snapshotText(e.SnapshotID, false))
}

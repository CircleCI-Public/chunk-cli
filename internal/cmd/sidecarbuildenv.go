package cmd

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/CircleCI-Public/chunk-cli/internal/config"
	"github.com/CircleCI-Public/chunk-cli/internal/iostream"
	"github.com/CircleCI-Public/chunk-cli/internal/sidecar"
	"github.com/CircleCI-Public/chunk-cli/internal/ui"
)

// defaultBuildImage is the image factory's conductor starts session sidecars
// from when an environment has no snapshot, so a build starts where a
// session would.
const defaultBuildImage = "cimg-go:1.27.3-claude"

// newSidecarBuildEnvCmd is a proof of concept for setting an environment up
// from each repo's .chunk/setup script: what factory's conductor would do in
// an EnvironmentBuild, run by hand through the public sidecar API.
func newSidecarBuildEnvCmd() *cobra.Command {
	var orgID, image, size, name, sidecarID, cloneRoot string
	var repos, setups []string
	var keep, skipClaude bool

	cmd := &cobra.Command{
		Use:    "build-env",
		Hidden: true,
		Short:  "Build a snapshot of an environment from its repos' .chunk/setup scripts (experimental)",
		Long: `Create a sidecar with no context, so no secrets, clone each --repo to where
factory keeps its clones, run each repo's .chunk/setup there, bring Claude Code
up to date, then snapshot the sidecar and delete it.

Pin the snapshot on a factory environment to start its session sidecars from it.

--setup OWNER/NAME=FILE runs FILE as that repo's setup in place of its
committed .chunk/setup, to try a script before committing it.

Example:
  chunk sidecar build-env --repo circleci/factory --setup circleci/factory=./factory-setup.sh`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			streams := iostream.FromCmd(cmd)
			status := newStatusFunc(streams)

			if len(repos) == 0 {
				return &userError{msg: "No repos given.", suggestion: "Pass --repo OWNER/NAME, once per repo.", errMsg: "no repos"}
			}
			for _, r := range repos {
				if owner, repoName, ok := strings.Cut(r, "/"); !ok || owner == "" || repoName == "" || strings.Contains(repoName, "/") {
					return &userError{msg: fmt.Sprintf("Repo %q is not OWNER/NAME.", r), errMsg: "bad repo " + r}
				}
			}
			if size != "" && !sidecar.ValidSize(size) {
				return &userError{msg: fmt.Sprintf("Invalid size %q.", size), suggestion: "Use one of: " + strings.Join(sidecar.Sizes, ", ") + ".", errMsg: "bad size " + size}
			}
			overrides, err := readSetupOverrides(setups, repos)
			if err != nil {
				return err
			}

			rc, _ := config.Resolve("", "", insecureStorageFlag(cmd))
			client, err := ensureCircleCIClient(ctx, cmd, rc, streams, ui.PromptHidden)
			if err != nil {
				return err
			}

			if sidecarID == "" {
				wd, _ := os.Getwd()
				resolvedOrg, err := resolveOrgID(orgID, wd, orgPicker(ctx, client, rc.CircleCITokenSource, streams))
				if err != nil {
					return err
				}
				scName := "build-env-" + time.Now().UTC().Format("20060102-150405")
				sizeNote := ""
				if size != "" {
					sizeNote = ", size " + size
				}
				status(iostream.LevelStep, fmt.Sprintf("Creating build sidecar %q from %s%s...", scName, image, sizeNote))
				sc, err := sidecar.Create(ctx, client, resolvedOrg, scName, image, size)
				if err != nil {
					if authErr := notAuthorized("create sidecars", rc.CircleCITokenSource, err); authErr != nil {
						return authErr
					}
					return &userError{msg: msgCouldNotCreateSidecar, suggestion: suggestionNetworkRetry, err: err}
				}
				sidecarID = sc.ID
				status(iostream.LevelDone, fmt.Sprintf("Created build sidecar %s (%s)", sc.Name, sc.ID))
			}

			start := time.Now()
			builds, buildErr := sidecar.BuildEnv(ctx, sidecar.BuildEnvOptions{
				Client:     client,
				SidecarID:  sidecarID,
				Repos:      repos,
				Setups:     overrides,
				CloneRoot:  cloneRoot,
				SkipClaude: skipClaude,
				Streams:    streams,
				Status:     status,
			})
			elapsed := time.Since(start).Round(time.Second)

			streams.ErrPrintln("")
			for _, b := range builds {
				setup := "no setup"
				if b.Setup != "" {
					setup = "setup sha256 " + b.Setup[:12]
					if b.Override {
						setup += " (override)"
					}
				}
				streams.ErrPrintf("  %s @ %.12s, %s\n", b.Repo, b.Commit, setup)
			}
			if buildErr != nil {
				streams.ErrPrintf("\nBuild failed after %s. The build sidecar %s is kept for debugging:\n", elapsed, sidecarID)
				streams.ErrPrintf("  chunk sidecar ssh --sidecar-id %s\n", sidecarID)
				streams.ErrPrintf("  chunk sidecar delete --sidecar-id %s\n", sidecarID)
				return sidecarSetupError(ctx, buildErr, rc.CircleCITokenSource)
			}
			status(iostream.LevelDone, fmt.Sprintf("Built in %s", elapsed))

			if keep {
				streams.ErrPrintf("\nKept build sidecar %s without a snapshot (--keep).\n", sidecarID)
				return nil
			}

			if name == "" {
				// Snapshot names take only lowercase letters, digits, - and _.
				name = "env-" + strings.ToLower(strings.NewReplacer("/", "-", ".", "-").Replace(strings.Join(repos, "_"))) + "-" + time.Now().UTC().Format("20060102-150405")
				if len(name) > 255 {
					name = name[:255]
				}
			}
			status(iostream.LevelStep, fmt.Sprintf("Snapshotting %s as %q...", sidecarID, name))
			snap, err := client.CreateSnapshot(ctx, sidecarID, name)
			if err != nil {
				return &userError{msg: "Could not snapshot the build sidecar.", suggestion: "It is kept: chunk sidecar delete --sidecar-id " + sidecarID, err: err}
			}
			status(iostream.LevelDone, "Created snapshot "+snap.ID)
			if err := client.DeleteSidecar(ctx, sidecarID); err != nil {
				status(iostream.LevelWarn, fmt.Sprintf("Could not delete build sidecar %s: %v", sidecarID, err))
			} else {
				status(iostream.LevelDone, "Deleted build sidecar "+sidecarID)
			}
			streams.Println(snap.ID)
			return nil
		},
	}

	cmd.Flags().StringArrayVar(&repos, "repo", nil, "Repo to clone and set up, OWNER/NAME (repeatable, in order)")
	cmd.Flags().StringArrayVar(&setups, "setup", nil, "OWNER/NAME=FILE: run FILE as the repo's setup instead of its .chunk/setup (repeatable)")
	cmd.Flags().StringVar(&orgID, "org-id", "", "Organization ID")
	cmd.Flags().StringVar(&image, "image", defaultBuildImage, "Image to build from")
	cmd.Flags().StringVar(&size, "size", "", "Build sidecar size, which the snapshot and so its session sidecars keep: "+strings.Join(sidecar.Sizes, ", ")+" (default large)")
	cmd.Flags().StringVar(&name, "name", "", "Snapshot name (generated if not given)")
	cmd.Flags().StringVar(&sidecarID, "sidecar-id", "", "Build on this sidecar instead of creating one")
	cmd.Flags().StringVar(&cloneRoot, "clone-root", "", "Sidecar dir to clone under (default "+sidecar.DefaultCloneRoot+")")
	cmd.Flags().BoolVar(&keep, "keep", false, "Keep the build sidecar and take no snapshot")
	cmd.Flags().BoolVar(&skipClaude, "skip-claude", false, "Leave Claude Code as the image has it")
	return cmd
}

// readSetupOverrides reads each OWNER/NAME=FILE in setups, keyed by repo. Each
// repo must be one of repos.
func readSetupOverrides(setups, repos []string) (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, s := range setups {
		repo, file, ok := strings.Cut(s, "=")
		if !ok || repo == "" || file == "" {
			return nil, &userError{msg: fmt.Sprintf("--setup %q is not OWNER/NAME=FILE.", s), errMsg: "bad --setup " + s}
		}
		found := false
		for _, r := range repos {
			found = found || r == repo
		}
		if !found {
			return nil, &userError{msg: fmt.Sprintf("--setup names %s, which is not a --repo.", repo), errMsg: "setup for unknown repo " + repo}
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, &userError{msg: fmt.Sprintf("Could not read setup script %s.", file), err: err}
		}
		out[repo] = data
	}
	return out, nil
}

# CLI Command Tree

Complete command reference for the `chunk` CLI.

## Command Tree

```
chunk
├── auth
│   ├── login                       # Log in to CircleCI via browser (recommended)
│   │   --no-browser                # Print the login URL instead of opening a browser
│   ├── signup                      # Sign up for a new CircleCI account via browser
│   │   --no-browser                # Print the signup URL instead of opening a browser
│   ├── set <provider>               # Store credential (circleci | anthropic | anthropic-oauth | github)
│   ├── status                      # Check authentication status (CircleCI, Anthropic, GitHub)
│   └── remove <provider>           # Remove stored credential (circleci | anthropic | anthropic-oauth | github)
│
├── org                             # Manage CircleCI organizations
│   └── create <name>               # Create a new standalone CircleCI organization
│
├── config
│   ├── show                        # Display resolved configuration
│   │   --json                      # Output as JSON
│   ├── set <key> <value>           # Set a config value (see Config keys below)
│   └── unset <key>                 # Remove a key from .chunk/config.json
│
├── init                            # Initialize project configuration
│   --force                         # Overwrite existing config
│   --skip-hooks                    # Skip git pre-commit hook installation
│   --skip-validate                 # Skip validate command detection
│   --skip-completions              # Skip shell completion installation
│   --skip-skills                   # Skip agent skill installation
│   --skip-test-suites              # Skip .circleci/test-suites.yml scaffolding (default: true; pass =false to generate)
│   --project-dir <path>            # Project directory (defaults to cwd)
│
├── task
│   ├── run                         # Trigger a task run
│   │   --definition <name|uuid>    # Definition name or UUID (required)
│   │   --prompt <text>             # Prompt text (required)
│   │   --branch <branch>           # Branch override
│   │   --new-branch                # Create a new branch
│   │   --no-pipeline-as-tool       # Disable pipeline-as-tool mode
│   │   --json                      # Output as JSON
│   └── config                      # Set up .chunk/run.json for this repository
│       --force                     # Overwrite existing configuration without confirmation
│
├── skill
│   ├── install                     # Install all skills
│   │   --agent <name>              # Agent to install for: claude, codex, opencode (repeatable or comma-separated)
│   └── list                        # List skills and install status
│
├── mutate [path]                   # Find test coverage gaps via mutation testing
│   --parallel <n>                  # Sidecar pool capacity (0: enumerate only)
│   --max <n>                       # Limit the number of mutations (0: no limit)
│   --output <table|json>           # Enumeration output format
│   --test-cmd <command>            # Test command override
│   --test-timeout <duration>       # Per-mutation test timeout
│   --org-id <id>                   # CircleCI organization ID
│   --destroy-pool                  # Delete pool sidecars after the run
│
├── validate                        # Run validation commands
│   [name]                          # Optional: run a specific named command
│   --dry-run                       # Print commands without executing
│   --list                          # List all configured commands
│   --json                          # Output as JSON (only applies with --list)
│   --cmd <command>                 # Run an inline command
│   --save                          # Save --cmd to config
│   --remote                        # Run using the active sidecar pool
│   --parallel <n>                  # Max sidecars for remote commands (0: auto, up to 3)
│   --mark-remote                   # Mark [name] (or all commands) remote in config, then exit
│   --sidecar-id <id>               # Run remote commands on this sidecar or fail; never creates another
│   --org-id <id>                   # Organization ID (used when creating a new sidecar)
│   --workdir <path>                # Working directory on sidecar
│   --project <path>                # Override project directory
│   -e / --env KEY=VALUE            # Set env var in remote sidecar session (repeatable)
│   --env-file <path>               # Env file to load (default: .env.local; pass a path to override)
│   --async                         # Run in the background via the chunk daemon; results are read later
│   │
│   ├── results                     # Print results of finished background runs, then forget them
│   │   --project <path>            # Override project directory
│   │
│   └── variants <variants-file>    # Run code variants on a temporary sidecar pool
│       --name <command>            # Validate command to run (default: all remote commands)
│       --parallel <n>              # Maximum pool capacity (default 5)
│       --timeout <seconds>         # Per-command timeout when the command sets none (0 for no limit)
│       --org-id <id>               # Organization ID
│       --image <id>                # Snapshot image ID (default: validation.sidecarImage)
│       --workdir <path>            # Remote working directory
│
├── signoff                         # Run the validation commands on a snapshot of the working tree and report each as a factory check run
│   --force                         # Run every command, even one an earlier run on this tree signed off
│   --flow-id <id>                  # The factory flow this signoff is part of, posted with each check run
│
├── sidecar
│   ├── list                        # List sidecars
│   │   --org-id <id>               # Organization ID
│   │   --all                       # List all sidecars in the org (requires org admin)
│   │   --json                      # Output as JSON
│   ├── create                      # Create a sidecar
│   │   --org-id <id>               # Organization ID (see Org ID resolution)
│   │   --name <name>               # Sidecar name (auto-generated if omitted)
│   │   --image <image>             # Snapshot ID, or a system image name such as cimg-go:1.27-claude
│   │   --size <size>               # small, medium, large (default), xlarge or 2xlarge; not with a snapshot
│   ├── delete <sidecar-id>         # Delete a sidecar
│   │   -f / --force                # Skip confirmation prompt
│   ├── use <id>                    # Set the active sidecar for this project
│   ├── current                     # Show the active sidecar
│   │   --json                      # Output as JSON
│   ├── forget                      # Clear the active sidecar
│   ├── exec                        # Execute command in sidecar
│   │   --sidecar-id <id>           # Sidecar ID (defaults to active sidecar)
│   │   --command <cmd>             # Command to run (required)
│   │   --args <args>               # Command arguments
│   ├── logs <command-id>           # Print output of a command that ran on a sidecar
│   │   -f / --follow               # Keep printing until the command exits
│   ├── add-ssh-key                 # Add SSH key to sidecar
│   │   --sidecar-id <id>           # Sidecar ID (defaults to active sidecar)
│   │   --public-key <key>          # SSH public key string
│   │   --public-key-file <path>    # Path to public key file
│   ├── ssh                         # SSH into sidecar (stdin forwarded when piped)
│   │   --sidecar-id <id>           # Sidecar ID (defaults to active sidecar)
│   │   -e / --env KEY=VALUE        # Set env var in remote session (repeatable)
│   │   --env-file <path>           # Env file to load (default: .env.local; pass a path to override)
│   ├── sync                        # Sync files to sidecar
│   │   --sidecar-id <id>           # Sidecar ID (defaults to active sidecar)
│   │   --workdir <path>            # Destination path on sidecar (auto-detected when omitted)
│   │   --checkout                  # Sync via git checkout/patch instead of bundle (requires branch pushed to GitHub)
│   ├── env                         # Detect tech stack and print environment spec as JSON
│   │   --dir <path>                # Directory to analyse (default: .)
│   │   --no-save                   # Print only, do not save to .chunk/config.json
│   ├── build                       # Generate Dockerfile and build test image from env spec
│   │   --dir <path>                # Directory to write Dockerfile.test and build from
│   │   --tag <tag>                 # Image tag (e.g. myapp:latest)
│   ├── setup                       # Detect env, sync files, and run install steps
│   │   --dir <path>                # Directory to detect environment in (default: .)
│   │   --sidecar-id <id>           # Sidecar ID (defaults to active sidecar)
│   │   --org-id <id>               # Organization ID (used when creating a new sidecar)
│   │   --name <name>               # Sidecar name (used when creating a new sidecar)
│   │   --skip-sync                 # Skip syncing files to the sidecar, and running .chunk/setup
│   │   --force                     # Re-detect environment even if cached
│   │   -e / --env KEY=VALUE        # Set env var in remote sidecar session (repeatable)
│   │   --env-file <path>           # Env file to load (default: .env.local; pass a path to override)
│   └── snapshot
│       ├── create                  # Snapshot a sidecar, then delete the source sidecar
│       │   --sidecar-id <id>       # Sidecar ID (defaults to active sidecar)
│       │   --name <name>           # Snapshot name (required)
│       │   --skip-config           # Don't record it as validation.sidecarImage
│       ├── get <snapshot-id>       # Get a snapshot by ID
│       │   --json                  # Output as JSON
│       └── list                    # List snapshots
│           --org-id <id>           # Organization ID
│           --json                  # Output as JSON
│
├── factory                         # Plan changes and build them in factory
│   ├── plan [request]              # Plan a change in factory, on one of your factory workers
│   ├── bootstrap                   # Set up this project for chunk factory: config and sidecar image
│   └── environment                 # Manage the environments factory makes plans' sidecars from
│       ├── create                  # Create one for this repo (--name, --repo, --size, --context, --snapshot, --factory, --json)
│       ├── list                    # List the factory's environments (--factory, --json)
│       ├── show <env>              # Print one, by ID or name (--factory, --json)
│       ├── update <env>            # Change only the settings given; "" clears one (--name, --repo, --size, --context, --snapshot, --factory, --json)
│       └── delete <env>            # Delete one (--force, --factory)
│       --skip-sidecar              # Leave out setting up and recording the sidecar image
│       --snapshot-name <name>      # Name the sidecar image's snapshot (default: <repo>-<YYYY-MM-DD>-<HHMMSS>)
│       --org-id <id>               # Organization ID
│       --image <id>                # Image the sidecar starts from (default: cimg-base:2026.09-claude)
│       --json                      # Output as JSON
│
├── watch                           # Plan and follow your factory flows
│
├── conflicts                       # Report whether this branch still merges cleanly into its merge target
│   --project <path>                # Override project directory
│   --hook                          # Emit Claude Code hook JSON so the notice reaches the agent
│   --json                          # Print the raw conflict report as JSON
│
├── completion
│   ├── install                     # Install zsh completion
│   └── uninstall                   # Remove zsh completion
│
└── upgrade                         # Update to latest version, and the stored factory
```

## Behavior Decisions

- `auth login` and `auth signup` both use OAuth and store the resulting token in the system keychain (or `~/.config/chunk/config.json` with `--insecure-storage`). They differ only in which page the browser opens: login for existing accounts, signup for new ones. Use `--no-browser` to print the URL instead of opening it automatically.
- `auth signup` fails with a user-friendly error if a CircleCI token is already stored; run `chunk auth remove circleci` first to clear it. Existing accounts should use `chunk auth login`.
- After a successful `auth signup`, chunk checks whether the new account belongs to any organization. If it belongs to none, chunk prompts for a name and creates a standalone org, so the first sidecar command does not fail on having none. Without a terminal it prints a warning pointing at `chunk org create <name>` instead; the signup itself still succeeds.
- Commands that resolve an org (sidecar, validate, init, mutate, prune) offer the same org creation prompt when the account has no organizations. Without a terminal, or with `CI` set, sidecar, validate, mutate and prune fail with a suggestion to run `chunk org create <name>` or pass `--org-id`; `init` prints a warning and finishes without writing an org ID.
- `org create` is hidden from the default help output. It requires CircleCI authentication and creates a standalone org (not tied to a VCS provider), printing the org name, ID, and slug on success.
- `skill install` asks which agents to install for, with the ones already set up checked. With `--user` it offers only agents whose config directory exists. Without a terminal, with `CI` set, or with `--json`, it installs nothing and exits 2 unless `--agent` names them.
- `task run` defaults to pipeline-as-tool mode; use `--no-pipeline-as-tool`
  to disable.
- `config set` user keys: `model`, `telemetry`, `notifications`. Project keys (`.chunk/config.json`):
  `orgID`, `validation.sidecarImage`. Credentials use `chunk auth set`, not `config set`.
- `config unset` removes a project key that `config set` can set from
  `.chunk/config.json`, and `validation` with it when that leaves it empty.
  Every other key stays as it is, including ones this version does not know.
  A key that is not set is not an error. A missing, extra or empty key, an
  unknown key and a user key are refused with exit code 2.
- Validation commands run remotely by default. Set `local: true` on a command to
  run it in the local working tree. `remote: true` remains an explicit,
  backwards-compatible annotation; setting both fields is invalid.
- `validate --mark-remote` sets `remote: true` and clears `local: true` on commands
  in `.chunk/config.json`, then exits. With a `[name]` it marks that one command;
  without it every configured command **except `role: autofix`** ones, which it
  names as skipped — a formatter that runs on the sidecar rewrites files there and
  the edits never reach the local working tree. Naming an autofix command marks it
  anyway, for the caller who means it. Commands already marked are reported as no
  change. `chunk sidecar setup` marks install and gate commands automatically, so
  `--mark-remote` is for the rest: a sidecar set up by hand, or a command whose
  role does not qualify. Unmarking is still a hand edit of the config.
- Command placement is independent of `validation.sidecarImage`: explicit local
  commands stay local, while unspecified and explicitly remote commands use the
  managed sidecar pool. `--local` remains the whole-run local override.
- A run of several commands starts with the local `role: autofix` ones, then the
  remote batch, then the remaining local commands, keeping configured order
  within each. The remote batch syncs the working tree when it starts, so a
  formatter has to finish first for its rewrites to reach the gates.
- **Within the remote batch, independent commands run on separate sidecars, not
  one after another on a single one.** A batch with several remote commands
  (`test`, `lint`, `acceptance-test`, ...) uses up to `defaultValidateParallelism`
  (3) sidecars at once by default, each pulling the next unstarted command from
  the list, matching how `mutate --parallel` and `validate variants --parallel`
  already spread work across a pool. `--parallel <n>` overrides the cap in
  either direction; `PlanCommands` still clamps it to the number of remote
  commands actually selected, so a single-command run never provisions more
  than one. Sidecars a run creates to fill out that pool are kept for reuse by
  later runs rather than torn down when a smaller run only needs one of them.
  Recreating a sidecar costs a full initial sync, so shrinking on every small
  run would make the common case pay for the parallel one.
- **A command with `"parallelism": N` (N ≥ 2) runs N times at once on a pool
  of its own**, named `validate-<command>-<hash>`, kept and reused like the
  shared pool, and not counted toward `--parallel`. Each run's environment has
  `CIRCLE_PARALLEL_TOTAL=N` and `CIRCLE_PARALLEL_INDEX` (0 to N-1, each once);
  chunk sets nothing else, so the command must split its own work from those
  two variables. The command passes only if every run passes; its runs are
  labelled `test [1/N]` … in status. A sidecar that does not come up only
  delays its run: another sidecar of the pool takes it, with its index.
  With `--sidecar-id`, `--local` or `local: true`, the N runs happen one after
  another, on that sidecar or in the local tree, each with its own
  `CIRCLE_PARALLEL_INDEX`. `chunk signoff` runs the command on the same pool;
  see its bullets below.
- **Snapshot selection.** When a sidecar has to be created and no
  `validation.sidecarImage` is recorded (project-level or per-command), `chunk`
  picks one of the org's snapshots instead of booting the bare default image.
  A snapshot matches on its name and tag, split into tokens: the repo name
  (from the git remote, then `vcs.repo`, then the directory name) outranks the
  detected stack, and the org's own snapshot outranks an equivalent system one.
  Matching is token-based, so `go` matches `go-base` but not `mongo-api`. When
  nothing matches, the default image is used and the reason is printed —
  guessing the wrong prepared environment produces failures that look like the
  repo's own. Selection never fails a run: an unreachable snapshot API is
  warned about and treated as no match.
  The choice is made again each time `chunk validate` or `chunk signoff` has to
  create a sidecar: an image that an earlier run used is not reused once the
  config stops naming it.
  Before creating any, the run prints how many sidecars it creates, from which
  image, and which existing ones it keeps or replaces.
  A run handed to the chunk daemon picks the image of its temporary sidecar in
  the same way.
- **`sidecar create --size` without `--image` boots the default image**
  at that size. It ignores `validation.sidecarImage` and skips snapshot
  selection, since a snapshot keeps the size of the sidecar it was taken from.
  With `--image`, the image must be a system image.
- **Keys in `chunk ui` and `chunk factory plan` follow one set of rules**, so
  a key means the same thing on both screens. `↑↓` and `j k` move,
  `g`/`G` and `home`/`end` go to the first and last, `pgup`/`pgdn` page and
  `ctrl+u`/`ctrl+d` page by half, on every list and pane. `?` shows every key the screen answers to; `?` or `esc` closes it. `tab` moves the keyboard to the next control on a screen and `shift+tab` to the previous one, wrapping at both ends, in the order the screen is drawn: on Flows the list; on a plan its Overview, then its plan (a new plan's form first: Title, Factory, Request, Create plan); and last the chat, while one is shown beside the screen. A control that is hidden or has nothing to do is skipped; a screen with one control does nothing on `tab`, and neither does a chat that covers the screen. The key list, full screen, a question and an open comment keep the keyboard, and `tab` does not leave them. Footer hints name where `tab` goes next. `enter` goes in or confirms and `esc` goes
  back one level, cancelling a comment, selection or prompt first when there is one; `esc` never quits, so where there is nowhere to go back to it does nothing. `q`, wherever no text is being typed, closes the screen: a plan opened from the list goes back to it, and the list, or a screen run on its own, quits. `ctrl+c` always quits, from any screen; where that would drop unsent comments or a request it asks for a second press first, naming each plan that holds them and what it holds. `ctrl+o` shows a chat beside any
  screen, or gives it the keyboard, and hides it from there. `ctrl+x` shows the pane with the keyboard full
  screen, without the other panes, borders or footer, and gives the mouse back
  to the terminal so its own selection copies the text; `ctrl+x` or `esc`
  brings the screen back. In full screen only the scroll keys (`↑↓ j k`,
  `pgup`/`pgdn`, `ctrl+u`/`ctrl+d`, `g`/`G`, `home`/`end`) do anything, besides `ctrl+x`/`esc`
  to leave and `ctrl+c`, which leaves full screen and quits as usual; other keys
  are ignored. A lowercase key is the common action and its
  capital the bigger one (`n` and `N` go to the next and previous comment). Plain letters are never actions while a text
  box has focus. Footer hints read `key action`, in lowercase.
- Telemetry is opt-out. Events are anonymous until you authenticate with
  CircleCI; after that they include your CircleCI user ID, and earlier
  anonymous events from the same install are linked to it. They never include
  flag values, argument values, names or email addresses. It's disabled by the
  `CHUNK_NO_TELEMETRY` / `NO_ANALYTICS` / `DO_NOT_TRACK` / `CI` environment
  variables (first match wins, in that order), or `chunk config set telemetry false`.
- **Org ID resolution** for `sidecar create`, `sidecar list`, and other sidecar
  subcommands that need an org (in order): `--org-id` flag → `CIRCLECI_ORG_ID`
  env var → `orgID` in `.chunk/config.json` → interactive org picker (TTY only).
  Non-interactive sessions (agents, CI) should set `orgID` in project config or
  pass `--org-id` / `CIRCLECI_ORG_ID`.
- **`conflicts` is advisory and always exits 0.** It reports what the watch
  daemon already computed and never previews a merge itself, so it returns
  immediately. It is deliberately incapable of failing: run from an agent's
  commit hook, a non-zero exit would block the commit, and a merge conflict
  with the default branch is information rather than a reason to stop. With no
  daemon running, `--hook` prints nothing at all —
  the daemon is optional, and announcing its absence on every commit would be
  noise — while a manual run says why there is no answer.
- **`conflicts --json` always emits one shape.** Output is a `ConflictReport`
  whether or not there is an answer, so `.known` is always present and a
  consumer never has to tell a report apart from an error object. `.conflict` is
  a pointer and is omitted in one case, so a script must guard it before
  dereferencing:

  | | `known` | `conflict` |
  |---|---|---|
  | No daemon, or a socket it cannot reach | `false` | reason in `conflict.unavailable` |
  | Daemon up, project not tracked | `false` | reason in `conflict.unavailable` |
  | Daemon up, tracked, no check has run yet | `true` | **absent** |
  | Tracked and checked, but not comparable | `true` | reason in `conflict.unavailable` |
  | Tracked and checked | `true` | `conflict.conflicted` is the answer |

  So `known: false` always carries its reason in `conflict.unavailable`, and the
  only report without a `conflict` object at all is the tracked project whose
  first check has not finished. `conflict.unavailable` is the one field for
  every "there is no answer, and here is why": no daemon, an untracked project,
  a detached HEAD, an unfetched target, or a branch that is its own merge
  target.
- **What `conflicts` compares.** The daemon previews merging each project's
  branch into the default branch on `origin`, falling back to `upstream`
  (`DefaultRemoteBranchIn`), re-checking every 60s and refreshing the target's
  remote-tracking ref every 3 minutes. The comparison covers **committed
  history only** — uncommitted work in the tree is invisible to it. A detached
  HEAD, a repo with no recorded default branch, and a branch that is itself the
  merge target all produce "no answer" rather than a clean bill of health.
- **`ui` works with this machine's daemon only.** Its chat and the daemon
  check in its header are this machine's, so with `CHUNK_DAEMON_REMOTE_ADDR`
  set `ui` refuses to start (`ui.remote_unsupported`), before it checks for a
  terminal, and says to unset the variable; the variable keeps its meaning for
  the other daemon clients. The header turns red with `unreachable` when the
  daemon stops answering, and the daemon is started again. Flows and plans
  themselves are factory's: reading, approving, claiming and releasing a plan
  are calls to factory, and a worker plans and builds it, so none of it goes
  through the chunk daemon.
- **`ui` takes no directories.** Flows are the signed-in user's wherever it
  is run, and new plans are made in the project it was opened in, which it
  registers and checks (a repository with an `origin` and something to check a
  build with) when the plan opens; outside a repository the dashboard notes
  `could not open the plan: open chunk ui in a local repository to make a
  plan`. An existing plan opens fully with no local checkout of its repo:
  approving, resuming (`R`) and stopping (`S`) are factory calls. An argument
  exits 2. `--focus` and `--all` still parse, deprecated,
  and do nothing.
- **`chunk ui` is the recommended way to follow factory work.** It shows
  your flows in factory and opens their plans. So on a terminal chunk points
  there when it helps: once an approved plan starts building, after
  `chunk init`, and in bare `chunk` help. These pointers are left out with
  `--json`, in CI (`CI` set), and when stdout or stderr is not a terminal (a
  log file, a pipe), so none of those changes anything already being parsed.
  Chunk never opens `ui` for you.
- **`chunk ui` and `chunk factory plan` use the terminal's own colours.** Every
  colour they draw is one of the terminal's 16 ANSI colours, picked separately
  for light and dark backgrounds, so they follow the user's terminal theme.
  Markdown, code highlighting included, uses the same colours.
  The one exception is the chunk logo in chunk ui's empty preview pane (while
  flows load, or when there are none), drawn in chunk's brand yellow on dark
  terminals and navy on light ones.
- **`factory plan` creates a plan in factory and hands it to one of your
  factory workers, then follows it, approves it and watches it build.** It
  opens a flow screen. A one-row
  strip under the header shows the plan's stage (`Created`, `Planning`,
  `Building`, `Integrating` or `Done`), what is happening now (the factory
  task and its unit) and what comes next, e.g.
  `Building · Now: Build unit · Unit 2: parser · Next: chunk: build-unit`
  (`Next: you approve the plan · ctrl+s`, `Waiting on <blocker>`). The pane on
  the left is titled New plan until the plan exists and holds the Title, Factory
  and Request boxes, then Overview. On a new plan, `ctrl+x` on that pane shows the
  title, factory and request as plain text, full screen. The Overview shows the plan's Outcome; its Sub-flows, the open
  sub-plans; an Activity timeline of the stages (Created, Planning, Building,
  Integrating, Done), newest first, where each stage holds what this screen
  saw happen in it (your request and chunk's own failures; a stage's log
  lists them newest first, as the timeline does), and, for the
  stage the flow is in, what factory says of its progress (each unit ✓ done,
  ▸ being built, ○ to do), the pull request (its number, merge status and deviations); select it and press `enter` for its diff, and the
  comments waiting to be sent; and Related, the plan's parent and the plans
  blocking it. `↑`/`↓` move over its rows, and `enter` expands the Outcome
  or a stage, or, from `chunk ui`, opens a related plan. The right pane is
  the plan, rendered as markdown (a markdown link is underlined and opens its
  URL in terminals that support hyperlinks; only `http` and `https` links
  do). `tab` moves the keyboard from the Overview to the plan and from the
  plan back, and `shift+tab` goes the other way; on a new plan the form comes
  first, as below. The keyboard starts in the plan while the plan is being
  planned, and in the Overview after.

  The Overview's Pull request section shows the PR's URL and a status line:

  | Status line | Meaning |
  | --- | --- |
  | `merged` | GitHub merged the PR. |
  | `closed` | The PR was closed without merging. |
  | `draft` | The PR is a draft. |
  | `has conflicts` | The PR conflicts with its base. |
  | `checking mergeability…` | GitHub has not worked out whether it merges. |
  | `behind BASE` | The PR is behind its base branch BASE. |
  | `blocked by required reviews or checks` | GitHub's rules block the merge. |
  | `factory still integrating` | The PR is ready, but factory does not wait on your merge yet. |
  | `ready to merge (METHOD)` | `ctrl+s` merges it with METHOD: merge commit, squash or rebase. |
  | `ready to merge (METHOD) · some checks failing` | As above; non-required checks fail. |
  | `set GITHUB_TOKEN to merge from here` | There is no GitHub token, so the screen cannot read the PR. |
  | `cannot read the PR` | The PR's URL is not one the screen can read. |

  Selecting the Pull request row and pressing `enter` opens the PR's diff from
  GitHub full screen in the plan screen. Added lines are green, removed lines
  red, and file headers and `@@` hunk lines dim; there is no syntax
  highlighting. The header names the PR, its base and head branches and the
  head's short sha. `↑`/`↓` or `j`/`k` scroll a line, `pgup`/`pgdn` a page,
  `ctrl+u`/`ctrl+d` half a page, and `g`/`G` go to the first and last line;
  `esc` or `q` closes the view. `ctrl+s` merges the PR when it is ready, as
  described for `ctrl+s` below; if the PR's head has moved since the diff was
  loaded, the view loads the new diff. A diff GitHub will not send
  because it is too large, and any other error reading it, shows the PR's URL
  to open instead.

  While a worker holds the plan, the Overview shows what the worker is doing:
  its hostname and whether it is live (`<hostname> · not live` when it is
  not), each headless item it runs for the plan (`role · state`, with
  `health_reason` when it is not ok), and the worker's error for the plan
  (`problem`, then `fix`) when it reports one. With none, it shows
  `<hostname> · no headless runner`, for example when the worker's
  `dispatch.allow_headless` is off, or `<hostname> · session <8-char id>` when
  a Claude Code session also holds the plan. It reads these with the flow, at
  the flow's poll rate. If the worker can't be read, the screen keeps the flow,
  says so, and shows no worker.

  The Overview's first line says whether `R` can resume the plan. When it
  can't, the line says why. For example, it names a blocker that isn't Done,
  or the session or worker that holds the claim: a plan claimed by a Claude
  Code session shows `Claimed by session <id>`, or, when factory waits on you
  or on itself, `Waiting on you · claimed by session <id>` or
  `Waiting on factory · claimed by session <id>`; one claimed by a worker
  shows `Worker <hostname> · <state>`, and chunk takes neither over. `R` is offered
  when nobody claims the plan and no blocker or sub-plan is active, whoever
  factory waits on, and claims it for the default worker. The line then reads
  `Waiting on you · R claims it for a worker` or
  `Waiting on factory · R claims it for a worker` when factory waits on you or
  on itself, and `No worker holds this plan · R claims it for a worker` when it
  waits on a session or on nobody. A wait on blockers or sub-plans offers
  nothing (`Waiting on blockers`, `Waiting on sub-plans`, or the active
  blocker's title). A wait on a session offers `R` only in state `init`,
  `ready`, `refine-proposal`, `refine-units`, `record-sub-plans`, `stand-by`,
  `build` or `integrate`; in any other state the line says
  `chunk can't resume a plan in <state>`. A worker that is not live still
  holds the claim, so `R` stays hidden while it does.
  In `chunk ui`, the flow list shows the same lines and offers the same `R`
  for the selected flow. `S` is
  offered while a worker holds the plan, in any state: after a `y` or enter it
  releases the plan's claim, so the worker stops. The plan stays where it
  is, and `R` claims it again. If the release fails, or answers 409 because
  the claim changed, the screen shows the error and keeps showing who holds
  the plan. The flow list also offers `ctrl+x`, which shows the selected
  flow's preview full screen, and `X`: it
  deletes the selected plan, its comments and its flow after a `y/[n]` question in the footer: `y` deletes, enter or any other key cancels. It is
  not offered on a plan a session claims. In `chunk ui`, dragging over the
  flow list selects text within one pane, the flows or the preview (the
  keys list `?` shows is one pane, its whole width), and copies it when
  the button is released.

  The Factory box between Title and Request is the factory the plan is created
  in. It reads `Org default`, which names none, until you change it. The
  keyboard starts on Title; `tab` or `enter` there reaches Factory, where the
  box opens into every factory you can view, sorted by name, with `>` on the
  chosen one, and `↑`/`↓` move the choice (they do not wrap). `tab` or `enter`
  goes on to Request and closes the box to the choice; `shift+tab` goes back one
  box, and from Title wraps to the plan. The box is skipped while the factories
  are still being listed and when there is none to choose but `Org default`,
  so `tab` or `enter` on Title reaches Request. After Request, `tab` reaches
  the `Create plan` button, and `enter` on it creates the plan, as `enter` in
  Request does; with no title or request it says which is missing and the
  keyboard stays on the button. Factories that share a name, in
  different orgs, show with the first 8 characters of their org's ID. If chunk
  cannot list the factories, the box says `could not list factories` beside
  `Org default`. A plan that already exists shows no Factory box.

  The title and request you type for a new plan (the request may be passed as
  `chunk factory plan "<request>"`, and the screen still asks for the title)
  create it, in the factory chosen, with the same skeleton the web UI makes:
  `# <title>`, the request under `## 1. Outcome`, then the empty sections. An
  empty title or request sends nothing, and the screen says which is missing. A
  plan that factory refuses shows `Could not create the plan: ...`, with factory's
  message, and keeps the factory, title and request, to change and send again. The plan records the project's GitHub
  repository. chunk then claims it for the
  default worker: the live worker that `factory daemon` registered on this
  machine when there is one, else the first live worker factory lists as
  able to claim it. The worker plans the change in headless Claude Code, in a
  clone of the repo under `~/.factory/headless`, and keeps planning after
  chunk closes; any chunk window that opens the plan shows the same worker.
  The screen refreshes the plan's text, state, comments and worker every 5s;
  the plan's state is in the status strip. Nothing typed after the request
  reaches the worker; it works through factory's tasks, and comments are how
  you change the plan. If no live worker can claim the plan, it is created
  and left unclaimed, and the screen says `No live worker can claim this plan
  · start factory daemon, then press R`. If listing workers or claiming
  fails (a network error, a 5xx, or a refusal from factory), the plan stays
  created and unclaimed, the screen shows factory's reason or the error, and
  `R` claims it again. It needs CircleCI auth and a git repo with an origin;
  it needs no Claude Code, f plugin, factory MCP server or chunk daemon on
  this machine. A `factory daemon` that starts a worker must be running for
  the plan to be worked on. Opening a plan only reads it.

  The worker plans and builds in its own clone of the plan's repo under
  `~/.factory/headless`, not in your checkout, so unpushed and uncommitted
  work in your checkout is not in it. With `dispatch.allow_headless` off, the
  worker leaves each session task handed out and nothing does it.

  `tab` moves to the plan, where `c` writes a comment right under the
  highlighted part (a heading, paragraph, list item or code block); `enter`
  queues it and `shift+enter`/`ctrl+j` adds a line. `shift+↑/↓` (or `K`/`J`)
  selects a run of parts for one comment, which hangs under the last of them;
  a selection that touches a comment takes in all of it, and its text, and
  `esc` clears a selection. Queued comments wait under the current stage in
  the Overview, marked `N queued · s to send`. Sending (`s` in either pane)
  saves the queued comments
  to factory, which hands them to the worker to address. Comments are sent
  only while factory is waiting on you or asking for comments: while factory
  works on the plan they stay queued, and `s` is not offered. Once comments
  are handed off, the
  action bar turns purple and says the screen is waiting for factory, until a
  refresh finds the plan has moved, a task for it handed to a worker, or
  factory waiting on the developer again; comments queued meanwhile are held, and
  after 15 seconds the bar says how long it has waited. While comments
  are saved they cannot be changed. A saved comment is edited at once with
  `c`, resolved with `r` and deleted with `d` (after a `y` (enter cancels)); resolved ones are
  listed last. A comment on a part since rewritten is listed after the plan,
  naming the part it was on.

  Dragging the mouse over any text on the screen (the header, the strip,
  the pane titles, the Overview, the plan, its footer, the new-plan boxes and
  the status line) selects it and puts it on the clipboard when the button is
  let go, which the status bar says. The key hints, buttons and tabs are not
  selected, and a press there does its own work: a press on the action bar's main button
  sends the comments or approves the plan, a press on a tab switches panes
  and a press on the question's `y` confirms. The screen takes the mouse from
  the terminal, so the terminal's own selection does not work on it; this one
  does the same, a line at a time, and keeps to the text: the plan's cursor
  and comment bars, border characters and the frame of a message are not
  copied. Dragging past the top or bottom of a pane's text scrolls it, so more
  than is in view can be selected, and the wheel scrolls while the selection
  stays on its text. A key press or a click
  clears it, as does a change to the text it is on. It copies with the
  terminal's clipboard escape sequence, which many terminals block, and also
  with the machine's clipboard tool (`pbcopy`, `wl-copy`, `xclip`, `xsel` or
  `clip.exe`) when it has one and the session is not over ssh; over ssh it
  needs a terminal that allows the sequence (in tmux,
  `set -g set-clipboard on`). For the terminal's own selection, press
  `ctrl+x`: the pane goes full screen and the terminal gets the mouse back.

  `e` edits the highlighted part, or the run of parts `shift+↑/↓` selected,
  in `$VISUAL` or `$EDITOR` (`vi` when neither is set), for a change that is
  quicker to make than to ask for. It works only while factory waits on the
  developer, the same time comments are sent; at any other time the status
  bar says so and no editor opens. If the plan changed while the editor was
  open, nothing is saved and the edit is kept in the temporary file the status
  names. A saved edit queues a comment on the edited part asking the worker
  to re-read it, unless one is queued there already; it is sent with
  the other comments, and can be deleted before then. Comments on an edited part follow
  it, or are listed after the plan as for any part rewritten.

  Each y/n question ends with `[y]/n` or `y/[n]`; enter takes the bracketed answer.

  `ctrl+s` sends the approval factory requires of you. It approves the plan,
  after a `y` or enter, when factory waits on you and requires the plan's approval,
  even if it requires the design's too. The approval that warns of unsent
  comments defaults to no. The status strip under the header
  then reads `Next: you approve the plan · ctrl+s`. While factory reviews the
  plan, the strip reads `Now: factory is reviewing the plan`. `ctrl+s` then
  says to wait for the review.

  The design's approval is next when factory waits on you and requires it
  but not the plan's. The strip then reads `Next: you approve the design ·
  ctrl+s`. `ctrl+s` approves the design. Once its comments are sent and
  resolved, the worker then writes the units. The action bar waits for
  factory, as it does after a hand-off.

  Factory may require another step of you. The strip then names that step,
  and `ctrl+s` approves nothing. Until the Open Questions are answered in
  comments and sent, it reads `Next: you answer 3. Open Questions in
  comments`. Once the plan is built, it reads `Next: you merge the PR`, and
  `ctrl+s` merges it (see below); factory then ends the plan itself. At any
  other time, `ctrl+s` says why it cannot approve.

  A plan may not be started yet (init) and factory waits on you to start it.
  The strip then reads `Next: you start work · ctrl+s`. `ctrl+s` starts it,
  after a `y` or enter. The strip's Next is who factory waits on: your step when it
  waits on you, else factory's reason it is waiting; a plan waiting on its
  blockers names the first that still blocks.

  `x` ends the plan until its flow has ended, also while its blockers
  hold it: the strip asks `End plan as: m complete · c canceled · w won't
  do · d duplicate · esc keep it`, and the key picked sends factory's
  `end` event with that reason. Factory ends the plan as Complete,
  Canceled, Won't Do or Duplicate at its next poll. A complete plan
  releases the plans it blocks, as a merged one does. Any other key keeps
  the plan.

  `X` deletes the plan, after a `y` (enter cancels), while no factory session claims it:
  its text, comments and flow go, and the screen closes, back to where it
  was opened from. Factory refuses to delete a plan with sub-plans, and
  the strip says so.

  Once the plan is built, `ctrl+s` merges the PR instead of approving, when
  the Overview reads `Next: you merge the PR` and GitHub says the PR is
  mergeable. It merges at once, with no prompt, with the merge method GitHub
  preselects for you. It reads the PR again
  first, and merges nothing if the PR's head moved since the screen showed
  it, and shows why. The GitHub token needs `repo` scope (or fine-grained
  Contents and Pull requests write). While the merge runs, `ctrl+s` does
  nothing.

  `ctrl+s` approves the plan in factory: readiness is checked first, then
  `approve-for-building` is sent straight to factory, and the worker that
  holds the plan builds it through to a pull request. Closing chunk does not stop the build. In
  `chunk ui`, the screen stays open after approval, with the Overview
  focused, to follow the build; the Overview shows the worker's hostname, its
  headless items and any error it reports. If sending the approval fails
  (a network error, a 5xx, or a 409 because the flow moved on), the screen
  stays open and shows the error. Comments still go to factory whenever it
  takes them, as on any screen; ones queued when you approve stay queued
  until then. The standalone `chunk factory plan` warns first that approving
  loses queued comments, since it closes. `enter` on a related plan in the
  Overview opens it. The standalone `chunk factory plan` closes on approval
  and prints `Plan <id> is approved; worker <hostname> is building it.`, or,
  when no live worker holds the plan, `Plan <id> is approved; no worker is
  building it. Press R in chunk ui to claim it.` A plan whose worker has
  stopped claiming it, or that no worker holds, is claimed again with `R`.
  Builds outlive the screen and the terminal, and any number go at once; the
  plan's Overview follows each, from factory. A build ends with its plan, so
  ending the plan (`x`) stops it at its next poll. A plan not approved stays
  in factory, and its ID is printed. Before it opens, the screen checks that
  the project has a git remote named `origin` and something to check a build
  with: validation commands, review prompts in `.chunk/reviews/`, or both. It
  does not check for a worker: the claim after the plan is created does.
- **`factory bootstrap` sets a project up for `chunk factory`.** It plans
  two parts, prints the plan, and leaves out each part already done, so a
  rerun finishes a setup that stopped partway; with nothing left to do it fails
  as already set up and points at `chunk factory plan`. Without
  `.chunk/config.json` it detects the VCS, the validation commands and the org
  and writes the config, as `chunk init` does, but without init's hooks, skills
  and completions, which are for `chunk validate`. Without
  `validation.sidecarImage` (and unless `--skip-sidecar`), it does what
  `sidecar setup` and then `sidecar snapshot create` do, on a sidecar of its
  own rather than the active one: it starts the sidecar from
  `cimg-base:2026.09-claude` rather than the provisioner's default
  `cimg-base`, since factory's agents run as Claude Code on sidecars made
  from the snapshot. `--image` may name any
  image instead; bootstrap does not check it for Claude Code. It syncs the
  project to `/home/user/<repo>`, which runs its `.chunk/setup`, then runs the environment's setup steps, then
  snapshots the sidecar as `<repo>-<YYYY-MM-DD>-<HHMMSS>` (`--snapshot-name`
  picks another; a name the org already has is explained rather than left as a
  bare 409, and is looked for before the sidecar is made), records the
  snapshot as `validation.sidecarImage`, marks the install and gate commands
  remote, and deletes the sidecar. An environment with no setup steps gets no
  sidecar or snapshot: it warns and the default image stays. Its credential is
  a CircleCI token; it needs no Claude credential, GitHub token or GitHub
  `origin`. `--json` reports `config_written` and the snapshot as
  `sidecar_image` (empty when no image was recorded).
- **`chunk factory environment` manages the environments factory makes plans'
  sidecars from.** An environment is a repo (and optionally a sidecar
  snapshot), a size and a context. Without `--factory` (an ID or a name) the
  one factory in the org (`CIRCLECI_ORG_ID`, then `orgID` in
  `.chunk/config.json`) is used; none or several is a usage error (exit 2)
  that names `--factory`. `create` with no flags makes an environment for this
  repo: the repo is the GitHub origin's `OWNER/NAME`, the name is the repo's
  `NAME`, and there is no snapshot, so sessions start from the default image
  and run `.chunk/setup`. `show` takes an ID or a name, and `list` shows every
  environment of the factory.
  `update` changes only the settings given, and `""` clears one. A change
  that would leave neither a repo nor a snapshot is refused before it is sent.
  `delete` confirms unless `--force`, and refuses an environment a plan's
  sidecar was made from.
- **`ui` is Flows and the plans opened from it.** The dashboard opens on
  Flows: your open flows in factory, grouped by who they wait on, then by
  phase, with the selected flow's plan sections, units and open comments
  previewed beside it. A sub-plan stays in its own group and is marked `↳` with its parent's
  title; one listed under the same heading as its parent (same group, same
  phase) is indented under it. Sub-plans that have ended are not shown. When
  chunk cannot read the plans' parents the list is shown flat, with `sub-plans
  unavailable` under it. `Enter` opens the `chunk factory plan` screen on the
  selected flow's plan, and `n` on a new one, to plan the change on a factory
  worker before it is built. `q` quits. Opening a plan only reads it: no worker claims it
  until you send a new plan's title and request, or press `R` on a plan
  nobody holds and no blocker is active on; a plan made here records the
  project the dashboard was opened in, and its GitHub repository, in factory;
  a plan another session or worker holds shows who holds it rather than being
  taken over. `esc` or `q` goes back
  to the plans with the plan kept; `ctrl+p` does too, to switch to another
  plan. `ctrl+c` quits. Each opened plan keeps its own activity. An approved plan's screen stays open on its Overview, which
  follows the build from factory. Quitting with a request or comments unsent
  in any plan asks for a second `ctrl+c`, naming each such plan and what it holds; plans and saved comments stay in
  factory, and each plan's worker keeps planning after chunk closes, but the
  activity shown and an unsent request are not kept. Closing the dashboard
  stops no planning or build: both run on the worker, and `S` is how to stop
  one.
- **`ctrl+o` shows a chat sidebar** on the right of any screen of `ui`, which
  stays usable beside it: a Claude Code session that answers questions about your plans and flows, from the plans, the code,
  Sourcegraph, git history and the factory daemon. It is told where it was
  opened: on a plan's screen, the plan and its status strip; on Flows, the open
  flows. Asked to, it acts on a flow with factory's own commands, without
  asking first: `factory daemon repair` and `release`, and factory's
  `task_request`, `plan_block` and `plan_resolve`. It runs nothing else that
  changes anything: it does not plan, claim, edit plan text or add comments;
  for those it says what to comment or which key to press. `esc` gives the
  keyboard back to the control on the screen that had it, and the screen, which
  keeps showing, reads the conversation; `ctrl+o` gives it back to the chat;
  `ctrl+o` in the chat hides it, and the screen gets its width back. Below 100
  columns the chat covers the screen instead, and `esc` hides it. Clicking either side
  gives it the keyboard, and the wheel scrolls the side under the pointer. Dragging the mouse over any text in the chat
  (the header, the conversation, the status line and the input) selects it and
  puts it on the clipboard when the button is let go, as on a plan's screen,
  without the message or box frames. For the terminal's own
  selection, press `ctrl+x`: the pane goes full screen and the terminal gets
  the mouse back. The line under the
  conversation says what was copied for 2 seconds. A key press or a click
  clears the selection. The chunk daemon runs one chat session
  per repository, so every `chunk ui` there shares its conversation, and
  quitting `chunk ui` does not end it. The daemon stops it after 30 idle
  minutes and resumes it on the next message. Outside a repository it says it
  is unavailable, and takes no input.
- `ui` requires a TTY — it exits with an error if stdout is not a terminal. In an editor's built-in terminal (VS Code and the editors built on it, such as Cursor, and JetBrains IDEs) it leaves the bottom two rows blank: those terminals can report a couple of rows more than their panel shows, which would hide the footer. It checks the daemon answers every 5 seconds. Running `ui` in a project also registers that project so the daemon finds it.
- **Run results are read from disk, not sent to the daemon.** Every `validate` run
  writes its events to the project's event log and registers the project (a
  `project-root` breadcrumb in the same data directory) whether or not a daemon
  is running. The daemon discovers projects from those breadcrumbs and replays
  each log from the start, and `chunk sidecar logs` reaches the output. (Remote
  command *output* is registered with the daemon live and buffered in memory,
  keyed by the same project root, so it is only listed for a project that has
  been registered.)
- **The daemon keeps a command's output.** Output is capped at 256 KiB per
  command, keeping the **tail** — the end of a failed run is the part worth
  reading. The daemon holds at most 20 commands per project, evicting the
  oldest *finished* one first; a running command is never evicted. Buffers are
  in memory only, so restarting the daemon loses them. Output streaming needs
  a CircleCI token; the daemon never prompts.
- **`chunk sidecar logs <command-id>`** is the non-TUI door onto the same output,
  for scripts and for agents with no terminal. Command IDs are the ones the chunk
  daemon records for the commands it is buffering, and the ones a factory run
  records for its reviews. It reads the chunk daemon's buffer when the daemon has the command
  and falls back to streaming from the API when it does not, so it works either
  way. `-f`/`--follow` keeps printing until the command exits.
  - Output goes to stdout and nothing else does, so it can be piped. A non-zero
    remote status is reported on **stderr** as `exit status N`.
  - `logs` itself exits non-zero only when *reading* failed. A failing command is
    not a failing read — conflating the two would make the exit status useless to
    a caller.
- `chunk init` uses Claude to auto-detect the test command for the project.
  It installs a git pre-commit hook (`.git/hooks/pre-commit`) that runs
  `chunk validate`, and writes no agent hook files. It never touches
  CircleCI — tokens are prompted inline only when a command actually needs them.
- `sidecar sync` mirrors the working tree to the sidecar with rsync, leaving
  out whatever git ignores and keeping ignored files already on the sidecar
  that this checkout has too (such as a venv it built). The branch does not
  need to be pushed to GitHub. Pooled `validate` and `review` use the same
  mechanism.
- **Every sync runs the synced directory's `.chunk/setup`** on the sidecar, as
  a factory session does: `bash .chunk/setup` from the workspace, stopped after
  15 minutes, with no environment variables from chunk. It runs when that
  sidecar has not run it yet, or when the script, a lockfile or a version pin
  changed. In such a repo a sync keeps what git ignores on the sidecar, so
  what the script installed normally survives, and so do leftovers such as an
  old `dist/`.
  - Where a sync cannot keep all of it, the script runs again on that sync:
    when git ignores a directory on the sidecar but your checkout has files in
    it that git does not ignore (such as a tracked file in an ignored `bin/`),
    when the project holds a submodule or another nested git repo, and when the
    workspace has no `.git` (a subdirectory, or a project outside git).
  - **If it fails, the sync fails**, and that sidecar is given no command. The
    run goes on with the other sidecars and fails when none is left; `review`
    stops on any. The end of the script's output is printed, and all of it is in
    `~/.local/state/chunk/setup.log` on the sidecar. The next sync tries again.
  - To get past it, fix the script, or run `validate --local`. `sidecar exec`
    and `sidecar ssh` do not sync, so they still reach the machine.
  - `sidecar create`, `exec` and `ssh` do not run it. The next sync does.
  - It is not run, with a warning, when git ignores it, or when only the git
    root has it and a subdirectory is synced. Runs from such a subdirectory
    share the root's sidecars, so they can get a mix of prepared and unprepared
    ones: give the subdirectory its own `.chunk/setup`, or run from the root.
- **Sidecar commands refuse a missing, extra or empty argument** with exit code
  2. `sidecar exec` and `sidecar ssh` pass theirs to the remote command.
- **An empty `--sidecar-id` is refused** with exit code 2 by every sidecar
  command that has the flag. Leave the flag out to use the active sidecar.
- **`sidecar delete` requires the sidecar ID as an argument.** It never defaults
  to the active sidecar.
- `sidecar current` prints the owning session (`session <8 chars>`) alongside the
  name and ID. A sidecar keeps the name it was created with, and adoption transfers
  it without renaming, so the name often carries the session that created it rather
  than the one using it now — the session line is what tells two parallel sessions
  apart. `--json` carries `session_id` and `owner_pid` in full.
- `sidecar ssh -- <cmd>` forwards stdin when the process stdin is a pipe, enabling
  patterns like `cat bundle | chunk sidecar ssh -- git fetch ...`.
- **`sidecar ssh` exits with the remote status**, for both a command and an
  interactive shell, and prints nothing of its own, the same as `ssh` and
  `sidecar exec`. A remote status can therefore coincide with one of chunk's own
  exit codes (2–5); chunk's own failures are the ones that print an error. A
  process killed by a signal additionally reports the signal on stderr.
- **Sidecar state is per agent session.** Two agent sessions open in the same
  working tree must not share a sidecar: they would sync into the same remote
  workspace and reset the checkout under each other's test run. State files are
  keyed by session and branch, where the session is `CLAUDE_CODE_SESSION_ID`
  (overridable with `CHUNK_SESSION_ID`). Every session always creates its own
  sidecar — adoption was removed to prevent two sessions from syncing into the
  same remote workspace and resetting each other's checkout. Parallel sessions
  cost one sidecar each; sequential ones reuse the same one (same session ID,
  same state file).
- **Abandoned sidecars are reaped automatically.** Local sidecar state is one file
  per session and branch, and `validate` sweeps them before resolving a sidecar:
  state naming a sidecar absent from the org listing is deleted, and a sidecar
  still running whose state has not been touched for 5 days is deleted through the
  API and its state dropped. The sidecar the current run is about to use is never
  deleted by age, and one that is alive with recently touched state is left alone
  so a concurrent session on another branch keeps its own. The sweep needs an org
  ID that resolves without prompting (see **Org ID resolution**), skips silently
  without one, and deletes nothing if the listing fails, since an empty listing is
  not proof of absence. A sidecar the API rejects as out of date (410) is deleted
  when a sync hits it, because no listing reveals that state.
- **The `validate variants` pool is outside that scheme.** Variants are queued
  across temporary pool members, which are not written to active-pool state —
  workers would race on it and leave the user's own session pointing at a sidecar
  about to be deleted. That also makes them invisible to the reaper above, so the
  command cleans up after itself instead: it deletes each sidecar when the pool
  shuts down, catches SIGINT/SIGTERM so an interrupt still unwinds through those
  deletes, and sweeps stranded `variant-*` sidecars from an earlier crashed run
  before starting a new one. Each name carries that sidecar's own creation time
  (`variant-<base36 seconds>--<id>`), which is what lets the sweep spare a
  concurrent run's in-flight sidecars — two runs at once, in two worktrees or two
  repos, is a normal shape for the mutation-testing skill — and only collect ones
  too old for any live run to own. Per-sidecar rather than per-run, because a run
  of a hundred variants takes hours and its newest sidecar must not inherit the
  age of the run that booted it. The delimiter is two dashes and variant IDs are
  sanitised to collapse dash runs, so the timestamp is recoverable by a plain
  split rather than by guessing which segment is a date. A name without one is
  reported and left alone. For the same reason `validate variants` syncs
  without persisting a workspace and therefore requires a resolvable workdir; it
  resolves one through `sidecar.ResolveWorkspace`, the same
  `--workdir` → active sidecar → `<sidecarHome>/<repo>` order as every other
  sidecar command, and fails before booting anything when none of the three
  applies.
- **`validate variants` never reports an environmental failure as a caught
  mutant.** A killed variant means the validate command ran and exited non-zero
  on its own terms. Exit codes 126 and 127 are the shell failing to run the
  command at all, and a command that outruns its timeout never returned a verdict;
  both are recorded as errors instead, and errors are neither kills nor survivors.
  Commands are template-expanded locally before being shipped, since a literal
  `{{CHANGED_PACKAGES}}` reaching the remote shell would otherwise fail every
  variant the same way. The command warns when every variant was killed, because
  that pattern is more often one broken command than a fully covered codebase.
- Commands that require a CircleCI token (`task run`, `task config`, `sidecar *`,
  `validate --sidecar-id`) prompt for it inline at the point of need rather than
  failing with an error.
- `chunk auth set github` stores a GitHub token in the config file; previously
  only the `GITHUB_TOKEN` environment variable was supported.
- **`chunk validate` always runs its commands.** Whatever is on stdin, on a
  clean tree or a repeat run with nothing changed, it runs the configured
  commands and exits with their status. Nothing is cached between runs.
- **`validate --async` and `validate results` are two halves of one flow.**
  `--async` hands the run to the chunk daemon and returns immediately; `results`
  reads what finished and prints it to stdout. A background run is something
  you ask for explicitly, so reading its answer back is too. A result is reported once and
  then forgotten. A live-tree run whose working tree changed while it was in
  flight has its verdict discarded: a pass describing code that is no longer on
  disk reads as a green light for work already changed. The discard itself is
  reported, without an exit code or output, because the commonest reason the
  tree moved is the run — output written, a golden regenerated, a lockfile
  touched — and staying silent about that is indistinguishable from no run
  having happened, which leaves such a project getting nothing with no way to
  tell why. `TaskState.Passed` consults `Stale`, so a stripped verdict cannot
  read as a clean pass. Stopping the tree moving under the run in the first
  place is a matter of where the run happens, not how its result is judged —
  which is what `asyncValidateWorktree` does: a run that validated a snapshot
  keeps its verdict and is reported with the state it describes named.
- **`validate results` is a subcommand, not a flag, because it validates
  nothing.** It reads daemon state. A flag on `validate` would read as a
  modifier of a run that never happens.
- **`chunk signoff` keys its runs on the working tree's content, not on a
  commit.** Two working trees with the same content share runs, whatever their
  commits, and uncommitted changes are signed off under their own key rather
  than refused.
- **`chunk signoff` reports each run under the CircleCI org and the GitHub
  repository.** The org is the one sidecars use (`CIRCLECI_ORG_ID`, then
  `orgID` in `.chunk/config.json`, then the org picker); the repository is
  origin's owner/name. An origin that is not on GitHub is refused before
  anything runs, since factory check runs take only GitHub repositories.
- **`chunk signoff --flow-id` names the factory flow on each run it posts.**
  It must be a flow's ID, a UUID; anything else, empty or the nil UUID is
  refused before anything runs. A command reused from an earlier run posts
  nothing, so it adds no run under the flow; reuse ignores the flow.
- **Each run names the commit it checked, when there is one.** When the
  snapshot's tree is HEAD's tree, every run carries HEAD's SHA as
  `commit_sha`; with an uncommitted, staged or untracked change, or no commit,
  none does. Files `.gitignore` excludes are in neither, so they never drop it.
- **`chunk signoff` reuses what an earlier run on the same tree signed off.**
  Before anything runs it asks factory for the check runs already posted for
  the key, by anyone who can view the org. A command whose newest run
  succeeded is printed as from an earlier run and neither run nor posted
  again; every other command runs on a clean checkout and is posted. When
  every command is reused no sidecar is used. `--force` skips the lookup and
  runs everything, and a lookup that fails warns and runs everything.
- **`chunk signoff` runs on a clean checkout.** Files `.gitignore` excludes
  (`.env`, generated code, `node_modules`) are not there, as in CI, so a
  command that needs them fails. A failing command does not stop the rest.
- **`CHUNK_SIGNOFF_LOCAL=1` runs `chunk signoff`'s commands on this machine.**
  They run in the snapshot's checkout instead of on a sidecar, and are posted
  under the same key, so a sidecar signoff reuses a local one's runs and the
  other way round. Any other value runs them on the sidecar.
- **`chunk signoff` runs a command with `"parallelism": N` as N shards and
  posts one check run for them.** Each shard has `CIRCLE_PARALLEL_INDEX` and
  `CIRCLE_PARALLEL_TOTAL`, as in `chunk validate`. On sidecars the shards run at
  once on the command's own pool, the one `chunk validate` uses; with
  `CHUNK_SIGNOFF_LOCAL=1` they run one after another in the snapshot checkout.
  The command's run is `succeeded` only if every shard exited 0, `timed_out` if
  any timed out, else `failed`; a shard whose result is unknown posts nothing.
- **`chunk signoff` posts only what it knows.** A result it cannot know, from an
  exec error or Ctrl-C, is not posted, and a failed post fails `signoff`.
- **`chunk signoff` runs only where a repository turns it on.** Without
  `"signoff": true` in `.chunk/config.json`, or with it but no command signoff
  runs, it says why there is nothing to do and exits 0, before it needs a
  token, an origin or a sidecar. So a caller can run signoff in every
  repository, and only those that opt in sign off. A repository with no
  `.chunk/config.json` is still an error.
- Every command checks GitHub for a newer release in the background and prints a
  notice to stderr once it finishes. The result is cached in the app state dir
  (`update-check.json`) for 24 h to stay inside GitHub's unauthenticated rate
  limit of 60 requests/hour. The window is claimed before the request is made,
  so a command that exits mid-flight does not send the next invocation back to
  GitHub — the notice simply appears on a later run.
- The update check never delays a command: if the check has not finished by the
  time the command has, the notice is dropped rather than waited for. It is
  skipped entirely in CI (`CI` set), when the user sets
  `CHUNK_NO_UPDATE_CHECK`, under `go test`, and for `completion`,
  `receive-telemetry`, `upgrade`, and shell-completion requests, which either run
  on every keypress or report versions themselves. `ui` runs its own check and
  renders the notice in the TUI header instead.
- The same 24 h cache also holds the daily check of the factory binary chunk manages for the
  `factory` command: when `release.txt` names a version other than the stored one, it is installed
  and one stderr line says to restart a running daemon. The `factory` command runs this check
  before the command itself, waiting only briefly for `release.txt`. `CI` and
  `CHUNK_NO_UPDATE_CHECK` turn it off, and a failure never fails a command.
- The notice suggests `brew upgrade chunk` when the running binary resolves into
  a Homebrew prefix, and `chunk upgrade` otherwise. `chunk upgrade` refuses to
  replace a Homebrew-managed binary in place.
- The notice names both versions (`v0.7.180 → v0.7.186`) and links the new
  release's GitHub page, so the reason to upgrade is one click away. The `ui`
  header keeps a one-line form: it has no room for a URL.

## Config keys

| Key | Scope | Description |
|-----|-------|-------------|
| `model` | user config (`~/.config/chunk/config.json`) | Claude model override |
| `telemetry` | user config (`~/.config/chunk/config.json`) | Usage telemetry, tied to your CircleCI user ID once authenticated (`true`/`false`, default: `true`) |
| `notifications` | user config (`~/.config/chunk/config.json`) | OS desktop notification after validate completes (`true`/`false`, default: `false`) |
| `orgID` | `.chunk/config.json` | CircleCI organization ID for sidecar subcommands |
| `signoff` | `.chunk/config.json` | Whether `chunk signoff` runs in this repository (`true`/`false`, default: `false`; off, it does nothing and exits 0) |
| `validation.sidecarImage` | `.chunk/config.json` | Snapshot or image ID for sidecar bootstrap and validate (unset: a matching org snapshot is selected automatically) |
| `asyncValidate` | `.chunk/config.json` | Whether the chunk daemon may run a validate request in the background: `auto` (default), `always`, `never` |
| `asyncValidateMaxLines` | `.chunk/config.json` | Largest change, in lines, still validated in the background under `auto` (default: 500) |
| `asyncValidateWorktree` | `.chunk/config.json` | Run background checks in a checked-out snapshot so edits cannot make the result stale (`true`/`false`, default: `false` — a snapshot holds nothing gitignored) |
| `asyncValidateInert` | `.chunk/config.json` | Extensions or file names this project also counts as prose (see below) |
| `asyncValidateBlocking` | `.chunk/config.json` | Extensions or file names that always block (see below) |

`asyncValidateInert` adds extensions (`.sql`) or file names (`NOTICE`) to the
built-in prose list (`.md`, `.markdown`, `.txt`, `.rst`, `.adoc`, `LICENSE`,
`NOTICE`, `AUTHORS`, `CHANGELOG`), which is validated in the background at any
size; it never replaces that list. `asyncValidateBlocking` names extensions or
file names that always block, over an inert default, the line threshold, and
`asyncValidate: always`; a repo that lints its markdown lists `.md` there.
Entries in either list are refused when the config loads if they are paths,
globs, or extensions without their dot. An extension matches whatever its case;
a file name must match exactly. Set these keys with `chunk config set`, which
validates the value before writing it; each `set` replaces that list, and
`chunk config unset` removes it.

`chunk config show` displays resolved user credentials and, when run from a
project directory, the resolved `orgID` (env var takes precedence over project
config).

## Flag Conventions

- Required flags use cobra's `MarkFlagRequired()`
- Comma-separated lists are split with `strings.Split(s, ",")`
- Dates use `YYYY-MM-DD` format, parsed with `time.Parse("2006-01-02", s)`
- Boolean toggles default to `false`
- Model flags fall back to config file values, then built-in defaults

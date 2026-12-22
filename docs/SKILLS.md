# Skills

Skills are instruction files for AI coding agents. Installing them teaches agents how to use `chunk` commands — sidecar setup and the remote validation dev loop, plus test gap analysis, CI debugging, and code review — through natural-language triggers.

Skills below are listed alphabetically. If you are setting up for the first time, start with [`chunk-environment-setup`](#chunk-environment-setup), then use [`chunk-sidecar`](#chunk-sidecar) for the day-to-day loop.

## Installing skills

```bash
chunk skill install     # install or update all skills
chunk skill list        # show installation status per agent
```

`chunk skill install` asks which agents to install for. Agents already set up in the project (or, with `--user`, in your home directory) start checked. To skip the question, name them:

    chunk skill install --agent claude,codex

`--agent` is required where there is nobody to ask: without a terminal, with `CI` set, or with `--json`. Agents you leave out are not changed.

Each agent has its own install path:

| Agent | Install path (user scope) | Install path (project scope) |
|---|---|---|
| Claude Code (CLI / desktop) | `~/.claude/skills/` | `.claude/skills/` |
| Codex | `~/.agents/skills/` | `.agents/skills/` |
| opencode | `~/.config/opencode/skills/` | `.opencode/skills/` |

Project scope (the default) creates the directories as needed; user scope (`--user`) only installs into agents whose config directory already exists.

`chunk skill list` shows the status for each skill on each agent:

- **current** — installed and up to date
- **outdated** — installed but a newer version is available; re-run `chunk skill install`
- **missing** — not installed; run `chunk skill install`
- **n/a** — agent not found on this machine

Skills are versioned. Run `chunk skill install` again after upgrading `chunk` to keep them in sync.

---

## Available skills

### chunk-review

**Trigger phrases**: "review my changes", "chunk review", "review my diff", "review this PR", "review PR #123", "review PR `<url>`"

Applies the project's review prompts in `.chunk/reviews/` to the current diff, one isolated subagent per prompt, so prior conversation context does not influence findings.

**Prerequisites**:
- `.chunk/reviews/` must hold at least one `.md` or `.txt` prompt
- For PR reviews: `gh` CLI must be installed and authenticated

**What it does**:

1. Determines the diff scope — PR diff via `gh`, staged changes, or uncommitted changes against main
2. Loads every prompt in `.chunk/reviews/` from the PR branch (or local fallback)
3. Runs a two-pass review per prompt, each in its own subagent, in parallel:
   - Pass 1: comprehensive scan against the prompt
   - Pass 2: validate each finding with a concrete failure scenario; filter to High/Medium issues by the prompt's own severity definitions; cap at 10
4. Combines the findings, with file, line number, severity, the review each came from, and suggested fix, capped at 10

**Example output**:

```
## Review Summary

Files reviewed: 4
Issues identified: 2

### 1. Missing error check on file write
`internal/store/write.go:42` | **High**

`os.WriteFile` can fail silently if the destination is read-only or the disk
is full. The error return is discarded here. Downstream code assumes the file
exists and will panic on next read.

Suggested fix: check and return the error.
```

If no issues survive filtering, the skill reports "No significant issues identified."

---

### chunk-sidecar

**Trigger phrases**: "validate on the sidecar", "run tests on the sidecar", "sync to sidecar", "sidecar dev loop", "validate remotely", "run smarter testing doctor", "diagnose smarter testing"

Smart entry point for all sidecar workflows. Probes your current state (CLI installed, auth configured, active sidecar, snapshot configured) and uses interactive questions to route you to the right flow: first-time setup, dev loop, debugging, test-suite scaffolding, or snapshot management.

**What it does**:

1. Runs read-only state probes (`chunk --version`, `chunk auth status`, config, `chunk sidecar current`)
2. Asks what you want to do, with options tailored to your current state
3. Routes to the matching flow:
   - No sidecar, no snapshot → delegates to `chunk-environment-setup` for first-time onboarding (writes and tests `.chunk/setup`, creates a factory environment)
   - Snapshot configured, no active sidecar → launches from snapshot, then starts the dev loop
   - Active sidecar → sync → validate loop, with options for debug, scaffolding, or snapshot management

**The dev loop in practice**:

```
You: validate on the sidecar
Agent: [probes state — active sidecar found]
       What would you like to do?
       > Sync and validate (dev loop) ← chosen
       syncing local changes...
       running chunk validate...
       ✗ test failed: internal/store_test.go:88: assertion failed
       Fixing the issue...
       syncing again...
       running chunk validate...
       ✓ all validations passed
```

**Parallel sessions**: When multiple Claude sessions are open in the same repo, each session automatically targets its own sidecar pool — two sessions never sync into the same remote workspace. State is keyed by session and branch and stored in `XDG_DATA_HOME` (see Architecture docs); the session comes from `CLAUDE_CODE_SESSION_ID`. No manual configuration is needed; set `CHUNK_SESSION_ID` to pin the identity by hand (for an agent other than Claude Code, say).

---

### chunk-environment-setup

**Trigger phrases**: "set up chunk sidecar", "onboard to chunk", "first time sidecar", "configure sidecar from scratch", "walk me through sidecar setup", "I've never used a chunk sidecar before", "set up a factory environment", "create an environment for this repo", "environment setup"

Interactive onboarding wizard for setting up a repo's environment from scratch: it writes the `.chunk/setup` script, tests it on a sidecar booted from factory's session image, runs the repo's build and tests there, and creates a factory environment for the repo. Also invoked automatically by `chunk-sidecar` when no sidecar or snapshot is configured.

**Prerequisites**:
- `chunk` CLI installed
- CircleCI auth (`chunk auth login`, or `chunk auth set circleci` for token auth)

**What it does** (8 guided stages):

1. **Prerequisites** — checks `chunk --version` and `chunk auth status`; explains each credential and what it's needed for
2. **OrgID** — confirms your CircleCI org ID is set; explains how to find it in the dashboard if needed
3. **Sidecar name** — asks whether to auto-generate a name or choose one
4. **Choose a size, create + sync** — recommends a size from your CI's `resource_class` and `parallelism` and asks, then runs `chunk sidecar create` with that size and the image factory boots sessions from (never a recorded or auto-picked snapshot), and `chunk sidecar sync`; explains what sync does. If `.chunk/config.json` records `validation.sidecarImage`, it says that is an older snapshot this setup does not use and carries on
5. **Write `.chunk/setup`** — reads your CI config, lockfiles and version pins, writes a bash script that is safe to run twice (it installs dependencies and tools only, with no per-session state or secrets), or re-checks the one that exists against the same rules instead of rewriting it, and tests it on the sidecar: the sync's own run is the cold one, and a second run by hand, timed, proves a rerun is fast
6. **Smarter Testing** — asks whether to install `circleci-testsuite` on the sidecar
7. **Build and test** — runs each command configured in `.chunk/config.json` on the test sidecar (`chunk validate <name> --sidecar-id <id> --parallel 1`), skipping those marked `local: true`; a missing tool is fixed in `.chunk/setup` and retested
8. **Factory environment** — commits `.chunk/setup` (and, if you agree, removes a recorded `validation.sidecarImage` from `.chunk/config.json` in the same commit), asks before pushing it to the default branch (or opens a PR), and creates the factory environment with `chunk factory environment create` (or updates the one that already sets up the repo).

Ends with a summary of what was configured. It names the factory environment it created; each new session runs the pushed script. It never deletes the test sidecar: it gives you the command to do so.

---

### chunk-validate-config

**Trigger phrases**: "chunk keeps making me wait", "stop chunk blocking every turn", "run my tests in the background", "configure background validation", "always validate my migrations", "change the async validate threshold"

Reads and sets the `asyncValidate*` keys in `.chunk/config.json` – the ones that
decide whether the agent waits for `chunk validate` or is released and told the
answer on its next turn. Nothing it sets changes *whether* a change is
validated; only who waits.

**What it does**:

1. **Asks what you want** – to wait less often, to always wait, or to always wait for particular paths
2. **Looks at the repo** rather than guessing, using `git diff --name-only` and the project's file types
3. **Sets the narrowest key that does it** via `chunk config set`, which validates the value first: `asyncValidate`, `asyncValidateMaxLines`, `asyncValidateInert`, `asyncValidateBlocking`, `asyncValidateWorktree`
4. **Says what changed in one line** – which key, what value, and whether you now wait more or less

It will not put source extensions (`.go`, `.ts`, `.py`) in the inert list, and
it asks before setting `asyncValidateWorktree`, which reports environment
failures as code failures in a project whose checks need gitignored files.

See the [config keys table in CLI.md](CLI.md#config-keys) for what each key means.

---

### chunk-testing-gaps

**Trigger phrases**: "find testing gaps", "chunk testing-gaps", "mutation test", "mutate this code", "test mutation coverage", "find surviving mutants"

Runs a four-stage mutation testing process to find undertested code paths.

**What it does**:

1. **Discovery** — identifies mutation candidates in changed code
2. **Validation** — triages candidates locally, then runs the survivors on a temporary sidecar pool via `chunk validate variants`
3. **Production cross-reference** — checks whether survivors touch production code paths
4. **Risk assessment** — reports high-risk survivors with recommended tests

Mutants never leave your machine as VCS artifacts: each one is carried as a patch and applied on a sidecar that is deleted afterwards. No branches are pushed and no pull requests are opened.

---

### debug-ci-failures

**Trigger phrases**: "debug CI", "why is CI failing", "fix CI failures", "find flaky tests", "what broke in CI", "check CircleCI"

Analyzes CircleCI pipeline failures and identifies flaky tests.

**What it does**:

1. Detects the project and current pipeline
2. Fetches build failure logs
3. Analyzes test results for patterns
4. Distinguishes genuine failures from flaky tests
5. Reports root cause with remediation steps

---

## Keeping skills up to date

Skills are bundled into the `chunk` binary. When you upgrade `chunk`, run `chunk skill install` again to push the updated skill files to your agents. It asks which agents to install for on each run, and only the agents you pick are updated.

```bash
chunk upgrade           # update chunk itself
chunk skill install     # update skill files in agent dirs
```

---

## Using skills without an agent

Skills are markdown files the agent reads. You can read them directly for reference:

```bash
# Claude Code skill files after install
cat ~/.claude/skills/chunk-review.md
cat ~/.claude/skills/chunk-sidecar.md
```

---

## Troubleshooting

**`chunk skill list` shows "n/a" for all agents**

The agent configuration directories were not found. Make sure the agent is installed. Claude Code creates `~/.claude/` on first launch.

**Skills show "outdated"**

Run `chunk skill install` to update them.

**Agent doesn't respond to skill triggers**

Confirm the skill is installed (`chunk skill list`). Some agents require a restart after new skill files are added. Check the agent's documentation for how it loads skill files.

**`chunk-review` says it found no review prompts**

The project has no prompts in `.chunk/reviews/` yet. Write one `.md` file per review area, then commit `.chunk/reviews/` so all team members have them.

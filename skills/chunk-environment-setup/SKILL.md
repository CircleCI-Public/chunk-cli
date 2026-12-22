---
name: chunk-environment-setup
description: Use when the user says "set up chunk sidecar", "onboard to chunk", "first time sidecar", "configure sidecar from scratch", "walk me through sidecar setup", "set up smarter testing from scratch", "sidecar onboarding", "new sidecar environment", "set up a factory environment", "create an environment for this repo", "environment setup", or "I've never used a chunk sidecar before". Also invoked by the chunk-sidecar skill when first-time setup is selected. This is the interactive onboarding wizard — it covers auth, orgID, sidecar creation, and writing and testing the repo's .chunk/setup script on a sidecar booted from factory's session image, then commits it and creates a factory environment for the repo.
version: 2.0.0
allowed-tools:
  - Bash(chunk --version)
  - Bash(chunk auth status)
  - Bash(chunk auth login)
  - Bash(chunk auth login --no-browser)
  - Bash(chunk config set:*)
  - Bash(chunk sidecar:*)
  - Bash(chunk validate:*)
  - Bash(chunk factory environment:*)
  - Bash(cat .chunk/config.json)
  - Bash(cat .chunk/sidecar.json)
  - Bash(jq:*)
  - Bash(ls .circleci/test-suites.yml)
  - Bash(test -n*)
  - Bash(git remote get-url origin)
  - Bash(basename*)
  - Bash(git add .chunk/setup)
  - Bash(git add .chunk/setup .chunk/config.json)
  - Bash(git commit:*)
  - Bash(git push:*)
  - Bash(git branch --show-current)
  - Bash(git symbolic-ref:*)
  - Bash(gh pr create:*)
  - Read
  - Write
  - Edit
  - Grep
  - Glob
---

# Chunk Environment Setup (Onboarding Wizard)

This skill walks you through setting up a repo's environment from scratch. The environment is the `.chunk/setup` script: what a fresh Linux machine needs to build and test the repo. The sidecar is where you test it. A sidecar is a remote Linux container provisioned on CircleCI. It mirrors your local working tree and runs your build, test, and validate commands in a clean, isolated environment — no local port conflicts, no dependency drift, no "works on my machine."

**What you'll have by the end:**
- Auth and credentials verified
- A tested `.chunk/setup` script that installs your project's dependencies, proven twice on a sidecar booted from factory's session image
- A test sidecar that has run it, and your repo's build and tests run on it
- The script on your default branch and a factory environment for the repo

Work through the stages in order. At each decision point, call `AskUserQuestion` as specified. Do not skip ahead.

---

## Stage 1 — Check Prerequisites

Run these three probes and evaluate the results:

```bash
chunk --version 2>&1 || echo "CHUNK_NOT_INSTALLED"
chunk auth status 2>&1
cat .chunk/config.json 2>&1 || echo "{}"
```

### `chunk --version`
If the command is not found, stop and explain: "`chunk` is not installed or not on your PATH. Install it first (e.g. `brew install circleci/tools/chunk` on macOS), then re-run this skill."

### `chunk auth status`
Read the output carefully — it prints the status of each credential:

| Credential  | Required for                              |
|-------------|-------------------------------------------|
| CircleCI    | All sidecar commands (required)           |
| GitHub      | Validate commands that fetch PRs/issues   |
| Anthropic   | Validate commands that invoke Claude      |

If CircleCI shows "Not set", run the OAuth login yourself — see [Logging in](#logging-in) below — then re-run `chunk auth status` and confirm it shows "Configured" before continuing. For GitHub and Anthropic, surface that they're missing but do not block if the user's validate commands don't need them.

#### Logging in

OAuth is the default. The user opens a URL, the code comes back over PKCE, and the token lands in the system keychain — no token pasting.

```bash
chunk auth login
```

- Run with a **Bash timeout of 300000ms**: it blocks until the callback lands (5 minute limit).
- No browser opens when the agent runs it. Stdin is not a terminal, so the command prints the authorize URL and waits. **Relay that URL and ask the user to open it** — never open a browser on their behalf.
- The callback listens on `127.0.0.1` on **this** machine, so the URL only works from a browser on the same host.
- If the source already reads `Environment`, `CIRCLE_TOKEN` is set and wins over the keychain. Do not log in — treat it as configured.
- `chunk auth set circleci` (paste a personal API token) is the fallback for when OAuth fails or the user asks for token auth.

**Never run `echo $CIRCLE_TOKEN`, `env`, `printenv`, or any command that exposes credential env vars.** The `chunk auth status` output masks tokens — that is the only safe way to check credentials.

### Auth check-in

After evaluating auth, ask:

```
AskUserQuestion:
  header: "Auth check"
  question: "Auth looks good — ready to continue, or do you want to re-check something?"
  options:
    - "Continue to sidecar setup"  ← Recommended
    - "Re-run chunk auth status"
      → run chunk auth status again and show output
    - "I need to set a credential"
      → for CircleCI, run chunk auth login (see Logging in);
        for GitHub or Anthropic, tell user to run chunk auth set <service>
```

---

## Stage 2 — Confirm OrgID

A CircleCI org ID (UUID) is required before creating a sidecar. Interactive org selection does not work in agent sessions, so it must be pre-configured.

1. Check `cat .chunk/config.json` for `orgID`.
2. If absent, run `test -n "${CIRCLECI_ORG_ID:-}"` (do **not** print the value).
3. If **both** are unset:

```
AskUserQuestion:
  header: "OrgID required"
  question: "Your CircleCI org ID isn't configured. What would you like to do?"
  options:
    - "I have my org ID — enter it now"
      → ask user to paste the UUID
        run: chunk config set orgID <id>
    - "How do I find my org ID?"
      → explain: "In the CircleCI web app, open Organization Settings (the gear icon
         in the left nav). Your org ID is the UUID shown at the top of the page."
        then ask for it and run: chunk config set orgID <id>
```

4. If `orgID` is already in config or env, tell the user: "OrgID is configured — good to go."

---

## Stage 3 — Name Your Sidecar (Optional)

```
AskUserQuestion:
  header: "Sidecar name"
  question: "Do you want to name your sidecar, or use an auto-generated name?"
  options:
    - "Auto-generate a name"  ← Recommended
      description: "chunk picks a fun name like 'happy-quickly-tesla'. Easy to
                    identify, no typing required."
      → proceed without --name
    - "I'll choose a name"
      description: "Good if you want something memorable like 'dev' or your username."
      → ask user for the name, then use --name <name> in Stage 4
```

---

## Stage 4 — Choose the Test Size and Create the Sidecar

First read `.chunk/config.json` (Stage 1 printed it). If `validation.sidecarImage` is set, tell the user: "`.chunk/config.json` records `validation.sidecarImage` = <id>. That is an older snapshot this setup does not use: `.chunk/setup` is tested on factory's session image, because factory sessions start from it. I'll continue through every stage." Do not treat the repo as already set up and do not skip any stage because of it. If it is not set, say nothing.

### Choose the test size

Pick the size before creating the sidecar: too small a sidecar makes the tests crawl and the whole run has to be redone. Read `.circleci/config.yml` for the `resource_class` and `parallelism` of the jobs that build and test. When `validation.sidecarImage` is set, that snapshot's size counts too: `chunk` does not report it, so ask the user for it in the question below.

Recommend at least the CI job's resource class size, and a larger one when CI splits its tests across `parallelism`, because the sidecar runs them all on one machine. With no CI config or `resource_class`, recommend large. The sizes are in the table under **Choosing a size** (F3). Then ask:

```
AskUserQuestion:
  header: "Test size"
  question: "CI runs the tests on <resource_class> × <parallelism>. Which size should I test on? (If you know the size of the recorded snapshot, tell me.)"
  options:
    - "<recommended size>"  ← Recommended
    - "<the next size down or up>"
    - "large"   (leave out when already listed)
```

The answer is SIZE: use it for every sidecar below and confirm it in F3.

### Create the sidecar

```bash
chunk sidecar create --image cimg-go:1.27.5-claude --size SIZE [--name <name>]
```

`cimg-go:1.27.5-claude` is the image factory boots sessions from for an environment without a snapshot (conductor's `SIDECAR_IMAGE` default, circleci/factory `cmd/conductor/main.go`), so the test matches what sessions will run on. Always pass `--image`: without it, `chunk sidecar create` boots a different image (the provisioner's default `cimg-base`, a recorded `validation.sidecarImage`, or an auto-picked snapshot).

Then get the test sidecar's name and ID once, and reuse them:

```bash
chunk sidecar current --json    # `sidecar_ids` (the first is the ID) and `name`
```

This provisions a fresh Linux container on CircleCI. It takes 30–90 seconds. While it starts, explain: "The sidecar is starting up. Once it's ready, we'll sync your local code to it."

Then sync your local working tree:

```bash
chunk sidecar sync
```

Sync mirrors your entire local tree (including staged and unstaged changes) to `~/workspace/<repo>` on the sidecar. You never need to commit or push first — the sidecar always sees exactly what's on your disk right now.

If the repo already has a `.chunk/setup`, this sync also runs it on the sidecar and prints how long it took: that is the cold run Stage 5d asks for, so note the time. If it fails, the sync exits non-zero and prints the end of its output. Carry on to Stage 5, which fixes it.

After sync, run `chunk sidecar current --json` and show the user the resolved `workspace` path so they know where their code lives on the sidecar.

---

## Stage 5 — Write `.chunk/setup`

`.chunk/setup` is a bash script in the repo that installs everything the project needs on a fresh Linux machine. You write it (or, when one exists, re-check it), then prove it on the sidecar from Stage 4.

In a factory session, factory runs `bash .chunk/setup` (not a login shell) from the root of each repo's worktree before the session starts. A script that fails or runs too long does not stop the session, which starts without what the script did not finish (see F4 for where its output goes). A background service the script starts keeps running into the session.

### 5a. Read the repo to learn what to install

Read, with Read, Glob and Grep (not the sidecar):

- `.circleci/config.yml`: the executor image, and the install and setup `run` steps
- lockfiles: `pnpm-lock.yaml`, `package-lock.json`, `yarn.lock`, `go.sum`, `uv.lock`, `poetry.lock`, `requirements*.txt`, `Gemfile.lock`, `Cargo.lock`
- version pins: `.nvmrc`, `.node-version`, `.tool-versions`, `.python-version`, `rust-toolchain.toml`, the `go` line of `go.mod`
- `.env.example` (and similar env templates) and the secrets they name
- databases, caches and other services the tests or dev server need
- Nix flakes, devenv or direnv
- install notes in the README, CONTRIBUTING and AGENTS.md

If `.chunk/setup` already exists, do not write a new one: start from it. Read it, re-check every line against 5b's rules, fix what breaks them and keep any behaviour you cannot verify, then skip 5c and go to 5d. Tell the user what you changed.

### 5b. Rules for the script

Tell yourself these before writing, and put them in the script's header comment:

- It is bash, run from the repo root (`bash .chunk/setup`), and non-interactive: no prompts; pass `-y` or `DEBIAN_FRONTEND=noninteractive` where a tool would ask.
- It is safe to rerun: a second run on a machine that already ran it finishes quickly and succeeds. Guard each machine-wide install (`command -v tool`, a version check) so it runs only when missing.
- Machine-wide steps (system packages, toolchains, global tools) come first. Per-worktree steps (dependency install, codegen) come after, because the script runs again in every session worktree.
- It never touches git: no fetch, checkout, pull or reset, and it never authenticates a user (no logins, no `chunk auth`).
- It is safe to run twice: it installs dependencies and tools only, and bakes in no per-session or per-plan state and no credentials or secrets (those come from the environment's context when a session runs). A step that needs a secret or a private registry does not belong in it: leave it out and tell the user (see the cases below).
- Check whether a system package is installed before running `apt-get update` / `apt-get install -y`, so a rerun does not refresh the package index.
- When a later step needs a tool the script just installed, source the installer's profile script or call the tool by its full path: the install does not change the running script's environment.
- Every tool must be found by a plain non-login `sh`, which is what `chunk validate` runs commands in: it does not see `~/.local/bin`, and rc-file edits do not reach the session. Install into `/usr/local/bin`, or link there (`sudo ln -sf <path> /usr/local/bin/<tool>`).
- Under `pipefail`, never decide to skip a step with `cmd | grep -q`: `grep -q` exits at the first match, SIGPIPE kills `cmd`, and `pipefail` flips the result (a library check written this way always says nothing is missing). Capture the output first: `out="$(cmd)"`, then `grep -q PATTERN <<<"$out"`.
- Copy env templates without overwriting: `[ -f .env ] || cp -- .env.example .env` (not `cp -n`).
- Print a line before each major step and time it, so the log shows which step is slow or failed.
- Every command must finish: no foreground servers, watchers or prompts. A service the tests need may be started in the background (it keeps running into the session), tuned for speed over durability (for Postgres, `fsync = off`, `synchronous_commit = off`), and the script must not wait on it.
- Keep the cold run to a few minutes: factory stops a script that runs too long.

### 5c. Write it

Write `.chunk/setup` with the Write tool, shaped like this skeleton and filled with the commands the repo needs (this one is for a pnpm repo with an `.nvmrc`):

```bash
#!/usr/bin/env bash
# .chunk/setup: idempotent; run from the repo root; never touches git.
# Installs dependencies and tools only. No per-session or per-plan state, no credentials or
# secrets: those come from the environment's context when a session runs.
set -euo pipefail

step() { echo "==> $*"; }

# machine-wide: installs only what is missing, so a rerun is quick
step "system packages"
if ! command -v curl >/dev/null; then
  sudo apt-get update && sudo apt-get install -y curl
fi

step "node"
if ! command -v node >/dev/null || [ "$(node -v)" != "v$(cat .nvmrc)" ]; then
  # install the pinned Node version (write the right command for this image)
  :
fi
step "pnpm"
command -v pnpm >/dev/null || npm install -g pnpm

# per-worktree: runs again in every session worktree
step "pnpm install"
time pnpm install --frozen-lockfile
```

Replace the `:` with the real install command for the image; do not leave it in the script. Drop the `curl` block if the repo needs no system package.

### 5d. Test it on the sidecar, twice

`chunk sidecar sync` runs the script on the sidecar whenever it, a lockfile or a version pin has changed, so the first sync after you write it is the cold run. Then run it once more by hand, timed. `<id>` is the test sidecar's ID from Stage 4; pass it to every check, as Stage 6 does, so each one runs on that sidecar and not on one `chunk` picks or creates:

```bash
chunk sidecar sync --sidecar-id <id>   # run 1: cold. "finished on sidecar <id> in 1m10s" is its time
chunk validate --remote --sidecar-id <id> --parallel 1 --cmd "bash -c 'time bash .chunk/setup'"   # run 2: warm
```

If the sync prints no `running .chunk/setup` line, the sidecar already ran this exact script: use the time from the sync that did.

If the command does not start in the repo root on the sidecar, run `chunk sidecar current --json`, read `workspace`, and prefix the command with `cd <workspace> &&`. Report both times to the user ("cold 70s, warm 3s"). The warm run should download nothing and reinstall nothing. Then check the tools the script installed from a plain non-login `sh`, one `command -v` path and version per tool; never dump the environment (it may hold secrets):

```bash
chunk validate --remote --sidecar-id <id> --parallel 1 --cmd "sh -c 'command -v node && node -v && command -v pnpm && pnpm -v'"
```

A fast warm run does not prove the script works: a step that wrongly skips is also fast. Only the repo's real build and tests on the test sidecar prove it (Stage 6).

Whenever you edit the script, `chunk sidecar sync` runs the new version.

- **Case: the second run fails, or is not much faster than the first** (it fails, or takes more than half the first run's time when the first took 10 seconds or more): the script is not rerunnable. Find the unguarded step, fix the script, sync, and run it by hand again. Do not move on until that run succeeds and is much faster than the cold one.
- **Case: the sync fails with `.chunk/setup failed`:** read the output it printed (all of it is in `~/.local/state/chunk/setup.log` on the sidecar), fix the script, and sync again. Until it succeeds, `chunk validate` fails the same way, because it syncs first: to look around on the sidecar, use `chunk sidecar exec --sidecar-id <id> --command <cmd>` or `chunk sidecar ssh --sidecar-id <id>`, which do not sync.
- **Case: no `.circleci/config.yml`, lockfile or version pin:** write the minimal script: the shebang, the header comment and `set -euo pipefail`, with a comment `# nothing inferred: add install commands here`. Test it as above. Tell the user plainly what you could not infer ("no CI config, lockfile or version pin found, so the script installs nothing yet") and ask what the project needs before continuing.

### Install circleci-testsuite (Smarter Testing)

After the script has run twice, check locally:

```bash
ls .circleci/test-suites.yml 2>/dev/null && echo "FOUND" || echo "NOT_FOUND"
```

```
AskUserQuestion:
  header: "Smarter Testing"
  question: "Does this project use CircleCI Smarter Testing (test-suites.yml)?"
  options:
    - "Yes — install circleci-testsuite on the sidecar"
      description: "Installs the circleci CLI and circleci-testsuite plugin so
                    you can run 'doctor' validation on the sidecar."
      → add the guarded step below to .chunk/setup (machine-wide section),
        and test it again (5d)
    - "No — skip"
      → continue
```

If `test-suites.yml` was found locally, recommend "Yes" in the question text.

The `circleci` CLI installs `testsuite` as an extension. Put the install in `.chunk/setup` rather than running it once on the sidecar: a one-off install does not reach a factory session or a fresh sidecar.

```bash
step "circleci CLI + testsuite extension"
if ! command -v circleci >/dev/null; then
  time (curl -fLSs https://raw.githubusercontent.com/CircleCI-Public/circleci-cli/main/install.sh \
    | sudo bash)
fi
if ! circleci testsuite --help >/dev/null 2>&1; then
  time circleci extension install testsuite
fi
```

Confirm it with `chunk validate --remote --sidecar-id <id> --parallel 1 --cmd "circleci testsuite --help"`.

---

## Stage 6 — Build and Test on the Sidecar

Run the repo's build and tests on the test sidecar. Read the command list in `.chunk/config.json` (the top-level `commands`). If it has none that run remotely, take the build and test commands from `.circleci/config.yml` or the README, confirm them with the user, and run each as `chunk validate --remote --sidecar-id <id> --parallel 1 --cmd "<command>"`. Otherwise, for each command, in order, skip it if it is recorded `local: true` (such as a formatter that rewrites files: it runs locally and is not part of this check); otherwise run it pinned to the test sidecar, with its ID from Stage 4:

```bash
chunk sidecar sync
chunk validate <name> --sidecar-id <id> --parallel 1
```

Always give the name and `--sidecar-id`: without them, `chunk validate` can build a pool of several sidecars from an auto-picked snapshot instead of using the test sidecar.

Before the first one, tell the user these can take minutes. Run long commands in the background, and report each command's result as it finishes.

**If one fails:**
- A missing tool or library: add it to `.chunk/setup`, `chunk sidecar sync`, retest from 5d, then run the command again. Never fix it with a one-off install on the sidecar: that does not reach a factory session.
- A problem in the repo's files: edit locally, `chunk sidecar sync`, run the command again.

When all pass, tell the user each command passed on the test sidecar, then go on to the Factory Path.

---

## Factory Path

Do not create a snapshot: factory runs `.chunk/setup` in each new session's worktree before the session starts.

### F1. Commit the script

If `validation.sidecarImage` is set in `.chunk/config.json`, ask:

```
AskUserQuestion:
  header: "Recorded image"
  question: "`.chunk/config.json` still records validation.sidecarImage <id>, an older snapshot this setup does not use. Remove it?"
  options:
    - "Remove it from .chunk/config.json (recommended)"
      → with Edit, delete the `sidecarImage` line from the `validation` object and leave every other key as it is; check the file still parses with `jq . .chunk/config.json` and fix it if not; then commit both files (below)
    - "Keep it"
      → leave the file; commit only `.chunk/setup`
```

Do not ask when the key is not set.

For "Keep it" or no key:

```bash
git add .chunk/setup
git commit -m "Add .chunk/setup"
```

For "Remove it":

```bash
git add .chunk/setup .chunk/config.json
git commit -m "Add .chunk/setup and remove validation.sidecarImage"
```

`.chunk/config.json` goes in whole, so the commit carries any other uncommitted change to it; tell the user that when you stage it.

If `git add` says the path is ignored, stop, show the user the message and ask how to proceed; do not force-add.

### F2. Ask before pushing

Factory checks out the default branch for new sessions, so the script has to get there. Find the default branch and the current one:

```bash
git symbolic-ref --short refs/remotes/origin/HEAD    # prints origin/<default>; strip "origin/"
git branch --show-current
```

If `git symbolic-ref` fails, ask the user for the default branch name. Then ask:

```
AskUserQuestion:
  header: "Push"
  question: "Sessions run .chunk/setup from <default>. How should it get there?"
  options:
    - "Push to <default>"   (offer only when the current branch is <default>)
      → git push origin <default>
    - "Push a branch and open a PR"
      → git push origin HEAD:refs/heads/chunk-setup
        gh pr create --base <default> --head chunk-setup --title "Add .chunk/setup" --body "Setup script for the factory environment."
        then tell the user: sessions have no script until the PR merges, and
        the PR carries every commit on the current branch
```

If the current branch is not `<default>`, offer only the PR option. If `git push origin <default>` is rejected (a protected branch), say so and fall back to the PR option. Never push without the user's answer.

### F3. Create the factory environment

List the factory's environments:

```bash
chunk factory environment list --json
```

If it asks for `--factory` (no factory, or several, in the org), show the user all the factories it lists and let them choose with AskUserQuestion; recommend one only with evidence (it is named for this repo or team, or already holds an environment for this repo). Then pass `--factory <name>` to every command below. With one factory, the command uses it and there is nothing to ask.

Take OWNER/NAME from `git remote get-url origin` (`https://github.com/OWNER/NAME.git` and `git@github.com:OWNER/NAME.git` both give `OWNER/NAME`). If there is no `origin`, or the URL does not parse that way, ask the user for OWNER/NAME and pass `--repo OWNER/NAME` to `create` below.

If an environment's `repos` holds this repo's OWNER/NAME, ask:

```
AskUserQuestion:
  header: "Environment"
  question: "Environment <name> already sets up <OWNER/NAME>. Use it, or change it?"
  options:
    - "Use it as is"  ← Recommended
    - "Change its size or context"
      → ask which (for size, use **Choosing a size** below), then run:
        chunk factory environment update <name> [--size SIZE] [--context CONTEXT]
```

Otherwise confirm the size (see **Choosing a size** below) and ask whether sessions need a context for secrets (none recommended), then run:

```bash
chunk factory environment create [--repo OWNER/NAME] [--size SIZE] [--context CONTEXT]
```

No snapshot is needed: sessions start from factory's session image and run `.chunk/setup`.

**Choosing a size.** Show the user the sizes:

| Size | vCPU | Memory |
|---|---|---|
| small | 1 | 2 GB |
| medium | 2 | 4 GB |
| large | 4 | 8 GB |
| xlarge | 8 | 16 GB |
| 2xlarge | 16 | 32 GB |

- Do not ask afresh: confirm the SIZE tested in Stage 4 and pass it as `--size SIZE`. An environment with no size gets the default (currently large), whatever was tested.
- Recommend xlarge or 2xlarge instead when `.chunk/setup` or the tests were killed for memory (exit 137 or `Killed`) or ran far slower on the test sidecar than locally.
- If the user picks a size other than the one tested, for example a smaller one to save credits, first retest `.chunk/setup` on a sidecar of that size (`chunk sidecar create --image cimg-go:1.27.5-claude --size SIZE`, then sync, rerun it as in Stage 5d and run the build and tests as in Stage 6, with the new sidecar's ID) before creating the environment.
- A size applies only to an environment without a snapshot; one made from a snapshot keeps the snapshot's size.

Then tell the user how a plan uses it: when they hand a plan to a worker in the web UI, they pick this environment under **Sidecar environment** (the default is **Default image**) and choose **Claim with** the sidecar; from the CLI, `factory flow claim-on-sidecar PLAN --environment ENV_ID`, where ENV_ID is the environment's ID (the `id` from `chunk factory environment list --json` or the create output), not its name. Factory does not pick an environment for them.

### F4. What to expect

Tell the user: a failing script does not stop a session (see Stage 5), and its output is in the setup log on the sidecar. To change it, edit it, test it again on the sidecar (Stage 5d), commit, and ask before pushing again (F2).

---

## Done — You're Ready

When the factory environment is created or chosen (F3), tell the user:

> Setup complete. Here's what was configured:
>
> - OrgID: saved to `.chunk/config.json`
> - Setup script: `.chunk/setup`, tested twice on the sidecar, on `<default>` (or in the open PR)
> - Recorded image: `validation.sidecarImage` removed from `.chunk/config.json` in the setup commit (leave this line out when the key was not set or was kept)
> - Factory environment: <name> (<id>) for <OWNER/NAME>, created with chunk factory environment create; pick it as the sidecar environment when you hand a plan to a worker; each new session runs the script
> - Test sidecar: <name> (<id>), still running. Delete it when you are done with it: `chunk sidecar delete <id> --force`
>
> **Going forward:** change `.chunk/setup` and push it to `<default>`; each new session runs the current script.

Never run `chunk sidecar delete` yourself. If this run created more than one test sidecar (a size retest, or a replacement), give the user a line for each.

---

## Troubleshooting

- **`Could not select an organization` / `no interactive terminal`** — OrgID is missing. Return to Stage 2.
- **Auth errors (401/403, "token invalid")** — run `chunk auth status`. If the CircleCI token is stale or missing, re-run `chunk auth login` ([Logging in](#logging-in)). Never dump env vars.
- **`permission denied (publickey)` on sync or exec** — run `chunk sidecar add-ssh-key --public-key-file ~/.ssh/chunk_ai.pub`. If it persists, tell the user to remove `~/.ssh/chunk_ai*` to regenerate the keypair on next use.
- **`context deadline exceeded`** — sidecar is unhealthy. Run `chunk sidecar forget` and restart from Stage 4 with a new sidecar, using its new ID from then on.
- **Missing binary after the script ran** — add the install to `.chunk/setup`, test it again (Stage 5d), then commit and push it to `<default>` (asking first, F2).
- **A factory session is missing a tool or dependency** — read the setup log on the sidecar (F4), reproduce it by testing the script on a new sidecar (Stage 5d), and fix it per Stage 5b. Commit and push (asking first).

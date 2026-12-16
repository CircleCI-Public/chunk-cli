#!/usr/bin/env bash
# .chunk/setup for CircleCI-Public/chunk-cli. Runs in the repo's clone on a
# build sidecar with no secrets; whatever it leaves on disk is in the snapshot.
set -euo pipefail

# uv, which task lint uses for the Python harness.
if ! command -v uv >/dev/null; then
  curl -LsSf https://astral.sh/uv/install.sh | sh
  export PATH="$HOME/.local/bin:$PATH"
fi
uv sync --project harness

go mod download
# Warm the build, test and lint caches so a session's first run is fast.
go build ./...
go test -race -count=1 -run '^$' ./... >/dev/null
task lint

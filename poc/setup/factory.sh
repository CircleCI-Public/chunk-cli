#!/usr/bin/env bash
# .chunk/setup for circleci/factory.
set -euo pipefail
step() { echo "### $(date +%T) $*"; free -m | awk '/Mem:/{print "### mem used " $3 "M of " $2 "M"}'; }

step go on PATH
# The image's sized templates are copies of its large one from when they were
# built, and some lack the /usr/local/bin link to Go, so make it here.
if ! command -v go >/dev/null && [ -x /usr/local/go/bin/go ]; then
  sudo ln -sf /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/
fi
go version

step sem
# sem, which factory's semantic diff tooling shells out to.
SEM_TAG=v0.22.1
SEM_SHA=c9b2123209e217f2265bb0237abb8a4ed933966c8cfd6f414b2f127f7fde15cb
curl -LsSf "https://github.com/Ataraxy-Labs/sem/releases/download/$SEM_TAG/sem-linux-x86_64.tar.gz" -o /tmp/sem.tar.gz
echo "$SEM_SHA  /tmp/sem.tar.gz" | sha256sum -c -
tar -xzf /tmp/sem.tar.gz -C /tmp && sudo install /tmp/sem /usr/local/bin/sem && rm -f /tmp/sem /tmp/sem.tar.gz

step go mod download
go mod download
go -C tools mod download

step docker compose pull
# The test services (postgres etc.), pulled so tests needn't wait on them.
sudo docker compose pull --quiet

# Warm the build, test and lint caches. Compiling every test binary keeps
# the CPU pinned for a long time: on a large sidecar it twice left the
# sidecar unreachable, so build this environment at xlarge or above.
step warm test build
go test -count=1 -run '^$' ./... >/dev/null
step warm lint
task lint
step done

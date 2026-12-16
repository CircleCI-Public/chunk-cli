#!/usr/bin/env bash
# .chunk/setup for circleci/web-ui-consolidated.
set -euo pipefail

# Node at the version the repo pins, on the system PATH so every shell has it.
NODE_VERSION="$(tr -d 'v \n' < .nvmrc)"
ARCH="$(dpkg --print-architecture | sed 's/amd64/x64/')"
curl -fsSL "https://nodejs.org/dist/v${NODE_VERSION}/node-v${NODE_VERSION}-linux-${ARCH}.tar.xz" \
  | sudo tar -xJ -C /usr/local --strip-components=1
node --version

# pnpm at the version package.json's packageManager pins.
sudo corepack enable
COREPACK_ENABLE_DOWNLOAD_PROMPT=0 corepack install
pnpm --version

# Install here, which also fills the pnpm store: a factory worktree's own
# install then links from the store rather than downloading.
pnpm install --frozen-lockfile
pnpm exec playwright install --with-deps chromium

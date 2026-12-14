#!/usr/bin/env bash
# Build a GoReleaser snapshot and check that each package holds the `factory`
# link. Run from the repo root (task packaging:check). Nothing is published.
#
# GORELEASER names the goreleaser command to run. When it is unset, the script
# builds GORELEASER_VERSION into a temporary directory, so nothing is installed
# on the machine.
set -euo pipefail

GORELEASER_VERSION="${GORELEASER_VERSION:-v2.20.6}"

if [ -z "${GORELEASER:-}" ]; then
  tools=$(mktemp -d)
  trap 'rm -rf "$tools"' EXIT
  GOBIN="$tools" go install "github.com/goreleaser/goreleaser/v2@${GORELEASER_VERSION}"
  GORELEASER="$tools/goreleaser"
fi

fail() {
  echo "$1" >&2
  exit 1
}

# goreleaser check exits 2 when the configuration is valid but uses deprecated
# properties (brews, today), and 1 when it is invalid. Only an invalid one fails.
status=0
$GORELEASER check || status=$?
if [ "$status" -ne 0 ] && [ "$status" -ne 2 ]; then
  fail "goreleaser check failed (exit $status)"
fi

$GORELEASER release --snapshot --clean --skip=publish,snapcraft,chocolatey,notarize

formula=$(find dist -name 'chunk.rb' -path '*Formula*')
[ -n "$formula" ] || fail "formula: not generated"
grep -q 'bin.install_symlink "chunk" => "factory"' "$formula" || fail "formula: missing factory link"

cask=$(find dist -name 'chunk@next.rb')
[ -n "$cask" ] || fail "cask: not generated"
grep -q 'binary "chunk", target: "factory"' "$cask" || fail "cask: missing factory link"
grep -q 'binary "chunk"$' "$cask" || fail "cask: lost the chunk binary"
grep -q 'brew unlink chunk' "$cask" || fail "cask: caveats lost"
ruby -c "$cask" >/dev/null || fail "cask: not valid Ruby"

# --- deb and rpm: /usr/bin/factory is a link to /usr/bin/chunk ---------------
# list_package prints a verbose listing of a package's files, with whichever
# tool this machine has, and returns 1 when none can read it.
list_package() {
  local kind=$1 pkg=$2 member
  if [ "$kind" = deb ]; then
    if command -v dpkg-deb >/dev/null 2>&1; then
      dpkg-deb -c "$pkg"
      return
    fi
    member=$(ar t "$pkg" | grep '^data\.tar' | head -1)
    [ -n "$member" ] || fail "deb: no data.tar member in $pkg"
    if command -v bsdtar >/dev/null 2>&1; then
      ar p "$pkg" "$member" | bsdtar -tvf -
      return
    fi
    case "$member" in
      data.tar.gz) ar p "$pkg" "$member" | tar -tvz ;;
      *) return 1 ;;
    esac
  else
    if command -v rpm >/dev/null 2>&1; then
      rpm -qlpv "$pkg"
    elif command -v bsdtar >/dev/null 2>&1; then
      bsdtar -tvf "$pkg"
    else
      return 1
    fi
  fi
}

for kind in deb rpm; do
  pkg=$(find dist -name "*linux_amd64.${kind}" | head -1)
  [ -n "$pkg" ] || fail "${kind}: not built"
  if ! listing=$(list_package "$kind" "$pkg"); then
    echo "${kind}: SKIPPED, no tool on this machine can read $pkg" >&2
    continue
  fi
  echo "$listing" | grep -Eq ' (\.)?/usr/bin/factory -> (\./)?(/usr/bin/)?chunk$' \
    || fail "${kind}: /usr/bin/factory is not a link to chunk"
  echo "$listing" | grep -Eq '^-rwx.* (\.)?/usr/bin/chunk$' \
    || fail "${kind}: /usr/bin/chunk is not the executable binary"
  # The link is the only entry that mentions factory.
  [ "$(echo "$listing" | grep -c 'factory')" = 1 ] \
    || fail "${kind}: expected /usr/bin/factory to be the only factory entry"
done

# --- nix: $out/bin/factory is a link to chunk ---------------------------------
nix=$(find dist -path '*nix*' -name default.nix | head -1)
[ -n "$nix" ] || fail "nix: not generated"
# shellcheck disable=SC2016 # $out is a literal in the nix file
grep -q 'ln -s chunk \$out/bin/factory' "$nix" || fail "nix: missing factory link"
# shellcheck disable=SC2016 # $out is a literal in the nix file
grep -q 'cp chunk \$out/bin/' "$nix" || fail "nix: lost the chunk install"

echo "packaging: ok"

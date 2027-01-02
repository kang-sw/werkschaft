#!/bin/sh
set -eu

script_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd -P)
tool_dir=$(CDPATH='' cd -- "$script_dir/.." && pwd -P)

# Usage: build-release-assets.sh [version]
#        build-release-assets.sh <version> --prepare-signing
#        build-release-assets.sh <version> --finish-signing <signed-dir>
# Signing splits the default build in two: --prepare-signing builds and stamps
# dist/ without hashing anything, --finish-signing takes the signed Windows
# executables into that dist/ and then writes metadata and SHA256SUMS. An empty
# <version> selects the same default as no argument; pass both phases the same
# one.
usage() {
  printf 'usage: build-release-assets.sh [version [--prepare-signing | --finish-signing <signed-dir>]]\n' >&2
  exit 2
}
case ${1:-} in
  -*) usage ;;
esac
case $# in
  0 | 1) mode= ;;
  2)
    [ "$2" = --prepare-signing ] || usage
    mode=$2
    ;;
  3)
    { [ "$2" = --finish-signing ] && [ -n "$3" ]; } || usage
    mode=$2
    signed_dir=$3
    ;;
  *) usage ;;
esac

version=$(node "$script_dir/resolve-release-version.cjs" "${1:-}")
source_commit=$(git -C "$tool_dir" rev-parse --short=12 HEAD 2>/dev/null || printf 'unknown')
ldflags="-s -w -X main.version=$version -X main.sourceCommit=$source_commit"

# WS_RUNTIME_DEFAULT_PUBKEY: the runtime update public key (base64 minisign
# public key) to embed as wsruntimeupdate.DefaultPubkey; unset embeds none.
runtime_pubkey=${WS_RUNTIME_DEFAULT_PUBKEY:-}
if [ -n "$runtime_pubkey" ]; then
  case $runtime_pubkey in
    *[!A-Za-z0-9+/=]*)
      printf 'WS_RUNTIME_DEFAULT_PUBKEY must be a base64 minisign public key\n' >&2
      exit 1
      ;;
  esac
  ldflags="$ldflags -X github.com/kang-sw/devenv/internal/wsruntimeupdate.DefaultPubkey=$runtime_pubkey"
fi

dist_dir=$tool_dir/dist
windows_assets="ws-mcp-windows-amd64.exe ws-mcp-windows-arm64.exe"
assets="ws-mcp-darwin-arm64 ws-mcp-darwin-amd64 ws-mcp-linux-amd64 ws-mcp-linux-arm64 $windows_assets"

if [ "$mode" != --finish-signing ]; then
  # The TypeScript frontend compiles into the git-ignored assets/generated/,
  # which every go build below embeds; Node is a build-time dependency only.
  node "$tool_dir/frontend/build.mjs" --install
  npm run --prefix "$tool_dir/frontend" verify
  test -s "$tool_dir/internal/wsdashboard/assets/generated/format-bytes.mjs"
  test -s "$tool_dir/internal/wsdashboard/assets/generated/companion-stage-window.mjs"
  test -s "$tool_dir/internal/wsdashboard/assets/generated/companion-scene-engine.mjs"
  test -s "$tool_dir/internal/wsdashboard/assets/generated/companion-scene-colosseum.mjs"
  test -s "$tool_dir/internal/wsdashboard/assets/generated/companion-scene-moraine.mjs"

  test -s "$tool_dir/internal/wsdashboard/assets/generated/ws-view.mjs"
  test -s "$tool_dir/internal/wsdashboard/assets/generated/ws-view-classic.mjs"
  test -s "$tool_dir/internal/wsdashboard/assets/generated/ws-view-vega-lite-classic.mjs"

  python3 "$script_dir/generate-package-assets.py"
  python3 "$script_dir/generate-package-assets.py" --check
  python3 "$script_dir/generate-third-party-notices.py" --check

  rm -rf "$dist_dir"
  mkdir -p "$dist_dir"

  # License and open-source notices ship beside the binaries. The SHA256SUMS glob
  # below stays ws-mcp-*, so these two files are not checksummed.
  cp "$tool_dir/../LICENSE" "$dist_dir/LICENSE"
  cp "$tool_dir/../THIRD_PARTY_NOTICES.md" "$dist_dir/THIRD_PARTY_NOTICES.md"

  # Build-only PE editor; Electron is downloaded by native packaging jobs.
  npm ci --prefix "$tool_dir/desktop" --ignore-scripts --no-audit --no-fund

  build_one() {
    goos=$1
    goarch=$2
    ext=$3
    asset="ws-mcp-$goos-$goarch$ext"
    printf 'building %s\n' "$asset" >&2
    (
      cd "$tool_dir"
      CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch go build \
        -trimpath \
        -ldflags "$ldflags" \
        -o "$dist_dir/$asset" \
        ./cmd/ws-mcp
    )
    if [ "$goos" = windows ]; then
      node "$tool_dir/desktop/scripts/windows-version-info.cjs" "$dist_dir/$asset" "$version" daemon
    fi
  }

  build_one darwin arm64 ""
  build_one darwin amd64 ""
  build_one linux amd64 ""
  build_one linux arm64 ""
  build_one windows amd64 ".exe"
  build_one windows arm64 ".exe"
fi

if [ "$mode" = --prepare-signing ]; then
  printf '%s\n' "$dist_dir"
  exit 0
fi

if [ "$mode" = --finish-signing ]; then
  # A SHA256SUMS means dist/ is already finished, not waiting for signatures.
  if [ -e "$dist_dir/SHA256SUMS" ]; then
    printf 'dist is already finished; run --prepare-signing first\n' >&2
    exit 1
  fi
  for asset in $assets; do
    if [ ! -s "$dist_dir/$asset" ]; then
      printf 'missing prepared asset %s; run --prepare-signing first\n' "$asset" >&2
      exit 1
    fi
  done
  node "$script_dir/signpath-artifacts.cjs" runtime "$signed_dir"
  # Reject every unsigned return before any prepared file is replaced.
  for asset in $windows_assets; do
    if cmp -s "$signed_dir/$asset" "$dist_dir/$asset"; then
      printf 'signed %s is unchanged from the unsigned build\n' "$asset" >&2
      exit 1
    fi
  done
  for asset in $windows_assets; do
    cp "$signed_dir/$asset" "$dist_dir/$asset"
    node "$tool_dir/desktop/scripts/verify-windows-version.cjs" "$dist_dir/$asset" "$version" daemon
  done
fi

# Metadata and checksums bind the final executable bytes.
for asset in $assets; do
  python3 "$script_dir/write-runtime-metadata.py" "$dist_dir/$asset" \
    --version "$version" --source-commit "$source_commit"
done

write_sha256sums() {
  if command -v python3 >/dev/null 2>&1; then
    python3 - "$@" <<'PY'
import hashlib, sys
for name in sys.argv[1:]:
    h = hashlib.sha256()
    with open(name, "rb") as f:
        while True:
            chunk = f.read(65536)
            if not chunk:
                break
            h.update(chunk)
    sys.stdout.buffer.write(f"{h.hexdigest()}  {name}\n".encode("utf-8"))
PY
    return $?
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    raw_sums=$(sha256sum "$@") || return $?
    printf '%s\n' "$raw_sums" | awk '{ sub(/^\*/, "", $2); printf "%s  %s\n", $1, $2 }'
    return $?
  fi
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$@"
    return $?
  fi
  printf 'no SHA-256 tool available (need python3, sha256sum, or shasum)\n' >&2
  return 127
}

(
  cd "$dist_dir"
  LC_ALL=C
  export LC_ALL
  tmp_sums=".SHA256SUMS.tmp.$$"
  trap 'rm -f "$tmp_sums"' EXIT
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM
  write_sha256sums ws-mcp-* > "$tmp_sums" || exit $?
  test -s "$tmp_sums" || exit 1
  mv -f "$tmp_sums" SHA256SUMS
  trap - EXIT HUP INT TERM
)

printf '%s\n' "$dist_dir"

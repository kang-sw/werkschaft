#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
tool_dir=$(CDPATH= cd -- "$script_dir/.." && pwd -P)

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

dist_dir=$tool_dir/dist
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
  python3 "$script_dir/write-runtime-metadata.py" "$dist_dir/$asset" \
    --version "$version" --source-commit "$source_commit"
}

build_one darwin arm64 ""
build_one darwin amd64 ""
build_one linux amd64 ""
build_one linux arm64 ""
build_one windows amd64 ".exe"
build_one windows arm64 ".exe"

(
  cd "$dist_dir"
  shasum -a 256 ws-mcp-* > SHA256SUMS
)

printf '%s\n' "$dist_dir"

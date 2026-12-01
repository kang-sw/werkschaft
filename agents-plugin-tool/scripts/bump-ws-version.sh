#!/bin/sh
set -eu

usage() {
  printf 'usage: %s <X.Y.Z>\n' "$(basename "$0")" >&2
}

version=${1:-}
if [ -z "$version" ]; then
  usage
  exit 2
fi
version=${version#v}

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
tool_dir=$(CDPATH= cd -- "$script_dir/.." && pwd -P)
repo_root=$(CDPATH= cd -- "$tool_dir/.." && pwd -P)

if [ -n "${PYTHON:-}" ]; then
  python_bin=$PYTHON
elif python3 -c "import sys" >/dev/null 2>&1; then
  python_bin=python3
elif python -c "import sys" >/dev/null 2>&1; then
  python_bin=python
else
  printf 'python3 or python is required\n' >&2
  exit 1
fi

VERSION=$version REPO_ROOT=$repo_root "$python_bin" - <<'PY'
import json
import os
import re
from pathlib import Path

version = os.environ["VERSION"]
repo = Path(os.environ["REPO_ROOT"])

match = re.fullmatch(r"(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)", version)
if not match:
    raise SystemExit(f"invalid version {version!r}; expected X.Y.Z")

major, minor, patch = (int(part) for part in match.groups())
dev_version = f"{major}.{minor}.{patch + 1}-dev"
release_tag = f"v{version}"
upper_bound = f"{major}.{minor + 1}.0"
# The release itself must still satisfy the plugin runtime contract.
contract_range = f">={version}-dev <{upper_bound}"
compatible_glob = f"{major}.{minor}.*"


def rel(path: str) -> Path:
    return repo / path


def read_text(path: str) -> str:
    return rel(path).read_text(encoding="utf-8")


def write_text(path: str, content: str) -> None:
    with rel(path).open("w", encoding="utf-8", newline="\n") as handle:
        handle.write(content)


def update_json(path: str, mutator) -> None:
    file_path = rel(path)
    data = json.loads(file_path.read_text(encoding="utf-8"))
    mutator(data)
    write_text(path, json.dumps(data, indent=2) + "\n")


def update_plugin_manifest(data) -> None:
    data["version"] = version


def update_runtime(data) -> None:
    data["plugin_version"] = version
    data["required_mcp"] = contract_range
    data["release_tag"] = release_tag
    for section in ("tools", "commands"):
        for key in list(data.get(section, {})):
            data[section][key] = contract_range


update_json("agents-plugin-wsflow/.codex-plugin/plugin.json", update_plugin_manifest)
update_json("agents-plugin-wsflow/.claude-plugin/plugin.json", update_plugin_manifest)
update_json("agents-plugin-wsflow/runtime.json", update_runtime)

# Temporary dual-tree guard support until the legacy source tree is retired.
# The retained wsflow metadata above is the release authority.
for path, mutator in (
    ("agents-plugin/.codex-plugin/plugin.json", update_plugin_manifest),
    ("agents-plugin/.claude-plugin/plugin.json", update_plugin_manifest),
    ("agents-plugin/runtime.json", update_runtime),
):
    if rel(path).is_file():
        update_json(path, mutator)


main_go = read_text("agents-plugin-tool/cmd/ws-mcp/main.go")
main_go = re.sub(
    r'var version = "[^"]+"',
    f'var version = "{dev_version}"',
    main_go,
    count=1,
)
write_text("agents-plugin-tool/cmd/ws-mcp/main.go", main_go)

build_script = read_text("agents-plugin-tool/scripts/build-release-assets.sh")
build_script = re.sub(
    r"(?m)^([ \t]*)version=[0-9]+\.[0-9]+\.[0-9]+-dev$",
    rf"\g<1>version={dev_version}",
    build_script,
    count=1,
)
write_text("agents-plugin-tool/scripts/build-release-assets.sh", build_script)

workflow = read_text(".github/workflows/ws-mcp-release.yml")
workflow = re.sub(r"[0-9]+\.[0-9]+\.[0-9]+-dev", dev_version, workflow)
write_text(".github/workflows/ws-mcp-release.yml", workflow)

agents_md = read_text("AGENTS.md")
agents_md = re.sub(r"agents-plugin/` \(`ws@[0-9]+\.[0-9]+\.[0-9]+`\)", f"agents-plugin/` (`ws@{version}`)", agents_md)
agents_md = re.sub(r"agents-plugin-wsflow/` \(`wsflow@[0-9]+\.[0-9]+\.[0-9]+`\)", f"agents-plugin-wsflow/` (`wsflow@{version}`)", agents_md)
write_text("AGENTS.md", agents_md)

ws_mcp_ref = read_text("ai-docs/manuals/ws-mcp.md")
# Only the launcher override and development examples track the current cut.
ws_mcp_ref = re.sub(
    r"(?m)^(\| `WS_MCP_RELEASE_TAG` \| Override the release tag from `runtime\.json`, for example `)v[0-9]+\.[0-9]+\.[0-9]+",
    rf"\g<1>{release_tag}",
    ws_mcp_ref,
)
ws_mcp_ref = re.sub(
    r"(?m)^(documentation references\. Development binaries such as `|scripts/build-release-assets\.sh )[0-9]+\.[0-9]+\.[0-9]+-dev",
    rf"\g<1>{dev_version}",
    ws_mcp_ref,
)
write_text("ai-docs/manuals/ws-mcp.md", ws_mcp_ref)

print(f"wsflow version set to {version}")
print(f"release tag: {release_tag}")
print(f"dev version: {dev_version}")
print(f"runtime range: {contract_range}")
PY

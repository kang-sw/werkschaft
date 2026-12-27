#!/usr/bin/env pwsh
# Windows one-shot installer for the wsflow Claude plugin local-devenv dogfood loop.
#
# Mirrors the macOS/Linux scripts/install-claude-plugin.sh installer (snapshot copy +
# marketplace.json + settings.json + known_marketplaces.json) and additionally
# writes the gitignored .local-devenv-runtime marker so the launcher builds the
# Go runtime from THIS clone on cold-load (260622-feat-windows-local-devenv-autobuild).
#
# Prerequisites: Go and python3 on PATH (python3 is already required by the
# launcher; this script reuses it for JSON merges to stay PowerShell-version
# agnostic). Run from the repo on the branch you want to dogfood.

[CmdletBinding()]
param(
    [switch]$DryRun
)
$ErrorActionPreference = 'Stop'

$RepoDir      = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$ClaudeHome   = Join-Path $env:USERPROFILE '.claude'
$PluginCache  = Join-Path $ClaudeHome 'plugins\ws-plugin'
$PluginWs     = Join-Path $PluginCache 'wsflow'
$AgentsPlugin = Join-Path $RepoDir 'agents-plugin-wsflow'
$ToolDir      = Join-Path $RepoDir 'agents-plugin-tool'
$Settings     = Join-Path $ClaudeHome 'settings.json'
$KnownMkts    = Join-Path $ClaudeHome 'plugins\known_marketplaces.json'
$InstalledRec = Join-Path $ClaudeHome 'plugins\installed_plugins.json'

function Info($m) { Write-Host "  $m" }

# Soft deprecation: a notice only. The install itself and its exit code are unchanged.
Write-Warning 'Deprecated: the standalone wsflow plugin for Claude Code and Codex may be removed in a future release.'
Write-Warning 'Existing installs keep working. Werkschaft Desktop and its dashboard are the recommended way to run wsflow: https://kang-sw.github.io/werkschaft/'

# --- prerequisites ------------------------------------------------------------
$go = Get-Command go -ErrorAction SilentlyContinue
if (-not $go) { throw 'go not found on PATH; install Go to enable the local source build.' }
$GoPath = $go.Source
if (-not (Get-Command python3 -ErrorAction SilentlyContinue)) {
    throw 'python3 not found on PATH (required by the launcher and this installer).'
}
if (-not (Test-Path $AgentsPlugin)) { throw "agents-plugin-wsflow not found under $RepoDir; run from a devenv clone." }
if (-not (Test-Path (Join-Path $ToolDir 'cmd\ws-mcp'))) { throw "agents-plugin-tool/cmd/ws-mcp not found under $RepoDir." }

Info "repo:        $RepoDir"
Info "plugin cache: $PluginWs"
Info "go:          $GoPath"
if ($DryRun) { Info '(dry run — no files written)' }

# Run a here-string python script with positional args; throws on non-zero exit.
function Invoke-Py([string]$Code, [string[]]$PyArgs) {
    if ($DryRun) { return }
    $Code | & python3 - @PyArgs
    if ($LASTEXITCODE -ne 0) { throw "python3 step failed (exit $LASTEXITCODE)" }
}

# --- 1-2. stage snapshot + marketplace, then publish -----------------
Info 'Syncing wsflow plugin snapshot and marketplace...'
$snapshotCode = @'
import json, shutil, sys, tempfile
from pathlib import Path

repo, cache = map(Path, sys.argv[1:3])
go = sys.argv[3]
source = repo / "agents-plugin-wsflow"
cache.parent.mkdir(parents=True, exist_ok=True)
stage = Path(tempfile.mkdtemp(prefix=".ws-snapshot-", dir=cache.parent))
backup = stage / "previous"
try:
    shutil.copytree(source, stage / "wsflow")
    marker = stage / "wsflow/.local-devenv-runtime"
    for old in (cache / "wsflow/.local-devenv-runtime", cache / "ws/.local-devenv-runtime"):
        if old.is_file():
            shutil.copyfile(old, marker)
            break
    if not marker.exists():
        marker.write_bytes((json.dumps({
            "schema_version": 1, "source_root": str(repo),
            "tool_dir": str(repo / "agents-plugin-tool"), "go": go,
        }) + "\n").encode("utf-8"))
    plugin = json.loads((stage / "wsflow/.claude-plugin/plugin.json").read_text())
    marketplace = {
        "name": "kang-sw-devenv",
        "description": "kang-sw personal devenv plugin marketplace",
        "owner": {"name": "kang-sw"},
        "plugins": [{"name": plugin["name"], "version": plugin.get("version"),
                     "description": plugin.get("description", ""),
                     "author": plugin.get("author", {"name": "kang-sw"}), "source": "./wsflow"}],
    }
    (stage / ".claude-plugin").mkdir()
    (stage / ".claude-plugin/marketplace.json").write_text(json.dumps(marketplace, indent=2) + "\n")
    ready = stage / "ready"
    if cache.exists():
        shutil.copytree(cache, ready)
        # Keep legacy inputs usable until every registration write succeeds.
        for name in ("wsflow", ".claude-plugin"):
            target = ready / name
            if target.is_dir() and not target.is_symlink():
                shutil.rmtree(target)
            elif target.exists() or target.is_symlink():
                target.unlink()
    else:
        ready.mkdir()
    for name in ("wsflow", ".claude-plugin"):
        (stage / name).rename(ready / name)
    if cache.exists():
        cache.rename(backup)
    try:
        ready.rename(cache)
    except BaseException:
        if backup.exists():
            backup.rename(cache)
        raise
finally:
    if backup.exists() and not cache.exists():
        print(f"Snapshot rollback needs recovery from {backup}", file=sys.stderr)
    else:
        shutil.rmtree(stage)
'@
Invoke-Py $snapshotCode @($RepoDir, $PluginCache, $GoPath)

# --- 3. patch settings.json (marketplace + enabled plugin) --------------------
Info 'Registering marketplace + enabling plugin in settings.json...'
$settingsCode = @'
import json, os, sys
settings_path, cache = sys.argv[1], sys.argv[2]
settings = json.load(open(settings_path)) if os.path.isfile(settings_path) else {}
mkts = settings.setdefault("extraKnownMarketplaces", {})
mkts.pop("ws", None)
mkts["kang-sw-devenv"] = {"source": {"source": "directory", "path": cache}}
plugins = settings.setdefault("enabledPlugins", {})
plugins.pop("ws@ws", None)
plugins.pop("ws@kang-sw-devenv", None)
plugins["wsflow@kang-sw-devenv"] = True
os.makedirs(os.path.dirname(settings_path) or ".", exist_ok=True)
with open(settings_path, "w") as f:
    json.dump(settings, f, indent=2)
    f.write("\n")
'@
Invoke-Py $settingsCode @($Settings, $PluginCache)

# --- 4. pre-register in known_marketplaces.json -------------------------------
Info 'Pre-registering marketplace in known_marketplaces.json...'
$knownCode = @'
import json, os, sys
from datetime import datetime, timezone
km_path, cache = sys.argv[1], sys.argv[2]
km = json.load(open(km_path)) if os.path.isfile(km_path) else {}
now = datetime.now(timezone.utc)
km["kang-sw-devenv"] = {
    "source": {"source": "directory", "path": cache},
    "installLocation": cache,
    "lastUpdated": now.strftime("%Y-%m-%dT%H:%M:%S.") + f"{now.microsecond // 1000:03d}Z",
}
os.makedirs(os.path.dirname(km_path) or ".", exist_ok=True)
with open(km_path, "w") as f:
    json.dump(km, f, indent=2)
    f.write("\n")
'@
Invoke-Py $knownCode @($KnownMkts, $PluginCache)

# --- 5. BOM-less UTF-8 marker was published with the validated snapshot -------
Info '.local-devenv-runtime marker included in staged wsflow snapshot.'

$claude = Get-Command claude -ErrorAction SilentlyContinue
if ($claude) {
    if (-not $DryRun) {
        & claude plugin install wsflow@kang-sw-devenv
        if ($LASTEXITCODE -ne 0) {
            Write-Warning 'Install failed — run manually: claude plugin install wsflow@kang-sw-devenv'
        }
    }
} else {
    Write-Warning 'claude not found — run manually after install: claude plugin install wsflow@kang-sw-devenv'
}

# Normalize only after the CLI has resolved/installed the plugin.
$recordsCode = @'
import json, os, shutil, sys
from pathlib import Path
from datetime import datetime, timezone
path, snapshot = sys.argv[1:3]
d = json.load(open(path)) if os.path.isfile(path) else {"version": 2}
plugins = d.setdefault("plugins", {})
legacy = plugins.pop("ws@kang-sw-devenv", None)
plugins.pop("ws@ws", None)
current = plugins.get("wsflow@kang-sw-devenv")
def rows(value):
    return value if isinstance(value, list) else ([value] if value else [])
def identity(row):
    return row.get("scope", "user"), row.get("projectPath", "")
current_rows, legacy_rows = rows(current), rows(legacy)
# Installation records are scoped. Preserve project/local registrations and
# select the user row by scope, even when the CLI appends it after other rows.
retained = [dict(row) for row in current_rows if row.get("scope", "user") != "user"]
for row in legacy_rows:
    if row.get("scope", "user") != "user" and not any(identity(row) == identity(old) for old in retained):
        migrated = dict(row, installPath=snapshot, installLocation=snapshot)
        retained.append(migrated)
record = dict(next((row for row in legacy_rows if row.get("scope", "user") == "user"), {}))
record.update(next((row for row in current_rows if row.get("scope", "user") == "user"), {}))
record["installPath"] = snapshot
record["installLocation"] = snapshot
record["version"] = json.load(open(os.path.join(snapshot, ".claude-plugin/plugin.json")))["version"]
record["scope"] = "user"
record.pop("projectPath", None)
record.setdefault("installedAt", datetime.now(timezone.utc).isoformat())
retained.append(record)
plugins["wsflow@kang-sw-devenv"] = retained if isinstance(current, list) or isinstance(legacy, list) or d.get("version") == 2 or len(retained) > 1 else record
os.makedirs(os.path.dirname(path), exist_ok=True)
with open(path, "w") as f:
    json.dump(d, f, indent=2)
    f.write("\n")
# No active legacy reference remains after successful registration persistence.
old = Path(snapshot).parent / "ws"
if old.is_dir() and not old.is_symlink():
    shutil.rmtree(old)
elif old.exists() or old.is_symlink():
    old.unlink()
'@
Invoke-Py $recordsCode @($InstalledRec, $PluginWs)

Write-Host ''
Info 'Done. Restart Claude Code; first MCP load builds the runtime from this clone.'
Info 'Edit Go source -> restart rebuilds automatically. Edit launcher/skills -> re-run this script.'

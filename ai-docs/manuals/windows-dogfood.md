---
summary: Native-Windows source-build dogfood and Phase C cold-load acceptance
---

# Windows source-build dogfood

Dogfood a branch's `wsflow` plugin on a native Windows host with an automatic
source-build loop, mirroring macOS/Linux `scripts/install-claude-plugin.sh`. Used
for `260622-chore-windows-shipping-hardening` Phase C and later Windows cold-load
verification.

## How it works

Launcher local-devenv path (gitignored `.local-devenv-runtime` marker → build Go
runtime from the checkout on cold-load, fingerprint-cached) is honored on Windows
(`260622-feat-windows-local-devenv-autobuild`). A clone on the Windows host is
required: the Go module (`agents-plugin-tool/`) is not part of the
`agents-plugin-wsflow/` package, so source must be physically present.

`scripts/install-claude-plugin.ps1` = Windows equivalent of the `.sh`: snapshots
`agents-plugin-wsflow/` into `%USERPROFILE%\.claude\plugins\ws-plugin\wsflow`,
generates `marketplace.json`, patches `settings.json` + `known_marketplaces.json`,
writes the marker pointing at the clone. Launcher builds from the clone when a
compatible runtime is missing. Source drift is advisory while a compatible runtime
exists.

## Prerequisites

- Native Windows host, target branch checked out from a clone.
- Go toolchain on `PATH`.
- `node` on `PATH`: a local cold-load source build runs
  `frontend/build.mjs --install` before `go build`.
- `python3` on `PATH` (launcher is Python; installer reuses it for JSON merges).
  A Windows Store alias without a real install fails — install Python 3.

## Procedure (one-shot)

```powershell
# In the clone, on the target branch
pwsh -NoProfile -File scripts\install-claude-plugin.ps1
# Preview without writing:
#   pwsh -NoProfile -File scripts\install-claude-plugin.ps1 -DryRun
```

Restart Claude Code. On first MCP load the launcher reads the marker, builds
`agents-plugin-tool/cmd/ws-mcp` with the clone's `go.exe`, validates the runtime
contract, stages a content-hash-named copy under the dashboard daemon's `bin/`,
and connects to the daemon that copy runs (starting it when none answers); the
launcher only proxies stdio to the daemon-hosted MCP server (ws-mcp.md,
"Daemon-Hosted MCP"). Plugin version bumps per dev-merge, so the cache invalidates
and cold-extracts on reinstall — this first-load path is under test.

## Iteration loop

- **Edit Go source** → `python3 scripts/dev.py rerun daemon` at the coordinated
  swap time; reconnecting alone reuses a compatible runtime.
- **Edit `launcher.py` / skills / `runtime.json`** → re-run installer to
  re-snapshot, then restart.

## Fallback: no clone / no Go toolchain

Inject a prebuilt binary (skips marker/auto-build; still exercises
`install_tmp_runtime`):

```powershell
cd agents-plugin-tool
go build -o C:\ws\ws-mcp-windows-amd64.exe ./cmd/ws-mcp   # or cross-compile elsewhere
setx WS_MCP_BOOTSTRAP_BINARY C:\ws\ws-mcp-windows-amd64.exe
```

Then register the plugin (installer, or usual branch-pin install) and restart.
`WS_MCP_LAUNCHER_DEBUG=1` prints cold-load diagnostics to stderr.

## Acceptance checklist (Phase C)

- Cold MCP load succeeds (no failure from rsrc-tree race, unreadable contract, or
  replace contention; source build completes within the startup window).
- `wsflow/ferrule` login resolves a session key.
- Hosted-capability process round-trip: `exec.spawn` → `exec.status` →
  `exec.result`, plus `exec.abort` (surviving per-platform process
  start/snapshot/cancel path). Job runs as a child of the dashboard daemon under
  the connection's environment (its PATH and cache home), not of the launcher.
  Standalone wsflow is agentless; use a hosted session or the isolated
  agent-enabled smoke fixture. These tools dispatch but are never advertised in
  `tools/list`, so the host agent cannot be asked to call them: drive from a raw
  JSON-RPC stdio client like `agents-plugin-tool/scripts/smoke-ws-mcp.sh`.
- Workflow bootstrapping: skill invoke → `playbook.read` / `playbook.render`.

## Hard constraint

Live-host safety: kill only PID/job-scoped subtrees. Never image-name kill
(`taskkill /IM`) or sweep — a dogfooding host may run a live `claude.exe`.

## Remote headless verification over SSH tunnel (`scripts/win-tunnel-smoke.py`)

Verify a branch's Windows `ws-mcp.exe` dashboard daemon from macOS via SSH +
`ssh -L` + headless Chromium (Playwright), including when the Windows display is
off or console locked.

- **Target host:** `WS_WIN_HOST=<user>@<host>` or `--host <user>@<host>`. Never
  commit machine-local hosts/usernames; local values live in gitignored
  `ai-docs/manuals/local-machine-context.local.md`.
- **Steps:**
  1. Generate embedded package assets; cross-compile `ws-mcp.exe`
     (`GOOS=windows GOARCH=amd64 CGO_ENABLED=0`) from `agents-plugin-tool/`,
     unless `--remote-binary <win-path>` given.
  2. Create isolated `%TEMP%\ws-tunnel-smoke-<nonce>` on Windows over SSH
     (`BatchMode=yes`, `ConnectTimeout=10`), copy `ws-mcp.exe` in, start
     `ws-mcp.exe dashboard --port <remote-port>` detached with `WS_CACHE_HOME` and
     `WS_CONFIG_HOME` inside the scratch dir.
  3. Open `ssh -N -o ExitOnForwardFailure=yes -L 127.0.0.1:<local>:127.0.0.1:<remote>`,
     wait for `GET /health` (matching launched PID), read scratch `endpoint.json`
     token without printing it.
  4. Exercise `POST /auth/cookie`, `GET /`, `GET /settings`,
     `GET /settings?frame=1`, single-use `POST /auth/link` (`?login=<code>`); then
     macOS headless Chromium (via `WS_PLAYWRIGHT_MODULE` or
     `~/.npm/_npx/*/node_modules/playwright`) on `/` and `/settings`: assert
     non-empty DOM, zero `pageerror`/console errors/HTTP 5xx/`401`/`403`, and live
     `/rail/events` WebSocket frames.
  5. Always tear down in `finally` (and on `SIGINT`/`SIGTERM`): authenticated
     `POST /shutdown`, tunnel termination, exact-PID `taskkill /PID <pid> /T /F`
     fallback (never `/IM`), remove only the scratch dir.

```bash
# Default: cross-compile current worktree, run HTTP + Playwright checks, clean up
WS_WIN_HOST=<user>@<host> python3 scripts/win-tunnel-smoke.py

# HTTP-only (skip Playwright Chromium)
WS_WIN_HOST=<user>@<host> python3 scripts/win-tunnel-smoke.py --no-browser

# Keep tunnel open with a fresh one-time login URL until Ctrl+C
WS_WIN_HOST=<user>@<host> python3 scripts/win-tunnel-smoke.py --keep-open
```

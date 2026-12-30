---
summary: MCP operational runbook - launcher environment, release, verification
---

# ws MCP Operations Runbook

Operator runbook for the host-neutral `ws-mcp` runtime. The caller-visible
contract is the test suite under `agents-plugin-tool/internal/`. Live
schemas/inventory: MCP `tools/list`, `ws/doc`, `ws/runtime.read`,
`ws-mcp runtime capabilities`, or
`agents-plugin-tool/internal/mcp/toolsot/*.d.ts`.

## Tool Output Convention

- Default output is compact, readable text; JSON only behind an explicit
  `format: "json"` opt-in for machine parsing, protocol metadata, or
  compatibility shapes. Use `toolTextResponse` by default and
  `toolJSONResponse` only for `format: "json"`
  (`internal/mcp/server_dispatch.go`); nothing enforces this.
- Hidden call summaries: every tool accepts unadvertised top-level `summary`,
  `toolSummary`, or `tool_summary` (first nonblank wins, stripped before
  validation). Write them in English; omit them for older servers, which
  reject undeclared arguments.
- `@dev_only` hides a tool from release-binary schema discovery (dispatch
  stays); never-released tools may iterate schemas freely, but shared stores
  still follow T0–T4.

## Plugin-Managed Startup

- Codex normalizes the plugin `.mcp.json` `cwd: "."` to the installed plugin
  cache, so the MCP process cwd is the plugin cache: never infer the project
  root from process cwd.
- Use `WS_MCP_PROJECT_ROOT` (the launcher exports it when it can infer the
  caller root) or explicit absolute paths/roots.
- Native Windows needs a working `python3` on `PATH`; with only the Windows
  Store alias, install Python 3 and refresh the plugin.

## Daemon-Hosted MCP

- Every product command goes through `python3 <plugin>/bin/ws-mcp-launcher.py`;
  `serve --stdio` proxies MCP to the daemon at `<cache root>/dashboard`
  (`WS_CACHE_HOME` or `~/.cache/ws@kang-sw-devenv`).
- CLI commands never repair, stage, or start a runtime; an absent daemon is an
  explicit error (launch rules:
  [Runtime Repair And Drift](#runtime-repair-and-drift)).
- Directly callable process subcommands: `version`, `runtime`, `doctor`,
  `daemon-start`, `dashboard`, `holder`, `lock*`, `mailbox wait`, `credential`.
- Equal-core daemons are kept, older cores replaced; the hello rejects another
  minor.

#### Session holders

- Steady-state budget is 3 resident `ws-mcp` processes per owner/cache root: the
  daemon, one Core holder (`kind=core`), and one PTY holder (`kind=pty`); records
  under `<dashboard dir>/live/holders-go[/pty]/`.
- A draining superseded Core process retained transiently across a graceful
  reload under `(7420)=a`—waiting on its bound live execs/turns without forced
  termination—is an expected lifecycle exception outside the steady-state
  count, with no hard numeric ceiling. Prolonged superseded-Core residency is
  surfaced through alert-only max-age / retirement-parking logs, not forced
  stop.
- Daemon replacement is not gated by running turns, because holders outlive
  daemon restarts and held leads continue while holder and child survive. A held
  worker continues while holder and child survive when the holder's bounded
  buffer retains the open turn's records and replay can establish that fact.
  When mid-turn eviction or a gap prevents that proof, Pi reconciles with the
  harness. Codex reconciles from trusted full `thread/read` history tied to the
  recorded holder, boundary sequence, and turn id. Claude and agy report a
  recovery failure. On Codex recovery, an already taken steer retires once. A
  proven untaken or refused steer returns to the queue once. With unclear
  evidence (including missing or unusable history unless provably unsent),
  delivery is unconfirmed and fails once with no automated resend. Its claim
  clears without message text in logs or notices. Known open senders (or the
  parent for older, unknown, closed, or remote entries) receive the worker and
  sequence(s) to check before resending. A claim move failure followed by a
  daemon crash before retry can repeat that input once.
- Exceptions and budget: [`performance.md`](performance.md) Rule 6,
  [`release-compatibility.md`](release-compatibility.md#scenario-sheet) Row 63;
  guards `TestSelfSpawnGuard` and `TestThreeProcessLiveGuard`
  (`cmd/ws-mcp/`).

## Launcher Environment

| Variable | Purpose |
|----------|---------|
| `WS_MCP_RUNTIME_DIR` | Runtime binary directory; default plugin-local `.runtime/<os>-<arch>`. |
| `WS_MCP_RUNTIME_BINARY` | Exact repaired runtime binary path for async worker recovery. |
| `WS_MCP_BOOTSTRAP_BINARY` / `_URL` / `_SHA256` | Seed a runtime from a local binary or URL (+ optional checksum). |
| `WS_MCP_RELEASE_REPOSITORY` | Override the GitHub release repository from `runtime.json`. |
| `WS_MCP_RELEASE_TAG` | Override the release tag from `runtime.json`, for example `v0.57.2`. |
| `WS_MCP_RELEASE_BASE_URL` | Override the release asset base URL (smoke tests). |
| `WS_MCP_LAUNCHER_DEBUG` | `1` prints launcher diagnostics to stderr. |
| `WS_CODESIGN_IDENTITY` | macOS dev builds: `codesign` identity applied before metadata; failure aborts. |
| `WS_MCP_PROJECT_ROOT` | Default root for root-aware tools and CLI commands. |
| `WS_RSRC_DEV_CHECKOUT` | Daemon-only checkout for package inputs (live playbook edits). |
| `WS_MCP_DASHBOARD_DEV_SOURCE` | Source root for dashboard page assets at daemon start (live source). |
| `WS_MCP_DASHBOARD_PPROF` / `WS_MCP_DAEMON_NO_SPLASH` | Loopback `/debug/pprof/` plus [automatic heap profiles](#automatic-heap-profiles) / no Windows splash. |
| `WS_MCP_NO_AGENT` / `WS_MCP_NO_DASHBOARD` | Agentless product mode / dashboard off for this ws-mcp. |
| `WS_MCP_ALLOWED_TOOLS` | Comma list restricting `tools/list` and `tools/call`. |
| `WS_MCP_NAMESPACE` | Caller-visible MCP namespace; does not select capability policy. |
| `WS_MCP_CONFIG_MANIFESTS` | Adapter config manifest path list; verify with `config.list`. |
| `WS_MCP_CLI_NAME` | CLI shim/launcher name shown in printed wait guidance. |

Internal handshake variables (`WS_MCP_HOSTED_PACKAGE`, `WS_HOSTED_SESSION*`,
`WS_MCP_HARNESS_PID`, `WS_MCP_PI_*`, `WS_MCP_DAEMON_START_*`,
`WS_HOLDER_GO_*`, `WS_DASHBOARD_EXPECTED_HASH`) are set by launcher/daemon;
never set them by hand. `WS_MCP_LAUNCHER_DIRECT` is obsolete. Launcher
diagnostics go to stderr; stdout belongs to JSON-RPC.

### Automatic Heap Profiles

With `WS_MCP_DASHBOARD_PPROF` on, the daemon saves heap profiles by itself in
`profiles/` under its state directory (`<cache-root>/dashboard/profiles/`).
With it off, it creates nothing.

| Reason in the file name | Taken when |
|---|---|
| `step` | RSS rises more than 200 MiB above the lowest of the last three samples (15 s). A 5-minute cooldown follows. |
| `followup` | At the second GC after a `step`; on an idle daemon up to about 4 minutes later. |
| `baseline` | 5 minutes after start, then every 60 minutes. |

- **Read the follow-up for the cause.** A background GC publishes the heap
  profile as of the GC before it, so the `step` profile can predate the rise.
  A profile includes the rise when `gc_cycles_total` in its sidecar is at least
  2 above `trigger_gc_cycles_total`.
- **Compare within one process only:**
  `go tool pprof -sample_index=alloc_space -base <baseline> <followup>`. The
  files outlive a restart; both sidecars must show the same `pid` and
  `daemon_started_at`.
- **Sidecar:** each `.pb.gz` has a `.meta.json` with the RSS window, GC and
  allocation totals, and the MCP calls in flight or recently completed. It holds
  tool names, times and sizes, never arguments or keys.
- **Call list limits:** a call that started and ended between two samples, took
  under 1 s and returned under 1 MiB is missing. Code Mode work shows only as
  `do`; match the times with the audit log. An empty list does not prove that no
  call ran. HTTP routes are not listed.
- **Trigger limit:** only RSS triggers. A heap burst that reuses memory the
  process already holds may not raise RSS; look at `alloc_bytes_delta` in the
  `series` of `GET /api/self/metrics`.
- **Caps:** 12 `step` and `followup` captures, 4 baselines and 64 MiB in total,
  oldest removed first. Copy files you want to keep.

## Runtime Repair And Drift

The launcher connects to a compatible running daemon without a local upgrade;
only a needed start/replacement repairs a missing/incompatible runtime from
hash-bound `<binary>.metadata.json`, never by executing the binary. Runtimes
live at
`<installed-plugin-cache>/.runtime/<os>-<arch>/ws-mcp-<plugin-version>-<runtime-json-sha12>[.exe]`.

Never edit release/version references by hand:

```bash
agents-plugin-tool/scripts/bump-ws-version.sh <X.Y.Z>
```

The helper updates plugin manifests, runtime contracts, Go dev defaults, release
workflow and build script defaults, and selected
documentation references. Development binaries such as `0.57.3-dev` satisfy the
plugin version the helper just set; other minors are stale.
Authoritative range: `runtime.json.required_mcp`.

## Release Distribution

- Assets: `ws-mcp-<os>-<arch>[.exe]` (darwin/linux/windows x arm64/amd64) plus
  `SHA256SUMS`, verified by the launcher before install/start.
- Direct source builds: run `python3 scripts/generate-package-assets.py`
  (`--check` for drift) in `agents-plugin-tool` first; text-only production
  edits need a rebuilt daemon.
- Local assets: `agents-plugin-tool/scripts/build-release-assets.sh [version]`.
- CI: `.github/workflows/ws-mcp-ci.yml`; the `ws-mcp CI verdict` job is the
  single gate. Release: `.github/workflows/ws-mcp-release.yml` (needs a green
  verdict on the tagged commit; `windows-smoke` gates `publish`). Canary:
  `.github/workflows/ws-canary.yml` (`mode=artifact|prerelease`,
  `bump=patch|minor`), resolved by `scripts/resolve-canary-version.py`.

## Local Devenv Repair

- Opt-in only via gitignored `agents-plugin-wsflow/.local-devenv-runtime`
  (`{"schema_version":1,"source_root":...,"tool_dir":...,"go":...}`, absolute
  paths); `./scripts/install-claude-plugin.sh` copies it into the snapshot.
  A valid marker relaxes the runtime gate to same-minor and never falls back
  to release assets; otherwise the normal release path applies.
- Rebuild/swap: `python3 scripts/dev.py rerun daemon` (`--local` for local
  build + macOS signing). On macOS never run it inside `exec.locked`
  (lock-supervisor kills the new daemon); build in `exec.locked`, then swap via
  `exec.shell` with `--health-window 0` or `timeout_sec >= 420`.
- Measure: `GET /api/self/metrics` needs no login over loopback; get profiles
  with `python3 scripts/dev.py pprof heap|allocs|goroutine|profile`.
- Disable: remove the marker from source and installed snapshots, rerun the
  installer, restart the session.
- macOS stable signing: create a self-signed Code Signing cert in `login`,
  export `WS_CODESIGN_IDENTITY`, rebuild, grant Full Disk Access once to
  `<cache-root>/dashboard/bin/ws-mcp-dashboard`.
- `exec.shell`/`exec.run` `timeout_sec`: `0`/omitted = no deadline; locally it
  covers the whole job lifetime (persisted, re-armed on reload) and ends as
  `timed_out`; with `profile` it is the remote probe timeout.

## Locked Execution

Contract and arguments: `ws/doc` for `exec.locked` and `ws-mcp lock --help`.

## Development Verification

- CI parity: strip inherited `WS_*`; set `CI=1`, `WS_TEST_EMBEDDED_PACKAGES=1`,
  `WS_REQUIRE_FRONTEND_BUILD=1` (`NODE_PATH` resolves Playwright). Then run
  `frontend/build.mjs --install`, frontend `npm run verify`,
  `generate-package-assets.py` (+ `--check`), `generate-third-party-notices.py --check`, and `lite all`.
- Dependency/toolchain bumps: `generate-third-party-notices.py --import` on a
  maintainer machine.
- Before release CI: targeted `CI=1` 3-OS preflight (`ai-docs/ship/ws.md`).

Level 1 (routine Go/MCP; pair with `go test -short -race` on changed behavior):

```bash
cd agents-plugin-tool
node frontend/build.mjs --install
WS_REQUIRE_FRONTEND_BUILD=1 bash scripts/ci-test-shard.sh lite all   # -tags=browser -short
# Node-only host: WS_REQUIRE_FRONTEND_BUILD=1 WS_ALLOW_PLAYWRIGHT_SKIP=1 bash scripts/ci-test-shard.sh lite all
# Only when requested: bash scripts/ci-test-shard.sh long
scripts/smoke-ws-mcp.sh ..
```

Bare selectors (`mcp`, `wsdashboard`, `ws-mcp`, `wsagent`, `rest`, joined with
`+`) add `-tags=heavy,browser`; shards keep `WS_SHARD_DEADLINE_SEC=840`.

Level 2 (release/build changes):

```bash
cd agents-plugin-tool
scripts/build-release-assets.sh 0.57.3-dev
python3 ../agents-plugin-wsflow/bin/ws-mcp-launcher.py version
cd dist && shasum -a 256 -c SHA256SUMS
```

Level 3 (`.codex-plugin/plugin.json`, `.mcp.json`, launcher, or packaging
changes): refresh the Codex plugin cache (UI uninstall/install or a fresh
session), then `codex mcp get wsflow` and a `codex exec --json` prompt calling
`wsflow` `project_tree`; success = a `wsflow`/`project_tree` call whose first
non-empty result line is `ai-docs/`.

### Schema-Change Verification Checklist

When editing `internal/mcp/toolsot/*.d.ts`, catalog rendering, or tool metadata:

- Run `TestDoAutoInjectJSONFormatParity` and `TestDocVisibleTransformations`
  with `TestToolCatalogTiersAndBudget`, `TestToolsGoldenParity`, and
  `TestDocReturnShape*`, not a feature-scoped `-run` alone.
- `WS_REGEN_TOOLS_GOLDEN=1` / `WS_REGEN_RETURN_SHAPE_BASELINE=1` rewrite
  fixtures but not pinned counts: update counts in `tool_golden_test.go`,
  `doc_return_shape_test.go`, `tool_catalog_test.go`, then rerun without them.

## Standalone CLI-Only Recovery Runbook

Operator at a terminal, outside a hosted agent, from the repo root. Keep the
failed owner's `WS_CACHE_HOME` and `WS_CONFIG_HOME` (same OS account). Pause
auto-restarters and clients. Set `codex.app_server_multiplexer=false` and
`agy.acp_multiplexer=false` at `project`/`repo`/`global` (session overrides do
not apply). Never start a successor under `exec.locked` or `lock-supervisor`
(on macOS descendant cleanup kills it even after `setsid`). **After a failed
upgrade, read step 5 before killing or starting anything.**

### 1. Identify the owner and stop only confirmed orphans

- D = `<cache root>/dashboard`. Inventory via `scripts.dev.load_launcher()`
  (`proxy_daemon_dir`, `daemon_absence_proven`): selected fields only of
  `endpoint.json`, `last-running-executable.json`, and `[live/]holders-go`
  records (they hold credentials).
- Only a successful `D/dashboard.lock` probe proves absence. Cross-check PID,
  start time, executable, and command line against the OS
  (`ps -p <pid> -o user=,pid=,ppid=,lstart=,command=`
  or `Get-CimInstance Win32_Process`). Leave `.owner.lock`/`.start.lock`.
- Preserve holders with live or uncertain work. Kill only a re-verified
  stranded PID > 1 taken from the inventory: `kill -TERM`, then `kill -KILL`
  as last resort, or `Stop-Process -Id <pid> -Confirm`. Never kill by image
  name, pattern, or process group. Recheck the singleton before restarting.

### 2. Build and start from a shell

- Build into a fresh private dir: `generate-package-assets.py`,
  `node agents-plugin-tool/frontend/build.mjs`,
  `go build -trimpath -o "$bin" ./cmd/ws-mcp`,
  `scripts/write-runtime-metadata.py "$bin"`, then record its SHA-256. Sign
  before metadata; keep binary and `.metadata.json` together.
- Foreground: `"$bin" dashboard` (check stderr and `D/dashboard.log`).
  Detached: `python3 scripts/dev.py rerun daemon --staged "$bin" --embedded --no-seed --health-window 0`
  (or `--local` instead of `--staged`).
- Verify the new endpoint's `GET /health` `pid`/`port`/`version`/`content_hash`
  against the built binary.

### 3. Refresh plugin snapshots

Back up config, run `scripts/install-claude-plugin.sh` (or `.ps1`), check the
preserved `.local-devenv-runtime` paths, restart Claude. Codex: inspect
`~/.codex/config.toml` and the cache `plugin.json`; reinstall via the Plugins
UI and start a new session; never hand-edit the cache.

### 4. Revert live source with no HTTP service

Unset `WS_MCP_DASHBOARD_DEV_SOURCE` everywhere it could be restored (there is no
persisted mount file), restart with step 2 `--embedded`, then confirm
`python3 scripts/dev.py live-source status` reports inactive.

### 5. Recover a failed 0.55 → 0.56 T3 boot

Read `D/daemon-minor-floor`, any `D/daemon-cutover-intent`, and the last
`D/dashboard.log` lines first.

- **Before commit** (floor `0.55` or legacy): unconsented refusal leaves data
  unchanged; let the original 0.55 owner finish its work, then retry 0.56.
  Recoverable holder refusals request `--cutover-stop-holders` consent; never
  fabricate acknowledgements.
- **After commit** (floor `0.56`): forward-only. Fix the logged cause, rebuild
  the 0.56 owner, repeat step 2. Never delete or lower the floor, use
  `--below-floor`, or open changed stores with 0.55.
- **Uncertain** (floor/marker errors): preserve cache, marker, and logs; never
  infer downgrade safety from a failed boot.
- Offline integrity: with the owner stopped and a backup (incl. WAL/SHM), run
  `sqlite3 -readonly "$D/../sessions.db" 'PRAGMA quick_check;'` and the same on
  `"$D/metadata.sqlite"`; require `ok`.

## Troubleshooting

- Startup fails before JSON-RPC: read launcher stderr.
- Root resolves to the plugin cache: pass an explicit absolute root or check
  `WS_MCP_PROJECT_ROOT` propagation.
- Codex runs stale plugin files: refresh the plugin cache (reinstall or fresh
  session).
- Runtime surface mismatch: compare launcher `runtime capabilities` or
  hash-bound metadata with `runtime.json`.
- Context lost after compaction: call
  `ws.workflow_manual(session_key: <preserved key>)`. Never `ws.ferrule` to
  re-enter (non-idempotent; mints a new key, orphaning state).
- Live dashboard API with an owner-shared `?login=<token>` URL: delegate to
  `ops-runner:small`; log in and query in one command with a temp cookie jar
  removed by `trap` (`curl -c "$ck" -L -o /dev/null '<login-url>'` then
  `curl -b "$ck" .../api/...`). Never echo, log, or commit the token or cookie.

Pre-audit archive: `ai-docs/.old/ws-mcp-pre-audit.md`.

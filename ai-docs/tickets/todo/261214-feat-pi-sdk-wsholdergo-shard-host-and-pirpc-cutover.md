---
title: "Pi SDK wsholdergo 가상-stdio 샤드 통합 · pi-rpc 내부 교체 · Bun 다운로더 은퇴"
parent: 261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement
blocked-by:
  - 261214-feat-pi-sdk-bundle-and-electron-run-as-node-poc
---

# Pi SDK `wsholdergo` Virtual-Stdio Shard Integration, `pi-rpc` Internal Cutover, and Bun Downloader Retirement

## Background

Once Child 1 (`261214-feat-pi-sdk-bundle-and-electron-run-as-node-poc`) proves reproducible JS+WASM bundling and multi-session isolation under `ELECTRON_RUN_AS_NODE=1` / system `node >= 22.19`, and once the AGY ACP multiplexer track (`261214-feat-agy-acp-single-process-multiplexer` Phase 1) lands the protocol-neutral `<CacheRoot>/holders-go/shards/` virtual-stdio shard infrastructure, this Child 2 ticket replaces `PiRPCBackend`'s per-session Bun `pi --mode rpc` subprocess internals with a `wsholdergo`-hosted Pi SDK shard pool (`pi-mux-host.mjs`) and retires the ~512 MiB per-platform Bun `pi` downloader.

Because we control `pi-mux-host.mjs`'s outer NDJSON envelope (`{"vchild":"<id>","stream":"stdout","line":...}`), the `wsholdergo` Pi shard adapter does not parse internal `pi-rpc` JSONL at all—it relays virtual-child frames directly into `wsholdergo`'s existing `outputRing` and `AttachOrphan`/`FromSeq` transport, giving `pi-rpc` sessions seamless hot-reload turn survival alongside AGY.

## Decisions

1. **`wsholdergo` virtual-stdio shard host sharing `holders-go/shards/` with AGY (`(3968)=b`).**
   - Plug a framed-envelope Pi shard adapter (`pi-mux-host.mjs` outer `{vchild, stream, line}` protocol) into the `<CacheRoot>/holders-go/shards/` virtual-stdio `Starter`/`Process` seam established by AGY Phase 1.
   - Reuse `wsholdergo` `outputRing`, `AttachOrphan`, `FromSeq`, `registerPendingMCPRecovery`, `pirpcMapper` (`pi-rpc/<session>/<turn>/<msg>`), `pirpcAudit`, and `worker_rejoin` (`worker_rejoin.go:11-68`) without changing `Record.Backend = "pi-rpc"` or `<convDir>/pi-sessions` transcript storage.
   - Shard key: `(runtimeBinary, accountSlotDir, bootNonce, slotCredGen)` with 6–8 concurrent sessions per shard and `IdleGrace` recycling.
   - *Rejected:* Daemon-direct Node shard host without `wsholdergo` (`(3968)` option `a`).
2. **Electron binary persistence across non-Desktop daemon restarts + system Node fallback.**
   - Update `agents-plugin-tool/desktop/electron/daemon-launch.cjs:56-71` to pass `WS_DESKTOP_ELECTRON_BINARY=process.execPath` when Desktop launches `ws-mcp`.
   - Persist the validated `WS_DESKTOP_ELECTRON_BINARY` path under `<CacheRoot>` (`wsstate.CacheRoot`, `internal/wsstate/paths.go:103-115`) so subsequent CLI/`dev.py`/plugin-launcher daemon restarts after Desktop closes can still launch `ELECTRON_RUN_AS_NODE=1`.
   - When the persisted Electron binary is missing or unexecutable, fall back to system `node >= 22.19` (checked cleanly via version probe); return an actionable diagnostic if neither runtime is available.
3. **Four non-transparent isolation boundaries enforced in production:**
   - **No global `process.env` sharing:** Pass per-session MCP `{url, token}` programmatically via `pi-mux-host.mjs` `open` payload; scrub `WS_HOSTED_SESSION_*` and `WS_MCP_*` from the shared shard OS env (`wsharnessenv/env.go`, `pirpc_process.go:28-54`).
   - **No `process.chdir()`:** Enforce explicit per-session `cwd` across all sessions and native tools.
   - **Daemon-restart `credGen` guard:** Because `r.credGen` (`internal/wsagent/credential_refresh.go:22-96`) resets to `0` on daemon restart, mark pre-restart and re-authenticated shards `reattach_only` (via daemon boot nonce + `slotCredGen`) so in-flight turns drain cleanly while new spawns/restarts never land on stale-credential shards.
   - **Out-of-shard isolation:** Keep PTY/native OAuth login (`account_pi_login.go`, `account_pi_native_login.go`, `pi_login_bridge.mjs`) and `RunOneShot` / `EphemeralPool` (`pirpc_oneshot.go`, `ephemeral_pool.go`, `pooled_compaction.go`) outside shared shards (executing against the bundled Pi SDK via single-shot / isolated Node process rather than shared shards).
4. **Retire Bun standalone `pi` downloader while keeping T0 route/API & ID compatibility (`(3966)=a`, `(3967)=a`).**
   - Embed/extract the pre-bundled Pi SDK JS+WASM runtime (modeled on `internal/wspiruntime/bridge.go` / `companion_vrm_asset.go`) instead of downloading platform-specific `earendil-works/pi` `v1.5.2` tarballs in `internal/wspiruntime/manager.go` and `manifest.go`.
   - Keep `BackendPiRPC = "pi-rpc"`, `LeadProfilePiRPC = "lead-pi-rpc"`, `slots/pi-rpc/`, `retired_pi_tiers.go`, and `pirpc_slots.go` intact (strict **T0**). Keep `/api/account/pi/runtime/*` endpoints gracefully reporting bundled/runtime readiness (no crash for older/cached dashboard tabs) until Child 3 polishes UI copy.
5. **Compatibility tier: T0 transparent.**
   - `holders-go/shards/` is ignored by older `wsholdergo.Discover` (`discovery.go:232-246`); `<CacheRoot>` Electron path cache file is ignored by older binaries; `Record.Backend = "pi-rpc"`, `slots/pi-rpc/`, `<convDir>/pi-sessions`, `/mcp` hello, and `retired_pi_tiers.go` stay unchanged.

## Constraints

- **Pre-promotion prerequisite:** Before promoting this ticket from `todo/` to `ready/`, add `261214-feat-agy-acp-single-process-multiplexer#phase1` (once merged onto `develop`) to `blocked-by:` and incorporate Child 1's landed `### Result` (exact bundle path, Electron Node version, and any SDK caveats).
- **Required manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
- **CI-parity static guards (`ai-docs/manuals/testing.md`):** Unit tests in `internal/wsagent`, `internal/wspiruntime`, and `internal/wsholdergo` must use Go fake process fixtures (never invoking `node`/`npm`/`esbuild` outside `//go:build browser`), and all waits must follow `wstestutil.Wait*`.
- **Host-neutrality:** Never hardcode machine-specific lock profiles.

## Prior Art

- `agents-plugin-tool/internal/wsagent/pirpc.go`, `pirpc_process.go`, `pirpc_mapper.go`, `pirpc_oneshot.go`, `pirpc_slots.go`, `audit_pirpc.go`, `worker_rejoin.go`, `credential_refresh.go`.
- `agents-plugin-tool/internal/wspiruntime/manager.go`, `manifest.go`, `archive.go`, `bridge.go`, `login_bridge.go`, `pirpc_bridge.mjs`, `pi_login_bridge.mjs`.
- `agents-plugin-tool/internal/wsdashboard/account_pi_routes.go`, `account_pi_login.go`, `account_pi_native_login.go`.
- `agents-plugin-tool/desktop/electron/daemon-launch.cjs:14-111`, `agents-plugin-tool/internal/wsstate/paths.go:103-115`.

## Phases

### Phase 1: Electron/Node Runtime Resolver, `wsholdergo` Pi Framed-Envelope Shard Adapter, `PiRPCBackend` Cutover, and Bun Downloader Retirement

#### Goals
1. **Desktop Electron binary persistence & Node fallback:**
   - Pass `WS_DESKTOP_ELECTRON_BINARY=process.execPath` from `desktop/electron/daemon-launch.cjs` to `ws-mcp`.
   - Persist and validate the Electron path under `<CacheRoot>` in `internal/wspiruntime`, launching with `ELECTRON_RUN_AS_NODE=1` and falling back to system `node >= 22.19`.
2. **Embedded Pi SDK bundle & `wsholdergo` framed-envelope shard adapter:**
   - Package/embed the Child 1 pre-bundled Pi SDK JS+WASM + `pi-mux-host.mjs` runtime into `internal/wspiruntime` (extracting content-hashed files to `<CacheRoot>/runtimes/pi-sdk/`).
   - Implement the Pi framed-envelope adapter on `<CacheRoot>/holders-go/shards/` (framing `vchild` stdin/stdout/stderr/close/exit without Go-side `pi-rpc` JSONL parsing), enforcing 6–8 session cap, `IdleGrace` recycling, and boot-nonce/`reattach_only` `credGen` drain.
3. **`PiRPCBackend` cutover & out-of-shard isolation:**
   - Route non-ephemeral `PiRPCBackend` leads and workers through the Pi shard pool while scrubbing `WS_HOSTED_SESSION_*` / `WS_MCP_*` from shard process env and preserving `pirpcMapper`, `pirpcAudit`, `worker_rejoin`, and `<convDir>/pi-sessions`.
   - Keep `RunOneShot`, `EphemeralPool` (`Reset` / `new_session`), `probePiRPCChoices`, and PTY/native OAuth login outside shared shards (running on the same bundled Pi SDK + Electron/Node runtime).
4. **Bun standalone `pi` downloader retirement:**
   - Retire the `earendil-works/pi` `v1.5.2` tarball download/install pipeline in `internal/wspiruntime` and keep `/api/account/pi/runtime/*` routes returning clean T0-compatible ready/runtime-status payloads.

#### Verification
- Go unit & integration tests (using fake shard/host processes and `wstestutil.Wait*`) covering:
  - Multi-session `vchild` framing, `outputRing` replay across daemon hot reload (`AttachOrphan` + `FromSeq` + `registerPendingMCPRecovery`), single-session close without sibling disruption, capacity cap & idle recycle, and `credGen`/boot-nonce `reattach_only` drain.
  - Electron path persistence in `<CacheRoot>`, stale/missing path fallback to system `node >= 22.19`, and actionable error when neither exists.
  - Out-of-shard `RunOneShot`, `EphemeralPool`, and OAuth login paths + T0 `account-slots.json` / `Record.Backend = "pi-rpc"` / `retired_pi_tiers.go` preservation.
  - `go test -race` across `./internal/wspiruntime/...`, `./internal/wsholdergo/...`, `./internal/holderhub/...`, `./internal/wsagent/...`, and `./internal/wsdashboard/...`, plus `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.

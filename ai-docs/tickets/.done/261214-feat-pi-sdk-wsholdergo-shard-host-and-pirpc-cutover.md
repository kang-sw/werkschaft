---
title: "Pi SDK wsholdergo 가상-stdio 샤드 통합 · pi-rpc 내부 교체 · Bun 다운로더 은퇴"
parent: 261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement
blocked-by:
  - 261214-feat-pi-sdk-bundle-and-electron-run-as-node-poc
  - 261214-feat-agy-acp-single-process-multiplexer
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e7fbc4c2ed2c72c6
sage-review-completeness-reviewed: e7fbc4c2ed2c72c6
completed: 2026-12-17
---

# Pi SDK `wsholdergo` Virtual-Stdio Shard Integration, `pi-rpc` Internal Cutover, and Bun Downloader Retirement

## Background

Both prerequisites have landed in `.done/`:

- **Child 1 (`261214-feat-pi-sdk-bundle-and-electron-run-as-node-poc`, merged `0fee220753d4`, verdict `GO`):** Proved reproducible JS+WASM bundling for `@earendil-works/pi-coding-agent@1.5.2` (`agents-plugin-tool/scripts/pi-sdk-poc/` -> `agents-plugin-tool/dist/pi-sdk-poc/`, 5 files totaling 11,065,529 bytes, no native addons or runtime grammars) and multi-session isolation under **Electron 45.3.2 RunAsNode (embedded Node 24.22.2)** (`150.2 MiB` RSS after S1, `+9.1 MiB` for S2 (157,450,240 and 9,502,720 bytes in Child 1 Result)) and system **Node 25.9.0**.
- **AGY ACP Multiplexer (`261214-feat-agy-acp-single-process-multiplexer`, Phases 1 & 2 landed):** Delivered the protocol-neutral virtual-stdio shard infrastructure across `internal/wsholdergo`, `internal/wsholder`, and `internal/holderhub` (using `<CacheDir>/holders-go/shards/` as the runtime discovery directory; production `CacheDir` is `<dashboardDir>/live` per `agents-plugin-tool/cmd/ws-mcp/dashboard.go#L1029`), covering workers, hosted leads, environment scrubbing, credential-generation fencing, foreign-shard `drainOnly` discovery, and dedicated-process bypasses.

This Child 2 ticket replaces `PiRPCBackend`'s per-session Bun `pi --mode rpc` subprocess internals with a `wsholdergo`-hosted Pi SDK shard pool (`pi-mux-host.mjs`) and retires the per-platform Bun `pi` downloader. The 512 MiB limit in `internal/wspiruntime/archive.go:18` applies to each extracted file. The five-file SDK measurement above comes from Child 1's Result.

Because we control `pi-mux-host.mjs`'s outer NDJSON envelope (`{"vchild":"<id>","stream":"stdout","line":...}`), the `wsholdergo` Pi shard adapter does not parse internal `pi-rpc` JSONL—it relays virtual-child frames directly into `wsholdergo`'s existing `outputRing` and `AttachOrphan`/`FromSeq` transport, giving `pi-rpc` sessions hot-reload turn survival alongside AGY.

## Decisions

1. **`wsholdergo` virtual-stdio shard host sharing the landed shard infrastructure with AGY (`(3968)=b`).**
   - Distinguish the runtime discovery directory `<CacheDir>/holders-go/shards/` (`internal/wsholdergo/discovery.go`) from the Go integration packages under `github.com/kang-sw/devenv/internal/`:
     - `wsholdergo`: implement a new framed-envelope Pi adapter satisfying `ShardStarter` (embedding `Starter.Start(context.Context, SpawnSpec) (Process, error)` plus `SetDrain(func())` and `CloseHost() error`). Host failure must invoke drain **before** publishing virtual exits, with retry-safe cleanup. Virtual `Process` reports the shared host PID while `SignalTree` and `Close` affect only that virtual child. Reuse `NativeStarter()`, `Manager.ShardManager(instance)` (empty instance for discovery-only), and `Service.EnterDrain()`.
     - `wsholder`: use `ShardKey{Harness: BackendPiRPC, Slot, Profile, CredGen}` and `ShardHost{LaunchShard, DrainShards}`. Compute `Profile` by hashing runtime argv/bundle identity, account home, and scrubbed shared environment (following `internal/wsagent/agy_shard.go` as a private reference pattern). Daemon boot identity stays owned by `holderhub`'s shard-instance generation, not an extra `ShardKey` field.
     - `holderhub`: integrate through `Hub.LaunchShard` (bounded admission without retrying ambiguous reservation errors), `Hub.DrainShards` (advancing slot generation watermark across profiles without interrupting active children), and foreign-shard `drainOnly` discovery (`holderhub/events.go`).
     - `cmd/ws-mcp/holder.go`: add explicit shard-adapter selection/dispatch to `case "shard"` (currently hardcoded to `acpshard.New(...)`) so Pi launches the framed-envelope Pi `ShardStarter` adapter while unset/default selection preserves existing `acpshard` behavior unchanged.
     - `wsagent`: integrate `PiRPCBackend` through the common `spec.Holder.shardKey` -> `ShardHost.LaunchShard` path (`internal/wsagent/holder.go`), preserving `outputRing`, `AttachOrphan`, `FromSeq`, `registerPendingMCPRecovery`, `pirpcMapper` (`pi-rpc/<session>/<turn>/<msg>`), `pirpcAudit`, `worker_rejoin`, `Record.Backend = "pi-rpc"`, and `<convDir>/pi-sessions`.
   - Enforce bounded framing/backpressure and sibling-safe failure handling using the existing `wsholdergo` defaults (**8 concurrent / 64 lifetime reservations**, `internal/wsholdergo/types.go`, unless Pi load measurements justify an override) and `IdleGrace` recycling.
   - *Rejected:* Daemon-direct Node shard host without `wsholdergo` (`(3968)` option `a`).

2. **Electron binary persistence across non-Desktop daemon restarts + system Node fallback.**
   - Update `agents-plugin-tool/desktop/electron/daemon-launch.cjs` to pass `WS_DESKTOP_ELECTRON_BINARY=process.execPath` when Desktop launches `ws-mcp`.
   - Persist the validated `WS_DESKTOP_ELECTRON_BINARY` path under `<CacheRoot>` (`wsstate.CacheRoot`, `internal/wsstate/paths.go`) so subsequent CLI/`dev.py`/plugin-launcher daemon restarts after Desktop closes still launch `ELECTRON_RUN_AS_NODE=1`.
   - When the persisted Electron binary is missing or unexecutable, fall back to system `node >= 22.19` (verified via version probe); return an actionable diagnostic if neither runtime is available. Note that Child 1 tested **Electron 45.3.2 RunAsNode (embedded Node 24.22.2)** and system **Node 25.9.0** while targeting `node22.19` in esbuild; keep `node >= 22.19` as the supported floor while distinguishing tested versions from the minimum floor.

3. **Production isolation boundaries and Child 1 hardening findings:**
   - **Private MCP delivery (`(4431)=a`).** This supersedes 261128-feat-ws-pi-rpc-managed-runtime-and-backend (Decisions, line 64) for credential delivery. Both shared and dedicated authenticated SDK sessions receive per-session MCP `{url, token}` only through a private `open` frame. Keep credentials out of argv and OS environments. Disk storage is restricted to (4433). Live turns must never set `PI_OFFLINE=1`. Scrub inherited session identities including bare `WS_HOSTED_SESSION`, `WS_HOSTED_SESSION_*` and `WS_MCP_*` from the shared host and tool subprocesses (`wsharnessenv/env.go`, `pirpc_process.go`).
     - Rejected (b). Retaining environment delivery for dedicated leads would let tool subprocesses inherit credentials and require a second delivery path.
   - **Authenticated rejoin (`(4433)=a`).** Only the existing private daemon-owned conversation recovery record may persist `mcp_token_secret` and its route (`internal/wsagent/record.go:295-306,525-536`). Retain the current holder binding and revocation for both shared and dedicated sessions. This exception preserves authenticated hot reload and T0. Delivery to the SDK remains exclusively through (4431).
     - Rejected (b). Removing this record would break `registerPendingMCPRecovery` (`runner_startup.go:350`, `mcp_session.go:475-535`) and authenticated lead and worker rejoin (`runner_lead_start.go:291-300`, `worker_rejoin.go:39-70`). Replacing legacy recovery would violate (4948).
   - **Custom lead environments (4430).** Only the standard `WS_HOSTED_SESSION`, `WS_HOSTED_SESSION_KEY` and `WS_HOSTED_SESSION_ROW` keys from `runner_lead_start.go:208-212` may accompany a shared lead. For any other `Lead.Env` override, use a dedicated holder-backed bundled SDK process to preserve per-lead values without exposing them to siblings, following `agy_shard.go:44-74` and `56dc89531f`. Apply (4431) even when a custom override supplies a reserved credential key. Reattach existing holders in place.
     - Rejected: Sharing custom overrides through the host environment risks cross-session leakage. Dropping them would change `pirpcEnv` behavior.
   - **No `process.chdir()`:** Enforce explicit per-session `cwd` across all sessions and native tools.
   - **Scoped MCP initialize identity & `mcp.json` precedence:** Wrap the scoped SDK transport so MCP initialize preserves `clientInfo.name = "ws-pi-rpc-bridge"` (Pi 1.5.2 ignores registration `clientInfo` and initializes as `"pi"`), and prevent discovered `mcp.json` entries from overriding the per-session authenticated `ws` registration.
   - **Preserve production Pi discovery/trust semantics:** Do **not** copy Child 1 PoC's benchmark-fixture disables (extensions, skills, context files, and config discovery disabled in `scripts/pi-sdk-poc/pi-mux-host.mjs`) wholesale into production; preserve existing production `pi-rpc` discovery semantics: `pirpcArgs` already passes `-ne`, `-ns`, `-np`, `--no-themes`, `-na`, and `-nc`, with explicit MCP/bridge extensions for non-ephemeral sessions (`agents-plugin-tool/internal/wsagent/pirpc_process.go#L69-L74`).
   - **Provider response header guard:** Guard malformed header records around `new Headers(event.headers)` while preserving mapper-compatible 429/529 warnings and `Retry-After` propagation, with provider-specific test coverage beyond `pi-messages` (some adapters throw before `after_provider_response`).
   - **Daemon-restart & `credGen` fencing:** Reuse `holderhub`'s existing generation fencing and foreign-shard `drainOnly` discovery (`holderhub/events.go`, `wsagent/credential_refresh.go`) rather than inventing a parallel persistent `reattach_only` field.
   - **Out-of-shard isolation & login bridge fix:** Keep PTY/native OAuth login (`account_pi_login.go`, `account_pi_native_login.go`, `pi_login_bridge.mjs`), `RunOneShot`, `EphemeralPool` (`Reset` / `new_session`), and `probePiRPCChoices` outside shared shards (executing against the bundled Pi SDK via isolated Node/Electron process). Fix `agents-plugin-tool/internal/wspiruntime/pi_login_bridge.mjs` to `await rt.listCredentials()` before mapping, preserving interactive PTY cancellation and the slot-derived OpenAI device ID.

4. **Bundle specification & Bun standalone `pi` downloader retirement (`(3966)=a`, `(3967)=a`, `(4092)`).**
   - Pin `@earendil-works/pi-coding-agent@1.5.2` (esbuild build-time only; no native addons or runtime grammars). Build source `agents-plugin-tool/scripts/pi-sdk-poc/` emits `agents-plugin-tool/dist/pi-sdk-poc/` with 5 files (Child 1 baseline: `pi-mux-host.mjs` 8,054,605 B, QuickJS WASM 637,405 B, Photon WASM 1,881,634 B, `package.json`, `NOTICES.txt`; total 11,065,529 B).
   - Fix `agents-plugin-tool/scripts/pi-sdk-poc/build.mjs` to clean `dist/pi-sdk-poc/` before writing regenerated files so stale artifacts cannot survive, and re-audit hashes and notices after production host-source changes.
   - Embed/extract the pre-bundled Pi SDK JS+WASM runtime into `internal/wspiruntime` (content-hashed under `<CacheRoot>/runtimes/pi-sdk/`, modeled on `bridge.go` / `companion_vrm_asset.go`) and retire the `earendil-works/pi` `v1.5.2` archive download/install pipeline (tar.gz on Unix, ZIP on Windows; `agents-plugin-tool/internal/wspiruntime/manifest.go#L78-L94`) in `manager.go`, `manifest.go` and `archive.go`.
   - Keep `BackendPiRPC = "pi-rpc"`, `LeadProfilePiRPC = "lead-pi-rpc"`, `slots/pi-rpc/`, `retired_pi_tiers.go`, and `pirpc_slots.go` intact (strict **T0**). Child 3 owns UI wording only.
   - **Automatic availability (`(4432)=b`).** This supersedes 261128-feat-ws-pi-rpc-managed-runtime-and-backend (Decisions, line 40) for install-based enablement. Pi is enabled whenever the bundled SDK and a validated Electron or Node host are usable, including first use and after restart. Both legacy POST endpoints, `/api/account/pi/runtime/install` and `/api/account/pi/runtime/uninstall`, return T0-compatible readiness payloads without mutating availability. Keep existing route protections. Use the same readiness for account status, backend availability, model choices, login and new launches. Report an actionable unavailable state if either required component is unusable.
     - Rejected (a). Explicit installation and uninstall-to-disable would retain an extra enablement step after bundling.

5. **Compatibility tier: T0 transparent (directional scenarios).**
   - **New writer -> Old reader:** `<CacheDir>/holders-go/shards/` is skipped by pre-shard core discovery (`internal/wsholdergo/discovery.go:267`). AGY shard-aware daemons already scan that directory and drain foreign instances (`internal/holderhub/events.go:62,111-120,198-199`); `<CacheRoot>` Electron path cache file is ignored by older binaries; `Record.Backend = "pi-rpc"`, `slots/pi-rpc/`, `<convDir>/pi-sessions`, `/mcp` hello, and `retired_pi_tiers.go` stay unchanged. Default adapter selection in `cmd/ws-mcp/holder.go` stays `acpshard` when unset.
   - **Downgrade limitation (carried from AGY multiplexer Edition):** Pre-shard daemons cannot rejoin or stop `gs-` virtual shard children spawned by a newer daemon, and active orphan shard children may outlast `IdleGrace` indefinitely until they exit naturally. Preserve this disclosure in verification and release notes; if adapter selection requires any cross-version wire break, stop and escalate before violating T0.

6. **Mandatory SDK replacement and legacy session isolation (`(4948)=a`).**
   - Pi exercises the shared `wsholdergo` shard infrastructure on every eligible fresh launch. There is no Pi multiplexer opt-in and no Bun fallback. The isolated SDK cases in Decision 3 remain dedicated.
   - Limit daemon shard routing to the existing `spec.Holder.shardKey` branch (`internal/wsagent/holder.go:244-275`). Keep unset adapter selection in `cmd/ws-mcp/holder.go` on `acpshard`. Preserve the legacy 1:1 AGY and Codex execution paths untouched through launch, hot reload and drain.
   - **Independent shard discovery and drain (4434).** Schedule shard discovery and drain independently of the legacy startup barrier. `holderhub/events.go:46-63` currently scans shards synchronously and `wsagent/runner_startup.go:410-428` waits for that scan before reattachment. The controlled stall required by (4948) rules out that dependency. Preserve incomplete-census protection for pending shard children until their own discovery resolves.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Credential handling (4431, 4433).** Forbid additional copies of MCP credentials on disk or in transit artifacts, including launch and spawn metadata, temporary configuration, logs, audit output and replay payloads. Preserve only the existing private daemon recovery record.
- **Legacy isolation (`(4948)=a`).** Leave 1:1 AGY (`agy.acp_multiplexer=false`) and 1:1 Codex (`codex.go`) launch, reload and drain execution paths untouched. Keep changes to holder behavior within the Pi adapter and shard infrastructure. Use only the existing `spec.Holder.shardKey` branch for daemon shard routing and retain the unset `acpshard` default in `case "shard"`. No Pi opt-in, Bun fallback or legacy-path workaround for slow shard discovery.
- **CI-parity static guards (`ai-docs/manuals/testing.md`):** Unit tests in `internal/wsagent`, `internal/wspiruntime`, `internal/wsholdergo`, `internal/holderhub`, and `cmd/ws-mcp` must use Go fake process fixtures (never invoking `node`/`npm`/`esbuild` outside `//go:build browser`), and all waits must follow `wstestutil.Wait*` (`rule.unified-test-wait-criteria`).
- **Host-neutrality:** Never hardcode machine-specific lock profiles.
- **Unverified external boundaries from Child 1:** Child 1 ran on macOS arm64 only; Linux, Windows, signed Desktop packaging, live provider subscriptions/entitlements (terms compliance is outside code scope), and token refresh remain outside Child 1's proof and must not be claimed as verified unless explicitly exercised.

## Prior Art

- `agents-plugin-tool/internal/wsholdergo/types.go`, `process.go`, `ensure.go`, `shard.go`, `discovery.go`.
- `agents-plugin-tool/internal/wsholder/shard.go`, `agents-plugin-tool/internal/holderhub/shards.go`, `events.go`.
- `agents-plugin-tool/internal/acpshard/host.go`, `process.go`, `agents-plugin-tool/cmd/ws-mcp/holder.go`.
- `agents-plugin-tool/internal/wsagent/agy.go`, `agy_shard.go`, `holder.go`, `pirpc.go`, `pirpc_process.go`, `pirpc_mapper.go`, `pirpc_oneshot.go`, `pirpc_slots.go`, `audit_pirpc.go`, `worker_rejoin.go`, `credential_refresh.go`.
- `agents-plugin-tool/internal/wspiruntime/manager.go`, `manifest.go`, `archive.go`, `bridge.go`, `login_bridge.go`, `pirpc_bridge.mjs`, `pi_login_bridge.mjs`.
- `agents-plugin-tool/scripts/pi-sdk-poc/build.mjs`, `pi-mux-host.mjs`, `agents-plugin-tool/dist/pi-sdk-poc/`.
- `agents-plugin-tool/internal/wsdashboard/account_pi_routes.go`, `account_pi_login.go`, `account_pi_native_login.go`.
- `agents-plugin-tool/desktop/electron/daemon-launch.cjs`, `agents-plugin-tool/internal/wsstate/paths.go`.

## Prior Decisions

- 261214-feat-agy-acp-single-process-multiplexer (2026-12-15, commit): "acpshard.New uses filepath.Join(o.cacheDir, "holders-go", "shards") as permanent neutral cwd" — bearing: constrains
- 261214-feat-pi-sdk-bundle-and-electron-run-as-node-poc (2026-12-14, commit): "Pi 1.5.2 hardcodes pi at MCP initialize despite clientInfo. Adapt only that transport message and override discovery because mcp.json otherwise takes precedence over the inline ws server." — bearing: supports
- 111ab9282c (2026-11-29, commit): "Registered pi-rpc as a brand-new T0 transparent ProcessExternal backend" — bearing: constrains
- 56dc89531f (2026-12-15, commit): "custom overrides, wrong-case hosted keys, and FrameTrace bypass to 1:1 --process-per-session" — bearing: supports the environment boundary in (4430)
- 261128-feat-ws-pi-rpc-managed-runtime-and-backend (2026-11-29, Decisions): "never pass tokens in argv or on disk, and never set PI_OFFLINE=1 on live turns" — bearing: constrains. (4431) supersedes the old environment delivery rule. (4433) limits the disk exception to the existing private daemon recovery record. (4432) supersedes the installation requirement in the same ticket.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wspiruntime, wsagent, holderhub, wsdashboard/account_pi_routes.go, cmd/ws-mcp/holder.go and desktop/electron/daemon-launch.cjs |
| scope.surface | cross-module | ShardStarter, ShardHost and Hub.LaunchShard integration |
| scope.new_public_symbol | unknown | Phase 1 specifies a new adapter but does not name its exported constructor |
| scope.new_type_contract | yes | Pi virtual-child envelope and explicit shard-adapter dispatch |
| scope.test_surface | existing | internal/wsholdergo/shard_test.go and cmd/ws-mcp/holder_shard_test.go |
| complexity.reuse_points | confirmed | ShardStarter at agents-plugin-tool/internal/wsholdergo/types.go#L198-L206; ShardHost at agents-plugin-tool/internal/wsholder/shard.go#L11-L17 |
| complexity.side_effect_risk | high | Shared host failure affects sibling sessions and runtime resolution spans daemon restarts |
| risk.correctness | high | Framing, generation fencing and replay must preserve active turns |
| risk.fit | moderate | New Pi adapter must fit existing protocol-neutral holder interfaces |
| risk.test | high | Mixed live AGY/Codex/Pi reload under shard faults is required. Child 1 exercised macOS arm64 only |
| risk.security_or_contract | high | Shared process must isolate per-session MCP credentials, cwd and account homes while preserving T0 |

## Phases

### Phase 1: Electron/Node Runtime Resolver, `wsholdergo` Pi Framed-Envelope Shard Adapter, `PiRPCBackend` Cutover, and Bun Downloader Retirement

#### Goals
1. **Desktop Electron binary persistence & Node fallback:**
   - Pass `WS_DESKTOP_ELECTRON_BINARY=process.execPath` from `desktop/electron/daemon-launch.cjs` to `ws-mcp`.
   - Persist and validate the Electron path under `<CacheRoot>` in `internal/wspiruntime`, launching with `ELECTRON_RUN_AS_NODE=1` and falling back to system `node >= 22.19` with an actionable error when neither exists.
2. **Embedded Pi SDK bundle & `wsholdergo` framed-envelope shard adapter:**
   - Clean `dist/pi-sdk-poc/` before regeneration in `agents-plugin-tool/scripts/pi-sdk-poc/build.mjs`, harden `pi-mux-host.mjs` for production (scoped initialize transport wrapper preserving `ws-pi-rpc-bridge`, `mcp.json` non-override of per-session `ws`, malformed `event.headers` guard on 429/529, and preserved production extension/skill/context/config discovery), and re-audit hashes and `NOTICES.txt`.
   - Embed/extract the 5-file Pi SDK JS+WASM bundle into `internal/wspiruntime` (`<CacheRoot>/runtimes/pi-sdk/`).
   - Implement the Pi framed-envelope `wsholdergo.ShardStarter` adapter (framing `vchild` stdin/stdout/stderr/close/exit without Go-side `pi-rpc` JSONL parsing, invoking drain before publishing virtual exits on host failure, bounded framing/backpressure, sibling-safe single-child signal/close, default 8 concurrent / 64 lifetime reservations, `IdleGrace` recycling) and wire explicit adapter dispatch in `cmd/ws-mcp/holder.go` (defaulting to `acpshard`).
3. **`PiRPCBackend` cutover & out-of-shard isolation:**
   - Decouple shard discovery and drain from legacy startup within the shard infrastructure (4434). Keep pending Pi holders eligible for reattachment while their census is incomplete.
   - Route fresh non-ephemeral `PiRPCBackend` workers and standard hosted leads through `wsagent/holder.go` (`wsholder.ShardKey` + `Hub.LaunchShard`/`Hub.DrainShards` + foreign-shard `drainOnly` discovery), scrubbing `WS_HOSTED_SESSION_*` / `WS_MCP_*` from shard process env and preserving `pirpcMapper`, `pirpcAudit`, `worker_rejoin`, and `<convDir>/pi-sessions`.
   - Preserve `pirpcArgs` launch semantics, including model, effort, composed prompts, session file/ID resume, read-only tool restrictions and exec/FS cutovers. Replace the PoC's fixed model, tool list and `PI_OFFLINE=1` fixture settings. Implement the existing inner RPC surface on the SDK side. The PoC handles only `prompt`, `abort` and `new_session`, while `pirpcProcess.open` requires `get_state` before the first turn (`pirpc_process.go:333-346`).
   - Replace the environment reads in `pirpc_bridge.mjs` and the credential injection in `pirpcEnv` with private per-session `open` delivery under (4431). Preserve the scoped MCP identity and provider warning handling on both shared and dedicated paths. Keep private control data out of the output ring and audit stream. Rejoin via the unchanged holder-bound recovery record under (4433).
   - Apply (4430) to custom lead environments and keep existing holder reattach independent of fresh admission. Pi admission and credential generation must work with AGY multiplexing off (`agy_watchdog.go:178` sets the AGY flag and `runner_create.go:817-819` gates generation resampling on it today).
   - Keep `RunOneShot`, `EphemeralPool` (`Reset` / `new_session`), `probePiRPCChoices`, and PTY/native OAuth login outside shared shards (running on the bundled Pi SDK + Electron/Node runtime), and fix `internal/wspiruntime/pi_login_bridge.mjs` to `await rt.listCredentials()` before mapping.
4. **Bun standalone `pi` downloader retirement:**
   - Retire the `earendil-works/pi` `v1.5.2` archive download/install pipeline (tar.gz on Unix, ZIP on Windows; `agents-plugin-tool/internal/wspiruntime/manifest.go#L78-L94`) in `internal/wspiruntime` without retaining a Bun fallback or adding an opt-in. Remove download, install-progress and uninstall-to-disable behavior. Serve (4432) readiness through the shared runtime manager and both legacy POSTs, including fresh caches. Ensure `supportBackendAvailability` and `Choices` cannot mistake a host executable alone or a stale choice cache for SDK readiness (`internal/wsagent/support.go:402-445`, `pirpc.go:319-344`).

#### Verification
- **Mandatory mixed-harness reload acceptance (`(4948)=a`).** Run live 1:1 AGY (`agy.acp_multiplexer=false`) and Codex sessions alongside Pi shards. Compare with a legacy-only reload baseline. Hot-reload the daemon separately during a Pi shard crash, a hang or slow shard discovery, malformed Pi frames and a clean Pi drain. In each case both legacy sessions must reattach without delay or breakage, retain their original holders and finish an active turn and a subsequent exchange. Record reattach timings and outcomes for each harness. Use a controlled stall to prove legacy progress does not wait for Pi recovery, discovery timeout or drain. While discovery is stalled, verify pending shard children are never declared gone based on an incomplete census. After release, verify the surviving children reattach. A fake-only run cannot satisfy this live gate.
- Inspect the diff for zero changes to legacy 1:1 launch, reload and drain paths. Verify unset shard dispatch still selects ACP and valid Pi launches require neither a Pi flag nor Bun. When the SDK or host is unavailable, even an existing Bun install must not enable Pi.
- Check launch and RPC parity against `pirpc_process.go:69-113,333-525` and `pirpc_mapper.go`. Cover startup, prompt and follow-up, steer and queue clearing, abort/reset, compaction, messages and usage, model and thinking choices/updates, extension UI responses, permission-specific tool lists and cold resume.
- Go unit & integration tests (using Go fake shard/host processes and `wstestutil.Wait*`) covering:
  - Replace the environment assertions in `internal/wsagent/pirpc_test.go:355-395`. Verify distinct private MCP frames and the authenticated `ws-pi-rpc-bridge` identity on shared and dedicated launches. Check argv, process and tool environments, spawn metadata, temporary files, logs, audit output and replay for credential leakage. Verify live `PI_OFFLINE` stays unset.
  - For shared leads and workers and dedicated custom leads, verify that only the existing private daemon recovery record persists MCP credentials. Hot-reload mid-turn, check authenticated MCP calls after rejoin, reject mismatched holder bindings and verify revoked tokens cease working.
  - Replace the install-gate assertions in `internal/wsagent/pirpc_test.go:250-275` and `internal/wspiruntime/manager_test.go:831-846`. Test fresh and restarted daemons with usable and unusable SDK/host combinations. Before and after both legacy POSTs assert unchanged readiness, corresponding availability, choices, login and start behavior, and zero downloader requests.
  - Multi-session `vchild` framing, `outputRing` replay across daemon hot reload (`AttachOrphan` + `FromSeq` + `registerPendingMCPRecovery`), single-session signal/close without sibling disruption, host-failure drain-before-exit ordering, capacity cap (`8/64`) & `IdleGrace` recycle, `Hub.DrainShards` / foreign-shard `drainOnly` fencing with AGY multiplexing off, and `cmd/ws-mcp/holder.go` ACP vs Pi adapter dispatch.
  - Two standard leads share a host without inherited hosted identities. Leads with conflicting custom environment values get dedicated SDK processes, each retaining only its own overrides. Verify isolation through a tool subprocess and verify reattach preserves each original holder.
  - Standalone **held-Pi-lead hot-restart test** verifying turn survival across daemon restart (closing the coverage gap noted in AGY's Result).
  - Electron path persistence in `<CacheRoot>`, stale/missing path fallback to system `node >= 22.19`, and actionable error when neither exists.
  - Out-of-shard `RunOneShot`, `EphemeralPool`, and OAuth login paths (`await rt.listCredentials()`, PTY cancellation, OpenAI device ID), malformed provider-header 429/529 warning handling across provider paths, and T0 `account-slots.json` / `Record.Backend = "pi-rpc"` / `retired_pi_tiers.go` preservation.
- `go test -race` across `./internal/wspiruntime/...`, `./internal/wsholdergo/...`, `./internal/holderhub/...`, `./internal/wsagent/...`, `./internal/wsdashboard/...`, and `./cmd/ws-mcp/...`, plus `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Independent `code-review-lite` and `code-review-performance`.

### Result (867ab99f0b) - 2026-12-17

The first review candidate was `867ab99f0b`. The final code head is
`a007c2b7ed10157df461d7f240705c1c283a42f7` on net base
`2dbe57d48d58b158bd66e31dba2a00bb4a75ac77`. Forward merge `c315293d02`
integrated the Codex app-server multiplexer. Both
`codex.app_server_multiplexer` and `agy.acp_multiplexer` still default to
`false`. Neither was enabled during acceptance.

Eligible Pi leads and workers now share a framed SDK host. Custom lead
environments, login, one-shot, ephemeral and probe processes stay isolated.
The embedded SDK replaces the Bun downloader. Desktop persists a validated
Electron path and the resolver can fall back to Node 22.19 or newer. Both
legacy install endpoints report readiness. Private open frames carry MCP
credentials. A failed handshake revokes access and preserves the exact holder
until disposal is confirmed. Lead and worker tests showed a sibling finishing
during cleanup and exactly one resume after release.

**Owner decisions**

- `(5334)=a` accepts authenticated Go stand-in recovery tests, five isolated
  Codex/Pi loopback scenarios and the opt-in AGY harness for develop. Live
  AGY validation remains scheduled for post-merge Canary.
- `(5410)=a` accepts the manual downgrade risk in
  `ai-docs/manuals/release-compatibility.md:167`, Row 61. Forward compatibility
  remains T0. Pre-shard binaries cannot rejoin or stop virtual children,
  which can outlive idle grace indefinitely. A manual mid-turn downgrade on
  a fresh SDK-only cache to an older shard-aware binary without legacy Pi
  can fail worker rejoin and permanently lose the capability and MCP bearer.
  Reopening the new binary cannot restore that token. Disclose both cases in
  the release notes.

**Verification**

Split Go 1.23.12 race runs on macOS arm64 counted tests and subtests.
Fractions exclude skips. Unchanged packages retain their earlier results.

| Scope | Passed / executed | Skipped |
|---|---:|---:|
| `pishard` | 14/14 | 0 |
| `wspiruntime` | 39/39 | 0 |
| `holderhub` | 184/184 | 0 |
| `wsholdergo` | 337/337 | 0 |
| `wsdashboard` Pi selector | 75/75 | 0 |
| `cmd/ws-mcp` targeted | 47/47 | 0 |
| `cmd/ws-mcp` full | 1597/1598 | 11 |
| `wsagent` full at final code head | 6638/6638 | 6 |

The full CLI run failed only in the unrelated
`TestHostedRemoteLockedWakeLifecycle` fixture, fixed separately in
`20997ba266`. An earlier full dashboard run encountered the unrelated
`TestInsightsPageTouchesNoFiles` global I/O counter flake. The Pi selector
passed. No data races were reported. The final agent suite emitted 33 expected
compaction diagnostics and no other warnings. The other listed runs emitted
zero warnings. Build, vet, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`
and `TestJSTestwaitRatchet` passed. All five embedded SDK files matched the
build. Node 25.9.0 and Electron 45.3.2 RunAsNode (Node 24.22.2) passed the
SDK checks.

The final isolated `-race -tags browser,timing` run passed `TestPiMixedReload`
5/5 and the Desktop legacy publication probe (7/7 including the parent, zero
skips or warnings). Times below are milliseconds from reload to reattach,
first turn and second turn. Surviving processes kept their holders and PIDs.

| Scenario | Codex | Pi |
|---|---|---|
| Legacy baseline | 95.86 / 113.05 / 134.86 | Absent |
| Crash | 100.20 / 122.22 / 143.66 | Holder retired |
| Discovery stalled until 157.38 ms | 115.96 / 135.60 / 157.34 | 168.41 / 180.17 / 202.24 |
| Malformed frame | 112.14 / 135.26 / 156.25 | Holder retired |
| Drain | 121.32 / 131.95 / 153.40 | 122.39 / 165.12 / 189.11 |

**Review and follow-ups**

The lead's independent `full` correctness, fit, test and performance review
cleared `2dbe57d48d58..a007c2b7ed` with zero Critical or Important findings
(`review-paths/8faaaeaa-01-findings.md`). The final suite results above
arrived after review. Deferred Minor items cover failed switch rollback
(`PI-SWITCH-01`), shared environment validation (`PI-FIT-02`), logout
cancellation, probe invalidation, compaction disposal and adapter help
(`PI-TEST-01..04`), and census scans and archive retry cost
(`PI-PERF-02..03`).


## Resolution (2026-12-17)

The bundled Pi SDK and framed shard host replace the Bun downloader. Full review cleared a007c2b7ed. Live AGY Canary validation and the Row 61 release-note disclosure remain follow-ups.

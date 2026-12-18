---
title: "Pi SDK 멀티플렉서 번들 도입 및 pi-rpc 대체 에픽"
sage-review-design: required
related:
  261204-research-werk-cost-efficient-multitier-memory-architecture: separate Werk high-frequency compaction research track; non-scope for this epic
completed: 2026-12-18
---

# Pi SDK Multiplexer Bundle Adoption and `pi-rpc` Replacement Epic

## Scope

Replace Werkschaft's Bun-compiled standalone `pi` binary (`earendil-works/pi` `v1.5.2`, ~512 MiB download archive per platform) and 1:1 `pi --mode rpc` subprocess architecture with a platform-neutral pre-bundled Pi SDK (`@earendil-works/pi-coding-agent@1.5.2`, replacing deprecated `@mariozechner/pi-coding-agent`) JavaScript + WASM runtime hosted on Werkschaft Desktop's signed Electron (`ELECTRON_RUN_AS_NODE=1`) or system `node >= 22.19`, sharing `wsholdergo`'s `<CacheRoot>/holders-go/shards/` virtual-stdio shard infrastructure with AGY for hot-reload turn survival.

This epic covers the non-Big-3 provider harness track (all OAuth and API providers outside Claude, Codex, and AGY) across three sequential child slices:
1. Standalone SDK bundling + `ELECTRON_RUN_AS_NODE` / Node multi-session isolation proof-of-concept (Child 1, gating Child 2).
2. Internal `pi-rpc` runtime cutover to a `wsholdergo` virtual-stdio shard host (`pi-mux-host.mjs`), `<CacheRoot>` Electron binary path persistence with system `node >= 22.19` fallback, and Bun `pi` downloader retirement (Child 2).
3. Mild user-facing UI and i18n wording cleanup for any remaining `pi-rpc` or Managed-Pi Bun-downloader copy while permanently preserving internal canonical ID `"pi-rpc"` (Child 3).

## Non-Scope

- **Werk high-frequency compaction & multi-tier memory experiments:** tracked separately under `261204-research-werk-cost-efficient-multitier-memory-architecture`.
- **Hard renaming internal canonical ID `"pi-rpc"` to `"pi"` or removing `retired_pi_tiers.go`:** explicitly excluded (`(3966)=a`, `(3967)=a`) because `BackendPi = "pi"` currently redirects to `"werk"` in `agents-plugin-tool/internal/wsagent/retired_pi_tiers.go:13-89`, and `"pi-rpc"` is persisted across `config.json`, `slots/pi-rpc/`, SQLite (`wsmeta`), and `wsholder` — a hard rename would force an avoidable T3 minor-version lock-out.
- **AGY ACP single-process multiplexing:** tracked independently (`(3965)=a`), though Child 2 reuses the protocol-neutral `<CacheRoot>/holders-go/shards/` virtual-stdio shard plumbing introduced by the AGY track.
- **Putting PTY OAuth login or `RunOneShot` / `EphemeralPool` inside shared shards:** kept isolated outside shard hosts for crash and process-exit safety.

## Child Tickets

- `261214-feat-pi-sdk-bundle-and-electron-run-as-node-poc` — Child 1 (Gate; independent of AGY): Pre-bundle `@earendil-works/pi-coding-agent@1.5.2` JS+WASM runtime and run a standalone `ELECTRON_RUN_AS_NODE=1` (and system `node >= 22.19`) proof-of-concept verifying multi-session concurrency, per-session explicit `cwd` (no `process.chdir()`), per-session programmatic MCP `{url, token}` (no global `process.env.WS_MCP_SESSION_*`), and OAuth/provider execution without `wsholdergo`.
- `261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover` — Child 2 (`blocked-by: 261214-feat-pi-sdk-bundle-and-electron-run-as-node-poc`, plus AGY's `<CacheRoot>/holders-go/shards/` virtual-stdio plumbing before `ready/` promotion): Build `pi-mux-host.mjs` with lightweight outer framing (`{"vchild":"<id>","stream":"stdout","line":...}`) plugged into `wsholdergo`'s `holders-go/shards/` virtual-stdio adapter seam, cut over `PiRPCBackend` internals, persist `WS_DESKTOP_ELECTRON_BINARY` in `<CacheRoot>` with system `node >= 22.19` fallback, scrub `WS_HOSTED_SESSION_*`/`WS_MCP_*` from shared shard env, guard `credGen` across daemon restarts via boot nonce/`reattach_only`, keep OAuth login & `RunOneShot`/`EphemeralPool` outside shards, and retire the Bun standalone `pi` downloader.
- `261214-chore-pi-sdk-ui-label-and-runtime-copy-cleanup` — Child 3 (`blocked-by: 261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover`): Mild UI and i18n copy cleanup of any remaining `pi-rpc` or retired Bun-downloader ("Managed Pi" download/install) user-facing strings while leaving canonical internal ID `"pi-rpc"` and `retired_pi_tiers.go` untouched.

## Cross-Child Decisions

1. **Independent track from AGY ACP (`(3965)=a`), shared `holders-go/shards/` plumbing (`(3968)=b`).**
   - Child 1 runs completely standalone (no `wsholdergo` dependency) to retire Pi SDK bundling and Node/Electron isolation risks first.
   - Child 2 integrates `pi-mux-host.mjs` into the same `<CacheRoot>/holders-go/shards/` virtual-stdio shard infrastructure introduced by the AGY track so `outputRing`, `AttachOrphan`, `FromSeq`, `registerPendingMCPRecovery`, and `worker_rejoin` preserve in-flight Pi turns across daemon hot reloads with zero `pi-rpc` JSONL parsing inside Go.
   - *Rejected:* Daemon-direct shard host without `wsholdergo` (`(3968)` option `a`) — rejected because owning `pi-mux-host.mjs` outer framing makes `wsholdergo` virtual-stdio cleaner than AGY's ACP parser while delivering hot-reload turn survival and shared shard maintenance.
2. **Three-slice epic with Child 1 gate (`(3966)=a`) and permanent internal `"pi-rpc"` T0 retention (`(3967)=a`).**
   - Keep `BackendPiRPC = "pi-rpc"`, `LeadProfilePiRPC = "lead-pi-rpc"`, `slots/pi-rpc/`, `wsmeta`/`wslive`/`wsaudit` `"pi-rpc"` keys, and `retired_pi_tiers.go` permanently unchanged (strict **T0** across all three children; zero T3 minor-version lock-out).
   - *Rejected:* Hard renaming `"pi-rpc"` -> `"pi"` in Child 3 (`(3967)` option `b`) — rejected to avoid an unnecessary T3 compatibility boundary and `retired_pi_tiers.go` migration.
3. **Four non-transparent isolation invariants for shared Node shard hosts:**
   - **No global `process.env` sharing:** Inject per-session `{url, token}` programmatically into the Pi SDK MCP hook instead of reading `process.env.WS_MCP_SESSION_*`, and scrub `WS_HOSTED_SESSION_*` and `WS_MCP_*` from the shared shard process env so bash child processes cannot misattribute sessions.
   - **No global `process.chdir()`:** Multiple worktree sessions share one Node process; every session, resource loader, and native FS/bash tool must accept an explicit per-session `cwd` (verified as a mandatory pass gate in Child 1).
   - **Daemon-restart `credGen` protection:** Because `r.credGen` (`internal/wsagent/credential_refresh.go:22-96`) is RAM-only and resets to `0` on daemon restart, surviving shards must carry a boot nonce or `reattach_only` mark so re-authenticated slots never route new sessions to stale-credential shards.
   - **Out-of-shard isolation:** PTY OAuth login (`pi_login_bridge.mjs` / `pi-login` PTY holder) and `RunOneShot` / `EphemeralPool` stay outside shared shards; shared shards cap concurrency (6–8 sessions/shard) and idle-recycle (`IdleGrace`).
4. **Electron binary persistence across non-Desktop restarts:**
   - `desktop/electron/daemon-launch.cjs` passes `WS_DESKTOP_ELECTRON_BINARY=process.execPath` when launching the daemon, and the daemon persists the validated path under `<CacheRoot>` so CLI/`dev.py`/plugin-launcher restarts after Desktop exits can still invoke Electron in `ELECTRON_RUN_AS_NODE=1` mode, falling back to system `node >= 22.19` when absent.
5. **Compatibility tier across all children: T0 transparent** (citing `agents-plugin-tool/internal/wsagent/pirpc.go:27-32`, `profile.go:40,254`, `retired_pi_tiers.go:13-89`, `internal/wscred/account_slots.go:138,155-157`, `internal/wsholdergo/discovery.go:232-246`, `internal/wsstate/paths.go:103-115`).
6. **CI-parity & static-guard invariant (`ai-docs/manuals/testing.md`):** Normal Go unit tests (outside `//go:build browser`) must never invoke `node`/`npm`/`esbuild` or require `node_modules`; pre-bundled Pi SDK artifacts must be built by an explicit build/packaging step and unit-tested with Go test fakes.

## Completion Criteria

- **Done:** All three child tickets (`261214-feat-pi-sdk-bundle-and-electron-run-as-node-poc`, `261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover`, and `261214-chore-pi-sdk-ui-label-and-runtime-copy-cleanup`) land in `.done/`, Bun standalone `pi` downloader is retired, `pi-rpc` runs via the pre-bundled Pi SDK inside `wsholdergo` shards with hot-reload survival and strict T0 compatibility, and UI copy reflects the new runtime.
- **Dropped:** Child 1 PoC demonstrates an unresolvable upstream Pi SDK limitation (e.g., global mutable cwd/env state or broken WASM/Electron RunAsNode compatibility) and the owner elects to abandon SDK adoption.
- **Deferred:** Werk-specific high-frequency compaction / multi-tier memory architecture (`261204-research-werk-cost-efficient-multitier-memory-architecture`), and any future T3 internal `"pi-rpc"` -> `"pi"` identifier migration.


## Resolution (2026-12-18)

All 3 child tickets (261214-feat-pi-sdk-bundle-and-electron-run-as-node-poc, 261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover, 261214-chore-pi-sdk-ui-label-and-runtime-copy-cleanup @ c64aacd339f5) and related follow-up 261217-feat-pi-direct-tier-alias-and-ui-label-polish (f88d45087abd) landed in .done/ on develop; owner approved epic closure via WB (5834)=a.

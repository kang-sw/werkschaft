---
title: exec.locked 원격 전송 인메모리 zstd 스트림 압축·벌크 mux 윈도우 상향·적응형 EWMA 제어
related:
  261209-feat-ws-exec-locked-wave2d-windows-remote-tunnel-links-and-guard: Go-to-Go Windows/Linux remote worker foundation and filtered tar_pull
  261209-feat-ws-exec-locked-wave2c-sftp-hash-skip-single-file-sync-and-ux: prior SFTP/sync_dirs optimizations and profile schema conventions
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c41c71e90d7b5af2
sage-review-completeness-reviewed: c41c71e90d7b5af2
completed: 2026-12-10
---

# In-Memory zstd Streaming Compression, Bulk Mux Window, and Adaptive EWMA Control for exec.locked Remote Transfers

## Background

Today `exec.locked` remote transfers (`sync_dirs` via `directRsyncDriver`, `sftpSyncDriver`, and `muxSyncDriver("tar")`; `fetch_paths` via `tar_pull`) add no application-level compression by default; rsync/SFTP use SSH options without explicitly disabling SSH-configured compression (`agents-plugin-tool/internal/wslockremote/sync_direct.go#L144-L148`, `agents-plugin-tool/internal/wslockremote/sync_sftp.go#L252-L274`, `agents-plugin-tool/internal/wslockremote/profile.go#L615-L635`), while tar streams are uncompressed (`agents-plugin-tool/internal/wslockremote/sync_tar.go#L179-L179`, `agents-plugin-tool/internal/wslockremote/fetch.go#L176-L176`, `agents-plugin-tool/internal/wslockremote/sync_archive.go#L35-L47`).

Additionally, `wslockremote.Conn` defaults to a per-channel credit window of `Window = 256 << 10` (256 KiB, `agents-plugin-tool/internal/wslockremote/mux.go:103-105`), capping single-channel throughput on a 100 ms RTT WAN link at ~2.5 MB/s regardless of compression.

Remote `lock-remote-worker` already runs Go-to-Go on both Linux and Windows (Wave 2d), so in-memory streaming `zstd` compression over `wslockremote.Channel` eliminates temp archive disk I/O (critical for Windows AhnLab V3) and accelerates slow WAN transfers without extra RTTs.

## Decisions

- **`(3214)=a` In-memory `zstd` streaming compression + raised bulk mux window (bidirectional):**
  Use `github.com/klauspost/compress/zstd` in-memory streaming compression combined with a raised bulk mux channel window (1–4 MiB) for both `fetch_paths` (`tar_pull`) and `sync_dirs` (`tar_push` / packed upload), negotiated with strict T0 compatibility via `ControlHello.Features`.
  - *Rejected:* Go stdlib `compress/gzip` (5–10x slower encode CPU), `lz4` (materially weaker ratio on slow WAN), `fetch_paths`-only partial scope, SSH `-C` (high zlib CPU overhead, bypassed by staged SFTP without control).

- **`(3215)=a` & `(3223)=a` Conservative cold-start + 4-tier dual-signal passive RAM EWMA adaptive heuristic:**
  - No active pre-transfer speed probe (zero extra RTTs); store per-profile state strictly in daemon RAM (zero disk I/O per `ai-docs/manuals/performance.md`).
  - Start conservatively at **Tier 1 (`zstd:fastest`, ~L1)** above the small-payload floor (`>= 64 KiB`).
  - Instrument the mux stream with a lightweight sender-side `timedWireWriter` (used on both `tar_push` and `tar_pull`, with `tar_pull` reporting sender metrics via `ControlTransferStats` per `(3234)`) to measure **3 passive signals** strictly over the streaming phase of qualifying transfers (`wire_bytes >= 256 KiB`, excluding SSH setup, manifest scan, and disk extract), smoothed with EWMA (`alpha = 0.3`) per `(profile, direction)` (`(3235)`):
    1. `true_wire_bps = wire_bytes / wire_io_dur` (effective channel wire delivery rate over `wslockremote.Channel` I/O + mux credit wait, decoupled from sender encoder CPU and disk extraction; see `(3234)`),
    2. `wire_wait_ratio = wire_io_dur / stream_dur` (distinguishing network-bound `> 0.60` from CPU-bound `< 0.35`),
    3. `ratio_guard = wire_bytes / raw_bytes` (forbidding upshift when `> 0.95` incompressible).
  - **4-tier hysteresis ladder** (max 1 tier step per qualifying transfer):
    - **Tier 3 (`zstd:better`, ~L6–7):** enter when `true_wire_bps < 5 MB/s && wire_wait_ratio > 0.70 && ratio < 0.85`; downshift when `true_wire_bps > 10 MB/s || wire_wait_ratio < 0.45`.
    - **Tier 2 (`zstd:default`, ~L3):** enter when `true_wire_bps < 25 MB/s && wire_wait_ratio > 0.60 && ratio < 0.90`; downshift when `true_wire_bps > 45 MB/s || wire_wait_ratio < 0.35`.
    - **Tier 1 (`zstd:fastest`, ~L1 — cold start & idle reset target):** default for new profiles and after `>= 15 min` idle TTL decay (prevents staying stuck in `off` when a laptop moves from office LAN to home VPN).
    - **Tier 0 (`off` / store uncompressed):** enter when `true_wire_bps > 200 MB/s && wire_wait_ratio < 0.25` for 2 consecutive qualifying transfers; upshift back to Tier 1 when `true_wire_bps < 120 MB/s` or idle TTL (`15 min`) expires.
  - **Safety & resource guardrails:** skip compression below `64 KiB` (evaluated per `(3236)` on filtered `tar_pull` entries or post-delta `tar_push` `needed` content entries); skip pre-compressed/incompressible payloads; bound `zstd` memory/CPU with `zstd.WithWindowSize(2 << 20)` (2 MiB), `zstd.WithEncoderConcurrency(1)` (or bounded `<= 2`), and bounded `sync.Pool` reuse; expose per-profile manual override `exec.lock_profiles.<name>.compression` = `auto` (default) | `fastest` | `default` | `better` | `off`.
  - *Rejected:* Upfront active speed probe (extra RTT + wasted probe bytes on small transfers), 3-tier ladder without auto `off` LAN bypass, 2-tier ladder without `better` slow-WAN tier.

- **`(3224)=a` Route packed `sync_dirs` uploads over compressed in-memory `tar_push` when peer advertises compression, bulk mux window & tar lazy-hash:**
  `SelectSyncDriver` in `sync_driver: "auto"` prefers compressed in-memory `tar_push` (zero local temp files, zero V3 archive-file penalty, shared `writeTar`/`applyTar` path with `tar_pull`) whenever the peer advertises `FeatureTransferZstd` + `FeatureBulkMuxWindow` + `FeatureTarLazyHash` (`(3233)=a`) and configured `profile.Compression != "off"` (per `(3235)`, keeping `compression: "auto"` on `tar_push` even at adaptive Tier 0 uncompressed so EWMA stays live; preserving explicit `sync_driver: "rsync"|"sftp"` overrides and pre-feature fallbacks).
  - *Rejected:* Staging compressed `.tar.zst` temp files through `sftp_push` subprocesses (incurs local disk temp-file V3 overhead and duplicates compression outside the mux stream).

- **`(3225)=a` Bulk mux window sizing (2 MiB default, 4 MiB cap) and additive T0 wire negotiation on `ControlOpen`/`ControlOpened` and `syncMessage`:**
  Add `FeatureTransferZstd = "transfer_zstd"` and `FeatureBulkMuxWindow = "bulk_mux_window"` to `ControlHello.Features`, negotiate per-channel bulk window (`2 MiB` default, `4 MiB` cap) and codec/level via additive fields on `ControlOpen`/`ControlOpened` (`tar_pull`) and `syncMessage` (`tar_push`), keeping `256 KiB` on control/stdio channels.
  - *Rejected:* Introducing new `ServeOpen` channel `Kind` names or raising the global mux window (causes `ServeOpen` unknown-kind rejections on older remote binaries and fails to cap RAM per channel).

- **`(3226)=a` Pre-compressed archive dominance bypass (`>= 80%` pre-compressed extensions) + native `zstd` raw-block emission for mixed archives:**
  Classify transfer entries by pre-compressed extension set (`.zip`, `.gz`, `.tgz`, `.zst`, `.7z`, `.xz`, `.bz2`, `.png`, `.jpg`, `.jpeg`, `.webp`, `.gif`, `.whl`, `.jar`, `.mp4`, `.mkv`, `.woff2`, `.pdf`, `.br`) with zero extra syscalls — sequenced per `(3236)` on filtered `tar_pull` entries before `ControlOpened` and on post-delta `tar_push` `needed` content entries — and bypass to raw `tar` when `totalBytes < 64 KiB` or pre-compressed bytes `>= 80%`, streaming `zstd(tar)` for mixed archives.
  - *Rejected:* Inventing a custom per-entry binary container (unnecessary protocol complexity vs. reusing `writeTar`/`applyTar` and `zstd`'s native incompressible-block emission).

- **`(3227)=a` Compatibility tier (`T0 transparent`) and config settings UI/manifest parity:**
  Per `ai-docs/manuals/release-compatibility.md`, `ControlHello.Features` (`agents-plugin-tool/internal/wslockremote/control.go#L8-L36`; envelope and lenient decoding: `agents-plugin-tool/internal/wslockremote/control.go#L110-L123`, `agents-plugin-tool/internal/wslockremote/mux.go#L233-L236`) and `ParseProfiles` (`profile.go:159`, `strict = false`) keep new-controller<->old-worker and old-controller<->new-worker wire/read compatibility strictly **T0 transparent** (patch-safe; `ValidateProfilesJSON` follows Wave 2b/2d `Profile` strict-write convention at `agents-plugin-tool/internal/wslockremote/profile.go#L159-L162`, `agents-plugin-tool/internal/wslockremote/profile.go#L181-L205`). Per `ai-docs/manuals/config-settings-ui.md`, `exec.lock_profiles.<name>.compression` must be wired across the real `exec.lock_profiles` surfaces together: `profile.go` struct/null-rejection whitelist/validator, `agents-plugin-tool/internal/mcp/config_registry.go#L626-L635` summary description, `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json` (all 11 locales, including updating the `sync_driver: auto` help text), and `ai-docs/manuals/ws-mcp.md` (`exec.lock_profiles` is already a single JSON textarea in `dashboard-settings-catalog.json#L4-L10` and does not appear in `agents-plugin-wsflow/*config-manifest.json`).

- **`(3233)=a` (Owner, confirmed) Port Wave 2c `(3002)=a` `(Size, Mtime)` quick-check + 2 s stateless racy-mtime guard + on-demand candidate hashing to `tar_push` behind an additive T0 feature token (`FeatureTarLazyHash`):**
  Keep `(3224)=a` (`sync_driver: "auto"` prefers compressed in-memory `tar_push` when the peer advertises `FeatureTransferZstd`, `FeatureBulkMuxWindow`, and `FeatureTarLazyHash = "tar_lazy_hash"`), and port Wave 2c's `(3002)=a` `(Size, Mtime)` quick-check + stateless 2 s racy-mtime guard (`Mtime >= scanStart-2s` wire `+1 s` mtime bump with unadjusted local re-stat check via `writeTarBumped`) + on-demand candidate hashing to `tar_push` (`sync_tar.go`). For normal `tar_push` against peers advertising `FeatureTarLazyHash`, `muxSyncDriver.Push` clears `ContentCheck` so unchanged non-racy files incur zero local and zero remote SHA-256 reads (explicitly amending `0514e3cfe`'s unconditional `FeatureSyncV2` full content-check for normal `tar_push`), while retaining `forceContentCheck: true` on `sftp -> tar` fallback per `0514e3cfe` and retaining legacy `ContentCheck: true` against older `FeatureSyncV2` peers lacking `FeatureTarLazyHash`.
  - *Rejected:* `(b)` Revising `(3224)=a` to keep `directRsyncDriver`/`sftpSyncDriver` as the `sync_driver: "auto"` default (forfeits default `sync_dirs` compression on WAN links); `(c)` keeping both `(3224)=a` and `0514e3cfe`'s full two-sided `ContentCheck` SHA-256 on every `tar_push` (defeats Wave 2c's zero-hash incremental I/O win under Windows AhnLab V3).

- **`(3234)` (technical, confirmed) Sender-side `timedWireWriter` accounting for both `tar_push` and `tar_pull`:**
  Wrap `wslockremote.Channel` directly beneath the `zstd` encoder on the **sender** side for both directions (`tar_push` on the controller; `tar_pull` on the remote worker, reporting `wire_bytes`, `raw_bytes`, `wire_io_ns`, `stream_ns` to the controller via an additive `ControlTransferStats` control message opt-in-gated per `(3238)` and routed by `OpenRouter`) so `wire_io_dur` measures effective channel delivery wait (transport I/O + mux `FrameCredit` wait) decoupled from sender encoder CPU in both directions with zero extra RTTs and no trailing-byte framing hazard — over receiver-side `timedWireReader` on `tar_pull` (which counts remote encoder CPU as wire wait and can falsely ratchet a CPU-bound remote up to `better`) or splitting `Conn.send` from `FrameCredit` waits (which misreads local OS pipe/socket buffering as unconstrained WAN bandwidth).
  - *Rejected:* Receiver-side `timedWireReader` on `tar_pull` (misattributes slow remote encoder CPU to network wait), splitting `Conn.send` transport writes from mux `FrameCredit` waits (measures local OS buffer fills rather than WAN pacing), or trailing in-channel bytes after `zstd` (read-ahead ambiguity with `zstd.Decoder`).

- **`(3235)` (technical, confirmed) Keep `compression: "auto"` on `tar_push` at adaptive Tier 0 and separate per-direction EWMA state:**
  When `sync_driver: "auto"` routes to `tar_push`, gate the route on configured `profile.Compression != "off"` (not the current adaptive tier) so `compression: "auto"` at Tier 0 continues streaming uncompressed over `tar_push` and producing EWMA samples (keeping the `true_wire_bps < 120 MB/s` upshift reachable on sync-only profiles without driver flapping); store separate `upload` (`tar_push`) and `download` (`tar_pull`) EWMA windows inside each profile's bounded RAM state entry so asymmetric links converge independently — over gating `SelectSyncDriver` on adaptive Tier 0 (strands sync-only profiles in `rsync`/`sftp` with zero samples until the 15-min idle reset) or sharing one EWMA across upload and download.
  - *Rejected:* Switching `sync_driver: "auto"` away from `tar_push` when adaptive EWMA enters Tier 0 (cuts off passive measurement and causes driver flapping); mixing upload and download samples in a single EWMA slot (misclassifies asymmetric links).

- **`(3236)` (technical, confirmed) Sequence bypass classification after transfer-entry discovery:**
  For `tar_pull`, run `scanTree` + `filterTarPullEntries` before sending `ControlOpened` (passing the pre-scanned entries into `serveTarPull` with zero double-scanning) so `ControlOpened` carries the exact resolved codec after evaluating `< 64 KiB` / `>= 80%` pre-compressed bypass on the filtered entries; for `tar_push`, evaluate `< 64 KiB` / `>= 80%` bypass over post-delta `needed` content-transfer entries (excluding `metadata`-only entries) and signal the resolved codec in a `FeatureTransferZstd`-gated post-delta `syncMessage` immediately before streaming — over deciding bypass before scanning (`tar_pull`) or over the full pre-delta tree (`tar_push`, which misclassifies unchanged binaries vs. small source deltas).
  - *Rejected:* Sending `ControlOpened` before scanning `tar_pull` entries (cannot carry bypass outcome) or evaluating `tar_push` bypass on the full pre-delta tree (distorted by unchanged binary assets and tiny deltas).

- **`(3237)` (technical, confirmed) Per-channel window bounds and pre-`ControlOpen` allowance/credit sizing:**
  Track per-channel `maxCredit` and `maxAllowance` caps on `wslockremote.Channel` (replacing the connection-wide `ch.conn.opts.Window` excess-credit check at `mux.go:333`), and raise the controller's receive `allowance` (for `tar_pull`) or send `maxCredit` cap (for `tar_push`) to the offered bulk window (default `2 MiB`, cap `4 MiB`) **before** sending `ControlOpen` so early `FrameData` or `FrameCredit` frames delivered directly by `readLoop` ahead of async `ControlOpened` never fail the connection with beyond-credit or excess-credit errors — over raising channel bounds after `ControlOpened` (races `readLoop` and aborts transfers).
  - *Rejected:* Raising `allowance`/`maxCredit` only after `ControlOpened` arrives on the async control queue (races `readLoop` frame delivery), or keeping connection-wide `opts.Window` in the `FrameCredit` check (fails connection on bulk credit grants).

- **`(3238)` (technical, auto-confirmed from delta design review) Client opt-in `WantStats` gating and unconditional `OpenRouter.Route` handling for `ControlTransferStats`:**
  Gate worker emission of `ControlTransferStats` on an explicit additive client opt-in field (`WantStats: true` on the incoming `ControlOpen` — set by new controllers for both compressed and negotiated-uncompressed Tier 0 `tar_pull` opens whenever the worker advertised `FeatureTransferZstd`, and never set by old controllers) so new workers never send `ControlTransferStats` to old controllers (whose control loop at `lock_remote_controller.go:834-835` rejects unknown control types with exit 3). On the controller side, `OpenRouter.Route` unconditionally claims `m.Type == ControlTransferStats` (even after the open's pending entry is deleted or the channel closes, preventing `unexpected remote control` errors) and delivers into a per-channel buffered stats slot registered before `ControlOpen`; after `applyTar` drains `ch`, `fetchPath` awaits that slot with a bounded select alongside `ch.conn.Done()` / `ctx.Done()` and treats a missing sample as non-fatal (skipping the EWMA update) rather than relying on `CloseWrite` to order the async control queue against channel EOF — over gating on the worker's own `FeatureTransferZstd` hello token (breaks old controllers).
  - *Rejected:* Gating `ControlTransferStats` on the worker's own `ControlHello.Features` token (new workers always possess it and would break old controllers with exit 3) or assuming `SendControl` before `CloseWrite` guarantees control-queue delivery before channel EOF.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)

### Implementation Convention Manuals

Read and follow every matching manual from `AGENTS.md` before editing covered paths:

- `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
- `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
- `ai-docs/manuals/performance.md` (`agents-plugin-tool/` — RAM-only bounded EWMA map, bounded `zstd` window/concurrency/`sync.Pool`, zero extra temp files / zero disk I/O on hot path for Windows AhnLab V3)
- `ai-docs/manuals/testing.md` (`agents-plugin-tool/` — event-driven sync, no wall-clock sleeps; verify on `w5090` via `ws/exec.locked`)
- `ai-docs/manuals/config-settings-ui.md` (`agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json` across all 11 locales)
- `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`, `ai-docs/manuals/ws-mcp.md`)

### Overlapping Ticket Coordination

- Ready ticket `261209-feat-exec-locked-remote-storage-watermark-lru-and-df-guard` also edits the allowed-field list in `agents-plugin-tool/internal/wslockremote/profile.go` and `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json`; reconcile overlapping additions cleanly on merge.

### Compatibility Tier (T0 Transparent)

| Scenario | Old / New Pair | Behavior |
|---|---|---|
| New controller -> Old worker | Controller checks `FeatureTransferZstd`, `FeatureBulkMuxWindow`, and `FeatureTarLazyHash`; old worker omits them in `ControlHello.Features` | Controller falls back to existing `rsync`/`sftp` `auto` driver order (or uncompressed legacy `tar_push` with `ContentCheck: true` on explicit `tar`), uncompressed `tar_pull`, and `256 KiB` mux window; zero wire errors |
| Old controller -> New worker | Old controller omits compression/window/lazy-hash/`WantStats` fields on `ControlOpen` and `syncMessage` | New worker defaults to uncompressed stream, `256 KiB` channel window, legacy `ContentCheck` behavior, and emits zero `ControlTransferStats` frames (preserving old controllers' strict control-type check at `lock_remote_controller.go:834-835`); ignores absent optional fields |
| `ParseProfiles` (read) | Older or newer config JSON with unknown or omitted `compression` field | `strict = false` (`profile.go:159`) ignores unknown fields today; the proposed new reader will default omitted `compression` to `auto` (the current `Profile` has no compression field: `agents-plugin-tool/internal/wslockremote/profile.go#L25-L59`; lenient decode: `agents-plugin-tool/internal/wslockremote/profile.go#L198-L205`) |
| `ValidateProfilesJSON` (write) | Config save/validation on `exec.lock_profiles.<name>.compression` | Validates allowed enum values (`auto`, `fastest`, `default`, `better`, `off`) matching Wave 2b/2d `Profile` strict-write convention (`agents-plugin-tool/internal/wslockremote/profile.go#L159-L162`, `agents-plugin-tool/internal/wslockremote/profile.go#L181-L205`) |

### Execution Environment

- Do not run local `go test` on Windows (AhnLab V3); run `go vet` and `go test -race` on `w5090` via `ws/exec.locked`.

## Prior Decisions

- 0514e3cfe (2026-12-09, commit): "Content-check mux tar for sync_v2 and fallback so equal-size/equal-mtime stale files are replaced." — bearing: contradiction-candidate, reconciled by `(3233)=a` (normal `tar_push` against peers advertising `FeatureTarLazyHash` uses Wave 2c's `(3002)=a` `(Size, Mtime)` quick-check + 2 s stateless racy-mtime guard + on-demand candidate hashing; `sftp -> tar` fallback retains `forceContentCheck: true`, and older peers without `FeatureTarLazyHash` retain legacy `ContentCheck: true`)
- b0caf61f2 (2026-12-08, commit): "The additive Control.SyncDriver carries the requested preference separately from negotiated Transport." — bearing: constrains
- 261209-feat-exec-locked-remote-storage-watermark-lru-and-df-guard (2026-12-09, Decisions): "Older remote workers ignore unknown JSON fields" — bearing: supports
- 83124bf89 (2026-12-09, commit): "Implements all four phases of 261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune (T0, @dev_only)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslockremote/{mux.go,control.go,open_router.go,fetch.go,serve.go,sync_tar.go,syncdriver.go,profile.go}, go.mod, config_registry.go, exec_lock_profiles.json, ws-mcp.md |
| scope.surface | public-interface | exported Profile and Control wire/config fields and feature tokens |
| scope.new_public_symbol | yes | FeatureTransferZstd, FeatureBulkMuxWindow, FeatureTarLazyHash, ControlTransferStats, Profile compression field |
| scope.new_type_contract | yes | additive codec/level/window wire fields and compression enum |
| scope.test_surface | existing | agents-plugin-tool/internal/wslockremote/mux_test.go, syncdriver_test.go, profile_test.go, fetch_filter_test.go, sync_archive_test.go |
| complexity.reuse_points | confirmed | read writeTar/applyTar, SelectSyncDriver, Control and OpenRouter negotiation |
| complexity.side_effect_risk | high | driver preference and channel flow control change bidirectional remote transfers |
| risk.correctness | high | concurrent credit accounting, stream integrity and adaptive feedback must agree |
| risk.fit | moderate | reuse tar confinement, preserve explicit drivers and sibling profile additions |
| risk.test | high | mixed peers, backpressure, adaptive timing and config parity span packages |
| risk.security_or_contract | high | negotiated memory bounds and decompression cross remote wire boundaries |

## Phases

### Phase 1: In-Memory zstd Streaming, Bulk Mux Window, Adaptive EWMA Control, and Profile Config Parity

Implement bidirectional in-memory `zstd` streaming compression, per-channel bulk mux window negotiation, the 4-tier passive RAM EWMA adaptive controller, pre-compressed/small-payload bypass, and `exec.lock_profiles.<name>.compression` config/UI parity:

1. **Dependencies & mux bulk window (`agents-plugin-tool/internal/wslockremote/mux.go`, `control.go`, `open_router.go`):**
   - Add `github.com/klauspost/compress/zstd` to `agents-plugin-tool/go.mod`.
   - Support per-channel `maxCredit` and `maxAllowance` receive/send credit window sizing on `wslockremote.Channel` (`2 MiB` default, `4 MiB` cap for bulk transfer channels; retain `256 KiB` for control/stdio channels), updating the `FrameCredit` excess check (`mux.go:333`) to use the per-channel cap and raising receive `allowance` (`tar_pull`) or send `maxCredit` (`tar_push`) **before** sending `ControlOpen` (`(3237)`).
   - Advertise `FeatureTransferZstd`, `FeatureBulkMuxWindow`, and `FeatureTarLazyHash` in `ControlHello.Features`, add `ControlTransferStats` gated on incoming `ControlOpen.WantStats` and unconditionally claimed in `OpenRouter.Route` (`(3234)`, `(3238)`), and negotiate codec/level and bulk window via additive T0 fields on `ControlOpen`/`ControlOpened` (`tar_pull`) and `syncMessage` (`tar_push`).
   - Add an additive `OpenRouter` open method (e.g., `OpenControlWithReply`, keeping existing `Open`/`OpenControl` callers intact) returning the negotiated `ControlOpened` reply (and per-channel stats slot when `WantStats` is set) alongside `*Channel` so `fetchPath` receives the resolved `tar_pull` codec and bulk window cleanly (`open_router.go:40-78`).
2. **In-memory `zstd` streaming, bypass & `(3233)=a` `tar_push` quick-check (`fetch.go`, `serve.go`, `sync_tar.go`, `syncdriver.go`):**
   - Wrap `writeTar`/`applyTar` streams in `zstd` encoder/decoder when negotiated (`zstd.WithWindowSize(2 << 20)`, `zstd.WithEncoderConcurrency(1)` or bounded `<= 2`, bounded `sync.Pool` reuse) with zero temp archive disk I/O.
   - Sequence pre-compressed (`>= 80%`) and small-payload (`< 64 KiB`) bypass classification after the actual transfer entry set is known (`(3236)`): pre-scan + filter `tar_pull` entries before sending `ControlOpened` (zero double-scan), and evaluate `tar_push` bypass over post-delta `needed` content-transfer entries (excluding `metadata`-only entries) with a `FeatureTransferZstd`-gated post-delta `syncMessage` before streaming.
   - Port Wave 2c's `(3002)=a` `(Size, Mtime)` quick-check + stateless 2 s racy-mtime guard (`Mtime >= scanStart-2s` wire `+1 s` mtime bump with unadjusted local re-stat check via `writeTarBumped`) + on-demand candidate hashing to `tar_push` behind `FeatureTarLazyHash` (`(3233)=a`): clear `ContentCheck` in `muxSyncDriver.Push` only when `!p.forceContentCheck && HasFeature(p.Hello.Features, FeatureTarLazyHash)`, preserving `forceContentCheck: true` on `sftp -> tar` fallback per `0514e3cfe` and legacy `ContentCheck: true` against older workers.
   - Update `SelectSyncDriver` (`sync_driver: "auto"`) per `(3224)=a`, `(3233)=a`, and `(3235)` to prefer compressed in-memory `tar_push` when the peer advertises `FeatureTransferZstd` + `FeatureBulkMuxWindow` + `FeatureTarLazyHash` and configured `profile.Compression != "off"` (keeping `compression: "auto"` on `tar_push` at adaptive Tier 0 uncompressed so EWMA keeps sampling), while preserving explicit `rsync`/`sftp` overrides and pre-feature fallbacks.
3. **4-tier passive RAM EWMA adaptive controller:**
   - Instrument the sender side of both `tar_push` (controller) and `tar_pull` (remote worker, emitting `ControlTransferStats` only when `ControlOpen.WantStats` is true — including negotiated-uncompressed Tier 0 opens — routed unconditionally by `OpenRouter.Route` into a pre-registered per-channel slot that `fetchPath` reads with a bounded select / non-fatal miss fallback, per `(3234)` & `(3238)`) with `timedWireWriter` directly around `wslockremote.Channel` to record `true_wire_bps`, `wire_wait_ratio`, and `ratio_guard` over qualifying transfers (`wire_bytes >= 256 KiB`), smoothed with EWMA (`alpha = 0.3`) per `(profile, direction)` (`(3235)`) in a bounded in-RAM map (zero disk I/O).
   - Implement the 4-tier hysteresis ladder (`Tier 0 off` <-> `Tier 1 fastest` <-> `Tier 2 default` <-> `Tier 3 better`, max 1 tier step per qualifying transfer, 2-sample `off` entry, `>= 15 min` idle TTL reset to Tier 1 via injectable clock).
4. **Profile schema & config settings UI/i18n parity (`profile.go`, `config_registry.go`, `exec_lock_profiles.json`, `ws-mcp.md`):**
   - Add `exec.lock_profiles.<name>.compression` (`auto` | `fastest` | `default` | `better` | `off`, default `auto`) to `Profile`, the null-rejection field whitelist (`profile.go:186`) and validator (`ValidateProfilesJSON`), `agents-plugin-tool/internal/mcp/config_registry.go:626-635` summary description, `agents-plugin-tool/internal/wsi18n/supplemental/exec_lock_profiles.json` across all 11 locales (also updating the `sync_driver: auto` help string to reflect `(3224)=a` / `(3233)=a`), and `ai-docs/manuals/ws-mcp.md`.

**Verification expectations:**
- Unit tests for hysteresis ladder transitions across all 4 tiers (local CPU-bound vs network-bound, remote-CPU-bound `tar_pull` sender not ratcheting up, separate upload/download EWMA convergence on asymmetric links, `ratio_guard`, 2-sample `off` entry, Tier 0 `< 120 MB/s` upshift reachability on sync-only profiles, 15-min idle TTL decay via injected clock, bounded map eviction).
- `(3233)=a` `tar_push` incremental change-detection tests (reusing Wave 2c's `fileHashObserver`): 2nd incremental `tar_push` opens/hashes **0** unchanged local and remote regular files; same-size changed-mtime files hash on demand (upload on mismatch, metadata-only on match); same-second racy edit within 2 s is detected via the stateless `+1 s` wire bump; `sftp -> tar` fallback still enforces `forceContentCheck: true` (`0514e3cfe` regression guard); older worker without `FeatureTarLazyHash` retains legacy `ContentCheck: true`.
- Pre-compressed (`>= 80%`) and small-payload (`< 64 KiB`) bypass tests (including `tar_pull` filtered pre-scan before `ControlOpened` and `tar_push` post-delta `needed` entries with unchanged large binaries in the tree).
- T0 cross-version negotiation matrix tests (feature absent / present / mixed across `FeatureTransferZstd`, `FeatureBulkMuxWindow`, and `FeatureTarLazyHash`), explicitly including an **old-controller -> new-worker `tar_pull`** test proving `WantStats: false` emits zero `ControlTransferStats` frames (preventing exit 3 `unexpected remote control`), plus a test proving `OpenRouter.Route` claims late/orphan `ControlTransferStats` frames without erroring and `fetchPath` handles EOF-before-stats cleanly.
- Bulk mux window flow-control test verifying `> 256 KiB` in-flight bytes before ack and pre-`ControlOpen` allowance/credit ordering without `readLoop` excess-credit or beyond-credit failures.
- End-to-end compressed `tar_push` & `tar_pull` round-trip integrity tests.
- Config registry / `Profile` validation / 11-locale `exec_lock_profiles.json` i18n parity tests.
- `go vet` and `go test -race` passing on `w5090` via `ws/exec.locked`.

### Result (1ed8fa3b74) - 2026-12-10

Landed on `impl/develop/gully-sugar-whiny` (`bac9b03526..1ed8fa3b74`, 8 commits):

- **Spine (`efd74dcb32`):** `github.com/klauspost/compress v1.18.4` (newest release keeping `go 1.23`); feature tokens `transfer_zstd` / `bulk_mux_window` / `tar_lazy_hash`, `ControlTransferStats`, `TransferStats`, additive omitempty `Control` (`codec`, `codec_level`, `bulk_window`, `want_stats`, `stats`) and `syncMessage` (`bulk_window`, `codec`, `codec_level`) fields, `Profile.Compression`, `OpenOptions` / `Opened` / `ReplyOpener`, and `transfer_tune.go` (tiers, sizing constants, `TransferTuner`, `StaticTuner`, `TunerFor`).
- **Mux (`8491ad9cae`):** per-channel `maxCredit` / `maxAllowance` (excess-credit check uses the channel cap), `reserveRecvWindow` / `raiseSendCap` before `ControlOpen`, worker `grantRecvWindow` / `raiseSendWindow`, `clampBulkWindow` (256 KiB..4 MiB); `OpenRouter.OpenControlWithReply` installs bounds and a one-sample stats slot before sending `ControlOpen`; `Route` claims `ControlTransferStats` unconditionally.
- **Codec + adaptive (`e6729d92b9`):** pooled single-threaded zstd encoders (2 MiB window) per tier and decoders (4 MiB max window, never `Close`d while pooled), sender-side `timedWireWriter` beneath the encoder, `<64 KiB` / `>=80%` pre-compressed bypass; `AdaptiveController` 4-tier EWMA ladder (alpha 0.3, per profile and direction, one step per qualifying sample, 2-sample `off` entry, ratio guard only on 1->2 / 2->3, 15 min idle reset, 64-profile LRU bound).
- **tar_pull (`ea176f6f2d`):** worker scans and filters before `ControlOpened`, replies with the resolved codec and bulk window, and emits `transfer_stats` only on `want_stats`; the controller decodes by the reply codec and awaits stats with a bounded, non-fatal 2 s select. New `FetchOptions` / `FetchPathsStatusWithOptions`; legacy entrypoints delegate.
- **tar_push (`0c84472e05`):** header `bulk_window` only after the controller raised its send cap; worker grants credit once; one post-delta codec message classified over needed content (metadata-only excluded); `(3233)` lazy hash: `ContentCheck` cleared only for `tar_lazy_hash` peers without `forceContentCheck`, racy files bumped `+1 s` on the wire and flagged with a new per-entry `racy` field so the worker skips the equality shortcut; `SelectSyncDriverWithCompression` prefers `tar` in `auto` when all three tokens are advertised and configured compression is not `off`.
- **Profile (`a9d2f349c6`):** `compression` null-rejection and enum validation on strict writes; lenient reads normalize unknown values to `auto`; config registry summary.
- **Docs/i18n (`df4358b7f6`):** `exec_lock_profiles.json` description in all 11 locales (new `sync_driver: auto` preference and `compression`), `ai-docs/manuals/ws-mcp.md` field list, "Remote Transfer Compression and Bulk Mux Window" section, and the updated blind-spot note.
- **Wiring (`1ed8fa3b74`):** `cmd/ws-mcp` controller passes `profile.EffectiveCompression()` to driver selection and a tuner to `SyncPlan` and fetch; the worker advertises the three tokens; daemon RAM bridge `POST /locks/transfer-tune` (machine bearer, loopback, configured-profile gate, 4 KiB body cap, one daemon-owned `AdaptiveController`) with a lock-subprocess tuner that falls back permanently to an in-process cold controller on discovery failure, 404, or error.

Decisions:

- The controller runs in the per-call `ws-mcp lock` subprocess, so the "daemon RAM" EWMA state is held by the Werkschaft daemon behind `POST /locks/transfer-tune` (mirroring `/locks/telemetry`); fixed levels and `off` never contact the daemon.
- The racy-bump port needed a per-entry `racy` flag: a second push inside the racy window re-sends the same bumped mtime the remote already holds, so the worker's equality shortcut would otherwise miss a same-size edit (sftp avoids it via `!bumped`).
- Explicit `sync_driver: "tar"` keeps its selector and still negotiates compression per feature token; two `cmd/ws-mcp` tests that expected the old auto order now expect `tar`, and sftp-fallback fixtures pin `compression: off` to keep that coverage.

Verification (Home Mac, local; `w5090` skipped because it is unreachable from this host; `WS_*` / `WERKSCHAFT_*` stripped):

- `gofmt -l` on changed Go files: clean; `go build ./...`: pass; `go vet ./internal/wslockremote/ ./cmd/ws-mcp/ ./internal/wsdashboard/ ./internal/mcp/ ./internal/wsi18n/`: pass, 0 warnings.
- `go test -race ./internal/wslockremote/`: pass (last run at `a9d2f349c6`; inputs unchanged since).
- `go test -race -timeout 60m ./cmd/ws-mcp/`: pass (974.6 s).
- `go test -race ./internal/wsdashboard/` targeted transfer-tune, daemon-curl, and localhost-auth tests: pass. The full-package run showed four failures from missing unbuilt frontend bundles and the pre-existing flaky `TestSessionStampFoldsContactLapseFromMemory` (fails 12/20 at HEAD and 10/20 with the dashboard source overlaid to `bac9b03526`); no data races.
- `go test -race -timeout 30m ./internal/mcp/`: only `TestToolCatalogTiersAndBudget` fails ("full lead catalog 30025 bytes exceeds 30000"), identically with `config_registry.go` overlaid to `bac9b03526`, so it is pre-existing; no data races.
- `go test ./internal/wsi18n/...`: pass.
- Lite review (`code-review-lite`, `code-review-performance:medium`, fresh read-only, `bac9b03526..1ed8fa3b74`): clean, no findings.

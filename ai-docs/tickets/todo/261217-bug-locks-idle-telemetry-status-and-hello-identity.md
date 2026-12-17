---
title: Locks 유휴 원격 텔레메트리 연결 상태 표시 및 첫 인사 즉시 풀 식별
related:
  261216-feat-exec-lock-remote-identity-and-idle-elastic-fold: prerequisite (landed .done; added TelemetryFrame queue_id relay and SQLite identity cache)
---

# Locks idle remote telemetry connection status and instant hello pool identity

## Background

Shared lock pool cards, job-bar attribution, on-demand modal telemetry triggering, and persistent idle remote `queue_id` identification are already implemented on `develop` (via `35e0be4bb0` and `261216-feat-exec-lock-remote-identity-and-idle-elastic-fold`).

An audit of `develop` (`19f17cbae1`) against settled whiteboard decisions `(3568)=a`, `(3570)=b`, `(3573)=a`, `(3728)=a`, and `(3733)=a` found that only two small UX gaps remain:

1. **Misleading `미연결 (잡 없음)` header label while idle telemetry is live**: In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js:683`, the host-header connection status reads lock-view `h.status`, which flips to `"connected"` only when wake-driven `RemoteProfile.Connected` is true (`agents-plugin-tool/internal/wslockview/remote.go:172-174` -> `agents-plugin-tool/internal/wsdashboard/lock_view.go:432-433`, defaulting to `"idle"` at `lock_view.go:292`). A live idle telemetry stream never updates this status, so an idle remote host whose telemetry is healthy (`ok`) and whose pool identity is verified still shows `미연결 (잡 없음)` in its card header, while telemetry liveness is only visible on the small metrics chip (`dashboard-locks-view.js:520-538`). The browser fixture pins this old idle rendering with `status: 'disconnected'` (`agents-plugin-tool/internal/wsdashboard/testdata/locks-shared-pools.browser.cjs:34-37`).
2. **Avoidable 1.5s first-open identification delay**: The remote telemetry worker already includes `QueueID` and `DeclaredLanes` in its initial `hello` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_telemetry_cmd.go:53-58`), but the stream controller validates and discards `hello`'s `QueueID`/`DeclaredLanes` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_telemetry_stream.go:152-164`) and waits for the first 1.5s tick frame (`lock_remote_telemetry_cmd.go:101-106`) before forwarding pool identity to the daemon.

## Decisions

- `(3728)=a` & `(5464)=a` (confirmed 2026-12-17): Limit this ticket strictly to the two remaining idle-remote UX gaps without duplicating or rewriting the already-landed shared-pool card grouping (`(3568)=a`, `(3570)=b`), job-bar hover/detail/aria attribution (`(3573)=a`), startup-free modal telemetry trigger (`(3733)=a`), or SQLite remote identity cache (`261216-feat-exec-lock-remote-identity-and-idle-elastic-fold`):
  1. When an idle remote host (no active job wake) has a live, healthy (`ok`) telemetry stream, reflect that connected idle state accurately in the Locks host-card header rather than displaying the misleading `미연결 (잡 없음)` label. Keep true disconnected / unreachable / unstarted idle hosts clearly distinct from telemetry-live idle hosts, and update both `ko`/`en` i18n tables and the idle browser fixture (`locks-shared-pools.browser.cjs`).
  2. Propagate the initial `hello` identity (`QueueID`, `DeclaredLanes`, stamped with current `profile_fingerprint`) immediately on telemetry stream handshake instead of discarding it and waiting 1.5s for the first tick frame.
- **Rejected:** Re-drafting or refactoring the already-landed shared-pool card grouping / SQLite identity pipeline; keeping wake-only `미연결 (잡 없음)` wording while live telemetry is active (`(5464)` option b).

## Constraints

- **Compatibility tier: T0 (transparent).** Purely additive/display behavior. No wire protocol break, no SQLite schema change, and pre-`queue_id` remote binaries continue to degrade gracefully without errors.
- Preserve startup-free on-demand telemetry (`(3733)=a`): do not start SSH telemetry streams at daemon startup; streams remain driven solely by modal demand with the existing 60s idle stop timeout (`lock_metrics_sampler.go:15`, `lock_metrics_remote.go:92-98`).
- Preserve wake-driven execution semantics and telemetry error states: a live idle telemetry stream must never falsely indicate active jobs or mask real telemetry errors (`수집 실패` / `사용 불가` / disconnected) or stale/mismatched `profile_fingerprint` fencing (`lock_identity.go:52-60`).
- Follow `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md`): no new fixed sleeps or raw timeout literals in Go or JS tests; use `wstestutil.Wait*` / causal barriers.
- Manuals to read before editing:
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/ws-mcp.md`

## Phases

### Phase 1: Live idle telemetry header status and instant hello identity propagation

1. **Instant `hello` identity propagation**:
   - In `agents-plugin-tool/cmd/ws-mcp/lock_remote_telemetry_stream.go` (around lines 152-164) and its daemon receiver (`agents-plugin-tool/internal/wsdashboard/lock_metrics_remote.go`, `lock_identity.go`), forward/ingest the validated initial `hello` `QueueID` and `DeclaredLanes` (stamped with current `profile_fingerprint`) as soon as handshake completes, rather than discarding them until the first 1.5s tick frame arrives.
   - Ensure fingerprint fencing and pre-`queue_id` empty-field handling match the existing frame path identically.
2. **Accurate host-header status when idle telemetry is live**:
   - Wire telemetry stream liveness (when remote telemetry status is live/`ok` for a configured profile with no active job wake) into the Locks host-card view state (`agents-plugin-tool/internal/wsdashboard/lock_view.go` and/or `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js`), updating `agents-plugin-tool/internal/wsi18n/tables/` (`ko.json`, `en.json`, and any other locale tables if required by i18n parity tests) so an idle remote host with a live telemetry stream shows an accurate connected-idle label (not `미연결 (잡 없음)`), while an idle host with no live telemetry (disconnected, failed, or not yet connected) still clearly communicates that state.
   - Update shared-pool card header rendering when a verified shared card merges multiple profiles so its header status accurately reflects live telemetry connectivity across its member profiles.
   - Keep `dashboard-locks-view.js` / `frontend/src/lock-pool.ts` clean under `npm run --prefix frontend verify` and `internal/frontendcontract`.
3. **Verification**:
   - Targeted Go unit tests covering: (a) immediate `hello` `QueueID`/`DeclaredLanes` ingestion without waiting for the first tick frame (including fingerprint mismatch and empty `QueueID` legacy remote cases), and (b) idle remote host-view status transitioning accurately when telemetry becomes live/`ok` and reverting when telemetry disconnects or fails.
   - Frontend fast verification gates: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py` (or repo asset sync check), `go test ./internal/frontendcontract ./internal/wsi18n ./internal/wsdashboard ./internal/wslockview ./cmd/ws-mcp` (targeted runs), plus targeted browser verification for `internal/wsdashboard/testdata/locks-shared-pools.browser.cjs` (`-tags browser -run ...`) covering both idle-disconnected and idle-telemetry-live states.

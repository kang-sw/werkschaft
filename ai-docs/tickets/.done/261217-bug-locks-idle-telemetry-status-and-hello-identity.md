---
title: Locks 유휴 원격 텔레메트리 연결 상태 표시 및 첫 인사 즉시 풀 식별
blocked-by:
  - 261216-feat-exec-lock-remote-identity-and-idle-elastic-fold
related:
  261216-feat-exec-lock-remote-identity-and-idle-elastic-fold: prerequisite (landed .done; added TelemetryFrame queue_id relay and SQLite identity cache)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 222079fa48190e8b
sage-review-completeness-reviewed: 222079fa48190e8b
completed: 2026-12-17
---

# Locks idle remote telemetry connection status and instant hello pool identity

## Background

Shared lock pool cards, job-bar attribution, on-demand modal telemetry triggering, and persistent idle remote `queue_id` identification are already implemented on `develop` (via `35e0be4bb0` and `261216-feat-exec-lock-remote-identity-and-idle-elastic-fold`).

An audit of `develop` (`19f17cbae1`) against settled whiteboard decisions `(3568)=a`, `(3570)=b`, `(3573)=a`, `(3728)=a`, and `(3733)=a` found that only two small UX gaps remain:

1. **Misleading `미연결 (잡 없음)` header label while idle telemetry is live**: In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js:683`, the host-header connection status reads lock-view `h.status`, which flips to `"connected"` only when wake-driven `RemoteProfile.Connected` is true (`agents-plugin-tool/internal/wslockview/remote.go:172-174` -> `agents-plugin-tool/internal/wsdashboard/lock_view.go:432-433`, defaulting to `"idle"` at `lock_view.go:292`). A live idle telemetry stream never updates this status, so an idle remote host whose telemetry is healthy (`ok`) and whose pool identity is verified still shows `미연결 (잡 없음)` in its card header, while telemetry liveness is only visible on the small metrics chip (`dashboard-locks-view.js:520-538`). The browser fixture pins this old idle rendering with `status: 'disconnected'` (`agents-plugin-tool/internal/wsdashboard/testdata/locks-shared-pools.browser.cjs:34-37`).
2. **Avoidable 1.5s first-open identification delay**: The remote telemetry worker already includes `QueueID` and `DeclaredLanes` in its initial `hello` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_telemetry_cmd.go#L76-L79`), but the stream controller validates and discards `hello`'s `QueueID`/`DeclaredLanes` (`agents-plugin-tool/cmd/ws-mcp/lock_remote_telemetry_stream.go:152-164`) and waits for the first 1.5s tick frame (`lock_remote_telemetry_cmd.go:101-106`) before forwarding pool identity to the daemon.

## Decisions

- `(3728)=a` & `(5464)=a` (confirmed 2026-12-17): Limit this ticket strictly to the two remaining idle-remote UX gaps without duplicating or rewriting the already-landed shared-pool card grouping (`(3568)=a`, `(3570)=b`), job-bar hover/detail/aria attribution (`(3573)=a`), startup-free modal telemetry trigger (`(3733)=a`), or SQLite remote identity cache (`261216-feat-exec-lock-remote-identity-and-idle-elastic-fold`):
  1. When an idle remote host (no active job wake) has a live, healthy (`ok`) telemetry stream, reflect that connected idle state accurately in the Locks host-card header rather than displaying the misleading `미연결 (잡 없음)` label. Keep true disconnected / unreachable / unstarted idle hosts clearly distinct from telemetry-live idle hosts, and update both `ko`/`en` i18n tables and the idle browser fixture (`locks-shared-pools.browser.cjs`).
  2. Propagate the initial `hello` identity (`QueueID`, `DeclaredLanes`, stamped with current `profile_fingerprint`) immediately on telemetry stream handshake instead of discarding it and waiting 1.5s for the first tick frame.
- **Rejected:** Re-drafting or refactoring the already-landed shared-pool card grouping / SQLite identity pipeline; keeping wake-only `미연결 (잡 없음)` wording while live telemetry is active (`(5464)` option b).
- **(5469) — Technical, auto-confirmed from populator decision gap:** Deliver validated hello identity immediately through the fingerprint-fenced identity path without recording a synthetic metrics sample or changing sample-based telemetry health before the first real frame. The current callback couples sample ingestion and `ok` status (`agents-plugin-tool/internal/wsdashboard/lock_metrics_remote.go#L127-L136`); separate the identity-only delivery from those effects. **Rejected:** passing an empty hello-derived sample through the normal sample callback unchanged, because it would fabricate metrics and report successful collection before any sample exists. Handshake verification can make identity live while metrics remain pending; the header follows actual sample health. Exact internal plumbing remains implementation work.
- **(5470)=a — Owner confirmed (2026-12-17):** Use an explicit partial/mixed shared-card header, preserving per-alias error details and keeping connection aggregation separate from all-alias identity freshness. Preserve the existing 15s healthy-sample staleness contract. Precedence: any wake-connected member retains the existing wake-connected header; with no wake-connected member, all healthy => connected-idle, some healthy => partial/mixed, none healthy => the existing unavailable/error/disconnected state with per-alias details. Use existing sample-health evaluation, not a new immediate-disconnect rule. **Rejected:** any-live => fully connected (conceals unavailable aliases); all-live required with no partial state (conceals useful connectivity); encounter-order-dependent first-alias status.
- **(5471)=a — Owner confirmed (2026-12-17):** Exact Korean/English header copy: connected-idle `연결됨 (잡 없음)` / `Connected (no jobs)`; partial/mixed `일부 연결됨 (잡 없음)` / `Partially connected (no jobs)`. These states apply only under (5470), not during hello-only pending metrics under (5469). **Rejected:** `연결됨 (유휴)` / `Connected (idle)` in favor of the existing no-jobs vocabulary.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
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

## Prior Decisions

- 79cadfa6ab (2026-12-16, commit): "Use actual idle telemetry output plus frozen legacy readers to pin optional identity/declaration evidence and ProtocolVersion 1 in both compatibility directions." — bearing: constrains
- 9b3176a3d1 (2026-12-16, commit): "Phase 1 is display-only. The selected timeline bounds match bar clipping so active and intersecting work on any alias or covered slot stays accessible without a separate recency cutoff." — bearing: constrains
- 261215-fix-lock-monitor-unacquired-timing-and-test-wake-isolation (2026-12-15, commit): "Rejected filtering cancelled items out of history or dropping bare-lane slots indiscriminately, which would hide trace records or suppress genuine single-slot/acquired/active observations." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names cmd/ws-mcp/lock_remote_telemetry_stream.go, internal/wsdashboard/lock_view.go, assets/dashboard-locks-view.js and internal/wsi18n/tables/ under agents-plugin-tool/. |
| scope.surface | cross-module | Remote stream identity crosses the controller/daemon boundary; host-card status reaches the frontend. |
| scope.new_public_symbol | unknown | Existing QueueID and DeclaredLanes suffice for identity; the unfinished phase leaves the view-state implementation open. |
| scope.new_type_contract | unknown | Phase 1 permits either Go view state or frontend liveness wiring; a new JSON field is not settled. |
| scope.test_surface | existing | Existing lock_remote_telemetry_stream_test.go, lock_telemetry_test.go and locks-shared-pools.browser.cjs under agents-plugin-tool/. |
| complexity.reuse_points | confirmed | Stream fingerprint stamping, observeLockIdentity and lkTeleHost already exist; lock_identity.go#L52-L88 preserves fencing and delta deduplication. |
| complexity.side_effect_risk | moderate | lock_metrics_remote.go#L127-L136 couples frame ingestion, healthy status and identity observation. |
| risk.correctness | high | A hello-only frame must not create misleading samples or bypass current-generation identity fencing. |
| risk.fit | moderate | Shared-card aggregation, separate identity freshness and eleven-locale parity constrain the status change. |
| risk.test | moderate | Handshake-before-tick, legacy empty identity, error transitions and shared aliases require focused asynchronous coverage. |
| risk.security_or_contract | moderate | Optional v1 identity must retain legacy acceptance and reject stale profile fingerprints. |

## Phases

### Phase 1: Live idle telemetry header status and instant hello identity propagation

1. **Instant `hello` identity propagation**:
   - In `agents-plugin-tool/cmd/ws-mcp/lock_remote_telemetry_stream.go` (around lines 152-164) and its daemon receiver (`agents-plugin-tool/internal/wsdashboard/lock_metrics_remote.go`, `lock_identity.go`), forward/ingest the validated initial `hello` `QueueID` and `DeclaredLanes` (stamped with current `profile_fingerprint`) as soon as handshake completes, rather than discarding them until the first 1.5s tick frame arrives.
   - Ensure fingerprint fencing and pre-`queue_id` empty-field handling match the existing frame path identically. Under (5469), hello-only delivery verifies identity without ingesting a synthetic metrics sample or marking telemetry `ok`; real frames retain the existing sample/health path.
2. **Accurate host-header status when idle telemetry is live**:
   - Wire telemetry stream liveness (when remote telemetry status is live/`ok` for a configured profile with no active job wake) into the Locks host-card view state (`agents-plugin-tool/internal/wsdashboard/lock_view.go` and/or `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js`), updating `agents-plugin-tool/internal/wsi18n/tables/` (`ko.json`, `en.json`, and any other locale tables if required by i18n parity tests) so an idle remote host with a live telemetry stream shows an accurate connected-idle label (not `미연결 (잡 없음)`), while an idle host with no live telemetry (disconnected, failed, or not yet connected) still clearly communicates that state.
   - Apply (5470) to shared-pool card headers independent of alias encounter order: any wake-connected member preserves the existing wake-connected header; otherwise all healthy members => connected-idle, some healthy => partial, none healthy => existing unavailable/error/disconnected behavior with per-alias details. Preserve existing 15s sample freshness and the distinct all-alias identity-freshness rule. Use the exact ko/en labels in (5471), with locale parity maintained.
   - Keep `dashboard-locks-view.js` / `agents-plugin-tool/frontend/src/lock-pool.ts` clean under `npm run --prefix frontend verify` and `agents-plugin-tool/internal/frontendcontract/`.
3. **Verification**:
   - Targeted Go unit tests covering: (a) immediate `hello` `QueueID`/`DeclaredLanes` ingestion without waiting for the first tick frame (including fingerprint mismatch and empty `QueueID` legacy remote cases; assert hello-only delivery creates no metrics sample or `ok` health transition before a real frame), and (b) idle remote host-view status transitioning accurately when telemetry becomes live/`ok` and reverting when telemetry health expires after disconnect/failure, preserving the existing 15s healthy-sample retention. Add explicit merged multi-profile header coverage for all-live, none-live and mixed live/error/pending member states, in both alias encounter orders, using the settled (5470) aggregate and (5471) labels. Verify wake-connected precedence, the existing healthy-sample retention through transport failure until the 15s freshness boundary, and reversion after expiry using controlled time and unified wait criteria.
   - Frontend fast verification gates (commands from `agents-plugin-tool/`): `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py` (or repo asset sync check), `go test ./internal/frontendcontract ./internal/wsi18n ./internal/wsdashboard ./internal/wslockview ./cmd/ws-mcp` (targeted runs), plus targeted browser verification for `internal/wsdashboard/testdata/locks-shared-pools.browser.cjs` (`go test -tags browser -run '^TestLocksTimelineBrowserSharedPools$' ./internal/wsdashboard`; entry point: `agents-plugin-tool/internal/wsdashboard/locks_shared_pools_browser_test.go#L18-L48`) covering both idle-disconnected and idle-telemetry-live states.

### Result (388fec8b7d) - 2026-12-17

The controller now passes the validated hello queue ID and declared lanes to a separate identity callback before reading the first tick. The daemon applies the same fingerprint fence and per-stream memo as sampled frames. A hello alone leaves the sample ring, health, retry state and job view unchanged. Modal demand and the 60-second idle stop remain unchanged.

The header uses the server's per-alias sample health, independent of queue identity freshness and the selected metrics chip. Any wake-connected alias takes precedence. Shared local and remote aliases use the same all, some or none rule, while a standalone local card keeps its online label. The existing metrics patch updates the label and per-alias details in place. All eleven locales have both labels.

T0 remains transparent. The v1 writer at `cmd/ws-mcp/lock_remote_telemetry_cmd.go:76-79,101-105` already sends optional identity. Older controllers ignore it on hello and continue consuming real frames. The new reader at `cmd/ws-mcp/lock_remote_telemetry_stream.go:153-167` accepts an absent queue ID and still handles frames. The existing observer and SQLite reader remain unchanged at `internal/wsdashboard/lock_identity.go:52-88` and `internal/wslockview/identity_cache.go:63-95`. Reopening uses the same stored records without migration.

- Focused Go race checks passed across ws-mcp, wsdashboard, wslockview and wslockremote (230 tests and subtests). Both static Go guards, 218 locale and frontend contract checks, and 47 focused untagged checks passed.
- Frontend build and package asset generation with drift check passed. One existing size warning concerned the unrelated remote-chat bundle. Frontend verify passed with three unrelated optional Chromium tests skipped.
- `TestLocksTimelineBrowserSharedPools` passed in Chromium with the local worktree assets. Dark English and light Korean captures showed the exact partial and connected-idle labels. The fixture also checked pending, disconnected, expiry, wake precedence, error details, routing and layout.
- Deferred by lead under (5464) for separate tracking, the pre-existing graph note `js.lk.tele.jobs.only` at `internal/wsdashboard/assets/dashboard-locks-view.js:668` still says “Collected during jobs only”.
- Full review covered `0048bc6278..388fec8b7d` across correctness, fit, tests and performance. No critical or important findings remained. Fit noted an optional `aliases?: string[]` annotation on the base `LockHost` type. The grouped `PoolHost` already requires string aliases.

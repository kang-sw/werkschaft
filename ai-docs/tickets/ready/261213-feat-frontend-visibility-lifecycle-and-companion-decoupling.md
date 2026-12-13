---
title: "프론트엔드 가시성·활동 임대 라이프사이클 및 옵트인 컴패니언 오버헤드 분리"
parent: 261213-epic-frontend-structural-perf-and-authoring-contract
blocked-by:
  - 261213-feat-frontend-single-scheduler-and-static-contract-gate
related:
  261213-feat-frontend-single-scheduler-and-static-contract-gate: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d46357fffcf25384
sage-review-completeness-reviewed: d46357fffcf25384
---

# Frontend Visibility and Activity-Lease Lifecycle with Opt-In Companion Overhead Decoupling

## Background

In the supplied `Trace-20261213T105627.json.gz` report (20.7s steady-state scrolling; artifact not present in this checkout, so timing totals remain unverified), recurring animation, relay, and hidden/background overlay work accounted for major avoidable main-thread load:
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js:696-803` (`animate()`): **677.72 ms** across 245 calls (~2.77 ms/frame), repeatedly measuring/placing the character (`layoutCtrl.measureCharacter()`) and updating state/effects on every rendered tick even when layout did not change.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-relay.js:251-270,676-689,814` (`publish()`): **87.21 ms** across 23 calls, coupling scroll-triggered context snapshots and full serialization with semantic companion events.
- Hidden scenery while enabled retains scroll/resize/mutation subscriptions (`agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js#L123-L151`); disabling scenery already calls `watch(false)` and disconnects observers (`gal-launch.js#L154-L163`). The tracker document scroll handler unconditionally calls `placeShownMore()` and `insHide()` (`agents-plugin-tool/internal/wsdashboard/assets/tracker-mount.js#L461-L465`). Other closed drawers/popovers remain audit targets, not verified instances.

Owner product decisions explicitly distinguish **hidden/opted-out surfaces** from the **visible opt-in cosmetic 3D avatar**:
- `(3741)=b`: Keep visible low-FPS idle breathing / decorative VRM animation alive when opted in and visible.
- `(3742)=b`: Keep visible opt-in cosmetic VRM animation alive during scrolling ("어차피 아바타는 opt-in 하는 cosmetic 기능이라서 일단 최대한 살려놓으려고 합니다").

## Decisions

- **Preserve visible opt-in cosmetic companion (`(3741)=b`, `(3742)=b`):** Do NOT freeze visible opted-in 3D VRM to 0-FPS static pose while idle or pause visible opted-in VRM motion during pure scrolling. Rejected: freezing idle VRM to static pose or pausing visible VRM motion during scroll.
- **Zero-work invariant for hidden, off-screen, closed, and opted-out surfaces (`(3740)=a`, `ai-docs/manuals/frontend-authoring.md`):** Hidden documents, inactive frames, closed drawers/overlays, off-screen components, and opted-out/hidden VRM states MUST cancel frames/timers, suspend expensive observers and geometry sync, and execute 0 recurring callbacks while preserving semantic state and urgent notifications.
- **Decouple semantic events from dirty-only geometry work:** Separate prompt semantic companion relay events (asks, speech, typing, session/state transitions) from geometry snapshots (refreshed only when visible and layout-dirty), and skip redundant character layout DOM reads in `dashboard-companion-stage.js` when container geometry has not changed.
- **Lifecycle ownership (3751, technical):** A per-document activity-lease registry, delivered as a classic script fragment installed with the per-document scheduler plus a typed TypeScript bridge under `frontend/src/lib/`, owns visibility/activity state for its document (driven by `document.visibilityState`, frame activity, and owner-registered open/closed/on-screen signals). Each surface registers a lease with an explicit release condition and suspends its producers when the lease is inactive. Chosen over a TypeScript-only generated module: classic consumers (`gal-launch.js`, `tracker-mount.js`, `dashboard-companion-stage.js`) need it synchronously, while generated modules load asynchronously via `import("/s/<name>.mjs")` and are optional under no-Node delivery (`frontend-authoring.md` section 2). Pure policy logic used only by TypeScript callers may stay in TypeScript.
- **One gate per closed surface (3765, technical):** `261213-feat-frontend-single-scheduler-and-static-contract-gate` lands first and adds ad-hoc closed/hidden gates to `gal-launch.js` and the tracker scroll listener. This ticket moves those gates onto the activity-lease registry rather than adding a second gate. The Background citation of `tracker-mount.js#L461-L465` as "unconditional" describes pre-scheduler-ticket code, so re-read the landed state before editing.
- **Two lease kinds (3763, technical):** This ticket's leases are *activity leases* (lifecycle: allow recurring work). `261213-feat-frontend-dom-residency-ledger-and-rolling-eviction` adds *protection leases* (residency: keep DOM mounted). Disposing an owner, including through row/topic eviction, releases every activity lease its producers hold. Both registries install at the shared fragment location from 3760 (in `261213-feat-frontend-single-scheduler-and-static-contract-gate`); whichever of the two tickets lands second reconciles the installation point and shared owner identifiers (`open-ask`, `docked`, `terminal`).
- **Relay separation is internal (3752, announced):** "Split relay payloads" means separating semantic-event delivery from dirty-only geometry snapshot scheduling inside the relay. Existing relay message schemas and receivers stay unchanged, per this ticket's T0 decision and the epic compatibility target.
- **Composite gate sequencing (3747, announced):** The composite browser budget gate lands later in `261213-feat-frontend-composite-accumulation-budget-gate`; per `frontend-authoring.md` section 8 this ticket's Result records it as deferred pending that child.
- **Diagnostic snapshot (3756, technical):** Expose per-document active rAF/timer/observer/listener counts per lease owner as a read-only diagnostic snapshot reachable from Playwright page evaluation (no HTTP surface, T0); `261213-feat-frontend-composite-accumulation-budget-gate` consumes it for idle-quiescence assertions.
- **No visible UX change (owner framing, epic):** Suspension applies only to surfaces the user cannot see (hidden, closed, off-screen, opted out). Visible surfaces, including opted-in VRM idle and scroll animation, look and behave unchanged.
- **Compatibility tier: T0 (transparent).** Browser-local lifecycle, observer, and relay scheduling changes preserving existing companion relay message schemas, VRM manifest/rig contracts, and HTTP routes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)

- Binding manuals: `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/release-compatibility.md`.
- Prerequisite `261213-feat-frontend-single-scheduler-and-static-contract-gate`: all remaining geometry reads/writes must flow through the enforced `wsReadPhase`/`wsWritePhase` scheduler and pass the static source contract gate (pending 261213-feat-frontend-single-scheduler-and-static-contract-gate).
- Current stage baseline already gates scheduling on hidden document/character/rail and context loss and clamps `dt` to 200 ms idle / 50 ms active (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js#L696-L735`, `dashboard-companion-stage.js#L791-L803`); the lifecycle work must retain those guards while eliminating remaining producer work.
- Off-screen or hidden suspension must never drop pending asks, speech transitions, errors, or session changes; waking from hidden/off-screen must remeasure once through the shared scheduler and clamp elapsed simulation delta (`dt`) to prevent a catch-up animation burst.
- Routine `go test` and Playwright runs execute on `w5090` via `ws/exec.locked(profile: "w5090", ...)`.

## Prior Decisions

- 029a5fa679 (2026-12-13, commit): "Owner (3740)=a directed unifying the frontend authoring manual and binding all frontend paths so future workers and tickets automatically inherit one authoritative contract." — bearing: supports
- 86203b0d6a (2026-12-10, commit): "Keep pop visibility gates in stage command(), matching speak() for hidden character, rail and document; pop remains independent of body admission" — bearing: constrains
- 261207-bug-companion-state-machine-single-authority-and-transitions (2026-12-07, commit): "Resolve directed motion through one shared clip predicate so command-time breakout admission sees the current runner beat rather than the preceding render frame" — bearing: constrains
- 759e7ca51d (2026-12-06, commit): "Shared tracker now clears timers/composition and publishes reset synchronously through both forwarding paths." — bearing: constrains
- 261122-feat-ws-companion-shell-engine (2026-11-22, commit): "Use shell-owned stage state and one disposable observer for the visible iframe, so changing frames clears companion context without rebuilding the stage." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names dashboard-companion-stage.js, dashboard-companion-relay.js, gal-launch.js and dashboard/whiteboard overlays. |
| scope.surface | cross-module | Lifecycle controls span companion, scenery, tracker and framed documents. |
| scope.new_public_symbol | unknown | No lifecycle export or shared API name is specified; HTTP and relay schemas must remain unchanged. |
| scope.new_type_contract | unknown | Activity-lease interface and ownership boundary are unspecified. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/frontend-companion-vrm-cadence.test.js; frontend-companion-relay-overlay.test.js; testdata/gallery-launch.test.cjs; additional lifecycle test placement is unspecified. |
| complexity.reuse_points | confirmed | Existing wsReadPhase/wsWritePhase in agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout-phase.js#L47-L57; enforced scheduler upgrade is pending the prerequisite. |
| complexity.side_effect_risk | high | Cancelling producers across documents can suppress semantic delivery or prevent wake. |
| risk.correctness | high | Hidden-state cancellation must preserve asks, speech, typing edges and wake delta clamping. |
| risk.fit | moderate | Central lifecycle and relay separation must fit existing shell-owned stage and standalone surfaces. |
| risk.test | high | Zero recurring callbacks and visible animation require deterministic observer/timer coverage plus browser verification. |
| risk.security_or_contract | moderate | T0 requires existing relay payloads and receivers to remain compatible while separating internal work. |

## Phases

### Phase 1: Centralized Visibility/Activity Lifecycle and Companion Overhead Decoupling

1. **Centralized visibility and activity-lease lifecycle:**
   - Introduce explicit visibility/activity lifecycle controls so hidden documents, inactive framed pages, closed drawers/popovers, hidden scenery overlays, and opted-out/rail-hidden companion states cancel timers/rAF loops and suspend expensive `ResizeObserver`/`MutationObserver`/scroll producers cleanly (0 recurring callbacks when inactive/hidden).
   - Use explicit activity leases with deterministic release conditions rather than inferring liveness from repeated DOM mutations.
   - On wake (visibility restored or overlay opened), remeasure once via `wsReadPhase` and clamp elapsed simulation `dt` so resumed animations do not burst.

2. **Decouple companion rendering and relay overhead while preserving visible opt-in animation (`(3741)=b`, `(3742)=b`):**
   - In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js`:
     - Keep visible opted-in low-FPS idle breathing and scroll-time animation alive.
     - Eliminate per-frame redundant DOM layout reads (`layoutCtrl.measureCharacter()` / rect queries) during steady animation ticks: cache character/container geometry from `ResizeObserver` + `wsReadPhase` and mark dirty only on real resize/layout changes, so steady visible VRM ticks perform pure WebGL/canvas animation with 0 forced synchronous layouts.
     - Ensure hidden document, hidden character, invisible rail, opted-out state, and lost WebGL context hard-stop to 0 frames and 0 timers.
   - In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-relay.js`:
     - Internally separate relay work (3752; wire schemas unchanged) into (a) prompt semantic change/event delivery (typing, speech, asks, status, session switches) and (b) dirty-only geometry snapshot refresh (suppressed when invisible or unchanged).
     - Stop pure board scrolling from repeatedly serializing and posting unchanged full companion context snapshots.

3. **Inactive overlay/scenery suspension:**
   - Ensure `gal-launch.js` suspends geometry synchronization, portal updates, and observers completely when scenery is disabled, hidden, or off-screen, refreshing once on visibility/resize/scroll-settle without redundant per-scroll work.
   - Audit closed drawers/popovers in dashboard and whiteboard assets so no closed surface retains active geometry observers or scroll listeners.

4. **Verification:**
   - Add deterministic unit/JS tests verifying:
     - 0 recurring rAF/timer/observer callbacks when document is hidden, companion is opted out/hidden, or scenery/tracker overlays are closed.
     - Visible opted-in VRM stays animated during idle and scrolling (`(3741)=b`, `(3742)=b`) while performing 0 redundant layout DOM reads when geometry is clean.
     - Relay delivers semantic events promptly without re-serializing full unchanged context on pure scroll.
     - Wake after hidden state clamps `dt` and does not drop queued semantic events.
   - Verify static contract gate (pending 261213-feat-frontend-single-scheduler-and-static-contract-gate) + focused JS and Go test suites pass on `w5090`.
   - Record the composite long-lived browser budget gate as deferred pending `261213-feat-frontend-composite-accumulation-budget-gate` (3747).

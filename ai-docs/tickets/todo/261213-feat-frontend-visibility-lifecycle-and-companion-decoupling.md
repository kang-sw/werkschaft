---
title: "프론트엔드 가시성·활동 임대 라이프사이클 및 옵트인 컴패니언 오버헤드 분리"
parent: 261213-epic-frontend-structural-perf-and-authoring-contract
related:
  261213-feat-frontend-single-scheduler-and-static-contract-gate: prerequisite
---

# Frontend Visibility and Activity-Lease Lifecycle with Opt-In Companion Overhead Decoupling

## Background

In `Trace-20261213T105627.json.gz` (20.7s steady-state scrolling), recurring animation, relay, and hidden/background overlay work accounted for major avoidable main-thread load:
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js:696-803` (`animate()`): **677.72 ms** across 245 calls (~2.77 ms/frame), repeatedly measuring/placing the character (`layoutCtrl.measureCharacter()`) and updating state/effects on every rendered tick even when layout did not change.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-relay.js:251-270,676-689,814` (`publish()`): **87.21 ms** across 23 calls, coupling scroll-triggered context snapshots and full serialization with semantic companion events.
- Closed or hidden overlays/drawers (`gal-launch.js`, `tracker-mount.js`, hidden drawers/popovers) continued subscribing to scroll, mutation, or resize work even when not visible.

Owner product decisions explicitly distinguish **hidden/opted-out surfaces** from the **visible opt-in cosmetic 3D avatar**:
- `(3741)=b`: Keep visible low-FPS idle breathing / decorative VRM animation alive when opted in and visible.
- `(3742)=b`: Keep visible opt-in cosmetic VRM animation alive during scrolling ("어차피 아바타는 opt-in 하는 cosmetic 기능이라서 일단 최대한 살려놓으려고 합니다").

## Decisions

- **Preserve visible opt-in cosmetic companion (`(3741)=b`, `(3742)=b`):** Do NOT freeze visible opted-in 3D VRM to 0-FPS static pose while idle or pause visible opted-in VRM motion during pure scrolling. Rejected: freezing idle VRM to static pose or pausing visible VRM motion during scroll.
- **Zero-work invariant for hidden, off-screen, closed, and opted-out surfaces (`(3740)=a`, `ai-docs/manuals/frontend-authoring.md`):** Hidden documents, inactive frames, closed drawers/overlays, off-screen components, and opted-out/hidden VRM states MUST cancel frames/timers, suspend expensive observers and geometry sync, and execute 0 recurring callbacks while preserving semantic state and urgent notifications.
- **Decouple semantic events from dirty-only geometry work:** Separate prompt semantic companion relay events (asks, speech, typing, session/state transitions) from geometry snapshots (refreshed only when visible and layout-dirty), and skip redundant character layout DOM reads in `dashboard-companion-stage.js` when container geometry has not changed.
- **Compatibility tier: T0 (transparent).** Browser-local lifecycle, observer, and relay scheduling changes preserving existing companion relay message schemas, VRM manifest/rig contracts, and HTTP routes.

## Constraints

- Binding manuals: `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/release-compatibility.md`.
- Prerequisite `261213-feat-frontend-single-scheduler-and-static-contract-gate`: all remaining geometry reads/writes must flow through the enforced `wsReadPhase`/`wsWritePhase` scheduler and pass the static source contract gate.
- Off-screen or hidden suspension must never drop pending asks, speech transitions, errors, or session changes; waking from hidden/off-screen must remeasure once through the shared scheduler and clamp elapsed simulation delta (`dt`) to prevent a catch-up animation burst.
- Routine `go test` and Playwright runs execute on `w5090` via `ws/exec.locked(profile: "w5090", ...)`.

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
     - Split relay payloads into (a) prompt semantic change/event delivery (typing, speech, asks, status, session switches) and (b) dirty-only geometry snapshot refresh (suppressed when invisible or unchanged).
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
   - Verify static contract gate + focused JS and Go test suites pass on `w5090`.

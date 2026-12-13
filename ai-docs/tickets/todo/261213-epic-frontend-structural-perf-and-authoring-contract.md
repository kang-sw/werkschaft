---
title: "프론트엔드 구조적 성능 개편 및 단일 저작 계약 에픽"
sage-review-design: required
---

# Frontend Structural Performance Reform and Unified Authoring Contract

## Scope

Break the recurring frontend "measure -> fix -> relapse" cycle across `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, and `agents-plugin-tool/internal/wswhiteboard/assets/` by establishing enforceable runtime contracts, bounded long-lived DOM residency, visibility/activity lifecycle discipline, and automated static + composite browser regression gates.

Foundation already merged on `develop` (`029a5fa679`):
- Created canonical `ai-docs/manuals/frontend-authoring.md` bound via `AGENTS.md` `### Implementation Conventions` to all three frontend trees and `agents-plugin-tool/internal/wsdashboard/generated_assets.go`.
- Corrected the historical reversed read/write phase order in `ai-docs/manuals/performance.md`, converted `ai-docs/manuals/frontend-typescript.md` into a link-only redirect, and cross-linked `dashboard-style.md` and `live-ui-workflow.md`.

Root causes established by evidence (10:56 Chrome trace `Trace-20261213T105627.json.gz`, git archaeology, and fresh headless Playwright census of `/s/eaterybotanicalsnifffreeness`):
1. **Opt-in scheduler bypass:** Only 33 `wsReadPhase` sites (0 in TypeScript) vs 151 `requestAnimationFrame`, 71 `ResizeObserver`, 86 `MutationObserver`, and 22+ capturing `scroll` registrations; later features (`gal-launch.js`, `live-producers.ts`, closed `tracker-mount.js`, independent `dashboard-board-gesture.js`, write-inside-read `wswhiteboard/assets/rail.js`) triggered 773.7 ms across 748 forced synchronous layouts during scrolling.
2. **Long-lived ~10x DOM accumulation:** Fresh session load holds 18,776 connected nodes (16,491 post-scroll) + 3,207–4,763 detached `virtualStore` nodes (~22k total across 5–6 frames), whereas a long-lived interactive tab accumulated 188,687 total renderer nodes (~9–10x growth) because collapsed topics hoard detached DOM in `virtualStore`, `wswhiteboard/assets/stream.js` never evicts admitted rows, `dashboard-conversation.js` skips 150-entry eviction when unpinned, and generous exemptions bypass nominal caps.
3. **Narrow regression coverage:** Existing `swap-layouts.browser.cjs` only gates 5 forced layouts during session swap in the session document, with no fail-closed static source check and no long-lived traversal/scroll composite budget gate.

## Non-Scope

- Backend Go daemon storage, holder/daemon socket lock contention, and `exec-job` output spilling (tracked in separate tickets such as `261213-feat-holder-daemon-lock-scope-and-socket-split` and `exec-job-lazy-history`).
- Standalone `site/remote/` static site or Go-literal static HTML viewers outside the three bound frontend trees.
- Removing or disabling the opt-in 3D VRM companion cosmetic animation while visible and opted in (explicitly preserved per owner decisions `(3741)=b` and `(3742)=b`).
- Rewriting all existing classic IIFE dashboard/whiteboard JS files into TypeScript.

## Child Tickets

- `261213-feat-frontend-single-scheduler-and-static-contract-gate` - Foundation: enforce per-document `wsReadPhase`/`wsWritePhase` contract + TS `LayoutScheduler` bridge + dev-mode phase assertions + fail-closed static source contract test across all 3 frontend trees + migrate the 5 verified bypasses (`gal-launch.js`, `live-producers.ts`, `tracker-mount.js`, `dashboard-board-gesture.js`/`dashboard-board-scroll.js`, `wswhiteboard/assets/rail.js`). (`todo/`, no code prerequisite)
- `261213-feat-frontend-dom-residency-ledger-and-rolling-eviction` - Per-document residency ledger (connected DOM, detached cache, bytes, reasoned protection leases), scalar collapsed-topic rehydration replacing detached DOM hoarding, bidirectional rolling eviction for whiteboard history and unpinned conversation, and frame-cap integration. (`todo/`, prerequisite: `261213-feat-frontend-single-scheduler-and-static-contract-gate`)
- `261213-feat-frontend-visibility-lifecycle-and-companion-decoupling` - Visibility/activity lifecycle suspending hidden/closed/off-screen surfaces to 0 callbacks, while preserving visible opted-in 3D VRM idle/scroll animation and stripping redundant character measurements and full-context scroll relay serialization. (`todo/`, prerequisite: `261213-feat-frontend-single-scheduler-and-static-contract-gate`)
- `261213-feat-frontend-composite-accumulation-budget-gate` - End-to-end composite Playwright budget test exercising long-lived history traversal, bidirectional scroll, opted-in & opted-out companion, scenery, docked panel, and A -> B -> A switching, enforcing connected DOM plateau, detached cache = 0, steady pure-scroll forced layouts = 0, duration caps, and idle quiescence. (`todo/`, prerequisites: all 3 children above)

## Cross-Child Decisions

- **Unified authoring contract (`(3740)=a`, merged `029a5fa679`):** All children conform to `ai-docs/manuals/frontend-authoring.md` (`Read -> Compute -> Write` phase order, bounded residency, visibility zero-work, mandatory static and composite browser gates).
- **Live-source iteration (`(3739)=a`):** FE-only structural changes may be verified interactively via `/api/dev/live-source` on a worktree matching the live daemon commit, keeping Go structs/templates compatible.
- **Opt-in cosmetic companion preservation (`(3741)=b`, `(3742)=b`):** Visible opted-in 3D VRM low-FPS idle breathing and scroll-time animation remain alive. Rejected: freezing visible opted-in VRM to static 0-FPS idle or pausing visible VRM motion during scroll. Still enforce 0 callbacks when hidden, off-screen, rail-invisible, or opted out, and eliminate all avoidable forced layouts and redundant DOM/relay work around visible VRM.
- **Bidirectional off-screen DOM eviction (`(3743)=a`):** Evict off-screen whiteboard history and unpinned conversation DOM bidirectionally to prevent long-lived 10x accumulation; full-history text search is provided via application search rather than keeping all historical DOM mounted for browser `Ctrl+F`. Rejected: retaining all historical DOM forever.
- **Protected-residency exhaustion policy (`(3744)=a`):** Never silently destroy active editing, IME composition, text selection, unsaved drafts, or open asks; when protected residency fills the ceiling, pause auto-expanding new optional content and expose a manual load affordance. Rejected: silently auto-collapsing user-docked panels to enforce caps.
- **Compatibility target (`T0`):** All children remain browser-local and preserve existing HTTP endpoints, relay payloads, generated-asset optional delivery (no-Node Go builds), and persisted session state. Each child must verify T0 directional compatibility against source before merge.

## Completion Criteria

- Done: All 4 child tickets land on `develop`, the fail-closed static source contract test passes under standard `go test` and `npm test`, the composite long-lived accumulation browser gate passes with baseline-calibrated constants on `w5090`, and a live Chrome trace confirms steady-state pure-scroll forced layouts drop to ~0 and long-lived DOM plateaus.
- Dropped: Superseded by an explicit owner-approved architectural replacement.
- Deferred: Extending `frontend-authoring.md` binding and static checks to standalone `site/remote/` or Go-literal static viewers outside the three dashboard/whiteboard/TS trees.

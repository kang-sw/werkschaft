---
title: "프론트엔드 구조적 성능 개편 및 단일 저작 계약 에픽"
sage-review-design: completed
sage-review-design-reviewed: d5b9c3fb1fba4f4e
completed: 2026-12-25
---

# Frontend Structural Performance Reform and Unified Authoring Contract

## Scope

Break the recurring frontend "measure -> fix -> relapse" cycle across `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, and `agents-plugin-tool/internal/wswhiteboard/assets/` by establishing enforceable runtime contracts, bounded long-lived DOM residency, visibility/activity lifecycle discipline, and automated static + composite browser regression gates.

Foundation already merged on `develop` (`029a5fa679`):
- Created canonical `ai-docs/manuals/frontend-authoring.md` bound via `AGENTS.md` `### Implementation Conventions` to all three frontend trees and `agents-plugin-tool/internal/wsdashboard/generated_assets.go`.
- Corrected the historical reversed read/write phase order in `ai-docs/manuals/performance.md`, converted `ai-docs/manuals/frontend-typescript.md` into a link-only redirect, and cross-linked `dashboard-style.md` and `live-ui-workflow.md`.

Reported measurements (10:56 Chrome trace `Trace-20261213T105627.json.gz`, git archaeology, and fresh headless Playwright census of `/s/eaterybotanicalsnifffreeness`); the raw trace and census are not archived under `ai-docs/`, so their numeric results remain unverified here:
1. **Opt-in scheduler bypass:** Current source has 55 `wsReadPhase` identifier occurrences (0 in TypeScript) vs 241 `requestAnimationFrame`, 163 `ResizeObserver`, and 162 `MutationObserver` occurrences. Census: recursive `.js`/`.ts` files under the three bound frontend source trees (`frontend/src/` for TypeScript), excluding `.test.` files and `generated/`; these are textual occurrences, not call-site counts. The reported trace attributes 773.7 ms across 748 forced synchronous layouts during scrolling to later features (`gal-launch.js`, `frontend/src/lib/companion-state-machine/live-producers.ts`, closed `tracker-mount.js`, independent `dashboard-board-gesture.js`, write-inside-read `wswhiteboard/assets/rail.js`).
2. **Long-lived ~10x DOM accumulation:** Fresh session load reportedly holds 18,776 connected nodes (16,491 post-scroll) + 3,207–4,763 detached `virtualStore` nodes (~22k total across 5–6 frames), whereas a long-lived interactive tab reportedly accumulated 188,687 total renderer nodes (~9–10x growth). Source confirms collapsed topics retain detached children (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js#L161-L194`), admitted history rows are never evicted (`agents-plugin-tool/internal/wswhiteboard/assets/stream.js#L1-L3`), and conversation eviction is conditional on bottom-following `pin` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js#L306-L327`, `#L395`, `#L422`). These support the retention diagnosis without independently proving the reported growth ratio.
3. **Narrow regression coverage:** Existing `agents-plugin-tool/internal/wsdashboard/testdata/swap-layouts.browser.cjs` gates 5 forced layouts during session swap in the session document. The fail-closed static source check and long-lived traversal/scroll composite budget gate are required additions (pending 261213-feat-frontend-single-scheduler-and-static-contract-gate; pending 261213-feat-frontend-composite-accumulation-budget-gate), not delivered by the manual merge.

## Prior Decisions

- 029a5fa679 (2026-12-13, commit): "Owner (3740)=a directed unifying the frontend authoring manual and binding all frontend paths so future workers and tickets automatically inherit one authoritative contract." — bearing: constrains
- 02988af148 (2026-12-13, commit): "Fix review finding I1: final text may differ from every streamed snapshot, so hash equality cannot establish a handoff." — bearing: constrains
- 6ade36e2c8 (2026-12-13, commit): "Documentation only: preserve native performance rules and visual/live-source procedures; specify required regression gates without claiming runtime implementation." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Three frontend trees plus generated_assets.go; implementation belongs to four children. |
| scope.surface | cross-module | Dashboard, whiteboard, TypeScript bridge and browser test integration. |
| scope.new_public_symbol | unknown | Browser-local scheduler bridge planned; final exported symbols remain child implementation detail. |
| scope.new_type_contract | yes | Typed LayoutScheduler bridge required by frontend-authoring.md section 3 and scheduler child. |
| scope.test_surface | new-files | New static contract and composite browser gates required; existing testdata/swap-layouts.browser.cjs retained. |
| complexity.reuse_points | confirmed | Existing wsReadPhase/wsWritePhase scheduler in agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout-phase.js. |
| complexity.side_effect_risk | high | Eviction and suspension affect drafts, selection, IME, asks and reading anchors. |
| risk.correctness | high | Cross-document scheduling, stale rehydration and protected residency must preserve interactions. |
| risk.fit | moderate | Four children share runtime contracts and baseline-calibrated ceilings. |
| risk.test | high | Composite fixture and static source analysis are not yet implemented. |
| risk.security_or_contract | moderate | T0 target requires preserving relay schemas, endpoints, persisted state and no-Node delivery. |

## Non-Scope

- Backend Go daemon storage, holder/daemon socket lock contention, and `exec-job` output spilling (lock contention tracked in `261213-feat-holder-daemon-lock-scope-and-socket-split`; `exec-job-lazy-history` is an unresolved shorthand, not a resolvable ticket stem: ticket query including done/dropped finds mentions only in the holder ticket and this epic).
- Standalone `site/remote/` static site or Go-literal static HTML viewers outside the three bound frontend trees.
- Removing or disabling the opt-in 3D VRM companion cosmetic animation while visible and opted in (explicitly preserved per owner decisions `(3741)=b` and `(3742)=b`).
- Rewriting all existing classic IIFE dashboard/whiteboard JS files into TypeScript.

## Child Tickets

- `261213-feat-frontend-single-scheduler-and-static-contract-gate` - Foundation: enforce per-document `wsReadPhase`/`wsWritePhase` contract + TS `LayoutScheduler` bridge + dev-mode phase assertions + fail-closed static source contract test across all 3 frontend trees + migrate the 5 verified bypasses (`gal-launch.js`, `live-producers.ts`, `tracker-mount.js`, `dashboard-board-gesture.js`/`dashboard-board-scroll.js`, `wswhiteboard/assets/rail.js`). (`.done/`, no code prerequisite)
- `261213-feat-frontend-dom-residency-ledger-and-rolling-eviction` - Per-document residency ledger (connected DOM, detached cache, bytes, reasoned protection leases), scalar collapsed-topic rehydration replacing detached DOM hoarding, bidirectional rolling eviction for whiteboard history and unpinned conversation, and frame-cap integration. (`.done/`, prerequisite: `261213-feat-frontend-single-scheduler-and-static-contract-gate`)
- `261213-feat-frontend-visibility-lifecycle-and-companion-decoupling` - Visibility/activity lifecycle suspending hidden/closed/off-screen surfaces to 0 callbacks, while preserving visible opted-in 3D VRM idle/scroll animation and stripping redundant character measurements and full-context scroll relay serialization. (`.done/`, prerequisite: `261213-feat-frontend-single-scheduler-and-static-contract-gate`)
- `261213-feat-frontend-composite-accumulation-budget-gate` - End-to-end composite Playwright budget test exercising long-lived history traversal, bidirectional scroll, opted-in & opted-out companion, scenery, docked panel, and A -> B -> A switching, enforcing connected DOM plateau, detached cache = 0, steady pure-scroll forced layouts = 0, duration caps, and idle quiescence. (`.done/`, prerequisites: all 3 children above)

## Cross-Child Decisions

- **Unified authoring contract (`(3740)=a`, merged `029a5fa679`):** All children conform to `ai-docs/manuals/frontend-authoring.md` (`Read -> Compute -> Write` phase order, bounded residency, visibility zero-work, mandatory static and composite browser gates).
- **Live-source iteration (`(3739)=a`):** FE-only structural changes may be verified interactively via `/api/dev/live-source` on a worktree matching the live daemon commit, keeping Go structs/templates compatible.
- **Opt-in cosmetic companion preservation (`(3741)=b`, `(3742)=b`):** Visible opted-in 3D VRM low-FPS idle breathing and scroll-time animation remain alive. Rejected: freezing visible opted-in VRM to static 0-FPS idle or pausing visible VRM motion during scroll. Still enforce 0 callbacks when hidden, off-screen, rail-invisible, or opted out, and eliminate all avoidable forced layouts and redundant DOM/relay work around visible VRM.
- **Bidirectional off-screen DOM eviction (`(3743)=a`):** Evict off-screen whiteboard history and unpinned conversation DOM bidirectionally to prevent long-lived 10x accumulation; full-history text search is provided via application search rather than keeping all historical DOM mounted for browser `Ctrl+F`. Rejected: retaining all historical DOM forever.
- **Protected-residency exhaustion policy (`(3744)=a`):** Never silently destroy active editing, IME composition, text selection, unsaved drafts, or open asks; when protected residency fills the ceiling, pause auto-expanding new optional content and expose a manual load affordance. Rejected: silently auto-collapsing user-docked panels to enforce caps.
- **Composite gate sequencing (3747):** Only `261213-feat-frontend-composite-accumulation-budget-gate` delivers the composite browser budget gate; earlier children record it as deferred pending that child, per `frontend-authoring.md` section 8. Numeric residency, duration, and visible-animation budgets are calibrated and frozen there (3757). Runtime residency ceilings are owned by `261213-feat-frontend-dom-residency-ledger-and-rolling-eviction` (3748).
- **Diagnostic snapshot contract (3756):** The residency-ledger and lifecycle children expose read-only per-document diagnostic snapshots (ledger counters/leases; active callback counts per lease owner) reachable through Playwright page evaluation, with no HTTP surface. The composite gate consumes them.
- **Runtime primitive delivery (3751, 3753):** The per-document runtime primitives that classic assets consume synchronously (scheduler, residency ledger, activity-lease registry) ship as classic script fragments with typed TypeScript bridges under `frontend/src/lib/`. Pure policy logic used only by TypeScript callers stays in TypeScript. Rejected: TypeScript-only generated modules for these primitives, because generated modules load asynchronously via `import("/s/<name>.mjs")` and are optional under no-Node delivery (`frontend-authoring.md` section 2).
- **Shared fragment location and lease kinds (3760, 3763):** The scheduler fragment, residency ledger, and activity-lease registry live in `agents-plugin-tool/internal/wswhiteboard/assets/` (`wsdashboard` imports `wswhiteboard`; `go:embed` cannot cross packages). The residency child owns *protection leases* (keep DOM mounted); the lifecycle child owns *activity leases* (allow recurring work). Owner disposal, including eviction, releases both. Whichever of the two lands second reconciles the installation point and shared owner identifiers. The lifecycle child moves the scheduler child's ad-hoc closed-surface gates onto activity leases (3765).
- **Eviction granularity (`(3749)=c`):** This track releases DOM/memory only for items that have fully left the viewport. Progressive bounding or internal chunking of a single giant row/body is out of scope.
- **No visible UX change (owner framing after `(3749)=c`):** This track closes every scheduler, residency, and hidden-listener bypass and enforces the unified manual through static and browser gates. It pushes as far as possible WITHOUT changing visible UX. Visible opted-in VRM stays as is (`(3741)=b`, `(3742)=b`), and there is no giant-row internal chunking (`(3749)=c`). `(3744)=a` is a rare ceiling safety guard: its pause and manual-load affordance appear only when protected residency actually exhausts the ceiling, never in normal views. Any child change that would alter visible behavior in a normal view is out of scope. One owner-settled exception (`(3743)=a`): browser `Ctrl+F` no longer finds evicted history; application search covers it, so no child keeps history mounted to preserve `Ctrl+F`. Restoring evicted content must be invisible: synchronous, ahead of the viewport, with no new loading state or visible placeholder (3776).
- **Compatibility target (`T0`):** All children remain browser-local and preserve existing HTTP endpoints, relay payloads, generated-asset optional delivery (no-Node Go builds), and persisted session state. Each child must verify T0 directional compatibility against source before merge.

## Completion Criteria

- Done: All 4 child tickets land on `develop`, the fail-closed static source contract test passes under standard `go test` and `npm run verify` (3775), the composite long-lived accumulation browser gate passes with baseline-calibrated constants on `w5090`, and an owner-captured live Chrome trace (handed off by `261213-feat-frontend-composite-accumulation-budget-gate`, not a worker precondition) confirms steady-state pure-scroll forced layouts drop to ~0 and long-lived DOM plateaus.
- Dropped: Superseded by an explicit owner-approved architectural replacement.
- Deferred: Extending `frontend-authoring.md` binding and static checks to standalone `site/remote/` or Go-literal static viewers outside the three dashboard/whiteboard/TS trees.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Outcome

- 2026-12-25: All four child tickets listed under Child Tickets (single-scheduler/static-contract gate, DOM residency ledger, visibility lifecycle, composite accumulation budget gate) are in `.done/` on develop. Owner (7565)=a waived/confirmed the remaining owner-captured live Chrome trace acceptance criterion; the static contract and composite browser gates stand as the delivered regression coverage. Closing the epic as done.


## Resolution (2026-12-25)

Owner (7565)=a: all 4 listed children landed in .done/ and Owner waived/confirmed the remaining live Chrome trace criterion.

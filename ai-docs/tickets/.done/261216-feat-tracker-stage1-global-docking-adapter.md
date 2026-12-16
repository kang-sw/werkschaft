---
title: "트래커 1단계 전역 도킹 어댑터와 컨테이너 반응형 전환"
parent: 261216-epic-global-panel-drawer-docking
blocked-by: 261216-feat-bgal-global-docking-contract-and-lifecycle
related:
  261216-feat-ext-chat-mail-hub-multi-instance-docking: parallel Extension adapter consuming the same shared contract
  261216-feat-tracker-stage2-multi-store-docking: Stage 2 simultaneous per-store docking refactor
  261216-feat-bgal-global-2d-split-layout-and-compat: Stage 2 shared split layout and compatibility
  261216-feat-global-docking-cross-track-verification: Stage 2 cross-track verification
  261213-feat-frontend-composite-accumulation-budget-gate: soft aggregate residency and idle budget coordination
  261210-feat-electron-ctrl-r-card-routing: soft active-card reload routing coordination
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 458c5f4e59a910af
sage-review-completeness-reviewed: 458c5f4e59a910af
completed: 2026-12-17
---

# Tracker Stage 1 global docking adapter

## Background

Implement the Tracker adapter for Stage 1 of `261216-epic-global-panel-drawer-docking`: a single global `#bgal` card with an in-card store switcher and bidirectional Dock↔Float transfer of the existing live Tracker view. Users keep the active store, tab, filters, scroll, and drafts across host changes and session switching.

Authority is the supplied Extension lead whiteboard's owner-confirmed (111)–(118). Shared core behavior belongs to `261216-feat-bgal-global-docking-contract-and-lifecycle`; this adapter consumes its landed contract. The parent Epic is present in `todo/` at `ai-docs/tickets/todo/261216-epic-global-panel-drawer-docking.md`; its confirmed (119)–(121) and Cross-Child Invariants also govern this adapter, including the single dashboard document/window transfer boundary.

## Decisions

- (111)=a, (112)=a, (113)=a: global cross-session cards, shared Tracker/External Chat/External Mail docking contract, two implementation tracks, gallery `+` plus drawer Dock/Pop-out entry points, and one live owner per target. Duplicate launches focus the existing owner; transfer preserves drafts and scroll through a live controller/DOM handoff.
- (114)=a, (117)=a: `kind: "tracker"` reserves canonical `{store_id}` in existing `data` from Day 1. The shared contract matches `(kind, target_id)`, with Tracker `target_id` derived from `store_id`, not a display label, session/workspace key, or singleton sentinel. Stage 1 permits one docked Tracker card and switches stores inside it. Stage 2 child `261216-feat-tracker-stage2-multi-store-docking` owns simultaneous multi-store docking and the full renderer refactor.
- (115)=a and (108): use container-width responsive stepping through `ResizeObserver` / container queries, never `window.innerWidth`. Narrow ~350–540px is 1-pane drill-down; ~640px docked width is a primary layout target.
- (116)=a: global 1-page Stage 1 is Backend T0 / Overall T1 patch-safe with no schema bump. Global 2D split and persistence compatibility are Stage 2 in `261216-feat-bgal-global-2d-split-layout-and-compat`.
- (118)=a: parallel handoff now; Extension service adapters remain owned by `261216-feat-ext-chat-mail-hub-multi-instance-docking`, blocked on the same core child.

- (5310)=a [technical], owner confirmed ("ok"): adapters own detach/attach hooks carrying the live controller and DOM handle; the core owns transfer commit/rollback. This keeps adapter state ownership separate from persistence and destination ownership while preserving drafts, scroll, and producers. Rejected: a single adapter-owned transfer hook managing both destinations and rollback.
- (5311)=a [policy], owner confirmed ("a"): launching another Tracker store while the Stage 1 singleton card is open focuses that card and switches to the explicitly requested store, preserving each store's transient view state, including drafts and scroll. The singleton cap and canonical `store_id` remain unchanged. Rejected: option (b), focusing the singleton without switching stores and requiring the in-card switcher.

## Source grounding

Revalidated against HEAD `01494e6518ff559cc30e6c5de6fc8faf2db04d54` on 2026-12-16 (original inspection: `11412c2fcfe18e749192b221079ddc6316215afc`). Asset paths below share `agents-plugin-tool/internal/wsdashboard/assets/`; locate by symbols instead of treating line numbers as edit instructions.

- `tracker-drawer-views.js:272–291` documents shown-tab rendering and derives `layoutOf()` from `window.innerWidth`. A narrow docked card in a wide window therefore chooses the wrong layout. Replace viewport coupling with the actual mounted Tracker container.
- `tracker-mount.js:61–77` constructs drawer/page/frame/overlay hosts. `:117–149` has existing `trackerSurfaceOpen`, `trackerActivity`, and `installTrackerLeases` for scroll, drawer observer, and wiki-frame placement; active predicates currently know drawer/page/window/popovers, not the new global host. `:633–649` contains window-resize handling and installs handle/drawer resize observers; `:840` is the mount boundary.
- `tracker-view-helpers.js:50–62` owns shared `ui` state including store page and per-tab seen signatures. Preserve state ownership when moving the view; adding a second renderer around the same singleton globals is not multi-instance support.
- `tracker.js:10–11,113–130,134–137` documents store identity, registry/hidden-store adapter methods, and one renderer `onChange(fn)` subscription. Extend the existing boundary through the shared contract rather than inventing a parallel store/SSE owner.
- `dashboard-tracker.js:296–367` reads store list/projections, distinguishes hidden stores, delays heavy view reads while the shell is held, and coordinates concurrent store reads. `:438–441` exposes registry methods. Respect this semantic/store ownership while suspending hidden renderer work.
- Shared gaps are grounded in `cards-gallery-global.js:216–229,478–483` (shown without hidden), `:685–747` (destructive demotion), and `dashboard-panel-freeze.js:2–8` (projection-only freeze leaving ingestion and stores active).

Useful searches: `rg -n 'layoutOf|trackerSurfaceOpen|trackerActivity|installTrackerLeases|function mount' agents-plugin-tool/internal/wsdashboard/assets/tracker*.js`; `rg -n 'tkReadAll|onChange|tkNotify|tkOrder' agents-plugin-tool/internal/wsdashboard/assets/dashboard-tracker.js`.

### Compatibility evidence

This adapter writes only canonical `data: {store_id}` through the existing panel API; no schema or tracker event changes. The core child carries the complete source-backed directional sheet. At the inspected HEAD, `agents-plugin-tool/internal/wsdashboard/global_panels.go:57–65,737–766,1010–1080` accepts and writes raw custom-kind data; `:264–300,179–184,212–238` reads/projects retained metadata; `:396–410,456–479` retains fallback raw field maps at schema version 1; `:833–839,1083–1164` preserves existing data during metadata-only rewrites and retains explicit custom objects. Reopening the new adapter reads the original store identity without migration or reconstruction: Backend T0.

The baseline frontend's `cards-gallery-global.js:356–375,421–449` renders unregistered kinds as unavailable placeholders without automatically deleting or rewriting their records. Returning to a frontend with the Tracker adapter remounts retained data: frontend T1, Overall T1 patch-safe. Keep the schema version at 1 (`global_panels.go:31`); future-schema refusal at `:186–188,461–462` is outside Stage 1. Revalidate the verdict against final changed reader/writer paths; do not generalize to uninspected old binaries.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

Read `ai-docs/manuals/frontend-authoring.md`, `dashboard-style.md`, `live-ui-workflow.md`, `release-compatibility.md`, and `testing.md`, plus matching AGENTS implementation manuals (`shipped-surface-boundary.md`, `performance.md`). New typed frontend logic follows the TypeScript/build boundary.

Use document scheduler Read → Compute → Write phases and ResizeObserver snapshots; observers/listeners record intent, and keyed writes preserve focus/IME/selection, drafts, and reading anchors. Keep retained DOM/data and protection leases bounded. Hidden/closed/off-screen renderers suspend expensive observers, recurring work, geometry, and their own producer subscriptions; shared semantic state/urgent notification delivery must remain correct. `WsPanelFreeze` alone does not meet this contract.

This child consumes the core's finalized `focusOrCreateGlobal`, `createGlobalPanel`, `removeGlobalPanel`, live transfer hooks, and symmetric `shown(handle)` / `hidden(handle)` with explicit producer-lease handling (pending 261216-feat-bgal-global-docking-contract-and-lifecycle). Do not add separate destructive transfer or ownership logic. Preserve existing history/remote restrictions and draft close guards. UI uses existing borderless tonal tokens and accessible controls.

No simultaneous multi-store cards, global 2D split/layout persistence, backend schema bump, or Extension adapter work. Keep existing standalone/page/drawer Tracker behavior working. Soft budget and Ctrl-R tickets coordinate aggregate residency and active-card routing; they are not landing prerequisites.

## Prior Decisions

- 2e8c2d6d (2026-12-16, commit): "Owner sign-off (5310)=ok, (5311)=a, 0 ODQ" — bearing: supports
- 261216-epic-global-panel-drawer-docking (2026-12-16, Decisions): "Scope live single-owner controller transfer and focus-existing to one dashboard document/window" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/tracker-mount.js, tracker-drawer-views.js, tracker-view-helpers.js, dashboard-tracker.js and shared gallery adapter integration |
| scope.surface | cross-module | Tracker renderer, semantic store adapter and global gallery host registration/lifecycle |
| scope.new_public_symbol | yes | New tracker kind adapter with detach/attach and shown/hidden hooks consumed by shared gallery; exact signatures pending core handoff |
| scope.new_type_contract | yes | Live controller/DOM handle and producer-lease hooks cross the Tracker/gallery boundary under confirmed 5310 |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/frontend-tracker-harness.test.js, tracker_draft.test.js and tracker_projection_adapter.test.js exist; Phase 1 adds focused coverage without naming new test files |
| complexity.reuse_points | confirmed | tracker-mount.js#L125-L149 activity leases, tracker.js#L134-L137 onChange subscription and cards-gallery-global.js#L216-L229 registry |
| complexity.side_effect_risk | high | Live host/store changes can lose drafts or duplicate renderer subscriptions and producer leases |
| risk.correctness | high | Singleton store switching, asynchronous rollback, unavailable targets and session changes must retain one usable owner |
| risk.fit | high | Existing singleton UI and drawer/page activity predicates require integration with an unlanded shared ownership contract |
| risk.test | high | VM coverage cannot alone establish live DOM identity, IME/focus, off-screen quiescence and container-only responsive behavior |
| risk.security_or_contract | moderate | Canonical store identity and retained custom data must preserve history/remote restrictions and Backend T0 / Overall T1 with schema version 1 |

## Phases

### Phase 1: Integrate the singleton Tracker view with global ownership

Depends on the landed Result and adapter handoff of `261216-feat-bgal-global-docking-contract-and-lifecycle` (pending 261216-feat-bgal-global-docking-contract-and-lifecycle). Preparation on Tracker internals may proceed in parallel; no private competing core API. Consume the confirmed shared (5310) detach/attach hooks with core-owned transfer commit/rollback and (5311) another-store launch policy.

Register `kind: "tracker"` with canonical `data: {store_id}`, the dynamic gallery `+` picker, and the shared focus/create/remove boundary. Add drawer Dock and docked-card Float/Pop-out entry points; both move the same live controller/DOM. Enforce one docked global Tracker card, with an in-card store switcher reflecting the canonical active store. Persist the selected identity in existing `data` without dropping unrelated fields; retain store-specific transient state when switching. Repeated same-target launches focus the owner; another-store launches focus the singleton and switch to the explicitly requested store while preserving each store's drafts/scroll and the singleton cap, per confirmed (5311).

Preserve active store/tab/filter/scroll/drafts, focus/IME/selection, and reading anchors through Dock↔Float, session switching, and in-card store switching. A cancelled or failed transfer leaves a usable original owner with no duplicate renderer, subscription, orphaned DOM, or silent draft discard. Unavailable stores leave persisted card identity intact as an unavailable placeholder; dynamic picker entries track target availability through the shared contract.

Make `layoutOf()` derive stepping from the actual current host's container width. At ~350–540px offer one-pane list/detail drill-down with a usable back path and preserved selection/draft state; at ~640px keep the primary card layout usable without viewport-based overflow. Recompute on host transfer and container resize even if the browser window stays wide. Use observer snapshot reads and scheduled writes, not synchronous layout queries in mutation/write callbacks.

Wire symmetric shown/hidden and explicit renderer producer leases through the existing Tracker surface/activity predicates. A shown global host counts as active; an inactive/off-screen/hidden global card does not keep expensive renderer work alive merely because it remains docked. Hidden→shown resumes once and reconciles fresh data; final removal/disposal releases owned observers/listeners/jobs/subscriptions. Keep semantic ingestion and urgent notifications correct for other Tracker surfaces and shared owners.

Acceptance and verification:

- Focused unit/VM tests cover picker→global and drawer→global creation, same-target focus, another-store launch per (5311), singleton cap, in-card store switching and canonical store_id persistence, unavailable-store placeholder/recovery, and global ownership across session changes.
- Live transfer tests assert the same controller and DOM in both directions and retained store/tab/filter/drafts/scroll. Include cancellation, failure, stale async completion, repeated cycles, focus/IME, and no duplicate renderer or subscription.
- Lifecycle/lease tests cover global shown/hidden, document visibility, off-screen host, Float, close, and remaining standalone/drawer/page consumers. Measure no hidden renderer recurring/geometry work and balanced lease/subscription release/resume; shared semantic updates still arrive correctly.
- Responsive cases keep a wide browser viewport while changing only the Tracker container through ~350, ~540, and ~640px. Verify 1-pane drill-down/back behavior and state retention, then transfer and resize again. Check standalone/drawer/page regressions and both themes.
- Run `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py`, `go test ./internal/frontendcontract/...`, and affected short Tracker unit/VM/Go tests from `agents-plugin-tool/`. Use configured execution/offload through `exec.locked` with host-neutral commands. Use unified condition-based test waits and inherited budgets.
- Follow the live UI workflow to prepare/build and capture visual checks; trigger live-source swap only with owner authorization. Target browser cases to responsive/transfer/lifecycle contracts where required; omit broad unfiltered browser sweeps and record omissions. Record final compatibility evidence and quantitative lease/residency observations in the Result; Stage 2 cross-track verification stays in its own child.

### Result (1f15dc2bcb) - 2026-12-17

The dashboard now registers one Tracker card with the shared global docking controller as stores become available. The gallery picker and drawer use the same live sheet. Explicit launches switch the singleton to the requested store. Each store retains its own tab, filters, scroll anchor, selection and drafts. Modals stay bound to their original store during catalog changes, and withdrawn stores cannot receive pending form writes. History and remote viewers keep the existing restricted path.

The sheet uses its observed width. Both managed hosts support inline detail with Back, while the page keeps its modal. Covered tabs release list, search, support and wiki work, including the scripted frame. The dashboard now passes through the wiki page kind already supplied by the host. Removal releases rendered contents and detaches the support editor. The shared semantic subscription continues delivering updates independently. A late comment or date acknowledgement applies to its originating submission across store changes. If the user starts another draft in the same thread, the view requests missing detail even when the next reload returns HTTP 304. It preserves focus and waits for IME composition to finish before painting the updated thread.

Compatibility remains Backend T0 and Overall T1 for the inspected base b8a5e518f01e. In agents-plugin-tool/, frontend/src/lib/tracker-docking.ts:23–26,44–47,79–96 registers and restores store_id. frontend/src/global-docking.ts:83–99,556–559,637,710–711,729,746 carries existing title and data through Dock, Float, store updates and rollback. The unchanged internal/wsdashboard/global_panels.go:31,179–184,212–238,396–410,456–479,737–766,1010–1080,1083–1164 reads and writes custom object data in schema 1, including across metadata-only updates. The base frontend without a Tracker adapter shows an unavailable card without changing persistence (frontend/src/global-docking.ts:361 and internal/wsdashboard/assets/cards-gallery-global.js:428–455,577–585). Reopening with the adapter restores the retained target without migration.

Integrated verification on 989a5f6c45 from agents-plugin-tool/ used the locked executor and the configured Chromium environment. The build emitted one pre-existing size warning for the unchanged 1.1 MB remote-chat.mjs bundle and no new warnings.

- `node frontend/build.mjs --install` built 86 bundles. `npm run --prefix frontend verify` passed both TypeScript checks, 6,690 tests and the frontend contract. The Node runner intentionally skips three unrelated opt-in composer Chromium cases. The unchanged scenery host tier case failed once, then passed in isolation and on the complete verify rerun. The dedicated Tracker Node tests passed 50 cases.
- `python3 scripts/generate-package-assets.py`, its `--check` and `go test -count=1 ./internal/frontendcontract/...` passed. The affected short dashboard and locale run passed 23 top-level tests. Its 31 skipped top-level tests and four skipped subtests all ran in the non-short browser-tagged dashboard run, which passed 100 top-level tests without skips. This included Tracker, global panels, global docking, hosts and drawer tests.
- Reviewed Chromium list and detail captures at 350, 540 and 640 px in light and dark themes with a fixed wide viewport. The controls and composer fit. Tests exercised real gallery activation, notification acknowledgement, transfers, session changes, failures, IME, delayed writes, form ownership, wiki close veto and approval, support stream suspension, editor teardown and reopening using deterministic service responses.
- Per theme, one renderer and one semantic subscription served 4 mounts and 4 unmounts, 24 shown/hidden pairs and 24 resume/release pairs with one peak producer. Visible samples had two active leases, one listener and two observers. Hidden samples retained one dock owner and none of those active resources. Eight support streams closed. Inactive gallery, off-screen and document-hidden samples recorded zero view geometry reads, view jobs and detail requests. Separate header jobs were 4/0/0 while unread updates arrived for revisions 2/3/4. Final active leases, listeners, observers, recurring jobs, producers and global dock owners were all zero. The scroll scheduler reported zero forced layouts and zero phase violations.
- On 1f15dc2bcb, `node --test internal/wsdashboard/tracker_draft.test.js` passed 22 tests, including the new typing and IME regressions. The focused Node suite passed 52 tests including those 22. `go test -count=1 ./internal/frontendcontract/...` and both `TestTrackerDockingBrowser` and `TestTrackerRangePickerAppliesOnClose` with the browser tag passed. Both themes repeated the same lifecycle measurements. These focused runs had zero skips and warnings. The final change touched only a classic script and its Node tests. The lead scoped the rerun to these checks.
- No live owner swap or unfiltered browser sweep. Stage 2 retains simultaneous store cards, split layout and cross-track verification.

Full independent review covered correctness, fit, tests and performance across `b8a5e518f01e..fd3846de726d`, `fd3846de726d..025fe1babe`, the lead’s addendum `025fe1babe..989a5f6c45` and final recheck `989a5f6c45..1f15dc2bcb`. The final verdict was clear with no open Critical or Important findings. The reviewer verified R3-C1 and R3-T1 and confirmed in Chromium that the same textarea kept focus, selection and text without a blur or refocus.

The lead accepted five Minor follow-ups under `agents-plugin-tool/`.

- T4-1 — Consider a permanent browser test for the connected composer’s identity, focus and selection after acknowledgement and a 304 in `internal/wsdashboard/tracker_draft.test.js:310`.
- R2-F1 — Share the visibility predicate between `internal/wsdashboard/assets/tracker-mount.js:129` and `internal/wsdashboard/assets/tracker-wiki.js:456`.
- R2-P2 — Reuse the semantic pass during queued paint in `internal/wsdashboard/assets/tracker-mount.js:1279`.
- R2-P3 — Coalesce picker rebuilds during registry updates in `frontend/src/lib/tracker-docking.ts:89`.
- R2-T2 — Cover held-search cancellation and reissue across drill-down and Back in `internal/wsdashboard/tracker_draft.test.js:199`.

---
title: "전역 #bgal 도킹 공통 계약과 표시·생산자 수명주기"
parent: 261216-epic-global-panel-drawer-docking
related:
  261216-feat-ext-chat-mail-hub-multi-instance-docking: Extension-owned Stage 1 adapter consuming this contract
  261216-feat-tracker-stage1-global-docking-adapter: Tracker-owned Stage 1 adapter consuming this contract
  261216-feat-bgal-global-2d-split-layout-and-compat: Stage 2 layout and persistence compatibility
  261213-feat-frontend-composite-accumulation-budget-gate: soft composite residency and idle budget coordination
  261210-feat-electron-ctrl-r-card-routing: soft active-card reload routing coordination
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f52ed4c0dd142010
sage-review-completeness-reviewed: f52ed4c0dd142010
completed: 2026-12-17
---

# Shared global docking contract and lifecycle for #bgal

## Background

Stage 1 of `261216-epic-global-panel-drawer-docking` gives Tracker, External Chat, and External Mail one global, cross-session docking contract. Users can create or focus a card from the gallery `+` picker, Dock an existing drawer, and Float/Pop-out the same live view again without losing drafts, scroll, or ownership. Global 1-page docking ships first; 2D split and its persistence compatibility belong to Stage 2.

Authority is the Extension lead whiteboard's owner-confirmed decisions (111)–(118), supplied with this assignment. The parent is present in `todo/` at `ai-docs/tickets/todo/261216-epic-global-panel-drawer-docking.md`. Its confirmed (120) limits live single-owner transfer and focus-existing to one dashboard document/window; cross-window live DOM transfer is excluded (parent Decisions and Non-Scope).

## Decisions

- (111)=a, (112)=a, (116)=a: global cross-session `#bgal` cards and Dock/Float use one shared contract across Tracker + External Chat + External Mail, with two parallel implementation tracks. Stage 1 is global 1-page docking, Backend T0 / Overall T1 patch-safe, with no schema bump. Stage 2 adds global 2D split and persistence compatibility in `261216-feat-bgal-global-2d-split-layout-and-compat` (pending 261216-feat-bgal-global-2d-split-layout-and-compat).
- (113)=a: both gallery `+` and drawer Dock/Pop-out create or transfer in either direction. A target has one live owner; repeated launches focus the existing owner, preserving drafts and scroll. A transfer moves the live controller/DOM rather than destroying and reopening it.
- (114)=a: canonical matching is `(kind, target_id)`. External Chat and External Mail use per-service `drawer_id`; Tracker uses `store_id`. Identical pairs deduplicate; distinct service targets remain distinct.
- (117)=a: reserve canonical `{store_id}` inside existing panel `data` from Day 1. Tracker Stage 1 is a single docked card with an in-card store switcher, not simultaneous per-store cards. Full multi-store simultaneous docking belongs to `261216-feat-tracker-stage2-multi-store-docking` (pending 261216-feat-tracker-stage2-multi-store-docking); do not substitute a singleton sentinel for canonical store identity.
- (115)=a and (108): adapters respond to container width through `ResizeObserver` / container queries, never `window.innerWidth`. Narrow ~350–540px uses 1-pane drill-down; ~640px is a primary docked-card layout target.
- (118)=a: parallel handoff now. This child owns shared gallery/core behavior; `261216-feat-ext-chat-mail-hub-multi-instance-docking` owns Extension adapters and `261216-feat-tracker-stage1-global-docking-adapter` owns Tracker integration, both consuming this child.

- (5310)=a [technical], owner confirmed ("ok"): adapters own detach/attach hooks carrying the live controller and DOM handle; the core owns transfer commit/rollback. This keeps adapter state ownership separate from persistence and destination ownership while preserving drafts, scroll, and producers. Rejected: a single adapter-owned transfer hook managing both destinations and rollback.
- (5311)=a [policy], owner confirmed ("a"): launching another Tracker store while the Stage 1 singleton card is open focuses that card and switches to the explicitly requested store, preserving each store's transient view state, including drafts and scroll. The singleton cap and canonical `store_id` remain unchanged. Rejected: option (b), focusing the singleton without switching stores and requiring the in-card switcher.

### Compatibility evidence at 11412c2fcfe18e749192b221079ddc6316215afc

Paths below are relative to `agents-plugin-tool/internal/wsdashboard/`; line numbers are evidence, not fixed edit locations. Re-find with `rg -n 'registerGlobalKind|needsUnavailablePlaceholder|onGlobalActivated|demoteGlobalToSession|createGlobalPanel' assets/cards-gallery-global.js` and `rg -n 'jsonDataField|projectGlobalPanel|decodeGlobalPanelRows|saveFallback|validatePanelPayload|addGlobalPanel|updateGlobalPanel' global_panels.go`.

| Direction / surface | Verified reader, writer, and reopen behavior | Tier |
|---|---|---|
| New frontend writes target identity; baseline backend accepts it | `global_panels.go:57–65` carries `Data json.RawMessage`; `:499–510` validates custom kind syntax; `:737–766` compacts and retains custom JSON objects rather than projecting known fields. `:1010–1080` adds the validated `data` to field maps and serializes the whole body for metadata storage or fallback. New identity stays inside that existing `data`; no top-level field, schema, or protocol bump. | Backend T0 |
| Baseline backend reads or rewrites new cards; new frontend reopens | `global_panels.go:264–300` decodes metadata bodies to raw field maps; `:179–184,212–238` projects raw `data`; `:396–410` retains fallback items of unknown kind; `:456–479` rewrites raw field maps with schema version 1. `:833–839,1083–1164` clones existing fields and retains `data` on metadata-only updates, or validates an explicit replacement custom object. Reopening through the same raw-data reader recovers retained identities directly; it needs no reconstruction or migration. Explicit user removal and explicit data replacement remain intentional writes. | Backend T0 |
| Baseline frontend encounters a new kind | `assets/cards-gallery-global.js:356–371` renders unavailable content; `:372–375` selects it for unregistered kinds; `:421–449` mounts/reconciles that placeholder without deleting the persisted panel. With the new adapter registered, the same record mounts normally. This path degrades display and does not rewrite its identity. | Frontend T1; Overall T1 |

Do not infer a schema bump from frontend adapter work: `global_panels.go:31` remains version 1; `:186–188,461–462` shows why bumping would create a read-only boundary. Recheck these scenarios against the final diff before release; this verdict describes the inspected baseline, not every historical binary.

## Source grounding

All asset paths below share `agents-plugin-tool/internal/wsdashboard/assets/`.

- `cards-gallery-global.js:216–229`: adapter registration forwards `shown(handle)` but has no symmetric `hidden(handle)`; `:478–483` only dispatches activation. `:376–391` tears down mounts; visibility must become a separate lifecycle from disposal.
- `cards-gallery-global.js:702–747`: `demoteGlobalToSession` opens a new session card then removes the global record, with close/unpin rollback. This is unsuitable for live drawer transfer. `:749–764` contains removal and `:777–789` creation. Publish the shared `focusOrCreateGlobal`, `createGlobalPanel`, and `removeGlobalPanel` adapter-facing boundary together with live transfer hooks.
- `cards-mount.js:291–326` resets session cards with disposal/removal; `:354–370` registers kinds and mount options; `:562` exposes `registerGlobalKind`. Trace global mounts across session switching so a session reset does not destroy a transferred global owner.
- `gal-launch.js:366–391`: `normalizeDef`, `register(def)`, and `unregister(id)` already support dynamic definitions and rebuilding attached launchers; `:393–402` merges them with built-ins. Use this dynamic path.
- `dashboard-panel-freeze.js:2–8`: `WsPanelFreeze` defers projection only; stream ingestion/stores remain active and docked DOM, frames, and scroll remain resident. It cannot substitute for a producer lease.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

Read `ai-docs/manuals/frontend-authoring.md`, `dashboard-style.md`, `live-ui-workflow.md`, `release-compatibility.md`, and `testing.md` before implementation; apply all matching AGENTS implementation manuals, including `shipped-surface-boundary.md` and `performance.md` for tooling changes. New typed shared frontend logic follows the TypeScript authoring/build boundary.

Use one document Read → Compute → Write scheduler, keyed patches, stale-generation cancellation, bounded retained DOM/data, and explicit protection leases for edits/IME/selection. Producer leases must suspend expensive renderer-specific subscriptions, recurring jobs, observers, and geometry work while inactive, while preserving semantic state and urgent notifications; do not globally stop a shared SSE/store producer needed by another owner. Symmetric visibility hooks and producer leases are mandatory in addition to projection freeze.

Preserve history/remote/write restrictions and existing close guards. UI follows borderless tonal surfaces and existing keyboard/focus patterns. Coordinate composite residency and active-card Ctrl-R routing with the soft related tickets without taking over their scope. No 2D split tree, layout persistence migration, Tracker multi-store refactor, or Extension service implementation in this child.

## Prior Decisions

- 261216-epic-global-panel-drawer-docking (2026-12-16, Decisions): "Scope live single-owner controller transfer and focus-existing to one dashboard document/window" — bearing: constrains
- 261216-feat-tracker-stage1-global-docking-adapter (2026-12-16, commit): "Adds Stage 1 children 261216-feat-bgal-global-docking-contract-and-lifecycle and 261216-feat-tracker-stage1-global-docking-adapter (Owner sign-off (5310)=ok, (5311)=a, 0 ODQ)." — bearing: supports
- 1dda32a645 (2026-12-12, commit): "Offscreen card c.k.open() and topic decoration run in mountEpoch-cancelled rAF slices" — bearing: constrains
- 261207-refactor-pinned-gallery-cursor-and-session-switch-state (2026-12-07, commit): "T0 additive cursor storage migrates through reads only and leaves legacy keys untouched." — bearing: constrains
- 261204-feat-pinned-gallery-new-panel-and-3-section-rail (2026-12-04, commit): "Kept WsGallery v1 record {v:1, active, pages, rev} and G.activate() return type (updated gallery object) unchanged" — bearing: constrains
- 9a590a3ca1 (2026-11-29, commit): "WsFiles gained ready()/defaultLocation() and WsWeb gained ready() as the only hooks added to existing kinds" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/{cards-gallery-global,cards-mount,gal-launch,dashboard-panel-freeze}.js; shared typed frontend logic and adapter fixture in Phase 1 |
| scope.surface | cross-module | Shared gallery host boundary consumed by Tracker and Extension adapters |
| scope.new_public_symbol | yes | Phase 1 publishes focusOrCreateGlobal, createGlobalPanel and removeGlobalPanel to adapters; cards-mount.js#L562 currently exposes registerGlobalKind |
| scope.new_type_contract | yes | Phase 1 canonical kind/target identity, detach/attach live handles and core commit/rollback; confirmed 5310 |
| scope.test_surface | new-files | Phase 1 working adapter fixture and lifecycle/transfer tests; existing agents-plugin-tool/internal/wsdashboard/global_panels_test.go and testdata/gallery-launch.test.cjs provide baseline coverage |
| complexity.reuse_points | confirmed | cards-gallery-global.js#L216-L229 registry; gal-launch.js#L366-L402 dynamic definitions; global_panels.go#L737-L766 custom data validation |
| complexity.side_effect_risk | high | Ownership transfer, persistence failure and visibility changes can dispose active state or duplicate producers |
| risk.correctness | high | Single owner and same live DOM must survive cancellation, stale completion, session switching and Tracker store selection |
| risk.fit | moderate | New shared lifecycle extends classic-script registries while typed new logic follows frontend-authoring.md |
| risk.test | high | IME, focus, scroll, rollback, hidden producer work and accumulation require unit plus targeted runtime evidence |
| risk.security_or_contract | moderate | Cross-adapter handoff must retain history/remote/write guards and existing raw data compatibility at schema version 1 |

## Phases

### Phase 1: Publish the Stage 1 contract and gallery ownership lifecycle

Deliver the shared adapter boundary for canonical `(kind, target_id)` matching, `focusOrCreateGlobal`, `createGlobalPanel`, `removeGlobalPanel`, symmetric `shown(handle)` / `hidden(handle)`, explicit producer-lease suspension/resumption, and live controller/DOM transfer hooks. Apply the confirmed (5310) detach/attach boundary and (5311) singleton store-selection policy in the cross-track handoff.

Store per-target identity in existing `data`: `drawer_id` for `ext-chat` / `ext-mail`, `store_id` for `tracker`. Deduplicate matching pairs and in-flight repeated requests by focusing the existing owner. Preserve the Stage 1 Tracker singleton cap while keeping its active store represented by canonical `store_id`; do not create a second card when switching stores. Launching another store focuses this singleton and selects the explicitly requested store while preserving each store's transient state, as confirmed in (5311).

Use dynamic `register(def)` / `unregister(id)` for `+` availability. Removing an unavailable target removes its picker entry, while an already-persisted card becomes a non-destructive unavailable placeholder retaining its identity/data. Returning availability restores mounting without duplicate ownership.

Make Dock↔Float a live handoff preserving the controller, DOM, focus, drafts/IME, selection, active subview, and reading/scroll anchors. Successful transfer changes the host/ownership without a destructive remove+open cycle; cancellation or persistence failure leaves a usable original owner and no orphan/duplicate. Distinguish explicit close/removal from transfer. Protect against stale async completions after session switches or disposal.

Dispatch symmetric shown/hidden transitions for gallery activation/deactivation, session changes, document visibility, transfer, and teardown. A hidden renderer releases its own producer leases; a shown one resumes once and reconciles fresh state. Disposal releases all leases/listeners/observers/jobs. Keep shared semantic ingestion alive only where still required.

Publish the exact finalized identity, lifecycle, transfer hooks, failure behavior, and a small working adapter fixture as the handoff for the Tracker and Extension tracks. Both adapter children require this child's landed contract; independent tracker/extension preparation may proceed without changing that boundary.

Acceptance and verification:

- Unit/VM contract tests cover canonical pair deduplication (including rapid repeated launch), distinct service targets, singleton Tracker switching, picker registration/removal, placeholder retention/recovery, and both transfer directions. Assert the same live controller/DOM and preserved draft/scroll state after transfer; exercise cancel, failure, stale response, and session switch.
- Lifecycle tests count balanced shown/hidden/dispose and producer lease ownership across repeated cycles, hidden document, off-screen/inactive cards, unavailable targets, and close. Assert no hidden renderer recurring/geometry work or retained duplicate subscriptions; preserve urgent semantics. Include a bounded accumulation check aligned with the composite-budget ticket.
- Compatibility fixtures prove custom `data` retention through baseline-style metadata-only updates, reload/reopen and unknown-kind display; verify schema version remains 1 and no auto-write removes placeholders. Exercise current metadata and fallback paths as applicable.
- Run frontend build (`node frontend/build.mjs --install`), `npm run --prefix frontend verify`, generated asset parity (`python3 scripts/generate-package-assets.py`), `go test ./internal/frontendcontract/...`, and affected short unit/VM/Go tests from `agents-plugin-tool/`. Use the configured execution/offload profile through `exec.locked`; no machine-specific profile in the ticket.
- Follow the live UI workflow for visual checks at narrow ~350–540px and ~640px container widths, global/session switching, keyboard focus, both themes, and Dock/Float. Prepare/build before any owner-authorized live-source swap. Use only targeted browser cases needed for these lifecycle/identity contracts; omit broad unfiltered browser sweeps, recording omissions. New tests use unified condition-based waits and inherited harness budgets.
- Record source-backed final compatibility evidence and the published cross-track contract in the implementation Result. Stage 2 cross-track verification remains `261216-feat-global-docking-cross-track-verification` (pending 261216-feat-global-docking-cross-track-verification).

### Result (1486495207) - 2026-12-17

Stage 1 gives each dashboard document one owner registry. A warm session change suspends renderer leases and retains the live handles. History and remote mounts conceal managed views. Regaining visibility starts one lease after fresh intersection. Unavailable targets leave persisted shells intact. Each live root contributes a keyed node count to the shared residency ledger across transfers and session resets. When the budget is exhausted, inactive cards wait for activation, an explicit launch or a later reconciliation with room.

#### Adapter handoff

Use `agents-plugin-tool/frontend/src/lib/global-docking-contract.ts` and the working notebook example in `agents-plugin-tool/internal/wsdashboard/testdata/global-docking-fixture.js`.

- Call `WsCards.registerGlobalKind(kind, adapter)` once per document, then `WsCards.registerGlobalTarget(spec)` for each available pair. Invoke the returned unregister function on withdrawal. Chat and Mail use separate kinds `ext-chat` and `ext-mail` with `data.drawer_id`. Tracker uses `data.store_id` and one card. Its `selectStore` saves and restores each store’s transient view.
- `focusOrCreateGlobal(spec, initial?)` reuses the owner. `createGlobalPanel` and `dockGlobal` request a global host. `floatGlobal` requests a drawer. `removeGlobalPanel(specOrId)` closes explicitly after any `closing` guard. Approval for one Tracker store cannot close a newly selected store.
- Mount suspended. Supply a dedicated drawer body with a release callback. Synchronous `detach` returns the same handle or false to veto. `attach` accepts either destination, including the original host for rollback. The core coordinates persistence, focus, selection and rollback. The adapter keeps drafts, subviews and scroll anchors. Pair `shown` with `hidden`, start renderer work only in `resume` and return its complete stop callback. Keep shared semantic ingestion independent. `unmount` is final teardown.
- Boolean operations resolve false on refusal, stale work, cancellation or failure. Composition blocks transfer and delays rollback. A remote removal keeps the editor local during a close guard or after a veto. The next approved local close dismisses it without a write.
- A held event can revoke writes immediately. After a lost POST reply, recovery checks a fresh catalog or the next newer revision. Replaying the original revision leaves recovery pending. Compensation checks write permission and the exact panel ID. A confirmed HTTP 4xx rejection never triggers compensation. If another window removed the source, a failed Float can leave the live editor in its drawer. An interrupted Dock can adopt a persisted shell on an allowed remount without stealing focus. An adapter veto requires an explicit retry.

#### Compatibility and verification

Backend T0, Overall T1. Under `agents-plugin-tool/internal/wsdashboard/`, unchanged `global_panels.go:31,57–65,737–766,1010–1080` accepts target identity in raw custom data at schema 1. The baseline backend preserves it across metadata updates and reopen through `:179–184,212–238,276–300,396–410,456–479,1083–1164` in SQLite and fallback files. No migration or reconstruction is required. At `115fc30197`, `assets/cards-gallery-global.js:356–375,421–449` displays unknown kinds as unavailable without rewriting the record. Registering the new adapter restores it. The guard at `testdata/auxiliary-deferral.test.cjs:95` is unchanged.

- At `074ea656bb`, `node frontend/build.mjs --install` built 86 bundles. Package asset generation and `--check`, `npm run --prefix frontend verify` (6,626 passed, three unrelated optional Chromium skips), `go test -count=1 ./internal/frontendcontract/...`, both static wait and Windows guards and affected non-short dashboard tests passed. The 43 docking VM tests include 24 complete cycles. Two admission tests reproduced the startup order failure before the controller began looking up the ledger at reconciliation. Eight storage cases passed across both backends.
- `TestGlobalDockingBrowser`, `TestGalleryGlobalPanelsBrowser` and `TestCardsConversationCrossZone` passed. Chromium verified both themes at measured 350, 540 and 640 px, keyboard launch, global and session switching, A/B/A remount, selection, draft and scroll through Dock and Float, IME refusal, availability recovery and teardown. Capture inspection confirmed the corrected local unavailable notice. An unknown widget retained nested data across reload without automatic writes. Warm Files made zero extra directory listings and explicit refresh still fetched. The disposable fixture reported six expected 404s for optional ticket graph and Tracker store probes.
- The launcher fixture now waits for the scheduled scenery OFF write before asserting visibility. `TestGalleryLaunchBrowser` passed in 272.20 seconds with zero idle callbacks. This test-only change at `1486495207` left the renderer and timeouts unchanged. Final checks emitted zero warnings. No live-source swap, unfiltered browser sweep or backend race sweep was needed for this frontend contract.

Full review covered `115fc30197..4a229461a9` in Round 1 and `4a229461a9..02779c8ed9` in Round 2 across correctness, fit, tests and performance. The worker inspected and verified the final fixes in `02779c8ed9..1486495207` for startup order, revision replay, HTTP refusal handling and launcher fixture timing. No Critical or Important findings remain. No third review ran. Informational suggestions concern frame visibility reuse, the global picker type, picker rebuilds and optional asset test helpers.

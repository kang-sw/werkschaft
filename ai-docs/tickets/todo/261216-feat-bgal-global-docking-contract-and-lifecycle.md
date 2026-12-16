---
title: "전역 #bgal 도킹 공통 계약과 표시·생산자 수명주기"
parent: 261216-epic-global-panel-drawer-docking
related:
  261216-feat-ext-chat-mail-hub-multi-instance-docking: Extension-owned Stage 1 adapter consuming this contract
  261216-feat-tracker-stage1-global-docking-adapter: Tracker-owned Stage 1 adapter consuming this contract
  261216-feat-bgal-global-2d-split-layout-and-compat: Stage 2 layout and persistence compatibility
  261213-feat-frontend-composite-accumulation-budget-gate: soft composite residency and idle budget coordination
  261210-feat-electron-ctrl-r-card-routing: soft active-card reload routing coordination
---

# Shared global docking contract and lifecycle for #bgal

## Background

Stage 1 of `261216-epic-global-panel-drawer-docking` gives Tracker, External Chat, and External Mail one global, cross-session docking contract. Users can create or focus a card from the gallery `+` picker, Dock an existing drawer, and Float/Pop-out the same live view again without losing drafts, scroll, or ownership. Global 1-page docking ships first; 2D split and its persistence compatibility belong to Stage 2.

Authority is the Extension lead whiteboard's owner-confirmed decisions (111)–(118), supplied with this assignment. The parent is being settled on sibling branch `impl/develop/ticket-global-panel-drawer-docking`; retain its exact stem even when local validation cannot resolve it.

## Decisions

- (111)=a, (112)=a, (116)=a: global cross-session `#bgal` cards and Dock/Float use one shared contract across Tracker + External Chat + External Mail, with two parallel implementation tracks. Stage 1 is global 1-page docking, Backend T0 / Overall T1 patch-safe, with no schema bump. Stage 2 adds global 2D split and persistence compatibility in `261216-feat-bgal-global-2d-split-layout-and-compat`.
- (113)=a: both gallery `+` and drawer Dock/Pop-out create or transfer in either direction. A target has one live owner; repeated launches focus the existing owner, preserving drafts and scroll. A transfer moves the live controller/DOM rather than destroying and reopening it.
- (114)=a: canonical matching is `(kind, target_id)`. External Chat and External Mail use per-service `drawer_id`; Tracker uses `store_id`. Identical pairs deduplicate; distinct service targets remain distinct.
- (117)=a: reserve canonical `{store_id}` inside existing panel `data` from Day 1. Tracker Stage 1 is a single docked card with an in-card store switcher, not simultaneous per-store cards. Full multi-store simultaneous docking belongs to `261216-feat-tracker-stage2-multi-store-docking`; do not substitute a singleton sentinel for canonical store identity.
- (115)=a and (108): adapters respond to container width through `ResizeObserver` / container queries, never `window.innerWidth`. Narrow ~350–540px uses 1-pane drill-down; ~640px is a primary docked-card layout target.
- (118)=a: parallel handoff now. This child owns shared gallery/core behavior; `261216-feat-ext-chat-mail-hub-multi-instance-docking` owns Extension adapters and `261216-feat-tracker-stage1-global-docking-adapter` owns Tracker integration, both consuming this child.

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
- `cards-gallery-global.js:685–747`: `demoteGlobalToSession` opens a new session card then removes the global record, with close/unpin rollback. This is unsuitable for live drawer transfer. `:749–764` contains removal and `:777–789` creation. Publish the shared `focusOrCreateGlobal`, `createGlobalPanel`, and `removeGlobalPanel` adapter-facing boundary together with live transfer hooks.
- `cards-mount.js:291–326` resets session cards with disposal/removal; `:354–370` registers kinds and mount options; `:562` exposes `registerGlobalKind`. Trace global mounts across session switching so a session reset does not destroy a transferred global owner.
- `gal-launch.js:366–391`: `normalizeDef`, `register(def)`, and `unregister(id)` already support dynamic definitions and rebuilding attached launchers; `:393–402` merges them with built-ins. Use this dynamic path.
- `dashboard-panel-freeze.js:2–8`: `WsPanelFreeze` defers projection only; stream ingestion/stores remain active and docked DOM, frames, and scroll remain resident. It cannot substitute for a producer lease.

## Constraints

Read `ai-docs/manuals/frontend-authoring.md`, `dashboard-style.md`, `live-ui-workflow.md`, `release-compatibility.md`, and `testing.md` before implementation; apply all matching AGENTS implementation manuals, including `shipped-surface-boundary.md` and `performance.md` for tooling changes. New typed shared frontend logic follows the TypeScript authoring/build boundary.

Use one document Read → Compute → Write scheduler, keyed patches, stale-generation cancellation, bounded retained DOM/data, and explicit protection leases for edits/IME/selection. Producer leases must suspend expensive renderer-specific subscriptions, recurring jobs, observers, and geometry work while inactive, while preserving semantic state and urgent notifications; do not globally stop a shared SSE/store producer needed by another owner. Symmetric visibility hooks and producer leases are mandatory in addition to projection freeze.

Preserve history/remote/write restrictions and existing close guards. UI follows borderless tonal surfaces and existing keyboard/focus patterns. Coordinate composite residency and active-card Ctrl-R routing with the soft related tickets without taking over their scope. No 2D split tree, layout persistence migration, Tracker multi-store refactor, or Extension service implementation in this child.

## Open Decision Queue

### (5310) Technical — Shared live-transfer hook signature

- Class: technical.
- Title: Shared live-transfer hook signature.
- Options: (a) adapter-owned detach/attach hooks carrying the live controller and DOM handle, with core-owned transfer commit/rollback; (b) one adapter-owned transfer hook managing both destinations and rollback.
- Recommendation: (a).
- Rationale: Separating adapter state ownership from core persistence and destination ownership gives Tracker and Extension adapters one reusable handoff boundary without recreating drafts, scroll state, or producers.
- Status: open; settle with both implementation tracks before Child #1 publishes its adapter handoff. This chooses hook shape only; live non-destructive transfer, single ownership, and symmetric lifecycle are already settled.

### (5311) Technical — Stage 1 launch of another Tracker store

- Class: technical.
- Title: Stage 1 launch of another Tracker store.
- Options: (a) focus the singleton card and select the explicitly requested store, preserving each store's transient view state; (b) focus the singleton card without changing its current store and require use of the in-card switcher.
- Recommendation: (a).
- Rationale: It honors an explicit store target from the dynamic picker while retaining one live card, canonical store_id, and the drafts/scroll of the previously active store. Neither option permits a second Stage 1 Tracker card.
- Status: open; resolve jointly before the shared identity handoff. The singleton cap, in-card switcher, canonical store_id, and preservation guarantees remain settled.

Last ID: (5311)

## Phases

### Phase 1: Publish the Stage 1 contract and gallery ownership lifecycle

Deliver the shared adapter boundary for canonical `(kind, target_id)` matching, `focusOrCreateGlobal`, `createGlobalPanel`, `removeGlobalPanel`, symmetric `shown(handle)` / `hidden(handle)`, explicit producer-lease suspension/resumption, and live controller/DOM transfer hooks. Resolve (5310) and (5311) before freezing the cross-track handoff; do not promote its recommendation to a decision without confirmation.

Store per-target identity in existing `data`: `drawer_id` for `ext-chat` / `ext-mail`, `store_id` for `tracker`. Deduplicate matching pairs and in-flight repeated requests by focusing the existing owner. Preserve the Stage 1 Tracker singleton cap while keeping its active store represented by canonical `store_id`; do not create a second card when switching stores. The specific singleton switch/relaunch mapping must be made explicit in the handoff and checked against (113)/(117).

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
- Record source-backed final compatibility evidence and the published cross-track contract in the implementation Result. Stage 2 cross-track verification remains `261216-feat-global-docking-cross-track-verification`.

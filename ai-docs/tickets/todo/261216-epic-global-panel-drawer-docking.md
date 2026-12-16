---
title: "고정 패널 갤러리 · 드로어 도킹 에픽 (트래커 · 외부 채팅 · 외부 메일)"
sage-review-design: required
related:
  261127-feat-ws-pluggable-chat-mail-client: existing shared chat/mail drawer and adapter foundation
  261213-feat-frontend-composite-accumulation-budget-gate: composite hidden-work and bounded-residency verification alignment
  261210-feat-electron-ctrl-r-card-routing: soft touchpoint for focused docked card reload routing
---

# Global Panel Gallery and Drawer Docking Epic (Tracker, External Chat, External Mail)

## Scope

Enable Werkschaft's right-side paged docking gallery (`#bgal`) to host cross-session global cards for Tracker, External Chat, and External Mail through one shared docking host contract, while keeping floating drawers available for quick one-off access and supporting bidirectional Dock/Float transfers without losing drafts or scroll position.

Stage 1 delivers patch-safe global 1-page docking (Backend T0 / Overall T1) across three parallelizable implementation slices:
- **Child #1 (Shared Core Contract & Picker/Dock-Float)** — canonical target-identity matching, symmetric visibility lifecycle (`shown`/`hidden`) and producer-lease suspension hooks on global panel adapters, dynamic `+` picker target registration/unregistration, and live Dock/Float ownership handoff.
- **Child #3 (Extension Chat/Mail Track)** — multi-instance per-service External Chat and External Mail docking (`ext-chat` / `ext-mail`), container-width responsive narrow layouts (~350–640px primary docked target), explicit controller visibility, and bidirectional Dock/Float.
- **Child #4a (Tracker Stage 1 Track)** — single docked global Tracker card with in-card store switching, reserving canonical `store_id` in the persisted `data` contract from Day 1.

Stage 2 delivers the two high-risk structural expansions as independent follow-up child slices:
- **Child #2 (Global 2D Split Layout & Persistence Compatibility)** — multi-card 2D split panes on global gallery pages with an explicit directional compatibility assessment before any persistence schema changes land.
- **Child #4b (Tracker Stage 2 Multi-Store Simultaneous Docking)** — full Tracker renderer instance isolation so multiple Tracker stores can dock simultaneously as separate cards.

Cross-track verification is tracked as **Child #5 (Composite Browser & Accumulation-Budget Verification)** validating simultaneous docked targets, Dock/Float state preservation, and hidden-card producer suspension.

## Non-Scope

- Building a production external email adapter (e.g., IMAP/Graph/corporate groupware connector) or full email triage/AI workflow UX — handled separately under the Mail Extension track.
- Redesigning the existing session-scoped gallery cards (Terminal, Explorer, Web, Scratchpad) or changing their session split-tree persistence format.
- Adding global 2D split layout persistence or simultaneous multi-store Tracker rendering in Stage 1 (explicitly staged to Child #2 and Child #4b).
- Cross-window live DOM transfer across separate browser/Electron windows.

## Child Tickets

- Planned (`#1`, Main Lead handoff): Shared `#bgal` global docking host contract, symmetric `shown`/`hidden` + producer-lease lifecycle hooks, dynamic `+` picker target registration, and bidirectional Dock/Float ownership API (`cards-gallery-global.js`, `cards-mount.js`, `gal-launch.js`, `dashboard-panel-freeze.js`). Stage 1 prerequisite for `#3`, `#4a`, and `#2`.
- `261216-feat-ext-chat-mail-hub-multi-instance-docking` (`#3`, Extension Lead owned, `todo/`, blocked-by `#1` once created) — External Chat/Mail document hub, per-`drawer_id` multi-instance controller, explicit visibility read settlement, container-width responsive narrow view (~350–640px primary target), and bidirectional Dock/Float adapter.
- Planned (`#4a`, Main Lead handoff, blocked-by `#1`): Tracker Stage 1 global docking adapter — single docked global Tracker card with in-card store switcher, reserving canonical `store_id` in the persisted `data` payload.
- Planned (`#2`, Main Lead handoff, Stage 2, blocked-by `#1`): Global 2D split layout and persistence compatibility design/implementation (`gallery.js`, `cards-gallery-global.js`, `global_panels.go` if needed).
- Planned (`#4b`, Main Lead handoff, Stage 2, blocked-by `#4a`): Tracker Stage 2 multi-instance renderer isolation for simultaneous per-store docked cards (`tracker-*.js`, `dashboard-tracker.js`).
- Planned (`#5`, Main Lead handoff, blocked-by `#3` and `#4a` for Stage 1 verification, extended for Stage 2): Composite browser and accumulation-budget verification covering simultaneous docked targets, Dock/Float draft/scroll preservation, and hidden-card producer suspension.

## Cross-Child Decisions

All decisions below were explicitly confirmed by the owner on the whiteboard (`(108)`, `(111)`–`(118)`):

1. **Global cross-session gallery cards (`(111)=a`)**: Docked Tracker, External Chat, and External Mail cards are **global (cross-session)** `#bgal` cards that remain visible across session switches, supporting Dock/Float toggling and (in Stage 2) 2D split composition.
   - *Rejected*: Session-bound cards that disappear when switching agent sessions; floating-drawer-only layouts with no `#bgal` docking; standalone full-page tabs only.
2. **One shared contract across three targets with 2-track parallel execution (`(112)=a`)**: Tracker, External Chat, and External Mail share one `#bgal` docking host contract (`registerGlobalKind` + dynamic picker + ownership/visibility lifecycle), executed in two tracks (Core Host + Tracker track vs. Extension Chat/Mail track) rather than one-off per-drawer glue.
   - *Rejected*: Independent ad-hoc docking hacks per drawer; sequential single-track execution blocking Extension work on Tracker refactors.
3. **Bidirectional creation/transfer and single-owner focus-existing (`(113)=a`)**: Users can dock a target either from the gallery `+` picker or from a floating drawer's Dock button, and pop a docked card back out to a floating drawer. Opening a target that is already docked (via top handle or `+` picker) reveals and focuses the existing docked card instead of creating a duplicate, and Dock/Float handoffs preserve unsaved drafts and scroll position.
   - *Rejected*: Picker-only or drawer-only one-way docking; allowing duplicate live instances of the same target; resetting view/draft state on Dock/Float.
4. **Per-service and per-store target granularity (`(114)=a`)**: The shared contract identifies cards at per-service (`ext-chat` / `ext-mail` by `drawer_id`) and per-store (`tracker` by `store_id`) granularity and deduplicates cards sharing the same canonical `(kind, target_id)` identity. External Chat and External Mail support simultaneous per-service cards in Stage 1.
   - *Rejected*: A single monolithic "Extensions" card multiplexing unrelated chat/mail services; unrestricted duplicate cards for the same target.
5. **Container-width responsive auto-stepping with ~350–640px narrow docked views as primary target (`(115)=a`, `(108)=a` note)**: Docked content adapts by card container width (`ResizeObserver` / CSS container queries), never viewport width (`window.innerWidth`), stepping cleanly down to narrow 1-pane drill-down around `350–540px` and treating `~640px` narrow docked cards as a primary Mail/Chat layout target rather than a degraded fallback.
   - *Rejected*: Viewport-width breakpoints that stay cramped inside `#bgal`; clipping/horizontal-scroll-only shrinking of multi-column drawer layouts.
6. **Stage 1 global 1-page docking first (T1 patch-safe), Stage 2 global 2D split separately (`(116)=a`)**: Stage 1 lands global 1-page docking without altering the `global_panels.go` persistence schema version; Stage 2 separates global 2D split layout and its directional compatibility design into Child #2.
   - *Rejected*: Blocking Stage 1 docking on global 2D split tree design and persistence compatibility work.
7. **Tracker Stage 1 single docked card, Stage 2 simultaneous multi-store refactor (`(117)=a`)**: The shared contract accepts `store_id` from Day 1, while Tracker ships Stage 1 as a single docked card (with in-card store switcher) and defers full Tracker renderer multi-instance isolation to Child #4b. External Chat and External Mail simultaneous per-service cards remain in Stage 1.
   - *Rejected*: Blocking Stage 1 Tracker docking on full `tracker-*.js` singleton dismantling.
8. **Immediate parallel ticket authoring and Main Lead handoff (`(118)=a`)**: Author the board-level Epic and Extension Child #3 immediately and hand off Main Lead child scopes (`#1`, `#4a`, `#2`, `#4b`, `#5`) so both tracks move in parallel while Mail Extension UX refinement continues concurrently.
   - *Rejected*: Holding all docking tickets until Mail Extension UX discussion completes.

### Cross-Child Invariants & Compatibility Guardrails

- **Stage 1 Compatibility Tier (source-backed against HEAD `2e3fdd9786`)**:
  - Adding `tracker`, `ext-chat`, and `ext-mail` global panel kinds with target identity stored inside the existing `global_panels.go` `data` (`json.RawMessage`, `global_panels.go:57–64`) and unchanged fallback schema version is **Backend T0 / Overall T1 (patch-safe)**: metadata rows (`global_panels.go:276–302`), fallback JSON (`global_panels.go:430–487`), updates/reordering (`global_panels.go:1109–1146,1198–1229`), and custom-kind validation (`global_panels.go:499–509,737–765`) preserve unknown kinds and raw JSON `data`, while an older frontend renders an explicit unavailable placeholder without deleting the panel (`cards-gallery-global.js:356–372`).
  - Incrementing the fallback schema version would trigger an explicit old-writer refusal (`global_panels.go:461–462`, **T3**). Child #2 (Global 2D Split) must establish its own directional compatibility verdict (`ai-docs/manuals/release-compatibility.md`) before landing persistence changes; never label global 2D split persistence T0/T1 without source-backed proof.
- **Frontend Authoring & Hidden-Work Budget (`ai-docs/manuals/frontend-authoring.md`)**:
  - `WsPanelFreeze` is projection control only and does not suspend background SSE/polling producers (`dashboard-panel-freeze.js:1–18`). Every docked adapter must honor explicit visibility notifications and producer leases so hidden/unselected cards do not accumulate timers, listeners, DOM work, or redundant renders.
  - All new/modified tests across children follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` (unified wait criteria; no per-test timeout literals or fixed sleeps; host-neutral verification commands with no hardcoded remote profile names).
- **Unavailable Persisted Targets**: Dynamic `+` picker entries unregister when an extension or store becomes unavailable (`gal-launch.js:366–403`), while already-persisted global cards remain preserved as non-destructive unavailable placeholders rather than being silently purged.

## Open Decision Queue

Last ID: (121)

- (119) [open] [announced] Create board-level Epic `261216-epic-global-panel-drawer-docking` (`todo/`) and Extension Child #3 `261216-feat-ext-chat-mail-hub-multi-instance-docking` (`todo/`, `parent: 261216-epic-global-panel-drawer-docking`) on `impl/develop/ticket-global-panel-drawer-docking`, and hand off Main Lead child slices (`#1`, `#4a`, `#2`, `#4b`, `#5`) to Office Main Lead for parallel authoring/promotion.
  Citation: Owner decision `(118)=a` and squad ownership split locked with Office Main Lead (`2026-12-16`).
- (120) [open] [technical] Scope live single-owner controller transfer and focus-existing to one dashboard document/window (with canonical persisted `(kind, target_id)` deduplication across reloads) over cross-window BroadcastChannel handoff; encode Stage 1 target identity inside existing `global_panels.go` `data` JSON (`{drawer_id}` / `{store_id}`, unchanged schema version → Backend T0 / Overall T1); and mandate symmetric `shown(handle)` / `hidden(handle)` callbacks plus producer-lease suspension in Core Contract `#1`.
  Reason: Live DOM/EventSource/draft controllers cannot transfer across browser windows without split-brain lock protocols; reusing `data` avoids the T3 schema refusal at `global_panels.go:461–462`; `WsPanelFreeze` alone does not suspend producers (`dashboard-panel-freeze.js:1–18`).
- (121) [open] [technical] In Child #3, split `frontend/src/ext-chat-drawer.ts` into one document-level hub (single `/api/ext/chat/events` EventSource, `/drawers` discovery, top handles, ownership routing) plus one controller per `drawer_id` (active runtime/workspace/capabilities, tabs, rooms, views, drafts, scroll, visibility, container width); replace `closest('[open]')` read settlement (`chat-view.ts:221`, `mail-view.ts:35`) with explicit controller visibility; and preserve settled Round 1 Chat Drawer FE UX (`(96)`, `(102)`–`(105)`) from `impl/develop/fe-ext-chat-drawer-round1`.
  Reason: Multiple copies of current `DrawerClient` duplicate `#ecdrawer`, global listeners, and SSE connections (`ext-chat-drawer.ts:30–47,173`); `closest('[open]')` breaks read settlement when rendered inside a `#bgal` card.

## Completion Criteria

- Done: Stage 1 children (`#1`, `#3`, `#4a`) and Stage 2 children (`#2`, `#4b`) together with composite verification (`#5`) have landed on `develop` and moved to `.done/`, satisfying all Cross-Child Decisions and Cross-Child Invariants (or Stage 2 children are explicitly split/deferred into a successor epic with owner agreement).
- Dropped: Owner cancels global panel docking in favor of floating drawers only or a different dashboard architecture.
- Deferred: Production external email provider adapters and full Mail UX workflows (tracked under the separate Mail Extension topic/tickets); cross-window live controller handoff across multiple Electron/browser windows.

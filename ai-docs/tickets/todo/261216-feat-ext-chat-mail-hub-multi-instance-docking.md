---
title: "외부 채팅·메일 허브 분리, 다중 인스턴스 컨트롤러, 좁은 뷰 반응형 및 고정 패널 도킹 어댑터 (Child #3 (`261216-feat-ext-chat-mail-hub-multi-instance-docking`))"
parent: 261216-epic-global-panel-drawer-docking
blocked-by: 261216-feat-bgal-global-docking-contract-and-lifecycle
related:
  261127-feat-ws-pluggable-chat-mail-client: existing shared chat/mail drawer client and views
  261213-feat-frontend-composite-accumulation-budget-gate: hidden-card producer suspension and bounded residency alignment
  261210-feat-electron-ctrl-r-card-routing: soft touchpoint for focused docked card reload routing
---

# External Chat/Mail Hub, Per-Target Multi-Instance Controller, Container-Responsive Narrow View, and Global Panel Docking Adapter (Child #3 (`261216-feat-ext-chat-mail-hub-multi-instance-docking`))

## Background

External Chat and External Mail currently run inside a single document-global drawer client (`frontend/src/ext-chat-drawer.ts`) whose constructor simultaneously manages `/drawers` discovery, a document-level `/api/ext/chat/events` EventSource, global window listeners, the `#ecdrawer` DOM element, and active chat/mail content rendering. Switching drawers tears down and clears views (`ext-chat-drawer.ts:21–26,77–89`), creating a second client would duplicate `#ecdrawer`, global listeners, and SSE connections (`ext-chat-drawer.ts:30–47,173`), and both `chat-view.ts:221` and `mail-view.ts:35` gate read settlement on `closest('[open]')` — a floating-drawer assumption that breaks inside `#bgal` global gallery cards.

Under epic `261216-epic-global-panel-drawer-docking`, users need per-service (`drawer_id`) global `#bgal` cards for External Chat and External Mail alongside floating drawers, with bidirectional Dock/Float transfers preserving drafts and scroll position, simultaneous per-service cards in Stage 1, and container-width responsive layouts that treat narrow docked views (`~350–640px`) as a first-class primary target.

## Decisions

All decisions below were explicitly confirmed by the owner on the whiteboard (`(108)`, `(111)`–`(118)`):

1. **Global cross-session cards per service (`drawer_id`) in Stage 1 (`(111)=a`, `(114)=a`, `(117)=a`)**: Each external chat or mail service (`drawer_id`) docks as its own global `#bgal` card (`ext-chat` / `ext-mail`), supporting simultaneous cards for different services in Stage 1 while deduplicating cards targeting the same `(kind, drawer_id)`.
   - *Rejected*: Single shared "Extensions" card multiplexing all services; duplicate cards for the same `drawer_id`; deferring multi-service Chat/Mail docking to Stage 2.
2. **Bidirectional Dock/Float with single-owner focus-existing (`(113)=a`)**: Users can create/dock a target from either the `#bgal` `+` picker or the floating drawer's Dock button, and pop a docked card back out to the floating drawer. Triggering a target that is already docked reveals and focuses the existing docked card instead of opening a second live view, and Dock/Float handoffs preserve unsaved drafts and scroll position.
   - *Rejected*: One-way docking; recreating views from scratch and losing drafts/scroll on transfer.
3. **Container-width auto-stepping with ~350–640px narrow docked views as primary target (`(115)=a`, `(108)=a` note)**: Layout breaks strictly on the card/drawer container width (`ResizeObserver` / CSS container queries), never `window.innerWidth`:
   - Narrow docked cards (`~350–540px`): clean 1-pane drill-down (list → detail with back navigation, collapsible/dropdown filter or folder controls, no horizontal clipping).
   - Compact docked target (`~540–640px+`): primary docked Chat and Mail view that stays legible and usable without horizontal overflow (respecting readable message/body width while keeping list/folder access one click away).
   - Wide container (`>=780px` / `>=1100px` drawer or fullscreen): preserves the settled compact/split multi-pane layouts (`(103)=a`, `(108)=a`).
   - *Rejected*: Viewport-width media queries; shrinking desktop 3-pane drawers into unreadable columns inside `#bgal`.
4. **Shared host contract alignment (`(112)=a`, `(116)=a`)**: Implement Extension Chat/Mail docking exclusively through the shared `#bgal` global docking host contract delivered by Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`) (`registerGlobalKind`, dynamic `gal-launch.js` picker registration, canonical target identity in existing `global_panels.go` `data` JSON, and symmetric visibility/producer-lease hooks), keeping Stage 1 Backend T0 / Overall T1 patch-safe.
   - *Rejected*: Custom gallery hooks bypassing Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`)'s shared contract; backend schema changes in Child #3 (`261216-feat-ext-chat-mail-hub-multi-instance-docking`).


Owner confirmed `(119)..(121)=ok` on 2026-12-16; Office Main Lead confirmed the reserved child stems on 2026-12-16.

- (119) [announced] Track Extension Chat/Mail docking as Child #3 (`261216-feat-ext-chat-mail-hub-multi-instance-docking`) (`todo/`, `parent: 261216-epic-global-panel-drawer-docking`) on `impl/develop/ticket-global-panel-drawer-docking`, depending on Main Lead's Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`) shared contract before `ready/` promotion/dispatch.
  Citation: Owner decision `(118)=a` and squad ownership split locked with Office Main Lead (`2026-12-16`).
- (120) [technical] Scope live single-owner controller transfer and focus-existing to one dashboard document/window (with canonical persisted `(kind, drawer_id)` deduplication across reloads); store target identity inside existing `global_panels.go` `data` JSON (`{drawer_id}`, unchanged schema version → Backend T0 / Overall T1); and bind controller visibility and producer suspension to Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`)'s symmetric `shown(handle)` / `hidden(handle)` and producer-lease callbacks.
  Reason: Live DOM/EventSource/draft controllers cannot transfer across windows without split-brain locks; reusing `data` keeps Stage 1 patch-safe (`global_panels.go:57–64,461–462`); `WsPanelFreeze` alone does not suspend producers (`dashboard-panel-freeze.js:1–18`).
  - Rejected: Cross-window BroadcastChannel handoff — live DOM/EventSource/draft controllers cannot transfer across windows without split-brain locks; schema-version changes — reusing existing data avoids the T3 old-writer refusal; projection-only suspension — WsPanelFreeze alone does not suspend producers.
- (121) [technical] Split `frontend/src/ext-chat-drawer.ts` into one document-level hub (single `/api/ext/chat/events` EventSource, `/drawers` discovery, top handles, Add popover, ownership/focus-existing routing) plus one controller per `drawer_id` (active runtime/workspace/capabilities, tabs, rooms, views, drafts, scroll, async generation/pending refresh flags, ephemeral timers, visibility, container layout, descendant disposal); replace `closest('[open]')` read settlement (`chat-view.ts:221`, `mail-view.ts:35`) with explicit controller visibility (`mounted && visible && !document.hidden`); and preserve settled Round 1 Chat Drawer FE UX (`(96)`, `(102)`–`(105)`) from `impl/develop/fe-ext-chat-drawer-round1`.
  Reason: Multiple current `DrawerClient` instances duplicate `#ecdrawer`, global listeners, and SSE streams (`ext-chat-drawer.ts:30–47,173`); `closest('[open]')` breaks read settlement when mounted inside a gallery card.
  - Rejected: Multiple copies of the current DrawerClient — duplicates #ecdrawer, global listeners, and SSE connections; closest('[open]') read settlement — fails inside a global gallery card.

## Constraints

- **Required Implementation Manuals** (per `AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Hard Dependency**: Blocked by Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`) (Shared `#bgal` Global Docking Contract, symmetric `shown`/`hidden` + producer-lease lifecycle, dynamic `+` picker registration, and Dock/Float ownership API). The exact prerequisite is recorded in frontmatter; it must satisfy the ticket convention promotion and dispatch gates.
- **Branch Coordination**: Coordinate with active Chat Drawer Round 1 FE work (`impl/develop/fe-ext-chat-drawer-round1`, covering settled UX `(96)` merged Contacts & Org tab and `(102)`–`(105)` Slack/Teams layout, unified room list, and 780px/1100px drawer breakpoints) so none of those settled UX behaviors regress when extracting the hub and per-target controllers.
- **No Backend Schema Bump**: Stage 1 must not bump `global_panels.go` fallback schema version or add non-T0 backend storage fields; persisted identity lives inside `data` JSON (`{drawer_id}`), and unavailable persisted `drawer_id` targets degrade cleanly to non-destructive unavailable placeholders while disappearing from the dynamic `+` picker.
- **Frontend Authoring & Lifecycle**: Follow `ai-docs/manuals/frontend-authoring.md` strictly — one shared SSE producer per document, bounded caches, clean controller `dispose()` on card unmount, zero lingering timers/listeners/ResizeObservers on hidden or closed cards, and explicit visibility gating so hidden docked cards do not trigger read marks or background DOM churn.
- **Unified Wait Criteria & Host-Neutral Verification**: All new or modified frontend unit/Playwright/Go tests must obey `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` (condition-based waits, no per-test timeout literals or fixed sleeps). Check local `exec.lock_profiles` via `ws/config.get` / `local-machine-context.local.md` and run heavy verification through `ws/exec.locked` (omitting `profile` when no remote offload profile is configured on the host).

## Prior Art

- `agents-plugin-tool/frontend/src/ext-chat/chat-view.ts` (`chat-view.ts:58–63,228,251`) and `agents-plugin-tool/frontend/src/ext-chat/mail-view.ts` (`mail-view.ts:42–43,87`) already maintain instance-owned pane collections and explicit disposal hooks, providing a clean boundary for per-`drawer_id` controllers.
- `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global.js` (`registerGlobalKind`) and `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js` (`register(def)` / `unregister(id)`) provide the existing global renderer and dynamic launcher registries that Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`) extends with symmetric lifecycle and ownership hooks.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-panel-freeze.js` provides projection deferral (`WsPanelFreeze`), which complements (but does not replace) explicit controller visibility and producer leases.

## Phases

### Phase 1: Extension Chat/Mail Hub, Multi-Instance Per-Target Controller, Narrow Responsive Layout, and Global Docking Adapter

**Goals**
1. Refactor the Extension Chat/Mail frontend (`agents-plugin-tool/frontend/src/ext-chat-drawer.ts`, `frontend/src/ext-chat/*`, and associated extension dashboard CSS) to support simultaneous per-`drawer_id` instances across floating drawer and `#bgal` global docked cards without duplicating SSE streams, DOM IDs, or document listeners.
2. Implement explicit controller visibility and host-container sizing so read settlement, ephemeral indicators, and refresh projection behave accurately whether hosted in the floating drawer or a `#bgal` card (including unselected/frozen global pages and background tabs).
3. Register `ext-chat` and `ext-mail` global panel adapters and dynamic `+` picker targets against Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`)'s shared contract, supporting:
   - Bidirectional Dock (floating drawer → `#bgal` global card) and Float/Pop-out (`#bgal` global card → floating drawer) transferring the live controller (preserving unsaved drafts, active selection, and scroll position) with a lightweight serializable fallback snapshot on remount/reload.
   - Single-owner focus-existing: activating a top handle or `+` picker target for an already-docked `drawer_id` reveals and focuses the existing global card rather than mounting a duplicate.
   - Unavailable target degradation: when a previously docked `drawer_id` is disconnected or removed from `/drawers`, remove it from the `+` picker while rendering a clean non-destructive unavailable placeholder on the persisted card (and auto-reconnecting if the service returns).
4. Deliver container-width responsive layouts (CSS container queries / `ResizeObserver`) for both Chat and Mail panes:
   - Narrow 1-pane drill-down (`~350–540px`): room/thread list ↔ active conversation/mail body with explicit back navigation and compact header/filter controls, zero horizontal overflow.
   - Primary compact docked width (`~540–640px+`): crisp docked Chat/Mail experience with collapsible folder/room chrome and readable body width.
   - Wider drawer/card widths (`>=780px`, `>=1100px`, fullscreen): seamlessly step up into multi-pane split layouts while preserving settled Chat Drawer Round 1 UX (`(96)`, `(102)`–`(105)`).

**Target Behavioral Contract (Literal Sketch)**

```ts
// Document-level hub owns shared discovery, single SSE stream, handles, and ownership lookup.
interface ExtCommHub {
  readonly drawers: ReadonlyMap<string, DrawerDescriptor>;
  ensureController(drawerId: string): ExtTargetController;
  findOwner(drawerId: string): { mode: "floating" | "docked"; panelId?: string } | null;
  openOrFocus(drawerId: string): void;
  dockFromFloating(drawerId: string): Promise<void>;
  floatFromDocked(drawerId: string, panelId: string): Promise<void>;
}

// One controller per drawer_id; mounted in either floating drawer OR one docked #bgal card at a time.
interface ExtTargetController {
  readonly drawerId: string;
  readonly kind: "ext-chat" | "ext-mail";
  mount(hostEl: HTMLElement, mode: "floating" | "docked"): void;
  unmount(reason: "transfer" | "close" | "dispose"): void;
  setVisible(visible: boolean): void; // gates read settlement & expensive DOM projection; no closest('[open]')
  setContainerWidth(widthPx: number): void; // drives narrow/compact/split layout stepping
  captureStateSnapshot(): ExtTargetSnapshot; // lightweight draft/selection/scroll fallback for remount
  dispose(): void;
}
```

*(Note: exact Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`) host registration signatures align with Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`)'s finalized contract once landed; confirmed decisions `(120)` and `(121)` govern the document boundary, hub/controller split, and visibility lifecycle.)*

**Deferred Scope**
- Global 2D split pane layout and persistence compatibility (Child #2 (`261216-feat-bgal-global-2d-split-layout-and-compat`)).
- Tracker docking and multi-instance isolation (Child #4a (`261216-feat-tracker-stage1-global-docking-adapter`) / Child #4b (`261216-feat-tracker-stage2-multi-store-docking`)).
- Cross-track composite verification is owned by Child #5 (`261216-feat-global-docking-cross-track-verification`); the focused adapter verification below remains in this child.
- Full Mail Extension triage UX (Reply-All, Forward, drafts backend, HTML sanitization pipeline, AI-mail approval flows) and production external email provider adapters (tracked in the Mail Extension workstream).

**Verification**
- Frontend bundle build, TypeScript typecheck, and unit/contract tests (`npm run verify` / Vitest or Node test runner via `ws/exec.locked` per host profile):
  - Hub maintains exactly one `/api/ext/chat/events` EventSource across multiple simultaneous docked `ext-chat` and `ext-mail` controllers.
  - Read settlement triggers only when `controller.isVisible()` (`mounted && visible && !document.hidden`) and never relies on `closest('[open]')`; hidden/unselected cards suspend DOM refresh work and emit zero unread-clear RPCs.
  - Dock ↔ Float handoff preserves unsaved draft text, active room/message selection, and scroll offset; clicking handle or `+` picker for an already-docked `drawer_id` focuses the existing card without creating a duplicate.
  - Disconnected/unavailable `drawer_id` unregisters from `+` picker and renders an unavailable placeholder on persisted global cards without deleting the entry.
  - Container-width stepping tests verify narrow 1-pane drill-down (`360px`, `480px`), compact docked view (`640px`), and wider split layouts (`900px`, `1200px`) with zero horizontal overflow.
  - Clean `dispose()` removes all observers, timers, and subscriptions (aligned with `frontend-authoring.md` and `261213-feat-frontend-composite-accumulation-budget-gate`).
- Browser/Playwright integration verification (via `ws/exec.locked` per host profile, following unified wait criteria with zero fixed sleeps or per-test timeout literals) covering simultaneous docked Chat + Mail cards, Dock/Float state preservation, and reload persistence.

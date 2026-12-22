---
title: "외부 채팅·메일 허브 분리, 다중 인스턴스 컨트롤러, 좁은 뷰 반응형 및 고정 패널 도킹 어댑터 (Child #3 (`261216-feat-ext-chat-mail-hub-multi-instance-docking`))"
parent: 261216-epic-global-panel-drawer-docking
blocked-by: 261216-feat-bgal-global-docking-contract-and-lifecycle
related:
  261127-feat-ws-pluggable-chat-mail-client: existing shared chat/mail drawer client and views
  261213-feat-frontend-composite-accumulation-budget-gate: hidden-card producer suspension and bounded residency alignment
  261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs: downstream unified Mail UX v3 consuming this hub and container-width host foundation
  261210-feat-electron-ctrl-r-card-routing: soft touchpoint for focused docked card reload routing
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c9b92c5b65f32b6e
sage-review-completeness-reviewed: 80c4941bab7f822a
completed: 2026-12-22
---

# External Chat/Mail Hub, Per-Target Multi-Instance Controller, Container-Responsive Narrow View, and Global Panel Docking Adapter (Child #3 (`261216-feat-ext-chat-mail-hub-multi-instance-docking`))

## Background

External Chat and External Mail currently run inside a single document-global drawer client (`agents-plugin-tool/frontend/src/ext-chat-drawer.ts`) whose constructor simultaneously manages `/drawers` discovery, a document-level `/api/ext/chat/events` EventSource, global window listeners, the `#ecdrawer` DOM element, and active chat/mail content rendering. Switching drawers tears down and clears views (`ext-chat-drawer.ts:21–26,77–89`), creating a second client would duplicate `#ecdrawer`, global listeners, and SSE connections (`ext-chat-drawer.ts:30–47,173`), and both `chat-view.ts:221` and `mail-view.ts:35` gate read settlement on `closest('[open]')` — a floating-drawer assumption that breaks inside `#bgal` global gallery cards.

Under epic `261216-epic-global-panel-drawer-docking`, users need per-service (`drawer_id`) global `#bgal` cards for External Chat and External Mail alongside floating drawers, with bidirectional Dock/Float transfers preserving drafts and scroll position, simultaneous per-service cards in Stage 1, and container-width responsive layouts that treat narrow docked views (`~350–640px`) as a first-class primary target.

## Decisions

All decisions below were explicitly confirmed by the owner on the whiteboard (`(108)`, `(111)`–`(118)`):

1. **Global cross-session cards per service (`drawer_id`) in Stage 1 (`(111)=a`, `(114)=a`, `(117)=a`)**: Each external chat or mail service (`drawer_id`) docks as its own global `#bgal` card (`ext-chat` / `ext-mail`), supporting simultaneous cards for different services in Stage 1 while deduplicating cards targeting the same `(kind, drawer_id)`.
   - *Rejected*: Single shared "Extensions" card multiplexing all services; duplicate cards for the same `drawer_id`; deferring multi-service Chat/Mail docking to Stage 2.
2. **Bidirectional Dock/Float with single-owner focus-existing (`(113)=a`)**: Users can create/dock a target from either the `#bgal` `+` picker or the floating drawer's Dock button, and pop a docked card back out to the floating drawer. Triggering a target that is already docked reveals and focuses the existing docked card instead of opening a second live view, and Dock/Float handoffs preserve unsaved drafts and scroll position.
   - *Rejected*: One-way docking; recreating views from scratch and losing drafts/scroll on transfer.
3. **Container-width host foundation with ~640px as a primary target (`(115)=a`, `(108)=a`, Mail supersession `(5470)=b`, `(5471)=ok`, `(5472)=a`)**: Use card/drawer container width (`ResizeObserver` / CSS container queries), never `window.innerWidth`:
   - `ext-mail`: Owner-confirmed `(5470)=b`, `(5471)=ok` (approved interactive mockup v3 `ai-docs/assets/mockups/261221/mail-extension/index.html`) and `(5472)=a` supersede `(122)=a` completely. Mail unifies `<1280px` onto List-Only inline expansion + Vertical Split, adding Horizontal Split at `>=1280px`; full UX implementation belongs to `261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs`.
   - Child #3 supplies per-instance container-width observation/application across ~640px, ~900px and >=1280px, preserving functional existing `MailView` in docked/floating hosts without clipping or crashing. Build no separate Mail 1-pane drill-down or back-bar; downstream UX v3 consumes this foundation.
   - `ext-chat` at ~350–540px: 1-pane (`room list ↔ active timeline`) with back navigation; ~540–640px+: compact primary docked layout per `(115)=a` and `(103)=a`; wider/floating widths retain settled stepping, including >=1100px split per `(103)=a`.
   - *Rejected*: Viewport-width breakpoints, retaining a separate narrow Mail drill-down, and implementing throwaway Mail layouts before downstream UX v3.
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

- (5312)=a [policy], confirmed by owner (5373=a) and lead digest on 2026-12-16: keep snapshots document-memory-only for same-document live Dock/Float transfer, remount and rollback. Full dashboard reload persists canonical `(kind, drawer_id)` layout identity only; never persist corporate Chat/Mail draft text in `localStorage` or `sessionStorage`. Rejected: (b) tab storage draft restoration and (c) durable draft storage in this scope.
- (5312) owner addendum: warn before leaving with unsent drafts. The document-level `ExtDockHub.hasUnsavedDrafts(): boolean` aggregates every live Chat/Mail controller, floating or docked (including hidden controllers). Child #3 owns the top-level browser leave guard and integration with `window.wsNativeCloseReady()` for Electron quit. Desktop reload gating and `will-prevent-unload` confirmation remain explicit companion Desktop work, consuming that same pull hook; no new IPC or core-child change.

- (5391) [technical], auto-confirmed from autonomous design finding: aggregate frame-owned `ExtDockHub` dirty predicates in the same-origin top window using the existing settings draft pattern; install the removable browser guard there. Rejected: frame-local-only guarding, because Electron polls top-frame `wsNativeCloseReady()` and the browser must guard top-level leave.
- (5392) [technical], auto-confirmed from autonomous design finding: derive persisted `ext-chat`/`ext-mail` kind from `Drawer.domain`; capability-selected Chat/Mail tabs do not change canonical identity. Rejected: deriving kind from active tab, because both tabs can exist for one drawer and would create duplicate owners.
- (5393) [technical], auto-confirmed from autonomous design finding: dirty accounting includes retained room/thread composers, attachments, Mail metadata and undelivered attempts; effective read visibility also requires shell visibility, gallery activation and visible content (Chat active timeline; Mail expanded/selected body). Rejected: checking only the mounted composer or document visibility, because hidden retained drafts can be lost and hidden content must not settle reads.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Required Implementation Manuals** (per `AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Hard Dependency**: Blocked by Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`) (Shared `#bgal` Global Docking Contract, symmetric `shown`/`hidden` + producer-lease lifecycle, dynamic `+` picker registration, and Dock/Float ownership API). The exact prerequisite is recorded in frontmatter; it must satisfy the ticket convention promotion and dispatch gates.
- **Branch Coordination**: Coordinate with unmerged Chat Drawer Round 1 FE work (`impl/develop/fe-ext-chat-drawer-round1`, covering settled UX `(96)` merged Contacts & Org tab and `(102)`–`(105)` Slack/Teams layout, unified room list, and Chat 780px/1100px drawer breakpoints) so those settled Chat behaviors survive hub/controller extraction. Mail follows `(5470)=b` / `(5471)=ok` / `(5472)=a`, with full UX v3 deferred to `261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs`.
- **No Backend Schema Bump**: Stage 1 must not bump `global_panels.go` fallback schema version or add non-T0 backend storage fields; persisted identity lives inside `data` JSON (`{drawer_id}`), and unavailable persisted `drawer_id` targets degrade cleanly to non-destructive unavailable placeholders while disappearing from the dynamic `+` picker.
- **Frontend Authoring & Lifecycle**: Follow `ai-docs/manuals/frontend-authoring.md` strictly — one shared SSE producer per document, bounded caches, clean controller `dispose()` on final removal (transfer detaches/attaches the live controller under core-owned commit/rollback per confirmed (5310)), suspend renderer-owned recurring work and producer leases on hidden cards; release all owned timers/listeners/ResizeObservers on final disposal while retaining shared semantic ingestion needed by other owners, and explicit visibility gating so hidden docked cards do not trigger read marks or background DOM churn.
- **Unified Wait Criteria & Host-Neutral Verification**: All new or modified frontend unit/Playwright/Go tests must obey `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md` (condition-based waits, no per-test timeout literals or fixed sleeps). Check local `exec.lock_profiles` via `ws/config.get` / `local-machine-context.local.md` and run heavy verification through `ws/exec.locked` (omitting `profile` when no remote offload profile is configured on the host).

- **Draft-loss boundary (5312)**: document-memory-only transient state; canonical panel identity alone survives full reload. Child #3 owns `ExtDockHub.hasUnsavedDrafts()`, the top-level browser leave guard and `window.wsNativeCloseReady()` integration. Desktop `MENU.RELOAD`/`MENU.FORCE_RELOAD` gating plus `will-prevent-unload` confirmation are companion work outside this ticket, coordinated with `261210-feat-electron-ctrl-r-card-routing`; this child does not edit `agents-plugin-tool/desktop/`. Do not claim Electron reload protection from a browser listener alone.

## Prior Art

- `agents-plugin-tool/frontend/src/ext-chat/chat-view.ts` (`chat-view.ts:58–63,228,251`) and `agents-plugin-tool/frontend/src/ext-chat/mail-view.ts` (`mail-view.ts:42–43,87`) already maintain instance-owned pane collections and explicit disposal hooks, providing a clean boundary for per-`drawer_id` controllers.
- `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global.js` (`registerGlobalKind`) and `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js` (`register(def)` / `unregister(id)`) provide the existing global renderer and dynamic launcher registries that Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`) extends with symmetric lifecycle and ownership hooks.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-panel-freeze.js` provides projection deferral (`WsPanelFreeze`), which complements (but does not replace) explicit controller visibility and producer leases.

## Source grounding

Verified against HEAD e0aa4af08b on 2026-12-16; short frontend paths elsewhere are relative to agents-plugin-tool/.

- `agents-plugin-tool/frontend/src/ext-chat-drawer.ts#L20-L47` owns the singleton sheet, document listeners, sizing observer and startup; `#L58-L64` discovers drawers; `#L77-L88` clears views on target switches; `#L173` creates the shared EventSource. `chat-view.ts#L221-L228` and `mail-view.ts#L35-L43` confirm the drawer-only read predicate; their pane collections/disposal are at `chat-view.ts#L230-L251` and `mail-view.ts#L42-L87`.
- `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-global.js#L216-L229` forwards shown but no symmetric hidden; create/remove exist internally at `#L749-L789`. The prerequisite landed in Result `1486495207` (2026-12-17): `agents-plugin-tool/frontend/src/lib/global-docking-contract.ts` publishes the adapter contract and `agents-plugin-tool/internal/wsdashboard/testdata/global-docking-fixture.js` demonstrates it. Use the landed signatures and lifecycle rather than this historical baseline. `gal-launch.js#L366-L402` already supplies dynamic register/unregister.
- `agents-plugin-tool/internal/wsdashboard/global_panels.go#L57-L65` carries raw data; `#L737-L766` retains custom JSON, `#L396-L410` retains unknown fallback kinds and `#L456-L479` writes schema version 1. Core prerequisite's directional compatibility sheet constrains final adapter validation; no claim of compatibility with every historical binary is made here.
- Round 1 branch `impl/develop/fe-ext-chat-drawer-round1` exists at `3a80d98456`; `git merge-base --is-ancestor impl/develop/fe-ext-chat-drawer-round1 HEAD` exits 1. Preserve owner-settled `(96)=a` and `(102)`–`(105)=a`; coordinate the unmerged work rather than assuming its UX is already present on this checkout.
- Approved tracked baseline visual reference: `ai-docs/assets/mockups/261202/chat-drawer-client/index.html`, recorded in predecessor `261127-feat-ws-pluggable-chat-mail-client` Decisions and Phase 3 verification. Capture the built result and reference at matching state/viewport in both themes, compare side by side and record capture paths and intentional container-responsive differences in Result. The existing reference does not settle a new 640px docking composition; 640px remains the primary target.
- Existing focused frontend test surface: `agents-plugin-tool/frontend/src/ext-chat/core.test.ts`; `agents-plugin-tool/frontend/package.json` verify runs typecheck, Node tests, Node suites and frontend contracts (no Vitest script).

- Leave-guard evidence at this checkout: `rail.js#L1074-L1083,L1526` exports `WsRail.leaveGuard(holds)`; `dashboard-drafts.js#L2179-L2182` registers it. `dashboard-settings-extras.js#L82-L89` uses the same standard top-window event pattern. `dashboard-lifecycle.js#L149-L165` defines top-frame `wsNativeCloseReady()` with a non-shell early return at L151, frame readiness and settings drafts at L160-L161. Check extension drafts before that early return. `desktop/electron/close.cjs#L96-L110` calls/polls this hook; `main.cjs#L683-L698` currently reloads directly, establishing the separate Desktop reload handoff gap.

## Prior Decisions

- Historical Mail `(122)=a` (2026-12-16: <700px full-width 1-pane, >=700px 2-pane, >=1050px 3-pane) is superseded in full by Owner-confirmed `(5470)=b`, `(5471)=ok`, `(5472)=a` (2026-12-21). Authority: `261216-epic-global-panel-drawer-docking`, synchronized in `e8ea8c00a5e2`, and approved v3 `ai-docs/assets/mockups/261221/mail-extension/index.html`. The new contract removes separate Mail drill-down; `<1280px` uses List-Only inline expansion + Vertical Split and `>=1280px` adds Horizontal Split. Child #3 supplies only the hub/host foundation; `261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs` owns full Mail UX v3. Chat `(103)=a` / `(115)=a` remain unchanged.

- 261216-feat-bgal-global-docking-contract-and-lifecycle (2026-12-16, Decisions): "adapters own detach/attach hooks carrying the live controller and DOM handle; the core owns transfer commit/rollback" — bearing: constrains
- 261216-epic-global-panel-drawer-docking (2026-12-16, Decisions): "Scope live single-owner controller transfer and focus-existing to one dashboard document/window" — bearing: constrains
- 261127-feat-ws-pluggable-chat-mail-client (2026-12-02, Decisions): "Approved visual reference: ai-docs/assets/mockups/261202/chat-drawer-client/index.html" — bearing: constrains

Rationale lookup limitation: path and title queries timed out even after narrowing by date; site query returned no threads on 2026-12-16. The entries above are direct full-ticket decision reads, not successful rationale-index matches.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/frontend/src/ext-chat-drawer.ts, ext-chat/*, dashboard CSS/gallery integration and internal/wsdashboard/assets/dashboard-lifecycle.js |
| scope.surface | cross-module | Document hub, per-target controllers, shared global gallery host and top-level browser/native-close readiness |
| scope.new_public_symbol | yes | ext-chat/ext-mail adapter registration across host boundary; exact signatures published in frontend/src/lib/global-docking-contract.ts |
| scope.new_type_contract | yes | Phase 1 hub/controller live transfer and visibility, ExtDockHub.hasUnsavedDrafts() and existing wsNativeCloseReady() integration; landed DockAdapter signatures in frontend/src/lib/global-docking-contract.ts |
| scope.test_surface | existing | agents-plugin-tool/frontend/src/ext-chat/core.test.ts and frontend/package.json verify; new test filenames unspecified |
| complexity.reuse_points | confirmed | ChatView/MailView instance panes, registerGlobalKind registry, gal-launch register/unregister |
| complexity.side_effect_risk | high | Live transfer and target switching can lose drafts or duplicate streams/leases |
| risk.correctness | high | Deduplication, stale async completion, hidden read marks and transfer rollback affect user state |
| risk.fit | high | Singleton extraction integrates the landed host contract and unmerged Round 1 UX |
| risk.test | high | Live DOM identity, IME, scroll and hidden producer suspension require focused browser evidence |
| risk.security_or_contract | moderate | Memory-only drafts require browser leave/native-close guarding; no draft browser-storage writes; canonical identity and Backend T0 / Overall T1 remain intact |

## Phases

### Phase 1: Extension Chat/Mail Hub, Multi-Instance Per-Target Controller, Narrow Responsive Layout, and Global Docking Adapter

**Goals**
1. Refactor the Extension Chat/Mail frontend (`agents-plugin-tool/frontend/src/ext-chat-drawer.ts`, `frontend/src/ext-chat/*`, and associated extension dashboard CSS) to support simultaneous per-`drawer_id` instances across floating drawer and `#bgal` global docked cards without duplicating SSE streams, DOM IDs, or document listeners.
2. Implement explicit controller visibility and host-container sizing so read settlement, ephemeral indicators, and refresh projection behave accurately whether hosted in the floating drawer or a `#bgal` card (including unselected/frozen global pages and background tabs).
3. Register `ext-chat` and `ext-mail` global panel adapters and dynamic `+` picker targets against Child #1 (`261216-feat-bgal-global-docking-contract-and-lifecycle`)'s shared contract, supporting:
   - Bidirectional Dock (floating drawer → `#bgal` global card) and Float/Pop-out (`#bgal` global card → floating drawer) transferring the live controller (preserving unsaved drafts, active selection, and scroll position) with a document-memory-only fallback snapshot for same-document remount/rollback; full reload restores canonical layout identity only, never draft content.
   - Single-owner focus-existing: activating a top handle or `+` picker target for an already-docked `drawer_id` reveals and focuses the existing global card rather than mounting a duplicate.
   - Unavailable target degradation: when a previously docked `drawer_id` is disconnected or removed from `/drawers`, remove it from the `+` picker while rendering a clean non-destructive unavailable placeholder on the persisted card (and auto-reconnecting if the service returns).
4. Deliver Chat container-width layouts and reusable Mail host sizing using CSS container queries / `ResizeObserver`:
   - `ext-mail`: observe and apply each host container width at ~640px, ~900px and >=1280px without `window.innerWidth` media queries; keep existing `MailView` functional in docked and floating hosts without clipping/crashing, preserving reading/draft state through resizing and transfers. No separate Mail 1-pane drill-down, back-bar, or obsolete 700px/1050px stepping is implemented. Full Mail UX v3 belongs to `261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs` per `(5470)=b` / `(5471)=ok` / `(5472)=a`.
   - `ext-chat`: ~350–540px is 1-pane room list ↔ active timeline with explicit back navigation; ~540–640px+ is compact primary docked layout; wide/floating containers retain settled 2/3-pane stepping (>=1100px split per `(103)=a`) and Round 1 UX `(96)`, `(102)`–`(105)`.
5. Implement the document-level `ExtDockHub.hasUnsavedDrafts(): boolean` aggregation and top-level leave protection. Register a removable `beforeunload` listener using `WsRail.leaveGuard` (or its standard `preventDefault()` / `returnValue = ""` behavior) while any controller has unsent drafts; browser-native confirmation text is platform-controlled, so communicate draft loss without depending on a custom browser prompt string. Wire the same predicate into `dashboard-lifecycle.js`'s `window.wsNativeCloseReady()` before its early-return paths so it returns false for extension drafts in both shell and non-shell top-frame modes. Preserve existing composer/frame/settings readiness checks. Remove the listener and hub exposure on disposal, and ensure transfers do not temporarily clear the predicate. This supplies Electron quit protection via the existing close controller; full Desktop reload protection requires the companion work below.

**Target Behavioral Contract (Literal Sketch; private adapter concepts only)**

Confirmed (5310)=a assigns live controller/DOM detach/attach hooks to adapters and transfer commit/rollback to the core. Hub methods below request the core operation; they must not implement competing destination ownership, persistence, or rollback. Exact public signatures are published in `agents-plugin-tool/frontend/src/lib/global-docking-contract.ts`, with a working adapter in `agents-plugin-tool/internal/wsdashboard/testdata/global-docking-fixture.js` (Child #1 Result `1486495207`). `unmount("transfer")` must retain live state; final disposal applies only to final removal. Snapshots remain document-memory-only under confirmed (5312)=a; reload does not restore transient drafts, selection or scroll.

```ts
// Document-level hub owns shared discovery, single SSE stream, handles, and ownership lookup.
interface ExtDockHub {
  hasUnsavedDrafts(): boolean; // aggregates all live controllers regardless of host or visibility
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
  setContainerWidth(widthPx: number): void; // drives Chat stepping and Mail container-width host plumbing
  captureStateSnapshot(): ExtTargetSnapshot; // lightweight draft/selection/scroll fallback for same-document remount/rollback only
  dispose(): void;
}
```

*(Note: the private controller sketch is mapped onto the landed `DockAdapter` / `GlobalDocking` contract; confirmed decisions `(120)` and `(121)` govern the document boundary, hub/controller split, and visibility lifecycle. Mount suspended, supply a dedicated drawer body with its release callback, synchronously detach the same live handle (or return false to veto), and attach it to the destination or original host on rollback. Pair shown/hidden; start renderer work only in `resume(handle)` and return its complete suspension callback. Adapter `unmount(handle)` is final teardown, distinct from private controller transfer detachment. Keep shared semantic ingestion outside the renderer lease.)*

**Frame, Identity and Retained State Contract**

- Frame-owned hubs register and unregister their dirty predicates with a same-origin top-window aggregate using the existing `dashboard-settings-extras.js:78-91` pattern; standalone top-frame use registers directly. Top-level `ExtDockHub.hasUnsavedDrafts()` asks all live frame/controller predicates, including docked, floating and hidden views. Bind the removable browser guard to that top window and consume the aggregate before any `wsNativeCloseReady()` early return. Frame teardown removes its registration without leaking references; Dock/Float ownership transfer must preserve dirty coverage throughout. Preserve existing frame/composer/settings draft checks. No new Desktop IPC or core API is introduced.
- Derive canonical kind from `Drawer.domain` and target_id from `drawer_id`; capability-derived Chat/Mail tabs cannot rekey the persisted `(kind, target_id)` pair. Register via core `registerGlobalKind`; consume core `focusOrCreateGlobal`, `createGlobalPanel`, `removeGlobalPanel`, `shown(handle)`/`hidden(handle)`, producer leases and detach/attach hooks with core commit/rollback, using the landed `DockAdapter` / `GlobalDocking` signatures and fixture named above. Do not implement parallel ownership APIs.
- Dirty accounting traverses cached room/thread composers and retained attempts, not just active DOM. Include text, attachments, Mail recipient/subject metadata and undelivered send snapshots; acknowledged sends or explicit discard settle the corresponding state. Effective read eligibility combines mounted/host visibility, top-shell hidden state, gallery activation, document visibility and actual visible content (Chat active timeline; Mail expanded/selected body). Hidden list/detail content never marks reads merely because its controller remains mounted.

**Deferred Scope**
- Full Mail UX v3 layout modes, quiet inline sticky-header expansion, stationary unified multi-draft tab strip and HTML viewer: `261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs`. This child supplies the reusable hub/host foundation and explicit body-visibility read gating only; it creates no throwaway narrow Mail drill-down/back-bar.
- Desktop-domain reload gate and `will-prevent-unload` confirmation: `desktop/electron/main.cjs` menu reload actions must consume `window.wsNativeCloseReady()` via companion Desktop work, coordinated with `261210-feat-electron-ctrl-r-card-routing`. No new IPC channel; this child supplies the aggregate predicate and existing readiness-hook integration only.
- Draft restoration across full reload, tab sessionStorage and durable draft storage are excluded by (5312)=a.
- Global 2D split pane layout and persistence compatibility (Child #2 (`261216-feat-bgal-global-2d-split-layout-and-compat`)).
- Tracker docking and multi-instance isolation (Child #4a (`261216-feat-tracker-stage1-global-docking-adapter`) / Child #4b (`261216-feat-tracker-stage2-multi-store-docking`)).
- Cross-track composite verification is owned by Child #5 (`261216-feat-global-docking-cross-track-verification`); the focused adapter verification below remains in this child.
- Full Mail Extension triage UX (Reply-All, Forward, drafts backend, HTML sanitization pipeline, AI-mail approval flows) and production external email provider adapters (tracked in the Mail Extension workstream).

**Verification**
- Frontend bundle build, TypeScript typecheck, and unit/contract tests (`npm run --prefix frontend verify`, using the existing Node test runner, via `ws/exec.locked` per host profile):
  - Hub maintains exactly one `/api/ext/chat/events` EventSource across multiple simultaneous docked `ext-chat` and `ext-mail` controllers.
  - Read settlement requires mounted + host visibility + top-shell visibility + gallery activation (for docked hosts) + `!document.hidden` + actual visible content (Chat active timeline; Mail expanded/selected body). It never relies on `closest('[open]')`; hidden/unselected cards or bodies emit zero unread-clear RPCs and suspend DOM refresh work.
  - Dock ↔ Float handoff preserves unsaved draft text, active room/message selection, and scroll offset; clicking handle or `+` picker for an already-docked `drawer_id` focuses the existing card without creating a duplicate.
  - Disconnected/unavailable `drawer_id` unregisters from `+` picker and renders an unavailable placeholder on persisted global cards without deleting the entry.
  - Container-width tests hold the browser viewport wide and resize only the host: Mail at 640px, 900px and 1280px+ reports/applies each instance width, stays functional without clipping/crashing in docked/floating hosts, preserves read/draft state and has zero `window.innerWidth` dependency. Assert no separate Mail 1-pane drill-down/back-bar or obsolete 700px/1050px layout branches are introduced. Chat at 360px/480px uses 1-pane room list ↔ timeline with back navigation, 640px uses compact primary layout and >=1100px retains settled split behavior. Verify effective read visibility across host/layout changes.
  - Clean `dispose()` removes all observers, timers, and subscriptions (aligned with `frontend-authoring.md` and `261213-feat-frontend-composite-accumulation-budget-gate`).
- Browser/Playwright integration verification (via `ws/exec.locked` per host profile, following unified wait criteria with zero fixed sleeps or per-test timeout literals) covering simultaneous docked Chat + Mail cards, Dock/Float state preservation, and canonical layout identity persistence across reload (not transient draft restoration).

- Draft-loss protection tests: dirty Chat or Mail controllers (floating, docked, hidden, multiple simultaneous targets) block browser leave and make top-level `wsNativeCloseReady()` resolve false; clean/sent/discarded drafts cease blocking while existing composer/settings/frame protections remain effective. Exercise shell and non-shell early-return paths, transfers, final disposal and listener cleanup. Verify standard browser confirmation with user activation and cancellation preserves the draft; do not assert browser-custom warning text.
- Snapshot/privacy tests assert same-document draft/selection/scroll retention and canonical layout restoration after full reload, with no transient draft restoration and no draft text written to localStorage/sessionStorage or panel data. Browser-confirmed leave intentionally loses memory-only drafts.
- Run fast frontend gates first from `agents-plugin-tool/`: `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py`, `go test ./internal/frontendcontract/...` and affected short untagged tests. Capture the built UI and approved reference side by side at matching state/viewport in both themes. Use targeted browser cases; record omitted broad unfiltered browser suites in Result.

- Focused shell integration with real same-origin frames proves dirty predicates reach the top browser guard/native-close hook; a non-shell fixture covers fallback. Assert registration removal after frame teardown and balanced guard cleanup, plus continuous protection during transfers.
- Switching Chat/Mail tabs on a capability-rich drawer leaves domain-derived kind/identity and owner count unchanged. Cached room/thread drafts, attachments-only state, Mail metadata and failed-send attempts all remain guarded; shell-hidden, inactive-gallery and Mail states with no visible expanded/selected body perform no detail read settlement.

### Result (c7fc3b3258) - 2026-12-22

- Built on `704ec7cdbf`, which already includes the compact drawer and unified directory. A document hub shares one event stream and routes handles and picker entries to the existing owner. Controllers transfer their live DOM through the global docking contract. Inactive hosts suspend refresh and read settlement. Unavailable targets retain their card identity.
- The existing panel data stores only `drawer_id` for each domain-derived kind (backend T0, overall T1). Drafts, selection and scroll survive same-document transfers and remounts in memory. The top window checks dirty controllers from all registered frames before browser leave and native close. A confirmed reload clears drafts.
- Chat switches between rooms and timeline at narrow widths. Mail exposes measured host width and keeps the existing reader, with horizontal scrolling at 360 px. Full Mail v3 remains with `261221-feat-ext-mail-frontend-ux-v3-unified-draft-tabs`.
- Full review found two issues. `2a8fd074fc` releases closed thread histories while preserving drafts, attempts and scroll. `40a8f650c7` tracks submitted fields at their source so a send routed to Sent cannot restore a duplicate Inbox draft. Regression tests cover close, stale loads, retries and acknowledgment before or after reopening. All four independent second-round reviews cleared the repaired candidate.
- Integrated verification at `40a8f650c7` passed. `node frontend/build.mjs --install` built 95 bundles with one existing size warning for `remote-chat.mjs`. `npm run --prefix frontend verify` passed with 7,477 passes and 3 skips. Package asset generation and `--check`, Go tests for frontendcontract, wsi18n and wschat, dashboard ExtChat/GlobalDocking/GlobalPanel tests, TestTestwaitRatchet and TestWindowsTestStaticGuards passed. TestExtChatDrawerBrowser and TestExtChatDockingBrowser passed. Unfiltered dashboard and whiteboard browser suites and broad race suites were omitted under the focused frontend verification policy.
- Compared `visual-final/docking-{chat,mail}-drawer.{dark,light}.actual.png` vs the corresponding `.reference.png` captures of `ai-docs/assets/mockups/261202/chat-drawer-client/index.html` side by side at 1920×1000. The layout hierarchy matches with the intentional unified directory and 780 px floating host in place of the full-width reference. The mockup has only a dark palette, so light contrast was checked on the built UI. Both themes also have `visual-final/docking-{chat,mail}-docked-{360,480,640}.{dark,light}.actual.png` captures in the run scratch directory.

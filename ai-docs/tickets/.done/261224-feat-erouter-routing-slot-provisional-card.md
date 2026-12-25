---
title: 사전 라우터 "세션 라우팅 중" 임시 슬롯 카드 분리 및 발송 대기열 중복 숨김
related:
  261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff: prerequisite (Track 2; builds directly on Track 2 eligibility, pre-staged attachment routing, handoff contract, and rich card rendering in the same composer and router-stack files)
  261224-feat-erouter-sticky-header-and-paper-plane-badge: landed Track 1 sticky header and paper-plane badge
  261224-bug-composer-unfocused-caret-insertion-order: landed unified composer insertion order fix
  261216-bug-compact-composer-outbox-recovery-grid-placement: soft overlap on .d-outbox / .d-outbox-row rules in dashboard-composer-input.css:128-138 (no landing order)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4bc32141a3fe4b85
sage-review-completeness-reviewed: 4bc32141a3fe4b85
completed: 2026-12-25
---

# Pre-Router Provisional "Routing Session" Slot Card and Outbox Deduplication

## Background

When a user sends a pre-router-eligible message (`X-WS-Router: 1`), backend classification runs synchronously inside `handleInboxWrite()` (`agents-plugin-tool/internal/wsdashboard/inbox_routes.go:262-368`; header read at `:298`, classification block `:295-345`), and the browser currently shows only a generic dimmed `.d-outbox-row` spinner in the composer send queue (`outboxRow()` / `outboxShowRows()` / `outboxAdd()` at `dashboard-composer-delivery.js:169-211`; `outboxPump()` from `:330`) until the HTTP POST resolves. Neither the outbox nor `#erouter-dock` distinguishes active pre-router classification from ordinary message transmission, so users perceive the message as stuck in the send queue rather than actively being routed by the pre-router.

Sequencing this change directly after Erouter Track 2 (`261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff`) avoids file collisions across `dashboard-composer-delivery.js`, `dashboard-composer-input.js`, `dashboard-composer-send.js`, and `frontend/src/router-stack.ts`, and builds directly on Track 2's updated eligibility and attachment-routing behavior.

## Decisions

- `(7499)` [confirmed — Owner `7499=a`]: While a router-eligible (`X-WS-Router: 1`) composer POST is in flight, render a frontend-only provisional `"세션 라우팅 중"` / `"Routing session…"` slot card inside `#erouter-dock` and hide the duplicate `.d-outbox-row` in the composer send queue during active `posting`. Keep the outbox entry as the transport, watchdog (`305s`), retry, cancel, and discard authority so on HTTP refusal/failure, watchdog timeout (`unknown`), or manual cancel/retry the provisional card clears immediately and `.d-outbox-row` surfaces with its existing recovery controls intact. Sequence this ticket strictly after Erouter Track 2 (`261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff`).
  - Rejected: (b) Adding a backend provisional `routing` SSE/snapshot state machine (over-engineers transient synchronous classification and expands cross-version SSE contracts); (c) keeping `.d-outbox-row` visible with only a text-label change (does not separate pre-router status into the router slot stack).
- `(7550)` [technical — auto-confirmed]: Manage provisional routing slots through a client-owned registry inside `agents-plugin-tool/frontend/src/router-stack.ts` keyed by the outbox entry's provisional id (see `(7554)`). Merge active provisional cards with server snapshot cards inside `render()` / `reconcile()` (`router-stack.ts:143-153,429-455`) so unrelated SSE revision refreshes (`apply()` at `:487-523`) never wipe an in-flight provisional card, and include active provisional cards in `#erouter-dock` visibility and `#stack-active-cnt` (`js.router.count`). Expose explicit narrow controller methods on the mounted `routerStack` handle (`router-stack.ts:693-718`) invoked by composer delivery in the same write phase on POST start and every terminal/error/cancel transition.
  - Rejected: Appending unmanaged DOM nodes directly to `#erouter-scroll` from composer JS (would be deleted immediately on any SSE revision refresh by `reconcile()`).
- `(7551)` [technical — auto-confirmed]: Track per-entry routing state (`routerEligible` / `routingInFlight`) on the outbox entry when `outboxPump()`'s inner `submit()` computes `routerEligible = preRouterEligible(body)` and arms the watchdog (`dashboard-composer-delivery.js:393-408`, eligibility at `:403-405`; `preRouterEligible()` at `dashboard-composer-input.js:128-132`, `X-WS-Router: 1` set in `post()` at `:144-148`). Only the currently `posting` router-eligible entry hides its own `.d-outbox-row` and displays a provisional card; additional queued entries remain normal visible `.d-outbox-row` items until pumped and evaluated at their own `submit()`. On `routed: true`, Lead acknowledgement (`outboxAcked`), HTTP failure/return (`outboxFail`), `305s` watchdog `unknown` fallback, cancel, or discard, clear `routingInFlight`, remove the provisional card, and reveal `.d-outbox-row` if the entry enters a recovery state (`queued`/`unknown`).
  - Rejected: Hiding the entire outbox container whenever any router POST is in flight (would obscure queued follow-up messages and non-router sends).
- `(7552)` [technical — auto-confirmed]: Compatibility Tier `T0` (transparent) — purely client-side frontend/CSS/i18n change with zero wire, HTTP, SSE, or on-disk schema changes (`ai-docs/manuals/release-compatibility.md`). Add localized provisional-card strings across all 11 shipped locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) to preserve strict key parity (`keys_test.go:356-400`), and style the provisional card using borderless Material tonal surface tokens per `ai-docs/manuals/dashboard-style.md` and reduced-motion rules (`dashboard-router.css:148-150`).
- `(7553)` [technical — auto-confirmed]: Decision ID band `7550-7569` reserved; `Last ID: (7560)`.
- `(7554)` [technical — auto-confirmed, grounding]: Capture the provisional slot id on the entry at `setProvisional()` time (e.g. `entry.provisionalID = entry.recoveryID`) and pass that captured id to every `clearProvisional()` call, over clearing by the live `entry.recoveryID` - resend re-keys `recoveryID` (`dashboard-composer-delivery.js:273`, `m.recoveryClaim = m.recoveryID; m.recoveryID = nextDeliveryID()`), so a live lookup can orphan the card.
- `(7555)` [confirmed — lead, option (a)]: The provisional card carries a single cancel action that invokes `outboxCancel(m)` (`dashboard-composer-delivery.js:562-569`), preserving post-send cancel semantics (`m.cancel = true`, `outboxUnrow(m)`, server cancel deferred to `outboxAcked` `:481`); no handoff or dismiss buttons. This keeps `(7499)`'s manual-cancel trigger reachable while `.d-outbox-row` stays fully hidden during `posting`.
  - Rejected: (b) a compact cancel affordance left visible in the send queue (only partial deduplication); (c) no cancel until the entry settles or reaches `unknown` at `305s` (leaves `(7499)`'s manual-cancel trigger unreachable for up to `305s`).
- `(7556)` [technical — auto-confirmed, design review]: Keep `dashboard-composer-delivery.js` at or below the `30,720 B` split target (27,599 B today, Track 2 adds code too). If the new per-entry state and clear calls would exceed it, place them in a new sibling fragment that carries no `allowlist.tsv` rows, over growing `delivery.js` past the target - `outboxAcked` must stay in `delivery.js` and `dashboard-composer-send.js` must stay immediately before `dashboard-composer-delivery.js` (6ba046300d); register any new fragment in `pages.go` `dashboardScriptFiles`, `asset_source_test.go`, and `testdata/asset-source.cjs`.
- `(7557)` [technical — auto-confirmed, design review]: Hide is fail-open, over hiding unconditionally - when `routerStack` is null or lacks `setProvisional`, never add `d-outbox-row--routing-hidden`. Any path that moves an entry out of `posting` (including `pauseDeliveries()` pausing entries other than the routed one) must remove the hide class and clear that entry's provisional card; enforce it with one sweep helper called from `outboxShowRows()` / `showRecoveredDeliveries()` that clears every entry whose `routingInFlight` is set but whose `recoveryState` is no longer `posting`, plus a test over every `recoveryState` transition.
- `(7558)` [technical — auto-confirmed, completeness review]: `ProvisionalRouteSlot.summary` is the escaped message text truncated with the same length rule `router-stack.ts` applies to server card query previews; an attachment-only message with empty text shows only the localized routing label, over adding a separate attachment-preview string.
- `(7559)` [technical — auto-confirmed, completeness review]: On `routed: true`, clear the provisional card when `settle()` handles the response, over holding it until the next `apply()` brings the server Explore card - a brief visual gap is accepted as cosmetic, and holding risks an orphan card if the SSE refresh lags or never arrives.
- `(7560)` [technical — auto-confirmed, knock-on of `(7555)`]: Composer passes the cancel as a closure on the slot (`ProvisionalRouteSlot.cancel`, bound to `outboxCancel(m)`), over `router-stack.ts` reaching into composer globals; `router-stack.ts` renders it as one `.eact-btn` labeled by a new `js.router.routing_cancel` key added to all 11 locale tables, over reusing a key from another namespace (existing cancel labels are namespace-scoped, e.g. `js.confirm.cancel`, `js.extchat.cancel`). Clicking it calls `clearProvisional()` for that entry right away. Cancel cannot withdraw a classification the server already made: if `routed: true` races the cancel, `settle()` drops the entry (`dashboard-composer-delivery.js:359-372`, comment "no Lead inbox entry to echo, promote, or cancel even if cancel raced the response") and the server Explore card still renders. That is existing behavior, unchanged under `T0`.

## Constraints

- **Prerequisite:** Land after `261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff` (Track 2) merges to `develop` so eligibility (including pre-staged attachments and removed heuristic bypasses) and `router-stack.ts` rich-card layout are final (declared in `blocked-by:`; Track 2 is in `ready/`, not yet landed — pending 261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff). Track 2 edits the same files and test lines (`composer-outbox-resilience.test.cjs` L184, L311, L393), so re-anchor every line cite here against the landed Track 2 code before editing.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- **Hard invariants:**
  - Zero backend HTTP/SSE/snapshot schema changes (`T0` frontend-only).
  - Do not weaken outbox transport guarantees: `305s` router-eligible watchdog (`OUTBOX_ROUTER_WAIT = 305000`), `30s` non-router watchdog (`OUTBOX_WAIT = 30000`, both at `dashboard-composer-delivery.js:4`), `unknown` recovery state, resend, return-to-composer, cancel, and discard behavior (`internal/wsdashboard/testdata/composer-outbox-resilience.test.cjs`, `internal/wsdashboard/composer_outbox_browser_test.go`) must remain intact.
  - Keep all shipped locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`) in strict parity (`internal/wsi18n/keys_test.go:356-400`); every new English key must also be referenced from source (`TestEveryEnglishKeyIsUsed`, `keys_test.go:247`).
  - Rebuild the frontend bundle (`node agents-plugin-tool/frontend/build.mjs --install`, output to git-ignored `agents-plugin-tool/internal/wsdashboard/assets/generated/`) and verify `router_stack_asset_test.go` (skips when the bundle is absent). `generated_assets.go` is a hand-written `go:embed` registry that already lists `router-stack-classic.mjs` (`router_stack_asset.go:5`) and needs no edit.
  - Follow `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`): no per-test timeout literals or fixed `page.waitForTimeout` sleeps.

## Prior Decisions

- 6ba046300d (2026-12-24, commit): "dashboard-composer-send.js must stay immediately BEFORE dashboard-composer-delivery.js: preview_region_asset.go:66 injects the capture-serialization IIFE ahead of the delivery.js name" — bearing: constrains
- 6ba046300d (2026-12-24, commit): "Original filenames keep every allowlist.tsv row (delivery outboxAcked, selections (top)/endRect/placeMention/selectionMentions*); new sibling files carry none — frontendcontract passes with zero allow" — bearing: constrains
- 261224-refactor-split-dashboard-composer-core-wave2 (2026-12-24, Constraints): "Every resulting `.js` file (all 9 files) must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes)." — bearing: constrains
- 7fe48aa4de (2026-12-23, commit): "Computed one pre-timer boolean via preRouterEligible(body) in dashboard-composer-delivery.js outboxPump() and passed it into post('message', body, settle, true, routerEligible) so the 305000ms watchdo" — bearing: supports
- 7fe48aa4de (2026-12-23, commit): "Kept post() starting with ' function post(' and ending at '\n }' and guarded preRouterEligible/OUTBOX_ROUTER_WAIT lookups in outboxPump() so existing VM slice harnesses remain executable" — bearing: constrains
- 453ea93396 (2026-12-23, commit): "Supplied preRouterEligible in sliced VM fixtures composer-outbox-resilience.test.cjs and steer-outbox.test.cjs and updated router-stack.test.ts to pass precomputed verdicts to post()." — bearing: constrains
- 261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract (2026-12-24, Result): "The pre-router now shares one 300-second caller budget across queueing, startup and classification." — bearing: supports
- 11850464ba (2026-12-17, commit): "Merged 261216-feat-user-message-ephemeral-pre-router (impl/develop/boat-xbox-putt, ea36b3b04a..d048a90bd82c, strict T0, off by default)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | frontend/src/router-stack.ts; internal/wsdashboard/assets dashboard-composer-delivery.js dashboard-composer-input.js dashboard-composer-input.css dashboard-router.css; internal/wsi18n/tables 11 json; frontend and wsdashboard tests |
| scope.surface | cross-module | mounted routerStack controller router-stack.ts:693-718 consumed by classic composer scripts through shared routerStack var dashboard-stream.js:395,436-445 (mount may return null) |
| scope.new_public_symbol | yes | setProvisional and clearProvisional on the routerStack controller; i18n keys js.router.routing_session and js.router.routing_cancel |
| scope.new_type_contract | yes | ProvisionalRouteSlot interface in router-stack.ts |
| scope.test_surface | existing | frontend/src/router-stack.test.ts, frontend/src/lib/session-controls-pre-router.test.ts, wsdashboard/testdata/composer-outbox-resilience.test.cjs, wsdashboard/frontend-composer-send-entry.test.js, router_stack_browser_test.go with testdata/router-stack.browser.cjs, composer_outbox_browser_test.go, wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | reconcile router-stack.ts:143-153, render :429-455, .ecard styles dashboard-router.css:19-65, reduced-motion block :148-150, outboxUnrow/outboxShowRows delivery.js:184-199 |
| complexity.side_effect_risk | moderate | per-entry state across six exit branches; pauseDeliveries delivery.js:291-303 pauses and unrows every non-acked entry; resend re-keys recoveryID :273; outboxShowRows :193 re-appends removed rows; no existing hide-class pattern |
| risk.correctness | moderate | missed exit branch orphans a provisional card; routed true path :359-372 drops entry while the server Explore card arrives via separate SSE apply :487-523 |
| risk.fit | moderate | Track 2 not landed and edits every frontend file here; dashboard-composer-delivery.js is 27599 B against the 30720 B split target; outboxAcked must stay in delivery.js per allowlist.tsv |
| risk.test | moderate | 8+ VM slice harnesses stub routerStack and preRouterEligible globals; Track 2 rewrites composer-outbox-resilience.test.cjs L184 L311 L393 |
| risk.security_or_contract | low | T0 frontend-only; X-WS-Router read only at inbox_routes.go:298 and unchanged; summary rendered as textContent |

## Phases

### Phase 1: Provisional "Routing Session" Slot Card in `#erouter-dock` and In-Flight Outbox Deduplication

#### Contract Sketches

1. **Client-owned provisional slot registry in `router-stack.ts`:**
   ```ts
   // agents-plugin-tool/frontend/src/router-stack.ts (controller extension)
   export interface ProvisionalRouteSlot {
     id: string;        // outbox entry provisional id captured at setProvisional time (7554)
     summary: string;   // truncated user message preview (escaped textContent only)
     startedAt: number; // client timestamp for newest-first ordering
     cancel?: () => void; // (7555)/(7560) composer-bound outboxCancel(m); omitted => no cancel button
   }

   // Exposed on the mounted routerStack controller (router-stack.ts:693-718):
   setProvisional(slot: ProvisionalRouteSlot): void;
   clearProvisional(id: string): void;
   ```
   - Maintain a `Map<string, ProvisionalRouteSlot>` (and corresponding DOM element cache) independent of server `snapshot` / `rows` / `slots` state (`router-stack.ts:179-186`).
   - During `render()` (`router-stack.ts:429-455`; today `dock.hidden = !active.length` at `:449`, count at `:435`), render active provisional cards newest-first ahead of active server cards (or ordered cleanly at the top of `#erouter-scroll`), include their count in `#stack-active-cnt` (`js.router.count`), and keep `#erouter-dock` visible whenever either active server cards OR active provisional cards are non-empty.
   - During `apply()` / SSE revision refresh (`router-stack.ts:487-523`; generation change calls `clear()` at `:457-474`), preserve all active provisional slots across unrelated snapshot updates; clear provisional slots on `reset()` (`router-stack.ts:599-606`) / `dispose()` (`:714-717`). Callers: `reset()` at `dashboard-stream-connect.js:262,475` and `dashboard-stream-reload.js:19`; `dispose()` at `dashboard-stream.js:444`.
   - The card exposes no handoff/dismiss actions and exactly one cancel `.eact-btn` (`js.router.routing_cancel`) when `slot.cancel` is present `(7555)`/`(7560)`; clicking it invokes `slot.cancel()` and removes the card immediately.
   - Composer code reaches the controller through the shared-scope `routerStack` variable (`dashboard-stream.js:395`, assigned in `mountRouterStack()` `:436-443`, nulled on session reset `:444`); guard every call (`routerStack && routerStack.setProvisional`).
   - Style `.ecard--provisional` / routing badge in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-router.css:19-65,148-150` using Material tonal surface tokens (`ai-docs/manuals/dashboard-style.md`), animated loading indicator respecting `prefers-reduced-motion`, and no handoff/dismiss action buttons; the single cancel action follows `(7555)` and keeps the outbox as cancel authority (`outboxCancel()` at `dashboard-composer-delivery.js:562-569`: a sent entry sets `m.cancel = true`, unrows, and defers the server cancel to `outboxAcked` `:481`).

2. **Per-entry outbox deduplication & atomic settlement (`dashboard-composer-delivery.js` / `dashboard-composer-input.js`):**
   - When `outboxPump()`'s inner `submit()` evaluates post-Track-2 router eligibility (`dashboard-composer-delivery.js:393-408`, `dashboard-composer-input.js:128-148`) and `routerStack` supports provisional slots:
     - Mark `entry.routingInFlight = true`, capture `entry.provisionalID` `(7554)`, add a dedicated hide class (e.g. `d-outbox-row--routing-hidden` in `dashboard-composer-input.css:128-138`) on THAT entry's `.d-outbox-row` only (a class survives `outboxShowRows()` re-appending rows at `:193`, unlike DOM removal), and call `routerStack.setProvisional({ id: entry.provisionalID, summary, startedAt, cancel: function () { outboxCancel(entry); } })` `(7555)`/`(7560)`.
   - When the POST settles or aborts (`settle()` at `:344-380`) — in EVERY exit branch:
     - `routed: true` (`dashboard-composer-delivery.js:359-372`): call `routerStack.clearProvisional(entry.provisionalID)` in the same phase as removing the outbox row and triggering/receiving the server Explore card refresh (avoid flicker/orphan provisional cards).
     - Lead delivery (`outboxAcked`, `:431-486`; `outboxSync` `:604-626`): clear `entry.routingInFlight` and call `routerStack.clearProvisional(entry.provisionalID)` as the message lands in the Lead feed.
     - HTTP failure / return (`outboxFail` `:494-505`, `outboxReturn` `:531-560`): clear `entry.routingInFlight`, remove `d-outbox-row--routing-hidden`, call `routerStack.clearProvisional(entry.provisionalID)`, and surface the returned/failed state normally.
     - Watchdog `305s` timeout (armed at `:405`) or invalid ack -> paused `unknown` (`pauseDeliveries()` `:291-303`, called from `settle()` `:350-359`): clear `entry.routingInFlight`, remove `d-outbox-row--routing-hidden`, call `routerStack.clearProvisional(entry.provisionalID)`, so the recovery `.d-outbox-row` items rendered by `showRecoveredDeliveries()` (`:242`) immediately show their `Delivery unknown` / `Resend` / `Discard` controls. `pauseDeliveries()` pauses and unrows every non-acked entry, not only the routed one.
     - Cancel / discard (provisional card cancel `(7555)`, recovery actions `:258-289`, `outboxCancel()` `:562-569`): clear `entry.routingInFlight` and call `routerStack.clearProvisional(entry.provisionalID)`. Card cancel on a `posting` entry takes the `m.sent` branch (`m.cancel = true`, row stays out of the queue); a Lead route then issues the server cancel in `outboxAcked` `:481`, and a racing `routed: true` drops the entry with the Explore card still rendered `(7560)`.
   - Non-router sends (`!preRouterEligible`) and queued subsequent entries (still in `recoveryState === "queued"`) never hide their `.d-outbox-row` and never create provisional cards.

3. **Localization & asset build (`wsi18n` / `wsdashboard`):**
   - Add provisional routing status keys (e.g. `js.router.routing_session` = `"Routing session…"` / `"세션 라우팅 중"`, `js.router.routing_cancel` for the card cancel action `(7560)`, plus accessible status/aria label if needed) next to the existing `js.router.*` keys (`en.json:555-590`) across all 11 shipped locale tables in `agents-plugin-tool/internal/wsi18n/tables/` (per `keys_test.go:356-400`).
   - Rebuild frontend bundles with `node agents-plugin-tool/frontend/build.mjs --install` (router-stack bundle options at `build.mjs:440`); `generated_assets.go` needs no edit.

#### Verification

- **Frontend unit tests (`agents-plugin-tool/frontend/src/router-stack.test.ts`):**
  - Provisional card appears in `#erouter-dock` with localized `"Routing session…"` / `"세션 라우팅 중"` text, updates `#stack-active-cnt`, and opens an otherwise hidden dock.
  - Unrelated SSE revision refresh (`apply()` with new rev) preserves active provisional cards without pruning them.
  - `clearProvisional(id)` removes the card cleanly and hides `#erouter-dock` when no active server cards remain; `reset()`/`dispose()` clears all provisional cards.
- **Outbox resilience & integration (`agents-plugin-tool/internal/wsdashboard/testdata/composer-outbox-resilience.test.cjs`, `agents-plugin-tool/frontend/src/lib/session-controls-pre-router.test.ts`, `agents-plugin-tool/internal/wsdashboard/frontend-composer-send-entry.test.js`):**
  - Router-eligible POST hides ONLY that entry's `.d-outbox-row` while `posting` and calls `setProvisional()` with the captured provisional id.
  - Queued second message stays visible as a normal `.d-outbox-row` until pumped.
  - `routed: true` (Explore route) and `outboxAcked` (Lead route) both clear the provisional slot cleanly.
  - HTTP error, `305s` watchdog timeout (`unknown`), invalid ack, discard, and resend (re-keyed `recoveryID`) all clear the provisional slot and un-hide `.d-outbox-row` with recovery UI intact (card cancel is covered separately below); `30s` non-router sends never create provisional slots or hide `.d-outbox-row`.
  - Card cancel `(7555)`: clicking the provisional card's cancel calls `outboxCancel(entry)`, removes the card immediately, keeps `.d-outbox-row` out of the queue (`m.cancel`), and a later Lead `outboxAcked` issues the server cancel; a racing `routed: true` leaves no orphan card. `router-stack.test.ts` covers the button render (only when `slot.cancel` is present) and the click calling `slot.cancel()`.
  - Fail-open: with `routerStack` null or lacking `setProvisional`, a router-eligible POST keeps its `.d-outbox-row` visible `(7557)`; a `pauseDeliveries()` that pauses other in-flight entries leaves no hidden row or orphan card `(7557)`.
  - Command: `npm run --prefix agents-plugin-tool/frontend verify` (typecheck, `npm test`, `test:node`, contract).
- **Browser & asset/i18n verification:**
  - `agents-plugin-tool/internal/wsdashboard/router_stack_browser_test.go` (`testdata/router-stack.browser.cjs`) and `composer_outbox_browser_test.go`
  - `agents-plugin-tool/internal/wsdashboard/router_stack_asset_test.go` and `asset_source_test.go` (after `node agents-plugin-tool/frontend/build.mjs --install`)
  - `agents-plugin-tool/internal/wsi18n/keys_test.go`

### Result (59c3ff61d1) - 2026-12-25

Landed on `impl/develop/stem-golf-job`, `cdb516b296..59c3ff61d1` (4 commits: ce5d01ae5a spine, 47c855ed79 router-stack, a49802ea4f composer outbox, 59c3ff61d1 review repairs). Compatibility `T0`: client-only, with no wire, HTTP, SSE or store change.

- **Router stack** (`frontend/src/router-stack.ts`): `ProvisionalRouteSlot { id, summary, startedAt, cancel?, dropped? }` plus `setProvisional` / `clearProvisional` on the mounted controller.
  - The client-owned registry renders `article.ecard.ecard--provisional[data-provisional]` newest-first ahead of server cards.
  - Counts and dock: provisional slots count in `#stack-active-cnt` and open `#erouter-dock` and its resize observer. Badge, stats and history stay server-only.
  - Lifetime: slots survive revision and generation refreshes and the 404 `clear()`. `reset()` / `dispose()` drop them and call each slot's `dropped` hook once.
  - Cancel: the single cancel `.eact-btn` (`js.router.routing_cancel`) removes the card, then calls `slot.cancel()`.
- **Composer** (`dashboard-composer-delivery.js`, 29,162 B):
  - `submit()` calls `outboxRouteSet(m)` only for router-eligible sends whose `routerStack` has `setProvisional` (fail-open). It captures `m.provisionalID = m.recoveryID`, adds `d-outbox-row--routing-hidden`, and passes `cancel` -> `outboxCancel(m)` and `dropped` -> un-hide only.
  - The `dropped` un-hide is guarded against a stale attempt.
  - `outboxRouteClear` runs at the top of `settle()` (before the `current()` gate), in `outboxUnrow()`, and from a sweep in `outboxShowRows()` / `showRecoveredDeliveries()`.
  - The outbox container hides when only routing-hidden rows remain.
- **i18n:** `js.router.routing_session` and `js.router.routing_cancel` in all 11 locale tables.
- **Styling:** tonal provisional-card styling in `dashboard-router.css`. It reuses the existing `.spin`, so the existing reduced-motion rule covers it.
- **Test wiring:** `testdata/composer-outbox-resilience.test.cjs` and `testdata/steer-outbox.test.cjs` are now gated, through `frontend_outbox_node_suites_test.go` (browser tag) and the `test-node-suites.mjs` manifest.

Verification:
- `npm run --prefix agents-plugin-tool/frontend verify` at 59c3ff61d1:
  - typecheck ok.
  - `npm test`: 5348 tests, 1 fail: the known `remote-chat/ui-shell.test.ts` flake. That file is untouched and passes 9/9 in isolation.
  - `test:node`: 2574 tests, 0 fail, 3 skipped. It now includes the 67 outbox-suite tests.
  - contract ok.
- `go test ./internal/wsi18n` ok.
- `go test -tags browser -run '^(TestRouterStackBrowser|TestComposerOutbox.*|TestSteerOutboxClient|TestRouterStackModule|TestRouterStackMentionScript|TestDashboardAssetSource.*)$' ./internal/wsdashboard` (local lock lane): 25 PASS, 0 fail or skip.
- Review was full (four `:large` lenses, two rounds).
  - Round 1 fixed two Important findings:
    - `reset()` while a send was in flight left a hidden row with no card. Fixed with the `dropped` un-hide hook.
    - The outbox resilience suites were not wired into any gate.
  - Round 2 was clean.

Deferred Minors:
- No end-to-end browser assertion that the hide class hides the row through a real mounted stack, because `composer_outbox_browser_test` has no router-eligible send harness.
- `outboxRowsRefresh()` scans every child row; it is bounded by the user's unanswered sends.

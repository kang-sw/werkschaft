---
title: "프론트엔드 문서별 DOM 상주 원장, 스칼라 재하이드레이션 및 양방향 회수"
parent: 261213-epic-frontend-structural-perf-and-authoring-contract
blocked-by:
  - 261213-feat-frontend-single-scheduler-and-static-contract-gate
related:
  261213-feat-frontend-single-scheduler-and-static-contract-gate: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4b7110bfe601f712
sage-review-completeness-reviewed: 4b7110bfe601f712
completed: 2026-12-13
---

# Frontend Per-Document DOM Residency Ledger, Scalar Rehydration, and Bidirectional Rolling Eviction

## Background

Comparing the fresh headless Playwright census of `/s/eaterybotanicalsnifffreeness` against the long-lived session trace `Trace-20261213T105627.json.gz` exposed a **~9–10x long-lived DOM accumulation gap**:
- Fresh session load holds **18,776 connected nodes** (16,491 after scroll) + **3,207–4,763 detached `virtualStore` nodes** across 5–6 frames (~22k nodes total).
- A long-lived interactive tab accumulated **188,687 total renderer DOM nodes** and **1,330.86 ms `Layerize`**, amplifying every layout and paint operation.

Repository archaeology identified five structural residency holes causing unbounded long-lived growth even though virtualization code is active:
1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js:115-194`: collapsing a topic retains its full detached DOM children in `virtualStore`; reclamation computes `eligible.length - 20` rather than bounding total retained nodes or records, and wide exemptions (docked, overview, maximized, terminal, edit, selection, open asks) protect entire massive topics.
2. `agents-plugin-tool/internal/wswhiteboard/assets/stream.js:1-3,269-307`: history admission throttles entry rate and returns speculative unused rows to DOM-bearing gap payloads. The opening comment says admitted rows are never evicted, but owner-loaded rows do refold after topic exit via collapse/refold in agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js#L474-L543; refolding moves rows into template payloads rather than releasing their DOM.
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js:306-327,392-422`: the 150-entry conversation cap only evicts when `pin` is truthy (following the bottom); scrolling up disables these merge-time eviction calls (agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js#L392-L422).
4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js:76-93,136-165`: soft frame cap of 12 exempts visible, docked, maximized, selected, active, and pinned frames without participating in an aggregate document budget.
5. Moving nodes into `<template>` or `DocumentFragment` caches hides them from layout without freeing Chromium renderer node counts.

## Decisions

- **Bidirectional off-screen DOM eviction (`(3743)=a`):** Apply bidirectional rolling DOM eviction to both whiteboard history streams and conversation timelines (including unpinned/scrolled-up reading states) farthest from the reading anchor, preserving reading anchors and gap/cursor recovery; rely on application search for full-history lookup rather than retaining all historical DOM for browser `Ctrl+F`. Rejected: retaining all historical DOM unconditionally.
- **Protected-residency exhaustion policy (`(3744)=a`):** Never silently evict active editing, IME composition, text selection, unsaved drafts, live ask controls, or open interactive surfaces; when protected residency fills the document ceiling, pause auto-expanding new optional content and present an explicit manual load affordance. Rejected: silently auto-collapsing user-docked panels to enforce caps.
- **Scalar collapsed-topic state (`(3740)=a`, `ai-docs/manuals/frontend-authoring.md`):** Replace detached DOM subtree hoarding in `virtualStore` with lightweight scalar rehydration metadata and bounded data caches; count any short-lived transition cache explicitly in the residency ledger.
- **Runtime ceilings vs test budgets (3748, technical):** This ticket owns the runtime residency ceilings as named constants in the ledger module, with initial values measured on this ticket's deterministic fixture and recorded in the Result; `261213-feat-frontend-composite-accumulation-budget-gate` owns the frozen test-side budget constants calibrated on the composite fixture and records any runtime-ceiling retune in its own Result. Rejected: deriving runtime ceilings from the composite gate before it exists (inverts landing order).
- **Palette search under scalar retention (3750, announced):** Keep `0dc084dc5d` ("Suspend eviction for explicit palette sessions rather than building a parallel search index"): an explicit palette session holds a `palette` protection lease counted in the ledger and released on palette close/pick; protected-residency exhaustion (`(3744)=a`) applies while it is held. A palette demand-hydration or pick counts as an explicit manual load (always allowed), not as optional auto-expansion (paused), so `0dc084dc5d`'s search coverage does not regress at the ceiling. No parallel search index is introduced.
- **Composite gate sequencing (3747, announced):** The composite browser budget gate lands later in `261213-feat-frontend-composite-accumulation-budget-gate`; per `frontend-authoring.md` section 8 this ticket's Result records it as deferred pending that child.
- **Diagnostic snapshot (3756, technical):** Expose the ledger counters and active leases as a read-only per-document diagnostic snapshot reachable from Playwright page evaluation (no HTTP surface, T0); `261213-feat-frontend-composite-accumulation-budget-gate` consumes it.
- **Whiteboard history rehydration source (3764, technical):** `wswhiteboard/assets/stream.js` performs no fetch; history rows arrive as server-rendered HTML inside `<template data-history-gap>`. An evicted history row is therefore kept as its serialized HTML string in a byte-counted cache. That cache counts toward the ledger's cached-data bytes, not detached DOM, and the row is rehydrated by stable row key/cursor. If implementation confirms an existing T0 route that returns rows by cursor, cache entries may be dropped and refetched. Otherwise string-cached rows are never dropped, so no row becomes unrecoverable: the bounded quantity is mounted DOM, and string bytes are reported in the ledger. Rejected: keeping rows as detached DOM/templates (renderer nodes) and adding a new history route (breaks T0).
- **Invisible restoration (3776, technical):** Evicted topic bodies, history rows, and conversation entries are restored synchronously from the byte-counted cache (HTML string or data) ahead of the viewport, before they can scroll into view. A network reload through existing T0 routes is only a fallback, once the cache has dropped the item, and keeps today's behavior for such cold content. Eviction placeholders are unstyled spacers that preserve the row's estimated height and carry its key/cursor. They are distinct from the user-facing `.history-gap` control (label, time range, load buttons), which keeps its current role. Rejected: network-first rehydration of recently evicted content, and reusing `.history-gap` as the eviction placeholder; both add visible loading states or controls to normal views.
- **Two lease kinds (3763, technical):** This ticket's leases are *protection leases* (residency: keep DOM mounted). `261213-feat-frontend-visibility-lifecycle-and-companion-decoupling` adds *activity leases* (lifecycle: allow recurring work). Evicting a row or topic disposes its owner, which releases every activity lease held by producers inside it. Both registries install at the shared fragment location from 3760; whichever of the two tickets lands second reconciles the installation point and shared owner identifiers (`open-ask`, `docked`, `terminal`).
- **Eviction scope is whole off-screen items (`(3749)=c`):** This track releases DOM and memory only for items that have completely left the viewport. Progressive bounding or internal chunking of a single giant row/body is out of scope. Deferred with it: (a) a first-chunk mount with an explicit expand affordance, and (b) invisible intra-row block windowing. Residual risk accepted for this track: one huge row can still exceed the ceiling.
- **Ledger delivery (3753, technical):** Deliver the per-document residency ledger as a classic script fragment installed with the per-document scheduler, plus a typed TypeScript bridge under `frontend/src/lib/`. Chosen over a TypeScript-only generated module: its consumers (`dashboard-board-virtual.js`, `dashboard-conversation.js`, `wswhiteboard/assets/stream.js`, `dashboard-frame-cap.js`) are classic scripts that need it synchronously, while generated modules load asynchronously via `import("/s/<name>.mjs")` and are optional under no-Node delivery (`frontend-authoring.md` section 2). Pure policy logic used only by TypeScript callers may live in TypeScript. Same rule as 3751 in `261213-feat-frontend-visibility-lifecycle-and-companion-decoupling`.
- **No visible UX change (owner framing, epic):** Eviction and rehydration are invisible in normal views. Reading anchors, scroll position, and estimated heights are preserved, and nothing new appears on screen. Runtime ceilings are sized so the `(3744)=a` pause and manual-load affordance act only as a rare safety guard when protected residency truly exhausts the ceiling, never as normal-view behavior.
- **Compatibility tier: T0 (transparent).** Browser-local DOM/virtualization management using existing topic/history/conversation endpoints and DOM contracts; no HTTP schema, wire format, or persisted store changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Binding manuals: `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/release-compatibility.md`.
- Prerequisite `261213-feat-frontend-single-scheduler-and-static-contract-gate`: all DOM reconciliation, measurement, and eviction work must run through the enforced `wsReadPhase`/`wsWritePhase` scheduler and pass the static source contract gate (pending 261213-feat-frontend-single-scheduler-and-static-contract-gate).
- Preserve user drafts, active IME composition, text selection, open ask controls, focus, and scroll reading anchors across eviction and rehydration.
- Draft text or a single open ask inside a large topic must protect that active interaction island without forcing unrelated historical entries of the same topic to stay permanently mounted.
- Routine `go test` and Playwright runs execute on `w5090` via `ws/exec.locked(profile: "w5090", ...)`.
- Out of scope (`(3749)=c`): progressive bounding, internal chunking, or intra-row windowing of a single giant row/body. Eviction operates on whole rows/entries/topics that have fully left the viewport.

## Prior Decisions

- 029a5fa679 (2026-12-13, commit): "Owner (3740)=a directed unifying the frontend authoring manual and binding all frontend paths so future workers and tickets automatically inherit one authoritative contract." — bearing: supports
- 439067f64d (2026-12-13, commit): "Use a separate 20-record inactive/evictable allowance while retaining newly inserted, wanted, mounted, in-window, hydrating, and legitimately protected bodies" — bearing: superseded in part. `frontend-authoring.md` section 4 (029a5fa679, owner-backed) replaces the 20-record detached inactive-body allowance with 0 settled detached DOM. These parts still apply under the scalar data cache: protected topics must not starve the evictable allowance; wanted, hydrating, and explicitly requested cold topics stay retained; and the unavailable-revision memo keeps preventing reconciliation fetch storms.
- a32cb09ea2 (2026-12-11, commit): "Keep landing-region protection bounded to destination plus landing-visible cards" — bearing: constrains
- d346cc1801 (2026-12-11, commit): "Preserve opt-in compatibility: retain legacy board hash until JSON activation, recover rejected deltas with an unversioned snapshot reconnect, and downgrade upon legacy board events." — bearing: constrains
- 19bbaa86e8 (2026-12-11, commit): "Separated canonical projection state from per-topic applied DOM projections with O(delta) refcount tracking" — bearing: supports
- 0dc084dc5d (2026-12-10, commit): "Suspend eviction for explicit palette sessions rather than building a parallel search index." — bearing: constrains (reconciled by 3750)
- 347bd584a4 (2026-12-07, commit): "Rename the ticket proposed release(root) hook to releasePending(root), per orchestrator, because release already means releaseRow and cards-sheet relies on it." — bearing: constrains
- 261202-feat-ws-dashboard-loaf-swap-stream-perf (2026-12-03, commit): "zero sibling div.wb-topic-placeholder or non-section.topic direct children under #r-board" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names dashboard-board-virtual.js, dashboard-conversation.js, dashboard-frame-cap.js under agents-plugin-tool/internal/wsdashboard/assets/ and agents-plugin-tool/internal/wswhiteboard/assets/stream.js |
| scope.surface | cross-module | Board virtualization, shared whiteboard history, conversation and iframe lifecycle share one document budget |
| scope.new_public_symbol | unknown | Diagnostic inspection and ledger API are required but no exported name or visibility is specified |
| scope.new_type_contract | yes | Phase 1 specifies scalar rehydration records with key, revision, height, cursor, disclosureState and draftState; frontend-authoring.md requires new independent logic in strict TypeScript |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize.test.cjs; agents-plugin-tool/internal/wsdashboard/testdata/frame-cap.test.cjs; agents-plugin-tool/internal/wswhiteboard/stream_script_test.go; additional ledger tests are required |
| complexity.reuse_points | confirmed | WsBoardVirtual hydration/stub hooks, BoardScroll anchor transactions, wbHistory capture/restore, existing frameCap lifecycle |
| complexity.side_effect_risk | high | Eviction replaces live and retained DOM across interaction, navigation and iframe lifecycles |
| risk.correctness | high | Scalar rehydration and bidirectional eviction must preserve drafts, IME, selection, asks and reading anchors despite stale async completions |
| risk.fit | moderate | Shared budget and lease APIs are unspecified and must align with the pending scheduler and sibling composite budget gate |
| risk.test | high | Current stream_script_test.go asserts no late-height eviction and retains DOM gap payloads; static and composite gates have not landed |
| risk.security_or_contract | moderate | T0 requires preserving existing HTTP/persisted contracts and protected user input while replacing DOM retention; frontend-authoring.md and release-compatibility.md bind these paths |

## Phases

### Phase 1: Per-Document Residency Ledger, Scalar Rehydration, and Bidirectional Rolling Eviction

1. **Per-document residency ledger and reasoned protection leases:**
   - Introduce a per-document residency ledger aggregating board topics, whiteboard history rows, conversation entries, measurement probes, and embedded `doc-frame` iframes (`dashboard-frame-cap.js`).
   - Track four explicit counters: connected DOM nodes, retained detached/template nodes, cached data bytes, and protected-lease residency (observable via diagnostic inspection for tests).
   - Replace ad-hoc exemption booleans with explicit reasoned protection leases (`focus-ime`, `selection`, `open-ask`, `terminal`, `docked`, `nav-transaction`) released deterministically on their corresponding lifecycle events.
   - When protected leases consume the residency ceiling, stop auto-expanding additional optional topics/history and expose a clear manual load/expand affordance without destroying active edits, IME, selection, asks, or user-docked panels (`(3744)=a`).

2. **Scalar topic rehydration (eliminate detached DOM hoarding in `dashboard-board-virtual.js`):**
   - Replace detached DOM tree retention in `virtualStore` with scalar state records (`key`, `revision`, `height`, `cursor`, `disclosureState`, `draftState`) plus a bounded, byte-counted data cache restored synchronously ahead of the viewport (existing topic/history routes only as fallback after the cache drops an item, 3776) so settled collapsed topics retain **0** detached historical body DOM.
   - Reject stale async rehydration completions using session generation and revision guards.
   - Allow at most a small, node-counted transition cache during active animations/swaps that drains to 0 on settle (counting any `<template>` or `DocumentFragment` contents honestly).
   - Keep active interaction islands (drafts, open asks, focus/IME, selection) alive while dehydrating unrelated historical rows in the same topic.

3. **Bidirectional rolling eviction for whiteboard history (`wswhiteboard/assets/stream.js`) and conversation (`dashboard-conversation.js`):**
   - Add bidirectional rolling window eviction to `wswhiteboard/assets/stream.js`: evict admitted off-screen rows farthest from the reading anchor in either scroll direction into unstyled height-preserving spacer placeholders carrying key/cursor, separate from the visible `.history-gap` control (no DOM-bearing gap payloads; rows kept as byte-counted HTML strings per 3764, restored ahead of the viewport per 3776), preserving estimated height and scroll anchor stability, and rehydrating smoothly by stable row key/cursor when scrolled back (`(3743)=a`).
   - Extend `dashboard-conversation.js` eviction beyond `pin === true`: maintain a bounded rolling window around the active reading anchor even when scrolled up/unpinned, evicting farthest entries on either edge with cursor/height preservation so scrolling back rehydrates cleanly without jumping the user's reading position (`(3743)=a`).
   - Integrate `dashboard-frame-cap.js` protected frames into the shared residency ledger so embedded `about:srcdoc` frames respect the aggregate document ceiling.

4. **Verification:**
   - Add deterministic JS/unit tests covering residency ledger accounting, protection lease acquisition/release, ceiling exhaustion manual-load behavior (`(3744)=a`), scalar collapsed-topic rehydration with stale-revision rejection, and bidirectional rolling eviction for both whiteboard history and unpinned conversation (`(3743)=a`).
   - Verify static contract gate (pending 261213-feat-frontend-single-scheduler-and-static-contract-gate) + existing dashboard/whiteboard JS & Go test suites pass on `w5090`.
   - Record the composite long-lived browser budget gate as deferred pending `261213-feat-frontend-composite-accumulation-budget-gate` (3747).
   - Verify reading anchor stability, IME/draft/selection/ask survival, and DOM node plateau across repeated back-and-forth history/chat scrolling.

### Result (1e7e745fa2) - 2026-12-13

Landed (`796bcf8055..1e7e745fa2`):
- `4dc63abc4e` per-document residency ledger spine: `wswhiteboard/assets/residency-ledger.js`, installed after `layout-phase.js` in the standalone whiteboard, dashboard, and companion bundles, plus the typed bridge `frontend/src/lib/residency-ledger.ts`. It provides four counters (connected, detached/template, cached bytes, protected residency), reasoned protection leases, byte caches, `onExhaustionChange`, `disposeOwner`/`onDisposeOwner` (shared owner ids `open-ask`, `docked`, `terminal` for the visibility-lifecycle sibling), and the read-only `wsResidencyLedger.snapshot()` diagnostic (3756, T0).
- `c35767713a` board scalar rehydration (`dashboard-board-virtual.js`, `dashboard-board-stub.js`, `dashboard-wbupdate-state.js`, `dashboard-tracker-palette.js`): `virtualStore` holds scalar records (key, revision, generation, height, cursor, disclosureState, draftState, ids). Bodies are held in a droppable HTML-string byte cache; a dropped body falls back to stub demand-load. Generation and revision guards reject stale installs. A node-counted transition cache drains on settle. Interaction islands (asks, active edit, selection) stay mounted while the rest of the topic dehydrates. The palette holds a `palette` lease (3750), and a manual `Load topic` affordance appears only under protected exhaustion ((3744)=a).
- `21a71e62cc` whiteboard history bidirectional rolling eviction (`stream.js`, `stream-navigation.js`, `stream-hydrate.js`, `stream-panels.js`, `stream-range.js`). Whole off-screen rows are evicted farthest-first into unstyled measured spacers (not `.history-gap`). Row HTML goes into a non-droppable byte cache (no T0 by-cursor row route exists; 3764). Rows are restored ahead of the viewport with anchor compensation (3776). Scalar swap membership is preserved. New APIs: `wbHistory.evictOffscreen(root,{offscreenTopic,force})` and `wbHistory.forgetTopic(key,{force})`.
- `f812f30e0b` conversation rolling window (`dashboard-conversation.js`, `dashboard-conv-navigation.js`). Bounded at 150 entries around the reading anchor when pinned or unpinned. The spacer cache is droppable: cold entries recover through the existing `/history?before=` route (T0). Automatic near-top loading pauses under exhaustion; the explicit load stays available.
- `eb5107c559` `dashboard-frame-cap.js`/`dashboard-frames.js` report mounted doc-frames and reasoned frame leases to the ledger. The ceiling comes from `limits().frames`. Optional auto-mount pauses under protected exhaustion; manual mount is always allowed. Board surface counts exclude history rows already counted on the whiteboard surface (no double count). `TestBoardScalarResidencyContracts` (browser tag) runs `board-scalar-residency.test.cjs`.
- `767c388b2d`, `1e7e745fa2` review repairs (lite + performance review; all 7 Critical/Important findings fixed):
  - Droppable caches are budgeted against `cacheBytes` minus never-dropped bytes, with a reserve of at least 25%.
  - Forced `forgetTopic` runs when a collapsed body is evicted.
  - The stub transition drains on the next write phase.
  - Board counts are memoized per reconcile epoch.
  - History protection events are scoped per host.
  - The conversation observer watches row membership only, with self-writes discarded.
  - The ledger keeps incremental per-owner protected totals.

Runtime ceilings (3748, named constants in `residency-ledger.js`): connectedNodes=24000, detachedNodes=0 (settled), transitionNodes=2000, cacheBytes=8 MiB (droppable reserve at least 25%), frames=12, whiteboardRows=80 per history host, convoEntries=150. On the deterministic conversation traversal fixture, repeated up/down scrolling plateaued at 150 mounted entries plus 30 spacers. The fixture held a stable 780 connected nodes and 0 retained detached nodes. The composite gate ticket owns test-side budgets and any retune.

Verification, run locally on the Home Mac (the `w5090` profile is not registered here; fast-verification-first owner policy (3807)=a), at `1e7e745fa2`:
- `node agents-plugin-tool/frontend/build.mjs --install`: 72 bundles built.
- `npm run --prefix agents-plugin-tool/frontend verify`: 3792 tests, 3789 pass, 0 fail, 3 skipped; the static source contract passes.
- `node --test` on frame-cap, board-scalar-residency, board-virtualize, board-stub, conversation-residency and entries-floor: 126/126 pass.
- `go test ./internal/frontendcontract/...`: ok.
- `go test -short -run 'History|Stream|Residency|FrameCap|Conversation|Convo' ./internal/wswhiteboard/ ./internal/wsdashboard/`: ok.
- Warnings: 0.

Not covered:
- Pre-existing failures in untouched code: `wbupdate-virtualstore-perf.test.cjs` "JSON retries..." (`vpBindSec` in untouched `dashboard-board-json.js`) and `board-snap-deck-0512.test.cjs` (4 tests, also failing before the repairs).
- The unfiltered `go test -short ./internal/wswhiteboard/` timed out in the unrelated `TestFolderCacheRevisionRootStampedChangesAtSameSeq` after 637 passes and no failures.
- Deferred: the composite long-lived browser budget gate is deferred to `261213-feat-frontend-composite-accumulation-budget-gate` (3747). Browser/Playwright sweeps and live visual acceptance were not run, per (3807)=a.

Open Minor review items (not fixed):
- No retry memo for cold conversation spacer fetches.
- Nested-owner double count in the protected-stats snapshot walk.
- Conversation spacer elements grow by one per evicted entry for the tab's lifetime.
- Frame-cap re-syncs leases on every reclaim.
- Board `selectionchange` marks every exempt topic dirty.
- `virtualCollapse` walks the topic twice.

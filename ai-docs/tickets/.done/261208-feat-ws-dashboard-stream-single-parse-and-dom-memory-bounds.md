---
title: "대시보드 스트림 단일 파싱(onRailRows·이중 파싱 제거) 및 DOM·네이티브 메모리 상한화"
related:
  261123-bug-ws-dashboard-renderer-native-memory-growth: "prior renderer memory work (Phases 1 & 3 fixed srcdoc external-fetch document leaks; Phases 2 & 4 hold daemon CPU attribution per its Decision (1423)); distinct scope, this ticket does not edit it"
  261208-feat-ws-dashboard-file-card-scroll-preservation: "shared dashboard-frames.js surface (doc-frame unmountFrame/mountFrame eviction and remount scroll preservation); coordinate Phase 3 doc-frame cap with its Phase 3"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 3fff261484d0ece7
sage-review-completeness-reviewed: 3fff261484d0ece7
completed: 2026-12-11
---

# Dashboard Stream Single Parse and DOM/Native Memory Bounds

## Background

A renderer trace (`Trace-20261208T133345.json.gz`, 7.9 s idle window; captured
by the owner from the live dashboard during the 2026-12-08 discussion session
and not stored in the repository) shows the
dashboard renderer process (`pid=60464`) at **3.43 GB native RSS** while the V8
JS heap stayed near 62 MB (11 MB after GC). The native growth is Blink DOM /
PartitionAlloc churn, not JS objects:

- In 7.9 s of idle, `ws.onmessage` plus the paired `requestAnimationFrame`
  `flushRegionApplies` performed **318 `set innerHTML` writes (79.13 ms self
  time)** and **96 `ParseHTML` events**.
- Live DOM nodes swung by about **±91,103 detached nodes** (`109,581 <->
  200,684`) across 14 documents, fragmenting PartitionAlloc native memory.

Three root causes are visible in source (`agents-plugin-tool/internal/wsdashboard/`):

1. **`onRailRows` full-rail parse (+6,356 nodes, 48 hits).** In
   `assets/dashboard-stream.js` (search `needCompanionRail`, ~L1139-1143),
   `needCompanionRail` is true whenever `WsCompanion.hasRailObserver()`
   (`assets/dashboard-companion-stage.js` `mountedRailObserver`, ~L796, L950)
   reports a mounted observer. With `shell` and `railAttention` present and no reusable `ev.html.parsed`, that disables `fastRailRows` and runs
   `frag(WsRail.rowInputHTML(ev.html))` on changed `rail-rows` inputs (the server has a one-second minimum render interval, not a periodic delta guarantee; `agents-plugin-tool/internal/wsdashboard/rail.go#L293-L310`)
   (server side: `rail.go` ~L293-329). On the next rAF,
   `WsRail.mergeRows` (`assets/rail.js`, `rowNode(old.html ...)` /
   `rowNode(value.html ...)`, ~L1306-1310) re-parses `old.html` and
   `value.html` for changed rows already present in both baselines (23 trace hits; `agents-plugin-tool/internal/wsdashboard/assets/rail.js#L1282-L1316`).
2. **`ws.onmessage` <-> rAF double parse** on `tree` (+3,089 / +3,088, 25+12
   hits), `entries` (+2,366 / +2,366, 9+8 hits), and `panels`; the trace also reports `convlive` parsing (18 hits), but `onRegion` passes `convlive` through without an `*InputFull` parse (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-stream.js#L1033-L1065`), and identical `convlive` hashes are already filtered twice (`sse.go` `sendRegions` ~L1175, `assets/dashboard-board.js` `apply()` ~L72 `data-h` check), so those 18 parses are real streaming ticks that changed the hash. `onRegion` (`assets/dashboard-stream.js` ~L1044-1064) parses full
   HTML into `treeInputFull` / `entryInputFull` / `panelInputFull` /
   `boardInputFull`, re-serializes `outerHTML` strings, and the rAF `apply()`
   (`assets/dashboard-board.js` ~L166-248) re-parses the whole region via
   `innerHTML` / `frag()` whenever `shell`, `order`, or `parents` changed or
   `previous` is null. Server side amplifies this:
   - On reconnect (`sse.go` `sendRegions`, ~L582-601 and L1175),
     `!row.state.initialized` forces a full `event: "region"` even when
     `held[name] == region.Hash`.
   - `keyedRowState.event` (`keyed_rows.go` ~L45-62) falls back to full HTML on
     tree/entries row add/remove/reorder (rail permits order changes when its shell matches; `agents-plugin-tool/internal/wsdashboard/keyed_rows.go#L45-L68`), and `entries` treats the `.thead` counters as
     part of the `shell` (`entry_rows.go` `splitEntryRows`, ~L10-14:
     "shell changes or a different window/order use full regions").
3. **Unbounded baseline DOM retention (~109k baseline nodes).**
   - `virtualStore` (`assets/dashboard-board-virtual.js` L11, ~L106-130,
     ~L183-214; also written by `assets/dashboard-board-stub.js` ~L213-218)
     keeps raw collapsed topic subtrees and cloned stashes in an unbounded
     `Map` with no capacity eviction; hydration, explicit drops, reconciliation pruning, and session reset do delete records (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js#L217-L233`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js#L323-L332`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js#L400`).
   - `doc-frame` iframes (~177 KB inlined `srcdoc` each) stay mounted with no
     concurrent cap. Board topics use a FAR band already set to 300%
     (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.js#L316` on
     `develop`, `FAR = "300% 0px"`); the "eight" in the `dashboard-frames.js` band
     comment (~L178-181) is stale. Conversation frames own a separate band
     whose FAR observer uses `rootMargin: (8 * h) + "px 0px"`, i.e. ~800% of
     the scroller height
     (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation-frames.js#L84-L91`,
     introduced by `d20a25d57`).
   - `#r-rail` eagerly embeds hidden `.rended` archived/ended group popup sources and inert per-row `.shp-source` hover templates; the trace reports ~6,356 nodes (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L609-L616`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L629-L634`).
   - `#r-entries` (`assets/dashboard-conversation.js` ~L418-440, L491, L513)
     enforces `ENTRY_CAP = 150` only while the conversation is pinned to the
     bottom (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js#L491-L513`); `pinned()` delegates to `ConvoScroll.following()` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-convo-scroll.js#L588`).

Track 1 (hotfix `406917cac7`) already landed on `develop`. This ticket is the
Track 2 structural fix.

## Decisions

- **(2913) = a — Two-track frontend performance split.** Track 1 is the
  already-landed hotfix `406917cac7` on `develop`; this ticket is Track 2, the
  structural fix. Rejected: folding the structural work into the hotfix.
- **(2915) = ok — Standalone Track A ticket, Compatibility Tier T0.** This
  work lives in this new ticket, separate from
  `261123-bug-ws-dashboard-renderer-native-memory-growth` (which finished
  Phases 1 & 3 for `srcdoc` external-fetch leaks and holds Phases 2 & 4 for
  daemon CPU attribution per its Decision (1423)). Compatibility is **T0
  (transparent)**: server stream extensions use the existing opt-in
  query/feature gating and additive JSON fields, so older clients and older
  servers interoperate unchanged. Rejected: reopening or extending
  `261123-bug-ws-dashboard-renderer-native-memory-growth`.
- **(2916) = ok — Phase 1 (P0, JS only).**
  - Eliminate the `onRailRows` full-rail parse: feed structured row metadata
    directly to `WsCompanion.observeRail`
    (`assets/dashboard-companion-stage-signals.js` ~L84-137, L658-665) and to
    `railAttention`, without `frag(WsRail.rowInputHTML(...))`.
  - Cache parsed row nodes so `WsRail.mergeRows` does not re-parse
    `old.html` / `value.html`.
  - Eliminate the `ws.onmessage` <-> rAF double parse across `tree`,
    `entries`, `panels`, `board`, and `convlive`: coalesce raw `{hash, html}`
    payloads in `pendingRegions` and parse at most once in rAF `apply()` (or
    reuse the parsed nodes directly without `*InputHTML` re-serialization).
  - Review clarification (2026-12-08), technical: the canonical keyed
    inputs (`boardInput`, `treeInput`, `entryInput`, `panelInput`) are not
    dropped, because `onBoardTopics` / `onTreeRows` / `onEntryRows` /
    `onPanelRows` patch them before the next rAF
    (`assets/dashboard-stream.js` ~L1045-1129). Each is built lazily, exactly
    once per full region, by whichever runs first - an arriving `*-rows` /
    `board-topics` delta or the rAF `apply()` - and is kept as the
    connection's keyed baseline (the same object Phase 2's `rowresume`
    retains). Lazy once-only over eager parse in `onRegion` - eager parse is
    the double parse being removed; over dropping the baseline - deltas
    would then have nothing to patch and would force a reconnect.
  - Review clarification (2026-12-08), technical: `convlive` is out of this
    decision's double-parse scope. `onRegion` already passes it through
    unparsed and identical hashes are already filtered twice (`sse.go`
    `sendRegions` ~L1175 and `apply()` ~L72 `data-h`), so the trace's 18
    `convlive` parses are genuine streaming ticks.
- **(2917) = ok — Phase 2 (P1, Go + JS, T0).**
  - On reconnect with `held[name] == region.Hash` (`sse.go` ~L1175),
    initialize `row.state.previous = row.next` without pushing a full
    `event: "region"`, and stop resetting client row caches unnecessarily on
    reconnect (`assets/dashboard-stream.js` ~L887).
  - Lead clarification (2026-12-08), technical: the skip is gated by a new
    additive capability query parameter `rowresume=<comma-separated region
    names>` that the client sends only on a reconnect of a live page whose
    retained canonical keyed input for each listed region matches the hash it
    advertises in `h`. `rowresume` over a boolean `rowresume=1` /
    `reconnect_hashes=1` - per-region listing lets the client claim only the
    baselines it actually retains, and the name follows the existing
    lowercase stream flags (`railrows`, `treerows`, `entryrows`,
    `panelrows`, `topics`). Rejected: changing the meaning of `h` or of the
    existing `*rows=1` flags, which would break the `af2b5b889` invariant
    for clients that send them today.
  - Extend `keyedRowState` (`keyed_rows.go`) to emit incremental
    add/remove/reorder deltas for `tree` and `entries`, following the existing
    `board-topics` / `rail-rows` pattern.
  - Decouple the `.thead` counters from the `entries` `shell`
    (`entry_rows.go`).
  - Hash-gated `convlive` skip: review clarification (2026-12-08),
    technical - the skip already exists on both ends (see the (2916) note),
    so this part of (2917) is satisfied by current code and is not Phase 2
    work; an append-only `convlive` wire delta for
    streaming ticks is out of scope for this ticket.
  - Review clarification (2026-12-08), technical: new steady-state delta
    shapes (tree/entries add/remove/reorder deltas and the split `.thead`
    counter field) are gated by a second additive capability `rowdelta=2`,
    which the new client sends on cold connects and reconnects alike;
    `rowresume` stays reconnect-only and governs only the initial-baseline
    skip. Two flags over folding the shapes into `rowresume` - a cold
    connect must get the new deltas too, and an opted-in legacy client
    (`*rows=1` only) must never see a shape it cannot apply. Compatibility
    matrix:
    - Legacy client (`*rows=1`, no `rowdelta`, no `rowresume`): full
      initial region and today's event shapes for every later update.
    - New client, cold (`*rows=1&rowdelta=2`): full initial region
      (`af2b5b889` preserved), then `rowdelta=2` deltas.
    - New client, reconnect (`*rows=1&rowdelta=2&rowresume=<regions>`):
      matching listed baselines skipped, then `rowdelta=2` deltas.
    - Old server: ignores both parameters; the new client accepts full
      regions and legacy shapes.
  - Review clarification (2026-12-08), technical: a resumed reconnect must
    still settle the framed page's companion stream, which today waits for
    a `panels` region (`companionStream(false)` in `connect()`,
    `companionSettled`, `assets/dashboard-stream.js` ~L874, L1167-1171 on
    `develop`). The server emits one additive `event: "resumed"` with
    `{regions: [...]}` naming the regions it skipped, after the initial send
    pass and only when `rowresume` was sent; the client treats each listed
    region as settled, so `panels` calls `companionSettled`. Explicit
    `resumed` event over excluding `panels` from `rowresume` - panels carry
    inlined `srcdoc` panel documents, the large payload the reconnect skip
    exists to avoid, and the event gives one testable proof that the server
    honored the resume. An old server never sends it, and then sends full
    `panels`, which settles the companion as today.
- **(2918) = ok — Phase 3 (P1, JS only).**
  - Bounded LRU cap of **20 topics** with eviction on `virtualStore`; an
    evicted topic re-hydrates on demand through the existing
    `/s/<rid>/board/topics` route (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-stub.js#L138-L147`; `/topic` serves topic history, `agents-plugin-tool/internal/wsdashboard/page_routes.go#L375-L382`).
  - FAR band at **300%**: the board topic band already is 300%
    (`dashboard.js` `FAR`), so the real change is the conversation-frame FAR
    band (`dashboard-conversation-frames.js`, `8 * h` -> `3 * h`); also
    correct the stale "eight" comment in `dashboard-frames.js`. Add a
    concurrent mounted `doc-frame` cap of **12** with soft-cap priority
    semantics (see Phase 3), always preserving protected frames and scroll
    position.
  - Lead clarification (2026-12-08), technical: the 12-frame cap is a soft
    cap - non-protected frames are evicted least-recently-visible first,
    protected frames (viewport-visible, focused/editing, pinned, plus
    active / docked / overview / max) are never evicted even when they alone
    exceed 12, and the cap reclaims as frames leave the protected set. Soft
    cap over a hard cap - a hard cap would unmount visible or in-use frames
    (flicker, lost input). An evicted `virtualStore` topic keeps only scalar
    view state and re-hydrates through `/board/topics` (Phase 3 lists the
    retained, evicted, and reconstructed parts).
  - Review clarification (2026-12-08), technical: retained scalar state of
    an evicted topic lives in a separate side map (`virtualEvictedMeta`), and
    the key is deleted from `virtualStore`, so the `!virtualStore.has(k)`
    stub routing in `virtualHydrate` (`dashboard-board-virtual.js` ~L226)
    still reaches `boardStubWant`. Side map over a scalar-only record in
    `virtualStore` - the latter would make `virtualHydrate` take the record
    path with no DOM and never re-fetch.
  - Review clarification (2026-12-08), technical: the frame-cap bookkeeping
    (LRU order, protected set, post-unprotect reclamation) lives in a new
    focused asset `dashboard-frame-cap.js`, called through thin hooks from
    `mountFrame` / `unmountFrame`; `dashboard-frames.js` is already above
    the 40,960-byte asset size guard (45,256 B on `develop`). New fragment
    over growing `dashboard-frames.js`.
  - Lazy-materialize the `#r-rail` `.rended` / `.shp-source` hover templates.
  - Enforce the bounded `#r-entries` window (**150**) even when unpinned, with
    `ConvoScroll` scroll-anchor preservation and paging older entries back on
    demand when the user scrolls up. Superseded for the unpinned case by
    (2931): no unpinned eviction and no paging.
- **(2931) = a — Unpinned `#r-entries` soft cap, immediate reclaim on
  re-pin.** While the user is scrolled up (unpinned) reading history, the
  `ENTRY_CAP = 150` window is relaxed: no entry is evicted, the scroll
  anchor is preserved, and no backend paging is added. When the view
  returns to the bottom (the pinned / `ConvoScroll.following()` transition),
  `#r-entries` is reclaimed to <= 150 immediately and stays <= 150 while
  pinned. Rejected: a hard unpinned cap with on-demand paging of older
  entries (evicts what the user is reading and needs new paging), and
  today's behaviour of trimming only on the next pinned entry arrival.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Compatibility T0 (2915).** Every server-side change is additive: new
  delta shapes and the split `.thead` field stay behind `rowdelta=2`, the
  initial-baseline skip and the `resumed` event stay behind `rowresume`, and
  both sit on top of the existing `*rows=1` opt-ins; an older client keeps
  today's full regions and event shapes, and a newer client against an
  older server keeps working on full regions. Follow `ai-docs/manuals/release-compatibility.md` for the
  cross-version stream surface.
- **Scope boundary.** No change to the `srcdoc` external-fetch fix or daemon
  CPU attribution owned by
  `261123-bug-ws-dashboard-renderer-native-memory-growth`.
- **Coordination with `261208-feat-ws-dashboard-file-card-scroll-preservation`.**
  Both tickets edit `assets/dashboard-frames.js`. That ticket's Phase 3 seeds
  pending scroll on `unmountFrame` -> `mountFrame` viewport eviction and
  remount of `doc-frame` / mockup panels; its
  `WsPanelCard.frameLifecycle` calls in `mountFrame` / `unmountFrame` are
  already on `develop`. The Phase 3 `doc-frame` cap and the
  narrower conversation-frame FAR band here must evict through the same `unmountFrame` path, so
  that ticket's scroll-preservation hooks keep firing, including for frames
  evicted by the cap; whichever ticket lands
  second rebases onto the other and re-runs both tickets' frame scroll tests.
- **Single-scroll-writer and scroll stability.** Entry-window reclaim on
  re-pin,
  `virtualStore` re-hydration, and frame remounts must not move the user's
  visible anchor (`ConvoScroll` / `BoardScroll` own scroll writes).
- Manuals that apply (from `AGENTS.md` Implementation Conventions):
  - `ai-docs/manuals/shipped-surface-boundary.md` — the dashboard assets and
    stream events ship downstream.
  - `ai-docs/manuals/release-compatibility.md` — T0 stream extensions.
  - `ai-docs/manuals/performance.md` — memory-first state and I/O-free
    interactive paths for the daemon stream changes.
  - `ai-docs/manuals/testing.md` — event-driven waits, no `time.Sleep` in new
    Go tests.
  - `ai-docs/manuals/dashboard-style.md` — any lazily materialized hover
    template or paging affordance keeps the existing visual system.
  - `ai-docs/manuals/frontend-typescript.md` — applies if implementation adds or edits frontend modules or generated assets; the named classic asset files do not match that declared row (`AGENTS.md#L184`).
  - `ai-docs/manuals/live-ui-workflow.md` — FE live-source loop for
    dashboard UI work.

## Prior Decisions

- af2b5b889 (2026-11-16, commit): "First opted-in send ignores h=current; failed writes never advance a baseline, and uncertain baselines recover via full regions." — bearing: constrains (Phase 2 keeps this invariant for every connection that does not send the new `rowresume` capability, including every cold page load; only a client that proves a retained keyed baseline may skip the first full region)
- 261123-bug-ws-dashboard-renderer-native-memory-growth (2026-11-29, Result): "Each mounted iframe retains an inlined srcdoc attribute string of about 177 KB." — bearing: supports
- 9172c122 (2026-12-03, commit): "38c39af19 narrows immediate stream flushes to DOM consumers; use conv-reveal instead of tracker to preserve the prepare/apply failure-isolation invariant." — bearing: constrains
- d20a25d57 (2026-12-01, commit): "Conversation frame elements own one/eight viewport bands, restricted message routing, ConvoScroll height compensation, clone demotion and session-reset teardown in a new asset." — bearing: constrains (Decision (2918) narrows its eight-viewport FAR band to three; the one-viewport NEAR band, message routing, ConvoScroll height compensation, clone demotion and teardown stay as that commit set them)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard-stream.js, rail.js, dashboard-board.js, dashboard-conversation.js, dashboard-frames.js, dashboard-conversation-frames.js, new dashboard-frame-cap.js, dashboard-board-virtual.js, dashboard-board-stub.js, sse.go, keyed_rows.go, entry_rows.go under agents-plugin-tool/internal/wsdashboard/ |
| scope.surface | cross-module | Go stream producer and browser consumers change together. |
| scope.new_public_symbol | yes | Stream query capabilities rowdelta=2 and rowresume=<regions>, the resumed stream event, and the dashboard-frame-cap.js asset. |
| scope.new_type_contract | yes | Structured observeRail input, additive rowdelta=2 keyed-row delta and .thead counter payloads, and the resumed event payload. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/entry_rows_stream_test.go, tree_rows_stream_test.go, frontend-stream-message.test.js, board_frame_bands_test.go |
| complexity.reuse_points | confirmed | Read mergeRows, pendingRegions, mountFrame/unmountFrame, boardStubLoadAll and keyedRowState.event. |
| complexity.side_effect_risk | high | Eviction and reconnect baseline reuse can lose visible state or desynchronize row inputs. |
| risk.correctness | high | Coalescing must preserve immutable baselines, interaction gates and scroll anchors. |
| risk.fit | moderate | Changes span transport, companion observation and frame lifecycle with a parallel scroll ticket. |
| risk.test | high | Native RSS attribution and live DOM ceilings require browser measurements beyond unit fixtures. |
| risk.security_or_contract | high | New opt-in deltas and reconnect initialization must retain old-client fallback and frame sandbox boundaries. |

## Phases

### Phase 1: Single parse for rail rows and region applies (JS only, P0)

Implements Decision (2916).

- **Rail rows.** When `WsCompanion.hasRailObserver()` is true, stop building
  `railFrag` from `frag(WsRail.rowInputHTML(ev.html))` in
  `assets/dashboard-stream.js`. Instead, pass structured row metadata (row id,
  attention/question state, and whatever `observeRail` and `railAttention`
  currently read from the fragment) to `WsCompanion.observeRail` and to
  `railAttention`. `observeRail(fragment, id, baseline)` gains a structured
  input path; the baseline mount path (`dashboard-companion-stage.js` ~L797)
  may keep using the live `#r-rail` node.
- **Row node cache.** Cache the parsed row node per `(row id, html hash)` so
  `WsRail.mergeRows` reuses nodes instead of calling `rowNode(old.html)` and
  `rowNode(value.html)` again on the next rAF. Bound the cache to the current
  row set.
- **Region double parse.** In `onRegion`, store the raw `{hash, html}` payload
  for `tree`, `entries`, `panels`, and `board` in `pendingRegions` (latest
  wins per region) instead of eagerly parsing into `treeInputFull` /
  `entryInputFull` / `panelInputFull` / `boardInputFull` and re-serializing
  `outerHTML`.
- **Lazy once-only keyed baseline.** The canonical keyed inputs
  (`boardInput`, `treeInput`, `entryInput`, `panelInput`) stay, because
  `onBoardTopics` / `onTreeRows` / `onEntryRows` / `onPanelRows` patch them
  before the next rAF (`assets/dashboard-stream.js` ~L1045-1129). For each
  full region, the input is built lazily and exactly once, by whichever
  runs first: an arriving delta for that region, or the rAF `apply()` in
  `assets/dashboard-board.js`. Both then use that one parsed input - the
  delta patches it, and `apply()` consumes its nodes directly with no
  `*InputHTML` re-serialization round trip. The input stays as the
  connection's keyed baseline (Phase 2's `rowresume` retains this object).
- **Retire** the obsolete eager `*InputFull` parse-and-reserialize step in
  `onRegion`; do not keep both paths.

Out of scope: server event shape (Phase 2), retention caps (Phase 3), and
`convlive`, which `onRegion` already passes through unparsed and whose
identical hashes are already filtered (Decision (2916) note).

Acceptance: one full region per frame costs one parse; a full region plus a
same-frame delta for that region costs one parse and no reconnect;
companion rail observation costs no full-rail parse per `rail-rows` delta.

### Result (1916a53af8) - 2026-12-10

Landed in `bae082304b` (rail) and `1916a53af8` (regions).

- **Rail:** `rowInputFull` / `rowInputPatch` now record non-canonical per-row
  `meta`, a pristine `bare` hover-stripped serialization, and a single-use
  parsed `node`. Parent context is stored per shell slot, so reorder deltas
  resolve it by order index. `WsRail.rowInputSignals(input)` feeds
  `WsCompanion.observeRail` and `railAttention.observe` with structured rows.
  As a result, a visible `rail-rows` delta with a mounted companion observer
  costs 0 full-rail parses. `mergeRows` uses the cached `bare` and `node`
  values, consumes a node when it is inserted, and falls back to
  `rowNode(html)` once the node is gone. `rowInputHTML`, the full-swap clone
  and server shapes are unchanged.
- **Regions:** a new `assets/dashboard-stream-input.js` (3,654 B) holds the
  module-scope `streamBaselines`, a hash-tagged lazy holder per region.
  `onRegion` stores raw payloads, and the keyed input is built at most once,
  by whichever reader comes first: a `*-rows` / `board-topics` delta, the rAF
  apply, the hidden-tab `tlHold` count (on a scratch clone) or a
  `companionRelay` scan. Tree, entries and panels install whole regions by
  filling the parsed shell's slots with the parsed row nodes. Consumed nodes
  are cleared and later rebuilt from the canonical strings. There is no
  `*InputHTML` re-serialize/re-parse round trip. Board keeps its established
  node-canonical staging representation, made lazy and parsed once.
  `dashboard-stream.js` shrank by 39 B net.
- **Decisions:**
  - Hidden-page notification scans (`apScan` -> `apRows`, `railNotices.read`)
    of a rail delta keep one parse. They need approval args, workspace labels
    and previews from the DOM, and they are not the companion path.
  - Hidden readers may trigger the lazy build. The invariant is at most one
    parse, not which reader triggers it, so hidden-tab title timing is
    unchanged.
  - Board was not converted to string-canonical form; doing so would reach
    into the drag/editing staging invariants.
- **Verification** (local Home Mac; env stripped of `WS_*` / `WERKSCHAFT_*`,
  with `WS_TEST_EMBEDDED_PACKAGES=1`):
  - `go test ./internal/wsdashboard/ -run 'Rows|Keyed|Stream|Visibility|Board|Conversation|Entries|Panel|Tree'`:
    380 passed, 59 opt-in skips, 0 failed.
  - `-run 'Rail|Companion|KeyedRows|Stream'`: 656 passed.
  - New parse-count tests: `TestStreamKeyedRegionSingleParse` (18 subtests)
    and `frontend-rail-row-signals.test.js`, plus Node rail/companion tests
    60/60 and companion/viewport tests 48/48.
  - Chromium (`WS_PLAYWRIGHT_MODULE`): `TestRail` 137 passed with 7 failures,
    and the region selectors 83 passed with 5 failures. Every one of those 12
    failures also fails, with identical assertions, when the tests are re-run
    against the starting commit `f867e57e95`'s assets through a Go overlay:
    - `TestRail{FolderDrop,LifecycleDrag,Navigation,RowMeta,SessionRow,WorktreeFold,WsbarGearLayout}Browser`
    - `TestConversationRowGrammarBrowser`, `TestConversationScrollBrowser`,
      `TestEntryRowsMissingBaselineBrowser`, `TestPanelRowsBrowser`
      (retired `#drsheet`), `TestConversationLiveCallGraftBrowser`
  - The full-package baseline at `f867e57e95` takes about 720 s. Its only
    failure is `TestCommandModalFileOpBudget` (embedded package
    inventory missing, an environment issue).
  - Review (lite): `code-review-lite` and `code-review-performance:medium`
    were both clean.

### Phase 2: Reconnect hash match and incremental keyed-row deltas (Go + JS, T0, P1)

Implements Decision (2917). Depends on Phase 1: the new delta events are
consumed by Phase 1's single-parse rAF apply path.

- **Reconnect (`rowresume`).** Today `af2b5b889` makes the first opted-in
  send ignore `h` for keyed-row regions, because the client resets its row
  inputs on every `connect()` (`railInput`, `treeInput`, `entryInput`,
  `panelInput` = `null`, `assets/dashboard-stream.js` ~L887) and the server
  cannot know a keyed baseline exists. That invariant stays for every cold
  page load and every connection without the new capability.
  - The new client sends `rowdelta=2` on every connection (cold and
    reconnect); `rowresume` is added only on a reconnect, as follows.
  - Client: on `connect()` for a reconnect (not the first connect of the
    page), keep each region's canonical keyed input when its hash equals the
    hash `held()` advertises for that region, and add
    `&rowresume=<regions>` listing exactly those regions. A region whose
    retained input is missing, hidden-pending with a different hash, or
    otherwise uncertain is not listed and keeps today's reset.
  - Server: in `sendRegions` (`sse.go`), when a keyed-row region is listed
    in `rowresume`, its `*rows=1` opt-in is active, and
    `held[name] == region.Hash`, set `row.state.previous = row.next` and
    `initialized = true` and skip the full `region` push. Any mismatch, or
    an unlisted region, sends the full region as today; failed writes still
    never advance a baseline.
  - **`resumed` event.** When `rowresume` was sent, after the initial send
    pass the server emits one `event: "resumed"` with
    `{"regions": [...]}` naming the regions it skipped (possibly empty).
    The client treats each listed region as settled: for `panels` it calls
    `companionSettled`, so a framed page's `companionStream(false)` from
    `connect()` (`assets/dashboard-stream.js` ~L874, L1167-1171 on
    `develop`) returns to ready without a `panels` region.
  - T0: an older client never sends `rowresume`, so a new server behaves
    exactly as today; an older server ignores the unknown parameter, sends
    full regions (including `panels`, which settles the companion as
    today) and no `resumed` event, and the new client accepts the full
    regions, which replace its retained inputs.
- **Keyed-row deltas (`rowdelta=2`).** Extend `keyedRowState.event`
  (`keyed_rows.go`) so `tree` and `entries` emit incremental
  add/remove/reorder deltas, following the `board-topics` / `rail-rows`
  delta pattern, instead of falling back to a full region on membership or
  order changes. These shapes are sent only to a connection that sent
  `rowdelta=2`. A full region remains the fallback for unfamiliar markup.
- **`.thead` counters (`rowdelta=2`).** For a `rowdelta=2` connection, move
  the `entries` `.thead` counters out of the hashed `shell` in
  `splitEntryRows` (`entry_rows.go`) into a separately delivered field, so a
  counter change no longer forces a full `entries` region. A connection
  without `rowdelta=2` keeps today's shell, hash, and event shape.
- **T0 compatibility matrix** (Decision (2917) note):
  - Legacy client (`*rows=1`, no `rowdelta`, no `rowresume`): full initial
    region and today's event shapes on every later update.
  - New client, cold (`*rows=1&rowdelta=2`): full initial region
    (`af2b5b889`), then `rowdelta=2` deltas.
  - New client, reconnect (`*rows=1&rowdelta=2&rowresume=<regions>`):
    matching listed baselines skipped, `resumed` event, then `rowdelta=2`
    deltas.
  - Old server: ignores both parameters; the new client runs on full
    regions and legacy shapes.

Out of scope: `convlive` wire changes. Its identical-hash skip already
exists on both ends; an append-only `convlive` delta for streaming ticks is
not part of this ticket.

### Result (30558e59f9) - 2026-12-10

Landed in `2d8998d6b3` (server), `81e314a4bc` (client) and `30558e59f9`
(review repair).

- **Server** (`keyed_rows.go`, `sse.go`): `rowdelta=2` turns on membership
  deltas for tree and entries. `rowresume=<regions>` is honored per region
  only when that region's `*rows=1` opt-in is active. While a state is
  uninitialized and its held hash matches, the full region is skipped and
  `previous = next` is adopted. After the initial main and side pass the
  server emits one `resumed {"regions":[...]}` in send order, and only when
  `rowresume` was sent. Membership deltas keep the event names
  `tree-rows` / `entry-rows` and carry `{hash, order, rows: new or changed
  rows only, shell?: only when changed, parents: always for tree}`. Tree
  `parents` is an optional slice pointer, so an empty tree encodes `[]`.
  Legacy-eligible updates keep exactly `{hash, order, rows}`. A nil baseline
  sends a full region. Connections without the params are byte-identical to
  before. A T0 scenario row was added to
  `ai-docs/manuals/release-compatibility.md`.
- **Client** (`dashboard-stream.js`, `dashboard-stream-input.js`,
  `dashboard-conversation.js`):
  - `rowdelta=2` is sent on every connect.
  - On a reconnect, `rowresume` lists only regions whose retained canonical
    baseline hash equals `held()`. A failed patch, or a hidden input that
    disagrees with its baseline, removes that region from resume
    eligibility.
  - `resumed` settles the listed regions with no parse or rebuild; for
    `panels` it calls `companionSettled`.
  - Tree membership deltas validate slot topology and reconnect on any
    inconsistency. When the structure changes, they fall back to Phase 1's
    node-filling install.
  - Entries membership deltas merge only new or changed rows and keep
    loaded history. A window disjoint from the displayed one (the same key
    rule as `gapped`) resets the box and the history cursor and installs
    the newest window from cached rows, with no full-region parse
    (`30558e59f9`).
- **Decisions:**
  - **`.thead` counters:** commit `99f70c0f12` (2026-12-05) made the
    r-entries `.thead` static (no counters), so the planned decoupling was
    already satisfied and no thead wire field was added.
  - **Tree reinstall cost (accepted, per the performance review):** a tree
    delta that changes structure still installs the whole tree from the
    new input and may re-parse unchanged rows whose cached nodes were
    already consumed. The wire saving does not extend to a changed-rows-only
    DOM install for topology changes.
- **Verification** (local Home Mac; env stripped; `w5090` skipped because it
  is unreachable from this host):
  - Server:
    - Focused `TestKeyedRowsDelta2|TestRowResume|TestEntryRowsShellInvariant`:
      6 top-level tests (25 including subtests) passed.
    - `-run 'Rows|Keyed|Stream|SSE|Resume'`: 147 passed.
    - `go vet ./internal/wsdashboard/`: clean.
    - Local Mac `go test -race ... -run 'Rows|Keyed|Stream|Resume'`: 125
      passed, no races.
  - Client: `-run 'Rows|Keyed|Stream|Visibility|Resume|Conversation|Entries|Panel|Tree|Rail|Companion'`:
    1,897 passed, 89 skipped, 0 failed.
  - Chromium `TestTreeRowsBrowser|TestEntryRows|TestPanelRows|TestConversation|TestRail`:
    414 passed; the 12 failures are the pre-existing set from Phase 1.
  - Repair (`30558e59f9`):
    - `-run 'TestEntryRows|TestRowResumeClient|TestStreamKeyedRegionSingleParse|Entries'`:
      58 passed.
    - Chromium `TestEntryRows|TestConversation`: 152 passed, 4 pre-existing
      failures. `TestEntryRowsBrowser` proves that all 55 appended entries
      are reachable and that Older paging is restored.
  - Review (lite):
    - `code-review-performance:medium` was clean.
    - `code-review-lite` had one Important finding: the disjoint entries
      membership delta bypassed gap recovery, and the browser test had been
      weakened. Both were fixed in `30558e59f9` (lite allows no re-review).

### Phase 3: Bound retained DOM and frames (JS only, P1)

Implements Decision (2918). Independent of Phase 2's server changes; lands
after Phase 1 so retention measurements are taken on the single-parse path.

- **`virtualStore` LRU.** Cap `virtualStore` (`assets/dashboard-board-virtual.js`,
  also written by `assets/dashboard-board-stub.js`) at 20 topics with LRU
  eviction (touch on collapse, stash, and stub install). A topic whose record
  holds a live ask item (`virtualHasAskItem`) or is item-exempt is not an
  eviction candidate.
  - **Retained** per evicted topic (small, no DOM nodes or HTML strings):
    the topic key and its last-known canonical hash, and the record's scalar
    view state - `scrollTop`, `answers` (unsent draft answers), `openDetails`,
    and `frameH`, plus the `wbHistory` capture when it holds no node
    references. The topic's live `section.topic` shell with its `.tophead`
    stays mounted as today, so pinned/closed state, open-ask and unread
    counters, and collapsed/expanded state remain in the DOM header.
  - **Evicted:** the record's `children` (detached DOM subtree) and
    `stashed` node.
  - **Where it is kept:** the retained scalars move to a separate side map
    (`virtualEvictedMeta`, keyed like `virtualStore`), and the key is
    deleted from `virtualStore`. `virtualHydrate` routes a `data-wb-stub`
    section to `boardStubWant` only when `!virtualStore.has(k)`
    (`dashboard-board-virtual.js` ~L226), so a scalar record left in
    `virtualStore` would block the re-fetch.
  - **Reconstructed on re-entry:** eviction marks the section
    `data-wb-stub`, so `virtualHydrate` routes it to `boardStubWant`, which
    re-fetches it through the existing `/s/<rid>/board/topics` route
    (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-stub.js#L138-L147`;
    not `/topic`, which serves topic history). `boardStubInstall` merges the
    `virtualEvictedMeta` entry into the new `virtualStore` record instead
    of writing zeroed fields, then deletes the side-map entry, so hydration
    restores scroll, draft answers, open details, and frame heights. Session
    reset clears the side map with `virtualStore`.
- **FAR band.** The board topic FAR band already is 300%
  (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.js#L316` on
  `develop`); leave
  it, and correct the stale "eight" in the `dashboard-frames.js` band
  comment. Narrow the conversation-frame FAR observer in
  `assets/dashboard-conversation-frames.js` from `8 * h` to `3 * h`; its
  one-viewport NEAR band is unchanged.
- **`doc-frame` soft cap (12).** Count every mounted `iframe.doc-frame`
  (board and conversation). Eviction goes through `unmountFrame` (see the
  coordination constraint), so evicted frames keep their placeholder height
  and remount with scroll preserved.
  - **Placement:** the cap bookkeeping (LRU visibility order, protected set,
    post-unprotect reclamation) lives in a new focused asset
    `assets/dashboard-frame-cap.js`, loaded the same way as the sibling
    frame fragments (`dashboard-conversation-frames.js`,
    `dashboard-frame-inline.js`). `dashboard-frames.js` (45,256 B on
    `develop`, above the 40,960-byte asset size guard) gains only thin
    calls from `mountFrame` / `unmountFrame`, and its existing
    `unmountFrame` -> `WsPanelCard.frameLifecycle` calls stay in place.
  - **Protected frames** are never evicted: active, docked, overview, or
    maximized frames; frames intersecting the viewport; a frame holding
    focus or user input; and frames in a pinned panel card.
  - **Priority:** when the mounted count exceeds 12, evict non-protected
    frames in least-recently-visible order until the count is <= 12 or only
    protected frames remain.
  - **Protected overflow:** if protected frames alone exceed 12, the cap is
    exceeded rather than evicting a protected frame (no visible flicker or
    lost state). As soon as a frame leaves the protected set (scrolls out,
    loses focus, closes), the cap reclaims down to <= 12 on that transition.
- **Rail hover templates.** Render `#r-rail` `.rended` / `.shp-source` hover
  templates lazily (materialize on hover/focus or on demand), instead of
  embedding them eagerly in every row (`assets/rail.js` ~L1043-1062).
- **Entry window (Decision (2931)).** While unpinned (the user scrolled up,
  `ConvoScroll.following()` false), `ENTRY_CAP = 150` is a soft cap: no
  entry is evicted, the scroll anchor is untouched, and no backend paging
  is added. On the transition back to pinned (the user returns to the
  bottom), trim `#r-entries` to <= 150 immediately, oldest first, through
  the existing `ENTRY_CAP` eviction in `assets/dashboard-conversation.js`,
  with `ConvoScroll` keeping the bottom anchor; while pinned it stays
  <= 150 as today.

Acceptance: `virtualStore` holds at most 20 topic records with no DOM kept
for evicted topics; mounted `doc-frame` count <= 12 whenever non-protected
frames exist to evict; rail hover templates are absent until needed;
`#r-entries` <= 150 whenever pinned, and unbounded-but-stable while the user
reads history.

### Result (b077bd7652) - 2026-12-11

Landed in `cc368d61da`..`b077bd7652` on top of Phase 2. The range includes
review repairs and the fixture repairs listed below.

- **`virtualStore` LRU** (`cc368d61da`, `d344e3965f`, `923875c17f`):
  - At most 20 topic records are kept. An evicted topic's scalar view state
    moves to the `virtualEvictedMeta` side map and its key leaves
    `virtualStore`, so stub routing still re-hydrates it through
    `/board/topics`.
  - Idle stub prefetch skips evicted bodies, which prevents fetch/evict
    churn.
  - A jump is user demand. It walks distinct untried evicted topics across
    64-topic batches until it finds the destination. Reclaim waits until the
    target hydrates, then the bound returns to 20. Only after every
    candidate has been tried does the jump fall back to closed-page loading.
- **Palette search** (`0dc084dc5d`): while the command palette is open,
  LRU eviction is suspended (a soft cap, so stubs fill as at base). Closing
  the palette reclaims to <= 20. `executeBoardPick` keeps the suspension
  until the pick hydrates.
- **Doc-frame soft cap** (`47ae9fd4a0`):
  - New `assets/dashboard-frame-cap.js` (6,276 B) is called through thin
    `mountFrame` / `unmountFrame` hooks; `dashboard-frames.js` shrank by
    16 B.
  - Non-protected frames are evicted least-recently-visible first. If
    protected frames alone exceed 12, the cap is allowed to overflow, and
    it reclaims when a frame leaves the protected set.
  - A cap-evicted placeholder stays blocked until a real band or viewport
    entry, so it does not remount and get evicted again in a loop.
  - The page MutationObserver is reused across session boots.
  - The conversation FAR band is now `3 * h`; the stale "eight" comment is
    corrected.
- **Rail hover and fold sources** (`1de610aa36`..`6907cb4794`,
  `7b2f4e3e88`):
  - Live rail rows carry no `.rended` / `.shp-source` subtrees.
  - Cold sources are kept as per-owner string records with keyed fold
    slots, in the new `assets/rail-sources.js` (14,466 B). `rail.js` went
    from 86,739 B to 75,016 B.
  - Deltas update cold strings without building DOM. Hover, focus, fold
    open or `WsRail.foldSource` parse the current content once.
  - Canonical HTML, pristine `bare` comparisons, single-use nodes and the
    identity of an already-built template are unchanged.
- **Entry window** (`0e583865d8`): the FOLLOW transition, from
  `ConvoScroll`'s single scroll writer, trims `#r-entries` to <= 150
  before pinning, and calls `histReset` only when entries were dropped.
  Nothing is evicted while unpinned.
- **Decisions:**
  - **Palette search suspends eviction (`0dc084dc5d`):** without it, a
    palette search over more than 20 virtualized topics lost coverage,
    because search hydration filled stubs and that evicted other topics.
    Suspending eviction matches the frame cap's protected overflow and the
    Decision (2931) soft cap. The regression was proven failing before the
    fix.
  - **Rig Studio reconciliation race (`e45adb659e`):**
    - `TestCompanionRigStudioLayoutBrowser` passed 7/7 at base and failed
      about 4/5 from `bae082304b` on.
    - The stale-revision 409 came from the Studio parent's first SSE-open
      `reconcilePackManifest`. It opens every clip one after another, while
      readiness covered only the selected item, so the fixture's pack PUT
      raced the remaining reads.
    - No branch-changed asset loads in the Studio parent, so this was a
      race that already existed; the branch only changed timing.
    - Fix: the boot passes its loaded revision. The first open checks it
      against the catalog and reuses the snapshot when it is unchanged.
      Revision gaps, reconnects and manual `author.pack()` still reconcile
      fully.
  - **Fixture semantics:**
    - Board, rail and session-swap fixtures now request lazy sources or
      evicted topics explicitly, and stop waiting for a full-hydration state
      the 20-topic cap makes unreachable.
    - Each adapted fixture keeps its user-visible assertions and adds
      bound and demand checks. Examples: the archive popup shows archived
      rows; `virtualStore` stays <= 20; an evicted topic comes back through
      a real jump.
    - The file-card fixture's acknowledgement wait was strengthened. The
      fold-before-final-nested-telemetry race reproduced 4/5 with the
      starting commit's runtime served, without the frame-cap or
      stream-input symbols.
  - **Baseline method:** `go test -overlay` does not reach browser
    fixtures that read assets from disk. Regressions were therefore
    classified against a full package + Chromium run of `f867e57e95` in a
    pooled checkout.
- **Verification** (local Home Mac; env stripped; `w5090` skipped because it
  is unreachable from this host):
  - Full package with Chromium at `7b2f4e3e88` (78 min):
    - Results: 3,581 top-level passed, 149 failed, 10 skipped. Base was
      3,586 / 133 / 10.
    - `go vet` clean.
    - Two base failures now pass: `TestBoardPanelFullscreenMermaidBrowser`
      and `TestBoardScrollStabilityBrowser`.
    - All 18 head-only failures were harness gaps or fixture races. They
      were fixed in `b077bd7652`, which changes no production code.
  - After `b077bd7652`:
    - The 16 Node-level tests passed (27 including subtests).
    - Chromium `FileCardScroll|SessionSwapLoaf` passed 4/4, and
      `TestFileCardScrollBrowser` passed 5/5 in isolation.
    - The full package without browsers passed 3,426 top-level tests, with
      313 skipped. Its one failure, `TestCommandModalFileOpBudget`, is the
      known base environment failure (missing
      `generated/inventory.json`).
  - Local Mac `go test -race` (`Asset|Pages|Script|Stream|KeyedRows|RowResume|Delta2|SSE`):
    207 top-level passed, 4 skipped, 0 failed, no data races (at
    `b077bd7652`).
  - Frame scroll preservation re-run, as the related file-card ticket
    requires. In the full run, `TestCardScrollHelpers`, `TestBoardFrame*`
    (6), `TestBoardPanelFrameReuseBrowser` and `TestFileCardThreeState*` all
    passed. `TestFileCardScrollBrowser` passed 5/5 after `b077bd7652`.
  - Frontend (`e45adb659e`): `npm run verify` passed 2,866 tests with 3
    skipped; TypeScript was clean.
  - Warnings: 0.
- **Review (lite):** `code-review-lite` and
  `code-review-performance:medium` each reported one Important finding.
  Both were fixed once; lite allows no re-review.
  - A jump stopped after one evicted batch, and a just-fetched destination
    could be re-evicted: fixed in `923875c17f`.
  - Cold rail sources were still held as detached DOM: fixed in
    `7b2f4e3e88`.

## Verification

- **Node unit tests (local, fast):**
  - Single-parse coalescing: several `onRegion` events for one region before a
    frame produce exactly one parse in rAF `apply()`, and no `*InputHTML`
    re-serialization.
  - `onRailRows` with a mounted companion rail observer: structured signals
    reach `observeRail` / `railAttention`, and each `rail-rows` delta performs
    **0** full-rail `innerHTML` / `frag()` parses; `mergeRows` reuses cached
    row nodes.
  - `virtualStore` LRU: the 21st topic evicts the least recently used one, and
    an evicted topic re-hydrates via `/s/<rid>/board/topics` with its state (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-stub.js#L138-L147`).
  - `virtualStore` eviction keeps `answers`, `scrollTop`, `openDetails`, and
    `frameH` for an evicted topic, holds no DOM node for it, never evicts a
    topic with a live ask item, and restores the retained state after
    re-hydration through `/board/topics`.
  - `doc-frame` cap, steady state: with more than 12 non-protected frames in
    the bands, the mounted `doc-frame` count stays **<= 12**, evicting the
    least recently visible non-protected frame first.
  - `doc-frame` cap, protected overflow: with more than 12 protected frames
    (in viewport, focused, active / docked / overview / max, pinned), none is
    evicted; once frames leave the protected set, the count reclaims to
    **<= 12** on that transition.
  - Conversation-frame FAR band unmounts a frame beyond three scroller
    heights (was eight); the board FAR band stays 300%.
  - `virtualStore` eviction moves scalars to `virtualEvictedMeta` and deletes
    the `virtualStore` key, so hydrating the evicted stub calls
    `boardStubWant`; `boardStubInstall` merges the side-map entry and
    removes it.
  - Lazy once-only keyed baseline: a full region followed by a `*-rows`
    delta for that region in the same frame triggers exactly **1** parse and
    **0** reconnects, and the applied DOM equals the patched input.
  - `#r-entries` unpinned: with more than 150 entries while scrolled up
    reading history, no entry is evicted and the scroll anchor is unchanged.
  - `#r-entries` re-pin: on returning to the bottom, the count drops to
    **<= 150** immediately (before the next entry arrives) and stays
    <= 150 while pinned.
  - Companion readiness: after a resumed reconnect whose `resumed` event
    lists `panels`, `companionStreamReady === true` without any `panels`
    region arriving.
- **Go unit tests (on `w5090`, `-race` as the final gate):**
  - `sse.go` reconnect with a matching held hash sends no full `region` event
    and initializes the row state.
  - `keyed_rows.go` add / remove / reorder emit deltas for `tree` and
    `entries` on a `rowdelta=2` connection.
  - On a `rowdelta=2` connection, a `.thead` counter change no longer
    changes the `entries` shell hash or forces a full region.
  - T0: a client without the opt-in still receives full regions with the
    unchanged event shape.
  - `rowdelta=2` gating: an opted-in legacy client (`*rows=1` without
    `rowdelta=2`) receives only today's event shapes on the initial send
    and on every later update (row add/remove/reorder still falls back to a
    full region, and a `.thead` counter change still changes the shell),
    while a `rowdelta=2` connection receives the new deltas from its first
    update, cold or resumed.
  - `resumed` event: sent only when `rowresume` was sent, after the initial
    pass, listing exactly the skipped regions; never sent to a connection
    without `rowresume`.
  - `af2b5b889` invariant: a cold connection with `*rows=1` and a matching
    `h` but no `rowresume` still receives the full initial region; with
    `rowresume` listing a region and a matching hash, no full region is sent
    and the next change arrives as a delta; a listed region with a
    mismatched hash still gets the full region; a failed write does not
    advance the baseline.
- **Chromium / Playwright browser tests (on `w5090`)** — `TestBoardVirtual*`,
  `TestConversation*`, `TestRail*`, `TestCompanion*`, `TestFrame*`: verify a
  live DOM node ceiling under idle streaming, zero double-parse regressions,
  and scroll stability across entry paging, topic re-hydration, and frame
  remounts. Re-run the frame scroll tests of
  `261208-feat-ws-dashboard-file-card-scroll-preservation` if it has landed.


## Resolution (2026-12-11)

All three phases landed on impl/develop/avoid-diner-crave: single-parse rail/regions, rowresume/rowdelta=2 reconnect deltas, and bounded virtualStore/doc-frame/rail-source/entry-window retention.

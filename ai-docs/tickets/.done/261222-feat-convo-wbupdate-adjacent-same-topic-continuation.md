---
title: 대화 피드 인접 동일 토픽 화이트보드 카드 연속 결합(중복 헤더 숨김·경계 보정)
related:
  261222-feat-convo-wbupdate-pair-no-collapse: landed paired-card navigation and preview contract
  261209-feat-wb-reply-panel-pairing: landed same-update pairing contract
  261212-feat-chat-panel-chronological-stream-and-sumi-rework: landed chronological stream and retirement of clone-based whiteboard coalescing
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 0b43f215fdde3d25
sage-review-design-reviewed: 0b43f215fdde3d25
completed: 2026-12-22
---

# Conversation Feed Adjacent Same-Topic Whiteboard Card Continuation

## Background

Consecutive whiteboard updates about the same topic render as separate
`<article class="wbeffects wbupdate">` cards in the conversation feed, each
repeating its topic header (`.wbupdate-bar`). When two updates about one topic
land back-to-back — the common case for `whiteboard.execute` sidecar per-intent
updates and for direct multi-call `whiteboard.update` sequences — the reader
sees the same topic bar twice with a card gap between them, even though the
entries visually continue one another.

This ticket stitches *adjacent* same-topic cards into one visual continuation:
the duplicate first topic header of the following card is suppressed and the
two cards are presented flush, as one continuous topic block. Every ring entry
keeps its own DOM node, diagnostics, timestamp, and jump links; only the
repeated header and the inter-card gap are removed.

Verified seams in worktree `7c463e60a070` (`origin/develop`):

- `agents-plugin-tool/internal/wsdashboard/pageview_conversation.go:63`
  `conversation()` builds the feed; its presentation passes run at
  `pageview_conversation.go:145-147` (`projectDoFragments`, `linkMailWakes`,
  `collapseBoardNudges`) — the seam this ticket extends.
- `agents-plugin-tool/internal/wsdashboard/conversation_presentation.go:216`
  `ConvEntry.WhiteboardCard()` projects the committed effects into topic
  sections (`conversation_presentation.go:175`); the internal topic key is the
  hex target built at `conversation_presentation.go:230`
  (`"topic-" + hex.EncodeToString([]byte(effect.Topic))`), distinct from the
  renamable display `Label`. Nameless empty topics are dropped at
  `conversation_presentation.go:287-294`.
- `agents-plugin-tool/internal/wsdashboard/conversation_presentation.go:314-322`
  `pairReplies()` is explicitly *topic-local and same-update-only*: a panel
  version written in the same update qualifies, earlier versions do not. This
  contract is preserved intact (see Decisions).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:545`
  `whiteboardentry` renders `<article class="wbeffects wbupdate" data-entry=…>`;
  `dashboard.tmpl:547` `whiteboardtopics` renders one
  `<section class="wbupdate-topic" data-wb-topic=…>` per topic, each opening
  with a `.wbupdate-bar` (the clock shows only on the first topic, `eq $i 0`).
  Hidden mail-wake spans render at `dashboard.tmpl:536`
  (`MailWakeSuppressed` → `<span hidden data-entry=… data-mail-wake="suppressed">`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.css:293`
  `.wbeffects.wbupdate` card box; `dashboard-conversation.css:298-304`
  `.wbupdate-bar` header styling; compact override at
  `dashboard-compact.css:341`. These are the CSS files/lines the stitching
  rules extend.
- Browser seams: `dashboard-conversation.js:9` `entryKeys(box)` (1-entry=1-node
  bookkeeping), `dashboard-conversation.js:558` `mergeEntries`,
  `dashboard-conversation.js:759` `convoDatePlan` (date headers),
  `dashboard-conversation.js:848` `convoEntrySpacer` and spacer restore at
  `dashboard-conversation.js:1222-1246`, `dashboard-conversation.js:1380`
  `mergeEntriesRegion` (incremental merges at `:1410/:1437`, full replacement at `:1421`); history prepend at
  `dashboard-conv-navigation.js:428` `fetchHistoryPage` with scroll-anchor
  capture/restore at `dashboard-conv-navigation.js:450-452` and `:467-469`;
  hydration at `dashboard-wbupdate-cards.js:121` `hydrateWbUpdateItems`.
  Audit rows source from `data-entry` children
  (`dashboard-audit-rows.js:25`, `:36`), so DOM nodes must not move or vanish.
- Server history path: `page_history_routes.go:38` `handleHistory`,
  `page_reader.go:816` `history()`, entries rendered by
  `page_regions.go:246` `renderEntries` — a page boundary must not invent a
  continuation it cannot see (precedent below).

## Decisions

All decisions below are owner-confirmed; there is no open decision queue.

### (6578)=a [policy] — Hybrid Go presentation flag + O(1) browser fix-up

Compute the adjacent same-topic continuation flag in the Go server conversation
presentation pass, alongside `projectDoFragments` / `collapseBoardNudges` in
`pageview_conversation.go:145-147`, cache it via `entryCacheKey` (precedent:
`MailWakeSuppressed` at `entry_cache.go:55`), and render it in
`dashboard.tmpl:547` `whiteboardtopics`. Add a lightweight O(1) neighbor-only
browser fix-up at live SSE insert, history prepend, spacer restore, and full
swap (`dashboard-wbupdate-cards.js`, `dashboard-conversation.js`,
`dashboard-conv-navigation.js`). This covers both `whiteboard.execute` sidecar
per-intent updates and direct multi-call `whiteboard.update` seamlessly, keeps
real-time progressive streaming. Go provides initial presentation hints;
the viewer-local date/continuation initialization in (6604) completes the
flicker-free first-visible-paint guarantee.

Rejected alternatives:

- `(6578)=b` Pure FE-only: leaves SSR initial-paint flicker and pushes the full
  history-boundary burden onto browser JS.
- `(6578)=c` Keep duplicated headers / hold: rejected by the owner.
- Ring-level coalescing (buffering/rewriting in `recordWhiteboardEffects` or
  `boardExecution`): destroys progressive streaming during up-to-60s executes,
  invents arbitrary debounce windows and crash-loss gaps, and violates
  append-only ring storage (`performance.md`) and the immutable-ring-entry
  cache premise (`entry_cache.go:20`, "a ring entry file never changes once
  written").
- DOM node-moving merge (move Card 2's rows into Card 1, delete Card 2's
  `<article>`): breaks the 1-entry=1-DOM-node invariant (`entryKeys` at
  `dashboard-conversation.js:9`, off-screen residency spacer folding,
  per-entry HTML byte cache, audit row sourcing from `data-entry`, and
  per-entry timestamps/diagnostics).

### (6579)=a [policy] — Phase 1 is visual continuation only

This ticket covers ONLY visual adjacent same-topic continuation: suppress the
duplicate first `.wbupdate-bar` header of the continuing card and stitch the
adjacent cards via CSS. The existing intentional same-update-only
`wbupdate-pair` reply+panel pairing contract
(`conversation_presentation.go:314-322`) is preserved unchanged;
`TestConversationReplyPairLaterTurnShowsResolvedChip`
(`conversation_reply_pair_test.go:115`) must keep passing unmodified.

Rejected: `(6579)=b` expanding cross-record reply+panel pairing in this ticket.
It remains optional future work that can reuse the same Go presentation seam
if ever requested.

### (6583)=ok [announced] — Standalone v0.56.1 T0

Pure display/presentation change: zero changes to ring format, wire/MCP schema,
whiteboard transaction semantics, 1-entry=1-node invariants, or existing
`wbupdate-pair` contracts. Standalone T0 ticket per
`release-compatibility.md`.

### (6584)=ok [technical] — Keying, breakers, stitching, cache, O(1) boundary

- **Keying:** match consecutive visible whiteboard cards by the internal topic
  key (`data-wb-topic`, hex of the topic name at
  `conversation_presentation.go:230`) — NEVER the visible display label, which
  later effects can rename. Compare the immediately preceding visible
  whiteboard card's **last** topic section against the next visible whiteboard
  card's **first** topic section. Multi-topic records stitch only at the
  adjacent boundary; never globally reorder A→B→A across records.
- **Breakers & transparent records:** break continuation on ANY visible
  non-wbupdate entry — user message, assistant reply, mail, `RingTurn` /
  turnline, date header inserted by `convoDatePlan`
  (`dashboard-conversation.js:759`), non-wb tool batch, diagnostics-only /
  empty-topic wb card (cf. dropped empty topics at
  `conversation_presentation.go:287-294`), and a residency spacer boundary
  until the spacer is restored. Skip ONLY truly invisible records (precedents:
  usage-only tool entries are "invisible and transparent" at
  `conversation_do_fragments.go:55-57`; hidden mail-wake spans at
  `dashboard.tmpl:536`). `RingTurn` resets run state, per
  `conversation_do_fragments.go:48-53`.
- **DOM & CSS stitching:** keep every
  `<article class="wbeffects wbupdate" data-entry=…>` node intact (`dashboard.tmpl:545`).
  Mark continuation via a data attribute / CSS class (e.g. `data-wb-cont="1"` /
  `.wbupdate-cont`, following existing codebase conventions), suppress the
  first topic's duplicate `.wbupdate-bar` header, and visually stitch adjacent
  cards (tight vertical gap / flush shared border-radius per
  `dashboard-style.md` tonal surface tokens, extending
  `dashboard-conversation.css:293` and `:298-304`) without losing per-entry
  diagnostics, timestamp metadata, jump links, or residency restore fidelity.
  Timestamp preservation is at the DOM/data level per (6591); topic cards
  continue to have no visible clock.
- **Cache & O(1) FE boundary reconciliation:** include the continuation bit in
  `entryCacheKey` (`entry_cache.go:50`, precedent `MailWakeSuppressed` at
  `entry_cache.go:55`). In browser JS reconcile ONLY immediate visible
  neighbors in O(1) at the existing hooks — `mergeEntries`
  (`dashboard-conversation.js:558`), residency restore, full swap
  (`mergeEntriesRegion`, `dashboard-conversation.js:1380`), and
  `fetchHistoryPage` prepend (`dashboard-conv-navigation.js:428`). Also update
  affected boundaries in dateWork/eviction write phases and reevaluate the
  existing successor after restore/prepend per (6606), before anchor compensation. Use bounded visible-neighbor
  bookkeeping per (6605), not hidden-sibling walks. Coordinate viewer-local
  dates before initial visible paint per (6604). Preserve existing scroll-anchor
  capture/restore (`dashboard-conv-navigation.js:452`, `:467-469`) and honor
  `frontend-authoring.md`: zero new O(N) sweeps per SSE event, read/write
  phase discipline, and anchor-preserving eviction.

### (6591)=a [policy] — Preserve current timestamp visibility

Owner confirmed on 2026-12-22: hide only the duplicate first .wbupdate-bar
on adjacent same-topic continuation cards; do not newly expose per-item
timestamps. Keep original card DOM nodes and existing timestamp metadata
(data-ms in the clock, data-at on the article, and hidden .wbupdate-head)
intact. This clarifies timestamp preservation in (6584) as DOM/data
preservation without changing visual timestamp visibility.

Verified premise: dashboard.tmpl#L547 emits the clock inside the first
topic bar, but dashboard-conversation.css#L301-L302 already hides
.wbupdate-bar > .wbupdate-head with display: none; no hover or compact
reveal exists. Only the no-topic fallback renders a visible .wbupdate-head
outside that bar (dashboard.tmpl#L545). Preserve that fallback.

Rejected: newly exposing visible per-item timestamps on topic/continuation
cards, either through a new metadata line at the continuation body start
or by unhiding .wbupdate-head within .wbupdate-bar. The original option
(a) wording relied on an incorrect visible-clock premise; this corrected
Owner contract governs.

### (6606) [technical] — Reconcile every changed adjacency boundary

Auto-confirmed from the design reviewer autonomous date/eviction issue:
reconcile the changed row and its existing visible successor in the same
write phase as dateWork application, predecessor eviction/spacer insertion,
restore, and history prepend, before anchor compensation. Update both sides
of a stitched seam so predecessor trailing and successor leading radii/gaps
agree. Rejected: limiting reconciliation to insert/restore/swap hooks, which
leaves stale continuation after later date or residency changes.

### (6604) [technical] — Resolve viewer-local dates before first visible paint

Auto-confirmed from the design reviewer autonomous initial-paint issue:
Go continuation flags are provisional across calendar boundaries because
the browser owns viewer-local dates (frontend/src/conv-date-separator.ts#L56-L84).
Coordinate the initial browser date plan and continuation reconciliation
before the conversation first becomes visible; use an initialization-only
pre-paint/reveal barrier if the ordinary scheduled residency pass is too
late. Keep this work bounded to the initially mounted feed; never infer the
viewer date from the server timezone. Rejected: treating Go flags alone as
a flicker-free guarantee or repairing a wrong cross-midnight stitch after
visible paint. This implements the already confirmed first-paint guarantee.

### (6605) [technical] — Maintain bounded visible-neighbor bookkeeping

Auto-confirmed from the design reviewer autonomous constant-time issue:
maintain a bounded index of visible predecessor/successor and breaker state
during existing membership updates, so a continuation lookup is O(1) even
across long invisible runs. Initialize/rebuild once for initial/full swaps
within the mounted residency bound, update incrementally for inserts, removals,
date changes and spacer transitions, and release stale references on teardown.
Per mutation, reconcile only affected boundaries, proportional to changed
rows, with no new O(N) feed scan per SSE event. Rejected: walking hidden
siblings per lookup, which is O(hidden-run length).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

Implementation Conventions rows covering this ticket's paths
(`AGENTS.md:191-205`), copied per convention:

- `ai-docs/manuals/shipped-surface-boundary.md` — covers
  `agents-plugin-tool/` (`AGENTS.md:195`): dashboard templates/JS/CSS ship to
  downstream projects; emitted strings and markup are shipped surface.
- `ai-docs/manuals/release-compatibility.md` — covers
  `agents-plugin-tool/internal/` (`AGENTS.md:199`): this is a T0
  display-only change (decision (6583)); no cross-version surface moves.
- `ai-docs/manuals/performance.md` — covers `agents-plugin-tool/`
  (`AGENTS.md:200`): append-only ring storage; no buffering/coalescing at write
  time; O(1) browser reconciliation only.
- `ai-docs/manuals/testing.md` — covers `agents-plugin-tool/`
  (`AGENTS.md:201`): unified wait criteria for any new/modified tests — Go
  positive waits via `wstestutil.Wait*` (1m local / 3m CI budget), no new
  `time.Sleep`/`time.After`/raw timers/`context.WithTimeout` waits; negative
  checks via causal barrier or `// testwait:allow-negative <reason>`;
  browser tests via condition-based waits and inherited harness defaults.
- `ai-docs/manuals/dashboard-style.md` — covers
  `agents-plugin-tool/internal/wsdashboard/assets/` (`AGENTS.md:203`): tonal
  surface tokens for the flush stitch; no ad-hoc colors/radius.
- `ai-docs/manuals/frontend-authoring.md` — covers
  `agents-plugin-tool/internal/wsdashboard/assets/` (`AGENTS.md:204`): bounded
  residency, read/write phase discipline, no O(N) sweeps per SSE event,
  anchor-preserving eviction/restore.
- `ai-docs/manuals/live-ui-workflow.md` — covers
  `agents-plugin-tool/internal/wsdashboard/assets/` (`AGENTS.md:205`):
  FE-first live-source workflow for dashboard UI changes.

Manuals in the same table that do **NOT** match this ticket's paths and are
therefore not copied: `skill-authoring.md` (`AGENTS.md:196`, no
skills/playbooks/rsrc edits), `wsflow-mirroring.md` (`AGENTS.md:197`, no
`agents-plugin-wsflow/` edits), `ws-mcp.md` (`AGENTS.md:198`, no
`internal/mcp/` edits), `config-settings-ui.md` (`AGENTS.md:202`, no config
registry/settings edits).

Hard invariants:

- 1-entry=1-DOM-node: never move rows between cards or delete a card node.
- Same-update-only `wbupdate-pair` pairing (`conversation_presentation.go:314-322`)
  and its test contract stay byte-for-byte intact.
- No ring-format, MCP/wire-schema, or whiteboard-transaction changes (T0).

## Prior Art

- `projectDoFragments` (`conversation_do_fragments.go:41`): adjacent-run
  presentation projection over the retained ring, computed in place before
  rendering; only the head owns suffix-dependent aggregates, so growing a run
  invalidates only its cached HTML (`conversation_do_fragments.go:10-12`) — the
  model for a presentation-only continuation flag, and the reason the flag
  must join `entryCacheKey`.
- `collapseBoardNudges` (`conversation_mail_wake.go:156`): adjacent-run
  collapse in the same pass; a peer ends the run (`conversation_mail_wake.go:177-178`)
  and a page boundary must not infer a batch (`conversation_mail_wake.go:155`)
  — the precedent for breaker semantics and for not inventing continuity
  across a history page boundary.
- `MailWakeSuppressed` (`entry_cache.go:55`, rendered hidden at
  `dashboard.tmpl:536`): precedent for a presentation bit that changes an
  entry's HTML and therefore belongs in `entryCacheKey`, and for a truly
  invisible record that must not break adjacency.
- `dashboard-wbupdate.tmpl:6-13`: `wbupdatepair`/`wbupdatepairbar`/
  `wbupdatereply` templates composing the same-update pair inside one card —
  untouched by this ticket.

## Prior Decisions

- 24530395fd71 (2026-12-12, commit): "Retire clone/observer folding entirely instead of retaining dead compatibility functions; ENTRY_CAP=150 and AU_ROW_BUDGET=120 remain." — bearing: constrains
- 261222-feat-convo-wbupdate-pair-no-collapse (2026-12-22, commit): "261222-feat-convo-wbupdate-pair-no-collapse" — bearing: constrains
- db33b40f0a4f (2026-11-27, commit): "Eliminate 4.6-6.1s UI freezes from O(cards * virtualStore) DOM rescans in wbUpdateQueryBoard via WeakMap/generation-indexed O(1) lookups and swap() batch coalescing (P0-1, P0-2)." — bearing: constrains
- 261209-feat-wb-reply-panel-pairing (2026-12-09, commit): "Pairing is decided in presentation (conversationEffectTopic.pairReplies) from the committed forEntry pin only: never from current board text, and never across topics (decisions 3047-3049)." — bearing: constrains
- b55dccfa86e5 (2026-12-02, commit): "Merge consecutive same-topic whiteboard update card coalescing (commit 2590e9865, owner decisions (2040)=a and (2041)=b) into develop per owner auto-merge policy (76)=ok." — bearing: constrains

Prior ticket statuses: all three frontmatter related tickets are done
(point-resolved 2026-12-22); none is a hard landing prerequisite. Rationale
discovery used six path/title/site calls, followed by bounded reads of known
commits 2590e9865, b55dccfa86e5, and 24530395fd and the full chronological
stream ticket. Broader discovery was byte-truncated; the named historical
coalescing precedent is resolved below.

Historical coalescer: 2590e9865 (merged by b55dccfa86e5) implemented
whiteboard-only clone cards with exact ordered-topic signatures, transparent
silent/foldable rows, and merged cards above folded turns under confirmed
(2040)=a / (2041)=b (commit AI Context). It was removed by 24530395fd under
confirmed (3635)=a / (3636)=a: unified chronological rendering rejects
whiteboard-only folding and clones (ai-docs/tickets/.done/261212-feat-chat-panel-chronological-stream-and-sumi-rework.md#L23-L27,
#L215-L218). Thus it is historical, not an active reuse point or a reason to
restore its folding semantics. Bounded current-tree search of dashboard
assets finds no wbMergeSync/wbMergeOff implementation. Surviving obsolete
coalescing CSS is [data-wb-merged="1"] in
agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-turns.css#L280-L281;
it has no current JS producer. The retained regression suite now asserts no
merged clones/attributes and preserves chronological originals
(agents-plugin-tool/internal/wsdashboard/testdata/wbupdate-coalescing.test.cjs#L23-L34).
This ticket retains keyed originals and breaks on visible turns, so it does
not restore the retired clone/fold contract. No prior decision is superseded
by this factual note.

Timestamp visibility was verified in the worktree and settled by (6591):
the topic clock already exists as hidden metadata, so suppressing its parent
bar needs no new visible timestamp placement.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names pageview_conversation.go, entry_cache.go, dashboard.tmpl, CSS and three JS files under agents-plugin-tool/internal/wsdashboard/ |
| scope.surface | internal | Dashboard presentation and assets; no MCP or ring-format change under decision 6583 |
| scope.new_public_symbol | no | Phase 1 adds presentation metadata; no exported API requested |
| scope.new_type_contract | yes | Phase 1 adds a continuation flag to ConvEntry presentation and entryCacheKey plus Go-template-browser marker agreement |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/conversation_reply_pair_test.go; asset_source_test.go; targeted browser harnesses |
| complexity.reuse_points | confirmed | pageview_conversation.go#L145-L147; entry_cache.go#L50-L55; dashboard-conversation.js#L558; dashboard-conv-navigation.js#L428 |
| complexity.side_effect_risk | moderate | Header removal changes geometry across live inserts, history prepend and residency restore |
| risk.correctness | high | Date headers, hidden records and cached restoration must agree with server continuation flags |
| risk.fit | moderate | Confirmed neighbor-only approach fits existing projection seam; (6591) preserves hidden timestamp metadata |
| risk.test | moderate | Existing pair regression is named, but new continuation and lifecycle cases still need targeted coverage |
| risk.security_or_contract | moderate | Preserve per-entry identity, jumps, diagnostics and same-update pairing across markup and browser cache |

## Phases

### Phase 1: Adjacent same-topic continuation (Go flag + template/CSS + O(1) JS fix-up)

Behavior:

1. Go presentation pass (alongside `pageview_conversation.go:145-147`) marks a
   visible whiteboard card as continuation when the immediately preceding
   visible entry (skipping only truly invisible records) is a whiteboard card
   whose last topic key equals this card's first topic key. Breakers per
   decision (6584): any visible non-wbupdate entry, date header, `RingTurn`,
   diagnostics-only/empty-topic card. The bit participates in `entryCacheKey`.
2. `dashboard.tmpl:547` suppresses the first topic's `.wbupdate-bar` on a
   continuation card and marks the article/section per codebase convention
   (e.g. `data-wb-cont="1"` / `.wbupdate-cont`); CSS in
   `dashboard-conversation.css:293,298-304` (and the compact override at
   `dashboard-compact.css:341` if needed) stitches the pair flush using
   `dashboard-style.md` tonal tokens. Per-entry diagnostics, timestamps, and
   jump links remain. Timestamp metadata remains in the original article and
   hidden clock nodes per (6591); topic/continuation clocks stay invisible,
   with no new timestamp row and no change to visible no-topic fallback clocks.
3. Browser JS reconciles only immediate visible neighbors in O(1) at
   `mergeEntries` (`dashboard-conversation.js:558`), residency restore
   (`dashboard-conversation.js:1222-1246`), full swap
   (`mergeEntriesRegion`, `dashboard-conversation.js:1380`), and history
   prepend (`fetchHistoryPage`, `dashboard-conv-navigation.js:428`), inside the
   existing anchor capture/restore. Date-header insertion (`convoDatePlan`,
   `dashboard-conversation.js:759`) remains a breaker. Apply (6606) within
   dateWork/eviction writes (`:1185-1246`) and before anchor compensation
   (`:1252-1265`); restore/prepend reevaluate the existing successor as well
   as arriving rows. Maintain (6605) bounded visible-neighbor/breaker state
   during membership changes; no traversal of hidden runs per lookup.
   Initialize viewer-local date separators and continuations together before
   first visible feed paint per (6604). Initial/full-swap setup may process
   the bounded mounted feed once; live mutation work scales with changed rows.
4. Assets regenerate through the normal pipeline
   (`scripts/generate-package-assets.py`, guarded by `asset_source_test.go`
   and `internal/frontendcontract`) so shipped assets match sources.

Deferred scope: cross-record reply+panel pairing (decision (6579)=b) is future
work; ring-level coalescing and DOM node-moving merges are rejected outright.

Verification (targeted only; no unfiltered browser suite, per
`frontend-fast-verify-policy`):

- Go: `go test ./internal/wsdashboard -run 'TestConversationReplyPairLaterTurnShowsResolvedChip|TestConversation.*Whiteboard|TestConversation.*WbUpdate' -count=1`
  (run from `agents-plugin-tool/`; confirm exact test names when authoring).
  The preserved pair test must pass unmodified.
- Go contract/asset gates:
  `go test ./internal/wsdashboard -run TestDashboardAssetSourceAssembly -count=1` and
  `go test ./internal/frontendcontract -count=1`, after regenerating assets
  with `python3 scripts/generate-package-assets.py` (from `agents-plugin-tool/`;
  assembly test: `agents-plugin-tool/internal/wsdashboard/asset_source_test.go#L40-L71`).
- Frontend fast gates (from `agents-plugin-tool/`, where applicable):
  `node frontend/build.mjs --install` and
  `npm run --prefix frontend verify`.
- Browser: targeted only —
  `go test -tags browser ./internal/wsdashboard -run <specific-test> -count=1`
  for the live repros below; never the unfiltered browser suite.
- Cases covered by Go and/or browser tests: consecutive same-topic sidecar
  records; topic change A→B→A (no stitch across the B card); multi-topic
  record seam (last-topic/first-topic only); non-wb breakers (user message,
  assistant reply, date header, turnline); invisible pass-through (usage-only
  tool entry, hidden mail-wake span); label rename under the same topic key
  (still stitches); empty/diagnostics-only card (no merge, no suppression);
  live SSE append; history prepend boundary + spacer restore; preserved
  `TestConversationReplyPairLaterTurnShowsResolvedChip`.
- New/modified tests follow `testing.md` unified wait criteria (no new
  `time.Sleep`/`time.After`/raw timers or fixed browser sleeps) and run in
  isolation via a single `-run` filter.

- Timestamp regression: topic/continuation clock nodes and data-ms/data-at
  remain attached to their original entry, with computed visibility hidden
  in normal/compact and light/dark modes; no-topic fallback clocks retain
  their existing visible behavior.

- Lifecycle regressions: dateWork adds/removes a local-date separator after
  insertion; predecessor eviction creates a spacer breaker; restoration and
  history prepend update an already-mounted successor; both seam sides reset.
  Verify anchor stability after these writes, including compact layout.
- First-paint regression: two same-topic records straddling viewer-local
  midnight in timezones differing from the server never paint as one joined
  block; an ordinary same-day pair first paints stitched.
- Complexity regression: long invisible runs have constant-time neighbor
  lookup through bounded bookkeeping; repeated SSE membership changes and
  teardown do not retain removed nodes or trigger a new full-feed scan.

### Result (d9be74b) - 2026-12-22

Implemented visual continuation in `d9be74b`, with reviewed boundary repairs
in `9bccef1` and `42a85c4`. The Go projection and entry-cache bits supply
leading/trailing hints; the template and tonal CSS join adjacent same-topic
cards while retaining original entry nodes, timestamps, diagnostics and jumps.
Same-update-only reply/panel pairing remains unchanged (T0).

The browser maintains visible-only linked neighbors with a bounded skip index:
seam lookup and writes are O(1), arbitrary membership changes are expected
O(log V), and steady-state tail appends avoid feed scans or array shifts.
Initialization resolves viewer-local dates before reveal. Insertions, date
writes, history prepend, spacer eviction/restoration and teardown reconcile
changed boundaries and release stale references through the existing lifecycle.

Review repairs exclude spacer timestamps from resident date ownership and
update both seam sides before history anchor restoration. Residency anchoring
now measures the whiteboard reading body so exposing a topic bar or date
header does not move that content. Focused regressions reproduced the original
header/seam failures and a 37px body jump before fixing them. Browser setup
uses the standard Playwright resolver and no shared screenshot output.

Verification (final changed inputs; zero warnings):

- `node --test frontend/src/conv-continuation.test.ts internal/wsdashboard/testdata/conversation-date-separator.test.cjs internal/wsdashboard/testdata/conversation-residency.test.cjs`: 35 passed, no skips.
- `go test ./internal/frontendcontract -count=1`: passed.
- `go test ./internal/wsdashboard -run "TestDashboardAssetSourceAssembly|TestConversationReplyPairLaterTurnShowsResolvedChip|TestConversation.*Whiteboard|TestConversation.*WbUpdate" -count=1`: passed; preserved pair regression is unmodified.
- `go test ./internal/wstestutil -run "TestTestwaitRatchet|TestWindowsTestStaticGuards|TestPlaywrightResolutionGuard" -count=1`: passed.
- `python3 scripts/generate-package-assets.py --check` and `git diff --check`: passed.
- `go test -tags browser ./internal/wsdashboard -run TestConversationWhiteboardContinuationBrowser -count=1 -v`: passed, no skips; eight timezone/layout/theme combinations show 0px seam gaps. Normal/compact dark-mode eviction preserves the identified reading body at 0px drift and requires the surviving date header; cached restoration repairs successor seams.
- Initial frontend build, TypeScript typecheck and `npm run --prefix frontend verify`: passed; the latter reported six unrelated opt-in browser skips and zero warnings. Their TypeScript/build inputs were unchanged by review repairs.

Full four-lens large review completed over cumulative candidate
`e61261c179f0cfa7036b71b70379c8dc7cda25c6..42a85c4aca76788e3b56d1be64584bebc6bd33a7`.
Round 1 covered `e61261c..d9be74b`; fresh Round 2 covered finding closure and
repair regressions in `d9be74b..42a85c4`. All Critical/Important items are
closed, all four final receipts are clean and independently read-only, and no
reviewer emitted an escalation. Minor notes remain about helper/predicate
deduplication, one dead test assignment, and broader real-history/cached-restore
geometry coverage; immediate prepend seam ordering is now asserted.

Omitted: unfiltered browser/backend race suites per the targeted frontend test
strategy. The active daemon live-source slot was reserved by the lead under
(6602); isolated product-source Chromium verification was used instead. No
approved visual reference was attached. No new storage, MCP, transaction or
cross-record pairing behavior was introduced.

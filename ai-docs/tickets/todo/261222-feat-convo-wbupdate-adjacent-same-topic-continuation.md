---
title: 대화 피드 인접 동일 토픽 화이트보드 카드 연속 결합(중복 헤더 숨김·경계 보정)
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
  `dashboard-conversation.js:848` `convoEntrySpacer` and spacer restore around
  `dashboard-conversation.js:1038-1097`, `dashboard-conversation.js:1380`
  `mergeEntriesRegion` (full swap at `:1410/:1437`); history prepend at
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
real-time progressive streaming, and is flicker-free on SSR paint.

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
  diagnostics, timestamps, jump links, or residency restore fidelity.
- **Cache & O(1) FE boundary reconciliation:** include the continuation bit in
  `entryCacheKey` (`entry_cache.go:50`, precedent `MailWakeSuppressed` at
  `entry_cache.go:55`). In browser JS reconcile ONLY immediate visible
  neighbors in O(1) at the existing hooks — `mergeEntries`
  (`dashboard-conversation.js:558`), residency restore, full swap
  (`mergeEntriesRegion`, `dashboard-conversation.js:1380`), and
  `fetchHistoryPage` prepend (`dashboard-conv-navigation.js:428`) — inside the
  existing scroll-anchor capture/restore (`dashboard-conv-navigation.js:452`,
  `:467-469`), honoring `frontend-authoring.md` (zero O(N) sweeps per SSE
  event, read/write phase discipline, anchor-preserving eviction).

## Constraints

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
   jump links remain.
3. Browser JS reconciles only immediate visible neighbors in O(1) at
   `mergeEntries` (`dashboard-conversation.js:558`), residency restore
   (`dashboard-conversation.js:1038-1097`), full swap
   (`mergeEntriesRegion`, `dashboard-conversation.js:1380`), and history
   prepend (`fetchHistoryPage`, `dashboard-conv-navigation.js:428`), inside the
   existing anchor capture/restore. Date-header insertion (`convoDatePlan`,
   `dashboard-conversation.js:759`) remains a breaker.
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
  `go test ./internal/wsdashboard -run TestAssetSource -count=1` and
  `go test ./internal/frontendcontract -count=1`, after regenerating assets
  with `python3 scripts/generate-package-assets.py`.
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

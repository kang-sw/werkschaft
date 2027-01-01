---
title: 화이트보드 열린 토픽 순서 고정 (자동 끌어올림 제거 · 생성/재오픈 시에만 상단 배치)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 5f4d3a76c1c3cb60
sage-review-completeness-reviewed: 5f4d3a76c1c3cb60
promoted: 2027-01-01
completed: 2027-01-01
---

# Stabilize Whiteboard Open Topic Order (Remove Auto-Bump; Top on Creation or Reopen Only)

## Background

Today, whiteboard topic ordering automatically bumps an open topic to the top whenever almost any activity occurs (adding/editing/answering items, replies, panels, logs, body/recap edits, state/waiting_on changes, agent links, or nudges). Both server view builders (`agents-plugin-tool/internal/wswhiteboard/view_build.go` and `history_view.go`) sort open topics by descending `UpdatedMs` / activity / `bumpRank`, and the client toolbar/swap script (`agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar-swap.js`) reads `.tbar time.tago[data-at]` when weaving cards into existing server topic order and re-seating undocked topics (`cards-toolbar-swap.js:213-237,348-361`).

When multiple topics are active in parallel, constant auto-bumping causes topics to jump unpredictably and breaks spatial memory. Owner confirmed (`(10906)=a`, `(10908)=a` on whiteboard topic `wb-topic-order-and-rail-hover-270101`) that open topics must keep stable creation/reopen order — moving to the top **only** when newly created or reopened from closed — while keeping closed idle topics partitioned at the bottom and preserving existing browser-local pinning (`.tpin`) without adding a new server-persisted Bump button. The later confirmed (10934)/(10935) refinements define the client coordinate split and sole legacy first-entry exception.

## Decisions

- **Remove all update-triggered auto-bump for open topics (`(10906)=a`; supersedes `d22ba78c3a` recency/bump-priority display ordering):** Open topics never change position due to item adds/edits/answers, replies, panels, logs, body/recap edits, state/waiting_on updates, agent links, or nudges. They move to the top of the open partition when newly created or reopened from a closed state (newest creation or reopen first), subject to the explicitly approved one-time legacy first-entry exception in (10935).
- **Preserve closed-topic bottom partition (`(10906)=a`):** Closed idle topics remain separated below open topics in reverse close order (`ClosedTopics`, matching existing `view_build.go:258-272` and `history_view.go:100-113`).
- **Keep browser-local `.tpin` only; no new server Bump button (`(10906)=a`):** Existing browser-local pin/gallery-docking (`.tpin`) remains untouched. Rejected: adding a new server-persisted manual Bump-to-top button/route backed by an append-only system entry (T0/T1).
- **Independent ticket separated from `#bdial` hover UI (`(10908)=a`):** Keep Part 2 files (`dashboard-board-dial.js` / `dashboard-gallery-dock.css`) outside this ticket so ordering lands independently; no Part 2 branch/diff was supplied for an actual overlap comparison.
- **Strict T0 transparent compatibility vs `v0.57.1` (auto-confirmed technical default):** Derive open-topic display order strictly from existing persisted whiteboard data — `max(first_entry_seq, last_reopen_entry_seq)` descending, derived from numeric durable `eN` IDs rather than display-only `Entry.Seq`, with legacy fallback for entry-less/item-only topics and accepted closed-to-open activity via `reopenWithEvent` (`entries.go:151-161`). These are derived values, not existing persisted fields; the earliest retained entry alone does not prove universal original creation chronology — and bump the regenerable display cache version (`board_db_display.go:11-25`). Zero new durable store fields, MCP args, or event schemas are added; old binaries continue reading and writing stores without degradation or data loss. Rejected: adding a persisted `order_seq` field on `State`/`TopicDoc` (unnecessary T1/T2 risk).
- **Decouple display order from recency metadata (auto-confirmed technical default):** Keep `TopicDoc.Changed`, `RecapChanged`, `Recency()`, `TopicView.UpdatedMs`, and rendered `time.tago[data-at]` intact for human-readable last-updated display and non-UI consumers (`board_index`, `whiteboard.query`, stale-nudge, `recap_topic_test.go:101-107`). Unify the duplicated open/closed topic comparators across `view_build.go` and `history_view.go` into one shared helper and retire the obsolete `bumpRank` ladder (`view_build.go:417-457`) if no other caller remains.
- **(10934) Split client sequence and time coordinates (Owner confirmed option a, 2027-01-01; renumbered from 10915):** Supersedes the original single-numeric-axis client default. Emit `data-order-seq` and `data-order-at` on topic sections. Use durable-entry sequence for server order, undock seating, and hand-move lapse; retain epoch-ms `topicAt`, `Card.at`, card interleaving, `headTime`, and drag interpolation using the immutable winning creation/reopen entry time. Preserve `localStorage` shape, pins, folds, gallery, and `cards[].at`. Accept one-time lapse of pre-upgrade unpinned topic hand-moves on upgrade and rollback because saved `topics[].b` changes from UpdatedMs to sequence. Under backward clock skew, topic sequence order remains canonical while card interleaving follows immutable times deterministically. Rejected: option b, a new card-versus-topic placement rule; option c, migrating card positions to topic-key/rank anchors; mutating displayed `time.tago[data-at]` to ordering time.
- **(10935) Legacy first-entry exception (Owner confirmed option a, 2027-01-01; renumbered from 10921):** A legacy entry-less/item-only topic may move once from the fallback tier to the positive-entry tier when its first durable entry appears on an ordinary update, then stays stable until reopen. This is the sole approved ordinary-update exception to (10906). Earliest retained entry time approximates original creation for legacy data; universal original creation chronology is unavailable. Preserve no-new-durable-fields and T0. Rejected: option b, reopening the persistence contract to add origin tracking; inferring origin from mutable Changed marks or incomparable Item.ID/EntrySeq counters.

- **(10916) Full-history order facts and projection invalidation (auto-confirmed technical reviewer fix):** Compute derived ordering scalars during `collectTopicFactsFromFold` in `topic_facts.go:371-438`, carry them through `topicFacts`, `TopicView`, and `selectTopicFacts` (`projection_facts.go:6-46`), and include them in topic-shell dependencies (`board_node_keys.go:180-186`), `revisionHasher.topic` (`revision_hash.go:187-223`), and mounted-root recovery (`frontend/src/board-json/patch.ts:425`). Rebuild derived summaries by bumping `summaryFormat` from 10 to 11. Rejected: computing from tail-only view entries or metadata with stripped history (`board_db_display.go:101-108`).
- **(10917) Separate legacy and durable-entry coordinates (auto-confirmed technical reviewer fix; legacy transition settled under (10935)):** Derive `first_entry_seq` from numeric IDs across all durable entries, including system entries, never `renderableEntry` alone or display-only `Entry.Seq`. Keep positive durable-entry keys and entry-less fallback coordinates in separate comparator tuple components; do not compare `Item.ID` or slice indices directly against `eN`. Within the entry-less tier use earliest item ID, stored topic first-set order, then name as deterministic tie-breakers. Rejected: mixing independent item/entry counters in one numeric key.
- **(10918) Audit existing drag code (auto-confirmed factual reviewer fix):** `cards-drag.js` is active, bundled in `cards.js` (`pages.go:569`, `asset_source_test.go:51`) and bound from `cards-mount.js:620`; include `eff()` / `drop()` (`cards-drag.js:4-28`) in the ordering-coordinate audit. Rejected: treating this active script as retired.
- **(10919) Preserve regression purpose while updating fixtures (auto-confirmed technical reviewer fix):** Change the `?rise=1` fixture (`board_hold_pill_browser_test.go:283-295`) to an accepted creation/reopen operation rather than mutating `Changed`, preserving the held-order release assertions. Update exact topic opening-tag expectations (`topic_header_test.go:220-223`) for any added shell attributes. Rejected: deleting held-order or exact-markup coverage.
- **(10920) Missing or malformed sequence attribute (auto-confirmed technical reviewer fix):** When a prospective dedicated sequence attribute is absent or invalid, preserve existing server topic DOM order for sequence-based seating/claim decisions instead of coercing it to a valid zero sequence and silently moving a topic. The epoch-time fallback is settled under (10934): absent `data-order-at` yields 0 on the existing epoch-ms card axis. Rejected: interpreting malformed data as a valid new sequence.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- **Compatibility tier:** **T0 transparent** relative to `v0.57.1` (`ai-docs/manuals/release-compatibility.md`). No MCP schema, `/mcp` hello, durable store schema, or wire-breaking change; regenerable display cache (`board_db_display.go`) rebuilds cleanly via version bump.
- **Applicable manuals:**
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/` — unified waits `wstestutil.Wait*`, condition-based Playwright waits, no new raw sleeps or ratchet baselines)
  - `ai-docs/manuals/frontend-authoring.md` (`agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/live-ui-workflow.md` (`agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
- **Orthogonal contracts to preserve:**
  - `TopicDoc.Recency()` metadata contract (`recap_topic_test.go:101-107`) and non-UI consumers (`board_index`, `whiteboard.query`, stale-nudge).
  - Ticket-metadata no-op and closed-state immutability (`topic_tickets_test.go:102-135`).
  - M30 `boardOrderMorph` retained-node/collapsed-height preservation (`dashboard-board-staging-keep.js:357-377`, `board-snap-deck-p4.browser.cjs:1032-1041`), `boardReadingClamp` anchor/sticky-footer geometry (`dashboard-board-anchor.js:171-176,227-235`, `board-json-anchor.browser.cjs:300-306`), and canonical order reconciliation (`board-order.test.cjs:59-99`).
  - Browser-local `.tpin` pinning and gallery docking (`cards-unit.js:231-233`).
- **Zero overlap with Part 2:** Do not modify `dashboard-board-dial.js` or `dashboard-gallery-dock.css` (owned by separate Part 2 `#bdial` hover UI work).
- **Reopen path facts:** Accepted content/item activity calls `reopenWithEvent`, which removes a close mark and appends the existing `Topic reopened.` system entry (`entries.go:151-161`); the state command rejects closed/unknown topics (`topic_state.go:389`). `store.go:623-634` only removes an empty/no-item topic, and `topics.go:251-274` clears stale destination close state before transferring source state on rename; neither is evidence of a surviving topic reopening. Preserve cleanup/adoption semantics and quiet metadata behavior.
- **Legacy entry-less / item-only topics:** Topics predating entries (or created without renderable entries) must have a deterministic fallback order key (e.g., earliest item/stored topic order) and never sort unpredictably or panic.
- **Out of scope:** Manual server-persisted Bump-to-top button/route, adding a new drag-reorder feature, and `#bdial` hover full-title expansion. Existing active drag behavior in `cards-drag.js` remains part of the client coordinate audit; preserve its current card/topic movement semantics.

## Prior Decisions

- 261231-feat-wb-topic-always-footer-latest-jump (2027-01-01, Result e93d1e0534): "T0 against v0.57.1. The existing hashed topic shell carries the optional attribute." — bearing: constrains
- bc700d43b8 (2026-12-31, commit): "Use the existing RFC3339Nano timestamp and numeric durable-entry tie-break convention." — bearing: supports
- d22ba78c3a (2026-11-12, commit): "Recency stays the primary key; among topics whose latest activity is the same update, a new open policy question ranks first" — bearing: contradiction-candidate; superseded by Owner decisions (10906)=a and (10908)=a for display ordering only
- cca49a60a7 (2026-11-10, commit): "Topic order is first-item-added (body-only topics after, in body order); items stay in ID order." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names server comparators, card scripts, rendered topic shell, frontend recovery, and existing tests. |
| scope.surface | cross-module | agents-plugin-tool/internal/wswhiteboard/board_projection.go#L65-L88; agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-json-apply.js#L1-L18 |
| scope.new_public_symbol | yes | Decision 10916 adds derived scalar fields to TopicView for rendered ordering; existing exported view type: agents-plugin-tool/internal/wswhiteboard/view.go#L136-L240. |
| scope.new_type_contract | yes | Phase 1 adds an internal topic order attribute; current shell: agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl#L41; recovery: agents-plugin-tool/frontend/src/board-json/patch.ts#L412-L438. |
| scope.test_surface | existing | Existing view_test.go, entries_test.go, topics_test.go, board_db_display_test.go, cards_browser_test.go, cards_contracts_1_test.go, and board-live-topics.browser.cjs cover these surfaces. |
| complexity.reuse_points | confirmed | Duplicated bumpRank callers: agents-plugin-tool/internal/wswhiteboard/view_build.go#L237-L257; history_view.go#L61-L99. Durable eN IDs and reopen marker: entries.go#L134-L161. |
| complexity.side_effect_risk | moderate | Card claim/release/seat and canonical order share timestamp keys: agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar-swap.js#L281-L361; cards-unit.js#L262-L314. |
| risk.correctness | moderate | Universal legacy creation chronology is not stored; cleanup and rename differ from surviving reopen: agents-plugin-tool/internal/wswhiteboard/store.go#L623-L654; topics.go#L251-L274; entries.go#L151-L161. |
| risk.fit | moderate | Stable ordering coexists with local pinning and held reading order: agents-plugin-tool/internal/wsdashboard/assets/cards-unit.js#L231-L240; dashboard-board-staging-keep.js#L355-L377. |
| risk.test | moderate | Update-rise assertions must change while frozen reading and pin contracts stay covered: agents-plugin-tool/internal/wsdashboard/cards_contracts_1_test.go#L218-L307; testdata/board-live-topics.browser.cjs#L74-L117. |
| risk.security_or_contract | moderate | T0 preserves durable data and recency consumers, invalidating a derived cache: agents-plugin-tool/internal/wswhiteboard/board_db_display.go#L11-L25; board_index.go#L233-L265; query_entries.go#L478-L507; nudge.go#L72-L115. |

## Phases

### Phase 1: Decouple Display Order from Recency Across Server & Client

#### Goals
1. **Server topic ordering (`agents-plugin-tool/internal/wswhiteboard/`):**
   - Replace the duplicated recency/`bumpRank` comparators in `view_build.go:237-257` and `history_view.go:61-99` with a single shared comparator ordering open topics by descending creation/reopen order key (`max(first_entry_seq, last_reopen_entry_seq)` derived from durable `eN` IDs, with positive-entry topics ahead of the entry-less tier, then the deterministic fallback in (10917) and approved legacy transition in (10935)), preserving the existing closed-tail partition (`view_build.go:258-272`, `history_view.go:100-113`, reverse `ClosedTopics` order).
   - Verify accepted closed-to-open activity through `reopenWithEvent` (`entries.go:151-161`; callers in `store_apply.go:532`, `store_commands.go:268,323`, `reply.go:77`, `entries.go:409,449`) so a surviving reopened topic establishes a new top-of-open order boundary. Preserve empty-topic cleanup (`store.go:623-634`), rename/adoption close-state transfer (`topics.go:251-274`), closed-state-command rejection (`topic_state.go:389`), and ticket-metadata no-op rules (`topics.go:84-94`).
   - Keep `TopicView.UpdatedMs`, `TopicDoc.Recency()`, and existing `UpdatedAt` / `ActivityAt` recency folding in `topic_facts.go:371-414` intact for display age and non-UI consumers while extending the derived facts with ordering scalars; retire the unused `bumpRank` ladder (`view_build.go:417-457`) if no remaining callers exist.
   - Compute `OrderSeq = max(first numeric durable eN across all entries, last reopen eN)` and `OrderAt` from that same winning entry's immutable `Entry.At`; when there are no entries use sequence 0 and empty time. Parse RFC3339Nano UTC time into `OrderMs` for rendering. Cache these whole-history ordering scalars in `topic_facts.go:371-438`, carry them by value through `projection_facts.go:6-46` and into `TopicView`, and bump `summaryFormat` 10 to 11 (`board_db_display.go:11-25`). Do not derive creation/reopen keys from tail-only view entries or `boardMetadata`, which strips entries (`board_db_display.go:101-108`). Rebuild parity must cover both view builders.
   - When `OrderSeq > 0`, emit `data-order-seq` and `data-order-at` from `OrderSeq` and epoch-ms `OrderMs` on `page.tmpl:41`; omit both for entry-less topics. Keep `time.tago[data-at]` unchanged. Include both scalars in `board_node_keys.go:180-186` topic-shell dependencies, `revision_hash.go:187-223` topic revision hashing, and `frontend/src/board-json/patch.ts:425` recovery allowlist.
2. **Client card seating & live swap (`agents-plugin-tool/internal/wsdashboard/assets/`):**
   - Keep `topicAt(n)` in epoch milliseconds, reading `data-order-at` instead of `.tbar time.tago[data-at]`; return null for non-open nodes and 0 when the time attribute is absent. Keep `Card.at`, `headTime()`, `order()` card interleaving, `openBefore()`, `eff()`, and `drop()` on the existing epoch-ms axis. `order()` preserves relative server base-topic order even under backward wall-clock skew.
   - Add `topicOrderSeq(n)` for `data-order-seq`, returning null when missing or invalid. `seat()` uses sequence to restore canonical topic order; when either sequence is unavailable preserve existing server topic DOM order. `claim()` and hand-move snapshots use sequence in `r.bar` / `topics[].b` so ordinary timestamp updates never release a hand-move, while reopen, close, or removal does. Audit `cards-toolbar-swap.js:213-237,270-289,311-361`, `cards-unit.js:262-276,303-314`, and active `cards-drag.js:4-28` together.
   - Preserve existing localStorage shape, pins, folds, gallery pages, and `cards[].at`; cover the approved one-time pre-upgrade unpinned hand-move lapse on upgrade/rollback under (10934).
   - Verify JSON board rendering (`frontend/src/board-json.ts`, `dashboard-board-staging-keep.js`) follows server canonical topic order cleanly without regressions to `boardOrderMorph` or `boardReadingClamp`. Existing JSON `topic_order` follows `view.Topics` (`board_projection.go:65-88`, `board_json.go:98-123`); include both `data-order-seq` and `data-order-at` in mounted-root recovery (`frontend/src/board-json/patch.ts:425`).
3. **Tests & verification:**
   - Rewrite legacy bump-on-update assertions to test creation/reopen stability:
     - `agents-plugin-tool/internal/wswhiteboard/view_test.go:40-73` (`TestTopicsOrderByRecency`), `:84-108` (`TestSameUpdateTopicsOrderByBumpReason`), `:110-121` (`TestSameUpdateReaskRanksAsItsClassAdd`), `:123-144` (line 143 body-update bump check; retain Quiet/content checks)
     - `agents-plugin-tool/internal/wswhiteboard/store_test.go:804-825` (`TestBuildViewTopicOrder`)
     - `agents-plugin-tool/internal/wswhiteboard/check_test.go:253-257` (`bumpRank` test — remove or update per ladder retirement)
     - `agents-plugin-tool/internal/wsdashboard/cards_browser_test.go:69-107` (`TestBoardCardPlacement`) and `cards_contracts_1_test.go:218-307` (`TestBoardTopicPins`), retaining pin/dock and hand-move contracts
     - `agents-plugin-tool/internal/wsdashboard/board_hold_pill_browser_test.go:26-36, 267-300` (`TestBoardLiveOrderBrowser`) and `agents-plugin-tool/internal/wsdashboard/testdata/board-live-topics.browser.cjs:74-86, 113-117`
   - Update the `?rise=1` held-order fixture in `board_hold_pill_browser_test.go:283-295` to perform real accepted creation/reopen rather than changing `TopicDoc.Changed`; update exact opening-tag expectations in `topic_header_test.go:220-223`.
   - Add targeted unit and browser coverage for:
     - Open entry-bearing topic stays in place across ask/answer/patch/reply/panel/log/body/recap/state/waiting_on/relate/nudge updates (both server view/history and live browser DOM); separately test the approved one-time legacy first-entry transition (10935) and subsequent stability.
     - Newly created topic appears at top of open partition.
     - Closing a topic moves it to the closed bottom partition; reopening through accepted activity moves it to the top of the open partition.
     - Legacy entry-less / item-only topic deterministic ordering and display-cache rebuild parity (`TestBoardDBDisplaySummaryRebuildCompatibility`, `board_db_display_test.go:184-260`). Distinguish numeric durable IDs from render-batch `Entry.Seq`; cover cleanup and rename/adoption close-state preservation (`entries_test.go:393-452`, `topics_test.go:39-64`).
     - Client `cards-toolbar-swap.js` undock/re-seat uses the settled dedicated order coordinate rather than last-update time; cover missing/malformed sequence attributes without inventing a zero sequence or reordering server topic DOM.
     - Card interleaving stays on the epoch-ms axis with sequence-canonical topics under equal times/backward clock skew; pre-upgrade unpinned hand-moves lapse once on upgrade/rollback while pins/folds/gallery/cards[].at remain preserved.
     - Full-history order fact survives a tail that omits the original creation/reopen entry; shell dependency hashes, revision hashes, cold/warm cache rebuilding, and mounted-root recovery refresh every settled ordering attribute.
   - Confirm orthogonal regression suites stay green (`recap_topic_test.go`, `topic_tickets_test.go`, `board-order.test.cjs`, `board-snap-deck-p4.browser.cjs`, `board-json-anchor.browser.cjs`, plus `go test -race ./internal/wswhiteboard/...`, targeted `./internal/wsdashboard` Go + browser tests, and frontend/package asset checks if applicable).

### Result (f90795cc4b) - 2027-01-01

Open topics keep their place through ordinary activity. Live and history views
use the later of the first durable entry and the latest reopen by numeric entry
ID. Closed topics retain reverse close order. Display age still tracks activity.
The full-history fold supplies the sequence and winning entry time to format-11
display summaries, shell and revision hashes, and JSON recovery. Undocking and
hand moves use sequence, while cards and drag interpolation use epoch milliseconds.
A live test exposed a downward move lost to whitespace nodes. Placement now skips
those nodes when counting positions.

Compatibility remains T0 against v0.57.1. Durable data and browser storage shapes
are unchanged. A legacy topic joins the ordered group on its first durable entry.
An unpinned hand move can lapse once on that transition or on upgrade or rollback.
Pins, folds, gallery pages and card times survive.

#### Verification

- Frontend build (111 bundles), typecheck and package asset regeneration and check passed.
  Frontend tests passed 5,889 cases and the Node suites passed 6,154. Each run
  skipped three browser-only cases. All 25 targeted headless Chromium cases passed
  with no skips, including live order, held reading, pins and mounted recovery.
- Whiteboard race tests passed with 1,260 pass events and six gated skips.
  All 17 targeted dashboard race tests passed. Normal and browser-tagged vet
  passed on Darwin, Linux and Windows. All 10 static guard checks passed.
  No build or test warnings were reported.

#### Full review

Four independent large reviewers covered `9f02b309301223a58fbad123191e092d3086e4a1..f90795cc4b7d4e535b6fb0007dc955cce122aaa3`.
No Critical findings or escalation requests were recorded. Findings paths are
relative to the ws project cache.

- Correctness (`review-paths/79a901b7-01-findings.md`) was non-clean with one
  Important finding at `cards-toolbar-swap.js:219`. A programmatic
  `WsCards.move` of an unpinned durable topic between two adjacent entry-less
  legacy topics computes zero time, which also means no saved move. The lead
  accepted deferral to follow-up. There are no production callers of this
  placement, pointer reordering within the board is retired, and changing the
  zero sentinel would affect storage compatibility.
- Fit (`review-paths/4db6ac55-01-findings.md`) was clean with two Minor
  suggestions. The lead deferred moving the `claim` and `seat` comments next
  to their functions and reusing `frag` to parse the topic shell.
- Test (`review-paths/905b5337-01-findings.md`) and Performance
  (`review-paths/a7a05efa-01-findings.md`) were clean with no findings.

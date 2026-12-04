---
title: "화이트보드 열린 질문 일괄 보류 버튼 · 단일 트랜잭션 일괄 API · 에이전트 [held] 인지 노출"
related:
  261126-feat-ws-board-topic-header-hold-counts-and-rail-dot: introduced daemon-persisted item_holds, POST /s/<rid>/board/hold, topic-header ask chips, and rail dot exclusion; Decision (2206)=b supersedes its Decision 7 ("The agent never sees holds") for read-only whiteboard.query visibility while keeping nudges and wb:close unchanged
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6368a3093769612a
sage-review-completeness-reviewed: 6368a3093769612a
completed: 2026-12-04
---

# Whiteboard Bulk Hold Button, Single-Transaction Batch API, and Agent `[held]` Visibility

## Background

The dashboard whiteboard supports daemon-persisted per-item holds (`POST /s/<reply-id>/board/hold`, backed by `.board.sqlite` `item_holds`, introduced in `261126-feat-ws-board-topic-header-hold-counts-and-rail-dot`), which move deferred open asks out of the active `미결` chip, document title count, and session rail orange dot without nudging the agent. However, three practical gaps remain when a board accumulates many open questions:

1. **No bulk hold control:** Users must click the pause button on every open ask card one by one. There is no toolbar action to hold all currently visible open asks under the active filter while preserving folded topics and in-progress drafts.
2. **No batch persistence endpoint:** Calling `POST /s/<reply-id>/board/hold` N times in a loop would execute up to N separate SQLite WAL transactions and `armCheckpointLocked()` calls (only for changed holds; `agents-plugin-tool/internal/wswhiteboard/board_db_holds.go#L71-L112`), plus N `d.index.Reread` calls for successful requests including no-ops (`agents-plugin-tool/internal/wsdashboard/board_hold_route.go#L93-L119`) — violating `ai-docs/manuals/performance.md`'s single-commit-per-action discipline on antivirus-scanned Windows hosts.
3. **Agent blindness to user holds:** `whiteboard.query` currently hides user holds completely, so an agent checking open asks cannot distinguish a question the user actively deferred from one the user simply has not seen yet, and may repeatedly re-raise or nag about held items.

This ticket adds a toolbar bulk-hold button with a confirmation modal, a single-transaction batch hold API, and read-only `[held]` visibility in `whiteboard.query` (with concise shipped agent guidance in `whiteboard.md`).

## Decisions

- **(2205)=a — Target scope for "Hold all visible open asks" (owner confirmed):**
  Collect every unanswered, undrafted (`!answered(el)`), unheld (`!held(el)`) open ask matching `pill.js`'s ask selector (`.card.policy[id^="item-"], .arow[id^="item-"], .ckrow[data-id]:not([data-assumed])`) inside `section.topic[data-topic]` elements currently visible under the active toolbar filter across both `#r-board` and `#bgal` (excluding topics with `data-state-filtered` or `hidden`), **excluding** user-folded topics (`data-size="fold"` unless temporarily revealed via `[data-max]` or `[data-overview-live]`) and any ask inside a closed `<details>` ancestor. In-progress drafts and `sent-sent` / `sent-held` items are strictly protected (`answered(el)`). Off-window virtualized topics (`data-wb-offwindow` / `data-wb-virtual`) remain included because `dashboard-board-virtual.js` keeps every `VIRTUAL_ASK_SEL` node attached in the DOM and `frame_window.go` (`topicStub`) never stubs a topic with `data-open-asks="true"` (`page.tmpl` sets `data-open-asks="true"` whenever `.AskCount > 0` or `len(.Acks) > 0`). Deduplicate by normalized numeric item ID across `#r-board` and `#bgal`.
  - **Rejected:** (b) viewport-only in `#bcol`; (c) include folded topics; (d) all open asks regardless of the active toolbar filter.

- **(2206)=b — Read-only agent visibility of user-held state via `whiteboard.query` (owner confirmed):**
  Expose user-held state **read-only** to the AI agent through `whiteboard.query` and update bundled `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` so agents recognize held items as user-deferred and avoid nagging or re-raising them unnecessarily. Preserve existing `status: "open"` inclusion (held open asks still match `status: "open"` and count toward `open` in topic counts) and keep `wb:close` behavior and silent hold toggles (no agent nudges) completely unchanged. Supersedes Decision 7 of `261126-feat-ws-board-topic-header-hold-counts-and-rail-dot` solely for `whiteboard.query` read visibility.
  - **Rejected:** (a) keep holds completely invisible to the agent; (c) also alter `wb:close` warnings or close semantics for held items.

- **(2207)=b — Confirmation modal UX and zero-count state (owner confirmed):**
  Clicking the toolbar bulk-hold button opens a confirmation modal before executing (owner note: *"약간 파괴적인 동작이라 모달을 선호합니다"*, e.g. `"Hold all N visible open asks?"` / `"현재 보이는 열린 질문 N건을 보류할까요?"`), with Cancel focused initially, Escape and backdrop-click cancellation, and focus restored to the opener button on dismiss. When 0 eligible visible open asks exist, the toolbar button is disabled (`disabled`) with an informative tooltip and never opens an empty modal.
  - **Rejected:** (a) instant hold with Undo toast; (c) instant hold without confirmation or Undo.

- **(2208)=a — Skip standalone `/lead-mockup` (owner confirmed):**
  Proceed straight to a Track A `ready/` ticket without a standalone HTML mockup, reusing the existing `.board-acts` icon button style and existing dashboard confirmation modal (`dialog.rdeldlg.ws-confirm`) styling and `--wb-*` tokens per `ai-docs/manuals/dashboard-style.md`.

- **(2209) [technical] — Single-transaction batch API semantics (`BoardDB.SetHolds` and `POST /s/<reply-id>/board/holds`):**
  `BoardDB.SetHolds(itemIDs []int, held bool) (changedIDs []int, heldIDs []int, err error)` acquires `b.mu.Lock()` once, deduplicates `itemIDs`, builds an `openByID` map once from `b.state.Items` (`Status == StatusOpen`), **skips** missing or non-open IDs (so a concurrent `wb:answer` / `wb:close` / `wb:patch` on one item does not abort the whole batch), and diffs against in-memory `b.holds` before touching SQLite — mirroring `SetHold` (`agents-plugin-tool/internal/wswhiteboard/board_db_holds.go:71-75`) by comparing the full `boardItemHold{LoadedAt, Changed}` record when `held == true` (not bare key presence) so any stale hold record is refreshed rather than skipped. If the delta is empty, it executes **zero** SQLite transactions and returns `(nil, b.heldIDsLocked(), nil)`. Otherwise it runs **one** `b.db.Begin()` WAL transaction for only the sorted `changedIDs`, updates `b.holds` in memory, calls `b.armCheckpointLocked()` **once**, and leaves `b.generation` unchanged (no nudge fire). `POST /s/<reply-id>/board/holds` accepts `{"ids": ["12", "13"], "held": true}` (accepting numeric strings or positive ints, non-empty array capped at 1000 IDs, 64 KiB body limit), enforces `POST`, `sameOrigin`, `ValidReplyID`, and `d.index.Session`, calls `d.index.Reread(replyID)` **once** only when `len(changedIDs) > 0`, and responds `200 OK` (`Cache-Control: no-store`) with `{"held": ["12", ...], "changed": ["12", ...]}`. Keep `POST /s/<reply-id>/board/hold` untouched.
  - **Rejected:** Failing the entire batch with 404/409 on the first raced missing/non-open ID — client-collected batches naturally race with live agent answers/closes, and partial skips converge cleanly with the returned authoritative `held` list. Calling `d.index.Reread` on a zero-change batch — unnecessary SSE churn.

- **(2210) [technical] — Read-only `[held]` representation in `wswhiteboard.QueryWithHolds` / `FormatQuery`:**
  `whiteboard.query` is a text-only MCP tool (`HasFormatParam: false`, `ReturnType: "string"`, `agents-plugin-tool/internal/mcp/tools_generated.go:1058`; `handleWhiteboardQuery` returns `wswhiteboard.FormatQuery(result)` at `agents-plugin-tool/internal/mcp/whiteboard_tools.go:380`). Add `wswhiteboard.QueryWithHolds(state *State, heldIDs []int, payload any) (QueryResult, []string)` (keeping `Query(state *State, payload any)` intact as `QueryWithHolds(state, nil, payload)` so all existing callers and tests stay unchanged), carrying `Held map[int]bool` (`json:"held,omitempty"`) on `QueryResult` (only for open items present in `heldIDs`) and `HeldCount int` (`json:"held_count,omitempty"`) on `QueryTopic`, without mutating `*State` or adding any field to persisted `Item`. In `FormatQuery`:
  - Item lines (`depth: "items"`, `"summary"`, `"full"`): render `[held]` immediately after `[open]` for held open items: `(12) [open] [held] [policy] <title>` (non-held items stay byte-for-byte identical: `(12) [open] [policy] <title>`).
  - Topic header line (`topicLine`, used across discovery, stream, and all depths `topics`/`items`/`summary`/`full`): when `t.HeldCount > 0`, annotate the open count as `items: open 3 (2 held)` (when `t.HeldCount == 0`, output stays byte-for-byte identical: `items: open 3`).
  - Direct entry/panel lookups (`panel: "pN"`, `entry: "eN"`): unchanged.
  - `handleWhiteboardQuery` passes `rec.boardHeld` (already populated under one lock by `snapshotWhiteboard` via `slot.board.SnapshotWithHolds()` at `agents-plugin-tool/internal/mcp/whiteboard_store.go:77`) into `wswhiteboard.QueryWithHolds(rec.Whiteboard, rec.boardHeld, args["payload"])`.
  - Companion Brain peek (`QueryBoard` / `conv.board` in `agents-plugin-tool/internal/mcp/dashboard_board_peek.go:10-25`) intentionally stays on `wswhiteboard.Query` (hold-blind, matching Decision (2206)=b's `whiteboard.query`-only scope and `261126` Decision 7's `companion_director` posture); update its doc comment so it no longer claims identical text to `whiteboard.query` with holds.
  - **Rejected:** Adding a `Held` field to persisted `Item` (breaks T0/T1 downgrade safety per `261126` Decision 1); adding a new `format: "json"` parameter to `whiteboard.query` (unrequested MCP schema surface change); printing `held 2` as a separate status in `statusCounts` (would imply `held` is a distinct item status rather than a user-side deferral of an `open` item).

- **(2211) [technical] — Toolbar button placement, icon, Overview/worktree visibility, and live disabled state:**
  Add the `.board-hold-all` button in `.board-acts` (`agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar.js`) immediately beside `#board-audit-slot` using the existing `#i-pause` sprite symbol (`agents-plugin-tool/internal/wsdashboard/assets/sprite.svg:43`, matching per-item `.wb-hold-toggle`) with zero new SVG assets. Omit the button on worktree pages (`actions.holdAll: worktree ? null : ...` in `dashboard-board-mount.js`) and hide it on empty boards (`.r-board:has(> .empty) .board-hold-all { display: none; }`, matching `.board-download`). Keep the button available in Overview mode over the same active-filter, non-folded (`!data-size="fold"` or `[data-max]`/`[data-overview-live]`) visible topic set. Recompute the eligible count (with zero layout reads) whenever `countTopics()`, `pill.js` hold/draft/swap updates, topic fold toggles, `[data-max]` / `[data-overview-live]` (maximize and Overview) transitions, or `<details>` `toggle` events (capture listener on `#r-board` and `#bgal`) run, updating `disabled`, `title`, and `aria-label`. At modal confirm time, intersect the modal's captured normalized ID set with a fresh live `visibleOpenAsks()` lookup so any item that became `answered(el)`, was held per-item, or was detached/removed during an SSE topic swap is excluded (and live DOM nodes are targeted without pulling in brand-new asks that arrived while the modal was open).
  - **Rejected:** Hiding the button in Overview mode (users scanning Overview under a filter benefit from bulk-holding visible open asks); keeping the button enabled at 0 count and showing a toast on click (less clear than a disabled button with count-aware tooltip).

- **(2212) [technical] — Confirmation modal reuse via backward-compatible `window.wsConfirm` extension:**
  Extend `window.wsConfirm(message, opts)` (`agents-plugin-tool/internal/wsdashboard/assets/confirm.js`) with optional backward-compatible options `tone` (`"danger"` default, or `"primary"` which applies `.pbtn.go` from `dashboard-rail-popovers.css:223` instead of `.pbtn.danger`) and `backdropClose` (`false` default, or `true` which dismisses as cancel when clicking the `<dialog>` backdrop outside the dialog box bounds). All existing `wsConfirm` callers keep their exact behavior; bulk-hold calls `wsConfirm(msg, { accept, cancel, opener, tone: "primary", backdropClose: true })` so it inherits `dialog.rdeldlg.ws-confirm` borderless tonal styling, Escape handling, initial focus on Cancel, and opener focus restoration.
  - **Rejected:** Building a bespoke second `<dialog>` DOM/CSS component for bulk-hold confirmation (duplicates Escape capture, focus management, and top-layer styling already maintained in `confirm.js` and `dashboard-rail-popovers.css`).

- **Compatibility tier: T0 (transparent, patch-safe, per `ai-docs/manuals/release-compatibility.md`):**
  - **HTTP routes:** Additive route `POST /s/<reply-id>/board/holds` (`agents-plugin-tool/internal/wsdashboard/page_routes.go:137-139`, `board_hold_route.go:60-119`); existing `POST /s/<reply-id>/board/hold` single-item route, request shape `{"id", "held"}`, status codes, and response `{"held": [...]}` remain unchanged. Dashboard assets and routes ship in the same daemon binary, so an older cached page never calls `/board/holds` and continues calling `/board/hold`.
  - **SQLite store (`.board.sqlite`):** Schema stays at version 1 (`item_holds(item_id, loaded_at, item_changed)` untouched; `agents-plugin-tool/internal/wswhiteboard/board_db_holds.go:81,145`). No new table, column, or JSON field on `Item` (`wswhiteboard/store.go`). Older binaries keep ignoring `item_holds` with zero data loss or schema refusal.
  - **MCP tool (`whiteboard.query`):** Tool name, arguments (`session_key`, `payload`), schema (`agents-plugin-tool/internal/mcp/tools_generated.go:390,1058`), and `status: "open"` filtering (`agents-plugin-tool/internal/wswhiteboard/query.go:168-171,237-241`) are completely unchanged. Only the LLM-facing formatted text output returned by `handleWhiteboardQuery` (`agents-plugin-tool/internal/mcp/whiteboard_tools.go:380`) gains additive `[held]` / `(N held)` annotations when holds exist (`wswhiteboard/query.go:325,369`); no structured wire field or write path changes.
  - **Bundled resource (`agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`):** Additive read-only documentation lines under `## Query` / `## Rules`, served by the daemon's embedded resource package with no manifest schema change.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Applicable manuals (read before editing covered paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md`: `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` ships to downstream projects — keep guidance concise, downstream-neutral, and free of devenv-specific ticket stems, file paths, or commit hashes.
  - `ai-docs/manuals/skill-authoring.md`: follow concise rule-authoring style when updating `whiteboard.md`.
  - `ai-docs/manuals/wsflow-mirroring.md`: after editing `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`, regenerate resource manifest and embedded package assets (`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`, `python3 agents-plugin-tool/scripts/generate-package-assets.py`, `--check`, and `python3 -m unittest discover agents-plugin-wsflow/tests`).
  - `ai-docs/manuals/release-compatibility.md`: maintain T0 compatibility across HTTP, SQLite, MCP, and bundled resources.
  - `ai-docs/manuals/performance.md`: `BoardDB.SetHolds` acquires `b.mu.Lock()` once, commits zero SQLite transactions on empty delta, otherwise executes one WAL transaction + one `armCheckpointLocked()` without bumping `b.generation`; `handleBoardHolds` calls `d.index.Reread` at most once (and skips it when `changed` is empty); client button-state sync performs zero layout reads (`getBoundingClientRect` / `offsetWidth`).
  - `ai-docs/manuals/dashboard-style.md`: use canonical `--wb-*` tokens and borderless tonal surfaces only (no raw colors, no `1px` boxy button borders); reuse `.board-acts .board-action`, `#i-pause`, and `dialog.rdeldlg.ws-confirm`.
  - `ai-docs/manuals/testing.md`: Go tests use event-driven synchronization and bounded waits, with zero new real-time sleeps.
  - `ai-docs/manuals/ws-mcp.md`: preserve MCP tool schema and handler boundaries.
- **Classic JS assets:** `cards-toolbar.js`, `dashboard-board-mount.js`, `confirm.js`, and `pill.js` are classic script fragments (exempt from TypeScript migration per `ai-docs/manuals/frontend-typescript.md`); edit them directly.
- **i18n parity:** Every new `js.*` key (toolbar button label/title/empty-title, modal message with plural `.one`/`.other` or count placeholder, modal accept button label, error toast) must land in all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) and pass `go test ./internal/wsi18n/...`.
- **Preserve existing contracts:**
  - `POST /s/<reply-id>/board/hold` single-item route and `BoardDB.SetHold` stay intact.
  - `wbPill.toggleHold`, `wbPill.isHeld`, `wbPill.holdOnly`, `wbPill.adoptHolds`, and `wsConfirm(msg, {accept, cancel, opener})` keep their existing signatures and default behavior.
  - `wswhiteboard.Query(state, payload)` keeps its exact signature and output when called directly without holds.
  - `wb:close` behavior and `whiteboard.update` nudge suppression on holds stay unchanged.
- **Out of scope:** Bulk unhold ("Release all holds"), viewport-only hold mode, altering `wb:close` warnings for held items, adding a JSON format parameter to `whiteboard.query`, or standalone visual mockups.

## Prior Art

- Single-item hold store and route: `agents-plugin-tool/internal/wswhiteboard/board_db_holds.go` (`SetHold`, `SnapshotWithHolds`, `heldIDsLocked`), `agents-plugin-tool/internal/wsdashboard/board_hold_route.go`, `page_routes.go`, `page.go` (`BoardHoldSource`), `agent_sessions.go`, `agents-plugin-tool/internal/mcp/dashboard_page.go`.
- Client hold state, draft detection, and chip/pill/title sync: `agents-plugin-tool/internal/wswhiteboard/assets/pill.js` (`items`, `answered`, `held`, `applyServerHeld`, `postHold`, `syncTopicBars`, `retitle`, `folded`).
- Toolbar action cluster and filter visibility: `agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar.js` (`buildToolbar`, `.board-acts`, `#board-audit-slot`, `countTopics`), `dashboard-board-mount.js` (`mountBoardCards`, worktree stripping), `dashboard-board.css` (`.board-acts`).
- Virtualized topic preservation and lazy stubbing: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` (`VIRTUAL_ASK_SEL`, `virtualCollapse`, `virtualStashUpdate`), `agents-plugin-tool/internal/wsdashboard/frame_window.go` (`topicStub`).
- Shared modal dialog: `agents-plugin-tool/internal/wsdashboard/assets/confirm.js` (`window.wsConfirm`), `dashboard-rail-popovers.css` (`dialog.rdeldlg`, `.pbtn.go`).
- Whiteboard query & guidance: `agents-plugin-tool/internal/wswhiteboard/query.go`, `query_entries.go`, `agents-plugin-tool/internal/mcp/whiteboard_tools.go` (`handleWhiteboardQuery`), `whiteboard_store.go` (`snapshotWhiteboard`), `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`.

## Prior Decisions

- 261126-feat-ws-board-topic-header-hold-counts-and-rail-dot (2026-11-26, commit 97d32fef6): "SetHold writes only item_holds in one WAL tx without bumping generation/Revision() so WhiteboardStores.changed never nudges agents" — bearing: constrains
- 261201-feat-ws-unified-wref-syntax (2026-12-01, commit c638c2dab): "Query formatting uses an immutable render-only lookup, preserving stored text and raw direct entry/panel payload retrieval." — bearing: constrains
- 5b03befbc (2026-11-21, commit): "Return a fresh asynchronous false to a second request while a dialog is pending. Sharing its affirmative result would let one click authorize a second action." — bearing: constrains
- d76b9e071 (2026-11-15, commit): "Keep optional lowercase JSON fields and additive metadata lines independent of selectors, stream filtering, bodies, tickets and LatestAgent; direct payload retrieval remains untouched." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wswhiteboard/board_db_holds.go, query.go, query_entries.go, assets/pill.js; wsdashboard/page.go, agent_sessions.go, board_hold_route.go, page_routes.go and toolbar/modal assets; mcp/dashboard_page.go, whiteboard_tools.go; wsi18n/tables/*.json; agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md |
| scope.surface | cross-module | BoardDB holds cross the BoardHoldSource interface to dashboard HTTP; QueryWithHolds feeds MCP formatted output |
| scope.new_public_symbol | yes | BoardDB.SetHolds, QueryWithHolds and BoardHoldSource.SetBoardHolds are new exported Go symbols |
| scope.new_type_contract | yes | batch HTTP ids/held request and held/changed response; QueryResult.Held and QueryTopic.HeldCount; extended BoardHoldSource |
| scope.test_surface | existing | wswhiteboard/board_db_holds_test.go, query_test.go, query_entries_test.go, testdata/pill-hold.test.cjs; wsdashboard/board_hold_route_test.go, confirmation_test.go, testdata/confirmation.test.cjs |
| complexity.reuse_points | confirmed | Read SetHold and SnapshotWithHolds in board_db_holds.go, query dispatch in query_entries.go, FormatQuery in query.go, wsConfirm in confirm.js, and pill.js hold reconciliation |
| complexity.side_effect_risk | high | concurrent draft/toggle/SSE updates can clobber user state; holds must leave generation and agent nudges unchanged |
| risk.correctness | high | one-transaction delta persistence must agree with optimistic per-ID rollback, raced answers and filtered/folded topic selection |
| risk.fit | moderate | adds batch behavior across existing optional source interfaces and shared modal while retaining all single-item callers |
| risk.test | high | verification spans SQLite no-op/commit counts, MCP query modes, Node DOM simulation and real browser virtualization/focus/SSE behavior |
| risk.security_or_contract | moderate | mutating HTTP endpoint requires origin/session/body/ID validation; additive text annotations and shared modal options must preserve existing callers |

## Phases

### Phase 1: Single-transaction batch hold API, toolbar bulk-hold button with modal, and read-only `[held]` visibility in `whiteboard.query`

Implement all three coordinated surfaces:

1. **Server single-transaction batch hold API (`wswhiteboard`, `wsdashboard`, `mcp`):**
   - `agents-plugin-tool/internal/wswhiteboard/board_db_holds.go`: add `SetHolds(itemIDs []int, held bool) (changedIDs []int, heldIDs []int, err error)` per Decision (2209): single `b.mu.Lock()`, deduplicate IDs, build `openByID` once, skip missing/non-open IDs, diff against in-memory `b.holds` comparing the full `boardItemHold{LoadedAt, Changed}` record when `held == true` (mirroring `SetHold`), zero SQLite transaction when delta is empty, otherwise one `b.db.Begin()` WAL transaction for only sorted `changedIDs` + one `b.armCheckpointLocked()`, leaving `b.generation` unchanged. Update the stale file header comment (`board_db_holds.go:1-3`, currently `"never sent to the agent"`) to reflect read-only `whiteboard.query` visibility with no agent nudges.
   - `agents-plugin-tool/internal/wsdashboard/page.go`, `agent_sessions.go`, `agents-plugin-tool/internal/mcp/dashboard_page.go`: extend `BoardHoldSource` with `SetBoardHolds(reg Registration, itemIDs []int, held bool) (changedIDs []int, heldIDs []int, ok bool, err error)` (update test stubs implementing `BoardHoldSource` accordingly).
   - `agents-plugin-tool/internal/wsdashboard/page_routes.go` & `board_hold_route.go`: register `POST /s/<reply-id>/board/holds` (`handleBoardHolds`) with `POST`, `sameOrigin`, `ValidReplyID`, session lookup, `64 KiB` body limit, non-empty `ids` array (max 1000 positive integer or numeric-string IDs) + required boolean `held`, single `d.index.Reread(replyID)` only when `len(changedIDs) > 0`, returning `200 OK` (`Cache-Control: no-store`) with `{"held": [...], "changed": [...]}`. Keep `POST /s/<reply-id>/board/hold` untouched.

2. **Toolbar bulk-hold button, visibility collection, confirmation modal, and optimistic batch sync (`wsdashboard`, `wswhiteboard`, `wsi18n`):**
   - `agents-plugin-tool/internal/wswhiteboard/assets/pill.js`: expose bulk-hold helpers on `window.wbPill` (e.g. `visibleOpenAsks()` and `holdVisibleOpenAsks(ids, opts)`):
     - Collect eligible open asks across `#r-board` and `#bgal` per Decision (2205)=a: `section.topic[data-topic]` not `hidden`, not `[data-state-filtered]`, not folded (`data-size="fold"` unless `[data-max]` or `[data-overview-live]`), matching `pill.js`'s `items` selector, not inside a closed `<details>`, `!answered(el) && !held(el)`, deduplicated by normalized numeric ID.
     - Optimistically mark all targeted items held under one `seq = ++st._holdSeq`, setting `holdPending[nid] = { seq, held: true }`, deleting `holdDraftCleared[nid]`, applying `syncHoldDOM(el, true)`, and running `syncTopicBars()`, `retitle()`, `redrawSoon()` once.
     - Send one `POST /s/<rid>/board/holds` (`{ ids, held: true }`). On 200 OK, clear `holdPending[nid]` entries matching `seq` and reconcile via `applyServerHeld(data.held)` without clobbering any newer per-item pending toggle. On HTTP error or network failure, revert only entries whose `holdPending[nid].seq === seq` back to `prevHeld`, run `syncTopicBars()`, `retitle()`, `redrawSoon()` once, and invoke the error callback / toast.
     - Notify a lightweight listener (e.g., `onBulkHoldState` or custom callback/event) whenever open/held/answered counts change so the toolbar button's `disabled` state and tooltip stay in sync with zero layout reads.
   - `agents-plugin-tool/internal/wsdashboard/assets/confirm.js`: add optional `tone` (`"danger"` default | `"primary"` -> `.pbtn.go`) and `backdropClose` (`false` default | `true` -> close on backdrop click outside dialog rect) per Decision (2212).
   - `agents-plugin-tool/internal/wsdashboard/assets/cards-toolbar.js`, `dashboard-board-mount.js`, `dashboard-board.css`:
     - Add `.board-hold-all` button inside `.board-acts` immediately beside `#board-audit-slot` using `#i-pause`, omitted on worktree pages and hidden on empty boards (`.r-board:has(> .empty) .board-hold-all`).
     - Keep `disabled` when eligible count is 0 (with count-aware `title` / `aria-label` synced on `countTopics()`, topic fold toggles, `[data-max]` / `[data-overview-live]` maximize/Overview transitions, `<details>` `toggle` events on `#r-board` and `#bgal`, and `pill.js` updates).
     - On click, collect current eligible visible open asks; if 0, return without opening a modal; otherwise open `window.wsConfirm` with localized count message, localized hold confirm label, `tone: "primary"`, `backdropClose: true`, and `opener: button`. On confirm, intersect the captured normalized ID set with a fresh live `visibleOpenAsks()` lookup so any item that became `answered(el)`, was held per-item, or was detached/removed by an SSE topic swap while the modal was open is excluded (targeting live DOM nodes without pulling in newly arrived asks); if any remain, execute `wbPill.holdVisibleOpenAsks(...)` and show an error toast on HTTP failure.
   - `agents-plugin-tool/internal/wsi18n/tables/*.json` (all 11 locales): add localized keys for the toolbar button label/title/empty title, confirmation modal message (with plural `.one`/`.other` or count formatting matching `keys_test.go`), confirm button text, and error toast.

3. **Agent read-only `[held]` visibility & shipped guidance (`wswhiteboard`, `mcp`, `agents-plugin-wsflow`):**
   - `agents-plugin-tool/internal/wswhiteboard/query.go` & `query_entries.go`: add `QueryWithHolds(state *State, heldIDs []int, payload any) (QueryResult, []string)` (with `Query` delegating with `nil`), populate `QueryResult.Held` and `QueryTopic.HeldCount` for held open items only, and update `FormatQuery` and `topicLine` per Decision (2210): `(NN) [open] [held] [class] <title>` on held open item lines and `items: open M (N held)` when `HeldCount > 0`.
   - `agents-plugin-tool/internal/mcp/whiteboard_tools.go`: update `handleWhiteboardQuery` to call `wswhiteboard.QueryWithHolds(rec.Whiteboard, rec.boardHeld, args["payload"])`.
   - `agents-plugin-tool/internal/mcp/dashboard_board_peek.go`: keep `QueryBoard` (`conv.board`) on `wswhiteboard.Query` per Decision (2206)=b and update its doc comment (`dashboard_board_peek.go:10-12`) to clarify it renders the `whiteboard.query` grammar without user-hold annotations. Audit `pill.js` comments for any stale "never sent to the agent" wording and align with Decision (2206)=b.
   - `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`: document `[held]` and `(N held)` in `## Query` (and concise handling guidance under `## Rules` / `## Query`: held items are still `open` and keep `wb:close` behavior unchanged, but the user explicitly deferred them — do not nag or re-raise them unless new blocking information requires it). Regenerate `wsrsrc` manifest and embedded package assets per `ai-docs/manuals/wsflow-mirroring.md`.

**Verification:**

- **Go unit & race tests (on w5090 via `D:/sys_lock.sh remote w5090 parallel-run`):**
  - `./internal/wswhiteboard/...`: `BoardDB.SetHolds` — batches multiple open items (policy, check, ack) in one WAL commit; skips missing/non-open IDs and deduplicates duplicates; refreshes an out-of-date `{LoadedAt, Changed}` hold record rather than skipping by key presence alone; empty delta performs zero SQLite writes (verified via `total_changes` / transaction counter or write hook) and leaves `Revision()`/`generation` unchanged; persistence across reopen; `QueryWithHolds` / `FormatQuery` across discovery, stream, `depth: "topics"`, `"items"`, `"summary"`, `"full"` showing `[held]` and `(N held)` for held open items, preserving `status: "open"` inclusion, leaving non-held output byte-for-byte identical, and ignoring stale/non-open held IDs.
  - `./internal/wsdashboard/...`: `POST /s/<rid>/board/holds` — method/same-origin/session/body-limit/max-IDs/malformed-JSON validation; single `d.index.Reread` on non-empty change and zero reread on no-op batch; skips non-open/missing IDs and returns `{"held": [...], "changed": [...]}` with `Cache-Control: no-store`; `POST /s/<rid>/board/hold` single-item tests still pass untouched; multi-tab SSE propagation without nudging the agent.
  - `./internal/mcp/...`: `whiteboard.query` end-to-end test after `SetBoardHold` / `SetBoardHolds` — verifies `[held]` and `(N held)` appear in text output across discovery and `items`/`summary`/`full`, `status: "open"` still returns held items, `wb:close` behavior is unchanged, and `whiteboard.update` nudges never fire from holds.
  - `./internal/wsi18n/...`: full locale parity, placeholder, plural-pair, and used-key checks pass across all 11 tables.
  - `GOOS=windows go vet ./...`.
- **Resource & packaging verification (`wsflow-mirroring.md`):**
  - `WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
  - `python3 -m unittest discover agents-plugin-wsflow/tests`
- **Node DOM unit tests (`node --test`, `agents-plugin-tool/internal/wsdashboard/testdata/` and `wswhiteboard/`):**
  - Visibility filter & scope: includes open policy/check/ack asks across `#r-board` and `#bgal` (including off-window virtualized `data-wb-offwindow` topics), excludes `data-state-filtered` topics, `hidden` topics, `data-size="fold"` topics (while including `[data-max]`/`[data-overview-live]`), closed `<details>`, already-held items, and `answered(el)` items (drafted picks, checked ack/check, non-empty notes, `sent-sent`, `sent-held`).
  - Modal behavior: `wsConfirm` `tone: "primary"` and `backdropClose: true`, Cancel initial focus, Escape cancel, backdrop cancel, opener focus restoration; 0 eligible asks disables button and opens no modal; button `disabled`/tooltip refreshes on `[data-max]`/`[data-overview-live]` and `<details>` `toggle` changes; mid-modal confirm intersects captured IDs with live `visibleOpenAsks()` so items answered, held per-item, or detached/swapped by SSE while the modal was open are excluded (and newly arrived asks are not pulled in).
  - Optimistic batch sync & rollback: single `POST /s/<rid>/board/holds` request, immediate chip/pill/title sync, clean rollback + error toast on HTTP failure, no clobbering of concurrent per-item hold toggle.
- **Playwright browser test (on w5090 with `WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH`, dark & light themes):**
  - Session board page with multiple topics (one filtered out, one folded `data-size="fold"`, one with a drafted ask, multiple visible open asks across `#r-board` and docked `#bgal`): clicking `.board-hold-all` opens `dialog.rdeldlg.ws-confirm` with the exact eligible count; Escape and backdrop clicks cancel cleanly without posting; confirming executes one `POST /s/<rid>/board/holds`, marks only eligible visible asks held, updates topic header chips (`미결`/`보류`), floating pill, and rail dot, disables the toolbar button once count reaches 0, and preserves the folded topic's asks and the drafted ask unheld; worktree page omits the button.

### Result (22f17962c) - 2026-12-04

Implemented all three Phase 1 surfaces on `impl/develop/yeast-guide-basil` (forward-only fast-forwarded from `8140700c2` to `develop` `d106595b2` before edits per parent lead approval) across commits `fccb75686`, `1d31fee20`, `afcd82279`, and `22f17962c`:

- **Server single-transaction batch hold API (`fccb75686`):**
  - Added `wswhiteboard.BoardDB.SetHolds(itemIDs []int, held bool)` in `agents-plugin-tool/internal/wswhiteboard/board_db_holds.go` (single `b.mu.Lock()`, deduplication, single `openByID` scan, skip missing/non-open IDs, full `boardItemHold{LoadedAt: b.state.LoadedAt, Changed: item.Changed}` diff, zero SQLite writes on empty delta, one WAL transaction + one `armCheckpointLocked()` on non-empty delta, `b.generation` untouched) and updated the stale header comment.
  - Extended `wsdashboard.BoardHoldSource` (`page.go`, `agent_sessions.go`, `mcp/dashboard_page.go`, and test stubs) with `SetBoardHolds` and added `POST /s/<reply-id>/board/holds` (`page_routes.go`, `board_hold_route.go`) enforcing `POST`, `sameOrigin`, `ValidReplyID`, session check, `64 KiB` body limit, non-empty `ids` (max 1000 positive int/string), required bool `held`, conditional single `d.index.Reread(replyID)` only when `len(changed) > 0`, and `200 OK` (`Cache-Control: no-store`) `{"held": [...], "changed": [...]}` while keeping `/board/hold` intact.
- **Read-only `[held]` visibility & shipped guidance (`fccb75686`):**
  - Added `QueryTopic.HeldCount`, `QueryResult.Held`, and `wswhiteboard.QueryWithHolds` (`query.go`, `query_entries.go`) with `Query` delegating with `nil`, rendering `[open] [held]` on held open item lines and `items: open M (N held)` on topic lines without mutating `*State` or changing non-held output or direct `panel`/`entry` retrieval.
  - Updated `handleWhiteboardQuery` (`mcp/whiteboard_tools.go`) to pass `rec.boardHeld`, updated `QueryBoard` doc comment (`mcp/dashboard_board_peek.go`), documented `[held]` / `(N held)` and read-only deferral guidance in `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`, and updated `agents-plugin-wsflow/rsrc/manifest.json` plus local embedded package assets.
- **Toolbar bulk-hold button, modal, optimistic batch sync, CSS, & 11-locale i18n (`1d31fee20`, `22f17962c`):**
  - Added `wbPill.visibleOpenAsks`, `wbPill.holdVisibleOpenAsks`, and `wbPill.onBulkHoldState` in `agents-plugin-tool/internal/wswhiteboard/assets/pill.js` (hoisted `folded(el, topic)`, `#r-board` + `#bgal` scope including `data-wb-offwindow`, excluding hidden/filtered/folded unless `[data-max]`/`[data-overview-live]`/closed `<details>`/`answered`/`held`, single `POST /s/<rid>/board/holds`, seq-guarded rollback, and `st._holdItemSeq` + `st._holdAppliedSeq` out-of-order protection added from `code-review-lite`).
  - Extended `window.wsConfirm` (`confirm.js`) backward-compatibly with `tone: "primary"` (`.pbtn.go`) and `backdropClose: true` (outside-rect pointer clicks only).
  - Added `.board-action.board-hold-all` using `<use href="#i-pause"/>` beside `#board-audit-slot` (`cards-toolbar.js`, `cards-mount.js`, `cards-sheet.js`, `cards-unit.js`, `overview.js`, `dashboard-board-mount.js`, `dashboard-board.css`), omitted on worktree pages, hidden on empty boards, synced with zero layout reads across filters/folds/maximize/Overview/`<details>` toggle/pill updates, with mid-modal `visibleOpenAsks()` intersection and `WsToast` error feedback, plus 8 new i18n keys across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`.
- **Tests & verification:**
  - Local Node DOM unit tests (`pill-hold.test.cjs`, `confirmation.test.cjs`, `board-hold-all.test.cjs`, `board-export-handoff.test.cjs`): **29/29 pass**.
  - Local `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: **pass**; LF line-ending check across all modified/added files: **pass (0 CRLF)**.
  - Remote `w5090` `GOOS=windows go vet ./...`: **pass**.
  - Remote `w5090` `go test -race -count=1`:
    - `./internal/wsrsrc/...` (including `TestShippedManifestUpToDate`): **pass** (`2.072s`).
    - `./internal/wsi18n/... -skip TestEveryUsedKeyIsInTheEnglishTable`: **pass** (`62.757s`; `TestEveryUsedKeyIsInTheEnglishTable` fails on base solely on pre-existing `js.loading` in `overview.js`, 0 failures on new keys).
    - `./internal/wswhiteboard/... -run "TestBoardDB.*Hold|TestQuery|TestPill|TestHold"`: **pass** (`5.041s`, and re-verified after `22f17962c` in `3.829s`).
    - `./internal/wsdashboard/... -run "TestBoardHoldRoute|TestBoardHoldReload|TestBoardHolds|TestConfirmation|TestBoardBulkHoldBrowser|TestHold" -skip "TestBoardHoldPillBrowser|TestBoardHoldScrollBrowser"`: **pass** (`77.624s`, and `TestBoardBulkHoldBrowser` dark/light Playwright test re-verified `-race` after `22f17962c` in `20.097s`; `TestBoardHoldPillBrowser` `?document=1` scroll root and `TestBoardHoldScrollBrowser` stale `.n` selector are pre-existing failures on base).
    - `./internal/mcp/... -run "TestDashboardBoardHold|TestWhiteboard"`: **pass** (`58.525s`).
  - `code-review-lite` (1 pass, artifact `cc032f76-01-findings.md`): 0 Critical, 1 Important (`pill.js` stale batch snapshot overwriting a newer completed per-item toggle), 0 Minor. Fixed in `22f17962c` with regression test and re-verified.
- **Adaptations:**
  - `SetHolds` uses `b.state.LoadedAt` (mirroring `SetHold`, as `Item` has no `LoadedAt` field) and `DashboardSessionSource.SetBoardHolds` mirrors `SetBoardHold`'s `useDirectory` + legacy import fallback (no `resolveBoard` helper exists).
  - `.board-hold-all` renders `<svg class="li" aria-hidden="true"><use href="#i-pause"/></svg>` directly rather than `licon("pause")` because `#i-pause` lives in `sprite.svg` rather than the `#l-` Lucide prefix.

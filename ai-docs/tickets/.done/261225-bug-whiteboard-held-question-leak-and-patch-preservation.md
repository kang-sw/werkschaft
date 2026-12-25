---
title: 화이트보드 보류(held) 질문 4종 누수 수정 및 비재질문 패치 보류 보존
related:
  261225-bug-whiteboard-executor-playbook-read-split-under-host-cap: sibling edit to whiteboard-executor.md
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: touches dashboard rail snapshot projection
  261122-feat-werkschaft-tray-notifications-full-quit: unlanded on HEAD; its native question notifications detect new board question IDs from a rail row's data-asks, so whichever lands second routes that detection through data-unheld-asks (rail-attention.js rowAsks fallback rule)
  261225-bug-whiteboard-execute-zero-commit-failure-detection: also edits whiteboard-executor.md (and its rsrc/manifest.json digest), mcp/whiteboard_tools.go, and claims a release-compatibility scenario row; whichever lands second rebases and regenerates the manifest
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 791ebce88971c4db
completed: 2026-12-25
---

# Fix Whiteboard Held-Question Leaks Across Agent, Client, Bulk-Hold, and Rail/Companion Paths

## Background

Users reported that whiteboard questions explicitly placed on hold (`item_holds`) repeatedly become un-held or leak back into active surfaces one or two at a time.

Forensic audit across `internal/wswhiteboard/`, `internal/wsdashboard/`, `internal/mcp/`, and `agents-plugin-wsflow/` confirmed that SQLite hold persistence (`item_holds(item_id, loaded_at, item_changed)`), `LoadedAt`/`Item.Changed` comparison precision, `stampChanges` (writes `ChangedAt` only, `wswhiteboard/nudge.go:25-46`), session-switch isolation (`pill.js:13-27,82-92`, `reqRid` guards at `:263,277,282,289,455,475,514`), and server HTML `wb-held` / `holdRev` projection invalidation (`board_db_display.go:991,1003-1008,1077-1081`) are sound. Instead, four concrete leak paths explain the symptom (code paths are relative to `agents-plugin-tool/internal/` unless prefixed with another tree; line anchors are `HEAD` claim evidence as of 2026-12-25, not edit targets):

1. **Agent hold-blindness + unconditional silent un-hold on `wb:patch` (DB row deleted):**
   - `wswhiteboard/store_apply.go:89-94,226-230,291-307` builds `Outcome.PreExistingOpenAsks` (field at `wswhiteboard/store.go:419-421`) from every open item with no hold filtering, and `mcp/whiteboard_tools.go:345-346` -> `mcp/whiteboard_seen.go:109-133` (text at `:130`) nudges the agent with `"topic X already had open asks before this edit: ... — if any are now stale, patch or supersede them."`
   - Neither `wswhiteboard/board_index.go:34-38` (`IndexItem{ID, Kind, Title}`; built by `(*BoardDB).buildBoardIndexLocked` at `:187`) nor `mcp/whiteboard_index.go:43-47` (`boardIndexItem`) / `:48-54` (`boardIndexTopicSummary`, IDs only) nor `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` exposes or protects held status. (`whiteboard.query` already annotates `[held]` via `wswhiteboard.QueryWithHolds` (`query_entries.go:47`) / `FormatQuery` (`query.go:327`), and `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md:103` says not to nag `[open] [held]` deferrals.)
   - Any non-no-op `wb:patch` (no-op early return at `wswhiteboard/store_commands.go:217-221`, `next.Changed = mark` at `:222`) bumps `Changed` even when only `Recommendation`, `Rationale` (`why`), or `Links` change; `ReaskedAt`/`Asked` advance only on `reopened || retitled || Class changed || Options changed` (`:236-240`). `boardHoldClears` (`wswhiteboard/board_db_holds.go:196-219`; deletes via `boardApplyHoldClears` at `:221-232`, called at `board_db_write.go:278,283` inside the commit tx, with in-memory `b.holds`/`holdRev` updated at `:298-307`) then silently deletes the `item_holds` row in the commit transaction.

2. **Client auto-unhold on notes/inbox marks + bulk ack-all leaking into held rows (DB row deleted):**
   - `wswhiteboard/assets/pill.js:300-325` (`applyHoldDOM`) runs on every redraw write phase (`pill-ui.js:303-307`) and fires `POST /s/<rid>/board/hold {id, held: false}` (once per id via `holdDraftCleared`) whenever `answered(el)` (`pill.js:52-54` = `responded(el)` `:46-49` || `.sent-sent` || `.sent-held`) is true — which currently includes `WsBoardNotes` draft notes (`noted(el)`, `pill.js:43-45`), restored draft notes (`wsdashboard/assets/dashboard-composer-restore.js:336-341`), queued/undrained inbox marks (`sent-held`, from `SentMark{Held: isHeld}` at `wsdashboard/pageview_inbox_parse.go:539`, rendered as e.g. `held · no`), and `sent-sent` marks (`wsdashboard/assets/dashboard-composer-status-actions.js:400`). Once posted, the server permanently deletes the `item_holds` row even if the user clears the draft note.
   - `wswhiteboard/assets/form.js:240` bulk ack-all (`#ack-all` at `:11`, `syncAll` at `:243`) selects every `label.ack > input` including `.wb-held` rows, ticking held acks and immediately triggering `applyHoldDOM` to un-hold them server-side. (`form.js:118-123` already detects held rows via `window.wbPill.isHeld(el)` with a `.wb-held` fallback on the reply-build path.)

3. **"Hold all" skips auto-folded/virtualized topics and collapsed `<details>` (never held):**
   - `wsdashboard/assets/dashboard-board-mount.js:314-332` and `pill.js:413-433` (`visibleOpenAsks`, fold skip at `:422`) / `:435-540` (`holdVisibleOpenAsks`) skip `data-size="fold"` unrevealed topics (whose child nodes may also be detached by virtualization at `wsdashboard/assets/dashboard-board-virtual.js:288-336`, `data-wb-virtual="1"` at `:336`) and closed `<details>` groups, leaving open asks inside folded topics unheld without disclosure. `POST /s/<id>/board/holds` (`wsdashboard/board_hold_route.go:159-204`, request `{IDs []json.RawMessage; Held *bool}` at `:159-162`) currently returns 400 unless `held` is set and `ids` is non-empty and <= 1000 (`:163`).

4. **Rail attention and companion receive unfiltered `OpenAskIDs` (UI/companion leak while DB stays held):**
   - `wswhiteboard/store.go:200` `OpenAskIDs()` returns raw open IDs with no hold filter (siblings `OpenAskCountExcluding` `:183`, `OpenAckCountExcluding` `:220`, `OpenAckIDsExcluding` `:240`), and `mcp/dashboard_sessions_sweep.go:86-91` (`:89` unfiltered) + `wsdashboard/rail_open_asks.go:65-82` keep held IDs in `OpenAskIDs` while filtering only `CountPolicy` and `OpenAckIDs`.
   - `wsdashboard/companion_director.go:346`, `wsdashboard/conv_companion.go:137`, `wsdashboard/companion_live_context.go:98`, `mcp/conv_tools_companion.go:153-154`, and rail `data-asks` (`wsdashboard/pageview_rail_row.go:390`, `wsdashboard/assets/dashboard.tmpl:659,683`) -> `wsdashboard/assets/rail-attention.js:151` (`rowAsks`) therefore observe held ask IDs, leaking held items into companion alerts/summaries and first-arrival rail `.attn`/`.attn-flash` pulses. The client rail fast path also forwards only `data-asks`: `wsdashboard/assets/rail-sources.js:93` (`rowRecord.asks`), `:146-150` (`rowInputSignals` -> `WsCompanion.observeRail`), and `:153-164` (`rowInputAttentionRows` getAttribute proxy), consumed at `wsdashboard/assets/dashboard-stream-connect.js:397-405`.

## Decisions

- **(7524) [policy, Owner confirmed `a`]** Quote: `7524=a^이거 새 토픽 감인데 왜 이렇게 토픽 분리가 안 되나요? 화이트보드 md 지침 문제일까요?` — Fix all four confirmed held-question leak causes in one `ready/` ticket with non-reask `wb:patch` preserving holds: agent hold visibility & stale-nudge exclusion, non-reask patch hold preservation (re-ask/reopen still clears), narrowed client auto-unhold & ack-all `.wb-held` exclusion, server-backed Hold-all coverage across folded/virtualized items, and hold-filtered IDs for rail attention & companion.
  - *Rejected:* Keeping unconditional patch-clears-hold semantics (option `b`) or recording RCA only without ticketing (option `c`).

- **(7770) [technical, auto-confirmed] Compatibility tier T0 (compat row reservation >= Row 90).**
  - All touched cross-version surfaces are strictly additive/T0 per `ai-docs/manuals/release-compatibility.md`:
    - SQLite `item_holds(item_id, loaded_at, item_changed)` schema is unchanged; non-reask rebinds only execute `UPDATE item_holds SET item_changed = ? WHERE item_id = ?`. Old binaries ignore unknown rows/JSON fields and keep existing `Changed`-based pruning behavior (`TestBoardDBHoldsPrunedAfterSimulatedOlderBinaryWrite`).
    - `board_index` adds optional `held` (`omitempty`) on items and `held_item_ids` (`omitempty`) on topic summaries; older consumers ignore unknown JSON keys.
    - `POST /s/<id>/board/holds` keeps explicit `ids` request validation and exact response JSON byte shape (`{"held":[...],"changed":[...]}` with string IDs, `board_hold_route.go:200-203`) unchanged when `all_open` is omitted/false; `all_open: true` / `topics` is strictly additive.
    - Rail HTML adds `data-unheld-asks` alongside existing `data-asks`; `OpenUnheldAskIDs` is an in-daemon projection while raw `OpenAskIDs` stays intact.
  - Add a T0 scenario row in `ai-docs/manuals/release-compatibility.md` using the next free row number at implementation/merge time (expected Row 90 after current reservations 85–89). Grounded fact: the last committed row on `HEAD` is Row 84 (`release-compatibility.md:249`); Row 85 is claimed by `261225-bug-darwin-dashboard-binary-publish-lock-and-holder-self-heal` and further rows by other in-flight tickets.
  - *Rejected:* Changing SQLite `item_holds` schema (unnecessary T3) or mutating the explicit-`ids` `POST /board/holds` response JSON shape (would break `board_hold_route_test.go:397-400`).

- **(7771) [technical, auto-confirmed] Filter held IDs out of `PreExistingOpenAsks`, expose held status in `board_index`, emit patch-on-held `info:`, and instruct `whiteboard-executor`.**
  - Exclude currently held IDs (`BoardDB.HeldIDs()`) from `Outcome.PreExistingOpenAsks` (either before `s.whiteboardSeen.remind(...)` in `mcp/whiteboard_tools.go:345-346` or inside the DB apply handoff) so agents are never nudged to `"patch or supersede"` user-deferred asks.
  - Add `Held bool` (`json:"held,omitempty"`) to `wswhiteboard.IndexItem` (`board_index.go:34-38`) and `mcp.boardIndexItem` (`mcp/whiteboard_index.go:43-47`), populated from `BoardDB.holds` in `buildBoardIndexLocked` (`board_index.go:187`), and add `HeldItemIDs []int` (`json:"held_item_ids,omitempty"`) to `boardIndexTopicSummary` (`mcp/whiteboard_index.go:48-54`) for non-touched open topics that contain held open asks.
  - Grounded fact: the board-index wire snapshot is byte-budgeted by hand-written cost functions in `mcp/whiteboard_index.go` (`markerCost`/`itemCost` around `:244-276`, keys `omitted_open_items` `:246`, `open_item_ids` `:272`); the new `held` / `held_item_ids` keys must be counted there too.
  - When a `wb:patch` targets a currently held item, emit a concise `info:` line in `whiteboard.update` (`mcp/whiteboard_tools.go:342-344`) stating whether the hold was preserved (non-reask edit) or cleared (semantic re-ask / status transition). Non-binding sample wording: `info: #12 is on user hold; hold kept (non-question edit)` / `info: #12 was on user hold; hold cleared because the question changed`.
  - Add a concise rule to `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` stating that `held: true` open items are user-deferred and must not be patched, tidied, or superseded unless the lead's intent explicitly targets them. Non-binding sample wording: `Open items marked held: true are deferred by the user. Leave them unchanged unless the intent names them.`
  - *Rejected:* Only prefixing `[held]` inside `"patch or supersede them"` (still nudges agents to edit held asks).

- **(7772) [technical, auto-confirmed] Preserve holds across non-reask `wb:patch` via transactional `item_changed` rebind.**
  - In `wswhiteboard/board_db_holds.go` (`boardHoldClears(beforeState, afterState, holds map[int]boardItemHold)`, `:196-219`; `boardItemHold{LoadedAt string; Changed int}` at `:20-23`), when `afterState.LoadedAt == h.LoadedAt`, the item remains `StatusOpen`, `afterItem.Changed != h.Changed`, and `afterItem.ReaskedAt == prevItem.ReaskedAt` (i.e., `applyPatch` modified only non-semantic fields such as `Recommendation`, `Rationale`, or `Links` without reopening, retitling, or changing `Class`/`Options` per `store_commands.go:236-240`), return a rebind `(item_id -> afterItem.Changed)` instead of a clear.
  - Apply rebinds inside the same SQLite write transaction (`boardApplyHoldClears` at `board_db_holds.go:221-232`, called at `board_db_write.go:278,283`; in-memory update at `:298-307`) via `UPDATE item_holds SET item_changed = ? WHERE item_id = ?`, updating `b.holds[id].Changed = afterItem.Changed` in memory while keeping the item held.
  - Retain existing clear semantics for `LoadedAt` changes (`whiteboard.load`), item removal/close/answer/withdrawal (`Status != StatusOpen`), and semantic re-asks (`ReaskedAt` advanced: reopen, retitle, class change, or options change).
  - *Rejected:* Preserving holds across semantic re-asks/reopens (would hide materially changed questions from the user) or keeping unconditional clear-on-`Changed` (rejected by `(7524)=a`).
  - *Supersedes:* `f6e4351fbd` (2026-11-22), which made a rationale-link retarget clear a hold (client fingerprint era). Under `(7524)=a`, rationale/link-only patches are non-reask and now preserve the hold; the existing title-patch-clears case at `board_db_holds_test.go:176-180` stays valid because retitle advances `ReaskedAt`.

- **(7773) [technical, auto-confirmed] Narrow `pill.js` `applyHoldDOM` auto-unhold to explicit active answer controls only.**
  - Separate a dedicated `explicitAnswer(el)` predicate in `wswhiteboard/assets/pill.js` covering ONLY explicit user answer controls (`.opt[aria-pressed="true"]`, checked ack/ck checkbox, or `data-no`) and use it for `applyHoldDOM` (`pill.js:300-325`) and `applyServerHeld` hold-hiding (`pill.js:187`).
  - Grounded fact: the same control set is already spelled out as the "interacted" check at `wsdashboard/assets/dashboard-board-virtual.js:72-78`. Other current `answered(el)` callers are `pill.js:201` (`revertHold`), `:326-331` (`held`), `:374-375` (`syncTopicBars`), `:449` (`holdVisibleOpenAsks`), `:488` (`rollbackBatch`), `:542` (`toggleHold`), and `pill-ui.js:4,188-190,357`.
  - Exclude `WsBoardNotes` draft notes (`noted(el)`), restored draft notes (`dashboard-composer-restore.js:336-341`), queued/undrained inbox marks (`sent-held`), and `sent-sent` marks from triggering `POST /s/<rid>/board/hold {id, held: false}` (actual answered items are cleared server-side by `wb:answer` when recorded).
  - *Rejected:* Un-holding on `noted(el)`, `sent-held`, or `sent-sent` (conflates draft notes and inbox transport delivery state with an explicit user unhold decision).

- **(7774) [technical, auto-confirmed] Exclude `.wb-held` ack rows from bulk ack-all toggle and master-checkbox sync.**
  - In `wswhiteboard/assets/form.js` (`#ack-all` toggle at `:240`, `syncAll` at `:243`), skip rows matching `.wb-held` (or `window.wbPill?.isHeld(row)`) when toggling `label.ack > input` from `#ack-all`, and exclude `.wb-held` ack rows in `syncAll` so checking ack-all neither ticks/un-holds deferred acks nor gets stuck in an unchecked/indeterminate state because of held acks.
  - *Rejected:* Allowing `#ack-all` to check held acks while suppressing only the unhold POST (still stages held acks into composer submission).

- **(7775) [technical, auto-confirmed] Server-backed `all_open` / `topics` mode on `POST /s/<id>/board/holds` for complete Hold-all coverage.**
  - Extend `POST /s/<id>/board/holds` (`wsdashboard/board_hold_route.go:159-204`) with optional additive fields `all_open?: boolean` and `topics?: string[]` (optional topic-stem filter when `all_open: true`). When `all_open: true`, resolve all matching open unheld ask IDs server-side from `BoardDB` (covering auto-folded `data-size="fold"`, virtualized `data-wb-virtual="1"`, and closed `<details>` items regardless of DOM detachment) and persist holds via `SetBoardHolds` (`BoardHoldSource` method at `wsdashboard/page.go:69`; implemented at `mcp/dashboard_page_board.go:412-413`, wrapped at `wsdashboard/agent_sessions.go:876`; backed by `(*BoardDB).SetHolds` at `wswhiteboard/board_db_holds.go:235`), returning the updated `held` ID set (preserving exact explicit-`ids` request validation and response byte shape when `all_open` is omitted/false).
  - Update `wsdashboard/assets/dashboard-board-mount.js:314-332` and `wswhiteboard/assets/pill.js:413-540` ("Hold all"):
    - In unfiltered view (no active topic-state filter), hold ALL unheld open asks across the board via `{ all_open: true, held: true }` and show the true board-wide unheld open count in the confirm dialog.
    - When a topic-state filter IS active, pass `{ all_open: true, topics: <matching topic stems>, held: true }` so folded/virtualized/collapsed asks inside matching topics are held too, and explicitly state in the confirm copy when additional unheld open asks exist in filtered-out topics.
  - Update `wsdashboard/testdata/board-bulk-hold.browser.cjs` and `wsdashboard/board_bulk_hold_browser_test.go` (`TestBoardBulkHoldBrowser`) to test both unfiltered all-open hold across folded/virtualized topics and filtered-scope hold with explicit hidden-count disclosure, alongside explicit-`ids` batch persistence.
  - *Rejected:* DOM-only traversal without server `all_open` (misses topics detached by `dashboard-board-virtual.js:288-336`); altering the explicit-`ids` JSON response shape.

- **(7776) [technical, auto-confirmed] Add hold-filtered `OpenUnheldAskIDs` for rail attention and companion while preserving raw `OpenAskIDs`.**
  - Add `(*State).OpenAskIDsExcluding(held map[int]bool) string` (mirroring `OpenAskCountExcluding` `:183` and `OpenAckIDsExcluding` `:240` in `wswhiteboard/store.go`, reusing `makeHeldSet`) and expose `OpenUnheldAskIDs string` on dashboard session records/rail summaries (`wsdashboard/index.go`, `Session.OpenAskIDs` at `:36`, `SessionData` at `:137`, copy at `:1144`; `rail_open_asks.go`; `mcp/dashboard_sessions_sweep.go:89`; held set from `record.boardHeld`, `mcp/session_auth.go:139`).
  - Keep raw `OpenAskIDs` unchanged for archive expiry proof (`wsdashboard/session_archive_child_expiry_proof.go:266`), archive ladder (`wsdashboard/session_archive_ladder.go:39`), rail ask-context gating (`wsdashboard/rail.go:170`), persisted index compatibility (`wsdashboard/index_persistence.go:80,91,141`; `index_persistence_test.go`), and existing raw `data-asks` contracts (`board_hold_route_test.go:242-255,278`, `mcp/dashboard_board_hold_test.go:41-42,89-90`, `rail_open_asks_test.go:118-129` `TestRailOpenAsksReaskSettledAndBoardHolds`).
  - Route `OpenUnheldAskIDs` to companion and rail-attention consumers: `wsdashboard/companion_director.go:346`, `wsdashboard/conv_companion.go:137`, `wsdashboard/companion_live_context.go:98`, `mcp/conv_tools_companion.go:153-154`, and additive `data-unheld-asks` on rail rows (`wsdashboard/pageview_rail_row.go:390`, field at `:106`; `wsdashboard/assets/dashboard.tmpl:659,683`). Update `wsdashboard/assets/rail-attention.js:151` (`rowAsks`) to read `data-unheld-asks` (falling back to `data-asks` only when `data-unheld-asks` is absent) so held IDs never trigger rail attention pulses or companion alerts.
  - *Rejected:* Filtering canonical `OpenAskIDs` in place (would allow archive proof to ignore held user questions and break raw `data-asks` identity tests).

- **(7777) [technical, auto-confirmed] Shipped-surface boundary and wsflow mirroring.**
  - All new `whiteboard.update` `info:` strings and `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` text must obey `ai-docs/manuals/shipped-surface-boundary.md` (no repo-internal ticket stems, paths, or commit hashes) and follow `ai-docs/manuals/wsflow-mirroring.md`.
  - Grounded fact: `wsflow-mirroring.md:60-63` retires the two-tree mirrors (edit `agents-plugin-wsflow/rsrc/` directly; `whiteboard-executor.md` has no other tracked copy). The edit instead requires regenerating the shipped digest in `agents-plugin-wsflow/rsrc/manifest.json:91` (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`, or `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest` from `agents-plugin-tool/`, per `wsflow-mirroring.md:71-87`) and updating executor prompt snapshots in `mcp/whiteboard_prompt_digest_test.go` (`TestBoardSidecarPromptDigest*`, `TestBoardSidecarPromptSnapshot*`). `whiteboard-executor.md` is 8,029 B on `HEAD`; `261225-bug-whiteboard-executor-playbook-read-split-under-host-cap` adds a size-cap guard on the executor's playbook reads.

- **(7778) [technical, auto-confirmed] Carry `data-unheld-asks` through the client rail fast path.**
  - `wsdashboard/assets/rail-sources.js` caches rows and forwards only `data-asks` to both rail attention and the companion: `rowRecord` (`:93`), `rowInputSignals` (`:146-150`, feeding `WsCompanion.observeRail` at `dashboard-stream-connect.js:405`), and `rowInputAttentionRows` (`:153-164`, used at `dashboard-stream-connect.js:397-398`). Carry `data-unheld-asks` through all three: record it on the row, expose `unheldAsks` in the companion snapshot, and answer `getAttribute("data-unheld-asks")` in the proxy. Without this, the fast path falls back to raw `data-asks` and held IDs still pulse and reach the companion.
  - `unheldAsks` over filtering `asks` in place, because `asks` keeps its raw meaning wherever it is already consumed. Update the `frontend-loaf-phase1.test.js:256-257` stubs if their shape is asserted.
  - *Rejected:* Updating only `rail-attention.js` and the server template, which leaves the cached/fast rail path and the client companion leaking held IDs.

- **(7779) [technical, auto-confirmed] `all_open` request-mode edge semantics on `POST /s/<id>/board/holds`.**
  - `all_open: true` requires `held: true`; `all_open: true` with `held: false` returns 400 (no bulk unhold-all mode is added).
  - `all_open: true` with a non-empty `ids` returns 400 (the two modes are exclusive); `topics` without `all_open: true` returns 400.
  - `topics` matches canonical topic stems; unknown stems match nothing and are not an error. An empty or absent `topics` with `all_open: true` means the whole board.
  - The `all_open` response reuses the explicit-`ids` shape `{"held":[...],"changed":[...]}` with string IDs, so one client parser serves both modes.
  - *Rejected:* Silently ignoring `ids` or `topics` in the conflicting cases (hides client bugs) or adding a distinct response shape for `all_open` (second parser, no benefit).

- **(7780) [technical, auto-confirmed] Suggested commit order inside Phase 1.**
  - Land the goals as separate reviewable commits: Goal 2 (rebind), Goal 1 (agent visibility and executor rule), Goal 5 with `(7778)` (unheld IDs), Goal 3 (client auto-unhold and ack-all), Goal 4 (`all_open` route then Hold-all UI), Goal 6 (compat row and remaining tests). Server-side changes go first so client changes test against final server behavior.
  - *Rejected:* Splitting into separate phases, because the Owner chose one bundled ticket (`(7524)=a`) and the done-when criteria are per-goal already.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- SQLite `item_holds` table schema (`item_id INTEGER PRIMARY KEY, loaded_at TEXT, item_changed INTEGER`) stays unchanged; rebind updates `item_changed` in the existing write transaction.
- `POST /s/<id>/board/holds` explicit-`ids` mode must preserve exact existing validation and response byte shape (`board_hold_route_test.go:397-400`).
- Raw `OpenAskIDs` and rail `data-asks` retain all open IDs for archive expiry proof and existing contract tests; hold-filtered IDs flow through `OpenUnheldAskIDs` and `data-unheld-asks`.
- Unified test wait criteria (`ai-docs/manuals/testing.md`): no new raw `time.Sleep`, `time.After`, or per-test JS/Playwright timeouts; browser tests run under `//go:build browser` with the durable Playwright env.
- Hot-path I/O discipline (`ai-docs/manuals/performance.md`): hold filtering and `OpenUnheldAskIDs` compute purely from in-memory `BoardDB.holds` / `record.boardHeld` with zero extra disk/SQLite reads per render or sweep.
- Asset size: the 261224 mechanical-split waves kept fragments under 35,840 B (`e57f606b7a`) or 30,720 B (`daf26bf9b1`). On `HEAD`, `wsdashboard/assets/dashboard-board-mount.js` is 34,542 B; `pill.js` is 23,345 B, `pill-ui.js` 26,171 B, `form.js` 18,138 B, `rail-sources.js` 15,365 B, `rail-attention.js` 23,948 B. No enforcing test was found (`git grep` over `ai-docs/manuals/frontend-authoring.md` and `internal/**/*_test.go`); keep additions to `dashboard-board-mount.js` lean.

## Prior Decisions

- f6e4351fbd (2026-11-22, commit): "The hold fingerprint hashed only the rationale's text, so a patch that pointed a rationale link at a new destination under the same label (which does not move the ask timestamp) left the ask held" — bearing: contradiction-candidate
- 261126-feat-ws-board-topic-header-hold-counts-and-rail-dot (2026-11-26, commit 97d32fef60): "add daemon-persisted item_holds table to BoardDB with schema_version=1 (T1 display-degraded), same-tx auto-clear" — bearing: constrains
- 261126-feat-ws-board-topic-header-hold-counts-and-rail-dot (2026-11-26, commit 97d32fef60): "SetHold writes only item_holds in one WAL tx without bumping generation/Revision() so WhiteboardStores.changed never nudges agents" — bearing: constrains
- 51881033ff (2026-11-26, commit): "fix(wswhiteboard): ignore stale out-of-order hold route responses in pill.js" — bearing: constrains
- 261204-feat-whiteboard-bulk-hold-button-api-and-agent-held-visibility (2026-12-04, commit a519c71179): "Auto-confirmed technical decisions (2209)-(2212) cover single-transaction BoardDB.SetHolds + POST /s/<rid>/board/holds semantics, wswhiteboard.QueryWithHolds/FormatQuery [held] and (N held) text annot" — bearing: supports
- 22f17962c4 (2026-12-04, commit): "fix(wswhiteboard): guard batch hold reconciliation against stale completed snapshots" — bearing: constrains
- 261224-refactor-split-wswhiteboard-pill-js-slot4 (2026-12-24, commit daf26bf9b1): "Mirrored streamParts/pageStreamFiles classic-IIFE fragment assembly in render_assets.go so pill.js and pill-ui.js remain contiguous in both form bundle output and FrameFiles source maps." — bearing: constrains
- 261224-refactor-split-dashboard-rail-overview-usage-assets (2026-12-24, commit e57f606b7a): "T0 transparent verbatim mechanical split under Wave 1 Batch 2B (Owner (6927)=a, (6928)=a): all nine fragments are < 35,840 B, LF-only" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wswhiteboard store.go, store_apply.go, board_db_holds.go, board_db_write.go, board_index.go, assets pill.js, pill-ui.js, form.js; mcp whiteboard_tools.go, whiteboard_seen.go, whiteboard_index.go, dashboard_sessions_sweep.go, conv_tools_companion.go; wsdashboard board_hold_route.go, index.go, rail_open_asks.go, pageview_rail_row.go, companion_director.go, conv_companion.go, companion_live_context.go, assets dashboard.tmpl, dashboard-board-mount.js, rail-attention.js, rail-sources.js; agents-plugin-wsflow/rsrc whiteboard-executor.md, manifest.json; ai-docs/manuals/release-compatibility.md |
| scope.surface | cross-module | wswhiteboard, mcp, wsdashboard packages, their JS assets, and the shipped wsflow executor playbook |
| scope.new_public_symbol | yes | wswhiteboard (*State).OpenAskIDsExcluding; IndexItem.Held; wsdashboard Session.OpenUnheldAskIDs |
| scope.new_type_contract | yes | board_index held and held_item_ids JSON keys; POST /s/id/board/holds all_open and topics request fields; rail data-unheld-asks attribute; item_holds rebind semantics with unchanged schema |
| scope.test_surface | existing | wswhiteboard board_db_holds_test.go, pre_existing_test.go, board_index_test.go, testdata/pill-hold.test.cjs; mcp whiteboard_seen_test.go, whiteboard_index_test.go, whiteboard_tools_test.go, dashboard_board_hold_test.go, conv_tools_companion_test.go, dashboard_projection_test.go, whiteboard_prompt_digest_test.go; wsdashboard board_hold_route_test.go, rail_open_asks_test.go, companion_live_context_test.go, testdata/rail-attention.test.cjs, four browser tests; no existing form.js ack-all test found |
| complexity.reuse_points | confirmed | OpenAskCountExcluding store.go:183, OpenAckIDsExcluding :240, makeHeldSet; BoardDB.HeldIDs board_db_holds.go:26; SetBoardHolds page.go:69; wbPill.isHeld pill.js:332-337; interacted check dashboard-board-virtual.js:72-78 |
| complexity.side_effect_risk | high | changes persisted item_holds clear semantics inside the board write tx, the client auto-unhold trigger used by about ten answered callers, the bulk hold route, rail attention and companion inputs, and the shipped executor prompt digest |
| risk.correctness | high | rebind must separate non-reask patches from ReaskedAt advances using beforeState items; client predicate narrowing must keep counts and hold hiding consistent across pill.js and pill-ui.js; all_open must match exactly the open unheld asks |
| risk.fit | moderate | follows the existing Excluding projection pattern and additive JSON keys; data-unheld-asks must also be carried through the rail-sources.js fast path and board-index budget cost functions |
| risk.test | moderate | browser suites need the durable Playwright env; pill-hold.test.cjs and rail-attention.test.cjs are harness-free node scripts with no Go runner found; three tests pin held ids in raw OpenAskIDs and must stay green |
| risk.security_or_contract | moderate | T0 additive shipped wire fields; explicit-ids holds response bytes pinned by board_hold_route_test.go:397-400; executor prompt digest and manifest.json pin the shipped playbook |

## Phases

### Phase 1: Fix all four held-question leak paths and preserve holds on non-reask patches

#### Goals
1. **Agent hold visibility & nudge suppression (`wswhiteboard`, `mcp`, `agents-plugin-wsflow`):**
   - Filter held IDs out of `Outcome.PreExistingOpenAsks` before `whiteboardSeen.remind(...)` (`mcp/whiteboard_tools.go`).
   - Add additive `Held bool` (`json:"held,omitempty"`) to `wswhiteboard.IndexItem` and `mcp.boardIndexItem`, plus `HeldItemIDs []int` (`json:"held_item_ids,omitempty"`) to `boardIndexTopicSummary` (`board_index.go`, `mcp/whiteboard_index.go`).
   - Emit a concise `info:` line in `whiteboard.update` when a `wb:patch` modifies a held item (indicating preserved vs cleared).
   - Count the new `held` / `held_item_ids` keys in the board-index byte-budget cost functions (`mcp/whiteboard_index.go` `itemCost` / `markerCost`).
   - Add the do-not-modify-`held: true`-unless-dispatched rule to `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md`, regenerate the `agents-plugin-wsflow/rsrc/manifest.json` digest, and update executor prompt digest/snapshot tests (`mcp/whiteboard_prompt_digest_test.go`).
2. **Non-reask `wb:patch` hold preservation (`wswhiteboard`):**
   - Update `boardHoldClears` (`board_db_holds.go`), `boardApplyHoldClears`, and `board_db_write.go` so non-reask patches (`Status == StatusOpen`, `LoadedAt` unchanged, `afterItem.ReaskedAt == prevItem.ReaskedAt`) rebind `item_holds.item_changed = afterItem.Changed` in the same SQLite transaction and in `b.holds`, while reopen/retitle/class/options (`ReaskedAt` advanced), answer/close/withdraw, and `LoadedAt` reload still clear holds.
3. **Client auto-unhold narrowing & bulk ack-all skip (`wswhiteboard/assets`):**
   - Narrow `applyHoldDOM` (and `applyServerHeld` hold-hiding) in `pill.js` to an explicit active answer-control predicate (`.opt[aria-pressed="true"]`, checked ack/ck input, `data-no`) — excluding `WsBoardNotes` draft notes, restored notes, `sent-held`, and `sent-sent`.
   - Update `form.js` `#ack-all` toggle and `syncAll` to skip `.wb-held` rows.
4. **Server-backed Hold-all scope (`wsdashboard`, `wswhiteboard/assets`):**
   - Add optional `all_open?: boolean` and `topics?: string[]` mode to `POST /s/<id>/board/holds` (`board_hold_route.go`) resolving matching unheld open asks server-side from `BoardDB` while preserving explicit-`ids` contract and response shape, with the edge semantics of `(7779)`.
   - Update `dashboard-board-mount.js` / `pill.js` Hold-all flow so unfiltered Hold-all holds all open asks (including auto-folded/virtualized topics and closed `<details>`), and filtered Hold-all holds all open asks in matching topics while explicitly disclosing the count of excluded filtered-out unheld asks in the confirm message.
5. **Hold-filtered `OpenUnheldAskIDs` for rail attention & companion (`wswhiteboard`, `wsdashboard`, `mcp`):**
   - Implement `(*State).OpenAskIDsExcluding(held map[int]bool)` (`store.go`) and wire `OpenUnheldAskIDs` through `dashboard_sessions_sweep.go`, `index.go`, and `rail_open_asks.go` while leaving raw `OpenAskIDs` unchanged.
   - Feed `OpenUnheldAskIDs` to `companion_director.go`, `conv_companion.go`, `companion_live_context.go`, `mcp/conv_tools_companion.go`, and rail `data-unheld-asks` (`pageview_rail_row.go`, `dashboard.tmpl`, `rail-attention.js` with fallback to `data-asks`).
   - Carry `data-unheld-asks` through `rail-sources.js` `rowRecord`, `rowInputSignals` (companion), and `rowInputAttentionRows` (attention proxy) per `(7778)`.
6. **Compatibility row & tests:**
   - Append the T0 scenario row in `ai-docs/manuals/release-compatibility.md` (next free row, expected Row 90).
   - Add/update Go unit tests (`wswhiteboard`: `board_db_holds_test.go`, `pre_existing_test.go`, `board_index_test.go`; `mcp`: `whiteboard_seen_test.go`, `whiteboard_index_test.go`, `whiteboard_tools_test.go`, `dashboard_board_hold_test.go`, `conv_tools_companion_test.go`, `dashboard_projection_test.go`, `whiteboard_prompt_digest_test.go`; `wsdashboard`: `board_hold_route_test.go`, `rail_open_asks_test.go`, `companion_live_context_test.go`), harness-free node tests (`wswhiteboard/testdata/pill-hold.test.cjs`, `wsdashboard/testdata/rail-attention.test.cjs`, `wsdashboard/testdata/composer-send-hold.test.cjs` via `composer_send_hold_test.go`), and browser tests (`TestBoardBulkHoldBrowser` + `board-bulk-hold.browser.cjs`, `TestBoardHoldPillBrowser` + `board-hold-pill.browser.cjs`, `TestComposerSendHoldBrowser` + `composer-send-hold.browser.cjs`, `TestRailAckRollupBrowser` + `rail-ack.browser.cjs`) covering all four fixes and regressions, including a new `form.js` `#ack-all` held-row case (no existing coverage found).

#### Contract Sketches (Literal)
```go
// wswhiteboard/board_index.go & mcp/whiteboard_index.go (additive T0)
type IndexItem struct {
    ID    int    `json:"id"`
    Kind  string `json:"kind"`
    Title string `json:"title"`
    Held  bool   `json:"held,omitempty"`
}

// boardIndexTopicSummary (additive T0)
type boardIndexTopicSummary struct {
    // existing fields unchanged...
    OpenItemIDs      []int `json:"open_item_ids,omitempty"`
    HeldItemIDs      []int `json:"held_item_ids,omitempty"`
    OmittedOpenItems int   `json:"omitted_open_items,omitempty"`
}

// wswhiteboard/board_db_holds.go (transactional rebind vs clear)
// Inside boardHoldClears(before, after, holds):
// - after.LoadedAt != h.LoadedAt                     -> clearAll
// - item missing or afterItem.Status != StatusOpen   -> clear(id)
// - afterItem.Changed != h.Changed:
//     - afterItem.ReaskedAt == prevItem.ReaskedAt    -> rebind(id, afterItem.Changed)
//     - else (reopen/retitle/class/options changed)  -> clear(id)

// wsdashboard/board_hold_route.go (additive T0 request mode on POST /s/<id>/board/holds)
// Existing request fields on HEAD (board_hold_route.go:159-162) are IDs []json.RawMessage and Held *bool.
type boardHoldsRequest struct {
    IDs     []json.RawMessage `json:"ids"`
    Held    *bool             `json:"held"`
    AllOpen bool              `json:"all_open,omitempty"`
    Topics  []string          `json:"topics,omitempty"`
}

// wswhiteboard/store.go (mirrors OpenAskCountExcluding / OpenAckIDsExcluding)
func (s *State) OpenAskIDsExcluding(held map[int]bool) string
```

```html
<!-- wsdashboard/assets/dashboard.tmpl:659,683 (additive T0 rail attribute) -->
data-asks="{{.OpenAskIDs}}" data-unheld-asks="{{.OpenUnheldAskIDs}}"
```

#### Verification
All commands run from `agents-plugin-tool/`.
- `go test -race ./internal/wswhiteboard ./internal/wsdashboard ./internal/mcp`
- `go test -tags browser -count=1 ./internal/wsdashboard -run 'TestBoard.*Hold|TestComposerSendHold|TestRailAck'` (with durable Playwright env)
- `node internal/wswhiteboard/testdata/pill-hold.test.cjs` and `node internal/wsdashboard/testdata/rail-attention.test.cjs` (harness-free; no Go runner found)
- `go test ./internal/wsrsrc ./internal/mcp -run 'TestShipped|TestBoardSidecarPrompt'` (manifest digest, shipped playbook, and executor prompt digest checks; there is no `TestMirror*`/`TestPack*` and no `cmd/ws-mcp` mirror test on `HEAD`)
- `go vet ./...`

#### Done when
- Held asks are excluded from `PreExistingOpenAsks` reminders, surfaced via `held: true` / `held_item_ids` in `board_index`, noted in `whiteboard.update` `info:` when patched, and protected in `whiteboard-executor.md`.
- Non-reask `wb:patch` edits rebind `item_holds.item_changed` in the write transaction and keep holds active, while reopen/retitle/class/options/close/answer/reload still clear holds.
- Typing or restoring a draft note, having `sent-held` / `sent-sent`, or clicking bulk `#ack-all` no longer un-holds held items in DOM or SQLite.
- Unfiltered "Hold all" holds all open asks including auto-folded/virtualized topics and closed `<details>` via server-side `all_open: true`, filtered "Hold all" discloses excluded filtered-out unheld asks, and explicit-`ids` `POST /board/holds` keeps its exact byte shape.
- Companion and rail attention consume `OpenUnheldAskIDs` / `data-unheld-asks` with zero held-ID leaks, while raw `OpenAskIDs` and archive proof remain intact.
- T0 compat scenario row added in `ai-docs/manuals/release-compatibility.md` and all unit + browser tests pass under `-race` / `//go:build browser`.

### Result (94983dc82d) - 2026-12-25

**What landed.** Range `97a5e655f9..94983dc82d`; the net ticket diff after the develop merges is `19a3834536..94983dc82d`.
- **Goal 2.** `afde14cdc9`: `boardHoldClears` now returns rebinds. A patch that leaves `LoadedAt`, `ReaskedAt` and `Asked` unchanged and keeps the item open runs `UPDATE item_holds SET item_changed` inside the commit tx and updates `b.holds` in memory. `holdRev` is not bumped on a rebind-only commit. Re-ask, reopen, answer, close, withdraw and reload still clear the hold. The rationale-link retarget case (`f6e4351fbd`) now keeps the hold, per (7772).
- **Goal 1.** `b21f6c2041`, `fef7259eca`, `0f6e456e05`:
  - `BoardDB.Apply` snapshots holds under the board lock and drops held IDs from `PreExistingOpenAsks`.
  - `Outcome.HeldPatches` drives one `whiteboard.update` `info:` line: kept, cleared because the question changed, or cleared because the item is no longer open.
  - `board_index` gains `held` / `held_item_ids`, counted exactly by the byte-budget cost functions. `indexHoldRev` invalidates the index memo.
  - The generated `whiteboard.execute` return shape and its return-shape baseline are regenerated.
  - The executor playbook gains a held-item rule. An intent that only targets held items confirms via `whiteboard.query` and reports the skip, which keeps the merged zero-commit detection at `noop`.
  - The manifest digest is regenerated.
- **Goal 5.** `cb29c6bf23`:
  - New `(*State).OpenAskIDsExcluding([]int)`.
  - `OpenUnheldAskIDs` is an in-memory projection on the sweep, index and rail paths and is not persisted. Hydration rebuilds it from `CountPolicy` and leaves it empty when holds are partial.
  - `data-unheld-asks` is emitted only when it differs from `data-asks`.
  - `rail-attention.js` `rowAsks`, the `rail-sources.js` `rowRecord` / `rowInputSignals` / attention proxy, and the companion stage signals all read the unheld set, falling back to `data-asks` only when the attribute is absent.
  - Companion director, conv and live-context consumers are switched. Raw `OpenAskIDs` / `data-asks` are unchanged.
- **Goal 3.** `f742a0b65a`, `acbbe8e666`: `explicitAnswer(el)` now gates `applyHoldDOM`, `applyServerHeld`, `revertHold` and the batch-rollback restore. Notes and sent marks never trigger an unhold. `#ack-all` and `syncAll` skip held acks.
- **Goal 4.** `efc635970a`, `382d6a971a`, `37679ebf15`, `0d5eacef27`:
  - `POST /board/holds` adds `all_open` and `topics` with the edge semantics of (7779), resolved and written atomically by `BoardDB.SetOpenHolds` under `b.mu`.
  - A review repair adds an optional `expect_count` / `max_id` bound: on mismatch the route returns 409 `{count,max_id}` and writes nothing, and the page re-prompts. Hold all therefore holds only what the user confirmed.
  - The Hold-all UI uses this mode and discloses the count of hidden filtered-out asks, in all 11 locales.
  - Explicit-ids mode is byte-identical (`TestBoardHoldsRouteBatch` untouched).
- **Goal 6.** `d70724dac7`, `727994303d`, `94983dc82d`: compat Row 90 (T0), placed between develop's Rows 89 and 91.
- Integration merges with develop: `eb9c0c6d46` (35a05f121c, #375) and `0fe7cd82a7` (19a3834536, #417). Both conflicts were additive.

**Verification.**
- `go build ./...` and `go vet ./...`: ok, 0 warnings.
- Focused `-race` on the final head, all ok:
  - wswhiteboard: BoardDB / BoardIndex / OpenAsk / CheckRows / Pill / Form / PreExisting / Apply.
  - wsdashboard: BoardHold / Rail / Companion / AssetSource.
  - mcp: SetOpenBoardHolds / BoardHold / WhiteboardSidecar / Shipped / BoardSidecarPrompt / ExecutorCatalog / WhiteboardUpdate / BoardIndex.
  - The broader mcp selector set (TestWhiteboard*, Dashboard*, Companion*, ToolCatalog, ToolsGolden, DocReturnShape, CodeMode, ConfigTune) passed after the develop merges.
- Full-package wswhiteboard `-race` passed before the merges. Full-package mcp and wsdashboard `-race` ran past 40m on the saturated lock pool; the only failures were deadline-clamped ones at the timeout, so the focused runs above replace them.
- `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`: ok. `generate-package-assets.py --check`: ok.
- Browser suites pass with no SKIP: `TestBoardBulkHoldBrowser`, `TestBoardHoldPillBrowser`, `TestBoardHoldScrollBrowser`, `TestBoardPanelFullscreenHoldBrowser`, `TestComposerSendHoldBrowser`, `TestRailAckRollupBrowser`.
- Failures that also occur on the base commit `97a5e655f9`, checked in a pooled base checkout:
  - `TestBoardHoldHeaderOverviewRailBrowser`: overview width 632 !== 360.
  - `pill-hold.test.cjs`: 2 cases (tbar chips, in-card find).
  - `board-hold-all.test.cjs`: the gallery `desktopShell` case.

**Review.**
- Full scope, four `:large` lenses over `19a3834536..727994303d`.
- Correctness found 1 Important: Hold all held asks the user never confirmed. It was fixed in `0d5eacef27`, and a Round 2 `correctness:large` review over `727994303d..94983dc82d` came back clean with 2 Minor.
- Fit, test and performance were clean, with Minors only.
- Deferred Minors:
  - A false rail/companion pulse after a cold restart when holds are partial.
  - The fire-and-forget unhold for explicitly answered asks after Hold all.
  - Dead `visibleOpenAsks`, and duplicated batch-POST code.
  - `syncHoldAll` cost per toggle.
  - No stale-session guard on the 409 re-prompt.
  - The count-preserving swap blind spot of the `expect_count` / `max_id` bound.

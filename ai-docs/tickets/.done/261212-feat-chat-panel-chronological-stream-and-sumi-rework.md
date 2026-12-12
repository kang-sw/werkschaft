---
title: 대화창 전면 개편: 서버 시간순 평탄 스트림·먹물 번짐 5단계 UI·ws/do 하위 호출 추적·공용 출력 패널 통합
related:
  261110-epic-ws-dashboard-agent-host: host dashboard conversation surface
  261206-feat-code-mode-shared-fs-and-raw-blobs: supplies ws/do code-mode execution and invokeDoTool sub-calls
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ee8be7b5b4582254
sage-review-completeness-reviewed: ee8be7b5b4582254
completed: 2026-12-13
---

# Chat Panel Rework: Chronological Flat Stream and Sumi Five-Tier UI

## Background

The FE-only prototype (`627acc9ad646b8850b270487f3bf84bf74f62e31` on `impl/develop/fe-chat-panel-rework`) failed live inspection because Go server-side `groupTurnSummaries` (`conversation_turn_summary.go:317-626`, invoked at `pageview_conversation.go:123`) folds tool entries with non-nil summaries and eligible unsuppressed mail/mail-kind wake entries into `TurnSummary` at the first folded entry for completed turns, or bottom-mounted `LiveTurnSummary` (`r-convlive`) for active turns. Idle open spans fold only with tools, at least three mails, or at least two mails including a mail wake; smaller plain-mail spans remain standalone (`agents-plugin-tool/internal/wsdashboard/conversation_turn_summary.go#L338-L380`, `#L469-L626`). Active-span absorption (`TurnLiveAbsorbed`) pushes newer `RingUser`/`RingReply` messages above older tool/mail bundles and creates giant accordion bundles (the localized tool-call/mail-count summary header). Dead WB-only visual folding (`foldPlainTurn`/`TurnPlain`/`data-replies`) and legacy `origin.whiteboard` pills also survived in Go and templates.

Goal: deliver a unified, truly chronological flat conversation stream across Go and FE with the approved Option A · Sumi (ink diffusion) five-tier visual system, real `ws/do` inner-call hierarchy, `WsConvMotion` v2 live paint-stroke choreography, and full resolution of all eight owner-reported live-UI visual defects. Track A delivers FE and Go together.

## Decisions

- **Unified advanced conversation panel (`(3635)=a`):** Lead, Child drawer, Saved history, and Messenger/Popout share one unified conversation renderer. Retire whiteboard-only visual folding/clustering (`dashboard-whiteboard-only.js` DOM folding/MutationObserver, Go `foldPlainTurn`/`TurnPlain`/`data-replies`) and remove the legacy whiteboard origin pill (`origin.whiteboard` in `{{define "origin"}}` at `dashboard.tmpl:471`). Preserve `POST /s/{rid}/whiteboard-only` (`{whiteboard_only, whiteboard_only_rev}`) and `Record.WhiteboardOnly` strictly as prompt-posture-only (`whiteboard_first` composer flag and system instructions).
  - Rejected: keeping separate WB-only visual folding or cloning DOM nodes in `dashboard-whiteboard-only.js`.
- **True chronological interleaving and flat always-expanded tool rows (`(3636)=a`, `(3663)=a`):** Retire Go server-side `groupTurnSummaries` (`collapseCompletedTurnSpan`, `collapseOpenTurnSpan`, `TurnAbsorbed`, `TurnLiveAbsorbed`, `TurnSummary`, `LiveTurnSummary`). Render `RingUser`, `RingReply`, `RingWhiteboardEffects`, `RingTools`, `RingMail`, `RingWake`, `RingCompact`, and `RingTurn` directly in exact chronological ring order in `r-entries`. Keep `r-convlive` strictly for currently in-flight live state (`ToolGap`, streaming partial reply, active spinner/permission/reasoning) and promote flushed entries into `r-entries` by key without scroll jump or duplicate rows.
  - Supersedes `261126-epic-ws-dashboard-conversation-ux-restyle` (in-span `RingMail`/mail-kind `RingWake` folded into `TurnSummaryView`) and `177f24402` (per-turn collapsed tool summary). Their per-turn token/duration metadata stays binding and moves to the `RingTurn` micro-footer under `(3666)=a`.
  - Rejected: FE-only CSS/JS unwrapping on top of Go `TurnSummary`/`LiveTurnSummary` absorption, which caused chronological inversion and fought SSE `mergeEntries`/`ConvoScroll`.
- **Approved Option A · Sumi five-tier visual system and motion (`(3660)=a`):** Adopt the approved visual reference [mockup](../../assets/mockups/261212/chat-panel-rework-tones/index.html) (whiteboard panel `p361`); the comparison target inside the 4-tone study file is the default `body[data-tone="sumi"]` tone (`data-wash="subtle"`), not `brush`/`mineral`/`pigment`:
  - T1: Whiteboard effect cards (`wb:`, cool-white ink-wash accent).
  - T2: Lead replies and User messages (primary reading weight).
  - T3-1: Subagent spawn cards (`data-sumi="spawn"`).
  - T3-2: Mail rows (`recv`/`send`, quiet and distinct).
  - T3-3: Always-expanded one-line extreme-dim (`-1` font step) tool rows preserving duration and token badges, refined hover magnifier, and clickable indented `ws/do` inner-call rows (`do-<execution>-<step>`).
  - `WsConvMotion` v2 2D canvas live paint-stroke entry choreography: live-arrival only, never replayed on history/re-render or stream-to-final commit; honors `prefers-reduced-motion`; `ConvoScroll` remains sole scroll-position owner.
- **Owner live-UI feedback mandatory fixes (`(3662)`):** Resolve all eight concrete defects from live screenshot review:
  1. Zero chronological inversion and zero giant tool-call/mail-count summary header/bundle.
  2. Whisper-quiet turn-end audit micro-footer on `RingTurn`: no loud bold white turn header competing with T1/T2; preserve audit/thought/system inspection and token/duration readout.
  3. Truncation priority on one-line tool rows: tool name protected (`flex-shrink: 0`), while description/args truncate cleanly with ellipsis (`flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis`).
  4. Hover magnifier / audit inspect trigger: compact, refined, vertically centered inline with the one-line row; no stiff misaligned box.
  5. Consistent vertical rhythm, spacing, and left/right alignment across all five tiers (user, lead, WB card, compaction divider, mail, spawn, tool runs).
  6. WB effect cards (`wb:`): timestamp lives cleanly inside card chrome, with no orphaned floating timestamp, zero right-edge clipping, and zero redundant whiteboard origin pill.
  7. Compaction divider (`RingCompact`): whisper-quiet divider row, not a loud white pill.
  8. `ws/do` inner calls: real indented clickable rows without script-text guessing; graceful single-row fallback when no inner calls exist.
- **Track A FE+Go integrated delivery (`(3663)=a`):** Deliver Go backend flat-stream and `ParentID` plumbing with the FE Sumi redesign under one Track A ticket rather than piecemeal FE-only patches.
- **Compatibility Tier: T0 transparent.**
  - On-disk ring (`wslive/ring.go:60-125,239`, `wslive/toolsummary.go:62-96`, `wslive/snapshot.go:508-560`): `RingEntry`/`RingTurn` unchanged; additive `ParentID string` with `json:"parentId,omitempty"` on ring-persisted `ToolCallArgs` is ignored by older binaries and omitted when empty (T0). `BatchCall` is an in-memory struct with untagged fields, so it gains an untagged `ParentID string` only.
  - HTTP/JSON/SSE: `/s/{rid}/audit/events` (`audit_routes.go:204` / `audit_query.go:59-88`) already emits `parent_id`; `POST /s/{rid}/whiteboard-only` (`whiteboard_only_route.go:14-89`) unchanged; SSE `keyedRows` `{hash, order, rows}` unchanged; `PageData`/boot JSON/config keys unchanged (T0).

- **Compact Messenger (`(3665)=a`):** The 360px popout keeps flat chronological one-line extreme-dim tool rows, with descriptions truncated cleanly for narrow width. This preserves unified rendering and chronological traceability.
  - Rejected: CSS collapse/hiding of individual tool rows in `data-compact="1"` with a single compact turn-end summary, which would recreate a separate folding mode.
- **Every-turn audit micro-footer (`(3666)=a`):** Always render an ultra-quiet single-line micro-footer on every completed `RingTurn`, including zero-tool turns, so duration, tokens, `thinking`, and audit inspection remain consistently accessible.
  - Rejected: conditional omission on pure conversation turns; metadata access must not disappear by turn type.
- **Sequential integrated implementation and safe landing (`(3667)=ok`):** Use two sequential phases: Phase 1 flat Go stream, T0 `ParentID` plumbing, and minimal coupled JS compatibility updates; Phase 2 full Sumi design, eight-point polish, motion, and visual verification. Phase 2 depends on Phase 1's flat DOM and `data-do-parent` emission.
  - **Atomic merge guardrail:** Phase 1 MUST retain the implementation branch (`next: keep-branch`) and MUST NOT merge separately into `develop`. Both phases land atomically into `develop` only after Phase 2 completes all tests and side-by-side mockup verification.
  - **Non-breaking intermediate state:** Phase 1 includes `dashboard-whiteboard-only.js` visual fold removal, `dashboard-board.js` `wbFoldSync` call removal, `dashboard-conversation.js` `dedupTurn`/`data-turn-absorbed` removal, `dashboard-frames.js`/`dashboard-conversation-frames.js` `data-wb-folded` cleanup, and affected Go/CJS/browser contract tests (`(3680)`). Its intermediate commit must render functionally with green tests. Phase 2 owns full redesign CSS, all eight visual fixes, `WsConvMotion` v2 choreography, Compact Messenger/zero-tool footer styling, and Playwright/mockup comparison.
  - Plumb `meta[mcpframe.ToolCallIDMeta]` -> normalized `wsaudit.NormalizeID` -> `RecordDoSubCall` -> `BatchCall`/`ToolCallArgs`/`auditCallRow` -> `data-do-parent` (T0, zero extra file I/O), with clickable indented `do-<exec>-<step>` rows. `RecordDoSubCall` already supplies live sub-call rows across harnesses; external CLI `_meta` injection is outside daemon control (`werk/mcpclient.go:370` supplies it natively). Only `werk` currently sends `ToolCallIDMeta`; Claude/Codex/Agy fall back to the synthetic `outerID = "do-<seq>"` (`mcp/do_tool.go` `handleDo`), which proves no relation, so their `ParentID` stays empty. Rendering of inner rows without a parent follows `(3678)=b` below.
  - Reuse verified `WsConvMotion` v2, `conversation-sumi.test.ts`, and `data-reply-seg`/`data-reply-h` anti-replay patterns from `627acc9ad646b8850b270487f3bf84bf74f62e31` on the flat stream.
  - Rejected: single-phase mega-commit; modifying external Codex/Claude/Agy CLI MCP clients; inferring parentage from script text; carrying over the temporary `.d-turn-drawer` shim and absorbed-anchor workarounds; landing backend DOM retirement alone against incompatible frontend wiring.
- **Ticket placement and baseline (`(3668)=ok`):** Keep this standalone actionable `feat` ticket initially in `todo/`, with approved mockup `ai-docs/assets/mockups/261212/chat-panel-rework-tones/index.html` bundled on the ticket branch for `ready/` promotion. The baseline is `(3635)=a`, `(3636)=a`, `(3660)=a`, `(3662)` eight-point feedback, `(3663)=a`, strictly T0 compatibility, and zero extra hot-path file I/O.

- **`ws/do` inner-call grouping for every harness (`(3678)=b`):** `ws/do` scripts execute on the daemon, so the daemon groups the inner `ws.*` calls it executes. Inner-call rows sharing the `do-<seq>` prefix of their `do-<seq>-<step>` call id render under one synthetic indented, clickable `ws/do` group row for every harness (Claude/Codex/Agy/werk), with no script-text guessing. When a real `ParentID` exists (`werk`), the group nests directly under the real outer row. If a mid-script mail/reply flushes the tool gap, the split continuation renders as a group with the same `do-<seq>` identity.
  - Rejected: (a) unparented inner calls as flat chronological sibling rows, which meets defect 8 only on `werk`; (c) probing external CLI `_meta` for provider tool-use ids up front, deferred as an optional future upgrade over the same DOM structure.
- **`ws/do` group row click (`(3686)=a`):** Clicking the synthetic `ws/do` group row opens an audit inspector for the whole group. When parented (`werk`), it shows the outer call (`GET /s/{rid}/audit/events?call=<ParentID>`). When unparented (Claude/Codex/Agy), it lists the group's inner calls from the already-loaded `kinds=tool_call,tool_result` events filtered by the `do-<seq>-` prefix, narrowed per `(3687)`. Groups stay always expanded per `(3636)=a`/`(3665)=a`; no new endpoint and no extra file I/O.
  - Rejected: (b) a per-group collapse/expand toggle on click, an exception to the always-expanded rule; (c) a static non-clickable header row for unparented groups.
- **Review-settled technical choices (design review, auto-confirmed):**
  - `(3679)` `RingTurn` footer tokens keep parity: exact `AddedTokens` when present, else today's `~+N tok` estimate computed in the same in-memory pass. Rejected: exact-only, which would silently drop token readout on turns without `AddedTokens` contrary to `(3666)=a`.
  - `(3680)` Phase 1 updates browser suites that assert retired DOM so the intermediate commit is green. Rejected: deferring them to Phase 2, which conflicts with the green-intermediate guardrail of `(3667)=ok`.
  - `(3681)` `ParentID` is plumbed only along the inner-call path (`RecordDoSubCall` -> `BatchCall` -> `ToolCallArgs` -> `auditCallRow`). Rejected: tagging `BatchCall` and adding it to `wireCall`/`normalizeCalls`, which have no producer.
  - `(3682)` Go builds the `(3678)=b` `ws/do` groups in Phase 1, in one pass inside `buildAuditCallRows`: it emits the synthetic group row and `.au-do-child[data-do-id]` children, and moves the group under the outer row when that row's id equals the group's `ParentID` within the same `ToolSummary` (inner batches precede the outer `do` batch there). Otherwise (outer call still a Running view in `tools-live`, or a mid-script flush split the entries) the group renders standalone. At live-to-final handoff a `werk` group may move from standalone to nested; `ConvoScroll` owns the anchor across that move. Phase 2 only styles. Rejected: frontend regrouping of server-rendered `.au-tools` rows after every `mergeEntries`/`patchHeldNode`, the FE-over-server pattern `(3636)=a` rejected.
  - `(3683)` Companion signals in the flat stream are de-duplicated per turn: `session.celebrate` scans the `.au-tools` entries between the previous `RingTurn` and the arriving completed `RingTurn` (the turn anchor itself holds no tool rows); `session.error` fires once per turn, from the first `.au-tools` entry with `.au-row.au-fail`, or from the `RingTurn` `data-turn-failed` when no earlier row fired. Rejected: retargeting celebrate to the bare `RingTurn` anchor (never matches) and raising error from both sources (double fire).
  - `(3684)` `ws/do` group identity (`data-do-id`, continuation matching) is the `RingTools` entry key plus `do-<seq>`, and continuation joins only adjacent tool entries within the same turn, because `doExecutionSeq` resets on daemon restart while the ring persists. Rejected: a global `do-<seq>` lookup.
  - `(3685)` `entryCacheKey` includes the `RingTurn` footer's token value (exact `AddedTokens` or the `(3679)` estimate), since the estimate depends on earlier entries that ring eviction can trim. Rejected: keying on the `RingTurn` entry alone (stale cached estimates).
  - `(3687)` The `(3686)=a` unparented-group inspector narrows its `do-<seq>-` prefix filter to the exact `data-call` ids of that group's `.au-do-child` rows (including its `(3684)` continuation groups), bounded by the group's time span; ids missing from the already-loaded event window fall back to the existing per-call route `GET /s/{rid}/audit/events?call=<inner-id>`. This keeps the inspector within the `(3684)` restart-safe identity and covers groups older than the loaded window, with no new endpoint and no new file I/O. Rejected: a bare prefix filter over loaded history (can mix executions across a daemon restart and shows partial results for older groups).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

**Atomic merge guardrail (`(3667)=ok`):** Phase 1 MUST retain the implementation branch (`next: keep-branch`), MUST NOT merge separately into `develop`, and must render functionally with green affected Go/CJS/browser tests (`(3680)`) through the minimal coupled JS wiring updates specified in Phase 1. Both phases land atomically into `develop` only after Phase 2 completes all tests and desktop/compact side-by-side mockup verification. Full Sumi CSS, eight-point visual polish, motion, and visual acceptance belong to Phase 2.

Applicable `AGENTS.md` Implementation Conventions for the implementation scope:

- `ai-docs/manuals/shipped-surface-boundary.md`.
- `ai-docs/manuals/release-compatibility.md`: strictly T0; preserve `RingEntry`/`RingTurn`, `/s/{rid}/audit/events`, `POST /s/{rid}/whiteboard-only`, and SSE `keyedRows` wire contract.
- `ai-docs/manuals/performance.md`: zero extra file I/O on initial render, `/history`, or SSE updates. `ParentID` flows in-memory through `RecordDoSubCall` -> `toolGap` -> existing JSONL ring write. Retiring `groupTurnSummaries` and `wbFoldSync` MutationObserver reduces allocations and DOM thrash. Preserve `frameEntryFirst = 12`, `ENTRY_CAP = 150`, `AU_ROW_BUDGET = 120`.
- `ai-docs/manuals/testing.md`: event-driven synchronization only, zero sleeps; routine Go tests on `w5090` via `ws/exec.locked(profile: "w5090", ...)`.
- `ai-docs/manuals/dashboard-style.md`: borderless Material tonal surfaces, canonical CSS tokens, no `backdrop-filter` regressions.
- `ai-docs/manuals/frontend-typescript.md`: build via `node frontend/build.mjs`; never commit untracked generated `.mjs` files.
- `ai-docs/manuals/live-ui-workflow.md`: live-source verification rules if used.

Prior decisions that constrain the WB effect card (`wb:`) restyle under defect 6 and must be preserved:

- `448056b3d`: `.wbupdate-items` (question chips) render after the `.Rows` loop, at the bottom of each topic group.
- `4fa071f6e`: `data-wb-element` stays on `.wbupdate-panel-wrap` for `effectJumpClick` (`t.closest('[data-wb-element]')`).
- `7248a5734`: full chat reply visibility while preserving panel summary clamps, reply metadata, cut markers, and board jumps.

Frozen FE <-> BE DOM/API contract sketches:

```text
ol.au-calls > li > details.au-call-details[data-key="call-<id>"] > summary.au-row[data-call="<id>"][data-do-parent="<outer-id>"]
GET /s/{rid}/audit/events?kinds=tool_call,tool_result&n=500
-> {history_unknown, events, before, after, end, cut}
event: {id, seq, at, kind, subkind, call_id, parent_id, title, in_bytes, out_bytes, duration_ms}
GET /s/{rid}/audit/events?call=<id> -> {call, events}
POST /s/{rid}/whiteboard-only
-> {whiteboard_only: boolean, whiteboard_only_rev: number} (prompt-posture only)

RingTurn anchor:
data-entry
data-key="turn-<key>"
data-turn-at
data-conv-turn="1"
data-turn-failed
.conv-audit-items
.d-turn-reason

splitEntryRows (entry_rows.go:15-79):
every direct child of .centries is a balanced non-void tag
with unique data-entry="..."

Port from prototype 627acc9ad6 (absent at HEAD; introduce, then preserve):
data-sumi="wb|spawn|recv|send|tool|wsdo"
data-do-inner
.au-do-child[data-do-id]
data-extra-motion
--sumi-{user,lead,board,title,spawn,mail,tool,indent,height}
data-reply-seg / data-reply-h
```

The `RingTurn` anchor keeps `dashboard-audit-rows.js` and `dashboard-mini-frame-emitter.js` (`turn-settled` postMessages) intact. At HEAD these anchor attributes exist only on the `turnsummary` template, not on the flat `turnline`; Phase 1 adds them (see Phase 1) on the element that carries `data-entry`, because `dashboard-audit-rows.js` reads `data-conv-turn`/`data-turn-at` on the direct `.centries` child and `dashboard-mini-frame-emitter.js` matches `.turnline, .turn-with-summary` in document order (wrapper first) to read `data-turn-failed` and `.d-turn-reason`.

## Prior Art

- Approved visual mockup: [ai-docs/assets/mockups/261212/chat-panel-rework-tones/index.html](../../assets/mockups/261212/chat-panel-rework-tones/index.html) (Option A · Sumi / ink diffusion).
- Reference FE-only branch/commit: `impl/develop/fe-chat-panel-rework` (`627acc9ad646b8850b270487f3bf84bf74f62e31`). Reuse under confirmed `(3667)=ok`: verified `WsConvMotion` v2 canvas choreography, `conversation-sumi.test.ts`, and `data-reply-seg`/`data-reply-h` stream-commit deduplication. Explicitly do not carry over its `.d-turn-drawer` workaround or `TurnSummary` header styling, which conflict with the confirmed flat-stream contract. The prototype predates HEAD: diffed against HEAD it would revert wswhiteboard rail Track 2 work (`rail.js`, `stream-*.js`, rail scroll-deferral tests). Port the named files selectively; never merge, rebase onto, or check out that branch wholesale.

## Prior Decisions

- 7248a5734 (2026-12-09, commit): "Owner requires full chat reply visibility while preserving panel summary clamps, reply metadata, cut markers and board jumps" — bearing: constrains
- 448056b3d (2026-11-28, commit): "User requested that question chips inside chat whiteboard-effects summary cards appear at the bottom of each topic group (below panel and log rows)" — bearing: constrains
- 4fa071f6e (2026-11-28, commit): "Moved data-wb-element onto .wbupdate-panel-wrap and generalized effectJumpClick to t.closest('[data-wb-element]')" — bearing: constrains
- 261126-epic-ws-dashboard-conversation-ux-restyle (2026-11-27, commit): "Folded in-span RingMail and visible mail-kind RingWake entries chronologically into TurnSummaryView" — bearing: superseded by `(3636)=a` (folding retired; chronological mail ordering retained in the flat stream)
- 177f24402 (2026-11-27, commit): "Presentation layer for per-turn collapsed tool summary using wslive TurnAddedTokens/AddedTokens from 0a89c50." — bearing: superseded by `(3636)=a` for the collapsed summary; its per-turn token/duration metadata still constrains the `RingTurn` micro-footer (`(3666)=a`)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/, internal/mcp/do_tool.go, internal/wslive/, frontend/src/ |
| scope.surface | cross-module | RecordDoSubCall, BatchCall, ToolCallArgs and dashboard DOM cross MCP/live/agent/dashboard owners. |
| scope.new_public_symbol | yes | Exported ParentID field added to BatchCall and ToolCallArgs; RecordDoSubCall signature extended. |
| scope.new_type_contract | yes | ParentID string with parentId JSON key; data-do-parent joins inner call rows to the outer call. |
| scope.test_surface | new-files | frontend/src/conversation-sumi.test.ts exists only on prototype 627acc9ad6; existing Go/CJS and mini-frame bridge suites also change. |
| complexity.reuse_points | confirmed | buildAuditCallRows at agents-plugin-tool/internal/wsdashboard/page_format.go#L477-L522; RecordDoSubCall at internal/wslive/state.go#L354-L376; prototype WsConvMotion v2. |
| complexity.side_effect_risk | high | Removes server absorption and coupled client folding across history, live SSE, frames and compact views. |
| risk.correctness | high | Keyed promotion and live-to-final handoff must preserve order without duplicate rows or scroll movement. |
| risk.fit | moderate | Reuses audit rows and ConvoScroll but replaces established turn-summary DOM across shared consumers. |
| risk.test | high | Requires Go race, CJS, browser, motion anti-replay and desktop/360px visual comparison coverage. |
| risk.security_or_contract | moderate | Parent identity crosses serialization boundaries and clickable audit joins while existing HTTP/SSE contracts must remain T0. |

## Phases

Confirmed `(3667)=ok`: implement sequentially on one implementation branch. Phase 1 uses `next: keep-branch` and MUST NOT merge separately into `develop`. Both phases land atomically only after Phase 2 completes all tests and side-by-side mockup verification. The intermediate Phase 1 commit must remain functional with green tests.

### Phase 1: Go Backend — Flat Chronological Ring Stream, WB-Fold Retirement & T0 ws/do ParentID Plumbing

**Return boundary: `next: keep-branch`.** Do not merge Phase 1 separately into `develop`. Keep its intermediate commit functional and its tests green; Phase 2 follows on this same branch before atomic landing.

- Include minimal JS wiring changes directly coupled to retired `TurnSummary`/`TurnPlain` DOM: remove visual folding (`wbFoldSync`/`wbMergeSync`/`wbClusterSync` and `MutationObserver`) from `dashboard-whiteboard-only.js`, retaining `wbRequest`/`wbSyncFromServer`/`wbOnlyOn()`; remove `wbFoldSync` calls from `dashboard-board.js`; remove `dedupTurn`/`data-turn-absorbed` from `dashboard-conversation.js`; clean up `data-wb-folded` in `dashboard-frames.js`/`dashboard-conversation-frames.js`. Also rewire these consumers of the retired DOM:
  - `dashboard-conv-navigation.js` (around the `data-wb-folded` branch): remove the `data-wb-folded`/`[data-conv-turn][data-replies]` lookup and the `wbFoldSync` call.
  - `dashboard-companion-relay.js` `archived()`: retarget `session.error`/`session.celebrate` from `.toolsline` turn summaries to the flat stream per `(3683)` (celebrate scans the turn's `.au-tools` entries when the completed `RingTurn` arrives; error fires once per turn), and remove `data-turn-live-absorbed` tracking; update `frontend-companion-brain-signals.test.js`.
  - `dashboard-conv-motion.js`: its `LiveTurnSummary` selectors (`.d-turn-live [data-conv-turn-tokens]`, `[data-conv-turn-summary]`) must no-op safely when absent; Phase 2 rewrites motion for the flat stream.
  Update and run affected Go/CJS/browser contract tests (`(3680)`) so the intermediate flat stream renders functionally without stale DOM assumptions. Full visual redesign and motion remain Phase 2 scope.
- Retire `groupTurnSummaries` (`collapseCompletedTurnSpan`, `foldPlainTurn`, `collapseOpenTurnSpan`) in `conversation_turn_summary.go` and remove its call at `pageview_conversation.go:123`. Strip `TurnAbsorbed`, `TurnLiveAbsorbed`, `TurnReasoningOnly`, `TurnSummary`, `TurnPlain` from `ConvEntry` and `entryCacheKey` (`entry_cache.go:50-57`); simplify `entryWindowStart` (`frame_window.go:98-126`) since hidden absorbed spans no longer exist.
- Render every `RingEntry` directly in chronological ring order in `r-entries` (`dashboard.tmpl:409,485`) with unique `data-entry="{{.Key}}"`. Render `RingTools` unconditionally via unified `auditcallrow`/`auditCallRows`, retiring the `toolsHasCallIDs` split at `page_format.go:463`.
- Restrict `r-convlive` (`dashboard.tmpl:411`) strictly to live in-flight `ToolGap`, streaming `Reply`, and active spinner/permission/reasoning cards. Replace `{{with .LiveTurnSummary}}{{template "turnsummary" .}}{{end}}` with a standalone live render of `ToolGap` through the existing `audittools` template (`data-key="tools-live"`), so live tool rows remain visible.
- Own the live-to-final keyed promotion from `(3636)=a` in this phase: retarget `mergeEntries`/`graftLiveCalls`/`applyHandoffOpen`/`liveCallStash` in `dashboard-conversation.js` from `details.d-turn-live`/`details[data-conv-turn]` to the live `tools-live` call rows handing off to the arriving `RingTools` `.au-tools[data-entry]` entry, preserving open state and loaded audit items without duplicate rows or scroll jump. The flat `RingTurn` footer carries `data-conv-turn="1"` but must stay out of the handoff path (`isLiveHandoff`, `preserveTurnOpen`, the `patchHeldNode` key exemption, the `liveReplyKey` `turn:` identity, and `dashboard.js` `syncTurnAria`). Update `testdata/conv-live-call-graft.{test,browser}.cjs`.
- Render `RingTurn` directly as a quiet `.turnline` (`.turn-with-summary` when `.Summary != nil`), adding `data-conv-turn="1"`, `data-turn-at`, `data-turn-failed`, `.conv-audit-items`, and `.d-turn-reason` (today present only on the `turnsummary` template). Place these anchors on the outermost element carrying `data-entry` (the `.turn-with-summary` wrapper when present), so a failed turn with a reasoning summary still posts `turn-settled failed:true`. Source `Reason`, `AddedTokens`, and `DurationMs` from the `RingEntry`; when exact `AddedTokens` is absent, keep today's `~+N tok` estimate computed in the same single in-memory pass over that turn's entries (no extra I/O), and include that token value in `entryCacheKey` (`(3685)`). Include every completed zero-tool turn under `(3666)=a`; final ultra-quiet styling belongs to Phase 2.
- Remove the legacy `origin.whiteboard` pill from `{{define "origin"}}` (`dashboard.tmpl:471`) while keeping `RingEntry.Origin` data untouched and `POST /s/{rid}/whiteboard-only` prompt-only.
- Confirmed plumbing under `(3667)=ok`: add a parent id, normalized once via `wsaudit.NormalizeID`, along the only path inner `ws/do` calls take: `mcp/do_tool.go` (`RecordDoSubCall` call site) -> `wslive/state.go` `RecordDoSubCall` (new parent argument) -> `wslive/snapshot.go` `BatchCall` (untagged in-memory `ParentID string`) -> `wslive/toolsummary.go` `toolGap.add` / `ToolCallArgs` (ring-persisted, literal field below) -> `wsdashboard/page_format.go` `auditCallRow` -> `dashboard.tmpl` `auditcallrow` (`data-do-parent="{{.ParentID}}"`). Inner calls never pass through `wsagent/stream.go` `wireCall` or `wslive/state_projection.go` `normalizeCalls`; leave those untouched. Zero extra file I/O.
- Build the `(3678)=b` `ws/do` group rows in Go per `(3682)`/`(3684)` inside `buildAuditCallRows` (`page_format.go`): synthetic group row plus `.au-do-child[data-do-id]` children, nested under the outer row when its id equals `ParentID` in the same `ToolSummary`, otherwise standalone; identity = `RingTools` entry key + `do-<seq>`, continuation only across adjacent tool entries of the same turn. Groups stay always expanded; the group row's click opens the group audit inspector per `(3686)=a`.

```go
// ToolCallArgs (ring-persisted)
ParentID string `json:"parentId,omitempty"`
```

- Update affected Go unit/contract tests (`conversation_turn_summary_test.go`, `whiteboard_fold_test.go`, `frame_window*_test.go`, `conversation_tools_test.go`, `entry_rows*_test.go`, `internal/mcp/do_tool_test.go`, `internal/wslive/*_test.go`). Also update structural assertions in browser suites that assert retired `TurnSummary`/`LiveTurnSummary` DOM (`conv_ux_restyle_live_polish_browser_test.go`, `conv-live-call-graft.browser.cjs`, `compact-messenger-subagent-toolrow.browser.cjs`, `chat-view*`/`audit-view*`/`command-modal*` browser suites) so the intermediate commit is green; new visual assertions and mockup comparison stay in Phase 2. Verify on `w5090` with `-race` and `go build ./...`; use required bounded test timeouts from the testing runbook. This phase establishes the flat DOM and parent identity on which Phase 2 depends; FE polish and motion remain Phase 2 scope.

### Result (2eb7ac80ae) - 2026-12-12

Landed on `impl/develop/mumps-thong-folk` as `1cfcae95a9`, `3470ca5200`, `24530395fd`, and `2eb7ac80ae`. The branch was kept, not merged.

- **ParentID plumbing (`1cfcae95a9`):** `mcp/do_tool.go` normalizes the outer id once via `wsaudit.NormalizeID` for both the audit `ParentID` and the live row. It flows through `RecordDoSubCall(callID, parentID, …)`, the untagged `BatchCall.ParentID`, the ring-persisted `ToolCallArgs.ParentID` (`json:"parentId,omitempty"`, T0), and `auditCallRow.ParentID`. A parent exists only when the caller supplies `ws/modelToolCallID`. A synthetic `do-<seq>` id is never treated as a parent.
- **Flat stream (`3470ca5200`):**
  - `conversation_turn_summary.go` is deleted. The new `conversation_flat.go` renders every `RingEntry` in ring order with a unique `data-entry`.
  - `ConvEntry` drops the absorbed, summary, and plain fields and gains `TurnTok`, `TurnTokEst`, and `DoAnchors`. `entryCacheKey` now includes the turn token value (`(3685)`).
  - `RingTools` always renders through the unified `auditcallrow`, retiring the `toolsHasCallIDs` split.
  - `r-convlive` renders the live `ToolGap` through `audittools` with `data-key="tools-live"`.
  - `RingTurn` renders as a quiet `.turnline` or `.turn-with-summary`, with its anchors on the outermost `data-entry` element. When exact tokens are absent, the `~+N tok` estimate is (tool In+Out bytes + reply bytes)/4, floored at 1, computed in the same pass with no extra I/O.
  - The whiteboard origin pill is removed.
  - `ws/do` groups are built in Go:
    - A group has a synthetic `.au-do-head` (`data-do-group`, `data-do-seq`, `data-do-parent`) and `.au-do-child[data-do-id]` children.
    - Group identity is `<entryKey>:do-<seq>`.
    - A group nests under the outer row whose id equals `ParentID` in the same `ToolSummary`.
    - A group continues across adjacent `RingTools` entries of the same turn.
  - Each tool-row summary carries a server-side `data-sumi` tier: `wb`, `recv`, `send`, `spawn`, `wsdo`, or `tool`.
- **Runtime JS (`24530395fd`):**
  - Visual WB folding, its `MutationObserver`, and cloning are removed. `wbRequest`, `wbSyncFromServer`, and `wbOnlyOn()` are kept.
  - The `wbFoldSync`, `dedupTurn`, `data-turn-absorbed`, and `data-wb-folded` paths are removed.
  - The live-to-final handoff now moves `tools-live` rows to the arriving `RingTools` `.au-tools[data-entry]`, matched by call data-key. The `RingTurn` footer stays out of the handoff identity paths and `syncTurnAria`.
  - The companion relay sends celebrate and error per `(3683)`.
  - `ENTRY_CAP=150`, `AU_ROW_BUDGET=120`, and `frameEntryFirst=12` are unchanged.
- **Test migration (`2eb7ac80ae`):** 17 browser and frontend test files moved from the retired drawer/TurnSummary DOM to flat chronology and footer assertions. `mini-frame-bridge.test.ts` gains coverage for wrapped and unwrapped footers.

Verification ran on `w5090`.

- **Build and vet:** `go build ./...`, `go vet ./internal/wsdashboard/`, and `go vet -tags browser ./internal/wsdashboard/` all exit 0, with 0 warnings. The MCP and wslive `-race` suites pass.
- **Full non-browser `-race` wsdashboard suite (2057s):** the only failure that remains is `TestBoardJSONGoldenParity`, which also fails at base.
  - Three other failures came from CRLF line endings in that run's snapshot.
  - They are `TestBoardFramesMountAtEveryInsert`, `TestBoardKeepWiring`, and `TestScriptLineStartMetadata`.
  - A focused rerun on the committed LF files exits 0.
- **Frontend tests:** 3185 pass, 3 skip, 0 fail. `mini-frame-bridge` passes 11/11.
- **Edited CJS suites:** each passes in isolation.
- **Migrated browser suites:** each passes in a focused run.
- **Integrated browser run:** the 472 browser tests hit the 60-minute timeout after 137 had started: 91 pass, 44 fail, 1 skip, 1 hung.
  - All 44 failures were rerun at base `cbf3de1df8`, and 43 also fail there.
  - `TestHUDOrgChartBrowser` fails 1 of 3 runs at both base and HEAD.
  - No failure is unique to HEAD.
  - The 335 tests that never started move to Phase 2's sharded integrated run.

Carried as pre-existing or unresolved:

- `TestBoardJSONGoldenParity`: `golden-steps.json` predates the whiteboard asset commits.
- 43 browser tests fail at base, including HTTP 503 console errors from `/api/locks` on `w5090`.
- `TestCompanionVrmPhase3MotionBrowser` hung in the integrated run but fails without hanging when run alone at base.
- CJS files that no Go test runs are already broken: `session-reentry-burst`, `session-swap-cancel-fallback`, and `session-swap-layout`.

Decisions:

- `data-sumi` is emitted server-side in Go rather than by a frontend preparation pass, so Phase 2 adapts the prototype's `conversation-sumi.test.ts`.
- Leaves ran only focused checks, with one integrated run per phase.

### Phase 2: Frontend — Sumi Five-Tier UI, Eight-Point Live Polish, WsConvMotion v2, Test Migration & Mockup Comparison

Depends on Phase 1's committed flat-stream DOM contract and `data-do-parent` emission on the retained implementation branch, not a separate develop merge. Complete all tests and desktop/compact side-by-side mockup verification before landing both phases atomically into `develop`.

- Implement full Option A · Sumi five-tier hierarchy across `dashboard-conversation.{css,js}`, `dashboard-conv-turns.css`, `dashboard-conv-trace.css`, `dashboard-audit-rows.{css,js}`, `dashboard-audit.js`, `dashboard-compact.css`, `dashboard-composer.css`, `dashboard-reply.tmpl`, `dashboard-convo-scroll.js`, `dashboard-board.js`, `dashboard-frames.js`, `dashboard-conversation-frames.js`, `dashboard-mini-frame-emitter.js`, and `dashboard-whiteboard-only.js`. Build on Phase 1 visual-fold retirement and retained `wbRequest`/`wbSyncFromServer`/`wbOnlyOn()` prompt-posture wiring; do not defer the minimal DOM compatibility cleanup to this phase.
- Address all eight live-UI feedback items:
  1. Zero chronological inversion and zero giant tool-call/mail-count summary header/bundle.
  2. Whisper-quiet turn-end audit micro-footer on `RingTurn`: no loud bold white turn header competing with T1/T2; preserve audit/thought/system inspection and token/duration readout.
  3. Truncation priority on one-line tool rows: tool name protected (`flex-shrink: 0`), while description/args truncate cleanly with ellipsis (`flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis`).
  4. Hover magnifier / audit inspect trigger: compact, refined, vertically centered inline with the one-line row; no stiff misaligned box.
  5. Consistent vertical rhythm, spacing, and left/right alignment across all five tiers (user, lead, WB card, compaction divider, mail, spawn, tool runs).
  6. WB effect cards (`wb:`): timestamp lives cleanly inside card chrome, with no orphaned floating timestamp, zero right-edge clipping, and zero redundant whiteboard origin pill.
  7. Compaction divider (`RingCompact`): whisper-quiet divider row, not a loud white pill.
  8. `ws/do` inner calls: real indented clickable rows without script-text guessing; graceful single-row fallback when no inner calls exist. Use `data-do-parent` and `do-<exec>-<step>` identity, grouped per `(3678)=b` (synthetic `ws/do` group row, nested under the real outer row when `data-do-parent` is set, continuation groups across a mid-script flush). Phase 1 emits the group DOM in Go (`(3682)`); Phase 2 styles it and must not regroup rows in the frontend. Phase 2 wires the group-row click to the group audit inspector per `(3686)=a`/`(3687)`.
- Implement `WsConvMotion` v2 (`dashboard-conv-motion.{css,js}`) with live-arrival-only paint-stroke choreography, stream-to-final non-replay (`data-reply-seg`/`data-reply-h`), `prefers-reduced-motion` compliance, and `ConvoScroll` anchor ownership (`captureAnchor`/`restoreAnchor`), building on Phase 1 removal of `dedupTurn`/`data-turn-absorbed`.
- Apply `(3665)=a`: 360px Compact Messenger retains flat chronological one-line extreme-dim tool rows with clean description truncation. Apply `(3666)=a`: every completed `RingTurn`, including zero-tool turns, has an ultra-quiet single-line micro-footer with duration, tokens, thinking, and audit access.
- Migrate and expand frontend TS tests (`frontend/src/conversation-sumi.test.ts` imported from prototype `627acc9ad6` (absent from HEAD; `git ls-tree -r --name-only HEAD agents-plugin-tool/frontend/src/`), `frontend/src/lib/mini-frame-bridge.test.ts`), CJS tests (`testdata/conv-*.test.cjs`, `testdata/whiteboard-only.test.cjs`, `testdata/convo-scroll-*.test.cjs`, `testdata/entries-floor.test.cjs`), and Playwright browser tests (`*_browser_test.go`, `testdata/*.browser.cjs`) on `w5090`.
- **Visual verification requirement:** capture rendered desktop and compact screenshots of the live conversation panel and perform a side-by-side comparison against approved mockup `ai-docs/assets/mockups/261212/chat-panel-rework-tones/index.html`, verifying all five tiers, truncation priority, magnifier alignment, WB card bounds, spacing rhythm, and chronological interleaving.

### Result (2c24f22dbe) - 2026-12-13

Landed on `impl/develop/mumps-thong-folk` as `6f76e917c1`, `91974f2201`, `7ff64156e3`, `ed0158e5ac`, and `2c24f22dbe`. Both phases stay on the branch for one atomic merge into `develop`; the worker did not merge.

- **Sumi five-tier UI (`6f76e917c1`):** CSS across the conversation, turn, trace, audit-row, compact, and composer sheets, plus `.au-lens` in `dashboard.tmpl`, keyed on the server `data-sumi` tier:
  - `wb`: lifted card with an inner panel.
  - Replies: bubbles.
  - `spawn`: lifted one-line card.
  - `recv`/`send`: mail rows with a directional left rule.
  - `tool`: dim one-line mono rows with `+tok`.
  - `wsdo`: group heads with guide-lined children.

  The eight live-UI fixes land with them:
  - protected tool names with ellipsized descriptions;
  - a centered inline magnifier;
  - WB timestamps inside the card chrome;
  - a whisper-quiet `.turnline` micro-footer, with a red failed variant;
  - a quiet compaction divider;
  - one vertical rhythm across tiers.

  New visual gate: `TestConvSumiVisualBrowser` (`testdata/conv-sumi-visual.browser.cjs`, screenshots via `CONV_SUMI_SHOTS`).
- **Motion and inspector (`91974f2201`):**
  - `WsConvMotion` v2 animates live arrivals only. Arrivals are capped at 12, and the idle, hidden, reduced-motion, disabled, and reading gates apply.
  - Streamed replies do not replay at final (`data-reply-seg`/`data-reply-h`).
  - Tool and group handoffs do not replay, keyed by call id and synthetic group child id.
  - Arrivals glide with `ConvoScroll` anchors.
  - The `ws/do` group inspector opens by exact ID (`(3687)`).

  Tests: `conversation-sumi.test.ts` (5), `conv-sumi-behavior.test.cjs` (7), `conv-extra-motion` (28), and `TestReplySegmentPaintIdentity`.
- **Review repair (`7ff64156e3`):** `mergeEntriesRegion` aliased the mutable `box.wsKeys` cache as its pre-merge key set, so `convMotionSync("entries", …)` always received `[]`. Both the delta and full branches now capture fresh keys before merging. Delta and full cases in `conv-sumi-behavior.test.cjs` cover this.
- **Integration repair (`ed0158e5ac`, `2c24f22dbe`):** five browser tests passed at base and failed at HEAD. All are fixed:
  - `TestConversationRowOverflowBrowser`: the fixture no longer opens the retired drawer. The production footer content is now a flex row, so a long reason ellipsizes while `.turn-tok` stays visible.
  - `TestAppearanceMessengerThemesBrowser`: the companion-messenger popup's default dark theme now uses the Brain's Sumi compact tokens.
  - `TestKeyedRowsClientHelpers`: the harness extracts the real `entryKeys`.
  - `TestSessionReentryBurstClientContracts`: checks that the server revision is unchanged replace the retired WB-fold assertions. The motion stub root gains `getAttribute`, with assertions for catch-up suppression, resume, and non-replay.
  - `TestConversationRowGrammarBrowser`: the mail colour now comes from `--sumi-mail`. The footer chevron added in `6f76e917c1` is removed, which restores the no-chevron row-grammar contract from base and matches the mockup.
  - Stale `.d-turn` selectors are migrated in `command-modal-lifecycle.browser.cjs`, `command-modal-visual.browser.cjs`, and the unregistered `convo-scroll-css.test.cjs`.

Verification ran on `w5090`.

- **Build, vet, and frontend (`7ff64156e3`):** asset generation has 0 warnings. `go build ./...`, `go vet ./internal/wsdashboard/`, and `go vet -tags browser ./internal/wsdashboard/` exit 0. `npm run verify` passes 3194/3194.
- **`-race` (`7ff64156e3`):**
  - `wslive`: ok.
  - `wsdashboard`: fails only on two pre-existing problems. `TestBoardJSONGoldenParity` is golden drift. `TestCompanionBrainMailAndSubagentSSEWithoutLLM` is a race inside the test: it writes `f.d.config` at `companion_brain_mail_test.go:90` while daemon startup (`daemon_start.go:556`) reads it in `lock_history.go:146`. None of those files changed in this range.
- **Integrated browser run (`91974f2201`):** five `NR%5` shards plus a solo `TestCompanionVrmPhase3MotionBrowser`, 127 failures in total.
  - 44 are on Phase 1's fail-at-base list.
  - The other 83 were rerun at base `cbf3de1df8`, and 79 fail there too. Failure messages were compared for every conversation-adjacent suspect and match.
  - `TestConversationRowGrammarBrowser` fails earlier at base.
  - The four that passed at base, plus row grammar, are the five fixed above.
- **Repair gate (`2c24f22dbe`):** 9/9 pass:
  - `TestConversationRowOverflowBrowser`, `TestAppearanceMessengerThemesBrowser`, `TestKeyedRowsClientHelpers`, `TestSessionReentryBurstClientContracts`;
  - `TestConvSumiVisualBrowser`, `TestConvExtraMotionEmbeddedAndUnitHarness`, `TestReplySegmentPaintIdentity`, `TestConversationLiveCallGraft`;
  - the whiteboard-only suite.

  Two tests now stop at failures that also occur at base: `TestConversationRowGrammarBrowser` at `click expands tool details`, and `TestCommandModalBrowser` at `cross-session hit`. The non-browser CSS and asset contract suites that read the changed CSS have 38 pass, 1 skip, 0 fail. `go build` and `go vet -tags browser` exit 0 with 0 warnings. The `7ff64156e3` gate passes node 84/84 across 9 conv CJS files.
- **Visual (re-captured at `2c24f22dbe`):**
  - Compared `live-desktop-1440x900.png` and `live-desktop-convo-top.png`/`live-desktop-convo-bottom.png` vs `mockup-desktop-1440x900.png`: match.
  - Compared `live-compact-360-top.png`/`live-compact-360-bottom.png` vs `mockup-compact-360.png`: match.

  Known deltas:
  - The live capture includes app chrome.
  - Spawn is a one-line card, where the mockup has a two-line card with a status pill.
  - At 360px the mockup overflows horizontally, while live rows truncate.
- **Reviews:**
  - code-review-lite (full coverage): one Important, the alias bug fixed in `7ff64156e3`. The `previousDo` finding was withdrawn per the Goal's continuation contract.
  - Re-review of `7ff64156e3`: clean.
  - Performance review: clean. Caps are unchanged and the motion gates are confirmed.
  - Lite review of `7ff64156e3..2c24f22dbe`: clean.

Carried as pre-existing or unresolved:

- `TestBoardJSONGoldenParity` golden drift.
- The test-side data race in `TestCompanionBrainMailAndSubagentSSEWithoutLLM`.
- 123 browser tests that also fail at base, mostly HTTP 503 console errors from `/api/locks` and `/api/alerts/history` on `w5090`, plus timeouts. `TestCompanionVrmPhase3MotionBrowser` fails at both base and HEAD without hanging.
- Assertions blocked by failures that also occur at base:
  - `cross-session hit` stops `TestCommandModalBrowser` before the migrated lifecycle and visual selectors run.
  - `click expands tool details` stops `TestConversationRowGrammarBrowser` before the `.au-turn-tool` alignment block.
- `convo-scroll-css.test.cjs` (2/2 pass) and the other CJS files without a Go runner are still not run by any Go test.

Decisions:

- A `ws/do` continuation keeps the same `do-<seq>` identity across a mid-script mail or reply flush (Goal, `(3684)`).
- Spawn renders as a lifted one-line card, following the one-line tool-row rule rather than the mockup's two-line card.
- The popup default theme follows the Brain's Sumi compact tokens; the Brain view is the source of truth.
- The turn footer has no chevron, following the base row-grammar contract and the mockup.
- Leaves ran focused checks only. The phase had one integrated sharded run, with base reruns for every unexplained failure.

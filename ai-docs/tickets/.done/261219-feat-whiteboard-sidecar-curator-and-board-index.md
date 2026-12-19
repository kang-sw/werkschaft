---
title: 화이트보드 사이드카 표시 저작 자율화, 기계적 보드 인덱스 및 느슨한 리포트 반환
blocked-by: [261216-feat-whiteboard-sidecar-agent]
related:
  261216-feat-whiteboard-sidecar-agent: extends
  261214-research-whiteboard-sidecar-agent: closes Open Question 1 (user answer delivery)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: de2845379ab7ac54
sage-review-completeness-reviewed: de2845379ab7ac54
completed: 2026-12-20
---

# Whiteboard Sidecar Presentation Authoring, Mechanical Board Index, and Loose Markdown Return

## Background

Live dogfooding of `ws/whiteboard.execute` after `261216-feat-whiteboard-sidecar-agent` confirmed that offloading `whiteboard.md` / `<ws:view>` syntax, board queries, and XML retries to a persistent sidecar saves multiple lead turns and substantial lead context. However, dogfooding also exposed three structural friction points in the current contract:

1. **Fragile strict-JSON executor reporting (`invalid executor report`):** `conv.accumulateFinalReply` joins nonblank final reply blocks in a turn with blank lines (`agents-plugin-tool/internal/wsagent/runner_events.go`), while `boardIntentObject` (`agents-plugin-tool/internal/mcp/whiteboard_execute_result.go`) requires the entire accumulated `TurnResult.Message` to decode as a single JSON object starting with `{`. Any single pre-tool-call progress sentence from the executor turns fully committed writes into `status: "partial"` with `error: "invalid executor report"`.
2. **Blind-lead drift and stenographer coupling:** `whiteboard.execute` returns only opaque committed IDs (`ids`, `panels`, `entries`) while the opted-in lead has no `whiteboard.query` and only sees a 1-line topic summary on restore. Meanwhile, `whiteboard-executor.md` binds the executor to literal dispatched mutations, so the lead is forced to micromanage layout (`wb:reply` vs `wb:panel`) without seeing board structure, and the executor cannot surface editorial context back to the lead.
3. **Redundant manual re-quoting of user board inputs:** `captureBoardInputs` (`agents-plugin-tool/internal/mcp/whiteboard_inputs.go`) already captures request-bound provenance stamps (inbox/chip IDs, timestamps, and a bounded excerpt) from drained `wsinbox` deliveries at dispatch for post-commit stamping; it does not retain complete chips/comments or verbatim answers (`whiteboard_inputs.go#L19-L110`, `wsagent/board_sidecar_inputs.go#L236-L243`, `wsinbox/selections.go#L289-L315`), yet never surfaces them to the executor — forcing the lead to manually re-quote verbatim user text into English intents.

This ticket refines the Lead ↔ Sidecar ↔ Daemon boundary into an organic three-way split while preserving `261216-feat-whiteboard-sidecar-agent`'s opt-in isolation, 60 s sync-first / async-fallback semantics, deterministic ID returns, and T0 patch compatibility.

## Decisions

- **(04)=b [policy], owner-confirmed (2026-12-19):** Keep the dedicated persistent sidecar model and evolve it from a literal stenographer into a **three-way organic collaboration split**:
  - **Lead (Concept & Topic Owner):** owns concepts, facts, quantitative data, causal relationships, decisions, **topic routing & topic splitting** (guided by the daemon's `board_index`), and lightweight presentation hints (e.g., `"보기 좋게"`, `"다이어그램 포함"`).
  - **Sidecar Executor (Within-Topic Presentation Author):** owns within-topic visual authoring — choosing `wb:panel` vs `wb:reply` vs `wb:log`, merging/updating existing panels vs creating new ones, authoring `<ws:view>` / Mermaid / compact tables, applying `workflow.prefer_diagram`, self-healing `<ws:view>` render warnings, and quoting verbatim user answers from attached inbox context. **Hard invariants:** never alter facts/numbers/edges/quotes, never invent policy asks, never silently move a request to another topic (flag suspected mismatches in `## Editorial Notes` for the lead), and default to fast `wb:reply` for simple confirmations instead of over-authoring.
  - **Daemon (Deterministic State & Reliability Layer):** owns objective commit/error tracking, metadata-only `board_index` projection from in-memory board state, request-bound `wsinbox` read-only attachment at dispatch, and pass-through delivery of executor Markdown prose.
  - **Rejected:** Option A (reverting to direct `whiteboard.update`/`whiteboard.query` on the lead, which gives up turn and ~36 KB context isolation) and Option C (hybrid direct writes on the lead, also rejected in `261214-research-whiteboard-sidecar-agent` / `261216-feat-whiteboard-sidecar-agent`).

- **(05)=a [policy], owner-confirmed with Owner note (2026-12-19):** Preserve the existing keyed `intents: Record<string, string>` input API on `ws/whiteboard.execute` (T0). **Topic-splitting and topic-routing authority remains on the lead** (now informed by `board_index`). Keys may carry per-topic prose (one key per touched topic, relying on `board_index` for exact item/panel ID-to-title attribution) or per-action granularity whenever explicit per-ask key attribution is desired.
  - **Rejected:** (B) adding an optional unkeyed single-brief parameter (redundant once per-topic keyed prose + `board_index` work seamlessly) and (C) replacing `intents` with a single brief (reverses `261216` deterministic ID mapping and forces a T3 boundary).

- **(06)=a [policy], owner-confirmed (2026-12-19):** Remove strict single-JSON-object report parsing (`boardIntentObject`) for the sidecar executor's final message. Derive per-key and overall status deterministically from daemon-observed `whiteboard.update` commits, tool errors, and turn terminal status (`completed` when committed without unrecovered error; `failed` on unrecovered tool/storage/turn failure or interruption; `noop` (the no-changes semantic outcome) when a clean turn completes with 0 commits and 0 unrecovered tool errors), preserving `261216` `(5289)` so `TurnInterrupted` is never reported `completed`. Pass the executor's loose Markdown prose (guided by lightweight sections `## Changes`, `## Editorial Notes`, `## Issues`) straight through to the lead in an additive, size-capped field (`4096 bytes` cap) with zero JSON parsing.
  - **Rejected:** (B) selectively parsing per-key `failed:` markers from Markdown prose (reintroduces parser coupling without clear gain over daemon-observed tool errors + pass-through prose).
  - **Owner clarification (WB (6136), 2026-12-19):** Retain the existing `noop` zero-change wire string in JSON and text to preserve T0; documentation and prompts describe it as the no-changes semantic outcome. Rejected: renaming the public status to `no_changes`. All other clauses of (06) remain binding.

- **(07)=a [policy], owner-confirmed (2026-12-19):** Emit a deterministic, metadata-only `board_index` projected directly from in-memory `wswhiteboard.State` (no new DB or disk store; bounded to at most 15 topics / 4 KiB, excluding panel and entry bodies) in **both**:
  1. `ws/whiteboard.execute` responses (detailed metadata for touched topics + 1-line entries for other open topics), and
  2. session restore (`### Whiteboard topics`).
  - Each topic entry carries topic `stem`, `title`, `state`, latest panel `pN` IDs + titles, and open item `(nn)` IDs + `kind` + 1-line title.
  - **Rejected:** (B) emitting `board_index` only on `whiteboard.execute` returns (leaves the lead blind after restore / before first execute) and (C) emitting touched-topic delta only (forces extra `whiteboard.explore` turns for cross-topic routing).

- **(08)=a [policy], owner-confirmed (2026-12-19):** Auto-attach the request-bound drained `wsinbox` user inputs (chips, `[topic]^note` comments, mentions/picks/consoles, excerpts) already captured by `captureBoardInputs` at `whiteboard.execute` dispatch as a bounded read-only reference block in the executor dispatch prompt. This closes `261214-research-whiteboard-sidecar-agent` Open Question 1: the lead sends concise decisions/interpretations while the executor quotes verbatim `AnswerQuote` directly from the attached user input (still accepting lead-supplied quotes for non-board/chat input).
  - **Rejected:** (B) keeping mandatory manual verbatim re-quoting by the lead in every English intent.

- **[announced], owner-confirmed with blueprint (2026-12-19) — Compatibility Tier T0:** Preserve conditional **T0** patch compatibility per `261216-feat-whiteboard-sidecar-agent` `(5275)` and `ai-docs/manuals/release-compatibility.md`. Do not remove or rename `ws/whiteboard.execute` arguments or existing `boardExecuteResult` / `boardIntentResult` fields; add only optional response fields (`board_index`, `report`) and regenerate `tools_generated.go` from `toolsot/08_board_tracker.d.ts` within existing schema byte caps (`261216` `(5289)`). Relaxing internal `executor -> daemon` report parsing stays within the same daemon binary.
  - Directional verdict: old clients ignore additive response fields on `boardExecuteResult` (T0); old daemons continue serving existing `whiteboard.execute` / `whiteboard.update` shapes unchanged; no on-disk board/session schema migration is required.

- **[technical], owner-confirmed with blueprint (2026-12-19):**
  1. **Resolve `workflow.prefer_diagram` against parent `boardKey`:** when an authenticated sidecar calls `playbook.read("whiteboard")`, resolve `workflow.prefer_diagram` against the lead's `boardKey` instead of the executor's child session key (`agents-plugin-tool/internal/mcp/whiteboard_text.go`).
  2. **Self-heal `<ws:view>` render warnings in-turn:** instruct `whiteboard-executor` to inspect `TakeRenderErrors` warnings returned by `whiteboard.update` (`agents-plugin-tool/internal/mcp/whiteboard_tools.go`) and fix broken `<ws:view>` markup within its own turn (0 extra lead turns).
  3. **Codify the updated prompt boundary:** update `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` (within-topic presentation authoring, data/number/quote invariance with safe prose/table fallback when data is sparse, fast `wb:reply` default for trivial confirmations, no silent cross-topic moves, loose Markdown return sections, attached `wsinbox` reference usage) and `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` (concept/data/topic-routing/hint guidance, per-topic prose option, preserving the raw `<ws:wref>` citation line per `261216` `(5349)`).
  4. **Verify restore-time board read mode:** ensure `### Whiteboard topics` restore rendering obtains panel titles and open items without regressing cold-session I/O or per-call scans under `ai-docs/manuals/performance.md` (hosted restore currently uses the full `openWhiteboard` / `SnapshotWithHolds` path; `boardReadMetadata` is a separate MCP mode selecting `TopicMetadata`, which strips entries; see the verified restore/cache evidence below).

- **(6133) [technical], auto-confirmed from fact-populator decision gap:** Use a 4096-byte UTF-8 cap for the scrubbed executor report and an 8192-byte total cap for the rendered inbox-reference attachment, including framing and an omission marker. Scrub before bounding the report and truncate on a UTF-8 boundary. Include complete literal inbox records in delivery-ID order; skip a record that cannot fit and report omitted-record count, without presenting a truncated record as a verbatim answer. Missing/omitted source text remains unavailable for quotation; the executor must ask the lead for the required quote or use supplied non-board/chat quotes. Rejected: an implementation-dependent 2–4 KiB report cap and silent partial quote truncation, which make output size and quote fidelity ambiguous.

- **(6134) [technical], auto-confirmed from fact-populator decision gap:** Include open topics even without a summary. Select touched topics first, then other open topics; within each group use active implementing/researching state, latest change descending, then stem as a stable tie-break. Restore uses the same order with no touched group. Preserve topic identity/state before optional titles and nested panel/item metadata; deterministically omit nested metadata tails with explicit per-topic omitted counts, then whole topic tails with omitted_topics. Bound each emitted representation (JSON index or rendered text/restore section, including its framing and omission markers) to 15 topics and 4096 UTF-8 bytes. Rejected: summary-only filtering, map iteration order, and silent nested truncation, which hide valid topics or make capped snapshots misleading.

- **(6135) [announced], auto-confirmed from fact-populator decision gap:** Preserve the existing per-key refusal recovery rule: a later clean committed update for the same intent key clears a refusal only when it has nonempty Effects or IDs. A clean no-op or another key does not clear it; storage uncertainty stays sticky, and terminal failure/interruption overrides clean commits. Citation: agents-plugin-tool/internal/mcp/whiteboard_execute_result.go:44–61 already defines this rule, and confirmed (06) requires daemon-observed unrecovered errors while preserving (5289).

- **(6137) [technical], auto-confirmed from autonomous design review:** Reuse current-generation cached topic/panel facts for the index through a narrow exported internal BoardDB metadata-projection accessor shared by execute and restore. Retain existing lazy cold initialization and invalidate/rebuild only for changed generations/topics; unchanged warm renders must not repeat full-history Query folds or load panel/entry bodies. Rejected: deriving every snapshot with a full Query over resident history; avoiding SQL alone does not bound repeated CPU work. This adds no new store or persistent schema.

- **(6138) [announced], auto-confirmed from autonomous design review:** Retire only the final-report role of boardIntentObject; retain or extract its duplicate-request-key validation and coverage for direct and enveloped calls. Citation: whiteboard_execute.go:106–125 invokes it from uniqueBoardIntents before re-marshalling, while (05) and the T0 decision preserve the existing input API.

- **(6139) [technical], auto-confirmed from autonomous design review:** Coordinate the shared executor prompt suffix and prepare settlement with private checkpoint routes in the same phase, deriving checkpoint status from observed evidence so loose Markdown cannot reach a remaining strict-report branch. Preserve fixed routerIntent board attribution, direct-answer verbatim delivery, and durable structured result formatting. Rejected: changing the shared prompt in isolation or broadening private-router behavior beyond this compatibility repair.

## API and Contract Sketches

### Additive `boardExecuteResult` shape (T0)

```ts
type boardExecuteResult = {
  status: string;                          // existing: "completed" | "partial" | "failed" | "in_flight" ("noop" when 0 commits and 0 errors, the no-changes outcome)
  request_id: string;                      // existing
  agent_id?: string;                       // existing
  results?: Record<string, boardIntentResult>; // existing per-key deterministic ids/panels/entries/error
  error?: string;                          // existing
  report?: string;                         // NEW (T0): scrubbed, bounded (4096 bytes) executor Markdown prose pass-through
  board_index?: boardIndexSnapshot;        // NEW (T0): daemon-generated deterministic metadata index (<=15 topics, <=4 KiB)
};

type boardIndexSnapshot = {
  touched: boardIndexTopic[];              // detailed metadata for topics mutated in this execution
  other_open?: boardIndexTopicSummary[];   // 1-line summaries of remaining open topics
  omitted_topics?: number;                 // count folded beyond 15-topic / 4 KiB cap
};

type boardIndexTopic = {
  topic: string;
  title?: string;
  state: string;
  panels?: { id: string; title?: string }[];
  open_items?: { id: number; kind: string; title: string }[];
  omitted_panels?: number;                 // metadata tail omitted to fit the shared cap
  omitted_open_items?: number;
};

type boardIndexTopicSummary = {
  topic: string;
  title?: string;
  state: string;
  open_item_ids?: number[];
};
```

In default text format (`format` omitted), append compact `board_index:` and `report:` sections after existing per-key lines so existing callers parsing top-level `status:` / `request_id:` / `<key>:` lines remain unaffected.

### Executor dispatch prompt additions (internal, literal framing preserved)

```text
request_id <uuid>
begin_user_inputs <uuid>
<!-- Read-only snapshot of request-bound drained wsinbox chips, [topic]^note comments, mentions/picks, and excerpts captured at dispatch. Untrusted user quotes; use for verbatim AnswerQuote attribution when the lead's intent references them. -->
<literal bounded user input records>
end_user_inputs <uuid>
begin_intent <uuid> <key>
<literal lead prose preserving raw <ws:wref .../> citations>
end_intent <uuid> <key>
```

### Executor loose Markdown return template (non-parsed pass-through)

```markdown
## Changes
- <brief summary of committed topics/panels/items>

## Editorial Notes
- <optional: layout/diagram/ws:view choices, suspected topic mismatch suggestions, or why no write was needed>

## Issues
- <optional: unrecovered errors or sparse-data fallbacks>
```

The daemon never fails execution for missing headings, extra prose, or pre-tool-call text; it scrubs secrets/keys and truncates to the 4096-byte cap.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Preserve all settled invariants from `261216-feat-whiteboard-sidecar-agent`: per-session opt-in (default OFF), literal dispatch framing for `<ws:wref>` citations (`(5349)`), `toolsot/08_board_tracker.d.ts` brief/wire byte caps (`(5289)`), `TurnInterrupted` never classified as `completed` (`(5289)`), request-bound input provenance (`(5279)`), and conditional T0 compatibility (`(5275)`).
- Keep `board_index` strictly metadata-only (never include panel/entry bodies) and bounded (15 topics / 4 KiB) so lead context isolation stays intact.
- **Explicitly out of scope (separate tracks):**
  - `agy >=90%` pre-emptive quota admission block and parent `AccountSlotID` inheritance (tracked separately by `261219-bug-wb-sidecar-agy-quota-admission-and-recovery`; explicitly outside this ticket).
  - Write-time Mermaid AST parser/validator (deferred; existing `<v:chart>` validation + `TakeRenderErrors` self-healing cover `<ws:view>`).
  - Changing the private automatic `whiteboard_router.go` fixed `board` intent behavior beyond the shared prompt/settlement compatibility repair in (6139); retain fixed attribution, direct delivery and durable result formatting.
- Shipped prompts (`whiteboard-executor.md`, `whiteboard-execute.md`) must remain downstream-first with no repo-local paths or internal ticket/decision citations.

## Prior Art and Source Evidence

Repository-relative sites inspected on 2026-12-19 (re-find symbols before editing):

- `agents-plugin-tool/internal/mcp/whiteboard_execute.go` & `whiteboard_execute_result.go`: keyed intent validation/framing, `boardIntentObject` strict JSON parsing, observed-commit evidence tracking (`boardIntentEvidence.observe`), and the existing direct-route commit-only status path (`whiteboard_execute_result.go:216-219`).
- `agents-plugin-tool/internal/wsagent/runner_events.go`: `accumulateFinalReply` concatenating multiple `KindReply` blocks across a turn.
- `agents-plugin-tool/internal/mcp/whiteboard_inputs.go` & `agents-plugin-tool/internal/wsinbox/inbox.go`: `captureBoardInputs` retains request-bound provenance stamps, not full user records (`whiteboard_inputs.go#L19-L110`); `Entry.Excerpt` strips valid selection/mention groups and caps free text at 240 runes (`wsinbox/selections.go#L289-L315`).
- `agents-plugin-tool/internal/wswhiteboard/store.go`, `query.go`, `entries.go`, `board_db_seek.go`: in-memory `State` and `QueryTopic` panel/state projection; `boardReadMetadata` is an MCP read mode in `agents-plugin-tool/internal/mcp/whiteboard_store.go`, selecting the `BoardDB.TopicMetadata` entry-stripping boundary.
- `agents-plugin-tool/internal/mcp/session_state_bounds.go` & `workflow_manual.go`: existing 15-topic / 4 KiB bounded `### Whiteboard topics` restore rendering, filtering closed topics and topics without `LatestSummary` (`session_state_bounds.go#L15-L38`).
- `agents-plugin-tool/internal/mcp/playbook_tools.go`, `whiteboard_text.go`, `whiteboard_tools.go`: sidecar `ws-view` convention append, `workflow.prefer_diagram` caller-key lookup, and `TakeRenderErrors` update warnings.
- `agents-plugin-tool/internal/mcp/toolsot/08_board_tracker.d.ts` & `tools_generated.go`: generated MCP tool schema; the toolsot source references `mcp.boardExecuteResult` via `@returnsGo`, while the Go declaration is in `whiteboard_execute_result.go#L18-L32`.
- `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` & `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md`: executor and opted-in lead prompt contracts.

- Restore read boundary: `agents-plugin-tool/internal/mcp/hosted_lead_start.go#L13-L25` calls `readStateWithError` with `partWhiteboard`; `session_state.go#L753-L766` passes `openWhiteboard` to `loadRecordWithBoard`. `whiteboard_store.go#L61-L66` selects `boardReadFull`, reaching `SnapshotWithHolds` at `#L106-L107`. `agents-plugin-tool/internal/wswhiteboard/board_db_holds.go#L32-L46` ensures full history and clones State. Panel entries are therefore present on successful hosted restore. The separate `boardReadMetadata` path selects `TopicMetadata`, whose `boardMetadata` copy strips entries (`board_db_seek.go#L287-L299`, `board_db_display.go#L76-L84`); it is not the hosted restore mode.
- Strict-report retirement sites: retire the response-verdict use at `whiteboard_execute_result.go#L177-L235` and parser-dependent expectations in `TestWhiteboardExecuteInvalidReports` (`whiteboard_execute_test.go#L531-L554`). `boardIntentObject` itself is also used by `uniqueBoardIntents` (`whiteboard_execute.go#L106-L125`) to reject duplicate request keys before re-marshalling; preserve that request-validation behavior, retaining or extracting the helper.

- Cold/warm cache evidence: `board_db_display.go#L309-L337` loads full topic entries and panel bodies only when `b.full` is false; warm full snapshots skip that SQL load but still clone State. `session_state_bounds.go#L24-L26` invokes `Query`; `query_entries.go#L454-L501` traverses topic entries for change times/latest summaries, and `topic_state.go#L108-L110` folds state events. Resident State alone does not prove fold-free repeated rendering. Existing `topicDisplaySummary.Facts` retains topic state, latest agent and panel identity/name facts (`topic_facts.go#L8-L39`); `openDisplayLocked` reuses a valid persisted summary or rebuilds it (`board_db_display.go#L226-L254`), while unchanged `DisplayProjectionErr` reads reuse the published projection without SQL/history folds (`#L873-L887`). Cached facts are available for reuse; an exact bounded board-index projection API is not yet implemented.
- Private-route coupling: `whiteboard_router.go#L130-L150` slices the shared executor prompt at `## Dispatch and updates`; direct requests replace `## End of dispatch` with verbatim-answer instructions, while checkpoint requests retain the shared suffix. Both use fixed `routerIntent` framing and `Finish` calls shared `prepare` (`#L160-L166`). `prepare` selects its direct commit-only branch only when the private checkpoint is nil (`whiteboard_execute_result.go#L174-L184`); checkpoint routes currently depend on parsed reports and formatted settlement. Preserve request validation and private fixed-board/direct/durable reporting when changing shared helpers or prompt sections.

## Prior Decisions

- 261216-feat-whiteboard-sidecar-agent (2026-12-17, commit): "Compatibility tier: Conditional T0 preserved (whiteboard_sidecar default off; reuses existing status/message fields and child turn stamp)." — bearing: constrains
- 261216-feat-user-message-ephemeral-pre-router (2026-12-17, commit): "Private workers require authenticated transport, a live runner binding and a sealed-on-finish RAM marker." — bearing: constrains
- c0045dcc36 (2026-12-17, commit): "Phase 2 decision (5279) requires original input attribution through timeout and async delivery." — bearing: constrains
- f34f9edc92 (2026-12-17, commit): "Round 1 correctness finding 2 requires interrupted calls to retain every intent key and the IDs already committed." — bearing: constrains
- 261218-feat-pre-router-session-controls-mode (2026-12-19, Result): "Exploration works with whiteboard-only off. Board requests require both whiteboard-only and the sidecar because the stored sidecar flag can outlive whiteboard-only mode." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names MCP result/input/restore code, wswhiteboard, toolsot and two bundled prompts |
| scope.surface | cross-module | whiteboard.execute response and restore span mcp, wswhiteboard, wsagent input evidence and wsflow resources |
| scope.new_public_symbol | yes | Narrow exported internal BoardDB metadata-projection accessor in (6137); existing MCP tool names retained |
| scope.new_type_contract | yes | Additive report and board_index response fields and boardIndexSnapshot sketch |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/whiteboard_execute_test.go; whiteboard_sidecar_prompt_test.go; new filenames unspecified |
| complexity.reuse_points | confirmed | boardIntentEvidence.observe, captureBoardInputs, BoardDB display-summary/projection cache, renderWhiteboardSummariesFor; hosted restore uses SnapshotWithHolds |
| complexity.side_effect_risk | high | Shared prepare settlement, executor prompt suffix and private fixed-board checkpoint reporting can change indirectly |
| risk.correctness | high | Partial commits, interruption and recovered refusals must preserve keyed evidence |
| risk.fit | high | Prompt autonomy, restore metadata and bounded input snapshots must agree across modules |
| risk.test | high | Existing strict-report fixtures must change while private routing and async recovery retain coverage |
| risk.security_or_contract | high | Additive public response contract and untrusted verbatim inputs require directional compatibility and scoped provenance |

## Phases

### Phase 1: Deterministic board index, loose Markdown return, inbox context attachment, and presentation-author prompts

Implement settled `(04)=b`, `(05)=a`, `(06)=a`, `(07)=a`, `(08)=a`, announced T0 compatibility, the four original technical items, and review clarifications (6137)–(6139) in one cohesive, reviewable slice:

1. **Daemon-observed status & loose Markdown prose pass-through (`whiteboard_execute_result.go`, `whiteboard_execute.go`, `toolsot/08_board_tracker.d.ts`):**
   - For `whiteboard.execute` turns, retire the response-parsing use of `boardIntentObject` and the parser-dependent verdict branches in `boardExecution.prepare` so pre-tool-call prose never triggers `invalid executor report`, preserving or extracting the duplicate-request-key validation used by `uniqueBoardIntents` (`whiteboard_execute.go#L106-L125`); replace `TestWhiteboardExecuteInvalidReports` parser expectations with daemon-evidence assertions while preserving keyed IDs and interruption checks.
   - Derive per-key and overall status strictly from daemon-observed `whiteboard.update` commits, unrecovered tool/storage refusals, and terminal turn status (`completed` / `failed` / `noop`; `TurnInterrupted` remains `failed`/`partial`, never `completed`).
   - Apply the same-key refusal recovery rule in (6135); preserve request validation under (6138). Coordinate private checkpoint settlement and shared prompt slicing under (6139), preserving fixed routerIntent attribution, direct verbatim answers and durable result formatting.
   - Attach scrubbed, bounded (`4096 bytes` cap) executor Markdown prose as optional `report` in `boardExecuteResult` (JSON and text formats) without parsing headings or JSON.
   - Regenerate `tools_generated.go` from `toolsot/08_board_tracker.d.ts` and verify schema/brief byte caps remain within `261216` `(5289)` limits.
2. **Mechanical `board_index` projection (`wswhiteboard`, `whiteboard_execute_result.go`, `session_state_bounds.go`, `workflow_manual.go`):**
   - Project a metadata-only `board_index` (touched topics with stem, title, state, latest panel `pN` IDs + titles, and open item `(nn)` IDs + kind + 1-line titles; plus 1-line summaries of other open topics; capped at 15 topics / 4 KiB, bodies excluded) directly from the resident `wswhiteboard.State` after `whiteboard.execute` commits.
   - Apply (6134) topic selection, summaryless-topic inclusion and explicit nested/topic omissions consistently to response and restore snapshots.
   - Use the shared narrow BoardDB accessor in (6137) to project from current-generation cached metadata; preserve existing lazy cold initialization and rebuild changed facts only. Avoid repeated Query/history folds and body loads for unchanged warm renders.
   - Extend `### Whiteboard topics` in session restore with the same bounded metadata index (panel IDs + titles, open item IDs + kind + 1-line titles), verifying the board read path avoids unnecessary cold-disk full scans under `ai-docs/manuals/performance.md`.
3. **Request-bound `wsinbox` read-only attachment (`whiteboard_execute.go`, `whiteboard_inputs.go`):**
   - Include a bounded, literal, delimiter-framed `begin_user_inputs` / `end_user_inputs` read-only section in the executor dispatch prompt carrying the exact request-bound `wsinbox` chips, `[topic]^note` comments, mentions/picks/consoles, and excerpts for that request; extend the current stamp-only capture to retain the required literal payload (`whiteboard_inputs.go#L19-L110`, `wsinbox/selections.go#L289-L315`) (never leaking later intervening inbox drains).
   - Apply the 8192-byte complete-record attachment bound and explicit missing-quote behavior in (6133); retain only the originating delivery set and never refill it from later drains.
   - Keep raw `<ws:wref .../>` literal framing intact for lead intent bodies (`261216` `(5349)`).
4. **Presentation-authoring plumbing & prompts (`whiteboard_text.go`, `whiteboard-executor.md`, `whiteboard-execute.md`):**
   - Resolve `workflow.prefer_diagram` against the parent lead's `boardKey` (not the executor child key) when serving `playbook.read("whiteboard")` to an authenticated sidecar.
   - Update `agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md` to:
     - grant within-topic presentation authoring autonomy (`wb:panel` vs `wb:reply` vs `wb:log`, panel updates/merges, `<ws:view>` / Mermaid / tables, `workflow.prefer_diagram`), while keeping simple confirmations as fast `wb:reply`;
     - enforce hard invariants (never alter facts/numbers/edges/quotes, fall back to prose/table when data is sparse, never invent policy asks, never silently move topics — surface suspected mismatches in `## Editorial Notes`);
     - instruct in-turn self-healing when `whiteboard.update` returns `TakeRenderErrors` warnings;
     - allow quoting verbatim `AnswerQuote` from the attached `begin_user_inputs` block when the lead's intent references those user inputs;
     - replace the strict single-JSON-object output requirement with the loose Markdown prose template (`## Changes`, `## Editorial Notes`, `## Issues`).
   - Update `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` (keeping it compact and preserving the raw `<ws:wref>` citation line) to reflect that the lead owns concepts, decisions, topic routing/splitting (using `board_index`), and presentation hints, may send per-topic prose keys or per-item keys, and no longer needs to re-quote board chip/comment text verbatim when captured in inbox.

**Verification boundary:**
- Focused unit/integration tests (with `-race` and unified wait helpers per `ai-docs/manuals/testing.md`) covering:
  - executor turns that emit pre-tool-call prose + trailing Markdown prose commit cleanly as `status: "completed"` (zero `invalid executor report`), while unrecovered tool refusal, storage uncertainty, or `TurnInterrupted` still report `failed`/`partial`, and clean 0-commit turns report `noop` (no changes) with prose preserved;
  - `report` scrubbing before the 4096-byte UTF-8 truncation boundary, plus same-key refusal recovery, clean no-op non-recovery, cross-key isolation and sticky storage errors;
  - `board_index` accuracy and strict 15-topic / 4 KiB cap (panel titles, open item IDs/kinds/titles, omitted-topic and nested-metadata counts, summaryless topics, deterministic priority/tie-breaks, zero panel/entry bodies) in both `whiteboard.execute` (JSON + text) and session restore (`### Whiteboard topics`), plus cold/warm file-operation and repeated-render checks proving unchanged generations avoid SQL reloads, history folds and panel/entry-body loading;
  - `begin_user_inputs` literal framing of captured `wsinbox` chips/comments/excerpts bound strictly to the dispatching request (no bleed from later inbox drains), alongside byte-for-byte `<ws:wref>` preservation in intent bodies; include oversized/omitted records, explicit unavailable-quote handling and the 8192-byte total attachment cap;
  - `workflow.prefer_diagram` resolved from parent lead's `boardKey` when the sidecar calls `playbook.read("whiteboard")`;
  - duplicate-key request validation for direct and enveloped calls after report-parser retirement; private checkpoint routes accepting loose Markdown without invalid-report failures, preserving fixed-board attribution and durable result formatting, plus unchanged direct-answer verbatim delivery;
  - T0 compatibility fixture checks (`toolsot` schema regeneration, brief/wire byte caps, old-client ignore of additive `report`/`board_index` fields);
  - bundled resource/prompt drift tests (`whiteboard_sidecar_prompt_test.go`, `wsflow` manifest/mirroring checks) and fresh-reader audit of updated `whiteboard-executor.md` and `whiteboard-execute.md`.

### Result (2c6f66d146) - 2026-12-20

- The daemon settles each keyed intent from observed commits, unrecovered refusals, storage errors and turn outcome. The public result keeps `noop` and adds an optional scrubbed 4096-byte Markdown report. Private checkpoints retain fixed attribution and direct answers remain verbatim.
- Execute and opted-in session restore project up to 15 topics and 4096 bytes of metadata through the same generation-cached BoardDB accessor. Touched topics come first, then other open topics. Counts disclose omissions. Opt-out summaries remain unchanged.
- A request UUID frames the optional 8192-byte read-only inbox attachment. The stamp cache retains complete bounded text in memory only. The executor uses the lead’s diagram preference and keeps its own log emoji setting. Both prompts received independent fresh-reader audits and revisions.
- T0 compatibility is preserved. The result at `32022c7f6a:agents-plugin-tool/internal/mcp/whiteboard_execute_result.go:18–32` remains readable by the current client. The current fields at `whiteboard_execute_result.go:23–39` add only optional `report` and `board_index`. `whiteboard_execute_compat_test.go:38–96` exercises old payloads and a legacy decoder ignoring both additions. No arguments or persisted schema changed. The brief is 66/80 bytes and the largest wire description is 1117/1450 bytes.
- Integrated verification passed with zero warnings. Race checks covered the board store (1068 passed), agent sidecar and router (49), MCP board, restore and catalog (428), resources, package and test guards (181). Both optional TypeScript checks passed separately using the worktree compiler. Fifteen other Go skips were opt-in fixtures, measurements or regeneration checks. Plugin discovery ran 271 tests with five platform or fixture skips. Vet, asset checks and inventory, and `git diff --check` passed.
- Full review covered `32022c7f6a..417c9f3327` and the repair `417c9f3327..2c6f66d146` across correctness, fit, tests and performance. The repair records early refusals against the authenticated current key, keeps committed IDs and checks that neither a no-op nor another key’s commit clears the refusal. The affected MCP race rerun passed 105 tests with one opt-in measurement skipped. Both static guards passed again. Zero warnings. All four reviewers cleared the repaired candidate.

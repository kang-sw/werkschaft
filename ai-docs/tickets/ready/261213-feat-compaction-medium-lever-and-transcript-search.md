---
title: "무인자 ws/compact 즉시종료·5차 폴백 통합 요약기·연속 트랜스크립트 검색 도구"
related:
  261213-bug-compaction-lossless-prose-detailed-prompts: Track A fast-track companion removing prose truncation and brevity prompts; Track B develops in parallel and rolls onto develop after Track A lands
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: e6171b1d49f93bda
---

# Zero-Arg ws/compact Immediate-Stop Lever, 5-Pass Unified Audit-Event Summarizer, and Continuous Transcript Search Tools

## Background

Hosted session compaction still has three structural defects after Track A (`261213-bug-compaction-lossless-prose-detailed-prompts`) removes prose truncation and brevity prompts:

1. **Dual compaction paths and non-immediate cut:** `ws/compact` still advertises self-authored `summary` / `agenda_updates` / `target` / `resume` arguments, leads run a separate Stage 1 self-summary nudge instead of sharing the separate-summarizer path, Codex/Agy/Pi workers lack turn interrupt so self-`ws/compact` waits for natural turn end, and external rotation holds the old harness process alive until after the pooled summarizer finishes.
2. **Fragmented evidence flattening and self-model fallback:** The summarizer flattener currently combines a 16 KiB clipped display ring (`DialogBytes`) with a tool-call/tool-result-only audit extract (capped at 512 records / 4 MiB), omitting earlier dialog, mail, system reminders, and subagent records. On overflow or failure, `runSummaryLadder` falls back to the session's own model tuple (violating the `<= medium` primary rule for `large`/`xlarge` sessions), and Werk has no deterministic fallback.
3. **No self-scoped cross-compaction memory retrieval:** After one or more compactions—or after a delta-trimmed fallback pass—neither leads nor workers have a default-open tool to search or read their own pre-compaction audit log and display ring across rotations. Existing `ws/conv.*` tools are opt-in (`conv_history_access`), lead-only, workspace-wide, and do not read `wsauditstore`.

This ticket (Track B, rolling post-shipping) unifies lead and worker compaction behind a zero-argument `ws/compact` immediate-stop lever, feeds a separate summarizer the full flattened event span from prior compaction output through final output under a 5-pass progressive halving ladder (`<= medium` first, then `large`, then deterministic fallback), and ships self-scoped `ws/transcript.search` and `ws/transcript.read` tools spanning all rotations.

## Decisions

### D1 — Pure zero-arg `ws/compact` advertised lever with T0 hidden server aliases (`(2827)=b`, `(2830)=a`)
- **Compatibility tier:** **T0 (transparent)**. No minor bump; safe for rolling merge onto `develop`.
- **Advertised schema (`mcp/toolsot/01_core.d.ts`, regenerated `tools_generated.go`, `server_inventory.go`, `code_mode_catalog.go`):** Hide `summary`, `agenda_updates`, `target`, `resume`, and `format` from the advertised `ws/compact` schema for all sessions so agents see a pure zero-argument compaction lever (only required `session_key` in direct MCP; bare `ws.compact()` in Code Mode).
- **Hidden server-side T0 compatibility aliases (`mcp/compaction.go`, `mcp/tool_arguments.go`, `mcp/do_tool.go`):**
  - `agenda_updates`: silently accepted and applied when compacting self so legacy callers never silently lose agenda writes they believe succeeded.
  - `target`, `resume`, `format`: silently accepted so internal worker HTTP forwarding (`wsagent/children.go`), dashboard companion idle compaction (`resume=false`), and legacy callers continue functioning unchanged.
  - `summary` (plus existing hidden `lead_summary` and string-valued `summary`): silently accepted and ignored—skip self-summary validation and rejected-draft caching, and immediately run the unified immediate-stop -> separate summarizer pipeline.
- **Worker `agenda.clear` exposure (`(2838)=a`, T0):** Add `"agenda.clear"` to `workerWorkflowTools` (`wsagent/builtin.go`) alongside hiding `agenda_updates` on `ws/compact`. The MCP role inventory (`mcp/server_inventory.go`) already permits `agenda.clear` for delegate/leaf roles; it was only omitted from `workerWorkflowTools`, so `compact(agenda_updates: {key: null})` was a worker's sole way to delete a top-level agenda key. With the advertised alias gone, `agenda.clear` completes per-session-private worker agenda CRUD (`agenda.set` + Track A `agenda.list` + `agenda.clear`). Keep `agenda.clear` absent from read-only `ChildSafeWSTools` and treated as mutable in permission inference (unlike read-only `agenda.list`).
- **Unified lead/worker path:** Retire the Lead Stage 1 self-summary nudge prompt (`wsagent/compaction.go`). Both leads and workers use the same immediate-stop -> separate summarizer mechanism.
- **Stage 1 retirement keeps resume ownership and `PendingCompaction` schema (technical, reconciles `082e15b2fa`):** The explicit continuation intent that Stage 1 carried (`compactStage1Resume`, plus the runtime-only `reconcileOwnsResume` rule that natural settlement clears only continuation introduced by native reconciliation) flows directly from the accepted `compactRequest.resume` into the unified rotation, so a caller- or auto-requested resume still survives a natural turn end. The persisted `PendingCompaction` JSON shape (`note`, `restore_bundle`, `resume`, `resume_internal`, `origin`, `rotated_after_sends`, `stage`, `after_seq`) stays unchanged (T0). Removing the `compactStage1*` runtime fields over keeping them as dead state - they are in-memory only and the unified path has no Stage 1 window; carrying the resume bit on the request keeps the `082e15b2fa` ownership guarantee without a second prompt round trip.
- **Immediate session termination across all harnesses:**
  - External harnesses (Claude, Codex, Agy, Pi — both leads and workers, including Codex/Agy/Pi workers lacking turn interrupt): when a hosted session invokes `ws/compact`, once the MCP tool call returns/flushes its response, capture compaction evidence (flush + audit window read + ring read) and call `retireCompactionProcess` immediately in the compaction rotation path (see Retire-first rotation mechanics below) **before** launching the separate summarizer—never waiting for natural turn end or keeping the old holder alive across summarization. Keep `compactCommand`/`summaryPending`/`cmpActive` active across the entire retire + summarize + respawn window (preserving `4584cde5f7` active-child accounting in `wsagent/runner_meta.go`) and keep the session inbox held until rotation completes.
  - Werk in-process sessions: immediately block the turn loop at the tool-boundary gate (`compaction_turn_cut.go`) and execute the unified 5-pass summarizer before replacing the transcript in place.
  - Standalone / non-hosted sessions: retain the existing `unsupported: the caller is not a hosted session` refusal.
- **Retire-first rotation mechanics (technical, design review):**
  - Retirement happens inside the compaction (pooled-summary) rotation path, after evidence capture - not unconditionally at the top of the shared `rotateExternalSession`. Harness-switch and account-slot rotations keep their current ordering: retirement stays inside the durable admission held across retirement, direct `startLead`, and authority transfer, after `ackInboxClaims`.
  - Immediate stop for workers without turn interrupt dispatches through the tool-boundary cut (`cutAtToolBoundary` / `allowsCompactCut` in `compaction_turn_cut.go`) so a self `ws/compact` no longer waits in `armCompactBoundary` / `compactPending` for natural turn end.
  - The pooled-summary abort/supersede rules (`c.proc != proc || c.summaryTurnEpoch != turnEpoch` and process-exit `cancelSummaryRotation`) are rewritten for a retired holder: the intended exit of the retired process never aborts the summary, and any remaining abort after retirement lands on deterministic fallback + respawn, never on "resume the old session".
  - A daemon quit mid-summary leaves a `PendingCompaction` stage record (schema unchanged) that restart completes through the same deterministic-or-ladder path.
- **Native compaction mode unchanged (`(2834)`, confirmed as whiteboard `(2840)`):** `ws/compact` under `compaction.lead_mode` / `compaction.worker_mode = native` stays harness-native `/compact`. With Stage 1 retired, the `lead != nil` term of `usesRotation := lead != nil || forceRotate || wsManagedCompaction()` (`wsagent/compaction.go`) disappears, so native-vs-unified routing stays keyed on `wsManagedCompaction()`. Rejected: forcing native-mode sessions onto the unified ladder - native mode is an explicit per-harness opt-in and D1-D3 cover ws-managed compaction only.
- **Deprecate `compaction.summary_mode` (`(2833)=c`, confirmed as whiteboard `(2839)`, T0):** Keep the `compaction.summary_mode` key and its `self` value readable (`wsconfig/compaction.go`, config transfer portability), but treat `self` as `pooled` so every ws-managed compaction runs the unified 5-pass ladder. Mark the setting deprecated/hidden with a deprecation notice in the dashboard settings catalog (`wsdashboard/assets/dashboard-settings-catalog.json`), settings UI, onboarding (`dashboard-onboarding-advanced.js`), all `wsi18n/tables/*.json`, the `mcp/compaction.go` config entry, and any config manifest that lists the key, following `config-settings-ui.md`. Rejected: (a) silently running pooled while still advertising `self` - overrides the user's visible choice without notice; (b) `self` as deterministic-only - creates a second, lower-quality compaction tier the owner did not ask for.
- **Rejected:**
  - Advertising `target?`/`resume?` publicly (`(2830)=b`) — rejected to keep the agent-facing lever strictly zero-argument while preserving server-side hidden aliases.
  - Hard-rejecting legacy parameters (`(2830)=c`) — rejected because removing accepted parameters without working aliases is T3 (`release-compatibility.md`) and would require a minor bump and lock out prior-minor plugins.
  - Preserving Lead Stage 1 self-authored summary generation (`(2827)=a`) — rejected because all compactions must go through one unified separate-summarizer path starting at `<= medium`.

### D2 — Unified full audit-event flattener from prior compaction output through final output (Owner directive on `e12674`)
- **Boundary and input span:** Start from the **prior compaction output** (the leading `KindCompaction` envelope returned by `wsauditstore.CurrentWindow`, carrying prior compaction output `Out` / `Meta.compaction_summary`, or session start if no prior compaction cut exists) and flatten **all events from that prior compaction cut through the final output** in chronological order:
  - Read all post-cut `wsauditstore` events (`user`, `assistant_text`, `thinking`, `tool_call`, `tool_result`, `hook`, `system_reminder`, `system`, `compaction`, `subagent`) rather than only `tool_call`/`tool_result` capped at 512 records / 4 MiB.
  - Merge post-cut display-ring-only kinds (`mail`, `wake`, `command`, `card`, `ui`, `whiteboard-effects`) from `wslive` in chronological order so undelivered mail arrivals and wakes missing from `wsauditstore` are preserved.
  - Keep `wscompact.Scrub` of the session's own `WSKey` (and other configured secrets) in the unified flattener, as the current dialog/transcript builders do.
  - On Pass 1 (`1/1` full transcript), do **not** apply the legacy ad-hoc pre-clips (`DialogBytes = 16 KiB`, `ToolBodyBudgetBytes = 64 KiB`, `ToolBodyPerOutputBytes = 8 KiB` per tool output (`agents-plugin-tool/internal/wscompact/evidence.go#L66-L67`), `ToolRecordCap = 128` tool records (`evidence.go#L70`), or `16 KiB` clips on state/agenda/held-mail/task/prior-prose such as `WorkerTaskBytes` (`wscompact/checkpoint.go#L23`) and the `summaryState` `16<<10` bound (`wsagent/compaction_evidence.go#L126`)). Prior compaction output and restored state/agenda/held-mail/task remain unclipped across all passes; delta size reduction is governed exclusively by the D3 5-pass ladder.
- **Cut linkage metadata (T0 additive):** Add an optional `prev_cut_id` metadata key on `KindCompaction` cut envelopes pointing to the preceding compaction cut's event/source ID (fitting comfortably inside the `~48 KiB` safe metadata envelope alongside sibling keys).
- **Rejected:**
  - Continuing to combine a 16 KiB clipped display ring with a tool-only audit extract — rejected because it silently discarded dialog, mail, system reminders, and subagent events before the summarizer ran.

### D3 — 5-pass progressive halving fallback ladder + deterministic safety net (`(2831)=b`, Owner Principle 3)
- **Shared ladder (`runSummaryLadder`, used by both External sessions and Werk):** Replace the current repair + self-tuple fallback with a fixed 5-pass LLM ladder followed by a deterministic fallback safety net:

| Pass | Summarizer Tier | Input Delta | Preserved Intact |
|---|---|---|---|
| 1 | `<= medium` (`small` for `small` sessions; `compaction-summary:medium` otherwise) | **1/1** (100% full flattened delta) | Prior compaction output + full state/agenda/held-mail/task |
| 2 | `<= medium` | **1/2** (newest half of flattened delta; oldest 1/2 trimmed) | Prior compaction output + full state/agenda/held-mail/task + omitted-range pointer |
| 3 | `<= medium` | **1/4** (newest quarter of flattened delta; oldest 3/4 trimmed) | Prior compaction output + full state/agenda/held-mail/task + omitted-range pointer |
| 4 | `compaction-summary:large` | **1/1** (100% full flattened delta) | Prior compaction output + full state/agenda/held-mail/task |
| 5 | `compaction-summary:large` | **1/2** (newest half of flattened delta; oldest 1/2 trimmed) | Prior compaction output + full state/agenda/held-mail/task + omitted-range pointer |
| Fallback | Deterministic (no LLM) | Deterministic carryover + state | External AND Werk (new for Werk) |

- **`compaction-summary:large` resolution:** Add a dedicated cached resolver entry in `compactionSummaryCache` resolving `CompactionSummaryRole + ":large"` via `TierGraph.Resolve` without `capSummaryRoute` capping it down to `medium`.
- **No `xlarge` / self-tuple fallback:** Remove the legacy fallback to the session's own model tuple (`wsagent/compaction_overflow.go` and Werk's `compactModelProse` self-model fallback). Even `xlarge` sessions cap Pass 4–5 at `compaction-summary:large` and fall back deterministically if all 5 LLM passes fail.
- **Delta halving & omitted-range pointer:** When Pass 2, Pass 3, or Pass 5 trims the oldest 1/2 or 3/4 of flattened delta events (by chronological event span / byte mass), inject a concise, explicit omitted-range pointer into both the summarizer prompt and the resulting restored checkpoint metadata so the resumed session knows it can recover exact trimmed details via `ws/transcript.search` / `ws/transcript.read`.
  - Pointer shape (technical): an endpoint range, not an ID list - first and last omitted event IDs (audit event ID, or ring entry ID for ring-only kinds), their timestamps, and the omitted event count. Endpoint pair over an exhaustive ID list - the list grows with the trimmed span and would itself pressure the summarizer budget, while the endpoints are enough for `ws/transcript.read` (`id` + `after`) and `ws/transcript.search` (`since`/`until`) to recover the span.
  - Phase split (technical): Phase 1 emits the pointer data with neutral wording that names no tool; Phase 2 adds the `ws/transcript.*` mention once those tools exist. Neutral-then-extend over landing both phases together - Phase 1 stays independently shippable without advertising tools that do not exist yet.
- **Werk deterministic fallback:** Add deterministic fallback parity to Werk so compaction never hard-errors or wedges an in-process Werk session after Pass 5 fails.
- **Ladder-wide time budget (technical, design review):** Each pass keeps a per-pass response-start + inference budget; the ladder as a whole gets an explicit ladder-wide budget sized for 5 passes. Werk replaces the single `werkPooledSummaryResponseStartBudget + werkPooledSummaryInferenceBudget` (30s + 3m) context wrapping the whole `runSummaryLadder` (`wsagent/werk_compaction_summary.go`) with per-pass contexts and extends the Werk command watchdog to cover the ladder-wide budget. The deterministic fallback always runs on a fresh, non-cancelled context so ladder timeout or cancellation still produces a checkpoint.
- **Pass advancement by failure class (technical, design review):** context overflow -> next pass (which halves input or escalates tier per the table); provider unavailable / start failure -> skip remaining passes of the current tier and go to the next tier (Pass 4), or to deterministic fallback after the `large` tier; rejected summary -> one repair attempt within the same pass, then next pass; per-pass timeout -> next pass; ladder-wide cancellation or budget exhaustion -> deterministic fallback.
- **Halving measure and oversized newest events (technical, design review):** Halving is measured by flattened byte mass (newest events kept until the 1/2 or 1/4 byte share is reached), not event count. If a single newest event alone exceeds the pass's share, it is still kept whole (no ad-hoc clip is reintroduced) and the pass may overflow; landing on deterministic fallback in that case is accepted under the ladder-only reduction directive (D2).
- **Rejected:**
  - Strictly forbidding `large` on all retries (`(2831)=a`) — rejected because compaction failure is the worst outcome and verbose flattened transcripts may exceed `medium` capacity.
  - Escalating to `large` at 1:1 only without a 1/2 retry — rejected because verbose flattened formatting can still overflow a `large` model at 1:1.

### D4 — Self-scoped continuous cross-compaction transcript tools (`(2826)=a`, `(2832)=a`)
- **Compatibility tier:** **T0 (transparent)** — two new additive MCP tools (`ws/transcript.search`, `ws/transcript.read`); old binaries ignore unknown tools and suffer no data impact.
- **Visibility & security boundary:**
  - Open by default to **all hosted sessions** (both top-level leads and workers/delegates) with **no `conv_history_access` opt-in gate**.
  - Strictly scoped to the caller's **own `ReplyID`** (continuous across all compactions/rotations, since `ReplyID` never changes on rotation), plus optional `target` limited strictly to **owned descendants** for leads/subleads using the existing `compactDescendant` / `convKnown` lineage check. Never exposes sibling sessions, unrelated workspace sessions, or other projects.
  - Non-hosted sessions (`s.conv == nil`) receive an explicit `unsupported` refusal; do **not** reuse `convAccessRefusal`.
  - Secret scrubbing (technical, design review): returned snippets and bodies are scrubbed with `wscompact.Scrub` against the target session's `WSKey` (and the caller's) on read, regardless of write-time `wsredact` coverage, so a lead reading an owned descendant never receives the descendant's ws bearer key. Read-time scrub over relying on write-time redaction alone - write-time coverage of ws session keys in tool arguments is not verified, and read-time scrub is cheap defense in depth.
  - Closed / archived descendants (technical, design review): `convKnown` resolves only live or parked convs, so `target` lineage for closed or archived descendants is checked against the persisted record parent chain; a descendant whose history was removed by archive expiry (`261212-feat-session-index-hot-archive-buckets-and-lazy-load` Phase 2) surfaces as `history_evicted: true`, not as an access refusal.
- **Host architecture (`performance.md` compliant):**
  - Add a sibling `TranscriptHost` interface implemented on `*wsdashboard.Daemon` (in-process, mirroring `ConvHost`), reusing Daemon's existing handles: `d.audit` (`wsauditstore.Store`), `d.convIdx` (`wsconvidx`), and archive `coldReader` (`session_archive_read.go`) so archived session directories under `sessions-archive/` remain seamlessly readable without redundant file opens.
- **Tool contracts (`mcp/toolsot/` -> generated schemas + Code Mode catalog):**
  - `ws/transcript.search`:
    - Parameters: `session_key` (required), `query?: string` (search text; optional when filtering by kind/time), `target?: string` (self or owned descendant key/`id:<reply-id>`), `sources?: Array<"audit" | "ring">` (default both), `kinds?: Array<string>`, `since?: string` (RFC 3339), `until?: string` (RFC 3339), `order?: "newest" | "oldest"` (default `"newest"`), `limit?: number` (bounded default/max), `cursor?: string`, `max_bytes?: number` (bounded).
    - Numeric bounds (technical): the implementer fixes concrete default and maximum values for `limit`, `max_bytes`, and `before`/`after` on both tools, reusing existing `ws/conv.*` / audit-route paging limits where they apply, states them in the tool descriptions, and pins them in Phase 2 verification (c). Implementer-chosen over ticket-fixed numbers - no confirmed decision depends on the exact values, and the existing paging limits are the consistency reference.
    - Cursor and index readiness (technical, design review): `wsconvidx.Search` has no cursor, so the merged `next_cursor` encodes both sources' positions (ring index offset/rank position and audit page cursor); search reconciles the caller's/target's conv index before querying so not-yet-indexed sessions are covered.
    - Execution: combines `wsconvidx` (display ring FTS5) and `wsauditstore` bounded cursor scan (up to 64 MiB scan budget per request, matching `wsdashboard/audit_read_routes.go` / `audit_query.go`), deduplicating/merging results cleanly and traversing archived buckets via `coldReader`.
    - Return fields: ordered hits (`source`, `id`, `kind`, `timestamp`, `compaction_epoch` / nearest cut marker, bounded `snippet`, `call_id?`, `tool?`), `next_cursor?`, `scan_capped: boolean`, `history_evicted: boolean` (true when requested span predates retained ring/audit windows).
  - `ws/transcript.read`:
    - Parameters: `session_key` (required), `source: "audit" | "ring"`, `id?: string` (exact audit event ID or ring entry ID), `before?: number` / `after?: number` (bounded surrounding context window), `cursor?: string`, `target?: string` (self or owned descendant), `limit?: number`, `max_bytes?: number` (bounded).
    - Execution: returns exact verbatim records (full retained bodies up to store body ceiling, bounded by `max_bytes`) from `wsauditstore` (`ReadPage`/ID lookup) or display ring (`coldReader` aware), with `next_cursor?` and `history_evicted: boolean`.
- **Restore guidance:** Mention `ws/transcript.search` and `ws/transcript.read` concisely in compaction restore checkpoint guidance (and Pass 2/3/5 omitted-range notices) so resumed leads and workers know how to retrieve pre-compaction context.
- **Rejected:**
  - Extending `ws/conv.search` / `ws/conv.history` (`(2832)=b`) — rejected because `ws/conv.*` is governed by the opt-in cross-session `conv_history_access` lead-only security model, which conflicts with default-open self-session memory retrieval for workers and leads alike.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_*.go, agents-plugin-wsflow/*config-manifest.json, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- **Implementation manuals (required reads before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (all shipped prompts, restore text, and MCP tool descriptions must remain downstream-first)
  - `ai-docs/manuals/ws-mcp.md` (schema SoT, `go generate ./internal/mcp`, `TestDocReturnShapePreservesExistingSurfaces`, golden updates)
  - `ai-docs/manuals/release-compatibility.md` (T0 compatibility proof for hidden `ws/compact` aliases, additive `prev_cut_id` metadata, and additive `ws/transcript.*` tools)
  - `ai-docs/manuals/performance.md` (reuse active `Daemon` handles, 64 MiB bounded scan budget per audit search request, cursor pagination, lazy cold archive reads via `coldReader`, no whole-history unindexed scans)
  - `ai-docs/manuals/testing.md` (event-driven sync, no real-time sleeps, `-race` verification)
  - If `agents-plugin-wsflow/rsrc/` or `skills/` is touched: `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`, and `generate-package-assets.py --regen-manifest`
- **Concurrent work preservation:**
  - Preserve `4584cde5f7` (`cmpActive` busy-child tracking in `wsagent/runner_meta.go`) across the earlier holder-retirement window.
  - Preserve `e973b3c3aa` (`convKnown` descendant check in `wsagent/compaction.go` and `sessions-archive/` `coldReader` in `wsdashboard/session_archive_read.go`).
  - Coordinate rebase cleanly over Track A (`261213-bug-compaction-lossless-prose-detailed-prompts`) when rolling onto `develop`; do not reintroduce any prose truncation or brevity directive removed by Track A.
- **Golden & schema artifacts:** Update `mcp/tools_generated.go`, `mcp/testdata/tools_golden.json`, `mcp/testdata/return-shapes/baseline.json`, and `mcp/testdata/harness-wording/*.golden` as needed; verify `TestDocReturnShapePreservesExistingSurfaces` passes.

## Prior Decisions

- 082e15b2fa (2026-12-13, commit): "Preserve Stage-1 resume ownership and existing PendingCompaction schema (T0)." — bearing: constrains (reconciled by the D1 Stage 1 retirement bullet: resume ownership moves onto the request, schema unchanged)
- 0672047ad4 (2026-12-13, commit): "Retry wake/release after compact command acknowledgements... Allow processless rotated workers with cleared SessionID to continue. Deliver full held mail rather than consuming bounded evidence previews." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/mcp, wsagent, wscompact, werk, wsdashboard, wsauditstore; summary_mode deprecation touches wsconfig, wsi18n tables, dashboard settings catalog/onboarding assets |
| scope.surface | cross-module | ws/compact schema change; ws/transcript.* added |
| scope.new_public_symbol | yes | ws/transcript.search, ws/transcript.read, TranscriptHost |
| scope.new_type_contract | yes | TranscriptHost interface; prev_cut_id metadata key |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/doc_return_shape_test.go TestDocReturnShapePreservesExistingSurfaces; new tests also planned |
| complexity.reuse_points | confirmed | ConvHost conv_tools.go#L25, coldReader session_archive_read.go, wsconvidx.Search, auditSearchBudget audit_query.go#L52 |
| complexity.side_effect_risk | high | rewrites compaction rotation, holder retirement, summarizer ladder for all harnesses |
| risk.correctness | high | immediate retire before summarize with cmpActive/inbox hold invariants |
| risk.fit | moderate | Track A parallel branch rebase; Stage-1 retirement vs 082e15b2fa |
| risk.test | high | race-prone rotation paths; full wsagent race suites flaky per 0672047ad4 |
| risk.security_or_contract | high | new default-open history read tools; hidden T0 aliases for ws/compact |

## Phases

### Phase 1: Zero-arg `ws/compact` immediate-stop lever, unified audit-event flattener, and 5-pass fallback ladder

Implement D1, D2, and D3 across `internal/mcp/`, `internal/wsagent/`, `internal/wscompact/`, and `internal/werk/`:

1. **Zero-arg `ws/compact` schema + hidden T0 aliases (D1):**
   - Hide `summary`, `agenda_updates`, `target`, `resume`, and `format` from the advertised `ws/compact` schema in `internal/mcp/toolsot/01_core.d.ts`, regenerate `internal/mcp/tools_generated.go`, and align `server_inventory.go` and `code_mode_catalog.go`.
   - Preserve hidden T0 server acceptance in `internal/mcp/compaction.go`, `tool_arguments.go`, and `do_tool.go`: silently apply `agenda_updates` on self-compaction, silently accept `target`/`resume`/`format`, and silently ignore legacy `summary`/`lead_summary`/string `summary` (removing self-summary draft validation/retry caching).
   - Add `"agenda.clear"` to `workerWorkflowTools` in `internal/wsagent/builtin.go` (D1 `(2838)=a`), keeping it out of `ChildSafeWSTools` and mutable in permission inference.
   - Deprecate `compaction.summary_mode` per D1 `(2833)=c`: `self` reads as `pooled`; key/value stay readable (T0); deprecated/hidden with notice across settings catalog, UI, onboarding, `wsi18n` tables, `mcp/compaction.go` config entry, and any manifest listing the key (`config-settings-ui.md`). Keep native-mode routing keyed on `wsManagedCompaction()` (D1 `(2834)`).
   - Retire Lead Stage 1 self-summary nudge prompting in `internal/wsagent/compaction.go` so leads and workers execute the exact same unified path, carrying explicit resume ownership on the request and leaving the `PendingCompaction` schema unchanged (D1 Stage 1 retirement bullet).
2. **Immediate session termination on `ws/compact` across all harnesses (D1):**
   - In `wsagent/compaction.go` / `pooled_compaction.go`, capture compaction evidence (flush + audit window + ring snapshot) immediately upon `ws/compact` return and invoke `conv.retireCompactionProcess` in the compaction rotation path (not the shared harness-switch/account-slot ordering; D1 Retire-first rotation mechanics) before running the pooled summarizer, dispatching through the tool-boundary cut and rewriting abort/supersede so post-retirement aborts land on deterministic fallback + respawn, ensuring Claude, Codex, Agy, and Pi (both leads and workers, including workers without turn interrupt) stop immediately without waiting for natural turn end or keeping the old holder alive during summarization.
   - Keep `compactCommand`/`summaryPending`/`cmpActive` set and inbox held across the entire retire + summarize + respawn window until rotation finishes.
   - In Werk (`compaction_turn_cut.go` / `werk_loop.go`), ensure the boundary gate immediately stops the turn loop and invokes the unified 5-pass summarizer.
3. **Unified full audit-event flattener + `prev_cut_id` (D2):**
   - Build the unified flattener from `wsauditstore.CurrentWindow` (leading prior `KindCompaction` output + all post-cut audit events across `user`, `assistant_text`, `thinking`, `tool_call`, `tool_result`, `hook`, `system_reminder`, `system`, `compaction`, `subagent`) merged chronologically with post-cut ring-only events (`mail`, `wake`, `command`, `card`, `ui`, `whiteboard-effects`).
   - Remove legacy Pass 1 ad-hoc clips (`DialogBytes = 16 KiB`, tool-only 512-record / 4 MiB / 64 KiB / 8 KiB / 128-record clips, and 16 KiB clips on state/agenda/held-mail/task/prior-prose).
   - Record additive `prev_cut_id` in `KindCompaction` cut metadata linking consecutive cuts.
4. **5-pass fallback ladder + Werk deterministic fallback (D3):**
   - Add cached `compaction-summary:large` route resolution in `compactionSummaryCache` (`wsagent/pooled_compaction.go`) without `capSummaryRoute` lowering it.
   - Implement chronological delta-halving rendering (`1/1`, `1/2`, `1/4` of post-cut flattened delta while keeping prior compaction output and state/agenda/held-mail/task intact) with explicit omitted-range pointer metadata (first/last omitted event IDs, their timestamps, and omitted count per D3), using neutral wording that names no `ws/transcript.*` tool until Phase 2.
   - Rewrite `runSummaryLadder` (`wsagent/compaction_overflow.go`, `pooled_compaction.go`, `werk_compaction_summary.go`, `werk/compaction.go`) to execute Pass 1 (`<= medium`, 1/1) -> Pass 2 (`<= medium`, 1/2) -> Pass 3 (`<= medium`, 1/4) -> Pass 4 (`large`, 1/1) -> Pass 5 (`large`, 1/2) -> deterministic fallback, removing the old self-tuple fallback and adding deterministic fallback parity to Werk.
5. **Verification boundary:**
   - Unit and `-race` tests proving:
     - (a) Lever and settings:
       - (a1) advertised `ws/compact` schema exposes no payload args while hidden T0 aliases apply `agenda_updates`, forward `target`/`resume`, and silently ignore legacy `summary`;
       - (a2) an explicit or auto resume request still owns continuation across a natural turn end after Stage 1 retirement (successor to `TestWSNativeAutoCompactionCoalescedExplicitResumeSurvivesNaturalTurnEnd`);
       - (a3) a worker can call `agenda.clear` on its own session key while read-only profiles still do not receive `agenda.clear`;
       - (a4) a stored `compaction.summary_mode=self` still loads and runs the unified pooled ladder while the setting surfaces as deprecated in settings catalog/i18n/onboarding tests;
       - (a5) `native` lead/worker modes still dispatch harness-native `/compact`.
     - (b) Retire-first rotation, for external sessions including no-interrupt Codex/Agy/Pi worker stubs:
       - (b1) the old holder retires immediately before summarization while `cmpActive`/busy and held-inbox invariants hold;
       - (b2) the retired holder's exit never aborts the summary, and a post-retirement abort lands on deterministic fallback + respawn;
       - (b3) a daemon restart mid-summary completes from the `PendingCompaction` record;
       - (b4) harness-switch/account-slot rotation ordering is unchanged.
     - (c) unified flattener captures prior compaction output + all post-cut audit event kinds + ring-only mail/wake events without legacy 16 KiB/tool-only clipping and links `prev_cut_id`.
     - (d) 5-pass ladder executes exact tier and 1/1 -> 1/2 -> 1/4 -> large 1/1 -> large 1/2 progression with omitted-range pointers, never falls back to `xlarge` self-tuple, advances per the D3 failure-class rules (overflow, unavailable/start failure, rejected + one repair, per-pass timeout, ladder cancellation), measures halving by byte mass, fits all 5 passes inside the Werk ladder-wide budget and watchdog, and lands on deterministic fallback (on a non-cancelled context) for both External and Werk when all 5 passes fail.
     - (e) `go generate ./internal/mcp` and `TestDocReturnShapePreservesExistingSurfaces` pass with updated goldens.

### Phase 2: Self-scoped continuous cross-compaction `ws/transcript.search` & `ws/transcript.read` tools

Depends on Phase 1 (`prev_cut_id` linkage and Pass 2/3/5 omitted-range pointer format). Implement D4 across `internal/wsdashboard/`, `internal/mcp/`, `internal/wsagent/`, and restore guidance:

1. **`TranscriptHost` on `*wsdashboard.Daemon` (`internal/wsdashboard/`):**
   - Define `TranscriptHost` sibling interface mirroring `ConvHost` and implement it on `*wsdashboard.Daemon` reusing existing `d.audit` (`wsauditstore.Store`), `d.convIdx` (`wsconvidx`), and archive `coldReader` (`session_archive_read.go`).
   - Implement unified bounded search across `wsconvidx` (display ring FTS5) and `wsauditstore` (cursor-paged scan with 64 MiB per-request budget, matching `audit_read_routes.go` / `audit_query.go`), merging/deduplicating across compactions for a single `ReplyID`, resolving archived sessions via `coldReader`, and reporting `next_cursor`, `scan_capped`, and `history_evicted`.
   - Implement exact verbatim record/span reader (`Read`) for both `audit` (`wsauditstore`) and `ring` (`wslive`/`coldReader`) with `id`, `before`/`after` context window, `cursor`, `limit`, and `max_bytes` bounds.
2. **MCP tools `ws/transcript.search` and `ws/transcript.read` (`internal/mcp/`):**
   - Declare both tools in `internal/mcp/toolsot/`, regenerate `tools_generated.go`, wire them into `server_inventory.go` and Code Mode catalog (`code_mode_catalog.go`) as default-open to all hosted leads and workers/delegates (no `conv_history_access` gate).
   - Enforce strict self-or-owned-descendant access control from `s.conversation` (reusing `compactDescendant` / `convKnown`), explicitly refusing sibling/unrelated sessions, cross-project targets, and non-hosted sessions (`s.conv == nil`).
3. **Restore & omitted-range pointer guidance:**
   - Edit the Phase 1 neutral Pass 2/3/5 omitted-range notice wording in place (not a second, duplicate notice) and update compaction checkpoint / restore guidance to tell resumed leads and workers they can inspect pre-compaction or trimmed history via `ws/transcript.search` and `ws/transcript.read` (referencing exact omitted event IDs/timestamps when a delta trim occurred). Regenerate package manifest (`generate-package-assets.py --regen-manifest`) if `agents-plugin-wsflow/rsrc/` changes.
4. **Verification boundary:**
   - Unit and `-race` tests proving: (a) a worker and a lead can both search and read their own history across multiple compaction cuts (both `wsconvidx` ring entries and `wsauditstore` events, including archived session directories via `coldReader`) with `conv_history_access` disabled; (b) a lead can query an owned descendant via `target` (including a closed/archived descendant via the persisted parent chain) while sibling, unrelated, and non-hosted callers are refused, and returned bodies never contain the target's or caller's ws session key; (c) 64 MiB scan cap, `max_bytes`, cursor paging, and `history_evicted` / `scan_capped` flags behave deterministically with zero redundant handle leaks (`performance.md`); (d) Pass 2/3/5 omitted-range pointer IDs resolve directly in `ws/transcript.read`; (e) `go generate ./internal/mcp`, `TestDocReturnShapePreservesExistingSurfaces`, `wsrsrc`/`wsdoc` tests, and updated goldens pass.

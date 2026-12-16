---
title: "압축 폴드 모델 네이티브 창 전환, 중간 폴드 빈 응답({}) 차단 및 최종 윈도우 상태 한정"
related:
  261215-feat-compaction-balanced-sequential-folding: supersedes 200K fold-window clamp (4735)=a and fixes silent intermediate-fold skip
  261215-feat-compaction-summary-default-tier-small: related compaction summary default route
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 39ca7dc2f0426bfd
sage-review-completeness-reviewed: 39ca7dc2f0426bfd
completed: 2026-12-16
---

# Compaction Fold Native Context Window, Strict Empty/Aborted Guard, Final-Only State, and Fold Diagnostics

## Background

The incident figures, timing, event counts and SHA comparison below come from the lead's live investigation. The checkout contains the relevant source but no incident capture for independent replay.

Live forensic inspection of a manual compaction on `c5970c728bc1` (`0.55.10-dev`, session `eaterybotanicalsnifffreeness`, checkpoint `seg-0000000000000162.jsonl`, `pre_tokens=213,542`) and source audit of `9e35c3801776` (`261215-feat-compaction-balanced-sequential-folding`) exposed two release-blocking defects and two compounding design gaps before `v0.55.10` release cut:

1. **Unnecessary multi-fold splitting on large-context summarizer models:**
   - A 213.5K-token conversation using `agy/gemini-4-hydrogen` (1M-class native context window; ACP `usage_update.size=1,048,576`) split into 3 sequential folds of 81,087 / 85,140 / 84,593 input tokens (75.6s wall time; a sibling session split into 4 folds of 87K–122K).
   - Two independent hardcoded 200,000-token upper clamps (`agents-plugin-tool/internal/wscompact/fold_window.go:9-13,62-77` `maxFoldWindow = 200_000` and `agents-plugin-tool/internal/wscompact/fold.go:5-19`) force-capped any observed window `W` to `min(W, 200_000)` before applying the 70% factor, 12K output reserve, and 2.5 bytes/token estimator, capping delta bytes to at most 320,000 UTF-8 bytes (~81–85K actual tokens per fold).
2. **Silent intermediate-fold history skip (`{}` accepted as `OK`):**
   - Fold 2/3 (`ep_07e38557163caf02`, `85,140` input / `1,769` output tokens including reasoning tokens, covering 126 substantive audit events) returned exact `"{}"` (2 bytes).
   - `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md#L37-L43` explicitly instructs `"Returning {} keeps all prior carried prose unchanged."`; `agents-plugin-tool/internal/wscompact/summary_input.go#L34-L51` permits omitted keys and explicit empty-string clearing but does not contain that sentence.
   - `agents-plugin-tool/internal/wsagent/compaction_fold.go:234` sets `summaryConsumer = true`, causing `agents-plugin-tool/internal/wsagent/ephemeral_pool.go:682-712` to bypass validation and log `EphemeralStatusSucceeded` (`OK` in dashboard) before semantic validation runs.
   - `agents-plugin-tool/internal/wsagent/pooled_compaction.go:269-281` accepts `{}` whenever `prior != nil`, and `compaction_fold.go:297-311` advances `start = w.End` with identical `prior_summary` (verified bit-for-bit identical SHA256 before and after Fold 2/3), silently dropping that entire middle window's unique continuity details while suppressing fallback dialog (`compaction_evidence.go:340-348`).
   - Source audit also confirmed latent validation bugs on the same path: `internal/wsagent/ephemeral_pool_turn.go:172-181` ignores `ev.TurnReason == wslive.TurnAborted` (accepting partial output from cancelled turns), and `pooled_compaction.go:321-357,376-388` accepts blank clear-only replies (`{"current_work":""}`), salvages malformed JSON into `residual_details`, and accepts unexpected keys.
3. **Fresh latest-state leakage into intermediate folds:**
   - `internal/wsagent/compaction_fold.go:118,179` injects fresh `State` (serialized `agenda` + `todos` from `internal/mcp/compaction_summary_state.go:52-56`) into every intermediate fold, and worker `task` mixes stable initial prompt with latest instruction (`internal/wsagent/compaction.go:1555-1565`, `compaction_evidence.go:269-272`).
   - In the live incident, Fold 1/3 (`00:11Z` transcript end) received `09:40 KST` `handover_state` and pre-summarized later outcomes, causing Fold 2/3 (`00:11..00:32Z`) to see already-reflected outcomes and return `{}` while also repeating `State` bytes on every fold.
4. **Fold observability blind spot:**
   - `internal/wsagent/ephemeral_log.go:63-98`, `internal/wsdashboard/ephemeral_calls.go`, and compaction logs omit raw observed context window `W`, effective planning window, discovery source, fixed/delta byte budgets, pass/attempt indices, validation/rejection outcome, and `thoughtTokens` vs visible output token breakdown. Also, `internal/wsagent/compaction_window.go:71-76` probes with `"Reply with {} only."`, visually colliding with degenerate `{}` fold responses.

Note: `2fc6805be224` (AGY ACP mux) is unrelated (`internal/wsagent/agy_shard.go:44-47` explicitly excludes ephemeral calls).

## Decisions

- (4954) Technical clarification of (4951): Limit each serialized fold input at the pool boundary to 2 MiB (2,097,152 bytes), including system prompt, response schema, framed UTF-8 prompt and space for one repair suffix. The existing formula at 1,048,576 tokens gives 1,805,007 bytes before fixed costs (`internal/wscompact/fold.go:13-19`). This leaves the full native budget available there and bounds the string passed to `proc.Send` (`internal/wsagent/ephemeral_pool_turn.go:73-81`), even allowing up to sixfold expansion for one JSON string encoding in transport. This is a local memory guard, not a provider wire limit. Rejected: sizing buffers from telemetry alone, which permits unbounded allocation on corrupt input.

- **`(4951)=a` — `v0.55.10` release-gate unified fix:** Ship all compaction fold fixes (native summarizer context window, strict empty/aborted semantic validation with pool `ERR` recording, prompt/probe alignment, final-window-only fresh state, and fold diagnostics) in one release-blocking ticket before cutting `v0.55.10`.
  - Rejected: deferring native-window removal or all fixes to `v0.55.11` (the silent skip defect is newly exposed by `v0.55.10`'s sequential folding).
- **Owner explicit reversal of `(4735)=a`, confirmed via `(4951)=a` — Use summarizer model's native context window:**
  - Remove both 200,000-token upper clamps in `agents-plugin-tool/internal/wscompact/fold_window.go:9-13,62-101` and `agents-plugin-tool/internal/wscompact/fold.go:5-19`.
  - Preserve the validated native context window reported by harness telemetry (`ev.Live.Context.Window` / catalog discovery). Keep 200,000 (AGY/Claude) and 128,000 (Codex/Pi/Werk/unknown) strictly as fallback-only defaults when telemetry is absent or invalid.
  - Keep checked `int64` arithmetic, an explicit maximum supported serialized request size / memory ceiling, existing overflow halving at the same cursor (`compaction_fold.go:287-295`), and existing response memory caps (`internal/wscompact/summary.go#L37-L42`).
  - Do not modify lead session compaction trigger thresholds (`internal/wsconfig/compaction.go:33-45`).
  - Rejected: keeping the 200K upper clamp from `(4735)=a` on 1M-context models.
- **`(4951)=a` — Strict fold semantic validation, pool `ERR` status, `TurnAborted` rejection, and fail-closed exhaustion:**
  - Reject `ev.TurnReason == wslive.TurnAborted` in `internal/wsagent/ephemeral_pool_turn.go:172-181` before accepting final or partial text, preserving typed cancellation/failure reasons.
  - Add an internal per-request consumer validator invoked in `internal/wsagent/ephemeral_pool.go:682-712` BEFORE `finishTurn`, so semantically rejected attempts record `EphemeralStatusFailed` (`ERR` in dashboard), `rejected=true`, stable `error_code`, redacted reply, and usage instead of `OK`.
  - Enforce fold-specific strict validation before overlay in `internal/wsagent/pooled_compaction.go:269-399`, `internal/wsagent/compaction_fold.go:234-311`, and `internal/wsagent/werk_compaction_summary.go:83-103`: every substantive (non-empty) delta fold MUST return a valid JSON object with at least one recognized, nonblank, substantive prose update. Reject `{}` (regardless of `prior != nil`), empty/blank strings, null-only, clear-only (`{"current_work":""}`), wrong-type/unknown-only objects, malformed JSON salvage into `residual_details`, and unchanged merged-prose echoes. Preserve legitimate zero-delta and explicit caller-authored overlay semantics separately.
  - Reuse the existing 2-attempt repair budget with a targeted repair diagnostic; advance `start = w.End`, increment completed windows, and publish the next `prior_summary` ONLY after validation succeeds.
  - On retry exhaustion, discard the entire incomplete fold chain without publishing positive `summaryPass` or clearing omissions, and route to safe deterministic full-span fallback preserving recoverable source evidence (or hold rotation when destructive rotation cannot preserve coverage).
- **`(4951)=a` — Prompt & probe alignment:**
  - Update `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` and `agents-plugin-tool/internal/wscompact/summary_input.go` to remove `{}` no-op permission for substantive windows, prohibit empty/clear-only/echo replies on substantive deltas, remove stale `recovery` references absent from the actual snapshot, and explicitly distinguish intermediate chronological folding from final-window reconciliation. Keep field-level omission/clear available for individual fields when accompanied by substantive updates.
  - Change the cold window probe prompt in `agents-plugin-tool/internal/wsagent/compaction_window.go:71-76` from `"Reply with {} only."` to `"Reply with OK only."`.
- **`(4952)=a` — Final-window-only fresh `State` and worker latest instruction:**
  - Inject fresh `State` (`agenda` + `todos` from `internal/mcp/compaction_summary_state.go:52-56`) ONLY in the final fold window (`mode="final"`), alongside `<hint>` — omit `State` from intermediate folds (`mode="intermediate"`). Notes and whiteboard topics are not added as separate snapshots.
  - For worker sessions (`internal/wsagent/compaction.go:1555-1565`, `compaction_evidence.go:269-272`), separate stable initial task identity (kept across all folds) from latest instruction (final fold only).
  - Preserve single-window compaction (which is `mode="final"` by definition), preserve `held_mail` whole-window restoration semantics (`compaction_evidence.go:262-279`), and preserve Werk's shared fold engine + post-summary checkpoint refresh (`internal/wsagent/werk_compaction_summary.go:75-94`, `internal/werk/compaction.go:227-245`).
  - Generalize `internal/wsagent/compaction_fold.go:115-179` to measure independent intermediate and final snapshot projections and always budget final-only `State` (and worker latest instruction) via `SplitFinal` even when `Hint == ""`. Never truncate or silently omit final `State`; fail closed if fixed overhead leaves insufficient room.
  - Rejected: keeping fresh `State` injected into every intermediate fold.
- **`(4951)=a` — Fold & window diagnostic observability:**
  - Record and expose diagnostic fields in ephemeral pool entries (`internal/wsagent/ephemeral_log.go`, `internal/wsdashboard/ephemeral_calls.go`) and compaction logs: raw observed context window, effective planning window, discovery source (`observed`, `fallback`, `overflow`), fixed bytes, delta bytes, pass/attempt index, validation/rejection outcome, and `thoughtTokens` / visible output token breakdown where provider telemetry supplies it.
- **Compatibility Tier — `T0` (transparent):**
  - Ephemeral job pool (`internal/wsagent/ephemeral_log.go`, `internal/wsdashboard/ephemeral_calls.go`) is a RAM-only ring buffer; new diagnostic fields in `/api/ephemeral/calls` JSON responses are strictly additive optional fields ignored by older dashboard assets/clients (`agents-plugin-tool/frontend/src/lib/ephemeral-audit-logic.ts#L1-L60`, status labels at `#L109-L123`).
  - Compaction checkpoint on-disk format (`seg-*.jsonl` / `compaction_summary` JSON keys) and `ws/compact` MCP schema are unchanged.
  - `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` is runtime-read prompt prose with no schema incompatibility.

- (4956) On each substantive worker fold compare candidate and prior prose after applying the same authoritative worker overlay to both. Require at least one changed nonblank model field to survive before pool success, cursor advancement or final publication. Keep caller fields, explicit clears and reread paths authoritative. Rejected: pre-overlay validation alone, because `mergePooledWorkerSummary` can erase the only change (`pooled_compaction.go:442-448,607-609,819-825`).
- (4957) Verify exhaustion with a unique middle-window event outside bounded fallback inputs. Rejected: inferring recovery from zero pass and dialog alone, since the external fallback precedes full-span reading and Werk falls back to the journal transcript (`compaction.go:1602-1604`, `pooled_compaction.go:533-545`, `werk/compaction.go:218-224`).

- (4955)=a (Owner confirmed): For substantive model folds, (4951) supersedes ef609493c364 (coercing malformed or unknown content into residual prose) and 950df7d002e1 (accepting `{}` with prior prose). Neither demonstrates that a new delta survived. Preserve zero-delta behavior, caller-authored overlays, field omission and clearing alongside substantive updates, and long valid fields within the overall safety budget.
- Owner delivery order (2026-12-16, clarification of (4951)): Merge Phase 1 first to `origin/develop` for immediate daemon hot-reload. Follow immediately with Phase 2. Both phases gate v0.55.10. Phase 1 alone leaves silent skips possible and does not clear the release gate.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Read and follow all matching manuals from `AGENTS.md` `### Implementation Conventions` before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/` — all shipped prompt and error text must stay downstream-first)
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/` — verify T0 claims against exact readers/writers)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/` — zero new hot-path file I/O; ephemeral pool stays RAM-only; enforce bounded request/response memory caps)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/` — unified 1m/3m wait criteria, no raw sleeps/timeouts, OS/CI parity)
- Host-neutral verification: check local `exec.lock_profiles` via `ws/config.get` and run Go tests via `ws/exec.locked` (using a configured remote offload profile when present, otherwise local).
- Do not modify `internal/wsconfig/compaction.go` session compaction trigger settings or `internal/wsagent/agy_shard.go` mux paths.
- Do not rely on a minimum output byte/character threshold as the sole semantic validation gate (a short genuine update can be valid while a long unchanged echo of `prior_summary` still skips the delta).

## Prior Decisions

- 08a862462bf2 (2026-12-16, commit): "Preserve fold, restart probe, conversation callback ordering; compaction.go remains 81248 bytes below the 81920-byte cap." — bearing: constrains
- 261216-bug-sweep24-audit-agy-shard-compaction-and-rationale-fixes (2026-12-16, commit): "Implements 261216-bug-sweep24-audit-agy-shard-compaction-and-rationale-fixes (pure T0 transparent) repairing all 2 Critical and 8 Important findings from Sweep 24 (a05cc656-01-findings.md)." — bearing: constrains
- 261215-feat-compaction-balanced-sequential-folding (2026-12-15, commit): "The fixed prefix and final hint are authored input. Charge the actual framing plus one repair, halve the failed delta locally" — bearing: constrains
- ee9c21da4bc0 (2026-12-15, commit): "A hinted final split must not lower intermediate preview thresholds." — bearing: constrains
- 6c27f3cfecde (2026-12-13, commit): "Count presence of a normalized known string field as valid summary input, including intentional empty strings, and add direct nil-prior regression." — bearing: (4951) supersedes clear-only acceptance for substantive folds. Retain explicit overlay and zero-delta semantics.
- 261205-feat-compaction-summary-carryover-and-rolling-dialog (2026-12-05, commit): "Implements Phase 2 of 261205-feat-compaction-summary-carryover-and-rolling-dialog: incremental delta-merge summarization across pooled external, Werk, and the packaged compaction-summar" — bearing: constrains
- 9e1073d7dda7 (2026-12-04, commit): "Keep this T0 hotfix limited to internal evaluation and formatting; unknown windows disable only percentage terms." — bearing: constrains
- 759f5309da2e (2026-12-01, commit): "Keep self-summary as the default so existing compaction behavior and cost remain unchanged until the owner selects pooled mode." — bearing: constrains


## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phases 1 and 2 cover wscompact, wsagent, werk, wsdashboard, and the packaged compaction-summary prompt. |
| scope.surface | cross-module | FoldBudget and WindowCache cross wscompact/wsagent; EphemeralCallSummary crosses wsagent/dashboard and /api/ephemeral/calls. |
| scope.new_public_symbol | yes | Phase 2 adds exported diagnostic fields to EphemeralCallSummary/EphemeralCallUsage at agents-plugin-tool/internal/wsagent/ephemeral_log.go#L63-L104 and dashboard counterparts. |
| scope.new_type_contract | yes | Phase 2 adds a per-request consumer validator and optional diagnostic JSON fields to /api/ephemeral/calls. |
| scope.test_surface | existing | agents-plugin-tool/internal/wscompact/fold_test.go, fold_window_test.go; agents-plugin-tool/internal/wsagent/compaction_window_test.go and existing fold/pool tests. |
| complexity.reuse_points | confirmed | FoldBudget, WindowCache, SplitFinal, SummaryInput, runSummaryFold, finishTurn, decodePooledSummary and Werk shared fold caller exist. |
| complexity.side_effect_risk | high | Changes pool turn acceptance and compaction rotation coverage across external and Werk sessions. |
| risk.correctness | high | Incorrect cursor advance, final-state projection, or fallback publication can lose continuity evidence. |
| risk.fit | moderate | Explicitly reverses the prior native-window clamp while preserving caller overlays, routing and checkpoint shape. |
| risk.test | high | Requires multi-window retry/exhaustion, aborted-turn, state-budget, telemetry and cross-caller coverage. |
| risk.security_or_contract | high | Native windows increase request memory exposure; validation and redacted diagnostic fields change pool and JSON contracts. |

## Phases

### Phase 1: Native window planning and bounded fold input

Independently mergeable. Update the cache, planner and shared fold driver (`internal/wsagent/compaction_fold.go`) through the pool dispatch boundary. Leave response validation, prompt/probe text, state projection and diagnostics unchanged until Phase 2.

1. **Native Summarizer Context Window (`internal/wscompact/fold_window.go`, `internal/wscompact/fold.go`, `internal/wsagent/compaction_window.go`):**
   - Separate discovered native capacity from conservative fallback defaults (200K AGY/Claude, 128K Codex/Pi/Werk/unknown) and learned overflow ceilings; remove both 200,000-token hard clamps so validated native windows (e.g., 1,000,000 / 1,048,576) flow through budget planning.
   - Use checked `int64` arithmetic and reject invalid telemetry before allocation. Plan against the smaller of the native byte budget and (4954), charge fixed costs once, bound construction before allocating and check the actual size before dispatch. Replan oversized deltas at the same cursor and fail closed if fixed content cannot fit. Preserve overflow halving and response memory ceilings.

#### Verification

Update existing 200K-clamp test expectations (`internal/wscompact/fold_test.go`, `internal/wscompact/fold_window_test.go`, `internal/wsagent/compaction_window_test.go`) and add/extend regression tests covering:

1. Native 1M / 1,048,576 observation survives cache and budget calculation. A representative 250–300K session plans into a single window. Exercise huge/invalid telemetry and the 2 MiB boundary including repair space (exact fit, one byte over, fixed-only overflow), with no oversized allocation or dispatch.
2. Missing telemetry retains conservative 200K/128K defaults; overflow still halves at the same cursor without advancing.

Run `go test -race ./internal/wscompact/... ./internal/wsagent/...` under `agents-plugin-tool/` via `ws/exec.locked`. Record the independent result and hand off for the first merge and daemon reload. Keep the ticket open.

### Result (dd36f7498041) - 2026-12-16

Phase 1 only. Native discovery now retains the latest valid capacity independently of a learned overflow ceiling. The local fold input limit includes system prompt, schema, framed snapshot, seed, delta, hint and one repair. Escaped snapshot strings are sized in place before JSON serialization or discovery. Actual requests are checked before pool dispatch. Overflow retries halve the failed delta at the same cursor.

The driver fixture preserved the complete stream (270,036 estimated tokens) in one native window, three AGY fallback windows and two halves after provider overflow. The no-hint boundary regression first failed at dca2b80c3ff2 because the intermediate header was seven bytes longer. With dd36f7498041 the repaired final request fits at 2,097,152 bytes, and one extra byte forces a split. Oversized raw and JSON-expanded fixed inputs reach neither discovery nor dispatch.

T0 remains unchanged. The external checkpoint writer and reader still use compaction_summary (wsagent/compaction.go:1656, wsagent/compaction_carryover.go:50), and Werk preserves structured_summary (werk/compaction.go:133,237–248). The cache is in memory. No change to response ceilings, session triggers, prompts, validation, state projection or diagnostics. Phase 2 remains required before v0.55.10.

Independent `code-review-lite` and `code-review-performance:medium` reviews passed on `988f50ac5a..dd36f7498041`. Go 1.23.0 focused fold tests, the MCP summary anchor check, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` passed via local `ws/exec.locked`. `gofmt -l` and `git diff --check` were clean. `compaction.go` stayed at 81,248 bytes.

`go test -race ./internal/wscompact/... ./internal/wsagent/... -v` passed under the same lock and toolchain with 3,059 top-level passes and six skips. The two audit cases skipped under Python 3.9 passed separately under race with Python 3.15. Two opt-in live probes and two subprocess helpers remained skipped. All 33 warning lines were expected fixture output (26 post-rotation, five compaction floor, two capped carryover). No race or compiler warnings. Retain this ticket in ready/ for the Phase 1 merge and daemon reload before Phase 2.

### Phase 2: Strict fold acceptance, prompt and probe alignment, final-only state and diagnostics

Depends on Phase 1 landing. Preserve its memory and overflow bounds across both projections and repair attempts.

Change the cold probe prompt at `compaction_window.go:71-76` to `"Reply with OK only."`.

1. **Final-Window-Only Fresh State & Worker Latest Instruction (`internal/wsagent/compaction_fold.go`, `internal/wsagent/compaction.go`, `internal/wsagent/compaction_evidence.go`, `internal/wsagent/werk_compaction_summary.go`):**
   - Project two distinct snapshots inside `compaction_fold.go`: `intermediateSnapshot` (omitting `State` and worker latest instruction) and `finalSnapshot` (including `State` and worker latest instruction alongside `<hint>`).
   - Measure `intermediateSnapshot` fixed bytes for intermediate windows and ALWAYS measure `finalSnapshot` + `Hint` fixed bytes for candidate final windows (even when `Hint == ""`), invoking `SplitFinal` whenever final-only overhead requires another window.
   - Render with the exact projection measured; preserve single-window (`mode="final"`), `held_mail`, and Werk post-summary checkpoint refresh.

2. **Prompt & Framing Alignment (`agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md`, `internal/wscompact/summary_input.go`):**
   - Remove `{}` no-op permission for substantive windows; forbid empty, null-only, clear-only, and unchanged-prior-echo responses on substantive deltas while retaining per-field omission/clear alongside substantive updates and preserving separate zero-delta / caller-authored semantics.
   - Distinguish intermediate chronological merging from final-window reconciliation against fresh `<session-state>` (agenda/todos), latest worker instruction, and `<hint>`, and remove stale `recovery` references.

3. **Strict Consumer Validation, Pool `ERR` Recording, `TurnAborted` Rejection, and Fail-Closed Exhaustion (`internal/wsagent/ephemeral_pool_turn.go`, `internal/wsagent/ephemeral_pool.go`, `internal/wsagent/pooled_compaction.go`, `internal/wsagent/compaction_fold.go`, `internal/wsagent/werk_compaction_summary.go`, `internal/werk/compaction.go`):**
   - Reject `ev.TurnReason == wslive.TurnAborted` in `ephemeral_pool_turn.go:172-181`.
   - Execute a per-request consumer validator in `ephemeral_pool.go:682-712` BEFORE `finishTurn` so failed semantic validation marks the ephemeral entry `EphemeralStatusFailed` (`ERR`), `rejected=true`, with stable `error_code`.
   - Enforce fold-specific strict validation before overlay on substantive windows (non-empty valid JSON object, at least one recognized nonblank substantive prose change, rejecting `{}`, blank, null-only, clear-only, wrong-type/unknown-only, malformed JSON salvage, and unchanged merged-prose echoes).
   - Validate the effective worker result per (4956) before reporting pool success. Treat a fully masked update as a semantic rejection with the same repair and exhaustion rules.
   - Advance `start = w.End` and publish updated `prior_summary` ONLY on validated success; retry up to the existing 2-attempt repair budget with targeted diagnostic; on exhaustion discard the incomplete chain, never publish positive `summaryPass` or clear omissions, and fall back safely (preserving recoverable source evidence or holding destructive rotation if coverage cannot be preserved).

4. **Fold & Window Observability (`internal/wsagent/ephemeral_log.go`, `internal/wsdashboard/ephemeral_calls.go`, `internal/wsagent/compaction_fold.go`, `internal/wsagent/acp_mapper.go` / usage capture as needed):**
   - Persist and expose additive diagnostic fields on RAM ephemeral pool records and compaction summary logs: raw observed window, effective window, discovery source, fixed/delta byte allowances, pass/attempt, validation/rejection outcome, and `thoughtTokens` vs visible output tokens when reported.

#### Verification & Required Regression Tests

Update external and Werk acceptance fixtures for (4955), including `pooled_compaction_test.go:718-731,883-956` and `werk_compaction_summary_test.go:145-146,376-390`. Check long valid prose, permitted mixed updates and the new probe text. Repeat Phase 1 coverage and add the following cases.

1. Multi-fold validation repair: valid Fold 1 -> `{}` Fold 2 -> valid Fold 2 repair -> Fold 3; assert identical Fold 2 projection and delta on retry apart from the repair suffix, `ERR` recorded on the rejected attempt in ephemeral pool, and repaired content incorporated into Fold 3.
2. Multi-fold retry exhaustion: valid Fold 1 -> `{}` twice on Fold 2; assert no Fold 3, no cursor advance, no positive `summaryPass`/cleared omissions, and safe fallback / held destructive rotation.
   - For external rotations (including retire-first) and Werk, put a unique middle-window event outside the bounded fallback inputs per (4957). Recover it from retained evidence after checkpoint publication or prove the original source remains recoverable when rotation is held.
   - Extend `TestPooledWorkerExplicitSummaryKeepsPostCutHistory` with a reply changing only caller-supplied `current_work`. Assert rejection before success, successful repair changing an unmasked field, and exhaustion on a second masked reply without publishing progress. Verify explicit fields and paths remain authoritative.
3. Strict rejection matrix on substantive windows: empty string, `{}` with and without prior, null-only, blank/clear-only (`{"current_work":""}`), wrong-type/unknown-only objects, malformed JSON, and unchanged prior-summary echoes all fail semantic validation; legitimate zero-delta and explicit caller-authored overlays remain intact.
4. Cancelled ACP turn (`TurnAborted`) with partial text fails; thought-only completion with empty visible text fails.
5. Final-window-only `State` (external and Werk): intermediate folds omit `State` and worker latest instruction; final fold includes them; `SplitFinal` triggers on large `State` even when `Hint == ""`; nil-prior first fold, single-window (`mode="final"`), `held_mail`, and identical retry projections all pass.
6. Observability fields (raw/effective window, source, fixed/delta bytes, pass/attempt, rejection status, thought-token breakdown) populate on RAM ephemeral pool records and logs without breaking existing `/api/ephemeral/calls` JSON consumers (T0).

Run verification via `ws/exec.locked`:
- From the repository root regenerate the prompt manifest and embedded assets with `python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`, then run `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `python3 -m unittest discover agents-plugin-wsflow/tests` per the linked folding ticket and `wsflow-mirroring.md`.
- `go test -race ./internal/wscompact/... ./internal/wsagent/... ./internal/wsdashboard/... ./internal/mcp/... ./internal/werk/...` (under `agents-plugin-tool/`)
- Existing resource parity checks: `go test ./internal/mcp -run 'TestCompactionSummary(StageLoadsSchemaAndRouting|AndManualPromptsDetailedContinuity)$'` (under `agents-plugin-tool/`; source/package checks at `agents-plugin-tool/internal/mcp/compaction_summary_test.go#L17-L102` and `#L121-L137`).

### Result (37abb1984fb7) - 2026-12-16

The cold probe requests OK. Intermediate folds now carry stable task identity. Only the final projection includes fresh state, the latest worker instruction and the hint. Planning accounts for final state even with an empty hint and reserves space for repair inside the Phase 1 limit.

The pool validates substantive folds before marking a turn successful. Aborted turns fail. Empty, malformed, clear-only, echoed and fully masked updates cannot advance the cursor. A repair uses the same window. On exhaustion after rejection the external and Werk paths discard partial prose and link the captured span through existing omission metadata. Zero-delta handling and authoritative worker fields are preserved.

T0. Optional RAM and HTTP fields expose window planning, attempts, validation and reported token breakdowns (wsagent/ephemeral_log.go:71–72,113 and wsdashboard/ephemeral_calls.go:50–51,92). Existing clients ignore additions. The checkpoint and MCP schemas are unchanged. Werk uses an in-memory flag to distinguish discarded-fold evidence from speculative failed-hook data (werk/compaction.go:57–59,222–224).

Go 1.23.0 focused checks passed for the driver and framing (45 wsagent and 18 wscompact tests), real pool repair and exhaustion, masked worker repair, external and Werk callers, retained evidence, retire-first, dashboard HTTP and adapter, MCP prompt parity, TestTestwaitRatchet and TestWindowsTestStaticGuards. No focused Go skips or compiler warnings. Manifest regeneration and package checks passed. Python discovery ran 256 tests with 5 skips. Formatting and whitespace checks passed. compaction.go remained 81,248 bytes.

Under the owner fast-track, verification used focused tests and one clean independent code-review-lite pass on 054aa4e37b..37abb1984fb7. The broad MCP and dashboard race runs were stopped and the remaining race packages and separate performance review were skipped. The tests cover middle-window exhaustion in the real pool and checkpoint recovery separately. They do not establish end-to-end recovery of a unique middle event after each rotation under (4957) or repeated masked rejection through worker checkpoint publication.

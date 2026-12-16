---
title: "압축 폴드 모델 네이티브 창 전환, 중간 폴드 빈 응답({}) 차단 및 최종 윈도우 상태 한정"
related:
  261215-feat-compaction-balanced-sequential-folding: supersedes 200K fold-window clamp (4735)=a and fixes silent intermediate-fold skip
  261215-feat-compaction-summary-default-tier-small: related compaction summary default route
---

# Compaction Fold Native Context Window, Strict Empty/Aborted Guard, Final-Only State, and Fold Diagnostics

## Background

Live forensic inspection of a manual compaction on `c5970c728bc1` (`0.55.10-dev`, session `eaterybotanicalsnifffreeness`, checkpoint `seg-0000000000000162.jsonl`, `pre_tokens=213,542`) and source audit of `9e35c3801776` (`261215-feat-compaction-balanced-sequential-folding`) exposed two release-blocking defects and two compounding design gaps before `v0.55.10` release cut:

1. **Unnecessary multi-fold splitting on large-context summarizer models:**
   - A 213.5K-token conversation using `agy/gemini-4-hydrogen` (1M-class native context window; ACP `usage_update.size=1,048,576`) split into 3 sequential folds of 81,087 / 85,140 / 84,593 input tokens (75.6s wall time; a sibling session split into 4 folds of 87K–122K).
   - Two independent hardcoded 200,000-token upper clamps (`agents-plugin-tool/internal/wscompact/fold_window.go:9-13,62-77` `maxFoldWindow = 200_000` and `agents-plugin-tool/internal/wscompact/fold.go:5-19`) force-capped any observed window `W` to `min(W, 200_000)` before applying the 70% factor, 12K output reserve, and 2.5 bytes/token estimator, capping delta bytes to at most 320,000 UTF-8 bytes (~81–85K actual tokens per fold).
2. **Silent intermediate-fold history skip (`{}` accepted as `OK`):**
   - Fold 2/3 (`ep_07e38557163caf02`, `85,140` input / `1,769` output tokens including reasoning tokens, covering 126 substantive audit events) returned exact `"{}"` (2 bytes).
   - `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md:37-43` and `agents-plugin-tool/internal/wscompact/summary_input.go:34-51` explicitly instruct `"Returning {} keeps all prior carried prose unchanged."`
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

- **`(4951)=a` — `v0.55.10` release-gate unified fix:** Ship all compaction fold fixes (native summarizer context window, strict empty/aborted semantic validation with pool `ERR` recording, prompt/probe alignment, final-window-only fresh state, and fold diagnostics) in one release-blocking ticket before cutting `v0.55.10`.
  - Rejected: deferring native-window removal or all fixes to `v0.55.11` (the silent skip defect is newly exposed by `v0.55.10`'s sequential folding).
- **Owner explicit reversal of `(4735)=a`, confirmed via `(4951)=a` — Use summarizer model's native context window:**
  - Remove both 200,000-token upper clamps in `agents-plugin-tool/internal/wscompact/fold_window.go:9-13,62-101` and `agents-plugin-tool/internal/wscompact/fold.go:5-19`.
  - Preserve the validated native context window reported by harness telemetry (`ev.Live.Context.Window` / catalog discovery). Keep 200,000 (AGY/Claude) and 128,000 (Codex/Pi/Werk/unknown) strictly as fallback-only defaults when telemetry is absent or invalid.
  - Keep checked `int64` arithmetic, an explicit maximum supported serialized request size / memory ceiling, existing overflow halving at the same cursor (`compaction_fold.go:287-295`), and existing response memory caps (`internal/wscompact/summary.go:37-40`).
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
  - Ephemeral job pool (`internal/wsagent/ephemeral_log.go`, `internal/wsdashboard/ephemeral_calls.go`) is a RAM-only ring buffer; new diagnostic fields in `/api/ephemeral/calls` JSON responses are strictly additive optional fields ignored by older dashboard assets/clients (`ephemeral-audit-logic.ts`).
  - Compaction checkpoint on-disk format (`seg-*.jsonl` / `compaction_summary` JSON keys) and `ws/compact` MCP schema are unchanged.
  - `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md` is runtime-read prompt prose with no schema incompatibility.

## Constraints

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

## Phases

### Phase 1: Native fold window, strict empty/aborted guard, final-only state, and fold diagnostics

#### Scope & Deliverables

1. **Native Summarizer Context Window (`internal/wscompact/fold_window.go`, `internal/wscompact/fold.go`, `internal/wsagent/compaction_window.go`):**
   - Separate discovered native capacity from conservative fallback defaults (200K AGY/Claude, 128K Codex/Pi/Werk/unknown) and learned overflow ceilings; remove both 200,000-token hard clamps so validated native windows (e.g., 1,000,000 / 1,048,576) flow through budget planning.
   - Use checked `int64` arithmetic, reject invalid/impossible telemetry before allocation, enforce an explicit serialized request byte ceiling grounded in transport/memory bounds, and preserve overflow halving and response memory ceilings.
   - Change the cold probe prompt at `compaction_window.go:71-76` to `"Reply with OK only."`.

2. **Final-Window-Only Fresh State & Worker Latest Instruction (`internal/wsagent/compaction_fold.go`, `internal/wsagent/compaction.go`, `internal/wsagent/compaction_evidence.go`, `internal/wsagent/werk_compaction_summary.go`):**
   - Project two distinct snapshots inside `compaction_fold.go`: `intermediateSnapshot` (omitting `State` and worker latest instruction) and `finalSnapshot` (including `State` and worker latest instruction alongside `<hint>`).
   - Measure `intermediateSnapshot` fixed bytes for intermediate windows and ALWAYS measure `finalSnapshot` + `Hint` fixed bytes for candidate final windows (even when `Hint == ""`), invoking `SplitFinal` whenever final-only overhead requires another window.
   - Render with the exact projection measured; preserve single-window (`mode="final"`), `held_mail`, and Werk post-summary checkpoint refresh.

3. **Prompt & Framing Alignment (`agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md`, `internal/wscompact/summary_input.go`):**
   - Remove `{}` no-op permission for substantive windows; forbid empty, null-only, clear-only, and unchanged-prior-echo responses on substantive deltas while retaining per-field omission/clear alongside substantive updates and preserving separate zero-delta / caller-authored semantics.
   - Distinguish intermediate chronological merging from final-window reconciliation against fresh `<session-state>` (agenda/todos), latest worker instruction, and `<hint>`, and remove stale `recovery` references.

4. **Strict Consumer Validation, Pool `ERR` Recording, `TurnAborted` Rejection, and Fail-Closed Exhaustion (`internal/wsagent/ephemeral_pool_turn.go`, `internal/wsagent/ephemeral_pool.go`, `internal/wsagent/pooled_compaction.go`, `internal/wsagent/compaction_fold.go`, `internal/wsagent/werk_compaction_summary.go`, `internal/werk/compaction.go`):**
   - Reject `ev.TurnReason == wslive.TurnAborted` in `ephemeral_pool_turn.go:172-181`.
   - Execute a per-request consumer validator in `ephemeral_pool.go:682-712` BEFORE `finishTurn` so failed semantic validation marks the ephemeral entry `EphemeralStatusFailed` (`ERR`), `rejected=true`, with stable `error_code`.
   - Enforce fold-specific strict validation before overlay on substantive windows (non-empty valid JSON object, at least one recognized nonblank substantive prose change, rejecting `{}`, blank, null-only, clear-only, wrong-type/unknown-only, malformed JSON salvage, and unchanged merged-prose echoes).
   - Advance `start = w.End` and publish updated `prior_summary` ONLY on validated success; retry up to the existing 2-attempt repair budget with targeted diagnostic; on exhaustion discard the incomplete chain, never publish positive `summaryPass` or clear omissions, and fall back safely (preserving recoverable source evidence or holding destructive rotation if coverage cannot be preserved).

5. **Fold & Window Observability (`internal/wsagent/ephemeral_log.go`, `internal/wsdashboard/ephemeral_calls.go`, `internal/wsagent/compaction_fold.go`, `internal/wsagent/acp_mapper.go` / usage capture as needed):**
   - Persist and expose additive diagnostic fields on RAM ephemeral pool records and compaction summary logs: raw observed window, effective window, discovery source, fixed/delta byte allowances, pass/attempt, validation/rejection outcome, and `thoughtTokens` vs visible output tokens when reported.

#### Verification & Required Regression Tests

Update existing 200K-clamp test expectations (`internal/wscompact/fold_test.go`, `internal/wscompact/fold_window_test.go`, `internal/wsagent/compaction_window_test.go`) and add/extend regression tests covering:

1. Native 1M / 1,048,576 observation survives cache and budget calculation; a representative 250–300K session plans into a single window, while checked arithmetic and serialized request cap hold for huge/invalid telemetry.
2. Missing telemetry retains conservative 200K/128K defaults; overflow still halves at the same cursor without advancing.
3. Multi-fold validation repair: valid Fold 1 -> `{}` Fold 2 -> valid Fold 2 repair -> Fold 3; assert identical Fold 2 input on retry, `ERR` recorded on the rejected attempt in ephemeral pool, and repaired content incorporated into Fold 3.
4. Multi-fold retry exhaustion: valid Fold 1 -> `{}` twice on Fold 2; assert no Fold 3, no cursor advance, no positive `summaryPass`/cleared omissions, and safe fallback / held destructive rotation.
5. Strict rejection matrix on substantive windows: empty string, `{}` with and without prior, null-only, blank/clear-only (`{"current_work":""}`), wrong-type/unknown-only objects, malformed JSON, and unchanged prior-summary echoes all fail semantic validation; legitimate zero-delta and explicit caller-authored overlays remain intact.
6. Cancelled ACP turn (`TurnAborted`) with partial text fails; thought-only completion with empty visible text fails.
7. Final-window-only `State` (external and Werk): intermediate folds omit `State` and worker latest instruction; final fold includes them; `SplitFinal` triggers on large `State` even when `Hint == ""`; nil-prior first fold, single-window (`mode="final"`), `held_mail`, and identical retry projections all pass.
8. Observability fields (raw/effective window, source, fixed/delta bytes, pass/attempt, rejection status, thought-token breakdown) populate on RAM ephemeral pool records and logs without breaking existing `/api/ephemeral/calls` JSON consumers (T0).

Run verification via `ws/exec.locked`:
- `go test -race ./internal/wscompact/... ./internal/wsagent/... ./internal/wsdashboard/... ./internal/mcp/... ./internal/werk/...` (under `agents-plugin-tool/`)
- Existing wsflow resource/mirroring validation tests covering `agents-plugin-wsflow/rsrc/compaction-summary/compaction-summary.md`.

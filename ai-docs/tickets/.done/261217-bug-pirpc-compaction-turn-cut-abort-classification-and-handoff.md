---
title: pi-rpc 컴팩션 턴 컷의 실패(Request aborted) 오분류 및 예약 컴팩션 이어받기 누락 수정
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 3549059b453ff18e
sage-review-completeness-reviewed: 3549059b453ff18e
completed: 2026-12-17
---

# Fix PiRPC Compaction Turn-Cut Abort Misclassification and Queued Compaction Handoff Loss

## Background

When wsagent intentionally cuts a PiRPC turn at a completed tool batch for ws-managed compaction, the cut is misclassified as a failed turn and the self-queued `ws/compact` handoff is lost. The user-visible result is a parent/dashboard `turn failed: Request aborted` report and a worker that never rotates into a fresh Pi session, so the next wake can abort repeatedly.

Source evidence (verified in this worktree at `8030ffbceb3d35b30e08f1e7ddfcf53a868b8889`):

- **Owned cut gate rejects Pi's abort diagnostics:**
  - `agents-plugin-tool/internal/wsagent/compaction_turn_cut.go:124-159` (`cutAtToolBoundary`) issues the owned cut at a completed tool batch and logs `compaction turn cut issued at completed tool batch` (line 157; the no-interrupt stop path at lines 140-148 logs `compaction turn stop issued at completed tool batch`).
  - `compaction_turn_cut.go:161-175` (`consumeCompactCut`) accepts the cut only when `c.summaryReason == wslive.TurnAborted` and `compactCutCancellation(turnErr)` is true.
  - `compaction_turn_cut.go:220-228` (`compactCutCancellation`) whitelists only `aborted`, `interrupted`, `canceled`/`cancelled`, `context canceled`, `request canceled`/`cancelled`, `operation canceled`/`cancelled`, and `operation aborted`. It omits Pi's `Request aborted` and `This operation was aborted` (the latter appears in `agents-plugin-tool/internal/wsagent/testdata/pi-abort-resume.jsonl:12`).
- **PiRPC mapper turns daemon-issued aborts into `TurnError` instead of `TurnAborted`:**
  - `agents-plugin-tool/internal/wsagent/pirpc_mapper.go:490-520` (`handleMessageEnd`) records `msg.ErrorMessage` as `m.turnErr` (lines 516-518). The fixture records assistant `message_end` with `stopReason: "error"` and `errorMessage: "This operation was aborted"` after a daemon `abort` RPC (fixture lines 12-16, including the `abort` response line at line 16). `Request aborted` is the Owner-reported production diagnostic; it is not present in this fixture and must be added as a synthetic regression variant.
  - `pirpc_mapper.go:630-653` (`handleAgentSettled`) only sets `TurnReason = wslive.TurnAborted` when `ev.Aborted` is true (lines 645-647). Pi emits `{"type":"agent_settled"}` without `"aborted":true` in the fixture (line 15), so `TurnReason` stays empty while `TurnError` stays set.
  - Consequently `consumeCompactCut` returns false, and `agents-plugin-tool/internal/wsagent/runner_events.go:794-802` (`classifyTurnEnd`) prioritizes non-empty `turnErr` and returns `TurnFailed` with the raw abort text; the parent/dashboard receives `turn failed: Request aborted`.
  - Other harnesses already treat their intentional abort as interruption rather than failure: Claude clears the error for `aborted_*` terminal states (`claude_events.go:338-372`), Codex maps `interrupted` to `TurnAborted` and only `failed` to `TurnError` (`codex_mapper.go:716-727`), ACP maps `cancelled` to `TurnAborted` (`acp_mapper_turn.go:115-131`), and the Werk daemon-owned loop gates its own tool boundary (`compaction_turn_cut.go:55-75`).
- **Queued compaction handoff is discarded on the rejected cut:**
  - `runner_events.go:728-792` calls `consumeCompactCut`; when it returns false, `compactCutResume` is never set (it is only set inside the accepted branch at `compaction_turn_cut.go:170-173`).
  - `runner_reattach.go:438-444` (`dropTaskContinuation`) clears `compactPending`, `compactResume`, and persisted pending compaction resume; `runner_events.go:786-790` invokes it for terminal aborts/failed recovered continuations.
  - `runner_events_process.go:662-688` (`cancelTurn`) clears `compactPending`, `compactResume`, `compactCutResume`, `compactHard*`, and `clearPendingCompactionResume()` when a compact intent exists.
  - Stage 2 hard-cap cuts survive only because the hard-interrupt path sets `compactHardForce` / `compactHardInterrupt` (`runner_events.go:751-777`, consumed by `compaction.go:1299` and `compaction_hardcap.go:65-67`). The self-queued `ws/compact` cut has no equivalent preserved continuation when `consumeCompactCut` rejects it, so no pass1/pass2 rotation into a fresh Pi session occurs. Genuine terminal failures must still fail the turn and drop the continuation; that requirement must not regress.
- **Audit capture reports daemon-issued aborts as errors:**
  - `agents-plugin-tool/internal/wsagent/audit_pirpc.go:310-319` unconditionally emits `KindSystem` with `subkind="error"` for any assistant `message_end` carrying `ErrorMessage != ""` or `StopReason == "error"`, including daemon-issued aborts with no knowledge of who issued the abort. This pollutes error audit queries and UI badges (`wsdashboard/assets/dashboard-audit-window.js:402` flags `subkind === "error"`).

Background context only: sibling ticket `261217-bug-pirpc-uncatalogued-kimi-fallback-and-dual-compaction` covers adjacent PiRPC compaction behavior and is not merged here; it is intentionally omitted from frontmatter `related:` because it is not yet present on the integration branch.

## Decisions

Owner confirmed (5600) and (5601) as technical decisions and (5602)=b and (5603)=b as policy decisions on 2026-12-17 11:55 KST (recorded in commit `b499610966`).

- (5600) Normalize PiRPC daemon-issued abort classification/attribution in `pirpc_mapper.go` AND share the same normalized predicate in `consumeCompactCut`; non-daemon provider errors stay `TurnError`. Rejected: mapper-only normalization (`pirpc_mapper.go` only, leaving `compactCutCancellation` as a narrow acknowledgement list); cut-consumer-only normalization (`compactCutCancellation` only, leaving mapper output unchanged so the turn still classifies as `TurnFailed` outside an owned cut).
- (5601) Require daemon-issued abort attribution when observed; use narrow exact trimmed case-insensitive string matching (`Request aborted`, `This operation was aborted`) only as fallback for reattached/replayed turns without local abort observation. Rejected: exact-string-only matching without attribution; wildcard/prefix/contains matching (e.g. `*aborted`, `*cancel*` with a deny list).
- (5602) Relabel daemon-issued Pi abort audit rows in `audit_pirpc.go` to `system`/`interrupted` with `meta.daemon_owned=true` and `meta.abort_attribution` (`observed` or `replay_exact_fallback`) while preserving the raw text in `out` and its timestamp; genuine provider error rows keep `system`/`error`. Rejected: keeping raw `system`/`error` rows unchanged; suppressing the row entirely.
- (5603) Fix classification AND additionally preserve `compactPending`/`resume` across a self-queued cut/reattach race until turn settlement/reattach confirms whether the abort is daemon-owned, then rotate; genuine terminal failures still drop continuation and report `TurnFailed`. Rejected: classification-only without race retention; unconditional `compactHardForce`-style continuation.
- (5616) Use `system`/`interrupted` with `meta.daemon_owned=true` and `meta.abort_attribution` equal to `observed` or `replay_exact_fallback`. Preserve existing `stop_reason`, request metadata, raw `out`, and timestamp. Technical: `interrupted` over `abort` matches the normalized interrupted outcome; explicit ownership and attribution fields over an opaque marker make fallback evidence inspectable without changing the envelope schema. This implements (5602), not a change to its policy. Rejected: ambiguous audit examples or a second error-shaped row.
- (5617) Apply the shared abort normalization to wrapped-ring recovery (`pirpcProcess.recoveryReply` and `conv.probeWorkerRecovery`) using the restored request identity and turn evidence before `endTurn`. Technical: normalize the recovery boundary over mapper-only handling because saved diagnostics bypass the mapper. Rejected: treating every recovered abort-looking error as owned; unrelated recovered diagnostics stay failures.
- (5618) Explicit cancellation revokes pending handoff and issued-cut ownership before acknowledgement; retain only an uncancelled matching request across settlement/reattach. Restored intent never grants fresh interrupt authority. Announced: `TestQueuedCutAcrossHolderRestart` (`turn_aborted_test.go:316-339`) and Prior Decisions require one interrupted settlement with no continuation after cancellation. Rejected: retaining a cancelled request merely because a cut remains outstanding.
- (5619) Record turn-scoped abort dispatch evidence at `pirpcProcess.Interrupt` and snapshot attribution with each queued audit input; share the diagnostic predicate and preserve genuine error precedence. Technical: per-line evidence over a mutable flag read by the audit goroutine prevents attribution crossing turns and handles settlement before the abort response. Rejected: using the RPC response or later mapper processing as the sole attribution source.
- (5620) Normalize the native abort to `TurnAborted` (standalone classification `TurnInterrupted`), while an accepted compaction cut keeps the logical task open with no interim parent settlement; publish one final logical settlement after continuation. Announced: `runner_events.go:768-791` and `compaction_turn_cut_test.go:233-246` preserve the existing cut settlement boundary. Rejected: reporting an interrupted logical task before the resumed task finishes.
- Compatibility: T0; retain the schema-v1 envelope and append-only storage, as evidenced in Constraints.

## Constraints

- **Compatibility tier: T0 (transparent, patch-safe).** The changes affect wsagent PiRPC mapper/cut classification, runner handoff state, and PiRPC audit adapter row emission. No MCP tool or argument, `/mcp` hello, shared store shape, tracker event type, or config/rsrc manifest field changes.
  - Audit JSONL analysis per `ai-docs/manuals/release-compatibility.md` (T0 requires old binary ignores additions and writes preserve them): audit rows are append-only JSONL `lineEvent` entries carrying the fixed schema-v1 `wsaudit.Envelope` struct (`agents-plugin-tool/internal/wsaudit/envelope.go:201-221`; `Kind`/`Subkind` are strings, `Meta map[string]any`). Readers decode via `wsauditstore/read_lines.go` (`decodeRecord` into `wsaudit.Envelope` at lines 105-114; `readMetadata.Event` projects `e.kind`/`e.subkind` as `wsaudit.Kind`/string at lines 36-48, copied by `metadataEntry` at `wsauditstore/read_selection.go:128-145`) and the dashboard renders `kind:subkind` generically (`wsdashboard/assets/dashboard-audit-window.js:402,415,489-492`). Older binaries ignore unknown meta fields, tolerate new subkind strings, and the append-only store never rewrites previously written rows. Emitting an adjusted/relabeled row (per 5602) is therefore T0 for stored-data compatibility; old UI error-badge behavior changes only for new rows and does not corrupt data. Grade stays T0 (display of a new subkind is generic string display).
  - The handoff/classification change is in-memory runner state and emitted turn events; persisted pending-compaction record shape is unchanged.
- Confirmed decisions (5600)–(5603) and audit representation (5616) in Decisions govern all phases.
- **Manuals required by `AGENTS.md` Implementation Conventions for `agents-plugin-tool/internal/`:**
  - `ai-docs/manuals/testing.md` (all new/modified Go tests use unified wait criteria: `wstestutil.Wait`/`WaitSignal`/`WaitContext`/`WaitDeadline`; no new raw sleeps/timers/positive-budget `WaitFor`; `TestTestwaitRatchet` must pass; OS/CI parity guards).
  - `ai-docs/manuals/release-compatibility.md` (T0 rationale above; scenario sheet stays satisfied).
  - `ai-docs/manuals/performance.md` (no hot-path file I/O or store-shape regression; mapper/runner changes stay in-memory; audit adapter appends the same one event per line without extra file operations).
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/` path coverage; do not change shipped prompt/instruction strings or emitted tool text beyond what the behavior fix requires; any log wording remains operator log output).
- Preserve genuine provider failures: auth/quota/disconnect/provider error turns must still classify as `TurnFailed`, report to the parent/dashboard, and drop the compaction continuation where terminal. Do not broaden `compactCutCancellation` or mapper abort detection so that real failures become `TurnInterrupted`.
- Preserve explicit cancellation precedence (5618), request identity on recovery (5617), and one final logical settlement (5620). Audit attribution is a per-line snapshot of turn-scoped dispatch evidence (5619); retain existing redaction/replay deduplication and relabel newly emitted rows only. Preserve the independent retry/terminal-failure ownership of `261216-feat-pirpc-output-degeneration-circuit-breaker`; it is an adjacent-surface constraint, not a landing prerequisite.
- Keep Stage 2 hard-cap rotation behavior (`compactHardInterrupt`/`compactHardForce`/`compactHardAbort`) intact, including cap-abort fencing.
- Do not change `ws/compact` public tool behavior, its queueing semantics, or persisted durable record schemas; do not edit or rely on the unmerged sibling ticket stem in frontmatter.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261215-fix-turn-aborted-interrupted-and-replay-boundary (2026-12-17, commit): "Match a late acknowledgement only to the restored queued request. A daemon restart recovers intent but cannot grant the old interrupt authority." — bearing: constrains
- 04b8bc17 (2026-12-17, commit): "A failed queued task loses its resume on either side of replay completion. Independent account-slot rotations remain intact." — bearing: constrains
- 261130-feat-ws-compact-turn-cut-barrier (2026-12-01, Result): "Expected aborts preserve the native turn reason and the request's resume setting. External rotation, native compaction and durable continuation preserve one logical settlement." — bearing: supports
- 0672047ad49a (2026-12-13, commit): "Only recognized cancellation diagnostics acknowledge a cut owned by the pending request; genuine failures remain failures. Native reconciliation retains continuation for empty successful results." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/pirpc_mapper.go, pirpc_process.go, compaction_turn_cut.go, runner_events.go, runner_reattach.go, runner_events_process.go, audit_pirpc.go, audit_capture.go, stream.go, and wsagent tests |
| scope.surface | internal | wsagent PiRPC mapper/cut classification and PiRPC audit adapter internals; no exported symbol or wire contract |
| scope.new_public_symbol | no | shared abort predicate remains internal to wsagent; no exported symbol planned |
| scope.new_type_contract | no | no new Go type or public signature; wsaudit.Envelope schema v1 unchanged |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/compaction_turn_cut_test.go, pirpc_test.go, audit_pirpc_test.go, audit_pirpc_capture_test.go |
| complexity.reuse_points | confirmed | shared normalization replaces the Pi-specific error-only paths in handleMessageEnd, handleAgentEnd, handleAgentSettled, recovery and audit capture; preserve non-Pi compactCutCancellation diagnostics, pi-abort-resume.jsonl fixture, and wstestutil waits |
| complexity.side_effect_risk | high | shared cut acknowledgement, continuation retention, reattach settlement and abort audit classification span runner state |
| risk.correctness | high | abort attribution must separate daemon-owned cuts from genuine provider failures across replay and reattach |
| risk.fit | moderate | extends existing compaction cut barrier, mapper abort handling and schema-v1 audit adapter without protocol change |
| risk.test | moderate | fake PiRPC stream variants plus reattach, hard-cap, audit and genuine-error regressions must pass under wstestutil waits |
| risk.security_or_contract | moderate | audit subkind and ownership metadata change displayed audit classification while preserving T0 schema-v1 rows |

## Phases

### Phase 1: Normalize PiRPC Daemon-Abort Classification and Accept Owned Cut

Make wsagent's intentional compaction turn cut on PiRPC recognizable as an owned cancellation by normalizing daemon-issued abort classification/attribution in `pirpc_mapper.go` and sharing the same normalized predicate in `consumeCompactCut`. Require observed daemon-issued abort attribution; fall back to narrow exact trimmed case-insensitive matching (`Request aborted`, `This operation was aborted`) only for reattached/replayed turns without local abort observation. Non-daemon provider errors stay `TurnError`; `consumeCompactCut` succeeds for the owned cut, clearing `TurnError`/diagnostic so the turn classifies as interrupted rather than `TurnFailed` / `turn failed: Request aborted`. Apply the same normalization at wrapped-ring `recoveryReply`/`probeWorkerRecovery` before `endTurn`, which bypasses the mapper, matching the restored request and turn evidence without granting fresh interrupt authority. Retire the obsolete Pi-specific error-only handling in `handleMessageEnd`, `handleAgentEnd`, `handleAgentSettled`, recovery and audit capture in favor of the shared normalization; preserve non-Pi cancellation diagnostics. Streams with or without `"aborted":true` on `agent_settled` must both classify the owned cut correctly. Genuine provider errors must continue to produce `TurnFailed` with the real error text even when an abort flag is present.

Rejected: mapper-only normalization; cut-consumer-only normalization; string-only matching without attribution; wildcard/prefix/contains matching.

Verification boundary: unit/regression tests in `agents-plugin-tool/internal/wsagent` including fake PiRPC streams derived from `testdata/pi-abort-resume.jsonl` variants (with/without `aborted:true`, with explicit `abort` response line), extended `TestCompactCutOwnershipAndAttribution`, mapper classification tests, wrapped-ring recovery tests preserving unrelated diagnostics pinned by `pirpc_test.go:1548-1573`, and genuine-provider-error failure tests. Use `wstestutil` waits only.

### Result (b677acc990) - 2026-12-17

Pi now records abort dispatch before writing the RPC and shares the turn-scoped attribution rule across settlement, cut acknowledgement and recovery. Both Pi diagnostics work with either response ordering and either settlement flag. A restored cut needs a matching queued request and turn before the two exact diagnostics can stand in for observed dispatch. The runner selects this behavior through the registered backend (6640a324de).

The first focused run passed 42 tests and subtests. Review found that an abort at the end of the saved transcript could hide a genuine provider failure. Five cases reproduced the defect. The repair (efd9a06a9f) preserves same-turn failures across replay and overlapping idle probes, discards superseded errors and reuses the existing message read. The wrapped recovery race check passed all 25 subtests.

### Phase 2: Preserve Self-Queued `ws/compact` Handoff Across Cut Settlement and Reattach

Depends on Phase 1 normalization and recovery identity checks.

Fix classification AND additionally preserve `compactPending`/`resume` across a self-queued `ws/compact` cut/reattach race until turn settlement/reattach confirms whether the abort is daemon-owned, then rotate through pass1/pass2 into a fresh Pi session instead of losing the handoff through `dropTaskContinuation` or `cancelTurn`. Genuine terminal failures still drop continuation and report `TurnFailed`. Stage 2 hard-cap cuts must remain unchanged. Explicit cancellation through `cancelTurn` must still revoke pending handoff and issued-cut ownership before acknowledgement; retention applies only to an uncancelled matching request. Do not treat `cancelTurn` as a general retention target. An accepted cut preserves the open logical task and sends no interim parent settlement; continuation produces one final settlement.

Rejected: classification-only without race retention; unconditional `compactHardForce`-style continuation.

Verification boundary: end-to-end fake PiRPC worker test for self-queued `ws/compact` at a completed tool batch that proves a fresh Pi session starts with the handoff and the parent receives no spurious failure; replay/reattach coverage for a queued cut, a PiRPC variant of `TestQueuedCutAcrossHolderRestart` proving explicit cancellation before acknowledgement yields exactly one interrupted settlement with no continuation, and assertions of no interim parent settlement for a continuing cut; regression coverage for Stage 2 hard-cap rotation and for genuine provider failure still dropping continuation and reporting `TurnFailed`. Use `wstestutil` waits only.

### Result (d457978813) - 2026-12-17

The self-queued Pi cut keeps the logical worker task open through summary and fresh-session continuation. Restart recovery can finish a validated retired handoff without issuing a new interrupt. Explicit cancellation revokes ownership and continuation. A terminal provider failure drops the task continuation and reports its actual diagnostic.

The focused compaction and hard-cap selection passed 169 tests and subtests. Worker tests exercised live and reattached cuts, cancellation before acknowledgement, restart during summarization, pass-to-pass handoff, one final parent settlement and an independent next wake. The final integrated run below covers the registration and recovery repairs.

### Phase 3: Align PiRPC Audit Capture for Daemon-Owned Aborts

Depends on Phase 1 shared diagnostic normalization. Capture turn-scoped abort dispatch evidence at `pirpcProcess.Interrupt` (`pirpc_process.go:443-445`) and snapshot attribution alongside each audit input queued before mapper processing (`stream.go:348-356`, `audit_capture.go:882-889`). Do not read a mutable current-turn flag later in the audit goroutine. An abort response may arrive after settlement; genuine provider diagnostics remain authoritative even when abort was dispatched.

Relabel daemon-issued Pi abort `message_end` rows in `agents-plugin-tool/internal/wsagent/audit_pirpc.go` to `system`/`interrupted` with `meta.daemon_owned=true` and `meta.abort_attribution` (`observed` or `replay_exact_fallback`) while preserving the raw text in `out` and its timestamp, so these rows no longer pollute error audit queries/UI. Genuine provider error rows keep their existing `system`/`error` representation and evidence, respecting schema v1 `wsaudit.Envelope` and T0 compatibility.

Rejected: keeping raw `system`/`error` rows unchanged; suppressing the row entirely.

Verification boundary: `audit_pirpc_test.go` / `audit_pirpc_capture_test.go` coverage for daemon-issued abort rows (with and without `aborted:true`) and genuine provider errors, both fixture settlement-before-response and response-first standin ordering, next-turn attribution isolation, redaction/replay deduplication, plus dashboard/audit-query checks that `system`/`interrupted` carries `meta.daemon_owned=true` and `meta.abort_attribution=observed|replay_exact_fallback` and is excluded from error queries/badges; no JSONL schema change.

### Result (b084f5599f) - 2026-12-17

The audit queue copies the mapper's evidence with each line. Attributed aborts emit one `system/interrupted` diagnostic with `daemon_owned` and `abort_attribution`. The row retains its slot, timestamp, raw diagnostic, stop reason and request metadata. Provider failures remain `system/error`. The append-only schema-v1 envelope and persisted compaction record are unchanged (T0).

All 16 Pi audit tests passed, including delayed capture across turns, redaction, store reopen and replay deduplication. The dashboard audit row suite passed 60 tests. A direct check of `auEnvelopeHasError` excluded both ownership variants and retained the provider error.

Integrated verification on `efd9a06a9f` passed. The focused Pi, cut, restart and backend guard selection passed 119 tests and subtests. The local, CI and race runs of `./internal/wstestutil` passed 876 tests and subtests including the wait ratchet and Windows guards. These selections had zero skips and warnings. With Homebrew Python for the real holder fixtures, `go test -race -parallel 8 -timeout 30m -count=1 -v ./internal/wsagent` passed 6,904 tests and subtests. Six opt-in probes or helper entry points skipped. The capped audit carryover fixture produced two expected warnings.

Full correctness, fit, test and performance review covered `a95ffc767f..6640a324de` across all phases. A fresh correctness reviewer confirmed the sole Important finding closed in `6640a324de..efd9a06a9f`. No Critical or Important findings remain.

## Verification

- **Fake PiRPC streams:** exercise `testdata/pi-abort-resume.jsonl`-style streams both with `agent_settled` omitting `aborted:true` and with `aborted:true`; the daemon-issued abort (`Request aborted` / `This operation was aborted`) after an owned compaction cut must normalize to native `TurnAborted` (standalone `classifyTurnEnd` yields `TurnInterrupted`) and an accepted `consumeCompactCut` that sets `compactCutResume`. The continuing worker keeps its logical task open with no interim parent report; exactly one final logical settlement follows continuation. Neither path emits a spurious `TurnFailed` / `turn failed:` report.
- **Self-queued `ws/compact`:** a worker with a self-queued `ws/compact` completes a tool batch, receives the owned cut, rotates via pass1/pass2 into a fresh Pi session with the resume handoff, and does not repeat aborts on the next wake.
- **Recovery and cancellation:** wrapped-ring recovery uses shared normalization with a matching restored request; unrelated diagnostics remain failures. Explicit cancellation before acknowledgement revokes ownership, produces one interrupted logical settlement with no continuation, and cannot be undone by a late abort response or replay. Exercise the PiRPC holder-restart variant and both abort-response orderings.
- **Stage 2 hard-cap:** existing hard-cap rotation/cap-abort tests still pass and rotation still occurs via `compactHardInterrupt`/`compactHardForce` without regression.
- **Genuine provider errors:** auth/quota/disconnect/provider-error streams still classify as `TurnFailed`, report the real error to the parent/dashboard, and drop continuation per terminal-failure rules (including with abort flags present).
- **Audit:** daemon-owned abort rows emit exactly `system`/`interrupted` with `meta.daemon_owned=true` and `meta.abort_attribution=observed|replay_exact_fallback` while preserving raw text in `out` and timestamp; genuine provider errors still emit `system`/`error`; audit JSONL remains schema v1 and readable by existing readers. Verify per-line turn attribution across delayed capture/next-turn dispatch and settlement-before-response ordering, while preserving redaction/replay deduplication.
- **Test hygiene:** all new/modified tests use unified `wstestutil` wait criteria (no new raw sleeps/timers/positive-budget `WaitFor`), `TestTestwaitRatchet` passes, and tests run independently with a single test/file filter. Run focused `go test` on `./internal/wsagent` (targeted `-run` filters) plus static/guard checks required by `testing.md`; defer broad unfiltered race suites to CI/integration.

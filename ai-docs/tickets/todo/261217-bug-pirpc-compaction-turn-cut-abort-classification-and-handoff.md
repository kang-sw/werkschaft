---
title: pi-rpc 컴팩션 턴 컷의 실패(Request aborted) 오분류 및 예약 컴팩션 이어받기 누락 수정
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
  - `agents-plugin-tool/internal/wsagent/pirpc_mapper.go:490-520` (`handleMessageEnd`) records `msg.ErrorMessage` as `m.turnErr` (lines 516-518). A daemon `abort` RPC produces assistant `message_end` with `stopReason: "error"` and `errorMessage: "Request aborted"` or `"This operation was aborted"` (fixture lines 12-16, including the `abort` response line at line 16).
  - `pirpc_mapper.go:630-653` (`handleAgentSettled`) only sets `TurnReason = wslive.TurnAborted` when `ev.Aborted` is true (lines 645-647). Pi emits `{"type":"agent_settled"}` without `"aborted":true` in the fixture (line 15), so `TurnReason` stays empty while `TurnError` stays set.
  - Consequently `consumeCompactCut` returns false, and `agents-plugin-tool/internal/wsagent/runner_events.go:794-802` (`classifyTurnEnd`) prioritizes non-empty `turnErr` and returns `TurnFailed` with the raw abort text; the parent/dashboard receives `turn failed: Request aborted`.
  - Other harnesses already treat their intentional abort as interruption rather than failure: Claude clears the error for `aborted_*` terminal states (`claude_events.go:338-372`), Codex maps `interrupted` to `TurnAborted` and only `failed` to `TurnError` (`codex_mapper.go:716-727`), ACP maps `cancelled` to `TurnAborted` (`acp_mapper_turn.go:115-131`), and the Werk daemon-owned loop gates its own tool boundary (`compaction_turn_cut.go:55-75`).
- **Queued compaction handoff is discarded on the rejected cut:**
  - `runner_events.go:728-792` calls `consumeCompactCut`; when it returns false, `compactCutResume` is never set (it is only set inside the accepted branch at `compaction_turn_cut.go:170-173`).
  - `runner_reattach.go:438-444` (`dropTaskContinuation`) clears `compactPending`, `compactResume`, and persisted pending compaction resume; `runner_events.go:786-790` invokes it for terminal aborts/failed recovered continuations.
  - `runner_events_process.go:662-688` (`cancelTurn`) clears `compactPending`, `compactResume`, `compactCutResume`, `compactHard*`, and `clearPendingCompactionResume()` when a compact intent exists.
  - Stage 2 hard-cap cuts survive only because the hard-interrupt path sets `compactHardForce` / `compactHardInterrupt` (`runner_events.go:751-777`, consumed by `compaction.go` e.g. lines 1299, 1326-1327). The self-queued `ws/compact` cut has no equivalent preserved continuation when `consumeCompactCut` rejects it, so no pass1/pass2 rotation into a fresh Pi session occurs. Genuine terminal failures must still fail the turn and drop the continuation; that requirement must not regress.
- **Audit capture reports daemon-issued aborts as errors:**
  - `agents-plugin-tool/internal/wsagent/audit_pirpc.go:310-319` unconditionally emits `KindSystem` with `subkind="error"` for any assistant `message_end` carrying `ErrorMessage != ""` or `StopReason == "error"`, including daemon-issued aborts with no knowledge of who issued the abort. This pollutes error audit queries and UI badges (`wsdashboard/assets/dashboard-audit-window.js:402` flags `subkind === "error"`).

Background context only: sibling ticket `261217-bug-pirpc-uncatalogued-kimi-fallback-and-dual-compaction` covers adjacent PiRPC compaction behavior and is not merged here; it is intentionally omitted from frontmatter `related:` because it is not yet present on the integration branch.

## Open Decision Queue

Last ID: (5603)

- (5600) [open] [technical] Normalization and ownership-attribution layer for PiRPC daemon-issued aborts
  - Context: PiRPC emits provider-shaped error text (`Request aborted`, `This operation was aborted`) for a daemon `abort` RPC and may omit `aborted:true` on `agent_settled`. The fix needs a single truthful source of "wsagent asked for this abort" without masking genuine provider failures.
  - Options:
    - a: Normalize only in `pirpc_mapper.go` by tracking the observed `abort` command/response (or daemon-issued marker) and emitting `TurnAborted` while clearing the abort text; leave `compactCutCancellation` as a narrow acknowledgement list.
    - b: Extend only `compaction_turn_cut.go` (`compactCutCancellation`) to accept Pi's abort diagnostics while keeping mapper output unchanged; the turn still classifies as `TurnFailed` outside an owned cut.
    - c: Do both: mapper owns PiRPC abort classification/attribution, and `consumeCompactCut` shares the same normalized predicate; non-daemon provider errors remain `TurnError`.
  - Recommendation: c — the mapper is the only layer that sees Pi's abort command/response and `agent_settled` shape, while the cut consumer still needs an explicit owned-cancellation check.

- (5601) [open] [technical] Exact matching scope for owned Pi cancellation diagnostics and terminal-error precedence
  - Context: `compactCutCancellation` currently uses exact case-insensitive strings. Pi fixture text includes `This operation was aborted`; task report names `Request aborted` (and tool output has `Command aborted` at fixture line 8, which is a tool result rather than turn error). Genuine provider failures must stay failures even if the harness also marks abort.
  - Options:
    - a: Add exact trimmed case-insensitive strings `request aborted` and `this operation was aborted` (optionally `command aborted` only if mapped to turn error) to the shared predicate.
    - b: Match a bounded prefix/contains family (`*aborted`, `*operation was aborted`, `*cancel*`) plus an explicit deny list for known provider failures; recommend maximizing rejection of unknown error text.
    - c: Require attribution (daemon-issued abort observed) instead of relying on text; text matching is only a fallback for reattached/replayed turns with no local abort observation.
  - Recommendation: c — text alone can collide with provider-side cancellation errors; use attribution when available and a tight exact-string fallback otherwise.

- (5602) [open] [policy] Audit row treatment for daemon-issued Pi abort `message_end` errors
  - Context: `audit_pirpc.go:310-319` currently records every assistant `ErrorMessage` / `stopReason=error` as `system` / `subkind="error"`. A daemon compaction cut is intentional, but the raw Pi line is still real provider-shaped output.
  - Options:
    - a: Keep the raw `system`/`error` row unchanged for audit fidelity; consumers tolerate daemon-issued abort rows.
    - b: Relabel daemon-issued abort rows to a non-error system subkind (e.g. `abort`/`interrupted`) with metadata identifying daemon ownership, preserving the raw text in `out`.
    - c: Suppress the error row entirely for daemon-issued aborts (losing the raw provider error text from audit history).
  - Recommendation: b — keeps the evidence and timestamp while preventing error-query/UI pollution; exact subkind/meta naming to be fixed with the audit row contract.

- (5603) [open] [policy] Queued `ws/compact` handoff retention when an owned cut is not acknowledged as cancellation
  - Context: On rejected `consumeCompactCut`, `compactCutResume` is never set and `dropTaskContinuation` / `cancelTurn` discard `compactPending` and persisted resume, unlike the Stage 2 hard-cap path guarded by `compactHardForce`. We must preserve handoff for the intended self-queued compaction without turning genuine terminal failures into silent retries.
  - Options:
    - a: Fix classification so the owned cut is accepted and sets `compactCutResume`; keep existing drop-on-genuine-failure behavior unchanged (no separate retention path).
    - b: Additionally preserve `compactPending`/`resume` across a rejected self-queued cut until the turn settlement/reattach decides whether the abort is daemon-owned, then rotate; genuine terminal failures still drop and report `TurnFailed`.
    - c: Treat a self-queued `ws/compact` cut like `compactHardForce` (preserve continuation unconditionally once the cut was issued), with failure reporting deferred to the summarizer/continuation.
  - Recommendation: b — makes reattach/cancel races resilient while keeping failure/drop authority tied to proven genuine terminal errors.

## Constraints

- **Compatibility tier: T0 (transparent, patch-safe).** The changes affect wsagent PiRPC mapper/cut classification, runner handoff state, and PiRPC audit adapter row emission. No MCP tool or argument, `/mcp` hello, shared store shape, tracker event type, or config/rsrc manifest field changes.
  - Audit JSONL analysis per `ai-docs/manuals/release-compatibility.md` (T0 requires old binary ignores additions and writes preserve them): audit rows are append-only JSONL `lineEvent` entries carrying the fixed schema-v1 `wsaudit.Envelope` struct (`agents-plugin-tool/internal/wsaudit/envelope.go:201-221`; `Kind`/`Subkind` are strings, `Meta map[string]any`). Readers decode via `wsauditstore/read_lines.go` (`decodeRecord` into `wsaudit.Envelope`; `metadata` projects `e.kind`/`e.subkind` as strings) and the dashboard renders `kind:subkind` generically (`wsdashboard/assets/dashboard-audit-window.js:402,415,489-492`). Older binaries ignore unknown meta fields, tolerate new subkind strings, and the append-only store never rewrites previously written rows. Emitting an adjusted/relabeled row (per 5602) is therefore T0 for stored-data compatibility; old UI error-badge behavior changes only for new rows and does not corrupt data. Grade stays T0 (display of a new subkind is generic string display).
  - The handoff/classification change is in-memory runner state and emitted turn events; persisted pending-compaction record shape is unchanged.
- **Manuals required by `AGENTS.md` Implementation Conventions for `agents-plugin-tool/internal/`:**
  - `ai-docs/manuals/testing.md` (all new/modified Go tests use unified wait criteria: `wstestutil.Wait`/`WaitSignal`/`WaitContext`/`WaitDeadline`; no new raw sleeps/timers/positive-budget `WaitFor`; `TestTestwaitRatchet` must pass; OS/CI parity guards).
  - `ai-docs/manuals/release-compatibility.md` (T0 rationale above; scenario sheet stays satisfied).
  - `ai-docs/manuals/performance.md` (no hot-path file I/O or store-shape regression; mapper/runner changes stay in-memory; audit adapter appends the same one event per line without extra file operations).
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/` path coverage; do not change shipped prompt/instruction strings or emitted tool text beyond what the behavior fix requires; any log wording remains operator log output).
- Preserve genuine provider failures: auth/quota/disconnect/provider error turns must still classify as `TurnFailed`, report to the parent/dashboard, and drop the compaction continuation where terminal. Do not broaden `compactCutCancellation` or mapper abort detection so that real failures become `TurnInterrupted`.
- Keep Stage 2 hard-cap rotation behavior (`compactHardInterrupt`/`compactHardForce`/`compactHardAbort`) intact, including cap-abort fencing.
- Do not change `ws/compact` public tool behavior, its queueing semantics, or persisted durable record schemas; do not edit or rely on the unmerged sibling ticket stem in frontmatter.

## Phases

### Phase 1: Normalize PiRPC Daemon-Abort Classification and Accept Owned Cut

Resolve (5600) and (5601). Make wsagent's intentional compaction turn cut on PiRPC recognizable as an owned cancellation: track/attribute the daemon-issued abort in the PiRPC mapper/runner path and accept Pi's abort diagnostics (`Request aborted`, `This operation was aborted`) for the owned cut so `consumeCompactCut` succeeds, `TurnError`/diagnostic is cleared for the owned cut, and the turn classifies as interrupted rather than `TurnFailed` / `turn failed: Request aborted`. Streams with or without `"aborted":true` on `agent_settled` must both classify the owned cut correctly. Genuine provider errors must continue to produce `TurnFailed` with the real error text even when an abort flag is present.

Verification boundary: unit/regression tests in `agents-plugin-tool/internal/wsagent` including fake PiRPC streams derived from `testdata/pi-abort-resume.jsonl` variants (with/without `aborted:true`, with explicit `abort` response line), extended `TestCompactCutOwnershipAndAttribution`, mapper classification tests, and genuine-provider-error failure tests. Use `wstestutil` waits only.

### Phase 2: Preserve Self-Queued `ws/compact` Handoff Across Cut Settlement and Reattach

Resolve (5603). Ensure an intentional self-queued `ws/compact` cut on PiRPC rotates through pass1/pass2 into a fresh Pi session instead of losing `compactPending`/`resume` through `dropTaskContinuation` or `cancelTurn` when the cut is not yet acknowledged or is replayed/reattached. Stage 2 hard-cap cuts and genuine terminal-failure drop/report behavior must remain unchanged.

Verification boundary: end-to-end fake PiRPC worker test for self-queued `ws/compact` at a completed tool batch that proves a fresh Pi session starts with the handoff and the parent receives no spurious failure; replay/reattach coverage for a queued cut; regression coverage for Stage 2 hard-cap rotation and for genuine provider failure still dropping continuation and reporting `TurnFailed`. Use `wstestutil` waits only.

### Phase 3: Align PiRPC Audit Capture for Daemon-Owned Aborts

Resolve (5602). Apply the settled audit policy in `agents-plugin-tool/internal/wsagent/audit_pirpc.go` so daemon-issued Pi abort `message_end` rows no longer pollute error audit queries/UI per the chosen option, while genuine provider error rows keep their existing `system`/`error` representation and evidence, respecting schema v1 `wsaudit.Envelope` and T0 compatibility.

Verification boundary: `audit_pirpc_test.go` / `audit_pirpc_capture_test.go` coverage for daemon-issued abort rows (with and without `aborted:true`) and genuine provider errors, plus dashboard/audit-query behavior under the chosen representation; no JSONL schema change.

## Verification

- **Fake PiRPC streams:** exercise `testdata/pi-abort-resume.jsonl`-style streams both with `agent_settled` omitting `aborted:true` and with `aborted:true`; the daemon-issued abort (`Request aborted` / `This operation was aborted`) after an owned compaction cut must yield `TurnInterrupted` (no `TurnFailed` / no `turn failed:` parent report) and an accepted `consumeCompactCut` that sets `compactCutResume`.
- **Self-queued `ws/compact`:** a worker with a self-queued `ws/compact` completes a tool batch, receives the owned cut, rotates via pass1/pass2 into a fresh Pi session with the resume handoff, and does not repeat aborts on the next wake.
- **Stage 2 hard-cap:** existing hard-cap rotation/cap-abort tests still pass and rotation still occurs via `compactHardInterrupt`/`compactHardForce` without regression.
- **Genuine provider errors:** auth/quota/disconnect/provider-error streams still classify as `TurnFailed`, report the real error to the parent/dashboard, and drop continuation per terminal-failure rules (including with abort flags present).
- **Audit:** daemon-owned abort rows follow the settled (5602) policy; genuine provider errors still emit `system`/`error`; audit JSONL remains schema v1 and readable by existing readers.
- **Test hygiene:** all new/modified tests use unified `wstestutil` wait criteria (no new raw sleeps/timers/positive-budget `WaitFor`), `TestTestwaitRatchet` passes, and tests run independently with a single test/file filter. Run focused `go test` on `./internal/wsagent` (targeted `-run` filters) plus static/guard checks required by `testing.md`; defer broad unfiltered race suites to CI/integration.

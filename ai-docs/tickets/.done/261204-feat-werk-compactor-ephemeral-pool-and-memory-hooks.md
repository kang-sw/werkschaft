---
title: "Werk 압축기 EphemeralPool 경량 오프로딩 및 비파괴 메모리 확장 훅 기반 배선"
related:
  261204-research-werk-cost-efficient-multitier-memory-architecture: follow-on multi-tier memory architecture research building on these hooks
  261122-feat-ws-builtin-agent-harness: origin of internal/werk agent loop, compaction, and store
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e69aa8fe12c79634
sage-review-completeness-reviewed: e69aa8fe12c79634
completed: 2026-12-04
---

# Werk compactor EphemeralPool offloading and non-destructive memory extension hooks

## Background

`cmd/ws-mcp/dashboard.go:270-279` constructs a daemon-wide `wsagent.EphemeralPool` and registers its `compaction-summary` stage through `agents.SetCompactionSummary` (`internal/wsagent/compaction_summary_wiring.go:7-35`, `internal/wsagent/runner.go:464`). External harnesses (`claude`, `codex`, `agy`) already offload compaction summary generation onto that pool via `wsagent/pooled_compaction.go` (`loadCompactionSummary`, `capSummaryRoute`, `startPooledRotation`) whenever `compaction.summary_mode` resolves to `pooled` (the builtin default in `internal/wsconfig/compaction.go:38`).

`werk` does not yet use that pool, and its `Config` lacks the non-destructive hooks required for future multi-tier memory controllers:

- `werk` runs in-process inside a daemon goroutine (`internal/wsagent/werk_loop.go:294,306`) with no holder subprocess, and `werkLoop` implements `leadSummaryCompactor` (`internal/wsagent/werk_loop.go:490-503`). Because `wsManagedLeadCompaction` and `wsManagedWorkerCompaction` exclude durable processes (`!c.r.durableProcess(c.rec.Backend)`, `internal/wsagent/compaction.go:467-479`), `werk` never enters `startPooledRotation`.
- Instead, every `werk` compaction without caller-supplied prose (`lead == nil` — covering `ws/compact` without summary prose, the UI Compact button, and daemon automatic compactions) runs `werk.Agent.compactWithSummary` and, after its active-turn guard, log flush, and archive replay succeed, invokes `a.compactModelProse` (`agents-plugin-tool/internal/werk/compaction.go#L54-L87`, `#L112-L133`) on the conversation's own primary model, burning expensive frontier API tokens even when `compaction.summary_mode` is `pooled`.
- `internal/werk/agent.go:55-122` exposes `AfterToolBatch` (`agent.go:105,780-782`), but provides neither a non-destructive input projection hook when `a.request()` snapshots `a.transcript` (`agent.go:761,891-897`) nor a quiescent post-flush turn-end hook (`agent.go:675-692`, `internal/werk/durable_turn.go:118-139`). Future L0 working-set projection, L1 short-term memory (STM) sprint distillation, and L2 long-term memory (LTM) controllers need those seams without mutating `a.transcript` or breaking append-only crash recovery.

## Decisions

### Confirmed Owner Policy Decisions

- **(2216)=a — Werk-native differentiation first:** Improve `werk` natively and do not alter external harnesses (`claude`, `codex`, `agy`).
- **(2217)=a — Adaptive sprint trigger + async lightweight summary direction:** Design toward adaptive sprint triggers and asynchronous lightweight summarization so future memory compression avoids per-turn prefix-cache thrashing.
- **(2218)=a — Split base wiring from deep memory architecture research:** Land Phase 1 `EphemeralPool` offloading and clean non-destructive hook wiring first, separately from deep multi-tier memory architecture research/design.
- **(2219)=b + owner note — Broaden follow-on research to full multi-tier memory including LTM:** Expand the research/design ticket (`261204-research-werk-cost-efficient-multitier-memory-architecture`) beyond short-term memory sprint to cover cost-efficient multi-tier memory including Long-Term Memory (LTM) for handling complex tasks with expensive API models, while laying down clean base wiring first here.
- **(2221)=a — Create both tickets together now:** Author and commit Track A `ready/` base wiring (this ticket) alongside the `todo/` deep multi-tier memory research/design ticket (`261204-research-werk-cost-efficient-multitier-memory-architecture`).

### Compatibility Tier

- **T0 (transparent — pure in-process Go wiring).** All changes are internal Go struct fields and callbacks inside the `ws-mcp` daemon process (`StartSpec` -> `startWerkLoopConfigured` -> `werk.Config`). Zero MCP tools or arguments, `/mcp` hello fields, config manifest keys, tracker event types, SQLite tables, or `werk/<session>.jsonl` record shapes (`storeVersion = 1`, `internal/werk/store.go:35,51-81`) change. Old and new binaries read and write identical on-disk and wire formats (`ai-docs/manuals/release-compatibility.md`).

### Technical Decisions

- **(2231) One-way `wsagent -> werk` injection and race-free `summaryCache` snapshot:**
  Keep `internal/werk` free of any `internal/wsagent` import; `wsagent` injects callbacks directly into `werk.Config` with zero IPC. Add an unexported `summarizeCompaction` callback field on `StartSpec` (`internal/wsagent/backend.go:121-136`), populate it in `c.startBackend(spec)` (`internal/wsagent/runner_create.go:598-629`) for durable `werk` processes, and pass it into `werk.Config.SummarizeCompaction` in `startWerkLoopConfigured` (`internal/wsagent/werk_loop.go:242-298`) **only when `!spec.Ephemeral`** (ephemeral conversations, including `EphemeralPool` slots themselves, must never wire `SummarizeCompaction`, preventing recursive pool invocation).
  Because `werkLoop` runs on its own goroutine (`werk_loop.go:306`) while `c.summaryCache` is mutated on `c`'s actor loop in `c.loadCompactionSummary` (`internal/wsagent/pooled_compaction.go:44-95`), publish an immutable snapshot of `compactionSummaryCache` via an `atomic.Pointer[compactionSummaryCache]` field on `conv` at the end of `loadCompactionSummary`. The injected adapter reads that atomic snapshot, `c.r.compactionSummaryWiring()`, and `c.record()` (locks `c.mu`, agents-plugin-tool/internal/wsagent/runner_conv_state.go#L161-L168) — never reading unsynchronized `conv` fields, never blocking on `c.do`, and performing zero per-compaction disk/config I/O (`ai-docs/manuals/performance.md` Rules 1 & 5).
  Rejected: dispatching into `c.do` synchronously from `werkLoop` (risks actor-loop deadlock during shutdown/compaction) or reloading `wsconfig` files on each compaction (violates `performance.md` Rule 1 and `pooled_compaction.go:42`).

- **(2232) `SummarizeCompaction` hook contract and graceful fallback chain:**
  Add an optional hook and request type to `internal/werk`:
  ```go
  // CompactionSummaryRequest carries scrubbed compaction inputs for SummarizeCompaction.
  type CompactionSummaryRequest struct {
      Lead            bool
      Evidence        string // prior checkpoint excerpt (when any) + bounded dialog
      Dialog          string // bounded dialog excerpt alone
      PreviousSummary string // bounded prior checkpoint summary, empty on first checkpoint
      Ticket          string
      Phase           string
      Playbook        string
  }
  ```
  On `werk.Config`:
  ```go
  // SummarizeCompaction optionally generates the seven compaction prose fields
  // off the primary model when lead == nil. Returning handled=false, err!=nil,
  // or empty/invalid prose (while ctx.Err()==nil) falls back to compactModelProse.
  SummarizeCompaction func(ctx context.Context, req CompactionSummaryRequest) (prose []string, handled bool, err error)
  ```
  Execution contract inside `werk.Agent.compactWithSummary` (`internal/werk/compaction.go:54-110`):
  1. When `lead != nil`: preserve the existing verbatim `lead.Prose` + `a.compactRereads(lead.Paths)` path (including explicit empty-prose mechanical checkpoints such as `runner_companion.go:168`).
  2. When `lead == nil` and `a.cfg.SummarizeCompaction != nil`: invoke `prose, handled, err := a.cfg.SummarizeCompaction(ctx, req)`.
     - If `ctx.Err() != nil`: return `ctx.Err()` immediately (never fall back on cancellation or shutdown).
     - If `err == nil && handled` and `len(prose) == len(wscompact.ProseFields())` with at least one non-empty trimmed field: scrub every element with `a.cfg.SummarySecrets` and bound each to `wscompact.ProseFieldBytes`, then build the checkpoint without calling `a.compactModelProse`.
     - Otherwise (`!handled`, `err != nil`, wrong slice length, or all-empty prose): gracefully fall back to `a.compactModelProse(ctx, evidence+dialog)`.
  3. If `a.compactModelProse` fails: return its error so `reportCompaction` emits `LineCompactFailed` and leaves `a.transcript` and `Store` intact, preserving `TestCheckpointFailureLeavesInputIntact` (`internal/werk/compaction_test.go:250-305`).
  In the `wsagent` adapter:
  - Read `snap := c.summarySnapshot.Load()` and `w := c.r.compactionSummaryWiring()`. If `snap == nil || !snap.mode[rec.Backend] || !snap.wired` (e.g., `compaction.summary_mode == "self"` or pool/stage unwired), return `(nil, false, nil)`.
  - Resolve `targetKey := summaryTargetKey{rec.Backend, summaryTierCeiling(rec.Tier)}` from `snap.targets` (already clamped via `capSummaryRoute(routed, ceiling)` during `loadCompactionSummary`). If absent, return `(nil, false, nil)`.
  - If `wscred.SupportedSlotHarness(spec.Harness)`, populate `spec.AccountSlotID` via `c.r.effectiveHarnessSlotTarget` / `c.r.opts.AccountSlots.ActiveSlot` (thread-safe on `Runner`, never touching actor-only `conv` fields).
  - Build the JSON snapshot prompt using in-memory `w.State(rec.WSKey)` (bounded 16 KiB, scrubbed, XML close-tags escaped), `req.Evidence`, and `wscompact.MailProjection` (matching `pooled_compaction.go:254-267`).
  - Call `w.Pool.Execute` with `PureOneShot`, `w.Stage.Schema`, `EphemeralAttribution{Role: "compaction", Tier: summaryTier, Session: rec.ReplyID}`, and dedicated bounded werk budgets (`werkPooledSummaryResponseStartBudget = 30 * time.Second`, `werkPooledSummaryInferenceBudget = 3 * time.Minute`, package `var`s for tests). Because `conv.runCommand` arms `armCompactWatchdog` at `compactCommandTimeout = 10 * time.Minute` (`agents-plugin-tool/internal/wsagent/compaction.go:25`, `runner_process.go:31-33`) and `werk` runs `w.Pool.Execute` inside `compactWithSummary` while that watchdog stays armed (unlike external `startPooledRotation`, which stops it at `pooled_compaction.go:346`), capping the pooled attempt at 3m30s worst-case guarantees at least 6m30s inside `compactCommandTimeout` for the fallback to `a.compactModelProse` and checkpoint commit.
  - Parse via `parsePooledSummary(raw, nil)` (`wscompact.ParseLeadSummary` + bounds/scrubbing), log outcome class via `classifyPooledSummary`, and return `(summary.Prose, true, nil)` on success or `(nil, true, err)` on failure so `werk` falls back cleanly to `a.compactModelProse`.
  Rejected: silently writing an empty-prose mechanical checkpoint when both pooled and `compactModelProse` fail — that would break `TestCheckpointFailureLeavesInputIntact` (`internal/werk/compaction_test.go:250-305`), which requires failed compactions to preserve the existing transcript.

- **(2233) `TransformInput` non-destructive request projection hook:**
  Add an optional projection hook on `werk.Config`:
  ```go
  // RequestProjection is the read-only request snapshot handed to TransformInput.
  // Input is a cloned slice header; element byte slices are read-only and must not be mutated.
  type RequestProjection struct {
      Turn         int
      Model        string
      Instructions string
      Input        []json.RawMessage
  }

  // TransformInput optionally projects the transcript snapshot sent to Endpoint.Respond.
  // Nil is a zero-overhead no-op. Returned items are used for the outgoing request only and
  // never replace a.transcript or touch Store.
  TransformInput func(ctx context.Context, in RequestProjection) ([]json.RawMessage, error)
  ```
  Execution contract inside `werk.Agent.request` (`agents-plugin-tool/internal/werk/agent.go:884-910`):
  - Runs **once per retry attempt** inside the `for attempt := 0; ; attempt++` loop, **outside `a.mu`**, and **before `budget.reserve()`** (`agent.go:890`):
    1. Under `a.mu.Lock()`, snapshot `a.model`, `a.effort`, `a.instructions()`, `a.defs`, and a shallow-copied `input := append([]json.RawMessage(nil), a.transcript...)`, then call `a.mu.Unlock()`.
    2. If `a.cfg.TransformInput != nil`, call `projected, err := a.cfg.TransformInput(ctx, RequestProjection{Turn: turn, Model: model, Instructions: instructions, Input: input})`.
       - If `ctx.Err() != nil`: return `nil, ctx.Err()` immediately — because `budget.reserve()` has not yet executed, no web-search reservation is consumed or leaked on cancellation.
       - If `err != nil`: emit a scrubbed `LineNotice` reporting the projection fallback and fail-open with the unmodified `input` so a projection bug never bricks a live turn.
       - If `len(projected) > 0`: use `projected` as `req.Input` for `Endpoint.Respond` only (if `len(projected) == 0` while `len(input) > 0`, fail-open to the unmodified `input`).
    3. Call `wsReq, reserved := budget.reserve()`, construct `Request` with the effective `input` and `wsReq`, and invoke `a.cfg.Endpoint.Respond`.
  - `a.transcript` is NEVER reassigned or mutated by `TransformInput`; `Store` append-only replay (`internal/werk/store.go`), `pendingCalls`/`repairPending` (`internal/werk/agent.go:347-389`), and `recoverToolCalls` (`internal/werk/durable_turn.go:240-287`) continue reading the canonical transcript exclusively.
  - `wsagent` leaves `cfg.TransformInput` nil in Phase 1.
  Rejected: mutating `a.transcript` in place or rewriting `Store` segments on request projection (corrupts append-only replay and tool-call recovery).

- **(2234) `AfterTurn` quiescent post-flush turn-end hook:**
  Add an optional turn-end observation hook on `werk.Config`:
  ```go
  // TurnResult summarizes a completed turn delivered to AfterTurn after log flush.
  type TurnResult struct {
      Turn          int
      TurnID        string // empty on non-durable turns
      Reason        string // ReasonDone, ReasonAborted, ReasonError
      Error         string
      TranscriptLen int
  }

  // AfterTurn observes a finished turn after its log flush/commit and LineTurnEnd emission.
  // Nil is a no-op. Runs outside a.mu before the next queued command starts.
  AfterTurn func(ctx context.Context, res TurnResult)
  ```
  Execution contract:
  - Fires in BOTH `Agent.endTurn` (`agents-plugin-tool/internal/werk/agent.go:675-692`, non-durable turns) and `Agent.runDurableTurn`'s defer (`agents-plugin-tool/internal/werk/durable_turn.go:118-139`, durable turns), strictly AFTER `a.log.Flush()` / `a.log.commit(turnEndRecord)` has succeeded, `a.running` has been cleared, and `LineTurnEnd` has been emitted — outside `a.mu`, inside the turn goroutine before `result <- err` dispatches the next queued command.
  - Skipped when `a.cfg.AfterTurn == nil`, when `a.log.commit(turnEndRecord)` returns an error, or on an idempotent duplicate replay of an already-settled durable turn (`journal.end != nil` on entry at `durable_turn.go:155-158`).
  - Pass `ServeCommands`'s `ctx` (`host`) down to `runTurn(tctx, ctx, text)` and `endTurn(host, turn, result)` (`agents-plugin-tool/internal/werk/agent.go:503,656-692`), mirroring `runDurableTurn(tctx, ctx, cmd)` (`agent.go:500`). `AfterTurn` receives `host` when non-nil (falling back to `context.Background()` only for direct unit tests without a host) rather than the per-turn `tctx`, so an aborted turn still delivers `ReasonAborted` while daemon shutdown cancels both durable and non-durable hooks cleanly.
  - Wrapped in a local panic-recovery guard so a panicking hook cannot crash the `werk` loop or fail the already-committed turn.
  - `wsagent` leaves `cfg.AfterTurn` nil in Phase 1.
  Rejected: invoking `AfterTurn` before `a.log.Flush()` (races with raw JSONL readers/indexers) or before `LineTurnEnd` (adds hook work to interactive turn-end delivery, violating `ai-docs/manuals/performance.md` Rule 5).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation Conventions (live manuals for `agents-plugin-tool/`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`: no shipped playbooks/skills/prompts change; confirm zero repo-specific leaks.
  - `ai-docs/manuals/release-compatibility.md`: maintain T0 transparency (zero wire, manifest, SQLite, or JSONL schema changes).
  - `ai-docs/manuals/performance.md`: zero per-compaction config file reads (use cached `compactionSummaryCache` snapshot), zero disk I/O on interactive turn-end or request-projection paths, memory-first reads (Rules 1, 4, 5).
  - `ai-docs/manuals/testing.md`: use event-driven synchronization (`internal/wstestutil`), zero raw `time.Sleep` or sub-second `time.After` calls; `TestTestwaitRatchet` must pass.
- **One-way package layering:** `internal/werk` MUST NOT import `internal/wsagent`.
- **External harness isolation (`(2216)=a`):** Do not change compaction or turn-loop behavior for `claude`, `codex`, or `agy`.
- **Durability & recovery invariance:** Do not alter `werk/<session>.jsonl` (`storeVersion = 1`), `pendingCalls`/`repairPending`, or `recoverToolCalls`.
- **Non-ephemeral guard:** Never wire `SummarizeCompaction` when `spec.Ephemeral == true`.

## Prior Decisions

- 261204-research-werk-cost-efficient-multitier-memory-architecture (2026-12-04, Confirmed Decisions): "Split deep memory architecture research/design from Phase 1 EphemeralPool base wiring." — bearing: supports
- 261201-feat-ws-compact-pooled-summarizer-and-restore-dedup (2026-12-01, Decisions): "Reuse in-memory inputs; do not read more files for summarization." — bearing: constrains
- cf546b22 (2026-11-28, commit): "Enforced cfg.WS == nil when Config.Ephemeral is true and skipped skill prompt loading so ephemeral werk agents stay completely tool-free." — bearing: constrains
- 757ca9cc (2026-11-28, commit): "Keyed by (provider, account_key, model) with turn-pinned OpenAI ClientID attribution (1809) and 30s debounce + shutdown flush (1812)" — bearing: constrains
- e81c6398 (2026-11-24, commit): "Decisions 14, 19 and 24 require an intact raw log, a quiescent input replacement and a replayable compaction cut." — bearing: constrains
- 1e31337a (2026-11-24, commit): "Load endpoint definitions before daemon recovery and refresh them through the existing global config invalidation. Keep discovery and model calls on the in-memory snapshot." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/werk/{agent.go,compaction.go,durable_turn.go}; agents-plugin-tool/internal/wsagent/{backend.go,pooled_compaction.go,runner_create.go,werk_loop.go,werk_compaction_summary.go} |
| scope.surface | cross-module | wsagent injects callbacks into werk.Config across internal package boundaries |
| scope.new_public_symbol | yes | Exported internal-package symbols CompactionSummaryRequest, RequestProjection, TurnResult and Config callback fields |
| scope.new_type_contract | yes | SummarizeCompaction, TransformInput, AfterTurn callback signatures in Technical Decisions |
| scope.test_surface | existing | agents-plugin-tool/internal/werk/compaction_test.go; existing internal/wsagent test suite; Phase 1 does not prescribe new test filenames |
| complexity.reuse_points | confirmed | Read EphemeralPool.Execute callers, capSummaryRoute, parsePooledSummary and classifyPooledSummary in agents-plugin-tool/internal/wsagent/pooled_compaction.go |
| complexity.side_effect_risk | moderate | Adds model invocation and synchronous callbacks at compaction and turn boundaries |
| risk.correctness | high | Atomic cache publication, cancellation, durable replay and post-flush ordering must remain consistent |
| risk.fit | moderate | New internal callback contracts must preserve one-way wsagent to werk layering and external harness isolation |
| risk.test | high | Requires concurrent refresh race coverage and durable/non-durable failure-path ordering tests |
| risk.security_or_contract | moderate | Summary secret scrubbing and read-only shared transcript byte slices require careful enforcement; no planned wire or store schema changes |

## Phases

### Phase 1: Wire werk EphemeralPool compaction summary and non-destructive memory hooks

**Goals & implementation scope:**

1. **`internal/werk/` hook surfaces (`agent.go`, `compaction.go`, `durable_turn.go`):**
   - Add `CompactionSummaryRequest`, `RequestProjection`, `TurnResult`, and the three optional fields `SummarizeCompaction`, `TransformInput`, and `AfterTurn` to `werk.Config`.
   - Update `werk.Agent.compactWithSummary` (`compaction.go:54-110`) to delegate to `SummarizeCompaction` when `lead == nil && a.cfg.SummarizeCompaction != nil`, scrub/bound returned prose fields, honor `ctx.Err()` without fallback, and fall back to `a.compactModelProse` when unhandled, errored, malformed, or empty.
   - Update `werk.Agent.request` (`agent.go:884-910`) to invoke `TransformInput` once per retry attempt outside `a.mu` and before `budget.reserve()` on the cloned `input` slice, applying fail-open handling on non-cancellation errors or empty results while keeping `a.transcript` immutable and leaving search budget untouched on cancellation.
   - Update `ServeCommands` (`agent.go:503`), `werk.Agent.runTurn` / `endTurn` (`agent.go:656-692`), and `werk.Agent.runDurableTurn` (`durable_turn.go:118-139,155-158`) to thread `host` context to non-durable turns and invoke `AfterTurn` (panic-guarded, outside `a.mu`) strictly after `a.log.Flush()` / `a.log.commit(turnEndRecord)` and `LineTurnEnd` emission, skipping duplicate replays of already-settled durable turns and failed log commits.

2. **`internal/wsagent/` wiring (`backend.go`, `pooled_compaction.go`, `runner_create.go`, `werk_loop.go`, and a focused `werk_compaction_summary.go` helper):**
   - Publish the resolved `compactionSummaryCache` via `summarySnapshot atomic.Pointer[compactionSummaryCache]` on `conv` at the end of `loadCompactionSummary` (`pooled_compaction.go:44-95`).
   - Add unexported `summarizeCompaction func(context.Context, werk.CompactionSummaryRequest) ([]string, bool, error)` to `StartSpec` (`backend.go:121-136`).
   - Populate `spec.summarizeCompaction = c.werkCompactionSummarizer()` in `c.startBackend(spec)` (`runner_create.go:615-626`) for durable processes.
   - Wire `cfg.SummarizeCompaction = spec.summarizeCompaction` inside `startWerkLoopConfigured` (`werk_loop.go:257-277`) only when `!spec.Ephemeral`.
   - Implement `c.werkCompactionSummarizer()` using the atomic `summarySnapshot`, `c.r.compactionSummaryWiring()`, `c.record()`, `capSummaryRoute`-clamped `targets`, thread-safe slot resolution, `w.State(rec.WSKey)` + `wscompact.MailProjection` prompt framing, `EphemeralPool.Execute` (`PureOneShot`, bounded `werkPooledSummaryResponseStartBudget` 30s / `werkPooledSummaryInferenceBudget` 3m leaving headroom inside `compactCommandTimeout` 10m, `EphemeralAttribution{Role: "compaction", ...}`), and `parsePooledSummary` + `classifyPooledSummary` logging.

**Deferred scope:**

- L0 working-set projection policy, L1 STM sprint controller, L2 LTM persistence/distillation, and random-access `werk` JSONL indexing are explicitly out of scope here and tracked in `261204-research-werk-cost-efficient-multitier-memory-architecture`.

**Verification:**

1. Unit tests in `internal/werk/`:
   - `SummarizeCompaction` hit path: bypasses `Endpoint.Respond` (`compactModelProse`), scrubs `SummarySecrets`, bounds prose fields, writes valid checkpoint, and works uniformly for `CmdCompact` (`lead == nil`) while preserving verbatim `lead != nil` behavior.
   - `SummarizeCompaction` fallback paths: `handled == false`, hook error, malformed/empty prose all fall back cleanly to `compactModelProse`; context cancellation returns `ctx.Err()` without calling `compactModelProse`; double-failure still emits `LineCompactFailed` and leaves `a.transcript` and `Store` intact.
   - `TransformInput`: modifies only the outgoing `Request.Input` sent to `Endpoint.Respond`; verifies `a.Transcript()`, `Store` replay, `repairPending`, and durable `recoverToolCalls` remain identical and unmutated; verifies nil is no-op, non-cancellation errors / empty returns fail open with a notice, retry attempts each invoke `TransformInput`, and cancellation inside `TransformInput` returns `ctx.Err()` without consuming `turnSearchBudget`.
   - `AfterTurn`: fires post-flush on both non-durable (`endTurn`) and durable (`runDurableTurn`) turns (asserting the JSONL file on disk already contains `turn_end` / flushed items when `AfterTurn` runs); receives a host context cancelled on `ServeCommands` shutdown on both durable and non-durable paths (including `ReasonAborted`); does not fire on idempotent replay of an already-settled durable turn or failed `turn_end` commit; panic in `AfterTurn` does not crash the agent loop.
2. Unit tests in `internal/wsagent/`:
   - `StartSpec` -> `startWerkLoopConfigured` -> `werk.Config.SummarizeCompaction` wiring invokes the fake `EphemeralPool` with the `capSummaryRoute`-capped `compaction-summary` target when `compaction.summary_mode == "pooled"`, and skips the pool (falling back to `werk` self-summary) when `compaction.summary_mode == "self"` or pool/stage is unwired or `spec.Ephemeral == true`.
   - Pool execution failure (error / invalid JSON / schema violation / slow pool exceeding bounded werk timeout) logs classification and falls back cleanly to `werk`'s `Endpoint.Respond` (`compactModelProse`) before the compaction watchdog fires.
   - Concurrent `loadCompactionSummary` refresh + `werkCompactionSummarizer` invocation passes under `-race`.
3. Remote test run on `w5090`:
   - `go test -race -count=1 ./internal/werk ./internal/wsagent`
   - `go test -count=1 -short ./internal/wstestutil` (AST `TestTestwaitRatchet`)
   - `GOOS=windows go vet ./internal/werk ./internal/wsagent`


### Result (991a2dde0) - 2026-12-04

Implemented Phase 1 in 991a2dde0828b45c456ff323a8658192c6628112.

- Added optional SummarizeCompaction, TransformInput, and AfterTurn contracts. Pooled summaries are validated, scrubbed and bounded; invalid or unavailable results fall back to primary-model prose, while cancellation preserves the transcript and recovery log.
- Request projection runs outside the mutex once per attempt before search reservation and affects only outgoing requests. Turn observation runs after successful flush/commit and turn-end delivery with host context; duplicate durable replay and failed flushes skip it, and hook panics cannot stop queued turns.
- Durable werk launches inject the pooled adapter; ephemeral launches exclude it. The adapter reads independent immutable atomic cache snapshots, locked records and thread-safe slot state, using the existing capped summary route, loaded state, mail projection, schema, attribution and outcome classification.
- Added focused tests covering callback success/fallback/cancellation, secret bounds, explicit summaries, non-destructive replay and pending/durable tool recovery, flush ordering, abort/shutdown, replay/panic behavior, real Runner-to-werk wiring, ceiling enforcement, ephemeral exclusion, pool failures/timeouts, concurrent cache refresh and zero counted callback file operations.

Decisions:

- Bound the entire pooled attempt to 30s + 3m in addition to its per-phase budgets: pool startup/queueing has a separate budget, so the aggregate deadline preserves the ticket's fallback headroom inside the 10-minute command watchdog.
- Clone cache maps when publishing the atomic snapshot, keeping later actor-owned mutations independent.
- Keep callback I/O measurement on an unstarted runner. A live runner can still write reports and scan inboxes after its turn settles; concurrent refresh coverage remains on the real runner.
- T0 remains unchanged: all additions are in-process Go contracts; storeVersion, JSONL, MCP, manifests and shared-store formats are unchanged. External harness behavior is preserved.

Verification (all Go execution on w5090):

- Final command:
  `go test -race -count=1 -run "Test(SummarizeCompaction|TransformInput|AfterTurn|Werk|PooledSummary|Checkpoint|DurableTurn|Loop)" ./internal/werk ./internal/wsagent`
  Exact output:
  ```text
  ok  	github.com/kang-sw/devenv/internal/werk	2.441s
  ok  	github.com/kang-sw/devenv/internal/wsagent	21.445s
  ```
- `go test -count=1 -short ./internal/wstestutil` (includes TestTestwaitRatchet):
  ```text
  ok  	github.com/kang-sw/devenv/internal/wstestutil	4.277s
  ```
- `GOOS=windows go vet ./internal/werk ./internal/wsagent`: no diagnostics; chained remote command exited 0.
- Broader race run once:
  `go test -race -count=1 -skip "^TestCommonCodeHasNoHarnessNameBranch$" ./internal/werk ./internal/wsagent`.
  Werk passed in 8.848s. Wsagent failed in 405.347s solely on the new process-global I/O assertion observing eight background-runner operations; no data-race reports or other failures appeared in the full 131728-byte output. The fixture was isolated and affected final race checks above passed. The named known develop baseline test was excluded as instructed; the broad suite was not rerun after the test-only isolation fix.
- Earlier focused iterations corrected missing fixture authority and an ephemeral-store expectation: ephemeral stores already refuse compaction before any model call. Production validation and recovery guards were preserved.
- Initial remote launch stopped before Go execution on a transient sys_lock Windows state-file rename access denial; retry reached Go.
- `git diff --check`: exit 0. LF audit: 13 implementation files, zero CRLF violations.
- Independent code-review-lite, fresh reviewer id:frustrateclappergnatpunk: clean, no actionable findings. Artifact:
  `C:\Users\user\.cache\ws@kang-sw-devenv\proj\de04b4ac@c5626956\review-paths\36014057-01-findings.md`.
  Full artifact read; review covered all 13 changed files and surrounding contracts. Static review did not rerun Go commands.

Unresolved: none.

Omitted: no linked visual reference exists; no live-provider/account-slot credential exercise; no final broad-suite rerun after the fixture-only repair. L0/L1/L2 memory policy, LTM persistence and JSONL indexing remain deferred to the related research ticket. No local Go tests, merge, push or release.

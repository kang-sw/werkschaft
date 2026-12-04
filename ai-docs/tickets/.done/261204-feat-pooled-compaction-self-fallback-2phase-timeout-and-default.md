---
title: "pooled 컴팩션 요약: 자기 튜플 폴백, 2단계 타임아웃, 기본값 pooled 전환"
related:
  261201-feat-ws-compact-pooled-summarizer-and-restore-dedup: origin of pooled summarization; this ticket supersedes its (1931) self-default and (1932) 60-second deadline
  261204-chore-raise-lead-compaction-defaults-200k-300k: concurrent compaction-default change in the same wsconfig defaults table; no ordering dependency
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 47a8e7b32bb1bd91
sage-review-completeness-reviewed: 47a8e7b32bb1bd91
completed: 2026-12-04
---

# Pooled compaction summary: self-tuple fallback, 2-phase timeout, and pooled default

## Background

`compaction.summary_mode = pooled` (landed by
261201-feat-ws-compact-pooled-summarizer-and-restore-dedup) runs the
`compaction-summary` role as one EphemeralPool PureOneShot call off the conv
loop (`startPooledRotation`, search `func (c *conv) startPooledRotation` in
`internal/wsagent/pooled_compaction.go`). Today:

- Any failure of that one call (start failure, timeout, turn error, malformed
  or schema-violating JSON) drops straight to mechanical rotation: a lead gets a
  dialog-only checkpoint (pooled mode sets `req.lead = emptyWorkerSummary()` and
  skips Stage 1, search `c.wsManagedLeadCompaction() && c.pooledSummaryEnabled()`
  in `compaction.go`), a worker gets `wscompact.BuildWorkerFallbackSummary`.
  The error is discarded (`if callErr == nil && ctx.Err() == nil` in
  `startPooledRotation`), so the rotation caller records neither its fallback
  decision nor a later `parsePooledSummary` rejection; execution failures are
  already recorded by `EphemeralCallLog`
  (`agents-plugin-tool/internal/wsagent/pooled_compaction.go#L324-L338`,
  `agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L585-L654`).
- The caller wraps the whole call in `context.WithTimeout(...,
  compactionSummaryTimeout)` (60s). `EphemeralPool.Execute` merges that context
  into both its startup context (`p.startupTimeout`, default 2 minutes) and its
  turn context (`req.Timeout`), so the outer 60s caps cold slot startup plus
  inference together and overrides both pool budgets. A large summary on a
  reasoning model can need longer than 60s of inference (owner-reported; no
  latency measurement in the tree).
- `self` is the builtin default (`ItemCompactionSummaryMode:
  CompactionSummarySelf` in `internal/wsconfig/compaction.go`). The owner now
  wants pooled summarization by default.

This ticket adds one ephemeral fallback attempt on the session's own model
tuple, replaces the 60s total deadline with an opt-in per-attempt 2-phase
timeout, makes user Interrupt cancel an in-flight pooled summary, surfaces the
failure chain, and flips the builtin default to `pooled` - with an explicit
safety rule so sessions without a usable pool keep today's `self` behavior.

## Decisions

- Owner `(2156)=a`: when the primary `compaction-summary` ephemeral call fails
  under `compaction.summary_mode = pooled`, make exactly one more ephemeral
  attempt on the session's own `{harness, model, effort, provider, account
  slot}` tuple, bypassing `capSummaryRoute` (the session's own model/tier is
  allowed even when it exceeds the summary tier ceiling). Canonicalize both
  tuples and skip the retry when the fallback tuple equals the failed primary
  tuple. If the fallback also fails (or is skipped), fall through to the
  existing mechanical rotation (lead dialog-only checkpoint / worker
  `BuildWorkerFallbackSummary`). Rejected: an inline Stage-1 self-steer
  fallback on the live holder - it re-enters the turn machinery on a session
  whose context is already at the compaction threshold, and the owner chose
  the ephemeral path.
- Owner `(2157)=b`: the self-tuple fallback applies to both leads and workers.
- Owner `(2158)=b`: replace the single 60s total deadline with an opt-in
  per-request 2-phase timeout on `EphemeralRequest`, applied per attempt:
  Phase 1 (response start) 30s from prompt send until the first turn-scoped
  backend event; Phase 2 (inference completion) 600s total turn budget once
  Phase 1 is satisfied. Other `EphemeralPool` callers keep their current
  timeouts (the new fields default to zero = today's single `Timeout`).
  Cold/queued slot startup stays bounded by the pool's own
  `startupTimeout` (default 2 minutes), not by Phase 1; the caller's outer
  60s `context.WithTimeout` is removed so it no longer overrides the pool
  budgets. Rejected: lowering `DefaultEphemeralStartupTimeout` to 30s - breaks
  Windows/V3 cold starts.
- Owner `(2159)=a`: built-in behavior under `compaction.summary_mode =
  pooled`; no new config key.
- Owner directive 2026-12-04 12:07 KST: the builtin default of
  `compaction.summary_mode` changes from `self` to `pooled` in this ticket.
  This supersedes `(1931)=c`'s "self stays the default" in
  261201-feat-ws-compact-pooled-summarizer-and-restore-dedup. Explicit
  `self` settings at any scope keep working unchanged.
- `(2175)` Effective pooled mode (technical): `pooledSummaryEnabled()`
  becomes true only when the configured mode is `pooled` AND the summary
  wiring is usable for this session: `Pool != nil`, a non-empty
  `Stage.SystemPrompt` and `Stage.Schema`, and at least one launchable tuple
  for the session's backend (the routed primary target in the summary cache,
  or the self tuple whose runtime harness `Pool.SupportsHarness`). Otherwise
  the session behaves exactly as `self`: Stage-1 self-steer stays on and
  `gatesAutoNativeFallback` keeps its `self` semantics. Effective over
  configured - today the configured flag alone disables Stage 1 even when no
  pool target exists (`loadCompactionSummary` sets `cache.mode[h]` from config
  only), which under the new default would silently turn every unwired
  standalone/test session's lead compaction into a dialog-only checkpoint.
  The check is computed in `loadCompactionSummary` from in-memory state (no
  added I/O). It covers all three `pooledSummaryEnabled()` call sites
  (Stage-1 skip, `gatesAutoNativeFallback`, `startPooledRotation` entry);
  the gate is keyed per `(2182)`.
- `(2181)` Missing primary target (technical): when effective pooled mode
  holds but the summary cache has no routed primary target for the rotation's
  harness/ceiling, the self tuple runs as the only attempt (logged as primary
  `unavailable`), subject to `(2177)` eligibility; no self tuple either →
  mechanical rotation. Self-only attempt over returning before any Execute as
  today - `(2175)` already counts a launchable self tuple as making pooled
  mode effective, so a session must never skip Stage 1 for pooled mode and
  then make no pool attempt. Known exception: a SwitchHarness rotation whose
  destination has neither a primary target nor a usable self tuple (`(2182)`)
  still ends dialog-only, as a missing target does today.
- `(2182)` Source vs destination keying (technical): the configured-mode part
  of the gate stays keyed on the source `c.rec.Backend` at all three call
  sites (as today); the usability part is evaluated on the harness the
  rotation summarizes for - the destination for a SwitchHarness rotation
  (`req.target != nil`: destination primary target or destination self
  tuple), the source otherwise. A switch whose destination has neither falls
  to mechanical rotation, as a missing target does today. Over re-keying the
  configured mode to the destination - the Stage-1 and native-fallback
  decisions run on the live source holder before any switch is known, and the
  current gate's source keying is the tested behavior.
- `(2183)` Self-tuple account slot (technical): the self tuple's slot is empty
  whenever its runtime harness is not `wscred.SupportedSlotHarness` (e.g.
  Werk), mirroring `summaryAccountSlot`'s cross-harness branch; otherwise it
  is `summaryAccountSlot(req, selfHarness)`. Equality in `(2176)` compares this
  canonical slot. Over passing the same-destination `default` through - the
  pool rejects any non-empty slot on an unsupported harness
  (`ephemeral_pool.go#L978-L985`), which would turn every Werk fallback into a
  guaranteed start failure.
- `(2176)` Self tuple canonicalization (technical): the self tuple is
  `{TierRuntimeHarness(Record.Backend), Record.Model, Record.Effort,
  Record.Provider, summaryAccountSlot(req, selfHarness)}` with each string
  trimmed; for a SwitchHarness rotation (`req.target != nil`) the destination
  backend/model/effort/provider replace the record's. Empty model/effort are
  passed through empty (no guessing); backend behavior differs: Claude omits
  those flags, ACP keeps session defaults, and Werk rejects an empty model
  (`agents-plugin-tool/internal/wsagent/claude.go#L325-L330`,
  `agents-plugin-tool/internal/wsagent/acp_process.go#L198-L217`,
  `agents-plugin-tool/internal/wsagent/werk_loop.go#L154-L157`).
  Equality with the primary uses `slotKeyFor` minus `systemPrompt`/`mode`
  (both identical by construction): harness, model, effort, provider, and
  normalized account slot. A recorded model string is not substituted; the
  attempt runs with the recorded value and a launch failure counts as the
  fallback's failure. ACP's reported display model is separate from
  `Record.Model` and is published only on the live host
  (`agents-plugin-tool/internal/wsagent/acp_mapper.go#L757-L767`,
  `agents-plugin-tool/internal/wsagent/runner_events.go#L243-L247`).
  Self harness not supported by the pool → fallback skipped, reason
  `unsupported_harness`. Over re-resolving the session through Tier Routing -
  routing has no unique reverse model→tier mapping (`(1946)` in the origin
  ticket) and the owner asked for the session's own tuple.
- `(2177)` Retry eligibility (technical): the fallback attempt runs only after
  a primary failure that is not a cancellation. It is skipped unconditionally
  when the summary context was canceled (user Interrupt, Stop, conversation
  close, runner quit), when `c.summaryPending` no longer points at this
  rotation (superseded), or when the tuples are equal. The summary goroutine
  never reads loop-owned `c.summaryPending` directly: supersede reaches it as
  context cancellation (`cancelSummaryRotation` cancels the old context) or
  through a `c.do` check. Primary failures that
  do retry: start failure, Phase-1 or Phase-2 timeout, turn error / model
  failure, invalid JSON, schema violation, and a reply `parsePooledSummary`
  rejects (oversize or empty). Over retrying only on transport errors - a
  malformed summary from a small model is the most likely primary failure and
  the session's own model is the natural repair.
- `(2178)` Phase-1 disarm trigger (technical): Phase 1 is satisfied by the
  first post-Send event carrying turn activity - `TurnStart`, `ModelContent`,
  a `Live` event of any kind other than `KindStatus` (reply, reasoning, tool,
  and similar), a `Retry`, or a terminal (`TurnEnd`/`Fatal`, which ends the
  attempt anyway). Pure metadata events (`Harness` report, `SessionID`-only),
  `Live` `KindStatus` events (codex `account/rateLimits/updated`, ACP
  `usage_update`, Pi/Werk status: account- or usage-level, not turn-scoped),
  bare `TokenUsages`, and `LineEnd` markers do not disarm it: they can come from slot startup/reset or independent status traffic,
  and `drainPendingEvents` supplies no turn-identity fence against late ones
  (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L884-L907`,
  `agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L1049-L1080`).
  A generic event-field classifier in the pool, over per-harness
  "turn started" matching - no mapper coupling. Per harness: codex
  `turn/started` → `TurnStart`; Pi `agent_start` → `TurnStart`; Werk
  → `TurnStart` (`werk_mapper.go#L86-L88`); ACP/AgY first
  message/thought/tool content → `TurnStart` (thought content streams while
  reasoning). Claude's ephemeral launch currently lacks
  `--include-partial-messages`, so its only pre-reply event is the init
  (`Harness`, excluded) and a long thinking phase would trip Phase 1: the
  Claude ephemeral launch adds `--include-partial-messages`, whose
  `stream_event` lines (from `message_start` on) a non-lead mapper maps to
  bare `ModelContent` (`claude_events.go#L189-L196`), which `runTurn` already
  ignores for reply assembly. Over relying on a per-turn init - whether Claude
  re-emits init each warm turn is unverified, and init is metadata.
  Phase 2 (owner `(2158)`): the 600s inference budget starts when Phase 1 is
  satisfied, so one attempt is bounded by 30s + 600s of turn time.
- `(2184)` Blocked Send (technical): the Phase-1 clock starts when `Send` is
  invoked. When a request sets the response-start budget, `runTurn` runs
  `Send` so that its return is selected against the Phase-1 timer and the
  caller context; expiry or cancellation while `Send` is still blocked is a
  Phase-1 timeout / cancellation handled through the existing timed-out
  hand-off (`reclaimTurn`, which resets or closes the process before the slot
  serves another call). The slot gate is not released until the `Send`
  goroutine has returned; when `Send` never returned before the cut, the
  recovery closes the process rather than interrupting and resetting it (the
  prompt may be undelivered, so no `TurnEnd` is guaranteed, and a late
  delivery must not leak a stale reply to the next caller). Requests without
  the new fields keep today's synchronous `Send`. Over counting from `Send` return - codex and Pi `Send`
  wait on transport calls with their own background contexts
  (`codex.go#L269-L275`, `pirpc_process.go#L283-L320`), so a wedged
  transport would otherwise hold the summary unbounded.
- `(2179)` Interrupt during a pooled summary (technical): `Runner.Interrupt`
  (via `checkInterrupt` → `cancelTurn`) currently returns early when no model
  turn is open, so an in-flight pooled summary (no `c.turn`) keeps holding the
  inbox for up to its full budget. Interrupt with `c.summaryPending != nil`
  sets `c.summaryPending = nil` first (so the late re-entry closure's
  `c.summaryPending != p` guard drops it and `p.done` is never closed twice),
  then cancels the summary context (skipping any fallback attempt) and
  finishes that rotation as a failure with a cancellation error through
  `p.finish(err, true)` - not `abortRotation`'s callback-less
  `finish(context.Canceled, false)` - so every caller-registered `after`
  handler runs its failure branch: `deferCompactRotation` (req.err,
  CompactFailed live event, lastErr, a worker's `PendingCompaction` cleared),
  quota-slot failover's `finishEndedTurn`, slot-2b recovery's `endTurn`, and
  `holdPendingProcessStart`'s `settleTurn(TurnFailed)`. Then restore idle as
  `startPooledRotation`'s completion does: clear `compactCommand`/
  `compactResume`/`compactResumeInternal`/`compactOrigin`, `releaseHeld`,
  publish compaction state, `armIdle`, and settle lead idle. The hook lives in
  `checkInterrupt` (or `Runner.Interrupt`), not `cancelTurn`, so forced
  worktree release keeps its current behavior. The rotation is logged
  `aborted`. The old holder stays live; the next threshold check may compact
  again. Over the callback-less abort Stop/close use - those are safe only
  because the process is going away; under Interrupt the conv keeps running,
  and skipping the handlers would leave a worker turn unsettled (its parent
  never gets a report), a stale `PendingCompaction`, or a dashboard stuck in
  "compacting". Over falling through to mechanical rotation on Interrupt -
  Interrupt means "stop what is running and give me control", and swapping
  the session underneath that request is surprising.
- `(2180)` Observability (technical), with `(2185)` placement: each pooled
  rotation reports one line per step: primary outcome with phase/class
  (`unavailable` / `phase1_timeout` / `phase2_timeout` / `start_failed` /
  `turn_failed` / `invalid_json` / `schema_violation` / `rejected_summary` /
  `canceled`), the fallback decision (`attempted` or `skipped:<reason>` with
  reasons `same_tuple` / `canceled` / `superseded` / `unsupported_harness` /
  `no_self_tuple`), and the final outcome (`pooled` / `self_fallback` /
  `mechanical` / `aborted`). `aborted` covers cancel, supersede, close, and
  quit; an aborted rotation is never reported as `mechanical`. The fallback
  call's `EphemeralAttribution.Role` is `compaction-self-fallback` so the pool
  call log distinguishes it. No new file, store, tracker event, or status
  field. Over a new conv status field - status shape is a cross-version
  surface.
- `(2185)` Where the steps go (technical): per-attempt facts stay in the
  existing `EphemeralCallLog` (one terminal record per `Execute`, unchanged
  shape; the Phase-1/Phase-2 distinction rides in the existing error
  code/text). Rotation-level lines (fallback decision, `rejected_summary`
  for a reply the call log recorded as succeeded, final outcome) go to the
  existing `c.r.opts.Log` writer, emitted from the off-loop summary goroutine
  or the re-entry closure, never from an interactive request path. Over
  adding a rotation-step append interface to `EphemeralCallLog` /
  `SupervisorPool` - the log is attempt-oriented and has no such interface
  (`ephemeral_log.go#L304-L335`, `supervisor.go#L63-L67`); the dashboard
  call view still shows every attempt, and the daemon log carries the chain
  (`runner.go#L235-L236`, `ephemeral_pool.go#L400-L402`).
- Compatibility target: T0 (transparent, patch-safe). The default flip changes
  only the builtin value; the stored key, its allowed values, and every
  explicit-scope value read by `Resolver.Compaction` are unchanged, so old and
  new binaries read each other's config identically and an older binary with
  no stored value keeps its own builtin `self`. `EphemeralRequest` gains
  in-process fields only (no wire, store, or MCP surface).

### Source verification (2026-12-04)

Source paths in this subsection are relative to `agents-plugin-tool/`.
These describe the current tree; Phase 1 behavior remains to be implemented.

- **Effective mode and wiring:** `loadCompactionSummary` sets configured
  mode before checking Pool/Stage, and only caches primary targets whose
  runtime harness is supported (`internal/wsagent/pooled_compaction.go#L45-L80`).
  `SupportsHarness` checks backend registration, including builtin fallback;
  it does not validate a model, credentials, or launch success
  (`internal/wsagent/ephemeral_pool.go#L321-L342`).
  A resource-load failure only logs and leaves summary wiring unset
  (`cmd/ws-mcp/dashboard.go#L275-L279`).
  There are exactly three production callers of `pooledSummaryEnabled()`:
  Stage-1 skip (`internal/wsagent/compaction.go#L1077-L1082`),
  automatic native-fallback gating
  (`internal/wsagent/compaction_fallback.go#L41-L46`), and the rotation entry
  (`internal/wsagent/pooled_compaction.go#L274-L291`);
  (2175) must cover all three. The predicate currently reads the source
  `c.rec.Backend`, while rotation selects the destination backend and source
  tier ceiling; a missing primary target returns before any Execute call
  (`internal/wsagent/pooled_compaction.go#L116-L116`,
  `internal/wsagent/pooled_compaction.go#L278-L291`).
- **Self inputs and slots:** records start from the resolved profile's
  backend/provider/model/effort, then apply explicit lead/spawn selections
  (`internal/wsagent/runner_create.go#L339-L382`,
  `internal/wsagent/spawn.go#L134-L147`); ordinary launch passes those values
  to StartSpec (`internal/wsagent/runner_process.go#L254-L263`).
  SwitchHarness resolves omitted selections against the destination profile
  and captures all four destination fields on `req.target`
  (`internal/wsagent/harness_switch.go#L117-L128`,
  `internal/wsagent/harness_switch.go#L169-L180`).
  `TierRuntimeHarness` maps stored `pi` to `werk`; the live Pi RPC backend
  is `pi-rpc` (`internal/wsagent/retired_pi_tiers.go#L13-L21`,
  `internal/wsagent/pirpc.go#L99-L103`).
  For a switch or cross-harness route, `summaryAccountSlot` peeks the routed
  harness's effective/active slot. For the same destination without a switch,
  precedence is targetSlotID, pending slot, recorded slot
  (`internal/wsagent/pooled_compaction.go#L118-L141`).
  `slotKeyFor` trims harness/model/effort/provider/system prompt and normalizes
  a non-empty slot; an empty slot remains empty. By contrast,
  `NormalizeAccountSlotID("")` returns `default`
  (`internal/wsagent/ephemeral_pool.go#L119-L132`,
  `internal/wscred/account_slots.go#L165-L172`).
  The same-destination path can therefore yield `default` for Werk, while
  pool startup rejects a non-empty slot on a harness outside
  codex/claude/pi-rpc/agy
  (`internal/wscred/account_slots.go#L155-L158`,
  `internal/wsagent/ephemeral_pool.go#L978-L985`).
- **Timeout boundary:** startup/queue/reset uses `readyCtx`; only after that
  is canceled does Execute derive `callCtx` from the original caller context
  (`internal/wsagent/ephemeral_pool.go#L485-L501`,
  `internal/wsagent/ephemeral_pool.go#L535-L584`,
  `internal/wsagent/ephemeral_pool.go#L766-L780`).
  `startSlot` gives the resident backend the pool lifetime context and closes
  a late-started process after startup cancellation
  (`internal/wsagent/ephemeral_pool.go#L968-L1044`).
  The pooled caller supplies both an outer 60s deadline and Timeout=60s
  (`internal/wsagent/pooled_compaction.go#L303-L328`), so the outer deadline
  caps queue/startup/inference together. `runTurn` calls Send synchronously
  before entering its event/cancellation select
  (`internal/wsagent/ephemeral_pool.go#L1048-L1080`).
  Codex and Pi Send wait for transport calls with their own background
  contexts (`internal/wsagent/codex.go#L269-L275`,
  `internal/wsagent/codex.go#L687-L707`,
  `internal/wsagent/pirpc_process.go#L283-L320`).
- **Harness signals:** Claude ephemeral launch uses stream-json, verbose,
  empty setting sources, strict MCP, no tools/session persistence, Skill
  disallowed, optional inline system prompt/model/effort; it lacks
  `--include-partial-messages` and clears Lead/SessionState
  (`internal/wsagent/claude.go#L296-L332`,
  `internal/wsagent/claude.go#L628-L638`).
  A received init maps Harness then optional SessionID, without TurnStart;
  session_state_changed is ignored here; a received stream_event maps
  ModelContent (`internal/wsagent/claude_events.go#L77-L111`,
  `internal/wsagent/claude_events.go#L189-L196`,
  `internal/wsagent/claude_protocol.go#L154-L160`).
  Codex turn/started maps TurnStart, while thread status can emit separately
  (`internal/wsagent/codex_mapper.go#L317-L335`).
  Pi agent_start maps TurnStart/HarnessRunning, turn_start maps nothing
  (`internal/wsagent/pirpc_mapper.go#L288-L304`).
  ACP/AgY first message/thought/tool content opens TurnStart; usage/settings
  and generic session/update activity can precede content
  (`internal/wsagent/acp_mapper_turn.go#L17-L34`,
  `internal/wsagent/acp_mapper_turn.go#L160-L278`,
  `internal/wsagent/acp_mapper.go#L448-L465`).
  LineEnd requires seq > 0; direct ephemeral process input uses seq=0, so
  that holder-line marker supplies no early signal here
  (`internal/wsagent/stream.go#L130-L145`,
  `internal/wsagent/stream.go#L254`, `internal/wsagent/stream.go#L312-L313`).
  These are mapping rules, not runtime proof of which event arrives first
  after a warm Send, whether Claude emits init every turn, or an early event
  within 30s on every supported backend.
- **Abort and inbox:** Interrupt reaches checkInterrupt/cancelTurn, which
  ignores summaryPending and returns when no turn/process is present
  (`internal/wsagent/runner_operations.go#L266-L292`,
  `internal/wsagent/runner_events_process.go#L494-L529`).
  Stop reaches stopProcess, cancels the summary and clears compaction flags
  (`internal/wsagent/runner_operations.go#L295-L308`,
  `internal/wsagent/runner_events_process.go#L260-L286`).
  cancelSummaryRotation alone only clears pending identity, cancels and
  aborts without delivery callbacks
  (`internal/wsagent/pooled_compaction.go#L187-L210`).
  compactIdle holds inbox reads on pending OR compactCommand, so clearing
  only pending is insufficient (`internal/wsagent/compaction.go#L971-L983`,
  `internal/wsagent/runner_conv_input.go#L465-L484`).
  Native supersession separately resets command/resume flags and origin
  (`internal/wsagent/runner_events.go#L86-L94`,
  `internal/wsagent/compaction.go#L2250-L2258`).
  Normal summary completion releases held input and settles alarm/lead idle
  (`internal/wsagent/pooled_compaction.go#L339-L375`).
- **Existing observations:** EphemeralCallLog already retains attempt status,
  role/tier/session, timestamps, usage, redacted request/output/error and
  error code; timeout currently uses `timeout`, cancellation `cancelled`
  (`internal/wsagent/ephemeral_log.go#L22-L118`).
  Execute logs start/turn/timeout/JSON/schema failures before returning
  (`internal/wsagent/ephemeral_pool.go#L535-L565`,
  `internal/wsagent/ephemeral_pool.go#L585-L654`).
  A later parsePooledSummary rejection can leave that attempt marked
  succeeded (`internal/wsagent/pooled_compaction.go#L229-L257`,
  `internal/wsagent/pooled_compaction.go#L324-L338`).
  The caller currently labels its primary attempt `Role: "compaction"`
  (`internal/wsagent/pooled_compaction.go#L329-L333`).
  opts.Log is an io.Writer defaulting to io.Discard; the dashboard's
  ephemeral view reads Pool.CallLog, not that writer
  (`internal/wsagent/runner.go#L235-L236`,
  `internal/wsagent/runner_startup.go#L34-L35`,
  `cmd/ws-mcp/dashboard.go#L389`,
  `internal/wsdashboard/ephemeral_calls.go#L93-L108`).
  The existing log has one terminal outcome per Execute, no rotation-step
  append interface on SupervisorPool
  (`internal/wsagent/supervisor.go#L63-L67`,
  `internal/wsagent/ephemeral_log.go#L304-L335`).
- **Existing timeout assertions:** removing compactionSummaryTimeout also
  requires updating TestPooledSummaryFormattingReadsNoFiles' 60s assertion
  (`internal/wsagent/pooled_compaction_test.go#L76-L96`) and the controlled
  summary pool's mandatory outer deadline check
  (`internal/wsagent/ws_managed_compaction_test.go#L1731-L1755`).

- **Default surfaces and locales:** the core definition/default is
  `internal/wsconfig/compaction.go#L25-L38`; the core registry entry and
  allowed self/pooled values are constructed in
  `internal/mcp/compaction.go#L45-L65`.
  Builtin registry defaults are copied from CompactionDefaults
  (`internal/mcp/server_config.go#L61-L63`).
  Settings catalog metadata declares the choice at
  `internal/wsdashboard/assets/dashboard-settings-catalog.json#L42`;
  the UI renders `entry.default`/`entry.value` and enum choices rather than
  a summary-mode literal or placeholder
  (`internal/wsdashboard/assets/dashboard-settings-rows.js#L446-L481`,
  `internal/wsdashboard/assets/dashboard-settings-rows.js#L583-L589`).
  Onboarding alone has an explicit fallback `self`
  (`internal/wsdashboard/assets/dashboard-onboarding-advanced.js#L409-L420`).
  All 11 locale descriptions explicitly name self as default:
  `internal/wsi18n/tables/de.json#L3020`,
  `internal/wsi18n/tables/en.json#L3020`,
  `internal/wsi18n/tables/es.json#L3020`,
  `internal/wsi18n/tables/fr.json#L3020`,
  `internal/wsi18n/tables/it.json#L3020`,
  `internal/wsi18n/tables/ja.json#L3020`,
  `internal/wsi18n/tables/ko.json#L3020`,
  `internal/wsi18n/tables/pt-BR.json#L3020`,
  `internal/wsi18n/tables/ru.json#L3020`,
  `internal/wsi18n/tables/zh-Hans.json#L3020`,
  `internal/wsi18n/tables/zh-Hant.json#L3020`.
  Their onboarding summary-mode descriptions at line 1668 describe both
  choices without naming a default.
  `rg -n 'compaction.summary_mode' agents-plugin-wsflow/*config-manifest.json agents-plugin-tool/internal/mcp/testdata/settings-description-digests.json`
  returns no matches: this is a core key, not an adapter-manifest key.
  TestSettingsDescriptionsMatchTheLocaleReviewFixture hashes only the three
  adapter manifests, with regeneration via
  `WS_REGEN_SETTINGS_DESCRIPTION_DIGESTS=1 go test ./internal/mcp -run TestSettingsDescriptionsMatchTheLocaleReviewFixture -count=1`
  from the package root on w5090 if those descriptions change
  (`internal/mcp/settings_description_digest_test.go#L14-L49`,
  `internal/mcp/settings_description_digest_test.go#L58-L96`).
  TestTransferPortabilityInventoryAudit lists the key as compaction/portable,
  without a default assertion
  (`internal/mcp/config_transfer_audit_test.go#L15-L57`);
  TestShippedAdapterManifestsLoad checks adapter loading, not this builtin
  (`internal/mcp/config_manifest_test.go#L524-L543`).
  Direct self-default assertions are in TestCompactionSummaryModeLayerMajor
  (`internal/wsconfig/compaction_test.go#L196-L206`) and the core compaction
  registry test (`internal/mcp/compaction_test.go#L113-L115`).
- **Default-dependent tests:** preserve explicit self override cases in
  `internal/wsconfig/compaction_test.go#L213-L224` and
  TestPooledSummaryExplicitAndUnsupported
  (`internal/wsagent/ws_managed_compaction_test.go#L1921-L1956`).
  The JS onboarding sibling-preservation fixture explicitly supplies self;
  it does not assert the builtin or missing-snapshot fallback
  (`internal/wsdashboard/testdata/onboarding.test.cjs#L596-L626`).
  Settings IA browser coverage checks row presence only
  (`internal/wsdashboard/testdata/settings-ia-reorg.browser.cjs#L119`).
  Unwired Stage-1 regression anchors are
  TestHostedLeadModeCacheAndStage1AfterToggle
  (`internal/wsagent/ws_managed_compaction_test.go#L830-L886`),
  TestMCPRecoveryWaitsForAcceptedCompaction
  (`internal/wsagent/ws_managed_compaction_test.go#L953-L1000`),
  TestStage1NativeCutSatisfiesDashboardCompact
  (`internal/wsagent/ws_managed_compaction_test.go#L1002-L1041`),
  and the native-fallback suite built on newNativeFallbackLead
  (`internal/wsagent/compaction_fallback_test.go#L16-L38`,
  `internal/wsagent/compaction_fallback_test.go#L111-L159`).
  Their shared runner helper installs no summary wiring or summary-mode
  override (`internal/wsagent/ws_managed_compaction_test.go#L167-L216`).
  They must retain self behavior through effective-mode gating under the new
  pooled builtin. This source inventory establishes these regression anchors;
  it does not prove every indirect suite assumption or report tests run.

- **Directional T0 evidence:** relative to this pre-change tree, both versions
  retain the same self/pooled strings and generic scalar storage. Writers
  update only the selected Overrides key through the locked
  read/mutate/preserve writer
  (`internal/wsconfig/resolver.go#L337-L361`,
  `internal/wsconfig/config.go#L864-L881`,
  `internal/wsconfig/preserve.go#L14-L45`).
  Readers decode string overrides, and Resolver.Compaction checks
  session/project/repo/global values before the builtin
  (`internal/wsconfig/config.go#L35-L47`,
  `internal/wsconfig/config.go#L120-L124`,
  `internal/wsconfig/compaction.go#L114-L156`).
  Thus an explicit self/pooled value survives an older writer and new reopen;
  absence remains absence, resolving to each binary's own builtin, with no
  migration or recovery reconstruction required.
  The existing downgrade rewrite/reopen fixture covers actual pooled values
  using frozen pre-addition typed representations; it is not an installed-old
  binary execution
  (`internal/wsconfig/compaction_summary_compat_test.go#L27-L84`).
  Transfer classifies this key as portable and exports exact raw stored scopes,
  not synthetic builtin values; importing uses SetStoredOverride
  (`internal/wsconfigservice/transfer_portability.go#L50-L52`,
  `internal/wsconfigservice/transfer.go#L123-L148`,
  `internal/wsconfigservice/transfer.go#L513-L536`,
  `internal/wsconfigservice/transfer.go#L600-L622`,
  `internal/wsconfig/transfer.go#L120-L126`).
  This supports the ticket's T0 default-only config target under
  `ai-docs/manuals/release-compatibility.md`; implementation still must
  preserve the unchanged wire/store shapes and other callers' defaults.

## Constraints

- Read `ai-docs/manuals/release-compatibility.md`, `performance.md`,
  `testing.md`, and `config-settings-ui.md` (settings catalog and i18n
  description strings change) before editing; `dashboard-style.md` /
  `frontend-typescript.md` only if a frontend asset beyond string/default
  values changes.
- Performance: zero added file reads, writes, opens, or stats on the
  compaction/interactive path outside the pool lifecycle (same budget as the
  origin ticket). The self tuple, eligibility, and effective-mode checks are
  in-memory.
- Do not change other `EphemeralPool` callers' timeouts (companion, supervisor,
  display summary, or any other `Execute` caller): the 2-phase fields are
  opt-in and zero keeps today's single `Timeout` semantics.
- Do not change `DefaultEphemeralStartupTimeout` or
  `DefaultEphemeralTimeout`.
- An explicit `ws/compact` summary (`req.lead` non-empty) still wins and never
  runs the pool, as today.
- Local verification: no local `go test` or heavy build (V3 rule); run Go
  tests on w5090 per the worker notes, targeted packages first, broader once
  as the final gate.
- Out of scope: an inline Stage-1 self-steer fallback; any new config key;
  changing the `compaction-summary` role's routing or tier ceiling for the
  primary attempt.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 261203-feat-user-alarm-and-call-user (2026-12-04, commit 55fb1bc6d): "Separate compaction turns, nudges, resumes and pooled summary completions report daemon provenance without discarding pending real activity." — bearing: constrains
- 261201-feat-ws-ephemeral-pool-audit-ui (2026-12-01, commit 86737bca4): "Preserved all Phase 1/2 EphemeralPool audit behavior and wired compaction-summarizer caller attribution as specified in 261201-feat-ws-ephemeral-pool-audit-ui." — bearing: supports
- a7eb47405 (2026-12-01, commit): "Keep pooled-compaction root context fixed across cached target harnesses, including missing-ancestor fallback to the conversation's own harness" — bearing: constrains
- b89fd2f8b (2026-12-01, commit): "Keep late account-slot authentication and consumption authoritative; the summary acquisition uses an in-memory destination-slot peek." — bearing: constrains
- 41eacdcf2 (2026-11-30, commit): "Pending authenticated slots and pinned targetSlotID/slotOverrideRev requests require process replacement, including summary-capable processes and worker resume=false" — bearing: constrains
- 261127-feat-ws-harness-account-switcher-and-slot-continuity (2026-11-28, commit 97e7fedba): "Kept slot2aVerifyPending armed across async proc.Send() until the first post-resume TurnEnd settles in runner_events.go" — bearing: constrains
- 261124-feat-ws-managed-compaction (2026-11-25, commit ed23d0e0a): "Preserved (1539)=a (opt-in native default) and (119)=b (direct no-arg ws/compact bypasses Stage 1 steer straight to native /compact)." — bearing: constrains
- 261117-feat-ws-hosted-compaction-lifecycle (2026-11-19, commit c65451174): "Harness command, lifecycle and prompt-persistence facts stay on descriptors; common code does not branch on harness names." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/{pooled_compaction,ephemeral_pool,compaction,compaction_fallback,runner_operations,runner_events_process,claude}.go; internal/wsconfig/compaction.go; internal/wsdashboard/assets/; internal/wsi18n/tables/; internal/mcp/testdata/settings-description-digests.json |
| scope.surface | cross-module | wsagent shared pool and compaction state; wsconfig builtin; MCP/settings/onboarding/locales |
| scope.new_public_symbol | yes | new exported opt-in budget fields on EphemeralRequest; names deferred to implementer |
| scope.new_type_contract | yes | EphemeralRequest gains response-start and total-turn budget semantics, zero preserving Timeout |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/{ephemeral_pool_test,pooled_compaction_test,ws_managed_compaction_test,compaction_fallback_test}.go; internal/wsconfig/compaction_test.go; internal/mcp/config_transfer_audit_test.go; internal/wsdashboard/frontend-settings.test.js |
| complexity.reuse_points | confirmed | read Execute/runTurn/reclaimTurn, AcquireSpec/slotKeyFor, summaryAccountSlot, parsePooledSummary, pendingRotation/cancelSummaryRotation, EphemeralCallLog |
| complexity.side_effect_risk | high | shared pool timing and cancellation affect holder rotation, inbox holds and all existing callers |
| risk.correctness | high | retry cancellation, stale results and Interrupt cleanup must prevent duplicate rotation or a permanently held inbox |
| risk.fit | high | configured/effective source versus destination mode, backend-specific empty tuples and warm event causality need reconciliation |
| risk.test | high | fake clocks do not drive pool context deadlines; live harness first-event order and Claude warm init frequency remain unverified |
| risk.security_or_contract | moderate | preserve exact provider/account-slot and existing audit redaction plus T0 explicit-scope config preservation |

## Phases

### Phase 1: Self-tuple fallback, 2-phase timeout, interrupt cancel, pooled default

Implement, in one reviewable slice:

1. **2-phase timeout on `EphemeralRequest`** (`ephemeral_pool.go`): add
   opt-in fields for the response-start budget and the total turn budget
   (names at the implementer's discretion; zero = unused, today's single
   `Timeout` behavior). In `runTurn`, when the response-start budget is set,
   start the Phase-1 timer when `Send` is invoked and make a blocked `Send`
   cancelable per `(2184)`; the first turn-activity event per `(2178)`
   disarms it and starts the Phase-2 timer; expiry of either is a timeout
   outcome whose call-log error code (or text) distinguishes the phase so
   `(2180)` can report it. When the new fields are set, they replace the
   single `Timeout`/`p.defaultTimeout` turn cap for that call (a zero
   `req.Timeout` must not silently reimpose the 30s default). Timeouts keep
   the existing `reclaimTurn` hand-off. Startup/queue stays under
   `p.startupTimeout`.
2. **Claude early signal** per `(2178)`: the Claude ephemeral launch args add
   `--include-partial-messages`; other Claude ephemeral callers' replies are
   unchanged (the non-lead mapper emits only bare `ModelContent` for
   `stream_event`).
3. **Caller deadline** (`pooled_compaction.go`): delete
   `compactionSummaryTimeout` and the outer `context.WithTimeout`; use a
   cancelable context (cancel on runner quit, conv done, Interrupt, Stop,
   supersede) and pass Phase 1 = 30s, Phase 2 = 600s per attempt. Keep both
   budgets overridable by tests (package-level values or a runner/wiring
   seam), since pool deadlines run on real `context.WithTimeout`.
4. **Self-tuple fallback** per `(2156)`, `(2157)`, `(2176)`, `(2177)`,
   `(2181)`, `(2183)`: after a failed or unavailable primary (including a
   `parsePooledSummary` nil result), off the conv loop, build the self
   `AcquireSpec` (PureOneShot, same `SystemPrompt` and schema), check
   eligibility, and run one attempt with the same prompt and budgets. Its
   success feeds the same re-entry path as a primary success; its failure
   falls through to mechanical rotation exactly as today. The re-entry
   validity checks (`c.summaryPending == p`, closed/quitting, `c.proc`,
   `summaryTurnEpoch`) apply once, after the last attempt; the eligibility
   check before the second attempt also rechecks cancellation.
5. **Effective pooled mode** per `(2175)` and `(2182)` in
   `loadCompactionSummary` / `pooledSummaryEnabled` / `startPooledRotation`,
   covering the Stage-1 skip site, `gatesAutoNativeFallback`, and the
   rotation entry.
6. **Interrupt** per `(2179)`: route `Runner.Interrupt` to cancel a pending
   pooled summary and restore idle (inbox reads no longer held by
   `summaryPending` or `compactCommand`).
7. **Observability** per `(2180)` and `(2185)`.
8. **Default flip**: `ItemCompactionSummaryMode: CompactionSummaryPooled` in
   the wsconfig builtin defaults; onboarding advanced chapter `fallback:
   "pooled"`; the `js.settings.key.compaction.summary_mode.description` (and
   any onboarding string that names the default) in all 11 locale tables so
   "default" points at pooled; check the generated settings digest
   (`internal/mcp/testdata/settings-description-digests.json`), which derives
   from adapter-manifest descriptions rather than these locale strings or
   core builtin values; it needs no regeneration for this default-only change
   (`agents-plugin-tool/internal/mcp/settings_description_digest_test.go#L20-L49`);
   update every Go/JS test that asserts
   the builtin `self` default or relies on it implicitly (e.g. Stage-1
   self-steer tests in `internal/wsagent/` that run without wiring must keep
   passing through `(2175)`, not by pinning `self`).

Deferred: a per-harness tuning of the 30s/600s budgets; any UI surface for the
fallback chain beyond the existing ephemeral call view.

Verification (w5090, targeted `-run` first, `internal/wsagent`,
`internal/wsconfig`, `internal/wsdashboard`, `internal/mcp`; broader once at the
end), using the existing fake pool and runner clock seams; the pool's
`Now` hook drives timestamps/TTL, while its request deadlines use real
`context.WithTimeout`
(`agents-plugin-tool/internal/wsagent/ws_managed_compaction_test.go#L1731-L1769`,
`agents-plugin-tool/internal/wsagent/ephemeral_pool_test.go#L338-L372`,
`agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L766-L780`):

- Primary success → pooled summary used; no fallback call.
- Primary fails (each class in `(2177)`) → exactly one self-tuple call with
  `Role: compaction-self-fallback`; its success is used; its failure →
  mechanical rotation (lead dialog-only, worker fallback summary); one rotation
  total in every case.
- Self tuple equal to primary → no second call, log `skipped:same_tuple`.
- Self harness unsupported → no second call, `skipped:unsupported_harness`.
- No primary target but a launchable self tuple → exactly one self-tuple call
  (primary logged `unavailable`).
- Werk self tuple → empty account slot; the fallback is not rejected for a
  non-empty slot.
- SwitchHarness rotation → usability and self tuple come from the destination;
  configured mode from the source.
- A tuple above the summary ceiling is accepted for the fallback (capSummaryRoute
  bypassed).
- Cancel during primary (Interrupt, Stop, close, quit) → no fallback call; the
  rotation aborts (outcome `aborted`, not `mechanical`); the conv returns to
  idle with held inbox released and compaction flags cleared.
- Interrupt during a worker's post-turn threshold rotation and during a
  quota-failover rotation → the worker's turn settles and its parent receives
  a report; no stale `PendingCompaction`; the dashboard leaves "compacting".
  Forced worktree release (`cancelTurn` path) is unchanged.
- Phase 1: no turn-activity event within the budget after Send → timeout
  classified as phase 1; a metadata-only event (`Harness`/`SessionID`) or a
  `KindStatus`-only `Live` event does not disarm it; a blocked `Send` is cut
  at the Phase-1 budget and the slot is not reused until the `Send` goroutine
  returns (process closed); with the new fields set and `Timeout` zero, no
  30s default cap applies; an early
  activity event followed by a long silent turn is not cut at Phase 1; Phase 2
  cuts at its budget after the disarm. A slow cold start inside
  `startupTimeout` does not consume Phase 1. Other pool callers with only
  `Timeout` set behave as before (synchronous Send, single budget).
- Claude ephemeral launch args include `--include-partial-messages`; an
  existing Claude ephemeral caller's reply text is unchanged.
- Effective mode: configured `pooled` with no pool / empty stage / no
  launchable tuple → Stage-1 self-steer runs as under `self`, and
  `gatesAutoNativeFallback` keeps `self` semantics.
- Builtin default resolves to `pooled` at `ScopeBuiltin`; explicit `self` at
  any scope still wins.
- Per-harness Phase-1 trigger evidence (claude, codex, pi, werk, acp/agy) recorded
  in the Result: which first event each ephemeral slot emits after Send.
- Performance: the compaction path adds no file operations (assert or measure
  per `performance.md`).

### Result (5c1333ff1) - 2026-12-04

Landed in `0e46760ea..5c1333ff1` on `impl/develop/gas-gush-skied`, in four
commits: spine `61296ce14`, pool `c9e084c77`, compaction `ef458a565`, and
default `5c1333ff1`.

- **2-phase timeout** (`ephemeral_pool.go`):
  - New opt-in fields `EphemeralRequest.ResponseStartTimeout` and
    `InferenceTimeout`.
  - Sentinels `ErrResponseStartTimeout` and `ErrInferenceTimeout` wrap
    `context.DeadlineExceeded`. The call-log code stays `timeout`, and the
    error text names the phase. `ErrEphemeralStartFailed` is added through an
    `ephemeralStartError` wrapper that keeps the exact text and unwrap chain on
    every pre-Send return.
  - `deriveTurnContext` drops the `Timeout`/`p.defaultTimeout` cap when either
    phase budget is positive.
  - `runTurn` sends asynchronously in the opted-in mode and selects over Send
    completion, events, the phase timer, and ctx together.
  - `ephemeralTurnActivity` implements `(2178)`. A pool-local
    `newPhaseTimer` seam returns an `ephemeralPhaseTimer`.
  - A pending Send is closed and joined in `reclaimTurn` while the gate stays
    held: no interrupt, no reset, and a fresh successor process.
  - When both fields are zero, Send stays synchronous with the single budget.
  - An audit of 21 Execute caller files found no non-nil `==` comparisons and
    no concrete type assertions that the wrapper breaks.
- **Claude**: `claudeEphemeralArgs` adds `--include-partial-messages`. Final
  reply text is identical with and without partial messages.
- **Pooled compaction** (`pooled_compaction.go`):
  - `compactionSummaryTimeout` and the outer deadline are removed. The context
    is created with `context.WithCancelCause`: `errSummarySuperseded` and
    `errSummaryInterrupted` wrap `context.Canceled`, and Stop, close, and quit
    use a plain cancel.
  - Each attempt passes `pooledSummaryResponseStartBudget` (30s) and
    `pooledSummaryInferenceBudget` (600s) with `Timeout` 0. Both are package
    vars that tests override.
  - Attempt chain: the primary target, or `unavailable`, then exactly one
    eligible `summarySelfTuple` attempt with Role `compaction-self-fallback`.
    The self tuple bypasses `capSummaryRoute`.
  - Skip reasons are `canceled`, `superseded`, `no_self_tuple`,
    `unsupported_harness`, and `same_tuple`. Tuple identity is
    `summaryTupleKey`, the pool slot key without mode or prompt.
  - Re-entry is guarded once, after the last attempt.
  - `classifyPooledSummary` checks classes in this order: canceled,
    phase1_timeout, phase2_timeout, start_failed, invalid_json,
    schema_violation, turn_failed, rejected_summary.
  - `c.r.opts.Log` gets the lines `compaction summary primary`, `fallback`,
    `fallback result`, and `outcome`
    (pooled|self_fallback|mechanical|aborted).
  - `pooledSummaryEnabled(req)` implements the effective mode: it reads the
    configured mode from the source `c.rec.Backend`, then requires usable
    wiring (`cache.wired`) and, on the destination harness, a routed primary
    or self-harness support. All three call sites use it: the Stage-1 skip,
    `gatesAutoNativeFallback`, and `startPooledRotation`.
- **Interrupt** (`checkInterrupt`): after drained interrupt records, it clears
  `summaryPending`, cancels with `errSummaryInterrupted`, and runs
  `p.finish(err, true)` failure callbacks. It then clears the command, resume,
  and origin flags, settles the alarm boundary, releases held input, publishes
  state, and arms idle. `cancelTurn` and forced worktree release are unchanged.
- **Default**:
  - `CompactionDefaults[compaction.summary_mode] = pooled`.
  - The onboarding fallback is `pooled`.
  - All 11 locale `js.settings.key.compaction.summary_mode.description`
    strings name pooled as the default.
  - The onboarding strings at L1668 name no default and are unchanged.
  - Settings digest: no regeneration needed; its digest test passes.

Per-harness Phase-1 trigger evidence: the first activity event after Send,
from a real-mapper table test over recorded protocol lines in
`ephemeral_pool_test.go`. This shows mapping behavior only, not live backend
latency.

| Harness | First activity event after Send | Disarms Phase 1 |
|---|---|---|
| claude (ephemeral, non-lead mapper) | `stream_event` (`message_start`) → bare `ModelContent` | yes |
| codex | `turn/started` → `TurnStart` | yes |
| pi (rpc) | `agent_start` → `TurnStart` | yes |
| werk | `turn_start` → `TurnStart` | yes |
| acp / agy | `agent_message_chunk` / `agent_thought_chunk` / `tool_call` → `TurnStart` | yes |
| metadata only | Claude `init`, codex `account/rateLimits/updated`, ACP `usage_update`, Werk init, `Harness`/`SessionID`-only, `KindStatus` Live | no |

Overridable-budget test coverage:

- Pool:
  - Phase 1 with metadata-only events and `KindStatus` Live, which do not
    disarm.
  - Phase 2 silence cut after the disarm.
  - A stale Phase-1 fire after the disarm.
  - No default cap when phases are set and `Timeout` is 0.
  - Both phases zero keeps the legacy behavior.
  - A slow cold start inside `startupTimeout` does not consume Phase 1.
  - Blocked Send cut at Phase 1, at Phase 2, by caller cancel, and by pool
    close.
  - A same-key caller waits for the Send join and gets a fresh successor.
  - Start, error, and schema classifications.
- Compaction: tests override the package budget vars.
  - `TestPooledSummaryAttemptChain`: every primary class, then self success,
    or both failing to a mechanical rotation. Two attributed calls, the
    budgets passed, one rotation, and the fixed log chain.
  - `TestPooledSummaryFallbackEligibility`: primary success without a
    fallback, same tuple, unsupported self harness, and a primary that is
    unavailable so only self runs.
  - `TestPooledSummaryEffectiveModeAndTuples`: no pool, empty prompt or
    schema, no launchable route, source-versus-destination keying, the Werk
    empty slot, empty model/effort, and an above-ceiling self tuple.
  - `TestPooledSummarySwitchUsesDestinationFallback`, using a real
    SwitchHarness.
  - `TestPooledSummaryInterruptRestoresIdle`.
  - `TestPooledSummaryCancellationAndInvalidation`: Stop, CloseConversation,
    runner quit, turn invalidation, and supersede. One call, outcome
    `aborted`.
  - `TestPooledSummaryForcedReleaseCancelTurnUnchanged`.
  - Extended `TestPooledSummaryWorkerQuotaHoldsReport`: worker self success,
    the mechanical worker checkpoint, and Interrupt during a quota rotation
    and during a natural post-turn threshold rotation. The turn settles with a
    single parent report and no stale `PendingCompaction`.
  - Existing no-file-operation tests cover the new paths, and the counted
    delta stays zero.
- Default: `TestCompactionSummaryModeLayerMajor` and
  `TestCompactionRegistryManifestParity` assert the `pooled` builtin; the
  explicit `self` override cases are retained. No wsagent test depended on
  the `self` builtin implicitly, because unwired sessions keep self semantics
  through the effective mode.

Verification, all on w5090:

- `go test -count=1 -short -run 'EphemeralPool|ClaudeEphemeral|TurnActivity' ./internal/wsagent`:
  PASS, 3.584s.
- `go test -count=1 -race -run 'Ephemeral|Claude' ./internal/wsagent`: PASS,
  26.815s.
- `go test -count=1 -short -run 'Pooled|Compaction|Stage1|NativeFallback|Interrupt|Ephemeral' ./internal/wsagent`:
  PASS, 45.098s.
- `go test -count=1 -race -run 'Pooled|Summary|Interrupt|NativeFallback|Stage1' ./internal/wsagent`:
  PASS, 22.853s.
- `go test -count=1 -short ./internal/wstestutil`: PASS, ratchet green.
- `go test -count=1 -short ./internal/wsconfig`: PASS.
- Targeted `Compaction|Settings|Manifest|Onboarding` in `./internal/mcp` and
  `./internal/wsdashboard`: PASS, including the settings digest test.
- Onboarding node suite: 23/23 PASS.
- `generate-package-assets.py --check`: PASS.
- Final gate `go test -count=1 -short -race ./internal/wsagent ./internal/wsconfig ./internal/mcp`:
  no data races; wsconfig ok. It failed only the pre-existing
  `TestCommonCodeHasNoHarnessNameBranch` (wsagent) and
  `TestPlaybookPrintWsflowProductModeFiltersHiddenGuidance` (mcp).
- `GOOS=windows go vet ./...`: exit 0.
- gofmt on touched files and `git diff --check`: clean.
- Lite review: clean, with 0 Critical, 0 Important, and 0 Minor findings.

Pre-existing failures outside this branch's files are left for follow-up. The
branch does not touch their sources; the only dashboard change is one +2-byte
onboarding JS line.

- `TestCommonCodeHasNoHarnessNameBranch`: harness-name literals in
  `internal/wsdashboard/account_slot_signin.go`.
- `TestPlaybookPrintWsflowProductModeFiltersHiddenGuidance`.
- `TestBoardTopicSkipKeepsHeadsAndSheets`.
- `TestScriptLineStartMetadata`: 469758 > 450000 bytes.
- `TestSessionOverlayLayerScale`.
- wsi18n: missing `js.loading` in the Overview code, confirmed at
  `ef458a565`.

Decisions:

- Async Send in either opted-in mode, including inference-only calls, so
  caller cancellation bounds the zero-budget response-start phase.
- The call-log shape is unchanged (T0): phases differ by sentinel and text.
- `summaryAccountSlot` returns the empty slot for any non-slot harness on both
  the primary and the self tuple. This fixes the same-destination Werk
  `default` slot rejection.
- The Interrupt hook runs only the failure callbacks, not the abort hooks. The
  only abort hook, the account-slot 2b rollback, already runs through its
  failure callback, so this avoids a double rollback.
- Under the pooled default, `loadCompactionSummary` resolves the tier graph for
  wired sessions at config load. That happens at startup or config refresh,
  not on the interactive path.
- gofmt realigned the `wsconfig/compaction.go` const block. The base file was
  not gofmt-clean.

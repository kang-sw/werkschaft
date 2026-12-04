---
title: "Supervisor 안정화: Stage 1 스키마 드랍 수정 · 스냅샷 텔레메트리 보강 · 루브릭 및 배치 동시성 개선"
related:
  261201-feat-ws-worker-supervisor-two-stage: Layer 1 two-stage worker supervisor foundation this ticket hardens
  261130-research-codex-worker-supervisor-vaccine: origin research and Layer 2 scope archive
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 1a7417bd645e7869
sage-review-completeness-reviewed: 1a7417bd645e7869
completed: 2026-12-04
---

# Supervisor Hardening: Stage 1 Schema Drop Fix, Snapshot Telemetry Enrichment, and Rubric + Batch Concurrency Upgrade

## Background

Live dogfooding of the Layer 1 two-stage worker supervisor (`261201-feat-ws-worker-supervisor-two-stage`) exposed three operational defects in `dashboard.log` and live worker turns:

1. **P0 — Stage 1 `$.reason > maxLength 600` inverted drop bug and brittle JSON extraction:** In 4/4 observed live `WATCH`-like triage runs, Stage 1 (`small`) wrote detailed reasoning exceeding 600 runes and was rejected by post-hoc Go schema validation (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go:689-713, 1435-1437`, against `maxLength: 600` in `agents-plugin-wsflow/rsrc/worker-supervisor-triage/worker-supervisor-triage.md:40`). Each rejection triggered `triage check failed`, pushed the worker into exponential retry backoff (`1m..15m`, `supervisor.go:293-310`), and prevented Stage 2 from ever running — inverting detailed suspicion into silent drop. In addition, `extractJSONReply` (`ephemeral_pool.go:1325-1336`) only strips a fence starting at byte 0 (`strings.HasPrefix(s, "```")`), so prose before raw or fenced JSON, or after raw JSON, fails with `ErrInvalidJSONResponse`; postamble after an opening fenced block already succeeds because extraction discards text after the last closing fence (agents-plugin-tool/internal/wsagent/ephemeral_pool.go#L1325-L1353).
2. **P1 — Sparse snapshot telemetry (`supervisor.go:591-687`):** The supervisor prompt omits current context window usage (`tokens` / `window` / `%`), total turn tool batch and call counts beyond the 20-entry ring tail, worker authority (`read-only` vs write — needed to interpret an empty `git diff --stat`), untracked files created by write workers, and running background `exec` jobs owned by the worker. Furthermore, `## Latest mail` disappears once more than 20 ring entries accumulate after the last mail (`supervisor.go:612, 625-656`), and `supervisorArgsCap = 160` (`supervisor.go:40`) unnecessarily clips `wslive`'s already-bounded 200-rune `ArgsPreview` (`wslive/snapshot.go:46`).
3. **P1 — Narrow rubric and serial tick dispatch (`supervisor.go:185-235`):** The Stage 1 and Stage 2 prompts focus narrowly on repeated test suites and sleep/poll loops, missing runaway exploration / high-round sprawl with no synthesis, rapid context/reasoning burn near the window cap, and prolonged no-edit stalls on write workers. Meanwhile, `superviseTick` iterates candidates serially (`supervisor.go:212-232`), allowing one slow Stage 1+2 invocation (up to 60s + 120s) to block other workers even when they target distinct `EphemeralPool` slots or when a `WATCH` escalates from Stage 1 to Stage 2.

## Decisions

- **Approved hardening scope and boundaries (`(2249)=a`, policy, owner-confirmed):** Address all three verified audit findings (P0 Stage 1 schema drop + JSON extraction hardening, P1 snapshot telemetry enrichment, P1 rubric rebalancing + bounded `superviseTick` concurrency) in one actionable ticket while keeping default `agent.worker_supervisor` opt-in (`false`), zero-disk-I/O in-memory `EphemeralCallLog`, and active-turn (`c.turn == true`) monitoring scope unchanged.
  - *Rejected:* enabling `agent.worker_supervisor` by default for any harness, adding disk persistence to `EphemeralCallLog`, or expanding scope to monitor `!c.turn` idle/parked sessions (parked-after-restart monitoring remains a separate future consideration).

- **Remove hard `maxLength` rejection from supervisor schemas and clamp on the consumer side (`(2250)`, technical):**
  - Remove `"maxLength"` from `"reason"` in `agents-plugin-wsflow/rsrc/worker-supervisor-triage/worker-supervisor-triage.md` and from `"evidence"` in `agents-plugin-wsflow/rsrc/worker-supervisor-alert/worker-supervisor-alert.md`, keeping `"type": "string"`, `"required"`, `"enum"`, and `"additionalProperties": false` strictly enforced by `EphemeralPool`.
  - Add explicit brevity guidance in the prompt prose (Stage 1 `reason`: 1–3 concise sentences, under ~400 characters; Stage 2 `evidence`: concise and concrete, under ~1000 characters).
  - Enforce explicit rune clamping in `supervisor.go`: clamp `triage.Reason` with `clipRunes(triage.Reason, supervisorReasonCap)` (`supervisorReasonCap = 600`, keeping Stage 2's `## Triage note` compact) and keep `clipRunes(evidence, supervisorBriefCap)` (`supervisorBriefCap = 1200`) in `supervisorAlertText`.
  - Keep `validateSchemaValue`'s `maxLength` check (`ephemeral_pool.go:1435-1437`) intact for all `EphemeralPool` callers whose schemas declare `maxLength`.
  - *Rejected:* raising `maxLength` to a higher hard cap (e.g., `2000`), which preserves the inverted failure mode whenever a detailed `WATCH`/`INTERVENE` crosses the threshold; or stripping `maxLength` support from `validateSchemaValue`, which would weaken `EphemeralPool`'s general JSON Schema contract.

- **Deterministic prose-tolerant JSON extraction in `extractJSONReply` (`(2251)`, technical):**
  - Harden `extractJSONReply` (`ephemeral_pool.go:1325-1354`) with a strict three-step fallback cascade:
    1. If the trimmed reply begins with `{` or `[` and decodes as a single complete JSON value with `io.EOF` trailing check, return it directly.
    2. Otherwise scan markdown fenced code blocks (` ```[lang]\n...\n``` `) anywhere in the reply: decode each candidate block body with `json.NewDecoder` + `io.EOF` check; if **exactly one** fenced block contains a valid complete JSON value, return that block's trimmed JSON body. If multiple fenced blocks decode as valid JSON, fail `ErrInvalidJSONResponse` (do not guess).
    3. Otherwise scan the trimmed reply for top-level balanced `{...}` or `[...]` spans outside JSON string literals (respecting `\"` and `\\` escapes): if **exactly one** top-level balanced span decodes as a valid complete JSON value, return it. Zero valid candidates or multiple ambiguous candidates fail `ErrInvalidJSONResponse`.
  - Existing `TestEphemeralPoolResponseSchemaValidation` behaviors (clean fenced JSON, raw JSON, non-JSON prose, enum/additionalProperties violations) remain unchanged.
  - *Rejected:* naive first-`{`-to-last-`}` substring extraction (breaks when prose contains braces or multiple JSON objects) or silently picking the first of multiple JSON blocks (could parse a discarded draft instead of the final verdict).

- **Zero-disk-I/O turn telemetry, authority, untracked summary, mid-turn commits, running exec jobs, and `supervisorArgsCap` (`(2252)`, technical):**
  - **In-memory turn telemetry (`wslive/state.go`):** Track `turnBatches int` on `wslive.State` (reset to `0` on `KindTurnStart`, incremented by `len(fresh)` on lead batches in `setActivity` and `KindTurnEnd`, and by `1` in `RecordDoSubCall`) and expose a read-only `TurnTelemetry() TurnTelemetry` accessor returning:
    ```go
    type TurnTelemetry struct {
        ContextTokens     int64
        HasContextTokens  bool
        ContextWindow     int64
        ContextPercent    float64
        HasContextPercent bool
        TurnAddedTokens   int64
        ToolBatches       int
        ToolCallsDone     int
        ToolCallsFailed   int
    }
    ```
    Read `TurnTelemetry()` inside `conv.superviseSnapshot` under `conv.do` (`conv.inputMu -> conv.mu`) alongside `ToolGap()`. Render the values in `## Worker`: `authority`, `context` (`<tokens>/<window> (<pct>%)` when `window > 0`, or `<tokens> tokens` when `window == 0`, plus `+N this turn` when `TurnAddedTokens > 0`; omit when unavailable), and `turn tools` (`<batches> batches, <done+failed> calls (<failed> failed)`).
  - **Worker authority (`wsagent`, `(2255)`, technical, owner-confirmed):** Read authority strictly from daemon memory inside `conv.superviseSnapshot` via a new resident-only helper `r.residentPermissionSelection(rec.ReplyID, c.dir)` in `agents-plugin-tool/internal/wsagent/permission_store.go`: when `r.meta != nil` it reads `r.perms.Load(id)` directly (never `r.permissionSlot`, which calls `LoadOrStore` and inserts an empty loaded slot as a side effect on reads, `wsagent/permission_store.go:248-264`), and when `r.meta == nil` (legacy/non-SQLite) it checks `permissionSelections.Load(dir)` and returns the selection only when `slot.loaded` is already true without ever calling `readPermissionSelectionState(dir)`. When no explicit resident selection is loaded, fall back to `legacyWorkerPermission(*rec.ResolvedDefinition)` (`agents-plugin-tool/internal/wsagent/permission.go#L174-L213`) if `rec.ResolvedDefinition != nil`; otherwise omit `authority`. Emit `authority: read-only | workdir-write | full` in `## Worker` when known. Zero disk reads and zero map-insertion side effects in every mode.
    - *Rejected:* calling `r.cachedPermissionSelection` / `r.permissionSlot` directly (`r.meta == nil` triggers a lazy disk read of `permission.json`, and `r.meta != nil` creates a synthetic `loaded: true` slot on a miss).
  - **Untracked files for write workers:** Keep `git --no-optional-locks -C <cwd> diff --stat HEAD` (`supervisor.go:691-710`). For **non-`read-only` workers only**, also run a bounded zero-lock untracked-file probe (`git --no-optional-locks -C <cwd> status --porcelain --untracked-files=normal`, filtering `?? ` lines, capped to `supervisorUntrackedMax = 20` displayed paths plus total count and `supervisorDiffCap` bytes under `supervisorDiffTimeout`) and include an `## Untracked files` subsection when untracked files exist. Skip the untracked probe for `read-only` workers to avoid an unnecessary subprocess spawn (`performance.md` Rule 6). Preserve the existing `r.supervisorDiff` test seam and add a companion `r.supervisorUntracked` test seam so existing tests stay clean.
  - **Mid-turn commit visibility for clean write-worker trees (`(2256)`, technical, owner-confirmed):** Because a write worker may commit work mid-turn (leaving `git diff --stat HEAD` and untracked files empty) and the commit call may scroll past the 20-entry ring tail, when a non-`read-only` worker has both an empty diff and no untracked files, run one bounded zero-lock commit probe (`git --no-optional-locks -C <cwd> log --format=%h %s --since=@<turnStartSec> -n 5`, using `turnStartSec = rec.TurnStartedAt/1000` under `supervisorDiffTimeout` and `supervisorDiffCap`, behind an injectable `r.supervisorCommits` test seam) and render `## Commits this turn` when non-empty. Skip this probe whenever uncommitted diff or untracked files are already present (zero extra subprocess on dirty trees) and for `read-only` workers. Explicitly instruct both stage rubrics that mid-turn commits count as concrete progress and must not be flagged as a no-edit stall.
    - *Rejected:* running `git rev-parse HEAD` synchronously at turn start (adds a subprocess spawn on the interactive turn-start path, violating `performance.md` Rules 5–6) or judging no-edit stalls solely from `git diff --stat HEAD` (false-positives on workers that committed earlier in the turn).
  - **Running background `exec` jobs (zero disk I/O):** Query `r.execJobs()` via a narrow in-memory lister interface `List(owner string) ([]execjob.HostedView, int)` (matching `compactionExecLister` in `wsagent/compaction_snapshot.go:14-16, 50-55`), filter to `!job.Terminal()` owned by `snap.rec.ReplyID`, cap at 10 entries, and emit `## Running background exec jobs` with each job's `ID`, clipped one-line command preview (`job.Command` or joined `job.Argv`), and elapsed duration (`now - job.StartedAt` when `StartedAt > 0`). Omit when none are running or `execJobs` is unbound.
  - **Args preview cap:** Raise `supervisorArgsCap` (`supervisor.go:40`) from `160` to `240` runes so `wslive`'s 200-rune `ArgsPreviewCap` (`wslive/snapshot.go:46`) passes through unclipped without expanding stored ring files, while preserving flags/paths on mail titles, reply snippets, and running exec command previews.
  - *Rejected:* raising `wslive.ArgsPreviewCap` (would increase ring footprint for all sessions); running `git status` on `read-only` workers; reading `permission.json` or exec stores from disk on supervisor ticks.

- **In-RAM resilient `## Latest mail` across >20 ring entries (`(2253)`, technical):**
  - Add `ReadPinnedRingTailWithLatestMail(dir string, n int) (tail []RingRecord, latestMail *RingRecord, ok bool)` in `wslive/ring_store.go` (alongside `ReadPinnedRingTail`, `wslive/ring_store.go:1226-1237`). Under `rm.mu`, when `!rm.closed && rm.loaded`, return the newest `n` records as `tail` and scan `rm.records` backwards in RAM (bounded by `RingHistoryCap`, zero disk I/O) to return a copy of the newest `RingMail` entry if one exists.
  - `writeSupervisorTimeline` uses the returned `latestMail` whenever no `RingMail` sits inside the 20-entry `tail`, keeping `## Latest mail` present even after heavy tool-call volume.
  - *Rejected:* inflating `supervisorRingTail` to `RingHistoryCap` (bloats LLM prompts) or reading unpinned disk segments (violates `performance.md` Rule 1).

- **Prompt rubric rebalancing (`(2254)`, technical):**
  - Broaden `worker-supervisor-triage.md` and `worker-supervisor-alert.md` (100% downstream-neutral per `shipped-surface-boundary.md` and concise/scoped per `skill-authoring.md`) to document the enriched snapshot sections and flag:
    1. repeated full/slow verification after small edits, polling/sleeping loops, repeated identical failures, or repeated compaction/restarts with no progress (existing rubric);
    2. **runaway exploration / high-round sprawl with no synthesis** (many read/search/list batches accumulating over a long turn without converging on edits for write workers or a final answer/report for read-only workers);
    3. **rapid context/reasoning burn near the window cap** (high context percentage or steep turn token growth while churning diagnostic/exploratory calls without producing deliverables or wrapping up);
    4. **prolonged no-edit stalls** on write-authorized workers (long elapsed turn with high tool activity, empty working-tree diff, no untracked files created, no commits recorded in `## Commits this turn`, and no active legitimate running background exec job explaining the wait).
  - Explicitly preserve precision: `OK` remains the default whenever progress is steady or evidence is ambiguous; an empty diff is expected for `read-only` workers; commits in `## Commits this turn` count as concrete edits/progress; a single legitimate long-running background `exec` job explains a quiet tool timeline. Keep `15m` cooldown and `3/turn` alert cap unchanged.
  - Broaden `supervisorAlertText` (`supervisor.go:576`) from `"may be stuck in over-verification or a loop."` to `"may be stuck or wasting turn budget."` so alerts accurately cover exploration sprawl, context burn, and no-edit stalls while keeping all existing fields (label, `id:`, harness, elapsed, evidence, `"Nothing was sent to the worker..."`, and `supervisorFooter`).

- **Per-slot-key serialization + cross-slot bounded concurrency in `superviseTick` (`(2257)=a`, policy, owner-confirmed; supersedes `e25f2f69e` across distinct slots):**
  - **Supersession of `e25f2f69e`:** Supersede `e25f2f69e`'s single-serial-batch dispatch across distinct resolved `EphemeralPool` slot keys while strictly preserving its anti-same-slot-fanout invariant per slot key.
  - **Slot-keyed concurrency design (`supervisorMaxConcurrency = 4`):**
    - Load `stages, err := w.Stages()` once per tick (if unavailable, log once for eligible candidates or fall back to existing per-candidate failure path).
    - Pre-filter candidates with `superviseCandidate(now)` and `Policy`; for each enabled candidate, resolve its Stage 1 target `(spec, routedTier)` once via `r.supervisorTarget(...)` (the same config/tier-graph resolution `supervisorStage` already performs — not I/O-free, so resolve once and pass `(spec, routedTier)` into Stage 1's `pool.Execute` call instead of resolving twice) and compute its `ephemeralSlotKey` via `slotKeyFor(spec)` (`ephemeral_pool.go:164-178`).
    - Group candidates by resolved Stage 1 `ephemeralSlotKey` and run one sequential drain goroutine per distinct Stage 1 slot key, bounded across all active Stage 1 and Stage 2 checks by a shared semaphore `sem := make(chan struct{}, supervisorMaxConcurrency)` (`supervisorMaxConcurrency = 4`).
    - Because only the head candidate of each slot-key queue acquires `sem` (selecting against `<-r.quit`), queued same-slot followers never hold `sem` slots and never cause head-of-line blocking for other slot keys.
    - Immediately after acquiring `sem` for a candidate, refresh `now := r.opts.Now()` before calling `c.superviseGate(now, pol)` so `cooldownUntil` and `checkDue` are never judged against a stale tick timestamp; if `superviseGate` returns false, release `sem` immediately and continue.
    - Keep at most **1 in-flight Stage 1 call per resolved Stage 1 `ephemeralSlotKey`** entering `pool.Execute`, so same-slot Stage 1 checks never pile up behind `EphemeralPool`'s 2m `StartupTimeout` (`ephemeral_pool.go:40, 547-560`).
    - When Stage 1 completes with `WATCH`, **release the Stage 1 slot key immediately** (so the next candidate on that Stage 1 slot key can begin Stage 1), resolve Stage 2's target `(spec, routedTier)` and `ephemeralSlotKey` once at hand-off, and enqueue Stage 2 onto a per-Stage-2-`ephemeralSlotKey` serial queue (also acquiring `sem` only at its queue head, selecting on `<-r.quit`), so Stage 2 runs in parallel with the next candidate's Stage 1 on its distinct Stage 2 slot key while multiple concurrent `WATCH` escalations targeting the same Stage 2 slot key also stay serialized and never pile up behind `StartupTimeout`. Document on the Stage 2 queue that a queued Stage 2 call evaluates the Stage 1 snapshot captured prior to queue wait (the existing `current` turn check at `supervisor.go:396-404` still drops alerts if the turn settled, and the precision-first `OK` default bounds within-turn staleness; optionally note snapshot age in `## Triage note`).
    - Preserve `c.sup.inFlight = true` across the Stage 1 -> Stage 2 hand-off until Stage 2 finishes (or is cancelled by `<-r.quit`), with a guaranteed `defer` clearing `c.sup.inFlight = false` (and `c.sup.watch = false` when not alerted).
    - If Stage 1 target resolution fails (e.g., `agy.*` `SupervisorIneligible` or provider gap), handle it via the existing error/backoff path (`superviseGate` with fresh `now`, log error, `superviseTriageFinished(false)`, clear `inFlight`) without blocking any slot key.
    - Join all Stage 1 and Stage 2 goroutines on the tick's inner `sync.WaitGroup` before clearing `r.supervisorRunning = false` and signaling the returned `*sync.WaitGroup` and `r.wg.Done()`.
  - *Rejected:*
    - **(b) Unconditional `supervisorMaxConcurrency = 4` ignoring slot keys:** Lets 3 queued 60s Stage 1 runs on the same lead's slot push a 4th past `EphemeralPool`'s 2m `StartupTimeout`, triggering `superviseTriageFinished(false)` backoff and silently dropping checks.
    - **(c) Strictly serial `superviseTick` (preserving `e25f2f69e` unchanged):** Leaves Stage 2 escalations (up to 120s) and cross-harness/cross-model workers blocking all other eligible candidates in the tick.

- **Compatibility tier: T0 (transparent, patch-safe).** Per `ai-docs/manuals/release-compatibility.md`:
  - **Config keys untouched:** `agent.worker_supervisor` (default `false`), `agent.worker_supervisor_cooldown_minutes` (`15`), and `agent.worker_supervisor_alert_cap` (`3`) keep identical names, scopes, defaults, and resolver semantics (`wsconfig/worker_supervisor.go:19-30, 52-86`). Neither older nor newer binaries read or write new config keys.
  - **Zero on-disk or wire-protocol changes:** `wslive.State.turnBatches` is an in-memory field on `wslive.State` planned for `wslive/state.go` (absent in the current State definition, agents-plugin-tool/internal/wslive/state.go#L253-L305), to remain absent from serialized snapshots and ring segments; `ReadPinnedRingTailWithLatestMail` reads only the already-loaded in-RAM `rm.records` slice (`wslive/ring_store.go:1226-1237`); `EphemeralCallLog` (`wsagent/ephemeral_log.go:15-20, 146`) stays in memory with zero disk I/O; `extractJSONReply` (`wsagent/ephemeral_pool.go:1325-1354`) is strictly daemon-internal post-hoc reply parsing; no `Record`, `metadata.sqlite`, `/mcp` hello, or MCP tool/argument surface changes.
  - **Bundled prompts are daemon-owned:** `agents-plugin-wsflow/rsrc/worker-supervisor-triage/worker-supervisor-triage.md` and `worker-supervisor-alert/worker-supervisor-alert.md` are embedded in and served by the daemon binary itself (`mcp/supervisor_alert.go:39-85`; `release-compatibility.md:24-29`), with unchanged `kind: internal`, `tier`, and `tier-role` frontmatter.

## Constraints

- **Explicitly out of scope (`(2249)=a`):**
  - Do **not** change default `agent.worker_supervisor` opt-in (`false`) or force-enable any harness in config.
  - Do **not** add disk persistence to `EphemeralCallLog` (must remain zero-disk-I/O in-memory).
  - Do **not** add monitoring for `!c.turn` idle/parked sessions (keep `c.turn == true` active-turn scope crisp; parked-after-restart monitoring is a separate future consideration).
- **Preserve Layer 1 safety invariants (`261201-feat-ws-worker-supervisor-two-stage`):**
  - Keep `15m` default cooldown, `3/turn` default alert cap, `0 WATCH` reset on `OK`/failure/`INTERVENE`, `agy.*` `SupervisorIneligible` runtime block (no `"agy"` literal in common code), non-child `EphemeralPool` isolation, lead-only alert routing (never touching worker inbox/process), and `conv.inputMu -> conv.mu` lock hierarchy.
- **Zero disk I/O on supervisor ticks (`performance.md`):** Read context telemetry, turn batch/call totals, worker authority, pinned ring tail + latest mail, and running background exec jobs exclusively from daemon memory; skip `git status` untracked probing and `git log` commit probing for `read-only` workers; keep all git subprocesses `--no-optional-locks` with bounded output and timeouts.
- **Downstream-neutral shipped text (`shipped-surface-boundary.md`, `skill-authoring.md`):** Prompts under `agents-plugin-wsflow/rsrc/worker-supervisor-*/` and alert text in `supervisor.go` must never mention repository-specific ticket IDs, hostnames, paths, or internal manuals. Run a fresh-reader audit on the edited prompt files before landing.
- **Generated resource sync (`wsflow-mirroring.md`):** Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`WSRSRC_REGEN=1 go test ./internal/wsrsrc -count=1 -run TestGenerateRealManifest`) and embedded package assets (`python3 agents-plugin-tool/scripts/generate-package-assets.py` + `--check`), and verify `python3 -m unittest discover agents-plugin-wsflow/tests`.
- **Event-driven tests (`testing.md`):** All concurrency, shutdown, and timeout tests in `wsagent`/`wslive` must use deterministic channel/barrier synchronization or `internal/wstestutil` waits — zero raw `time.Sleep` or sub-second `time.After` calls (`TestTestwaitRatchet` must pass).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)

## Prior Decisions

- e25f2f69e (2026-12-02, commit): "One serial batch across ticks avoids same-slot fanout; admission and WaitGroup registration share the runner shutdown guard." — bearing: superseded across distinct slot keys by `(2257)=a`; per-slot serialization and runner shutdown/WaitGroup invariants preserved
- c7eb13289 (2026-12-01, commit): "Role resources carry kind: internal so playbook.read/render refuse them but tier-role routing still lists them." — bearing: constrains
- 261204-feat-tier-routing-triage-group-split (2026-12-04, Decisions): "So are the three unparented internal roles (`compaction-summary`, `worker-supervisor-triage`, `worker-supervisor-alert`), which keep caller fallthrough with no `tier-parent:`." — bearing: constrains
- 0ae5e1e05 (2026-12-04, commit): "TopLevelLeadTarget deliberately uses resident rather than conv: conv rehydrates parked children before checking authority and would violate the strict RAM-only inspection contract." — bearing: constrains
- 03e2cd550 (2026-12-04, commit): "Keep cleanup on Runner and inject it through the existing cache-GC pass so shutdown cancellation, cadence, and WS_CACHE_GC=off remain shared without reversing package dependencies." — bearing: constrains
- 1d8a5a3f5 (2026-12-01, commit): "261130-research-codex-worker-supervisor-vaccine: cross-linked Layer 1 split into todo/261201-feat-ws-worker-supervisor-two-stage" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/supervisor.go, agents-plugin-tool/internal/wsagent/permission_store.go, agents-plugin-tool/internal/wslive/state.go, agents-plugin-tool/internal/wslive/ring_store.go, agents-plugin-wsflow/rsrc/worker-supervisor-triage/worker-supervisor-triage.md |
| scope.surface | cross-module | wsagent consumes new wslive telemetry and ring accessors; shared EphemeralPool parser changes |
| scope.new_public_symbol | yes | wslive.TurnTelemetry and ReadPinnedRingTailWithLatestMail |
| scope.new_type_contract | yes | TurnTelemetry struct and accessor; ring accessor tuple |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/supervisor_test.go, ephemeral_pool_test.go; agents-plugin-tool/internal/wslive/state_test.go, ring_pinned_tail_test.go |
| complexity.reuse_points | confirmed | ReadPinnedRingTail, compactionExecLister, slotKeyFor, supervisorTarget, supervisorDiff, validateResponseJSON read in tree |
| complexity.side_effect_risk | high | Per-slot-keyed concurrent model calls and git probes alter runner shutdown and shared pool scheduling |
| risk.correctness | high | Parser ambiguity, turn accounting, per-slot Stage 1 -> Stage 2 hand-off, semaphore cancellation and inFlight cleanup interact |
| risk.fit | moderate | Broadens detection rubric while preserving opt-in, per-slot serialization, and lead-only authority |
| risk.test | high | Requires deterministic multi-slot and same-slot concurrency/cancellation tests plus RAM-only telemetry verification |
| risk.security_or_contract | high | Shared parser accepts additional model-output forms; resident-only permission accessor avoids legacy disk reads and map-insertion side effects |

## Phases

### Phase 1: Stage 1 Schema & JSON Extraction Hardening, Snapshot Telemetry Enrichment, and Rubric + Concurrent Tick Upgrade

Implement all three verified audit fixes across `internal/wsagent`, `internal/wslive`, and `agents-plugin-wsflow/rsrc/worker-supervisor-*/`:

1. **P0 — Stage 1 schema drop fix & `extractJSONReply` hardening (`(2250)`, `(2251)`):**
   - Remove `"maxLength"` from `"reason"` in `agents-plugin-wsflow/rsrc/worker-supervisor-triage/worker-supervisor-triage.md` and from `"evidence"` in `agents-plugin-wsflow/rsrc/worker-supervisor-alert/worker-supervisor-alert.md`; keep `"type": "string"`, `"required"`, `"enum"`, and `"additionalProperties": false` strict, and add concise-length prose guidance (Stage 1: 1–3 sentences under ~400 chars; Stage 2: concise and concrete under ~1000 chars).
   - Clamp `triage.Reason` with `clipRunes(triage.Reason, supervisorReasonCap)` (`supervisorReasonCap = 600`) when building Stage 2's `## Triage note` in `supervisor.go:386`, and retain `clipRunes(evidence, supervisorBriefCap)` (`1200`) in `supervisorAlertText`.
   - Harden `extractJSONReply` (`ephemeral_pool.go:1325-1354`) with the three-step deterministic extraction cascade (direct JSON -> single valid fenced JSON block anywhere in reply -> single top-level balanced `{...}`/`[...]` span outside quoted strings), preserving `ErrInvalidJSONResponse` for non-JSON replies and ambiguous multi-JSON replies, and preserving `validateSchemaValue`'s `maxLength` enforcement for schemas that declare it.

2. **P1 — Snapshot telemetry enrichment (`(2252)`, `(2253)`, `(2255)`, `(2256)`):**
   - In `internal/wslive/state.go`, add `turnBatches int` tracking on `State` (reset in `KindTurnStart`, incremented on lead finished batches in `setActivity`, `KindTurnEnd`, and `RecordDoSubCall`) and expose `TurnTelemetry() TurnTelemetry` returning context tokens/window/percent/turn-added-tokens and turn tool batch/call (`done`, `failed`) totals.
   - In `internal/wslive/ring_store.go`, add `ReadPinnedRingTailWithLatestMail(dir string, n int) ([]RingRecord, *RingRecord, bool)` scanning only the pinned in-RAM `rm.records` slice (zero disk I/O).
   - In `internal/wsagent/permission_store.go`, add `residentPermissionSelection(id, dir)` using `r.perms.Load(id)` when `r.meta != nil` (never `LoadOrStore`) and `permissionSelections.Load(dir)` when `r.meta == nil` (never calling `readPermissionSelectionState(dir)`), and in `internal/wsagent/supervisor.go`, extend `supervisorSnapshot` and `conv.superviseSnapshot` (under `conv.do` -> `conv.inputMu -> conv.mu`) to capture `TurnTelemetry`, in-memory worker authority (`residentPermissionSelection` -> `legacyWorkerPermission(*rec.ResolvedDefinition)`), and running background `exec` jobs owned by `snap.rec.ReplyID` via `r.execJobs()` (`List(owner)` filtered to `!job.Terminal()`, capped at 10).
   - Enrich `supervisorPrompt` (`supervisor.go:591-687`):
     - Include `authority`, `context` (`tokens/window (pct%)`, turn delta when positive), and `turn tools` (`batches`, `calls`, `failed`) in `## Worker`.
     - For non-`read-only` workers only, run bounded zero-lock `git --no-optional-locks -C <cwd> status --porcelain --untracked-files=normal` (extracting `?? ` entries, capped at 20 paths + total count and `supervisorDiffCap` bytes under `supervisorDiffTimeout`, behind a companion `r.supervisorUntracked` test seam) and render `## Untracked files` when non-empty.
     - For non-`read-only` workers whose `git diff --stat HEAD` and untracked files are both empty, run bounded zero-lock `git --no-optional-locks -C <cwd> log --format=%h %s --since=@<turnStartSec> -n 5` (under `supervisorDiffTimeout` and `supervisorDiffCap`, behind an injectable `r.supervisorCommits` test seam) and render `## Commits this turn` when non-empty.
     - Render `## Running background exec jobs` (ID, clipped command preview, elapsed duration) when non-empty.
     - Use `ReadPinnedRingTailWithLatestMail` so `## Latest mail` persists even when >20 ring entries occurred since the last mail.
     - Raise `supervisorArgsCap` from `160` to `240` runes so 200-rune `wslive` previews pass through unclipped.
     - Exact prompt structure sketch (optional sections omitted when empty/unavailable):
       ```markdown
       ## Worker
       label: <label>
       harness: <backend>
       authority: <read-only|workdir-write|full>
       turn elapsed: <duration>
       context: <tokens>/<window> (<pct>%) (+<added> this turn)
       turn tools: <batches> batches, <total> calls (<failed> failed)

       ## Initial brief
       ...

       ## Latest instruction
       ...

       ## Working tree (git diff --stat)
       ...

       ## Untracked files
       <count> untracked:
       path/one
       ...

       ## Commits this turn
       <short-hash> <subject>
       ...

       ## Running background exec jobs
       - <id> (<elapsed>): <clipped command preview>

       ## Turn timeline
       ...

       ## Tool calls since the last timeline entry
       ...

       ## Latest mail
       <direction> <peer>: <clipped title>
       ```

3. **P1 — Rubric rebalancing & per-slot-keyed concurrent `superviseTick` (`(2254)`, `(2257)=a`):**
   - Update `worker-supervisor-triage.md` and `worker-supervisor-alert.md` (downstream-neutral, following `skill-authoring.md`) to explain the enriched snapshot fields and add detection for runaway exploration / high-round sprawl with no synthesis, rapid context/reasoning burn near window cap, and prolonged no-edit stalls on write workers — while keeping `OK` as the cheap default when unsure, preserving `read-only` empty-diff tolerance, mid-turn commit tolerance (`## Commits this turn`), and active background-exec tolerance. Run a fresh-reader audit per `skill-authoring.md`.
   - Update `supervisorAlertText` (`supervisor.go:576`) to `"may be stuck or wasting turn budget."`.
   - Replace the single serial loop in `superviseTick` (`supervisor.go:185-235`, updating the doc comment at `supervisor.go:183-184` and `runner.go:465`) with per-slot-keyed bounded concurrency (`supervisorMaxConcurrency = 4`, `(2257)=a`):
     - Pre-filter eligible enabled candidates, resolve each candidate's Stage 1 `(spec, routedTier)` once via `r.supervisorTarget` (reusing it for Stage 1's `pool.Execute` rather than resolving a second time), and group candidates by resolved Stage 1 `ephemeralSlotKey` (`slotKeyFor(spec)`).
     - Run one sequential drain goroutine per distinct Stage 1 slot key; each slot drain acquires the shared semaphore `sem` (cap 4, selecting on `<-r.quit`) only for its current head candidate, refreshes `now := r.opts.Now()`, calls `superviseGate(now, pol)`, and runs Stage 1 — guaranteeing at most 1 in-flight Stage 1 call per resolved Stage 1 slot key and zero head-of-line blocking across distinct slots.
     - On Stage 1 `WATCH`, immediately release the Stage 1 slot key (and its `sem` token) while keeping `c.sup.inFlight = true`, resolve Stage 2's target `(spec, routedTier)` and `ephemeralSlotKey` once at hand-off, and enqueue Stage 2 onto a per-Stage-2-`ephemeralSlotKey` serial queue (acquiring `sem` at queue head, selecting on `<-r.quit`), documenting the queued-snapshot age note (protected by the `supervisor.go:396-404` settled-turn guard), so Stage 2 overlaps with the next candidate's Stage 1 while multiple `WATCH` escalations on the same Stage 2 slot key also stay serialized without hitting `EphemeralPool`'s 2m `StartupTimeout`.
     - Ensure every handed-off Stage 2 check and every failed target resolution clears `c.sup.inFlight = false` (and `c.sup.watch = false` if not alerted) on completion or `<-r.quit` cancellation, and join all Stage 1 and Stage 2 goroutines on the tick's inner `sync.WaitGroup` before clearing `r.supervisorRunning = false` and completing the returned `*sync.WaitGroup` / `r.wg`.
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and embedded package assets (`generate-package-assets.py`).

4. **Verification:**
   - **P0 unit tests (`wsagent`):** Stage 1 `WATCH` reply with >600-rune `reason` succeeds (no `ErrSchemaViolation`, escalates immediately to Stage 2, and Stage 2 prompt receives clipped `## Triage note`); Stage 2 `INTERVENE` reply with >1200-rune `evidence` succeeds and parent alert receives clipped evidence; `extractJSONReply` tests covering prose preamble + fenced JSON, fenced JSON + postamble, prose + single bare JSON object, nested braces inside JSON strings, rejection of non-JSON prose, and rejection of ambiguous multi-JSON replies; `validateSchemaValue` still rejects explicit `maxLength` violations for other callers.
   - **P1 telemetry unit tests (`wslive`, `wsagent`):** `TurnTelemetry()` accuracy across `KindTurnStart`, `setActivity`, `RecordDoSubCall`, `KindTurnEnd`, and `KindStatus`; `ReadPinnedRingTailWithLatestMail` finds a `RingMail` entry older than the 20-entry tail purely from RAM and returns `ok=false` without disk reads when unpinned/unloaded; `residentPermissionSelection` performs zero disk reads when `r.meta == nil` and the slot is unloaded, and performs zero `r.perms` map insertions when `r.meta != nil` on a miss; `supervisorPrompt` renders `authority`, `context`, `turn tools`, `## Untracked files` (for write workers only; skipped for `read-only` workers), `## Commits this turn` (for clean write workers only; skipped when diff/untracked non-empty or for `read-only` workers), `## Running background exec jobs` (filtering terminal jobs, zero disk I/O), resilient `## Latest mail`, and unclipped 200-rune `ArgsPreview`.
   - **P1 concurrency & prompt tests (`wsagent`, `mcp`, `wsrsrc`, `wsflow`):** Deterministic channel-barrier tests (zero `time.Sleep`) verifying `(2257)=a`:
     - candidates resolving to **different** Stage 1 slot keys run concurrently (bounded by `supervisorMaxConcurrency = 4`) without blocking one another;
     - candidates resolving to the **same** Stage 1 slot key run serially (at most 1 in-flight call on that slot key, never stacking behind `StartupTimeout`);
     - a `WATCH` candidate's Stage 2 runs **concurrently** with the next same-slot candidate's Stage 1 once Stage 1 completes, while two concurrent `WATCH` escalations targeting the same Stage 2 slot key serialize cleanly;
     - `r.opts.Now()` is refreshed after slot wait before `superviseGate`;
     - clean cancellation on `Runner.Close()` / `r.quit` (both during Stage 1 and during queued/active Stage 2 hand-off) leaves zero leaked `inFlight` flags and drains `wg` cleanly;
     - overlapping `superviseTick` re-entrancy protection remains intact.
   - **Suite & packaging gates:** Go commands below run from `agents-plugin-tool/`; Python commands run from the repository root (agents-plugin-tool/go.mod, agents-plugin-tool/scripts/generate-package-assets.py).
     - `go test -race ./internal/wslive ./internal/wsagent -run "Supervisor|Ephemeral|TurnTelemetry|PinnedRing"`
     - `go test ./internal/mcp ./internal/wsrsrc ./internal/wspackage -run "Supervisor|Manifest|TierRole"`
     - `go test ./internal/wstestutil -run TestTestwaitRatchet`
     - `GOOS=windows go vet ./...`
     - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
     - `python3 -m unittest discover agents-plugin-wsflow/tests`

### Result (4d97d3937) - 2026-12-04

Landed across commits `3171ba555` (`wslive` telemetry + pinned ring latest-mail tail), `e3d966e2b` (`extractJSONReply` cascade, `residentPermissionSelection`, prompt/rubric updates + manifest/asset regen), `1119b59cc` (enriched supervisor snapshot/prompt/probes + per-slot-keyed bounded concurrent `superviseTick` + deterministic concurrency/telemetry tests), and `4d97d3937` (code-review-lite fix skipping complete quoted literals in surrounding prose during bare-span extraction):

- **P0 — Stage 1 schema drop fix & JSON extraction (`e3d966e2b`, `1119b59cc`, `4d97d3937`):**
  - Removed `"maxLength"` from `"reason"` in `agents-plugin-wsflow/rsrc/worker-supervisor-triage/worker-supervisor-triage.md` and from `"evidence"` in `agents-plugin-wsflow/rsrc/worker-supervisor-alert/worker-supervisor-alert.md`, adding explicit brevity guidance while preserving `"type"`, `"required"`, `"enum"`, and `"additionalProperties": false`, and preserving `validateSchemaValue`'s `maxLength` enforcement for other schemas.
  - Added consumer-side rune clamping in `agents-plugin-tool/internal/wsagent/supervisor.go` (`supervisorReasonCap = 600` for Stage 2 `## Triage note`; retained `supervisorBriefCap = 1200` in `supervisorAlertText`).
  - Hardened `extractJSONReply` (`agents-plugin-tool/internal/wsagent/ephemeral_pool.go`) with the three-step deterministic cascade (direct JSON -> single valid fenced block -> single top-level balanced `{...}`/`[...]` span outside quoted literals, tolerating unmatched prose quotes and rejecting ambiguous multi-JSON replies).
- **P1 — Zero-disk-I/O snapshot telemetry enrichment (`3171ba555`, `e3d966e2b`, `1119b59cc`):**
  - Added in-memory `turnBatches` tracking and `State.TurnTelemetry() TurnTelemetry` in `agents-plugin-tool/internal/wslive/state.go`, plus RAM-only `ReadPinnedRingTailWithLatestMail` in `agents-plugin-tool/internal/wslive/ring_store.go` (T0: no serialized schema changes).
  - Added Load-only `Runner.residentPermissionSelection` in `agents-plugin-tool/internal/wsagent/permission_store.go` (zero disk reads, zero map-insertion side effects in both SQLite and legacy modes) with `legacyWorkerPermission(*rec.ResolvedDefinition)` fallback.
  - Enriched `supervisorSnapshot` and `supervisorPrompt` (`supervisor.go`, `runner.go`) with `authority`, `context`, `turn tools`, bounded zero-lock `## Untracked files` (non-`read-only` only, `supervisorUntracked` seam), conditional `## Commits this turn` (clean non-`read-only` trees only, `supervisorCommits` seam), RAM-only `## Running background exec jobs` (filtering terminal jobs, cap 10), resilient `## Latest mail`, and `supervisorArgsCap = 240`.
- **P1 — Rubric rebalancing & per-slot-keyed bounded concurrent `superviseTick` (`e3d966e2b`, `1119b59cc`):**
  - Broadened both stage prompts (downstream-neutral, fresh-reader audited) across all four stall/waste patterns while preserving the precision-first `OK` default and `read-only` / mid-turn-commit / running-exec tolerances; updated `supervisorAlertText` to `"may be stuck or wasting turn budget."`; regenerated `agents-plugin-wsflow/rsrc/manifest.json` and package assets.
  - Replaced serial tick dispatch in `superviseTick` with per-Stage-1-slot-key and per-Stage-2-slot-key serial queues sharing `supervisorMaxConcurrency = 4` execution tokens, single target resolution per stage, immediate Stage 1 token release on `WATCH` hand-off, monotonic `supervisorGateNow` clock refresh before `superviseGate`, and guaranteed `inFlight`/`watch` cleanup on `r.quit` / `Runner.Close()`.
  - Migrated the pre-existing settled-turn polling sleep in `TestSupervisorDropsVerdictAfterTurnSettled` (`supervisor_test.go`) to event-driven synchronization and removed its row from `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-wsagent-01.tsv`.
- **Review & verification:**
  - Independent `code-review-lite` over `45c7166..1119b59` raised 1 Important finding (`extractJSONReply` bare-span outer loop scanning braces inside quoted prose literals), fixed in `4d97d3937` with regression tests.
  - All post-fix uncached verification gates passed:
    - `go test -race -count=1 ./internal/wslive ./internal/wsagent -run "Supervisor|Ephemeral|TurnTelemetry|PinnedRing"`: PASS (`wslive 1.566s`, `wsagent 29.701s`)
    - `go test -count=1 ./internal/mcp ./internal/wsrsrc ./internal/wspackage -run "Supervisor|Manifest|TierRole"`: PASS (`mcp 3.079s`, `wsrsrc 0.522s`, `wspackage 0.841s`)
    - `go test -count=1 ./internal/wstestutil -run TestTestwaitRatchet`: PASS (`1.218s`)
    - `GOOS=windows go vet ./...`: PASS
    - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: PASS
    - `python3 -m unittest discover agents-plugin-wsflow/tests`: PASS (`206 tests in 25.521s`, `OK (skipped=3)`)


## Resolution (2026-12-04)

Completed Phase 1 across 3171ba555..4d97d3937 on impl/develop/nacho-zone-traps: removed prompt schema maxLength drops with consumer-side clamping, hardened extractJSONReply against prose and quoted literals, enriched supervisor snapshots/prompts with RAM-only telemetry/authority/exec jobs/resilient mail and bounded git probes, rebalanced both stage rubrics (fresh-reader audited and asset-synced), and upgraded superviseTick to per-slot-keyed bounded concurrency (cap 4). All uncached Go, Windows vet, TestTestwaitRatchet, asset-check, and Python verification gates passed after fixing the sole code-review-lite Important finding.

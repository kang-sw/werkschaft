---
title: 호스트 세션 압축 메커니즘 단일 로테이션 통일 및 워커 폭주 가드
related:
  261114-epic-ws-common-session-foundation: shared hosted harness lifecycle foundation
  261119-bug-ws-agent-v2-dogfood-surprises: sibling hosted compaction observability & badge work
  261125-feat-ws-daemon-prompt-injection-mcp-output-budget: adjacent prompt/envelope payload budgeting
  261212-feat-harness-model-default-instructions: edits the same instruction composition / restore-time instruction path; rotation becomes a setup event under its (53)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 47c761b458b100d1
sage-review-completeness-reviewed: 47c761b458b100d1
completed: 2026-12-13
---

# Unify Hosted Compaction Onto Session Rotation and Add Worker Runaway Guards

## Background

On 2026-12-12 KST, four hosted Codex `gpt-6.3-astra` (`effort=persistent`) ticket workers burned **1,109.5M tokens** (`84.9%` of the day's `1,306.8M` `gpt-6.3-astra` total) over 5.2–8.3 hours each, with **892.7M tokens (`68.3%`)** consumed after post-compaction context floors exceeded 80K tokens.

Forensic analysis of the Codex rollouts and `agents-plugin-tool/internal/wsagent/compaction.go` traced the burn to a deliberate role-asymmetric exception introduced by prior decision `(1829)=a` (commits `9a1334e27c0d` / `48ecaeed23be`):

1. **Summary-less `ws`-mode workers and automatic leads forced in-place native compaction:** In `conv.compactIdle` (`internal/wsagent/compaction.go`), `wantsNativeFirst := c.wsManagedWorkerCompaction() || (c.wsManagedLeadCompaction() && req.auto)` forced `useNativeFirst = true` and `req.rotate = false` whenever `ws/compact` was invoked without a `summary`. While manual hosted leads rotated cleanly to fresh Codex threads (baseline 49K–55K), hosted Codex workers ran `thread/compact/start` in-place 24–36 times each (121 total).
2. **Repeated 26–30KB recovery `user` messages stacked inside Codex's retained history:** After each in-place native compaction, `CompactEnd` called `queueRestore` + `appendRestoreInstructions`. Because Codex's harness descriptor sets `PromptPersists=false`, each recovery injected both the dynamic `<ws-restore cause="compaction">` bundle (~14.4KB, including pretty-printed agenda JSON with only an 8KiB advisory nudge) and the worker's static `systemPrompt` (~12.3KB) as a new `user` message (~26.8KB total). Codex's `replacement_history` retains `user` messages verbatim across subsequent compactions (observed: 6 full recovery messages = 143.7KB retained in a single compacted thread), ratcheting the post-compaction baseline from 36–39K up to 102–106K tokens.
3. **Missing lifetime guardrails:** Native-first fallback only checked immediate shrink (`post < pre`, so 190K -> 100K passed), and the automatic compaction cap (`compactTurnRotations = 3`) reset on every manual `ws/compact` or resumed input, allowing 24–36 cycles across 5–8 hours even on workers that ultimately ended `blocked`.

Meanwhile, `rotateExternalSession` and `finishExternalSessionRotation` already support both `startLead` and `startWorker`, preserving logical identity (`ReplyID`, `WSKey`, `Parent`), worktree `cwd` and parent-admitted authority, pending account-slot switches, mailbox delivery, audit capture, and token accounting.

## Decisions

- **(2768)=a — Reverse `(1829)=a` and unify all `ws`-mode compaction onto fresh native session rotation:** Remove the `wantsNativeFirst` exception for summary-less `ws`-mode workers and automatic leads. Every `ws`-managed compaction (lead or worker, manual MCP `ws/compact`, dashboard `/compact`, or hard-cap automatic trigger, with or without `summary`, across Codex, Claude, and AGY) runs the single unified rotation pipeline via `rotateExternalSession` / `finishExternalSessionRotation`.
  - Missing `summary` uses the configured summary path (`pooled` summary or deterministic fallback such as `BuildWorkerFallbackSummary` for workers and `rotationFallback` -> `wscompact.BuildEvidenceFallbackSummary` for leads), never an in-place native-first bypass.
  - Static launch instructions / worker system prompts are installed strictly via fresh-session launch (`startLead` / `startWorker` / Codex `developer_instructions`), never duplicated into the `<ws-restore>` `user` recovery message on rotated sessions.
  - If harness-native auto-compaction fires before `ws` acts on a `ws`-mode session, do not inject another full `<ws-restore>` into the retained native thread; coalesce with any pending managed compaction and schedule a managed rotation at the next safe boundary (the earliest safe tool boundary per `(2776)`) while holding parent worker settlement until recovery finishes.
  - Explicit `compaction.worker_mode=native` and `compaction.lead_mode=native` config settings remain honored for backwards compatibility, and Werk's in-process durable compaction (`internal/werk/compaction.go`) stays intact.
  - *Rejected:* Removing only the worker branch while keeping `req.auto` lead native-first (leaves role/trigger asymmetry); keeping `(1829)=a` native-first with an added floor-rise fallback (preserves unnecessary in-place complexity and Codex `replacement_history` risk).
- **(2769)=a (refined per owner feedback) — Add lean worker lifetime compaction cap and post-rotation payload sanity without a multi-cycle floor-rise tracker:** Because fresh native session rotation eliminates in-place retained-history floor creep structurally, do **not** add a multi-cycle in-place floor-rise tracking state machine. Instead, add two focused Phase 2 guards:
  1. A **session-lifetime runaway guard**, not reset by manual `ws/compact` or resumed turns. `(2784)=a` supersedes item 1's original "cap that halts continuation with a `blocked` diagnostic": a monotonic per-session post-rotation-floor warning counter, with a non-blocking advisory every `5` warnings.
  2. A **single post-rotation restore-payload budget & initial-context sanity guard** that bounds oversized dynamic restore blobs (agenda/mail truncation beyond budget instead of nudge-only) and alerts if a freshly rotated session's initial post-restore context still exceeds `55%` of the context window.
  - *Rejected:* Separate ticket for runaway guards (leaves `effort=persistent` workers exposed to multi-hour infinite rotation loops); multi-cycle in-place floor-rise tracker (obsolete clutter once sessions rotate cleanly).
- **(2778) Scope of the `(1829)=a` reversal over earlier native-first records:** Under `compaction.lead_mode=ws` / `compaction.worker_mode=ws`, `(2768)=a` also supersedes `(119)=b` (261124-feat-ws-managed-compaction: no-arg `ws/compact` from a `ws`-mode lead goes straight to native `/compact`) and the "ordinary compaction continues to use native-first" behavior recorded in `41eacdcf286`; a no-arg `ws/compact` rotates with a pooled/deterministic fallback summary. Under explicit `lead_mode=native` / `worker_mode=native`, no-arg `ws/compact` keeps its native `/compact` routing. `41eacdcf286`'s process-replacement rule for pending/pinned account slots is unchanged (rotation already replaces the process). Citation: `(2768)=a` lists manual MCP `ws/compact` "with or without `summary`" in the unified pipeline and keeps explicit native modes honored.
- **(2779) Restore-payload bound is an agenda-section hard cap, not a new whole-bundle ceiling:** Hard-cap the rendered agenda section of the dynamic `<ws-restore>` bundle (agenda loop of `renderSessionStateBody` as reached from `renderHostedRestoreBundle` / `renderHostedRestoreBundleWithMail` in `agents-plugin-tool/internal/mcp/workflow_manual.go`; non-restore `workflow_state` rendering may keep its uncapped output) at `8 KiB`, turning the existing `agendaSizeNudgeThreshold` (`8192`) into an enforced cap: render agenda values as compact (not pretty-printed) JSON, keep the `implement` work-target key and session key intact, and replace values past the cap with a truncation marker naming the dropped keys and their byte sizes so the agent can recover them via `agenda.list` / `workflow_state` (whose uncapped rendering is the recovery path). Other restore sections keep their existing hard budgets in `agents-plugin-tool/internal/wscompact/` (`DialogBytes`, `RereadBytes`, `WorkerTaskBytes`, `ToolBodyBudgetBytes`, `restoredMailMaxBytes`, …). Agenda-section cap over a new single whole-bundle byte ceiling - every other dynamic section already has an enforced budget, the observed oversized dynamic component was agenda JSON, and a whole-bundle ceiling would need a new cross-section truncation priority order that risks cutting mail/dialog the Constraints forbid dropping.
  - *Rejected:* A new whole-`<ws-restore>` byte ceiling across all sections.
- **(2781) Warning-counter storage mirrors the `cmpCount` / `seedCompactions` pattern (T0):** The `(2784)=a` compaction-warning counter is a new monotonic in-memory per-conversation counter beside `cmpCount` (`internal/wsagent/runner_conv.go`). It is published as an additive `omitempty` integer on the live state/snapshot row next to the existing `Compactions` / `CompactOrigin` fields (`internal/wslive/state.go`, `snapshot.go`, `snapshot_extra.go`) and re-seeded on runner restart from the restored row, exactly as `seedCompactions` does in `spawn_live.go` (raise-only, never lowered). Like `seedCompactions`, re-seeding applies only while the restored row is still held; if the row is gone, the counter restarts from `0`. That only delays the next advisory, which is acceptable because advisories are non-blocking. The existing `cmpCount` stays the total-compaction telemetry and feeds the advisory's "total rotations" field. Additive `omitempty` row field re-seeded from the restored row, over counting persisted ring warning events at restart - the ring is retention-bounded, so eviction would silently lower the count, and the restart scan costs extra I/O. Old readers ignore the unknown JSON field and new readers default it to `0`, so this stays T0; the T0 check covers it.
  - *Rejected:* Re-seeding by counting ring warning events (undercounts after ring eviction); a new `Record` field (the counter is live-state telemetry, not session identity).
- **(2775) Warning counter and durable warning event apply to every session; parent mail only to hosted workers' parents:** Every `ws`-mode hosted session (lead or worker) keeps the `(2784)=a` warning counter and emits the durable advisory warning event at each multiple of `5`. The parent-lead advisory mail fires only for hosted workers, because leads have no parent to mail (lead-confirmed refinement of `(2784)=a`).
- **(2776) Managed rotation after harness-native auto-compaction runs at the earliest safe tool boundary:** On a `ws`-mode session, after a harness-native auto-compaction (Phase 1 item 3), schedule the managed rotation at the earliest safe tool boundary using the existing `cutAtToolBoundary` / `consumeCompactCut` machinery, not at end of turn. If a turn-end wait is unavoidable for some harness, inject only a lean session-key note (never a full `<ws-restore>`) in the meantime. Earliest tool boundary over end of turn - on `PromptPersists=false` harnesses (Codex) it is unconfirmed whether static instructions survive in-place `thread/compact`, so a turn-end wait could leave a persistent-effort worker without its prompt or session key for hours. Refines `(2768)=a`'s "next safe turn boundary" wording.
  - *Rejected:* Waiting for end of turn.
- **(2777) 55% sanity source and timing:** The post-rotation check takes one reading per rotation: the input tokens of the first usage report after the restore bundle is delivered (the first model request's usage / `UsageContext` update), compared against the harness-reported `conv.contextWindow` (`internal/wsagent/runner_conv.go`). It does not read at the end of the first turn: a mid-turn tool-boundary rotation or a `resume=true` continuation can keep that turn running for hours, so an end-of-turn reading would measure regrown context, not the initial post-restore floor that `(2769)=a` and `(2784)=a` target. When the window is unknown (`0`), the check is skipped without a warning. `conv.contextWindow` over a per-model table - each harness already reports the window, and a static table would drift from harness-reported values.
- **(2784)=a (supersedes the hard cap in `(2769)=a` item 1) — Floor-triggered, non-blocking compaction-warning counter with an advisory every 5 warnings:** Owner directive (translated): "Each time a session is at or above 55% right after a rotation, add 1 to that session's compaction-warning counter (monotonic, never reset); warn once it accumulates 5, and every 5 after that."
  1. No hard kill and no blocking: never halt, block, settle, or reject input on any session because of compaction or warning counts. Healthy rotations (post-rotation initial context `< 55%`) never increment the counter or warn, however many rotations occur.
  2. Each time a session's post-rotation initial-context check (`(2777)`; skipped when `conv.contextWindow == 0`) reads `>= 55%` of `conv.contextWindow`, increment that session's compaction-warning counter by `1`. The counter only increases and is never reset across compactions, resumed turns, or restarts (storage per `(2781)`).
  3. When an increment brings the counter to a multiple of `5` (`count > 0 && count % 5 == 0`: `5, 10, 15, ...`), emit one non-blocking advisory. Milestones are evaluated only on increments, never on restart re-seed: a re-seeded count was already reached step by step, and its milestones were emitted, by the previous runner. The advisory is: a durable warning log/event for every session, and for hosted workers also an advisory mail to the parent lead reporting the warning count, total rotations (`cmpCount`), and the post-rotation context ratio, so the parent can inspect, steer, or `agent.interrupt` it. The session keeps running uninterrupted.
  - Rationale: the 24-36x loop came from in-place `<ws-restore>` floor creep (36K -> 105K), which Phase 1 rotation, static-prompt dedup, and the `(2779)` agenda cap eliminate structurally. A recurring high post-rotation floor is the remaining symptom worth surfacing; a hard kill risks aborting healthy long-running `xlarge` / multi-phase workers mid-handoff.
  - *Rejected:* (i) a hard terminal `blocked` kill at a fixed compaction count (surprise-kill risk on healthy long workers); (ii) warning on total compaction count regardless of floor ratio (noisy on legitimate long workers whose post-rotation floor stays `< 55%`); (iii) a parent re-grant allowance state machine; (iv) a rapid-recompact velocity circuit-breaker; (v) falling back to native in-place compaction without `<ws-restore>` (reintroduces the original failure mode).
- **Compatibility Tier — T0 transparent (daemon-internal):** Unified worker/lead rotation reuses existing `Record` fields (`ReplyID`, `WSKey`, `Parent`, `SessionID`, `SessionFile`), `PendingCompaction` stages, `audit_capture`, `startLead`/`startWorker`, `ws/compact` arguments, and existing `compaction.*` config keys without adding required on-disk schema fields or breaking old callers; the only new persisted field is the additive `omitempty` warning counter on the live state/snapshot row (`(2781)`). Verify final directional old/new read-write scenarios against `ai-docs/manuals/release-compatibility.md` before landing.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Implementation Conventions (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (if any shipped playbook or agent-facing string changes)
  - `ai-docs/manuals/release-compatibility.md` (cross-version T0 verification)
  - `ai-docs/manuals/performance.md` (bounded hot-path I/O and restore payload sizing)
  - `ai-docs/manuals/testing.md` (event-driven sync, deterministic tests, `-race` safety)
  - `ai-docs/manuals/ws-mcp.md` (if `internal/mcp/` restore rendering or compact dispatch is touched)
- **Preserve existing invariants during rotation:**
  - Logical identity (`ReplyID`, `WSKey`, `Parent`), mailbox routing and held-mail ownership (`compaction_restore.go`), worktree `cwd` and parent authority re-admission (`startWorker`), pending account-slot switches (`PendingAccountSlotID`, `targetSlotID`, `slotOverrideRev`), nested tool-envelope cut semantics (`cutAtToolBoundary` / `consumeCompactCut`), crash-recovery `PendingCompaction` handoffs, and authoritative dashboard audit logs (`native_discard_lifecycle.go`).
  - Do not drop real user/parent messages or unread mailbox deliveries during payload bounding; deduplication/truncation applies only to repeated/oversized restore scaffolding and historical restore blocks.
- **Coordination with 261212-feat-harness-model-default-instructions (ready):** Both tickets edit instruction composition and restore-time instruction handling (`composeInstructionsWithBytes` / `restoreInstructionsText`). Whichever lands second rebases its no-duplication tests onto the other. Once `ws`-mode compaction always rotates, every managed compaction is a fresh-thread setup event under that ticket's (53) and applies pending harness/model instructions.

## Prior Decisions

- 9a1334e27c0d (2026-11-30, commit): "(1829)=a: Added native-compact-first 2-stage fallback for summary-less ws-mode compaction (worker forced/overflow/summary-less compact and lead overflow/Stage-2 recovery) in `internal/wsagent/compaction.go`" — bearing: contradiction-candidate
- 48ecaeed23be (2026-11-30, commit): "Implements compaction v2 decisions (1828=a structured summary schema with legacy string compat, 1829=a native-first compaction with automatic ws-restore fallback on failure/no-shrink/crash/EOF/timeout" — bearing: contradiction-candidate
- 41eacdcf286 (2026-11-30, commit): "Pending authenticated slots and pinned targetSlotID/slotOverrideRev requests require process replacement, including summary-capable processes and worker resume=false; ordinary compaction continues to use native-first." — bearing: constrains
- e1184fae87b1 (2026-12-05, 261205-feat-compaction-summary-carryover-and-rolling-dialog): "Kept BuildRingDialog rolling across prior RingCompact cuts up to DialogBytes while anchoring LastCompactAt and post-cut delta (HasPostCutDelta / BuildPostCutRingDialog / BuildWorkerFallbackSummary)" — bearing: supports
- ed23d0e0a54a (2026-11-25, 261124-feat-ws-managed-compaction): "Preserved (1539)=a (opt-in native default) and (119)=b (direct no-arg ws/compact bypasses Stage 1 steer straight to native /compact)." — bearing: contradiction-candidate (superseded in `ws` mode by (2778))

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/compaction.go, compaction_restore.go, agents-plugin-tool/internal/mcp/, agents-plugin-tool/internal/wscompact/ |
| scope.surface | cross-module | wsagent, wscompact, mcp, wslive touched across phases |
| scope.new_public_symbol | unknown | Phase 2 advisory/agenda-cap symbols not named in ticket |
| scope.new_type_contract | unknown | additive omitempty warning-counter row field (2781); advisory mail body and warning/diagnostic event shape not specified |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/compaction_v2_test.go (TestNativeFirstFallbackPreservesSessionOnShrink), compaction_test.go |
| complexity.reuse_points | confirmed | rotateExternalSession compaction.go#L1554, finishExternalSessionRotation compaction.go#L1641, startLead runner_lead_start.go#L24, startWorker runner_process.go#L173, BuildWorkerFallbackSummary wscompact/worker_fallback.go#L23 |
| complexity.side_effect_risk | high | rotation changes session lifecycle for every ws-mode worker and lead |
| risk.correctness | high | nested tool-envelope cuts, account-slot pins, mailbox delivery must survive rotation |
| risk.fit | moderate | reverses prior (1829)=a; reuses existing rotation path |
| risk.test | high | race-sensitive multi-harness lifecycle tests, 40m mcp race run |
| risk.security_or_contract | moderate | authority re-admission on startWorker; T0 compat claimed but unverified |

## Phases

### Phase 1: Unify ws-Managed Compaction Onto Fresh Session Rotation Across All Roles and Harnesses

Replace the role/trigger-split native-first branch with one shared rotation lifecycle for all `ws`-mode hosted sessions:

```text
request/coalesce
  -> establish safe boundary (preserving nested tool-envelope accepted cuts)
  -> capture checkpoint inputs (excluding prior <ws-restore> blocks from dialog)
  -> obtain bounded summary (caller summary, pooled summary, or deterministic fallback)
  -> retire native holder (preserving pending account-slot / slot-override semantics)
  -> start fresh native session (startLead or startWorker with original cwd, authority, and static instructions)
  -> commit checkpoint and PendingCompaction recovery handoff
  -> deliver ONE dynamic <ws-restore cause="compaction"> bundle (no static prompt duplication)
  -> resume or settle according to request intent
```

**Scope:**
1. Remove `wantsNativeFirst` in `internal/wsagent/compaction.go` (`conv.compactIdle`) so `ws`-mode workers and automatic leads rotate via `rotateExternalSession` / `finishExternalSessionRotation` just like manual leads, using pooled or deterministic fallback summaries when `summary` is omitted.
2. Eliminate static prompt duplication in `appendRestoreInstructions` on rotated sessions (and Codex worker launches): static system prompts/playbooks are installed solely through the fresh-session launch path (`developer_instructions` / launch args), never re-appended to the `<ws-restore>` `user` recovery message. In `restoreInstructionsText` (`internal/wsagent/compaction.go`), mirror the existing lead gate (`compactRotated && ComposedLeadInstructions`) for workers: return no `c.systemPrompt` when the worker was just rotated through `startWorker`, which re-installs it (`runner_process.go`, Codex `developerInstructions`). The in-place native path kept for explicit `worker_mode=native` (item 4) must still re-send the static prompt where `PromptPersists=false`, because nothing re-installs it there. Ensure checkpoint dialog reconstruction excludes prior `<ws-restore>` recovery messages.
3. Reconcile harness-native auto-compaction on `ws`-mode sessions (Codex `contextCompaction`/`thread/compacted`, Claude native compact, AGY usage-drop inference): coalesce with pending compaction, suppress repeated `<ws-restore>` injection into the retained native thread, and schedule a managed rotation at the next safe boundary (the earliest safe tool boundary per `(2776)`) while holding parent worker settlement until recovery completes.
4. Keep explicit `lead_mode=native` / `worker_mode=native` settings working as configured and keep Werk's in-process durable compaction (`internal/werk/compaction.go`) untouched.
5. Update existing compaction tests (replacing `(1829)=a`-specific assertions such as `TestNativeFirstFallbackPreservesSessionOnShrink` where they assert `ws`-mode native-first retention) and add targeted `-race` regression tests covering:
   - Summary-less `ws/compact` on Codex, Claude, AGY, and Pi-RPC workers (Pi-RPC also took the `(1829)=a` native-first branch) rotating cleanly via `startWorker` without duplicating `c.systemPrompt` in the recovery message; explicit `worker_mode=native` in-place compaction on a `PromptPersists=false` harness still re-sends the static prompt.
   - Automatic lead compaction rotating cleanly instead of staying in-place.
   - Native auto-compaction firing mid-turn on a `ws`-mode Codex worker deferring to a single managed rotation at the next safe boundary without stacking `<ws-restore>`.
   - Nested tool-envelope cut (`mcp__ws__compact` accepted before enclosing `exec` abort), pending account-slot switches, and mailbox arrival during rotation.

**Verification:**
- Every regression case listed in Scope item 5 exists as a named test and passes.
- `go test -race -count=1 ./internal/wsagent/... ./internal/wscompact/... ./internal/mcp/...` (using `-timeout 40m` for `./internal/mcp/...`) passes with zero flakes.
- `go vet ./...` passes cleanly.

### Result (1f98cb9f45) - 2026-12-13

Landed on `impl/develop/hurt-putt-ebook` (`b439a88497..1f98cb9f45`):
- **Unified rotation (scope 1, 4)** in `645e484f97`.
  - `compactIdle` now sets `req.rotate` for every summary-less ws-managed request.
  - The role/trigger `wantsNativeFirst` split is gone.
  - `ws/compact` reports ws-managed queuing for every ws-mode session.
  - The dashboard `/compact` on a ws worker stages a direct rotation; ws leads keep their Stage-1 steer.
  - Explicit `lead_mode=native` / `worker_mode=native` and durable Werk are unchanged.
- **Static prompt dedup (scope 2)** in `645e484f97`.
  - `restoreInstructionsText` returns no worker `c.systemPrompt` while `compactRotated`, because `startWorker` re-installs it.
  - `coldRestartPendingAccountSlot` marks its restore as a fresh launch.
  - Native-mode in-place compaction on a `PromptPersists=false` harness still re-sends the prompt.
  - `wscompact` ring dialog reconstruction and `HasPostCutDelta` drop leading `<ws-restore>` scaffolding from prior recovery messages and keep any real input that follows.
- **Native auto-compaction reconcile (scope 3)** in `4f934f23f3` and `082e15b2fa`, mainly `compaction_native_reconcile.go`.
  - On a ws-managed session, a non-rotated `CompactEnd` no longer queues a restore or static prompt into the retained thread.
  - It no longer drops a queued crossing request, and it does not bump `compactTurnRotations`.
  - Instead it coalesces into or stages one `nativeReconcile` rotation at the earliest safe tool boundary (`cutAtToolBoundary` / `consumeCompactCut`), holding a worker's parent report while a continuation is owed.
  - A natural or failed turn end drops only the resume intent that reconciliation itself added (`reconcileOwnsResume`); a caller's explicit `ws/compact` resume survives.
  - Uncuttable but steerable harnesses get one lean session-key note.
  - Reconcile requests bypass the auto no-delta drop and a second Stage-1 steer, and let the queued rotation own pending account-slot replacement.
- **Dead code removed** in `1f98cb9f45`: the now-unreachable native-first fallback machinery (`nativeCompactFallback`, `recoverNativeCompaction`, `stageNativeFallbackRotation`, `fromNativeNoShrink`, `withoutNewestRingCompact`, `compactRecoveryHold`). Lead `native_fallback_percent` Stage-1 deferral is kept.
- **Tests (scope 5).**
  - New:
    - `TestWSWorkerSummarylessCompactRotatesAcrossHarnesses` (Codex/Claude/AGY/Pi-RPC)
    - `TestNativeWorkerModeInPlaceCompactionResendsStaticPrompt`
    - `TestWSLeadAutoCompactionRotates`
    - `TestWSManualLeadSummarylessCompactRotates`
    - `TestWSWorkerDashboardCompactRotates`
    - `TestColdRestartAccountSlotNoStaticPromptDuplication`
    - `TestWSRotationPreservesNestedToolEnvelopeCut`
    - `TestWSRotationCommitsPendingAccountSlot`
    - `TestWSRotationDeliversMailArrivingDuringRotation`
    - `TestRingDialogExcludesPriorRecoveryMessages`
    - the `TestWSNativeAutoCompaction*` family (mid-turn single rotation, natural end without resume, coalescing, lean note, coalesced explicit resume survives)
    - `TestNativeModeAutoCompactionStillRestoresInPlace`
    - `TestWSUsageDropCompactionSchedulesRotation`
  - Native-first-only tests were rewritten for direct rotation or pinned to explicit native mode.
  - Tests asserting only removed behavior were deleted: `TestCompactionNativeDuplicateSummaryPreservesRecovery`, `TestCompactionNativeRecoveryCompanionCrashNotification`, `TestCompactionNativeResetClearsFallback`, and native-first timeout/EOF/holder-exit subcases.

Verification:
- `go build ./...` and `go vet ./...` (module-wide, from `agents-plugin-tool/`) are clean. `TestTestwaitRatchet` passes. Every named test passes in isolation.
- `go test -race -count=1 -parallel 4 -timeout 40m -skip '^TestCommonCodeHasNoHarnessNameBranch$' ./internal/wsagent/... ./internal/wscompact/...`: `wscompact` ok (125s).
- `wsagent` (348s) had one failure, `TestDeleteIdleWorktreeExecJobs`, which is unchanged on this branch. Its forked `git config` child hit a ThreadSanitizer runtime `CHECK failed` (`tsan_rtl.cpp:94`) and exited 66. It passes `-race -count=5` in isolation.
- No `DATA RACE` reports.

Known pre-existing exceptions, outside this ticket:
- `TestCommonCodeHasNoHarnessNameBranch` already fails on base: the `"pi:"` reseed lookup in `spawn_live.go` from `b9469c415c` exceeds its allowlist. It is skipped by the upstream lead's instruction; that test and `spawn_live.go`'s literals are left untouched. The c29c0d27d9 allowlist bump was reverted in 6964820641.
- Full default-parallel `wsagent` race runs can hang on the darwin `forkExec` + `wsstate.CloneProjectDir` mutex stall. That is fixed separately on `impl/develop/fix-wsstate-clone-dir-mutex`, hence `-parallel 4`.
- Isolated passes of `TestWerkInterruptAbortsTheTurnAndTheSessionStays` and `TestChildWaitingExpiryRetriesAfterFailedClose` were observed after one-off full-run failures.
- `./internal/mcp/...` race is folded into the Phase 2 integrated run, because Phase 1 changed no `internal/mcp` files.

Decisions:
- T0: only runtime-only request flags (`nativeReconcile`, `reconcileOwnsResume`); no new persisted fields or arguments.
- Real native `CompactEnd` events keep `cmpCount` / `cmpLast` telemetry.

### Phase 2: Post-Rotation Floor Warning Counter, Restore Budget, and Observability

Builds sequentially on Phase 1's unified rotation pipeline to close the remaining runaway-token vectors without adding redundant multi-cycle floor-rise state machines.

**Scope:**
1. **Floor-triggered compaction-warning counter and advisory (`(2784)=a`, `(2775)`, `(2781)`):** On every `ws`-mode hosted session, each post-rotation initial-context check (item 2) that reads `>= 55%` of `conv.contextWindow` increments a monotonic per-session compaction-warning counter by `1`. The counter is never reset (manual `ws/compact`, resumed turns, runner restart) and is stored per `(2781)`: in memory beside `cmpCount`, published as an additive `omitempty` live-row field, and raise-only re-seeded on restart like `seedCompactions`. Healthy rotations (`< 55%`) never touch it. At each multiple of `5` (`5, 10, 15, ...`; internal T0 constants, no new config surface), emit one durable warning log/event for the session. For hosted workers, also send one non-blocking advisory mail to the parent lead with the warning count, total rotations (`cmpCount`), and the post-rotation context ratio. Never halt, block, settle, or reject input because of either counter; the session keeps running.
2. **Post-rotation restore-payload budget & initial-context sanity:** Bound the dynamic `<ws-restore>` payload per `(2779)`: hard-cap the rendered agenda section at `8 KiB` in `internal/mcp/workflow_manual.go` (compact JSON, truncation marker listing dropped keys and sizes, `implement` work target and session key preserved) instead of relying solely on the 8KiB advisory nudge; other sections keep their existing `internal/wscompact/` budgets. At the first usage report after a rotation's restore bundle is delivered (not at the end of the first turn), compare the reported input context against `conv.contextWindow` (`(2777)`; skip when `0`); a reading `>= 55%` records a structured diagnostic event for observability and feeds item 1's counter (parent visibility comes only through item 1's every-5 advisory).
3. **Observability parity:** Ensure dashboard/ring compaction telemetry (`CompactionBytes`, rotation count, compaction-warning count) accurately reflects the rotated session's actual delivered restore size and cumulative rotation count.
4. **Tests:** Add deterministic unit/integration tests for:
   - warning-counter persistence across manual compactions, resumed turns, and runner restart (raise-only re-seed from a held restored row, per `(2781)`, with no advisory re-emitted on re-seed);
   - healthy rotations (`< 55%`) never incrementing the counter or warning, even after many rotations, including a long post-rotation turn whose context grows past `55%` after a healthy first usage reading (`(2777)`);
   - a durable warning event at warning counts `5` and `10` and none at `4` or `6`-`9`; for a hosted worker, a parent advisory mail at those same counts, and for a lead, the event without mail (`(2775)`);
   - the session continuing to run and accept input after each advisory (`(2784)=a`);
   - oversized agenda payload bounding (`(2779)`);
   - the `>= 55%` check skipped when `contextWindow` is unknown (`(2777)`).

**Verification:**
- Every Scope item 4 test exists as a named test and passes.
- `go test -race -count=1 ./internal/wsagent/... ./internal/wscompact/... ./internal/wslive/... ./internal/mcp/...` (with `-timeout 40m` for `./internal/mcp/...`) and `go vet ./...` pass cleanly.

### Result (6ebb3138ff) - 2026-12-13

Landed on `impl/develop/hurt-putt-ebook` (`4024b6c997..6ebb3138ff`):
- **Floor warning counter and advisory (scope 1, 2)** in `93a6220927`, mainly `compaction_floor.go`.
  - A ws-managed rotation arms a one-shot `compactFloorCheck`.
  - Restore delivery acceptance (`acceptPendingCompactionNote`) advances it. The first positive usage sample after delivery is the only reading for that rotation, so later growth within a turn never counts. An unknown `contextWindow` skips the check.
  - A reading `>= 55%` increments the monotonic `cmpWarn` and writes a `KindSystem` audit event with subkind `compaction_floor_high`.
  - Every 5th warning also writes `compaction_floor_warning` and a log line. For a hosted worker, it sends an async parent advisory via `deliverSupervisorAlert`; a lead gets no mail. The session keeps running.
  - Healthy readings touch no files.
  - The counter is an additive `compactionWarnings,omitempty` field through the wslive agent row, snapshot extra, dashboard overview, and HUD projections. `spawn_live` re-seeds it raise-only from a held restored row without re-emitting an advisory.
- **Restore agenda cap (scope 2)** in `1c0078ac22`.
  - `renderRestoreAgenda` (`internal/mcp/workflow_manual.go`) caps the hosted `<ws-restore>` agenda section at 8 KiB of compact JSON.
  - `implement` is reserved first; the remaining keys are filled greedily in alphabetical order.
  - Dropped keys and their sizes are listed in the `note: agenda section capped at 8192 bytes for this restore; omitted keys: ... Read them in full with workflow_state.` marker.
  - The session key stays in the bundle header, and `workflow_state` stays uncapped and pretty-printed.
- **Observability (scope 3):** `beginTurn` already publishes the delivered restore bytes on the continuation turn, so this phase only adds regression coverage. `TestRotationTelemetryReportsDeliveredRestoreBytes` pins `CompactionBytes` to the delivered bundle and the rotation count to one step per rotation.
- **Harness-switch fix** in `6ebb3138ff`: `finishExternalSessionRotation` arms the floor check only when `req.target == nil`.
  - On a harness switch, calling `wsManagedCompaction()` re-populated the compaction-mode cache that the switch had just cleared, which broke `TestSwitchHarnessIdleLeadAndPostSwitchState`.
- **Tests (scope 4):**
  - `wsagent`:
    - `TestCompactionWarningHealthyRotationsNeverCount`
    - `TestCompactionFloorCheckSkippedWithoutContextWindow`
    - `TestCompactionFloorCheckReadsFirstUsageAfterRestoreDelivery`
    - `TestCompactionWarningEventAndAdvisoryAtMultiplesOfFive`
    - `TestCompactionWarningSessionKeepsRunningAfterAdvisory`
    - `TestCompactionWarningCounterPersistsAcrossCompactResumeAndRestart`
    - `TestRotationTelemetryReportsDeliveredRestoreBytes`
    - `TestCompactionFloorHealthyObservationTouchesNoFiles`
  - `wslive`: `TestAgentRowCompactionWarningsRoundTrip`.
  - `mcp`:
    - `TestHostedRestoreBundleCapsOversizedAgenda`
    - `TestHostedRestoreBundleImplementAloneExceedsCap`
    - `TestWorkflowStateAgendaRenderStaysUncapped`
    - `TestHostedRestoreBundleSmallAgendaHasNoMarker`
  - The dashboard overview and HUD projection tests were extended.

Verification:
- Static and targeted checks pass:
  - `go build ./...` and `go vet ./...` are clean.
  - Each new named test passes in isolation.
  - After `6ebb3138ff`, `go test -race -count=3` of `TestSwitchHarnessIdleLeadAndPostSwitchState` plus the floor, warning, and telemetry tests is ok.
- Package runs used `go test -race -count=1 -parallel 4 -timeout 40m`:
  - `wscompact`: ok (126s).
  - `wslive`: ok (35s).
  - `mcp` (1336s): one failure, `TestToolCatalogTiersAndBudget`. The full lead catalog is 30011 bytes against a 30000 budget. It fails the same way when run alone, and this branch changes no tool definitions.
  - `wsagent` after `6ebb3138ff` (344s; scan test skipped): one failure, `TestRootEscalationRunnerLiveNonceAndTimeout`. The root `HolderSeq` changed 2→3 around a lazy holder-cursor flush. It passes `-race -count=8` in isolation, and no non-test change on this branch touches `HolderSeq` or `persistSeq`.
  - The earlier pre-fix `wsagent` run also failed `TestClaudeChildNativeAutoAttachRecovery` (`git rev-parse`: not a repository). It passes `-race -count=3` in isolation.
  - None of these four packages reported a `DATA RACE`.
- `wsdashboard`: the extended overview and HUD tests pass. The failures below all reproduce with `-count=3` in isolation and reference no compaction-warning, overview-agent, or HUD symbols:
  - Audit time-bomb fixtures, from `auditBase` 2026-11-20 with 7-day retention: `TestAuditLiveRingCutAndStaleCursors` and `TestAuditLiveStoredTruncBody`.
  - Other audit tests: `TestAuditCaptureKeepsUpDuringALongSearch` and `TestAuditSessionSeenDoesNotPreloadRings`.
  - `TestBoardJSONGoldenParity`: stale whiteboard golden.
  - `TestDevLiveRigStudioErrors`: the untracked generated `companion-rig-studio-author.mjs` is not built in this worktree.
  - A `DATA RACE` in `TestCompanionLeadNudgeDaemonCloseCancelsWindow` (`companion_lead_nudge_test.go:755` vs `lock_history.go:146`).
- Reviews of `b439a88497..1c0078ac22`:
  - `code-review-lite`: CLEAN (0/0/0).
  - `code-review-performance`: CLEAN, with two optional Minor notes that were not applied: a `<ws-restore` substring pre-check in `wscompact/ring.go`, and `renderRestoreAgenda` building omitted sections before the budget check.
  - The `6ebb3138ff` one-line guard landed after review.

Decisions:
- T0 compatibility:
  - `compactionWarnings` is additive and `omitempty`. Old readers ignore it, and new readers default it to 0.
  - An old daemon's fixed-struct snapshot rewrite (`snapshot_throttle.go`, `wslive.ReadSnapshot`) can drop the field, restarting the counter at 0. That is held-telemetry loss accepted by (2781); no preservation of unknown fields by old writers is claimed.
  - The new audit subkinds are additive `KindSystem` events. There are no new tool arguments, config keys, or persisted `Record` fields.
- Floor-check scope: the check reads exactly one sample per ws rotation, after restore delivery. Harness-switch rotations do not arm it.

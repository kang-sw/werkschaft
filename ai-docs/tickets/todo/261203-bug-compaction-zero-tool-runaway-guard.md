---
title: "도구 호출 없는 폭주 턴 컴팩션 에스컬레이션 및 AgY 워치독 메일 스티어 리셋 보호"
blocked-by: 261203-fix-compaction-native-fallback-threshold-120pct
related:
  261203-fix-compaction-native-fallback-threshold-120pct: prerequisite; separates automatic native /compact fallback (120%) and guards queued ws/compact on compaction.go
  261130-feat-ws-agy-worker-silence-watchdog: prior design for AgY 11-minute fallback silence watchdog and steer renewal ((46)=ok)
---

# Guard Zero-Tool-Call Compaction Runaway and AgY Silence Watchdog Mail-Steer Neutralization

## Background

During hosted operation (`p633` / peer `확장`, session `captivityparachuteivylantern`, AgY backend, incident `(56)=a`), a 54-minute mail-wake turn executed with zero tool calls (`tool_call = 0`) and ran away to `outputTokens: 262144` / `totalTokens: 333663` (~145% of the `230k` lead hard cap) without triggering automatic compaction until a manual `/compact` intervened.

Owner decision `(2087)=a` explicitly separated these four `agents-plugin-tool/internal/wsagent/` gaps out of `261203-fix-compaction-native-fallback-threshold-120pct` (in `ready/`) into this dedicated follow-up ticket:

1. **120% overflow escalation is tool-boundary-only:** `escalateHardOverflow()` (`agents-plugin-tool/internal/wsagent/compaction.go#L1424-L1478`) is invoked exclusively from the `ev.ToolBoundary` branch (`agents-plugin-tool/internal/wsagent/runner_events.go#L119-L122`). Incoming `wslive.KindStatus` usage events (`usage_update` in `agents-plugin-tool/internal/wsagent/acp_mapper_turn.go#L252-L267`) run `runner_events.go#L108-L118` and only call `c.steerCompaction(false)` when `!ev.FinalUsage && !ev.LiveCoalescesTurnEnd` — never `escalateHardOverflow()`. Existing test `TestHardCapStage1LeavesTurnRunningStage2OnlyAtBoundary` (`agents-plugin-tool/internal/wsagent/compaction_hardcap_test.go#L28-L58`, specifically `#L38-L42`) pins that status events do not interrupt (the fixture does not open a tool call before those events; agents-plugin-tool/internal/wsagent/compaction_hardcap_test.go#L28-L44), leaving zero-tool-call turns with no escalation path when crossing `120%`.
2. **Stage-1 hard steer is one-shot without a tool boundary (and single-shot on AgY):** `steerCompaction(boundary bool)` (`agents-plugin-tool/internal/wsagent/compaction.go#L1864-L1913`, specifically `#L1880-L1883`) returns early once `c.compactHardSteered` is set whenever `!boundary || c.r.lifecycle(c.rec.Backend).SingleHardCompactionSteer`. Because `KindStatus` passes `boundary == false` (`runner_events.go#L111`) and `AgyBackend` sets `LifecyclePolicy.SingleHardCompactionSteer: true` (`agents-plugin-tool/internal/wsagent/agy.go#L97`, `backend_policy.go#L152-L155`) — since ACP `Steer` submits a full replacement `session/prompt` (`agents-plugin-tool/internal/wsagent/acp_process.go#L301-L327`) — no subsequent hard-cap nudge is delivered during a zero-tool-call runaway turn.
3. **Hard compaction executes only at idle:** `compactIdle()` (`agents-plugin-tool/internal/wsagent/compaction.go#L964-L999`, specifically `#L992-L999`) runs only when `!c.turn` (gated by `canKick()` at `runner_conv_input.go#L408-L427`, reached from `runner_events.go#L115` and post-`endTurn` `kick()`), and `stageHardCompaction()` (`compaction.go#L1345-L1397`) only stages requests for idle dispatch (at `endTurn` in `runner_events.go#L587` and `compactIdle` at `compaction.go#L995`). While a zero-tool-call turn stays open without an interrupt, neither `stageHardCompaction` nor `compactIdle` can run.
4. **AgY silence watchdog neutralization:**
   - Fresh mail-wake turns do arm the watchdog: `mailChanged()` (`agents-plugin-tool/internal/wsagent/runner_conv_input.go#L23-L100`) kicks an idle session through `kick()` with `cmd == nil` (`ordinary == true`, `runner_conv_input.go#L820, #L969-L981`), which calls `c.startModelWait(sentAt)` (`runner_conv_input.go#L980`), setting `modelWaitBoundary = sentAt` and `modelWaitContent = false` (`agy_watchdog.go#L183-L186, #L254-L258`).
   - However, the 120s short log-confirmed headerless-stall timer (`silenceTimerEnabled()` at `agents-plugin-tool/internal/wsagent/agy_watchdog.go#L191-L196`) disables as soon as `c.modelWaitContent` becomes `true`, which occurs on the first `agent_message_chunk`, `agent_thought_chunk`, `ws_activity` holder pulse, or `plan` update (`acp_mapper_turn.go#L155-L157`, `acp_mapper.go#L456`, `agy_watchdog.go#L398-L400`).
   - Meanwhile, the 11-minute fallback timer (`modelNativeIdleRetryFallback = 11 * time.Minute` at `agy_watchdog.go#L51`) is reset to a full 11 minutes on every incoming peer mail steer via `c.modelWaitSteered()` (`runner_conv_input.go#L224, #L234` -> `agy_watchdog.go#L696-L700` -> `resetModelWaitTimer()` at `#L282-L286`), as well as on companion-live ambient steers (`companion_live.go#L246`) and operator inbox steers (`runner_conv_input.go#L395`, `runner_inbox_steer.go#L72`). Consequently, a stalled turn receiving periodic peer mail never reaches the 11-minute silence timeout. Independently, an actively generating runaway turn emitting `ws_activity` or content chunks renews the 11m fallback via `onModelActivity` (`agy_watchdog.go#L420`), confirming that silence detection cannot stop active token runaway — compaction escalation (Gaps 1–3) must bound active runaway while Gap 4 prevents peer/ambient steers from neutralizing genuine silence stalls.

## Open Decision Queue
Last ID: 2094

- `(2092)` [open] [policy] Zero-tool-call mid-turn forced interrupt trigger and grace policy when `usage_update` crosses the overflow ceiling (Gaps 1 & 3).
  - **Context:** `escalateHardOverflow` (`compaction.go#L1424-L1478`) currently runs only at `ev.ToolBoundary` (`runner_events.go#L119-L122`) so mid-tool calls are never aborted (`compaction_hardcap_test.go#L38-L42`), while `stageHardCompaction` / `compactIdle` (`compaction.go#L992-L999, #L1345`) wait for turn end. In a zero-tool-call turn (no pending tool calls, approvals, or owned live execs), `ToolBoundary` never fires. Interrupting mid-generation trades off protecting legitimate long single-response prose/thinking outputs (owner concern `(1472)` in `586c0c2cc`) against bounding runaway token and time cost.
  - **Alternatives:**
    - **(a) Bounded grace window at `>= aboveNativeFallback()` (default `120%`) plus immediate emergency ceiling (Recommended):** When a non-final `KindStatus` (`usage_update`) crosses `aboveNativeFallback()` while no tool call, approval, or owned live `exec` is active, arm a short bounded grace timer (e.g., 30–60s via `c.r.opts.Timer`) or require a second post-steer zero-tool `usage_update` before calling `escalateHardOverflow()` -> `proc.Interrupt()` -> `endTurn` -> hard compaction and resume; trigger immediate interrupt if usage reaches an emergency ceiling (e.g., `135%` of hard) so a single burst cannot run to `145%+`.
    - **(b) Immediate interrupt on `KindStatus` at `>= aboveNativeFallback()` (`120%`) whenever no tool call is in flight:** Simplest and mirrors the tool-boundary `120%` rule, but cancels immediately with no grace window if a single long reply crosses `120%` right before ending naturally.
    - **(c) Steer-only at `120%`, reserving zero-tool-call forced interrupt for a higher emergency ceiling (e.g., `140%`) or turn-duration cap:** Gives maximum headroom to long single-response turns, at the cost of allowing `120%..139%` token burn before intervening.
  - **Recommendation:** **(a)** — protects near-completion long replies with a bounded grace window while guaranteeing deterministic interruption before severe runaway and preserving mid-tool non-interruption (`compaction_hardcap_test.go#L38-L42`).

- `(2093)` [open] [policy] Stage-1 hard steer repeat policy during zero-tool-call runaway turns on `SingleHardCompactionSteer` vs in-turn steer backends (Gap 2).
  - **Context:** `steerCompaction(false)` (`compaction.go#L1864-L1913`, `#L1880-L1883`) suppresses repeat steers whenever `!boundary || SingleHardCompactionSteer`. On AgY (`agy.go#L97`, commit `9f002f66`), `SingleHardCompactionSteer` exists because ACP `Steer` sends a full `session/prompt` (`acp_process.go#L301-L327`) that supersedes the running prompt rather than injecting a lightweight advisory.
  - **Alternatives:**
    - **(a) Keep `SingleHardCompactionSteer` on AgY; allow bounded repeat `usage_update` steers only on non-replacing steer backends (Recommended):** On `SingleHardCompactionSteer` backends (AgY), do not inject repeat replacement prompts and rely on `(2092)`'s zero-tool-call escalation to interrupt and compact; on backends with lightweight in-turn steers (`!SingleHardCompactionSteer`), allow one bounded repeat steer on `usage_update` when crossing `aboveNativeFallback()` (or after a cooldown) with zero tool calls.
    - **(b) Send one escalated "final warning" steer at `>= aboveNativeFallback()` across all steer-capable backends (including AgY):** Narrows `9f002f66`'s `SingleHardCompactionSteer` rule to at most two hard steers (`100%` and `120%`) before `(2092)`'s forced interrupt.
    - **(c) Keep `steerCompaction(false)` strictly one-shot on all backends:** Rely solely on `(2092)`'s forced interrupt after the initial `100%` steer.
  - **Recommendation:** **(a)** — avoids ACP replacement-prompt churn (`9f002f66`) while letting non-replacing harnesses deliver a final nudge before `(2092)` interrupts.

- `(2094)` [open] [policy] AgY 11-minute silence fallback reset policy on incoming peer mail and ambient steers (Gap 4).
  - **Context:** Confirmed decision `(46)=ok` (`261130-feat-ws-agy-worker-silence-watchdog`) resets the 11-minute fallback timer (`modelNativeIdleRetryFallback`, `agy_watchdog.go#L51`) on `modelWaitSteered()` (`agy_watchdog.go#L696-L700`), which is called from peer mail steers (`runner_conv_input.go#L224, #L234`), companion-live ambient steers (`companion_live.go#L246`), and operator inbox steers (`runner_conv_input.go#L395`, `runner_inbox_steer.go#L72`). Repeated incoming peer mail can indefinitely postpone the 11-minute stall cutoff while the model stream remains completely silent.
  - **Alternatives:**
    - **(a) Stop resetting the 11-minute fallback timer on automated/external steers (`steerMail` and `steerCompanionLive`), keeping renewal on operator steers and real `onModelActivity` (Recommended):** Automated peer mail and ambient context pushes do not prove the model stream is alive; if AgY genuinely responds to the steered prompt, `onModelActivity` (`agy_watchdog.go#L420`) renews the timer immediately. Fresh mail-wake turns (`startModelWait(sentAt)` at `runner_conv_input.go#L980`) remain unchanged.
    - **(b) Cap consecutive `modelWaitSteered()` fallback resets without intervening `onModelActivity` (e.g., max 1 reset):** Grants one grace renewal per silence stretch, then refuses further steer resets until actual ACP activity arrives.
    - **(c) Remove fallback timer renewal from `modelWaitSteered()` for all steers (including operator steers):** Rely solely on `onModelActivity` to renew the 11-minute fallback during an active turn (would require updating `TestAgyFallbackRenewsOnPulseAndSteer` at `agy_fallback_watchdog_test.go#L42-L62`).
  - **Recommendation:** **(a)** — closes peer-mail and ambient-steer watchdog neutralization cleanly while keeping operator-steer expectations (`agy_fallback_watchdog_test.go#L42-L62`) intact.

## Decisions

- **`(2087)=a` (Owner confirmed 2026-12-03):** Split the four zero-tool-call compaction runaway and AgY watchdog neutralization gaps out of `261203-fix-compaction-native-fallback-threshold-120pct` into this dedicated follow-up ticket.
- **Short 120s headerless-stall cutoff (`silenceTimerEnabled`, `agy_watchdog.go#L191-L196`) remains disabled after model content (`announced`):** Per `261130-feat-ws-agy-worker-silence-watchdog` (`(60)`), the short log-confirmed cutoff exists exclusively for *headerless* pre-response stalls verified against `acp-worker-*.log`; keeping `!c.modelWaitContent` prevents cancelling live generations. Post-content silence belongs to the 11-minute fallback timer (Gap 4, `(2094)`), and active zero-tool-call token growth belongs to compaction overflow escalation (Gaps 1–3, `(2092)`–`(2093)`).
- **Compatibility Tier (`announced` — T0 transparent, patch-safe):** All changes are daemon-internal runtime orchestration inside `agents-plugin-tool/internal/wsagent/` (in-memory escalation latches/timers, steer gating, and AgY watchdog renewal). No MCP tool or argument, `/mcp` hello contract, persisted `Record`/`PendingCompaction` field, tracker event, or config-manifest schema changes (this ticket reuses `compaction.native_fallback_percent` introduced by prerequisite `261203-fix-compaction-native-fallback-threshold-120pct` (pending 261203-fix-compaction-native-fallback-threshold-120pct)). For the planned RAM-only change, T0 is conditional on leaving all shared readers, writers, and admission rules unchanged; the current config reader decodes string overrides and the writer preserves them on rewrite (agents-plugin-tool/internal/wsconfig/config.go#L34-L40, agents-plugin-tool/internal/wsconfig/config.go#L120-L124, agents-plugin-tool/internal/wsconfig/config.go#L864-L882, agents-plugin-tool/internal/wsconfig/preserve.go#L14-L46). A concrete old/new verdict still requires the final implementation and named version comparison under `ai-docs/manuals/release-compatibility.md`. (Should resolution of `(2092)`–`(2094)` later introduce an optional override key in `wsconfig.Config.Overrides`, additive string-encoded overrides remain T0 per `internal/wsconfig/config.go#L40` and `internal/wsconfig/preserve.go#L14-L46`.)

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Non-overlapping boundary with `261203-fix-compaction-native-fallback-threshold-120pct` (`blocked-by:`):** Do not duplicate or alter `compaction.native_fallback_percent` config/UI/manifest plumbing, `100%..119%` native `/compact` fallback suppression, or queued `ws/compact` protection owned by that ticket. Consume its `aboveNativeFallback()` threshold check once landed (pending 261203-fix-compaction-native-fallback-threshold-120pct).
- **Mid-tool non-interruption invariant:** Never fire zero-tool-call overflow interruption while a tool call, permission approval, or owned live `ws/exec_*` job is active (`compaction_hardcap_test.go#L38-L42`, `agy_watchdog.go#L276-L280, #L295-L297`).
- **Source file-size limit (`git.merge_size_soft_bytes = 40960`):** `agents-plugin-tool/internal/wsagent/compaction.go` is already `90,574` bytes and `runner_conv_input.go` is `39,177` bytes (raw byte lengths verified with `Path.stat().st_size` on 2026-12-03 for both named files); place new zero-tool-call escalation state, timer logic, and helpers in a focused new file (e.g., `internal/wsagent/compaction_zero_tool.go`) and keep changes in `compaction.go`, `runner_events.go`, `runner_conv_input.go`, and `agy_watchdog.go` minimal.
- **Memory-first / zero-I/O interactive paths (`ai-docs/manuals/performance.md`):** Keep all new escalation timers and latches strictly in RAM on `conv` with zero file I/O per event or timer tick, and drive any new timer through `c.r.opts.Timer` for deterministic fake-clock tests (`ai-docs/manuals/testing.md`, no raw `time.Sleep`).
- **Test execution (`remote-build-w5090`):** Run Go vet and `-race` tests on remote `w5090` rather than locally.

## Prior Decisions

- 261203-fix-compaction-native-fallback-threshold-120pct (2026-12-03, Decisions): "Preserve existing idle-only soft advisory behavior" — bearing: constrains
- bd7cec4d (2026-12-03, commit): "Deferred the 4 zero-tool-call 145% compaction runaway gaps ((2087)=a) out of ticket 1 into a separate follow-up ticket." — bearing: supports
- 9b1f6c27 (2026-12-01, commit): "An adapter-side atomic boundary stamp invalidates queued events when subsequent tools, model output, or turn completion have already been mapped." — bearing: constrains
- 261130-feat-ws-agy-worker-silence-watchdog (2026-11-30, Result): "ACP activity and steering renew the deadline." — bearing: constrains
- b5b1c2b8 (2026-11-28, commit): "Rejected: upgrading the queued request to resume=true when Stage 2 interrupts." — bearing: constrains
- 05797bd3 (2026-11-27, commit): "escalateHardOverflow runs only from the ev.ToolBoundary branch in runner_events.go before steerCompaction" — bearing: constrains
- 9f002f66 (2026-11-27, commit): "Move Agy's single-hard-compaction-steer behavior behind LifecyclePolicy.SingleHardCompactionSteer on AgyBackend" — bearing: constrains
- 586c0c2cc (2026-11-21, commit): "turn off ws's silence watchdog, because long tool-call generation on neon looks like a stall and the cancel discards the edit" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsagent/compaction.go`, `compaction_zero_tool.go` (new), `runner_events.go`, `runner_conv.go`, `runner_conv_input.go`, `agy_watchdog.go`, `companion_live.go` |
| scope.surface | internal | daemon-internal compaction escalation, steer gating, and AgY watchdog timer renewal inside `internal/wsagent`; no new MCP/CLI/config/wire surface |
| scope.new_public_symbol | no | internal `conv` helpers/timers only; reuses `compaction.native_fallback_percent` from prerequisite `261203-fix-compaction-native-fallback-threshold-120pct` |
| scope.new_type_contract | no | in-memory loop-owned fields on `conv`; no serialized record, IPC, or manifest contract change (T0) |
| scope.test_surface | existing | `agents-plugin-tool/internal/wsagent/compaction_hardcap_test.go`, `compaction_queued_hardcap_test.go`, `agy_fallback_watchdog_test.go`, `agy_watchdog_test.go` |
| complexity.reuse_points | confirmed | `escalateHardOverflow`, `steerCompaction`, `stageHardCompaction`, `compactIdle`, `aboveNativeFallback()` unlanded (pending 261203-fix-compaction-native-fallback-threshold-120pct); other listed reuse points read in the current tree, `modelWaitSteered`, `c.r.opts.Timer` |
| complexity.side_effect_risk | high | mid-turn interruption cancels live model generation and changes when AgY silence watchdogs interrupt stalled turns |
| risk.correctness | high | must distinguish zero-tool-call runaway from active mid-tool/approval/live-exec execution and compose cleanly with `compactHardInterrupt`, `compactTurnRotationCap`, and `compactNoShrinkCap` |
| risk.fit | moderate | reconciles tool-boundary-only `escalateHardOverflow` (`05797bd3`), `SingleHardCompactionSteer` (`9f002f66`), and `modelWaitSteered` (`(46)=ok`) |
| risk.test | high | requires deterministic fake-timer race tests for zero-tool-call `usage_update` runaway, mid-tool non-interruption, peer-mail silence neutralization, and clean disarm on `TurnEnd`/compaction |
| risk.security_or_contract | moderate | interrupt and continuation behavior must preserve queued resume choices, summaries, and mid-tool safety; T0 remains conditional on unchanged shared formats |

## Phases

### Phase 1: Zero-Tool-Call Hard-Cap Escalation and AgY Watchdog Steer-Reset Guard

*Prerequisite: `261203-fix-compaction-native-fallback-threshold-120pct` landed (providing `aboveNativeFallback()` and `compaction.native_fallback_percent`), and Open Decision Queue items `(2092)`–`(2094)` settled before promotion to `ready/`.*

1. **Zero-tool-call `usage_update` / timer-driven overflow escalation (Gaps 1 & 3, per `(2092)`):**
   - Track whether any tool batch/call is currently open across backends (reusing `c.modelWaitPending` / live batch state, `len(c.approvals)`, and `c.ownsLiveExec()`).
   - Add a focused helper file (`agents-plugin-tool/internal/wsagent/compaction_zero_tool.go`) invoked from `runner_events.go#L108-L118` (`KindStatus` / `usage_update` path) and wired into `conv.loop()` (`runner_conv.go#L732-L848`) via `c.r.opts.Timer` when `(2092)` uses a grace timer.
   - When an active turn has zero open tool calls, zero pending approvals, and no owned live `exec` job, and `usage_update` crosses `aboveNativeFallback()` (default `120%`) per `(2092)`, arm/execute the Stage-2 forced interrupt (`compactHardInterrupt = true`, `c.disarmModelWait()`, `c.proc.Interrupt()`), preserving `compactTurnRotationCap`, `compactNoShrinkCap`, `compactInterruptOwned()`, and `caps.Allows(ItemInterrupt)` guards so `endTurn` (`runner_events.go#L551-L590`) runs `stageHardCompaction` -> `compactIdle` -> automatic compaction and continuation cleanly.
   - Disarm any pending zero-tool-call escalation timer cleanly on `ev.ToolBoundary`, tool start, `TurnEnd`, usage dropping below hard (`resetHardOverflow`), compaction start, or loop exit.
   - Preserve mid-tool non-interruption (`TestHardCapStage1LeavesTurnRunningStage2OnlyAtBoundary` in `compaction_hardcap_test.go#L28-L58`).
2. **Stage-1 hard steer repeat policy for zero-tool-call turns (Gap 2, per `(2093)`):**
   - Update `steerCompaction(boundary bool)` (`compaction.go#L1864-L1913`) per settled `(2093)` while honoring `LifecyclePolicy.SingleHardCompactionSteer` (`agy.go#L97`, `backend_policy.go#L152-L155`) and `compactHardSteerID` in-flight confirmation.
3. **AgY silence watchdog peer-mail / ambient steer guard (Gap 4, per `(2094)`):**
   - Update `steerMail` (`runner_conv_input.go#L224, #L234`), `steerCompanionLive` (`companion_live.go#L246`), and/or `modelWaitSteered()` (`agy_watchdog.go#L696-L700`) per settled `(2094)` so incoming peer mail or ambient context steers cannot indefinitely reset `modelNativeIdleRetryFallback` (`agy_watchdog.go#L51`) during a silent stall.
   - Keep `startModelWait(sentAt)` (`runner_conv_input.go#L980`) armed on fresh mail-wake turns, keep `silenceTimerEnabled()` (`agy_watchdog.go#L191-L196`) post-content semantics unchanged, and keep `onModelActivity` renewal (`agy_watchdog.go#L420`) intact for real model output.
4. **Tests & verification:**
   - Add deterministic fake-timer unit tests in `agents-plugin-tool/internal/wsagent/` covering:
     1. Zero-tool-call turn crossing `100%` then `>= aboveNativeFallback()` (`120%`+) via `usage_update` escalates per `(2092)`, interrupts the turn, runs hard compaction (`stageHardCompaction` / `compactIdle`), and resumes cleanly.
     2. Turn with an active tool call / pending approval / owned live `exec` does **not** interrupt on `KindStatus` even at `>= 120%` (preserving `TestHardCapStage1LeavesTurnRunningStage2OnlyAtBoundary`).
     3. Pending zero-tool-call escalation timer disarms cleanly if a tool call starts, the turn ends naturally, or usage drops below hard.
     4. Stage-1 repeat steer behavior on `boundary == false` matches settled `(2093)` for both `SingleHardCompactionSteer` (AgY) and non-replacing steer backends.
     5. AgY silent stall receiving repeated peer mail steers (`steerMail`) and ambient steers (`steerCompanionLive`) every `< 11m` still triggers the 11-minute fallback interrupt per `(2094)`, while fresh mail-wake turns arm `startModelWait` and real `onModelActivity` still renews the fallback.
   - Run on remote `w5090` from `agents-plugin-tool/`: `go test -race -count=1 ./internal/wsagent -run 'Test(HardCap|Compaction|AgyFallback|AgyWatchdog|AgyStall)'` followed by `go test -race ./internal/wsagent` and `GOOS=windows go vet ./...`.

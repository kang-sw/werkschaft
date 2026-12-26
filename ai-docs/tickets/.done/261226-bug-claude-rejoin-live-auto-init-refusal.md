---
title: "데몬 리로드 후 재접속한 Claude native-auto 워커의 첫 라이브 system/init 권한 모드 거부(Fatal) 수정 (#560)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 284690c0bd67a242
sage-review-completeness-reviewed: 284690c0bd67a242
promoted: 2026-12-26
completed: 2026-12-26
---

# Fix Post-Reload Live system/init Permission-Mode Refusal for Reattached Claude Native-Auto Workers (#560)

## Background

During Home Mac dogfooding (`#560`, observed after daemon reload `8309` on 2026-12-26 for `wb-look` at 09:37 KST, `wb-only` at 10:06 KST, and an earlier `race_group` worker), hosted Claude `workdir-write` child workers launched under native-auto (`--permission-mode auto`) survived daemon reload via their holder, but were killed (`Fatal`) on their very first post-reload live turn with a permission-mode mismatch refusing `auto`.

Code grounding across `agents-plugin-tool/internal/wsagent/` confirms the exact failure chain:
1. **Initial spawn:** `startWorkerOnSlot` (`runner_process.go:298,308,445-448`) derives `StartSpec.ApprovalStrategy = NativeAuto` via `derivedChildApprovalStrategy` (`approval_strategy.go:104-112`) for eligible hosted Claude `workdir-write` children; `claude.go:497-502` launches Claude with `--permission-mode auto --permission-prompt-tool stdio`, and `checkClaudeInit` (`claude.go:722`, mode check `:775-781`) validates the initial `system/init`.
2. **Daemon reload reattach:** The rejoin path calls `startWorker(rec, def, true)` (`runner_reattach.go:172-174`) before the ownership match;
   `startWorkerOnSlot(attach=true)` (`runner_process.go:445-448`) leaves `StartSpec.ApprovalStrategy` as `Manual` (mapper expects `dontAsk`) and `runner_process.go:794` sets `launchedNativeAuto = !attach && strategy == NativeAuto` (false on attach),
   because neither `holderSession` (`holder.go:122-134`), `wsholder.ChildStatus` (`wsholder/client.go:68-87`), nor `wsagent.Record` (`record.go:228-240`) records that the surviving holder was launched in native-auto mode.
   The ownership match (`workerHolderMatches`, `worker_rejoin.go:11-16`, checked at `runner_reattach.go:278-298`) runs later; holder replay and events open only after it passes (`allowHolderReplay`, `runner_reattach.go:321-329`).
3. **Replay exemption only:** During holder ring replay (`holder.go:117,194-196,259,284,592,632-668`, `stream.go:374-376`),
   `stream.go:375` enters the Claude branch on `replay || buffered` but passes only `buffered` as `mapClaudeLine`'s `replayInit` argument (`stream.go:376`; `holderChild.buffered` is `seq <= target` once `replayUntil` set the target, else `h.replaying`, `holder.go:632-639`).
   `claude_events.go:90-95` overrides `checkedSpec` to `NativeAuto` ONLY when `replayInit && m.observedAutoWorker` (the latter set from the init under check, `claude_events.go:87-89`),
   and `runner_events.go:421-427` sets in-memory `launchedNativeAuto = reattachedNativeAuto = true` (plus `escalations.SetChildGeneration`) ONLY when `c.replaying` observes an `auto` init.
4. **First live turn kills the worker:** When Claude processes its next live turn after reload, it re-emits `system/init` with `permissionMode: "auto"` (`replayInit = false`). `claude_events.go:90` validates against `m.spec` (`Manual` -> expects `dontAsk`), `checkClaudeInit` (`claude.go:779-780`) returns the mode error that the mapper surfaces as `Event{Fatal}`, and `stream.go:391-393` (`!replay`) calls `p.child.kill()`.
5. **Ring-eviction gap:** The holder replay buffer is a bounded 32 MiB ring (`leadRingBytes`, `holder.go:117,284`).
   For long-running or idle workers whose last `system/init` already left the ring (the ring's first retained sequence is past that init; `replayUntil` additionally marks `wrapped = first > idleSeq+1` -> `ReplayDone{ReplayLost}` at `holder.go:654,667-668` when loss crosses the last idle boundary),
   zero `system/init` lines are replayed on reattach, so replay-only observation leaves `launchedNativeAuto = reattachedNativeAuto = false` and still hits the same `Fatal`.

Per Owner decision `(7666)=c` (2026-12-26), Home Main applies an operational post-reload throwaway re-wake stopgap while this ticket delivers the permanent `wsagent` fix for post-wave `/lead-run`.

## Decisions

- (8540) confirmed (announced, auto-confirmed per Owner `(7666)=c` and `pref.ticket-settlement-autonomy`): Compatibility tier vs `v0.56.2`: T0 (`ai-docs/manuals/release-compatibility.md:62,76`) — additive `omitempty` `Record` field (`holder_native_auto_id`) bound to `HolderID` plus in-memory mapper state; no MCP tool, wire, or breaking store change. Existing `Record` JSON codec preserves unknown top-level members (`record_codec.go:24-25,64-69,81,87-96`; `git diff v0.56.2 HEAD -- agents-plugin-tool/internal/wsagent/record_codec.go` is empty, so `v0.56.2` carries the identical `rec.unknown = members` retention at `:81` and re-emission at `:103`), and binding the stored value to `rec.HolderID` prevents any stale-trust hazard across downgrade/re-upgrade (a `v0.56.2` relaunch rebinds only `HolderID` via its `resetHolder`, leaving the preserved `holder_native_auto_id` unequal).
- (8541) confirmed (technical, auto-confirmed per Owner `(7666)=c` and `pref.ticket-settlement-autonomy`): Persist `HolderNativeAutoID string` (`json:"holder_native_auto_id,omitempty"`) on `wsagent.Record`, written alongside `HolderID`/`HostPID` when a non-attach launch spawns with `spec.ApprovalStrategy == NativeAuto` (launch persistence is the `recordHolder` closure, `runner_process.go:748-764`, wired as `spec.Holder.spawned` only when `!attach` at `:763-765` and invoked from `holder.go:414-415`; the struct field is documented at `holder.go:208-212`), and cleared in `resetHolder` (`record_codec.go:19-22`). Rejected: (a) storing a plain boolean `holder_native_auto` (downgrade hazard: an older binary preserving unknown top-level fields while relaunching a `dontAsk` holder would leave `true` stale), (b) storing native-auto in the `holderSession` descriptor (messier older holder/daemon pairing).
- (8542) confirmed (technical, auto-confirmed per Owner `(7666)=c` and `pref.ticket-settlement-autonomy`): On worker reattach (`runner_reattach.go`), after `workerHolderMatches` passes and `!Lead && supportsNativeClassification`, if `rec.HolderNativeAutoID != "" && rec.HolderNativeAutoID == rec.HolderID`, set `launchedNativeAuto = reattachedNativeAuto = true` independent of replay and pass an explicit `StartSpec`/mapper bit (e.g., `HeldNativeAuto`) so `claude_events.go:91` accepts `permissionMode: "auto"` on both replay and live `system/init` for that verified held holder. In addition, add a separate per-mapper `replayObservedAuto` boolean (set ONLY when a prior init with `replayInit == true` — the `buffered` argument, `seq <= target` — observed `permissionMode == "auto"`, NEVER from the init currently under test) as a secondary fallback covering pre-fix held workers whose `system/init` is still inside the 32 MiB holder ring. Rejected: (a) unconditionally setting `NativeAuto` on attach in `runner_process.go:445-448` (would blindly admit `dontAsk`/unknown holders), (b) reusing `observedAutoWorker` (`claude_events.go:87-89`, which is set from the live init being checked and would let fresh Manual workers accept live `auto` init), (c) replay-only tracking without `HolderNativeAutoID` (fails when a worker's 32 MiB ring evicts its last `system/init`, `ReplayLost` at `holder.go:654,667-668`).
- (8543) confirmed (technical, auto-confirmed per Owner `(7666)=c` and `pref.ticket-settlement-autonomy`): Keep `heldNativeAutoNeedsRelaunch` (`approval_strategy.go:176-189`), `dirtyPermission`, `denyReattachedApprovals` (defined `runner_approval_fold.go:181`, called at `runner_reattach.go:509-512`), live approval denial (`runner_events_approvals.go:74-80`), and all non-mode `checkClaudeInit` tool/plugin checks untouched; keep existing fail-closed behavior (`Fatal`) for the transient pre-fix legacy edge case where `holder_native_auto_id` was never written AND the 32 MiB ring already evicted `system/init` (covered operationally by Main's stopgap per `(7666)=c`). Rejected: adding a mid-turn Fatal-to-relaunch recovery loop (drops turn start and widens blast radius).
- (8544) confirmed (announced, Owner `(7666)=c` and `pref.ticket-settlement-autonomy`): Ticket placement as standalone single-phase actionable `bug` ticket `261226-bug-claude-rejoin-live-auto-init-refusal` (normal priority, post-wave `/lead-run`), promoted to `ready/`.
- (8545) confirmed (technical, auto-confirmed grounding gap): Split the `(8542)` wiring by timing. `StartSpec` is built inside `startWorker(rec, def, true)` at `runner_reattach.go:172-174`, BEFORE the ownership match (`runner_reattach.go:278-298`), and `startWorkerOnSlot` resets the in-memory flags at entry (`runner_process.go:308,310-313`) and overwrites `launchedNativeAuto` at `:794`. Therefore: compute `StartSpec.HeldNativeAuto` inside `startWorkerOnSlot` when `attach && !rec.Lead && supportsNativeClassification(rec.Backend) && rec.HolderNativeAutoID != "" && rec.HolderNativeAutoID == rec.HolderID` (safe pre-match because the mapper sees no line until `allowHolderReplay` at `runner_reattach.go:321-329`); set `launchedNativeAuto = reattachedNativeAuto = true` and call `escalations.SetChildGeneration` (mirroring `runner_events.go:423-426`) only in the post-match `!c.workerRejoined` block (`runner_reattach.go:321-329`); the mismatch branch (`runner_reattach.go:283-298`) already resets both flags and calls `resetHolder("", 0)`. Rejected: setting the in-memory flags inside `runner_reattach.go` before `startWorker` (reset at `runner_process.go:308`) or at `runner_process.go:794` for attaches (precedes the ownership match).
- (8546) confirmed (technical, auto-confirmed grounding gap): Clear `HolderNativeAutoID` in `resetHolder` only and leave the direct `HolderID, HostPID, HolderSeq = "", 0, 0` clear sites (`worker_rejoin.go:126,259`, `dead_binding.go:281,603`, `native_discard_lifecycle.go:180`, `runner_cutover.go:267`, `runner_startup.go:448`; `harness_switch.go:576` clears `HolderID` only) untouched: every new holder binding goes through `resetHolder(id, pid)` (`runner_process.go:752`, `runner_lead_start.go:242,569`), and the `HolderNativeAutoID == HolderID` equality makes a residual value inert while `HolderID` is empty. Rejected: clearing the field at each direct site (wider diff, no safety gain; mirrors `NativeReadsRemovedHolder`, `record.go:373-376`, which relies on the same holder binding).
- (8547) confirmed (technical, auto-confirmed grounding gap): The worker mode-check predicate in `claude_events.go:90-95` is `(replayInit && m.observedAutoWorker) || m.spec.HeldNativeAuto || m.replayObservedAuto` -> check against `NativeAuto`, else `m.spec`. Rejected: the literal `replayInit || m.spec.HeldNativeAuto || m.replayObservedAuto` (a replayed `dontAsk` init of a Manual held worker would then be checked against `auto` and fail; `stream.go:391-393` kills on any non-skip `buffered` line).
- (8548) confirmed (technical, auto-confirmed reviewer `autonomous`): The post-match block re-evaluates the `HeldNativeAuto` predicate (`!Lead && supportsNativeClassification && HolderNativeAutoID != "" && HolderNativeAutoID == HolderID`) against `c.record()` rather than reading the attach `StartSpec`. Rejected: a new conv field mirroring the spec bit (extra per-process state to clear alongside `clearWorkerRejoin`, no behavior difference).
- (8549) confirmed (technical, auto-confirmed reviewer `autonomous`): Emit one log-only diagnostic (`c.r.opts.Log`) on a post-match worker attach whose `HolderNativeAutoID` is non-empty but not equal to `HolderID`, so a stale binding is distinguishable from a legacy record that never had the field when the unchanged `launch refused: claude runs in permission mode ...` Fatal follows. Rejected: changing the shipped error text (`shipped-surface-boundary.md`).

## Prior Decisions

- 80d5e9f545 (2026-12-09, commit): "A replayed auto-mode observation proves the held worker still runs a classifier. Keep the trusted indirect-exec refusal until that process ends, separately from current eligibility to fold a fresh app[roval]" — bearing: supports
- 261209-feat-werkschaft-native-auto-permission-mode (2026-12-09, Decisions): "turning `native_auto` on takes effect only at the relaunch it marks (`dirtyPermission`, including on holder reattach)" — bearing: constrains
- 261209-feat-werkschaft-native-auto-permission-mode (2026-12-09, Decisions): "Persisting pending escalations or retries across a daemon restart — rejected (`(3078)=a`): daemon loss fails closed." — bearing: constrains
- e4e36fbeae (2026-12-15, commit): "checkClaudeInit stays fatal-only for over-permission; the ws-tools check is separate" — bearing: constrains
- c5f54ed4b3 (2026-11-16, commit): "Holder reattach ignores launch arguments, so persisted lowering must reconstruct its pending control after replay." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsagent record.go, record_codec.go, backend.go StartSpec at :46, runner_process.go, runner_reattach.go, claude_protocol.go, claude_events.go plus tests |
| scope.surface | internal | wsagent-package fields only; persisted Record member holder_native_auto_id is T0 per (8540); no MCP tool, wire, or hello change |
| scope.new_public_symbol | yes | exported Record.HolderNativeAutoID and StartSpec.HeldNativeAuto fields inside internal/wsagent |
| scope.new_type_contract | yes | persisted Record JSON member holder_native_auto_id omitempty |
| scope.test_surface | existing | claude_child_native_auto_test.go, claude_init_replay_test.go, approval_fold_recovery_test.go, approval_strategy_test.go, record_test.go; no record_codec_test.go exists |
| complexity.reuse_points | confirmed | cutoverHolder exec_cutover.go:380-385 and NativeReadsRemovedHolder record.go:373-376 holder-bound pattern; recordHolder runner_process.go:748-764; runner_events.go:421-427 flag and SetChildGeneration; claudeReplayInitFixture claude_init_replay_test.go:10; rootFoldHarness attach drive in TestClaudeChildNativeAutoAttachRecovery approval_fold_recovery_test.go:34 |
| complexity.side_effect_risk | moderate | changes which live Claude worker system/init permission modes are admitted after reattach; ordering against runner_process.go:308,794 resets |
| risk.correctness | moderate | predicate must keep replayed dontAsk inits passing and fresh Manual live auto inits Fatal per (8547); flag timing per (8545) |
| risk.fit | low | mirrors existing holder-ID-bound Record members ExecCutoverHolder and NativeReadsRemovedHolder record.go:368-376 |
| risk.test | moderate | needs reattach integration with zero replayed init plus stream-level live feed after replay; existing harnesses cover attach via startWorker attach true |
| risk.security_or_contract | high | gate decides whether a held process runs under the native auto classifier; a wrong binding admits auto on Manual workers; persisted store member must stay T0 against v0.56.2 |

## Constraints

- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`) — verify `v0.56.2` `Record` unknown-member preservation and record T0 compatibility rationale.
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`) — unified waits via `wstestutil.Wait*`, no raw sleeps/ticker loops, no new ratchet baselines.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`) — keep the existing `launch refused: claude runs in permission mode...` error text (`claude.go:780`) unchanged.
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- **Strict security and approval-strategy invariants:**
  - Fresh (non-attach) Manual workers MUST still reject a live `auto` `system/init` with `Fatal` (`TestClaudeChildNativeAutoMapperControls` at `claude_child_native_auto_test.go:139-144`).
  - Reattached workers whose prior replayed init was `dontAsk` (and whose `HolderNativeAutoID` does not match `rec.HolderID`) MUST still reject a subsequent live `auto` `system/init` with `Fatal`.
  - Replayed `dontAsk` inits of Manual held workers MUST keep passing (no new replay-time `Fatal`; `(8547)`).
  - A stale `HolderNativeAutoID` (not equal to `rec.HolderID`, or empty) MUST NEVER authorize live `auto` init.
  - All non-mode `checkClaudeInit` validations (disallowed/extra tools, retired WS tools, plugin checks) MUST remain strictly enforced on every live `system/init` even when `HeldNativeAuto` or `replayObservedAuto` is true (`TestClaudeInitLiveRetiredWSToolStrict` at `claude_init_replay_test.go:90`).
  - `heldNativeAutoNeedsRelaunch` (`approval_strategy.go:176-189`), `effectiveApprovalStrategy` (`:71`, reattached branch `:83-85`), `denyReattachedApprovals` (`runner_approval_fold.go:181`, called at `runner_reattach.go:509-512`), and live approval denial (`runner_events_approvals.go:74-80`) MUST remain untouched so a held `auto` process whose current permission selection no longer grants `NativeAuto` stays protected and refuses new approvals.
  - `resetHolder` (`record_codec.go:19-22`) MUST clear `HolderNativeAutoID`; every holder rebinding goes through it, and direct `HolderID = ""` clears stay untouched per `(8546)`.
- **Untouched paths:** Lead init path (`claude_events.go:84-85,400-421`), Codex/AGY/Pi mappers (`supportsNativeClassification`), read-only/`dontAsk`/`full` authority workers, and `--resume` fresh relaunches.
- **Test hygiene:** Follow `testing.md` and `policy.worker-race-test-scope` (targeted `go test -race -run '^...'` on touched `wsagent` tests; never run unfiltered full-package `go test -race ./internal/wsagent` locally without lead sign-off).

## Phases

### Phase 1: Persist HolderNativeAutoID on Record and Exempt Verified Reattached Auto Workers on Live system/init

Preserve native-auto launch identity across daemon reloads without weakening Manual-worker refusal or `heldNativeAutoNeedsRelaunch` safety.

**Scope:**
1. **`Record` holder-bound persistence (`internal/wsagent/record.go`, `record_codec.go`, `runner_process.go` launch record update):**
   - Add `HolderNativeAutoID string` (`json:"holder_native_auto_id,omitempty"`) to `Record` (next to `HolderID`, `record.go:228-240`, or beside `NativeReadsRemovedHolder`, `record.go:373-376`) with a comment stating the holder binding and older-writer preservation.
   - Clear `HolderNativeAutoID` in `resetHolder` (`record_codec.go:19-22`).
   - In the `recordHolder` closure (`runner_process.go:748-764`, after `rec.resetHolder(id, pid)` at `:752`), set `rec.HolderNativeAutoID = cutoverHolder(strategy == ApprovalStrategyNativeAuto, id)` (`exec_cutover.go:380-385`), i.e., the holder ID iff the non-attach launch uses `NativeAuto` (empty for `Manual` / leads / non-native-auto launches; leads bind via `runner_lead_start.go:242,569` and stay empty).
2. **Reattach wiring (`internal/wsagent/backend.go`, `runner_process.go`, `runner_reattach.go`) per `(8545)`:**
   - Add `HeldNativeAuto bool` to `StartSpec` (`backend.go:46`).
   - In `startWorkerOnSlot` (`runner_process.go:445-460`), when `attach && !rec.Lead && c.r.supportsNativeClassification(rec.Backend) && rec.HolderNativeAutoID != "" && rec.HolderNativeAutoID == rec.HolderID`, set `spec.HeldNativeAuto = true` without changing `spec.ApprovalStrategy` (stays `Manual` on attach).
   - In the post-ownership-match `!c.workerRejoined` block (`runner_reattach.go:321-329`), when the same `HeldNativeAuto` predicate holds against `c.record()` (`conv` keeps no `StartSpec`; `(8548)`), set `launchedNativeAuto = reattachedNativeAuto = true` and call `escalations.SetChildGeneration(rec.ReplyID, c.procGen)` as `runner_events.go:423-426` does.
   - In that same post-match block, when `HolderNativeAutoID` is non-empty but differs from `HolderID`, write one log-only line to `c.r.opts.Log` (no user-visible or error-text change; `(8549)`).
   - Keep `runner_events.go:421-427` replay observation intact for pre-fix persisted records where `HolderNativeAutoID` is empty.
3. **Mapper live-init exemption (`internal/wsagent/claude_protocol.go`, `claude_events.go`):**
   - Add a dedicated per-mapper `replayObservedAuto bool` to `claudeMapper` (`claude_protocol.go:19-22`), strictly distinct from `observedAutoWorker` (`claude_events.go:87-89`).
   - Set `replayObservedAuto = true` ONLY when `replayInit` is true (the `buffered` argument from `stream.go:376`) and the replayed init reports `permissionMode == "auto"` and passes `checkClaudeInit` (NEVER from the live init currently being validated).
   - In `claude_events.go:90-96`, check the permission mode against `NativeAuto` iff `(replayInit && m.observedAutoWorker) || m.spec.HeldNativeAuto || m.replayObservedAuto` (`(8547)`), preserving all non-mode `checkClaudeInit` tool/plugin validations.
4. **Tests (`internal/wsagent/`); name every new test with a prefix matching the Verification regex:**
   - **Mapper unit tests (`claude_child_native_auto_test.go`, `TestClaudeChildNativeAuto*`):**
     - Manual spec + `mapClaudeLine(init auto, replayInit=true)` followed by `mapClaudeLine(init auto, replayInit=false)` -> accepted (no `Fatal`).
     - Manual spec + `HeldNativeAuto=true` + immediate live `mapClaudeLine(init auto, replayInit=false)` (zero prior replay, simulating ring eviction) -> accepted (no `Fatal`).
     - Fresh Manual spec (`HeldNativeAuto=false`, no prior replay) + live `auto` init -> `Fatal` (existing guard preserved).
     - Manual spec + replayed `dontAsk` init -> accepted (no `Fatal`), then live `auto` init -> `Fatal`.
     - Manual spec + `HeldNativeAuto=true` or prior replayed `auto` init + live `auto` init carrying a disallowed/extra or retired WS tool -> `Fatal` (non-mode checks stay strict).
   - **Stream-level test (`claude_init_replay_test.go`, `TestClaudeInit*`):** `claudeReplayInitFixture` (`:10`, `holderChild{replaying: true}`) replaying an `auto` init, then ending replay (`h.replaying = false` or `replayUntil` so `buffered(seq)` is false) and feeding a live `p.feed(autoInit, seq, false)` -> child is NOT killed (`!killed`).
   - **Record tests (`record_test.go` or sibling, `TestRecord*`, following `TestRecordUnknownMembersRoundTrip` at `record_test.go:92` and the `TestRecord*T0RoundTrip` pattern):** `HolderNativeAutoID` JSON round-trip (`omitempty` when empty), `resetHolder` clears it.
   - **Reattach integration tests (`TestClaudeChildNativeAuto*` or `TestApprovalStrategy*`; reuse the worker attach drive in `TestClaudeChildNativeAutoAttachRecovery`, `approval_fold_recovery_test.go:34`, or a holder-backed worker harness):**
     - Worker reattach with replayed `auto` init (pre-fix empty `HolderNativeAutoID`) followed by live `auto` init -> `c.proc != nil`, `launchedNativeAuto` and `reattachedNativeAuto` remain true, worker processes turn cleanly.
     - Worker reattach with matching `HolderNativeAutoID == HolderID` and zero replayed inits (ring evicted / `ReplayLost`) followed by live `auto` init -> survives and remains native-auto.
     - Worker reattach with `HolderNativeAutoID != HolderID` (stale/downgrade mismatch) and no replayed `auto` init -> does NOT trust stale ID; live `auto` init is refused.
     - `heldNativeAutoNeedsRelaunch` still marks `dirtyPermission` and denies new approvals when current selections no longer grant `NativeAuto`, even when `HolderNativeAutoID` matched.

**Verification:**
- `go test -race -run '^Test(ClaudeChildNativeAuto|ClaudeInit|ApprovalStrategy|NativeAuto|Record|WorkerRejoin)' ./internal/wsagent` (run from `agents-plugin-tool/`; today matches 11 `TestClaudeChildNativeAuto*`, 5 `TestClaudeInit*`, 17 `TestApprovalStrategy*`, 7 `TestNativeAuto*`, 11 `TestRecord*`, 2 `TestWorkerRejoin*` top-level tests plus the new ones).
- Non-race package check: `go test ./internal/wsagent` (local `exec.locked` or `wsl-build` if needed).

### Result (744306b3f9) - 2026-12-26

Landed on `impl/develop/wing-antsy-brink` (`796178e93f..744306b3f9`): spine `898569cf86`, wiring `ea4df27e51`, tests `39c80c1c9a`, review repairs `f54775914a` and `744306b3f9`.

- **Persistence (T0, per (8540)):** `Record.HolderNativeAutoID` (`holder_native_auto_id`, `omitempty`) is written by `recordHolder` with `cutoverHolder(strategy == NativeAuto, id)` on non-attach launches and cleared by `resetHolder`. `Record.heldNativeAuto()` requires `!Lead`, a non-empty value, and equality with `HolderID`. An older binary keeps the member as an unknown and rebinds `HolderID`, so the stored value stops matching and is ignored.
- **Reattach:**
  - `startWorkerOnSlot` sets `StartSpec.HeldNativeAuto` only when `attach && conv.heldNativeAutoBinding(rec)`, which is `heldNativeAuto()` plus `supportsNativeClassification`. `ApprovalStrategy` stays Manual.
  - The `!workerRejoined` block after the ownership match re-evaluates the same helper against `c.record()`. It then calls `conv.markReattachedNativeAuto()`, which sets both flags and `SetChildGeneration`, before `allowHolderReplay`. The replay-observation site in `runner_events.go` now shares that helper.
  - A stale binding writes one log line only: `held native-auto binding ... does not match holder ...; binding ignored`.
- **Mapper:**
  - The worker init mode check uses `NativeAuto` iff `(replayInit && observedAutoWorker) || spec.HeldNativeAuto || replayObservedAuto`, per (8547).
  - `replayObservedAuto` is read before it can be set, and is set only after a replayed `auto` init passes `checkClaudeInit`.
  - Non-mode checks and the replay-only retired-ws-tool filter are unchanged.
  - Review repair: the worker `control_request` / `control_cancel_request` gates also admit `spec.HeldNativeAuto`, matching `observedAutoWorker`. Without this, a classifier request from a ring-evicted held worker was dropped silently. Downstream approval handling is unchanged.
- **Untouched, as required:** `approval_strategy.go` (`heldNativeAutoNeedsRelaunch`, `effectiveApprovalStrategy`), `denyReattachedApprovals`, live approval denial, `checkClaudeInit` and its shipped error text, and the direct `HolderID` clear sites listed in (8546).
- **Why the failed wake's retry succeeded:** the first post-reload wake ran on the reattached holder. Its spec was Manual, so the first live `system/init` reporting `auto` raised `Fatal` and `stream.go` killed the child. The next wake found no live holder and launched fresh (non-attach) with `--resume`. `derivedChildApprovalStrategy` returned `NativeAuto` again, so that init was checked against `auto` and passed. With this fix, the first live turn after reattach is admitted: workers launched after the fix use `HeldNativeAuto`, even with zero replayed inits. Pre-fix workers use `replayObservedAuto` while their `auto` init is still in the 32 MiB ring. The remaining pre-fix case, with no binding and an evicted ring, still fails closed per (8543).
- **Tests:** 14 new top-level tests:
  - Mapper: `TestClaudeChildNativeAuto{ReplayedAutoAdmitsLiveAuto,HeldBindingAdmitsLiveAuto,FreshManualRefusesLiveAuto,ReplayedDontAskKeepsLiveAutoRefused,LiveInitNonModeChecksStrict,FailedReplayInitGrantsNothing,HeldBindingSurfacesControlRequest}`.
  - Stream: `TestClaudeInitLiveAutoAfterReplayedAuto`.
  - Record: `TestRecordHolderNativeAutoIDT0RoundTrip`.
  - Integration: `TestClaudeChildNativeAuto{RejoinReplayedAutoAdmitsLiveInit,RejoinHeldBindingWithoutReplayedInit,RejoinStaleBindingRefusesLiveInit,LaunchBindsHolder}` and `TestApprovalStrategyHeldBindingIneligibleDeniesApprovals`.
  - Mutation check: reverting the `claude_events.go` fix, or the runner wiring, makes the positive tests fail.
- **Decisions:**
  - The `attach &&` conjunct in `startWorkerOnSlot` stays as a defensive guard. No fixture reaches it, because a non-attach launch has already cleared the previous holder binding; the mutation check passed with the conjunct removed.
  - No ReplayLost integration variant was added. Claude's `probeWorkerRecovery` has no `workerRecoverer`, so `recoveryFailed` stops the holder (`TestHeldChildOpenTurnLostReplayAndDeadHolderSettle`). The empty-ring test covers the zero-replayed-init state.
- **Verification:**
  - `gofmt` and `go vet ./internal/wsagent` are clean.
  - `go test -count=1 -run '^Test(ClaudeChildNativeAuto|ClaudeInit|ApprovalStrategy|NativeAuto|Record|WorkerRejoin|ApprovalFold|ConvRec)' ./internal/wsagent`: ok.
  - `go test -race -count=1 -run '^Test(ClaudeChildNativeAuto|ClaudeInit|ApprovalStrategy|NativeAuto|Record|WorkerRejoin)' ./internal/wsagent`: ok.
  - Full non-race `go test ./internal/wsagent` at `39c80c1c9a`: ok (478.8s).
  - The same run at `f54775914a`: one failure, `TestEphemeralPoolFIFOSerializationSameKey` (FIFO order under load). It passes `-count=20` in isolation, and the diff touches no ephemeral-pool code (ephemeral specs never set `HeldNativeAuto`). An earlier full run also hit `TestAgyShardStallLogDisabledNormalTimeoutsActive`, a pre-existing load flake already in the backlog, which passes `-count=3` in isolation.
- **Review:** full, with correctness, fit, test and performance at `:large`, over `796178e93f..39c80c1c9a`. All four were clean, with no Critical or Important findings. Valid minors were repaired in `f54775914a` and `744306b3f9`. The Round 2 correctness review at `:large` over `39c80c1c9a..f54775914a` was clean, apart from a comment nit fixed in `744306b3f9`.
- **Follow-up (out of scope):** `claudeProcess.processControls` (`claude_process.go:41-43`) gives hosted workers no approval answerer. As a result, `denyChildApproval` and fold settle (`runner_approval_fold.go:68-71`, `:123-128`) hit `errNoApprovalAnswer` and stop the worker.

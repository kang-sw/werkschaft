---
title: "워커·리드 컴팩션 steer 신뢰성 개선, 2/3·하드캡 문구 강화 및 agenda.set 사전 저장 문구 제거"
sage-review-design: completed
sage-review-completeness: completed
related:
  261214-bug-compaction-hard-cap-latch-and-post-cap-drain: constrains (hard-cap latch and Stage 2 code moved into compaction_hardcap.go; preserve its invariants)
  261214-feat-trim-compaction-mechanical-context: constrains (overlaps compaction.go rotation paths)
sage-review-design-reviewed: ccaa4c8da6a0426b
sage-review-completeness-reviewed: ccaa4c8da6a0426b
completed: 2026-12-14
---

# Worker & Lead Compaction Steer Reliability, Late-Milestone/Hard-Cap Wording, and `agenda.set` Removal

## Background

Live empirical measurement on an AGY `explore:small` worker (`id:kettleearshotscabbedfoil`, `gemini-4-hydrogen`, `develop @ ab360ff6ede5`, `worker_advisory = 200k`, `worker_hard = 300k`, bands `200k / 233.3k / 266.7k`) combined with a full post-`7f6a459fe011` code audit (`id:kettleearshotscabbedfoil`, `id:racefamishedhandstandemu`, `id:vistadriftramrodheadway`) established five concrete compaction-steer issues:

1. **Late mid-turn milestone & post-hard-cap steer wording are too weak (`agents-plugin-tool/internal/wsagent/compaction_steer.go:88-103, 186-222`):**
   - Live telemetry proved AGY ACP delivered and accepted all 4 steers (`compaction_steer_sent = 4`, `compaction_steer_accepted = 4`, `compaction_steer_refused = 0`), and `ws/compact` is Tier-0 visible and callable even for read-only workers (`agents-plugin-tool/internal/wsagent/builtin.go#L68-L75` lists `compact` in `workerWorkflowTools`; `agents-plugin-tool/internal/mcp/code_mode.go#L80-L82` and `agents-plugin-tool/internal/mcp/permission_gate.go#L25-L33`).
   - However, Band 3 (`checkpoint 3/3`, `266.7k/300k`) still uses soft phrasing (`"Prefer finishing your current atomic edit or check and ... soon"`), and read-only workers get `"(or put resume state in your report)"` on every band.
   - Post-hard-cap steers (`100%+`) also have weak spots: `workerHardSteerText` (`compaction_steer.go:218-221`) says `"Stop exploring"` (awkward for editing/testing workers) without explicitly forbidding new tool calls/reads/edits; repeat hard steers (`compaction_steer.go:97-98`, Claude/Codex) emit a terse `"Hard %s, +%.0f%% (%s). End your turn..."` without a tool-stop command or `120%` forced-cut warning; and lead hard steer (`compaction_steer.go:101-102`) uses soft `"Wrap up the current step"` phrasing without a forced-cut warning.
2. **Redundant `"save resume state with agenda.set (or agenda.clear)"` instruction adds friction (`ec40472849`):**
   - Because `ws` runs an off-actor pooled `wscompact` summarizer over the retained audit transcript plus the continuously maintained agenda, instructing an agent at 260k–300k tokens to make an extra `agenda.set` call before `ws/compact` wastes a high-context LLM turn and adds hesitation to calling `ws/compact`.
   - Three sites still carry this instruction: `agents-plugin-tool/internal/wsagent/compaction_steer.go:190,221`, `agents-plugin-tool/internal/wsagent/compaction.go:1789,1857,1859` (L1791 and the L1854 default are native-compaction fallbacks for `compactUnsupported() != ""`, kept per `(2977)`), and `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts:47,50` (plus generated/golden mirrors `tools_generated.go` and `testdata/tools_golden.json`).
3. **AGY `mcpCalls` returning to `0` never re-evaluates deferred milestones (`exec_seams.go:475-478`, `runner_conv_input.go:315-334`, `compaction_steer.go:77`):**
   - For `replacesTurn` backends (AGY ACP), `holdsNotices(ctl)` suppresses `steerWorkerMilestone` at `ToolBoundary` whenever `c.mcpCalls.Load() > 0` (active MCP calls such as `ws/do`). When `c.mcpCalls` decrements back to `0`, `MCPCallBegin`'s end callback only calls `c.signalInbox()`, and `inboxChanged()` does not re-evaluate `steerCompaction(true)` — so the deferred milestone steer is dropped until another tool boundary happens to occur while `mcpCalls == 0`.
4. **External steer-capable workers suppress turn-end fallback even when `compactWorkerBand == 0` (`compaction.go:1801-1809`):**
   - `stageCompactionNudge()` skips turn-end nudging whenever `!c.rec.Lead && (c.compactWorkerBand > 0 || (c.workerUsesMidTurnCompactionSteers() && !c.r.durableProcess(c.rec.Backend)))`. Thus external workers (AGY, Claude, Codex) that cross `worker_advisory` without ever receiving a mid-turn steer (`compactWorkerBand == 0`, e.g., suppressed by `holdsNotices` or no `ToolBoundary` after crossing `soft`) get zero turn-end fallback nudge.
5. **Claude native autocompact window lacks a lower-bound margin above `worker_advisory` (`claude_autocompact.go:67-117`):**
   - `claudeAutoCompactEnv` / `claudeAutoCompactWindow` computes `CLAUDE_CODE_AUTO_COMPACT_WINDOW` (`W`) and `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` (`q`) to keep Claude's native trigger `min(floor((w-reserve)*q/100), w-reserve-13000)` at or below `worker_hard`, without ensuring safe headroom above `worker_advisory`. On `200k`-window models or tight advisory/hard pairs, Claude's native autocompact can fire near or below `worker_advisory`, preempting `ws` mid-turn steers and `ws/compact`.
   - Worked examples (200k-window model, `reserve = 20k`): builtin defaults `"70%|200k"` / `"80%|500k"` give `W = 625000`, `q = 80`, advisory `140k`, Claude trigger `min(144k, 167k) = 144k` (only `4k` above advisory); percent-only `"75%"` / `"80%"` give advisory `150k` but Claude trigger `144k` (below advisory).

*(Related landed prerequisites: `(2907)=a` installer `CLAUDE_CODE_AUTO_COMPACT_WINDOW` removal landed on `develop @ 53dd6693a51e`; `(2956)=b` live-caught ACP takeover `m.flushReply(nil)` 2-file bug fix landed on `develop @ b4891c245ebc`.)*

## Decisions

- **(2906)=a & (2922)=a — Evidence-first live AGY measurement completed before structural fix.** Confirmed AGY ACP sends and accepts mid-turn steers (`sent=4, accepted=4, refused=0`) and `ws/compact` is Tier-0 callable, focusing fixes on wording strength, `agenda.set` removal, and the three proven structural code gaps rather than ACP transport rewrites.
- **(2956)=b — Split ACP `flushReply` fix from compaction steer structural ticket.** The 2-file `acp_mapper.go` takeover `m.flushReply(nil)` bug shipped independently (`develop @ b4891c245ebc`), leaving this ticket focused cleanly on compaction steer reliability, wording, and Claude native margin.
- **Owner `#p563` directive — Keep early milestone (Band 1) gentle; strengthen late mid-turn milestone (2/3+ point).** Preserve Band 1's low-friction advisory tone so nearly finished single-shot workers are not prematurely split, while making the late mid-turn milestone (at/past the 2/3 point of the soft-to-hard span) noticeably firmer about wrapping up and calling `ws/compact`.
  - *Rejected:* Forcing hard imperative tone from Band 1 (would cause unnecessary mid-turn rotations on short tasks); keeping all mid-turn bands completely unchanged (leaves the 2/3 checkpoint too soft).
- **(2959)=a — Remove `"save resume state with agenda.set"` pre-save instruction across all 3 sites.** Remove the redundant `agenda.set` pre-save instruction from `compaction_steer.go` (worker soft & hard steers), `compaction.go` (lead hard steer & turn-end `stageCompactionNudge`), and `toolsot/01_core.d.ts` (`ws/compact` description & `@brief`, plus generated/golden mirrors) so agents simply finish the current step and call `ws/compact` / end their turn while the pooled summarizer checkpoints from transcript + existing agenda.
  - *Rejected:* `(2959)=b` (removing only from runtime steers while leaving `ws/compact` schema stale); `(2959)=c` (keeping `agenda.set` pre-save instructions).
- **(2960)=a — Keep 2-stage 100% hard-cap grace with stronger imperative hard-cap wording across all 3 post-hard-cap prompts.** Retain Stage 1 steer at 100% hard cap followed by Stage 2 forced `proc.Interrupt()` -> `wscompact` rotation + auto-continuation, while upgrading worker first hard steer, repeat hard steer, and lead first hard steer to clear imperative `STOP` / no-new-tool-calls / `120%` forced-cut directives (replacing awkward `"Stop exploring"` wording).
  - *Rejected:* `(2960)=b` (worker-only immediate forced interrupt at first `ToolBoundary` past 100% without a 1-step wrap-up opportunity); `(2960)=c` (immediate forced interrupt for both workers and leads at 100%).
- **(2965)=ok — Set Stage 2 post-steer hard-cap grace to 2 model-step boundaries (down from 3) and late-milestone escalation threshold to `progress >= 2.0/3.0` (or final band).** Lower `compactHardBoundaries` forced-interrupt threshold in `compaction_hardcap.go:253-256` from `3` to `2` post-steer model steps (keeping the `120%` immediate cut backstop) and trigger the stronger late-milestone wording at `progress >= 2.0/3.0` (or final band when `len(bands) >= 3`), matching the owner's 2/3 checkpoint guidance across both 3-band (`200k/233k/267k`) and wider (`>150k` span) ranges.
  - *Rejected:* Keeping `3` post-steer boundaries and `progress >= 0.75` (allows an extra high-token runaway step past 100% and triggers late escalation past the 2/3 checkpoint).
- **(2973) [technical] — Claude native autocompact margin rule: maximize the reserve-compensated `q` under the `worker_hard` ceiling; no fixed minimum margin.** The model window `n` is unknown at launch and `W` is pinned by invariant 1 of `claudeAutoCompactEnv`, so `q` is the only lever valid for every window. Set `q = floor(min(hardTokens*100/(W - 20000), hardPercent*Wmax/(Wmax - 20000)))`, dropping whichever term is absent, where `Wmax` is `W` when a window is set, else a documented maximum-window constant (`1M`) for percent-only hard points; keep the existing `pct < 100` guard so `q` is never emitted out of range (a tokens-only hard point with `W = hardTokens` computes above 100). The doc comment records the assumptions `reserve = 20k` and model window `<= 1M`: a larger window (e.g. `"80%"` on 2M -> trigger about `1.604M` against hard `1.6M`) or a smaller output reserve lands the trigger slightly above `worker_hard`, still well under the `120%` forced cut. That keeps Claude's trigger at or below `worker_hard` on the largest window and as far above `worker_advisory` as that ceiling allows on smaller windows. Expected values: builtin `"70%|200k"` / `"80%|500k"` -> `W = 625000`, `q = 82`, 200k-window trigger `147.6k` (advisory `140k`); percent-only `"75%"` / `"80%"` -> `q = 81`, 200k-window trigger `145.8k`, which stays below advisory `150k` and is documented as unfixable at launch. When `worker_hard` (the ceiling) and advisory headroom conflict, the `worker_hard` ceiling wins.
  - *Rejected:* A fixed minimum token margin above advisory (cannot hold on every window without breaching `worker_hard` on the largest one); per-model window detection at launch (speculative, and the launch path does not know the model window).
- **(2974) [technical] — Turn-end fallback gate: delete the `workerUsesMidTurnCompactionSteers() && !durableProcess` clause and keep the standalone internal advisory turn.** The `compaction.go:1801` condition becomes `!c.rec.Lead && c.compactWorkerBand > 0`; lead and durable-process (Werk next-input prepend) paths are unchanged. For external workers `standalone := supported && !durable` (`compaction.go:1835`) and `kickInput` (`runner_conv_input.go:559`) sends the nudge as an internal turn (`compactInternalTurn=true`) as soon as the worker goes idle, restoring the pre-`9a1334e27c` design (`2c2f7eef75`/`19f39ed53e`) that keeps the parent-visible report intact.
  - *Rejected:* Switching external workers to a next-input prepend (a finished worker would never receive the advisory before its parent reuses it).
- **(2975) [technical] — Deferred-milestone re-evaluation runs only the milestone branch, not `steerCompaction(true)`.** From the `inboxChanged` path, when `compactMilestoneDeferred` is set re-run `canSteerCompaction` + `!aboveCompactHard` + `!holdsNotices` -> `steerWorkerMilestone`; clear the flag at turn end, on compaction, and when hard is crossed. Calling `steerCompaction(true)` would treat an MCP-call end as a tool boundary and, past hard, send a boundary hard steer that bypasses the zero-tool resend path and its `compactZeroToolSteers` bookkeeping (`compaction_steer.go:111-115`).
- **(2976) [technical] — Late-milestone threshold compares band indices (or `progress >= 2.0/3.0 - 1e-9`), not a raw float `>=`.** Rounding in wider-than-3-band spans must not miss the 2/3 band; the `(2965)` "or final band when `len(bands) >= 3`" rule still covers the 3-band case.
- **(2977) [technical] — Keep the two native-compaction agenda fallbacks.** `compactionStateInstruction` L1791 (`"Save the state needed to resume in your agenda."`) and the `stageCompactionNudge` default action L1854 apply only when `compactUnsupported() != ""` (no `ws/compact`, native compaction without the pooled `wscompact` summarizer), so `(2959)`'s rationale does not cover them; `(2959)` targets the pre-save before `ws/compact`. Pin both strings in a test.
  - *Rejected:* Removing them as well (would leave native-compaction backends with no state-carrying instruction).
- **(2966)=ok — Compatibility tier T0 (patch-safe).** Per `ai-docs/manuals/release-compatibility.md`: changes touch only internal runtime prompt strings, in-process steer/nudge triggers, Claude env-var threshold math, and `ws/compact` tool description text (zero MCP argument, `/mcp` hello, wire, tracker, config, or store schema changes). Old binaries and sessions remain 100% compatible (T0 transparent).
- **(2967)=ok — Single-phase `feat` ticket (`261214-feat-worker-compaction-steer-reliability-and-wording`).** Per `tickets.template("feat")`: all 5 changes share `compaction_steer.go` / `compaction.go` / `compaction_hardcap.go` / `runner_conv_input.go` / `claude_autocompact.go` / `toolsot/01_core.d.ts` and validate together in one `wsagent` + `mcp` verification pass.

## Constraints

- **Required manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`, `agents-plugin-wsflow/`) — all emitted steer/nudge strings and `ws/compact` tool descriptions must remain downstream-project-neutral.
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`) — regenerate `tools_generated.go` and `testdata/tools_golden.json` (and any tool-schema/wording goldens) via the canonical codegen script after editing `toolsot/01_core.d.ts`.
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`).
  - `ai-docs/manuals/testing.md` and `ai-docs/manuals/performance.md` (`agents-plugin-tool/`) — event-driven deterministic tests only (no sleeps), no extra per-event I/O or hot-path allocations.
- **Preserve landed compaction invariants:** Do not regress `7f6a459fe011` hard-cap latches / `compactCapAbort` fence, `b4891c245ebc` ACP takeover `m.flushReply`, or `SingleHardCompactionSteer: true` on AGY (`agy.go:106`).
- **Keep Band 1 gentle and `ws/compact` frictionless:** Do not turn Band 1 into a hard stop; do not reintroduce `agenda.set` calls into any compaction prompt or `ws/compact` schema text. The `(2977)` native-compaction agenda fallbacks (`compaction.go` L1791 and the L1854 default, `compactUnsupported() != ""` only) stay.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261214-bug-compaction-hard-cap-latch-and-post-cap-drain (2026-12-14, done): "Ticket 261214-bug-compaction-hard-cap-latch-and-post-cap-drain Phase 1 step 1 spine: move aboveCompactHard..escalateHardOverflow ... into com[paction_hardcap.go]" — bearing: constrains (hard-cap latch/Stage 2 code now lives in compaction_hardcap.go; preserve its invariants)
- 261214-feat-trim-compaction-mechanical-context (2026-12-14, done): "finishExternalSessionRotation and compactEvent intentionally stay in compaction.go to minimize merge overlap with 261214-feat-trim-compaction-mechanical-context (wsagent rotation paths)." — bearing: constrains
- 261203-feat-home-tutorial-hub-and-compaction-ux (2026-12-03, commit 938fe7fb25): "Raise advisory fixtures above their new soft points while keeping milestone, steer acknowledgment, and recovery assertions intact." — bearing: constrains (existing advisory/steer fixtures pin wording; update them in the same change)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent/compaction_steer.go, compaction.go, compaction_hardcap.go, exec_seams.go or runner_conv_input.go, claude_autocompact.go, mcp/toolsot/01_core.d.ts plus generated mirrors |
| scope.surface | cross-module | wsagent runtime prompts plus mcp ws/compact tool description (tools_generated.go, testdata/tools_golden.json) |
| scope.new_public_symbol | no | compactMilestoneDeferred is an unexported conv field; search of agents-plugin-tool for it returns nothing yet |
| scope.new_type_contract | no | no new exported type or signature; description text only |
| scope.test_surface | existing | wsagent/compaction_advisory_test.go, compaction_test.go, compaction_hardcap_test.go, claude_autocompact_test.go; new cases added to these |
| complexity.reuse_points | confirmed | holdsNotices (exec_seams.go#L488-L490), steerWorkerMilestone, stageCompactionNudge, claudeAutoCompactWindow reused |
| complexity.side_effect_risk | moderate | hard-cap boundary 3 to 2 and re-evaluating steerCompaction from the inbox path touch latch and turn-rotation timing |
| risk.correctness | moderate | deferred-milestone re-evaluation and stageCompactionNudge gating interact with compactWorkerBand and latches |
| risk.fit | moderate | multiple prompt sites plus generated mirrors must stay consistent |
| risk.test | moderate | many existing tests pin agenda.set wording and boundaries=3; deterministic event-driven tests required |
| risk.security_or_contract | low | T0 internal prompt strings and tool description text; no argument, wire, or store change (per (2966)) |

## Phases

### Phase 1: Strengthen late-milestone & hard-cap steers, remove `agenda.set` pre-save wording, and fix the 3 steer-delivery gaps

1. **Remove `agenda.set` pre-save instructions across all 3 sites:**
   - `agents-plugin-tool/internal/wsagent/compaction_steer.go`: update `workerCompactCallHint` (`L186-191`) and `workerHardSteerText` (`L215-222`) so write workers are instructed simply to call `ws/compact` and end their turn (no `agenda.set (or agenda.clear)` prerequisite).
   - `agents-plugin-tool/internal/wsagent/compaction.go`: update `compactionStateInstruction` (`L1780-1792`) and `stageCompactionNudge` (`L1854-1860`) to remove `agenda.set` pre-save requirements (L1789, L1857, L1859) while preserving the read-only report hint where appropriate and keeping the `No summary prose is requested` semantics intact. Keep the native-compaction fallbacks at L1791 and the L1854 default per `(2977)`.
   - `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts`: update `compact` description (`L47`) and `@brief` (`L50`) to remove `"Save any state needed to resume with agenda.set beforehand."` / `"Save state with agenda.set first."`, and regenerate `tools_generated.go`, `testdata/tools_golden.json`, and any dependent golden/descriptor tests.

2. **Strengthen 2/3+ mid-turn milestone & post-hard-cap imperative wording (`agents-plugin-tool/internal/wsagent/compaction_steer.go`, `compaction_hardcap.go`):**
   - Keep Band 1 (`bandIdx == 1`) gentle (`"Continue if you are close to finishing..."`).
   - Escalate late mid-turn milestones (`progress >= 2.0/3.0`, or the final band when `len(bands) >= 3`, per `(2965)`, compared per `(2976)`) to a firm, clear directive to finish only the current atomic step and call `ws/compact` now rather than starting another batch of reads/edits (trimming the overly permissive read-only escape hatch at the late milestone unless all gathering is already complete and only emitting the final answer remains).
   - Upgrade all 3 post-hard-cap steer prompts (`workerHardSteerText`, repeat hard steer `L97-98`, and lead first hard steer `L101-102`) to unmistakable imperative directives: `STOP` starting any new reads, edits, or tool calls; call `ws/compact` (or finish emitting an already-ready report for read-only workers) and end the turn immediately; abrupt forced cut triggers at `120%` (or after the tightened Stage 2 step grace).
   - Update Stage 2 `compactHardBoundaries` grace count in `compaction_hardcap.go` per settled decision (`(2965)`).

3. **Fix AGY `mcpCalls == 0` deferred milestone re-evaluation (`agents-plugin-tool/internal/wsagent/exec_seams.go`, `runner_conv_input.go`, `compaction_steer.go`):**
   - Track when a mid-turn `steerWorkerMilestone` was skipped solely because `holdsNotices(ctl)` was true (`ctl.replacesTurn && c.mcpCalls.Load() > 0`) at a `ToolBoundary` (e.g., `compactMilestoneDeferred bool`, cleared on turn start / successful steer / compaction).
   - When `c.mcpCalls` drops to `0` (`MCPCallBegin` end callback -> `signalInbox()` -> `inboxChanged()`), if `compactMilestoneDeferred` is set and the turn is still active without `holdsNotices(ctl)`, re-run only the milestone branch per `(2975)` (not `c.steerCompaction(true)`) and clear the deferred flag; also clear it at turn end, on compaction, and when hard is crossed.

4. **Restore `compactWorkerBand == 0` turn-end fallback for external steer-capable workers (`agents-plugin-tool/internal/wsagent/compaction.go`):**
   - In `stageCompactionNudge()` (`compaction.go:1801-1809`), change the worker gate to `!c.rec.Lead && c.compactWorkerBand > 0` per `(2974)`: delete the `workerUsesMidTurnCompactionSteers() && !c.r.durableProcess(...)` clause; leave the lead path and the durable-process next-input prepend path unchanged. Thus an external worker that ends a turn above `worker_advisory` having received zero mid-turn steers gets the standalone internal advisory turn as soon as it goes idle (`compaction.go:1835`, `runner_conv_input.go:559`), and its parent-visible report stays its last reportable result.
   - Update the code comment at `compaction.go:1802-1806` to match.

5. **Guard Claude native autocompact window margin above `worker_advisory` (`agents-plugin-tool/internal/wsagent/claude_autocompact.go`):**
   - Inspect `claudeAutoCompactEnv` / `claudeAutoCompactWindow` (`claude_autocompact.go:67-117`) and existing `claude_autocompact_test.go`.
   - Compute `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` (`q`) per `(2973)`: keep `W` unchanged, raise `q` to the reserve-compensated maximum that keeps Claude's trigger at or below `worker_hard` on the largest window, so the trigger sits as far above `worker_advisory` as that ceiling allows on smaller windows (`200k`, where `reserve = 20k` + `13k` buffer compresses headroom). Never exceed `worker_hard` within the `(2973)` assumptions (`reserve = 20k`, window `<= 1M`).
   - Update the `claudeAutoCompactEnv` doc comment with the compensated math and the pairs that cannot clear advisory on a 200k window (e.g. percent-only `75%`/`80%`). Acceptance: the `(2973)` expected values hold exactly.

6. **Verification:**
   - Add deterministic unit & `-race` tests covering:
     - `agenda.set` removal across worker soft/hard steers, lead hard steer, turn-end nudge, and `ws/compact` descriptor/golden tests;
     - Band 1 gentle vs 2/3+ firm wording + imperative worker/repeat/lead hard-cap steers + tightened Stage 2 boundary count;
     - `MCPCallBegin`/`MCPCallEnd` (`holdsNotices`) deferring a `ToolBoundary` milestone steer and firing it immediately upon `mcpCalls -> 0`;
     - External steer-capable worker ending a turn above `worker_advisory` with `compactWorkerBand == 0` staging the standalone internal turn-end nudge, with the parent-visible report unchanged (and skipping it when `compactWorkerBand > 0`; lead and durable paths unchanged);
     - Deferred milestone re-run after an MCP call ending past hard does not send a boundary hard steer (`(2975)`);
     - Native-compaction fallbacks (`compactUnsupported() != ""`) still emit the two agenda lines (`(2977)`);
     - `claudeAutoCompactEnv` producing the `(2973)` expected `W`/`q` values, with Claude's trigger at or below `worker_hard` on `200k` and `1M` windows and tight/normal advisory-hard pairs.
   - Existing assertions to update (verified present): `compaction_advisory_test.go` L29, L387, L732-L742 (`agenda.set` in steer/nudge text); `compaction_test.go` L658, L690 (hard-coded advisory string with `Save resume state`); `compaction_lossless_prose_test.go` L381 (`agenda.set`/`agenda.clear`); `compaction_latch_reset_test.go` L401, `compaction_hardcap_test.go` L220-L238, and `TestHardCapStage1LeavesTurnRunningStage2OnlyAtBoundary` (`compaction_hardcap_test.go` L125-L140, drives three post-steer boundaries) (boundary count 3).
   - Run `go test -race -count=1 -timeout 40m ./internal/wsagent/... ./internal/mcp/...` (or targeted packages under `ws/exec.locked` without `lane`), `go test -count=1 -short -run '^TestTestwaitRatchet$' ./internal/wstestutil`, `go vet ./...`, `GOOS=windows go vet ./...`, and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.

### Result (2e9b83ec6f) - 2026-12-14

Landed on `impl/develop/fruit-rally-shut` (`314e2615e4..2e9b83ec6f`): `f8b0852362` (wording, `agenda.set` removal, Stage 2 grace 3->2, `ws/compact` schema + regenerated `tools_generated.go` / `tools_golden.json` / `return-shapes/baseline.json`), `43a1a1993f` (deferred milestone re-evaluation + band-0 turn-end gate), `a737cf35fb` (Claude autocompact `q`), `2e9b83ec6f` (review wording fix).

- **Step 1 (2959/2977):** worker hint/hard steers, `compactionStateInstruction` (supported path now `"Call ws/compact now."`), and `stageCompactionNudge` supported actions no longer mention `agenda.set`; both native-compaction agenda fallbacks are kept and pinned by `TestNativeCompactionAgendaFallbacksPinned`; `ws/compact` description/`@brief` trimmed.
- **Step 2 (2960/2965/2976):** Band 1 is unchanged; late milestone fires at `progress >= 2.0/3.0-1e-9` or the final band (>=3 bands), with a firm "finish only the current atomic step ... call ws/compact now" directive and a trimmed read-only escape hatch; worker, repeat, and lead hard steers now say `STOP` starting new reads/edits/other tool calls, end the turn immediately, and cut at 120% or after two more model steps; `compactHardBoundaries >= 2`.
- **Step 3 (2975):** new `conv.compactMilestoneDeferred`, set when `holdsNotices` holds a below-hard boundary milestone. `steerDeferredMilestone()` runs from `inboxChanged` and re-runs only the milestone branch, never `steerCompaction(true)`. The flag is cleared on steer, hard crossing, turn begin (`onIdleCompactionTurnBegin`), `endTurn`, compaction end, and `loadCompaction`.
- **Step 4 (2974):** gate is `!c.rec.Lead && c.compactWorkerBand > 0`; `workerUsesMidTurnCompactionSteers` deleted (no callers left); `TestACPCompactionSteerSkipsSettledTurnOnBufferedToolBoundary` now expects the band-0 internal advisory turn.
- **Step 5 (2973):** `q = floor(min(T*100/(W-20000), P*Wmax/(Wmax-20000)))`, where `Wmax` = W or `claudeAutoCompactMaxWindow = 1_000_000`. Results: builtin pair -> `W=625000, q=82`; percent-only `75%/80%` -> `q=81`. `TestClaudeAutoCompactEnvKeepsThresholds` now requires trigger <= hard inside the stated assumptions and < 120% outside them.
- **Verification:** `go test -race -count=1 -timeout 40m ./internal/wsagent/... ./internal/mcp/...` passed for all `wsagent` packages. In `internal/mcp`, only `TestImplMergeRequiresExactLocalRefsDespiteTagShadows` failed: the `git check-ref-format` child process crashed with a ThreadSanitizer `CHECK failed`. That test passed an isolated `-race -count=3` rerun. After the review fix, a focused `-race` run of the wsagent compaction/steer/milestone/hardcap/ACP/nudge/advisory tests passed. `go vet ./...` and `GOOS=windows go vet ./...` passed, as did `generate-package-assets.py --check` and `TestTestwaitRatchet -short`. Review: code-review-lite and code-review-performance:medium had no Critical or Important findings. Fixed Minors: grace wording and the lead STOP/ws/compact conflict. Left as is: the deferred flag can also be set when no band is pending; the re-run is an idempotent no-op that clears it.

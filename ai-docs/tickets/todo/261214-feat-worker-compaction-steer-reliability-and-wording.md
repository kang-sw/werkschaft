---
title: "워커·리드 컴팩션 steer 신뢰성 개선, 2/3·하드캡 문구 강화 및 agenda.set 사전 저장 문구 제거"
---

# Worker & Lead Compaction Steer Reliability, Late-Milestone/Hard-Cap Wording, and `agenda.set` Removal

## Background

Live empirical measurement on an AGY `explore:small` worker (`id:kettleearshotscabbedfoil`, `gemini-4-hydrogen`, `develop @ ab360ff6ede5`, `worker_advisory = 200k`, `worker_hard = 300k`, bands `200k / 233.3k / 266.7k`) combined with a full post-`7f6a459fe011` code audit (`id:kettleearshotscabbedfoil`, `id:racefamishedhandstandemu`, `id:vistadriftramrodheadway`) established five concrete compaction-steer issues:

1. **Late mid-turn milestone & post-hard-cap steer wording are too weak (`agents-plugin-tool/internal/wsagent/compaction_steer.go:88-103, 186-222`):**
   - Live telemetry proved AGY ACP delivered and accepted all 4 steers (`compaction_steer_sent = 4`, `compaction_steer_accepted = 4`, `compaction_steer_refused = 0`), and `ws/compact` is Tier-0 visible and callable even for read-only workers (`builtin.go:68-83`, `code_mode.go:80-82`, `permission_gate.go:25-33`).
   - However, Band 3 (`checkpoint 3/3`, `266.7k/300k`) still uses soft phrasing (`"Prefer finishing your current atomic edit or check and ... soon"`), and read-only workers get `"(or put resume state in your report)"` on every band.
   - Post-hard-cap steers (`100%+`) also have weak spots: `workerHardSteerText` (`compaction_steer.go:218-221`) says `"Stop exploring"` (awkward for editing/testing workers) without explicitly forbidding new tool calls/reads/edits; repeat hard steers (`compaction_steer.go:97-98`, Claude/Codex) emit a terse `"Hard %s, +%.0f%% (%s). End your turn..."` without a tool-stop command or `120%` forced-cut warning; and lead hard steer (`compaction_steer.go:101-102`) uses soft `"Wrap up the current step"` phrasing without a forced-cut warning.
2. **Redundant `"save resume state with agenda.set (or agenda.clear)"` instruction adds friction (`ec40472849`):**
   - Because `ws` runs an off-actor pooled `wscompact` summarizer over the retained audit transcript plus the continuously maintained agenda, instructing an agent at 260k–300k tokens to make an extra `agenda.set` call before `ws/compact` wastes a high-context LLM turn and adds hesitation to calling `ws/compact`.
   - Three sites still carry this instruction: `agents-plugin-tool/internal/wsagent/compaction_steer.go:190,221`, `agents-plugin-tool/internal/wsagent/compaction.go:1789,1791,1854,1857,1859`, and `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts:47,50` (plus generated/golden mirrors `tools_generated.go` and `testdata/tools_golden.json`).
3. **AGY `mcpCalls` returning to `0` never re-evaluates deferred milestones (`exec_seams.go:475-478`, `runner_conv_input.go:315-334`, `compaction_steer.go:77`):**
   - For `replacesTurn` backends (AGY ACP), `holdsNotices(ctl)` suppresses `steerWorkerMilestone` at `ToolBoundary` whenever `c.mcpCalls.Load() > 0` (active MCP calls such as `ws/do`). When `c.mcpCalls` decrements back to `0`, `MCPCallBegin`'s end callback only calls `c.signalInbox()`, and `inboxChanged()` does not re-evaluate `steerCompaction(true)` — so the deferred milestone steer is dropped until another tool boundary happens to occur while `mcpCalls == 0`.
4. **External steer-capable workers suppress turn-end fallback even when `compactWorkerBand == 0` (`compaction.go:1801-1809`):**
   - `stageCompactionNudge()` skips turn-end nudging whenever `!c.rec.Lead && (c.compactWorkerBand > 0 || (c.workerUsesMidTurnCompactionSteers() && !c.r.durableProcess(c.rec.Backend)))`. Thus external workers (AGY, Claude, Codex) that cross `worker_advisory` without ever receiving a mid-turn steer (`compactWorkerBand == 0`, e.g., suppressed by `holdsNotices` or no `ToolBoundary` after crossing `soft`) get zero turn-end fallback nudge.
5. **Claude native autocompact window lacks a lower-bound margin above `worker_advisory` (`claude_autocompact.go:67-117`):**
   - `claudeAutoCompactEnv` / `claudeAutoCompactWindow` computes `CLAUDE_CODE_AUTO_COMPACT_WINDOW` (`W`) and `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` (`q`) to keep Claude's native trigger `min(floor((w-reserve)*q/100), w-reserve-13000)` at or below `worker_hard`, without ensuring safe headroom above `worker_advisory`. On `200k`-window models or tight advisory/hard pairs, Claude's native autocompact can fire near or below `worker_advisory`, preempting `ws` mid-turn steers and `ws/compact`.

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

## Open Decision Queue

Last ID: (2967)

(2965) [open] [technical] Set Stage 2 post-steer hard-cap grace to 2 model-step boundaries (down from 3) and late-milestone escalation threshold to `progress >= 2.0/3.0` (or final band)
  Lowering `compactHardBoundaries` forced-interrupt threshold in `compaction_hardcap.go:253-256` from `3` to `2` post-steer model steps (while keeping the `120%` immediate cut backstop) and triggering the stronger late-milestone wording at `progress >= 2.0/3.0` (or final band when `len(bands) >= 3`) over keeping `3` steps and `progress >= 0.75` - gives a worker 1–2 bounded steps to finish or call `ws/compact` after the imperative `STOP` steer while cutting runaway loops one full high-token step earlier, and directly matches the owner's 2/3 checkpoint guidance across both 3-band (`200k/233k/267k`) and wider (`>150k` span) ranges.

(2966) [open] [announced] Compatibility tier T0 (patch-safe)
  Per `ai-docs/manuals/release-compatibility.md`: changes touch only internal runtime prompt strings, in-process steer/nudge triggers, Claude env-var threshold math, and `ws/compact` tool description text (zero MCP argument, `/mcp` hello, wire, tracker, config, or store schema changes). Old binaries and sessions remain 100% compatible (T0 transparent).

(2967) [open] [announced] Single-phase `feat` ticket (`261214-feat-worker-compaction-steer-reliability-and-wording`)
  Per `tickets.template("feat")`: all 5 changes share `compaction_steer.go` / `compaction.go` / `compaction_hardcap.go` / `runner_conv_input.go` / `claude_autocompact.go` / `toolsot/01_core.d.ts` and validate together in one `wsagent` + `mcp` verification pass.

## Constraints

- **Required manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`, `agents-plugin-wsflow/`) — all emitted steer/nudge strings and `ws/compact` tool descriptions must remain downstream-project-neutral.
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`) — regenerate `tools_generated.go` and `testdata/tools_golden.json` (and any tool-schema/wording goldens) via the canonical codegen script after editing `toolsot/01_core.d.ts`.
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`).
  - `ai-docs/manuals/testing.md` and `ai-docs/manuals/performance.md` (`agents-plugin-tool/`) — event-driven deterministic tests only (no sleeps), no extra per-event I/O or hot-path allocations.
- **Preserve landed compaction invariants:** Do not regress `7f6a459fe011` hard-cap latches / `compactCapAbort` fence, `b4891c245ebc` ACP takeover `m.flushReply`, or `SingleHardCompactionSteer: true` on AGY (`agy.go:106`).
- **Keep Band 1 gentle and `ws/compact` frictionless:** Do not turn Band 1 into a hard stop; do not reintroduce `agenda.set` calls into any compaction prompt or `ws/compact` schema text.

## Phases

### Phase 1: Strengthen late-milestone & hard-cap steers, remove `agenda.set` pre-save wording, and fix the 3 steer-delivery gaps

1. **Remove `agenda.set` pre-save instructions across all 3 sites:**
   - `agents-plugin-tool/internal/wsagent/compaction_steer.go`: update `workerCompactCallHint` (`L186-191`) and `workerHardSteerText` (`L215-222`) so write workers are instructed simply to call `ws/compact` and end their turn (no `agenda.set (or agenda.clear)` prerequisite).
   - `agents-plugin-tool/internal/wsagent/compaction.go`: update `compactionStateInstruction` (`L1780-1792`) and `stageCompactionNudge` (`L1854-1860`) to remove `agenda.set` pre-save requirements while preserving the read-only report hint where appropriate and keeping the `No summary prose is requested` semantics intact.
   - `agents-plugin-tool/internal/mcp/toolsot/01_core.d.ts`: update `compact` description (`L47`) and `@brief` (`L50`) to remove `"Save any state needed to resume with agenda.set beforehand."` / `"Save state with agenda.set first."`, and regenerate `tools_generated.go`, `testdata/tools_golden.json`, and any dependent golden/descriptor tests.

2. **Strengthen 2/3+ mid-turn milestone & post-hard-cap imperative wording (`agents-plugin-tool/internal/wsagent/compaction_steer.go`, `compaction_hardcap.go`):**
   - Keep Band 1 (`bandIdx == 1`) gentle (`"Continue if you are close to finishing..."`).
   - Escalate late mid-turn milestones (at/past the 2/3 threshold or final pre-hard band) to a firm, clear directive to finish only the current atomic step and call `ws/compact` now rather than starting another batch of reads/edits (trimming the overly permissive read-only escape hatch at the late milestone unless all gathering is already complete and only emitting the final answer remains).
   - Upgrade all 3 post-hard-cap steer prompts (`workerHardSteerText`, repeat hard steer `L97-98`, and lead first hard steer `L101-102`) to unmistakable imperative directives: `STOP` starting any new reads, edits, or tool calls; call `ws/compact` (or finish emitting an already-ready report for read-only workers) and end the turn immediately; abrupt forced cut triggers at `120%` (or after the tightened Stage 2 step grace).
   - Update Stage 2 `compactHardBoundaries` grace count in `compaction_hardcap.go` per settled decision (`(2965)`).

3. **Fix AGY `mcpCalls == 0` deferred milestone re-evaluation (`agents-plugin-tool/internal/wsagent/exec_seams.go`, `runner_conv_input.go`, `compaction_steer.go`):**
   - Track when a mid-turn `steerWorkerMilestone` was skipped solely because `holdsNotices(ctl)` was true (`ctl.replacesTurn && c.mcpCalls.Load() > 0`) at a `ToolBoundary` (e.g., `compactMilestoneDeferred bool`, cleared on turn start / successful steer / compaction).
   - When `c.mcpCalls` drops to `0` (`MCPCallBegin` end callback -> `signalInbox()` -> `inboxChanged()`), if `compactMilestoneDeferred` is set and the turn is still active without `holdsNotices(ctl)`, re-evaluate `c.steerCompaction(true)` cleanly and clear the deferred flag.

4. **Restore `compactWorkerBand == 0` turn-end fallback for external steer-capable workers (`agents-plugin-tool/internal/wsagent/compaction.go`):**
   - In `stageCompactionNudge()` (`compaction.go:1801-1809`), suppress turn-end fallback only when `c.compactWorkerBand > 0` (at least one mid-turn milestone steer actually fired), NOT unconditionally when `c.compactWorkerBand == 0` on external steer-capable backends (`!c.r.durableProcess(...)`). Thus if a worker ends a turn above `worker_advisory` having received zero mid-turn steers, it still receives the turn-end fallback nudge before its next turn.

5. **Guard Claude native autocompact window margin above `worker_advisory` (`agents-plugin-tool/internal/wsagent/claude_autocompact.go`):**
   - Inspect `claudeAutoCompactEnv` / `claudeAutoCompactWindow` (`claude_autocompact.go:67-117`) and existing `claude_autocompact_test.go`.
   - Ensure the computed `CLAUDE_CODE_AUTO_COMPACT_WINDOW` (`W`) and `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` (`q`) keep Claude's native autocompact trigger safely above `worker_advisory` whenever `worker_hard > worker_advisory` (with clean, documented fallback math on smaller model windows like `200k` where `reserve = 20k` + `13k` buffer compresses headroom, never silently setting native autocompact at or below `worker_advisory` when avoidable, and never exceeding `worker_hard`).

6. **Verification:**
   - Add deterministic unit & `-race` tests covering:
     - `agenda.set` removal across worker soft/hard steers, lead hard steer, turn-end nudge, and `ws/compact` descriptor/golden tests;
     - Band 1 gentle vs 2/3+ firm wording + imperative worker/repeat/lead hard-cap steers + tightened Stage 2 boundary count;
     - `MCPCallBegin`/`MCPCallEnd` (`holdsNotices`) deferring a `ToolBoundary` milestone steer and firing it immediately upon `mcpCalls -> 0`;
     - External steer-capable worker ending a turn above `worker_advisory` with `compactWorkerBand == 0` staging the turn-end fallback nudge (and skipping it when `compactWorkerBand > 0`);
     - `claudeAutoCompactEnv` preserving margin above `worker_advisory` across `200k` and `1M` windows and tight/normal advisory-hard pairs.
   - Run `go test -race -count=1 ./internal/wsagent/... ./internal/mcp/...` (or targeted packages under `ws/exec.locked` without `lane`), `go test -count=1 -short -run '^TestTestwaitRatchet$' ./internal/wstestutil`, `go vet ./...`, `GOOS=windows go vet ./...`, and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.

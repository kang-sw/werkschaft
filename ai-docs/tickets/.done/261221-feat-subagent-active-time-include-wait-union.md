---
title: 서브에이전트 누적 활성 시간(⏱)에 하위 서브에이전트·백그라운드 작업 대기 합집합 포함
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6cf60910313d5548
sage-review-completeness-reviewed: 6cf60910313d5548
completed: 2026-12-21
---

# Include Subagent and Background Task Wait Time in Subagent Cumulative Active Time

## Background

In the dashboard agent tree hover card (`#hud-tooltip` / `agents-plugin-tool/frontend/src/hud-card.ts:276-288`, classic fallback `agents-plugin-tool/internal/wsdashboard/assets/dashboard-hud.js:417-423`, and `#agpop` agent card at `dashboard.tmpl:441`), each subagent row displays a single cumulative active-time indicator (`⏱`) driven by `Record.ActiveMs` + `AgentNode.ActiveSince()` (`wsdashboard/pageview.go:429-436`, `pageview_hud.go:288-289`).

Today, `Record.ActiveMs` counts **own open model turns only**:
- `finishActiveTurn` (`agents-plugin-tool/internal/wsagent/spawn.go:596-604`) closes only `now - TurnStartedAt` when `Parent != nil && TurnOpen && TurnStartedAt != 0`.
- When a subagent finishes its own turn and enters a holding/waiting state (`refreshHolding` at `spawn.go:618-685` — waiting on nested child subagents via `hasActiveResidentChild`, owned live hosted exec jobs via `ownsLiveExec`, or harness `BackgroundTasks`), only boolean flags (`holding` / `holdingShell`) are published with no segment start timestamp and zero contribution to `ActiveMs`.
- Consequently, `AgentNode.ActiveSince()` returns `0` whenever `TurnStartedAt == 0` (asserted in `wsdashboard/pageview_holding_test.go:20-26,73-76`), freezing the `⏱` timer during delegated subagent or background-job waits and under-reporting a subagent's real active work time.

Settled direction (Owner whiteboard `agent-tree-hover-awake-duration`, `p149` pivot and `(6316)=a`): keep the existing cumulative active-time UI (`⏱`, adding **no** new indicator), and expand subagent cumulative active-time accounting to accumulate the **non-overlapping union** of own turn and active subagent/background waits while keeping `TurnStartedAt` and companion turn attribution strictly turn-only.

## Decisions

- **No new UI indicator; reuse existing cumulative active-time display (`⏱`) (Owner `p149` pivot, `(6316)=a`).**
  - `#hud-tooltip` (`hud-card.ts:276-288`), classic HUD fallback (`dashboard-hud.js:417-423`), and `#agpop` (`dashboard.tmpl:441`) continue rendering the single existing `ElapsedMs` / `ActiveSince` clock cell (`<time data-f="since">` when `activeSince > 0`, otherwise `dur(elapsedMs)`).
  - `overview_agents_route.go:308-311` copies closed `ActiveMs` and turn timestamps, but `overview-agents.ts:132-137` computes active elapsed time from `turnStartedAtMs || startedAtMs`, without adding `ActiveMs` or using a union start. Implement explicit live-union parity under confirmed (6317)=a.

- **Subagent active-time union definition and exclusions (Owner `(6316)=a`).**
  - For hosted subagent rows (`Parent != nil` in `wsagent`), the active-union predicate is true whenever **any** of the following four conditions holds:
    1. Own open turn (`TurnOpen` / active turn in `wsagent`).
    2. Waiting on nested live child subagents (`hasActiveResidentChild`, `wsagent/spawn.go:648-650,750-774`).
    3. Waiting on owned running hosted exec jobs (`ownsLiveExec`, `wsagent/exec_lifecycle.go:22-35,644-655`).
    4. Active harness background tasks (`State.BackgroundTasks > 0`, `wsagent/runner_state.go:165-167`).
  - **Explicitly excluded:**
    - `whiteboard.execute` (lead-only tool; does not apply to subagents — explicitly confirmed by Owner on `(6316)`).
    - `ws/cron` schedules (sleeping timers such as 3-hour recurring schedules are not active work; only delivered turns or live work count).
    - Lead session rows (`wslive.Lead` has no `ActiveMs` field; lead hover `hover.turn`/`hover.lastturn` is untouched).
    - Native non-hosted subagent rows in `wslive` (`state_projection.go:65-95`), which have no `wsagent` holding/exec visibility and retain existing running-span accumulation.

- **Single persisted union-segment accumulator — zero double-counting and restart continuity (Owner `(6316)=a`).**
  - Add an additive, persisted, optional (`omitempty`) union-segment start timestamp on `wsagent.Record` (e.g. `ActivityStartedAt int64 \`json:"activity_started_at,omitempty"\``), projected through `wsagent.State` → `SpawnAgentEvent` → `wslive.Agent` (`snapshot.go`, `state_projection.go`).
  - **Union transition rule:**
    - When the 4-way active-union predicate transitions `false → true` and `ActivityStartedAt == 0`, set `ActivityStartedAt = now` (using `TurnStartedAt` when entering via an own turn so own-turn start timestamps stay aligned).
    - While the union remains `true` (e.g., a nested child or hosted exec starts during an open own turn and continues after the own turn ends, or multiple children/exec jobs overlap), keep the existing `ActivityStartedAt` unchanged — **never** add overlapping sub-intervals or start a second concurrent segment.
    - When the entire 4-way active-union predicate transitions `true → false` (or on terminal close/reclaim) and `ActivityStartedAt > 0`, add `max(now - ActivityStartedAt, 0)` to `Record.ActiveMs` once and clear `ActivityStartedAt = 0` (idempotent guard matching `finishActiveTurn`).
  - **Restart / reattach continuity:** across union-aware writer runs under (6319), because `ActivityStartedAt` is persisted on `Record` (and `BindExecJobs` revives owners of surviving hosted exec jobs on daemon restart at `exec_lifecycle.go:199-255`), an active wait segment that spans a daemon restart continues accurately without losing elapsed wait time.
  - **`AgentNode.ActiveSince()` (`wsdashboard/pageview.go:429-436`):** apply (6318) eligibility and derive the live ticking base from `ActivityStartedAt - ActiveMs` (falling back to `TurnStartedAt - ActiveMs` when `ActivityStartedAt == 0` for native or legacy rows) whenever the row is running/holding with a nonzero segment start, so the existing `⏱` clock ticks smoothly during both own turns and active subagent/exec/background waits.

- **Strict separation of `TurnStartedAt` and companion turn attribution (Owner `(6316)=a`).**
  - **`TurnStartedAt` remains strictly turn-only** (`0` whenever the child's own model turn is closed). Never populate `TurnStartedAt` during idle holding/waiting — it is required as the own-turn identity boundary by unanswered input/recovery (`unanswered_input.go`, `unanswered_recovery.go`), supervisor/watchdog (`supervisor.go`), board fingerprints (`board_sidecar_inputs.go`), reattach/replay (`runner_reattach.go`), and companion `ownWorking` classification (`companion_brain_activity_test.go`).
  - **Protect `dashboard-companion-relay.js:455-471,511-527`:** today, the companion relay reconstructs a child's current own-turn start via `activeSince + elapsedMs` and compares report timestamps against `turnStartedMs`. Because `activeSince` will now advance during holding/waiting when `TurnStartedAt == 0`, expose or thread an explicit turn-only timestamp (`turnStartedAt` / `TurnStartedAtMs`) on `HUDNode` (or guard relay attribution to use the turn-only field) so `subagent.done` attribution and `Rate()` / turn-only metrics (`pageview_holding_test.go`) do not regress.
  - Update `wsdashboard/pageview_holding_test.go:20-26,73-76` specifically to assert the new split invariant: a held-idle row waiting on a child/exec/background task advances `ActiveSince()` (cumulative union timer) while keeping turn-only metrics (`TurnStartedAt == 0`, `Rate() == 0`) cleared.

- **Compatibility tier: T0 transparent.**
  - New `activity_started_at` (`omitempty`) JSON field on `wsagent.Record` (`record.go:345,371-372,405-499`), `wslive` snapshot (`state_projection.go:602-603`), and render-only `HUDNode` (`pageview_hud.go:32-50`) are additive optional fields. The pre-change Record reader retains unknown top-level members (`record.go#L405-L473`), and its custom writer overlays known fields while preserving those members (`record.go#L476-L499`); `writeRecord` invokes that writer (`record.go#L601-L617`). Thus a new writer can persist the optional field, this pre-change writer can read/modify/rewrite it without dropping it, and a new reader can recover the retained start on reopening. This proves field retention, not timing correctness after an old writer changes known `ActiveMs` / turn fields. The snapshot reader ignores unknown fields (`wslive/snapshot.go#L565-L579`); snapshot timing is projected from hosted events (`wslive/state_projection.go#L97-L109, L602-L603`). No MCP tool, `/mcp` hello, or store-schema version boundary is planned; the Owner-confirmed downgrade contract in (6319) applies: exact timing continuity covers union-aware writers; supported downgrade requires a settled/drained union (`ActivityStartedAt == 0`). An old writer crossing an open segment guarantees field retention and non-panic only, with no exact millisecond recovery guarantee.

- **Rejected alternatives:**
  - *Option B (`(6316)`): include only nested live child waits and exclude hosted exec / harness `BackgroundTasks`.* Rejected per Owner `(6316)=a`.
  - *Option C (`(6316)`): keep turn-only `ActiveMs`.* Rejected per Owner `(6316)=a`.
  - *Adding a new separate "awake since / continuous work" UI indicator (`(6301)`–`(6302)`).* Superseded by Owner's `p149` pivot to reuse the existing `⏱` cumulative active-time UI.
  - *Reusing `TurnStartedAt` for holding/waiting intervals or adding separate per-child/per-exec elapsed durations.* Rejected because overloading `TurnStartedAt` breaks supervisor/watchdog/recovery/companion invariants, and independent per-source addition would double-count overlapping work.

- **(6317) Overview live parity uses the existing duration cell (Owner confirmed (6317)=a).**
  - Project the union start timestamp through `overview_agents_route.go` and its UI item type; update `overview-agents.ts:132-137` to combine accumulated `ActiveMs` with the eligible current union segment. HUD, agent cards, and Overview display the same cumulative union time, including active held-done rows. Use (6318) eligibility and retain native/legacy fallback behavior.
  - Add no indicator. Rejected: deferring overview live parity (Option B), because the Owner selected consistent cumulative semantics across existing displays.

- **(6318) Holding-row ticker eligibility follows the confirmed union contract (announced; auto-confirmed from fact gap).**
  - A live hosted row with an authoritative open union segment must tick even when own-turn status is `done` and `IsRunning()` is false. Holding alone is insufficient: grace, queued-mail and compaction-only holding must not open a segment. Truly closed/dead rows must settle and clear the segment and must not tick from a stale projected start. Keep `IsRunning()`, `Rate()` and turn attribution unchanged.
  - Citation: Owner (6316)=a requires active child/exec/background waits in the cumulative clock while keeping turn-only metrics cleared; `pageview_holding_test.go:20-26,73-76` demonstrates live held-done rows. Reject retaining the own-turn-only `IsRunning()` ticker guard.

- **(6319) T0 single accumulator with explicit downgrade limits (Owner confirmed Option (a), whiteboard (6324)=a).**
  - Retain additive optional `ActivityStartedAt` (`omitempty`) and the single persisted union-segment accumulator. Exact elapsed-time continuity is guaranteed across union-aware writer runs and their restart/reattach paths.
  - A supported downgrade requires the union already settled/drained (`ActivityStartedAt == 0`) before the pre-change writer runs. Preserve settled `ActiveMs` through old-writer turn accumulation and subsequent new-reader reopen.
  - If a pre-change writer instead overlaps an open union segment, guarantee unknown-field retention and non-panic only; exact millisecond recovery is explicitly outside the guarantee. That writer can add overlapping own-turn durations and cannot record an active wait's true endpoint. Do not invent a baseline or reconstruct an exact total from insufficient retained data.
  - Rejected: Option (b), redesigning persisted/version coordination or introducing a T3 boundary to preserve exact active-downgrade timing. The Owner chose the small T0 surface and qualified downgrade continuity.

- **(6320) Split nonterminal own-turn clearing from terminal union settlement (technical; auto-confirmed reviewer autonomous fix).**
  - A predicate-driven union reconciler over unconditional union settlement at every `finishActiveTurn` site — ordinary `stageTurnSettlement` and idle-compaction advisory retirement do not terminate a conversation. Clear own-turn identity, then reconcile all four active sources outside conflicting locks; keep an existing union start while any source remains active. Only genuine terminal conversation paths force settlement.
  - Replace the obsolete own-turn-only accumulation at `spawn.go:598-604` rather than leaving a parallel increment path. Rejected: closing/reopening the union at nonterminal turn retirement, which fragments overlapping child/exec/background work.

- **(6321) Agent-card rendering uses cumulative-clock eligibility (technical; auto-confirmed reviewer autonomous fix).**
  - Shared union-clock eligibility over the existing template's `IsRunning()` gate — `dashboard.tmpl:361` otherwise suppresses held-done ticking even when `ActiveSince()` is fixed. Update only the existing duration cell and verify rendered held-done, true terminal and stale-start cases, preserving own-turn status and metrics.
  - Rejected: changing `ActiveSince()` alone while retaining the template gate.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Binding manuals (read before editing matching paths):
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`, avoid redundant disk writes on hot projection paths; persist `ActivityStartedAt` only on state transitions)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`, unified test wait criteria — `wstestutil.Wait*`, no raw `time.Sleep`/unjustified timers, OS/CI parity)
  - `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md` (`agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/frontend/`)
- Preserve zero-leak/idempotent settlement on genuine terminal close/crash/dead-binding paths; preserve open union segments across nonterminal turn clearing, worker rejoin and idle-compaction advisory retirement when active sources remain (all six production `finishActiveTurn` call sites: `spawn.go:813`, `runner_finish_close.go:178`, `durable_close.go:122`, `dead_binding.go:31`, `worker_rejoin.go:249`, `compaction_idle_nudge.go:382`). The only production `wsagent` increment is `spawn.go:602` (bounded search: `rg -n "ActiveMs.*\+=|finishActiveTurn\(" agents-plugin-tool/internal/wsagent --glob "!**/*_test.go"`).
- Supported downgrade must start with a settled/drained union (`ActivityStartedAt == 0`); exact timing continuity across old-writer overlap of an open segment is out of scope under Owner-confirmed (6319).
- Never count `whiteboard.execute` or sleeping `ws/cron` schedules in subagent `ActiveMs`.
- Keep `TurnStartedAt` strictly turn-only and preserve `dashboard-companion-relay.js` `subagent.done` turn attribution.

- Existing timing-copy boundaries also include `durable_settle.go:117`, `runner_closed_cache.go:63`, `runner_durable.go:131`, `runner_state.go:317`, and `spawn_live.go:52-59`; `session_migration_continuity.go:71,96` currently carries turn identity but no `ActiveMs`. Own-turn opening also occurs in `runner_events.go:742-776` and `compaction_hardcap.go:217-241`; internal-prompt clearing is separate at `runner_events_process.go:304-313`.
- Existing `holding` includes more than the four selected sources: grace timers, queued mail/reports/steers and compaction resume (`spawn.go#L635-L645`). The selected predicate cannot be inferred from `holding` alone.

## Relations

| stem | declared as | status | evidence |
|---|---|---|---|
| none | none | none | No blocker, predecessor, landing-order, or related ticket is declared in this ticket. |

## Prior Decisions

- bc379e6312 (2026-11-13, commit): "Reuse the existing since ticker with a shifted base and place finished ago in metadata, avoiding a separate client timer and keeping shared asset edits minimal." — bearing: supports
- db5e701842 (2026-12-15, commit): "The focused wsagent union passed 43 top-level tests. The holding, debounce and resident-child race selector passed 7 top-level tests. No skips or warnings." — bearing: constrains
- afb5959a41 (2026-11-13, commit): "Owner request 2026-11-13 (whiteboard topic agent-time): agent row top-line time shows cumulative running time; ago moves to the second line after t/s." — bearing: supports
- cd128802f2 (2026-12-20, commit): "Wake boundary: per-conv atomic latch set before and inside each retirement" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent/record.go, spawn.go; wslive/snapshot.go; wsdashboard/pageview.go, pageview_hud.go, assets/dashboard-companion-relay.js; overview_agents_route.go; frontend/src/overview-agents.ts |
| scope.surface | cross-module | Record → State → SpawnAgentEvent → wslive.Agent → HUDNode and Overview route/UI |
| scope.new_public_symbol | yes | Exported ActivityStartedAt field on Record, State, event and Agent is planned. |
| scope.new_type_contract | yes | Optional persisted union timestamp and turn-only HUD timestamp contract. |
| scope.test_surface | existing | wsagent/active_time_test.go, wslive/active_time_test.go, wsdashboard/pageview_holding_test.go, frontend-companion-relay-overlay.test.js exist. |
| complexity.reuse_points | confirmed | Existing ActiveMs accumulator, ActiveSince ticker, ownsLiveExec, hasActiveResidentChild. |
| complexity.side_effect_risk | high | Durable settlement and restart/rejoin timing span concurrent child and exec lifecycles. |
| risk.correctness | high | Overlap, terminal settlement and stale starts can double-count or leak time. |
| risk.fit | moderate | Owner requires four-way union and turn-only attribution; overview live Overview parity is confirmed under (6317). |
| risk.test | high | Restart and overlap matrix crosses event projection, durable state and companion relay. |
| risk.security_or_contract | moderate | Optional persisted JSON and HUD fields must preserve T0 and turn attribution. |

## Phases

### Phase 1: Union active-time accumulator across `wsagent`, `wslive`, and `wsdashboard` with companion-relay protection and regression tests

1. **Hosted subagent union accumulator (`agents-plugin-tool/internal/wsagent/`):**
   - Add persisted additive `ActivityStartedAt int64 \`json:"activity_started_at,omitempty"\`` on `Record` (`record.go`), `State` (`runner_state.go`), durable/closed state snapshots (`runner_durable.go`), migration continuity (`session_migration_continuity.go`), and `SpawnAgentEvent` (`spawn_live.go`).
   - Implement a single union-segment state machine driven by the 4-way subagent active predicate (`TurnOpen || hasActiveResidentChild || ownsLiveExec || BackgroundTasks > 0`) for `Parent != nil` children:
     - Open `ActivityStartedAt` on `false → true` transition (aligned to `TurnStartedAt` when starting from an own turn).
     - Keep `ActivityStartedAt` unchanged across overlapping transitions (own turn → child/exec continues after turn ends, or multiple overlapping children/execs).
     - Close `ActivityStartedAt` into `Record.ActiveMs` once on `true → false` transition and on genuine terminal conversation paths; audit and classify all existing settlement sites (`spawn.go`, `runner_finish_close.go`, `durable_close.go`, `dead_binding.go`, `worker_rejoin.go`, `compaction_idle_nudge.go:382`) under (6320), while keeping `TurnStartedAt` strictly cleared when `TurnOpen` ends. Nonterminal own-turn settlement (`stageTurnSettlement` and idle-compaction advisory retirement) clears turn identity and reconciles the four-way predicate without closing an ongoing wait segment; replace the old own-turn increment path, and do not introduce parallel accumulation.
   - Ensure `ExecJobsChanged` / `BindExecJobs` (`exec_lifecycle.go`), child birth/exit, and `BackgroundTasks` updates trigger union-segment open/close transitions cleanly (and preserve persisted `ActivityStartedAt` across daemon restart when surviving exec/children keep the union open).
2. **Projection and dashboard HUD (`agents-plugin-tool/internal/wslive/`, `agents-plugin-tool/internal/wsdashboard/`):**
   - Carry additive `ActivityStartedAt` (`omitempty`) on `wslive.Agent` (`snapshot.go`, `state_projection.go`, authoritative overwrite on Pi/hosted events; native rows unchanged).
   - Update `AgentNode.ActiveSince()` (`pageview.go:429-436`) to compute the ticking base from `ActivityStartedAt - ActiveMs` for an eligible live running/holding row under (6318) with `ActivityStartedAt > 0` (falling back to `TurnStartedAt - ActiveMs` for native/legacy rows), so the existing `⏱` clock ticks during both own turns and active subagent/exec/background waits without any UI changes.
   - Update the existing agent-card duration cell in `assets/dashboard.tmpl:361` to consume shared cumulative-clock eligibility independently of own-turn `IsRunning()`, under (6321). Keep its existing indicator and turn-only metrics.
   - Protect `dashboard-companion-relay.js:455-471,511-527` by exposing/using an explicit turn-only timestamp (`TurnStartedAt` / `turnStartedMs`) on `HUDNode` (`pageview_hud.go`) so companion `subagent.done` attribution and `companion_brain_activity_test.go` remain strictly turn-only.
   - Project the optional union start through `overview_agents_route.go` and the Overview item contract; reuse the existing duration cell and update `frontend/src/overview-agents.ts` elapsed calculation under (6317). Sum settled `ActiveMs` and the eligible live union interval once; live held-done rows tick, fully settled/dead rows stay frozen, and native/legacy rows retain their existing fallback.
3. **Verification:**
   - Go unit/integration tests (`agents-plugin-tool`, via `ws/exec.locked`):
     - `wsagent/active_time_test.go`: full union matrix — (a) turn-only; (b) nested child hold continuing after own turn ends; (c) owned hosted exec continuing after own turn ends; (d) `BackgroundTasks > 0` continuing after own turn ends; (e) child/exec starting during own turn (verifying zero double-counting); (f) multiple overlapping waits ending one by one (closing only when last wait ends); (g) restart/reattach with surviving exec/persisted `ActivityStartedAt`; (h) `TurnStartedAt == 0` throughout idle waits; (i) sleeping `ws/cron` schedule does NOT open/accrue `ActiveMs`; (j) new → pre-change → new Record scenarios under (6319): supported downgrade from a settled/drained union preserves settled `ActiveMs` plus subsequent old own-turn accumulation and new-reader reopening; an old writer overlapping an open segment retains `activity_started_at` and reopens without panic, with no exact-total assertion; (k) ordinary turn settlement and idle-compaction advisory retirement preserve an existing segment while child/exec/background work remains active.
     - `wslive/active_time_test.go`: `ActivityStartedAt` propagation, authoritative Pi overwrite, snapshot JSON omitempty round-trip, pre-change snapshot rewrite/reprojection under (6319)'s downgrade limits, native row parity.
     - `wsdashboard/pageview_holding_test.go`: live held-done row with an authoritative active child/exec/background union segment advances `ActiveSince()`; grace/mail-only holding without a segment and terminal/dead rows with stale starts do not tick; preserve turn-only `Rate() == 0` and `TurnStartedAt == 0`; `companion_brain_activity_test.go` stays green.
     - Rendered agent-card tests: live held-done rows with open authoritative segments tick; terminal/dead rows and stale projected starts do not tick; no extra indicator.
     - Overview route tests: additive union-start propagation, cumulative settled-plus-live elapsed parity with HUD, held-done eligibility and terminal/dead suppression.
     - Static guards: `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass cleanly.
   - Frontend / asset tests (`agents-plugin-tool/frontend`, via `ws/exec.locked`):
     - Overview elapsed-helper tests: settled `ActiveMs` plus live union interval, own-turn-to-wait continuity, held-done ticking, frozen terminal rows, and native/legacy fallback without a new duration cell.
     - `dashboard-companion-relay.js` test confirming `subagent.done` turn attribution uses turn-only timestamp and does not regress when `activeSince > 0` while `turnStartedMs == 0`.
     - `npm run --prefix agents-plugin-tool/frontend verify` and `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.

### Result (ab93f58c98) - 2026-12-21

Hosted subagents now accumulate one persisted segment across their own turn, active child waits, live exec jobs they own and harness background work. Only the end of the last source or a terminal close adds to `ActiveMs`. Grace and pre-bind exec placeholders cannot start a segment. The runner preserves unresolved segments through restart, holder replay and a new turn taking over an active wait.

HUD, agent cards and Overview reuse their existing clocks. A live held row can tick with a cleared turn timestamp. The companion relay uses the explicit own-turn timestamp for report attribution. Lead and native accounting stay unchanged, and Overview retains the legacy turn/start fallback when union timing is unavailable.

**Compatibility** remains T0. The optional `activity_started_at` is preserved by the prior Record writer when it updates known fields. Exact totals across downgrade require a drained union. An older writer crossing an open segment guarantees field retention and non-panic only.

**Verification**

- Focused Go race runs passed 294 runner and live snapshot tests and 82 dashboard tests. Two-CPU race stress passed 180 executions over five runs. Go vet passed for all three packages.
- The Go and JavaScript wait guards, Windows static guards, frontend source contract, English-key use and package asset parity checks passed. No warnings were reported.
- Rebuilt 95 ignored bundles and ran `npm run --prefix agents-plugin-tool/frontend verify` with Playwright. All 7,242 enabled tests passed. The Node runner disables three Chromium cases, which passed in a separate direct run.
- Full review covered `e6153cb7e0..ab93f58c98`. Round 1 identified premature parent settlement during child replay and double counting during successful prompt delivery. Both regression tests failed against the pre-repair sources using a Go overlay and passed on the repair. The restart test now verifies the open segment before exec binding and the parking guard. Round 2 cleared correctness, fit, tests and performance with no remaining findings.

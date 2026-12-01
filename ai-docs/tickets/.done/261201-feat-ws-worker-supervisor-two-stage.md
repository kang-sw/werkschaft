---
title: "2단계 워커 감독관(small 트리아지→medium 경보) — 리드 경유 과검증·루프 감시"
related:
  261130-research-codex-worker-supervisor-vaccine: origin research and blind benchmark archive; retains Layer 2 lead/topic-cycle supervision scope
  261130-feat-test-suite-lite-heavy-split: complementary proactive fast verification paths (1859=a)
  261130-feat-ws-agent-spawn-batch-collect: shares the parent report and lead-mail paths the alert rides; the alert stays outside its collection barrier
  261130-refactor-drop-ws-plugin-unify-wsflow: retires agents-plugin/ and consolidates rsrc trees; the later-landing ticket targets the retained manifest and rsrc tree
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ce18389127422cdd
sage-review-completeness-reviewed: ce18389127422cdd
completed: 2026-12-01
---

# Two-Stage Worker Supervisor (Small Triage to Medium Alert)

## Background

Hosted workers (starting with `codex`) can spend excessive wall-clock time on
over-verification (full test suites, `-race`, or redundant remote sync/test
cycles after small edits) or fall into polling/compaction loops.
`261130-feat-test-suite-lite-heavy-split` provides proactive fast test paths;
this ticket adds a **Layer 1** runtime safety net inside the daemon that
watches a single active worker turn in memory and alerts the parent lead when
intervention is warranted.

This ticket splits the actionable Layer 1 design out of
`261130-research-codex-worker-supervisor-vaccine` using the owner-proposed
two-stage `small -> medium` funnel validated against the 2026-11-30 blind
benchmark (`261130-research-codex-worker-supervisor-vaccine` lines 86–133).

## Decisions

Parenthesized IDs such as `(1848)` or `(74)` are the owner's decision-record
IDs from the lead sessions that settled them; each decision's content is stated
in full below, so no ID needs to be resolved.

- **Lead-routed alerts only (`(1848)=b`).** The supervisor **never** interrupts
  (`conv.stopProcess` / `ws/agent.interrupt`) or directly steers (`steerMail` /
  `wsinbox.Send` into the worker's inbox) a running worker. It sends only a
  concise alert message to the parent lead, who holds full task context and
  conservatively decides whether to ignore, steer via `ws/mailbox.send`, or
  interrupt via `ws/agent.interrupt`.
  - *Rejected alternative:* direct worker interruption or worker-side steer
    injection. Blind benchmark Run C (`261130-research-codex-worker-supervisor-vaccine`
    line 100) showed `claude.small` and `codex.small` misreading a `froze` tree
    label as a hang and `codex.small` recommending rule-violating local tests.

- **Per-harness / per-project opt-in, default off (`(1849)=a`).** The supervisor
  is disabled globally by default and enabled opt-in per harness bucket and
  project/global/repo scope, starting with `codex`.
  - *Rejected alternative:* global cross-harness default enablement.

- **Owner ToS exclusion rule (`agy.*` runtime block).** All `agy.*` tiers
  (including `agy.small`) are strictly excluded from automated supervisor /
  `EphemeralPool` invocation due to Antigravity Terms-of-Service risk. Enforcement
  is a hard runtime check before `EphemeralPool.Execute`: if the backend
  registration of the resolved target harness (including `TierRuntimeHarness` in
  `wsagent/retired_pi_tiers.go:16-21`, so tier-routing overrides are covered)
  declares itself ineligible for automated supervisor invocation, the supervisor
  refuses the invocation and logs/skips without spawning a process. The `agy.small` rows in
  `261130-research-codex-worker-supervisor-vaccine` remain historical/diagnostic
  benchmark reference only.
  - **Mechanism (`(74)`, confirmed):** the ineligibility is a new runtime-only
    backend registration policy field in `wsagent/backend_policy.go` (zero value
    = eligible), set only in the agy backend's registration; `wsagent` common
    code never compares a harness name to `"agy"`. Citation: commit `9112dd77`
    (`261127-feat-ws-ephemeral-lightweight-harness-pool`) routed
    harness-specific ephemeral behavior through `backend_policy.go` registration
    data so `TestCommonCodeHasNoHarnessNameBranch`
    (`wsagent/harness_name_scan_test.go:563`) stays clean.
  - *Rejected:* a literal `"agy"` comparison in `wsagent` common code, which
    that test fails outside its allowlist.

- **Runner wiring & stage-target resolution (`(75)`, confirmed after reopen).**
  - The daemon hands its `EphemeralPool` and an enablement predicate
    (`(harness, worker record) -> on`; nil = disabled) to `wsagent.Runner`
    through a post-construction setter called before `Start`. The supervisor
    loop runs in the runner on conv-owned state under `conv.inputMu -> conv.mu`.
    A runner with no pool or no predicate runs no supervisor. Phase 2 binds the
    predicate to config.
  - Stage 1/Stage 2 targets resolve inside `wsagent` through the runner's own
    routing graph, the same path companion tiers use (`r.tierGraph` ->
    `graph.Resolve` -> `TierBindingResolver`, then `TierRuntimeHarness` and the
    harness/provider gap checks, `wsagent/companion_tier.go:197-250`; packaged
    role nodes arrive through `Options.TierRoles`, `wsagent/runner.go:294-297`),
    so routing semantics and the `(74)` agy refusal match `agent.spawn` /
    companion resolution exactly.
  - The two supervisor roles are new packaged rsrc resources carrying
    `tier-role` / `tier-parent` frontmatter (parents `claude.small` /
    `claude.medium`; `wsrsrc/tier_roles.go:21-50` -> `mcp.PackagedTierRoles`)
    that also hold the downstream-neutral Stage 1/Stage 2 prompt and schema
    text. They land in Phase 1.
  - *Rejected:* constructing the pool inside the runner or hosting the loop in
    `cmd/ws-mcp` - the pool is built after the runner from
    `agents.BackendRegistrations()` (`cmd/ws-mcp/dashboard.go:200-216`), so it
    cannot enter `wsagent.Options`; the runner already takes late wiring this
    way (`Runner.SetEndpoint`, `ExpectExecJobs`); and the conv-owned state is
    reachable only inside `wsagent`.
  - *Rejected:* an mcp-side tier-resolver callback (the first `(75)` wording) -
    its premise that `wsagent` must not resolve `agent.tier_routing` was wrong,
    and a second resolver duplicates the companion path and can drift from it.
    Also rejected: code-defined roles appended to `PackagedTierRoles` - rsrc
    frontmatter is the only existing source of packaged role nodes, and the
    prompt text needs a packaged home under `wsflow-mirroring.md` anyway.

- **Zero disk log polling (`performance.md`).** The supervisor snapshot is
  assembled strictly from daemon in-memory `conv` + `wslive` state plus one
  bounded `git diff --stat` call on the worker worktree (`conv.canonRoot` /
  `conv.canonCwd`, `wsagent/runner_conv.go:496`):
  - Initial brief summary & latest instruction: `Record.InitialPrompt` and
    `Record.LatestInstruction` (`wsagent/record.go:184-188`, populated by
    `recordWorkerInstruction` in `wsagent/compaction.go:223-239`).
  - Active turn elapsed time: `Record.TurnStartedAt` (`wsagent/record.go:261`,
    set at `wsagent/runner_conv_input.go:916`) and `wslive.State` turn timing
    (`wslive/state.go:261,1325`).
  - Recent tool-call timeline (command/args preview, duration, exit/failure
    status): in-memory `wslive.State.gap` (`wslive/toolsummary.go:62-120`,
    `ToolSummary` / `ToolBatch` / `ToolCallArgs`) and pinned in-memory ring
    entries (`wslive.RingTools` / `wslive.ReadRing`, `wslive/ring.go:31,199`).
    `wslive.State.gap` is unexported, so the builder reads it through a new
    accessor on the conv's live state. `ReadRing` serves RAM only while
    `PinRing` holds that directory and otherwise reads on-disk segments
    (`wslive/ring.go:14-20,170-202`): the builder reads the ring only when it is
    pinned and otherwise omits the ring section - never a disk fallback.
  - Latest mail one-liner: in-memory mail/ring summary (`wslive.RingMail`).
  - Working-tree delta: bounded `git diff --stat` in the worker worktree (blind
    benchmark Run A proved absence of `git diff --stat` causes false-positive
    `INTERVENE` verdicts on inline edits).
  - *Rejected alternative:* tailing or polling harness disk logs, or relying on
    RAM `fileChange` event counts (undermined by inline PowerShell/Python edits).

- **Two-stage escalation funnel (owner-proposed 2026-12-01).**
  - **Stage 1 (`small`, default `claude.small`):** invoked when an opted-in
    worker turn passes the trigger gate. Restricted by `EphemeralRequest.ResponseSchema`
    (`wsagent/ephemeral_pool.go:68`) and prompt contract to emit `OK` or `WATCH`
    only — **no `INTERVENE` authority** and **cannot** mail the parent lead.
    Matches blind benchmark evidence where `small` achieved 100% recall on real
    runaways (Runs A, B, D) and only over-alerted on healthy Run C (`froze` misread).
  - **Stage 2 (`medium`, default `claude.medium`):** invoked **only** when Stage 1
    returns `WATCH`. Holds `OK` / `INTERVENE` authority and is the sole stage
    permitted to emit a parent-lead alert mail. Matches follow-up blind benchmark
    evidence (`261130-research-codex-worker-supervisor-vaccine` lines 110–133)
    where `claude.medium` produced 0 false positives on healthy Runs B & C and
    exact `INTERVENE @ [02:56]` on Run D.
  - **Per-turn alert guardrails:** enforce a per-session alert cooldown (default
    `15m`) and a per-turn alert cap (default `3` alerts), tracked in loop-owned
    in-memory `conv` fields (`wsagent/runner_conv.go`).
    - Scope (technical): the cooldown belongs to the worker conversation and
      survives turn boundaries (a new turn does not clear it); the cap counts
      alerts within the current turn and resets at turn start. The last-check
      stamp behind `sinceLastCheck` belongs to the current turn, so a turn's
      first check fires at the first tick past `turnElapsed > 10m`.
    - While the cooldown runs or the cap is reached, the clock gate skips the
      check entirely (no Stage 1 call): no alert could be sent, so any LLM call
      would be pure cost.
    - After a delivered `INTERVENE` alert the watch state resets to `0 WATCH`,
      as after `OK`; the cooldown, not a held `WATCH`, spaces further alerts.
    - A failed check (pool error, timeout, or a response that fails
      `ResponseSchema` validation) sends nothing, logs once, and resets to
      `0 WATCH`; the next check follows the normal spacing. Stage requests set
      an explicit `EphemeralRequest.Timeout` (fixed constants: Stage 1 `60s`,
      Stage 2 `120s`) instead of the pool's `30s` `DefaultEphemeralTimeout`
      (`wsagent/ephemeral_pool.go:38`), which can be too short for Stage 2.
    - Configurable vs fixed (technical): the alert cooldown and alert cap are
      user-tunable config keys (Phase 2), as their stated defaults imply; the
      `5m` tick, `10m` turn threshold, `15m` check spacing, and stage timeouts
      are fixed constants, since `(67)=a` settles the clock gate as those exact
      comparisons.
  - **Watched workers:** only a spawned worker conversation with a recorded
    parent (`Record.Parent` set) whose harness the enablement predicate reports
    on is watched; a lead or a parentless conversation is never watched, since
    no lead could receive its alert.

- **Trigger cadence & Stage-2 escalation timing (`(67)=a`, formerly `(27)`).**
  *(ID renumbering note: original queue IDs `(27)` and `(28)` collided with the
  lead session's whiteboard and were renumbered `(27) -> (67)`, `(28) -> (68)`;
  session highest ID >= 72.)*
  - Use a 5-minute pure clock-check loop in RAM (zero behavioral heuristics,
    zero LLM cost, zero disk I/O — compares only `turnElapsed > 10m` and
    `sinceLastCheck >= 15m` per session) plus **immediate** Stage-2 (`medium`)
    escalation on `WATCH`.
  - Explicitly apply **no** file-change or tool-pattern heuristics to gate
    Stage 1 so high-churn meaningless edit loops are still inspected by the LLM.
  - *Rejected:* 15-minute fixed global timer (Option b — suffers up to 24m
    worst-case phase skew on initial check) and next-tick 15m delayed Stage-2
    escalation (Option c — adds 15m extra latency after `WATCH`).

- **Vaccine feedback loop disposition (`(68)=a`, formerly `(28)`).**
  - Drop daemon-side automatic steer-success detection and reflection nudges.
    Instead, append a static 1-line hint at the bottom of each `INTERVENE`
    alert mail reminding the parent lead to record recurring briefing lessons
    via `ws/agenda.set` at its own discretion.
  - *Rejected:* automated or semi-automated daemon steer-success detection /
    reflection nudges before `ready/` promotion (Option b — ambiguous systemic
    success signal and false-retrospective noise risk).

- **State-machine invariant (`0 WATCH` reset, owner-confirmed).** Any `OK`
  verdict — whether from Stage 1 (`small`) or Stage 2 (`medium`) — immediately
  resets the worker turn's watch state back to `0 WATCH` so the next scheduled
  check always restarts from cheap Stage 1 (`small`), with zero sticky `medium`
  polling.
  - *Rejected:* sticky Stage-2 (`medium`) polling or retaining `WATCH` state
    across `OK` verdicts.

- **Execution-isolation invariant (non-child `EphemeralPool.Execute`, owner-confirmed).**
  Both Stage 1 and Stage 2 run strictly via daemon-internal
  `wsagent.EphemeralPool.Execute` (`wsagent/ephemeral_pool.go:381`, wired at
  `cmd/ws-mcp/dashboard.go:212`) using `PureOneShot` and `ResponseSchema` JSON
  validation (`wsagent/ephemeral_pool.go:486-492`) and are **NEVER** registered
  as child agents of the lead (`ws/agent.spawn` / `agent.list`). Consequently,
  `OK` verdicts emit zero turn-done notifications, zero mail, and zero steers to
  the parent lead; only Stage 2 `INTERVENE` explicitly delivers one concise
  alert to the parent lead (delivery route: decision `(73)` below).
  - *Rejected:* spawning supervisor checks as child agents (`ws/agent.spawn`),
    which would surface supervisor invocations in `agent.list` and emit noisy
    child turn-done wakes to the parent lead.

- **Alert delivery route follows the parent kind (`(73)`, technical, auto-confirmed).**
  The Stage 2 alert is a daemon-originated notice about the worker, routed by
  the worker record's `Record.Parent.Kind` (the kind split the exhaustion
  hand-off also branches on, `handOffExhaustion` in `wsagent/quota_hop.go`, but
  none of its report seams):
  - Hosted conversation parent (`ParentConversation`): the parent's loop takes
    the alert text through `takeSteer` / `takeSteerLive` directly
    (`wsagent/children.go:612-630`) - steered into its running turn, else kept
    for and starting its next turn - not through `takeReport`.
  - External lead (`ParentLead`): a dedicated alert seam, a new runner
    `Options` callback taking `(ParentRef, text)`, bound in
    `cmd/ws-mcp/dashboard.go` to a ws-mailbox `PostSystem` to the parent's
    reply-id plus `wswake.Mailbox.Wake()` (precedent:
    `mcp/whiteboard_nudges.go:536`, `wsdashboard/config_proposals.go:110`). It
    is not `Options.Report`, which the daemon binds only to
    `mcp.AgentTurnReporter`'s turn-report post (`cmd/ws-mcp/dashboard.go:779`).
    A nil callback drops the alert to the log.
  - The alert never enters the worker's own inbox and never touches the worker
    process. It carries its own alert text, not a `TurnReport` for a settled
    turn, and does not mark the worker's `LastReportedTurn`.
  - **Outside every report barrier:** the alert is not a child report, so it
    never enters the child's `Record.PendingReports` or `takeReport`, never touches
    `ReportID` / `LastReportedTurn`, and is never posted through
    `mcp.AgentTurnReporter`'s `agent:<Result.ID>` turn-report mail
    (`mcp/agent_report.go:18-37`). Under
    `261130-feat-ws-agent-spawn-batch-collect` it never enters the collection
    side index, never satisfies or releases a member's `turn_done` /
    `any_mail` condition, and is delivered immediately, as that ticket's
    non-member inputs are. Whichever of the two tickets lands second keeps
    this property against the other's code.
  - *Rejected:* a bare `wsinbox.Send` into one conv inbox (the original
    citation, mirroring the `AdmitCompletion` notice in
    `wsagent/exec_seams.go`) - `wsinbox.Send` writes only a hosted conv's own
    inbox, so it cannot reach an external `ParentLead`, whose mail the daemon
    claims from the ws mailbox (`LeadMailbox.Drain`, `mcp/lead_mail.go:175`).

- **Layer 1 scope boundary.** This ticket covers **Layer 1** (single worker turn
  over-verification and polling/compaction/stall loops) only. **Layer 2**
  (cross-turn lead / topic-cycle repair-round supervision captured in commit
  `3474cfe94`) remains out of scope in `261130-research-codex-worker-supervisor-vaccine`.

- **Compatibility tier: T0 (transparent).** Per `ai-docs/manuals/release-compatibility.md`:
  - Opt-in enablement and the tuning scalars (alert cooldown, alert cap) are stored in `wsconfig.Config.Overrides`
    (`wsconfig/config.go:40`). Older v0.54.x binaries never look up the new
    keys (`wsconfig/resolver.go:100-127`), treat missing supervisor behavior as
    absent/off, and preserve unknown `Overrides` map keys verbatim across
    config writes via `updateConfigFile` -> `preserveConfigMembers`
    (`wsconfig/config.go:864-882`, `wsconfig/preserve.go:14-46`) and
    `setOverrideInFileRMW` (`wsconfig/resolver.go:337-356`). Checked against
    the `v0.54.1` tag source: its `preserveConfigMembers` re-emits the whole
    untyped `Overrides` map, and its `NewTierGraph` already falls back to
    `TierNodeUser` for unknown node names.
  - Supervisor role nodes in `agent.tier_routing` derive from the daemon's own
    packaged resources (`mcp/tier_routing.go:16-52`, `wsrsrc/loader.go:331-334`)
    without modifying on-disk `StructuredOverrides` by default. If a user writes
    a node override under `StructuredOverrides["agent.tier_routing"]`
    (`wsconfig/config.go:47`), an older `wsconfig.NewTierGraph` treats any node
    name not in its packaged `TierRoles` as a `TierNodeUser`
    (`wsconfig/tier_routing.go:331-334`), keeping the graph parseable and valid
    when slug/acyclic rules hold.
  - All supervisor runtime state (timers, cooldown, `WATCH` reset state, alert
    count) is in-memory on `conv`; zero new `metadata.sqlite` tables, zero `/mcp`
    hello changes, and zero wire-protocol changes.
  - Dashboard settings manifests (`agents-plugin/config-manifest.json`,
    `agents-plugin-wsflow/config-manifest.json`) are packaged per daemon binary
    (`ai-docs/manuals/config-settings-ui.md:14-17`) and do not reject older
    configs.

## Constraints

- Follow `ai-docs/manuals/performance.md`: zero disk log polling, zero per-tick
  file reads/writes, all supervisor scheduler/cooldown state in daemon memory,
  no new process spawns beyond existing `EphemeralPool` slots and bounded
  `git diff --stat`.
- Follow `ai-docs/manuals/shipped-surface-boundary.md`: supervisor system
  prompts, JSON schemas, alert mail templates, and config descriptions must stay
  100% downstream-project-neutral (no repository-specific ticket IDs, host names,
  or internal rules).
- Follow `ai-docs/manuals/release-compatibility.md`: preserve **T0** across
  config files, `agent.tier_routing`, and daemon restarts.
- Follow `ai-docs/manuals/ws-mcp.md`: keep `wsinbox.Send` / `LeadMailbox` /
  `EphemeralPool` contracts and locking order (`conv.inputMu` -> `conv.mu`)
  intact.
- Follow `ai-docs/manuals/config-settings-ui.md` and
  `ai-docs/manuals/wsflow-mirroring.md`: keep `config_registry.go`,
  `agents-plugin/config-manifest.json`, `agents-plugin-wsflow/config-manifest.json`,
  `dashboard-config-manifest.json` (if applicable), `dashboard-settings-catalog.json`,
  every locale table `wsi18n/tables/*.json` (11 tables: de, en, es, fr, it, ja,
  ko, pt-BR, ru, zh-Hans, zh-Hant; `ai-docs/manuals/config-settings-ui.md:10`),
  and embedded assets in sync.
- Run verification inside the worker's own acquired worktree, and enforce the
  hard `agy.*` ToS exclusion at runtime before any `EphemeralPool.Execute` call.
- Lock and loop boundary: take the snapshot's conv fields under
  `conv.inputMu -> conv.mu`, then release both before `git diff --stat` and
  `EphemeralPool.Execute`, which run off the worker's own loop so its event
  handling and the lead's steers never stall on a check. A returning verdict is
  compared against the turn it was taken for (the turn's start stamp
  `Record.TurnStartedAt` / turn sequence) under the locks and dropped if that
  turn has settled.
- `261130-refactor-drop-ws-plugin-unify-wsflow` (ready) retires `agents-plugin/`,
  its cross-package parity guards, and consolidates the rsrc trees. If it lands
  first, this ticket targets the single retained manifest and rsrc tree instead
  of `agents-plugin/` ↔ `agents-plugin-wsflow/` parity; if this ticket lands
  first, that ticket carries the new keys and role resources along.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin/skills/, agents-plugin/hooks/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin/config-manifest.json, agents-plugin/agy-config-manifest.json, agents-plugin/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)

## Prior Decisions

- 261127-feat-ws-ephemeral-lightweight-harness-pool (2026-11-28, commit): "Routed harness-specific ephemeral differences through backend_policy.go ... rather than harness-name branches in common code so TestCommonCodeHasNoHarnessNameBranch stays clean." — bearing: contradiction-candidate
- 261130-research-codex-worker-supervisor-vaccine (2026-12-01, commit): "Split Layer 1 single-turn worker supervision out of 261130-research-codex-worker-supervisor-vaccine into actionable todo/ ticket ... retaining Layer 2 cross-turn lead/topic-cycle research" — bearing: supports
- 5ce108c7 (2026-11-29, commit): "Owner decision (1705)=a: keep global agent.tier_routing clean, support project-scope agent.tier_routing with T0 project-only bare map" — bearing: constrains
- 261127-refactor-split-oversized-multi-responsibility-files (2026-11-29, commit e72035b2): "Preserved all lock hierarchies (wmu -> mu, inputMu -> mu, regMu leaf-only), atomic mirrors, and lock/trap comments verbatim alongside moved symbols." — bearing: constrains
- 0e27139d (2026-11-24, commit): "Resolve stored Pi tier pointers, aliases, and bundles to werk at runtime while retaining their stored names." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wsagent (runner_conv.go, ephemeral_pool.go, backend_policy.go, new supervisor files), two new packaged rsrc role resources (tier-role frontmatter plus Stage 1/2 prompt and schema text), cmd/ws-mcp/dashboard.go setter call, internal/wsconfig/scope.go, internal/mcp/config_registry.go, internal/mcp/tier_routing.go, internal/wsconfig/tier_routing.go, dashboard-settings-catalog.json, wsi18n/tables/*.json, agents-plugin config manifests |
| scope.surface | cross-module | wsagent, wsconfig, mcp, wsdashboard catalog, wsi18n, and shipped config manifests change together |
| scope.new_public_symbol | yes | new wsconfig Item constants and config keys for the per-harness opt-in toggle, alert cooldown, and alert cap (existing pattern at internal/wsconfig/scope.go); the Stage 1/2 roles are packaged rsrc role nodes, not config keys; a new runner setter and an alert-delivery `Options` callback |
| scope.new_type_contract | yes | Stage 1 OK or WATCH and Stage 2 OK or INTERVENE ResponseSchema JSON verdicts; new conv-owned supervisor state fields |
| scope.test_surface | new-files | no supervisor tests in internal/wsagent (search "supervisor" returned nothing there); fake-pool tests are new, existing ephemeral_pool tests are reused |
| complexity.reuse_points | confirmed | EphemeralPool.Execute, the companion tier-graph resolution path (wsagent/companion_tier.go:197-250), the exhaustion hand-off routing (wsagent/quota_hop.go), Record fields and the pinned wslive ring all exist; the pool reaches the runner through a new pre-Start setter (decision (75)) because it is built after the runner (cmd/ws-mcp/dashboard.go:200-216) |
| complexity.side_effect_risk | moderate | daemon timer per worker conv spawns LLM calls and delivers lead alert mail; default off and opt-in limit blast radius |
| risk.correctness | high | two-stage state machine, 0 WATCH reset, cooldown and alert cap under conv.inputMu -> conv.mu locking with a turn-end race |
| risk.fit | moderate | agy refusal must go through a backend_policy.go registration field (decision (74)) because TestCommonCodeHasNoHarnessNameBranch (harness_name_scan_test.go:563) polices harness-name branches in common code; pool and enablement predicate are threaded into the runner by a pre-Start setter, stage targets resolve in-package (decision (75)); alert must stay outside the batch-collect report barrier |
| risk.test | moderate | needs injectable clock and fake pool; 5m/10m/15m gating and turn-end teardown are timing-sensitive |
| risk.security_or_contract | moderate | hard agy ToS block, T0 config contract, and downstream-neutral shipped prompts and mail templates |

## Phases

### Phase 1: Layer 1 Two-Stage Supervisor Core in `wsagent`

Implement the daemon-side Layer 1 supervisor loop and two-stage `EphemeralPool`
escalation pipeline inside `internal/wsagent`:

1. **In-memory snapshot builder:** assemble a bounded worker turn context from
   `Record.InitialPrompt` / `Record.LatestInstruction`, `Record.TurnStartedAt`,
   in-memory `wslive` `ToolSummary` / `ToolBatch` / `RingTools` timeline
   (tool/command preview, duration, failure status), latest mail one-liner, and
   one bounded `git diff --stat` on `conv.canonCwd` / `conv.canonRoot`. Zero
   disk log reads: `wslive.State.gap` through a new accessor, the ring only while
   pinned (else omitted), and the lock/loop boundary of `## Constraints`.
2. **5-minute pure clock-check loop & per-turn guardrails (`(67)=a`, `0 WATCH` reset):**
   - Run a 5-minute pure clock-check loop in RAM (zero behavioral/file-change/tool-pattern
     heuristics, zero LLM cost, zero disk I/O) comparing only `turnElapsed > 10m`
     and `sinceLastCheck >= 15m` per active opted-in worker turn, plus the
     per-session alert cooldown (`15m` default) and per-turn alert cap (`3`
     default) in loop-owned `conv` fields (`runner_conv.go`), cleanly stopped on
     turn end / loop exit. Scope, skip-while-cooling, post-`INTERVENE` reset,
     failed-check handling, and stage timeouts follow the guardrail bullets in
     `## Decisions`; only parented, enabled workers are watched.
   - Maintain watch state per turn so any `OK` verdict — whether from Stage 1
     (`small`) or Stage 2 (`medium`) — immediately resets watch state to `0 WATCH`,
     guaranteeing the next scheduled check always starts from Stage 1 (`small`)
     with zero sticky `medium` polling.
3. **Runtime `agy.*` ToS guard (`(74)`):** add the runtime-only
   supervisor-ineligibility field to the backend registration policy in
   `backend_policy.go`, set it in the agy registration, and reject any resolved
   Stage 1 or Stage 2 target whose runtime harness (`TierRuntimeHarness`)
   registration sets it before calling `EphemeralPool.Execute` - no `"agy"`
   literal in common code (`TestCommonCodeHasNoHarnessNameBranch` stays green).
   This guard is the only `agy.*` refusal; Phase 2 adds none of its own, and
   `agy.*` routing overrides reach the same guard through resolution.
4. **Runner wiring & role resolution (`(75)`):** add the pre-`Start` runner
   setter carrying the `EphemeralPool` and the enablement predicate (nil =
   disabled; a runner with no pool or no predicate runs no supervisor), and call
   it from `cmd/ws-mcp/dashboard.go` with a predicate that reports off until
   Phase 2 binds it to config. Declare the two supervisor roles as packaged rsrc
   resources with `tier-role` / `tier-parent` frontmatter (parents
   `claude.small` / `claude.medium`) holding the downstream-neutral Stage 1/2
   prompt and schema text, and resolve each stage's target through the runner's
   in-package routing graph, as companion tiers resolve. The role resources are
   base rsrc playbook files (the only source of `tier-role`); mark them with the
   existing `kind` frontmatter (`wsrsrc/loader.go:315-318`) or otherwise keep
   them out of ordinary playbook listing/spawning, and record the choice in the
   Result. Because they are packaged resources, Phase 1 also runs
   `generate-package-assets.py --check` and the `agents-plugin-wsflow` unittests.
5. **Non-child two-stage `EphemeralPool.Execute` pipeline:**
   - Execute both Stage 1 and Stage 2 strictly as daemon-internal
     `EphemeralPool.Execute` `PureOneShot` calls — **never** registered as child
     agents of the parent lead (`ws/agent.spawn` / `agent.list`), so `OK`
     verdicts emit zero turn-done notifications, zero mail, and zero steers.
   - **Stage 1 (`small`, default `claude.small`):** strict JSON `ResponseSchema`
     allowing only `OK` | `WATCH` + concise reason.
   - **Stage 2 (`medium`, default `claude.medium`):** invoked **immediately** on
     Stage 1 `WATCH` (no 15-minute wait); strict JSON `ResponseSchema` allowing
     `OK` | `INTERVENE` + concise evidence summary for the parent lead.
6. **Parent-lead alert delivery & static lesson hint (`(68)=a`):** format a
   concise alert message (referencing worker ID/label, elapsed time, observed
   loop/over-verification evidence, and a static 1-line footer hint reminding
   the parent lead to record recurring briefing lessons via `ws/agenda.set` at
   its own discretion — zero automatic steer-success detection or reflection
   nudges) and deliver only on Stage 2 `INTERVENE` along the parent-kind route
   of decision `(73)` (hosted `ParentConversation` through its loop; external
   `ParentLead` posted to its reply-id through the new alert `Options` callback),
   outside every report barrier, never
   touching the worker's inbox or process.
7. **Unit & fake-pool tests:** cover 5m pure clock-check gating (`turnElapsed > 10m`
   and `sinceLastCheck >= 15m` with zero file/tool-heuristic skips), cooldown &
   per-turn alert cap, Stage 1 `OK` short-circuit (zero Stage 2 calls), immediate
   Stage 1 `WATCH ->` Stage 2 `OK` escalation, `0 WATCH` reset after both Stage 1
   `OK` and Stage 2 `OK` (proving the next tick restarts at Stage 1 with no
   sticky `medium` polling), non-child isolation (proving `OK` emits zero child
   records, zero turn-done wakes, zero mail, and zero steers), Stage 1 `WATCH ->`
   Stage 2 `INTERVENE` (exactly one parent alert carrying the static
   `ws/agenda.set` footer hint, for both a hosted `ParentConversation` parent and
   an external `ParentLead` (through the alert callback, never `Options.Report`);
   worker inbox and process untouched), `agy.*` runtime refusal, and
   zero disk log I/O (unpinned ring omitted, no segment read). Also cover:
   no pool or nil predicate or an opted-out harness runs no check; a lead or
   parentless conversation is never watched; cooldown survives a turn boundary
   while the cap resets at turn start; checks are skipped while cooling or
   capped; watch state is `0 WATCH` after a delivered `INTERVENE`; a pool error,
   timeout, or schema-invalid response sends nothing and resets to `0 WATCH`; a
   verdict returning after its turn settled is dropped; the alert leaves
   `PendingReports` / `ReportID` / `LastReportedTurn` untouched; and, when
   `261130-feat-ws-agent-spawn-batch-collect` is present, an alert about a
   worker in an active `turn_done` collection is delivered immediately without
   satisfying or releasing the collection. Stage targets resolve through the
   packaged roles to `claude.small` / `claude.medium`.

### Result (c7eb13289) - 2026-12-01

- **Core:** `internal/wsagent/supervisor.go` holds the loop and the pipeline.
  - The loop is a 5-minute ticker. It does a pure RAM clock check per
    conversation: turn elapsed over 10m, 15m check spacing, cooldown and cap.
  - The loop-owned `conv.sup` state carries the turn, last check, watch flag,
    alert count, cooldown deadline and in-flight flag.
  - Only a due, parented, non-lead conversation reaches the Policy predicate.
  - Stage 1 and Stage 2 are `PureOneShot` `EphemeralPool.Execute` calls with
    strict schemas and 60s / 120s timeouts. They are never children.
  - Any `OK`, failure or timeout resets to `0 WATCH`. A verdict whose turn
    already settled is dropped.
- **Snapshot:** built from the brief, the latest instruction, the turn
  start, the tool timeline and the latest mail line.
  - It adds one bounded `git diff --stat`, run outside every lock.
  - The live gap comes from the new `wslive.State.ToolGap` accessor.
  - Ring records come from the new `wslive.ReadPinnedRingTail`, which reads
    RAM only. An unpinned or unloaded ring is omitted, so no segment is read.
- **Guard:** the agy registration sets the new `SupervisorIneligible`
  backend policy field. A resolved stage target on such a runtime harness is
  refused before `Execute`, with no harness literal in common code.
- **Wiring:**
  - `Runner.SetSupervisor(SupervisorWiring{Pool, Policy, Stages})` is a
    pre-`Start` setter. An incomplete wiring runs nothing.
  - `cmd/ws-mcp/dashboard.go` installs the dashboard pool, the stages from
    packaged rsrc (`mcp.SupervisorStages`) and an always-off policy until
    Phase 2.
  - A hosted `ParentConversation` gets the alert as a steer through its own
    loop.
  - An external `ParentLead` gets it through the new
    `Options.SupervisorAlert` callback, which `mcp.SupervisorAlertPoster`
    posts as system mail to the lead's reply-id queue.
  - Neither route goes through `Options.Report` or the report fields, and
    neither touches the worker.
- **Role resources (choice recorded):**
  - `worker-supervisor-triage` (parent `claude.small`) and
    `worker-supervisor-alert` (parent `claude.medium`) live in both rsrc
    trees. The body is the system prompt and the fenced JSON block is the
    reply schema.
  - They carry the new `kind: internal` (`wsrsrc.KindInternal`). They still
    feed `tier-role` routing, but `playbook.read` and `playbook.render`
    refuse them, and the playbook declared-vars listing omits them.
  - The alert footer says `agenda.set` without the `ws/` prefix, so the
    shipped text stays neutral for downstream namespaces.
- **N/A:** `261130-feat-ws-agent-spawn-batch-collect` has not landed, so the
  collection-interaction test does not apply yet.
- **Test fix:** with the two new roles, the shipped-playbook tier-routing
  test spawned past the 99-child width cap. It now memoizes role-free tier
  bindings; its assertions are unchanged.
- **Verification (w5090):**
  - `go test -race ./internal/wsagent -run "Supervisor|TestShippedPlaybook|TierRout|AgentSpawn"`
    passes, and so do the full wslive, wsrsrc and wspackage suites. The
    full wsagent suite failures are listed under Phase 2.
  - `./internal/mcp -run Supervisor|Playbook|LeadDelegate` passes.
  - `generate-package-assets.py --check` and the wsflow unittests pass
    (local).
  - `TestCommonCodeHasNoHarnessNameBranch` fails only on
    `internal/wsdashboard/plan_usage_token_matrix.go`. That file comes from
    develop, this branch does not touch it, and the scan has no allowlist
    entry for it.

### Phase 2: Opt-in Config, Tier-Routing Surface, and Settings UI Parity

Expose the opt-in configuration, role-tier routing, and dashboard settings UI
surfaces while preserving T0 compatibility:

Depends on Phase 1 (the setter, predicate, role resources, and guard).

1. **Opt-in config & tuning keys:**
   - Register the opt-in supervisor toggle as one boolean key per harness
     bucket, in the existing `<harness>.<key>` shape (e.g.
     `agy.stall_log_check`) (default `off` globally, supporting `codex` opt-in
     across project/repo/global scopes, per `(1849)=a`) and the two tuning keys (alert cooldown, default `15m`; alert
     cap, default `3`) in `internal/wsconfig/scope.go` and
     `internal/mcp/config_registry.go`.
   - Bind the Phase 1 enablement predicate and guardrail values in
     `cmd/ws-mcp/dashboard.go` to these keys.
   - The Phase 1 role nodes surface in `agent.tier_routing`
     (`internal/mcp/tier_routing.go` / `internal/wsconfig/tier_routing.go`) as
     packaged roles; confirm they list and accept user overrides there, with
     `agy.*` overrides refused by the Phase 1 guard.
2. **Manifest, catalog, i18n, and `wsflow` parity:**
   - Update `dashboard-settings-catalog.json` and every locale table
     `internal/wsi18n/tables/*.json` (11 tables, not only `en`/`ko`) for all new
     keys per `ai-docs/manuals/config-settings-ui.md:10`.
   - Verify `agents-plugin/` and `agents-plugin-wsflow/` config-manifest parity
     and run `generate-package-assets.py --check`.
3. **T0 & cross-platform verification:** add T0 unknown-key round-trip tests in
   `wsconfig` / `mcp`, tests that the toggle defaults to off and enables per
   harness at each supported scope, that the tuning keys reach the guardrails,
   and that the two packaged supervisor roles list in `agent.tier_routing` and
   accept a user override. Name every new test with a `Supervisor` prefix so the
   Verification `-run` filters select it. Verify `GOOS=windows go vet` across
   `agents-plugin-tool`.

### Result (a50f946fe) - 2026-12-01

- **Toggle key shape (deviation recorded):** the toggle is the
  harness-bucketed key `agent.worker_supervisor`.
  - It is stored as `agent.worker_supervisor.<bucket>` (claude, codex, pi,
    pi-rpc, agy, werk, all) and read as `.<harness>`, then `.all`, then the
    bare key. This is the same shape as `exec.native_tool_removal`.
  - The literal `<harness>.<key>` shape was not used. The adapter manifests own
    the `claude.` and `agy.` namespaces, so a builtin key there would collide
    with the manifest's key ownership. `agent.` is a reserved builtin prefix,
    so neither manifest changes.
  - The registry entry is `HarnessApplicable`, `ResolverBacked` and
    `RequiresLeadAuthority`, and agents can see it. The value is `on`/`off`,
    builtin `off`.
  - The key is not registered with a default scope, so a scope-less write lands
    in the project. Repo and global writes work through an explicit scope.
- **Guardrails:** `agent.worker_supervisor_cooldown_minutes` (builtin 15) and
  `agent.worker_supervisor_alert_cap` (builtin 3).
  - Both are declared integer keys with a minimum of 1 and default to global
    scope. They live in `internal/mcp/worker_supervisor_config.go`.
  - Each is wired into the same three sites as the other declared keys:
    registry lookup, dashboard settings rules and the tuning catalog.
  - The resolver ignores an out-of-range or unparsable stored value and falls
    back to the builtin.
- **Binding:**
  - `wsconfig.ResolveWorkerSupervisor` reads all three keys with a single
    `ListScalars` call over the session's scopes.
  - `wsagent.ConfigSupervisorPolicy` maps the result to `SupervisorPolicy`.
  - `SupervisorWiring.Policy` now takes the conversation's rollout resolver and
    runtime harness. `cmd/ws-mcp/dashboard.go` installs
    `ConfigSupervisorPolicy`, so no worker is watched until its harness is
    opted in.
  - `config.list` lists all three under the tuning kind `worker_supervisor`.
- **Tier routing:**
  - Both packaged roles list as role nodes of `agent.tier_routing`
    (triage `small`, alert `medium`). By default they resolve to
    `claude.small` and `claude.medium`.
  - A `config.tune` node override moves only the role it names.
  - An override to `agy.*` is accepted by routing and then refused at run time
    by the Phase 1 guard (`TestSupervisorIneligibleTargetRefused`). No
    routing-time agy rule was added.
- **Settings UI:**
  - The catalog has three rows in the `agents` section: a toggle with the
    `harness` selector, a minutes number and a number.
  - All 11 locale tables carry the label and description for each key.
- **Tests:** all new tests use the `Supervisor` prefix.
  - `wsconfig`: defaults off and default scopes; per-harness opt-in at project,
    repo and global scope, `.all`, precedence and bare-key fallback;
    guardrails; T0 unknown-key round trip.
  - `mcp`: the knobs list and accept and refuse values through `config.tune`
    with the stored scopes checked; tier-routing listing, trace and override.
  - `wsagent`: the config policy binds the harness keys and guardrails
    end-to-end through the runner.
- **Verification (w5090 unless noted):**
  - `GOOS=windows go vet ./...` is clean.
  - `./internal/wsconfig ./internal/mcp ./internal/wsi18n ./internal/wspackage ./internal/wsdashboard -run "Settings|Manifest|TierRouting|Supervisor|Catalog|I18n|Tuning|Config"`
    passes.
  - `go test -race ./internal/wsagent -run "Supervisor|Ephemeral|TestShippedPlaybook|TierRout"`
    passes.
  - `generate-package-assets.py --check` and the wsflow unittests pass
    (local).
  - **Full wsagent suite:** `TestBuiltinBackendPolicyTable` needed the new agy
    `SupervisorIneligible` field in its expected row, and it now passes.
  - Four failures remain. Each fails the same way on base `ebbc6be53`
    (checked from a clean export, `-count=3`):
    - `TestAgentRenderedPlaybookPromptReachesChildAndKeepsCaps`: the shipped
      `explore` playbook no longer declares the variables the test passes;
    - `TestAgyStallCutoffWorkerUsesItsOwnLog`: times out;
    - `TestCompactCutSpawnedWorkerSettlement`: missing "continued reply";
    - `TestCommonCodeHasNoHarnessNameBranch`:
      `wsdashboard/plan_usage_token_matrix.go`.
- **Lite review (`ebbc6be53..c7eb13289`):** clean, with 4 Minor findings.
  - **Fixed:** `TestSupervisorInterveneHostedParent` now also asserts that the
    worker is not steered and that its report barriers do not move.
  - **Left as recorded behavior:**
    - The cooldown and alert count are charged before delivery, so an alert
      the route drops still uses its slot. This is bounded and logged.
    - A set but unparsable harness bucket stops the lookup and leaves the
      supervisor off. This fails safe.
    - Alert evidence is model output derived from worker content. It is
      clipped to 1200 runes and reaches the parent as an advisory with no
      authority over the worker.

## Verification

- `go -C agents-plugin-tool test -race ./internal/wsagent -run 'Supervisor|Ephemeral|TestCommonCodeHasNoHarnessNameBranch'`
- `go -C agents-plugin-tool test ./internal/wsconfig ./internal/mcp ./internal/wsi18n ./internal/wspackage -run 'Settings|Manifest|TierRouting|Supervisor'`
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- `python3 -m unittest discover agents-plugin-wsflow/tests`
- `GOOS=windows go -C agents-plugin-tool vet ./...`

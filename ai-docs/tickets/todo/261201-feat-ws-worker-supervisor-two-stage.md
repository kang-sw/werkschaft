---
title: "2단계 워커 감독관(small 트리아지→medium 경보) — 리드 경유 과검증·루프 감시"
related:
  261130-research-codex-worker-supervisor-vaccine: origin research and blind benchmark archive; retains Layer 2 lead/topic-cycle supervision scope
  261130-feat-test-suite-lite-heavy-split: complementary proactive fast verification paths (1859=a)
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
benchmark (`261130-research-codex-worker-supervisor-vaccine` lines 79–124).

## Decisions

- **Lead-routed alerts only (`(1848)=b`).** The supervisor **never** interrupts
  (`conv.stopProcess` / `ws/agent.interrupt`) or directly steers (`steerMail` /
  `wsinbox.Send` into the worker's inbox) a running worker. It sends only a
  concise alert message to the parent lead, who holds full task context and
  conservatively decides whether to ignore, steer via `ws/mailbox.send`, or
  interrupt via `ws/agent.interrupt`.
  - *Rejected alternative:* direct worker interruption or worker-side steer
    injection. Blind benchmark Run C (`261130-research-codex-worker-supervisor-vaccine`
    line 91) showed `claude.small` and `codex.small` misreading a `froze` tree
    label as a hang and `codex.small` recommending rule-violating local tests.

- **Per-harness / per-project opt-in, default off (`(1849)=a`).** The supervisor
  is disabled globally by default and enabled opt-in per harness bucket and
  project/global/repo scope, starting with `codex`.
  - *Rejected alternative:* global cross-harness default enablement.

- **Owner ToS exclusion rule (`agy.*` runtime block).** All `agy.*` tiers
  (including `agy.small`) are strictly excluded from automated supervisor /
  `EphemeralPool` invocation due to Antigravity Terms-of-Service risk. Enforcement
  is a hard runtime check before `EphemeralPool.Execute`: if the resolved target
  harness (including `TierRuntimeHarness` in `wsagent/retired_pi_tiers.go:16-21`)
  is `"agy"`, the supervisor refuses the invocation and logs/skips without
  spawning a process. The `agy.small` rows in
  `261130-research-codex-worker-supervisor-vaccine` remain historical/diagnostic
  benchmark reference only.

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
    evidence (`261130-research-codex-worker-supervisor-vaccine` lines 108–132)
    where `claude.medium` produced 0 false positives on healthy Runs B & C and
    exact `INTERVENE @ [02:56]` on Run D.
  - **Per-turn alert guardrails:** enforce a per-session alert cooldown (default
    `15m`) and a per-turn alert cap (default `3` alerts), tracked in loop-owned
    in-memory `conv` fields (`wsagent/runner_conv.go`).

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
  alert to the parent lead through `wsinbox.Send` (`wsinbox/inbox_store.go:203`,
  mirroring `wsagent/exec_seams.go:419` and `wsagent/runner_operations.go:213`) /
  `conv.mailChanged` (`wsagent/runner_conv_input.go:23-62`, `mcp/lead_mail.go:25,175`)
  and `inboxChanged` (`wsagent/runner_conv_input.go:239-254`).
  - *Rejected:* spawning supervisor checks as child agents (`ws/agent.spawn`),
    which would surface supervisor invocations in `agent.list` and emit noisy
    child turn-done wakes to the parent lead.

- **Layer 1 scope boundary.** This ticket covers **Layer 1** (single worker turn
  over-verification and polling/compaction/stall loops) only. **Layer 2**
  (cross-turn lead / topic-cycle repair-round supervision captured in commit
  `3474cfe94`) remains out of scope in `261130-research-codex-worker-supervisor-vaccine`.

- **Compatibility tier: T0 (transparent).** Per `ai-docs/manuals/release-compatibility.md`:
  - Opt-in enablement and tuning scalars are stored in `wsconfig.Config.Overrides`
    (`wsconfig/config.go:40`). Older v0.54.x binaries never look up the new
    keys (`wsconfig/resolver.go:100-127`), treat missing supervisor behavior as
    absent/off, and preserve unknown `Overrides` map keys verbatim across
    config writes via `updateConfigFile` -> `preserveConfigMembers`
    (`wsconfig/config.go:864-882`, `wsconfig/preserve.go:14-46`) and
    `setOverrideInFileRMW` (`wsconfig/resolver.go:337-356`).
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
  `wsi18n/tables/{en,ko}.json`, and embedded assets in sync.
- Respect `rule.root-worktree-develop-hub` / worktree scope boundaries when
  running verification in downstream or dev worktrees, and enforce the hard
  `agy.*` ToS exclusion at runtime before any `EphemeralPool.Execute` call.

## Phases

### Phase 1: Layer 1 Two-Stage Supervisor Core in `wsagent`

Implement the daemon-side Layer 1 supervisor loop and two-stage `EphemeralPool`
escalation pipeline inside `internal/wsagent`:

1. **In-memory snapshot builder:** assemble a bounded worker turn context from
   `Record.InitialPrompt` / `Record.LatestInstruction`, `Record.TurnStartedAt`,
   in-memory `wslive` `ToolSummary` / `ToolBatch` / `RingTools` timeline
   (tool/command preview, duration, failure status), latest mail one-liner, and
   one bounded `git diff --stat` on `conv.canonCwd` / `conv.canonRoot`. Zero
   disk log reads.
2. **5-minute pure clock-check loop & per-turn guardrails (`(67)=a`, `0 WATCH` reset):**
   - Run a 5-minute pure clock-check loop in RAM (zero behavioral/file-change/tool-pattern
     heuristics, zero LLM cost, zero disk I/O) comparing only `turnElapsed > 10m`
     and `sinceLastCheck >= 15m` per active opted-in worker turn, plus per-turn
     alert cooldown (`15m` default) and per-turn alert cap (`3` default) in
     loop-owned `conv` fields (`runner_conv.go`), cleanly stopped on turn end /
     loop exit.
   - Maintain watch state per turn so any `OK` verdict — whether from Stage 1
     (`small`) or Stage 2 (`medium`) — immediately resets watch state to `0 WATCH`,
     guaranteeing the next scheduled check always starts from Stage 1 (`small`)
     with zero sticky `medium` polling.
3. **Runtime `agy.*` ToS guard:** reject any resolved Stage 1 or Stage 2 target
   whose runtime harness (`TierRuntimeHarness`) is `"agy"` before calling
   `EphemeralPool.Execute`.
4. **Non-child two-stage `EphemeralPool.Execute` pipeline:**
   - Execute both Stage 1 and Stage 2 strictly as daemon-internal
     `EphemeralPool.Execute` `PureOneShot` calls — **never** registered as child
     agents of the parent lead (`ws/agent.spawn` / `agent.list`), so `OK`
     verdicts emit zero turn-done notifications, zero mail, and zero steers.
   - **Stage 1 (`small`, default `claude.small`):** strict JSON `ResponseSchema`
     allowing only `OK` | `WATCH` + concise reason.
   - **Stage 2 (`medium`, default `claude.medium`):** invoked **immediately** on
     Stage 1 `WATCH` (no 15-minute wait); strict JSON `ResponseSchema` allowing
     `OK` | `INTERVENE` + concise evidence summary for the parent lead.
5. **Parent-lead alert delivery & static lesson hint (`(68)=a`):** format a
   concise alert message (referencing worker ID/label, elapsed time, observed
   loop/over-verification evidence, and a static 1-line footer hint reminding
   the parent lead to record recurring briefing lessons via `ws/agenda.set` at
   its own discretion — zero automatic steer-success detection or reflection
   nudges) and deliver only on Stage 2 `INTERVENE` via parent-lead
   `wsinbox.Send` / `mailChanged` (`inboxChanged`), never touching the worker's
   inbox or process.
6. **Unit & fake-pool tests:** cover 5m pure clock-check gating (`turnElapsed > 10m`
   and `sinceLastCheck >= 15m` with zero file/tool-heuristic skips), cooldown &
   per-turn alert cap, Stage 1 `OK` short-circuit (zero Stage 2 calls), immediate
   Stage 1 `WATCH ->` Stage 2 `OK` escalation, `0 WATCH` reset after both Stage 1
   `OK` and Stage 2 `OK` (proving the next tick restarts at Stage 1 with no
   sticky `medium` polling), non-child isolation (proving `OK` emits zero child
   records, zero turn-done wakes, zero mail, and zero steers), Stage 1 `WATCH ->`
   Stage 2 `INTERVENE` (single `wsinbox.Send` parent alert carrying the static
   `ws/agenda.set` footer hint, worker untouched), `agy.*` runtime refusal, and
   zero disk log I/O.

### Phase 2: Opt-in Config, Tier-Routing Surface, and Settings UI Parity

Expose the opt-in configuration, role-tier routing, and dashboard settings UI
surfaces while preserving T0 compatibility:

1. **Opt-in config & tier-routing roles:**
   - Register the opt-in per-harness/project supervisor toggle (default `off`
     globally, supporting `codex` opt-in across session/project/repo/global
     scopes) in `internal/wsconfig/scope.go` and `internal/mcp/config_registry.go`.
   - Wire supervisor Stage 1 (`small`) and Stage 2 (`medium`) role resolution
     through `agent.tier_routing` (`internal/mcp/tier_routing.go` /
     `internal/wsconfig/tier_routing.go`) with defaults targeting `claude.small`
     and `claude.medium` (never `agy.*`, and refusing `agy.*` overrides at runtime).
2. **Manifest, catalog, i18n, and `wsflow` parity:**
   - Update `dashboard-settings-catalog.json` and `internal/wsi18n/tables/{en,ko}.json`
     for all new keys per `ai-docs/manuals/config-settings-ui.md`.
   - Verify `agents-plugin/` and `agents-plugin-wsflow/` config-manifest parity
     and run `generate-package-assets.py --check`.
3. **T0 & cross-platform verification:** add T0 unknown-key round-trip tests in
   `wsconfig` / `mcp` and verify `GOOS=windows go vet` across `agents-plugin-tool`.

## Verification

- `go -C agents-plugin-tool test -race ./internal/wsagent -run 'Supervisor|Ephemeral'`
- `go -C agents-plugin-tool test ./internal/wsconfig ./internal/mcp ./internal/wsi18n ./internal/wspackage -run 'Settings|Manifest|TierRouting|Supervisor'`
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`
- `python3 -m unittest discover agents-plugin-wsflow/tests`
- `GOOS=windows go -C agents-plugin-tool vet ./...`

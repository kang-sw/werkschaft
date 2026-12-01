---
title: "복원 번들 중복 제거 및 EphemeralPool 압축 요약기 통합"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f3a84f50f03d6bc7
sage-review-completeness-reviewed: f3a84f50f03d6bc7
completed: 2026-12-01
---

# Unify pooled compaction summaries and remove restore duplication

## Context

At base `dd9379dc260981ad6b4e93163581b06a70895a66`, hosted recovery repeats
mail, retains processed exec output and historical tool credentials, and spends
context on empty sections. Fix the rendering first, then use the resulting
bounded dialog as input to a shared pooled summarizer before rotation.

Verified findings (paths below are relative to `agents-plugin-tool/`):

1. `internal/mcp/workflow_manual.go:237-306` independently renders recent
   received mail bodies (up to five, 10 KiB total, 4096 bytes per entry).
   `internal/wscompact/ring.go` (`BuildRingDialog`, `ringToolItems`) projects
   RingMail, RingWake and tool ArgsPreview independently;
   `internal/wscompact/dialog.go:282-302,324-364` emits all of them without
   cross-entry deduplication. Received-mail wakes retain the delivered text at
   `internal/wsagent/runner_conv_input.go:182,195,222,977`. Thus recv mail plus
   mail wake, sent mail plus mailbox_send args, and recent-mail plus dialog
   can duplicate the same body. Restart prepends freshly rendered restore state
   at `internal/wsagent/compaction.go:2448-2479`; delivery separately formats
   the unread triggering mail at `internal/mcp/lead_mail.go:407` and following
   body assembly. These independent paths permit the observed 2x-3x repetition;
   multiplicity depends on which entries survive the dialog budget.
2. `internal/wsagent/exec_notice.go:42-50` puts the exec envelope's full body
   in a background_exit wake. `internal/wscompact/ring.go` copies wake text,
   and `dialog.go:345-364` renders it without checking later assistant replies.
   The 4096-byte inline budget is declared at `internal/execjob/execjob.go:28`;
   this is a bounded raw tail, not an inherently 4 KiB wake in every case.
3. `internal/wscompact/checkpoint.go:228-249` always writes lead-summary for
   leads and substitutes `(none)` for each empty prose field. Session agenda
   rendering (`internal/mcp/workflow_manual.go:135-165`) and appended dialog
   (`internal/wscompact/checkpoint.go:266`) carry no relative freshness hint.
4. `internal/wscompact/ring.go` (`ringToolItems`) passes names and ArgsPreview
   through; `dialog.go:282-302` only scrubs and elides generic argument text.
   There is no ToolSearch filter or session_key-specific omission. Elision
   does not guarantee old keys or verbose mailbox/whiteboard text disappear.
5. `internal/mcp/workflow_manual.go:210-236` uses `summarizeAgentChildren`.
   `internal/mcp/agent_list.go:14,37-85` already limits recent inactive children
   to ten and counts the rest. Inactive names lose status (`:17-26,74-76`).
   Active includes starting/background, held mail, awaiting reports and errors
   (`:53-56`), so this is a restore-specific tightening, not a new list cap.
6. `internal/mcp/workflow_manual.go:172-179,207-209` unconditionally writes
   requested Quick-Card, Todos and work-target scaffolding; absent work target
   becomes `none recorded` at `:308-310`. Permanent Whiteboard content follows
   `cmd/ws-mcp/dashboard.go:764-765` -> `cmd/ws-mcp/agent_mcp.go:158-166` ->
   `internal/mcp/hosted_render.go:105-124` (`RenderLeadManual`) ->
   `internal/mcp/workflow_manual.go:603-629` ->
   `internal/mcp/whiteboard_text.go:114-144`. The latter appends the full
   Whiteboard playbook beneath `### Whiteboard` when enabled, independent of
   harness name. `internal/wsagent/runner_lead_start.go:86,167-175` installs
   the manual, but companion roles other than work use their own prompt.
   `internal/wsagent/runner_instructions.go:138-147` also permits an absent or
   failed manual renderer to return empty text. Therefore universal redundancy
   across every hosted role is not proven:
   remove the card where permanent guidance is installed, preserving a compact
   fallback for custom/companion paths lacking it and knob changes after start.

## Decisions

- Owner `(1934)=b`, `(1935)=a`: one ticket, with deduplication as Phase 1
  prerequisite and pooled summarization as Phase 2. Earlier standalone scope
  is superseded. `(1935)=a` promotes the ticket straight to `ready/`.
- Owner `(1931)=c`: summarize existing loaded ring dialog/mail plus current
  agenda/todo and reread paths. Defer tool-result buffer enrichment until real
  quality gaps justify a separate ticket. Reuse in-memory inputs; do not read
  more files for summarization.
- Owner `(1932)=a`, `(1933)=ok`: use EphemeralPool PureOneShot with a 60-second
  deadline and a dedicated `compaction-summary` role, default `medium`,
  overridable in Tier Routing (`agent.tier_routing`), with `small` still
  selectable there. Effective size is min(session tier, resolved summary tier).
  Preserve the source effective tier across harness switches (the switch's own
  rotation reads the pre-switch `Record.Tier`); route on destination
  harness/account slot.
- Owner `(1946)=a`: a session with no recorded tier is uncapped. `Record.Tier`
  is set only by agent.spawn (`spawn.go:143`) and SwitchHarness clears it
  (`harness_switch.go:412,552`), so root hosted leads and post-switch sessions
  use the resolved `compaction-summary` tier (default `medium`). Clamp to `small`
  only for a recorded tier string that does not parse.
  Rejected: clamping every tierless session to `small` - the `medium` default
  would never reach root-lead compaction. Rejected: inferring the tier from the
  lead's model - Tier Routing defines no unique reverse model->tier mapping.
- Owner `(1931)=c`: provide a pooled/self-summary config toggle; existing
  `/compact` self-summary stays the default and pooled summarization is opt-in.
  Default self-summary preserves existing behavior. Failure, timeout, malformed response or unsupported pool
  returns the existing mechanical checkpoint/worker_fallback with no error.
- Keep one canonical full mail body per delivered recovery payload and compact
  one-line references elsewhere. Match identity where available; conservative
  peer/direction/time/body matching must preserve separate identical messages.
  Select canonical bodies after budget selection so a surviving reference never
  points only at an entry dropped by truncation. Preserve mailbox.read guidance.
- `(1950)` Summary slot routing: before BuildCheckpoint, derive the summary's
  route slot with a non-mutating, I/O-free peek. For SwitchHarness
  (`req.target != nil`) peek the destination harness's slot through the same
  in-memory registry reads `beginHarnessSwitch` uses
  (`effectiveHarnessSlotTarget(target.backend)` / active slot,
  `harness_switch.go:283-291`); otherwise use `req.targetSlotID`, else the
  record-only `pendingAccountSlot()` value, else the current slot. Keep the
  authoritative slot selection, auth preflight and pending-slot consumption in
  the send closure (`compaction.go:1618-1640`) and `beginHarnessSwitch`
  unchanged. `EphemeralPool`'s `AcquireSpec` has no account-slot member and the
  pool selects backends by harness only (`cmd/ws-mcp/dashboard.go:206-215`),
  so add an in-memory slot member that both keys the warm slot and applies that
  slot's credential environment when the pool starts the process; a slot the
  pool cannot launch or authenticate on fails the call explicitly (never a
  silent default-account run) and takes the existing fallback.
  Rejected: moving slot reconciliation/selection before the checkpoint - the
  closure deliberately refreshes the pending choice after retiring the holder,
  and an extra `slotTargetAuthPreflight` would add credential I/O against the
  zero-extra-I/O budget. Rejected: summarizing inside the closure after slot
  selection - the holder is already retired there and `cut.Out` needs the
  finished checkpoint, so it lengthens the processless window and complicates
  rollback.
- `(1951)` Summary call threading: run the pool call off the conv loop (the
  loop serializes all work via `do`, `runner_conv.go:592`), following the worker
  supervisor's off-loop pattern (`supervisor.go:162,210,290`). Snapshot the
  inputs on the loop, keep the existing compaction mail/report hold
  (`compactCommand`/holding) in force for the whole pool call so no turn starts
  on the old holder, then re-enter the loop and re-check that the rotation is
  still valid (process present, no stop/close, not superseded by another
  rotation, no turn started since the snapshot) before BuildCheckpoint; an invalid rotation discards the summary. Cancellation
  means conversation stop/close or runner shutdown.
  Rejected: a synchronous call inside `rotateExternalSession` - it would freeze
  process events, `c.do` callers, Stop/Interrupt and mail delivery for up to
  60 seconds.
- `(1952)` Pooled-mode precedence: with the toggle set to pooled, a ws-mode lead
  /compact skips the Stage 1 self-summary steer (`compaction.go:1059-1078`); a
  summary the agent supplies through an explicit `ws/compact` call still wins;
  the pool replaces only the self-summary and the empty/worker-fallback summary.
  Rejected: invoking the pool only when the summary is empty - leads would still
  self-summarize on every /compact and the toggle would be nearly inert.
- Owner `(1945)=a`: the restore child view keeps every active child in full
  (starting, running, background, held mail, awaiting report, error;
  `internal/mcp/agent_list.go:53-56`), preserving e0f1de176's visibility of open
  turns, pending reports and errors. Only inactive children are capped: the
  three most recent with explicit status, then counts by status. This display
  rule does not change agent.list's public schema or scheduling/lifecycle
  semantics.
  Rejected: running children only in full plus three others of any state -
  hides held-mail/awaiting-report/error children's ids after compaction.
- Compatibility target: T0 transparent, patch-safe. Keep existing MCP arguments,
  framing boundaries, record shapes and routing object members. New settings
  are additive keys; define the role through existing routing nodes, never a new
  top-level routing JSON member. Old readers may treat the role as an ordinary
  user node, preserve it, and retain their existing compaction behavior.

## Constraints

- Read `ai-docs/manuals/shipped-surface-boundary.md`, `performance.md` and
  `release-compatibility.md` before tooling edits, plus `ws-mcp.md` for MCP edits.
  Read `skill-authoring.md` and `wsflow-mirroring.md` before packaged prompt/role
  changes; apply the invariant checklist. Read `config-settings-ui.md` for config
  registry/manifests/settings, `dashboard-style.md` for dashboard assets, and
  `frontend-typescript.md` for TypeScript/generated frontend edits.
- Preserve XML escaping, byte budgets, chronology, worker original/latest task,
  recovery fallback, unread mail delivery and authoritative current session key.
  Omit historical tool argument keys only; do not erase the restore's current key.
- Storage choice: transient derived memory only; no new persisted summary store,
  tracker event, schema version or protocol envelope. Keep raw ring/mail records
  intact. Runtime delta budget is zero extra file reads, writes, opens or stats
  per rendering/summarization action; measure the delta, including timeout paths.
  The budget covers ws code outside the pool lifecycle: EphemeralPool's own
  scratch/state directory creation, post-timeout removal and reset pruning
  (`ephemeral_pool.go:325,471-473,733`) are existing pool lifecycle cost, like
  process startup, and are not counted against the delta.
- Existing `compaction.go:1491-1495` calls ReadRingPage (RAM when pinned per
  `internal/wslive/ring_store.go:1207-1218`; reader docs at `internal/wslive/ring.go:190-225`);
  reuse its returned records. Existing reread
  file loading at `compaction.go:1535-1553` remains outside the new summarizer;
  give it paths, without expanding or repeating those reads. Do not claim the
  whole existing rotation is I/O-free. Pool process startup is existing harness
  lifecycle cost; add no temp prompt/transcript files on its behalf.
- T0 writer/reader evidence: render-only writers are
  `internal/wscompact/checkpoint.go:180-271` and
  `internal/mcp/workflow_manual.go:193-305`; strings are consumed as turn text at
  `internal/wsagent/compaction.go:2373-2379,2448-2479`, not parsed as a new store.
  Ring append delegates unchanged at `internal/wslive/ring.go:175-176`;
  encoding stays at `internal/wslive/ring_store.go:705-710,850-872`, reading at
  `internal/wslive/ring.go:218-240`. Old and new versions read identical raw
  records; a new reopen recovers the unchanged history, with no migration.
  Config readers retain structured_overrides (`internal/wsconfig/config.go:47,94`)
  and writers decode/mutate/preserve members (`:864-881`). Routing already uses
  arbitrary node maps (`internal/wsconfig/tier_routing.go:80-94,139-150`), while
  its decoder rejects new top-level fields (`:122-130`), hence the existing-shape
  requirement. Verify downgrade rewrite/reopen with actual new settings and role
  values before asserting the complete feature T0; do not silently introduce T3.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261124-feat-ws-managed-compaction (2026-11-24, Decisions): "At the hosted idle boundary (`compactIdle`, `wsagent/compaction.go:417-538`), assemble the markdown checkpoint via the shared `internal/wscompact/` engine (carry-forward prose + bounded `reread` files" — bearing: constrains
- 261128-feat-ws-cross-harness-session-switch (2026-11-28, Decisions): "Add `conv.switchHarness` (run under `c.do`) calling `rotateExternalSession` directly so it bypasses `CompactWithSummary` and `compactIdle`'s `proc == nil` refusals" — bearing: constrains
- 261127-feat-ws-ephemeral-lightweight-harness-pool (2026-11-28, Result): "Replaced the stateless `CompanionOneShot` func seam with the pool-backed `CompanionEphemeralExecutor` interface across `internal/wsdashboard/daemon.go`" — bearing: supports
- 261201-feat-ws-worker-supervisor-two-stage (2026-12-01, Result): "Tier routing: Both packaged roles list as role nodes of `agent.tier_routing` (triage `small`, alert `medium`). ... A `config.tune` node override moves only the role it names." — bearing: supports
- 9f002f66e (2026-11-27, commit): "Restore bundles and mailbox.read/history read exclusively from RAM (wsmailbox History ring via readMailboxHistory and rec.Mail) with zero per-call disk I/O and bounded XML-escaped <recent-mail> rendering (max 5 recv, 10 KiB cap)." — bearing: constrains
- e0f1de176 (2026-11-22, commit): "Caps direct children in the hosted restore bundle and agent.list text (active children in full, up to 10 recent inactive names, per-state counts); full=true restores the full list. JSON without full keeps the legacy array: T0." — bearing: constrains
- 0af99b554 (2026-11-27, commit): "Restored the retired Pi compaction XML framing (commits f6971f07, e1721a4c, 6556dc71) across the Go hosted restore bundle and compaction checkpoints per owner directive (1720)=a" — bearing: constrains
- 261117-feat-ws-hosted-compaction-lifecycle (2026-11-21, Resolution): "Phase 2 delivered the runtime-only hosted state restore bundle for compaction and daemon restart, completing the ticket with T0 compatibility" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wscompact/{ring,dialog,checkpoint}.go, internal/mcp/{workflow_manual,agent_list}.go, internal/wsagent/{compaction,exec_notice,ephemeral_pool,harness_switch}.go, internal/wsconfig/tier_routing.go, cmd/ws-mcp/ |
| scope.surface | cross-module | new compaction-summary role and a pooled/self-summary config toggle in wsconfig and each packaged distribution present at landing (ws and wsflow, or wsflow alone after 261130-refactor-drop-ws-plugin-unify-wsflow); restore rendering spans wscompact, mcp and wsagent |
| scope.new_public_symbol | unknown | new config key and tier-routing role are named only in prose; no exported Go symbol is fixed by the ticket |
| scope.new_type_contract | unknown | the summarizer request/response shape is not specified; it reuses existing LeadSummary parsing at internal/wscompact/summary.go:235-238 |
| scope.test_surface | existing | internal/wscompact/wscompact_test.go, internal/wsagent/restore_bundle_test.go, ws_managed_compaction_test.go, compaction_slot_integration_test.go, harness_switch_test.go, ephemeral_pool_test.go, internal/mcp/workflow_manual_state_test.go |
| complexity.reuse_points | confirmed | EphemeralPool/AcquireSpec/PureOneShot at internal/wsagent/ephemeral_pool.go:26-66, ParseLeadSummary at internal/wscompact/summary.go:237, ReadRingPage at internal/wsagent/compaction.go:1493 |
| complexity.side_effect_risk | high | rotation hook inside rotateExternalSession touches harness switch and account-slot paths and must fall back atomically without double-rotation; restore output feeds every hosted lead |
| risk.correctness | high | cross-entry body dedup must keep distinct identical mails, avoid dangling refs after budget cuts and never mark unread mail consumed |
| risk.fit | moderate | the slot is chosen at compaction.go:1623-1640 after BuildCheckpoint at :1556, so the slot-aware pool acquisition uses the pre-checkpoint peek of decision (1950); AcquireSpec gains an in-memory slot member |
| risk.test | high | fake pool and clock seams are needed for timeout, cancellation and tier clamping, and zero-extra-file-I/O must be measured; the w5090 host is not verifiable from the tree |
| risk.security_or_contract | moderate | T0 downgrade of config and routing, XML escaping and session_key scrubbing in previews; no auth surface changes |

## Phases

### Phase 1: Deduplicate restore and dialog payloads

Implement a shared in-memory projection coordinating final restore, dialog and
restart mail delivery. Retain each full mail body once; emit compact identity,
peer and location references at other occurrences. Keep unmatched recent mail
available when no dialog survives. Cover sent mail and mailbox_send arguments,
recv mail and mail wakes, and restart recent-mail versus triggering unread mail.
Do not mark unread mail consumed merely because it appears in a historical view.

For background_exit wakes with a subsequent completed assistant reply, replace
raw tails with one line containing exec_id, exit code, elapsed and exec.tail hint.
Retain trailing/unconsumed wakes; when completion/metadata cannot be established,
retain the bounded body. A later tool call alone is not consumption evidence.

Omit empty summary fields and the all-empty lead-summary. When agenda and newer
dialog coexist, add one short freshness hint. Filter harness ToolSearch variants
before tool folding/counts; remove session_key arguments before elision, including
nested/escaped or truncated previews (omit unsafe previews when parsing fails).
Summarize whiteboard_update as operation/target/size and mailbox_send as recipient
and mail reference, retaining failure markers and useful non-body metadata.

Apply the restore-specific child cap/status rule and omit empty Todos/work-target.
Remove Quick-Card only when permanent Whiteboard guidance is present; test shared
hosted lead paths across Claude, Codex, Pi, AgY and Werk plus companion/custom
prompt and knob-transition cases. Do not infer universality from one harness.

Verification: on `w5090`, run Go tests for `./internal/wscompact`,
`./internal/wsagent`, `./internal/mcp` and `./internal/wslive` from
`agents-plugin-tool/`. Extend existing `internal/wscompact/wscompact_test.go` (the only test file
calling `BuildRingDialog`; `internal/wslive/ring_test.go` covers ring storage, and no
wscompact ring test file exists), `internal/wsagent/restore_bundle_test.go`,
`internal/wsagent/ws_managed_compaction_test.go`, `internal/mcp/workflow_manual_state_test.go`
and restart/mail tests.
Assert body occurrence counts across the whole delivered payload, no lost distinct
identical messages, no dangling refs after budget cuts, unchanged raw input,
processed versus trailing wake behavior, no stale tool keys, child status/counts,
empty omission and freshness placement. Include malicious closing tags, Unicode,
malformed tool previews and tool-fold filtering. Record byte/token reduction and
zero incremental file-operation evidence. These are implementation expectations,
not tests claimed run during ticket creation.

### Result (8af4e1751) - 2026-12-01

Landed in-memory recovery projection, tool-preview sanitization, consumed-exec
summaries, empty-section omission, restore-specific inactive-child cap/statuses,
and process-scoped evidence of installed Whiteboard guidance. Original-body
SHA-256 in existing rendered metadata preserves identity across section budgets;
raw ring/mail records and unread acknowledgement remain unchanged (T0).
Custom/companion/failed-render/restart and knob transitions retain the card when
installed guidance is unknown.

Remote w5090 verification: `go test ./internal/wscompact ./internal/wsagent
./internal/mcp ./internal/wslive -count=1` passed with six documented baseline
roots excluded; all five unaffected CompactCutSpawnedWorkerSettlement subcases
passed separately. Focused `go test -race` on wscompact/wsagent/mcp passed,
including recovery, rendering, child-list and corrected empty-Todos fixtures.
The unfiltered run exposed unchanged baseline failures: ExploreAgent/SpawnIdiom
fixtures, harness-name allowlist, AgY timestamp precision and descendant_resume
double-TurnEnd. Lead independently confirmed these and directed no unrelated
fixes. Only descendant_resume is omitted from the settlement root.

Repeated-mail fixture: 5923 -> 3155 bytes (46.7%); byte/4 token proxy 1481 -> 789,
not tokenizer counts. Truncated recent/full-trigger fixtures preserve one/two
distinct identical messages (14331 -> 10537 and 28547 -> 20959 bytes).
Across 100 loaded-payload projections, baseline and added FileIOCounters were
zero for every counted operation. New pure helpers contain no filesystem calls;
existing state-provider/reread/rotation I/O is outside this delta. Windows
scanner latency and syscall-tracer measurements were unavailable.

### Phase 2: Summarize through EphemeralPool at the rotation boundary

Depends on Phase 1's landed result. Add one summary hook in
`internal/wsagent/compaction.go` (`rotateExternalSession`) before BuildCheckpoint
(currently line 1556; line 1502 builds ring dialog), threaded off the conv loop
per decision `(1951)` and gated per decision `(1952)`. Reuse loaded records and
state snapshots. Existing pool API is `internal/wsagent/ephemeral_pool.go`
(`AcquireSpec`, `PureOneShot`, `EphemeralPool`, `runTurn`); reuse its validated
one-shot response path and existing LeadSummary parsing rather than another pool.

Cover ws-mode lead /compact, hard-threshold crossing, forced Stage 2 rotation,
native failure/no-shrink fallback, SwitchHarness and pending account-slot rotation.
Pass destination harness from `harness_switch.go:169-180` and the authenticated
selected account slot for slot rotation/quota hop before acquiring the pool lease.
The slot switch is selected inside `rotateExternalSession` at
`compaction.go:1623-1640` (`req.targetSlotID` or `authenticatedPendingAccountSlot("rotate")`),
after BuildCheckpoint at `:1556`; the routing into it sits at `:1080-1094`. Route
the summary per decision `(1950)` (pre-checkpoint peek; the closure's selection
stays authoritative and unchanged). Do not accidentally use the old record's slot
when a target or pending slot exists. `account_slots.go:401-430` coldRestartPendingAccountSlot
does not build a checkpoint and is explicitly out of scope.

Add the role and toggle in each packaged distribution that exists when the work
lands (ws and wsflow today; `261130-refactor-drop-ws-plugin-unify-wsflow` retires
`agents-plugin/`, after which wsflow alone carries them); surface the role in
Tier Routing with translations in all 11 supported locales when exposed in UI.
Keep self-summary default. Enforce the effective tier ceiling after routing,
including cross-harness routes; do not upgrade through aliases or unknown tiers.
Bound summary work to 60 seconds including acquisition, honor cancellation and
release pool resources on every path. Validate response and fall back atomically
to existing prose/mechanical/worker_fallback without failing or double-rotating
the conversation. Snapshot mutable inputs before asynchronous summary work and
reconcile held mail arriving during the call through normal delivery.

Verification: on `w5090`, run Go tests for wsagent/wscompact/wsconfig/mcp and
affected dashboard/settings packages plus ws/wsflow manifest/mirroring tests.
Use fake pool/clock seams for success, unsupported pool, invalid JSON, failure,
timeout, cancellation, empty input, tier clamping (spawned tier ceiling,
tierless root/post-switch = uncapped, unparseable tier = small), harness switch (destination
slot) and slot/quota routing, loop responsiveness during the call, rotation
invalidated mid-call, and pooled-mode Stage 1 skip versus explicit ws/compact. Extend `compaction_slot_integration_test.go`, `harness_switch_test.go`,
`ws_managed_compaction_test.go` and `ephemeral_pool_test.go` coverage. Assert one
summary invocation per actual rotation, old toggle behavior, fallback continuity,
no extra file I/O, and no tool-result/file enrichment. Exercise old-reader config
rewrite/new reopen preservation and existing ring fixtures to prove T0. Record
actual commands/results, compatibility verdict and per-action I/O counts in Result.

### Result (b89fd2f8b) - 2026-12-01

Implemented the opt-in `compaction.summary_mode=pooled` hook at the shared
rotation boundary; `self` remains the default. Dedicated packaged
`compaction-summary` PureOneShot uses a 60-second acquisition-plus-turn deadline,
existing response-schema validation and LeadSummary parsing. Explicit supplied
summaries win; pooled ws-lead compaction skips the Stage 1 self-summary steer,
while automatic native-first compaction still pools only on actual rotation.
Malformed/empty/unsupported/failed/timed-out calls retain mechanical or worker
fallback and rotate once.

Summary execution runs outside the conversation loop with loaded dialog, mail,
agenda/todo snapshots and existing reread path names. Pending futures keep input
and worker reports held; completion rechecks process identity, turn epoch and
stop/close/supersession before checkpoint construction. Harness/account/quota,
native recovery, processless pending-slot startup, explicit restart and ACP
recovery defer their continuation and settlement until completion. Stop/close
and shutdown cancel without delivering stale continuations. Existing late slot
selection, authentication and pending-choice consumption remain authoritative.

Routes/mode and agenda/todo are cached at startup/config invalidation; summary
actions use memory only. Effective tier caps apply after alias/bundle and
cross-harness routing, retaining destination harness and source pre-switch tier.
Tierless sessions use the resolved default medium; unparseable recorded tiers
cap at small. A memory-only destination/current/pending slot peek supplies the
pool key. Explicit-slot pool startup authenticates and installs that slot's
credential configuration, and rejects unavailable slots without default-account
fallback. Settings and role UI cover all 11 locales; canonical and generated
wsflow role/manifest parity passed.

All Go tests/builds ran on `w5090` through `bash D:/sys_lock.sh remote
w5090 run compact-summarizer 25 --sync D:/Workspace/Repos/.ws-worktrees/devenv/faction-cathouse-helpline -- '<command>'`, with
`$HOME/.local/node/bin:$HOME/sdk/go/bin` on PATH and package assets generated
before Go commands. No local Windows Go tests/builds ran.

- `go test ./internal/wscompact ./internal/wsagent ./internal/wsconfig ./internal/mcp ./internal/wslive -skip "^(TestAgentRenderedPlaybookPromptReachesChildAndKeepsCaps|TestAgyStallCutoffWorkerUsesItsOwnLog|TestCommonCodeHasNoHarnessNameBranch|TestCompactCutSpawnedWorkerSettlement|TestClaudeSpawnIdiomRendersAtEverySite|TestSpawnIdiomSitesListIsComplete)$" -count=1`:
  PASS (0.312/209.384/20.088/341.817/4.913 seconds). The five unaffected
  `TestCompactCutSpawnedWorkerSettlement` subcases passed separately via
  `-run "^TestCompactCutSpawnedWorkerSettlement$/(self_default_native|self_resume_rotates|self_no_resume|descendant_default|descendant_no_resume)$" -count=1 -v`.
- `go test ./internal/wsdashboard ./internal/wsi18n ./internal/wsrsrc/... ./internal/wspackage/... -count=1`:
  localization/resource/package PASS; full dashboard FAIL only on the five
  additional baseline roots listed below. No unfiltered dashboard pass claimed.
- `go build -o /dev/null ./cmd/ws-mcp` and
  `python3 scripts/generate-package-assets.py --check`: PASS.
- `go test -short -race ./internal/wsagent ./internal/mcp ./internal/wscompact ./internal/wsconfig -run "Test(PooledSummary|ProcessRestartAutoAppliesPendingAccountSlot|AccountSlotRestart|CompactionSummary|EphemeralPool|ResolveEphemeralAccountSlot|Recovery)" -count=1 -v`:
  PASS (6.581/1.472/1.624/1.037 seconds), including latest processless startup,
  explicit restart, routing, timeout/cancellation, quota report holds and T0 tests.
- `bash scripts/ci-test-shard.sh lite all -skip "^(TestAgentRenderedPlaybookPromptReachesChildAndKeepsCaps|TestAgyStallCutoffWorkerUsesItsOwnLog|TestCommonCodeHasNoHarnessNameBranch|TestCompactCutSpawnedWorkerSettlement|TestClaudeSpawnIdiomRendersAtEverySite|TestSpawnIdiomSitesListIsComplete|TestPersonaPresetsHaveReplyBubbleTraits|TestUserCommandClientSuites|TestCSSClassesDoNotCollideAcrossModules|TestHoldersTriggerInTheShellBar|TestShellPostLayout)$"`:
  every package passed except the two additional baseline cases below; this
  command exited 1. Lead explicitly directed no unrelated fixes or another broad
  rerun after independently confirming both. `bash scripts/smoke-ws-mcp.sh "$smoke_root"`:
  PASS (exit 0, 15.6 seconds) against an isolated temporary Git fixture with `ai-docs/`,
  AGENTS.md and a separate WS_CACHE_HOME; fixture/cache removed by EXIT trap.
  Initial smoke setup attempts stopped before completion: executable bit lost
  during Windows sync (exit 126), omitted `.git` rejected at login, then a
  minimal Git fixture lacked project_tree's `ai-docs/` prerequisite. Bash plus
  the complete fixture resolves those distinct environment prerequisites;
  the smoke source and live daemon were unchanged.
- Prerequisite verification also passed full wsconfig, pool/slot tests,
  config/settings/locale tests, manifest/mirror/package parity, embedded role
  loading, short race and wsflow Python tests (22 tests, two expected skips).
  Real CLI pool probes remained opt-in; the jq-dependent release-only resource
  gate was unavailable. Full outputs of every executed command were read.

Baseline exceptions (all independently confirmed by the lead; no feature failure
was excluded): Phase 1's six roots are
`TestAgentRenderedPlaybookPromptReachesChildAndKeepsCaps`,
`TestAgyStallCutoffWorkerUsesItsOwnLog`,
`TestCommonCodeHasNoHarnessNameBranch`,
`TestCompactCutSpawnedWorkerSettlement` (only `descendant_resume` omitted;
other five subcases passed), `TestClaudeSpawnIdiomRendersAtEverySite` and
`TestSpawnIdiomSitesListIsComplete`. Full dashboard added
`TestPersonaPresetsHaveReplyBubbleTraits`, `TestUserCommandClientSuites`,
`TestCSSClassesDoNotCollideAcrossModules`, `TestHoldersTriggerInTheShellBar`
and `TestShellPostLayout`. The final lite run added
`TestCompactCutDurableWorkerSettlesAfterContinuation` (fixed-request-index
race under parallel load, release fix `5b191edb0`; the earlier full run passed)
and `TestCodeBlocksScriptReachesEveryPageAndFrame` (script adjacency drift).
The lead confirmed dashboard/Whiteboard fixes in `4e5d3892e` and remaining
baseline work in release CI `46625403035`; none were changed on this branch.

One sync SHA mismatch and one Windows scheduler-state replace denial occurred
before tests; subsequent recovery/sequential submission succeeded. Local final
checks passed: clean checkout, `git diff --check`, LF in all 73 changed text
files and no Co-Authored-By trailers.


Compatibility verdict: T0, patch-safe. No MCP argument, persistent record,
tracker event, routing object member or schema version changed. Pre-addition
`e2a6abc32` config.go:35-54,87-95 retains generic overrides and raw structured
maps; config.go:864-881 and preserve.go:14-45 preserve them across typed rewrites.
Its tier_routing.go:80-94,122-155 accepts existing arbitrary nodes and
:306-348 treats an unfamiliar packaged role as a user node. Current
compaction.go:94-136 and tier_routing.go:889-912 reopen those retained values.
`TestCompactionSummaryDowngradeRewriteAndReopen` writes the actual pooled setting
and `nodes.compaction-summary.*=codex.small`, applies unrelated scalar/tier edits
through frozen pre-addition typed representations in global/project files, then
reopens with the new resolver/graph. This is source-backed old-format
rewrite/reopen evidence, not execution of an installed old daemon. Raw ring
fixtures remain unchanged and readable.

FileIOCounters: 100 loaded agenda/todo snapshot reads, 100 prompt/response
projections, cached route/slot peeks, and success/timeout summary handoffs each
add zero counted operations. Handoff measurement holds the loop before existing
rotation; pool scratch/process lifecycle and pre-existing ring/reread/rotation
operations are excluded. No prompt/transcript files or tool-result/file-content
enrichment were added. Windows scanner latency/syscall measurements and live
installed-plugin/real-CLI probes were not performed.

Fresh independent Lite review of `b5c871f6c..b89fd2f8b` found no introduced
correctness or test-integrity findings. All work remains committed on the
implementation branch; merge, push, live-daemon reload and worktree release are
left to the lead.


## Resolution (2026-12-01)

Completed both phases: recovery payload deduplication and opt-in pooled compaction summaries. Independent Lite review is clean. Remote build, asset validation, in-scope full/race coverage, T0 rewrite/reopen and isolated MCP smoke passed; broad-suite failures are documented lead-confirmed baseline exceptions. Implementation branch is retained for the lead; no merge, push, live reload or worktree release.

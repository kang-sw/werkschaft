---
title: "리뷰 워터마크 비차단 즉시 스윕(직렬·병렬 듀얼 모드) 및 실패·대기 가시성 강제"
sage-review-design: completed
sage-review-completeness: completed
related:
  261204-feat-daemon-review-patrol-two-stage-escalation: Separate auxiliary patrol; explicitly outside Track A
  261123-feat-review-sweep-advisory-cadence: Existing metric, exclusion, and legacy-threshold semantics
  260824-feat-review-watermark-ledger: Existing append-only frontier
  260824-feat-review-release-gate-policy: Release gate remains enforced
sage-review-completeness-reviewed: 890b5a7df31b2d62
sage-review-design-reviewed: 890b5a7df31b2d62
completed: 2026-12-12
---

# Non-Blocking Immediate Review-Watermark Sweeps with Serial and Parallel Modes

## Background

Track A replaces the default routine review-track merge refusal with an immediate
range review sweep after the watermark-crossing merge lands. Serial operation
uses the single checkout; parallel operation reviews an isolated, pinned snapshot
in a pooled worktree while later merges continue. The review ledger still lands
on the configured review track. Release promotion remains gated.

Here the declared review track is `develop` and release promotion is
`develop` -> `main`; shipped behavior resolves the downstream project's own
Review Policy rather than hard-coding these names. Owner approval covers the
behavior below, not a particular new enum spelling, timeout, or scheduler.

Source baseline: `f5909440a10f4f6de9af9b1d988e4e545b271eba`.
Coordinates below are evidence at that baseline, not edit targets. Re-find with
`rg -n 'Watermark|watermark|review.stamp|review.marker' <scoped directory>`.

## Decisions

- **(3705)=a — Remove default hard blocking of routine review-track merges.**
  Reaching either watermark threshold must leave routine merges unblocked and
  trigger an immediate sweep, rather than merely suggest one. The crossing
  merge itself must land before the serial sweep starts. Existing release
  gating in `lead-ship` remains enforced.
  Owner clarification, translated to keep the body English: "Let's remove merge
  blocking itself. My original intent was roughly 'run an immediate merge sweep.'"
  Rejected: blocking at 10 merges / 5,000 lines; raising the blocking thresholds
  to 25 / 20,000; a soft threshold plus a hard merge cap; warning-only behavior
  without an immediate sweep trigger.

- **Owner dual-mode directive — Serial by default; isolated parallel snapshots.**
  In the default single-checkout serial mode, allow the merge onto the review
  track cleanly, then immediately run the range sweep after it lands. In
  parallel worktree mode, run the sweep against the watermark-crossing snapshot
  SHA in a pooled worktree and keep subsequent review-track merges open.
  The ledger stamp commit must still land cleanly on the current review track
  after the sweep finishes. Review and declared-suite evidence cover the pinned
  snapshot, never unreviewed later commits. This is a full official range sweep,
  not auxiliary Patrol.
  Rejected: holding the live review-track checkout frozen for the duration of
  parallel review; treating a moving branch name as the reviewed snapshot;
  bypassing suite proof to make parallel mode appear successful.

- **(3708)=a — Change the default, retain explicit `require`.**
  The existing key is `review.watermark_mode`; existing enum values are
  `off | nudge | require`, currently defaulting to `require`.
  The new default behavior is non-blocking immediate-sweep. Retain `require`
  as an explicit opt-in with its existing hard-gate semantics, including
  downstream projects that already configured it. Thus (3705)'s default
  non-blocking rule does not delete an explicit downstream opt-in.
  Rejected: (3708)=b, deleting `require`; silently rewriting an explicit
  `require` override. The non-blocking default's representation is settled
  by A1 below (reuse `nudge`; no new enum value).

- **(3709)=a — Mandatory visible failure and wait escalation.**
  Whenever an immediate sweep returns a blocking/fix verdict, stalls, or any
  merge enters a wait/blocked state, shipped lead playbooks must require
  surfacing the state and reason on the whiteboard AND invoking
  `{{.McpNamespace}}/session.call_user`. Internal notes or agenda alone do
  not satisfy this requirement. Leads own human escalation; workers report
  to their lead. The rule must work downstream without repository-specific
  paths, ticket IDs, branch names, or policy dependencies.
  Rejected: (3709)=b, whiteboard-log-only escalation without mandatory
  `call_user`; silently parking failed or waiting work in internal state.

- **Scope — (3706) and (3707) withdrawn.**
  Daemon-native Review Patrol, its two-stage engine, model/provider selection,
  SQLite queue, inbox, and `review.patrol.*` policy belong exclusively to
  `261204-feat-daemon-review-patrol-two-stage-escalation`.
  No Patrol prerequisite or implementation is imported here.
  Main lead confirmed ZERO overlap with the active Perf track or emergency
  File I/O hotfixes. Do not edit their implementations as part of Track A.

- **Compatibility verdict — T0 for the retained legacy interface/default-only
  path; a new enum is NOT unconditionally T0 or T1.**
  This ticket changes no persisted schema, ledger grammar, hello, or existing
  MCP argument contract. Keeping all legacy values/calls and changing only
  the new binary's builtin default is T0 for those interfaces. An old binary
  with no override continues using its old default; this is not a promise
  that downgrading runs the new immediate-sweep workflow. Explicit `require`
  remains compatible in both directions.
  Reader/writer evidence, paths under `agents-plugin-tool/internal/`:
  - `mcp/review_watermark_config.go:11-18` declares the current enum/default;
    `wsconfig/resolver.go:87-135` reads layered strings and builtin fallback;
    `wsreview/policy.go:50-56` recognizes the three current strings and
    otherwise returns `require`. The planned new default reader must keep
    accepting the old strings; no config migration is authorized.
  - `mcp/config_registry_lookup.go:181-194` normalizes tune writes through
    the declaration; `mcp/config_manifest.go:365-370,381-400` rejects an
    unfamiliar enum. New callers sending a novel value to this old server
    are refused before the resolver writes anything: not T1 display-only.
    Without a compatible fallback/capability route, this call boundary is T3
    under the manual's Tools and Protocol Mapping, not approved by (3708).
  - `wsconfig/resolver.go:193-222,350-380` writes overrides through the
    existing map writers. A novel stored mode reaches the old policy reader,
    which falls back to `require`; at a due watermark
    `mcp/git_merge_watermark.go:23-33` and
    `mcp/git_merge.go:346-348` then refuse a routine merge. This is functional
    gating, not merely T1 unknown/default display. Do not claim T0 for that
    scenario merely because the raw string survives.
  - Reopen: with an unchanged known override the new reader sees the same
    value through `wsconfig/resolver.go:87-135`; a default-only change
    requires no reconstruction. No T2 recovery mechanism is proposed.
    A new stored enum path needs its own mixed-version fixture and
    source-backed final grade before promotion.
  - The unchanged ledger is T0: `wsreview/ledger.go:135-153,159-165`
    reads the existing clearing frontier;
    `wsreview/ledger.go:193-239` appends the existing verdict syntax.
    `mcp/server_dispatch_tickets_playbook.go:257-285` retains marker/stamp
    calls and `:288-303` enforces track-only stamp writes.
  A1 below resolves the encoding/fallback question with no new stored or
  wire value, so the novel-enum T3 path above never arises; its final grade
  is in A1. T3 would require separate explicit owner approval and a minor
  track; none is granted by this ticket. Tier definitions and directional proof:
  `ai-docs/manuals/release-compatibility.md:50-93`.
  Rejected: labeling any added enum T0 automatically; calling a merge or tune
  refusal T1; deleting old calls and relying on a tool-list refresh.

- **A1 [technical] — Reuse `nudge` as the non-blocking immediate-sweep
  default; add no enum value, key, or argument.**
  The enum stays `off | nudge | require`. The declared builtin
  `Default`/`DefaultValue` and the `ResolveWatermarkMode` fallback (nil lookup,
  empty, or unrecognized value) change from `require` to `nudge`.
  `nudge` is redefined from "advises a sweep" to "never refuses a merge; a
  due watermark on the review track hands off an immediate official range
  sweep". `off` keeps disabling notices and handoff. Explicit `require` keeps
  its existing pre-merge refusal and three recovery routes unchanged.
  Explicit `nudge` overrides therefore gain the immediate-sweep handoff. The
  owner rejected advisory-only behavior under (3705), and the server still
  never launches reviews; leads act on the handoff. Description, catalog help,
  locales, and generated assets follow the new wording.
  Directional grade, all paths T0 (patch):
  - New caller tunes `nudge`/`off`/`require` on an old server: an existing
    enum value is accepted (`config_manifest.go` enum check). The old server
    serves its own embedded playbooks, so behavior is the old advisory, not
    a refusal.
  - An old binary reading a stored value the new binary wrote: every value is
    one it recognizes (`wsreview/policy.go` recognizer), so its old semantics
    apply. No fallback-to-`require` refusal path exists, because no novel
    string is ever stored.
  - Unset config: each binary uses its own builtin default. An old binary
    still gates by default; this is not a downgrade promise, as stated above.
  - Config reset and every override scope reuse the existing resolver and map
    writers unchanged; no migration or reconstruction.
  - Merge result: the handoff is one additional element in the existing
    `diagnostics` array (see A2), using the existing `advisory`
    classification already emitted by `watermark_override_unused`. No new
    JSON field; legacy callers keep working, so T0 under Tools and Protocol
    Mapping.
  `nudge` reuse over a new enum value (e.g. `sweep`): a new value is refused
  by old servers' tune validation and falls back to `require` refusal in old
  readers, i.e. T3, which the owner has not approved. Reuse over a
  string-less builtin sentinel or a second boolean key: a sentinel has no
  displayable enum default, and a new key is refused by old tune writers,
  so both add surface without a compatibility gain.
  Uncertainty: projects that explicitly chose `nudge` for advisory-only
  behavior now receive the sweep handoff; `off` remains their opt-out.

- **A2 [technical] — Post-landing handoff, one in-flight sweep per track with
  a stateless re-check, lead-landed stamps, and a server-side ordering guard.**
  - *Trigger.* In `nudge` mode, after `git.merge` lands on the resolved
    review track (`status: merged`), it evaluates
    `CheckpointStatusAtCommit` pinned at the landed `result.Commit`, reading
    the ledger blob at that commit (prior decision
    `261201-feat-review-watermark-require-gate`). The crossing merge is
    therefore counted. When due and the frontier head ⊑ the landed commit,
    it appends one `advisory` diagnostic with code `review_watermark_sweep`.
    Its `reason` carries the counts, and its `resolution` names the exact
    range `<frontier head>..<landed commit>` as full SHAs plus the
    immediate-sweep instruction. When due but the frontier head is not an
    ancestor of the landed commit (rewritten or squashed history),
    it appends `review_watermark_diverged` instead. That diagnostic names no
    sweep range, because the guard below would refuse the stamp. It
    proposes the user-approved debt-reset bootstrap, and the lead treats it as an
    A3 stop. Status stays `merged` in both cases. No handoff is emitted on
    failed or conflicted merges, unlanded SHAs, non-review-track or release
    targets, `off`, or explicit `require`. Explicit `require` keeps its
    pre-merge `review_watermark` refusal. Missing-baseline handling is
    unchanged: no frontier means the existing baseline advisory, never an
    automatic bootstrap.
  - *Mode selection* reuses existing orchestration state; no new config key.
    Parallel snapshot mode applies when the lead is running the parallel
    route or the persisted parallel-worktree mode is active
    (`wsstate/parallel_worktree.go`). Otherwise serial mode applies.
  - *Serial.* On a handoff, before the next review-track merge or commit,
    the lead runs the existing range review with the handed-off range;
    its head equals the single checkout's HEAD. The handler stamps on the
    track as today, and the lead commits the stamp. Later merges are not
    refused; they run after the sweep. While the sweep runs, the lead records
    it on the whiteboard (range, mode, start) so the paused merges are visible.
    That record is not a call_user escalation (A3).
  - *Parallel.* The lead calls `worktree.acquire(base: <landed commit SHA>,
    profile: "full", target_branch: <fresh scratch branch naming the
    SHA>)`. Acquisition without `target_branch` needs an unused local branch
    and cannot detach (`mcp/worktree_provisioning.go:369-403,652-700`).
    The lead verifies that the lease's `head` equals the SHA; a mismatch is a
    launch failure (A3). Then it dispatches `review-handler` in that worktree
    with a new task-block field `Stamp: return`; the default, `Stamp: track`,
    is today's behavior. In `return` mode the handler runs reviewers and the
    declared suite at the pinned SHA under the existing clean-HEAD proof. It
    applies every existing grading, coverage, suite, block-ref, and
    cleared-prefix rule, but calls no `review.stamp`. Instead it reports the
    ordered stamp lines it would have written. Review-track merges continue
    meanwhile. The lead records the in-flight sweep on the whiteboard, as in
    serial mode.
  - *One in-flight sweep, stateless re-check.* At most one official immediate
    sweep runs per review track. Handoffs that arrive while one is in flight
    launch nothing, and the lead keeps no pending record of them. They are
    always due against the not-yet-advanced frontier. A stop on a range that
    is still due (`fix`, `judgment`, `block`, `ask-user`, stall, or a stamp
    or commit refusal) keeps holding the in-flight slot until the user
    resolves it. Until then handoffs and re-checks launch nothing, and the
    resumed sweep follows the existing Re-review rule: prior findings
    artifact, prior reviewed SHA, original base, and head extended through
    repairs. After every immediate-sweep stamp commit, and after a stop the
    user has resolved without a pending re-review (for example, a fixed
    launch failure), the lead re-checks once with `review.marker`. Its text output gains the
    existing checkpoint advisory line, computed by `CheckpointStatusAt`
    against the committed frontier at the current track tip, whenever that
    advisory is non-empty. The lead launches a new sweep over
    `<new frontier head>..<track tip>` only if that line reports due. So the
    10-merge / 5,000-line cadence is unchanged, and coverage survives
    compaction or restart without saved state. Sweeps never overlap, so a
    late completion cannot regress the frontier.
  - *Release gate.* A `lead-review` release-gate review requested by
    `lead-ship` while an immediate sweep is in flight waits for that sweep to
    stamp or stop. It then reviews from the resulting frontier. The gate's
    range would otherwise supersede the snapshot and turn its stamp into a
    needless guard refusal. The wait is shown by the in-flight whiteboard
    record and reported in the ship flow's reply to the user.
  - *Stamp landing.* The lead, in its track checkout, appends the returned
    lines via `review.stamp` with the pinned full SHAs, then `git.commit`s
    the ledger on the current track tip. Appending to the current file keeps
    intervening ledger lines. Coverage ends at the snapshot SHA, so later
    merges remain uncovered at the release gate. The pooled checkout is
    released, and the scratch branch is deleted only after release.
  - *Ordering guard in `review.stamp`.* ⊑ means ancestor-or-equal and ⊏
    strict ancestor, using local objects only; an inspection failure refuses
    a clearing stamp. The frontier is the checkout's ledger frontier.
    - Exact duplicate: an append whose `base`, `head`, `verdict`, and `ref`
      equal any existing ledger entry is an idempotent success that writes
      nothing. A retry after a lost report or a refused ledger commit,
      including a cleared-prefix `pass` plus `block` pair, therefore
      re-stamps harmlessly, and the lead then commits.
    - `pass`/`concern`: refused unless `head` ⊑ track HEAD and, when a
      frontier exists, `base` ⊑ `frontier.head` ⊏ `head`.
    - `bootstrap`: refused unless `head` ⊑ track HEAD; also refused when
      `head` ⊏ `frontier.head`, which would regress the frontier. Diverged
      or unrelated heads stay allowed, because a user-approved bootstrap is the
      recovery for rewritten history and for re-pinning.
    - `block`/`routed`: shape-only validation, unchanged; they never move the
      frontier.
    - Every refusal names the recovery: re-run the sweep from the current
      frontier, or a user-approved debt-reset bootstrap.
    These shapes are deliberately refused before any write: superseded
    (`frontier.head` ⊒ `head`, non-duplicate), gapped (`base` ⋢
    `frontier.head`), diverged clearing stamps, and heads off the track.
    This ledger has examples of each kind: a user-approved re-pin left a gap
    (`a206b62..21806a7: pass`, 12cb6b70ce), and a branch-review stamp landed
    off the frontier's line (`a4aa285..9dea6aa: pass`, f04031c017). The first
    now needs a bootstrap; the second is the misuse the guard exists to stop.
    Flows unaffected by the guard: handler range sweeps including
    cleared-prefix bisection, head-extending retries, block-then-accept,
    and release-gate stamps written by `lead-review` in release-gate mode.
    Debt-reset bootstrap at the target tip is accepted. `review.marker(bootstrap: true)`,
    which `lead-ship` uses for its baseline (`lead-ship` itself calls no
    `review.stamp`), goes through `wsreview.BootstrapWith` and bypasses
    the guard.
    Directional grade: ledger grammar, `review.stamp` arguments, and
    `review.marker` arguments are unchanged. Old and new servers read each
    other's ledgers identically (T0). The guard is a new-server-only
    tightening independent of version mixing: an agent sending a refused
    shape to a new server gets a refusal naming the recovery, and an old
    server keeps accepting it. The `review.marker` advisory line is additive
    text only; JSON output is unchanged (T0).
  Guard over playbook-only checks: correctness risk is high, and the guard
  is deterministic for every caller. Stateless re-check over coalescing
  pending handoffs: coalescing chains full sweeps regardless of thresholds
  and loses coverage on compaction. One in-flight sweep over concurrent
  snapshot sweeps: concurrency needs out-of-order frontier handling, and
  owner approval excludes a new scheduler. Lead-landed stamps over a second
  checkout on the track: Git forbids checking out one branch twice, and a
  pooled checkout on the track would freeze or race the live track.

- **A3 [technical] — Terminal signals plus one bounded stall alert; the
  top-level lead escalates via both surfaces and reports any surface that
  fails.**
  A sweep or merge is *stopped* on any of these observable signals:
  - launch failure: `worktree.acquire` error, pool exhaustion, a lease-head
    mismatch, or a refused spawn;
  - a handler outcome other than `clear`: `fix`, `judgment`, `ask-user`,
    or `blocked`, including a suite failure, `not-run`, runner timeout or
    cancellation, or a coverage gap;
  - handler loss: a turn ended without a well-formed report, or the child
    found inactive without a report, including on a host restore;
  - a `review.stamp` or `git.commit` refusal;
  - a `review_watermark_diverged` handoff;
  - any `git.merge` result other than `merged`;
  - a *stall*, as follows.
  Stall detection reuses the existing deadline wake: the lead launches the
  handler, serial or parallel, through `agent.spawn_batch(collect: true,
  timeout_sec: 7200)`. If the collection releases without the handler's
  terminal report, the sweep is stalled. This is an alert, not a
  cancellation: the handler keeps running, and its later report is still
  processed. A user reply can grant one more bound of the same length.
  The collection deadline lives in daemon memory. When a host restore finds
  an immediate sweep in flight with a live handler, the lead treats it as a
  stall stop, because the bound did not survive. On a capability miss (no
  `agent.spawn_batch`), the lead uses the existing bundled launch and, at
  launch, performs the full escalation below (`whiteboard.update` AND
  `session.call_user`). It states that this sweep has no stall bound and
  hands the stall check to the user. This escalation does not hold the
  launch; it uses the same surface-failure fallback. Shipped text stays
  host-neutral.
  7200 s covers this repository's declared full suite (unfiltered
  `-race` runs take up to 60 min) plus reviewers. The value is a shipped
  default in lead text, with no config key.
  Not stops: a queued in-flight handoff (A2); a serial merge sequenced
  after its sweep; a release gate waiting on an in-flight sweep. Each of
  these is visible through the in-flight whiteboard record instead.
  Ownership: handlers and workers report to their lead; only the top-level
  lead escalates, since `session.call_user` requires a top-level lead
  (`mcp/session_call_user.go:43-48`). On every stop the lead records the
  state, reason, and range or stem with `whiteboard.update` AND calls
  `session.call_user` (`urgency: "normal"`), then resumes on the user's reply.
  If either surface is absent from discovery or its call fails, the lead
  still performs the other. Its user-facing turn-end message then states
  the stop, the reason, and which surface failed with the error. Agenda or
  notes never count as escalation, and the lead never continues as if
  escalated. Discovery does not guarantee delivery: connection allowlists
  can remove tools, and call_user needs a usable alert host
  (`server_inventory.go:594-608`, `session_call_user.go:115-146`).
  Collection timeout over a new watchdog or scheduler: it is an existing
  wake facility, and it needs no polling and no new state. A fixed shipped
  default over a new config key: no knob is approved, and extending the
  bound by user reply covers slow suites.

## Verified Source Surface and Prior Art

Paths here are repository-relative; the implementation worker must map all
callers and non-call readers before changing shared symbols.

| Surface | Verified evidence and implication |
|---|---|
| Current merge refusal and landing | `agents-plugin-tool/internal/mcp/git_merge.go:26-54` defines diagnostic/result JSON; `:134-152` creates `must_resolve` and `status: policy_blocked`; `:346-348` emits `review_watermark` before merging; `:445-461` lands and captures `result.Commit`, then `status: merged`. |
| Require recovery routes | `agents-plugin-tool/internal/mcp/git_merge_watermark.go:20-38` inspects committed target debt only for `require`, then offers sweep + stamp, approved bootstrap debt reset, or approved pinned single-merge override. Preserve explicit-require behavior and release acknowledgement separation. |
| Policy and metrics | `agents-plugin-tool/internal/wsconfig/scope.go:250-252,430-432`: `review.watermark_mode`, `review.watermark_merges`, `review.watermark_lines`, project default scope. `agents-plugin-tool/internal/wsreview/config.go:18-21`: 10 / 5,000 defaults. `policy.go:28-46` resolves threshold precedence; `checkpoint_status.go:137-174` handles legacy and metric thresholds. No threshold recalibration is approved. |
| Read-only advisories | `agents-plugin-tool/internal/wsreview/checkpoint.go:28-50,61-71` is fail-open and never launches reviews or bootstraps. `checkpoint_status.go:178-187` currently rewrites require-mode advice into refusal text. `agents-plugin-tool/internal/mcp/review_watermark.go:9-12` resolves effective policy. |
| Manual/checkpoint injection | `agents-plugin-tool/internal/mcp/session_state.go:1127-1131` contains the generic handleEnter checkpoint banner (no production callers found by bounded handleEnter search in internal/mcp); `:1202-1208` emits the text-only route.resolve_implement advisory (JSON returns earlier at `:1198-1200`); `server_dispatch_tickets_playbook.go:219-221` emits the ticket-close nudge. `agents-plugin-tool/internal/mcp/workflow_manual_render.go:287-295` prepends the watermark banner; `workflow_manual.go:378` tells parallel waves to stop on refusal. `review_watermark_checkpoint_test.go:537-543` identifies parity across active emitters, including ticket close and implementation routing. Replace stale default refusal instructions consistently. |
| Registry and manifests | `agents-plugin-tool/internal/mcp/config_registry_lookup.go:103-108` registers `reviewWatermarkKeys`; the declaration is in `review_watermark_config.go`, not a fabricated row in `config_registry.go`. `agents-plugin-wsflow/config-manifest.json:1-6` is the Claude adapter namespace, not the owner of this core review key. Do not add the core key there mechanically. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json:13` exposes its existing review choice row. |
| Actual review/run playbooks | `agents-plugin-wsflow/rsrc/lead-review/lead-review.md:1-4` includes `review-section`; `rsrc/lead-run/lead-run.md:1-5` includes `run-section`. Actual behavior is in `agents-plugin-wsflow/rsrc/review-section.md:14-29` and `rsrc/run-section.md:29,38-42`. Thin skill shims remain under `agents-plugin-wsflow/skills/lead-review/`, `lead-run/`, `lead-ship/`, and `lead-workflow-manual/`. |
| Snapshot conflict to resolve | `agents-plugin-wsflow/rsrc/review-section.md:14-18` currently resets the reviewed head to track HEAD and forbids track commits during review. `rsrc/review-handler/review-handler.md:57-80` requires a clean checkout and suite SHA proof; `:95` requires track-only sweeps/stamps. Parallel inspection must be isolated while preserving stamp authority and suite proof. |
| Ledger frontier ordering | `agents-plugin-tool/internal/wsreview/ledger.go:124-153` selects the last physical clearing entry (`pass`, `concern`, `bootstrap`), not the greatest descendant SHA. Out-of-order snapshot completions must not regress or falsely advance the frontier. |
| Shared Git/escalation guidance | `agents-plugin-wsflow/rsrc/lead-workflow-manual/lead-workflow-manual.md:131` documents `session.call_user`; `:147` currently mandates refusal recovery. Update generic guidance and applicable review/run/ship stops together. |
| Release gate | `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md:50-76` reads the marker, handles missing baseline by user choice, reviews uncovered range, and limits stamp movement. Preserve these semantics. |

## Constraints

Matching Implementation Conventions rows for the anticipated implementation
surface:

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/config-settings-ui.md` (declared for `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/mcp/config_registry_lookup.go`, `agents-plugin-tool/internal/mcp/config_tuning_catalog.go`, `agents-plugin-tool/internal/mcp/computer_use_config.go`, `agents-plugin-wsflow/config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`, `agents-plugin-wsflow/dashboard-config-manifest.json`, `agents-plugin-tool/internal/wsdashboard/config_routes.go`, `agents-plugin-tool/internal/wsdashboard/config_proposals.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/generated/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

- Use downstream Review Policy hooks and namespace templates in shipped text.
  These repository evidence citations and owner decision IDs stay in this ticket.
- Keep threshold precedence, exclusions, missing-baseline handling, local-only
  object inspection, and explicit bootstrap approval unless an independently
  approved change supersedes them. Watermark relief does not waive merge
  conflicts, ordinary Git safety, release gates, or explicit `require`.
- Preserve full range-review coverage and declared full-suite proof at the
  exact snapshot SHA. A stalled or failed suite never earns a clearing stamp.
- No daemon-native Patrol, perf tuning, emergency hotfix edits, new dashboard
  UI, or new generic scheduling system is authorized. Reuse pooled worktree
  and lead/handler facilities; do not prescribe a new persistence store.
- Add no new config key, enum value, MCP tool, tool argument, or JSON result
  field (A1, A2). The only additive contracts are the `review_watermark_sweep`
  and `review_watermark_diverged` diagnostic codes, the `review-handler`
  `Stamp:` task-block field, the `review.marker` text advisory line, and the
  `review.stamp` ordering guard (refusals plus exact-duplicate no-op).

## Prior Decisions

- 261211-feat-delegate-inline-spawn-and-verification-tempo (2026-12-11, commit): "Every clearing stamp requires complete reviewer coverage and a passing suite at its end SHA." — bearing: constrains
- 081ebb2b03 (2026-12-09, commit): "Review-handler stamps directly instead of bootstrapping an empty ledger, preserves spawn/render credential ownership, pins range SHAs before inspection" — bearing: constrains
- 38a3e3c40 (2026-12-09, commit): "Rejected re-expanding XML tag tables, whiteboard.query parameter dumps, legacy daemon fallback prose, or repeated section boilerplate" — bearing: constrains
- 261201-feat-review-watermark-require-gate (2026-12-01, commit): "Read the ledger blob at the inspected target OID so stale or uncommitted worktree stamps cannot bypass the gate." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | MCP merge/config/manual emitters, wsreview policy, shared review/run/ship resources |
| scope.surface | cross-module | Merge completion -> lead orchestration -> isolated suite/review -> track ledger |
| scope.new_public_symbol | no | A1/A2: no new MCP tool, argument, config key, or enum value; helpers stay package-internal |
| scope.new_type_contract | yes | A2 additive contracts: `review_watermark_sweep` / `review_watermark_diverged` diagnostic codes, `review-handler` `Stamp: track \| return` task-block field, `review.marker` text advisory line, `review.stamp` ordering guard |
| scope.test_surface | existing | git_merge_watermark_test.go, review_watermark_config_test.go, review_watermark_checkpoint_test.go, review_stamp_track_guard_test.go, wsreview policy/ledger tests; extend affected playbook contracts |
| complexity.reuse_points | confirmed | wsreview/checkpoint_status.go:88-101; mcp/git_merge.go:454-461; mcp/worktree_provisioning.go:652-700; rsrc/review-handler/review-handler.md:57-95; server_dispatch_tickets_playbook.go:288-303 |
| complexity.side_effect_risk | high | Parallel snapshot completion and latest-clearing ledger ordering can incorrectly clear newer changes |
| risk.correctness | high | Preserve immediate crossing trigger, exact SHA proof, unblocked later merges and safe stamp landing |
| risk.fit | high | Existing review prose freezes live track; default and explicit require must remain distinct |
| risk.test | high | Need deterministic merge-during-review, suite and stamp-ordering integration coverage |
| risk.security_or_contract | high | Default flip and stamp-guard tightening touch the release-gated ledger; A1/A2 grade all directional paths T0, which the mixed-version tests must prove |

## Phases

### Phase 1: Deliver Non-Blocking Immediate Sweeps and Visible Stops in Both Modes

One end-to-end behavior slice; configuration, merge completion, review isolation,
stamp landing and shipped lead instructions must agree before landing
(Decisions A1–A3). No intermediate merge may advertise the new default while
providing only an advisory or a broken parallel sweep.

- Flip the builtin default and the unrecognized-value fallback to `nudge`,
  and redefine `nudge` as the non-blocking immediate-sweep mode (A1).
  Preserve explicit `require` and its diagnostic recovery. Keep config
  catalog/help/locales and generated assets consistent with the declaration
  change, without adding unrelated adapter fields.
- In `nudge` mode, evaluate the watermark at the landed commit and append
  the `review_watermark_sweep` advisory with the pinned range, or
  `review_watermark_diverged` when the frontier is not an ancestor of the
  landed commit (A2 Trigger). Add the checkpoint advisory line to
  `review.marker` text output (A2 re-check).
  Update every active checkpoint emitter (manual banner, ticket close, route
  resolution, `checkpoint_status.go` nudge text) so default-mode text
  instructs an immediate sweep and never claims merges are refused.
  Require-mode refusal text stays as is.
- Adapt `review-section`, `run-section`, the workflow manual's `### Git`
  and parallel-wave guidance, and `review-handler` (`Stamp: return`) to A2's
  serial/parallel modes, the in-flight whiteboard record, the one-in-flight
  rule with a stateless `review.marker` re-check, lead-landed stamps, and
  pooled-checkout cleanup. Snapshot reviewers and the declared suite inspect
  the same SHA. Later unreviewed changes remain uncovered at the release
  gate. Keep explicit bootstrap decisions and existing verdict/disposition
  rules. In release-gate mode, `lead-review` waits for an in-flight sweep
  (A2 Release gate); `lead-ship`'s own marker and bootstrap semantics are
  unchanged.
- Add the `review.stamp` ordering guard with exact-duplicate idempotency and
  recovery-naming refusals (A2).
- Add A3's stop list, the `agent.spawn_batch(collect: true, timeout_sec:
  7200)` stall alert, and mandatory `whiteboard.update` plus
  `session.call_user` escalation with the surface-failure fallback to the
  shipped review/run/manual stops. Keep downstream text generic and
  host-neutral.

**Verification and acceptance boundary**

1. Config tests cover the unset default (`nudge`), explicit `require`, `nudge`,
   and `off`, reset, override precedence across scopes, a nil lookup, and an
   unrecognized stored value (falls back to `nudge`). Also cover the tune path
   accepting only the three existing values. The Result cites the final
   directional grade from A1.
2. Merge integration tests cover below threshold, exact crossing by the landed
   merge, already-due debt, merge-count OR line threshold, legacy-only config,
   exclusions, missing baseline, `off`, and non-review-track and release targets.
   Default due merges return `merged` with exactly one
   `review_watermark_sweep` advisory whose range ends at `result.Commit`;
   a diverged frontier yields `review_watermark_diverged` with no range.
   `review.marker` text carries the advisory line exactly when the checkpoint
   is due or warns, and its JSON output is unchanged.
   Explicit require still returns its existing policy refusal. Conflicted or
   failed merges carry no handoff.
3. Serial fixture proves merge then dispatch ordering. Parallel fixture holds
   a snapshot review in progress, lands another merge, proves reviewers AND
   declared suite still use the crossing SHA, then lands the stamp on the track
   without covering the later merge. Cover handoffs arriving in flight (no
   second launch). After the stamp, the re-check launches nothing while the
   remaining debt is below threshold, and launches exactly one sweep from the
   new frontier when it is due. A handoff or re-check after a `fix` stop
   launches nothing until the user resolves it, and the resumed sweep keeps
   the original base. Also cover a lease whose head mismatches,
   release-then-branch-delete cleanup, and a release-gate review waiting on
   an in-flight sweep. Verify that `agent.spawn_batch` collection release on
   `timeout_sec` wakes the lead without the handler's report (stall alert),
   and that a later report is still processed. Also verify the restore-time
   stall stop and the no-`spawn_batch` launch-time escalation on both
   surfaces. Do not infer unblocked
   progress from a short sleep.
4. Stamp tests preserve detached/feature-branch refusal, append-only grammar,
   committed-track frontier authority, and block-without-frontier-advance.
   Guard tests accept: the first-ever stamp, a contiguous advance, prefix
   bisection (`base..cut` pass plus full-range block), a head-extending retry,
   block-then-accept, a release-gate-mode `lead-review` stamp, debt-reset
   bootstrap, a diverged-head bootstrap, and an exact duplicate of any
   existing entry, including a re-run prefix pair (no-op, no write). `review.marker(bootstrap: true)` bypasses the
   guard. Guard tests refuse, each naming a recovery: a non-duplicate
   superseded head (`frontier.head` ⊒ `head`), a gap (`base` ⋢
   `frontier.head`), a diverged clearing stamp, a head off track HEAD, a
   frontier-regressing bootstrap (`head` ⊏ `frontier.head`), and an
   unresolvable object. `block`/`routed` stay shape-only.
   Reviewers or suite failure cannot produce pass/concern; missing block-ticket
   refs and unavailable suites remain visible stops.
5. Playbook/renderer contracts cover default and explicit-require guidance
   parity across active checkpoint emitters, serial/parallel review handoff,
   and both mandatory escalation actions for every A3 stop, including the
   single-surface-failure fallback.
   Fresh-reader audit changed shipped prose per skill-authoring. Verify unchanged
   release-gate behavior with later unreviewed merges and failed snapshot review.
6. Run touched subsystem suites once and a fast project compile/typecheck
   where applicable. Routine Go checks run via
   `ws/exec.locked(profile: "w5090", sync_dirs: [...], sync_mode: "incremental")`,
   with required manuals/plugin assets synced per worker policy; no local routine
   Go tests. Use event-driven fixtures per testing.md. For resource changes run
   package contracts, regenerate affected manifests/assets, and check drift.
   Full review-sweep validation follows the downstream declared full-suite;
   this repository's declaration is `ai-docs/manuals/testing.md`.
   Record command exits, warnings, skips, tested SHA, and omissions in Result.

### Result (910612ad66) - 2026-12-12

Commits `0bb960cc97..910612ad66` on `impl/develop/floss-mule-blast`.

**Landed:**
- **Default flip (A1, `047d4466d2`):** the builtin default and unrecognized-value fallback of `review.watermark_mode` are now `nudge` (`wsreview/policy.go`, `mcp/review_watermark_config.go`, 11 `wsi18n` tables, `dashboard-onboarding-advanced.js`). `nudge` now means the non-blocking immediate sweep. Explicit `require` keeps its refusal and recovery text byte-identical. No new enum value, config key, argument, or JSON field.
- **Merge handoff and re-check (A2, `047d4466d2`, `910612ad66`):** after a non-release review-track merge sets `merged`, `git.merge` appends one advisory: `review_watermark_sweep` with the pinned `<frontier>..<landed commit>` range, or `review_watermark_diverged` when the frontier is not a local ancestor of the landed commit (`mcp/git_merge_watermark.go`, `wsreview/ancestry.go`). Status stays `merged`. `review.marker` text gains a `review-watermark:` line computed against the committed frontier at the track tip; JSON is unchanged. Every checkpoint emitter's nudge text now reads "run an immediate range sweep unless one is already in flight on this track".
- **Stamp ordering guard (A2, `b09eb2f175`, `910612ad66`):** `wsreview.CheckStampOrder` runs after the branch guard and shape validation, before any append. An exact duplicate of any entry is an idempotent no-op. Clearing stamps that are off-track, superseded, diverged, gapped, frontier-regressing bootstraps, or name an unresolvable object are refused with "nothing written", a shape-specific recovery hint, and the shared user-approved debt-reset bootstrap call. `block`/`routed` stay shape-only; `review.marker(bootstrap: true)` bypasses the guard.
- **Shipped prose (A2/A3, `0bbb609fbe`, `bf67979373`, `5caf10a762`):**
  - `review-section` `### Immediate sweep`: serial and parallel (pooled-worktree snapshot with head verification and `Stamp: return`) modes; lead-landed stamps; release, then scratch-branch delete; one in-flight slot whose record is cleared on stamp or resolution, with an agenda fallback; stateless re-check; the release-gate wait and after-stop replacement.
  - Stall launch via `agent.spawn_batch(collect: true, timeout_sec: 7200)` sits in a hosted-only block; without `spawn_batch`, the lead escalates at launch.
  - `review-handler`: `Stamp: track | return` and ordered `stamps:` lines.
  - `lead-workflow-manual`: `### User alerts and alarms` stop list, mandatory `whiteboard.update` plus `session.call_user` with the surface-failure fallback, and `### Git`.
  - Also `run-section`, `lead-ship`, and `review-config`.
- **Collection stall wake (`5fcb24d3bf`):** fixed a defect the new fixtures exposed. A collected `agent.spawn_batch` whose `timeout_sec` elapsed with no member report never woke the parent. Timeout release now always wakes the parent (conversation or lead route) with a notice naming the outstanding members, and later reports still deliver.
- **Tests (`75646fa127`, `285f4901d7`, `910612ad66`):**
  - Config: `TestReviewWatermarkSettings`, `TestReviewWatermarkConfigScopePrecedenceAndReset`, `TestResolveWatermarkModeFallback`.
  - Merge: `TestWatermarkLandedMergeHandoffMatrix`, `TestWatermarkMergeBoundariesAndModes`.
  - Marker: `TestReviewMarkerWatermarkTextAndJSON`, `TestReviewMarkerWatermarkUsesCommittedTrackTip`.
  - Guard: `TestReviewStampOrdering`, `TestCheckStampOrderInspectionFailureAndDuplicate`, `TestIsAncestorLocal`.
  - Flow: `TestWatermarkSweepFlow` (serial; parallel snapshot with a clean pinned checkout; blocked snapshot), `TestWatermarkSweepLeaseHeadMismatch`, `TestWatermarkSweepFlowStampSafety` (late superseded stamp, resumed gap, exact duplicate).
  - Stall: `collection_stall_report_test.go` (3 tests).
  - Prose contracts: `agents-plugin-wsflow/tests/test_review_watermark_contracts.py`.
  - Regenerated harness goldens, manifest, and package assets.

**Directional grade (A1):** T0. Ledger grammar, `review.stamp`/`review.marker` arguments and JSON, and the stored `review.watermark_mode` values are unchanged; the default flip adds no stored or wire value (pinned by `TestReviewWatermarkSettings`, `TestReviewWatermarkConfigScopePrecedenceAndReset`, `TestResolveWatermarkModeFallback`). The stamp guard is a new-server-only tightening, and the marker line is additive text.

**Verification (w5090, tested SHA `910612ad66`):**
- Frontend build, `generate-package-assets.py --check`, `go build ./...`, and `go vet` (wsreview, mcp, wsagent, wsi18n, wsdashboard, wsrsrc) all exited 0.
- `go test ./internal/{wsreview,mcp,wsagent,wsi18n,wsdashboard,wsrsrc} -count=1 -timeout=60m` exited 1. wsreview, wsi18n, and wsrsrc passed. The failures are all outside this change's inputs:
  - mcp `TestToolCatalogTiersAndBudget/realistic_lead_and_worker_budgets`: the full lead catalog is 30011 bytes, over the 30000 limit; no tool description or registry file changed in the range.
  - wsagent `TestCommonCodeHasNoHarnessNameBranch`: `spawn_live.go` has 5 `pi:` occurrences against an allowlist of 4; it also fails at base.
  - wsdashboard `TestAuditLiveRingCutAndStaleCursors`, `TestAuditCaptureKeepsUpDuringALongSearch`, `TestAuditSessionSeenDoesNotPreloadRings`, and `TestLocksWithoutHistoryPersistsColdCompletions/unopened`: audit and lock code are untouched; the last matches the open wslock process-churn bug.
  - 0 skips and 0 warnings; the 7 "warning" matches are test names.
- `python3 -m unittest discover agents-plugin-wsflow/tests`: 230 run, OK (5 skipped).
- `TestPlaybookPrintAgentlessManualKeepsNativeExploration` failed earlier because the agentless manual carried `/agent.spawn`; `bf67979373` fixed it, and it passes in the run above.
- Omitted: full-repository suites, and `-race` runs beyond the targeted `Collection` race (`-count=5`).

**Review:**
- code-review-lite: 1 Important (orchestration transitions were not driven). `285f4901d7` repaired it with a server-side guard safety net. Launch counts, the stopped slot, and release-wait sequencing remain lead prose, covered by prose contracts, because the owner decided against a server scheduler.
- code-review-performance: clean.
- Fresh-reader audit of the shipped prose: 0 Critical, 5 Important, 10 Minor, all applied in `5caf10a762` and `910612ad66`. The one exception: "official" stays in the config description, which is translated in 11 locale tables.

**Decisions:**
- Each refusal names a shape-specific recovery plus the shared debt-reset bootstrap; a superseded stamp is dropped.
- A ledger frontier with no merge base fails open before `warn`, so no handoff is emitted; the stamp guard still refuses.
- A garbage-collected frontier object makes even a debt-reset `review.stamp` bootstrap refuse as an unresolvable object (inspection-failure rule); `review.marker(bootstrap: true)` still bypasses the guard.


## Resolution (2026-12-12)

Non-blocking immediate review-watermark sweeps (serial/parallel), review.stamp ordering guard, and visible stops landed on impl/develop/floss-mule-blast (0bb960cc97..910612ad66).

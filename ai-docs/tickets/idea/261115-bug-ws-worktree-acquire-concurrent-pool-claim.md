---
title: Concurrent pooled worktree acquires can select the same checkout
related:
  - 260923-bug-worktree-acquire-concurrent-pool-claim
  - 261115-research-ws-concurrent-pool-acquire-selection-race
  - 261114-bug-ws-concurrent-worktree-acquire-pool-collision
  - 261114-bug-ws-parallel-worktree-acquire-reuses-same-pool-entry
---

# Concurrent pooled worktree acquires can select the same checkout

## Background

Observed during dogfooding on 2026-11-15: two independent `worktree.acquire`
requests ran in one parallel tool batch, both using profile `full` and base
`81382b093`, with different existing target branches. One returned a successful
lease for `decree-thinness-strum`; the other failed while switching branches in
that same checkout because its Git `index.lock` already existed. Independent
acquires should not provision or switch the same idle checkout concurrently.

The successful checkout was subsequently verified clean on its intended branch
and original head. A sequential retry of the second request selected another
checkout successfully. No lock was removed, no worker was dispatched into the
contended checkout, and no dirty work was discarded.

## Observed evidence

- First target: `impl/feat/unified-history-task3/flask-churn-crib`; successful
  lease returned `decree-thinness-strum`.
- Second target: `impl/develop/model813-label`; failure named
  `.git/worktrees/decree-thinness-strum/index.lock` and refused `git switch`.
- Read-only status after both calls: the first checkout remained clean at
  `45ed47acccf3d46bce68e66c6adebc611e5723c6` on its intended branch.
- Sequential retry returned `dynasty-gawk-emphatic` for the second branch.

These observations establish overlapping selection, not its locking root cause.

## Consolidated evidence (2026-11-15)

The related tickets describe the same externally observed problem: independent
acquisitions select one idle pool entry and collide at Git's index lock. They
are consolidated here because this recent bug records exact pins, safe recovery
and a regression boundary. No source-level root cause is established.

- `260923-bug-worktree-acquire-concurrent-pool-claim`: on 2026-09-23, three
  simultaneous acquisitions for distinct `impl/develop/*` branches selected
  `registrar-sphinx-duckbill`; one succeeded and two failed at `git switch -c`
  on `index.lock`. Sequential retries selected other idle entries successfully.
- `261114-bug-ws-concurrent-worktree-acquire-pool-collision`: EXEC1's two
  housekeeping requests for existing branches `docs/fullscreen-panel-width-ticket`
  and `docs/session-hire-research-capture` selected `agent-lip-alto`. The first
  failed at `.git/worktrees/agent-lip-alto/index.lock`; the second leased it.
  The failure also suggested an occupied branch, which the lock collision did
  not establish. No lock was removed or foreign checkout released. MAIN owns
  follow-up under owner policy 771; that capture authorized no investigation.
- `261114-bug-ws-parallel-worktree-acquire-reuses-same-pool-entry`: full-profile
  requests from `fix/windows-go` to `fix/windows-go-resumed` and from
  `fix/windows-launcher` to `fix/windows-launcher-resumed` selected
  `/Users/kang-sw/.ws-worktrees/devenv/foe-breath-retying`. The Go request failed
  on its Git admin `index.lock`; the launcher request returned worker key
  `payback-buffing-implosion`. No worker was active there and no implementation
  was lost. A serial Go retry returned `gauze-zookeeper-poise` and key
  `clench-unpledged-gizzard`.
- `261115-research-ws-concurrent-pool-acquire-selection-race`: parent session
  `useable-curvature-immovably` submitted full-profile baseline/candidate calls
  together on 2026-11-15, from bases
  `d0ad8a9f1863e15b2bcc2d5f2d22eb062c920c14` and
  `e124d76e932a015470a20e6f6f5339459beca700`, with distinct target branches.
  Baseline failed on the Git admin `index.lock` at the candidate's successfully
  returned path. A serial baseline retry succeeded elsewhere; no lock was
  removed or process signaled. The worker was instructed to check exact clean
  pins. The parent transcript is the evidence pointer, not proof of corruption.

The research capture selected no mechanism or product decision. Its proposal
to inspect pool selection, lease reservation and cross-call synchronization
remains non-authoritative. Open questions include whether reservation is atomic,
whether lock refusal leaves branch/pool state needing reconciliation, and which
deterministic regression distinguishes safe provisioning from same-path
selection. Serial provisioning is an observed caller workaround, not a newly
imposed concurrency restriction; workers can still run in parallel afterward.
Diagnostics should distinguish lock collisions from established branch occupancy.

## Constraints

- Preserve existing leases, dirty work, profile matching and checkout safety.
- Do not remove an unknown Git lock or steal an occupied branch as recovery.
- Investigation and implementation remain unscheduled; this idea records the
  tool surprise, not a selected synchronization mechanism.

## Phases

### Phase 1: Diagnose and prevent overlapping checkout selection

Trace idle-pool selection and lease publication under concurrent acquires.
Ensure independent successful requests cannot provision or switch the same
checkout at once. Add a deterministic concurrent-acquire regression covering
same-profile requests with distinct target branches, plus failure recovery and
existing lease safety. The synchronization mechanism is not yet selected.

---
title: Investigate Pi fork authority for an acquired worktree key
related:
  - 261115-research-ws-pi-fork-acquired-worktree-key-authority-gap
  - 261114-bug-pi-fork-descendant-key-authority-rejected
---

# Investigate Pi fork authority for an acquired worktree key

## Background

During capture of owner decisions 660–665, a Pi lead-like fork acquired a full
worktree and received a worktree-bound worker key. Four `tickets.create_empty`
calls using that returned key were refused by the Pi bridge with
`ws-pi-agent: session key is outside this agent's authority`.

The root lead subsequently used the same returned key successfully for
`git.status` and all four ticket creations in the acquired worktree. No primary
worktree write, authority-check bypass, harness repair, or lifecycle change was
needed. Root-mediated mutation unblocked the capture, but an acquire result
that its caller cannot use was unexpected.

Evidence: root session `specks-snowbound-framing`; fork
`0604ec22-0771-4950-b0d8-57923a22d268`; fork key
`handlebar-stuffed-motor`; acquired key `lasso-judicial-awning`; branch
`docs/settled-common-contracts-660-665`. The fork's intermediate reports and
root tool results preserve the denial and successful root-mediated operations.
These are historical identifiers, not credentials or reusable authority.

## Consolidated evidence (2026-11-15)

This bug remains the acquired-worktree-key survivor because it preserves the
root/fork comparison and authority constraints. The research ticket records the
same acquisition-success/returned-key-refusal problem, not a separate decision.

- `261115-research-ws-pi-fork-acquired-worktree-key-authority-gap`: fork
  `48a00fc7-855a-4b33-af83-1639e2d2887d` reported successful housekeeping
  acquisition followed by `tickets.create_empty` refusal with
  `session key is outside this agent's authority`. This is a reported result,
  not an independent bridge audit. No ticket was created; the fork released
  the clean lease and obeyed the parent's instruction not to bypass creation
  or write the shared root. Parent session `useable-curvature-immovably`
  subsequently acquired a root-owned housekeeping lease and successfully
  created the capture with its returned key on 2026-11-15. The parent
  transcript and intermediate fork report hold the evidence; local paths and
  ephemeral keys are not reproduction requirements.
- Additional recurrence supplied by the approved owner-(1051) deduplication
  plan: fork key `purr-axis-rinse` acquired housekeeping key
  `sensation-enzyme-plenty`, then `git.status` with the returned key was
  refused as outside its authority. The fork ceased before edits and released
  the unchanged checkout by path using its own key. The replacement received
  a lead-acquired root and render-minted root-bound child identity. This
  supplied record extends the acquired-key symptom to a read-only operation;
  it is not a new reproduction or authority-expansion approval.

The absorbed research selected no mechanism and confirmed no decisions. Its
proposal to inspect lineage, worker-key ownership and bridge authorization
remains non-authoritative. Open questions remain whether forks are intended to
use their acquired keys, whether lineage/admission or a documented boundary
explains refusal, and whether an intentional boundary should reject unsupported
provisioning earlier or document a root-owned handoff. Blind retries and
bypassing required primitives were not used as recovery.

`261114-bug-pi-fork-descendant-key-authority-rejected` remains separately open:
it records explicit `ferrule` minting, not worktree acquisition, followed by
three rejected read-only operations. A shared authority symptom does not prove
the same admission path or cause; retain its own caller-contract investigation
and cross-link it rather than treating that distinct provisioning path as a
confirmed duplicate. Neither capture establishes a security defect.

## Constraints

- This is a captured investigation, not approval to relax session authority.
- Preserve primary-worktree isolation and existing scope checks.
- Do not conflate this bridge rejection with the separate executor-session-home
  incident. No common cause has been established.
- No compatibility tier is settled: identify any cross-version surface and
  obtain the required approval before choosing a change.

## Phases

### Phase 1: Reconcile acquisition and bridge authority contracts

Trace how a lead-like fork acquires a worktree, how the returned key is admitted
by the Pi bridge, and which caller is intended to own subsequent operations.
Determine whether the defect is missing supported key registration, an
incorrect advertised workflow, or another cause. Propose the smallest supported
correction with regression coverage for root, fork, ordinary child, and rejected
unrelated keys. Do not select an authority-expanding mechanism without explicit
approval. Root-mediated operations are the observed workaround, not a settled
permanent design.

---
title: "tickets.query 고스트 리스 로컬 ref 점검 및 git.merge 리스 자동 해제"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 639992cefe229393
sage-review-completeness-reviewed: 639992cefe229393
completed: 2026-12-10
---

# Batched local ref staleness in tickets.query and post-merge lease release in git.merge

## Background

During `ready/` backlog triage on 2026-12-10, `ws/tickets.query` reported 19–24-day-old deleted or already-merged branches (e.g., `impl/develop/permission-p3-codex`, `impl/track/playbook/utter-crepe-ecard`, `impl/develop/stark-fled-ninth`) as `phase: "active"` with no staleness or branch-existence signal. Root cause verified in source:

1. `agents-plugin-tool/internal/mcp/git_merge*.go` has zero `wsindex` hooks; merging and deleting a ticket's `impl/*` branch is not an ownership-index event, so multi-phase tickets remaining in `ready/` keep `phase: "active"` indefinitely.
2. `Applier.Maintain` (`agents-plugin-tool/internal/wsindex/apply.go:363-400`) only prunes closed origin stems (`:367-371`) and explicitly skips leased entries during 30-day GC (`:382`).
3. `ticket_index_view.go:124-157` copies `lease.Phase` and `lease.Impl.Branch` verbatim without checking whether the branch ref exists.
4. `result_present` / `unresolved_phases` (`agents-plugin-tool/internal/wsdoc/tickets.go:632-658`) parse only the local board checkout and do not inspect unmerged `impl/*` branches, while `ticket-selector.md:36-39` does not explicitly state this boundary.

## Decisions

- `(3468)` [confirmed]: Combine **Option 1** (display-time batched local ref existence check in `ws/tickets.query` with optional T0 fields) and **Option 3** (best-effort post-merge `indexPiggyback` lease release in `ws/git.merge`), plus clarify in `agents-plugin-wsflow/rsrc/ticket-selector/ticket-selector.md` that `result_present` reflects the board checkout rather than unmerged `impl/*` branches.
  - Rejected: Option 3 alone without `tickets.query` staleness detection (leaves pre-existing or externally deleted branches silently showing `phase: "active"`).
  - Rejected: Deferring without a ticket.
  - Rejected: Auto-pruning leased entries in `Applier.Maintain` (Option 2) or `tickets.index_init` (Option 4) in this ticket (mutating/deleting active leases on the write path is T1/T2 territory and out of scope).
  - Rejected: Per-branch network `git ls-remote` inside `ws/tickets.query` (breaks the ~2 s latency budget documented at `wsindex/client.go:16-18`).
- `(3472)` [technical, auto-confirmed]: `git.merge` releases through one branch-guarded CAS write: a `wsindex.WriteOp` (`client.go:495`) whose `Mutate` scans the fresh index it is about to write for every registration whose lease `Impl.Branch` equals the merged source branch and applies an `OpRelease` entry per matching stem through `Applier.Live` (`apply.go:143`), with `Replay`/`Maintain` and a `Prepare` that reuses `LoadContext` (`origin.go:207`) exactly as `Submit` wires them (`client.go:663-685`). It runs once the merge has landed on an `impl/*` source (`isImpl`), independent of the source-branch deletion outcome, and its report lines become `advisory` entries in the merge result's `Diagnostics` (`git_merge.go:26`).
  - Rejected: pre-reading the cached index and then calling `indexPiggyback` per stem - the branch match would be checked against a stale view, so a lease re-acquired on another branch between read and write could be released; `indexPiggyback`/`Submit` cannot express a branch precondition because `Applier.release` checks only ownership (`apply.go:297-312`).
  - Rejected: adding a branch precondition to `Applier.release` / `PendingEntry` - a pending release replayed by an older binary would ignore the guard (not T0).
- `(3473)` [announced, auto-confirmed]: A matching lease held by another owner stays held: the per-stem refusal from `Applier.release` (`apply.go:302-308`) becomes one advisory line naming the stem and holder, the other matching stems are still released in the same write, and no override is used. Citation: the index refuses releasing another owner's lease (`apply.go:302-308`), and lease overrides are reserved for the user's explicit instruction (`apply.go:292-294`); a refusal returned from `Mutate` would abort the whole write, so refusals are collected rather than returned.
- `(3474)` [technical, auto-confirmed]: Origin unreachable (`WriteUnreachable`, `client.go:483`) → no pending-log release is recorded; `git.merge` adds one advisory line stating the post-merge lease release was skipped and that `tickets.release` releases it later. Index-absent project → no line, output byte-identical (as `indexPiggyback`, `ticket_index.go:125-129`). Over recording an offline pending release - the pending log has no branch guard (see 3472), so a replay could release a lease re-acquired on another branch.
- `(3476)` [confirmed]: `impl_branch_exists` and `lease_stale` are computed only for `self`/`local` leases (same clone, where a live impl branch must exist locally); both are omitted for `remote` leases. An impl branch normally exists only in the holder's clone until pushed, so the local scan would falsely flag live other-clone leases. Ghost leases from other clones stay unflagged (and `git.merge` cannot release them, 3473) until a later index-side prune, which this ticket leaves out of scope.
  - Rejected: reporting `impl_branch_exists` alone for `remote` leases (consumers may misread the raw field).
  - Rejected: flagging `remote` leases when the ref is missing and `touched_at` exceeds an age threshold (adds a heuristic and tuning surface).
- `(3475)` [technical, auto-confirmed]: A failed batched ref scan leaves `impl_branch_exists` and `lease_stale` nil (omitted) for every ticket, adds no staleness annotation, and never fails `tickets.query`. Over reporting `impl_branch_exists: false` - a scan failure is no evidence that the branch is gone, and a false stale flag misleads triage.

## Constraints

- **Compatibility tier: T0 (transparent).**
  - `ws/tickets.query` adds optional output fields only (`impl_branch_exists`, `lease_stale` on `TicketOwnership` in `agents-plugin-tool/internal/wsdoc/tickets.go:175-196`, omitted when `impl_branch` is empty or the lease is `remote`-level, 3476) and a concise staleness note in `ownershipLine` (`agents-plugin-tool/internal/mcp/ticket_index_view.go:187-225`). No persisted index schema (`wsindex/record.go:10-13`) changes; legacy callers ignore unknown fields (`ai-docs/manuals/release-compatibility.md:60-62`).
  - `ws/git.merge` post-merge lease release applies standard `OpRelease` effects in one best-effort CAS write (3472) following the `indexPiggyback` pattern (`agents-plugin-tool/internal/mcp/ticket_index.go:130-161`, `wsindex/apply.go:297-312`); no pending-log entry or record field is added, so old binaries read the updated index identically (wire-T0). New `git.merge` diagnostic entries are additive output.
- **Performance (`ai-docs/manuals/performance.md`):**
  - Local-only ref scan in `ws/tickets.query`: run at most **one** batched local git ref query (`git for-each-ref` or `git show-ref` over `refs/heads/` and `refs/remotes/origin/`) per `tickets.query` call, with **zero** network traffic. When no `self`/`local`-level lease in the view has a non-empty `impl_branch` (3476), skip the subprocess completely (0 extra spawns).
  - Do NOT add ref scans to `git.status` (`ReadCached` fast path at `server_dispatch_git_worktree.go:33-35`).
  - Measure before/after `tickets.query` latency per `ai-docs/manuals/performance.md` Rule 7 and record the measurement in `### Result`.
  - `git.merge` gains one bounded origin fetch + CAS push per landed `impl/*` merge when the index is present (bounded by the existing `Write` timeout and attempt cap). Record `git.merge` latency before/after with the index present and with origin unreachable in `### Result`.
- **Safety of `git.merge` lease release:**
  - Best-effort only (matching `indexPiggyback` at `ticket_index.go:125-129`): if the origin index is uninitialized, unreachable, or returns an error, log/report non-fatally and NEVER fail or roll back a succeeded merge.
  - Only release a lease when the ticket's active lease `impl_branch` matches the merged source branch in the fresh index being written (3472); never release an unrelated branch's lease for the same or another ticket, nor another owner's lease (3473).
- **Conventions / Manuals:** `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/skill-authoring.md (declared for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/`)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for `agents-plugin-wsflow/`)
- Convention: ai-docs/manuals/ws-mcp.md (declared for `agents-plugin-tool/internal/mcp/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)

## Prior Decisions

- a27aba509 (2026-09-24, commit): "git.status uses ReadCached, so it never contacts the network. The local worktree path is computed from `git worktree list` and never stored." — bearing: constrains

- 57c930bb7 (2026-09-24, commit): "All validation (stem, track, email, file existence, override reason) runs inside a Prepare hook that fires only once the index is known to be in use." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/ticket_index_view.go, agents-plugin-tool/internal/mcp/git_merge*.go, agents-plugin-tool/internal/wsdoc/tickets.go, agents-plugin-wsflow/rsrc/ticket-selector/ticket-selector.md |
| scope.surface | public-interface | tickets.query ownership JSON gains optional fields; git.merge gains observable lease release |
| scope.new_public_symbol | yes | TicketOwnership.ImplBranchExists and TicketOwnership.LeaseStale are planned exported fields |
| scope.new_type_contract | yes | Optional *bool fields impl_branch_exists and lease_stale on TicketOwnership |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/ticket_index_view_test.go, agents-plugin-tool/internal/mcp/ticket_index_test.go, agents-plugin-tool/internal/mcp/git_merge_test.go |
| complexity.reuse_points | confirmed | indexPiggyback at agents-plugin-tool/internal/mcp/ticket_index.go#L125-L161; ownership at agents-plugin-tool/internal/mcp/ticket_index_view.go#L124-L157; OpRelease at agents-plugin-tool/internal/wsindex/apply.go#L297-L312 |
| complexity.side_effect_risk | high | Post-merge operation mutates origin ownership through one branch-guarded CAS write (3472); nothing is queued in the pending log when origin is unreachable (3474) |
| risk.correctness | high | Branch existence is local evidence only; release must preserve unrelated leases and handle fresh-tip ownership changes |
| risk.fit | moderate | Planned behavior spans merge, ownership presentation, and shipped selector guidance; reuse must preserve owner checks |
| risk.test | high | Requires local/ref-tracking matrix, zero-spawn assertion, offline merge success, and asset parity verification |
| risk.security_or_contract | high | Automatic release changes ownership authority; current OpRelease refuses another owner at agents-plugin-tool/internal/wsindex/apply.go#L302-L308 |

## Phases

### Phase 1: Batched local ref staleness in tickets.query and post-merge lease release in git.merge

Implement display-time local ref staleness detection in `ws/tickets.query`, best-effort post-merge lease release in `ws/git.merge`, and the `ticket-selector.md` boundary clarification.

#### 1. `ws/tickets.query` batched local ref staleness (Option 1)

- **Struct & JSON contract (`agents-plugin-tool/internal/wsdoc/tickets.go`):**
  Extend `TicketOwnership` with two optional pointer/omitted-when-empty fields:
  - `ImplBranchExists *bool` (`json:"impl_branch_exists,omitempty"`)
  - `LeaseStale *bool` (`json:"lease_stale,omitempty"`)
  Literal JSON sketch for a ticket with a non-empty `impl_branch` lease:
  ```json
  {
    "ownership": {
      "level": "self",
      "email": "dev@example.com",
      "track": "develop",
      "phase": "active",
      "touched_at": "2026-11-16T00:00:00Z",
      "impl_branch": "impl/develop/permission-p3-codex",
      "impl_branch_exists": false,
      "lease_stale": true
    }
  }
  ```
  When `impl_branch` is empty (or the ticket is unowned/unknown with no `impl_branch`), or the lease is `remote`-level (3476), both `impl_branch_exists` and `lease_stale` are `nil` and omitted from JSON.
- **Batched ref scan (`agents-plugin-tool/internal/mcp/ticket_index_view.go`):**
  - Only `self`/`local`-level leases take part (3476); `remote`-level leases keep both fields nil regardless of refs.
  - Collect the distinct non-empty `impl_branch` values across the `self`/`local` leases in the view. If none exist, skip the git subprocess completely (0 spawns).
  - Otherwise, execute at most **one** local-only git ref command (`git for-each-ref --format=%(refname) refs/heads/ refs/remotes/origin/` or `git show-ref` over those prefixes, zero network calls) and check whether `refs/heads/<impl_branch>` or `refs/remotes/origin/<impl_branch>` is present.
  - Set `impl_branch_exists = true` if either local or remote-tracking ref exists, `false` otherwise; set `lease_stale = true` when `impl_branch_exists` is `false` (and `false` when `impl_branch_exists` is `true`).
  - If the ref command fails, leave both fields nil for every ticket, add no annotation, and return the query normally (3475).
  - The signal is best-effort local evidence: a remote-tracking ref left behind by an unpruned fetch keeps a remote-deleted branch reading as existing, which errs toward not flagging (consistent with 3475).
- **Text output (`ownershipLine` in `ticket_index_view.go`):**
  - When `o.LeaseStale != nil && *o.LeaseStale`, append a concise staleness annotation (e.g., `stale: impl branch missing locally`) to `ownershipLine`.

#### 2. `ws/git.merge` post-merge `indexPiggyback` lease release (Option 3)

- After the merge lands in `agents-plugin-tool/internal/mcp/git_merge.go`, when the merged source branch is an `impl/*` branch (`isImpl`), and whether or not deleting the source branch succeeds. Place the release right after the merge is recorded as landed on the `isImpl` path, before the `linear_docs` tree/tip-mismatch early return and the `git branch -d|-D` cleanup, so neither cleanup outcome skips it:
  - Open the index for the merge root (`openTicketIndex`); index-absent → do nothing, output unchanged.
  - Resolve the caller with `resolveIndexCaller` from the merge root (the checkout now sits on the merge target, so its track is the target, e.g. `develop` for `impl/develop/<x>`).
  - Issue one `wsindex.WriteOp` (3472): `Prepare` fills the caller's clone id and the closed set via `LoadContext`; `Mutate` iterates the fresh index's registrations, selects every lease whose `Impl.Branch` strictly equals the merged source branch, and applies an `OpRelease` `PendingEntry` per stem through `Applier.Live`. A per-stem refusal (another owner, 3473) is collected as a report line, not returned; other stems are still released.
  - `Write` re-runs `Mutate` on a fresh index clone after each lost CAS push (`client.go:531-623`): reset the collected released/refused lists at the start of every `Mutate` call so only the winning attempt's lines are reported. `LoadContext` takes a `*Submission` (`origin.go:207`), so build one carrier `Submission` (entry owner + `Applier`) that both `Prepare` and the `Mutate` closure share.
  - Turn the write's reports into `advisory` `implMergeDiagnostic` entries (released stems, refused stems with holder, `WriteResult.Reports` from pending-log replay, write error). Origin unreachable → one advisory line that the release was skipped and `tickets.release` can release it later, nothing recorded in the pending log (3474). Never fail or roll back the landed merge.

#### 3. `ticket-selector.md` boundary clarification & mirrored assets

- Update `agents-plugin-wsflow/rsrc/ticket-selector/ticket-selector.md` (around lines 36–39) with a 1–2 sentence clarification that `result_present` and `unresolved_phases` reflect only the local board checkout and do not inspect unmerged `impl/*` branches.
- Regenerate mirrored plugin assets via `python3 scripts/generate-package-assets.py` (from `agents-plugin-tool/`) per `ai-docs/manuals/wsflow-mirroring.md`.

#### 4. Verification (on `w5090`)

- Unit/integration tests for `tickets.query` staleness detection:
  - Missing local and remote-tracking ref -> `impl_branch_exists: false`, `lease_stale: true`, and `ownershipLine` staleness annotation.
  - Present local ref (`refs/heads/<impl_branch>`) -> `impl_branch_exists: true`, `lease_stale: false`.
  - Present remote-tracking ref (`refs/remotes/origin/<impl_branch>`) -> `impl_branch_exists: true`, `lease_stale: false`.
  - Zero-lease view -> 0 git ref subprocesses spawned.
- Unit/integration tests for `git.merge` post-merge lease release:
  - Releases lease when `lease.Impl.Branch` matches the merged source branch.
  - Preserves lease when `lease.Impl.Branch` does not match the merged source branch.
  - Merge still succeeds (with non-fatal notice or clean fallback) when the origin index is uninitialized or offline; offline leaves no pending-log entry (3474).
  - A lease re-acquired on a different `impl_branch` in the fresh index is not released even when the cached view showed the merged branch (3472).
  - A matching lease held by another owner (different clone or track) stays held, with an advisory diagnostic naming the holder, while a second matching stem owned by the caller is released in the same write (3473).
  - Release still runs on both `cleanup_failed` paths: the `linear_docs` tree/tip mismatch (source retained) and a failing `git branch -d`.
  - A lost CAS push followed by a successful retry reports each released/refused stem exactly once.
- `tickets.query` ref-scan failure → both fields omitted, no annotation, query succeeds (3475).
- `tickets.query` remote-level lease whose impl branch is missing locally → both fields omitted, no annotation (3476); a view whose only `impl_branch` leases are remote-level spawns 0 ref subprocesses.
- Latency benchmark per `ai-docs/manuals/performance.md` Rule 7 measuring before/after `tickets.query` latency, recorded in `### Result`.
- Mirrored asset parity tests covering `agents-plugin-wsflow/rsrc/ticket-selector/ticket-selector.md` and embedded/mirrored outputs.

### Result (85a275b000) - 2026-12-10

**What landed** (`ec2a961800..85a275b000`):
- **Contract (a49c32dbd7):** `wsdoc.TicketOwnership` gained the optional `ImplBranchExists` / `LeaseStale` `*bool` fields (`impl_branch_exists` / `lease_stale`, omitted when nil). Both `tickets.query` sites (point-resolve and discovery) call `annotateImplBranchStaleness`. `handleGitMerge` (`server_dispatch_git_worktree.go`) gained one additive line that appends the diagnostics from `releaseMergedImplLeases` after `mergeImplBranch` returns.
- **tickets.query (86d35b77fd):** `annotateImplBranchStaleness` (`internal/mcp/ticket_index_view.go`) collects the distinct non-empty `impl_branch` values of `self`/`local` leases only. When there are none, it returns without spawning anything. Otherwise it runs exactly one local `git for-each-ref --format=%(refname)` over the exact sorted patterns `refs/heads/<b>` and `refs/remotes/origin/<b>`, then sets the two fields from a set lookup. A failed scan leaves every field nil. `ownershipLine` appends `stale: impl branch missing locally` when `lease_stale` is true. The `toolsot/11_tickets_review_path.d.ts` return shapes and `tools_generated.go` carry the optional fields. Tests are in `internal/mcp/ticket_index_staleness_test.go` and cover: local ref, remote-tracking ref, missing ref plus annotation, remote-level lease omitted, scan failure omitted, zero-spawn views (including a remote-only view), and one spawn for many leases.
- **git.merge (f6bce7908f):** `releaseMergedImplLeases` (`internal/mcp/git_merge_lease_release.go`) runs only for `impl/*` merges with status `merged` and no merge error. If the index is absent it does nothing. Otherwise it issues one `wsindex.WriteOp`: `Prepare` uses `LoadContext(online)` through a shared carrier `Submission`, and `Mutate` resets its collected lists on every CAS attempt. The write releases each caller-owned **active** lease whose fresh `Impl.Branch` equals the merged branch through `Applier.Live`. Refused stems are retained with their holder. Every outcome is an `advisory` diagnostic: `lease_released`, `lease_retained`, `ticket_index_report`, `lease_release_skipped` (origin unreachable: nothing goes to the pending log, and the hint points to `tickets.release`), or `lease_release_failed`. The merge result is never failed or rolled back. Tests are in `internal/mcp/git_merge_lease_release_test.go` and drive the real `git.merge`. They cover:
  - a matching lease released and an unrelated one kept;
  - index absent;
  - the fresh-index branch guard (3472);
  - another owner retained while the caller's second stem is released in the same write, with a lost CAS push and retry reporting each stem once (3473);
  - offline merge with no pending entry (3474);
  - both `cleanup_failed` paths (`linear_docs` tree/tip mismatch and a failing `git branch -d`);
  - closed-phase lease preserved;
  - write failure and replay reports;
  - status and branch guards.
- **Docs (85a275b000):** `agents-plugin-wsflow/rsrc/ticket-selector/ticket-selector.md` now states that `result_present` and `unresolved_phases` reflect only the local board checkout and do not inspect `### Result` entries that exist only on unmerged `impl/*` branches. `manifest.json` was regenerated.

**Verification** (run locally on macOS, not on `w5090`, per the lead's handoff; `WS_*`/`WERKSCHAFT_*` stripped):
- `go build ./...`: pass. `go vet ./internal/mcp ./internal/wsdoc ./internal/wsindex`: pass. `GOOS=windows go vet ./internal/mcp ./internal/wsdoc`: pass. 0 warnings.
- `go test -count=1 ./internal/wsdoc ./internal/wsindex`: ok.
- `go test -count=1 -timeout 30m ./internal/mcp`: FAIL, with exactly 2 failures. Both predate this branch and come from base commit af01e6ba8c (`docs(mcp): guard exec.locked exclusive slot usage`), which grew the `exec.locked` description without updating budgets or baselines. This range does not touch the `exec` schema.
  - `TestDocReturnShapePreservesExistingSurfaces`: stale exec.locked baseline hashes.
  - `TestDevOnlyDiscovery`: the `exec_locked` dev schema is 1665 B against a 1450 B limit.
  - Every other test passes, including `TestDocReturnShapeBindings`, `TestToolCatalogTiersAndBudget`, and all new staleness and lease-release tests. The default 10m `go test` timeout is too short for this package on the Mac; the full run took 1014 s.
- Mirrored assets: `generate-package-assets.py --check`: ASSETS_CHECK_OK. `--inventory`: OK. `python3 -m unittest discover agents-plugin-wsflow/tests`: 210 OK, 3 skipped. `go test -count=1 ./internal/wsrsrc`: ok.
- Review (lite): `code-review-lite` and `code-review-performance:medium` both returned clean, with no Critical, Important, or Minor findings.

**Latency** (performance.md Rule 7; scratch `timing`-tag harness on the `ixEnv` local-origin fixture, macOS, so this is supporting evidence rather than the Windows/AV baseline; "before" is the spine a49c32dbd7 with no-op stubs):

| Path | n | Before median (min–max) | After median (min–max) | Extra spawns |
|---|---|---|---|---|
| `tickets.query`, eligible self impl lease | 25 | 196.8 ms (172.1–217.8) | 223.0 ms (190.2–240.9) | 1 `git for-each-ref` |
| `tickets.query`, no eligible lease | 25 | 212.6 ms (180.3–225.9) | 200.4 ms (178.9–227.5) | 0 |
| `git.merge`, index present | 8 | 521.5 ms (481.6–539.1) | 898.2 ms (841.9–948.1) | one bounded fetch + CAS push (authorized) |
| `git.merge`, origin unreachable | 8 | 545.0 ms (502.9–591.4) | 673.5 ms (603.0–735.9) | failed online attempt, nothing pending |

**Decisions:**
- **Release hook placement:** the release runs from a one-line best-effort hook in `handleGitMerge` after `mergeImplBranch` returns, not inside `git_merge.go` before the `linear_docs` early return. It is keyed on the landed `merged` status, which both `cleanup_failed` paths still report, so it runs on both (tested). This keeps `mergeImplBranch` unchanged and the integration with `impl/develop/scuff-daily-train`'s post-merge step conflict-minimal (lead integration note).
- **Closed-phase leases are skipped:** a closed lease keeps the ticket owned until landing-prune. Releasing it would expose the ticket as unowned on origin before the close lands.
- **Exact ref patterns:** `for-each-ref` uses exact per-branch patterns instead of whole-prefix listings, so the output stays bounded by the leases in view rather than by every ref in the clone.
- **Scan placement:** the scan runs after pagination or point resolution, so only owners actually returned are scanned. `git.status` is unchanged.

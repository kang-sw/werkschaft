---
title: "tickets.move·tickets.close·git.merge 원격 인덱스 I/O 구간 ws-repo-git-tx.lock 조기 해제 및 경계 마감 적용"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 363661d4c80ec46a
sage-review-completeness-reviewed: 363661d4c80ec46a
completed: 2026-12-24
---

# Release ws-repo-git-tx.lock Before Remote wsindex I/O and Bound indexPiggyback Deadlines with Detached Pending Fallback

## Background

Reported from Office PC `확장`, 2026-12-23 17:37 KST, daemon `PID 22672`; raw
live trace is not attached to this repository. `tickets.move` timed out on the
caller while staying alive in the daemon and holding
`.git/ws-repo-git-tx.lock` for 2m34s+, blocking concurrent `git.commit` and
`worktree.acquire` across all worktrees when `origin` was unreachable.

Verified root cause in source (`develop @ 48bccb4f2d1ee21a699ad67e0865c12a28fc3eab`):

1. **Repo-wide transaction lock held across remote `wsindex` network I/O:**
   `handleTicketsClose`
   (`agents-plugin-tool/internal/mcp/server_dispatch_tickets_playbook.go:170-234`,
   lock `:178`, `defer unlock()` `:182`, `indexPiggyback` `:221`) and
   `handleTicketsMove` (`:325-386`, lock `:333`, `defer unlock()` `:337`,
   `indexPiggyback` `:386`) hold `.git/ws-repo-git-tx.lock`
   (`GitTransactionLockTimeout = 30s`,
   `agents-plugin-tool/internal/wsgit/transaction_lock.go:16,45-59`) across
   `s.indexPiggyback(...)`. `handleGitMerge`
   (`agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go:273-354`,
   lock `:290-294`, `mergeImplBranch` `:340`, `releaseMergedImplLeases` `:349`)
   has the identical lock-hold pattern across remote `wsindex.Write`
   (`git_merge_lease_release.go:23-26,50-116`). Yet `wsindex` writes only Git
   plumbing refs (`wsindex/store.go:46-48`, `wsindex/git.go:31-43`) with its
   own CAS loops (`pending.go:99`, `remote.go:149-151`) and never touches
   `HEAD`, worktrees, or the Git index; post-piggyback nudges in
   `tickets.close` (`implement_resolver.go:529`, `review_watermark.go:12`) are
   read-only (but observe the current branch after unlock). The index attribution item depending on `HEAD` stability is
   `resolveIndexCaller` (`ticket_index.go:68-85,140`,
   `git_merge_lease_release.go:58`), which reads current branch/track.
2. **Detached `context.Background()` and missing `ctx` plumbing:**
   `indexPiggyback` (`ticket_index.go:130-161`) constructs
   `ctx := context.Background()` (`:139`) and `openTicketIndex` uses
   `context.Background()` (`:52`), ignoring MCP request cancellation
   (`server_dispatch.go:85,716,724`). `handleTicketsCreateEmpty` (`:389-422`,
   dispatched `:726`) and `handleTicketsSageStamp` (`:475-498`, dispatched
   `:734`) do not even receive `ctx`.
3. **No single end-to-end remote deadline + offline pending-log loss trap
   under canceled/expired `ctx`:** `wsindex.Client.Write`
   (`wsindex/client.go:19-24,209-239,522-630`) retries up to
   `DefaultMaxAttempts = 5` with independent per-phase
   `DefaultWriteTimeout = 10s` for `sync` (`:210`) and `push` (`:610`),
   allowing up to ~100s of cumulative sync/push budgets if CAS losses exhaust all attempts (not an end-to-end bound; local work and detached fetch cleanup add time),
   exceeding co-contenders' 30s lock timeout. Furthermore,
   `wsindex.Client.Submit` (`client.go:673-731`) reuses the SAME `ctx` in its
   offline fallback (`Prepare` `:699-703` -> `LoadContext` -> `CloneID`
   `clone.go:55-71` -> `Overlay` `:704` -> `appendPending` `:726-728`):
   naively threading a timed-out or canceled caller `ctx` breaks
   `appendPending` and silently loses an already-landed local
   `git mv`/close/create from the origin index. In addition, `Write`/`sync`
   currently do not distinguish parent `context.Canceled` from missing origin
   (`hasOrigin` returning `false` -> `WriteAbsent` at `client.go:523-525`) or
   remote discovery timeouts (`rctx.Err() != nil` caching
   `absenceWriteTimeout` at `client.go:221,227,554-556`).

Additional source-verified cancellation boundary: `openTicketIndex` returns nil
for every `wsindex.Open` error, not only non-Git roots
(`agents-plugin-tool/internal/mcp/ticket_index.go#L42-L56`).
`Open` first runs local `rev-parse --git-common-dir` with its supplied context
(`agents-plugin-tool/internal/wsindex/client.go#L55-L87`); piggyback and merge
then treat nil as silent index absence
(`ticket_index.go#L135-L138`, `git_merge_lease_release.go#L54-L57`).
Threading an already-canceled request context into this open step can therefore
skip `Submit` and its detached fallback entirely. The settled fallback contract
is completed by decisions (6895)-(6896) below.

## Decisions

- `(6890) [settled] [announced] Compatibility tier T0 transparent and placement as standalone bug ticket 261223-bug-tickets-tx-lock-held-across-index-piggyback in todo/ (promoting to ready/ after this decision is recorded).`
  Citation: Office Main GO (2026-12-23 19:13 KST, reserved IDs 6890-6899),
  AGENTS.md Delegation Gate (>2 files + locking/concurrency requires a ticket),
  and ai-docs/manuals/release-compatibility.md:62 (pure in-process locking
  order, internal ctx propagation, and bounded deadlines; zero MCP tool
  schema, /mcp hello, pending-log JSON schema at wsindex/pending.go:22-34, or
  git ref layout at wsindex/git.go:31-43 changes).
- `(6891) [settled] [technical] Capture indexCaller under ws-repo-git-tx.lock right after local git mutation succeeds, then call idempotent unlock() strictly before remote wsindex I/O across tickets.move, tickets.close, AND git.merge (releaseMergedImplLeases).`
  Capture caller + unlock before remote wsindex across all three tx-lock
  callers (move, close, merge) over unlocking only move/close or moving defer
  unlock() without pre-capturing caller - resolveIndexCaller reads HEAD for
  track attribution (ticket_index.go:70,140), unlock() is
  sync.Once-idempotent (wsgit/transaction_lock.go:77) so defer unlock()
  remains safe for error paths, close's post-piggyback nudges are read-only
  (implement_resolver.go:529; review_watermark.go:12), and handleGitMerge
  (server_dispatch_git_worktree.go:290-354;
  git_merge_lease_release.go:23-26,50-116) holds the identical tx lock across
  remote wsindex.Write after mergeImplBranch already finalized the merge
  (preserving git.merge's deliberate no-pending-log contract per f6bce790).
- Rejected: unlocking only move/close or moving `defer unlock()` without pre-capturing caller.
- `(6892) [settled] [technical] Propagate MCP request ctx into indexPiggyback across all four piggyback callers (tickets.close, tickets.move, tickets.create_empty, tickets.sage_stamp), parameterize openTicketIndex with ctx (post-mutation callers pass the detached bounded local ctx specified in (6895)), leaving non-lock-holding explicit index verbs (tickets.acquire, tickets.release, tickets.index_init) out of scope.`
  Pass dispatch ctx into all four piggyback callers while keeping explicit
  index verbs out of scope over leaving create_empty/sage_stamp on
  context.Background() or expanding scope into acquire/release
  lease-negotiation cancellation - ctx is already in scope at
  callToolInternal (server_dispatch.go:85,716,724,726,734), adding ctx to
  internal Go handlers changes no MCP schema, and acquire/release/index_init
  hold no ws-repo-git-tx.lock (ticket_index.go:232-426).
- Rejected: leaving `create_empty`/`sage_stamp` on `context.Background()`, or expanding scope into acquire/release lease-negotiation cancellation.
- `(6893) [settled] [technical] Enforce one bounded end-to-end remote deadline (15s default, configurable via option for tests) around indexPiggyback and releaseMergedImplLeases while running wsindex.Submit's offline pending-log fallback (Prepare/Overlay/appendPending) on a fresh detached bounded context (5s default).`
  Single 15s end-to-end remote budget + fresh detached 5s local pending
  fallback ctx over threading caller ctx directly into Submit's offline path
  or keeping unbounded 5x10s per-phase retries - reusing an expired/canceled
  caller ctx fails local LoadContext/CloneID/appendPending
  (wsindex/client.go:699-728; clone.go:55-71) and silently drops an
  already-landed local ticket mutation from the origin index; 15s bounds
  worst-case remote stall well below the 30s lock/caller budget while
  accommodating one healthy sync+push round-trip, and a fresh detached 5s
  local fallback mirrors remote.go:74-78 cleanup semantics (also honoring
  ctx.Done() in CloneID's 20ms lock spin at clone.go:26,48).
- Rejected: threading caller ctx directly into Submit's offline path, or keeping unbounded 5x10s per-phase retries.
- `(6894) [settled] [technical] Fix wsindex.Client.Write and sync classification for pre-expired or caller-canceled contexts so cancellation never masquerades as WriteAbsent (hasOrigin false) or poisons the never-seen absenceWriteTimeout cache.`
  Explicit ctx-cancellation/deadline classification after the detached bounded
  local hasOrigin/Seen probe specified in (6897), and in
  sync/Write over lumping parent context.Canceled into missing-origin or
  remote discovery timeouts - at client.go:523-525 a dead ctx makes hasOrigin
  return false (WriteAbsent, nil), silently skipping offline pending
  recording or merge lease diagnostics, and at client.go:221,227,554-556
  parent cancel sets timedOut=true and caches absenceWriteTimeout; explicit
  classification preserves seen-clone pending fallback on cancel/deadline
  while still keeping explicit push refusals (pushRefused), offline
  soft-refusal warnings, and packed-refs.lock hard errors free of pending
  writes.
- Rejected: lumping parent `context.Canceled` into missing-origin or remote discovery timeouts.

- `(6895) [settled] [technical] After a successful local mutation, open the index with a fresh detached bounded local context (5s default), then use the original request context for the 15s remote budget and the separately bounded Submit fallback.`
  Bounded detached local opening over passing an already-canceled request into
  Open and treating nil as absence - Open performs local common-dir discovery
  (wsindex/client.go:55-87), and openTicketIndex currently suppresses every
  opening error (ticket_index.go:44-56). Preserve genuine non-Git/index-absent
  behavior; other opening failures use existing piggyback warning or merge
  lease_release_failed diagnostics rather than silently claiming absence.
  Explicit index verbs retain their current behavior and stay out of scope.
- Rejected: using the canceled remote/request context for local post-mutation opening, or silently classifying other opening failures as index absence.
- `(6896) [settled] [technical] Capture post-mutation indexCaller under the repo transaction lock with a fresh detached bounded local context (5s default), then unlock before index opening and remote work.`
  Bounded cancellation-independent caller capture over using an already-canceled
  request context - resolveIndexCaller reads user email and symbolic HEAD
  (ticket_index.go:68-85); cancellation after landing must not erase owner/track
  attribution. This is local repair preparation, not a new remote retry budget;
  retain defer unlock() and the original request context for all remote work.
- Rejected: allowing request cancellation after a landed mutation to replace captured owner/branch/track with empty values.

- `(6897) [settled] [policy] For an origin-present, never-seen clone canceled before or during discovery, return an empty Write status plus ctx.Err() after one fresh detached 5s-bounded local hasOrigin/Seen probe; do not create CloneID/PendingRef or cache absence.`
  Owner selected option a via the lead digest, Home WB
  tickets-tx-lock-index-piggyback, 2026-12-23 22:42 KST
  (exact reply: 6897,6900,6901=a). Truthful unknown-state reporting and (6894)
  take precedence over silence for canceled non-indexed calls: preserve the
  existing piggyback warning / lease_release_failed diagnostic. Known local
  no-origin remains genuine WriteAbsent with nil error; seen-clone cancellation
  returns WriteUnreachable for detached pending fallback / lease_release_skipped.
  Surface local probe failures rather than pretending absence.
- Rejected: option b, returning WriteAbsent with nil error for an origin-present, never-seen canceled clone merely to retain silence despite unverified remote absence.

- `(6898) [settled] [technical] Classify cancellation across the entire Write lifecycle: seen-clone pre-push context cancellation/deadline returns WriteUnreachable; successful push/no-change finalization uses a fresh detached bounded local context (5s default) and retains the committed outcome.`
  Full-stage classification and detached finalization over limiting the fix to
  hasOrigin/sync - op.Prepare, readIndexAt, readPending and writeIndexCommit
  currently return empty status on cancellation (wsindex/client.go:560-608),
  bypassing Submit fallback; reconcile/removePending use the dead request
  context after accepted push or no-change (client.go:602-620). Preserve
  validation/refusal/packed-refs.lock hard errors and their no-pending behavior.
  Cleanup failure must not claim the accepted mutation was unrecorded or queue
  that successful mutation again; retain pending entries if cleanup fails and
  report the cleanup failure accurately. CloneID checks ctx.Err() before
  creating clone-id.lock, because readCloneID suppresses errors into empty ID.
- Rejected: limiting cancellation handling to remote discovery, or finalizing an accepted push with an expired request context.
- `(6899) [settled] [technical] Carry parent cancellation separately from phase timeout through sync and handle it symmetrically in Client.Read and Client.Write without writing any absence-cache entry or labeling parent cancellation as a read timeout.`
  Explicit cancellation state in both consumers over changing sync.timedOut for
  Write alone - Read discards sync errors and feeds timedOut to neverSeenFailure
  (wsindex/client.go:398,411-426), which would otherwise cache absenceConfirmed
  for parent cancellation. Keep actual per-phase timeout caching and genuine
  confirmed absence behavior, preserving the symmetry in 8bc24d33.
- Rejected: changing shared sync cancellation classification without updating Read.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **T0 compatibility:** Preserve MCP tool schemas, `/mcp` hello, piggyback
  text suffixes (`ticket_index.go:112-121,150-160`), pending-log JSON format
  (`wsindex/pending.go:22-34`), and `wsindex` ref layout
  (`wsindex/git.go:31-43`).
- **No lost offline pending records:** A local `tickets.move`,
  `tickets.close`, `tickets.create_empty`, or `tickets.sage_stamp` mutation
  that succeeds locally MUST still record to the clone's pending log when
  `origin` is unreachable, hits the end-to-end piggyback deadline, or the
  caller cancels `ctx` during remote sync/push (subject to existing never-seen
  / push-refusal / offline soft-refusal / `packed-refs.lock` rules).
- **Preserve `git.merge` no-pending contract (`f6bce790`):**
  `releaseMergedImplLeases` MUST continue calling `wsindex.Write` directly
  without writing pending entries on `WriteUnreachable`, emitting its existing
  `lease_release_skipped` / `lease_release_failed` diagnostics
  (`git_merge_lease_release.go:46-49,103-107`).
- **Preserve `ws-repo-git-tx.lock` idempotency & non-deletion (`4bd888e9`,
  `transaction_lock.go:77`):** Keep `defer unlock()` as the error-exit safety
  net and call `unlock()` explicitly after local mutation + caller capture;
  never delete `.git/ws-repo-git-tx.lock` on unlock.
- **Remaining pre-mutation guard I/O:** guardMoveClose retains its current
  TTL/ReadTimeout-bounded ownership read under the tx lock
  (ticket_index_view.go:32-46); this ticket releases the lock before post-mutation
  piggyback/merge-release I/O. The default guard read timeout is 1.5s (plus
  process WaitDelay), and tests may override it to 10s. Regression fixtures
  must warm/control the ownership read or gate their stall specifically after
  the local mutation, so a cold guard fetch is not mistaken for piggyback.
- **Plain roots and capture gating:** Preserve s.rootIsPlain(root) behavior;
  distinguish genuine non-Git roots through stable root/exit classification,
  never locale-sensitive stderr matching. Capture merge caller identity only
  for successful merged impl/ results that qualify for lease release.
- **Process cleanup & unified test waits (`ai-docs/manuals/testing.md`):**
  Preserve `gitbatch.Bound` Unix/Windows process-tree kill
  (`gitbatch/proc_unix.go:14-19`, `proc_windows.go:12-24`) and follow unified
  wait helpers passing `TestTestwaitRatchet` and
  `TestWindowsTestStaticGuards`.

Directional T0 evidence for the planned change: current readers decode
`PendingEntry` through `pendingLog` at
`agents-plugin-tool/internal/wsindex/pending.go#L22-L63`; writers marshal the
same structure and CAS-update PendingRef at `pending.go#L67-L105`.
The remote/cache/pending ref names stay at `wsindex/git.go#L31-L45`.
An older binary can read and write the same records after the new binary, and
the new binary can reopen records written by the older binary; no new field
needs recovery. The dispatch keeps the legacy tool names and argument maps
(`agents-plugin-tool/internal/mcp/server_dispatch.go#L713-L734`).
This supports the confirmed T0 tier subject to implementation preserving these
formats, schemas, and output contracts; it is not verification of an unlanded fix.

## Prior Decisions

- e0dd64b3 (2026-12-14, commit): "All diagnosed/interrupted errors wrap the GitError with %w so isPackedRefsLock(err) stays true downstream." — bearing: constrains
- 4bd888e9 (2026-12-13, commit): "Bounded T0 diagnostic-only assignment: preserve retention selection, flock semantics, and all lock files; never auto-delete index.lock or ws-repo-git-tx.lock." — bearing: constrains
- f6bce790 (2026-12-10, commit): "Use Write directly rather than Submit/indexPiggyback: origin-unreachable merges record no pending release, whose replay could not preserve the branch guard." — bearing: constrains
- f6bce790 (2026-12-10, commit): "Use one fresh-index CAS Write so a stale cached impl branch cannot release a lease reacquired elsewhere; keep the dispatch hook and mergeImplBranch signature unchanged." — bearing: constrains
- ef8d724c (2026-12-09, commit): "Leaf 1 only: preserve existing lock paths, inode and byte-zero semantics for T0 mixed-version compatibility; sibling .meta is diagnostic and never ownership authority." — bearing: constrains
- d8452677 (2026-12-06, commit): "Hold the cooperative common-dir lock at complete mutation boundaries, including direct hosted CLI aliases, outside the unchanged pool/release reservation protocol." — bearing: supports
- 8bc24d33 (2026-09-24, commit): "neverSeenFailure(timedOut, source) keeps Read and Write symmetric" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names mcp/server_dispatch.go, ticket_index.go, git_merge_lease_release.go, wsindex/client.go, clone.go and other handlers under agents-plugin-tool/internal/ |
| scope.surface | cross-module | mcp handlers call wsindex.Client.Submit/Write and wsgit transaction locking |
| scope.new_public_symbol | unknown | Configurable deadline option is settled, but its exported versus private seam is unspecified |
| scope.new_type_contract | yes | Phase 1 adds context parameters and captured indexCaller to internal handler/helper signatures |
| scope.test_surface | existing | agents-plugin-tool/internal/mcp/ticket_index_test.go and git_merge_lease_release_test.go; existing wsindex and wsgit test packages |
| complexity.reuse_points | confirmed | resolveIndexCaller, idempotent unlock, Client.Submit/Write, ixRunner.beforeRemote |
| complexity.side_effect_risk | high | Early unlock and canceled writes affect branch attribution, lease release and durable pending records |
| risk.correctness | high | Cancellation must preserve landed mutations without replaying an unsafe merge release |
| risk.fit | moderate | Confirmed decisions constrain scope and post-mutation cancellation boundaries; deadline option seam remains unspecified |
| risk.test | high | Requires deterministic concurrent lock, branch-switch, deadline and process-cleanup coverage on Unix and Windows |
| risk.security_or_contract | moderate | Ownership attribution, lease guards and shared pending/ref formats must retain their contracts |

## Phases

### Phase 1: Unlock Repo Git Transaction Lock Before Remote wsindex I/O and Bound Piggyback Deadlines

Implementing the settled `(6890)`-`(6899)` contract:

1. **Pre-unlock caller capture & early `ws-repo-git-tx.lock` release (`agents-plugin-tool/internal/mcp/`):**
   Update `handleTicketsClose`, `handleTicketsMove`
   (`server_dispatch_tickets_playbook.go`), and `handleGitMerge` /
   `releaseMergedImplLeases` (`server_dispatch_git_worktree.go`,
   `git_merge_lease_release.go`) to resolve `indexCaller` under the lock right
   after the local git mutation succeeds, using a fresh detached 5s-bounded
   local capture context so caller cancellation cannot erase attribution;
   call idempotent `unlock()` before
   remote `wsindex` I/O, and pass the pre-captured caller into
   `indexPiggyback` / `releaseMergedImplLeases`.
2. **MCP `ctx` plumbing & bounded end-to-end deadline (`agents-plugin-tool/internal/mcp/server_dispatch.go`, `server_dispatch_tickets_playbook.go`, `ticket_index.go`, `git_merge_lease_release.go`):**
   Thread dispatch `ctx` into `handleTicketsCreateEmpty`,
   `handleTicketsSageStamp`, `openTicketIndex`, and `indexPiggyback`, and
   open the index after unlock with a fresh detached 5s-bounded local context,
   preserving genuine non-Git/index absence and surfacing other open failures
   through existing warning/failed diagnostics. Then wrap remote `wsindex`
   calls in one configurable end-to-end deadline (15s default), derived from
   the original request context, while preserving existing text output/diagnostics.
   Leave explicit index verbs unchanged. Parameterize openTicketIndex with ctx;
   (6895) selects the detached bounded local ctx at post-mutation call sites.
   Preserve plain-root behavior without locale-sensitive stderr matching.
   For git.merge, capture caller only when mergeErr is nil, status is merged,
   and the source branch starts with impl/.
3. **Detached bounded offline fallback & cancellation classification (`agents-plugin-tool/internal/wsindex/client.go`, `clone.go`):**
   Run `Submit`'s offline fallback (`Prepare`/`Overlay`/`appendPending`) on a
   fresh detached bounded context (5s default) so overall deadline expiry or
   caller cancellation still records landed local mutations to the pending
   log; make `CloneID`'s spin wait honor `ctx.Done()`; fix `hasOrigin` and
   `sync` so pre-expired or caller-canceled `ctx` never masquerades as
   `WriteAbsent` or poisons `absenceWriteTimeout`, while preserving
   `pushRefused`, offline soft-refusal warnings, and `packed-refs.lock` error
   propagation. Apply cancellation classification to every pre-push stage
   (Prepare/LoadContext, readIndexAt, readPending, writeIndexCommit), returning
   WriteUnreachable for seen-clone ctx cancellation/deadline so Submit falls
   back and merge emits lease_release_skipped. After pushAccepted or
   WriteNoChange, use a fresh detached 5s-bounded local finalization context
   for reconcile/removePending, preserve the committed result, and report
   cleanup failures accurately without requeueing the accepted mutation.
   Check CloneID ctx before creating clone-id.lock. Carry parent cancellation
   distinctly through sync and update Read and Write together: no absence
   caching or Read.TimedOut label for parent cancellation; actual phase
   timeouts and confirmed absence retain existing behavior. Implement the
   confirmed (6897) entry matrix: on one fresh detached 5s-bounded local
   context probe hasOrigin and, when origin exists, Seen before classifying
   request cancellation. Known no-origin returns WriteAbsent with nil error;
   seen-clone cancellation returns WriteUnreachable; origin-present never-seen
   cancellation returns empty status plus ctx.Err(), no CloneID/PendingRef,
   and no absence-cache update. Surface local probe errors accurately.
4. **Tests and verification:**
   - Add deterministic regression tests (using injected slow/blocking git
     runner using `ixRunner.beforeRemote` at `ticket_index_test.go:206-242`, zero wall-clock sleeps per
     `ai-docs/manuals/testing.md`) proving:
     - Warm/control guardMoveClose ownership reads, or arm stalls only after
       local mutation, to isolate the post-mutation remote hook.
     - While `tickets.move`, `tickets.close`, or `git.merge` is stalled inside
       remote `wsindex` I/O, a concurrent `git.commit` (or another
       `ws-repo-git-tx.lock` caller) acquires the repo tx lock immediately
       without blocking or timing out.
     - Concurrent branch switch after `unlock()` during slow piggyback still
       records the pre-captured branch/track captured under lock.
     - Caller cancellation or end-to-end piggyback deadline expiry aborts the
       remote git command cleanly (stopping retries), returns bounded latency,
       AND still records the landed local mutation in the clone's pending log
       (verified by subsequent flush) without returning `WriteAbsent`.
     - Cancellation immediately after local mutation, before caller capture or
       index opening, still preserves owner/branch/track and records the pending
       entry on a seen clone; subsequent flush proves persistence. A genuine
       local opening failure emits the existing warning/failed diagnostic
       instead of silently claiming index absence.
     - Pre-canceled `ctx` does not produce false hasOrigin absence: known
       no-origin stays WriteAbsent/nil, seen-clone cancel is WriteUnreachable
       with pending fallback, and origin-present never-seen cancel yields
       empty status plus ctx.Err() with the existing warning/failed diagnostic,
       no CloneID/PendingRef, and no absenceWriteTimeout cache entry.
       `pushRefused`, offline soft-refusal, and
       `packed-refs.lock` hard errors still record no pending entry;
       `git.merge` `releaseMergedImplLeases` still records no pending entry
       and emits `lease_release_skipped` for seen-clone timeout/cancel
       (origin-present never-seen cancellation emits lease_release_failed).
     - Inject cancellation at each post-sync pre-push stage and prove seen-clone
       pending persistence plus merge lease_release_skipped, with refusal and
       packed-refs.lock cases still hard errors and no pending.
     - Cancel immediately after pushAccepted and WriteNoChange; verify the
       committed outcome remains successful and pending cleanup completes on
       the detached local context. Inject cleanup failure and verify truthful
       diagnostics without duplicate submission.
     - For Read and Write, parent cancel/outer deadline never poisons either
       absence cache; actual phase timeout caching remains symmetric. Verify
       canceled CloneID does not create clone-id.lock, plain roots remain
       silent, and failed/non-impl merges skip caller-capture subprocesses.
   - Run `go vet ./...`, `GOOS=windows go vet ./...`,
     `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`,
     `go test -race ./internal/wsindex ./internal/wsgit`, and targeted
     `go test -race ./internal/mcp -run 'TestGitTransaction|TestTicketIndex|TestOffline|TestGitMerge'`
     from `agents-plugin-tool/`.

### Result (5637afa90b) - 2026-12-24

- Move, close and eligible merges now capture caller attribution under the
  transaction lock and release it before index opening. Merge provenance stays
  inside the lock so a following close can check the landed HEAD. The existing
  pre-mutation ownership guard is unchanged.
- All four ticket piggybacks and merge release use one request-derived 15s
  remote deadline. A private server option controls this budget in tests.
  Capture, opening, local probes, pending recovery and finalization each have
  an independent 5s local budget. Seen clones recover canceled submissions
  through the pending log. Merge release still uses Write directly. Confirmed
  absence, parent cancellation, phase timeout and hard errors remain distinct.
  Accepted writes report cleanup failures without resubmitting.
- T0 confirmed. Both revisions read and write the same pending records and
  Git refs (`internal/wsindex/pending.go:22-105`, `git.go:31-45`). Neither
  direction requires migration or recovery. MCP schemas and hello are unchanged.
- Passed from `agents-plugin-tool/` with zero warnings
  - `go vet ./...` and `GOOS=windows go vet ./...`
  - `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' -count=1`
  - `go test -race ./internal/wsindex ./internal/wsgit`
  - `go test -race ./internal/mcp -run 'TestGitTransaction|TestTicketIndex|TestOffline|TestGitMerge' -parallel 1`
    (245.359s after the test repair). Two earlier parallel runs hit separate
    macOS Git subprocess SIGSEGVs during fixture setup. Each affected case
    passed twice in isolation under race and the full selection passed serially
    before and after repair. Native Windows execution was outside these checks.
    POSIX-only Git shims skip Windows.
- Full independent review covered `623f60bde6..5637afa90b` and the test repair
  through `170a6fa13b`. The repair uses cleanup-released gates in dispatch
  workers and allows two seconds for deadline tests that start real Git.
  No Critical or Important findings remain. One minor comment in
  `git_merge_lease_release.go` describes eligibility now checked in
  `captureMergedImplLeaseCaller`.

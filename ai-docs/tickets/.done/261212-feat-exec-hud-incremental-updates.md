---
title: "ws/exec HUD 및 백그라운드 실행 모니터 증분 업데이트"
related:
  261209-feat-agent-tree-hud-background-exec-badges: shared popup reads, grouped selection and badge threshold scheduling
  261122-feat-ws-exec-job-hud: landed Exec HUD backend routes, SSE revision wake, peek output read, and UI strip this ticket optimizes
  261117-feat-ws-tracker-view-summary-delta: prior art for additive epoch-cursor deltas, 304 no-change answers, inline full resets, and old-server fallback
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b4483ff99b4d240b
sage-review-completeness-reviewed: b4483ff99b4d240b
completed: 2026-12-13
---

# Exec HUD and Background Exec Monitor Incremental Updates

## Background

Hosted `ws/exec` retention now allows up to `HostedMaxHistoryJobs = 4096`
finished jobs globally under a `HostedMaxResidentBytes = 100 MiB` resident
budget, with a separate `HostedMaxJobs = 200` concurrent active job ceiling
(`agents-plugin-tool/internal/execjob/hosted_types.go:318-320`). Because the
HUD list routes still build, sort, serialize, transfer, and apply the entire
retained job history on every change, ordinary single-job churn scales with
total retained history instead of with the changed rows:

- **Backend full-history scan, enrichment, and sort:** `Hosted.Jobs`
  (`agents-plugin-tool/internal/execjob/hosted_hud.go:124-145`) and
  `Hosted.JobsForOwners` (`hosted_hud.go:147-178`) scan all of `h.jobs`, copy
  summaries for every matching job under `h.mu`, run `summaryLockView` on every
  row, and sort the full slice on every fetch.
- **Dashboard full JSON encoding and aggregate recount:** `execJobsList`
  (`agents-plugin-tool/internal/wsdashboard/exec_hud.go:450-462`) and
  `execBgJobsList` (`exec_hud.go:289-328`) rebuild all `execJobView` entries,
  recount `self_running`, `descendant_running`, `total_running`, and
  `total_finished`, and marshal the entire job list to JSON on every wake.
- **Client full-list replacement and DOM churn:**
  - `dashboard-exec-hud.js` coalesces requests in `xhFetch` (`:575-606`), but
    each completed fetch still parses and processes the full job list via
    `xhApplyJobs` (`:538-552`) and triggers full rendering. `xhApplyJobs` also
    deletes any `xhStopping[id]` absent from the response (`:547`), which is
    only valid for a full snapshot, and `xhGet` (`:556-565`, specifically
    `:560-562`) treats a bare `304` as an error because `!r.ok` throws.
  - `dashboard-bg-exec-monitor.js` (`bgExecFetchList`, `:374-459`) fetches and
    replaces the entire subtree job list on open and on each `execjobs` wake
    when open or when `hudXk` is active.
  - `dashboard-composer-exec.js` (`histFetchJobs`, `:591-619`) independently
    fetches full `/s/<id>/exec/jobs` (`:598`) while `!` commands are pending.
  - `dashboard-exec-hud-peek.js` polls per-tab output (`:467`) and merges job
    records into `xhById` (`:531`).

Source citations above are verified against commit `95c13f4da4` (this branch's
base) as claim evidence, not edit targets. Note:
`261212-research-s138-suite-failure-evidence` (originally drafted at
`652bb170ed`) landed on `develop` at `3183e47044` (current `develop`
`23de2147a2`); it is a separate Sweep 138 failure-evidence record and is
neither a prerequisite nor a contract authority for this ticket.

Retention comparison (`git diff 95c13f4da4 23de2147a2`, git objects only):
the only retention-relevant change is in
`agents-plugin-tool/internal/execjob/hosted_retention.go`
(`pruneHistoryLocked`, `:127-195`): at `95c13f4da4` only the byte budget could
override the owner floor (`hard` rebuild skipped when `used <= MaxResidentBytes`);
at `23de2147a2` either hard limit (bytes or `MaxHistoryJobs`) overrides the
`HostedMinOwnerRetained = 10` floor, so the 4096 ceiling is now strict except
for eligibility guards (`hosted_launch.go` `admit` comment-only change).
`HostedMaxJobs`/`HostedMaxResidentBytes`/`HostedMaxHistoryJobs` values
(200 / 100 MiB / 4096) are unchanged; eviction sites (`hosted_retention.go:214-215`
delete + `recordEvictedLocked`) and `pruneBeforeAdmit` (`:76-85`) keep their
lines and shape. The journal/tombstone contract is unaffected, but the
multi-row eviction burst per prune can now also be triggered by the count limit.

## Decisions

### Owner-Confirmed Contract

Authority: Home `3072=a` via Office `3562=a` (stored board,
`answered_at: 2026-12-12T02:07:12Z`, verified by lead).

1. **Additive bounded incremental updates.** Ordinary HUD and background exec
   monitor updates send only changed job rows and explicitly deleted job IDs
   since the caller's cursor instead of re-sending full retained history.
2. **Explicit full reset.** Bootstrap, daemon restart, stale/mismatched cursor,
   or change-window overflow returns an explicit full reset (`O(history)` cost
   on full reset is approved).
3. **Unchanged legacy full routes and fallback.** Existing full endpoints
   (`GET /s/<id>/exec/jobs` and `GET /s/<id>/exec/bg/jobs`) remain unchanged
   in path, authorization, and response shape. New clients must fall back
   transparently to those legacy full routes when connected to an older daemon
   that does not serve the incremental endpoints.
4. **Full retention preserved — never truncate `Jobs`.** Keep the 4096 global
   terminal job ceiling (`HostedMaxHistoryJobs`), 100 MiB resident byte budget
   (`HostedMaxResidentBytes`), and separate 200 concurrent active job ceiling
   (`HostedMaxJobs`). Never silently truncate `Jobs` or drop retained history
   to shrink responses.
5. **Preserve all HUD and monitor semantics.** Incremental updates must
   preserve:
   - All retained history accessible to the HUD and background monitor.
   - Pending stop state (`xhStopping`, `bgSt.stopping`).
   - Dismissal (`xhDismissed`), measurement-driven chip folding (`+N`,
     aggregate chip, 320 px narrow rule, space priority), and attention / pin /
     fade behavior.
   - Selected peek tab, output offsets (`from`/`next`), follow-tail, and gap
     handling in both `dashboard-exec-hud-peek.js` and
     `dashboard-bg-exec-monitor.js`, plus composer `!` history tracking in
     `dashboard-composer-exec.js`.
   - Subtree running/finished counts (`self_running`, `descendant_running`,
     `total_running`, `total_finished`) and owner-tree labels, depths, and
     paths.
   - Live authorization checks on every request.
6. **Compatibility posture.** Target **T0 (transparent)** only, pending
   mixed-version runtime proof during implementation. No persisted SQLite
   schema, column, or writer changes (`exec_jobs` store remains untouched). No
   T3 compatibility boundary or minor-bump approval is requested or granted.
7. **UI preservation.** Preserve existing UI behavior and visual appearance; no
   visual mockup is required.

### Auto-Confirmed Technical Decisions

Resolved under the owner's standing technical preference (no new policy beyond
the settled contract above):

- **Live authorization before cached or `304` responses.** Every incremental
  route executes the full live authorization chain (`TrustedWrite`, Origin and
  cross-site checks, `ValidReplyID`, hosted session lookup, and live
  `Open(replyID)` or `OpenTree(replyID)` at
  `internal/wsdashboard/exec_hud.go:190-243`) **before** inspecting cursor
  state or answering `304 Not Modified` / cached data. A closed session or an
  old-generation / reused cursor after reopen must never receive a cached
  `304`; once a reopened session completes a fresh reset on its current open
  generation and passes live authorization, matching current-generation
  cursors may answer `304`.
- **Coherent state + cursor invariants.**
  - Each incremental response pairs a coherent view with an opaque cursor that
    binds: process/daemon epoch, session open generation, owner/origin scope
    (single-owner all-origins vs subtree agent-only), and subtree presentation
    generation (covering both topology changes and owner label/path
    presentation changes).
  - In a non-reset incremental response, **absent IDs mean unchanged** (never
    deleted); deletions are carried explicitly as removed/tombstone IDs.
  - A cursor must **never advance past omitted changes**. If a requested cursor
    is missing, malformed, future, foreign-epoch, wrong-scope, wrong-generation,
    or evicted by journal overflow, return an explicit inline full reset.
- **Bounded in-memory ID/tombstone journal + incremental owner indexes/counts.**
  - Maintain an in-memory-only change journal recording changed job IDs and
    deletion tombstones, bounded by **both** entry count **and** byte size
    (`ai-docs/manuals/performance.md` Rule 1), alongside incremental per-owner
    job indexes and running/finished counters in `execjob.Hosted`.
  - Concrete journal ring and response byte caps are sized and verified by
    measurement during implementation against the 4096-terminal + active
    fixture.
  - **Rejected: whole-snapshot diffing** (as in `tracker_delta.go:110-154`),
    because scanning, lock-enriching, and diffing 4096 jobs on every event
    retains `O(history)` work per single-row mutation.
  - **Rejected: truncating `Jobs` or capping HUD history below retention**,
    which violates the owner-confirmed contract.
- **Complete visible-mutation audit without per-output-chunk global wakes.**
  - Every `execjob` mutation that alters a HUD-visible field or job presence
    must update the incremental indexes/journal and publish coherently:
    - Terminal state transitions (`internal/execjob/hosted.go:690`,
      `endLocked`, lost/reconciled exits).
    - Retention eviction deletions (`internal/execjob/hosted_retention.go:214`).
    - User stop and stop-notice outcomes (`internal/execjob/hosted_hud.go:298`,
      `admitStopNoticeLocked`).
    - Launch admission, start-time publication, sync-to-async conversion, and
      launch failure (`internal/execjob/hosted_launch.go`).
    - Stop intent, cancellation, and holder-gone stops
      (`internal/execjob/hosted_ops.go`).
    - Lock outcomes and fence commits (`internal/execjob/hosted_lock_outcome.go`).
    - Remote lock cleanup state (`internal/execjob/hosted_lock_cleanup.go`).
    - Lock-only cached metadata transitions (`internal/execjob/hosted_lock_hud.go:8`,
      `internal/wslockview/projector.go:411`) must surface cleanly to locked
      jobs without forcing a full-history scan.
  - **Explicitly preserve no per-output-chunk global wake:** `HolderEvent`'s
    `"output"` branch (`internal/execjob/hosted.go:662-680`) must remain free
    of global HUD/SSE wakes; live output streaming stays on per-job peek/tail
    reads.
- **Optional delta service seam.** Keep `ExecJobsService` and `ExecTreeService`
  unchanged for existing fakes/callers; expose incremental reads through new
  optional interface extension(s) implemented by `cmd/ws-mcp/composer_exec.go`
  and discovered via type assertion in `internal/wsdashboard/exec_hud.go`
  (matching `ExecTreeService`, `ExecDescendantService`, and
  `TrackerProjectionHost`).
- **Client delta application, `304` handling, keyed DOM updates, and fallback.**
  - Update `dashboard-exec-hud.js`, `dashboard-bg-exec-monitor.js`,
    `dashboard-composer-exec.js`, and `dashboard-exec-hud-peek.js` to consume
    incremental updates while preserving all existing behaviors:
    - Handle `304 Not Modified` without throwing (`dashboard-exec-hud.js:560`).
    - On incremental delta apply, upsert changed IDs, delete only explicitly
      removed IDs, and **never delete pending stop IDs (`xhStopping` /
      `bgSt.stopping`) for absent/unchanged rows** (unlike full-snapshot
      replacement at `dashboard-exec-hud.js:538-547`).
    - Avoid full-history resorting and full DOM rebuilds on repeated single-row
      churn (`performance.md` Frontend Minimal Updates Rule 5: patch by key).
    - On `404` from an incremental route (old server), fall back cleanly to the
      legacy full route without breaking HUD mount, background monitor, or `!`
      history polling.
- **Single-phase delivery.** Implement backend journal/indexes/routes and
  client incremental consumers + fallback together in one phase; there is no
  independent sequential dependency requiring a separate landed Result before
  wiring the clients.

### Mutation and consumer decisions

The numbered references below identify technical decisions on the board,
auto-confirmed under the standing preference. Source Findings 1–4 give
the respective evidence.

- **(3564) Subtree presentation.** Bind the subtree cursor to the effective
  ordered in-memory tree (ID, label, depth and path) for this root. Derive a
  stable generation from that projection and validate it across the job read.
  A changed projection invalidates the old cursor and wakes affected readers
  even without a job change. Preserve the separate edge-only rail revision.
  Use the live open generation from the same authorized scope, including
  `ExecOwner.Gen` for workers. Recheck generation and scope before publication
  if they can race a close or tree change. Retry on an inconsistent read.
  Rejected: using `DescendantRevision` alone misses presentation changes and
  invalidates unrelated roots.
- **(3565) Conversion and eviction.** Journal actual Notify transitions and
  every eviction under the same job lock as the mutation, including removals
  outside admission. Capture ID, owner and normalized origin before deletion.
  Publish a coalescible `OnRunning` / `execjobs` wake after unlocking for each
  changed batch, even if admission fails or no further event follows. Keep
  completion notice delivery gated until the ID publication callback returns.
  A no-op prune needs no wake.
  Coalesce output metadata under the job lock by active ID (at most 200).
  Before taking a cursor snapshot or deciding 304, sequence pending IDs
  into the shared journal. A terminal entry can absorb its final metadata.
  Rejected: clearing a flag for the first reader loses updates for other
  tabs and scopes.
  Rejected: waiting for a later job event leaves converted jobs or evicted
  rows stale. Avoid invoking a full lock resync solely to signal HUD changes.
- **(3566) Lock transitions.** Maintain a domain-to-retained-ID index from
  restore/admission through eviction, including terminal jobs for late
  attribution. Track changed cached domains at the projector, including
  displaced queue peers, disappearances, remote metadata and fence outcomes.
  Drain or snapshot that information outside projector locks and reconcile
  affected IDs into the job journal before publishing the opaque wake. Ensure
  coherent cached fields and revision at read time, retrying if overtaken.
  Bound pending changes by count and bytes with explicit overflow recovery.
  Preserve the no-callback rule from the projector into Hosted.
  Rejected: a global wake alone cannot identify the changed rows, and
  re-enriching all locked history defeats the bound.
- **(3567) Client models.** Keep keyed owner and subtree models with separate
  cursors, incremental ordering, counts and active sets. Put this pure logic
  and stale-reply guards in strict TypeScript under `agents-plugin-tool/frontend/src/`
  per `frontend-typescript.md`, with thin classic-script adapters. Give the existing
  badge controller the complete live agent subset, including sub-minute jobs.
  Feed composer history by pending ID from the owner model, including admission
  against already cached jobs. Use the owner refresh path for pending polls
  even when the strip is inactive. Retain poll limits, verified cwd, exit
  capture, cancellation and legacy absence handling. Keep the last complete
  model on 304. Preserve request ordering across list, stop and output reads,
  preventing late replies from rolling back a cursor or reviving a removed row.
  Rejected: a delta alone loses unchanged badge members and pending history,
  while rebuilding a full array or lookup on each wake scales with retention.

## Non-Binding Implementation Proposals (Unsettled Wire Details)

The following route and payload shapes sit outside `## Decisions` as
**illustrative proposals only** and are **not** owner-approved literal API
sketches or settled contract; exact route paths, query parameters, JSON keys,
and bounded ring/response caps may be refined during implementation provided
the Owner-Confirmed Contract and Auto-Confirmed Technical Decisions hold:

- Candidate additive routes: `GET /s/<id>/exec/changes` and
  `GET /s/<id>/exec/bg/changes` (with cursor query parameter or header).
- Candidate delta response fields: `cursor`, `reset`, `upserts`, `removed`,
  `aggregates`, and `can_control`.

## Constraints

Manuals bound to the paths this ticket touches (`AGENTS.md`
`### Implementation Conventions`); read each before editing covered files:

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for
  `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/performance.md` (declared for
  `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for
  `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for
  `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for
  `agents-plugin-tool/internal/wsdashboard/assets/`)

- Convention: `ai-docs/manuals/frontend-typescript.md` (declared for
  `agents-plugin-tool/frontend/`, `internal/wsdashboard/assets/generated/`
  and `internal/wsdashboard/generated_assets.go` under that package).
  Author new independent modules and new pure frontend logic in strict
  TypeScript. Keep existing classic-script glue in place. Apply
  `live-ui-workflow.md` to frontend sources too. Read `ws-mcp.md` if
  touching `internal/mcp/` and `config-settings-ui.md` for covered settings
  paths. This ticket adds no settings or MCP tools.

Operational, performance, compatibility, and testing boundaries:

- **Zero additional file operations (`performance.md`):** Incremental HUD and
  background-monitor reads, journal bookkeeping, owner indexes, and cursor
  checks are strictly memory-only with zero additional file I/O on hot
  interactive paths.
- **Bounded memory (`performance.md` Rule 1):** In-memory journal/tombstone
  buffers must be bounded by **both** entry count and byte size.
- **Frontend minimal updates (`performance.md`):** Single-row churn must patch
  affected DOM nodes by key without rebuilding unaffected chips/rows or
  introducing idle frame timers; preserve existing `dashboard-style.md` styling
  and `live-ui-workflow.md` guardrails (skip `/lead-mockup` because visual
  design is unchanged).
- **Compatibility (`release-compatibility.md`):** Maintain T0 transparency:
  - Legacy `/s/<id>/exec/jobs` and `/s/<id>/exec/bg/jobs` paths, auth, and
    payloads remain unchanged for old clients against a new server.
  - New clients fall back cleanly to legacy full routes when an old server
    returns `404` on incremental routes.
  - Zero persisted `exec_jobs` schema, column, or store-writer changes.
  - Record source-backed scenario verdicts during implementation before
    claiming T0.
- **Testing discipline (`testing.md`):** Use event-driven synchronization and
  `internal/wstestutil` bounded waits (no raw `time.Sleep`); gate new
  Node/Playwright tests behind `//go:build browser`; keep tests isolated from
  host `$HOME`/caches; run 2-vCPU race contention stress
  (`GOMAXPROCS=2 go test -race -count=5`) on changed concurrency-sensitive
  packages and `GOOS=windows go vet ./...`.

## Source Findings

Paths below are relative to `agents-plugin-tool/` at `95c13f4da4`.

1. **Subtree.** `internal/wsagent/exec_lifecycle.go:344-353,427-503` reads
   live or closed `Record.Label` with an ID fallback. Paths omit the root
   and include each descendant's own label. Cold summaries retain labels
   (`runner_closed_cache.go:46-68`). Spawn assigns label and display role
   (`spawn.go:157-160`). Lead initialization writes session metadata and
   returned state (`runner_create.go:504-548,605-606`). No later direct
   spawned-record label or role assignment was found. Title and role are
   absent from the tree projection. Edge changes alone bump the revision
   (`spawn.go:629`, `agent_delivery.go:747`). `cmd/ws-mcp/composer_exec.go:170-220`
   maps nodes but discards the identity in `OpenTree`, where the runner
   provides the live generation (`internal/wsagent/exec_seams.go:25-45`).
2. **Mutation publication.** `internal/execjob/hosted_launch.go:444-468`
   converts without a wake. Notify supplies Async (`hosted_hud.go:94-100`),
   which controls ended-job visibility (`dashboard-exec-hud.js:64-70`).
   `hosted_retention.go:76-85,214-215` can remove rows after earlier wakes
   (e.g. `hosted_hud.go:381-385`). Admission can prune and then roll back
   its new row (`hosted_launch.go:545-565`). The existing wake path also
   scans retained jobs for running counts and lock synchronization
   (`hosted.go:318-350`, `hosted_lock.go:236-263`,
   `hosted_lock_cleanup.go:75-92`). The dashboard broadcasts a revision
   (`internal/wsdashboard/daemon_runtime.go:199-222`).
3. **Lock-only changes.** `internal/wsdashboard/lock_routes.go:96-103` and
   `lock_wake_route.go:149-173` signal revision changes without IDs.
   `internal/execjob/hosted_lock_hud.go:8-37` enriches after unlocking using
   cached state, queue position, enqueue time, remote notice and outcome
   (`internal/wslockview/watch.go:18-59`, `remote.go:287`, `details.go:62-69`).
   The current `lockTracked` set covers active locks only. Fence lookup
   scans even ended jobs (`internal/execjob/hosted_lock_outcome.go:10-15,122-144`).
4. **Clients.** In `internal/wsdashboard/assets/`,
   `dashboard-bg-exec-monitor.js:374-444` serves both the popup and
   `dashboard-hud.js:16-21,695-715`. The controller copies its input,
   groups live jobs by owner and kind and times the next 60-second crossing
   (`frontend/src/hud-exec-badges.ts`, search `groupJobs`, `nextCrossingMs`,
   `createController`). `dashboard-composer-exec.js:537-637` rebuilds a lookup
   from the full list, verifies cwd and tracks pending exits across polls.
   `dashboard-exec-hud.js:533-565` orders answers, assumes snapshot absence
   and throws on 304. `dashboard-exec-hud-peek.js:72,528-539` sorts tabs
   and merges output replies into the list model.

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/tracker_delta.go:18,145-153,156-210`
  (`261117-feat-ws-tracker-view-summary-delta`): bounded generation ring,
  opaque daemon-epoch cursor, `304` on equal cursor, inline `reset` on
  stale/foreign/overflowed cursor, optional `TrackerProjectionHost` interface,
  and client fallback on `404` against an older daemon. Reuse the protocol and
  fallback discipline, **not** its whole-snapshot diffing in `publish`.
- `agents-plugin-tool/internal/wsdashboard/exec_hud.go:52-88` and
  `agents-plugin-tool/cmd/ws-mcp/composer_exec.go:170-240`: optional interface
  extensions (`ExecTreeService`, `ExecDescendantService`) layered on
  `ExecJobsService` without breaking minimal test fakes.
- `agents-plugin-tool/internal/execjob/hosted_hud.go` and
  `261122-feat-ws-exec-job-hud`: existing HUD summary model, stop-by-user
  state machine, peek offset polling, and `execjobs` opaque SSE revision wake.

## Prior Decisions

- 261122-feat-ws-exec-job-hud (done, Product Contract and Phase 2 Editions) constrains layout priority, request ordering, locality and output behavior.
- 261209-feat-agent-tree-hud-background-exec-badges (done, Decisions) constrains shared closed-popup reads, grouped selection and threshold scheduling.

- 2f08829e54 (2026-12-12, commit): "Owner-approved (3055)=b keeps the active safety cap at 200 while finished history uses a default 100 MiB resident budget, a 4096-row safety ceiling and a ten-job owner floor. T0 internal policy: no SQLite v1 schema, MCP arguments or protocol changes." — bearing: constrains
- 2f08829e54 (2026-12-12, commit): "A hard-budget prune may release more than 200 eligible rows at once, even when Delete fails: retaining output until tombstone capacity clears would violate the budget. Tombstones retain existing claim/write-fencing/retry and ID reservations; admission backpressure bounds growth while SQLite recovers." — bearing: constrains
- 2f08829e54 (2026-12-12, commit): "Resident accounting reads memory only: job struct plus 2 KiB bookkeeping, row/job strings and slice backing capacity ... No new stat, WAL-size or SQLite read on interactive paths." — bearing: supports
- d264e9a512 (2026-12-09, commit): "bgExecBrowserJob gains LockState/LockProfile/EnqueuedAt so fixtures can emit locked/ssh/queued jobs." — bearing: supports
- 261117-feat-ws-tracker-view-summary-delta (2026-11-18, done): prior art for epoch-cursor deltas, 304, inline reset and 404 fallback (see Prior Art) — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | execjob, wsagent, wslockview, cmd/ws-mcp, wsdashboard routes, dashboard scripts and frontend/src |
| scope.surface | cross-module | new optional service interface plus additive HTTP routes; legacy routes unchanged |
| scope.new_public_symbol | yes | optional delta interface and Hosted journal read methods (names open) |
| scope.new_type_contract | yes | cursor/delta response shape (proposal only, unsettled wire details) |
| scope.test_surface | new-files | journal, cursor and scale fixtures alongside exec_hud_perf_test.go, hud_exec_badges_browser_test.go and hud-exec-badges.test.ts |
| complexity.reuse_points | confirmed | tracker_delta.go protocol, ExecTreeService optional-interface pattern, cached lock projection, badge controller |
| complexity.side_effect_risk | high | every HUD-visible mutation path needs journaling; output chunks must stay wake-free |
| risk.correctness | high | cursor binding, tombstones, reset conditions, stop-state preservation |
| risk.fit | moderate | follows tracker_delta prior art but not its snapshot diffing |
| risk.test | high | 4096-job scale, race stress, mixed-version and browser tests |
| risk.security_or_contract | high | live auth before 304, T0 mixed-version compatibility |

## Phases

### Phase 1: Incremental exec HUD and background monitor updates

Implement end-to-end bounded incremental updates across `execjob`, `wsagent`
(subtree presentation generation), `wslockview`, `cmd/ws-mcp`, `wsdashboard`, and
the dashboard exec HUD / background monitor / composer-history / peek clients,
while keeping legacy full endpoints unchanged and preserving all retained
history and UI semantics.

Scope:

- **`internal/execjob`:**
  - Maintain incremental per-owner job indexes and running/finished counts plus
    a bounded in-memory ID/tombstone change journal (bounded by both entry
    count and byte size) with coherent state + cursor snapshots.
  - Audit and wire every HUD-visible mutation path (`hosted.go`,
    `hosted_retention.go`, `hosted_hud.go`, `hosted_launch.go`,
    `hosted_ops.go`, `hosted_lock_outcome.go`, `hosted_lock_cleanup.go`, and
    lock-only cached metadata transitions via `hosted_lock_hud.go` /
    `wslockview/projector.go`) while keeping `HolderEvent` `"output"` chunks
    free of global wakes (`hosted.go:662`).
  - Implement (3564)-(3566). Seed indexes from restored jobs, unwind failed
    admission, and keep HUD tombstones separate from store deletion retries.
    Use indexed owner counts in `RunningOwners` and `RunningAgentOwners` and
    avoid walking retained jobs in `syncLockJobs` for HUD-only wakes. Preserve
    retention selection, durable cleanup proof and notice behavior.
    Sequence coalesced `written` and `last_output_at` changes before
    answering any incremental reader as specified in (3565).
  - Support single-owner (all origins) and multi-owner/subtree (agent origin)
    incremental reads that return upserts + explicit tombstones for in-window
    cursors and explicit full resets for bootstrap, restart, stale/mismatched
    scope or generation, or journal overflow, never advancing a cursor past
    omitted changes and never truncating `Jobs`.
- **`cmd/ws-mcp/composer_exec.go` & `internal/wsdashboard/exec_hud.go`:**
  - Expose incremental reads via optional interface extension(s) on the exec
    HUD service while keeping `ExecJobsService`, `ExecTreeService`,
    `GET /s/<id>/exec/jobs`, and `GET /s/<id>/exec/bg/jobs` unchanged.
  - Bind cursors to daemon epoch, session open generation, owner/origin scope,
    and subtree presentation generation.
  - Verify live authorization (`TrustedWrite`, Origin/cross-site, hosted
    session, `Open`/`OpenTree`) **before** any cached or `304` response.
- **Dashboard JS clients (`dashboard-exec-hud.js`,
  `dashboard-bg-exec-monitor.js`, `dashboard-composer-exec.js`,
  `dashboard-exec-hud-peek.js`, plus `hudXk` consumer integration):**
  - Implement the (3567) TypeScript models and wire them into the dashboard,
    replacing per-wake full-array consumers and tab sorts.
    Bootstrap with full state, then fetch incremental changes using the latest
    cursor; handle `304` cleanly without throwing.
  - Apply incremental deltas by upserting changed rows, deleting only
    explicitly removed IDs, preserving pending stop IDs for unchanged/absent
    rows, preserving dismissal/fold/attention/pin/fade state, preserving
    selected peek tab and output offsets, and updating DOM nodes by key without
    full-list sorts or full DOM rebuilds on single-row churn.
  - Fall back transparently to legacy `/s/<id>/exec/jobs` and
    `/s/<id>/exec/bg/jobs` when an older server returns `404` on the new
    incremental endpoints.

Verification boundary:

- **4096-terminal + active scale & cost assertions:** Build a fixture with 4096
  retained terminal jobs plus active jobs; verify repeated single-row churn
  avoids full `Jobs` scans, full-history sorts, and full DOM rebuilds, keeps
  per-churn summary visits, encoded response bytes, and DOM mutations bounded,
  and performs zero additional file operations above the same authorized
  request guard (`wsstate.FileIOCounters`, `exec_hud_perf_test.go:22-37`).
  Include work on the wake path and client model visits. Distinguish existing
  retention and persistence work from the incremental HUD measurement.
  Measure and report concrete ring and response byte budgets and before/after
  metrics (including approved `O(history)` full reset cost).
- **Correctness & edge-case tests:**
  - Compare incremental results with the full routes after conversion with
    and without callbacks, out-of-admission pruning, bulk eviction, rejected
    admission, restore and deletion retry. Check scope isolation of tombstones
    and exact owner counts. A no-op prune emits no extra wake.
  - Retention eviction tombstones (`hosted_retention.go:214`) remove evicted
    rows on clients without dropping unchanged rows or pending stops.
  - Journal overflow (both entry cap and byte cap) and daemon restart trigger
    explicit inline full reset and never advance a cursor past omitted changes.
  - Stop-output races (concurrent stop, output polling, and incremental wake)
    preserve pending stop markers, peek selection, and output offsets.
  - Lock-only cached metadata transitions (`hosted_lock_hud.go`,
    `wslockview/projector.go`) propagate to locked jobs while output chunks
    (`hosted.go:662`) emit zero global HUD wakes.
    With independent owner and subtree cursors, read the same output-only
    change in both orders. Each reader must observe it before a subsequent
    304, including when the job ends before the second read.
  - Subtree topology and presentation changes invalidate/update background
    monitor rows and counts accurately. Include an ancestor label change with
    stable edges, cold records, concurrent changes, and unrelated roots.
    Exercise queue-peer movement, remote metadata and late fence attribution.
  - Check sub-minute badge crossings, mixed groups, hidden and closed popup
    recovery, pending selection on 304, and composer admission before and after
    the owner refresh. Cover unchanged IDs, stale and late replies, and
    fallback where the legacy route also refuses access.
  - Session closure rejects cached `304` via live auth; an old-generation or
    reused cursor after reopen rejects `304` and forces a fresh reset on the
    new generation, after which matching current-generation cursors under live
    auth may return `304`; unauthorized, non-local, and cross-origin requests
    are refused.
  - Mixed-version compatibility runtime tests: old client against new server
    (legacy full routes unchanged) and new client against old server (runtime
    `404` fallback to legacy full routes); verify zero persisted `exec_jobs`
    schema/writer changes for T0 proof.
  - Browser / Node tests (under `browser` build tag) verifying keyed DOM
    patching, dismissal/fold/attention preservation, peek offset preservation,
    composer `!` history tracking, and old-server fallback.
- **UI regression:** Compare result captures side by side with the existing
  [strip](../../assets/mockups/261122/exec-job-hud/index.html) and
  [tree badges](../../assets/mockups/261208/agent-tree-exec-badges/index.html)
  references using the landed tickets' priority and recessed-cell/cursor-blink
  settings. Preserve current behavior where the landed UI differs. No new
  visual design. For frontend changes run `npm run verify` and
  `node build.mjs` in `agents-plugin-tool/frontend/` before browser checks.
- **Concurrency & platform gates:** `GOMAXPROCS=2 go test -race -count=5` on
  changed concurrency-sensitive packages (`./internal/execjob`,
  `./internal/wsdashboard`, `./cmd/ws-mcp`, `./internal/wslockview` and
  `./internal/wsagent` where touched), `go test -tags browser ./internal/wsdashboard` for HUD/monitor
  browser & Node suites, and `GOOS=windows go vet ./...`.

### Result (0bb437d1c6) - 2026-12-13

Commits `5c342d4373..0bb437d1c6` on `impl/develop/attic-poser-ninth`. The
resume segment is `33c4aef3a3..0bb437d1c6`. This Result supersedes
`## Blocked (2026-12-12)` below, which is kept only as history. Hashes in
parentheses are SHA-256 prefixes of logs in the session scratch directory.

**Landed in the resume segment:**
- **Develop merge (`e2c144d0f5`):** `develop` `c2e266ef0d` was merged into
  the branch. The only conflict was in `internal/execjob/hosted_fence_test.go`
  (`TestHostedJobStoppedDuringItsHolderLaunchStaysUntilTheHolderGoes`). It was
  resolved by taking develop's version verbatim. These develop changes
  auto-merged unchanged:
  - holder cleanup, command spill and replay recovery gating
  - `launch_failed` Spawn replies and `removeScriptLocked`
  - the `MaxHistoryJobs` hard-limit override and the `reconcileUnlisted`
    retry loop
  - `lead_fake_test.go`, `daemon_runtime.go` and the testwait baseline

  Each new develop job-mutation path reaches `endLocked`, `snapLocked` or
  `hudRemoveLocked`, so the HUD journal publishes those mutations without new
  hooks.
- **Browser fixture fix (`0bb437d1c6`):** Base code in
  `testdata/exec-hud.browser.cjs` slept for a fixed time after the
  ended-state `setJobs`. Under load the old sleep read the previous job set
  and failed 2 of 3 isolated runs. The fixture now waits for a chip that only
  the new set has. The 12 s fade sleep became an awaited fade with a
  lower-bound timing assertion. After the fix the test passed 3 of 3
  (`4df1b234`). Go inputs match `e2c144d0f5`.

**Verification:**
- **Build and vet:** `go build ./...`, `go vet` on the five packages and
  `GOOS=windows go vet ./...` passed at `e2c144d0f5`.
- **Race runs:** each package ran in its own `ws/exec.locked` job with
  `GOMAXPROCS=2 go test -race`. Develop baselines ran at `c2e266ef0d`, which
  has no HUD code, in a separate pooled checkout.
  - `internal/execjob`, `-count=5` at `e2c144d0f5`: ok (415.9 s).
  - `internal/wslockview`, `-count=5` at `e2c144d0f5`: ok (29.7 s).
  - `internal/wsagent`, full package:
    - The full `-count=5` run was lost (details below). Following lead
      guidance, two runs replaced it.
    - The 40 HUD-related tests ran at `-count=5` and passed with zero race
      warnings and zero skips (`04f92884`). They come from
      `exec_hud_changes_test.go`, `exec_lifecycle_test.go`,
      `descendant_ids_test.go`, `closed_retention_test.go` and
      `native_discard_lifecycle_test.go`.
    - The full package ran at `-count=1` with zero race warnings and zero
      skips, at both `0bb437d1c6` (`0c86e492`) and develop (`ebae4d77`).
    - Both revisions failed only `TestCommonCodeHasNoHarnessNameBranch`
      (`harness_name_scan_test.go:633`). `spawn_live.go` contains `"pi:"`
      five times but the allowlist says four. The change came from develop
      commit `b9469c415c`, and both files are identical on develop.
  - `cmd/ws-mcp`, `-count=5` at `e2c144d0f5`: failed after 5,909 s with zero
    race warnings and zero skips (`a18c7ffe`).
    `TestToolCatalogTiersAndBudget` did not fail. Each of the four failing
    tests also fails on develop in isolated race reruns:
    - `TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement`, `:446`
      ("the report stayed held"): fails 5/5 on HEAD and 4/5 on develop. It
      also fails at pre-merge `33c4aef3a3` and passes without `-race`.
    - `TestHostedLauncherSurvivesReplacementAndRestartsRecordedBuild` fails
      5/5 on both revisions. This is an environment precondition: the
      embedded packages lack `generated/inventory.json`.
    - `TestHostedRemoteLockedWakeLifecycle` fails 0/5 on HEAD and 2/5 on
      develop.
    - `TestCompanionBrainPersonaChangeHookRotatesLiveBrainMechanically` fails
      4/20 on HEAD and 12/20 on develop.
  - `internal/wsdashboard`: the `-count=5` run at `e2c144d0f5` failed after
    7,751 s with zero skips (`294689bb`).
    - **Races:** all seven race warnings are one pair. Test bodies assign
      `f.d.config` after daemon start, for example at
      `companion_brain_activity_test.go:254`. The first-accept goroutine
      (`daemon_start.go:556`) reads it through `reloadAgentGlobalConfig`
      and `loadLockProfiles` (`lock_history.go:146`). This code is from
      develop and the HUD changes touch none of it.
    - **Full `-count=1` runs** show the same failure families and the same
      race pair, one warning each:
      - HEAD (`8a6dc018`) failed `Audit` ×2, `CommandModalFileOpBudget`,
        `InsightsPageTouchesNoFiles` and one race-flagged Companion test.
      - Develop (`caab33eb`) failed the same tests plus a third `Audit` case.
      - `git diff c2e266ef0d 0bb437d1c6` is empty for every involved file.
    - **Isolated 13-test set** at `-count=5`: identical failures and race
      pair on both revisions (develop `d96bfa41`, HEAD `c3e76396`).
    - **Credential and ProviderToken tests** fail in iterations 2–5. Develop's
      `self_metrics_test.go:94` registers the counter name
      `self_metrics_fixture`, and later startup logs then trip the
      `"fixture"` check at `credential_routes_test.go:194`.
    - **`TestBoardJSONGolden*` and `TestDevLiveRigStudioErrors`** failed 5/5
      only in the HEAD `-count=5` run. They pass at HEAD in the isolated
      `-count=5` runs and in the full `-count=1` run. A probable but
      unproven cause is the frontend reinstall and rebuild that ran in the
      same checkout during that run.
- **Lost wsagent run:** the full `-count=5` run hit the 11,000 s lock
  timeout with an empty log. An orphaned copy of the same `wsagent.test`
  binary kept the `go test` stdout pipe open after the main binary
  exited. The orphan had parent PID 1, identical arguments, the pre-scrub
  `WS_*` environment and 99% CPU while it reran the suite. Its spawner was
  not identified. Later runs build the binary with `go test -c` and write
  its output straight to a file.
- **Frontend:** `npm run verify` passed 3,589 of 3,592 tests with three
  optional skips. `node build.mjs` emitted 61 bundles and left the tree
  clean.
- **Browser tests:** at `0bb437d1c6` with Playwright 1.65.2, this command
  passed 39/39 top-level tests and 69/69 including subtests, with zero skips
  and zero race warnings (`246fc153`):

  ```
  go test -tags browser ./internal/wsdashboard -run '^(TestBgExecMonitorBrowser|TestBgExecTimesClient|TestComposerExec.*|TestExecCompletionRowBrowser|TestExecHUD.*|TestHUDExecBadgesBrowser|TestHUDCardBrowser)$'
  ```

  In the scale case, 4,104 rows and every tab survived three owner exit-code
  changes. Each change sent 430 bytes and removed no tabs.
- **Environment finding:** under Playwright 1.60.0 the three
  `TestExecHUDChanges*Browser` scripts hang in `Response.finished()` until
  the 180 s kill. The hang also occurs at `33c4aef3a3` and with `f2be0ad599`
  reverted. Point `WS_PLAYWRIGHT_MODULE` at Playwright 1.65 or newer.

**Review:** fresh read-only `code-review-lite` and
`code-review-performance:medium` passes over `b427a5966d..e2c144d0f5` found
no Critical or Important issues. Five Minor observations remain open:
- The PID is stored after the `launch_failed` wake. This matches develop, and
  PID is not a HUD field.
- The output ring is copied while `h.mu` is held.
- On every prune, a stuck terminal script retries `os.Remove` while `h.mu` is
  held.
- Two walks over `h.jobs` could be combined.
- Startup reconcile holds no lock between Scan and List.

The performance pass did not measure lock hold time on develop's recovery and
`launch_failed` paths; develop's own review covers them.

**Decisions:** Took develop's fence test verbatim. Replaced the fixed browser
sleeps with event waits. Per lead guidance, replaced wsagent's full
`-count=5` run with a full `-count=1` run plus `-count=5` on the HUD tests.
Recorded each develop-baseline failure as pre-existing instead of waiving it.
No HUD-specific failure or race warning remains.

## Blocked (2026-12-12, superseded 2026-12-13)

Superseded by the Phase 1 `### Result (0bb437d1c6) - 2026-12-13` above.
Retained as history.

Phase 1 remains open at `b427a5966d` on `impl/develop/attic-poser-ninth`.
The required `GOMAXPROCS=2 go test -race -count=5` package runs passed for
`internal/execjob` and `internal/wslockview`. Three packages still lack a
passing full run. The following failures were recorded on earlier inputs.
The hashes below identify log or diagnostic SHA-256 prefixes.

- `internal/wsagent` at `525d9ee2f8` plus in-progress HUD tests reported
  one race warning (`harness_switch_durable_matrix_test.go:427` against
  `compaction.go:434`), a sanitizer diagnostic, a checkout failure and a
  two-hour timeout with two skips (`d66d3414`, diagnostic). The next run
  (`edd4d791`, 2,949 stable inputs) had three directory probe failures and
  one holder sequence change from 2 to 3, 30 skips and no warnings.
- `cmd/ws-mcp` had 11 failures in persona rotation, daemon replacement and
  remote lock lifecycle, 65 skips including subtests and no warnings
  (`f01118a6`). Two generated HUD modules changed between its input checks.
- `internal/wsdashboard` had 20 top-level failures, 145 skips including
  subtests and two Companion data race warnings (`6ba17f64`). Four failures
  were service-fake file counts. The others involved Companion, launcher,
  route, running-daemon and ledger tests. Two generated modules, two cost
  test files and the monitor script changed between its input checks.

### Scoped evidence

Focused five-count race checks passed 20 wsagent, 45 cmd/ws-mcp and 135
dashboard cases. At `831dac843b` the dashboard tests joined setup work
before measurement and recorded zero extra file operations over 1,380
warm requests (`ed76fda3`). The Go build, Windows cross-vet, timer guard
and browser tag checks passed. These results do not determine the causes
of the full-run failures or satisfy that gate.

At `5ff170b432` frontend verification passed 3,583 tests with three optional
skips and the build emitted 61 bundles. At `f2a5f206ef` all three new
Chromium cases passed individually. The logs show inner exit code 0. The
author reported outer exit code 0. With 4,104 jobs, each exit-code
change transferred 430 owner bytes versus 839,925 previously and retained
all tabs. The separate local Hosted overlay retained all 4,104 rows and
tabs through ten output changes. Whole-page layout counts did not show
a consistent improvement. The Hosted and projector journals each cap at
8,192 entries, with respective accounting limits of 1 MiB and 512 KiB.
The 256 KiB response limit applies to deltas. An explicit full reset can
still enumerate and transfer the entire retained scope.

The old client exercised the unchanged full routes. Its obsolete drawer
wait timed out and a separate check of the shipped command modal passed.
Against old handlers, both new routes returned 404 and the full routes
returned 200. `internal/execjob/hosted_store.go:23–30,88–98,225,328,364`
keeps the same schema and writers. Both reopen directions restored 4,104
rows from the shared fixture (`5c342d4373` and `56b0ec57fd`, `456b0abc`).

The existing browser and Node group passed 14 of 15 cases (`a7d00ddb`).
Opening the monitor with no running jobs left the idle class set. Older source
has the same omission, but we did not run this case on the base revision.
Expanded styling raises opacity (`dashboard-rail-leads.css:170`), so the
class failure alone cannot prove visible dimming.
After `f2be0ad599` refreshed the badge on open, the unchanged completion
case passed alone (`95da87de`). There was no full group rerun.

Seven pre-fix `f2a5f206ef` pairs showed either a closed monitor or a
nonzero running count, outside the zero-count opening change.
Three light strip captures showed a dark app. Two other light-labelled pairs
were dark on both sides. Only three browser fixtures changed in `b427a5966d`.
All three cases passed with shell and frame palette checks (`9d02510e`,
outer tool success reported by the author). Light strips and compact
views follow the shipped layout priority. The popup comparison covers the
light list only. No exact light reference shows the tail and stop control.

The correctness and performance reviewers completed one source pass on
`5c342d4373..b427a5966d` with no Critical or Important findings. They did
not run tests or inspect the external logs. The four correctness and eight
performance observations remain Minor. They include the output mutex,
late replay pressure, lock wake timing and scope, tree revalidation,
legacy fallback, tab selection and measurement limits. In particular,
testing fresh channels adds no independent negative evidence. The event
waits and exact held snapshots establish the ordering in
`exec_hud_changes_browser_test.go:462–500` and
`testdata/exec-hud-changes.browser.cjs:369–374`.

Resume after a causal fix or relevant input change permits verification
of the outstanding package runs. Keep the phase open until the required
checks pass.

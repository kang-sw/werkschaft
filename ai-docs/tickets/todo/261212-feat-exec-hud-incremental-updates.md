---
title: "ws/exec HUD 및 백그라운드 실행 모니터 증분 업데이트"
related:
  261122-feat-ws-exec-job-hud: landed Exec HUD backend routes, SSE revision wake, peek output read, and UI strip this ticket optimizes
  261117-feat-ws-tracker-view-summary-delta: prior art for additive epoch-cursor deltas, 304 no-change answers, inline full resets, and old-server fallback
---

# Exec HUD and Background Exec Monitor Incremental Updates

## Background

Hosted `ws/exec` retention now allows up to `HostedMaxHistoryJobs = 4096`
finished jobs globally under a `HostedMaxResidentBytes = 100 MiB` resident
budget, with a separate `HostedMaxJobs = 200` concurrent active job ceiling
(`agents-plugin-tool/internal/execjob/hosted_types.go:318-321`). Because the
HUD list routes still build, sort, serialize, transfer, and apply the entire
retained job history on every change, ordinary single-job churn scales with
total retained history instead of with the changed rows:

- **Backend full-history scan, enrichment, and sort:** `Hosted.Jobs`
  (`agents-plugin-tool/internal/execjob/hosted_hud.go:124-153`) and
  `Hosted.JobsForOwners` (`hosted_hud.go:147-186`) scan all of `h.jobs`, copy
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

Scope notes on other manuals: `config-settings-ui.md`, `ws-mcp.md`, and
`frontend-typescript.md` do not apply unless implementation introduces config
keys, MCP tool changes, or TypeScript modules under `frontend/`.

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
- **Source gaps to resolve during fact population (before `ready/` promotion):**
  1. `wsagent.Runner.DescendantRevision()`
     (`internal/wsagent/exec_lifecycle.go:344-353`) currently increments only
     on spawn-tree edge additions/removals, not on conversation label/path
     presentation changes returned by `Subtree(replyID)` (`:427-480`). Verify
     all label/title/role mutation sites so the subtree presentation generation
     covers both topology and presentation changes.
  2. `hosted_launch.go:449` sets `j.row.Notify = true` on sync-to-async
     conversion (which controls `HostedSummary.Async` and `xhSkipSyncAgent`)
     without calling `runningChanged()`. Verify whether conversion and
     out-of-admit pruning (`pruneBeforeAdmit` in `hosted_retention.go:76-85`)
     must both journal entries and emit `runningChanged()` wakes.
  3. Lock projection updates currently call `d.ExecJobsChanged()` from
     `internal/wsdashboard/lock_routes.go:100` and `lock_wake_route.go:172`,
     while `Hosted.summaryLockView` reads cached projection memory on demand
     (`hosted_lock_hud.go:8`). Verify how lock-only metadata transitions are
     indexed or matched to affected locked job IDs without scanning all 4096
     jobs.
  4. Verify `hudXk` (`window.WsHudExecBadges` in `dashboard-hud.js:17,695`
     fed by `dashboard-bg-exec-monitor.js:405`) and `bangHistOnJobs` /
     `histFetchJobs` (`dashboard-composer-exec.js:591-619`) expectations when
     migrating from full-array replacement to incremental client models.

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

## Phases

### Phase 1: Incremental exec HUD and background monitor updates

Implement end-to-end bounded incremental updates across `execjob`, `wsagent`
(subtree presentation generation if needed), `cmd/ws-mcp`, `wsdashboard`, and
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
  - Bootstrap with full state, then fetch incremental changes using the latest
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
  and performs zero additional file operations (`wsstate.FileIOCounters`).
  Measure and report concrete ring and response byte budgets and before/after
  metrics (including approved `O(history)` full reset cost).
- **Correctness & edge-case tests:**
  - Retention eviction tombstones (`hosted_retention.go:214`) remove evicted
    rows on clients without dropping unchanged rows or pending stops.
  - Journal overflow (both entry cap and byte cap) and daemon restart trigger
    explicit inline full reset and never advance a cursor past omitted changes.
  - Stop-output races (concurrent stop, output polling, and incremental wake)
    preserve pending stop markers, peek selection, and output offsets.
  - Lock-only cached metadata transitions (`hosted_lock_hud.go`,
    `wslockview/projector.go`) propagate to locked jobs while output chunks
    (`hosted.go:662`) emit zero global HUD wakes.
  - Subtree topology and presentation changes invalidate/update background
    monitor rows and counts accurately.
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
- **Concurrency & platform gates:** `GOMAXPROCS=2 go test -race -count=5` on
  changed concurrency-sensitive packages (`./internal/execjob`,
  `./internal/wsdashboard`, `./cmd/ws-mcp`, and `./internal/wsagent` if
  touched), `go test -tags browser ./internal/wsdashboard` for HUD/monitor
  browser & Node suites, and `GOOS=windows go vet ./...`.

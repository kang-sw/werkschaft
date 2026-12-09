---
title: "데몬 부트업·리로드 지연 해소: 비활성 세션 지연 로드, 은퇴 Pi 아카이브 철거 및 증분 초기 인덱싱"
related:
  261111-bug-ws-dashboard-daemon-idle-cpu-windows: sibling daemon performance work covering idle CPU polling; this ticket addresses startup/reload latency and file-op amplification
  261117-research-ws-daemon-file-touch-map: prior file-touch inventory context; this ticket targets concrete startup restore and initial-indexing amplification sites
  261208-feat-ws-dashboard-stream-single-parse-and-dom-memory-bounds: frontend renderer DOM/memory bounds; this ticket targets Go daemon startup and session-index residency
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0e828affd8c848ae
sage-review-completeness-reviewed: 0e828affd8c848ae
completed: 2026-12-09
---

# Daemon Bootup & Reload Latency: Lazy Inactive Restore, Retired-Pi Archive Removal, and Incremental Indexing

## Background

On Windows machines with AhnLab V3 (where every file-system touch incurs 10-100x syscall overhead), `scripts/dev.py rerun daemon` / `StartDaemon` was observed taking **273.6 s** (nearly 5 minutes) on reload:

- `Restore agent records`: **207.4 s** (76% of startup; **31,281** process-wide file ops during interval)
- `Initial indexing`: **131.3 s** (**99,261** process-wide file ops during interval: 48,389 stats, 32,097 reads)
- `Shutdown`: **33.2 s**

An in-memory SQLite reconstruction and filesystem inventory on the live dogfood machine (2026-12-09 11:51 KST) revealed why startup file operations explode even though the active session count is small:

- **Active population is tiny:** persisted `turn_open=true` = **10**, persisted holder ID present = **33**, unclosed leads = **42**, unclosed children with a holder or open turn = **30**.
- **Retained on-disk inventory is 5,307 records / 5,309 directories:** `4,976` common `agent_records` + `331` private `durable_agent_records` (`3,043` closed + `2,264` unclosed), including **2,191** processless, turnless parked children (`internal/wsagent/runner_park.go:15, :45` intentionally parks quiet children without `ended_at`) and **609** retired Pi records.
- **Concrete N x M amplification paths identified in source:**
  1. **Retired Pi archive sync, restore, and re-fingerprinting (`internal/wsagent/runner_startup.go:152, :228`, `pi_history_archive.go:33, :113`, `pi_history_stamp.go:41`):** startup runs `restoreRetiredPiHistory` and handles every retired Pi record through `archiveRetiredPiHistory`, which even on the cached fast path fingerprints 3 source files, lists the ring, and stats its latest entry when present on the cacheable closed/holderless path (up to 4 lstats plus a listing per eligible record; `agents-plugin-tool/internal/wsagent/pi_history_archive.go#L69-L85`, `agents-plugin-tool/internal/wsagent/pi_history_stamp.go#L41-L113`). This archive-copy machinery was originally added as a v0.51.2 rollback T2 shield (`e43298476`) and is now obsolete.
  2. **Parked children defeat `HydrateFromSnapshot` cold-skip (`internal/wsagent/runner_park.go:111, :128`, `internal/wsdashboard/index_persistence.go:61, :75, :235`):** `registerParkedLocked` installs an ownership sentinel included in `OwnsLive`, which makes `cold=false` and marks unended parked children `retry=true`, forcing initial full `agent_sessions.go:389-717` probes (directory stat, output-rate warm, snapshot read, 3 model-evidence path stats, ring entry fingerprinting `ring_store.go:1121`, inbox + drained-inbox listings).
  3. **Unfiltered directory listing & eager closed hydration (`internal/wsdashboard/registry.go:423, :454`, `index.go:342, :355`, `internal/wsagent/runner_startup.go:121, :476`):** `Initial indexing` enumerates all 5,309 retained session directories (the initial `Index.Refresh` already runs in the background `d.poll` goroutine started alongside `Serve`, `daemon_start.go:571-585`, `daemon_runtime.go:260-274`, so it overlaps serving but holds the `Loaded`/`InitialRefreshDone` barriers; the pre-accept blocker is Runner restore through `StartForPublication` at `daemon_start.go:484` plus `HydrateFromSnapshot`), `StartForPublication` -> `hydrateClosedRows` eagerly hydrates closed presentation rows after HTTP accept, `agents-plugin-tool/internal/wsagent/runner_closed_cache.go#L318-L327` scans `DurableAgentRecords()` instead of point-looking up by ID, and resident sessions trigger nested `observed_sources.go:135` `model-evidence/*.json` opens plus Windows directory watches (`runner_conversation.go:441`, `watch_windows.go:46`).
  4. **Non-exclusive startup phase metrics (`internal/wsstate/startup_phase.go:11`):** current startup phase counters record process-wide deltas rather than per-site operation counts and iteration counters (`decoded`, `closed`, `pi_skipped`, `parked`, `resident`, `registrations_listed`, `cached_skipped`, `full_reads`), preventing exact per-loop attribution across reloads.

## Decisions

- **Integrated startup optimization and instrumentation scope (`(3038)=a`):** Deliver lazy inactive/parked/closed session restore, retired-Pi archive removal, incremental/active-first initial indexing, and per-site startup/shutdown phase instrumentation in one coordinated ticket rather than piecemeal patches.
- **Active-only startup RAM residency principle (owner directive 2026-12-09):** Keeping hot/active working-set state in RAM avoids Windows AV/V3 latency on interactive paths; inactive, parked, and closed historical sessions must not be eagerly preloaded into RAM at startup and must hydrate lazily on explicit user access or explicit revive.
- **Active-first synchronous startup + lazy/throttled background cold indexing (`(3047)=a`):** `StartDaemon` synchronously restores and indexes only active sessions (live holder, open turn, or active hosted leads) and accepts HTTP immediately; uncached cold/ended registrations hydrate lazily on access or trickle in via a bounded background pass.
  - Rejected: Keeping synchronous `Initial indexing` over all cold/ended directories before HTTP accept (`(3047)` Option b) — leaves cold-cache and post-upgrade boots blocked on all historical directories.
  - Premise correction (populator/design review): the initial `Index.Refresh` already runs after accept in `d.poll`; only `HydrateFromSnapshot` and Runner restore run before accept. "Active-first" therefore means (1) Runner restore before accept does per-record work only for active records and (2) the existing post-accept `Refresh` orders active registrations first and skips cached cold rows; no new index work is added before accept.
- **Separate parked ownership (`OwnsParked`) from live ownership (`OwnsLive`) (`(3048)=ok`):** Distinguish parked-child ownership from live ownership so `HydrateFromSnapshot` (`internal/wsdashboard/index_persistence.go:61, :75`) treats processless/turnless parked children as cold-eligible (`retry=false`) and skips initial full `agent_sessions.go` disk probes without altering parked-child lifecycle semantics (`runner_park.go:15, :111, :128, :138`).
  - `OwnsParked` is an additional predicate consumed only by the `HydrateFromSnapshot` cold/retry decision; `OwnsLive` keeps returning true for parked children (`Index.effective` liveness projection `index.go:201-208`, `RemoteSessionClass` in `remote_mail.go:49-71`, `insights_backfill.go:36-40`, `refreshListed` revalidation skip `index_persistence.go:223-234`, and the `21c3a171` no-false-negative invariant depend on it). Because `cold` also requires `!eff.Live(now)` and `Index.effective` stamps `HeartbeatAt=now` for any owned-live session, the cold decision must evaluate parked children's liveness without that projection, not only swap the `owned` term.
  - Rejected: Stamping `ended_at` on parked registrations — would break parked-child wake/unpark invariants.
- **Remove obsolete retired-Pi archive sync, restore, and fingerprinting logic; delegate 609 historical Pi records to generic lazy closed-session reading (`(3049)=a`):**
  - **Obsolete code to retire:** Delete `internal/wsagent/pi_history_archive.go`, `internal/wsagent/pi_history_stamp.go`, `internal/wsagent/pi_history_identity_windows.go`, `internal/wsagent/pi_history_identity_unix.go`, `internal/wsagent/pi_history_stamp_test.go`, and remove startup calls to `restoreRetiredPiHistory` (`runner_startup.go:152`) and `archiveRetiredPiHistory` (`runner_startup.go:228`) along with archive-stamp binding/loading wiring used exclusively by those deleted files. Update `pi_history_test.go` and `meta_sqlite_test.go` to remove obsolete rollback-archive sync tests while keeping holder, worktree-occupancy, and purge-intent safety tests intact.
  - **Startup & read behavior:** Startup performs **zero** Pi archive/source file ops. Retired Pi records remain explicitly recognized as ended/retired in `runner_startup.go:228` (never falling into ordinary open-record restoration, keeping `errPiRetired` at `runner_create.go:46`, `retiredPiRow`/`endedPiRow` at `wsdashboard/pageview.go:528, :532`, retired holder tracking & orphan exclusion at `agent_spawn.go:412, :426, :474` and `runner_startup.go:584, :647`, and retention exemption at `wsdashboard/registry.go:558, :596`, `meta_routes.go:343`, `pageview_rail_row.go:253`). Their state and transcripts remain lazily readable on explicit open or `pi.list`/`pi.transcript` call (`mcp/pi_tools.go:40, :52`, `mcp/server_dispatch.go:575`) via the generic `wslive` ring and closed-state readers (`runner_state.go:203, :251`, `runner_closed_cache.go:314`, `spawn.go:619`).
  - **Preserved surfaces:** Keep `PrepareWorktreeHistoryPurge` (`internal/wsagent/pi_history_purge.go:39-40`, `internal/wsdashboard/railworktreedelete.go:701, :718`) intact because it also persists generic retained-release closures (removing only any dead archive-copy hook); keep the active `pi-rpc` backend (`internal/wsagent/pirpc.go:25`) untouched; keep existing SQLite tables (`retired_pi_archives` at `agents-plugin-tool/internal/wsmeta/store.go#L375-L395`, purge table at `agents-plugin-tool/internal/wsmeta/store.go#L369-L372`) in the schema without destructive `DROP TABLE`.
  - Rejected: Full removal of retired-Pi readers and `pi.list`/`pi.transcript` (`(3049)` Option b) — breaks the retained API and history-read contracts; T3 specifically denotes an enforced old-version boundary and T4 denotes unreadable old history (`ai-docs/manuals/release-compatibility.md#L60-L65`). Retaining `pi_history_archive.go`/`pi_history_stamp.go` with deferred pre-sweep verification (`(3049)` Option c) — preserves obsolete v0.51.2 rollback-copy machinery unnecessarily.
- **Leftover `retired-pi-history/` archives stay inert on disk; worktree purge removes them by path (`(3059)`, follows from `(3049)=a`):**
  - Startup performs no archive-only restore, `.previous` recovery, or purge-intent completion. Every `0.52+` startup already ran `restoreRetiredPiHistory`, so no archive-only session is stranded at upgrade; the remaining case (a pre-`0.52` rollback deleting session directories) is the v0.51.2 rollback shield that `(3049)=a` retired. No one-time migration and no bulk deletion of the archive root.
  - `PrepareWorktreeHistoryPurge` keeps its purge-intent protocol (`BeginRetiredPiPurge` before deletion, `FinishRetiredPiPurge` from `CompleteWorktreeHistoryPurge`) but decides archive presence by an `Lstat` of `retired-pi-history/<id>` (and its staged/previous siblings) for each ended id at purge time, and loads purge intents lazily on first purge, instead of reading the startup-populated `piArchiveIDs` / `piCompleteArchives` maps, which are removed. This keeps an older `0.55.x` binary's startup restore (`e4329847`) from resurrecting a session the new binary purged, which the T0 verdict below requires. A pending intent left by a crash is completed on the next purge of the same worktree.
  - Rejected: Dropping archive removal from the purge path - an archive would outlive its worktree and an older-binary rollback would restore the purged session. One-time lazy migration of archive-only sessions - no population remains to migrate after `0.52+` boots.
- **Index barriers stay whole-registry (`(3060)`, follows from `261203-feat-wsmeta-sqlite-session-index-cold-start` and `e357a787`):** Under `(3047)=a`, `Index.Loaded()` and `Daemon.InitialRefreshDone()` close only after the background pass has completed the whole-registry listing and offline addition/replacement/deletion reconciliation, not after the active-first pre-accept pass. Operations gated on them (rail-layout forget of unknown rows `rail_layout_route.go:104`, `hierarchyReady` authority `index.go:406`, hire enable `session_hire.go:212`, `session_hire_routes.go:188`, startup mailbox relief `cmd/ws-mcp/dashboard.go:512`, remote-mail reconcile and bridge start `cmd/ws-mcp/dashboard.go:519`, remote-mail index gate `cmd/ws-mcp/remote_mail.go:78`) keep waiting for that barrier. Throttling applies only to row hydration after the barrier: the listing and reconciliation that close the barrier must be no slower than today's initial refresh, so these consumers do not start later after a reload.
  - Rejected: Closing the barriers after the active-only pass - the rail layout would drop unread rows as forgotten (`Index.Loaded` doc, `index.go:397-399`) and an incomplete listing would decide holder/authority absence (`e357a787`).
- **Memoize startup worktree-binding verification per distinct bound path (`(3057)=a`):** `startWithServing` keeps `resolveAgentBinding` + `deadBindingRefusal` for every unclosed record before `coldParkable` (`runner_startup.go:247-255`, `runner_park.go:63-71`), so dead-bound parked candidates are still closed at startup through `closeDeadAtStart` with a persisted `DeadBindingClosure`. Within one startup scan, the path I/O (`canonicalWorktreePath` `EvalSymlinks`, `wsgit.ContainingCheckouts` ancestor `Lstat`s, release-marker reads, `CheckoutRegistrationGone` `Lstat` + gitfile read; `worktree_release.go:173-181`, `worktree_released.go:158-199`, `agent_spawn.go:543-553`) is computed once per distinct canonical root/cwd/checkout and reused; the per-record `BoundBeforeRelease` comparison stays per record. These calls go through `wsstate` wrappers so the per-site counters attribute them. Semantics are unchanged; restore acceptance is `O(active + distinct bound paths)` file operations.
  - Rejected: (b) Skipping binding resolution for parked candidates at startup and closing them from the unpark gate or a background pass - leaves dead-bound parked children listed parked and counted by occupancy/release logic until reached. (c) Keeping the unmemoized per-record loop and dropping the `O(active)` acceptance for Runner restore.
- **Remove eager post-accept `hydrateClosedRows` and add SQLite durable point lookup (`(3050)=ok`):** Remove eager `StartForPublication` -> `hydrateClosedRows` (`runner_startup.go:121, :476`) so closed presentation rows hydrate on demand via `Runner.Get`, and replace the `DurableAgentRecords()` full-table scan in `agents-plugin-tool/internal/wsagent/runner_closed_cache.go#L318-L327` with a point lookup by ID.
  - Rejected: Keeping eager post-accept hydration and full-table durable scans — hydrates unhydrated records retained in `r.closed` after HTTP accept, subject to the existing warm/pinned/cold-cache retention policy (`agents-plugin-tool/internal/wsagent/runner_startup.go#L476-L516`, `agents-plugin-tool/internal/wsagent/runner_closed_cache.go`).
- **Compatibility tier: T0 transparent (`(3049)=a`, `(3051)=ok`):**
  - SQLite schemas (`agents-plugin-tool/internal/wsmeta/store.go#L369-L395`, `agent_records`, `durable_agent_records`), on-disk session registration/snapshot/`wslive` ring formats, and `pi.list`/`pi.transcript` MCP contracts remain unchanged.
  - Directional verdict: an older `0.55.x` binary opening the same store reads all tables and session files cleanly without error or data loss; reopening with the new binary reads all existing active, parked, closed, and 609 retired Pi sessions lazily without losing readable history.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Required manuals (read before editing under `agents-plugin-tool/internal/`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
- **Visibility & authorization invariants:** `Runner.List` (`runner_operations.go:60`), `agent.list` (`agent_spawn.go:582`), and `session.children` (`internal/mcp/session_auth.go:511`) must preserve complete session/child visibility and authority checks from lightweight metadata without reviving parked or closed conversation loops.
- **Wake & revive invariants:** Parked children must retain reliable on-demand wake on incoming mail (`WatchParked` -> `unparkIfGen`, `runner_park.go:138`), dashboard inbox writes (`InboxChanged`, `inbox_routes.go:276`), and explicit conversation actions (`conv(id)` -> `unpark`, `runner_conversation.go:102`, `runner_park.go:209`).
- **Retired-Pi safety invariants:** Retired Pi records must never enter ordinary open/live conversation restoration (`runner_startup.go:228`); retired-holder orphan exclusion (`runner_startup.go:584, :647`, `agent_spawn.go:412, :426, :474`), worktree retained-release closure persistence (`pi_history_purge.go:39-40`), `pi.list`/`pi.transcript` (`mcp/pi_tools.go:40, :52`), and the active `pi-rpc` backend (`wsagent/pirpc.go:25`) must remain intact.
- **Out of scope (`(3051)=ok`):** Live `2.47 GB` RAM heap attribution (requires an independent Go `pprof` heap profile), disk-tier `audit RAW cap` warning (`1.35 GB > 1.07 GB`, `internal/wsauditstore/retention_policy.go:138`, `limits.go:54, :72`), `scripts/dev.py` fast-reload CLI options, and Electron renderer boot profiling are excluded from this ticket.
- **Verification discipline:** Follow `ai-docs/manuals/testing.md` (event-driven synchronization, no real-time sleeps in unit tests) and verify Go packages on `w5090` via `ws/exec.locked` with `-race` on changed packages.

## Prior Decisions

- 020f68ce (2026-12-04, commit): "Index.refreshListed enforces 1h/24h revalidation even when registration cache lacks directory stamp metadata" — bearing: constrains
- 25d32cf7 (2026-12-03, commit): "Runner.Get now hydrates snapshot/observed evidence into closedIndex and preserves it across future LRU eviction." — bearing: supports
- 261203-feat-session-retention-180d-bottlenecks-and-bin-gc (2026-12-03, commit): "Summary scans stay free of record/snapshot disk reads; explicit detail and mutation paths decode full records before any write-back." — bearing: constrains
- 261203-feat-wsmeta-sqlite-session-index-cold-start (2026-12-03, commit): "reconcile offline additions, replacements, and deletions before existing Loaded/InitialRefreshDone barriers." — bearing: constrains (barrier semantics settled by `(3060)`)
- 213f6504 (2026-11-27, commit): "binds wake callbacks to the exact convGen incarnation via unparkIfGen(id, gen)" — bearing: constrains
- 21c3a171 (2026-11-27, commit): "concurrent OwnsLive calls acquire zero locks and never observe a false negative across live->parked->unparked transitions." — bearing: constrains
- e357a787 (2026-11-24, commit): "An unscanned or incomplete listing cannot prove a named holder has exited." — bearing: constrains
- e4329847 (2026-11-24, commit): "A sibling retired-pi-history/<reply-id> survives that deletion, and the next 0.52 startup restores the record, registration, snapshot, transcript ring and daemon-owned Pi JSONL." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/runner_startup.go, agents-plugin-tool/internal/wsdashboard/index_persistence.go, agents-plugin-tool/internal/wsmeta/store.go |
| scope.surface | cross-module | Runner ownership consumed by dashboard; wsmeta point lookup and wsstate telemetry |
| scope.new_public_symbol | yes | OwnsParked proposed in Decisions and Phase 1 |
| scope.new_type_contract | yes | Separate OwnsParked ownership predicate and durable point lookup; exact signatures remain to be implemented |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/runner_startup_test.go, agents-plugin-tool/internal/wsdashboard/index_persistence_test.go, agents-plugin-tool/internal/mcp/pi_tools_test.go |
| complexity.reuse_points | confirmed | Read Runner.Get, closedStateWithCommands, Transcript, HydrateFromSnapshot and refreshListed |
| complexity.side_effect_risk | high | Changes recovery ordering, parked ownership, archive recovery and HTTP publication timing |
| risk.correctness | high | Preserve wake generation fences, history, holder occupancy and complete lightweight visibility |
| risk.fit | moderate | Extends existing cold cache and parked lifecycle across wsagent, wsmeta and dashboard |
| risk.test | high | Requires synthetic population, race coverage and Windows file-operation evidence |
| risk.security_or_contract | high | Preserve session authorization and retired Pi read APIs while changing recovery |

## Phases

### Phase 1: Per-site startup instrumentation, retired-Pi archive removal, and lazy inactive restore (`wsstate`, `wsagent`, `wsmeta`)

1. **Per-site startup & shutdown counters (`internal/wsstate/startup_phase.go`):** Extend startup/shutdown phase telemetry to record exact per-site iteration counts (`decoded`, `closed`, `pi_skipped`, `parked`, `resident`, `registrations_listed`, `cached_skipped`, `full_reads`) alongside per-site file-operation deltas distinct from process-wide background counters, covering both restore/index startup phases and shutdown flush attribution.
2. **Retire obsolete Pi archive sync/restore/fingerprinting (`(3049)=a`):**
   - Delete `internal/wsagent/pi_history_archive.go`, `internal/wsagent/pi_history_stamp.go`, `internal/wsagent/pi_history_identity_windows.go`, `internal/wsagent/pi_history_identity_unix.go`, and `internal/wsagent/pi_history_stamp_test.go`.
   - Remove startup calls to `restoreRetiredPiHistory` (`runner_startup.go:152`) and `archiveRetiredPiHistory` (`runner_startup.go:228`), keeping the explicit retired-Pi branch in `runner_startup.go:228` so retired Pi records register as lazy closed historical records (preserving retired-holder tracking, orphan exclusion, `errPiRetired`, retention exemptions, `pi.list`/`pi.transcript`, generic `wslive` ring transcript reading, `PrepareWorktreeHistoryPurge` generic closure persistence, and active `pi-rpc`).
   - Keep `wsmeta` SQLite tables in schema (T0) without startup archive-stamp loading/writing work.
   - Rework `PrepareWorktreeHistoryPurge` per `(3059)`: per-id `Lstat` archive presence at purge time and lazy purge-intent loading replace `piArchiveIDs` / `piCompleteArchives`; leave `retired-pi-history/` contents otherwise untouched.
3. **Active-only restore residency & lazy closed hydration (`(3048)=ok`, `(3050)=ok`, `(3057)=a`):**
   - Separate `OwnsParked` from `OwnsLive` (`runner_park.go:111, :128`) while preserving `WatchParked` / `InboxChanged` / `conv(id)` unpark wake paths.
   - Memoize startup binding-verification path I/O per distinct canonical root/cwd/checkout within the scan and route it through `wsstate` wrappers, keeping verification and `closeDeadAtStart` for every unclosed record (`(3057)`).
   - Directory watches (`runner_conversation.go:441`, `watch_windows.go:46`) are installed only from `startConvWith` for non-parked open records, and nested `model-evidence/*.json` reads (`observed_sources.go:135`) belong to the dashboard full-read path (Phase 2). Change these sites only if the item 1 per-site counters show residual startup watches or reads for inactive/parked/closed records.
   - Remove eager post-accept `hydrateClosedRows` (`runner_startup.go:121, :476`), keeping the effect of its `wakeSpawnParents` nudge (`spawn_live.go:216-239`): closed children shown in a resident parent's spawn panel resolve snapshot-derived context, usage, and observed-model fields through the on-demand hydration path when the panel reads them. Replace the `DurableAgentRecords()` full-table scan in `agents-plugin-tool/internal/wsagent/runner_closed_cache.go#L318-L327` with a SQLite point lookup by ID.
4. **Verification:** `go test -race` on `w5090` covering `internal/wsstate`, `internal/wsagent`, `internal/wsmeta`, and `internal/mcp` (`pi_tools_test.go`, `session_auth`):
   - Active vs parked vs closed vs retired-Pi startup residency (asserting 0 startup Pi archive/source file ops and retired Pi records never entering open restoration).
   - On-demand lazy reads of closed and retired-Pi transcripts (`Runner.Get`, `Transcript`, `pi.list`, `pi.transcript`), holder/worktree safety, and `PrepareWorktreeHistoryPurge` generic closure persistence.
   - Mail/inbox/explicit-action unpark wake paths for parked children, durable point lookup, and startup phase counter accuracy.
   - Startup binding verification over many unclosed records sharing a few worktrees performs path I/O once per distinct bound path, still closes a dead-bound parked candidate via `closeDeadAtStart`, and appears in the per-site counters (`(3057)`).
   - After restart, a resident lead's spawn panel shows a closed child's snapshot-derived context/usage/model fields once read, without eager `hydrateClosedRows`.
   - Worktree purge of an ended retired-Pi session with an on-disk archive removes the archive and records then finishes the purge intent with no startup listing of `retired-pi-history/` (`(3059)`).

### Result (72e64090e) - 2026-12-09

- **Per-site counters (0223248e3, c3eb68eab):** `wsstate` startup/shutdown phase telemetry now records per-site iteration counts (`decoded`, `closed`, `retired_skipped`, `parked`, `resident`, `registrations_listed`, `cached_skipped`, `full_reads`; Phase 2 adds `deferred` and `hidden_reads`) with per-site file-operation deltas (`file_io_site:` keys), kept separate from process-wide counters. Shutdown flush attribution adds its own spans, with no new locks and no reordered teardown. Leaf A also landed the lazy lookup spine. An additive `OwnsParked` predicate reads only the ownership sentinel and is exposed to the dashboard as `OwnedParked`. A SQLite durable point lookup by ID replaces the `DurableAgentRecords()` full-table scan for closed details in `runner_closed_cache.go`. `Refresh` takes an optional internal phase argument.
- **Retired-Pi archive removal (9b1a4fe54, `(3049)`, `(3059)`):** Deleted `pi_history_archive.go`, `pi_history_stamp.go`, `pi_history_identity_{windows,unix}.go` and `pi_history_stamp_test.go`, and dropped the startup `restoreRetiredPiHistory` / `archiveRetiredPiHistory` calls. Retired Pi records still register through the explicit retired branch as lazy closed historical records. Holder tracking, orphan exclusion, `errPiRetired`, retention exemptions, `pi.list` / `pi.transcript`, ring transcripts and active `pi-rpc` are unchanged. `PrepareWorktreeHistoryPurge` now uses a per-id `Lstat` for archive presence and loads purge intents lazily. The `wsmeta` tables stay in schema (T0). Startup Pi archive/source file ops: **119 → 0** at N=5 and **1442 → 0** at N=60.
- **Active-only residency (236a6ad23, `(3048)`, `(3050)`, `(3057)`):** Restore uses the `OwnsParked` / `OwnsLive` separation, keeping the `WatchParked` / `InboxChanged` / `conv(id)` unpark wake paths. Binding verification I/O is memoized per distinct canonical root/cwd/checkout within the scan, goes through `wsstate` wrappers, and keeps verification plus `closeDeadAtStart` for every unclosed record. Binding path I/O at N=5/60 (K=2 active; N each parked, closed and retired; M=2 roots): **152 → 61** and **1142 → 61**. Canonical resolutions fell 31/306 → 2/2, and ancestor `Lstat`s 60/610 → 10/10. The per-site counters showed no residual startup watches or `model-evidence` reads for inactive records, so those sites are unchanged.
- **Lazy closed hydration (ef6947814, 4e601e83d):** Eager post-accept `hydrateClosedRows` is gone. Closed children in a resident parent's spawn panel resolve their snapshot-derived context, usage and observed-model fields on demand after a restart, through Leaf A's durable point lookup. An unshown sibling stays cold until `Get` or `Transcript` reads it. Startup closed-snapshot reads: **5 → 0** (N=5) and **60 → 0** (N=60).
- **Docs (72e64090e):** Row 2 of `ai-docs/manuals/release-compatibility.md` no longer cites the retired-Pi archive shield.
- **Decisions:**
  - The `pi_skipped` counter is named `retired_skipped`, so the name does not depend on the harness.
  - `pi_history_fastpath_test.go` was deleted together with the archive fast path it covered.
  - Parked slot repair is deferred to unpark.
  - Resolving the retained holder path is lazy, with a cleaned-raw fallback.
  - The grant-root scan cache is shared within one startup scan.
- **Verification:** `go test -race` on w5090 covered `internal/wsstate`, `internal/wsagent`, `internal/wsmeta` and `internal/mcp` (`pi_tools_test.go`, session auth) in each leaf, all green. It covered every item above: residency by class with 0 Pi archive ops, lazy closed and retired-Pi reads, purge with an on-disk archive, memoized binding with dead-bound closure, the restart spawn panel, and unpark wake paths. Every full `wsagent` race run had one failure, `TestCodexModelProbeTimeout` (started=0, want 1). It is a known failure from before this branch, and none of its probe-path files were changed. Linux and `GOOS=windows GOARCH=amd64` `go vet` passed for every changed package. The integrated gate is recorded under Phase 2.

### Phase 2: Cold-eligible parked snapshot hydration and active-first incremental initial indexing (`wsdashboard`)

1. **Snapshot hydration & cold-skip alignment (`internal/wsdashboard/index_persistence.go`, `index.go`, `registry.go`, `agent_sessions.go`):**
   - Consume the `OwnsParked` / `OwnsLive` separation so parked processless/turnless children qualify for cached snapshot skip (`retry=false`, `coldApplied`) on startup without triggering `agent_sessions.go` full reads (directory stat, output-rate warm, snapshot read, 3 model-evidence path stats, ring fingerprint, inbox scans).
2. **Active-first synchronous startup + lazy/throttled background cold indexing (`(3047)=a`):**
   - Before HTTP accept, Runner restore does per-record file I/O only for active sessions (live holder, open turn, or active hosted leads) plus the memoized per-distinct-path binding verification of `(3057)` (in-memory classification and binding verdicts still cover every unclosed record), and `HydrateFromSnapshot` installs cached rows; no new index work moves before accept (see the `(3047)` premise correction).
   - The existing post-accept initial `Refresh` (`daemon_runtime.go:260-274`) processes active registrations first and skips cached cold rows (`cached_skipped`).
   - Hydrate uncached cold/ended registrations lazily on explicit access or via a bounded/throttled background pass after HTTP accept, keeping `Runner.List`, session rail rendering, closed/retired-Pi presentation (`pageview.go:528, :532`), and live inbox delivery intact.
   - Close `Index.Loaded()` / `InitialRefreshDone()` only when the background pass finishes the whole-registry listing and offline reconciliation (`(3060)`).
3. **Verification:**
   - `go test -race` on `w5090` (`internal/wsdashboard`, plus `GOOS=windows GOARCH=amd64 go vet ./...`) with a synthetic 5,000-record fixture (including parked children and retired Pi records) asserting `O(active + distinct bound paths)` startup file operations on warm reload (`(3057)`), fast pre-accept active-first startup on cold cache, `Loaded()` staying false until the background listing completes and mailbox relief / remote-mail start firing no later than with the current initial refresh (`(3060)`), and zero regressions in session rail listing, opening closed/parked/retired-Pi conversations, and live inbox delivery.
   - Record before/after startup phase counter evidence in `### Result`.

### Result (c330554ce) - 2026-12-09

- **Parked cold-skip (371158649, `(3048)`):** Hydration cold eligibility uses `OwnedParked`. Parked, processless, turnless children take the cached snapshot skip (`coldApplied`) at startup, with no `agent_sessions.go` full read. `OwnedLive`, effective registration and `refreshListed` keep their old meaning. A persisted `CachedLive` is ignored for parked classification only, because it projects the owned heartbeat, not activity. Changed registration content or `EndedAt` still forces one full read. Fixture of 50 owned parked rows: `full_reads` **50 → 0**, `cached_skipped` 0 → 50, source reads 0.
- **Active-first initial index (a753311a3, `(3047)`, `(3060)`):** The post-accept initial `Refresh` reconciles the whole registry with active sessions first. Cold rows that are not cached become pending lightweight rows, and one background worker that joins on shutdown fills in their stores. `Loaded()` / `InitialRefreshDone()` close only after every registration is listed and offline rows are reconciled, never after just the active pass. An explicit page read hydrates its row synchronously. A pending hosted row reads only the `visibility.json` sidecar, failing closed and counting `hidden_reads`, so Hidden is authoritative before readiness. Pending rows clear `DirIdentity`, so an existing reader's empty-identity retry re-reads them (T0, no schema change). A private `OnHydrated` completion runs the store-dependent hooks deferred from lightweight `OnChange`; it fires no public event and does not bump Rev for unchanged rows. Periodic `Refresh` keeps its full-read behavior.
- **Counter evidence, 5,000-row fixture** (4 active owned, 2,996 parked, 1,000 retired-Pi ended, 999 ended, 1 live external):
  - Cold, before (production HEAD a753311a3^): listed 5000, `full_reads` 5000, `file_io_total` 20002 (stat 15001, read 5000, list 1).
  - Cold, after: listed 5000, `full_reads` **5**, `deferred` 4995, `file_io_total` **10012** (stat 5011). The 5,000 deferred reads move after the barrier, to the paced worker.
  - Warm, before and after: listed 5000, `full_reads` 5, `cached_skipped` 4995, `file_io_total` 17, which is O(active + distinct bound paths).
  - Hosted visibility sidecar: `deferred` 2, `hidden_reads` 1, `full_reads` 0.
- **Pacing (0cf186aa0, 889eb1687; Important finding from the performance review, fixed):**
  - Daemons enable a paced worker: gap = clamp(3 × measured full-read time, 10 ms, 1 s), measured through persistence and completion hooks. A standalone `Index` stays zero-delay.
  - A buffered single wake lets explicit demand skip the gap.
  - Close or daemon stop joins the worker even mid-gap.
  - `Session` promotes a pending row only after `Loaded`, and only while a worker is active (`hydrationActive` under `lanesMu`); the worker clears priorities and the wake signal on exit.
  - Metadata-only callers use the new non-promoting `PeekSession`: insights backfill, audit retention, companion context and roster, `mailbox_active`, ack check, remote mail classification, and `conv_host.reconcileNonHostedOnRead`. Explicit detail demand still promotes.
  - Fake clock and timer hooks test the gap arithmetic and ordering without wall-time assertions.
- **Demand gate (c330554ce):** `handleSessionEvents` hydrates the requested pending row before its `Session`/`readError` gate and returns the existing 503 on failure. An audit of `readError` callers found no other gate needing the fix. Tests measuring zero I/O over a window now join setup hydration (`Settle`) before the window opens; no assertion was loosened.
- **Decisions:**
  - Initial hydration is deferred, but `Loaded` stays tied to the whole-registry listing.
  - Lightweight rows reuse the empty-identity retry rule instead of adding a schema.
  - Hooks fire through a private `OnHydrated`, not a public completion event.
  - Pacing is daemon-only, with the clamp policy above.
  - `PeekSession` was added, not a promotion flag on `Session`.
  - `startHydration` refuses to start a second concurrent worker. In production, the initial and periodic `Refresh` calls are sequential.
- **Verification (w5090, GOMAXPROCS=4, `-p 2`, `-race`):**
  - Leaf runs were green: D1 broad index 115 PASS; D2 dashboard 168 PASS and cmd remote/mailbox/readiness 13 PASS; leaf E selectors 20 top-level PASS, MCP registration 2, cmd 11.
  - Integrated gate (`go test -race -count=1 -v ./internal/wsdashboard/ ./internal/mcp/ ./cmd/ws-mcp/`): 5,663 top-level PASS and 0 `DATA RACE`. Linux `go vet ./...` and `GOOS=windows GOARCH=amd64 go vet ./...` both exited 0 with empty logs. `wsagent` `TestRemoteMailConfirmedSteersAndMultiDM -count=3` is ok.
  - The gate had 18 top-level FAILs, none caused by this branch.
    - **17 fail identically on base c38c46cab** (archived base, same 18-test selector on w5090):
      - Frontend: CSS animation budget, CSS class collision, locks trigger, global shortcuts, search palette ×2, settings nav, Rig Studio errors.
      - `TestBgExecOutputStreamAvoidsPerSampleAuthIO`: same "1 stat" message.
      - MCP catalog/doc surface: DocReturnShape, ExecAsyncTurnEnd, LeadDelegateRead, ToolsGeneratedFreshness, DevOnlyDiscovery.
      - `TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence`.
      - `TestAgentWorkerPlaybookRenderMatchesConnection` and the `TestMiniWiringReleasesStartupSnapshot` nil panic.
    - **`TestSpawnIdiomSitesListIsComplete`** fails only because this worktree has a CRLF checkout of `agents-plugin-wsflow/rsrc/review-handler/review-handler.md` (`git ls-files --eol`: `i/lf w/crlf`). The test matches `"  - SpawnIdiom\n"` literally. The branch has no diff under `agents-plugin-wsflow`, and the LF base archive passes.
  - Review (lite): correctness was clean. The performance review's one Important was that the deferred worker drained every row with only `runtime.Gosched()` between reads, with no pacing. It was fixed in 0cf186aa0 (pacing) and 889eb1687 (selective promotion), and no Critical or Minor findings were raised.

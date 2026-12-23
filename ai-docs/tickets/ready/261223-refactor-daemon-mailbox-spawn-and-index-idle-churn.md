---
title: "데몬 메일박스 클론·SpawnTree 물질화·인덱스 파일 I/O 유휴 할당량 절감"
related:
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: overlapping spawn_live.go/index.go seams (independent landing-order coordination)
  261223-refactor-wswhiteboard-view-diff-and-revision-churn: parallel daemon heap/churn T0 track 1 of 4
  261223-refactor-wsdashboard-devassets-heap-floor: parallel daemon heap/churn T0 track 3 of 4
  261223-refactor-mcp-fs-regexp-and-rationale-bm25-churn: parallel daemon heap/churn T0 track 4 of 4
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e20cd5b7ed000739
sage-review-completeness-reviewed: e20cd5b7ed000739
---

# Daemon Idle Churn Reduction: wsmailbox Narrow Clones, Bounded SpawnTree Selection, and OwnedLive Index File I/O

## Background

Profiling figures below are reported incident context; the original Office capture is not attached and was not independently remeasured during ticket population. Implementation must record matched before/after evidence rather than treating these numbers or heap targets as verified acceptance results.

A 5-minute live read-only `pprof` + `FileIOCounters` capture on the Office Windows daemon (`PID 22672`, commit `09b32942eb2f`, `1,635` non-ended sessions / `3,189` total, hottest parent `1,989` direct lineage edges) showed **`~2.38 GB / 5m`** of idle allocation churn plus **`+18,067 / 5m`** file I/O operations across `wsmailbox`, `wsagent`, and `wsdashboard`:

1. **Full-registry `wsmailbox` deep clones (`+976.8 MB / 5m`, `29.29 GB` cum: `Contact` `20.53 GB` + `ReplyEntry` `8.76 GB`):**
   - `cloneReply` (`agents-plugin-tool/internal/wsmailbox/memstore.go:792-805`) deep-clones the entire mutable `Entries` map (idle empty-queue entries expire after 30 days; `agents-plugin-tool/internal/wsmailbox/replyid.go#L226-L242`) (`ReplyRetention = 30*24h`, `replyid.go:226-228`) and every entry's `Contacts` map (`MaxContacts = 20`).
   - `Store.LoadReply()` (`memstore.go:427-434`) is called unconditionally per session on every index read/sweep via `DashboardSessionSource.loadReplies()` (`internal/mcp/dashboard_page.go:791-797` ← `readSession` `dashboard_sessions_sweep.go:63`), even though `replyPrint` (`dashboard_page.go:804-809`) reads only a single entry's `Contacts` + queue length and `contactsFrom` (`dashboard_mailbox_memo.go:348-350`) discards the `ReplyStore` argument (`_`). Similar full clones occur in `internal/mcp/whiteboard_panels.go:148-156` (single entry) and `internal/mcp/mailbox_tools.go:650-655` (own entry plus `<=20` contact `Hidden` flags).
   - `Tx.Reply()` (`memstore.go:504-510`) performs a full `cloneReply` on every queue-only transaction via `tx.queue("", name)` (`queue_holds.go:22-24`). `state.reapReply` (`memstore.go:1047-1060`) clones the entire registry before checking whether any entry expired.
2. **`wsagent` `seedSpawnRows` / `SpawnTree` full-subtree materialization & redundant snapshot marshals (`+1,401.26 MB / 5m`, `62,796 MB` cum; `SpawnTree` `58,145 MB` incl. `Children` `26,738 MB`):**
   - `seedSpawnRows` (`agents-plugin-tool/internal/wsagent/spawn_live.go:169-342`) walks the entire descendant subtree via recursive `SpawnTree(..., c.r.Children)` (`spawn_live.go:149-164`, `spawn.go:1183-1208`), acquiring `r.mu` per parent and materializing resident open and retained closed child states (cold-evicted closed records may be omitted), and sorting every sibling slice before selection filters out unneeded rows.
   - `KindAgent` sets `Changed = true` after accepting an event, but stale or native-settled events return unchanged (`agents-plugin-tool/internal/wslive/state.go#L560-L569`). `seedSpawnRows` already gates on `spawnDirty` and a one-second throttle (`spawn_live.go#L169-L187`); eligible passes still submit their projected batch without an equality check (`spawn_live.go#L339-L341`).
   - Latent cleanup defect identified in the same goroutine audit: `installMailStop` (`runner_conv.go:1416-1429`) overwrites `c.stopMail` without stopping any previous handle.
3. **Dashboard `RefreshKnown` and `readRegistration` file I/O amplification (`+18,067 / 5m`):**
   - `RefreshKnown` (`agents-plugin-tool/internal/wsdashboard/index.go:594-611`) calls `readIndexStamp` (`index_persistence.go:346-351`, `wsstate.Stat` per non-ended session dir) every 5 minutes across all `1,635` non-ended sessions (`+1,774` burst, 3rd consecutive canary), including daemon-owned live sessions whose mutations already notify `Index` in-process (`daemon_runtime.go:111-126`, `live_hosted.go:322-325`).
   - Non-full reads already reuse owned-live registration data (`agents-plugin-tool/internal/wsdashboard/index.go#L938-L940`). The fallback `readRegistration(dir, id, 0)` (`index.go:957`) uses `lease = 0` (`registry.go:375-388`), always performing a stat and reading only when the stable metadata cache cannot serve the row (`agents-plugin-tool/internal/wsdashboard/registry.go#L375-L388`); the reported capture counted `registry.go:378:stat` (`+2,063/5m`) and `:388:read_file` (`+2,035/5m`) bursts on active/racy-window sessions even when the session is owned live in-process.

## Decisions

- **(6846)=a (Track 2 of 4 parallel daemon heap/churn T0 tickets):** Optimize `wsmailbox` reply-registry clones, `wsagent` `seedSpawnRows` / `SpawnTree` churn (+ `installMailStop` guard), and `wsdashboard` index file I/O in an isolated T0 internal ticket.
- **(6847)=a (Keep 30-day `ReplyRetention` policy):** Keep `wsmailbox`'s `ReplyRetention = 30*24h` (`replyid.go:226-228`) unchanged and eliminate churn purely by removing full-registry clone overhead.
- **(6856) (announced):** Compatibility tier T0 transparent & placement as 4 standalone `refactor` tickets in `todo/` (promoting to `ready/` after settlement). Citation: Owner `(6846)=a` (4 independent parallel T0 internal tickets) and `ai-docs/manuals/release-compatibility.md` (pure in-process Go caching, narrow read accessors, and lock-safe cleanup with zero wire, MCP schema, `/mcp` hello, or on-disk store changes).
- **(6861):** Coordinate T2 independently with paused `ready/` ticket `261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree` via `related:` rather than `blocked-by:`. Independent landing with explicit `related:` landing-order coordination using a dedicated seed helper so T2 can land immediately on `develop` and both tickets compose cleanly regardless of landing order. Rejected: `blocked-by: 261214` - `261214` has been paused since Dec 14 and owns `registrationCache.entries` membership bounding, hosted-sweep `SnapshotCache.Invalidate` skip, rail `freshSnapshots` narrowing, and parity `(*Runner).ChildrenTree`; T2 targets disjoint root causes (`wsmailbox`, `RefreshKnown` `OwnedLive` dir-stat skip, `seedSpawnRows` pre-clone selection & identical-batch skip, `installMailStop`).
- **(6862):** Replace full-registry `LoadReply()` calls with bounded single-entry `LoadReplyEntry(id)` and peer-bounded `LoadReplyEntryWithPeers(id)` (`<=20` contacts). Narrow read accessors under `s.read` thread `(entry, queueLen)` into `boardPrintWithSweep` and remove the ignored `_` param at `dashboard_mailbox_memo.go:348-350`, and update the injectable `readReplies` test seam at `whiteboard_panels.go:153-155`. Rejected: full `cloneReply` - `dashboard_page.go:791-796` / `dashboard_sessions_sweep.go:63,81,142` need only one entry, while `mailbox_tools.go:650-655` needs own `Contacts` plus `Entries[peerID].Hidden` for at most `MaxContacts = 20` peers (`replyid.go:64,101-106`), reducing O(30-day registry) to O(<=21).
- **(6863):** Split `Tx.Reply()` into lazy queue-only staging with a dedicated queues-only commit delta, plus read-only expiry pre-scan in `reapReply` and cheap 5-minute periodic reap check. Separate `tx.replyQueues` staging (`copyQueues` only) with a queues-only commit delta path and clean merge when a single `Tx` mutates both entries/contacts and queues; read-only expiry pre-scan in `reapReply` (`memstore.go:1047-1060`) avoids unconditional full clones while keeping `(6847)=a` 30-day `ReplyRetention` unchanged. Rejected: a naive nil-`Entries` `ReplyStore` (which causes `diffReply` at `memstore.go:950-956` to delete every entry!) or full `cloneReply` on every `tx.queue("", name)` (`queue_holds.go:22-24`).
- **(6864):** Add single-`r.mu` metadata-first pre-clone selection and pre-`applyQuietBatch` identical-batch skip in `seedSpawnRows` (preserving `wslive` `KindAgent` contract and `r.mu` -> `c.mu` lock discipline). Dedicated single-`r.mu` BFS collecting open `*conv` pointers + lightweight closed metadata (releasing `r.mu` before `c.memoryState()`, skipping full closed `State` clones for closed rows `seedSpawnRows` ignores) plus comparing projected `SpawnAgentEvents` against the prior emission upstream of `applyQuietBatch` (still executing `EvictSpawnRows`, `RestoreSpawnRows`, `scheduleClosedHydration`, and compaction seeding). Rejected: mutating `wslive/state.go:560-569` `KindAgent` `Changed = true` semantics (breaks `native_agents_test.go:69-72` and `wslive` retain) or altering `ChildrenTree` parity required by `261214`.
- **(6865):** Skip `RefreshKnown` dir-stat (`index_persistence.go:346-351`) and avoid `lease=0` registration re-stat ONLY for daemon-owned live sessions (`OwnedLive`), keeping full disk revalidation for unowned/external sessions. Live `OwnedLive(id)` check backed by `d.live.hasOwner` + in-process `agentChanged`/`RereadLive` + full `Reread` on hand-off at `live_hosted.go:322-325`, re-statting if ownership drops between snapshot and check. Rejected: gating on persisted `Registration.Hosted` or applying a 2-second lease globally at `index.go:957` - persisted `Hosted=true` outlives live ownership and a global lease breaks external standalone replacement/delete detection (`registration_cache_test.go:41-44`, `index_known_test.go:44-47`).
- **(6866):** Guard latent `installMailStop` overwrite (`runner_conv.go:1416-1429`) by invoking any previous stop handle after releasing `c.mu`. Extract prior `c.stopMail` under `c.mu`, assign the new stop handle, and invoke the prior `stop()` after unlock (matching `stopMailWatch` at `:1433-1442`). Rejected: calling stop under `c.mu` (deadlock risk) or leaving the overwrite unguarded.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **30-day `ReplyRetention` invariant (`(6847)=a`):** Do NOT shorten `wsmailbox.ReplyRetention` or drop queued/non-expired reply entries.
- **No `diffReply` entry wipe:** Any `Tx` queue-only staging path MUST NOT feed an empty `Entries` map into `diffReply` (`memstore.go:950-956`) and MUST preserve rollback and concurrent-reader slice/map isolation.
- **Strict `wsagent` lock ordering:** Never hold `r.mu` across any per-conversation `c.mu` call (`c.memoryState()`), and never call a mail-watcher `stop()` callback while holding `c.mu`.
- **External standalone writer freshness (`794512e4e5`):** Never apply a registration lease or skip `RefreshKnown` dir-stats for unowned or handed-off sessions (`OwnedLive == false`), even when persisted `Registration.Hosted == true`.
- **Landing-order coordination with `261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree`:** Do NOT duplicate `261214`'s `registrationCache.entries` membership bound, rail `freshSnapshots` narrowing, or hosted-sweep `SnapshotCache.Invalidate` skip. Whichever ticket lands second preserves both `ChildrenTree` parity (`261214`) and `seedSpawnRows` pre-clone selection + identical-batch skip (T2).
- **Windows V3 measurement (`ai-docs/manuals/performance.md`):** Measure before/after allocations and `FileIOCounters` stat/read counts; follow unified wait criteria (`ai-docs/manuals/testing.md`).

## Prior Decisions

- 261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree (2026-12-14, ready/ Decisions): "Owns (3854) narrowed freshSnapshots, (3856) hosted-only sweep SnapshotCache.Invalidate skip keyed by live d.live.hasOwner (not persisted Registration.Hosted), (3857) registrationCache membership bound, and parity single-lock ChildrenTree." — bearing: constrains
- 261213-feat-session-record-cache-revalidation-and-sweep-stat-dedup (2026-12-13, Decisions): "Non-hosted sessions keep stat revalidation so external standalone ws-mcp writes are detected." — bearing: constrains
- 794512e4e5 (2026-11-28, commit): "ReadRegistration stats the file on every call and reuses the parsed row by metadata; WriteRegistration, RemoveRegistration and PruneRegistrations drop the entry explicitly." — bearing: constrains
- b9469c415c (2026-12-12, commit): "Bounded seedSpawnRows to known rows, protected rows plus ancestors, and the newest FinishedAgentCap remaining open rows." — bearing: constrains
- d2655ebf71 (2026-11-29, commit): "Batched wslive.Batch retain fixpoint skip in seedSpawnRows and SnapshotCache.setLive idle-heartbeat dedupe; zero growth to wslive/state.go." — bearing: supports
- 261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree (2026-12-14, Decisions): "Bound registrationCache.entries by membership; ChildrenTree inherits the current per-node walk behavior." — bearing: constrains
- 7ee914ba98 (2026-12-23, commit): "Stamps LastTurnStartedAt on genuine turn starts" — bearing: constrains
- 007111c53e (2026-12-13, commit): "State.LiveExec is json:\"-\" in-process only; Children sets it for parked closed-record rows too, so the bind-to-unpark window still reports Alive." — bearing: constrains
- f554623eb1 (2026-12-13, commit): "Keep one-hour live-row deadline for explicit listed callers; remove ended-row deadline entirely. File-only indexes retain observed stamps to avoid repeated unchanged registration reads." — bearing: constrains
- ec473dc777 (2026-12-08, commit): "Type 5 config/endpoint/registration files keep their formats." — bearing: constrains
- 794512e4e5 (2026-11-28, commit): "ReadRegistration now stats the file on every call and reuses the parsed row while the file stats as it did before the read that produced it" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsmailbox/memstore.go, queue_holds.go; internal/wsagent/spawn_live.go, runner_conv.go; internal/wsdashboard/index.go; internal/mcp/dashboard_page.go and callers; cmd/ws-mcp/mailbox_sweep.go and existing dashboard.go sweep wiring |
| scope.surface | cross-module | Store accessors consumed by internal/mcp; Runner projection and dashboard Index |
| scope.new_public_symbol | yes | Planned exported Store.LoadReplyEntry, Store.LoadReplyEntryWithPeers, and narrow periodic reap method |
| scope.new_type_contract | yes | New bounded accessor return contracts and changed whiteboard readReplies injection seam; exact Go signatures left to implementation |
| scope.test_surface | existing | internal/wsmailbox/memstore_test.go, queue_holds_test.go; internal/wsagent/spawn_selection_test.go, spawn_io_test.go; internal/wsdashboard/registration_cache_test.go, index_known_test.go |
| complexity.reuse_points | confirmed | Store.read, copyQueues, replyDelta; Runner.Children lock split at spawn.go#L1183-L1208; Index.OwnedLive registration reuse at index.go#L938-L940 |
| complexity.side_effect_risk | high | Transaction merge, watcher cleanup, runner lock order, and ownership handoff freshness |
| risk.correctness | high | Queue-only deltas must preserve entries and rollback; selection must preserve live and closed row semantics |
| risk.fit | moderate | Four internal packages and shared spawn_live.go seam with independent ready ticket |
| risk.test | high | Race and ownership-transition coverage plus Windows allocation and FileIOCounters evidence required |
| risk.security_or_contract | moderate | Peer Hidden filtering and standalone registration freshness must remain unchanged under T0 |

## Phases

### Phase 1: Eliminate Full-Registry Mailbox Clones, Excess Spawn Materialization, and OwnedLive Index Stats

1. **Narrow `wsmailbox` read accessors and lazy queue-only `Tx` staging (`agents-plugin-tool/internal/wsmailbox/`, `agents-plugin-tool/internal/mcp/`):**
   - Add `LoadReplyEntry(id)` and `LoadReplyEntryWithPeers(id)` (`<= MaxContacts`) and migrate `dashboard_page.go`, `dashboard_sessions_sweep.go` (removing discarded `_` arg in `dashboard_mailbox_memo.go`), `whiteboard_panels.go`, and `mailbox_tools.go` per `(6862)`.
   - Separate lazy queue-only staging in `Tx` with a safe queues-only commit delta + combined entry/queue merge, add read-only expiry pre-scan in `reapReply`, and wire a cheap 5-minute periodic reap check per `(6863)` (preserving 30-day `ReplyRetention` per `(6847)=a`).
2. **Bounded `seedSpawnRows` selection, identical-batch skip, and `installMailStop` guard (`agents-plugin-tool/internal/wsagent/`):**
   - Implement the single-`r.mu` metadata-first selection helper (preserving `r.mu` -> `c.mu` lock order, `LiveExec` parked visibility, `known-closed` handling, and `scheduleClosedHydration`) and pre-`applyQuietBatch` identical-batch skip per `(6864)`.
   - Stop any prior `c.stopMail` after releasing `c.mu` in `installMailStop` per `(6866)`.
3. **`OwnedLive`-gated `RefreshKnown` and `readRegistration` file I/O reduction (`agents-plugin-tool/internal/wsdashboard/`):**
   - Gate `RefreshKnown` dir-stat skipping and in-process registration reuse strictly on live `OwnedLive(id)` (with ownership-drop re-stat safety), keeping unowned/external sessions on full disk revalidation per `(6865)`.
4. **Tests, benchmarks, and verification:**
   - Add unit + `-race` tests proving:
     - `LoadReplyEntry` / `LoadReplyEntryWithPeers` parity with `LoadReply` (including missing/unreadable/hidden peer edge cases) and O(1) alloc benchmarks on a 2,000-entry registry.
     - Queue-only `Tx` commits never delete untouched `Entries`, combined entry+queue `Tx` merges cleanly, and rollback leaves committed state untouched (`-race`).
     - `reapReply` performs zero clones when no entries are expired and still reaps expired empty-queue entries after 30 days.
     - `seedSpawnRows` pre-clone selection and identical-batch skip preserve `Evict`/`Restore`/`scheduleClosedHydration`/compaction seeding, `LiveExec` parked children, and `KindAgent` `wslive` contracts (`-race`).
     - `installMailStop` stops a replaced watcher without holding `c.mu`.
     - `OwnedLive` sessions incur zero `RefreshKnown` dir-stats while unowned and handed-off (`Hosted=true`, `OwnedLive=false`) sessions still detect external disk writes/replacements/deletes immediately (`registration_cache_test.go`, `index_known_test.go`), with before/after `FileIOCounters` counts.
   - Run `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` (guard definitions: `internal/wstestutil/testwait_guard_test.go:98`, `internal/wstestutil/wstestutil_test.go:206`), `go vet ./...`, `GOOS=windows go vet ./...`, and `go test -race ./internal/wsmailbox ./internal/wsagent ./internal/wsdashboard ./internal/mcp` (targeted or per-package) from `agents-plugin-tool/`.

5. **Sage review implementation safeguards:**
   - Selection uses one r.mu BFS metadata collector reusable by the related 261214 parity ChildrenTree; release r.mu before taking c.mu-lite selection snapshots for open conversations. Snapshot Status, WakeBlocked, Held, Holding, Process, BackgroundTasks, CreatedAt, and Parent without full State cloning; revalidate protected status at materialization before eviction. Do not add atomics that bypass direct-field fixtures or make either ticket overwrite the other's collector.
   - Compare against current AgentRows or invalidate the previous emission after any successful EvictSpawnRows, keptCount == 0, or non-seed AgentRows divergence. RestoreSpawnRows alone does not recreate a row. Equality distinguishes Batches == nil (keep) from an empty nonnil slice (clear), and preserves eviction/restore, hydration, and compaction side effects. Include TestSeedSpawnRowsEvictedParentReentersForDescendant and external row mutation regressions.
   - Reuse or extend Store.LoadContactsReply/collectContactsReply in snapshot.go:551-600 for bounded peer reads; obtain entry and queue length in the same s.read, preserve nil Contacts JSON behavior, and migrate whiteboardPanelInput.replies in dashboard_page.go and dashboard_board_json.go. Never duplicate a full-registry walk.
   - Maintain one queues map per Tx across either queue()/Reply() call order: Reply adopts staged replyQueues; queue returns the full reply Queues after Reply exists. Stage through copyQueues, retain rollback isolation, and compose with Store.updateReplyQueues; verify undelivered, session_migration, and migration_reservation mixed-call paths.
   - Wire the five-minute reap to the existing daemon mailbox sweep in cmd/ws-mcp/mailbox_sweep.go (called by dashboard.go), through an exported narrow Store reap entry point. Preserve current in-memory-until-rotation deletion semantics and revision bump, with no new idle persistence writes or background ticker. Extend phase scope to these wiring sites and test the existing sweep invoking the store method.
   - Implement OwnedLive registration reuse in Index.readLane, not registry.go, preserving authoritative ReadRegistration freshness and 261214 membership bounding. Handle memory-reused zero DirStamp explicitly; retain ownership-drop re-stat. Document that out-of-band edits to currently owned directories are deferred until live-slot Close removes ownership and schedules full Reread; unowned and handed-off sessions retain immediate external-write validation.

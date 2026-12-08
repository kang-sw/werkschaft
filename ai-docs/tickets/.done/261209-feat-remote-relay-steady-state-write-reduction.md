---
title: "원격 릴레이 정상 상태 쓰기량 절감 (메시 디렉터리 churn 필터·디바운스 완화 + DO 알람 coalescing)"
related:
  261206-feat-account-shared-relay-mobile-approver-and-agent-mesh: "origin of the account mesh engine, mesh directory_delta, and RemoteRelayDO mesh queue this ticket tunes; landed"
  261202-feat-ws-remote-relay-v1: "origin of the RemoteRelayDO alarm maintenance (device sweep, pair expiry) whose updateAlarm this ticket changes; landed"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 76b4a733bee06642
sage-review-completeness-reviewed: 76b4a733bee06642
completed: 2026-12-09
---

# Reduce remote relay steady-state writes: mesh directory churn filter, calmer mesh debounce, and coalesced DO alarms

## Background

Live measurement over 6h on 2026-12-08 (whiteboard topic `relay-usage-surge-alarm`, panel `p473`
`writes-2k-breakdown`) found the Cloudflare `RemoteRelayDO` consuming ~1,293-2,090 `rowsWritten/hr`
(~30k-50k/day, 30-50% of the Free Tier 100k/day budget) in normal steady state with no runaway loop.
`rowsWritten` tracks ~2.32-2.44 x outbound WebSocket frames; each encrypted mesh envelope costs ~4.8
row writes (rate bucket UPSERT, mesh-head UPSERT, mesh-envelope INSERT, `setAlarm`, ACK DELETE, and the
alarm recalculation after the ACK) at ~430 envelopes/hr during active parallel-worker hours.

The owner confirmed `(2994)=a`: implement Lever 1 (daemon side, fewer mesh `directory_delta`
envelopes) and Lever 2 (relay side, no per-envelope alarm churn). Lever 3 (in-memory rate bucket) is
out of scope.

### Code facts

- Mesh directory membership is already restricted to remote-chat targets.
  `Bridge.directorySnapshot` builds `remote: FilterRemoteSessions(entries)`
  (`agents-plugin-tool/internal/wsremote/bridge.go`, search `FilterRemoteSessions(entries)`), and
  `FilterRemoteSessions` keeps only `BindingMode == RemoteBound`
  (`agents-plugin-tool/internal/wsremote/directory.go`). The mesh engine diffs only `snap.remote`
  (`mesh_engine.go`, `remoteNext = snap.remote`). Unbound worker/subagent sessions never appear in a
  mesh `directory_delta`.
- Worker/subagent churn still reaches the mesh through the remote-bound parent entry. Each
  `SessionDirectoryEntry` carries `SubagentCount`, `BackgroundTaskCount`, and `TurnState`
  (`directory.go`). `remoteSessionDirectory` fills the counts from `remoteTaskCountsWithOwners`
  (`agents-plugin-tool/internal/wsdashboard/remote_chat_routes.go`, search
  `SubagentCount: subagents`). Every live snapshot change calls
  `NotifySessionState(replyID, remoteTurnState(&snap), remoteSnapshotTasksChanged(previous, &snap))`
  (`wsdashboard/live_hosted.go`), and `ExecJobsChanged` / slot `Close` call
  `NotifyDirectoryChanged` (`wsdashboard/daemon_runtime.go`, `wsdashboard/live_hosted.go`). Each such
  notification bumps the directory revision only when task metadata or turn state changes (`agents-plugin-tool/internal/wsremote/bridge.go#L543-L565`); the mesh engine then diffs with `DiffSessionDirectories`, which
  compares every field except `UpdatedAt` (`sameSessionDirectoryEntry`), so a spawn, turn, or close
  under a remote-bound lead can contribute to a debounced encrypted `directory_delta` per mesh peer, rather than necessarily emitting one per event (`agents-plugin-tool/internal/wsremote/mesh_engine.go#L635-L671`).
- Mesh peers consume only identity and label. On receipt, `directory_snapshot`/`directory_delta`
  merge into `MeshPeerDirectory.Entries` (`mesh_engine_io.go`, search `case "directory_snapshot",
  "directory_delta"`); `feedDirectory` projects each entry to
  `MeshPeerSession{HostID, HostLabel, SessionID, SessionLabel}` (the session ID comes from `s.SessionReplyID`, `agents-plugin-tool/internal/wsremote/mesh_engine_io.go#L456-L467`); `publishStatus` uses only
  `len(d.Entries)` (`mesh_engine.go`). No mesh code reads `TurnState`, `SubagentCount`, or
  `BackgroundTaskCount` (`rg "TurnState|SubagentCount" internal/wsremote/mesh*.go` excluding tests
  is empty), and `feedDirectory` is unchanged since it was introduced in `b6a84b942`
  (2026-12-06, `git log -L` on `feedDirectory`), so no shipped daemon consumes those fields from a
  peer.
- Debounce defaults are shared. `defaultDirectoryDebounceDelay = 3s`,
  `defaultDirectoryDebounceMax = 5s` (`directory_debounce.go`), normalized into
  `BridgeOptions.DirectoryDebounceDelay/Max` (`bridge.go`). Both the PWA bridge debouncer
  (`bridge.go`, `newDirectoryDebouncer(opts, dirTimerWake)`) and the mesh engine debouncer
  (`mesh_engine.go`, `newDirectoryDebouncer(b.opts, dirTimerWake)`) read them. Lifecycle changes
  (`hasDirectoryLifecycleChange`: add/remove, `BindingMode`, `Status`, stopped transitions) and
  `dirImmediate` already bypass the debounce on both paths.
- The PWA bridge path is separate: `publishDirectory` sends `directory_delta` and `turn_status` to
  online devices only (`sendOnline`), and it needs `TurnState` and the counts for PWA display
  (`TurnStatusEnvelope` carries `SubagentCount`/`BackgroundTaskCount`).
- Relay per-envelope alarm churn (`agents-plugin-tool/deploy/cf-remote-relay/src/`):
  - `append` in `mesh.js` pre-arms expiry before committing:
    `if (current === null || current > expires) setAlarm(expires)` with `expires = value.at + 7d`.
  - The mesh ACK handler in `mesh.js` (`frame.type === "ack"`) deletes the ACKed rows and calls
    `relay.updateAlarm()`.
  - `RemoteRelayDO.updateAlarm` in `worker.js` computes `next` from pair expiry, device sweep
    (`min(current, now + 60s)` while devices are attached), and `store.meshExpiry()` (exact earliest
    `at + MESH_TTL` over cached mesh rows, `mesh-store.js`); it calls `deleteAlarm()` when `next` is
    `null` and `setAlarm(next)` whenever `current !== next`.
  - On a DO with no attached device, an online fast-ACK envelope therefore does `setAlarm` on append
    (the previous ACK deleted the alarm) and `deleteAlarm` on its ACK; with a backlog, each ACK moves
    the earliest expiry later and re-arms. `fetch`, `webSocketMessage`, `webSocketClose`,
    `webSocketError`, slot delete, device upgrade, and `alarm()` all call `updateAlarm`.
  - Logical mesh expiry does not depend on the alarm: `MeshStore.meshQueue` filters `live` by exact
    `now - at < MESH_TTL` and returns expired rows as `changes` that every append/ACK/upgrade commits;
    the alarm (`alarm()` -> `pruneMesh`) only reclaims rows in an otherwise idle DO.
  - The test harness models Cloudflare consuming a fired alarm before the handler runs
    (`test/harness.js` `sweep()`: `ctx.storage.alarm = null` then `alarm()`), and counts
    `setAlarm`/`deleteAlarm` in `storage.alarmWrites`.
- Deployment: `wrangler.toml` keeps the `BLOBS_R2` / `ws-remote-blobs` R2 binding commented as an
  opt-in (README "Optional encrypted attachments"); `worker.js` advertises `blobs: Boolean(env.BLOBS_R2)`
  in its hello/capabilities response.

## Decisions

- **Compatibility tier: T0 transparent** (`ai-docs/manuals/release-compatibility.md`).
  - Wire: no frame, envelope, field, `MeshPayload` kind, route, or protocol version changes.
    `directory_delta`/`directory_snapshot` keep the `DirectoryDeltaEnvelope`/`MeshPayload` shapes;
    the daemon only sends fewer mesh deltas.
  - Old and new peer daemons read only `SessionReplyID`/`SessionLabel`/entry count from peer entries
    (see Code facts; unchanged since `b6a84b942`), so a peer holding stale `TurnState`/counts for a
    remote-bound session changes nothing they display or route.
  - Storage: no SQLite schema, `relay_records` kind, or daemon `BridgeStore` shape changes. DO alarm
    timing is internal: an alarm armed by either code version is valid for the other (the handler
    re-derives maintenance from storage), so deploy and rollback need no migration.
  - `BridgeOptions` gains two zero-defaulted internal fields; no MCP tool, `/mcp` hello, or config
    manifest surface changes.
- **Lever 1a: mesh-only debounce at 15s quiet / 30s max-wait; the PWA bridge keeps 3s / 5s.** Add
  `BridgeOptions.MeshDirectoryDebounceDelay` and `MeshDirectoryDebounceMax` with defaults
  `defaultMeshDirectoryDebounceDelay = 15 * time.Second` and
  `defaultMeshDirectoryDebounceMax = 30 * time.Second`, normalized like the existing pair (max is
  raised to delay when smaller). `newDirectoryDebouncer` takes the delay and max explicitly; the mesh
  engine passes the mesh pair, the bridge the existing pair. `bridge.go` is already 42,663 B, over
  the 40,960 B cap, and must change; first move its directory publication-state block unchanged into
  a new `bridge_directory.go` (the `bridgeDirectorySnapshot` / `bridgeDirectoryCache` types and
  `invalidateDirectory`, `NotifyDirectoryChanged`, `signalDirectory`, `NotifyTurnState`,
  `NotifySessionState`, `cloneDirectoryEntries`, `directoryRevision`, `directorySnapshot`,
  `ListSessions`, `buildDirectory`), a pure move of ~6 KB that leaves both files under the cap.
  Rejected: moving only `BridgeOptions` (~0.9 KB) - still over the cap. Lifecycle, `dirImmediate`, stopped, new
  peer snapshot, mesh enable/disable, and shutdown bypasses stay unchanged, so remote-visible
  structural transitions still flush at once.
  Rejected: raising the shared defaults — it would delay PWA `turn_status` and directory updates by
  up to 30s while a device is online, which is exactly when the PWA user watches them, and the PWA
  path is not the measured mesh envelope source.
  Rejected: 10s/20s — less coalescing for the label/branch/delivery changes that remain after Lever 1b.
- **Lever 1b: the mesh directory comparison ignores activity telemetry.** Add
  `sameMeshDirectoryEntry` / `diffMeshDirectories` next to `sameSessionDirectoryEntry` in
  `directory.go`: compare as `sameSessionDirectoryEntry` does after also zeroing `SubagentCount` and
  `BackgroundTaskCount` and normalizing `TurnState` `busy`/`idle` to empty (a `stopped` `TurnState`
  stays significant). The mesh engine uses it for every mesh diff: the `syncDirectoryDelta`
  change/pending checks and the existing-peer flush before a new-peer snapshot. When the debounce is
  active and the pending comparison finds only a telemetry difference, set `e.dirPending = remoteNext`
  without rescheduling the timer, so the eventual flush carries the latest entries. The diff still
  returns full current entries, so any delta sent for a real change and every new-peer snapshot carry
  the current counts and turn state. `hasDirectoryLifecycleChange`, `FilterRemoteSessions`, the
  bridge/PWA diff, and the `e.directory` baseline update on a no-op diff are unchanged.
  This is the concrete form of the requested "non-remote-chat-target worker/subagent churn" filter:
  unbound workers are already excluded from the mesh entry set, and their churn arrives only as
  telemetry on the remote-bound parent entry.
  Rejected: a new worker/subagent eligibility predicate on mesh membership — membership is already
  `RemoteBound`-only, so it would remove no envelope.
  Rejected: comparing only the peer-consumed fields (`SessionReplyID`, `SessionLabel`) — it would
  also suppress `Status`, `DeliveryMode`, `RemoteWakeable`, branch and directory changes, which are
  rare and not the measured churn, and would leave peer entries stale beyond the telemetry fields.
  Rejected: stripping the telemetry fields from mesh entries on the wire — a payload change with no
  extra write saving over suppressing the delta.
- **Lever 2a: `RemoteRelayDO.updateAlarm` only arms earlier, never deletes or postpones.** With
  `next` computed as today, call `setAlarm(next)` only when `next !== null` and
  (`current === null` or `next < current`). It never calls `deleteAlarm()`. An alarm that fires
  early or with nothing to do costs one handler run. `alarm()` calls `updateAlarm({ fired: true })`,
  which treats the firing alarm as consumed (`current = null`) whatever `getAlarm()` reports, and
  re-derives exactly what remains; the design therefore does not depend on the runtime clearing the
  alarm before the handler (the harness `sweep()` models that clearing; live Cloudflare behavior is
  not verified here). Invariant: whenever maintenance is needed,
  an alarm is armed at or before its due time, where the due time is now + 60s for an attached
  device's sweep, the pair's `expires` for a live pair, and `meshAlarmAt(earliest mesh row expiry)`
  (Lever 2b) for a mesh row, not the exact row expiry: logical mesh expiry is enforced by
  `meshQueue`, so the alarm only bounds physical reclamation (auto-confirmed technical gap from fact
  population).
  Supersedes 261202-feat-ws-remote-relay-v1's "alarm disarm when idle": idle disarm now happens when
  the leftover alarm next fires (one trailing handler run, no re-arm) instead of by an immediate
  `deleteAlarm`; "no idle polling" still holds after that run.
  Rejected: keep `deleteAlarm` and add a tolerance window to `current !== next` — every drain still
  deletes and the next envelope re-arms, which is the measured churn.
  Rejected: delete only when no mesh socket is attached — the extra condition saves at most one
  idle wake per pair or device session and couples alarm logic to socket state.
  Rejected: tracking the armed alarm in memory — eviction loses it, and `getAlarm` is a read, not a
  row write.
- **Lever 2b: mesh expiry alarms coalesce to 1-hour boundaries.** Add
  `MESH_ALARM_SLACK = 3600000` and `meshAlarmAt(expiry) = Math.ceil(expiry / MESH_ALARM_SLACK) *
  MESH_ALARM_SLACK` in `mesh-store.js`. `append` pre-arms with `due = meshAlarmAt(value.at + MESH_TTL)`
  (`current === null || current > due` -> `setAlarm(due)`, still before the commit), and
  `updateAlarm` uses `meshAlarmAt(store.meshExpiry())`. Rows still expire logically at the exact TTL
  through `meshQueue`; only physical reclamation of an idle DO may run up to 1h late. `append` uses
  the existing `MESH_TTL` export instead of its inline `7 * 86400000`.
  Rejected: exact per-row expiry — an offline peer's backlog of envelopes would fire and re-arm the
  alarm once per row seven days later.
  Rejected: 1-day slack — holds expired ciphertext rows up to a day longer for no further steady-state
  saving.
- **Tests.** Go: a new file `agents-plugin-tool/internal/wsremote/mesh_directory_filter_test.go`
  (`directory_debounce_test.go` is 27,231 B) drives the fake clock (`BridgeOptions.AfterFunc` and
  fixture `advance`); existing mesh tests that advance by the bridge defaults switch to the mesh
  defaults. Relay: a new file `test/mesh-alarm.test.js` (`mesh.test.js` is 32,839 B,
  `protocol.test.js` 27,714 B) counts `ctx.storage.alarmWrites` through the existing harness.
- **No deploy in this ticket.** Implementation and tests land in the repository; the owner redeploys.
  The redeploy keeps the `BLOBS_R2` -> `ws-remote-blobs` binding enabled in the deploy configuration
  (the tracked `wrangler.toml` stays commented) and confirms `blobs: true` in the relay hello before
  re-measuring `rowsWritten/hr`.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Out of scope: Lever 3 (in-memory or batched rate bucket). The per-envelope `mesh/<src>` bucket in
  `append` and the host/device buckets keep committing durably, preserving rate-limit semantics
  across hibernation and eviction.
- Durable mesh delivery is unchanged: mesh-head UPSERT, mesh-envelope INSERT, dedupe by
  `envelope_id`, the 1000-row cap, the 7-day `MESH_TTL`, gap detection, replay order, and ACK DELETE.
  The pre-commit alarm arm in `append` stays before `relay.store.commit(changes)`.
- The PWA bridge path is unchanged: its 3s/5s debounce, `turn_status` and `directory_delta`
  envelopes, and their fields. PWA device envelope writes are not addressed here.
- `AccountDirectoryDO` alarm logic (`account.js` `updateAlarm`/`alarm`) is untouched.
- Existing device-sweep behavior holds: an attached device keeps a sweep no later than now + 60s and
  a >90s silent device is detached on the sweep.
- `ai-docs/manuals/testing.md`: no `time.Sleep` / `time.After` in Go tests; synchronize through the
  injected `AfterFunc`/`Now` fake clock and fixture helpers. Relay tests use the harness clock
  (`h.now`) and `sweep()`.
- `ai-docs/manuals/performance.md`: the comparator is a pure in-memory comparison on the existing
  mesh refresh path; no new file, SQLite, or process work.
- Every authored or modified file stays at or under 40,960 bytes, LF-only.

## Prior Decisions

- 261206-feat-account-shared-relay-mobile-approver-and-agent-mesh (2026-12-06, commit b6a84b942): "The engine connects as an account host even with mesh OFF so refused receipts still flow." — bearing: constrains
- 261206-feat-account-shared-relay-mobile-approver-and-agent-mesh (2026-12-06, commit 993d081c8): "Keep inboxes and directed-edge buckets in each destination RemoteRelayDO, rather than making the account directory a central traffic router (Decision 8)." — bearing: constrains
- dab463873 (2026-12-03, commit): "Decode size-limited HTTP bodies before shared locking and bound reads with a non-WebSocket deadline; absolute sweep deadlines prevent churn from starving liveness." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsremote/ and agents-plugin-tool/deploy/cf-remote-relay/src/ |
| scope.surface | cross-module | Daemon mesh publication and relay maintenance scheduling change together |
| scope.new_public_symbol | yes | Exported BridgeOptions.MeshDirectoryDebounceDelay and MeshDirectoryDebounceMax fields; JS MESH_ALARM_SLACK and meshAlarmAt exports |
| scope.new_type_contract | yes | BridgeOptions gains a separately normalized mesh timing pair |
| scope.test_surface | new-files | mesh_directory_filter_test.go and test/mesh-alarm.test.js are planned additions |
| complexity.reuse_points | confirmed | Read directoryDebouncer, sameSessionDirectoryEntry, MeshStore.meshQueue, updateAlarm and harness.sweep |
| complexity.side_effect_risk | high | Alarm changes govern durable ciphertext reclamation and device liveness |
| risk.correctness | high | Coalescing must preserve lifecycle bypasses, TTL filtering and pre-commit alarm durability |
| risk.fit | moderate | Shared debouncer refactor must keep PWA timing and telemetry delivery intact |
| risk.test | high | Fake-clock coverage must distinguish logical expiry, physical reclamation and consumed alarms |
| risk.security_or_contract | moderate | Claimed T0 behavior requires peer telemetry independence and unchanged durable rate limits |

## Phases

### Phase 1: Mesh directory churn filter, mesh debounce, and coalesced relay alarms

Daemon (`agents-plugin-tool/internal/wsremote/`):

1. `directory.go`: add `sameMeshDirectoryEntry` and `diffMeshDirectories` per Lever 1b, with a
   comment naming the telemetry fields and why peers do not need them.
2. `bridge.go` -> new `bridge_directory.go`: the pure move named in Lever 1a, in its own commit or
   clearly separated hunk. Then `directory_debounce.go` / `bridge.go`: add the mesh debounce
   constants and `BridgeOptions` fields per Lever 1a; `newDirectoryDebouncer` takes explicit
   delay/max.
3. `mesh_engine.go`: construct the mesh debouncer from the mesh pair; switch the three mesh diff sites
   (`syncDirectoryDelta` change and pending checks, and the existing-peer flush before new-peer
   snapshots) to `diffMeshDirectories`.

Relay (`agents-plugin-tool/deploy/cf-remote-relay/src/`):

4. `mesh-store.js`: add `MESH_ALARM_SLACK` and `meshAlarmAt` per Lever 2b.
5. `mesh.js` `append`: pre-arm at `meshAlarmAt(value.at + MESH_TTL)` only when no alarm is armed at
   or before it.
6. `worker.js` `updateAlarm`: arm-earlier-only per Lever 2a with the `fired` option used by
   `alarm()`, mesh term through `meshAlarmAt`; update its comment.

Tests:

7. `mesh_directory_filter_test.go`:
   - On a remote-bound session, `SubagentCount`, `BackgroundTaskCount`, and `busy`<->`idle` changes
     emit zero mesh frames across a full mesh max-wait.
   - A later label change emits one delta whose upsert carries the current counts and turn state,
     including the order label change (debounce armed) -> telemetry-only change -> flush, where the
     flushed upsert carries the later telemetry.
   - A stopped transition and a binding change still emit immediately.
   - A label burst coalesces until 15s quiet and is bounded at 30s.
   - The PWA bridge still publishes `turn_status` for the same busy/idle change at its unchanged 3s
     window.
   - `diffMeshDirectories` unit cases cover each ignored field and `stopped`.
   Existing mesh debounce tests move to the mesh defaults, including their literal step timings and
   failure messages naming 3s/5s, not only the constant names: `TestMeshEngineDirectoryDebounceBurstMaxNoOpBypass`,
   `TestMeshEngineLiveDebounceTimerDelivery`, and the ABA/peer-churn mesh cases in
   `directory_debounce_test.go`, plus mesh cases advancing `defaultDirectoryDebounceDelay/Max` in
   `mesh_engine_test.go`, `mesh_directory_clock_test.go`, and `directory_cache_test.go`. Bridge-only
   cases keep the bridge defaults.
8. `test/mesh-alarm.test.js`:
   - With an online destination and no devices, a run of send+ACK envelopes performs at most one
     alarm write in total and no `deleteAlarm`.
   - An offline backlog spread within one hour arms a single alarm at the hour boundary; after
     advancing past TTL + slack and `sweep()`, the rows are reclaimed and the alarm is `null`.
   - While any mesh row exists, `alarm !== null && alarm <= meshAlarmAt(earliest expiry)`.
   - `alarm()` re-arms when rows remain after its prune, including when the storage stub still
     reports the firing alarm during the handler (do not clear `ctx.storage.alarm` for this case).
   Update existing assertions that encode delete-on-idle only where the new contract requires it
   (e.g. `protocol.test.js` "terminal fetch disarms pair-only alarm" becomes: the alarm stays no
   later than the pair's expiry and the next `sweep()` leaves it `null`); keep the harness `sweep`
   invariant (`alarm !== null` iff device, pair, or mesh maintenance after a sweep).

Verification:

- `go test -race ./internal/wsremote/...` from `agents-plugin-tool/` passes (unset `WS_*` env);
  `GOOS=windows GOARCH=amd64 go vet ./internal/wsremote/...` and `GOOS=linux` likewise exit 0.
- `npm test` and `npm run check` in `agents-plugin-tool/deploy/cf-remote-relay/` pass.
- `rg -n "time\.Sleep|time\.After\(" ` over the new and modified Go tests is empty;
  `git diff --check` is clean; every authored or modified file is LF-only and <= 40,960 bytes.
- The Result records the T0 evidence above against the final diff and the deploy note (owner
  redeploys with `BLOBS_R2` bound, confirms `blobs: true`, re-measures `rowsWritten/hr`).

### Result (2faa232de) - 2026-12-09

- Implemented Phase 1 in `2faa232de` after the isolated directory-state extraction
  `3385fbe32`. The moved types and method bodies match the original `bridge.go`
  byte-for-byte, excluding the final blank line removed by formatting.
- Mesh comparisons now ignore `SubagentCount`, `BackgroundTaskCount`, and
  `busy`/`idle` activity. All three mesh diff sites use the new comparator;
  telemetry-only pending updates refresh the full pending entries without
  rescheduling. Real changes and newcomer snapshots retain current telemetry.
  Stopped, binding, lifecycle, admission, enable/disable and shutdown bypasses
  remain intact. Mesh timing is separately normalized to 15s/30s; the PWA
  comparator and 3s/5s timing remain unchanged.
- Relay alarms only arm absent or earlier deadlines. The fired handler explicitly
  treats its alarm as consumed, re-derives remaining work and stops after one
  trailing idle handler. Mesh pre-commit arms and maintenance use the next hour
  boundary; exact seven-day logical TTL, ACK deletion, durable rate buckets,
  replay, dedupe, watermarks and queue caps remain unchanged.
- New fake-clock/counting tests capture and decrypt actual mesh payloads, prove
  fresh pending/newcomer telemetry and PWA turn publication, and cover both fired
  alarm representations, exact logical TTL versus physical reclamation,
  hibernation, device liveness and bounded cleanup. Twelve online send+ACK cycles
  perform exactly one alarm write and zero deletes. Existing mesh timings and
  obsolete immediate-disarm assertions were migrated to the approved contract.

Verification:

- From `agents-plugin-tool/`, `go test -race ./internal/wsremote/... -count=1`:
  PASS, package 90.004s. The Python subprocess environment filtered every key
  beginning `WS_` before execution.
- With the same environment filtering,
  `GOOS=windows GOARCH=amd64 go vet ./internal/wsremote/...` and
  `GOOS=linux GOARCH=amd64 go vet ./internal/wsremote/...`: both exit 0.
- From `agents-plugin-tool/deploy/cf-remote-relay/`, `npm test`: 226/226 PASS;
  `npm run check`: exit 0.
- `rg -n 'time\.Sleep|time\.After\('` over all five new/modified Go test
  files: no matches. `git diff --check`: clean. Byte audit: all new/modified
  files LF-only and at most 40,960 B; `bridge.go` is 38,355 B.
- Independent `code-review-lite`: CLEAN, no remaining findings; full report
  read at `5276ef8a-01-findings.md`. Independent
  `code-review-performance:medium`: CLEAN, no remaining findings; full report
  read at `b2a23f78-01-findings.md`. Both independently reviewed
  `61507cfc7..2faa232de`. Reports are under the project cache's
  `review-paths/`; the findings and limits are recorded here.

Compatibility and decisions:

- T0 confirmed against the final diff. The old/base and new peer receive path
  merges the same entry shape (`mesh_engine_io.go:299`), projects only host and
  session identity/labels (`mesh_engine_io.go:456-467`), and counts entries
  (`mesh_engine.go:253`); it does not consume suppressed telemetry.
  `mesh_wire.go:51` and the envelope structs in `directory.go:167-180`
  retain their wire shapes. No SQLite schema, `relay_records` kind, daemon
  store shape, frame, route or protocol version changed.
- Old and new relay versions read/write the same rows and alarm timestamps.
  `mesh-store.js:32-37` still enforces exact logical TTL and
  `mesh-store.js:51-58` re-derives expiry/pruning from those rows.
  `mesh.js:199-205` retains the alarm-before-commit ordering.
  `worker.js:215-230,498-508` re-derives maintenance when the alarm fires;
  deploy/rollback therefore needs no migration or recovery transformation.
  New physical idle reclamation is less than one hour after exact expiry.
- Reused one in-memory diff helper with separate comparators; exported
  `DiffSessionDirectories` semantics remain intact. No extra filesystem,
  process, SQL read or durable-record work was added. The existing delivery
  test helper now stops an explicit bounded timer to keep all modified test
  files free of `time.After`.

Deployment and limits:

- No Cloudflare deployment was performed. The owner redeploys after merge with
  `BLOBS_R2` bound to `ws-remote-blobs`, confirms `blobs: true` in the
  relay hello, then re-measures `rowsWritten/hr`. Tracked `wrangler.toml`
  remains unchanged and commented.
- Omitted: live Cloudflare billing/alarm-order verification, Windows runtime
  measurements and antivirus syscall traces; this phase's evidence is the
  race suite, cross-platform vet, counting tests and static reviews. No visual
  reference applies. Unresolved: none.

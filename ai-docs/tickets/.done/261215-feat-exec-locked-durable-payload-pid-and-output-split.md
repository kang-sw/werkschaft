---
title: "ws/exec.locked 영속 페이로드 PID(PayloadPID) 추적 및 holder_pid/payload_pid 출력 분리"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8d4b76d3fd295e9e
sage-review-completeness-reviewed: 8d4b76d3fd295e9e
completed: 2026-12-15
---

# ws/exec.locked Durable PayloadPID Tracking and holder_pid/payload_pid Output Split

## Background

When a hosted job runs via `ws/exec.locked`, `HostedJobRow.PID` (`agents-plugin-tool/internal/execjob/hosted_types.go`) is recorded at `Holders.Spawn` (`agents-plugin-tool/internal/execjob/hosted_launch.go#L425-L451`) from `wsholder.ChildStatus.PID` (copied by `holderhub.childStatus` in `agents-plugin-tool/internal/holderhub/operations.go#L644-L663` from `wsholdergo.Status.PID`). Because `holderLockStarter` runs `ws-mcp lock` in-process inside the Core `wsholdergo` holder (`cmd/ws-mcp/holder_lock.go`), `holderLockProcess.PID()` returns `os.Getpid()` — the shared Core holder process PID rather than the lock-admitted payload process PID.

This creates two problems:
1. **Misleading `pid:` output and missing payload PID.** `writeHostedMetaWithOptions` (`internal/mcp/server_exec_hosted.go`) renders `pid: <v.PID>` in `ws/exec.locked`, `ws/exec.tail`, and `ws/exec.stop` responses, which reports the Core holder PID as if it were the command's PID, while `formatHostedList` (`ws/exec.list`) emits no PID fields at all.
2. **No durable payload PID across admission and daemon restarts.** On local locks, the payload does not exist until lock acquisition opens the anchor gate (`Admit`); on Windows (`internal/wslock/anchor_windows.go`), the anchor's `Identity.PID` is a never-resumed `cmd.exe` stub while the actual payload process is spawned separately inside `Admit` (`cmd.Process.Pid`); and on remote `--hold` (`cmd/ws-mcp/lock_remote_hold.go`), the local payload starts only after the remote controller reports `"held"`. Without durable `PayloadPID` propagation and storage in SQLite `exec_jobs`, neither live nor post-restart `exec.tail` / `exec.list` calls can report the true payload PID while queued or remote `run` jobs omit it.

Meanwhile, `HostedJobRow.PID` cannot simply be overwritten with the payload PID or set to `0` while queued: `Hosted.Write` (`internal/execjob/hosted_ops.go`) gates `exec.write` readiness on `j.row.PID != 0`, and `cmd/ws-mcp/holder_lock_inprocess_test.go` asserts `st.PID == f.record.PID` for both running and queued in-process lock jobs.

## Decisions

- **Owner decision `(4189)=a` — Durable `PayloadPID` tracking + output split (Option A, T0 transparent):**
  - **SQLite `exec_jobs` schema:** Add `PayloadPID int` to `HostedJobRow` (`internal/execjob/hosted_types.go`) and add `payload_pid` (`INTEGER NOT NULL DEFAULT 0`) to `exec_jobs` via `hostedStoreAddedColumns` (`internal/execjob/hosted_store.go`) at `hostedStoreSchemaVersion = 1` without bumping `user_version`.
  - **Preserve non-zero `HostedJobRow.PID` invariant:** Keep `HostedJobRow.PID` populated from `wsholdergo.Status.PID` at `Holders.Spawn` so `exec.write` readiness (`j.row.PID != 0` in `hosted_ops.go`) and `cmd/ws-mcp/holder_lock_inprocess_test.go` (`PID == record.PID`) remain unchanged.
  - **Origin of `PayloadPID` on lock admission (`err == nil` from `Admit`):**
    - **POSIX local (`internal/wslock/anchor_unix.go`):** `Identity.PID` after gate `exec` (the `/bin/sh` gate execs the resolved payload in place).
    - **Windows local (`internal/wslock/anchor_windows.go`):** `cmd.Process.Pid` captured at `Admit` (`payloadCmd.Process.Pid`) once resumed and stored on `windowsAnchor`.
    - **Remote `--hold` (`cmd/ws-mcp/lock_remote_hold.go`, `cmd/ws-mcp/lock_remote_controller.go`):** the local anchor's admitted payload PID (`Identity.PID` on POSIX, `payloadCmd.Process.Pid` on Windows) after `startLocalHold` admits the payload.
    - **Queued (pre-admission), failed admission (`Abort`, `LookPath` exit 127, `PayloadStartError` exit 126), remote `run`, and remote `probe`:** `PayloadPID` remains `0` and is omitted from JSON and MCP text output.
    - **(4390) POSIX post-admission exec failure (technical):** accept reporting the gate PID over detecting runtime `exec` failure - on POSIX, `unixAnchor.Admit` returns `nil` once `G\n` is written, so a gate whose `exec "$@"` fails at runtime (after the `anchorExecutableFormat` pre-check) exits 126 while `PayloadPID` already names the gate PID (the process that would have become the payload). The exit-126 "stays `0`" rule covers only failures detected before `Admit` returns; tests and docs record this edge rather than adding detection.
    - **(4391) Native `ws-mcp lock` fallback (technical):** accept an absent `payload_pid` over adding a native notifier channel - when `holderLockStarter.matches` fails (`cmd/ws-mcp/holder_lock.go`) and `ws-mcp lock` runs as a separate native child, `Status.PID` is the lock controller's own PID and no `PayloadPIDNotifier` exists, so output shows `holder_pid: <controller pid>` with `payload_pid:` omitted. This path is rare (mismatched hashes are retired) and harmless; record it with a code comment or one-line test.
  - **Wire & lifecycle propagation:** Propagate `PayloadPID` from the in-process lock controller (`cmd/ws-mcp/lock.go`, `lock_remote_hold.go`, `holder_lock.go`) through `wsholdergo` (`Status` and `Event` JSON with `omitempty`), `holderhub` / `wsholder` (`ChildStatus` and `Event` JSON with `omitempty`), and `execjob.Hosted` (`HolderEvent`, `Start`, and `reconcileUnlisted`, persisted via `h.save` / `PutMeta`).
  - **MCP metadata output split (`internal/mcp/server_exec_hosted.go`):** For locked jobs (`v.LockDomain != ""`), emit separate `holder_pid:` (`v.PID`, omitted if `0`) and `payload_pid:` (`v.PayloadPID`, omitted if `0`) in `ws/exec.locked`, `ws/exec.tail` (including search and `exec.stop` views via `writeHostedMetaWithOptions`), and `ws/exec.list` (`formatHostedList`). Keep plain `pid:` for non-locked `exec.shell` / `exec.run` (`v.LockDomain == ""`) and keep `formatHostedList` unchanged for non-locked jobs.
- **Rejected alternatives:**
  - `(4189)` Option B: Transient `wslockview` lookup only (does not survive finished/reaped lock domains or daemon restarts once the lock controller exits).
  - `(4189)` Option C: 1-file `holder_pid:` label rename only (fixes the misleading label without tracking or surfacing the actual payload PID).
- **Compatibility tier: T0 (transparent)** per `ai-docs/manuals/release-compatibility.md`:
  - **SQLite `exec_jobs`:** `hostedStoreAddedColumns` (`internal/execjob/hosted_store.go`) appends `payload_pid INTEGER NOT NULL DEFAULT 0` to `exec_jobs` at `hostedStoreSchemaVersion = 1` without bumping `user_version`. An older daemon selects and inserts only its own `hostedStoreColumns` list, ignores `payload_pid`, and on `ON CONFLICT(id) DO UPDATE SET` leaves `payload_pid` intact (or defaulted to `0` on new rows).
  - **`wsholdergo` wire JSON & `BinaryHash` equality:** `PayloadPID int` on `wsholdergo.Status`, `wsholdergo.Event`, `wsholder.ChildStatus`, and `wsholder.Event` uses `json:"payload_pid,omitempty"`, `ProtocolVersion` stays `1`, `wsholdergo.Dial` (`internal/wsholdergo/client.go`) enforces `h.BinaryHash == e.BinaryHash`, and `holderhub.Hub.retireOtherHashes` (`internal/holderhub/operations.go`) drains mismatched-hash holders rather than reusing them for new spawns. Older decoders ignore unknown JSON fields and unknown `Event.Op` values (`Hosted.HolderEvent` ignores events other than `"output"` and `"exit"`).
  - **MCP tool surface & text output:** `exec.locked`, `exec.tail`, `exec.stop`, and `exec.list` tool schemas do not change (`exec.locked` is GA per `ai-docs/manuals/ws-mcp.md`). Non-locked `exec.shell` / `exec.run` output is unchanged (`pid:` in `writeHostedMetaWithOptions`; no PID line in `formatHostedList`); locked job output splits `holder_pid:` and optional `payload_pid:`.

## Constraints

- Follow `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Performance (`ai-docs/manuals/performance.md`):** `exec_jobs` is Storage Type 2 (small mutable state in SQLite). Persist `PayloadPID` once upon admission or startup reconciliation via `h.save` (`PutMeta`, avoiding `tail_*` BLOB rewrites), never on output chunks, and write nothing when `PayloadPID` has not changed.
- **Testing (`ai-docs/manuals/testing.md`):** All new or modified Go tests under `agents-plugin-tool/` MUST use `internal/wstestutil` wait primitives (`Wait`, `WaitSignal`, `WaitContext`, `WaitDeadline`, or `ShortTimeoutContext`/`ShortTimeoutTimer` <= 2s for intentional timeout paths), MUST NOT add baseline rows to `internal/wstestutil/testdata/testwait-baseline/*.tsv` (`TestTestwaitRatchet`), MUST satisfy `TestWindowsTestStaticGuards`, and MUST target Go 1.23.0 (`agents-plugin-tool/go.mod`, avoiding Go 1.24+ APIs such as `t.Context()`).
- **Cross-platform parity:** `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` must pass without errors.

## Prior Decisions

- 261214-feat-exec-locked-reason-and-lock-history-persistence (2026-12-14, commit): "Keep hostedStoreSchemaVersion = 1 and add call_reason TEXT NOT NULL DEFAULT '' via hostedStoreAddedColumns, hostedStoreColumns (51 columns), hostedStorePut, scanHostedRow, and SQLiteHostedStore.put" — bearing: supports
- 261213-feat-exec-shell-local-timeout (2026-12-13, commit): "DeadlineAt is Type 2 small mutable state stored with existing row snapshots; scheduling/retries use memory and add no new store-write path. The additive NOT NULL DEFAULT 0 SQLite column preserves v1." — bearing: supports
- 261213-bug-holderhub-detached-orphan-recovery-and-full-stop (2026-12-13, commit): "Settle-under-transportMu invariant: dispatchEvent (reader goroutine) only raises detachedEpoch; settleDetachLocked runs only under e.transportMu + Hub.mu (deliverOne, attachRPC, withEpoch, replayCore)." — bearing: constrains
- 4898b4e559 (2026-12-13, commit): "Assignment requires pure T0: hostedStoreSchemaVersion stays 1; origin joins hostedStoreAddedColumns (NOT NULL DEFAULT ''), so an older daemon's SELECT/INSERT names only its own columns." — bearing: supports
- 261212-feat-exec-hud-incremental-updates (2026-12-13, Result (0bb437d1c6)): "The PID is stored after the launch_failed wake. This matches develop, and PID is not a HUD field." — bearing: supports
- 261212-feat-ws-mcp-dashboard-two-process-consolidation (2026-12-12, Decisions): "(Q1) Supervisor-free queue identity: a real per-job domain anchor whose Identity never changes for its UUID." — bearing: constrains
- 21c14c70f7 (2026-12-12, commit): "Failed startup and reconciliation replays stay in the bounded existing backoff loop. A complete subsequent census can settle an absent Core holder as lost and clears its recovery gate." — bearing: constrains
- 261202-feat-ws-holder-pipe-consumers-go-core-cutover (2026-12-02, Decisions): "Each Core row: Info.PID is the Core child's own PID while it runs and 0 after it exits, and Child.PID is the child PID. The shared Core holder PID is never a row's Info.PID." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wslock/anchor*.go, cmd/ws-mcp/lock*.go, cmd/ws-mcp/holder_lock.go, internal/wsholdergo/*, internal/wsholder/client.go, internal/holderhub/*, internal/execjob/hosted*.go, internal/mcp/server_exec_hosted.go |
| scope.surface | cross-module | touches wslock, wsholdergo, wsholder, holderhub, execjob, mcp, and cmd/ws-mcp wire, SQLite, and MCP output |
| scope.new_public_symbol | yes | wslock.Anchor.PayloadPID, wsholdergo.PayloadPIDNotifier, Status.PayloadPID, Event.PayloadPID, wsholder.ChildStatus.PayloadPID, wsholder.Event.PayloadPID, HostedJobRow.PayloadPID |
| scope.new_type_contract | yes | wslock.Anchor PayloadPID() int or optional interface, wsholdergo.PayloadPIDNotifier interface, additive Status/Event/ChildStatus/HostedJobRow fields |
| scope.test_surface | existing | internal/execjob/hosted_store_test.go, cmd/ws-mcp/holder_lock_inprocess_test.go, internal/mcp/server_exec_locked_test.go, server_exec_locked_remote_test.go, plus wslock/wsholdergo/holderhub tests |
| complexity.reuse_points | confirmed | hostedStoreAddedColumns and PutMeta in hosted_store.go, h.save and snapLocked in hosted.go, writeHostedMetaWithOptions and formatHostedLock in server_exec_hosted.go |
| complexity.side_effect_risk | moderate | modifies Core holder wire types, holderhub event delivery, SQLite exec_jobs schema via additive column, and MCP text formatting |
| risk.correctness | moderate | restart recovery ordering across j.recovering, replayHolder, reconcileUnlisted, and Windows/remote-hold admission failure exit 126/127 paths |
| risk.fit | moderate | keeps HostedJobRow.PID as Core holder PID for exec.write readiness and in-process tests while splitting MCP output only for locked jobs |
| risk.test | moderate | requires cross-platform vet, race tests across 6 packages, Windows anchor Pid coverage, and daemon restart lifecycle tests |
| risk.security_or_contract | moderate | T0 cross-version SQLite schema and wsholdergo JSON wire contract plus preserving non-locked exec.shell/run/list output |

## Phases

### Phase 1: Durable PayloadPID propagation, persistence, and MCP output split

#### 1. Anchor & lock-controller PayloadPID capture (`internal/wslock`, `cmd/ws-mcp`)

Expose the admitted payload PID from `wslock.Anchor` without changing `Identity().PID`:

```go
// internal/wslock/anchor.go (or optional interface queried via helper)
// PayloadPID returns the admitted payload OS PID after Admit returns nil,
// or 0 before admission, after Abort, or when payload launch failed (exit 126/127).
PayloadPID() int
```

- `unixAnchor` (`internal/wslock/anchor_unix.go`): set an admitted flag under `a.mu` only when `Admit` writes `"G\n"` and closes the pipe without error (`err == nil`); `PayloadPID()` returns `a.Identity().PID` once admitted, `0` otherwise.
- `windowsAnchor` (`internal/wslock/anchor_windows.go`): after `Admit` resumes `cmd` and stores `a.payloadCmd = cmd` under `a.mu`, `PayloadPID()` returns `int(a.payloadCmd.Process.Pid)` (the PID captured at `cmd.Process.Pid` after `cmd.Start()`), `0` otherwise.
- `cmd/ws-mcp/lock.go`: add `OnPayloadPID func(int)` to `lockRuntime` (wired through `runLockCommand` / `runLockControllerCore` via `lockControllerHooks` and `runLockRemoteControllerWith` via `lockRemoteControllerDeps`).
  - Local lock (`runLockControllerCore`): invoke `OnPayloadPID(pid)` once right after `d.Admit(startPayload)` returns `nil` (`pid > 0`). Never invoke when `hooks.Hold != nil`, when `Admit` fails (`err != nil`, including `PayloadStartError` / lookup error), or while waiting in queue.
  - Remote `--hold` (`cmd/ws-mcp/lock_remote_hold.go` + `cmd/ws-mcp/lock_remote_controller.go`): inside `startLocalHold`, record the admitted payload PID on `localHoldProcess` only when `d.Admit(wslock.StartGatePayload{})` returns `nil` (ignoring `lockAnchorPayloadError`, where `err` is coerced to `nil` for wait handling — check the raw `Admit` error before coercing so failed local holds keep `0`). Notify `OnPayloadPID(pid)` when `heldLocal` starts with `pid > 0`.
  - Remote `run` and remote `probe`: do not invoke `OnPayloadPID` (`PayloadPID` stays `0`).

#### 2. Holder wire & hub propagation (`cmd/ws-mcp/holder_lock.go`, `internal/wsholdergo`, `internal/wsholder`, `internal/holderhub`)

Propagate `PayloadPID` from `holderLockProcess` through `wsholdergo` and `holderhub` without altering `Process.PID()` (`os.Getpid()`) or `Status.PID`:

```go
// internal/wsholdergo/types.go
type PayloadPIDNotifier interface {
	PayloadPIDs() <-chan int
}

type Status struct {
	StartedAt       string          `json:"started_at,omitempty"`
	Audit           int             `json:"audit,omitempty"`
	Acked           bool            `json:"acked,omitempty"`
	ChildID         string          `json:"child_id"`
	Kind            string          `json:"kind"`
	Session         json.RawMessage `json:"session,omitempty"`
	State           string          `json:"state"`
	PID             int             `json:"pid"`
	PayloadPID      int             `json:"payload_pid,omitempty"`
	AttachmentEpoch uint64          `json:"attachment_epoch"`
	InputClosed     bool            `json:"input_closed"`
	FirstSeq        uint64          `json:"first_seq"`
	NextSeq         uint64          `json:"next_seq"`
	Totals          Totals          `json:"totals"`
	Exit            *ExitStatus     `json:"exit,omitempty"`
}

type Event struct {
	...
	Op              string      `json:"op"` // includes "payload_pid"
	ChildID         string      `json:"child_id"`
	AttachmentEpoch uint64      `json:"attachment_epoch"`
	PayloadPID      int         `json:"payload_pid,omitempty"`
	...
}
```

```go
// internal/wsholder/client.go
type ChildStatus struct {
	State       string `json:"state"`
	PID         int    `json:"pid,omitempty"`
	PayloadPID  int    `json:"payload_pid,omitempty"`
	Mode        string `json:"mode,omitempty"`
	...
}

type Event struct {
	Event      string `json:"event"`
	...
	PayloadPID int    `json:"payload_pid,omitempty"`
	...
}
```

- `holderLockProcess` (`cmd/ws-mcp/holder_lock.go`): keep `PID() int { return os.Getpid() }`, pass `OnPayloadPID` in `lockRuntime`, and implement `wsholdergo.PayloadPIDNotifier` (buffered channel closed on process completion so no goroutine leaks).
- `wsholdergo.Service` (`internal/wsholdergo/child.go`, `server.go`, `server_transport.go`):
  - Add `payloadPID int` to `child` (protected by `s.mu`), included in `statusLocked(c)` (and retained even when `c.state == "exited"` so an unacked exited child still reports `PayloadPID` across daemon restarts).
  - When `p` implements `PayloadPIDNotifier`, observe it in `Service.launch` until `p` finishes or a positive PID arrives, store `c.payloadPID`, and emit an `Event{Op: "payload_pid", ChildID: c.id, PayloadPID: pid}` to the attached subscriber (and ensure a reconnecting/reattaching client sees `Status.PayloadPID` in `Attach`/`Replay`/`Status`/`List`).
- `holderhub` (`internal/holderhub/hub.go`, `events.go`, `operations.go`):
  - `childStatus(st)` copies `PayloadPID: st.PayloadPID` (preserving `PayloadPID` even when `st.Exit != nil` clears `v.PID = 0`).
  - `translate(ev)` copies `PayloadPID: ev.PayloadPID`.
  - `deliverOne` updates `e.status.PayloadPID = ev.PayloadPID` when `ev.Op == "payload_pid"` with `ev.PayloadPID > 0`, and `updateStatusLocked` preserves `st.PayloadPID` when non-zero across status refreshes and exits.

#### 3. SQLite durability & daemon hot-swap/restart flow (`internal/execjob`)

Add `PayloadPID int` to `HostedJobRow` (`internal/execjob/hosted_types.go`) and persist it in SQLite `exec_jobs` (`internal/execjob/hosted_store.go`):

```go
// internal/execjob/hosted_store.go
var hostedStoreAddedColumns = []struct{ name, sql string }{
	...
	{"call_reason", `call_reason TEXT NOT NULL DEFAULT ''`},
	{"payload_pid", `payload_pid INTEGER NOT NULL DEFAULT 0`},
}
```

Update `hostedStoreColumns`, `hostedStorePut` (placeholders + `payload_pid = excluded.payload_pid`), `scanHostedRow` (`&r.PayloadPID`), and `put` (`row.PayloadPID` in `args`; `PutMeta` derives `UPDATE exec_jobs SET ...` from `hostedStoreColumns` automatically).

Verify both restart orderings in `internal/execjob/hosted.go`:
1. **Locked job admitted BEFORE daemon restart:**
   - Live admission delivers `wsholder.Event{Event: "payload_pid", PayloadPID: pid}` to `Hosted.HolderEvent`: under `h.mu`, if `ev.PayloadPID > 0 && j.row.PayloadPID != ev.PayloadPID`, set `j.row.PayloadPID = ev.PayloadPID`, snapshot `(row, rev) := h.snapLocked(j)`, unlock, and call `h.save(j, row, rev)` (`PutMeta`).
   - On daemon restart, `NewHosted` loads `j.row.PayloadPID` directly from SQLite (`LoadMeta`/`Load`). If the previous daemon died between `Admit` and `h.save`, `Hosted.Start()` (and `reconcileUnlisted`) reconciles `info.Child.PayloadPID` from `h.opts.Holders.List()` and saves `j.row.PayloadPID`.
2. **Locked job queued BEFORE daemon restart, admitted AFTER daemon restart:**
   - Before restart, `j.row.PID == holderPID` (`!= 0`) and `j.row.PayloadPID == 0` in SQLite.
   - On restart, `NewHosted` restores `j.row.PayloadPID == 0` and `Hosted.Start()` reattaches via `replayHolder`. Note: if `HolderEvent` receives `"payload_pid"` while `j.recovering` is still `true` (lines `820-851` in `hosted.go`), or if `PayloadPID` arrives via `info.Child.PayloadPID` in `Start`/`reconcileUnlisted`, ensure `"payload_pid"` is not silently dropped during recovery.
   - **(4392) Status-based refresh is the durability mechanism (technical):** status refresh over event-only delivery - the out-of-band `"payload_pid"` event (audit-event model, `wsholdergo/filters.go`) is dropped when no subscriber is attached and is never replayed from the ring, so it is only a fast path. Implement the refresh from `info.Child.PayloadPID` in `Hosted.Start` (alongside `stdinFromHolderLocked` for `owned && !ended` jobs) and in `reconcileUnlisted`, plus one status re-read at `exec_replay_done` (or from `replayHolder`'s attach status) that copies the hub's `ChildStatus.PayloadPID` into `j.row` - this closes the race where admission lands after `Start`'s `List()` snapshot while the hub swaps the recovery attachment and `deliverOne` drops the event for a non-matching `recovery.epoch` (`holderhub/events.go`). Persist via `h.save` only when the value changes; additionally accept `ev.PayloadPID > 0` from `HolderEvent` even while `j.recovering` is `true`.
   - Once the lock is granted after restart, `Admit` triggers `wsholdergo` -> `holderhub` -> `Hosted.HolderEvent`, which stores `j.row.PayloadPID` in memory and persists via `h.save`.
3. **Queued / remote `run` / remote `probe`:** `j.row.PayloadPID` stays `0` across launches and restarts.

#### 4. MCP output split (`internal/mcp/server_exec_hosted.go`)

Preserve `formatHostedLock` (`lock_state:` .. `lock_notice:`) and `lockedEmptyReasonHint` contiguity (`server_exec_locked_test.go`), and split PID rendering via a shared helper:

- **Non-locked jobs (`v.LockDomain == ""`):**
  - `writeHostedMetaWithOptions` (`ws/exec.run`, `ws/exec.shell`, `ws/exec.tail`, `ws/exec.stop`): unchanged — emits `pid: %d\n` only when `v.PID != 0`.
  - `formatHostedList` (`ws/exec.list`): unchanged — emits summary line + `formatHostedProbe` + `formatHostedLock` (no PID lines).
- **Locked jobs (`v.LockDomain != ""`):**
  - `writeHostedMetaWithOptions` (`ws/exec.locked`, `ws/exec.tail`, `ws/exec.stop`, including `formatHostedSearch`): at the `v.PID` slot after `cwd:`, emit:
    ```text
    holder_pid: <v.PID>        # when v.PID != 0
    payload_pid: <v.PayloadPID> # when v.PayloadPID != 0; omitted cleanly when 0
    ```
  - `formatHostedList` (`ws/exec.list`): immediately after `formatHostedLock(&b, v)`, call the same helper when `v.LockDomain != ""` so `ws/exec.list` also prints:
    ```text
    <exec_id>  <status>  <N> bytes  <command>
    lock_state: <state>
    ...
    holder_pid: <v.PID>        # when v.PID != 0
    payload_pid: <v.PayloadPID> # when v.PayloadPID != 0; omitted cleanly when 0
    ```

#### 5. Verification

- `internal/execjob/hosted_store_test.go`: round-trip `PayloadPID` in `hostedStoreFullRow`, verify `PutMeta` updates `payload_pid` without touching tails, and verify `OpenHostedStore` migrates a v1 `exec_jobs` table lacking `payload_pid` with `DEFAULT 0`.
- `internal/execjob`: verify live `"payload_pid"` persistence, daemon restart with job admitted before restart (both running and finished), and daemon restart with job queued before restart and admitted after restart, while `Hosted.Write` keeps succeeding once `j.row.PID != 0`.
- `internal/wslock`, `internal/wsholdergo`, `internal/holderhub`: verify POSIX and Windows `PayloadPID()` lifecycle (`0` before `Admit` / on `Abort` or failed `Admit`, actual PID after `Admit`), `wsholdergo` `Status`/`Event` `omitempty` encoding, and `ChildStatus.PayloadPID` survival across reconnect/exit while `Status.PID` remains `os.Getpid()` for in-process lock holders.
- `cmd/ws-mcp`: verify `holder_lock_inprocess_test.go` passes unchanged (`PID == record.PID`) and end-to-end tests cover local lock `PayloadPID`, remote `--hold` local anchor `PayloadPID`, and remote `run` / queued `PayloadPID == 0`. Record the native (non-in-process) `ws-mcp lock` fallback's absent `payload_pid` (4391) with a comment or one-line test.
- `internal/execjob` restart tests must cover the status-based refresh (4392) with no subscriber attached when the payload is admitted (event lost), proving `PayloadPID` is recovered from `info.Child.PayloadPID` and persisted, and the post-`List()` admission race (event dropped during recovery attachment swap) recovered by the `exec_replay_done` / attach-status re-read.
- `internal/mcp/server_exec_locked_test.go` and `server_exec_locked_remote_test.go`: verify `exec.locked`, `exec.tail`, and `exec.list` emit `holder_pid:` + `payload_pid:` when admitted, omit `payload_pid:` cleanly when `0` (queued or remote `run`), and preserve plain `pid:` and unchanged `exec.list` output for non-locked `exec.shell`/`exec.run`.
- Run `cd agents-plugin-tool && env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...` and `go test -race` on changed packages (`internal/wslock`, `internal/wsholdergo`, `internal/holderhub`, `internal/execjob`, `internal/mcp`, `cmd/ws-mcp`).

### Result (3927d5e58443) - 2026-12-15

- Locked jobs keep their controller PID for stdin readiness and report it as `holder_pid`. A locally admitted payload adds `payload_pid` across launch, tail, search, stop and list. The local anchor and remote hold publish the actual PID. Queued jobs, remote run/probe and native fallback omit it. Admitted identity survives exit and restart as history. Unlocked output, launch time and output offsets are unchanged.
- Admission travels through Core status, the live notification and the fresh attachment fence. Startup and incomplete-census retry recover a missing running holder PID even if admission was already durable. An admitted remote hold projects running while the initial queue view is stale. Later authoritative phases remain intact.
- SQLite checks found one metadata write for a changed live PID on an existing row, zero additional writes for duplicates or nonpositive notifications, and unchanged previews. Recovery reuses existing status and attach calls. No extra RPC or output-triggered admission write was added.
- T0 at `a3adf2a114` and `3927d5e58443`. In `internal/execjob/hosted_store.go` the old named-column reads and writes (93–126, 232–237, 380) ignore and preserve the additive column. New code (23, 91–127, 237–289, 350–391) keeps schema 1, defaults old rows to zero and reads the retained PID on reopen. Core protocol 1 uses optional JSON fields (`internal/wsholdergo/types.go` 17, 272, 303). Older readers ignore unknown fields, newer readers get zero when absent. Binary checks and retirement still apply (`client.go` 83–89, 190 and `internal/holderhub/operations.go` 752–780). MCP text formatting changes only for locked jobs (`internal/mcp/server_exec_hosted.go` 706–709, 785–805).
- POSIX post-admission exec failure retains the gate PID. A missing interpreter returned 1 on macOS, so the runbook describes a shell-dependent nonzero result. Pre-admission failure still leaves the PID unset.
- Focused lifecycle, status, storage, restart, stdin and MCP output tests passed. The post-List regression isolates fresh attach status by draining the old notification while Hosted is unbound and clearing the cached PID. The actual replay fence restored admission through a SQLite reopen.
- `GOOS=windows go vet ./...`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `gofmt -l` and `git diff --check` passed with zero warnings and no new baseline entries. Native Windows runtime and antivirus performance were not exercised on macOS.
- Independent lite and performance reviews are clear. The initial review fixes covered the early Spawn handoff, pre-wake remote hold display and the fresh attachment regression. The final follow-up synchronized the fixture configuration with the retirement worker under `scanMu`. The fresh attach test passed three consecutive targeted race runs.
- Full `go test -race -count=1` runs passed with zero emitted warnings. The initial `wslock`, `wsholdergo`, `holderhub` and `wsholder` run had 490 top-level passes and two skips. After review fixes, `execjob` and `holderhub` had 560 top-level passes and five skipped subtests. `cmd/ws-mcp` passed with 704 top-level passes and 13 skips using `-timeout 30m` after the default package deadline clamped waits. `internal/mcp` passed with 2,852 top-level passes and 13 skips using `-timeout 40m` after an earlier Darwin lock failure. Skips covered platform, tool availability, shell-only and opt-in cases. All 169 matches for “warning” in the last two logs were test names or temporary paths.

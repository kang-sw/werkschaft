---
title: 홀더↔데몬 양방향 전역 락 범위 정리(Phase 1) 및 실행/에이전트 Core TCP 연결 분리(Phase 2)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 26682573814e7b5c
sage-review-completeness-reviewed: 26682573814e7b5c
completed: 2026-12-13
---

# Holder-Daemon Bidirectional Lock-Scope Cleanup and Core TCP Connection Split

## Background

Under heavy multi-agent workloads (100–150 concurrent subprocesses across lead/worker harnesses and exec jobs), users experience severe interactive responsiveness degradation — to the point of having to cancel entire running process chains.

A source audit of both sides of the holder ↔ daemon communication path (at `212c5ce579`) confirmed concrete global lock contention on **both** the holder sending side and the daemon receiving/management side:

- **Holder side (`agents-plugin-tool/internal/wsholdergo/`):**
  - `Service.mu` is held across reply/event JSON marshaling (`server_transport.go:83-110, 201-279`, `protocol.go:89-102`), skip-regexp compilation (`child.go:255-256`), and per-chunk output-filter regexp matching (`output_filter.go:97-102, 125-160`).
  - Aggregate output eviction (`ring.go:57-75`) and terminal-entry eviction (`server.go:462-490`) scan every child linearly under `Service.mu` for each evicted record.
  - The connection reader (`server_transport.go:341-386`) executes `capture_note` file I/O (`filters.go:106-127`), signal-tree operations (`child.go:542-569`), and PTY resize (`pty.go:11-33`) synchronously, causing head-of-line admission stalls.
- **Daemon side (`agents-plugin-tool/internal/holderhub/`, `internal/execjob/`, `internal/wsdashboard/`):**
  - Hub-wide `opMu` is held across `Ensure`/census and Reserve RPCs (`holderhub/hub.go:339-363`), full Spawn + initial-input RPCs (`hub.go:401-523`), Full Stop (`operations.go:369-457`), and background old-generation retirement (`opMu` + `scanMu` across inventory and shutdown RPCs, `operations.go:666-719`), serializing unrelated child admissions.
  - Exec output ingestion (`execjob/hosted.go:723-791`) nests global `Hosted.mu` over global `OutputRings.mu` (`hosted_ring.go:174-190, 212-268`), and exit cleanup runs filesystem `os.Remove` on spill scripts directly under `Hosted.mu` (`hosted.go:944-956`, `windows_exec.go:107-119`), which stalls all exec event delivery on Windows corporate PCs running AhnLab V3.
  - Dashboard terminal sync (`wsdashboard/terminals.go:172-190`) holds global `terminals.mu` across `host.List()` and JSON session-metadata decoding, where `Hub.List()` (`holderhub/operations.go:342-366`) can indirectly retry durable-exit persistence and Ack RPCs.
- **Shared Core connection:** Core holders (`internal/holderhub/hub.go:51-55, 349-356, 416`) multiplex lead harnesses, worker harnesses, and exec jobs over a single loopback TCP connection per generation with one writer and a five-second write deadline (`server_transport.go:201-298`), allowing noisy exec output bursts to share stream bandwidth and ordering with agent harness control/prompts.

Conversely, `wsholdergo.Client` already decodes JSON outside `Client.mu`/`eventMu`, multiplexes up to 128 in-flight RPCs, and `Hub.dispatchEvent` only performs nonblocking enqueues into per-child 64-frame queues (`holderhub/events.go:305-332`); `execjob` SQLite writes are already outside `Hosted.mu`. Those healthy boundaries must be preserved.

## Decisions

- **(3767)=b & (3772)=a — Two-phase T0 ticket structure:** Land this work as one two-phase T0 ticket: **Phase 1** removes global-lock CPU, network RPC, and filesystem I/O work across both holder and daemon sides first (highest direct impact); **Phase 2** splits exec vs. harness traffic onto separate authenticated TCP connections against the existing Core holder listener once Phase 1 lands.
  - *Rejected:* Phase 1 only as a standalone ticket deferring connection split indefinitely (deferred stream isolation leaves noisy build output sharing a TCP writer with harness control).
  - *Rejected:* Bundling `wsagent` composer `PageInput` / `wsinbox` synchronous file-write locks into this ticket (kept separate to avoid overlap with the main performance track).
  - *Rejected:* Spawning a separate OS holder process per role or introducing a new wire framing/version (unnecessary process/AV overhead and would require a T3 boundary).
- **(3773)=ok — Compatibility Tier: T0 (transparent, patch-eligible):**
  - Existing v1 newline-delimited JSON frames, handshake version checks (`internal/wsholdergo/client.go:83`, `internal/wsholdergo/server_transport.go:325`), and per-connection child ownership rules (`server_transport.go:130-146`, `child.go:498-505` checking both epoch and connection identity) remain untouched.
  - Old daemons continue using a single TCP connection against a new Core holder without behavior change; new daemons using Phase 2 role-partitioned TCP connections work transparently against existing v1 Core holders because `wsholdergo.Service` already accepts multiple authenticated connections with per-connection subscriptions (`server.go:26, 89-150`, `server_transport.go:23-43`).
  - No on-disk store schema, MCP tool signature, or `/mcp` hello contract changes.
- **(3773)=ok — Clean boundary with `exec-job-lazy-history`:** Within `internal/execjob/`, this ticket is strictly limited to moving spill-script `os.Remove` out of `Hosted.mu` and shortening `Hosted.mu` / `OutputRings.mu` critical sections; the access-based RAM LRU (size being finalized there) and 128 KiB chunked gzip cold-spill storage redesign belong exclusively to the separate `exec-job-lazy-history` ticket.
  - `exec-job-lazy-history` is the sibling ticket `261213-feat-exec-job-lru-and-chunked-gzip-cold-spill`, still being drafted outside `develop` as of 2026-12-13 (lead, 2026-12-13). It is an inline scope boundary only, not a `related:`/`blocked-by:` dependency; neither ticket waits on the other.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Corporate Windows / AhnLab V3 file-I/O discipline:** Never perform filesystem operations (`os.Remove`, `stat`, file open/read/write) while holding a global daemon or holder mutex.
- **Preserved invariants:**
  - Holder `Service.mu` refactors must preserve exact ring cursor advancement, coalesced slice immutability, output-filter audit accuracy, and reply-before-event activation ordering.
  - Hub `opMu` refactors must preserve shutdown fencing, safe retirement of drained old generations, and unambiguous reservation/spawn failure semantics.
  - Exec and terminal refactors must preserve durable-exit-before-Ack ordering, stale-snapshot rejection, and exact cleanup ownership for spill scripts — including today's retry ownership, where a failed unlink keeps `scriptPath` so retirement retries the delete (`agents-plugin-tool/internal/execjob/windows_exec.go#L107-L120`).
  - Phase 2 connection partitioning must keep every child's reservation, spawn, stdin/signal input, attach/replay, event stream, recovery, and retirement on its single owning connection (never split one child's control and event sockets).
- **Out of scope:** `wsagent/visibility.go` (`PageInput` `wmu` across `wsinbox.sendEntry`), `exec-job-lazy-history` cold-spill storage, and BoardDB/git-marks HTTP locks.
- **Verification environment:** Run Go tests with `-race` on `w5090` via `ws/exec.locked(profile: "w5090", ...)` per project testing policy; follow `ai-docs/manuals/testing.md` (event-driven synchronization, no real-time sleeps).

## Prior Decisions

- 50ded31f77 (2026-12-12, commit): "Never infer non-admission from an absent PID." — bearing: constrains
- 261202-feat-ws-go-multiplexed-core-holder (2026-12-02, commit): "Implement runtime leaf only for 261202-feat-ws-go-multiplexed-core-holder" — bearing: supports
- 261212-feat-ws-mcp-dashboard-two-process-consolidation (2026-12-13, Result): "Unchanged, readers and writers alike: holder protocol-1 records under holders-go/ and holders-go/pty/" — bearing: constrains
- 8188798631 (2026-11-11, commit): "A listed but unattached holder answers 503 rather than a socket that cannot reach the shell" — bearing: constrains
- 2d12fb0e4d (2026-12-13, commit): "hosted stop routes by gc-/gp- child ID through Hub.Stop -> Client.Stop (holderhub/operations.go)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsholdergo/, holderhub/, execjob/, wsdashboard/ |
| scope.surface | cross-module | Hub launch and transport lifecycle; Hosted output and terminal sync |
| scope.new_public_symbol | unknown | Phases prescribe behavior and internal pool changes without specifying exported symbols |
| scope.new_type_contract | unknown | In-flight lifecycle fence and role pool representation remain unspecified |
| scope.test_surface | existing | internal/holderhub/isolation_test.go, generation_retirement_test.go, exec_recovery_test.go; internal/execjob/hosted_cleanup_pending_test.go under agents-plugin-tool/ |
| complexity.reuse_points | confirmed | wsholdergo.Client authentication, per-connection subscriptions and per-child delivery queues |
| complexity.side_effect_risk | high | Admission, shutdown, retirement, script cleanup and reconnect ownership change concurrently |
| risk.correctness | high | Cursor advancement, shutdown fencing and durable-exit-before-Ack must survive lock narrowing |
| risk.fit | moderate | Two phases span holder, hub, exec ingestion and dashboard registry |
| risk.test | high | Race and independent-connection recovery require deterministic integration barriers |
| risk.security_or_contract | high | Authenticated connection and epoch ownership plus unchanged v1 compatibility must remain exact |

## Phases

### Phase 1: Bidirectional Holder and Daemon Lock-Scope and CPU Cleanup (T0)

Eliminate unnecessary CPU, network RPC, and filesystem I/O work performed inside global mutexes on both the holder and daemon sides without changing v1 wire framing or ownership semantics.

**Holder-side work (`agents-plugin-tool/internal/wsholdergo/`):**

1. **Move JSON marshaling outside `Service.mu`:**
   - Refactor reply construction (`server_transport.go:83-110`, `protocol.go:89-102`) and outbound writer frame selection (`server_transport.go:201-260, 266-279`) so `Service.mu` is held only to snapshot immutable frame payloads/metadata and advance cursors; marshal JSON and encode wire bytes outside `Service.mu` before writing to the socket.
   - Preserve control-frame priority over output frames, round-robin fairness across children, and reply-before-event activation order.
2. **Move regexp compilation and output-filter matching outside `Service.mu`:**
   - Compile the skip regexp (`child.go:255-256`) before acquiring `Service.mu` during admission.
   - Perform `output_filter` regexp matching (`output_filter.go:97-102, 125-160`) in the ordered per-child stdout/stderr reader outside `Service.mu`, acquiring `Service.mu` only to record the filtered output/audit result.
3. **Replace O(N) per-eviction full-child scans:**
   - Replace the linear scan over all children on every aggregate ring record eviction (`ring.go:57-75`) and terminal-entry eviction (`server.go:462-490`) with an incremental eviction structure (e.g., ordered FIFO/min-heap candidate tracking) that preserves eviction priority (terminal rings first, acknowledged terminal rings before unacknowledged, least recently attached terminal rings first, then oldest arrival sequence; `ring.go:77-90`; terminal entries use acknowledged first then oldest terminalAt, excluding unacknowledged PTYs, `server.go:462-490`) without scanning every child per record.
4. **Eliminate connection-reader head-of-line stalls:**
   - Dispatch slow non-lifecycle RPC handlers that perform disk I/O or OS tree work — specifically `capture_note` (`filters.go:106-127`), signal-tree dispatch (`child.go:542-569`), and PTY resize (`pty.go:11-33`) — off the synchronous connection reader loop (`server_transport.go:341-386`) while preserving per-child ordering guarantees and reply delivery.
   - Per-child ordering today comes from the reader running RPCs serially, and on Windows PTY an INT signal is written into the same `c.input` queue as stdin (`process_windows.go:347-352`). Route `stdin` and `signal` for a child through one shared per-child ordered queue so a signal never overtakes earlier stdin; `resize` and `capture_note` have no such ordering coupling and may run independently.

**Daemon-side work (`agents-plugin-tool/internal/holderhub/`, `internal/execjob/`, `internal/wsdashboard/`):**

5. **Replace broad Hub-wide `opMu` across network RPCs and retirement:**
   - Narrow `Hub.opMu` (`holderhub/hub.go:339-363, 401-523`, `operations.go:369-457, 666-719`) into a short admission/lifecycle state fence plus tracked in-flight operations so concurrent child Launch/Reserve/Spawn RPCs and background old-generation retirement (`inventory` + `shutdown` + client close) do not block unrelated admissions.
   - Ensure Full Stop and shutdown fencing cleanly wait for or reject concurrent in-flight admissions without leaking reservations or leaving zombie children.
   - `opMu` guards no data; it is the gate that keeps a generation from being retired or shut down while a launch is selecting, reserving, or spawning on it. Replace it with a per-generation in-flight admission count that retirement and Full Stop wait on, keep concurrent `ensureManager`/`adopt`/`census` from racing each other, and keep reserve/spawn failure handling from ever treating an absent PID as proof of non-admission (50ded31f77).
6. **Remove filesystem I/O from `Hosted.mu` and tighten exec lock nesting:**
   - In `internal/execjob/hosted.go:944-956` (`endLocked` -> `removeScriptLocked` -> `windows_exec.go:107-119`), capture the spill-script path and claim its cleanup under `Hosted.mu`, then perform `os.Remove` **after releasing `Hosted.mu`** with explicit single-owner cleanup semantics; on unlink failure, hand the path back so retirement still retries the delete (preserved invariant above).
   - Convert every `removeScriptLocked` caller, not only exit: `endLocked`, `stopJobHolder`, `retireHolder`, `HolderGone`, `stop`, `pruneHistoryLocked` (`hosted_retention.go:148-155`), and the startup `sweepScripts` (`windows_exec.go:62-82`). A job whose cleanup is claimed but not yet finished must stay excluded from retention candidates (`hosted_retention.go:181`) so a failed unlink never hands its path back to an already-evicted job.
   - Shorten `Hosted.mu` -> `OutputRings.mu` critical sections (`hosted.go:723-791`, `hosted_ring.go:174-190, 212-268`) so exit tail snapshotting (`hosted.go:815-817, 981-998`) and output copies minimize global lock hold time without colliding with `exec-job-lazy-history`'s cold-spill redesign.
7. **Decouple dashboard terminal sync from global `terminals.mu`:**
   - Refactor `wsdashboard/terminals.go:172-190` so `host.List()` (or a side-effect-free Hub snapshot that does not retry durable-exit persistence/Ack RPCs under `holderhub/operations.go:342-366`) and JSON session-metadata decoding execute **outside** `terminals.mu`, acquiring `terminals.mu` only to apply the validated state diff with stale-snapshot rejection.
   - Stale-snapshot rejection is new: `terminals` has no version field today (`wsdashboard/terminals.go:101-114`), and correctness comes from running `sync` wholly under `terminals.mu` (only `listing.Incomplete` guards it). Once list/decode leave the lock, concurrent `sync` callers (`firstScan`, unknown-id `HolderEvent`, `get`/`list`, route helpers) can overlap, so take a monotonic sync sequence before the list call and drop any diff older than the last applied one.
   - The side-effect-free option is the existing `Hub.Snapshot()` (`holderhub/operations.go:340`); using it requires adding it to the `TerminalHost`/`HolderHost` interfaces. Durable-exit/Ack retry stays driven by exit delivery, census, and the remaining `List()` callers.

**Phase 1 Verification:**

- Run `go test -race` on `w5090` for `./internal/wsholdergo/...`, `./internal/holderhub/...`, `./internal/execjob/...`, `./internal/wsdashboard/...` plus `go vet`.
- Add deterministic, event-driven tests (per `ai-docs/manuals/testing.md`) proving:
  - Holder reply latency and concurrent child output ingestion are not blocked by heavy output-filter regexp matching or `capture_note` slow disk I/O.
  - Aggregate ring eviction and terminal eviction preserve exact ordering under high child counts (150+ simulated children) without O(N)-per-record rescan regressions.
  - Background old-generation retirement RPC stalls do not block unrelated Hub child Launch/Spawn admissions, while shutdown fencing remains race-free.
  - Spill-script removal executes outside `Hosted.mu` (verified via hook/barrier without real-time sleeps) and never double-deletes or leaks on error/exit paths.
  - Dashboard `terminals.sync` does not hold `terminals.mu` during `host.List()` / metadata decode and safely ignores stale snapshots.

### Result (1678a94c07) - 2026-12-13

Landed on `impl/develop/claw-gamma-karma`, range `a1081101eb..1678a94c07` (all T0, no wire change):

- Items 1-2 (`370fb1df10`): holder frames are marshalled by the connection writer outside `Service.mu` from immutable snapshots; `output_filter` regexp matching runs in the per-child reader, taking `Service.mu` only to record output/audit.
- Item 3 (`9cf74bab4c`): new `wsholdergo/eviction.go` indexed heaps (one candidate per eligible child) replace the per-eviction child scans for aggregate ring records and terminal entries, preserving the documented priority order; tests cover 150+ simulated children.
- Item 4 (`97c12acd39`, review fix `1678a94c07`): `capture_note`, `resize`, `signal` and `stdin` leave the synchronous reader; `stdin`/`signal` share one per-child FIFO, and a same-child `attach`/`replay`/`stop` joins that FIFO while it is non-empty, so it never overtakes input received earlier (empty-queue dispatch unchanged; per-entry slot ownership keeps Close cleanup exact). Close cancels queued work and joins handlers.
- Item 5 (`6c02da2f1c`, `1ded75f87e`): `Hub.opMu` is replaced by per-generation in-flight admission counts, a selecting count, generation-specific setup guards for ensure/adopt/census, retirement claims that skip busy generations and retry on drain (condition variable), and a separate lifecycle mutex. `Close` cancels and closes clients first, then joins in-flight admissions; ambiguous Spawn outcomes keep the absent-PID rule (50ded31f77).
- Item 6 (`c8b1976451`): spill-script `os.Remove` runs outside `Hosted.mu` via single-owner cleanup claims for every caller (exit, stop, retire, HolderGone, prune, startup sweep); a claimed job stays out of retention candidates and a failed unlink hands the path back. Output appends run outside `Hosted.mu` behind a per-job barrier so exit/stop snapshots include all accepted output; row totals and tails come from one ring lock.
- Item 7 (`f411eb9f9d6`): `terminals.sync` lists (via an optional side-effect-free `Snapshot()` when the host provides one) and decodes metadata outside `terminals.mu`, takes a monotonic sequence before listing, and drops diffs older than the last applied one.

Verification (w5090, `GOMAXPROCS=8`/`-p 2` bounded):

- `gofmt -l` on all 29 changed files: clean. `go build ./...`, `go vet` and `GOOS=windows go vet` for `wsholdergo`, `holderhub`, `execjob`, `wsdashboard`: pass, 0 warnings. `TestTestwaitRatchet`: pass.
- `go test -race -count=1`: `wsholdergo` 149.2s, `holderhub` 10.1s (re-run 10.3s after `1678a94c07`), `execjob` 127.8s: pass. `wsholdergo` full race suite after `1678a94c07`: pass (leaf run).
- `wsdashboard -race`: the bounded full run at `f411eb9f9d6` passed 3095 top-level tests, then hit its 30-minute timeout under host contention (not a hang). Its one failure, `TestCompanionAuthoringSchemaMatchesManual`, came from `ai-docs` not being synced. A follow-up run at `1678a94c07` with `ai-docs` synced covered the remaining 267 tests plus every Terminal/Holder/Reap/Scan test: 349 pass, 4 skip, 0 fail. No data races were reported in either log.
- Lite review: the performance reviewer found nothing. The correctness reviewer raised one Important finding (same-child attach overtaking queued input), fixed in `1678a94c07` with deterministic regression tests.

Not covered: native Windows execution and AV-latency measurement (execjob), and real-time latency benchmarks (lock-scope claims are source/test based).

### Phase 2: Separate Exec and Harness Core TCP Connections (T0)

Build on Phase 1's de-serialized locks by isolating noisy exec job traffic from agent harness traffic onto separate authenticated TCP connections against each existing Core holder listener, with zero extra holder OS processes and zero wire-protocol changes.

**Implementation scope (`agents-plugin-tool/internal/holderhub/` and `internal/wsholdergo/` verification):**

1. **Role-partitioned Core client pool in `holderhub`:**
   - Replace the single Core `wsholdergo.Client` per holder generation (`holderhub/hub.go:51-55, 264-286`) with role-specific authenticated connections to the same Core listener: one `harness` connection (for `lead` and `worker` children) and one `exec` connection (for `exec` children).
   - Route every lifecycle operation for a child — reservation, spawn, attach, replay, stdin/signal input, event delivery, disconnect recovery, and retirement — consistently through that child's owning role connection.
2. **Strict ownership and fallback invariants:**
   - Never split a single child's control RPCs and event subscription across two connections (`server_transport.go:130-146`, `child.go:498-505` enforce epoch + connection ownership).
   - Handle independent connection loss cleanly: a disconnect on the `exec` connection triggers replay/recovery for `exec` children without disrupting active `harness` children on the `harness` connection, and vice versa.
   - Cleanly close all role connections for a generation upon retirement/shutdown.
3. **Per-role reconnect and census:**
   - Today one client serves each generation (`holderhub/hub.go:51-55`); on disconnect `demux` marks every child of the generation for re-attach and loops a hub-wide `Scan` until that client recovers (`events.go:347-384`), and `census` re-attaches every child through it (`events.go:206-233`). Give each generation per-role client slots, per-role reconnect detection, and a census that re-attaches each child only on its own role connection — attaching on the wrong connection would silently transfer ownership (`server_transport.go:134-146`). The child's role comes from the session JSON `kind` every `LaunchWith` caller already passes; a child whose `kind` is exactly `exec` uses the `exec` connection, and every other child — including missing, partial, or unknown `kind` (e.g. `LaunchWith(wsholder.LaunchSpec{})` in `holderhub/hub_test.go:317`, records adopted from older daemons) — uses `harness`. Admission and census apply this same rule, and a child's role stays fixed for its lifetime. `ReplayRestored` (`operations.go:592-640`) is the template for per-role replay barriers.
   - Holder-wide `shutdown`, `list`, and `ack` act on the whole holder from any connection (`server_transport.go:369-381`, `server.go:404-461`): retirement sends `shutdown` once per generation, then closes both role connections.

**Phase 2 Verification:**

- Run `go test -race` on `w5090` for `./internal/holderhub/...`, `./internal/wsholdergo/...`, `./internal/execjob/...`, `./internal/wsagent/...`.
- Add deterministic integration tests proving:
  - High-volume exec output saturation (or a stalled exec connection reader/writer) does not delay control replies, stdin writes, or event delivery on the `harness` connection.
  - Disconnect and reconnect of the `exec` connection recovers exec children via replay without dropping or re-attaching `harness` children.
  - **T0 compatibility round-trip:** a single-connection legacy-style client and a dual-connection client both operate cleanly against the Core holder under unchanged v1 framing and epoch+connection ownership rules.

### Result (30f00c0691) - 2026-12-13

Landed on `impl/develop/claw-gamma-karma`, range `d4fbcb6835..30f00c0691`. Only `holderhub` changed (13 files, new `roles.go`/`roles_test.go`); T0, no wire or framing change, no extra holder processes.

- `de0a9ee6a7`: each generation holds role-indexed client slots (`harness`, `exec`). A child's role is fixed at entry creation by one shared helper used by admission and census: session JSON `kind` exactly `"exec"` selects `exec`, anything else (missing, partial, unknown, unparsable, adopted records) selects `harness`; PTY generations use only the harness slot. The `core.Manager` still owns the harness client; the exec client is a second authenticated `core.Dial` to the same endpoint, dialed lazily under the generation setup guard on the first exec admission or census need, with its event handler and per-role `demux` installed before exposure. Every per-child operation (reserve, spawn, input, stdin, signal, resize, stop, attach/replay/`ReplayRestored`, capture_note, status, resync, event filtering) resolves the child's own role slot. A role connection loss marks only that role's entries `needsReattach`; exec recovery redials the same endpoint and runs a role-restricted census before falling back to the Scan loop, while harness keeps the existing Scan-driven recovery. Census lists inventory once and re-attaches each child only on its role connection. Retirement and `StopAllFenced` send `shutdown` once per generation, then close both slots; `Close` closes every slot. The Phase 1 fences and the absent-PID ambiguous-spawn rule (50ded31f77) are unchanged.
- `30f00c0691`: a failed role-only census records its failure on the affected entries and slot instead of leaving the hub-wide `Incomplete` flag set after recovery succeeds. Adds tests for: a stalled exec reader not delaying harness status, input or output; exec-loss and harness-loss recovery each leaving the sibling role's epoch untouched, with replay that neither loses nor duplicates output; the role rule; PTY and harness-only generations never dialing exec; one shutdown per generation with both slots closed; census after adoption; failure followed by success; and a legacy single-connection client running alongside the dual-connection Hub, with cross-connection writes refused.

Verification (w5090, bounded parallelism):

- Leaf: build, Linux and Windows vet for `holderhub`/`wsholdergo`, focused holderhub race selector, `TestTestwaitRatchet`, full `holderhub` race (10.3s), full `wsholdergo` race (117.8s; `wsholdergo` is unchanged in this phase), six new tests individually, `GOMAXPROCS=2 -count=5` on the new tests: pass, 0 warnings.
- Integrated at `30f00c0691`: `gofmt -l internal/holderhub` clean; `go build ./...`; Linux and Windows `go vet` for `holderhub`, `wsholdergo`, `execjob`, `wsagent`, `wsdashboard`: pass. `TestTestwaitRatchet` pass. `-race -count=1`: `holderhub` 10.0s and `execjob` 120.2s pass. `wsdashboard -race -run 'Terminal|Holder|Reap|Scan|Hub'`: pass (59.1s).
- `wsagent -short -race` (398.5s): every test passed except `TestSwitchHarnessDurableRollbackMatrix` (transfer subtests) and `TestSwitchHarnessDurableFenceDrainsSwitch`, which reported 3 test-only data races. In those races the test writes `env.runner.opts.Backends[target]` (`harness_switch_durable_matrix_test.go:297/301/427`) while the conv loop reads the backend map (`compaction.go`, lifecycle); no holderhub frames appear. This branch does not touch `wsagent`, and the file is unchanged on `develop`. Under lower host load both tests passed alone with `-race -count=3`, so this is a pre-existing, load-dependent test-fixture race and is out of scope here.
- Lite review: correctness and performance reviewers both clean.

Not covered: native Windows execution, and a real old-binary daemon/holder round trip (compatibility is covered by the legacy-style client integration test and source review).


## Resolution (2026-12-13)

Phase 1 lock-scope/CPU cleanup (a1081101eb..1678a94c07) and Phase 2 role-partitioned Core connections (d4fbcb6835..30f00c0691) landed on impl/develop/claw-gamma-karma; integrated w5090 race verification and lite reviews recorded in each Result.

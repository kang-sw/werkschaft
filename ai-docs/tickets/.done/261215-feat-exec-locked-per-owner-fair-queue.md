---
title: "ws/exec.locked 오너별 공정 큐 스케줄링(Owner T0 전파 및 DRR ahead 정렬)"
related:
  261210-feat-exec-locked-adaptive-elastic-pool: "builds on the single default elastic pool, peer.slotMeta caching, and ahead == 0 guard serialization"
  261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat: "builds on N-slots, user ticket band, exclusive drain, and model_check_slots_test.go proofs"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: de9257b8cf84a88e
sage-review-completeness-reviewed: de9257b8cf84a88e
completed: 2026-12-15
---

# Per-Owner Work-Conserving DRR Fair-Share Queue Scheduling for ws/exec.locked

## Background

All `ws/exec.locked` calls from hosted MCP sessions share a single `default` elastic pool (`261210-feat-exec-locked-adaptive-elastic-pool`). Currently, `AcquireWithOptions` (`agents-plugin-tool/internal/wslock/lock.go`) counts waiting peers strictly in global FIFO `ticket` order (`other.less(a.entry)`). When one conversation/session owner (`Server.conversation` -> `HostedJobRow.Owner`) queues a burst of jobs (e.g., 4+ parallel compiles or test suites), a later owner submitting a single job is queued behind all earlier waiters from the busy owner even though that owner already holds active slots and has multiple queued waiters.

Owner decision `(4196)=c` authorizes **per-owner work-conserving DRR (Deficit Round-Robin / slot-plus-round) fair-share scheduling only**: propagate caller `Owner` end-to-end as a T0-transparent optional field and update `AcquireWithOptions`'s `ahead` computation within each priority tier and barrier segment, without altering lock filenames, `priority` semantics, `exclusive` drain rules, or adding timeout-based job classes or backfill state machines.

## Decisions

1. **Settled Scope (`(4196)=c`) — Per-owner work-conserving DRR fair-share only:**
   - Implement per-owner fair-share ordering inside the single `default` elastic `exec.locked` pool by propagating `Owner` end-to-end and updating the `ahead` computation in `AcquireWithOptions` (`agents-plugin-tool/internal/wslock/lock.go`). Preserve elastic cooldown across changes of queue head per (4422).
   - Deliberately untouched / out of scope:
     - **NO** timeout-based short-job priority class (e.g., `timeout_sec <= 120s`).
     - **NO** `exclusive` drain backfill.
     - **NO** extra scheduling state machine or new on-disk lock files.
     - **NO** change to lock filenames (`v1_<boot>_<ticket:020d>_<uuid>_<generation:020d>_<phase>`) or `priority` (`user` vs `normal`) semantics.
     - **NO** change to `wslock.Snapshot` / `Attempt.Position` or `wsdashboard` UI rendering.
   - *Rejected (Option A):* 3-way bundle combining per-owner DRR, `timeout_sec <= 120s` short-job priority class, and `exclusive` drain backfill — introduces timeout gaming/starvation vectors and backfill complexity outside settled scope.
   - *Rejected (Option B):* Per-owner DRR + delayed `exclusive` drain — adds extra scheduling state and weakens strict `exclusive` drain behavior.
   - *Rejected (Option D):* Keep global FIFO `ticket` ordering (no-op) — leaves single-owner job bursts delaying concurrent low-volume owners.

2. **End-to-End `Owner` Propagation (`Hosted` -> `ws-mcp lock` -> `wslockremote` -> `wslock`):**
   - **Daemon origin:** `Server.conversation` (`agents-plugin-tool/internal/mcp/server_exec_hosted.go#L77`) already flows through `remoteLockedLaunch` / `HostedLaunch.Owner` (`agents-plugin-tool/internal/mcp/server_exec_locked.go#L288`) onto `HostedJobRow.Owner` (`agents-plugin-tool/internal/execjob/hosted_types.go#L54`; `agents-plugin-tool/internal/execjob/hosted_launch.go#L186`) and daemon RAM `LockMeta.Owner` (`agents-plugin-tool/internal/execjob/hosted_lock.go#L259`).
   - **`Hosted.lockedArgv` (`agents-plugin-tool/internal/execjob/hosted_lock.go#L179-L242`):** When `row.Owner != ""`, append `"--owner", row.Owner` to the `ws-mcp lock` controller argv (alongside `--priority`, `--exclusive`, `--eta`). Leave `probeArgv` (`agents-plugin-tool/internal/execjob/hosted_probe.go#L59-L73`) unchanged because probes do not acquire lock slots. Update existing `lockedArgv` tests that launch with `Owner: "lead"` and assert exact `spawn.Argv` equality (`TestHostedLockWrapsOnlyTheSpawn` in `hosted_lock_test.go#L81-L85`, `TestHostedLockWave2aOptionsPropagation` in `hosted_lock_test.go#L239-L243`, `TestHostedRemoteLockPayloadAndApproval` in `hosted_lock_remote_test.go#L58-L65`, and `TestHostedRemoteLockWave2aArgvForwarding` in `hosted_lock_remote_test.go#L145-L155`) to expect `"--owner", "lead"`.
   - **`cmd/ws-mcp/lock.go`:** Add `Owner string` to `lockControllerOptions` (`#L35-L50`), register `--owner` in `runLockCommand` (`#L84-L117`), reject `--owner` in `probe` mode (`#L170-L175`) alongside `priority` and `exclusive`, and pass `Owner: opts.Owner` in `runLockControllerCore` (`#L581-L587`) to `l.AcquireWithOptions`.
   - **Remote wire & worker (`wslockremote`, `cmd/ws-mcp/lock_remote*`):** `runLockRemoteController` does NOT pass `ws-mcp lock` flags over SSH; `dialLockRemoteWorker` (`cmd/ws-mcp/lock_remote_tunnel.go#L411-L417`) runs `lock-remote-worker` and transmits options in `wslockremote.Control{Type: wslockremote.ControlStart, ...}` (`cmd/ws-mcp/lock_remote_controller_options.go#L258`).
     - Add `Owner string` (`json:"owner,omitempty"`) to `wslockremote.Control` (`agents-plugin-tool/internal/wslockremote/control.go#L169-L284`) with **no** `ControlHello.Features` gate (do NOT add `Owner` to `lockRemoteNeedsWave2aOptions` at `cmd/ws-mcp/lock_remote_controller.go#L905-L907`).
     - Populate `Owner: opts.Owner` in `prepareLockRemote` (`cmd/ws-mcp/lock_remote_controller_options.go#L258`).
     - Reject NUL runes (`\x00`) in `s.Owner` in `wslockremote.ValidateStart` (`agents-plugin-tool/internal/wslockremote/start.go#L16-L151`, consistent with `Argv`/`Shell`/`Env` NUL checks).
     - Forward `Owner: start.Owner` into `lockControllerOptions` in **both** `cmd/ws-mcp/lock_remote_worker.go#L351` (normal/run mode) **and** `cmd/ws-mcp/lock_remote_hold.go#L106-L111` (`--hold` mode).
   - **`internal/wslock`:** Add `Owner string` to `AcquireOptions` (`slots.go#L12-L25`), `Lease` (`lock.go#L484-L512`), `record` (`lock.go#L127-L141`, tagged `json:"owner,omitempty"`), and `slotMeta` (`slots.go#L51-L62`). `Lease.publish` (`lock.go#L525-L526`) writes `Owner` with every phase record, and `Lock.loadPeer` (`lock.go#L321-L368`) caches `r.Owner` in `p.slotMeta` only when `p.generation != e.generation`. Steady-state polls hit `p != nil && p.generation == e.generation` (`#L321-L323`) and perform **zero** extra file opens or reads. Because `Owner` is immutable from generation 1 (`waiting`), even stale-ENOENT cached `slotMeta` (`#L330-L332`) retains the peer's exact `Owner`.

3. **Empty `Owner == ""` Isolation & Work-Conserving DRR `ahead` Ordering:**
   - **Empty owner safety:** Empty `Owner == ""` (legacy binaries, direct CLI callers omitting `--owner`, or unpropagated remote starts) MUST map to a distinct per-record key (`"id:" + domainUUID`) rather than a shared `""` bucket, using distinct prefixes so a real `Owner` string cannot collide with a UUID key:

```go
func ownerBucketKey(owner, domainID string) string {
	if owner != "" {
		return "owner:" + owner
	}
	return "id:" + domainID
}
```

   - **Admission order in `AcquireWithOptions`** (`agents-plugin-tool/internal/wslock/lock.go:700-746`). Reuse the existing scan and cached metadata. Skip removed peers and suspected waiters as today. Include the waiting contender itself exactly once in the ranking using its own lease data. Exclude self from peer occupancy and cooldown checks.
     1. **Held counts.** For each held peer, add the length of `meta.Slots` (one if empty) to `heldByOwner[ownerBucketKey(meta.Owner, other.id)]` across bands. Keep the existing occupancy and immutable `other.less(a.entry)` slot arbitration.
     2. **(4420) Effective ticket bands.** Use the filename ticket for self and peers. Tickets below `normalTicketBase` precede all tickets at or above it. Keep `entry.less` (ticket, UUID) for FIFO comparisons and ties. Wave 2a (`fc8b2c824`, `lock.go:147-149,642-659`) places an early Wave 1 waiter in the low band and falls back to `maxAll + 1` when the user band is exhausted. Deriving precedence from JSON priority could invert the former and deadlock a normal waiter against a later overflow user-exclusive waiter.
     3. **(4421)=A FIFO boundaries.** In each band walk waiters in `entry.less` order. Every Wave 1 (`Legacy`) or exclusive waiter forms a full-capacity boundary. Every remaining ownerless waiter forms a one-slot boundary. Keep each boundary in its FIFO position, including when self is exclusive or ownerless. Count all preceding bands, segments and boundaries toward `ahead`, charging capacity for each full boundary and one for every other waiter. Ignore all later bands, segments and boundaries. A one-slot boundary reserves only its position and allows concurrent use of remaining slots. An old FIFO controller and a new ownerless CLI controller appear identical. This ordering prevents mutual deferral while a slot is free.
        - Rejected: Option B, an optional scheduling capability on disk to distinguish old FIFO peers from ownerless DRR participants. The FIFO boundary preserves coexistence with the existing record contract.
     4. **DRR within each contiguous named-owner segment.** Reset round counts at each boundary and band change. Assign each named waiter its zero-based count of earlier same-owner waiters in that segment. Rank by `(heldByOwner[ownerKey] + roundIndex, entry.ticket, entry.id)`. Add one to `ahead` for each lower tuple in self's segment. Keep the base admission rule and allow one owner to fill the pool up to elastic capacity when the guard permits.
     5. **(4422)=A Guard revalidation.** Evaluate `elasticGuard` only at `ahead == 0`. A DRR head can change between evaluation and publication. For every guard-path claim, including a free base-index slot, check `withinCooldown` against `maxAcquiredAt` of all other held records, including tentative claims of either ticket order, at the primary gate and every extra Darwin gate scan. Retain the zero-timestamp exemption. On a fresh conflict at any gate, clear the guard claim, republish waiting and retry only after a fresh scan. Both contenders may withdraw. Remove `smallerMaxAcquiredAt` and its accumulation from `slots.go`. Keep `conflictsWithSmaller` and the smaller-ticket mask, count and unknown flags for slot arbitration.
        - Rejected: Option B, reverting to FIFO above the base threshold. It would narrow owner fairness and require a separate ranking rule.

4. **Compatibility Tier — T0 (transparent), source-verified per `ai-docs/manuals/release-compatibility.md`:**
   - **On-disk lock `record` (`agents-plugin-tool/internal/wslock/lock.go#L127-L141`, `#L336-L366`, `#L525-L526`):** `Owner` (`json:"owner,omitempty"`) is decoded via `encoding/json` (`#L337`). Old binaries ignore unknown `"owner"` fields; new binaries reading old records see `r.Owner == ""` and map each record to `"id:" + e.id` with FIFO demand per (4421). Older controllers continue comparing tickets (`lock.go:720-745`). Both sides agree on their relative order across ownerless boundaries. Each controller writes its own phase records, so reopening with the new binary needs no data recovery. Filenames (`#L150-L171`) are untouched.
   - **Remote wire `wslockremote.Control` (`agents-plugin-tool/internal/wslockremote/control.go#L166-L284`):** `Owner` (`json:"owner,omitempty"`) relies on `Control`'s documented unknown-field-tolerant JSON decoding (`#L166-L168`) without a `ControlHello.Features` gate. Per `cmd/ws-mcp/lock_remote_controller.go#L538`, default remote profiles (`RemoteBinPath == ""`) already enforce exact `m.Release == version` auto-bootstrapping, while explicit `RemoteBinPath != ""` overrides across releases sharing `ProtocolVersion == 1` safely ignore unknown `"owner"` (old worker) or default `"owner"` to `""` (old controller).
   - **Local controller launch (`agents-plugin-tool/internal/execjob/hosted_lock.go#L179-L242`, `agents-plugin-tool/cmd/ws-mcp/lock.go#L84-L147`):** `Hosted` spawns `h.opts.LockBinary` (the local `ws-mcp` path from `os.Executable()` in `cmd/ws-mcp/exec_hosted.go:107-120`) and passes `--owner` only when `row.Owner != ""`. Direct CLI callers omitting `--owner` retain FIFO ordering under (4421).
   - Patch-compatible (`0.55.x`); zero T3 boundaries.

5. **(4423) Model admission interleavings explicitly.** Use bounded owner- and scheduler-aware scenarios over a flat-capacity, role-only model because the latter merges distinct contenders and cannot expose a head change between guard evaluation and publication. Keep the existing drain proofs scoped to recurring normal contenders against exclusive and Wave 1 waiters.
   - Rejected: extending only the scenario list with new owner labels while retaining the existing wait and gate transitions.

6. **(4403)=a / Office (4148)=a — Phase 1 progress assumption.** Keep the all-peer cooldown check from (4422) at every gate. Safety must hold for arbitrary gate delays. For progress under weak fairness, assume an eventually stable suffix in which each tentative guard completes gate validation within its positive cooldown. Production imposes no gate deadline. If tentative claims repeatedly age past cooldown, two contenders can alternate withdrawals indefinitely even after arrivals stop. Retain the unrestricted-delay counterexample and verify progress from every reachable state once those delays cease. Admitted holders still age out under weak fairness. This decision leaves the protocol, record format and mixed-version behavior unchanged.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)

- **Performance (`ai-docs/manuals/performance.md`):** Cache `Owner` in `peer.slotMeta` inside `Lock.loadPeer` (`lock.go#L321-L368`) so steady-state waiter polls (`p.generation == e.generation`) perform **zero** extra file opens or reads (`FileIO.Opens` / `FileIO.Reads` unchanged). Compute `heldByOwner` and `roundIndex` strictly in memory over the `entries` slice already retrieved by `l.list()`.
- **Unified test wait criteria (`rule.unified-test-wait-criteria`, `ai-docs/manuals/testing.md`):** Every new or modified Go test MUST use `internal/wstestutil` wait primitives (`Wait`, `WaitSignal`, `WaitContext`, `WaitDeadline`) or deterministic event/clock hooks. No raw `time.Sleep`, `time.After`, `time.NewTimer`/`NewTicker`/`Tick`/`AfterFunc`, `time.Now().Add` deadline loops, or non-browser `context.WithTimeout`/`WithDeadline`; NEVER add rows to `internal/wstestutil/testdata/testwait-baseline/*.tsv`. Pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` (`CanonicalTempDir`, `CloseBeforeTempDir`, guarded `.Perm()`, sorted `os.ReadDir`).
- **Go `1.23.0` compatibility (`agents-plugin-tool/go.mod#L3`):** Do not use Go 1.24+ APIs (such as `t.Context()`).
- **Host-neutrality (`(3909)=a`, `ai-docs/manuals/shipped-surface-boundary.md`):** Never hardcode machine-local `exec.lock_profiles` names, private hostnames, commit hashes, or devenv ticket stems in shipped code, comments, tests, or verification commands.
- **Cross-platform parity:** Verify `GOOS=windows go vet ./...` passes cleanly.

## Prior Decisions

- `261210-feat-exec-locked-adaptive-elastic-pool` (`(3266)=a`, `(3284)`, `(3291)`): Established the single `default` elastic `exec.locked` pool, `AcquireOptions.Capacity = max_slots`, `peer.slotMeta` extension pattern, and head-of-queue (`occupancy.ahead == 0`) elastic guard serialization — DRR fair-share ordering operates inside this single pool and preserves head-only guard evaluation with gate revalidation per (4422).
- `261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat` (`model_check_slots_test.go`, `model_check_slots_scenarios_test.go`): Established N-slots, `user` ticket-band priority (`normalTicketBase`), `exclusive` drain (`ahead += capacity`), legacy Wave 1 T0 coexistence, and exhaustive Tarjan SCC starvation-freedom proofs (`TestModelCheckSlots_StarvationFreedom_RecurringNormal`).
- `fc8b2c824` (2026-12-08, `internal/wslock/lock.go`, `slots.go`): Established generation-keyed `peer.slotMeta` caching (zero opens on unchanged generation) and `conflictsWithSmaller` gate withdrawal (`slots.go#L127-L130`).
- `eecd32366` (2026-12-07, `internal/execjob/hosted_lock.go`): Established that the holder owns the `ws-mcp lock` controller while `Hosted` / `LockProjector` projects `HostedJobRow.Owner` into daemon RAM `LockMeta.Owner`.
- `92e3bf0d2c` (2026-12-10, `internal/wslock`): Guard admission requires a queue head even for a free base slot. A fresh smaller-ticket holder inside cooldown causes tentative guard withdrawal. Decision (4422) extends this check to all fresh held peers because DRR can replace the head before publication.
- Wave 2a's T0 filename decision records that a Wave 1 peer may take a ticket below `normalTicketBase` in an empty or user-only lane even though it has no JSON priority. The ticket allocator also falls back to `maxAll + 1` when the user band is exhausted (`internal/wslock/lock.go`, `AcquireWithOptions`).

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/execjob/hosted_lock.go, cmd/ws-mcp/lock.go, lock_remote_controller_options.go, lock_remote_worker.go, lock_remote_hold.go, internal/wslockremote/control.go, start.go, internal/wslock/slots.go, lock.go, elastic_window.go, plus tests |
| scope.surface | cross-module | AcquireOptions.Owner, wslockremote.Control.Owner, Hosted.lockedArgv --owner flag, and AcquireWithOptions ahead ordering across execjob, cmd/ws-mcp, wslockremote, and wslock |
| scope.new_public_symbol | yes | AcquireOptions.Owner, Lease.Owner, wslockremote.Control.Owner |
| scope.new_type_contract | yes | optional Owner string fields on AcquireOptions, Lease, and wslockremote.Control plus --owner CLI flag on ws-mcp lock |
| scope.test_surface | existing | agents-plugin-tool/internal/execjob/hosted_lock_test.go, hosted_lock_remote_test.go, internal/wslock/lock_test.go, elastic_admission_test.go, model_check_slots_test.go, model_check_slots_search_test.go (smcEvalWait, smcEvalGate, arrivalSymmetry), model_check_slots_scenarios_test.go, internal/wslockremote/*_test.go, cmd/ws-mcp/*_test.go |
| complexity.reuse_points | confirmed | HostedJobRow.Owner, LockMeta.Owner, peer.slotMeta caching in Lock.loadPeer, occupancy.ahead, elasticGuard, cooldownConflict, laneOccupancy.maxAcquiredAt, and model_check_slots_scenarios_test.go |
| complexity.side_effect_risk | moderate | propagates optional T0 Owner across hosted/CLI/remote/disk paths and alters AcquireWithOptions waiter ordering inside default pool |
| risk.correctness | moderate | preserve effective bands, full and one-slot FIFO boundaries, DRR progress and cooldown under changing heads at every gate |
| risk.fit | low | additive omitempty T0 fields and in-memory ahead calculation over existing entries scan without changing lock filenames, Snapshot, or UI |
| risk.test | moderate | requires updating four exact spawn.Argv assertions, Lock.CountFileIO zero-poll checks, and exhaustive Tarjan SCC model-check proofs |
| risk.security_or_contract | moderate | T0 cross-version coexistence for Control and lock record JSON, ValidateStart NUL rejection, and preserving ticket-band precedence and exclusive drain |

## Phases

### Phase 1: T0 Owner Propagation and Work-Conserving DRR Fair-Share Ordering

1. **Propagate `Owner` end-to-end (T0 optional/`omitempty`):**
   - `agents-plugin-tool/internal/execjob/hosted_lock.go`: In `Hosted.lockedArgv`, append `"--owner", row.Owner` when `row.Owner != ""`. Update `TestHostedLockWrapsOnlyTheSpawn` (`hosted_lock_test.go#L81-L85`), `TestHostedLockWave2aOptionsPropagation` (`hosted_lock_test.go#L239-L243`), `TestHostedRemoteLockPayloadAndApproval` (`hosted_lock_remote_test.go#L58-L65`), and `TestHostedRemoteLockWave2aArgvForwarding` (`hosted_lock_remote_test.go#L145-L155`) expectations for `"--owner", "lead"`, and add coverage verifying empty `row.Owner` omits `--owner`.
   - `agents-plugin-tool/cmd/ws-mcp/lock.go`: Add `Owner string` to `lockControllerOptions`, bind `--owner` in `runLockCommand`, reject `--owner` in `probe` mode, and forward `Owner: opts.Owner` into `wslock.AcquireOptions` in `runLockControllerCore`.
   - `agents-plugin-tool/internal/wslockremote/control.go` & `start.go`: Add `Owner string` (`json:"owner,omitempty"`) to `Control` without any `ControlHello.Features` gate; reject NUL runes in `s.Owner` in `ValidateStart`.
   - `agents-plugin-tool/cmd/ws-mcp/lock_remote_controller_options.go`, `lock_remote_worker.go`, `lock_remote_hold.go`: Populate `Control.Owner` in `prepareLockRemote` and forward `start.Owner` to `lockControllerOptions.Owner` in both `lock_remote_worker.go` and `lock_remote_hold.go`.
   - `agents-plugin-tool/internal/wslock/slots.go` & `lock.go`: Add `Owner string` to `AcquireOptions`, `Lease`, `record` (`json:"owner,omitempty"`), and `slotMeta`. Write `Owner` in `Lease.publish` and cache `r.Owner` in `p.slotMeta` inside `Lock.loadPeer` on generation change only.

2. **Implement DRR `ahead` ordering in `AcquireWithOptions` (`agents-plugin-tool/internal/wslock/lock.go`):**
   - Map `Owner == ""` to `"id:" + domainUUID` and non-empty `Owner` to `"owner:" + owner` so legacy/CLI records never share a bucket.
   - Replace FIFO-only `ahead` counting with the in-memory order from Decisions §3. Use effective filename bands and UUID ties (4420), full-capacity Wave 1/exclusive and one-slot ownerless FIFO boundaries (4421), and segment-local DRR with all held counts. Preserve work conservation, exclusive drain and immutable slot arbitration. No additional file I/O.
   - Apply (4422) in `elastic_window.go` (`cooldownConflict`), `slots.go` and `lock.go`. Remove `smallerMaxAcquiredAt`, use all-peer `maxAcquiredAt` for guard claims and route both primary and additional gate cooldown conflicts through withdrawal and fresh retry. Keep the guard head-only.

3. **Tests & Verification:**
   - **Unit & concurrency (`internal/wslock`):**
     - Multi-owner contention (e.g., Owner A holds 1-2 slots and has 3 waiters while fresh Owner B submits 1 waiter -> B jumps ahead of A's queued waiters; once A's held jobs drain, A's waiter advances fairly without starving).
     - Work conservation (lone owner fills up to full `BaseSlots` / elastic `Capacity`).
     - (4421) Verify isolated ownerless UUID keys, FIFO order for self and peers, one-slot demand and DRR on both sides. With two slots, A holding one, an earlier new A waiter and a later old FIFO waiter, A must use the free slot without waiting for the holder to drain. Also reverse arrival order and cover a new ownerless CLI waiter.
     - (4420) Check a busy low-band user ahead of a fresh normal, Wave 1 waiters in both bands, UUID ties at boundaries, and a user-exclusive overflow ticket behind an earlier normal with no circular wait.
     - (4422) In `elastic_admission_test.go` use deterministic hooks and a fake clock. With base 1 and max 3, aged A and X hold slots 0 and 1. Earlier A and later B wait. B evaluates slot 2, holder A releases, then waiter A evaluates slot 0. B publishes and passes first. A must withdraw on seeing fresh B. Cover both gate paths, simultaneous tentative withdrawal and eventual retry after cooldown. Retain zero-timestamp and immutable collision checks.
     - `Exclusive` & `Legacy` barrier safety (recurring normal owners cannot leapfrog an earlier `Exclusive`/`Legacy` waiter, and no cyclic deadlock occurs across a barrier sitting between two normal waiters).
     - Performance regression check using `Lock.CountFileIO()` asserting steady-state polls add **zero** `Opens`/`Reads`.
     - Extend `model_check_slots_test.go`, `smcEvalWait` in `model_check_slots_search_test.go`, and `model_check_slots_scenarios_test.go` to verify safety + Tarjan SCC starvation-freedom with DRR owner-weighted `ahead` ordering alongside `Exclusive` and `Legacy` barriers.
     - For (4423), distinguish owners and FIFO/DRR participation in `smcConfig` and `arrivalSymmetry` (or disable symmetry for unequal participants). Exercise both Wave 1 bands, UUID ties, and explicit exhausted-band fixtures outside ticket compression. Model base and maximum capacity, cooldown freshness and expiry, and separate evaluation, tentative publication, gate validation (`smcEvalGate`), withdrawal and retry. Include interleavings where a holder leaves between two guard evaluations. Prove progress after contention stabilizes under weak fairness.
     - Require negative controls with witnesses for the overflow user-exclusive cycle, a mixed FIFO/DRR free slot left idle, and two disjoint guard admissions within one cooldown. Check the corresponding positive schedules and retain the existing safety and recurring-normal SCC controls.
   - **Remote & CLI & Hosted (`internal/wslockremote`, `internal/execjob`, `cmd/ws-mcp`):**
     - `wslockremote`: `Control` JSON round-trip with `owner` (`omitempty`), unknown-field tolerance, and `ValidateStart` NUL rejection.
     - `execjob`: `lockedArgv` emits `--owner <id>` when `Owner != ""` and omits it when empty.
     - `cmd/ws-mcp`: `--owner` flag parsing, `probe` rejection, forwarding through `prepareLockRemote` -> `lock-remote-worker` and `--hold` controller path, and end-to-end `ws-mcp lock --owner` fair ordering.
   - **Host-neutral verification commands (from `agents-plugin-tool/`):**
     - `gofmt -l .` (must be empty)
     - `go vet ./...`
     - `GOOS=windows go vet ./...`
     - `go test -count=1 ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`
     - `go test -race -count=1 ./internal/wslock/...`
     - `go test -race -count=1 ./internal/wslockremote/...`
     - `go test -race -count=1 ./internal/execjob/...`
     - `go test -race -count=1 ./cmd/ws-mcp/...`
     - `go test -race -timeout 40m -count=1 ./internal/mcp/...`

### Result (7cc0a71562) - 2026-12-15

Reviewed HEAD `7cc0a71562ae37f4574172c2d7f2c6a2042ee0db` carries the T0 optional owner from hosted launches through local and remote run and hold controllers into generation-cached lease records. Admission ranks named waiters by held slots and segment-local rounds within filename ticket bands. Ownerless waiters reserve one FIFO position. Wave 1 and exclusive waiters retain full drain demand. A full pool skips ranking after inspecting and reaping peers. Lock filenames, slot arbitration and displayed queue positions are unchanged.

Decision (4422) remains in force. The primary and extra gates recheck cooldown against all other held claims. Under (4403)=a / Office (4148)=a, the model checks safety for arbitrary delays. Weak-fair progress assumes an eventually stable suffix with available headroom in which tentative guards complete validation within their positive cooldown. Production enforces no gate deadline. The unrestricted control retains a 48-state retry cycle when successive claims repeatedly outlast cooldown.

**Review.** Lite `6c509e53` raised three Important findings. Decision 6 and the model comments resolve I-1. Legacy fixtures now publish via atomic rename from `.tmp` (I-2). Acquisition and supervisor readiness use unified waits, retiring four baseline rows and adding none (I-3). Performance `bb3b9c41` was clean apart from M-1, resolved by the full-pool check. Delta lite `2389d99d` verified all four fixes across `6f94e340b3..7cc0a71562` with zero remaining findings.

**Verification** (from `agents-plugin-tool/`, zero warnings from Go checks)

- `go test -race -count=1 ./internal/wslock/... ./internal/execjob/... ./internal/wslockremote/...` passed in 51.225s, 156.028s and 108.168s respectively. The first standalone wslock attempt stopped before payload output on Darwin process churn. The combined rerun passed.
- Six targeted `cmd/ws-mcp` tests passed without skips, covering elastic capacity, probe and hold flag rejection, fair CLI ordering, both remote worker modes and compatibility without Wave 2a features. Focused hosted argv and remote wire tests passed. The full `cmd/ws-mcp` and `internal/mcp` race jobs were cancelled during the owner-directed queue pause and excluded from the resumed verification scope.
- `go test -count=1 -v ./internal/wstestutil/...` passed, including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`. `GOOS=windows go vet ./...` passed at reviewed HEAD. Native `go vet ./...` passed before the review fixes.
- The model produced witnesses for overflow inversion, an idle slot under mixed FIFO ordering and disjoint admissions within one cooldown. After stabilization all 19,481 primary and 24,787 extra-gate states could reach completion, with zero fair bad SCCs. Each recurring-normal barrier check covered 74,611 states. Three additional polls with five unchanged named peers added zero opens and zero reads.
- Changed Go files passed `gofmt -l` and the diff passed `git diff --check`. Module-wide `gofmt -l .` exited 2. All 26 listed files and the deliberately invalid `internal/mcp/toolgen/testdata/return-shapes/internal/unreferenced/broken.go` fixture reproduced byte for byte on base `73779decba` and remain unchanged.

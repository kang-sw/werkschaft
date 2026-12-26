---
title: "Windows wslock의 Lock.peers가 캐시한 Job Object 핸들이 컨트롤러 종료 시 포함 도메인 종료를 막음"
related:
  261221-bug-cutover-remote-lock-409-rescue-and-ack-durability: discovered during its v0.56.0-canary.3 Windows 11 cutover 409 diagnosis; split out per (6406)=a
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 14aa651eac4742bf
sage-review-completeness-reviewed: 14aa651eac4742bf
promoted: 2026-12-26
completed: 2026-12-26
---

# Windows wslock peer Job Object handle cache defeats kill-on-close

## Background

This defect was found during the `261221-bug-cutover-remote-lock-409-rescue-and-ack-durability`
diagnosis on the `v0.56.0-canary.3` Windows 11 cutover path. It is a latent
Windows-local bug in `agents-plugin-tool/internal/wslock/`, independent of the
remote-lock 409 rescue mechanism.

Verified handle lifecycle (anchors refreshed 2026-12-26 at `f0e479765f`; the
Windows domain code moved from `domain_windows.go` to `domain_job_windows.go`
in the mechanical split `4444ad74c4`):

- `Lock.peers` is an unexported `map[string]*peer` on the long-lived `Lock`
  (`agents-plugin-tool/internal/wslock/lock.go:122`, struct at
  `lock.go:115-128`, `peersMu` at `lock.go:124`). `loadPeer`
  (`lock.go:372-425`) returns the cached peer unchanged while the generation
  matches (`lock.go:376-378`) and only opens a new OS domain on first sight of
  an identity (`lock.go:409-416`, `openDomain` at `lock.go:410`). The comment
  at `lock.go:405-407` records why handles stay put: reusing a domain UUID
  would invalidate handles held by concurrent `Snapshot`/`Fence` readers.
- On Windows, `openDomain` (`domain_job_windows.go:415-460`) opens the named
  `Global\wslock-<domain>` Job Object via `openNamedJob`
  (`domain_job_windows.go:108-129`; name built at
  `domain_job_windows.go:22-27`; access
  `jobObjectQuery | jobObjectTerminate | SYNCHRONIZE` at
  `domain_job_windows.go:117`) and stores it as `windowsDomain.job`
  (`domain_job_windows.go:425-433`; `ERROR_FILE_NOT_FOUND` sets `jobGone`,
  other errors set `jobErr`), alongside a `SYNCHRONIZE` process handle
  verified by exact FILETIME match (`domain_job_windows.go:435-457`, compare
  at `domain_job_windows.go:446`).
- The named Job is created with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`
  mandatory (`qos_windows.go:201` inside `applyJobLimitsWithBaseMask` at
  `qos_windows.go:191`, applied by `createNamedJobWithOptions` at
  `domain_job_windows.go:55`). Windows fires kill-on-close only when the
  **last** open handle to the Job Object closes, so any extra open handle held
  by another process pins the whole containment domain alive after the
  creating controller exits.
- The cached peer handle is released only when the lock record vanishes
  (`reconcilePeers`, `lock.go:437-460`; `discardPeer`, `lock.go:426-436`), on
  reap (`inspect` `discardPeer` at `lock.go:505`, `reap.go:11-43`), or when
  the owning `Lock` closes (`Lock.Close`, `lock.go:279`, peers closed from
  `lock.go:285`). While the record exists, a peer handle opened by a
  long-lived observer is retained indefinitely.
- The daemon's lock projector is exactly such a long-lived observer:
  `wslockview.Projector` holds one `wslock.Lock` per lane
  (`internal/wslockview/projector.go:475-481`) and its `refresh()`
  (`projector.go:453`) calls `Lock.Snapshot` (`projector.go:483`), which calls
  `loadPeer` + `Probe()` for every record (`internal/wslock/snapshot.go:57,77`).
  The projector runs no background snapshot loop (`projector.go:80-83`), but a
  single HUD refresh/`State`/`Wake` is enough to open and cache the peer Job
  handle for the life of the record. `Projector.Usage`
  (`internal/wslockview/usage.go:8-19`) then samples those cached peers via
  `wslock.ReadUsage` (`usage.go:39-79`), which reads `windowsDomain.job`
  under `d.mu` (`usage_windows.go:42-84`).
- Peer handles are also loaded by the `Acquire` loop (`lock.go:900`,
  `lock.go:1005`), the fence path (`lock.go:1215`), `ReapIfDead`
  (`reap.go:23`), and the elastic QoS rank scan (`elastic_monitor.go:35`, which
  only calls `Probe()` on peers; `applyElasticQoS` runs on the lease's own
  domain, `elastic_monitor.go:53,69,113`).
- The pinning semantics via an extra handle are demonstrated in-tree:
  `TestWindowsDomainPeerHandlePinsUntilExplicitFence`
  (`domain_windows_test.go:891-916`) holds a raw `openNamedJob` handle
  (`domain_windows_test.go:894`), closes the owner domain, then opens a peer
  and shows `Empty() == false` until an explicit `Fence`
  (`TerminateJobObject` on `d.job`, `domain_job_windows.go:555`) terminates
  the pinned domain.

Production domain shapes:

- The supervisor shape (`StartDomainWithOptions`, wrapper `domain.go:57`,
  Windows impl `domain_job_windows.go:300-411`) assigns the suspended
  supervisor only to the named Job (`domain_job_windows.go:388`). There is no
  fallback job, so a peer-cached named-Job handle directly defeats
  kill-on-close when the controller process dies or closes its domain.
  Production supervisor-shaped callers (`cmd/ws-mcp/lock_remote_probe_windows.go:19`,
  `internal/wslockremote/sync_external_windows.go:44`) do not publish lock
  records and never enter `Lock.peers`.
- The anchor shape used by production lock controllers (`StartAnchor`,
  `anchor.go:123`, called from `cmd/ws-mcp/lock.go:590` and then published via
  `AcquireWithOptions` at `cmd/ws-mcp/lock.go:688`; the second caller
  `cmd/ws-mcp/lock_remote_hold.go:198` is never published as a lock) creates a
  never-resumed suspended `cmd.exe` (`anchor_windows.go:144-145`) inside the
  per-job named Job (`anchor.go:42-49`). The anchor process is assigned to the
  named Job first and then to an unnamed kill-on-close sub-job held only by
  the caller (`anchor_windows.go:180,183`; sub-job created by
  `createUnnamedAnchorSubJob` at `anchor_windows.go:220-241`,
  `KILL_ON_JOB_CLOSE` at `anchor_windows.go:225`; payload assigned at
  `anchor_windows.go:386`). `TestWindowsAnchorCallerDeathKillsDomain`
  (`anchor_windows_test.go:749-819`, peer `OpenDomain` at
  `anchor_windows_test.go:795`) holds a peer handle while killing the caller
  and observes anchor and payload death via the sub-job.

Pre-fix characterization (native Windows 11 10.0.26300, go1.26.2
windows/amd64, verified OID `de671c3eef`, 2026-12-26):

- Baselines pass: `TestWindowsDomainPeerHandlePinsUntilExplicitFence`
  (0.07s), `TestWindowsAnchorCallerDeathKillsDomain` (0.28s).
- Pin matrix with an observer `Lock.Snapshot` caching the peer via
  `loadPeer`:
  - Anchor + unnamed sub-job (`StartAnchor`): NOT pinned on controller kill,
    `Close()`, or `Release()`+`Close` (the sub-job kills anchor + payload in
    under 3s; cached `Probe` = `Dead`, `Empty` = true).
  - Named-Job-only supervisor (`StartDomainWithOptions`): PINNED on
    controller kill, `Close()`, and `Release()`+`Close` until
    `observer.Close()` (then dies in under 3s). Same-process ordering matters:
    it pins only if the observer cached the peer BEFORE the owner `Close`.
  - Access-mask narrowing is not a fix: any open Windows Job handle pins
    kill-on-close.
  - A fresh `OpenDomain` returns a nil error even after job death
    (job-absent is tolerated as `jobGone`), so open failure is not a death
    signal.
- Measured Windows costs (5000 iterations): `OpenJobObject`+`CloseHandle`
  2.87us; `OpenProcess`+`Close` 1.88us; cached `Probe` 0.42us; cached `Empty`
  1.66us; uncached `OpenDomain`+`Probe`+`Close` 4.93us; uncached
  `OpenDomain`+`Empty`+`Close` 6.33us; warm `Snapshot` (1 peer) 51.6us. At the
  50 ms poll loop a transient Job handle costs about 0.01%.

Why this deadlocks: cleanup and cutover paths gate progress on the identity
dying naturally. `inspect` only fences/cleans up after `Probe() == Dead`
(`lock.go:484-507`, `Dead` case at `lock.go:493`), and `ReapIfDead` likewise
requires `Probe() == Dead` before cleanup (`reap.go:33`). For a pinned
named-Job-only domain, the identity process stays `Alive` and the Job stays
non-empty after the controller is gone, so those paths never advance.
Recovery requires closing the observer's cached handle (daemon/projector exit)
or rebooting. This ticket is Windows-local only; POSIX domains have no named
Job Object and are out of scope.

## Prior Decisions

- 261209-feat-exec-lock-resource-telemetry-backend (2026-12-09, commit e96e827f6a): "Windows holds windowsDomain.mu throughout every job query, process-list query and working-set read, honoring borrow-before-Close: Close cannot zero or recycle the job handle during accounting." — bearing: constrains
- 770fe39333 (2026-12-08, commit): "Owner-approved (2955)=a: holder termination alone can kill the lock controller before its drain while peer handles pin the inner Windows job. Explicit stop now independently fences the targeted domain" — bearing: supports
- 261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat (2026-12-08, commit fc8b2c8245): "Preserve version-1 filenames and lenient records for T0 coexistence; unchanged generations retain peer handles and perform zero record opens." — bearing: constrains
- 0f02c7b939 (2026-12-04, commit): "The containment case now closes the last owning Job handle without TerminateJobObject, proving KILL_ON_JOB_CLOSE is the mechanism that terminates the root and normal grandchild." — bearing: supports
- 9958e1a298 (2026-12-21, commit): "fix(locks): gate remote fence proof on the positive absent marker and durable commit" — bearing: constrains
- d7f503b66a (2026-12-17, commit): "Validate the generation and phase under the metadata lock to prevent stale cache authorization without discarding handles or suspicion." — bearing: constrains
- 261224-refactor-split-werk-remote-lock-proctree-holderhub-wave2 (2026-12-24, commit 4444ad74c4): "Pure mechanical T0-transparent same-package declaration relocation along the exact seams" — bearing: supports

## Decisions

- **(6406)=a — scope split.** Owner confirmed the Windows local
  `Lock.peers` handle-cache Catch-22 is split out of `v0.56.0-canary.4` into
  this separate follow-up ticket, rather than blocking the canary. It was
  discovered during the diagnosis of
  `261221-bug-cutover-remote-lock-409-rescue-and-ack-durability`, which keeps
  the remote-lock 409 rescue/ack scope.
- **(7699)=a — fix mechanism (Owner, 2026-12-26): Mechanism 1, transient
  peer Job handle.** A peer `windowsDomain` produced by `openDomain` no longer
  holds the named Job handle between calls. `Empty` and `Fence` open the
  named Job transiently inside the call and close it before returning; only
  the `SYNCHRONIZE` process handle (FILETIME-verified) stays cached on the
  `Lock.peers` entry. This narrows the retained-handle rule of `fc8b2c8245`
  to the process handle (unchanged generations still perform zero record
  opens). Rejected: access-mask narrowing (empirically any open Job handle
  pins kill-on-close).
- **(8900) [technical, auto-confirmed] Peer usage telemetry follows the
  same transient rule.** `windowsDomain.readUsage`
  (`usage_windows.go:42-84`, reached from `wslock.ReadUsage` via
  `Projector.Usage`) and `JobProcessIDs` (`usage_windows.go:136-151`) on a
  peer domain open the named Job transiently under `d.mu` and close it before
  returning, over reporting peers as `UsageNoHandle` - keeps the
  `261209-feat-exec-lock-resource-telemetry-backend` peer telemetry contract
  at about 2.87us per peer per sample, and no cached peer Job handle remains
  anywhere. A job open that fails with `ERROR_FILE_NOT_FOUND` reports the
  existing job-gone reason; any other open error is mapped through
  `jobUsageReason` on every read (never a silent `UsageNoHandle`).
- **(8901) [announced, auto-confirmed] Owner-created domains are unchanged.**
  Domains created by `startDomainWithOptions`
  (`domain_job_windows.go:300-411`) and `StartAnchor` (`anchor.go:123`) keep
  their owned Job handle: it is the handle whose close fires
  `KILL_ON_JOB_CLOSE` (`qos_windows.go:201`), and it backs `applyElasticQoS`
  (`qos_windows.go:443-462`), `JobObjectHandle`
  (`domain_accounting_windows.go:7-13`, sole caller
  `cmd/ws-mcp/lock_remote_probe_windows.go:26,32`) and `JobProcessIDs` via
  `cmd/ws-mcp/lock_remote_guard.go:31-32`. Citation: (7699) scopes the fix to
  peer handles cached on `Lock.peers`.
- **(8902) [announced, auto-confirmed] Job-missing semantics stay
  fail-closed.** A transient open returning `ERROR_FILE_NOT_FOUND` counts as
  empty only when the cached process handle proves `Probe() == Dead`, exactly
  as today's `jobGone` paths (`domain_job_windows.go:513-516` in `Empty`,
  `domain_job_windows.go:536-553` in `fence`); any other open error is
  returned from `Empty`/`Fence` on every call, since `openDomain` no longer
  records `jobErr` at attach time (access-denied still classified by
  `classifyAccessDenied`, `domain_job_windows.go:527`), and `emptyProven`
  latching is unchanged. Citation: Constraints (fail-closed) and the
  characterization finding that open failure is not a death signal.
- **(8903) [technical, auto-confirmed] Regression shape.** The new
  fail-before/pass-after native-Windows test uses the supervisor shape (the
  only shape that pinned): an observer `Lock` caches the peer through
  `Lock.Snapshot`/`loadPeer` BEFORE the owner closes, covering both the
  in-process owner-`Close` ordering and a controller process-kill variant
  (helper pattern of `TestWindowsAnchorCallerDeathKillsDomain`), over an
  anchor-shape-only test - the anchor shape is already unpinned pre-fix and
  could not fail before the fix.
  `TestWindowsDomainPeerHandlePinsUntilExplicitFence` stays as is: its pin is
  an explicit raw `openNamedJob` handle (`domain_windows_test.go:894`), not a
  cached peer domain, and it still validates `Fence` on an externally pinned
  domain under the transient mechanism.
- **(8904) [technical, auto-confirmed] `Fence` holds one transient handle
  for its whole call, and post-terminate job-gone is pending.** A peer
  `Fence` opens the named Job once at entry and uses that same handle for
  `TerminateJobObject` and for the emptiness polling of the loop at
  `domain_job_windows.go:567-611`, closing it before return, over reopening
  per poll tick - when the owner is already gone the transient handle is the
  last one, so a per-tick reopen could see the Job destroyed between ticks.
  Wherever a transient open still returns `ERROR_FILE_NOT_FOUND` after a
  terminate was attempted (including the `termErr != nil` fallback at
  `domain_job_windows.go:558-562` and external `Empty` callers), the result
  is pending rather than an error: keep polling until the cached process
  handle proves `Probe() == Dead` (then latch `emptyProven` per (8902)) or
  `ctx` expires, honouring the either-order settle comment at
  `domain_job_windows.go:565-566`. If the peer process state is unprovable
  (`procUnknown` or no process handle, so `Probe()` stays `Unknown`), the
  fence stays fail-closed until `ctx` expires and the returned error names
  the job-gone-but-process-unproven state rather than a bare context error.
- **(8905) [technical, auto-confirmed] Explicit peer discriminator.**
  `openDomain` marks the `windowsDomain` as a peer (for example a
  `peer bool` field), and the transient-open paths of `Empty`, `fence`,
  `readUsage`, and `JobProcessIDs` branch on that marker, over inferring
  peer-ness from `d.job == 0` - that value already means closed, job-gone,
  or job-error on owner domains, whose behaviour in all four methods stays
  unchanged.
- **Compatibility Tier T0 (transparent), conditional on staying internal.**
  Source-backed assessment: `Lock.peers` and `windowsDomain.job` are
  unexported (`lock.go:115-128`, `domain_job_windows.go:213-232`), and
  `openDomain` is unexported (`domain_job_windows.go:415`; the exported
  `OpenDomain` wrapper is at `domain.go:69`). The on-disk v1 record
  (`lock.go:167`), MCP/exec surfaces, and tracker shapes are untouched if
  the fix changes only when peer Job handles are opened/held/closed. An old
  binary therefore never observes a wire/store difference, and a new binary
  reads old records unchanged — T0 per
  `ai-docs/manuals/release-compatibility.md`. If implementation drifts into
  record, identity, or notice-shape changes, re-grade before landing.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/) — notices/error strings from `wslock` ship to agents and the dashboard.
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/) — T0 assessment above.
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/) — hot-path file/syscall discipline.
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/) — unified wait criteria.
- Corporate AV syscall discipline on hot paths. Verified call frequency:
  controllers poll peers in the `Acquire` loop (`lock.go:875` `inspect`,
  `lock.go:900` `loadPeer`; default `Poll` 50 ms at `lock.go:233-234`,
  `Lease.pause` at `lock.go:657-666`), and `Snapshot` probes every record on
  every refresh (`snapshot.go:77`). `Probe()` stays a
  `WaitForSingleObject` on the cached process handle
  (`domain_job_windows.go:466-492`); under (7699) only `Empty`/`Fence`/peer
  usage reads add one `OpenJobObject`+`CloseHandle` pair, and `inspect` calls
  `Fence`/`Empty` only after `Probe() == Dead` (`lock.go:492-505`). No fix may
  add `OpenProcess`/`OpenJobObject` churn to `Probe` or to the steady-state
  poll path; account for the existing `FileIO` counters (`lock.go:107`) when
  measuring.
- Concurrent-reader safety: cached peer handles are shared by concurrent
  `Snapshot`/`Fence`/`ReadUsage` readers (`lock.go:405-407`,
  `usage.go:69-70`). Transient Job handles must be opened and closed under
  the per-domain `mu` discipline (`domain_job_windows.go:220`; lock sites
  `domain_job_windows.go:467,495,531,577,615`, `usage_windows.go:43`) and
  never escape the call; handle reuse after close is a real hazard
  (`JobObjectHandle` borrowing rules, `domain_accounting_windows.go:7-13`).
- Fail-closed semantics must be preserved: PID-reuse FILETIME verification
  (`domain_job_windows.go:446`), `Empty`/`Fence` proofs before record
  cleanup (`lock.go:495-505`), the remote fence-proof gating of `9958e1a298`,
  and access-denied classification.
- Tests: unified Go wait criteria only (`wstestutil.Wait`/`WaitSignal`/
  `WaitContext`/`WaitDeadline`; no new `time.Sleep`/`time.After`/raw timers
  or positive-budget `WaitFor`/`Deadline`); new sites must pass
  `TestTestwaitRatchet` (`internal/wstestutil/testwait_guard_test.go:98-123`)
  and `TestWindowsTestStaticGuards`
  (`internal/wstestutil/wstestutil_test.go:206-217`) unbaselined, and every
  new/edited test must run in isolation on native Windows. Never hardcode
  machine-local SSH profile names, hostnames, addresses, or user names in
  code, tests, or docs.
- Verification policy (7569)=a: targeted `go test -race -run '^(<touched-tests>)$'`
  only for touched concurrent/lock code; never unfiltered mega-package
  `-race`. Real Windows verification runs on the native Windows verification
  host from the exact commit (git bundle/archive transfer, commit OID
  verified there; no origin push from the worker); host access details live
  only in the untracked machine-local context manual
  (`local-machine-context.local.md`) and the machine worker notes, never in
  this ticket. Local macOS runs only the
  Darwin/non-Windows `wslock` guards plus `GOOS=windows` cross-compile and
  `go vet`.
- Non-Windows `wslock` tests seed `l.peers` with `fakeDomain`s
  (`lock_test.go`, `snapshot_test.go`, `reap_test.go`, `usage_test.go`,
  `slots_test.go`, and others); (7699) changes only `windowsDomain`
  internals, so `Lock.peers` cache semantics and those tests stay unchanged.
- Scope boundary: Windows-local `wslock` handle lifecycle only. The
  cutover 409 rescue/ack durability work stays in the related ticket; POSIX
  domain implementations and remote-profile lock paths are unchanged.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslock/domain_job_windows.go openDomain/Empty/fence/Close; usage_windows.go readUsage/JobProcessIDs; domain_windows_test.go regression test |
| scope.surface | internal | windowsDomain and openDomain unexported (domain_job_windows.go:213-232,415); exported OpenDomain signature unchanged (domain.go:69) |
| scope.new_public_symbol | no | none; change is confined to unexported windowsDomain handle lifecycle |
| scope.new_type_contract | no | none; on-disk v1 record lock.go:167 and Liveness/Domain interfaces unchanged |
| scope.test_surface | existing | new regression test in existing domain_windows_test.go; TestWindowsDomainPeerHandlePinsUntilExplicitFence 891-916 and TestWindowsAnchorCallerDeathKillsDomain anchor_windows_test.go:749-819 keep passing |
| complexity.reuse_points | confirmed | openNamedJob domain_job_windows.go:108-129; jobActiveProcesses domain_job_windows.go:139; existing jobGone/jobErr classification domain_job_windows.go:425-433,513-516,536-553; startSupervisor and caller-kill helper patterns in domain_windows_test.go and anchor_windows_test.go:749-819 |
| complexity.side_effect_risk | moderate | Empty/Fence/readUsage on peer domains feed inspect cleanup lock.go:484-507, fence path lock.go:1215-1230, ReapIfDead reap.go:33, wslockview fence and Projector.Usage |
| risk.correctness | moderate | job-missing versus empty classification and transient handle lifetime under d.mu must stay fail-closed per (8902) and e96e827f6a |
| risk.fit | low | mechanism fixed by Owner (7699)=a and reuses the existing jobGone path |
| risk.test | moderate | behaviour observable only on native Windows; macOS can only cross-compile and vet the Windows files |
| risk.security_or_contract | low | T0 internal-only change; no record, wire, MCP, or notice-shape change per Decisions |

## Phases

### Phase 1: Observer pin must not defeat controller kill-on-close

Observable invariant: closing or crashing the lock controller must allow
`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` to terminate the contained identity
process (the suspended `cmd.exe` anchor, or the supervisor in the
supervisor shape) even after a long-lived daemon/projector `Lock` has
probed the domain and cached a peer entry — without requiring the observer
to close its `Lock`/peer first, and without weakening the
`Probe`/`Empty`/`Fence` proofs above.

Required work and verification:

1. Reproduction is characterized pre-fix (Background, "Pre-fix
   characterization"): only the named-Job-only supervisor shape pins, on
   controller kill, owner `Close()`, and `Release()`+`Close`, when the
   observer cached the peer first. Cite that characterization and the
   pre-fix failure of the new regression test in the phase Result.
2. Implement (7699) with (8900)-(8905): peer `windowsDomain` instances
   (explicitly marked by `openDomain`) keep no Job handle between calls;
   `Empty`, `Fence`, `readUsage`, and `JobProcessIDs` open the named Job
   transiently under `d.mu` and close it before returning, with `Fence`
   holding one handle across terminate and its polling loop;
   owner-created domains are untouched; job-missing stays fail-closed and is
   pending after a terminate. Respect the Constraints (no churn on `Probe`/poll path,
   concurrent-reader safety, fail-closed proofs).
3. Regression coverage per (8903): a native-Windows supervisor-shape test
   where an observer `Lock` caches the peer before the owner closes or the
   controller process is killed must fail before the fix and pass after,
   asserting identity death and `Empty() == true` through the observer's own
   still-cached peer (via `wstestutil` waits). Cover the (8904) window too:
   an observer peer `Fence` after the owner already closed (transient handle
   is the last one) must return nil and leave `Empty() == true`. Add a peer usage read
   assertion that `readUsage` on a live peer still returns accounting and
   that no Job handle is retained afterwards (observable as the domain dying
   on owner close). `TestWindowsDomainPeerHandlePinsUntilExplicitFence`
   (`domain_windows_test.go:891-916`) and
   `TestWindowsAnchorCallerDeathKillsDomain`
   (`anchor_windows_test.go:749-819`) must keep passing. Run the focused
   `wslock` Windows tests covering the changed paths in isolation on native
   Windows, plus `TestTestwaitRatchet`/`TestWindowsTestStaticGuards`, and
   locally `GOOS=windows go vet ./internal/wslock/...` and the non-Windows
   `wslock` package tests; deferred broader suites belong to integration/CI.

Done when: the supervisor-shape regression test fails on the pre-fix
commit and passes after; the fence-after-owner-close case passes;
`TestWindowsDomainPeerHandlePinsUntilExplicitFence` and
`TestWindowsAnchorCallerDeathKillsDomain` stay green in isolation on native
Windows; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass
unbaselined; and locally `GOOS=windows go vet ./internal/wslock/...` and the
non-Windows `wslock` package tests pass.

Deferred: the `v0.56.0-canary.4` cutover changes themselves (related
ticket), and any POSIX or remote-profile handle lifecycle changes (none
expected).

### Result (3480c78a2f) - 2026-12-26

Landed Mechanism 1 ((7699)=a with (8900)-(8905)) in
`agents-plugin-tool/internal/wslock/`:

- `openDomain` sets an immutable `windowsDomain.peer` marker and no longer
  opens the named Job at attach time. The `jobGone`/`jobErr` fields are
  removed. Peer `Empty`, `fence`, `readUsage` and `JobProcessIDs` open the
  Job per call through `openPeerJobLocked` under `d.mu` and close it before
  they return. Only the FILETIME-verified `SYNCHRONIZE` process handle stays
  cached on `Lock.peers`.
- A peer `fence` opens one transient handle at entry. It uses that handle for
  `TerminateJobObject` and the whole drain loop (`peerFenceEmpty`), and
  closes it under `d.mu` on return.
- Job-gone fails closed. `Empty` returns `ErrDomainNotEmpty` unless
  `Probe() == Dead`, which also latches `emptyProven`. `fence` stays pending
  until `Probe() == Dead`. When `ctx` expires, its error wraps
  `ErrDomainNotEmpty` joined with `ctx.Err()` and names the job-gone,
  exit-unproven state. Any other open error is returned on every call.
- Owner domains and the `Probe`/poll path are unchanged. `windowsDomain.openJob`
  is a test-only opener seam.

Verification:

- Pre-fix, on native Windows 11 (ThinkPad, go1.26.2): the characterization
  in Background shows that only the named-Job-only supervisor shape pins.
  Both new supervisor-shape regression tests were run on `d153acbafc`
  (copied without the post-fix `d.peer` assertion; OID verified from the
  git-archive header). `TestWindowsObserverPeerDoesNotPinSupervisorOnOwnerClose`
  and `TestWindowsObserverPeerDoesNotPinSupervisorOnControllerKill` both
  FAILED: `Probe` stayed `Alive` for the full 60s `wstestutil` budget.
- Post-fix, on native Windows at `3480c78a2f` (OID verified): 20 targeted
  tests PASS. These are the new tests plus the existing Fence, peer, usage
  and anchor tests on the changed paths, including
  `TestWindowsDomainPeerHandlePinsUntilExplicitFence` and
  `TestWindowsAnchorCallerDeathKillsDomain`. The nine new or edited tests
  each PASS in isolation. The full `internal/wslock` package PASSES
  (non-race). Targeted `go test -race` over the 20 tests PASSES with no
  DATA RACE.
- Locally: `GOOS=windows go vet ./internal/wslock/...`,
  `GOOS=windows go test -c` and `GOOS=windows go build ./...` all OK.
  `gofmt` is clean. On Darwin, `go test ./internal/wslock` PASSES, and
  `TestTestwaitRatchet` plus `TestWindowsTestStaticGuards` PASS unbaselined.
- Review: full, four lenses at large tier over `d153acbafc..3480c78a2f`.
  All returned clean with Minors only.

Decisions and notes:

- On a peer whose Job is gone, external `Empty` keeps today's
  `ErrDomainNotEmpty` "not proven empty" result ((8902)). The "pending"
  rule in (8904) applies inside `fence`'s drain loop.
- Known fail-closed edge (correctness review, Minor; reachability is narrow):
  take a peer whose process state is unprovable (`procUnknown`) while its
  Job still exists. `Fence` can return nil without latching `emptyProven`,
  because the existing `proc == 0 ⇒ exited` default is unchanged. Closing
  its transient handle then destroys the Job, so the next `Empty` returns
  `ErrDomainNotEmpty`. Before the fix it returned true through the cached
  handle. Explicit stop of such a record now fails closed, and no automatic
  reap applies to `Unknown` peers.


## Resolution (2026-12-26)

Mechanism 1 transient peer Job handle landed in 3480c78a2f; native Windows fail-before/pass-after verified; full review clean.

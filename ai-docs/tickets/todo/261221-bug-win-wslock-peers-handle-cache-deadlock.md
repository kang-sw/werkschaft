---
title: "Windows wslock의 Lock.peers가 캐시한 Job Object 핸들이 컨트롤러 종료 시 포함 도메인 종료를 막음"
related:
  261221-bug-cutover-remote-lock-409-rescue-and-ack-durability: discovered during its v0.56.0-canary.3 Windows 11 cutover 409 diagnosis; split out per (6406)=a
---

# Windows wslock peer Job Object handle cache defeats kill-on-close

## Background

This defect was found during the `261221-bug-cutover-remote-lock-409-rescue-and-ack-durability`
diagnosis on the `v0.56.0-canary.3` Windows 11 cutover path. It is a latent
Windows-local bug in `agents-plugin-tool/internal/wslock/`, independent of the
remote-lock 409 rescue mechanism.

Verified handle lifecycle (line numbers at drafting time):

- `Lock.peers` is an unexported `map[string]*peer` on the long-lived `Lock`
  (`agents-plugin-tool/internal/wslock/lock.go:105`, struct at `lock.go:98-111`).
  `loadPeer` (`lock.go:355-408`) returns the cached peer unchanged while the
  generation matches (`lock.go:359-361`) and only opens a new OS domain on
  first sight of an identity (`lock.go:392-398`). The comment at
  `lock.go:388-390` records why handles stay put: reusing a domain UUID would
  invalidate handles held by concurrent `Snapshot`/`Fence` readers.
- On Windows, `openDomain` (`domain_windows.go:1100-1145`) opens the named
  `Global\wslock-<domain>` Job Object via `openNamedJob`
  (`domain_windows.go:793-814`; name built at `domain_windows.go:707-712`;
  access `JOB_OBJECT_QUERY | JOB_OBJECT_TERMINATE | SYNCHRONIZE` at
  `domain_windows.go:802`) and stores it as `windowsDomain.job`
  (`domain_windows.go:1110-1113`), alongside a `SYNCHRONIZE` process handle
  verified by exact FILETIME match (`domain_windows.go:1120-1142`).
- The named Job is created with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`
  mandatory (`qos_windows.go:201` inside `applyJobLimits`, applied by
  `createNamedJobWithOptions`, `domain_windows.go:740-791`). Windows fires
  kill-on-close only when the **last** open handle to the Job Object closes,
  so any extra open handle held by another process pins the whole containment
  domain alive after the creating controller exits.
- The cached peer handle is released only when the lock record vanishes
  (`reconcilePeers`, `lock.go:420-443`; `discardPeer`, `lock.go:409-419`), on
  reap (`lock.go:488`, `reap.go:25-43`), or when the owning `Lock` closes
  (`Lock.Close`, `lock.go:262-282`). While the record exists, a peer handle
  opened by a long-lived observer is retained indefinitely.
- The daemon's lock projector is exactly such a long-lived observer:
  `wslockview.Projector` holds one `wslock.Lock` per lane
  (`internal/wslockview/projector.go:475-482`) and its `refresh()`
  (`projector.go:453-503`) calls `Lock.Snapshot`, which calls `loadPeer` +
  `Probe()` for every record (`internal/wslock/snapshot.go:57,77`). The
  projector runs no background snapshot loop (`projector.go:80-83`), but a
  single HUD refresh/`State`/`Wake` is enough to open and cache the peer
  Job handle for the life of the record. `Lock.Close`/projector shutdown is
  then the only release short of record removal.
- The pinning semantics are already demonstrated in-tree:
  `TestWindowsDomainPeerHandlePinsUntilExplicitFence`
  (`domain_windows_test.go:891-916`) shows that after the owner's
  `domain.Close()`, a peer holding an opened named-Job handle still observes
  `Empty() == false`; only an explicit `Fence` (`TerminateJobObject`,
  `domain_windows.go:1205-1296`) terminates the pinned domain.

Two production domain shapes use the named Job differently, and the
implementation phase must characterize both before fixing:

- The supervisor shape (`StartDomainWithOptions`,
  `domain_windows.go:996-1095`) assigns the suspended supervisor only to the
  named Job (`domain_windows.go:1073-1075`). There is no fallback job, so a
  peer-cached named-Job handle directly defeats kill-on-close when the
  controller process dies or closes its domain.
- The anchor shape used by production controllers (`StartAnchor`, called from
  `cmd/ws-mcp/lock.go:529`) creates a never-resumed suspended `cmd.exe`
  (`anchor_windows.go:123,144`) inside the per-job named Job
  (`anchor.go:42-49`). The anchor process is assigned to the named Job first
  and then to an unnamed kill-on-close sub-job held only by the caller
  (`anchor_windows.go:179-185`; sub-job created at
  `anchor_windows.go:220-241`). The existing
  `TestWindowsAnchorCallerDeathKillsDomain`
  (`anchor_windows_test.go:749-819`) already holds a peer `OpenDomain` handle
  while killing the caller process and observes anchor and payload death via
  the sub-job. Whether the cutover deadlock shape went through the anchor
  sub-job path, the supervisor path, or a same-process close ordering must be
  reproduced from the cutover scenario before the fix is shaped; the
  invariant in Phase 1 applies regardless of shape.

Why this deadlocks: cleanup and cutover paths gate progress on the identity
dying naturally. `inspect` only fences/cleans up after `Probe() == Dead`
(`lock.go:475-490`), and `ReapIfDead` likewise requires `Probe() == Dead`
before cleanup (`reap.go:33-41`). For a pinned named-Job-only domain, the
identity process stays `Alive` and the Job stays non-empty after the
controller is gone, so those paths never advance. Recovery requires closing
the observer's cached handle (daemon/projector exit) or rebooting — the
Catch-22 seen during cutover/fence. This ticket is Windows-local only; POSIX
domains have no named Job Object and are out of scope.

## Decisions

- **(6406)=a — scope split.** Owner confirmed the Windows local
  `Lock.peers` handle-cache Catch-22 is split out of `v0.56.0-canary.4` into
  this separate follow-up `todo/` ticket, rather than blocking the canary.
  It was discovered during the diagnosis of
  `261221-bug-cutover-remote-lock-409-rescue-and-ack-durability`, which keeps
  the remote-lock 409 rescue/ack scope.
- **Compatibility Tier T0 (transparent), conditional on staying internal.**
  Source-backed assessment: `Lock.peers` and `windowsDomain.job` are
  unexported (`lock.go:98-111`, `domain_windows.go:898-917`), and
  `openDomain` is unexported (`domain_windows.go:1100`; the exported
  `OpenDomain` wrapper is at `domain.go:69-72`). The on-disk v1 record
  (`lock.go:150-167`), MCP/exec surfaces, and tracker shapes are untouched if
  the fix changes only when peer Job handles are opened/held/closed. An old
  binary therefore never observes a wire/store difference, and a new binary
  reads old records unchanged — T0 per
  `ai-docs/manuals/release-compatibility.md`. If implementation drifts into
  record, identity, or notice-shape changes, re-grade before landing.

No fix mechanism is decided here. Handle-lifecycle options (for example,
which operations genuinely need the Job handle versus only the process
handle) are implementation-phase trade-offs to weigh against the Constraints
below; they are deliberately not recorded as decisions.

## Constraints

- Applicable manuals (their `paths` cover the target files):
  `ai-docs/manuals/shipped-surface-boundary.md` (notices/error strings from
  `wslock` ship to agents and the dashboard),
  `ai-docs/manuals/release-compatibility.md` (T0 assessment above),
  `ai-docs/manuals/performance.md` (hot-path file/syscall discipline), and
  `ai-docs/manuals/testing.md` (unified wait criteria).
- Corporate AV syscall discipline on hot paths. Verified call frequency:
  controllers poll peers in the `Acquire` loop (`lock.go:858` `inspect`,
  `lock.go:883` `loadPeer`; default `Poll` 50 ms at `lock.go:216-218`,
  `Lease.pause` at `lock.go:640-649`), and `Snapshot` probes every record on
  every refresh (`snapshot.go:77`). Today these stay cheap because handles
  are cached: `Probe()` is `WaitForSingleObject` on the cached process
  handle (`domain_windows.go:1151-1177`) and `Empty()` is
  `QueryInformationJobObject` on the cached Job handle
  (`domain_windows.go:1188-1193`); `openNamedJob`/`OpenProcess` run once per
  identity at `loadPeer`. Any fix must not turn each poll/probe into fresh
  `OpenJobObject`/`OpenProcess`/`CloseHandle` churn, and must account for
  the existing `FileIO` counters (`lock.go:90-96`) when measuring.
- Concurrent-reader safety: cached peer handles are shared by concurrent
  `Snapshot`/`Fence` readers (`lock.go:388-390`). Evicting or closing a peer
  Job handle must remain safe against in-flight `Probe`/`Empty`/`Fence` on
  the same `windowsDomain` (per-domain `mu` at `domain_windows.go:905`,
  `1152`, `1180`, `1216`, `1300`); handle reuse after close is a real hazard
  (`JobObjectHandle` borrowing rules, `domain_accounting_windows.go:7-13`).
- Fail-closed semantics must be preserved: PID-reuse FILETIME verification
  (`domain_windows.go:1131-1136`), `Empty`/`Fence` proofs before record
  cleanup (`lock.go:481-488`), and access-denied classification.
- Tests: unified Go wait criteria only (`wstestutil.Wait`/`WaitSignal`/
  `WaitContext`/`WaitDeadline`; no new `time.Sleep`/`time.After`/raw timers
  or positive-budget `WaitFor`/`Deadline`); new sites must pass
  `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` unbaselined, and
  every new/edited test must run in isolation on native Windows. Never
  hardcode machine-local SSH profile names in code, tests, or docs.
- Scope boundary: Windows-local `wslock` handle lifecycle only. The
  cutover 409 rescue/ack durability work stays in the related ticket; POSIX
  domain implementations and remote-profile lock paths are unchanged.

## Phases

### Phase 1: Observer pin must not defeat controller kill-on-close

Observable invariant: closing or crashing the lock controller must allow
`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` to terminate the contained identity
process (the suspended `cmd.exe` anchor, or the supervisor in the
supervisor shape) even after a long-lived daemon/projector `Lock` has
probed the domain and cached a peer handle — without requiring the observer
to close its `Lock`/peer first, and without weakening the
`Probe`/`Empty`/`Fence` proofs above.

Required work and verification:

1. Reproduce first on native Windows: a long-lived observer `Lock` (or
   projector) snapshots/probes a live domain, the controller process then
   dies (process-kill helper, mirroring
   `TestWindowsAnchorCallerDeathKillsDomain`) and additionally the
   controller-closes-domain ordering is exercised. Characterize which
   production shapes pin (anchor sub-job vs named-Job-only supervisor vs
   same-process close) and record the reproduction in the phase Result.
2. Fix the peer handle lifecycle so the invariant holds for every shape
   that reproduces, within the Constraints (syscall discipline on the
   50 ms poll path, concurrent-reader safety, fail-closed proofs). The
   mechanism is chosen during implementation; this ticket prescribes only
   the invariant and the boundaries.
3. Regression coverage: a native-Windows test reproducing the long-lived
   observer + controller-death Catch-22 must fail before the fix and pass
   after, asserting identity death and `Empty()` through the observer's
   own still-open handles. Existing pinning-behavior coverage
   (`TestWindowsDomainPeerHandlePinsUntilExplicitFence`,
   `domain_windows_test.go:891-916`) encodes the buggy semantics and must
   be updated to the new invariant rather than preserved verbatim;
   anchor caller-death coverage (`anchor_windows_test.go:749-819`) must
   keep passing. Run the focused `wslock` Windows tests covering the
   changed paths plus `TestTestwaitRatchet`/`TestWindowsTestStaticGuards`;
   deferred broader suites belong to integration/CI.

Deferred: the `v0.56.0-canary.4` cutover changes themselves (related
ticket), and any POSIX or remote-profile handle lifecycle changes (none
expected).

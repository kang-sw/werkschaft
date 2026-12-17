---
title: "ws/exec.locked 사전 승인 타임아웃 누락·블로킹 Admit·탄성 슬롯 누수 수정"
related:
  261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui: defines the payload-only timeout and fetch contract (2827)
  261215-feat-exec-locked-durable-payload-pid-and-output-split: defines successful admission and payload PID publication
  261216-feat-exec-locked-exclusive-yield-and-wait-nudge: shares the queue-wait exemption, independent scheduling work
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 40f986c8fcb0f07a
sage-review-completeness-reviewed: 40f986c8fcb0f07a
completed: 2026-12-17
---

# Bound ws/exec.locked admission and reclaim stalled elastic slots

## Background

`ws/exec.locked` (and remote lock workers) intentionally exclude queue wait from
`timeout_sec`: the lock controller arms its timer only after admission
(`agents-plugin-tool/cmd/ws-mcp/lock.go#L663-L687`). Separately, an unlocked
local launch measures its deadline from process start and refuses a local
timeout combined with a lock or probe
(`agents-plugin-tool/internal/execjob/hosted.go#L1487-L1493`,
`agents-plugin-tool/internal/execjob/hosted_launch.go#L50-L52`). Queue wait is
governed by caller cancellation and the queued-cancel gate instead
(`agents-plugin-tool/internal/wslock/queued_cancel.go:97-124`).

Once a slot is acquired, however, the current implementation has three coupled
defects that let a stalled pre-admission or admission phase hold a lease (and
an elastic slot) indefinitely:

1. **Held work has no independent admission deadline.**
   `AcquireWithOptions` stamps `AcquiredAt` and publishes `held` before
   gate verification and `claimQueueGate`
   (`agents-plugin-tool/internal/wslock/lock.go:900-977`). The projector
   reports holders as running (`internal/wslockview/projector.go:380-387`).
   The controller calls `BeforeRun` and `d.Admit` before starting the payload
   timer (`agents-plugin-tool/cmd/ws-mcp/lock.go:655-687`). A stalled gate,
   hook or anchor can hold a slot indefinitely even with a payload timeout.

2. **`Anchor.Admit` is context-free and can block forever.**
   The internal `Anchor.Admit` interface takes no context
   (`agents-plugin-tool/internal/wslock/anchor.go:51-58`). On Unix,
   `unixAnchor.Admit` holds `a.mu` for the entire call
   (`agents-plugin-tool/internal/wslock/anchor_unix.go:114-116`) and performs a
   blocking `a.pipe.WriteString(message.String())` under that lock
   (`agents-plugin-tool/internal/wslock/anchor_unix.go:193-195`) with no write
   deadline. `Abort` needs the same `a.mu`
   (`agents-plugin-tool/internal/wslock/anchor_unix.go:217-226`), so it cannot
   close the pipe to unblock the writer and deadlocks behind `Admit`; `Close`
   calls `Abort` (`agents-plugin-tool/internal/wslock/anchor_unix.go:228`).
   The anchor admission message also has no size bound comparable to the
   retired supervisor's `maxStartPayload = 16 << 10`
   (`agents-plugin-tool/internal/wslock/supervisor.go:17,91-93`,
   `agents-plugin-tool/internal/wslock/start_payload.go:13-15`). The full
   inherited environment flows into `AnchorSpec.Env` through
   `holder_lock.go:212-218`, `lock.go:483-487`, and
   `lock_anchor_io.go:84-85`; the message serializes `E` overlay lines from
   `p.Env`, case-fold conflict `U` lines against `AnchorSpec.Env` keys, the
   resolved path, the merged `line=` value via `L`, and `G`
   (`agents-plugin-tool/internal/wslock/anchor_unix.go:120-192`). Overlay
   entries and the `line=` value are not bounded before the blocking write.

3. **Windows anchor publishes admission prematurely and uses unbounded waits
   and unsynchronized handle lifetimes.**
   `windowsAnchor.Admit` sets `a.admitted = true` at
   `agents-plugin-tool/internal/wslock/anchor_windows.go:257` before
   `cmd.Start()` (`:297`), job assignment (`:334`), or resume (`:354`).
   `Abort` treats `admitted` as a no-op (`agents-plugin-tool/internal/wslock/anchor_windows.go:386-391`),
   so a cancellation or timeout racing those steps cannot withdraw admission
   and the payload may still be started/resumed. Cleanup waits use
   `windows.INFINITE` (`agents-plugin-tool/internal/wslock/anchor_windows.go:336,358`).
   `Close()` clears `subJob`/`wakeEvent` under `a.mu`, then closes the captured
   handles after releasing it
   (`agents-plugin-tool/internal/wslock/anchor_windows.go:469-495`), while
   `Admit` captures `subJob` and `namedJob` under `a.mu`, unlocks
   (`:259-262`), and uses those handles later (`:334`), allowing a
   handle-close/use race and handle reuse.

A blocked gate can therefore occupy an elastic slot until intervention.
Bound admission independently of the payload clock, then fence the domain
and reclaim the slot once containment is proven.

## Decisions

- **Compatibility tier: T0 transparent.** The change is confined to internal
  controller/anchor lifecycle code: `Anchor`/`AnchorSpec`
  (`agents-plugin-tool/internal/wslock/anchor.go:22-29,49-69`),
  `AcquireOptions`/`Lease` (`agents-plugin-tool/internal/wslock/slots.go:12-27`,
  `agents-plugin-tool/internal/wslock/lock.go:489-517`), and the ws-mcp lock
  controller (`agents-plugin-tool/cmd/ws-mcp/lock.go:35-51,331-374`). No MCP tool
  name/argument/schema, `/mcp` hello, config/rsrc manifest field, dashboard
  store shape, or lock record protocol changes: lock records stay version 1
  with the existing `acquired_at`/`tier` fields
  (`agents-plugin-tool/internal/wslock/lock.go:129-144`), and old binaries
  continue to read/write them unchanged. Per
  `ai-docs/manuals/release-compatibility.md`, a transparent internal change
  that leaves old binaries working normally is T0.
- **P0 triage.** The lead classified the stalled-slot leak as an active-work
  blocker under `pref.drain-first-and-dogfood-batch-triage`. This ticket
  records source evidence. Regression tests must reproduce the stall.
- **(5455) confirms (2827), Alternative C.** Keep the payload-only
  `timeout_sec` clock for lock runs. Waiting, gate verification, `BeforeRun`
  (including remote sync), `Admit` and post-payload fetch consume none of it.
  The payload receives its full configured budget, including a remote profile
  default. Zero disables only the payload timer. Preserve the separate local
  launch contract in `internal/execjob/hosted.go:1487-1493` and
  `hosted_launch.go:50-52`. This also preserves the queue exemption in
  `261216-feat-exec-locked-exclusive-yield-and-wait-nudge`.
  - Rejected: A, counting all held time including legitimate sync against
    `timeout_sec`, reverses (2827). B, pausing that budget during sync,
    still shortens payload time by the remaining admission work.
- **(5455) Independent deadlines.** Bound each post-`held` gate attempt,
  stalled `BeforeRun` work and anchor admission even with no payload timeout.
  Use a tight seconds-level bound for `Admit`. Internal expiry follows the
  existing non-payload failure path (`OutcomeFail`, controller exit 3)
  after cleanup. Preserve caller cancellation and stop outcomes. Only
  expiry of the execution deadline produces `OutcomeTimeout` and exit 124.
  A payload returning 124 itself remains a failure
  (`internal/wslock/outcome.go:10-25`, `cmd/ws-mcp/lock.go:720-745`).
- **(5459)=a Remote sync progress.** Renew the sync stall deadline on
  observable transfer progress. Preserve shorter driver limits. Give
  opaque sync (direct rsync or external hooks without progress signals)
  a separate, non-renewable 30-minute ceiling. A healthy silent transfer
  exceeding that ceiling may abort. Keep transport keepalives independent
  of sync progress, preserve (5455) and retain T0 wire compatibility.
  - Rejected: B, requiring explicit progress reporting from all drivers
    and external hooks, expands the hook interface and implementation
    scope. C, exempting opaque transfers, lets keepalives mask a stalled
    sync that occupies a remote slot indefinitely.
- **Admission message bound.** Replace the unbounded anchor admission write
  with a finite, explicitly documented size cap consistent with the legacy
  16 KiB `maxStartPayload` contract, checked over the complete message before
  writing any byte. Oversize input is rejected without partial write, the gate
  is closed so the anchor exits 125, and the controller reports an admission
  failure. Pipe descriptors must remain close-on-exec so payload descendants
  never inherit the admission pipe ends.
- **Admission commit (auto-confirmed).** Serialize cancellation against the
  final Unix `G\n` delivery and successful Windows resume. Cancellation
  winning first prevents execution. Once the handoff wins, preserve success,
  PID publication, fetch for started remote runs and normal controller
  fencing on stop. Rejected: reporting a committed payload as an admission
  failure would lose PID and fetch handling
  (`cmd/ws-mcp/lock.go:663-675,748-753`).
- **Remote hold expiry (auto-confirmed).** Keep the remote lease deadline
  active during local admission. The controller must process expiry and
  fence the local tree before acknowledging release
  (`cmd/ws-mcp/lock_remote_hold_test.go:73-135`). Rejected: blocking the
  control loop on local admission until its separate timer fires delays
  expiry and can misclassify a lease timeout.
- **Preserve one-caller `Anchor.Wait` and private lock protocol.** `Wait`
  retains its single-caller contract (`agents-plugin-tool/internal/wslock/anchor.go:65-68`),
  and the v1 lock record fields/phase protocol remain unchanged.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)

- **Testing (`ai-docs/manuals/testing.md`).** Every new or modified Go test
  must follow `rule.unified-test-wait-criteria`: use
  `internal/wstestutil` `Wait`/`WaitSignal`/`WaitContext`/`WaitDeadline` for
  positive waits; zero new raw `time.Sleep`, `time.After`, `time.NewTimer`,
  `time.NewTicker`, `time.Tick`, `time.AfterFunc`, `time.Now().Add` poll loops,
  arbitrary `context.WithTimeout`, positive-budget `WaitFor`/`Deadline`, or
  baseline rows. Timeout-error paths use an injected fake clock or
  `ShortTimeoutContext`/`ShortTimeoutTimer` with `0 < d <= 2s`. Negative or
  quiescence checks require a causal barrier or an adjacent
  `// testwait:allow-negative <reason>`. Keep `TestTestwaitRatchet` and
  `TestWindowsTestStaticGuards` green: no `runtime.GOROOT()` without
  `exec.LookPath("go")` fallback, no POSIX `Mode().Perm()` assertions without a
  Windows guard, and no node/npm requirements outside browser build tags.
  Every new/edited test must run independently in isolation.
- **Release compatibility (`ai-docs/manuals/release-compatibility.md`).**
  Hold T0: no MCP tool/argument/schema change, no `/mcp` hello change, no
  config/rsrc manifest field, no shared store shape change, and no lock v1
  record format change. Old and new binaries must interoperate over the
  existing lock files; the private controller-to-anchor admission protocol is
  same-binary internal only.
- **Performance (`ai-docs/manuals/performance.md`).** Do not add a process spawn
  to the hot path (Rule 6), do not add per-attempt opens/stats/reads beyond the
  existing queue-gate and lock record I/O (Rules 1, 4, 5), and keep all new
  buffers/state bounded (finite admission payload cap, no unbounded env/message
  accumulation, no O(N) sweeps). Any file-operation change must be measured
  before/after per the manual.
- **Host neutrality.** No machine-local paths, hostnames, or OS-specific test
  assumptions outside build-tagged platform files/tests.

## Prior Art

- The retired supervisor already has a bounded start handoff:
  `StartGate.OpenWithPayload` enforces `maxStartPayload = 16 << 10`
  (`agents-plugin-tool/internal/wslock/supervisor.go:17,79-100`), and
  `readStartPayload` reads with `io.LimitReader(gate, maxStartPayload+2)`
  (`agents-plugin-tool/internal/wslock/start_payload.go:10-31`). The anchor
  admission path should reuse this bounded-handoff discipline.
- The lock controller already uses independent bounded cleanup contexts
  (`lockDrainTimeout = 3 * time.Second`,
  `agents-plugin-tool/cmd/ws-mcp/lock.go:23,547-564,628-630`) around fencing
  and joining; pre-admission expiry should reuse that fence/release pattern.
- The held publication at `internal/wslock/lock.go:900-910` identifies where
  to arm the independent gate deadline. Keep the existing wall-clock
  `acquired_at` for reporting and use monotonic timers for deadlines.

## Prior Decisions

- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-08, Result (c8bab8fd2)): "the controller payload deadline starts at payload start; on expiry the controller fences, releases and exits 124." — bearing: constrains
- 261215-feat-exec-locked-durable-payload-pid-and-output-split (2026-12-15, commit 44a54c1f8): "Invoke hooks.OnPayloadPID immediately after raw d.Admit returns nil (before hooks.Admitted)" — bearing: constrains
- e68c952a7 (2026-12-14, commit): "Called even when Admit fails: after a failed Admit no process will ever inherit the handles, so releasing parent copies is safe and lets readers reach EOF." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslock/anchor.go, anchor_unix.go, anchor_windows.go; agents-plugin-tool/cmd/ws-mcp/lock.go and lock_remote_hold.go |
| scope.surface | cross-module | Anchor.Admit shared by wslock and ws-mcp controllers |
| scope.new_public_symbol | no | Changes existing Anchor.Admit; no new public symbol specified |
| scope.new_type_contract | yes | Phase 1 changes Anchor.Admit to Admit(ctx context.Context, p StartGatePayload) error |
| scope.test_surface | existing | agents-plugin-tool/internal/wslock/anchor_unix_test.go, anchor_windows_test.go; existing cmd/ws-mcp lock tests |
| complexity.reuse_points | confirmed | lockDrainTimeout fence/join/release pattern in agents-plugin-tool/cmd/ws-mcp/lock.go#L547-L564 and #L628-L630; legacy maxStartPayload discipline |
| complexity.side_effect_risk | high | Admission expiry fences process trees and releases shared lock slots |
| risk.correctness | high | Cancellation races with payload creation, pipe writes, and Windows handle closure |
| risk.fit | high | (5455) and (5459) require separate gate, transfer and Admit limits preserving payload time, opaque driver behavior within the ceiling and remote hold semantics |
| risk.test | high | Blocked I/O and handle races require deterministic seams and native Windows validation |
| risk.security_or_contract | high | Internal containment and cancellation contract change, pipe inheritance and job handle safety must hold |

## Phases

### Phase 1: Bound post-claim work independently of the payload clock

- Change the internal `Anchor` contract to `Admit(ctx context.Context, p StartGatePayload) error`
  (literal signature; update `agents-plugin-tool/internal/wslock/anchor.go:49-69`
  and every caller/test, including `agents-plugin-tool/cmd/ws-mcp/lock.go:663`,
  `agents-plugin-tool/cmd/ws-mcp/lock_remote_hold.go:200`, and the anchor test
  suites). Preserve `PayloadStartError` classification for payload creation
  failures and keep `Abort`/`Wait`/`PayloadPID` semantics.
- Introduce separate named, injectable internal deadlines for gate verification,
  `BeforeRun` stalls and `Admit`. Keep the existing payload timer at
  `cmd/ws-mcp/lock.go:683-686`. Never derive one budget from the other.
  Use scoped child contexts and cancel timers on every transition so a
  completed stage cannot later cancel the payload, telemetry or fetch.
- Start the gate bound at each tentative held claim inside `AcquireWithOptions`
  (`internal/wslock/lock.go:900-977`). Cover rescans, pauses and
  `claimQueueGate`, including Windows gate and rename retries
  (`internal/wslock/queued_cancel_windows.go`). Disarm on withdrawal to
  waiting, then rearm on a new claim. Keep the queue governed by caller
  cancellation and queued cancellation. Distinguish a consumed dequeue
  token from deadline expiry so only a dequeue winner waits for stop intent.
- Bound the handoff through `BeforeRun` including remote sync
  (`cmd/ws-mcp/lock_remote_worker_run.go:239-268,321-348`). Implement (5459)
  without changing the wire protocol or external hook interface.
  - The controller owns driver selection and cancellation. Remove the
    `start.TimeoutSec` assignment to `syncPlan.Deadline`
    (`cmd/ws-mcp/lock_remote_controller.go:732-744`). Keep hosted tar and CLI
    driver selection distinct (`:889-912`). Preserve rsync inactivity and
    SFTP per-put limits (`internal/wslockremote/sync_direct.go:140-175`,
    `sync_sftp.go:316`). Bound opaque work including external hooks
    (`syncdriver.go:216-298`) by the independent 30-minute ceiling.
  - The worker guards its sync window through `ControlRun`. Observe actual
    transfer activity on existing sync channels (for example tar data or
    manifest entries), excluding keepalives and unrelated traffic. Use
    the ceiling for opaque transfers even if the control channel stays
    healthy. Account for driver fallback using actual transfer operations
    (`lock_remote_worker_run.go:93-139`), since the start frame names only
    the initial driver. Never extend an opaque ceiling on control traffic.
  - On expiry cancel and drain outstanding transfer and hook work, prevent
    late admission and report the existing pre-payload failure. Preserve
    fetch-after-fence for started payloads.
- Give each `d.Admit` call its own seconds-level deadline, including
  `startLocalHold` in `cmd/ws-mcp/lock_remote_hold.go`. Preserve the remote
  hold lease timer and local fencing handshake. Keep the control loop
  responsive during local admission (`lock_remote_controller.go:719-731`).
  On lease timeout cancel pending admission, fence and join locally before
  `ControlFinish`, and preserve timeout/124. Extend
  `TestLockRemoteHoldWorkerDeadline` coverage with a stalled local admission
  and assert lease retention through local cleanup. Do not apply admission timers
  to the intentional `hooks.Hold` wait or to probes. Keep `OnPayloadPID`
  restricted to successful admission and retain `Admitted` handle cleanup
  after failed calls.
- On expiry or stop, withdraw admission, fence and join with independent
  bounded cleanup contexts. Cover both the acquisition-error defer
  (`internal/wslock/lock.go:771-789`, currently using `context.Background()`
  for fencing) and controller cleanup after lease handoff. Maintain exactly
  one `Wait` caller. After an empty-domain proof, finish or release the lease
  and remove the holder so a waiting job can reuse the slot. On failed proof
  close local resources and retain the record for proven-dead reaping
  (`ReleaseContext`, `Abandon`). Preserve churn and cancellation distinctions.
- Use deterministic clocks and barriers to stall each stage with zero and
  positive payload timeouts. Verify exit 3 on internal expiry, stop/dequeue
  mapping, no late admission, no stale timers after withdrawal or handoff,
  elastic-slot reuse after proof and retained records on failed proof.
  Exercise queue and progressing remote sync longer than the configured
  payload budget, then prove the payload still gets that full budget.
  Cover payload timeout (124), a payload returning 124, and fetch after
  payload timeout. Include remote hold admission failure and cleanup.
  With injected clocks prove ongoing hosted tar progress renews the stall
  window, keepalive-only stalls expire, silent direct rsync and external
  hooks hit the 30-minute ceiling, and shorter driver safeguards still win.
  Include CLI fallback and check cancellation, cleanup and slot reuse.

### Result (f085650a14) - 2026-12-17

- Each tentative claim gets 10 seconds and each Admit gets 5 seconds.
  Queue wait stays unlimited. Transfer progress renews a 5-minute idle
  limit. Opaque sync has a fixed 30-minute ceiling. Shorter driver limits
  still apply. Only payload expiry yields timeout/124.
- Remote hold can withdraw local admission before acknowledging release.
  One waiter joins the anchor. Failed proof retains the record. Gate and
  hold tests verified slot reuse after proof and failure on internal expiry.
- R1 repairs `0ba86f3826` and `be9e4d9fb2` made inherited Unix worker
  pipes and sockets interruptible (I1) and forwarded the hold clock (M1).
  Both queued and syncing writes stalled on the original worker. Both
  now fence and allow a same-slot successor before any peer drain.
  M2 (`1e783d70a2`) verified a zero SFTP plan deadline and full 7-second
  explicit and 11-second profile budgets after 20 simulated sync seconds.

### Phase 2: Unix anchor bounded, cancellable, non-deadlocking admission

Depends on the Phase 1 context contract.

- Rework `unixAnchor` state handling
  (`agents-plugin-tool/internal/wslock/anchor_unix.go:42-50,114-228`) so
  `a.mu` is never held across blocking pipe I/O. Capture the pipe/state under
  the mutex, release it, and perform a bounded, context/deadline-aware write so
  `Admit(ctx, ...)` returns promptly on cancellation/expiry. `Abort` must be
  able to close the pipe while a write is blocked so the blocked write is
  interrupted instead of deadlocking behind `a.mu`. Track admitting vs
  admitted vs aborted/closed explicitly; never mark `admitted` on a failed or
  cancelled write; keep `Abort` idempotent and `PayloadPID` zero before
  successful admission.
- Enforce a finite admission message size cap checked before writing any byte,
  accounting for all serialized content (`U`/`E`/`P`/`L`/`Z`/`G` lines, including
  the merged `line=` value and overlay entries; `anchor_unix.go:120-192`).
  Keep parity with the legacy 16 KiB start-payload discipline. On oversize or
  invalid input, close the gate pipe so the shell exits 125 and return an
  explicit admission error.
- Preserve close-on-exec for admission pipe descriptors: the parent write end
  must not leak into payload descendants; only the child read end is passed via
  `ExtraFiles` and the gate script closes fd 3 before `exec`
  (`agents-plugin-tool/internal/wslock/anchor_unix.go:23-40,52-99`). If raw
  descriptors or duplicated pipes are introduced, mark them `CLOEXEC`/
  `unix.CloseOnExec` explicitly.
- Add deterministic Unix tests (no raw sleeps/timers): blocked pipe write
  cancelled by context and by `Abort` (using a causal barrier, not elapsed
  sleep); oversize message rejected before any byte is written; abort during
  admission; close-on-exec/fd-inheritance check showing the payload does not
  inherit the admission pipe write end; `-race` coverage of concurrent
  `Admit`/`Abort`/`Close`. Race cancellation on both sides of the final
  `G\n` handoff with deterministic barriers. Assert no execution before
  commitment when cancellation wins, and successful admission, PID and
  controller fencing when the write wins.

### Result (f729ce144b) - 2026-12-17

The Unix gate validates the entire 16 KiB frame before writing. Polling
runs outside the mutex. The final nonblocking `G` write commits admission
and preserves the PID. Darwin race tests covered real pipe backpressure,
oversize rejection without partial delivery, descriptor inheritance,
withdrawal on both sides of commit, and fencing.

### Phase 3: Windows anchor parity

Depends on the Phase 1 context contract.

- Separate `admitting` from `admitted` in `windowsAnchor`
  (`agents-plugin-tool/internal/wslock/anchor_windows.go:37-53,237-371`).
  Mark `admitting` under `a.mu` before starting work and set `admitted` only
  after the payload is resumed and `payloadCmd` is recorded. Serialize
  resume and publication against withdrawal. An `Abort` that wins before
  resume must terminate the named job and settle. After successful resume
  publish the PID before allowing concurrent callers to observe admission.
  `Admit(ctx, ...)` must check context at each stage (before
  `cmd.Start`, `OpenProcess`, `AssignProcessToJobObject`, and resume) and on
  pre-commit cancellation/failure terminate the payload/job, settle, and return the
  context/admission error without leaving a suspended process or orphaned job.
- Replace `windows.INFINITE` cleanup waits in `Admit`
  (`agents-plugin-tool/internal/wslock/anchor_windows.go:336,358`) with
  bounded/context-aware waits (derived from `ctx`/deadline), treating expiry as
  a fail-closed admission failure after terminating the job; keep `Wait`'s
  single-caller contract and ensure `Abort`/`Fence` still unblock it.
- Synchronize handle lifetimes between `Close()` and `Admit()`/`Wait()`
  (`agents-plugin-tool/internal/wslock/anchor_windows.go:259-262,334,469-495`).
  `Close` must not close `subJob`, `wakeEvent`, or the named job handle while an
  in-flight `Admit` or `Wait` can still use them: gate close on the admitting
  state or refcount/in-flight tracking, reject new `Admit` once closing starts,
  and preserve wake/settle semantics so `Close`/`Abort` cannot race handle
  close against handle use.
- Add/extend Windows-tagged tests (`agents-plugin-tool/internal/wslock/anchor_windows_test.go`
  and related `_windows_test.go` files) with deterministic hooks/barriers for:
  `Abort` racing `Admit` before start, during job assignment, and during
  resume. Cover both sides of successful resume, including the window
  before PID publication. Assert no execution if cancellation wins and
  preserve the admitted PID and controller fencing if resume wins. Cover
  cancellation during admission, bounded cleanup wait,
  the `Close`/`Admit` handle race and suspended payload cleanup. Keep Unix test
  behavior unchanged.

### Result (f19fa04b45) - 2026-12-17

Windows pins handles across admission, waiting and fencing. A single resume
and PID publication share the lock. Suspended cleanup uses a finite wait.
Withdrawal, resume, cleanup timeout and concurrent close tests compiled for
Windows amd64. Native execution remains for the Office PC. The lead accepted
A1, the existing risk that undrained external stderr blocks Windows launch
diagnostics (`internal/wslock/anchor_windows.go:323,354`).

### Phase 4: Focused verification and platform parity gates

- After Phases 1-3, run focused Unix unit tests with `-race` in
  `agents-plugin-tool/internal/wslock`, `internal/wslockview`,
  `internal/wslockremote`, `internal/execjob` and `cmd/ws-mcp` (including
  controller handoff, remote worker, transfer, hold and anchor regression
  tests). Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` in
  `agents-plugin-tool/internal/wstestutil` (definitions:
  `testwait_guard_test.go#L98` and `wstestutil_test.go#L206`).
- Cross-compile the changed packages and Windows test binaries (for example
  `GOOS=windows GOARCH=amd64 go test -c` for `internal/wslock` and
  `cmd/ws-mcp`) so the Windows-tagged implementation and `_windows_test.go`
  parity tests compile; run native Windows tests where the CI/host lane
  provides Windows.
- Verify zero new raw test waits, timers or baseline rows and unchanged MCP,
  config, store, remote protocol and v1 record formats. Verify (5455) and
  (5459), including transfer stall detection, the opaque ceiling and the
  full payload budget after queue wait, sync and admission. Confirm fetch
  remains exempt and elastic-slot recovery after a proven drain
  is covered on both platforms.

### Result (1e783d70a2) - 2026-12-17

- Independent four-lens review covered `d9455dfd94..f19fa04b45` and
  `f19fa04b45..1e783d70a2`. R2 cleared I1, M1 and M2 with no Critical or
  Important findings. Deferred Minor M3 concerns the fixture at
  `cmd/ws-mcp/lock_remote_worker_stdio_unix_test.go:166`, which adapts
  stdio itself. Add direct entry-point coverage. Separate production
  checks passed on an undrained pipe and socket.
- Darwin arm64 race suites passed across the five named packages after
  a transient nice=0 assertion passed 70 isolated repeats and a full
  wslock rerun. After repair, targeted race runs across wslock,
  wslockremote and ws-mcp passed 1,344 cases with five Linux or rsync
  skips and zero warnings. Both static guards passed with ten obsolete
  exceptions removed and none added. CountFileIO stayed at 20 per normal
  acquisition, 28 for an acquisition win and 31 for a dequeue win.
- Windows amd64 module vet and six test builds passed. Linux amd64
  wslock, wslockremote and ws-mcp test builds passed. T0 holds. The v1
  record is byte-identical in source, with unchanged reads and writes at
  `internal/wslock/lock.go:136-151,365,557-559`. Frame v1 and controls
  remain interoperable. No MCP, configuration or store schema changed.

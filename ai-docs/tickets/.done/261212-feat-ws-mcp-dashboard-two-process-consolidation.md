---
title: "ws-mcp-dashboard 프로세스 3개 통합(데몬+Core 홀더+PTY 홀더) 및 Windows 단일 고정 경로(T0)"
sage-review-design: completed
sage-review-completeness: completed
related:
  261113-bug-ws-only-the-dashboard-daemon-runs-an-exe: Extends daemon-only dispatch to the remaining holder, lock and desktop lifecycle subprocesses; preserves legacy CLI compatibility.
  261212-bug-wslock-domain-proc-churn-and-payload-result-isolation: Independent domain-proof and payload-result correctness work; preserve its contracts when integrating lock coordination.
sage-review-design-reviewed: 96388b2419de9d50
sage-review-completeness-reviewed: 96388b2419de9d50
completed: 2026-12-13
---

# Consolidate ws-mcp-dashboard into Three Processes and One Stable Windows Executable Path

## Background

Track A consolidates the runtime to one dashboard daemon, one Core holder and
one PTY holder per cache root. Today lock jobs start controllers and
supervisors, desktop startup runs a starter that launches the daemon, periodic
runtime updates execute another runtime process, and empty holders of old
build generations accumulate across reloads. Random or content-addressed
executable paths and repeated self-spawns also expose corporate Windows
machines to repeated AhnLab V3 execution scanning.

The accepted outcome is at most three long-lived ws-mcp-dashboard processes
(daemon, Core holder, PTY holder), including while multiple exec.locked jobs
run, with both desktop and plugin sessions using one canonical Windows
executable path. Target payloads,
harnesses, Python adapters and Electron are distinct processes, not additional
ws-mcp-dashboard infrastructure. Process-count evidence must identify image
paths and roles rather than merely comparing aggregate process names.

This ticket authors accepted backlog for design and completeness Sage review.
It does not claim implementation, review completion, or Windows AV acceptance.

## Decisions

- **(3712)=a, amended by (3729): Full three-process consolidation and stable
  Windows canonical path.** Deliver the whole topology together: daemon,
  Core holder and PTY holder, with old-generation cleanup. The Windows
  launch path is stable across builds and shared by desktop and plugin entry
  points.
  **Rejected:** (3712)=b, a phased split deferring old-generation cleanup. A
  partial topology is not the accepted feature.
- **(3729) Keep PTY in its own dedicated holder process.** Owner's terms for
  the three roles: daemon, harness holder (PTY/TTY) and process holder
  (Core/pipe). These are labels only: lead/worker/exec sessions stay pipe
  children of the process (Core) holder under today's kind routing
  (hub.go mappedKind/ensureManager; child.go accepts only terminal and
  pi-login as PTY kinds). The owner reversed
  the earlier PTY-into-Core merge for TTY isolation (general sessions and
  terminal sessions were deliberately split). The PTY holder stays a
  separate process in the existing `pty/` discovery namespace with gp- child
  IDs, its own admission limits, output/replay budgets and terminal
  acknowledgement. The Core holder stays pipe-only with gc- IDs. Each keeps
  its native protocol-1 record, so an old daemon after rollback drains each
  kind through its existing manager. No PTY/Core quota consolidation is in
  scope.
  **Rejected:** merging PTY into Core for two processes, which loses TTY
  isolation and breaks rollback because an old daemon adopts PTY children as
  gc- pipe children (holderhub/events.go census, hub.go mappedKind); one
  process serving dual kind-scoped Core + pty/ records (the earlier (3715)
  proposal, no longer needed once PTY keeps its own holder).
- **(3713)=a: Zero lock self-spawns, even during exec.locked.** Internalize
  coordination in the daemon/Core holder, remove the lock controller
  ("lock --profile ..."), lock probe, and lock-supervisor executable launches,
  update queued-waiter liveness so a queued job needs no supervisor process,
  and spawn the target payload directly only after Acquire succeeds.
  Preserve containment, cancellation, fencing and cleanup proof.
  **Rejected:** (3713)=b, retaining one lock-supervisor at a fixed path.
- **(3714)=a: One canonical Windows executable path, T0 compatibility.**
  Both new desktop and plugin paths execute the canonical exe, using
  rename-aside for locked running binaries on upgrade. Retain one unexecuted
  "ws-mcp-dashboard-<16hex>.exe" twin for the current build as legacy launcher
  restart evidence. New versions never execute that twin. Mirror the macOS
  stable-path/retained-copy separation, with Windows replacement semantics.
  **Rejected:** (3714)=b, deleting the hashed twin immediately, which breaks
  old launcher restart validation and introduces a T3 boundary.
- **Retire old generations promptly.** After reloads/upgrades, immediately
  Shutdown empty or all-acked old-generation holders of either kind (Core or
  PTY) rather than accumulating idle holders across hashes. Preserve live children and unacknowledged exits
  until their existing drain/replay obligations are fulfilled.
  **Rejected:** waiting indefinitely for unrelated activity or keeping every
  historic hash's empty holder.
- **Remove daemon-start double-spawn and periodic runtime-fetch subprocesses.**
  New product paths start the actual daemon without a ws executable starter
  remaining alongside it, and perform scheduled fetching through the running
  service. Keep existing CLI subcommands as compatibility fallbacks, including
  offline runtime fetch. Preserve updater verification, staging, cancellation,
  status reporting, user-approved apply and rollback semantics.
  **Rejected:** deleting legacy CLI entry points to achieve the process count.
- **(Q1) Supervisor-free queue identity: a real per-job domain anchor whose
  Identity never changes for its UUID.** "Holder" in this decision means
  the current-generation Core holder, which owns exec children. It performs the
  controller role in-process (publication, queue gate, Acquire, done) and
  creates the per-job anchor itself; no ws executable is launched.
  - Linux/macOS: the anchor is a non-ws gate process (system `/bin/sh` with a
    fixed script, argv passed as positional parameters, never interpolated)
    started by the holder as a new session leader before waiting is
    published (Linux also sets Pdeathsig). It blocks on an admission pipe and
    `exec`s the payload only after Acquire succeeds, so the payload image
    starts after admission while the published PID/start/session stay the
    same process. Cancellation, a lost admission and holder death close the
    pipe; the gate exits without exec and the existing Dead + Empty proof
    reaps it.
  - POSIX post-admission handoff: the slot is known only after Acquire, so
    the holder applies nice/affinity to the gate PID and then writes
    validated KEY=VALUE slot lines (WS_LOCK_SLOT, WS_LOCK_SLOTS,
    WS_LOCK_CAPACITY, WS_LOCK_EXCLUSIVE, WS_LOCK_PRIORITY) and the go byte
    through the admission pipe; the gate exports them before exec. This
    replaces what StartGatePayload/SupervisorMain carry today
    (cmd/ws-mcp/lock.go, wslock/supervisor.go), and the local hold path
    (lock_remote_hold.go) gets the same treatment.
  - POSIX in a long-lived holder: pin the forking OS thread while setting
    Pdeathsig (as wsext/proc_linux.go already does), accept that Pdeathsig
    persists into the exec'd payload (holder death kills the payload, and
    the session proof then shows it empty), and never make the holder a
    child subreaper.
  - Windows: the anchor Identity is the Core holder's real PID/start, and
    the domain is a fresh per-job named Job object containing no other job's
    processes and never the holder. After Acquire the payload is created
    suspended, assigned to that Job and resumed (the existing startDomain
    pattern). Probe follows holder liveness, and Fence/Empty act only on the
    per-job Job, so neither old nor new reapers can terminate the holder.
  - Existing queue-gate tokens (CancelQueued) keep per-job cancellation;
    record version, filename and Identity fields stay unchanged.
  - Each locked job is a protocol-1 exec child of the holder from queue time
    (today the controller process is that child; execjob/hosted_lock.go).
    The holder writes the wake, notice and result-trailer lines that the
    controller wrote to stderr into that child's ring. Retirement inventory
    and reopen census count it, so a generation with queued or running
    locked jobs is never empty and those jobs stay recoverable. Old readers
    see what they see today. That includes controls: a Signal/Stop from any
    daemon (including a rolled-back old one) on a queued locked-job child
    maps to queue cancellation through the CancelQueued gate, and on an
    admitted one to that job's Job-object or session fence, never to the
    holder.
  - Proof obligation: audit every Identity.PID-keyed reader (for example
    dashboard lock history) for several Windows records sharing one holder
    PID, and exercise transition and crash windows in tests. If any existing
    reader, reaper or the related proc-churn scanner contract cannot accept
    this, stop and return the incompatibility to the owner rather than
    claiming T0.
  **Rejected:** the daemon/holder as the POSIX domain leader (Fence SIGKILLs
  the leader and session, killing sibling jobs and the holder); an
  unpublished in-memory queue (old and cross-daemon readers would lose FIFO
  visibility); re-identifying the same UUID or handing off to a second UUID
  at admission (loadPeer rejects identity changes; the handoff opens a crash
  window); creating the payload suspended before Acquire (contradicts
  (3713)=a's direct start only after Acquire).
- **(Q2, amended by (3729)) Holder selection by authenticated binary-hash
  generation, per kind.** New pipe work goes only to the authenticated Core
  generation whose binary hash equals the running daemon's build, and new PTY
  work only to the PTY generation with that hash. Kind routing stays as today
  (hub.go mappedKind/ensureManager), so no PTY request ever reaches a
  pipe-only Core. Every other-hash generation of either kind is
  drain/recovery only, receives no new launches, and is Shut down once empty
  or all-acked (see the generation-retirement decision).
  **Rejected:** an optional capability field or handshake, a new wire field
  that T0 does not authorize; routing new work to any authenticated
  generation regardless of hash.
- **(Q3, amended by (3729)) Strict three-process acceptance is steady-state.**
  Once legacy drain and startup handoff complete, the runtime has at most
  one daemon, one Core holder and one PTY holder, and no other
  ws-mcp-dashboard process, including during any number of concurrent
  exec.locked jobs and scheduled fetches. Each holder keeps its current
  launch timing, so acceptance counts processes per role; it does not
  require a PTY holder to exist before any PTY work. Live pre-upgrade generations and prepared-successor overlap are
  measured and reported separately as transients bounded by existing
  drain/ack obligations. No forced termination or new grace timer is added.
  Citation: Phase 1 acceptance item 7 already separates the steady state from
  transient legacy-drain/handoff processes, and the generation-retirement
  decision preserves live/unacknowledged children.
  **Rejected:** requiring the steady-state count during legacy drain, which
  would need forced termination of live children.
- **(Q4) Windows rename-aside binds identity through the launch, not by pathname.**
  - Serialize every canonical-file writer and launcher with a dedicated
    cross-process publisher lock beside the canonical file. Ensure's
    launcher-start.lock covers starters only, not StageExecutable, the Python
    launcher's staging or runtime staging. On Windows the lock is an
    exclusive (share-mode 0) open of a lock file, retried on
    ERROR_SHARING_VIOLATION and released by handle close or process death,
    because Go (CreateFile), Python (ctypes CreateFileW) and Node
    (UV_FS_O_EXLOCK) can all take it. Electron is therefore a writer under
    the same lock and needs no delegate on cold start.
  - Ownership: the canonical file follows the build that wins Ensure's
    existing arbitration (keepRunning). Under the lock, a launcher publishes
    its build only if the canonical file is missing or corrupt, or no live
    daemon runs from it, or its build would replace the running daemon
    under that arbitration (an upgrade through the prepared-successor
    handoff). A losing build never publishes and only attaches. Before any
    holder launch, the running daemon checks the canonical file under the
    lock. If it is missing, corrupt, or holds a build that would lose
    arbitration, the daemon restores its own bytes from its retained hashed
    twin by rename-aside. If it holds a winning newer build, the daemon
    defers new holder launches (failing closed and retrying) only while a
    successor handoff is observably pending. The concrete signal is
    launcher-start.lock being held (Ensure starters hold it through the
    handoff via JoinStarterLock, and the Python launcher holds its own lock
    class) while the canonical file holds a winning newer build. Prepared-
    successor pipes are invisible to the running daemon. Every new direct
    daemon-start path, including Electron's, keeps holding that lock
    through the handoff. The daemon never downgrades during that window.
    Lock order: starters take launcher-start.lock first, then the publisher
    lock, and publish to the canonical file only while holding
    launcher-start.lock. The running daemon checks launcher-start.lock while
    it holds the publisher lock, so that check must be a non-blocking
    take-and-release (as the launcher already probes dashboard.lock), never
    a blocking wait.
    Once no successor is pending (the successor crashed, was refused, or a
    desktop apply was not approved), the published bytes have no owner, and
    the daemon restores its own bytes and resumes holder launches.
  - Publish: verify staged bytes; rename the existing canonical file aside
    to a unique sibling (the running image permits rename, not delete); then
    move verified temp bytes into the canonical name (the existing
    publishExecutableTemp pattern). On failure, rename the aside file back.
    If the canonical file is still missing, the next launcher restages it
    from retained verified bytes and never executes the hashed twin.
  - Launch: the launcher holds the publisher lock from before spawn until
    the child's dedicated early identity signal (for example a startup-pipe
    line written immediately after its own hash check, before any Ensure,
    singleton or holder work) or the child's exit, so no publish can
    interleave between spawn and verification. Full readiness is not
    awaited under the lock, so a starting daemon that launches holders
    cannot deadlock on its launcher's lock, and running-daemon holder
    launches never stall for a whole handoff. The wait for the identity
    signal is bounded by the launcher's existing context deadlines (the
    Ensure timeout, the desktop preflight context); on expiry the launcher
    kills the child and releases the lock. No new timer is added. The
    identity line is emitted only when an expected hash was passed, so the
    existing 1-byte readiness protocol on the desktop-preflight pipe is
    unchanged for callers that pass none (T0).
    It passes the expected build hash (stage marker or hashed-twin digest)
    to the child; holders already receive it as bootstrapExpectedHash, and
    the daemon gets the same input on new launch paths. The child hashes its
    image path while the launcher still holds the lock and fails the start
    closed on mismatch; the launcher then retries. A process never re-proves
    its identity by rehashing the canonical pathname without the lock held
    (CurrentExecutableIdentity, discovery.go).
    Without an expected hash (an old launcher executing its immutable hashed
    path), current behavior stays.
  - Cleanup: delete aside files opportunistically at later publish/startup.
    ERROR_ACCESS_DENIED (mapped image) and ERROR_SHARING_VIOLATION (another
    handle, such as AV) both mean "still in use": keep the file and retry.
    Report any remaining aside files.
  **Rejected:** executing the hashed twin; delete-on-reboot replacement
  (needs elevation); proving a running image by hashing a pathname that may
  now hold a newer build.
- **Compatibility tier: T0 transparent, patch-compatible.** No new minor
  boundary, hello/protocol bump, legacy call removal or incompatible shared
  record is authorized. The directional obligations and source evidence below
  are release acceptance requirements, not a claim that future code already
  implements them.

## Verified Source and Compatibility Evidence

All paths are repository-relative; line citations were checked at HEAD
"5b180ea789200ee0a1b74a301e673df7eaca5e0a" (source base
"64c601b2f39a488f0eb05c2dced51e96a1434bb1"). Re-find symbols after integration.
The old side in this analysis is the pre-change implementation in this checkout
and compatible pinned launchers using these contracts; do not infer compatibility
with arbitrary historical minors.

### Executable installation, selection and restart evidence — T0

- Writer/stager: "agents-plugin-tool/internal/wsdashboard/spawn.go:138-170",
  DaemonExecutable, StageExecutable, stagedExecutableName and stageExecutable,
  retain the content-addressed binary; copyExecutableVerified and
  publishExecutableTemp at ":219-275" verify copied bytes and publish by rename.
- Current non-macOS selector:
  "agents-plugin-tool/internal/wsdashboard/spawn_stable_other.go:5-9",
  LaunchExecutable, returns the supplied hashed path unchanged.
  Prior art: "agents-plugin-tool/internal/wsdashboard/spawn_stable_darwin.go:10-53",
  stableDaemonName and LaunchExecutable, retain the hashed copy but execute
  the separate stable file. Windows needs its own implementation, not POSIX
  rename assumptions.
- Restart writer:
  "agents-plugin-tool/internal/wsdashboard/running_executable.go:17-22,33-87",
  runningExecutable, recordRunningExecutable and writeRunningExecutableRecord,
  write schema 1 with executable/version/binary_sha256/build_time and verify
  the retained hashed file even if the canonical file changed concurrently.
- Old reader/stager:
  "agents-plugin-wsflow/bin/ws-mcp-launcher.py:1038-1075,1078-1098",
  staged_daemon_name, stage_daemon_binary and read_running_executable,
  require the digest-derived basename, confinement and matching SHA-256.
  Its actual startup reader/executor is DaemonLink.start_daemon at
  ":1693-1703,1738-1769": hosted mode selects the record; external mode stages
  its runtime; both execute that path with daemon-start.
- New writer must keep that record and matching twin valid. Old launchers can
  still execute their legacy path; "unexecuted" is a guarantee about new paths,
  not a retroactive change to an installed old launcher's code. New selection
  uses the canonical path while retaining the same restart evidence. An old
  writer still emits the same schema; on new reopen, hash verification and
  restaging recover the canonical launch file from retained verified bytes.
  No unknown-field loss or history reconstruction is required. Removing the
  twin or writing the canonical basename into the legacy executable field
  fails the old reader: T3, explicitly rejected.
- Current double-spawn boundary:
  "agents-plugin-tool/desktop/electron/daemon-launch.cjs:52-56,126-134",
  runStarter/launchCandidate execute daemon-start;
  "agents-plugin-tool/cmd/ws-mcp/proxy.go:512-606", daemonStartWithEnsure, selects
  LaunchExecutable at ":579" for non-strict callers and calls the supplied
  ensure callback at ":601". Desktop/independent starters return exe
  unchanged at ":572-579"; they currently bypass LaunchExecutable.
  "agents-plugin-tool/internal/wsdashboard/ensure.go:173-199,232-242,270-278",
  Ensure, retains starter serialization and prepared-successor handoff.
  "agents-plugin-tool/cmd/ws-mcp/dashboard.go:972-981", dashboardStarters,
  launches the detached daemon. Preserve these old command shapes and their
  results while new product entry paths avoid the intermediate executable.

### Holder discovery, PTY routing and generation retirement — T0

- Production managers are separate, and stay separate under (3729), at
  "agents-plugin-tool/cmd/ws-mcp/dashboard.go:936-965",
  newDashboardHolders/newDashboardHoldersWithCore.
  "agents-plugin-tool/internal/holderhub/hub.go:107-115,214-240,308-323",
  mappedKind, ensureManager and launch routing, distinguish gc-/gp- IDs and
  select the PTY manager. "agents-plugin-tool/internal/wsagent/holder.go:120-129"
  carries backend/session metadata; its holder-backed readers and controls
  include HolderInfo at ":469-477" and holderProcess at ":507-515".
- Discovery writer:
  "agents-plugin-tool/internal/wsholdergo/service.go:178-179" constructs
  schema-1 Record/Endpoint; publishRecord in
  "agents-plugin-tool/internal/wsholdergo/discovery.go:271-312" publishes it.
  Reader: Record.Validate at ":117-134", readRecord at ":201-219", and
  Discover at ":225-263" validate schema/kind/protocol and authenticate.
  discoveryDirForKind at ":167-187" puts PTY state under holders-go/pty;
  Core enumeration skips directories (":243-248").
  "agents-plugin-tool/internal/holderhub/events.go:42-85",
  scanCoreWithBudget, scanManager and scanRecords, own recovery census.
- Keep supported legacy records, endpoint authentication and protocol version 1
  ("agents-plugin-tool/internal/wsholdergo/types.go:17,64-66") readable.
  An older Core reader must continue seeing a valid Core record; it ignores
  the PTY subdirectory rather than rewriting it. A new reader keeps
  enumerating both namespaces and drains other-hash Core and PTY holders
  with their existing protocol.
  On new reopen after an old daemon ran, discover/re-attach retained live
  records and replay unacknowledged exits; never reinterpret unknown formats
  as dead or delete them. No schema bump or destructive rewrite is authorized.
- Existing Core rejects PTY dimensions/mode/kinds:
  "agents-plugin-tool/internal/wsholdergo/child.go:63-93",
  normalizeSpecForKind. With PTY kept in its own holder, existing kind
  routing already guarantees that a PTY request never reaches a Core holder;
  (Q2) adds only same-hash generation selection per kind.
- Safe retirement precedent:
  "agents-plugin-tool/internal/holderhub/operations.go:369-495",
  StopAllFenced, retireGeneration and finalInventory, shutdown only after
  inventory proof and remove the client after acknowledged shutdown.
  "agents-plugin-tool/internal/wsholdergo/server.go:442-457,493-589",
  ack and Shutdown, own acknowledgement and drain. Extend this lifecycle
  to eligible old generations without stopping live children merely because
  their executable hash differs.

- Both holder launches must use the canonical file too:
  "agents-plugin-tool/internal/wsholdergo/bootstrap.go:25-65", launchCore,
  executes o.Executable.Path and binds bootstrapExpectedHash; the PTY
  holder's launch path must follow the same rule. Keep that hash
  tied to the bytes actually launched, including across rename-aside.

### Lock coordination and queued liveness — T0 requirement

- Controller writer:
  "agents-plugin-tool/internal/execjob/hosted_lock.go:172" builds the
  LockBinary/lock argv; probe writer:
  "agents-plugin-tool/internal/execjob/hosted_probe.go:60" builds lock probe.
  "agents-plugin-tool/cmd/ws-mcp/lock.go:296,402-418,487-517",
  runLockControllerCore, currently starts lock-supervisor before
  AcquireWithOptions. The replacement performs coordination internally and
  starts the target payload directly after admission.
- Current queue readers require an already-live OS domain:
  "agents-plugin-tool/internal/wslock/lock.go:590-624,657-683",
  Acquire/AcquireWithOptions, Probe checks before publication and during wait.
  The shared record writer is Lease.publish at ":509-529"; record at
  ":124-138" carries version 1 and Identity.
  loadPeer's reader at ":332-355" validates boot, namespace, PID/start/domain,
  opens the OS domain, and refuses identity changes for an existing UUID.
  "agents-plugin-tool/internal/wslock/platform.go:15-32", Identity/Domain,
  and "agents-plugin-tool/internal/wslock/reap.go:11-41", ReapIfDead,
  define the OS proof boundary. A heartbeat alone is not authority to reap.
- Preserve old readers' safe waiting, occupancy and reaping behavior with
  new writers, and new readers' handling of existing records. Queue ownership
  must remain independently cancelable per job and crash-safe without a
  supervisor per job. Never publish fake PID/start/domain values, mutate an
  immutable published identity in place, or make an old reaper fence the
  daemon or a holder as though it were one payload.
  The precise compatible ownership/queue-to-payload handoff is an engineering
  proof obligation; T0 is not established merely by keeping JSON field names.
  New reopen must reconcile retained records using real identities and the
  existing dead/fenced/empty proof, preserving payload and transfer results.
- Keep remote frame/capability semantics and existing lock CLI fallbacks.
  The related proc-churn ticket owns scanner proof classification,
  result_retained opt-in and payload/fetch-result isolation. This ticket
  consumes those contracts without choosing a different result or cleanup
  policy.

### Runtime fetching and resource packaging — T0

- Actual periodic spawn is in Electron, not wsrsrc:
  "agents-plugin-tool/desktop/electron/runtime-fetch.cjs:7-10,24-38,45-69",
  fetchArgs, parseResult and runFetch, define ten-minute initial delay,
  six-hour jittered schedule, arguments, statuses and subprocess execution.
  RuntimeManager.checkForUpdate/_fetchUpdate at
  "agents-plugin-tool/desktop/electron/runtime-manager.cjs:356-366,391-417"
  invoke runFetch and read its result. Replace the scheduled product-path
  spawn with service execution while retaining schedule and result semantics.
- CLI adapter and shared implementation:
  "agents-plugin-tool/cmd/ws-mcp/runtime_fetch.go:20-70,73-91",
  runtimeFetchMain/runtimeFetchCommand call wsruntimeupdate.Fetch and
  writeRuntimeFetchResult serializes the existing JSON and exit code.
  Preserve this fallback for old desktop callers and offline bootstrap;
  service execution uses the same verification/staging logic.
- Staged-artifact writer: "agents-plugin-tool/internal/wsruntimeupdate/fetch.go:209-287",
  stage, verifies/unpacks and renames the completed directory;
  "agents-plugin-tool/internal/wsruntimeupdate/stage.go:201-206",
  writeMarker, writes the schema-1 marker. Readers: existingStage at
  "stage.go:93-113" and readMarker/listStaged at
  "agents-plugin-tool/desktop/electron/runtime-candidates.cjs:44-52,65-76"
  validate the same directory/hash/schema. Preserve these bytes and schemas
  so an old reader works after new fetch, and new reopen can rediscover an
  old fetch without recovery from lost fields.
- Resource manifest reader/writer:
  "agents-plugin-tool/internal/wsrsrc/manifest.go:17-39,81-87",
  ReadManifest/ReadManifestFS and WriteManifest, remain unchanged in schema.
  Resource packaging is not the periodic subprocess owner.
  New implementation must keep existing fetch results/staged artifacts
  readable by old consumers and old fetched artifacts usable on new reopen.
  Any additive service route needs an old-daemon compatible selection/fallback;
  do not turn absence of a new route into a T3 connection boundary.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

Matching AGENTS.md Implementation Conventions for the implementation scope:

| paths | manual |
|---|---|
| agents-plugin-wsflow/, agents-plugin-tool/ | ai-docs/manuals/shipped-surface-boundary.md |
| agents-plugin-tool/internal/mcp/ | ai-docs/manuals/ws-mcp.md |
| agents-plugin-tool/internal/ | ai-docs/manuals/release-compatibility.md |
| agents-plugin-tool/ | ai-docs/manuals/performance.md |
| agents-plugin-tool/ | ai-docs/manuals/testing.md |

- ZERO overlap with Main's active Perf fixes: no changes to wsauditstore,
  wslive, wsagent/spawn_live.go, wsremote/directory_debounce.go, or wsdashboard
  page/lock read paths. Shared package names do not grant ownership of those
  paths. Limit dashboard changes to executable lifecycle/holder integration.
- The related ready proc-churn ticket is not duplicated or made a speculative
  hard prerequisite. Coordinate changes around cmd/ws-mcp/lock.go and
  internal/wslock when integrating; keep its domain-scanner/result semantics
  out of this ticket's edits. Rebase and re-verify shared call sites.
- Preserve launch single-flight, hash-bound metadata, singleton ownership,
  predecessor/successor handoff and rollback. No process-name-wide kills.
  Never modify installed AppData/Local/Werkschaft for dev acceptance; use
  Werkschaft-Dev and isolated cache roots.
- Do not add new quota numbers, migration timeouts, forced legacy termination
  policy, public tool names or protocol fields as if owner-confirmed.
  Map all callers, aliases, existence checks and non-call readers before
  changing any shared symbol; re-audit the T0 directions against final code.
- Durable recovery records externally read by launchers/holders stay files
  (storage type 5); use existing rings for replay and SQLite for hosted job
  state. Bound active memory, keep cold history lazy, avoid extra heartbeat
  rewrites and hot-path file operations. Measure per-action file operations.
- If launcher/package assets change, read the additional matching
  wsflow-mirroring and skill-authoring manuals before editing and extend this
  constraint set. Do not leak repository-only ticket references into shipped
  strings. No frontend/UI work is authorized.

## Technical Decision Evidence

Source observations behind the technical decisions (Q1-Q4) in `## Decisions`:

- Q1: agents-plugin-tool/internal/wslock/lock.go#L616-L683 requires a live
  domain before publishing waiting and fences it on failed admission.
  loadPeer at #L340-L355 rejects identity changes for a cached UUID;
  agents-plugin-tool/internal/wslock/reap.go#L23-L41 never reaps an unknown
  identity. Queue-to-payload replacement cannot reuse that UUID with a
  different identity under the current reader.
- Q2: agents-plugin-tool/internal/wsholdergo/discovery.go#L35-L51 keys
  generations by kind plus binary hash; ensure.go#L100-L139 attaches that
  generation. child.go#L63-L93 rejects PTY on Core, so routing stays by kind.
  Discover (#L225-L263) enumerates every generation in a namespace
  regardless of hash, so same-hash selection and other-hash drain must be
  explicit.
- Q3: agents-plugin-tool/internal/wsdashboard/ensure.go#L232-L242 prepares a
  successor before predecessor shutdown. agents-plugin-tool/internal/holderhub/operations.go#L425-L455
  checks inventories before Shutdown; #L480-L495 rejects live or unacked
  children. Shutdown stops non-exited children
  (agents-plugin-tool/internal/wsholdergo/server.go#L528-L551), so passive
  retirement needs eligibility proof and admission fencing first.
- Q4: agents-plugin-tool/internal/wsholdergo/discovery.go#L53-L88 hashes
  os.Executable's pathname once; bootstrap.go#L57-L65 executes the pathname
  with an expected hash. This alone does not prove running-image identity
  after stable-path replacement. The retained-copy hash check at
  agents-plugin-tool/internal/wsdashboard/running_executable.go#L33-L58
  protects restart evidence; it does not implement Windows rename-aside.

## Prior Decisions

- 1262e6961c (2026-12-12, commit): "Split Part A (cutover timeout chain + dev.py fast reconciliation/diagnostics) as an independent first commit from Part B (82.9s Close bottleneck)" — bearing: constrains
- 21c14c70f7 (2026-12-12, commit): "transient failures keep Core exits unacknowledged until retained output is replayed." — bearing: constrains
- 261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat (2026-12-08, commit): "Preserve version-1 filenames and lenient records for T0 coexistence; unchanged generations retain peer handles and perform zero record opens." — bearing: constrains
- 7456a7d606 (2026-12-03, commit): "Public executable APIs and persisted restart evidence stay unchanged (T0)." — bearing: constrains
- 261202-feat-ws-go-multiplexed-core-holder (2026-12-02, commit): "Keep construction side-effect-free and inject clock, starter, transport and lifecycle hooks so readiness/publication and guarded retirement remain discovery-owned." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/cmd/ws-mcp/, internal/wsholdergo/, internal/wslock/, desktop/electron/ and agents-plugin-wsflow/bin/ws-mcp-launcher.py |
| scope.surface | cross-module | Launcher restart records, holder protocol and lock records cross independently updated consumers |
| scope.new_public_symbol | unknown | No exact new service route or exported coordination symbol is specified |
| scope.new_type_contract | no | Decisions (3729), Q1 and Q2 keep holder record schema 1, protocol 1, per-kind namespaces and the wslock v1 record/Identity unchanged; new coordination types stay internal |
| scope.test_surface | existing | agents-plugin-tool/cmd/ws-mcp/holder_pty_wiring_test.go and holder_pty_generation_test.go |
| complexity.reuse_points | confirmed | wsruntimeupdate.Fetch, holderhub.finalInventory, LaunchExecutable and schema-1 restart evidence |
| complexity.side_effect_risk | high | Shared process lifecycle, OS containment and executable replacement affect live work |
| risk.correctness | high | Queue ownership must not fence sibling jobs or lose payload and transfer results |
| risk.fit | high | Decisions Q1-Q4 carry proof obligations across Windows image identity, holder generations and legacy lock readers |
| risk.test | high | Native Windows image locks and AV acceptance plus mixed-version and crash-window tests are required |
| risk.security_or_contract | high | Authenticated holders and immutable OS identity must preserve T0 across old and new readers |

## Phases

### Phase 1: Deliver the complete three-process runtime and compatible Windows launch path

One integrated behavior slice; the independent consolidation areas do not
justify artificial sequential phases. No partial cleanup deferral is
accepted. Implementation may use multiple commits inside this phase.

- Keep separate Core and PTY holders (3729). Route new work per kind only to
  the same-hash generation (Q2), and leave pipe/PTY behavior, agent/session
  metadata, child IDs, replay fences, exit persistence, terminal
  resize/input and acknowledgement unchanged.
- Add prompt eligibility-based Shutdown of old empty/all-acked generations of
  both kinds.
  Keep live/unacknowledged generations recoverable and observable until safe
  retirement. Verify repeated reloads do not accumulate empty hash generations.
- Remove hosted controller/probe/supervisor self-spawns through internal
  coordination, safe queued-waiter liveness and direct post-Acquire payload
  start. Keep per-job cancellation, fairness, QoS/affinity, containment,
  descendant fencing, remote sync/fetch and cleanup/result semantics.
- Route desktop/plugin startup and holder launches through the same stable
  Windows exe; publish upgrades with rename-aside and retain the current
  hashed compatibility twin and schema-1 restart record. Remove new-path
  daemon-start double-spawn and updater subprocess execution; retain legacy
  command behavior and offline fallback.
- Update focused documentation and tests on contact. Implementation Result
  must enumerate affected readers/writers, final T0 scenarios, process/path
  measurements, warnings, skips and any explicitly outstanding acceptance.

**Verification boundary and acceptance:**

1. Add deterministic, independently runnable tests covering one Core holder
   and one PTY holder serving simultaneous lead/worker/exec/PTY work,
   same-hash selection per kind with other-hash generations receiving no new
   launches, PTY replay/resize/EOF, unacked exits, other-hash Core and pty/
   discovery/drain, empty/all-acked old-generation retirement of both kinds,
   generations kept alive by queued or running locked jobs, incomplete
   inventory/authentication failure and repeated reloads. Keep
   TestHolderPTYDashboardProductionWiring and
   TestHolderPTYDistinctExecutableGenerations passing, extended for the new
   selection and retirement behavior.
2. Test concurrent exec.locked run/hold/probe, queued cancellation, daemon
   death while queued, holder death after admission, PID reuse, stale
   records and descendants surviving payload exit. Assert no target payload
   starts before Acquire and zero ws self-spawns for controller/probe/
   supervisor; prove cancellation never fences sibling jobs, the daemon or
   either holder. Cover the POSIX slot env/nice handoff. Retain the related ticket's fail-closed cleanup and
   payload/transfer-result tests.
3. Exercise both version directions: old launcher reads new restart record
   and valid twin; new launcher handles old records; old CLI desktop paths
   still work; new daemon drains old PTY and Core; old daemon (rollback)
   drains new Core and PTY holders through its existing managers and reads
   retained records without rejecting/corrupting them, and an old daemon
   stopping a queued or running locked job cancels or fences only that job
   (holder unaffected); new reopen recovers retained
   jobs/replay. Test daemon unavailable and missing new service route.
   Use subprocess spies plus actual isolated integration, not filename-only
   assertions or schema-only compatibility claims.
4. On Windows, via local ws/exec.locked, test real running-image locks and
   rename-aside: daemon and holder both alive, concurrent starters/upgrades,
   sharing-denied replacement, failure recovery, rollback, short/long path
   equivalence, liveness/Job Object containment, and Q1's holder-anchored
   per-job Job objects, mixed-build desktop/plugin publishers (a losing
   build never publishes; the daemon restores its own bytes before a holder
   launch), an Electron cold start publishing under the shared lock, a
   winning newer build with a pending handoff (holder launches deferred,
   no downgrade), a crashed/refused/unapproved successor (restore, then
   holder launches resume), and the lock released at the child's identity
   signal while that daemon immediately launches holders (no deadlock).
   Verify both new desktop and plugin launches,
   including Core and PTY holder launches, use the same canonical path
   and never execute the compatibility twin. Preserve one current hashed
   twin; report any temporary rename-aside files and their eventual cleanup.
5. On w5090 via ws/exec.locked(profile: "w5090", sync_mode: "incremental"),
   run the touched subsystem builds and
   "go test -race -count=1 -timeout=60m ./internal/wslock/... ./internal/wslockremote/... ./internal/wsholdergo/... ./internal/holderhub/... ./internal/execjob/... ./internal/wsagent/... ./internal/wsdashboard/... ./internal/wsruntimeupdate/... ./internal/wsrsrc/... ./cmd/ws-mcp/...".
   Use "-timeout=30m" for filtered cmd/ws-mcp race iterations and 60m for
   unfiltered runs. Run fast project-wide compile/vet, plus
   "GOMAXPROCS=2 go test -race -count=5" on changed concurrency targets.
   Run focused Python launcher suites and affected Electron Node tests;
   cross-compile/vet Windows and Darwin paths, which does not replace native
   Windows or macOS acceptance.
6. Prepare frontend/embedded assets in the same remote job when package
   suites require them; include scripts, .github, AGENTS.md, CLAUDE.md,
   ai-docs, agents-plugin-wsflow, .agents and .claude-plugin in sync inputs.
   Raise remote FD limit for full dashboard suites; isolate inherited WS_*
   environment and host credentials per testing/ws-mcp manuals. Routine Go
   tests stay remote; native Win32-only tests use local ws/exec.locked.
7. Trace actual executable creation and process lifetime on a corporate
   Windows/AhnLab baseline during steady work, several concurrent locked
   jobs, startup, scheduled fetch and repeated reload/upgrade. New steady
   runtime is at most daemon + Core holder + PTY holder (Q3); locked work
   never adds another ws-mcp-dashboard process. Record transient legacy-drain/handoff processes
   separately, launch image paths, file-operation counts per action, startup
   and visible latency, and peak/steady memory. Zero new-path hashed/random
   exe execution is required; AV alert absence requires native evidence,
   not Linux process counts. Scheduled fetch must be tested with injected
   timers rather than waiting six hours.
8. The Implementation Result must cite tests proving the Q1-Q4 decisions
   (including the Q1 PID-keyed reader audit) or record the returned
   incompatibility. Run tickets.verify on the populated ticket.
   Report unavailable platform/AV checks explicitly; do not declare final
   topology or T0 release acceptance on untested assumptions.

**Out of scope:** Main's Perf hotfixes, proc-churn scanner/result policy,
new UI, removing compatibility fallbacks, a T3 migration, or changing the
owner's confirmed full-delivery choice.

### Result (5cef2e87b6) - 2026-12-13

- **Landed (`26ae8faed1..5cef2e87b6`, branch `impl/develop/pug-fetal-spiny`):**
  - Holder generations (8c93439971). New pipe work goes only to the Core generation whose binary hash equals the daemon build, and new PTY work only to the matching PTY generation. Kind routing is unchanged. Other-hash generations of either kind are drain/recovery only. Each is Shut down once every inventory page holds only reserved or exited+acked children. Live, pending or unacknowledged children, List/Shutdown/authentication errors, an unknown expected hash and uncertain generations all keep the generation. Retirement reuses the startup executable hash and adds only protocol RPCs: no new file reads, scans, timers or record deletion.
  - Per-job lock anchors: contract 19a47bb187, implementation a3f2b906f8.
    - POSIX: a `/bin/sh` gate session leader runs fixed script source. Argv is passed positionally and validated control lines arrive over a CLOEXEC admission pipe.
    - After Acquire, nice is applied to the gate PID and the slot env lines (`WS_LOCK_SLOT`, `WS_LOCK_SLOTS`, `WS_LOCK_CAPACITY`, `WS_LOCK_EXCLUSIVE`, `WS_LOCK_PRIORITY`) are written to the gate. The gate then `exec`s the payload in place, so the published PID/start/session never change.
    - Linux sets Pdeathsig on a pinned OS thread.
    - Windows follows (3741)=a; see Decisions.
  - Controller runtime (ea6f924c70, 67f7878c2d, 8ef894f7f1, 1559a79816, 5527e4693e, 46e07719a3, 0a32dda7e3).
    - Controller invocation is isolated into an in-process `lockRuntime` with an explicit environment and directory. Transfer helpers carry the runtime environment.
    - Supervisors are replaced by per-job anchors. The legacy `lock-supervisor` subcommand stays for older callers.
    - Exit mapping is unchanged: 125 abort, 127 lookup failure, 126 start failure, 128+N signal.
    - Remote protocol lifetime and hold-stream cleanup are preserved under cancellation and failed containment.
  - Core holder hosts lock controllers (2d12fb0e4d).
    - Pipe-mode `lock`/`lock probe` child specs whose argv[0] is the holder's own build run in process. Queued, running and probe lock jobs therefore add no ws-mcp process. Mismatched builds and PTY or other argv fall through to the native starter unchanged.
    - Each locked job stays a protocol-1 exec child of the Core holder from queue time. Wake, notice and result-trailer lines go to that child's ring.
    - TERM/INT/HUP/QUIT on a queued job cancel it through the queue gate; on an admitted job they fence only that job's domain. KILL fences the registered anchors.
  - Hosted transport (c1395257f4): (3753)=a; see Decisions.
  - Windows canonical executable (9b674ac36b).
    - Daemon, Core holder and PTY holder launches execute `<dir>/bin/ws-mcp-dashboard.exe`. The retained `ws-mcp-dashboard-<sha256[:16]>.exe` twin and the schema-1 `last-running-executable.json` are kept for older launchers and never executed by new paths.
    - Writers and launchers serialize on the share-mode-0 `ws-mcp-dashboard.publish.lock` (lock order: launcher-start.lock, then publisher).
    - Publishing uses rename-aside with rollback and opportunistic aside cleanup.
    - The `WS_EXECUTABLE_IDENTITY <sha>` early identity line is emitted only when an expected hash is passed (`WS_DASHBOARD_EXPECTED_HASH`; holders use `WS_HOLDER_GO_*`). The lock is held only until that line.
    - Before any holder launch the daemon restores its own bytes, or defers while a starter handoff is pending.
  - In-process daemon-start (8d51dc22fe). Opted-in (`WS_MCP_DAEMON_START_SERVE=1`) winners whose own image equals the launch path serve the daemon in process instead of spawning a second process. Without the opt-in, the arguments, outcome JSON, exit codes and detached start are unchanged. Windows job membership falls back to the legacy path unless `WS_MCP_DAEMON_JOB_LIFETIME=1`.
  - Launchers. Electron (263111ba72) and the Python `ws-mcp-launcher.py` (2e0a582129) publish to the canonical path under the shared publisher lock and use the in-process starter protocol. Electron joins the starter lock through its child, because Node cannot take the byte-range lock. Both keep twin/schema-1 evidence and the legacy/offline fallback.
  - Runtime fetch (ae977c60d8).
    - New machine-only route `POST /api/runtime/fetch`: loopback, no Origin, endpoint bearer, bounded body.
    - A daemon-wide gate serializes fetches. The route returns the CLI `--json` Result line with HTTP 200.
    - Electron's scheduled update calls the route. It falls back to `ws-mcp runtime fetch --json` only when the endpoint is absent, changed or unreachable, or returns 404/405; no other failure triggers a second fetch.
    - `mcp.ProtocolVersion` now aliases a new `mcpframe.ProtocolVersion`, which breaks an import cycle; the value is unchanged.
  - Docs (6a4151a6d9): `ai-docs/manuals/ws-mcp.md`, release-compatibility rows 51–55 and the shipped `exec-locked-setup.md` sync_driver row. The shipped text is project-neutral.
  - Review repairs (6624207359, b71dc565ea) and manifest regeneration (5cef2e87b6); see Review and Verification.
- **Decisions:**
  - (3741)=a, option B, the Windows anchor (amends the Q1 Windows bullet). The anchor Identity is a per-job, never-resumed, suspended `%SystemRoot%\System32\cmd.exe` inside a fresh per-job named Job. An unnamed `KILL_ON_JOB_CLOSE` sub-job is nested in that Job and held only by the caller. After Acquire, the payload is created suspended in the sub-job and resumed. Fence and Empty act only on the per-job Job, so neither old nor new reapers can reach the holder. An accidental resume of the anchor exits 125. Proofs (native Windows):
    - `TestWindowsAnchorSuspendedNeverResumedAndAccidentalResume125`
    - `TestWindowsAnchorSubJobKillOnClose`
    - `TestWindowsAnchorCallerDeathKillsDomain`
    - `TestWindowsAnchorPayloadContainmentAndFence`
    - `TestWindowsAnchorQueuedOpenDomainFence`
    - `TestWindowsAnchorNestedDescendantIOCPAndAccounting`
    - `TestWindowsAnchorSubJobBreakawayMirror`
    - `TestWindowsAnchorAbort125`
    - `TestWindowsAnchorLookupFailure127`
    - `TestWindowsAnchorInvalidExecutable126`
  - (3753)=a, R2 `tar_push`. Lock runs hosted by the Core holder always use the tar transport and skip the local rsync capability probe. When another driver is configured they print a notice. Hold/probe keep driver none. CLI `ws-mcp lock` still honors `sync_driver`. The `exec.lock_profiles` schema is unchanged. Proofs: `TestHostedLockForcesTarAndSkipsRsyncProbe`, `TestHostedLockHoldAndProbeSelectNone`.
  - Dashboard metrics. Lock rows whose PID equals a live Go generation record PID (`Hub.SharedProcessPIDs`, an in-memory census) get no per-row CPU/RSS, so lock rows are not each charged the whole holder tree. This is a deliberate display decision: per-job anchor roots would need a new protocol field. Proofs: `TestHolderTraceSharedInfrastructure*`, `TestSharedProcessPIDsUsesGenerationCensus`.
  - F3 repair: the Windows launch candidate is selected and digested once, before publisher ownership and identity retries. A persistent digest cache was rejected as extra lifecycle complexity.
- **Q1–Q4 proofs:**
  - Q1, supervisor-free queue identity.
    - POSIX anchor: `TestAnchorAbort`, `TestAnchorLookupFailure`, `TestAnchorEnvironmentDirArgvStdio`, `TestAnchorPeerFence`, `TestAnchorShellVariables`, `TestAnchorResolver`, `TestAnchorExecutableFormat`.
    - Slot env/nice handoff: `TestAnchorSignalNiceIdentity`.
    - Linux exec in place and caller death: `TestAnchorLinuxImageAndStart`, `TestAnchorLinuxCallerDeath`.
    - Controller and legacy peers: `TestLockControllerUsesAnchorAndLegacyPeer`, `TestLockControllerAnchorRunsWithoutExecutable`, `TestLockAnchorBridge*`, `TestLockRuntime*`.
    - In-holder control: `TestInProcessCoreHolderGatePIDSlotsAndTrailer`, `TestInProcessCoreHolderTERMKILLSOnlyTarget` (cancellation never fences siblings, the daemon or either holder), `TestInProcessCoreHolderHostedStopQueued`, `TestInProcessCoreHolderProbeUnreachableTrailer`, `TestInProcessCoreHolderNativeFallbackMismatch`.
    - Zero self-spawns: `TestInProcessCoreHolderLinuxChildrenDoNotStartWsMCP` and `TestInProcessCoreHolderWindowsToolhelpChildren` assert no ws-mcp child process.
    - **PID-keyed reader audit:**
      - Under (3741)=a, each Windows lock record carries its own anchor PID/start, so no two records share the holder PID.
      - wslock `inspect`, Acquire cancellation and explicit Fence require Fence plus Empty. `Lease.Release` requires Empty. `reap.go` delegates to `inspect`. Old Fence waits for Identity.PID exit and old reapers act on Dead only.
      - `cmd/ws-mcp/lock.go` and `lock_remote_hold.go` fence before joining or releasing. The wslockremote Empty calls are fetch filters, not domain assumptions.
      - Hosted rows live in the daemon `exec-jobs.db`. `Store.Abort`, `reconcile` and `cancelProcess` read only the legacy worktree `state.sqlite`. Hosted stop routes by `gc-`/`gp-` child ID through `Hub.Stop` → `Client.Stop`. `KillTree` callers pass freshly started cmd PIDs.
      - All of these are unchanged from base, so a rolled-back daemon never kills by the holder PID either.
      - No incompatibility was found, so nothing was returned to the owner.
  - Q2, per-kind same-hash selection:
    - `TestOtherHashRetirementInventory`, `TestOtherHashRetirementAfterAck`, `TestOtherHashRetirementPreservesUncertaintyAndCurrent`, `TestOtherHashRepeatedReloadCensus`, `TestOtherHashAdmissionRetirementBarrier`, `TestOtherHashInventoryErrorKeepsAuthenticatedClient`, `TestOtherHashDelayedSocketCloseHasNoGhost`.
    - Extended: `TestHolderPTYDistinctExecutableGenerations` (real executable generations, with old Core/PTY live-child retention, then prompt cleanup) and `TestHolderPTYDashboardProductionWiring`.
  - Q3, steady state is daemon + Core holder + PTY holder.
    - Locked work adds no ws-mcp-dashboard process: `TestInProcessCoreHolderLinuxChildrenDoNotStartWsMCP`, `TestInProcessCoreHolderWindowsToolhelpChildren`.
    - `TestCanonicalDaemonAndBothHolderImages` (native Windows): the daemon and both holders run the canonical image.
    - Daemon-start adds no second process: `TestDaemonServeLifecycle`, where the cold-start PID equals the serving daemon.
    - Native cold starts by Python and by Electron, in isolated caches, each left exactly one canonical-image daemon (QueryFullProcessImageName plus OS census). Repeated attach kept the same PID.
    - Scheduled fetch now runs inside the daemon: `TestRuntimeFetch*`, `TestRuntimeFetchServiceMatchesCLIJSON`, and the Electron runtime-manager tests with an injected schedule.
  - Q4, identity bound through the launch:
    - `TestPublisherLockHelper`, `TestPublisherExclusionCloseAndProcessDeath`, `TestCanonicalRenameAsideRunningImageAndCleanup`, `TestCanonicalRenameAsideRollbackAndShortPath`, `TestCanonicalIdentityWaitCancellationReleasesPublisher`.
    - `TestCanonicalHolderRestoreDeferDecision`, `TestCanonicalHolderRestoreAndPendingStarter`, `TestCanonicalCacheGCKeepsPublisherAndAsides`, `TestCanonicalLaunchDigestReads`.
    - `TestIdentity*`, `TestHolderIdentity*`, `TestDaemonServeInheritedStarterLock`.
    - Node↔Go publisher-lock exclusion was proven both ways through a FileStream share-0 open.
- **Affected readers and writers:**
  - Unchanged, readers and writers alike: holder protocol-1 records under `holders-go/` and `holders-go/pty/`; the wslock v1 record, filename and Identity; the schema-1 `last-running-executable.json` and the hashed twin; the `exec.lock_profiles` schema; runtime fetch staged artifacts and Result JSON.
  - Writes onto existing data: in-holder lock rows (existing `exec-jobs.db`); new-path canonical writers (Go, Python and Electron) on the canonical exe.
  - New coordination files: `ws-mcp-dashboard.publish.lock` and rename-aside siblings, pinned by cache GC.
  - New internal env opt-ins (`WS_MCP_DAEMON_START_SERVE`, `WS_DASHBOARD_EXPECTED_HASH`, `WS_MCP_LAUNCHER_START_LOCK_HELD`, `WS_HOLDER_GO_*`). Older runtimes ignore them.
  - The new loopback route `POST /api/runtime/fetch` is exempt from Origin checks; daemon curl policy is `false`.
- **T0 scenarios** (release-compatibility rows 51–55, all T0):
  - Row 51: an older launcher after a new Windows daemon, via the schema-1 record and retained twin.
  - Row 52: new launchers against an older daemon. The opt-ins are ignored and the legacy outcome is accepted.
  - Row 53: an older or newer daemon draining Core/PTY generations, plus other-hash retirement.
  - Row 54: hosted tar versus CLI `sync_driver`.
  - Row 55: runtime fetch skew. An older desktop keeps using the CLI. A new desktop falls back on a missing route or an unreachable daemon.
- **Review** (lite: `code-review-lite` ×2 plus `code-review-performance:medium`, fresh read-only reviewers):
  - Important F1: on Windows, a non-PE payload returned controller code 3 instead of 126. Fixed in 6624207359: `PayloadStartError` with a single diagnostic, and Wait reports 126. Tests: `TestWindowsAnchorInvalidExecutable126`, `TestLockAnchorInvalidExecutable126`.
  - Important F2: the POSIX `/bin/sh` ENOEXEC fallback ran no-shebang or empty files as shell scripts.
    - Fixed in 6624207359. A 4-byte header check covers `#!`, ELF on Linux and Mach-O on Darwin; anything else sends the gate a new `X` line, which exits 126.
    - b71dc565ea lets an unreadable header (execute-only binary) fall through to the kernel. Test: `TestAnchorExecutableFormat`, including `execute-only`.
  - Important F3 (performance): a Windows detached start digested the candidate twice. Fixed in 6624207359: one digest for cold start and for prepared upgrade (`TestCanonicalLaunchDigestReads`, count=5).
  - The second lite reviewer found nothing. Both lite reviewers reported partial coverage.
  - Worker sweep: no exported Go symbol was removed, and `lock-supervisor` is retained.
- **Verification:**
  - w5090, after repair, at b71dc565ea:
    - Frontend build OK (0 warning lines) and asset `--check` OK. `go build ./...` OK. `go vet` on linux/windows/darwin over wslock, wsdashboard and cmd/ws-mcp reported 0 lines.
    - `-race -count=1` passed for wslock (44.0s), for wsdashboard `Canonical|Publisher|Stage|Launch|RunningExecutable|RuntimeFetch` (11.9s) and for cmd/ws-mcp `Lock|Anchor|InProcess|HostedLock|DaemonServe` (525.6s).
    - `GOMAXPROCS=2 -race -count=5` over `TestAnchorExecutableFormat|TestAnchorLookupFailure|TestAnchorAbort` passed with 0 skips. The `execute-only` subtest passed 5/5 as a non-root uid.
    - wsrsrc failed `TestShippedManifestUpToDate` and `TestValidateRealTree` because 6a4151a6d9 had left the shipped rsrc manifest stale. After regeneration (5cef2e87b6) both pass under `-race`.
  - w5090, at 5cef2e87b6: `-race -count=1 -timeout=60m ./internal/wsrsrc/... ./internal/execjob/... ./internal/wsruntimeupdate/... ./internal/wsagent/...`. wsrsrc (191.3s), execjob (65.8s) and wsruntimeupdate (1.7s) pass. wsagent fails only `TestCommonCodeHasNoHarnessNameBranch` (`internal/wsagent/spawn_live.go`: "pi:" occurs 5 times, allowlist 4). That failure is pre-existing: this branch changes no file under `internal/wsagent`, and `spawn_live.go` is outside this ticket's scope.
  - w5090, before repair, at 6a4151a6d9:
    - Frontend build and asset generation OK. `go build ./...` OK. `go vet` on linux/windows/darwin reported 0 lines.
    - `-race -count=1` passed for wslock (40.8s), wslockremote (101.8s), wsholdergo (124.8s), holderhub (10.0s), wsexecidentity (3.1s), mcpframe and mcp/toolgen.
    - `GOMAXPROCS=2 -race -count=5` passed for holderhub, wsexecidentity, wsholdergo identity/ensure, the wslock anchors and the wslockremote sync runtime.
    - Python wsflow: 233 OK, 6 skipped. Python wsholder: 73 OK, 2 skipped.
  - w5090 `go test -race -count=1 -timeout=60m ./cmd/ws-mcp/...` (1169s): everything passes except:
    - `TestAgentMCPHostedWorkerDescriptorThroughProxy` ("listed 63 tools, want 3"), pre-existing: it fails identically on a full base 26ae8faed1 tree;
    - `TestRemoteClaimConcurrentIncrementalPromotion`, the known process-table churn flake tracked by `261212-bug-wslock-domain-proc-churn-and-payload-result-isolation`. Run alone with `-race -count=3` it passes (35.8s).
    - Stress `GOMAXPROCS=2 -race -count=5` over DaemonServe, HostedLock, InProcess, RuntimeFetchService, LockRuntime, LockAnchor, LockController and HolderPTY passes (649.8s).
  - w5090 `go test -race -count=1 -timeout=60m ./internal/wsdashboard/...` (2004s): everything passes except:
    - `TestAuditCaptureKeepsUpDuringALongSearch` and `TestAuditSessionSeenDoesNotPreloadRings`, pre-existing: identical failures on base;
    - `TestFSWatchAtomicSaveAndDelete`, a load flake that passes alone on HEAD and on base;
    - `TestScriptLineStartMetadata` (source map 580062 > 450000), environment only. It fails only in the synced workspace and passes on a fresh HEAD export with an identical asset file list; no frontend input changed.
    - Stress `GOMAXPROCS=2 -race -count=5` over Canonical, Publisher, RuntimeFetch, HolderTraceShared, DaemonCurlAccessExempt, LauncherStarterSingleFlight, EnsureDesktopStart, EnsureElectron and DesktopGated passes.
  - w5090 `internal/mcp`: only `TestToolCatalogTiersAndBudget` fails (full lead catalog 30011 > 30000 bytes). This is pre-existing: the result is identical with the base versions of every changed package overlaid, and deterministic over 4 runs.
  - The ticket's combined race command was run as the separate package jobs above. `./internal/execjob/...`, `./internal/wsagent/...` and `./internal/wsruntimeupdate/...` were covered by the 5cef2e87b6 job; this branch changed no files in them.
  - Native Windows, local `ws/exec.locked`:
    - wsdashboard `Canonical|Publisher|RenameAside` passes (31.7s). `GOMAXPROCS=2 -count=5` publisher, cancellation and restore/defer pass (19.3s).
    - `^TestDaemonServe` passes (60.1s) with 1 skip: the runner job denies breakaway, so the uncontained Toolhelp census did not run.
    - `TestWindowsAnchor*` and `TestLockAnchor*` pass. `TestCanonicalLaunchDigestReads` count=5 passes.
    - Windows Python: 240 OK, 4 opt-in skips.
    - Electron daemon tests: 83 pass, 1 opt-in Chromium skip. Runtime-fetch focused tests: 93 pass.
    - Full desktop `npm test` at 5cef2e87b6: 688 tests, 668 pass, 19 skip, 1 fail, 0 warning lines. The failure is the pre-existing `update-portable` rollback test's temp-directory cleanup EPERM; that test and its dependencies are unchanged from base.
  - Warnings: 0 Go build/vet warnings and 0 Python warnings. One pre-existing npm install-scripts notice for esbuild appears during remote asset setup.
- **Outstanding acceptance:**
  - No corporate Windows/AhnLab trace was taken (acceptance item 7): per-action file-operation counts, startup and visible latency, and peak/steady memory are unmeasured. No AV alert-absence claim is made.
  - macOS native acceptance was not run. Darwin is covered by cross-compile and vet only.
  - Rollback was never exercised with a real base-build binary. That covers an old daemon draining new holders and stopping a hosted queued job, and an old launcher executing the retained twin. The rollback direction rests on the unchanged wire, record and Identity readers listed above, legacy-peer tests and in-holder Stop tests, not on old-binary integration.
  - Rename-aside files are cleaned opportunistically at later publish or startup. Files still mapped or locked (by AV or a running image) are retained and logged. No count was measured on a corporate host.
- **Known limitations:**
  - Only the main controller goroutine in the Core holder is panic-recovered. A panic in a controller helper goroutine would crash the holder.
  - On Linux hosts with any binfmt_misc handler registered, a no-shebang text or empty payload keeps the shell fallback instead of exit 126.
  - When a live daemon runs a readable but different canonical build, launchers treat it as another build and Go arbitration decides.
  - Electron cannot hold the byte-range `launcher-start.lock`; its Go child joins it.
  - An upgrade with a live daemon and a differing canonical build uses one transient starter.

---
title: "ws/exec.locked Wave 2a — 호스트별 N-슬롯 · WS_LOCK_SLOT · OS QoS · user 우선순위 · JobObject breakaway opt-out"
related:
  261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui: Wave 1 foundation (done)
  261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune: Wave 2b follow-up (remote hold, ControlTransport/SyncDriver, exec.probe CPU circuit, prune)
  261205-research-exec-resource-governor-and-remote-sys-lock: origin research
  261204-feat-daemon-review-patrol-two-stage-escalation: shared heavy-command concurrency governance
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 713dec7d45a01ec3
sage-review-completeness-reviewed: 713dec7d45a01ec3
completed: 2026-12-08
---

# `ws/exec.locked` Wave 2a: Per-Host N-Slots, `WS_LOCK_SLOT`, OS QoS, `user` Priority & Windows `job_breakaway` Opt-Out

## Background

Wave 1 (`261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui`) shipped the shared-nothing folder-queue lock engine (`internal/wslock`), the `ws/exec.locked` MCP tool and `ws-mcp lock` CLI, single-SSH-session remote offload, and the bottom-right `#locks-trigger` 12h timeline modal. However, four intentional Wave 1 restrictions still block parallel throughput and real-world downstream workflows:

1. **Single-slot clamp (`max_concurrent: 1`):** `wslock.Profile.Effective` (`agents-plugin-tool/internal/wslock/profile.go:49-71`) hard-clamps every lane to `1` slot, preventing configured multi-slot hosts from running concurrent builds or exposing `WS_LOCK_SLOT` to downstream scripts.
2. **No OS responsiveness / QoS protection:** Locked workloads run at default OS priority (`Normal` / `nice 0`) without hybrid P-core confinement or Windows 11 EcoQoS opt-out, risking desktop UI starvation under heavy local builds.
3. **No explicit front-of-queue priority:** Interactive/owner-triggered runs (`user` priority, equivalent to `D:/sys_lock.ps1:688-700`) wait behind a deep automated worker queue.
4. **No opt-in `BREAKAWAY_OK` escape for sandboxed/GPU helpers:** Wave 1 enforces `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` with zero breakaway (`agents-plugin-tool/internal/wslock/domain_windows.go:793-795`), blocking Chromium/Playwright SwiftShader WebGL2 child processes that require `CREATE_BREAKAWAY_FROM_JOB`.

Per owner decisions `(2827)=a`, `(2829)=a`, `(2885)=a`, and `(2888)=a`, Wave 2 is split into two tickets so Wave 2a ships these four capabilities first and unblocks downstream workspaces (`PipelineDevProj`, `libhbs`, `InspectTGV`, `HW_MGMT`, `DocumentTable`, `Autolabel_TGV`) immediately, while remote `hold`, `ControlTransport`/`SyncDriver`, `ws/exec.probe`, and remote auto-`prune` follow in Wave 2b (`261208-feat-ws-exec-locked-wave2b-remote-hold-sync-probe-and-prune`).

## Prior Decisions

Settled Wave 1 invariants from `261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui` preserved without weakening:

- **R1–R7 / G1–G6 Folder-Queue Protocol (`agents-plugin-tool/internal/wslock/lock.go`):**
  - OS-anchored lock root (`passwd` `/.ws/locks` on Unix; `FOLDERID_LocalAppData\ws\locks` on Windows), atomic `.tmp/` publication (`FileRenameInformationEx` / `os.Rename`), 0-open steady-state polling, no auto-kill of live unresponsive holders (only OS-proven dead peers are reaped via G3), and `Fence(ctx)` + `Empty()` proof before `Lease.Release()`.
  - Note: Phase 3's opt-in `job_breakaway: true` supersedes Wave 1 `(2688)=a`'s rejected alternative **on an explicit opt-in basis only**; the default remains strict no-breakaway preserving R3 / `(2688)=a`.
- **Timeout `124` & Guaranteed `fetch_paths` (`cmd/ws-mcp/lock.go`, `lock_remote_controller.go`, `internal/wslock/outcome.go`):**
  - Enforced payload deadline exiting `124` with `lock_outcome: "timeout"` and stderr result trailer `ws-mcp lock[<domain>]: outcome=<o> exit=<n>`.
- **SQLite Execution History (`agents-plugin-tool/internal/wslockhistory/store.go`):**
  - Type 4 held SQLite WAL store (`exec-lock-history.db`, `user_version = 1`), RAM-only `Snapshot()` reads, 2,000-entry / 48 h cap.
- **v4 12h Timeline Modal & `#locks-trigger` (`agents-plugin-tool/internal/wsdashboard/lock_view.go`, `assets/dashboard-locks*.{js,css}`):**
  - Data-driven `hosts[].slots` rendering, `WsHoldConfirm` 1.5 s hold-to-fence, live-only `session_address`.

## Decisions

- **`(2827)=a` — Wave 2 Common-Core Parity Upgrades:**
  - Wave 2a builds directly on Wave 1 (`261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui`) to ship multi-slot concurrency and OS QoS protection.

- **`(2829)=a` (amended by `(2888)=a`) — Explicit Werkschaft Core Boundary & Promoted Wave 2a Capabilities:**
  - Project-specific pre-flight guards, `subst` drive mappings, Visual Studio/MSBuild setup scripts, `_System/<proj>` junctions, 16 GB RAM conditional slot-2 promotion, and standalone tray apps remain **outside Werkschaft Core** (provided by downstream scripts, `env`, and declarative profiles).
  - Per `(2888)=a`, explicit `user` front-of-queue priority (`--priority user` / `priority: "user"`) and opt-in Windows `job_breakaway` (`--job-breakaway` / `job_breakaway: true` / profile `job_breakaway`) are promoted into Core Wave 2a.
  - **Rejected:** Hardcoding project-specific build/environment helpers or conditional RAM slot promotion into `wslock`/`execjob`/`ws/exec.locked`.

- **`(2885)=a` — Windows Creation-Time Paired QoS (`BELOW_NORMAL` + P-Core Affinity + EcoQoS Opt-Out):**
  - On hybrid Windows CPUs (detected via two-pass `GetSystemCpuSetInformation` parsing `SYSTEM_CPU_SET_INFORMATION` `Type == 0` `EfficiencyClass` spread, matching `D:/sys_lock.ps1:494-526`), automatically enable **both** `BELOW_NORMAL_PRIORITY_CLASS` (process creation flag + `JOB_OBJECT_LIMIT_PRIORITY_CLASS`) and P-core affinity (`JOB_OBJECT_LIMIT_AFFINITY` with `EfficiencyClass == maxEff`), plus `SetProcessInformation(ProcessPowerThrottling)` EcoQoS opt-out (`ControlMask = EXECUTION_SPEED`, `StateMask = 0`, matching `D:/sys_lock.ps1:551-557`) so Windows 11 does not demote `BELOW_NORMAL` threads onto E-cores. Because `ProcessPowerThrottling` is not inherited across `CreateProcess`, pair supervisor creation-time opt-out with a JobObject I/O Completion Port (`JobObjectAssociateCompletionPortInformation` on `JOB_OBJECT_MSG_NEW_PROCESS`) that opts out every descendant spawned inside the job.
  - Unified fail-open ladder matching `D:/sys_lock.ps1:533-547` and `(2885)=a`:
    - (a) If P-core affinity is unavailable (non-hybrid CPU, multi-processor-group `Group != 0` or `>=64` logical processors, `cpu_affinity: "all"`, or `SetInformationJobObject` error), drop `JOB_OBJECT_LIMIT_AFFINITY` only while retaining `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` + `BELOW_NORMAL_PRIORITY_CLASS` + IOCP EcoQoS opt-out, emitting a `lock_notice` (silent on homogeneous non-hybrid CPUs or explicit `cpu_affinity: "all"`).
    - (b) If `ProcessPowerThrottling` or IOCP attachment fails (e.g., older Windows build or restricted handle access), fail open with a `lock_notice` while retaining `KILL_ON_JOB_CLOSE` + `BELOW_NORMAL` + P-core affinity.
    - **Never** drop `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` on any QoS fallback.
  - Allow explicit operator opt-out via `cpu_affinity: "all"` in `~/.werkschaft/sys_lock_profile.json` (`"auto"` default; `"p_cores"` forces attempt + notice if unavailable).
  - **Rejected:** Silent affinity/QoS API errors without `lock_notice`; dropping `KILL_ON_JOB_CLOSE` on QoS fallback; applying `BELOW_NORMAL` on a hybrid CPU without attempting paired P-core affinity and descendant EcoQoS opt-out.

- **`(2888)=a` — 2-Ticket Split & Wave 2a Technical Contract:**
  - Wave 2a ships (1) Per-host N-slots (`max_concurrent`) + `WS_LOCK_SLOT` + `--exclusive`, (2) Windows/Unix OS QoS (`BELOW_NORMAL` + P-core + EcoQoS opt-out on Windows; `nice 10` on Unix/Linux/macOS), (3) `user` front-of-queue priority, and (4) opt-in Windows `JOB_OBJECT_LIMIT_BREAKAWAY_OK` compatibility.
  - **Rejected:** Waiting for Wave 2b (`hold`, `ControlTransport`/`SyncDriver`, `ws/exec.probe`, `prune`) before shipping Wave 2a.

- **Compatibility Tiers (source-verified per `ai-docs/manuals/release-compatibility.md`) — Zero T3 Boundaries:**
  - **T0 (transparent) on `wslock` filenames (`internal/wslock/lock.go:92-113`):**
    Filename format `v1_<boot>_<ticket:020d>_<uuid>_<gen:020d>_<phase>` is **unchanged**. `user` priority uses **ticket-band partitioning** within the existing 20-digit `uint64` ticket (`normalTicketBase = 1_000_000_000_000`: `user` allocates `1..normalTicketBase-1`, `normal` allocates `>= normalTicketBase`, plus JSON `"priority": "user"|"normal"`). Wave 1 `entry.less` (`lock.go:89-91`) naturally orders `user` ahead of `normal` without modifying filename syntax. Mixed-version ticket behavior: a Wave 1 binary allocates `maxAll + 1` (`lock.go:515-524`); if a Wave 1 waiter enters an empty or user-only lane before any Wave 2a `normal` waiter is present, it receives a low ticket `< normalTicketBase` and behaves like `user` priority ahead of later Wave 2a `normal` waiters (and ahead of later `user` waiters that arrive after it). Once any Wave 2a `normal` waiter is present (`>= normalTicketBase`), subsequent Wave 1 waiters compute `maxAll + 1 >= normalTicketBase` and yield to `user` waiters. Safe (T0), never deadlocks or corrupts.
  - **T0 (transparent) on `wslock` JSON record (`internal/wslock/lock.go:80-83`):**
    Add Wave 2a fields (`capacity`, `priority`, `exclusive` **always serialized / non-`omitempty`** on every Wave 2a `waiting` and `held` record so a Wave 2a record is never byte-identical to a legacy Wave 1 `{version: 1, identity}` record; `slot` and `slots` `omitempty` on `waiting`, populated on `held`). Wave 1 `loadPeer` (`lock.go:265-266`) decodes via `json.NewDecoder(f).Decode(&r)` without `DisallowUnknownFields()`, so Wave 1 controllers ignore new fields and `Acquire` (`lock.go:572-573`) blocks while any `held` record exists. Conversely, Wave 2a detects any record lacking `capacity` as a legacy Wave 1 peer: a legacy `held` peer occupies all `0..N-1` slots (exclusive), and a legacy `waiting` peer counts as `aheadDemand += N` so Wave 2a waiters drain the lane to 0 and never starve a Wave 1 waiter.
  - **T0 (transparent) on `~/.werkschaft/sys_lock_profile.json` (`internal/wslock/profile.go:12-19,33-45`):**
    `wslock.LaneProfile` adds optional fields (`cpu_affinity`, `nice`, `job_breakaway`) beside existing `max_concurrent`. Wave 1 `LoadProfile` (`profile.go:41`) uses `json.Unmarshal` and ignores unknown fields. `exec.lock_profiles` (`internal/wslockremote/profile.go:18-29,47,79`, where `ValidateProfilesJSON` uses `DisallowUnknownFields()`) is intentionally **not modified** in Wave 2a; target-host `sys_lock_profile.json` remains the single SoT for both local and remote `lock-remote-worker` capacity and QoS.
  - **T0 (transparent) on `ws/exec.locked`, `ws-mcp lock`, and `wslockremote.ControlStart`:**
    Add optional `exclusive?: boolean`, `priority?: "normal" | "user"`, and `job_breakaway?: boolean` to `toolsot/02_execution.d.ts:149-183` (+ `tools_generated.go`), `cmd/ws-mcp/lock.go:34-106`, and `wslockremote.Control` (`internal/wslockremote/control.go:25-63`, which already ignores unknown JSON fields per `control.go:22-24`). `lock-remote-worker` (`cmd/ws-mcp/lock_remote_worker.go:85`) advertises `"wave2a_options"` in `ControlHello.Features`. If a caller explicitly passes non-default Wave 2a options (`exclusive: true`, `priority: "user"`, `job_breakaway: true`) to an older remote worker lacking `"wave2a_options"`, the controller fails clearly with an upgrade hint (`cmd/ws-mcp/lock_remote_controller.go:514-516` pattern) instead of silently dropping options.
  - **T0 (API) / T1 (display-degraded on old UI multi-slot) on `/api/locks` & `exec-lock-history.db`:**
    `/api/locks` (`internal/wsdashboard/lock_view.go:17-86`) and `wslockhistory.Entry` (`internal/wslockhistory/store.go:36-57`, `user_version = 1` JSON column) add optional `capacity`, `slot_index`, `slots`, `exclusive`, and `priority` fields. Older API readers ignore them (T0); older UI views display multiple concurrent holders on one lane row without data loss (T1).

## Constraints

### Applicable `AGENTS.md` Implementation Conventions

| paths | manual |
|---|---|
| `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
| `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |
| `agents-plugin-tool/internal/mcp/` | `ai-docs/manuals/ws-mcp.md` |
| `agents-plugin-tool/internal/wsdashboard/assets/` | `ai-docs/manuals/dashboard-style.md` |
| `agents-plugin-tool/internal/wsdashboard/assets/` | `ai-docs/manuals/live-ui-workflow.md` |

### Domain Constraints

- **Shipped-surface boundary (`ai-docs/manuals/shipped-surface-boundary.md`):** Zero devenv-only hostnames (`w5090`), scripts (`D:/sys_lock.ps1`), or downstream project names (`PipelineDevProj`, etc.) in shipped code, tool schemas, CLI help, notices, or UI text.
- **Performance (`ai-docs/manuals/performance.md`):** Steady-state `wslock` polling with unchanged directory state MUST remain **0 file opens**; peer JSON re-reads occur ONLY when `e.generation` changes (`waiting -> held` or `held -> waiting`), reusing held `p.domain` handles and `p.suspicion` state when `Identity` matches. Dashboard `GET /api/locks` and `/rail/events` remain RAM-only.
- **Testing (`ai-docs/manuals/testing.md`):** Use event-driven synchronization or `wstestutil.Wait`/`WaitFor` in Go tests; zero raw `time.Sleep` or sub-second `time.After` (`TestTestwaitRatchet`).
- **Windows Safety (`(2688)=a` + `(2885)=a`):** Default Windows `createNamedJob` MUST NOT set `JOB_OBJECT_LIMIT_BREAKAWAY_OK` or `SILENT_BREAKAWAY_OK`; `SILENT_BREAKAWAY_OK` is NEVER set even under opt-in `job_breakaway: true`, and `lock-supervisor` itself ALWAYS strips `CREATE_BREAKAWAY_FROM_JOB` (`domain_windows.go:949`). `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` MUST never be dropped on QoS fallback.
- **Dashboard & i18n (`ai-docs/manuals/dashboard-style.md`):** New badges and multi-slot track rows in `dashboard-locks.css` / `dashboard-locks-view.js` use borderless Material tonal `--wb-*` tokens, `tabular-nums`, and zero `1px solid` row/button outlines; add all new `js.lk.*` keys across all 11 locale files in `agents-plugin-tool/internal/wsi18n/tables/*.json`. (Note: `dashboard-locks*.js` and `dashboard-exec-hud.js` are plain JS modules; `exec.lock_profiles` / `config_registry.go` is untouched in Wave 2a.)

## Prior Art

- Wave 1 implementation: `261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui`
- Windows P-core + EcoQoS + `user` front-of-queue reference: `D:/sys_lock.ps1:494-557,603-642,688-700,853-859`

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `internal/wslock/{lock,profile,snapshot,supervisor,domain*}.go`, `qos_windows.go`, `cmd/ws-mcp/lock*.go`, `internal/wslockremote/{control,start}.go`, `internal/execjob/hosted_{lock,types,launch}.go`, `internal/mcp/{toolsot/02_execution.d.ts,server_exec_locked.go}`, `internal/wslockview/`, `internal/wsdashboard/`, `internal/wsi18n/tables/*.json` |
| scope.surface | cross-module | `wslock` protocol/QoS/Job -> `cmd/ws-mcp` CLI & remote worker -> `wslockremote` control -> `execjob` -> `mcp` `exec.locked` -> `wslockview` + `wsdashboard` + `wsi18n` |
| scope.new_public_symbol | yes | `wslock.MaxLaneSlots`, `wslock.AcquireOptions`, `wslock.StartDomainOptions`, `wslock.PriorityNormal`/`PriorityUser`, `wslock.CPUAffinity*`, `wslock.StartGate.OpenWithEnv`, `wslock.Attempt` slot/priority fields, `execjob.LockSpec` options |
| scope.new_type_contract | yes | Additive `record` slot/priority JSON fields (T0), `LaneProfile` QoS/breakaway fields (T0), `ControlStart` + `"wave2a_options"` feature (T0), `exec.locked` optional args (T0), `/api/locks` slot fields (T0/T1) |
| scope.test_surface | new-files | New `internal/wslock/qos_windows.go`, `qos_windows_test.go`, `model_check_slots_test.go` plus updates to `lock_test.go`, `lane_profile_test.go`, `domain_windows_test.go`, `cmd/ws-mcp/lock*_test.go`, `internal/mcp/`, `internal/wslockview/`, `internal/wsdashboard/` |
| complexity.reuse_points | confirmed | Extends `wslock.Lock`, `StartGate`, `createNamedJob`, `LaneProfile.Effective`, `ControlHello.Features`, `Hosted.lockedArgv`, `Projector`, `locksView`, and `dashboard-locks-view.js` |
| complexity.side_effect_risk | high | Modifies multi-contender lock admission/rollback, Windows Job Object limits & process priority/affinity, `StartGate` env injection, and remote `ControlStart` validation |
| risk.correctness | high | Concurrent slot collision rollback, `--exclusive` anti-starvation, `user` ticket-band non-preemption, Windows `GetSystemCpuSetInformation` parsing, `BREAKAWAY_OK` `Empty()` soundness |
| risk.fit | low | All Wave 1 extension seams (`LaneProfile`, `StartGate`, `Control`, `LockSpec`, `Projector`, `locksView`) verified in current checkout |
| risk.test | high | Needs `K=2, N=4` BFS model check, `-race` multi-slot filesystem tests, `w5090` Linux tests, `GOOS=windows go vet`, real-Windows QoS/breakaway tests, `go generate ./internal/mcp`, 11-locale `wsi18n`, and Chromium lock modal test |
| risk.security_or_contract | high | Opt-in `JOB_OBJECT_LIMIT_BREAKAWAY_OK` vs default R3 no-breakaway invariant, `user` non-preemption, and T0 cross-version exclusion between Wave 1 and Wave 2a binaries |

## Phases

### Phase 1: Per-Host N-Slots (`max_concurrent`), `--exclusive`, `WS_LOCK_SLOT` Handshake, `user` Priority Ticket-Band & BFS Model Check

Implement multi-slot folder-queue acquisition, slot-aware peer caching, `user` ticket-band priority, `--exclusive` anti-starvation, `WS_LOCK_SLOT` injection across `StartGate`, and exhaustive BFS model verification.

**Scope:**
1. **`wslock.LaneProfile` N-Slot Configuration (`internal/wslock/profile.go`, `lane_profile_test.go`):**
   - Define `const MaxLaneSlots = 64` (matching 64-bit `uint64` slot bitmasks with zero heap allocations).
   - Lift the Wave 1 `max_concurrent = 1` clamp in `Profile.Effective(lane)` (`profile.go:49-71`):
     - Return `maxConcurrent = 1` when omitted/0; if `< 0`, clamp to `1` and return a `lock_notice` (`"wslock: lane %q max_concurrent=%d is invalid; clamping to 1"`).
     - If `> MaxLaneSlots` (`64`), clamp to `64` and return a `lock_notice` (`"wslock: lane %q max_concurrent=%d exceeds cap %d; clamping to %d"`).
     - Keep a `EffectiveConfig` / `EffectiveLane(lane)` helper returning `{MaxConcurrent, CPUAffinity, Nice, JobBreakaway}` + aggregated `notice`, removing the `"Wave 1 uses max_concurrent=1"` notice while retaining the reserved-control notice when `len(entry.MaxCores) != 0` or `len(entry.Priority) != 0`.
   - Update `TestProfileWaveOne` in `internal/wslock/lane_profile_test.go:83-119`.
2. **Protocol Record, Generation-Keyed `loadPeer`, & `user` Ticket-Band (`internal/wslock/lock.go`, `snapshot.go`):**
   - Extend `record` (`lock.go:80-83`) with Wave 2a fields:
     `Capacity int` (`json:"capacity"`), `Priority string` (`json:"priority"`), `Exclusive bool` (`json:"exclusive"`) **always serialized (no `omitempty`)** on every Wave 2a `waiting` and `held` record so Wave 2a records are never byte-identical to legacy Wave 1 `{version: 1, identity}` records; plus `Slot int` (`json:"slot,omitempty"`) and `Slots []int` (`json:"slots,omitempty"`) populated on `held` records.
   - Extend `peer` (`lock.go:73-79`) with cached `generation uint64`, `phase string`, and `slotMeta` (`legacy bool`, `slot`, `slots`, `exclusive`, `priority`, `capacity`), where `legacy = (r.Capacity <= 0)` identifies an unmarked Wave 1 record.
   - Update `loadPeer(e entry)` (`lock.go:252-285`):
     - If `p := l.peers[e.id]; p != nil && p.generation == e.generation`, return `p, nil` immediately (**0 file opens** at steady state).
     - When `p == nil` or `p.generation != e.generation` (e.g., `waiting -> held` or `held -> waiting` transition), open and decode `e.name` to refresh `p.slotMeta`, `p.generation = e.generation`, `p.phase = e.phase`, while reusing existing `p.domain` and `p.suspicion` when `r.Identity == p.identity` (holding OS handles open per `performance.md` Rule 4).
     - **ENOENT rename-race preservation:** When refreshing an already-cached peer `p` whose `generation` or `phase` changed, if `openReadFile` returns `os.IsNotExist(err)` (the peer raced an atomic rename between `ReadDir` and `Open`), **keep the existing cached `peer` entry** (preserving its held `p.domain` handle, `p.suspicion`, and prior `slotMeta`) without calling `discardPeer`, returning `p, nil` so `Acquire` and `Snapshot` never drop a live peer mid-rename; the next directory scan reads the new generation.
   - Add `AcquireWithOptions(ctx context.Context, d Domain, opts AcquireOptions) (*Lease, error)` (keeping `Acquire(ctx, d)` delegating with zero-value `AcquireOptions`):
     `AcquireOptions{Capacity int, Exclusive bool, Priority string}` (`Priority`: `"normal"` or `"user"`).
   - Implement **ticket-band partitioning** (`const normalTicketBase uint64 = 1_000_000_000_000`):
     - `Priority == "user"`: scan `entries` for `maxTicket < normalTicketBase`; allocate `ticket = maxUser + 1` (falling back to `maxAll + 1` only if `maxUser + 1 == normalTicketBase`).
     - `Priority == "normal"` (default): allocate `ticket = max(maxAll, normalTicketBase-1) + 1`.
     - Never preempt any `held` record; `entry.less` (`lock.go:89-91`) naturally orders `user` ahead of `normal` and preserves FIFO within each band. (Note mixed-version Wave 1 behavior documented in `## Decisions`: Wave 1 allocates `maxAll + 1`, so an early Wave 1 waiter in a `normal`-empty lane receives `< normalTicketBase`, while any Wave 1 waiter arriving after a Wave 2a `normal` waiter receives `>= normalTicketBase` and yields to `user`.)
3. **N-Slot Admission, `--exclusive`, & Contention Rollback (`internal/wslock/lock.go`, `snapshot.go`):**
   - Each contender normalizes its own configured capacity `N := max(1, min(opts.Capacity, MaxLaneSlots))` from `sys_lock_profile.json` (for `Exclusive == true`, attempt requests all `0..N-1` slots).
   - On each `Acquire` poll iteration (`lock.go:549-634`):
     - Build `heldMask uint64` and `heldCount int` across all live/non-reaped `other.phase != "waiting"` peers:
       - If `p.slotMeta.Legacy` (unmarked Wave 1 `held` record) OR `p.slotMeta.Exclusive`: set full mask `heldMask |= (uint64(1) << N) - 1` and `heldCount = N`.
       - Else if `len(p.slotMeta.Slots) > 0`: **single capacity-shrink contract** — count every active `held` slot index `s` in `p.slotMeta.Slots` conservatively as `1` occupied slot toward `heldCount` (including any out-of-range slot `s >= N` from a previously higher capacity — NEVER fold via `s % N`), and for `0 <= s < N` also set bit `1 << uint(s)` in `heldMask`. Shrinking capacity therefore drains existing holders until `heldCount + aheadDemand < N` before admitting new contenders.
       - Else (stale cached `waiting` metadata: `!p.slotMeta.Legacy`, `!p.slotMeta.Exclusive`, `len(p.slotMeta.Slots) == 0` after a refresh `ENOENT`): count it conservatively as `1` occupied slot toward `heldCount` for this scan (without assuming which slot index it claimed) and block tentative `held` gate progression until its concrete `Slots` are loaded on a subsequent scan.
     - Compute `aheadDemand int` across all non-suspected `other.phase == "waiting"` peers with `other.less(a.entry)`:
       - Add `N` if `p.slotMeta.Legacy` (unmarked Wave 1 waiter) OR `p.slotMeta.Exclusive`, else `1`. Counting Wave 1 waiters as `N` ensures Wave 2a waiters drain the lane to 0 and never starve a Wave 1 waiter.
     - **Admission check (while `waiting`):**
       - If `Exclusive`: admit to tentative `held` ONLY when `heldCount == 0 && aheadDemand == 0`, claiming `Slots = [0..N-1]`, `Slot = 0`.
       - If normal 1-slot: admit to tentative `held` when `heldCount + aheadDemand < N`, claiming lowest free slot `s` in `0..N-1` (`(heldMask & (1 << s)) == 0`).
     - **Gate conflict resolution & Darwin extra scan (while `held`):**
       - A tentative `held` contender may proceed past the gate ONLY when, across ALL live `other.phase != "waiting"` peers regardless of ticket order, there is **zero slot-index overlap** with `a.slots` AND total claimed slots (`len(a.slots) + heldCount`, where legacy/exclusive peers count `N`) `<= N`. ANY conflict blocks progression; if any conflicting `held` peer satisfies `other.less(a.entry)`, withdraw (`a.publish("waiting")`), clearing `a.slots = nil` and incrementing `generation`.
       - On Darwin's extra verification scan (`lock.go:598-608`), call `l.loadPeer(other)` (refreshing peer metadata rather than inspecting bare `l.list()` entries without slot data) for every `other.phase != "waiting"` peer observed on the extra scan, and mark `clean = false` on any slot overlap, total `> N`, or legacy/exclusive peer.
   - Surface `Slot int`, `Slots []int`, `Exclusive bool`, `Priority string`, `Capacity int` on `wslock.Attempt` and `wslock.Snapshot` (`internal/wslock/snapshot.go:10-78`).
4. **`WS_LOCK_SLOT` & `nice` Handshake via `StartGate` (`internal/wslock/supervisor.go`, `cmd/ws-mcp/lock.go`):**
   - Extend `StartGate` (`supervisor.go:19-88`) with `OpenWithPayload(payload StartGatePayload) error` where `StartGatePayload` carries `Env map[string]string` and `Nice *int` (keep `Open()` and `OpenWithEnv(extra)` delegating cleanly).
   - Wire protocol: write `'G'` followed by optional JSON `{"env":{...},"nice":<int>}` and close `g.parent`; `SupervisorMain` (`supervisor.go:117-126`) reads bounded payload (`io.LimitReader(gate, 16<<10)`) to EOF, verifies leading `'G'`, decodes optional payload, applies `Nice` (Phase 2 §3) before spawning, and merges `Env` into `cmd.Env` right before `cmd.Start()` (works identically for local `lock-supervisor` and remote `lock-remote-worker` -> `lock-remote-payload`). If the payload after `'G'` exceeds the `16 KiB` bound or fails JSON decoding, `SupervisorMain` exits with code `125` (`supervisorAbortExit`) without starting the payload (never silently launching without `WS_LOCK_SLOT*` or resolved `nice`).
   - In `runLockControllerCore` (`cmd/ws-mcp/lock.go:363`), pass resolved `Nice` plus `WS_LOCK_SLOT=<first_slot>`, `WS_LOCK_SLOTS=<comma-joined slots>`, `WS_LOCK_CAPACITY=<N>`, `WS_LOCK_EXCLUSIVE=<1|0>`, and `WS_LOCK_PRIORITY=<normal|user>` via `gate.OpenWithPayload(...)`.
5. **BFS Model Check & Concurrent / Mixed-Version Tests (`internal/wslock/model_check_slots_test.go`, `lock_test.go`):**
   - Add standalone stdlib-only exhaustive BFS model checker covering `K=2, N=4` and `K=3, N=3` with mixed `normal` + `--exclusive` + `user` priority + **legacy Wave 1 `held` peer AND legacy Wave 1 `waiting` peer** + stale-refresh `ENOENT` `held` metadata + G1–G4 crash/orphan recovery, asserting: at most `N` active critical slots, zero slot-index overlap, zero critical overlap with an active `--exclusive` or legacy holder, and starvation-freedom for `--exclusive` and legacy Wave 1 waiters.
   - Add real filesystem tests (`lock_test.go`) verifying `N=3` parallel execution, capacity-shrink draining (`s >= N` counted as 1 slot), `--exclusive` draining & blocking, `user` jump-ahead without preempting `held`, generation-change `ENOENT` peer preservation, `WS_LOCK_SLOT` env propagation, 0-open steady-state polling (`CountFileIO().Opens`), and **mixed-version Wave 1 + Wave 2a acceptance tests** in all acquisition orders (legacy Wave 1 waiter first + Wave 2a behind it, legacy Wave 1 holder first + Wave 2a behind it, Wave 2a `normal` first + legacy Wave 1 waiter + Wave 2a `user` waiter).

### Result (fc8b2c824) - 2026-12-08

- Landed bounded lane capacities, slot-aware admission and rollback, exclusive draining, user ticket bands, legacy-peer exclusion, generation-preserving caches, and the bounded start-gate environment/nice handoff. Exhaustive models cover concurrent normal/exclusive/user/legacy roles, stale metadata, crashes, fencing, and negative controls for overlap and starvation.
- Native NTFS acceptance at `cd6f54bcb`: `bash D:/sys_lock.sh run wave2a-ntfs-acl 15 -- go test -count=1 -v ./internal/wslock -run '^Test(WindowsDeletePendingMapsToNotExistWhileRealACLDeniedStaysPermission|WindowsPOSIXRemoveUnlinksWithOpenReaderAndFallback|(MultiSlot|StartGate|Supervisor).*)$'` passed 26 checks (13 top-level), zero failures/skips, in 17.864 s (`exec_sessions-pedigree-robin`). Ten unchanged N=3 snapshots measured `opens=0 reads=0`; concurrent admission, capacity shrink, exclusive/user ordering, mixed versions, generation refresh, and StartGate passed. CIM found zero lingering `wslock.test.exe` processes after the run and again after the remote gate.
- Late native corrections in `b3ea435c7` distinguish delete-pending NTSTATUS from real permission denial and use POSIX unlink with classic unsupported-operation fallback. `cd6f54bcb` repairs only the ACL fixture: installed deny ACEs are read back as parent `FILE_DELETE_CHILD=0x40` and file `DELETE|FILE_READ_DATA=0x10001`; a traversable parent and raw `STATUS_ACCESS_DENIED` prove the production delete-open branch is exercised. Production permission handling was retained.
- Final remote `GOOS=windows go vet ./internal/wslock/...` and `go test -race -count=1 -v ./internal/wslock/...` passed at `cd6f54bcb`: 245 checks (90 top-level), zero failures/skips; race suite 40.807 s (`exec_paparazzi-blaspheme-monorail`, full output read). Both used the required sys-lock wrappers, with remote sync inside admission.
- Decisions: preserve the v1 filename/record compatibility contract; withdraw on conflicting lower-ticket claims, as the model's pinned-holder negative control demonstrates livelock under withdrawal for unrelated holders. `ca5df291e` fixes the concurrent fixture's release ordering without changing admission semantics. Omitted: none within this phase.

### Phase 2: OS Responsiveness / QoS Protection (Windows Paired QoS + Unix `nice`)

Protect interactive desktop and shared remote-host responsiveness during heavy locked runs without breaking `Fence(ctx)` or `Empty()`.

**Scope:**
1. **Windows Hybrid P-Core Detector & PowerThrottling (`internal/wslock/qos_windows.go`, `qos_windows_test.go`):**
   - Implement `DetectPCoreMask() (mask uintptr, hybrid bool, reason string)` using `GetSystemCpuSetInformation` (`kernel32.dll`) matching `D:/sys_lock.ps1:494-526`:
     - Parse `SYSTEM_CPU_SET_INFORMATION` (`Size@0`, `Type@4` (`0 == CpuSet`), `Group@12` (`uint16`), `LogicalProcessorIndex@14` (`uint8`), `EfficiencyClass@18` (`uint8`)).
     - Extract a pure `parsePCoreCpuSetBuffer(buf []byte) (mask uint64, hybrid bool, reason string)` helper (testable cross-platform on Linux/macOS/Windows without syscalls!) covering: synthetic Intel hybrid (`EfficiencyClass` spread -> P-core bitmask), homogeneous CPU (`maxEff == minEff` -> `mask=0, hybrid=false, reason=""`), multi-group (`Group != 0`) or `lp >= 64` -> fail-open (`mask=0, reason="multi-group or >64 logical CPUs..."`), and truncated/malformed buffers.
   - Implement `disableEcoQoS(proc windows.Handle) error` calling `SetProcessInformation(..., ProcessPowerThrottling (4), {Version: 1, ControlMask: 1 (EXECUTION_SPEED), StateMask: 0})` (`D:/sys_lock.ps1:551-557`), failing open with a notice on older Windows builds or errors.
2. **Windows Job, IOCP Descendant EcoQoS Opt-Out & Supervisor Creation-Time Paired QoS (`internal/wslock/domain_windows.go`, `qos_windows.go`, `profile.go`, `supervisor.go`):**
   - Extend `LaneProfile` (`profile.go:12-16`) with `CPUAffinity string` (`"auto"` | `"p_cores"` | `"all"`, `json:"cpu_affinity,omitempty"`). Validate in `EffectiveLane` (invalid value clamps to `"auto"` with a `lock_notice`).
   - Add `StartDomainWithOptions(cmd *exec.Cmd, id string, opts StartDomainOptions) (Domain, string, error)` (returning `(domain, notice, err)` while keeping `StartDomain(cmd, id)` delegating with defaults):
     - On Windows `startDomain` (`domain_windows.go:929-1012`):
       - Add `windows.BELOW_NORMAL_PRIORITY_CLASS` (`0x4000`) to `sysAttr.CreationFlags` (`domain_windows.go:950`).
       - Add `windows.PROCESS_SET_INFORMATION` to `procAccess` (`domain_windows.go:959-963`) so `disableEcoQoS(procHandle)` succeeds on the suspended supervisor before `resumeSuspendedProcess`.
       - In `createNamedJob` (`domain_windows.go:793-805`): set `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | JOB_OBJECT_LIMIT_PRIORITY_CLASS` with `PriorityClass = windows.BELOW_NORMAL_PRIORITY_CLASS`, plus `JOB_OBJECT_LIMIT_AFFINITY` (`Affinity = pCoreMask`) when `CPUAffinity != "all"` and `pCoreMask != 0`.
       - **Descendant EcoQoS opt-out via JobObject IOCP:** Because `SetProcessInformation(ProcessPowerThrottling)` is NOT inherited by child processes (`msbuild -> cl.exe`, `ninja -> cc`), attach a Windows I/O Completion Port (`CreateIoCompletionPort` + `SetInformationJobObject(..., JobObjectAssociateCompletionPortInformation, ...)`) to the named JobObject at creation time and run a lightweight event-driven IOCP goroutine (zero polling; cleanly unblocked and closed on `windowsDomain.Close()` / `Fence(ctx)` teardown). On each `JOB_OBJECT_MSG_NEW_PROCESS` (`msg == 6`), open the new child PID (`OpenProcess(windows.PROCESS_SET_INFORMATION, false, pid)`) and call `disableEcoQoS` (ignoring `ERROR_INVALID_PARAMETER` for short-lived exited children; emitting a one-time `lock_notice` if IOCP attachment or `SetProcessInformation` fails).
       - Unified fail-open fallback ladder on `SetInformationJobObject` error (`D:/sys_lock.ps1:543-546`): retry without `AFFINITY` (emitting `lock_notice`), then without `PRIORITY_CLASS` (emitting `lock_notice`), **never** dropping `KILL_ON_JOB_CLOSE`.
3. **Unix / Remote `nice` Adjustment (`internal/wslock/profile.go`, `domain_unix.go`, `domain_linux.go`, `domain_darwin.go`, `supervisor.go`):**
   - Extend `LaneProfile` (`profile.go:12-16`) with `Nice *int` (`json:"nice,omitempty"`):
     - `nil` -> default `10`; `0` -> disable nice adjustment; `< 0` or `> 19` -> clamp to `0..19` with `lock_notice`.
   - Controller passes the resolved `nice` value to the separate `lock-supervisor` process inside the `StartGate` JSON handoff payload (`{"env":{...},"nice":<int>}`).
   - Isolate reading the current process nice behind an OS-specific helper (`currentProcessNice()` in `domain_linux.go` vs `domain_darwin.go`): on Linux, `x/sys/unix.Getpriority(unix.PRIO_PROCESS, 0)` returns kernel-biased `20 - nice` (`zsyscall_linux.go:973-975`), so convert `currentNice = 20 - raw` on Linux, whereas Darwin returns signed `nice` directly.
   - In `SupervisorMain` (`supervisor.go:105-149`), on `darwin || linux` when `targetNice > 0`: call `runtime.LockOSThread()` (with `defer runtime.UnlockOSThread()`) spanning `currentProcessNice()` -> `unix.Setpriority(unix.PRIO_PROCESS, 0, targetNice)` (only when `targetNice > currentNice`) -> `cmd.Start()` (refactoring `cmd.Run()` into `cmd.Start()` + `cmd.Wait()` so thread-local Linux `setpriority` is deterministically inherited by the child), failing open on `EPERM`/`EACCES` with a `lock_notice`. Applies uniformly to local Unix and remote Linux (`lock-remote-worker` -> `lock-supervisor` -> `lock-remote-payload`).
   - Add unit tests verifying `parsePCoreCpuSetBuffer` fixtures, Linux `20 - raw` `currentProcessNice` conversion, Windows `BELOW_NORMAL` + Job affinity/priority + supervisor & grandchild IOCP EcoQoS opt-out on real Windows, and Unix `nice 10` inheritance without breaking `Fence(ctx)` / `Empty()`.

### Result (fc8b2c824) - 2026-12-08

- Landed creation-time BELOW_NORMAL, hybrid P-core detection and Job affinity, supervisor and descendant EcoQoS opt-out through JobObject IOCP, and bounded fallback notices. KILL_ON_JOB_CLOSE remains present throughout fallback. Unix nice is inherited by starting the payload on the thread that applies priority.
- Prior native acceptance passed real Windows QoS/P-core, grandchild IOCP, asynchronous notice, and fallback checks, as recorded at checkpoint `b3ea435c7`. The focused core race gate passed 5,925 checks with zero failures (15 baseline helper/platform/opt-in skips); parser, nice, and model targets passed. The final narrow wslock race and Windows cross-vet gate described in Phase 1 also passed, including Linux nice conversion/inheritance and domain fencing.
- Decisions: retain fail-open QoS notices while preserving containment; keep homogeneous CPUs and explicit all-core opt-out quiet. Omitted: no additional native QoS rerun during the ACL-only continuation; those covered inputs are unchanged. The accepted live opt-in breakaway environment limitation is recorded under Phase 3.

### Phase 3: Windows `job_breakaway` Opt-Out & CLI / MCP / Remote `ControlStart` Plumbing

Expose `exclusive`, `priority`, and `job_breakaway` across `wslock`, `ws-mcp lock`, `wslockremote`, `execjob`, and `ws/exec.locked` with strict default containment preserved.

**Scope:**
1. **Windows `JOB_OBJECT_LIMIT_BREAKAWAY_OK` Opt-Out (`internal/wslock/domain_windows.go`, `profile.go`, `domain_windows_test.go`):**
   - Extend `LaneProfile` (`profile.go:12-16`) with `JobBreakaway bool` (`json:"job_breakaway,omitempty"`).
   - Keep default `createNamedJob` strictly `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` **without** `BREAKAWAY_OK` or `SILENT_BREAKAWAY_OK` (`(2688)=a` / R3).
   - When `effectiveBreakaway := profile.JobBreakaway || call.JobBreakaway` is `true`:
     - Add `windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK` (`0x800`) to `LimitFlags` in `createNamedJob` (NEVER `JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK`).
     - Continue stripping `windows.CREATE_BREAKAWAY_FROM_JOB` from `lock-supervisor` itself (`domain_windows.go:949`) so the supervisor and all in-job descendants remain bound to `Fence(ctx)` / `Empty()`.
     - **Explicit broken-away child boundary:** When `job_breakaway: true` is active, timeout `124`, `Fence(ctx)`, and `Release()` neither wait for nor terminate child processes that broke away from `Global\wslock-<id>` (the slot is released once the in-job supervisor and all in-job descendants exit).
     - Emit a deterministic `lock_notice` (`"wslock: job_breakaway enabled for this run; broken-away child helpers are outside JobObject Empty() accounting"`).
   - Add Windows integration test (`domain_windows_test.go`) spawning a child with `CREATE_BREAKAWAY_FROM_JOB`: inspect/handle the ambient parent job context first (skip with a clear diagnostic or run inside a freshly created breakaway-enabled test parent job if the outer runner/terminal job forbids `JOB_OBJECT_LIMIT_BREAKAWAY_OK`, preventing false negatives); verify `CREATE_BREAKAWAY_FROM_JOB` fails with `ERROR_ACCESS_DENIED` under default mode, succeeds under `job_breakaway: true`, and `Fence(ctx)` still terminates the in-job parent cleanly within budget.
2. **CLI & Remote Worker Protocol (`cmd/ws-mcp/lock.go`, `lock_remote_controller.go`, `lock_remote_controller_options.go`, `lock_remote_worker.go`, `internal/wslockremote/control.go`, `start.go`):**
   - `cmd/ws-mcp/lock.go`: add `--exclusive` (`bool`), `--priority` (`"normal"|"user"`, default `"normal"`), and `--job-breakaway` (`bool`) flags to `lockMain`; validate `--priority`; propagate into `lockControllerOptions`, `wslock.AcquireOptions`, and `StartDomainOptions`; ensure `runLockControllerCore` combines notices (`LoadProfile`, `EffectiveLane`, QoS/breakaway `StartDomainWithOptions`) into `diagnostic` and `newLockWakes`.
   - `internal/wslockremote/control.go` & `start.go`: add optional `Priority string`, `Exclusive bool`, `JobBreakaway bool` (`omitempty`) to `Control`; validate `Priority` (`"" | "normal" | "user"`) in `ValidateStart`.
   - `cmd/ws-mcp/lock_remote_worker.go`: advertise `"wave2a_options"` in `ControlHello.Features` (`lock_remote_worker.go:85`); pass `start.Exclusive`, `start.Priority`, `start.JobBreakaway` into `lockControllerOptions`.
   - `cmd/ws-mcp/lock_remote_controller_options.go` & `cmd/ws-mcp/lock_remote_controller.go`: populate `ControlStart` with `Exclusive`, `Priority`, `JobBreakaway`; on `ControlHello` (`lock_remote_controller.go:514-516`), if any non-default Wave 2a option (`Exclusive`, `Priority == "user"`, `JobBreakaway`) is set and `!slices.Contains(m.Features, "wave2a_options")`, fail clearly with an upgrade message rather than silently ignoring caller options.
3. **Hosted `execjob` & `ws/exec.locked` MCP Tool (`internal/execjob/hosted_{lock,types,launch}.go`, `internal/mcp/toolsot/02_execution.d.ts`, `server_exec_locked.go`):**
   - Extend `execjob.LockSpec`, `execjob.LockMeta`, `HostedJobRow`, and `hostedHolderSession` with `Exclusive bool`, `Priority string`, `JobBreakaway bool`; propagate `--exclusive`, `--priority`, `--job-breakaway` in `lockedArgv` (`hosted_lock.go:127-169`).
   - Update `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts:149-183` (`ws.exec.locked`) with:
     - `exclusive?: boolean` (`Claim all slots in the lane exclusively.`)
     - `priority?: "normal" | "user"` (`Queue priority; "user" queues ahead of normal waiters without preempting active holders.`)
     - `job_breakaway?: boolean` (`Windows only: allow descendants to use CREATE_BREAKAWAY_FROM_JOB (e.g. Chromium/SwiftShader).`)
   - Run `go generate ./internal/mcp` (`tools_generated.go` + golden checks) and validate `exclusive`, `priority`, and `job_breakaway` strictly in `lockedLaunchSpec` (`server_exec_locked.go:20-102`). Format non-default `priority`/`exclusive`/`job_breakaway` cleanly in `formatHostedLock` (`server_exec_locked.go:105-135`).
4. **Phase 3 Behavioral Acceptance Tests (`cmd/ws-mcp/lock*_test.go`, `internal/mcp/`, `internal/execjob/`):**
   - Reject invalid `--priority` CLI flags and invalid MCP argument types/enum values at the validation boundary before domain creation or launch.
   - Verify older remote `lock-remote-worker` (omitting `"wave2a_options"` in `ControlHello.Features`) succeeds normally on default options (`exclusive: false, priority: "normal", job_breakaway: false`) and fails fast BEFORE remote `ControlStart` with an upgrade error when any non-default Wave 2a option is requested.
   - Verify end-to-end hosted `ws/exec.locked` -> `lockedArgv` -> `ws-mcp lock` -> `lock-remote-controller` -> `lock-remote-worker` forwarding of `exclusive`, `priority`, `job_breakaway`, and `lock_notice` propagation.

### Result (dc0a24847) - 2026-12-08

- Landed strict CLI/MCP validation and forwarding of exclusive, priority, and job_breakaway through hosted jobs, remote controls, and wakes. Older workers accept defaults and reject non-default Wave 2a requests before start unless they advertise `wave2a_options`. Explicit breakaway sets BREAKAWAY_OK only; the supervisor remains contained and SILENT_BREAKAWAY_OK is never set.
- Prior targeted CLI/hosted/MCP/remote forwarding and old-worker gates passed; consolidated focused core race evidence is `.tests/wave2a-focused-race.jsonl` (5,925 pass, zero fail, 15 baseline skips). Tool generation/check, schema goldens, Windows vet, and wslock/execjob test compilation passed at `ca5df291e`. Incoming `b84208040` `exec.locked` `@dev_only` is preserved by merge `354afd2b9` and the schema fixture update. This continuation changed only a wslock test, so no schema inputs changed or regeneration was needed.
- Broad independent lite review `d1a0a1db-01-findings.md` had zero Critical/Important findings. Its minor remote-profile-only breakaway metadata finding was fixed in `a23c96ca0` with effective-config propagation and regression coverage. Fresh late-NTFS lite review `25e17b5e-01-findings.md` had zero findings of any severity; both complete artifacts were read.
- Omitted: one earlier live opt-in breakaway subtest could not run because the mandatory sys_lock wrapper's ambient JobObject denies CREATE_BREAKAWAY_FROM_JOB. The lead explicitly accepted this environment exception and deferred an outside-job live check until after landing; no claim of live opt-in success is made. Defaults, limit flags, notices, and in-job fencing were verified. Decisions: retain this accepted verification boundary without weakening containment or bypassing sys_lock.

### Phase 4: Multi-Slot Dashboard Lock View, Priority/Exclusive Badges & 11-Locale i18n

Expose slot capacity, slot assignments, `user` priority, and `exclusive` badges across `wslockview`, `wsdashboard`, and all 11 `wsi18n` locale tables while preserving Wave 1's compact single-slot layout when `capacity == 1`.

**Scope:**
1. **Lock View Projection & Timeline Payload (`internal/wslockview/{projector,remote,details}.go`, `internal/wsdashboard/{lock_view,lock_wake,lock_wake_route,lock_history,exec_hud}.go`, `internal/wslockhistory/store.go`):**
   - Propagate `Capacity`, `Slot`, `Slots`, `Exclusive`, `Priority` through `wslockview.Details` / `Attempt` / `Lane` / `RemoteAttempt` / `RemoteProfile`, `wsdashboard.LockWakeBody`, `wslockhistory.Entry`, and `execJobView`.
   - Keep `Projector.Watch()` and `GET /api/locks` completely RAM-only (`performance.md`).
   - In `locksView` (`internal/wsdashboard/lock_view.go:119-306`):
     - Track per-`(host, lane)` effective `capacity` (from live snapshot / remote snapshot / active items, defaulting to `1`).
     - When `capacity == 1` (and `len(activeInLane) <= 1`), emit the exact Wave 1 `lockSlotView{Key: lane, Lane: lane, Capacity: 1}` row.
     - When `capacity > 1`, emit `capacity` slot tracks `{Key: fmt.Sprintf("%s#%d", lane, i), Lane: lane, SlotIndex: i, Capacity: capacity}` (with human label e.g. `lane · #0`), and populate `slot_index` / `slots` / `exclusive` / `priority` on `lockTimelineItem` so concurrent holders render on separate non-overlapping slot tracks while `--exclusive` attempts span/tag across the lane's slots.
2. **Timeline Modal UI, Exec HUD & Styling (`internal/wsdashboard/assets/dashboard-locks.js`, `dashboard-locks-view.js`, `dashboard-locks.css`, `dashboard-exec-hud.js`):**
   - Update `lkHostGroup` (`dashboard-locks-view.js:218-235`) to group/render multi-slot lanes cleanly (`capacity > 1` shows slot tracks `#0..#(N-1)` without overlapping bars; `capacity == 1` stays identical to Wave 1).
   - Render compact `user` priority badge on `priority === "user"` running bars, queue popover rows (`lkQRender`), and inspector; render `exclusive` badge on `exclusive === true` items (and visual span/marker across the lane's slot tracks).
   - Surface `notice` (including QoS fallback or `job_breakaway` notice) in tooltip/inspector (`lkTipShow`, `lkRenderInspector`).
   - Follow `ai-docs/manuals/dashboard-style.md`: borderless Material tonal `--wb-*` tokens, `color-mix()` washes, `tabular-nums`, zero `1px solid` outlines on rows/badges, dark & light contrast.
3. **11-Locale i18n Parity (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
   - Add all new `js.lk.*` keys (e.g., `js.lk.prio.user`, `js.lk.exclusive`, `js.lk.slot.cap`, `js.lk.breakaway`) across all 11 locale files (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).

### Result (67f917917) - 2026-12-08

- Landed capacity/slot/priority/exclusive projection through live, remote, history, and HUD paths; distinct per-slot tracks with compact single-slot parity; queue/inspector badges and notices; and all eleven locale tables. Snapshot/API reads stay RAM-only. Invalid historical slot indices are discarded rather than fabricated; effective remote-profile breakaway metadata is retained by `a23c96ca0`.
- Prior targeted projection/history/locale and Chromium light/dark desktop/mobile timeline acceptance passed, including twelve Node helper tests. Frontend verification passed 2,748 tests. Final current-source dashboard race gate `.tests/wave2a-dashboard-final.jsonl` passed 67 tests with zero failures/skips; the retained JSONL summary was rechecked during closure.
- Verification boundary: `TestExecHUDBrowser`, `TestExecHUDReviewBrowser`, and `TestSettingsAndEmptyRootBrowser` were excluded after the same failures reproduced with incoming `f961b3293` assets in the recorded A/B baseline check. They were reported to the lead for the next repair cycle; this phase does not claim the unrelated full dashboard suite is clean. Broad lite review had zero Critical/Important findings and its only minor finding was repaired.
- Decisions: keep classic JS in the existing module seams and use borderless tonal tokens with additive T0/T1 display fields. Omitted: no linked approved visual reference was supplied for Wave 2a, so a reference comparison was not required; no frontend/dashboard rerun during this wslock-only continuation.

## Execution Checkpoint - 2026-12-08

Implementation spans all four phases on `impl/develop/never-bless-cacti`; incoming `develop` `f961b3293` was merged with the `exec.locked` `@dev_only` gate preserved. Independent lite review artifact `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@5ed38275/review-paths/d1a0a1db-01-findings.md` reported zero Critical/Important findings; its minor remote-profile-only breakaway metadata finding was fixed in `a23c96ca`. No phase Result or ticket closure is claimed yet.

- Focused remote recursive core `-race` gate passed 5,925 tests with zero failures and 15 baseline helper/platform/opt-in skips (`.tests/wave2a-focused-race.jsonl`). Meaningful Wave 2a and dev-only targets passed without skips. Frontend tests passed 2,748 tests; schema generation/check, Windows vet, and Windows wslock/execjob test compilation passed at `ca5df291`.
- Current-source targeted dashboard `-race` gate passed 67 tests with zero failures/skips (`.tests/wave2a-dashboard-final.jsonl`). A/B replacement with incoming `f961b3293` assets reproduced the same unrelated `TestExecHUDBrowser` (320px aggregate), `TestExecHUDReviewBrowser` (hidden aggregate), and `TestSettingsAndEmptyRootBrowser` (de@601 footer overlap) failures. Those three selectors were excluded from that clean targeted gate and reported to the lead for the next repair cycle.
- Native QoS/P-core/grandchild IOCP/async notice/fallback checks passed. One opt-in live breakaway subtest skipped because the mandatory sys_lock wrapper ambient JobObject denies CREATE_BREAKAWAY_FROM_JOB; the lead explicitly accepted this environment exception and deferred the outside-job live check until after landing.
- Native NTFS testing exposed classic delete-pending names returning AccessDenied. The checkpoint adds exact NTSTATUS classification and POSIX unlink with classic fallback, plus sharing-aware fixture reads and post-Fence cleanup race handling. The latest native run passed every multi-slot test, delete-pending ENOENT classification, POSIX unlink with held reader, and fallback checks; unchanged snapshots still measured zero opens/reads.
- **Blocked, next: retry:** `TestWindowsDeletePendingMapsToNotExistWhileRealACLDeniedStaysPermission/real_acl_denial_stays_permission_error` failed twice: `removeFile unexpectedly succeeded on ACL-denied file`, followed by cleanup ENOENT. The second attempt added a parent deny ACE using SDDL `DC`; the retry must inspect the actual decoded access mask and distinguish SDDL directory-service rights from FILE_DELETE_CHILD (`0x40`) before changing the fixture or implementation. No third same-cause attempt was made. Failing command: `bash D:/sys_lock.sh run wave2a-ntfs 15 -- go test -count=1 -v ./internal/wslock -run '^Test(WindowsDeletePendingMapsToNotExistWhileRealACLDeniedStaysPermission|WindowsPOSIXRemoveUnlinksWithOpenReaderAndFallback|MultiSlot.*)$'` (exec `exec_flatbed-prevent-panhandle`, exit 1).
- A final CIM process query after the failed native run found zero lingering `wslock.test.exe` processes. The late NTFS checkpoint still needs its narrow remote cross-vet/race gate after the ACL regression is resolved.

## Completion - 2026-12-08

The checkpoint's ACL fixture blocker is resolved by `cd6f54bcb`; native and narrow remote gates above passed and the late NTFS delta received clean independent lite review. Review artifacts: `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@5ed38275/review-paths/d1a0a1db-01-findings.md` and `C:/Users/user/.cache/ws@kang-sw-devenv/proj/de04b4ac@5ed38275/review-paths/25e17b5e-01-findings.md`.

All four phases are complete under the explicit all-phase continuation request. The implementation branch `impl/develop/never-bless-cacti` and worktree `D:/Workspace/Repos/.ws-worktrees/devenv/atlantic-refurbish-envoy` are retained for the lead; merge, push, worktree release, and live daemon replacement were not performed. The remaining disclosed items are the already accepted outside-job breakaway check and the unrelated dashboard baseline defects above. Broader verification evidence was reused where covered source inputs remained unchanged; this final documentation-only update requires ticket validation and diff checks.

Ticket validation returned `OK: true` with no findings and a Sage freshness advisory from the recorded digest. Removing only execution checkpoints, Results, and this completion record reproduces the approved `b08da4a39` ready-ticket bytes exactly: Decisions, Constraints, Route Facts, phase plans, and verification requirements are unchanged. No design/completeness rerun is warranted for the appended execution evidence.

## Verification

- **Linux / Remote `w5090` Go Unit & `-race` Suites (per project `remote-build-w5090` / `w5090-worker-verification-policy` notes, from `agents-plugin-tool/`):**
  - `go test -race -count=1 ./internal/wslock ./internal/wslockremote ./internal/wslockview ./internal/wslockhistory ./internal/execjob ./internal/mcp ./internal/wsdashboard ./internal/wsi18n ./cmd/ws-mcp`
  - `go test -count=1 -run 'TestModelCheck|TestTestwaitRatchet|TestPCore|TestNice|TestWave2a' ./internal/wslock ./internal/wstestutil ./internal/mcp ./cmd/ws-mcp`
- **MCP Toolgen Drift & Windows Cross-Compile Vet (from `agents-plugin-tool/`):**
  - `go generate ./internal/mcp && git diff --exit-code internal/mcp/tools_generated.go`
  - `GOOS=windows go vet ./...`
- **Real-Windows Verification (per `ai-docs/manuals/testing.md` & `(2885)=a`):**
  - Targeted `go test -count=1 -v ./internal/wslock -run 'TestPCore|TestWindowsDomain|TestBreakaway|TestMultiSlot|TestEcoQoS'` on native Windows verifying `BELOW_NORMAL_PRIORITY_CLASS`, hybrid P-core `JOB_OBJECT_LIMIT_AFFINITY`, supervisor + grandchild IOCP EcoQoS opt-out, default `CREATE_BREAKAWAY_FROM_JOB` denial vs `job_breakaway: true` allowance (ambient-job-aware) + `Fence(ctx)` cleanup, and NTFS N-slot + mixed-version contention.
- **Dashboard Lock Modal Browser E2E:**
  - Playwright Chromium test against `wsdashboard` verifying multi-slot non-overlapping slot rows (`capacity > 1`), `capacity == 1` compact parity, `user` priority & `exclusive` badges in timeline + queue popover + inspector, and `wsi18n` 11-locale parity.

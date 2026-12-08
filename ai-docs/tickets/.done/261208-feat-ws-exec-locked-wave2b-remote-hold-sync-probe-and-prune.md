---
title: "ws/exec.locked Wave 2b — 원격 hold · ControlTransport/SyncDriver · exec.probe CPU 서킷 · 격리 prune"
blocked-by:
  - 261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat
related:
  261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui: Wave 1 foundation (done)
  261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat: Wave 2a prerequisite (done; per-host N-slots, OS QoS, user priority, job_breakaway; landed in 5880f35c2 on develop)
  261205-research-exec-resource-governor-and-remote-sys-lock: origin research
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 229bb90443503464
sage-review-completeness-reviewed: 229bb90443503464
completed: 2026-12-09
---

# `ws/exec.locked` Wave 2b: Remote `hold`, `ControlTransport`/`SyncDriver`, `ws/exec.probe` CPU Circuit Breaker & Remote Auto-`prune`

## Background

Wave 1 (`261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui`) delivered the shared-nothing folder-queue lock (`internal/wslock`), `ws/exec.locked`, single-SSH-session remote offload, and the execution timeline UI (current selectable past windows are 1/3/9/24h, default 9h, with a future quarter: agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js#L17-L18; agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js#L42-L43; agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js#L112). Wave 2a (`261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat`, `.done/`, landed in `5880f35c2` on `develop`) added per-host N-slots (`WS_LOCK_SLOT`), OS QoS protection, `user` front-of-queue priority, and opt-in Windows `job_breakaway`.

Per owner decision `(2888)=a`, Wave 2b delivers the remaining remote-offload, transport/sync, unlocked probe, and workspace lifecycle capabilities:

1. Remote `hold` mode sharing the remote `wslock` SoT without claiming a local slot, guarded against self-deadlocking nested `run` calls.
2. 2-layer `ControlTransport` + `SyncDriver` refactoring (`rsync` → `sftp` smart fallback in `auto`; `tar` opt-in legacy; `none`) and sync schema upgrades (`.` full worktree, `**` excludes, `ephemeral` sync mode, `symlink_policy`).
3. Dedicated `ws/exec.probe` T0 MCP tool with a process-tree CPU usage circuit breaker.
4. Isolated remote workspace auto-`prune` (TTL) preserving active/queued workspaces, `Common/<ProjName>`, and `/storage/*`.

## Decisions

- **`(2884)=a` — One-Shot + `hold` Mode & 2-Layer `ControlTransport` + `SyncDriver`:**
  - **Remote `hold` mode:** Acquire a remote slot on the target SSH profile (`wslock` on the remote host as single SoT) while running the payload command **locally**, **without** claiming a local host slot. Propagate a hold-context sentinel into the held local environment and enforce a strict **nesting guard** rejecting any nested `ws/exec.locked` / `ws-mcp lock` `run` targeting the same `(profile, lane)` inside a held session to prevent self-deadlock.
  - **2-layer transport/sync architecture:** Separate `ControlTransport` (SSH control framing) from `SyncDriver`. Keep any SMB sync helper strictly outside Werkschaft Core as a decoupled external adapter/hook rather than embedding SMB mounting/auth logic in Core.
  - **Sync schema upgrades:** Support `.` (full worktree root sync), `**` recursive glob patterns in `sync_excludes`, an `ephemeral` sync mode for disposable per-run sandboxes, and explicit `symlink_policy` (`skip` / `preserve` / `error`).
  - **Rejected:** Claiming both local and remote slots during `hold` (starves local builds while waiting on remote RPC/GPU work); embedding SMB credentials/mount logic in Core; `rsync`-only or `tar`-only transport coupling.

- **`(2886)=c` — Dedicated `ws/exec.probe` T0 Tool & Process-Tree CPU Circuit Breaker:**
  - Add a dedicated `ws/exec.probe(profile, ...)` T0 MCP tool (not a flag overloaded onto `ws/exec.locked`) for unlocked, non-blocking, no-sync remote inspection/status commands (e.g., `nvidia-smi`, log tailing, process/service checks) when heavy build slots are saturated.
  - Enforce a **process-tree CPU usage circuit breaker** as the primary fence:
    - **Linux:** Measure process-tree CPU usage delta via PGID/cgroup `cpu.stat` (`usage_usec`).
    - **Windows:** Measure JobObject `JobObjectBasicAccountingInformation` (`TotalUserTime + TotalKernelTime`) delta.
    - Low-CPU polling/log-tailing stays allowed with no default wall-clock cap (Technical Decision — exec.probe); sustained high CPU utilization trips the circuit breaker and fences the probe domain so `ws/exec.probe` cannot be abused to bypass heavy build locks.
  - **Rejected:** A short fixed wall-clock timeout (breaks legitimate `nvidia-smi dmon` / remote build log tailing); overloading `ws/exec.locked` with an unlocked mode.

- **`(2888)=a` — Split into Wave 2b + Remote Workspace Auto-`prune`:**
  - Isolate Wave 2b behind `261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat`.
  - Automate TTL cleanup of stale isolated remote workspaces (`<remote_root>/Projects/<ProjName>/<WorktreeKey>__<Lane>/`, the layout built by `remoteLayout` in `cmd/ws-mcp/lock_remote_worker_layout.go`) while:
    - Never pruning any `(worktree, lane)` that has an active holder or queued waiter in the remote lock directory.
    - Strictly preserving `<remote_root>/Common/<ProjName>/` and `/storage/*` (shared caches/datasets).

- **`(2921)=a` — Promote Wave 2b to `ready/` now:** Wave 2a is `.done/` and merged on `develop` (`5880f35c2`), satisfying `blocked-by:`. Promote after fact population and Dual Sage review; no further wait on Wave 2a field soak.

- **`(2923)=a` — `SyncDriver` `auto` selection & fallback order:**
  1. **`rsync` first** (both local `LookRsync()` and remote `ControlHello.HasRsync` true): runs over a **direct SSH transport** — its own `ssh` process built from `Profile.SSHArgs`, decoupled from the `lock-remote-worker` exec mux stdin pipe that stalls on Win32-OpenSSH 9.5p1 `rcvd adjust` (`cmd/ws-mcp/lock_remote_controller.go:187-191`) — delegating diffing and block-level delta encoding natively to `rsync`.
  2. **`sftp` smart fallback** (`rsync` absent, or the `rsync` run fails before mutating, or fails with a transport-class exit): reuses the existing Go file-level hash manifest engine (`scanTree`/`fileHash`/`entry` in `internal/wslockremote/manifest.go`, consumed by `pushTar`/`serveTarPush` in `sync_tar.go` and `writeTar`/`applyTar` in `sync_archive.go`). **No custom byte-level rolling-checksum delta encoding.** The remote `lock-remote-worker` returns the remote manifest over `ControlTransport`; local `ws-mcp` computes the added/changed/deleted set; changed files upload out-of-band through the OpenSSH `sftp` subsystem (individually when the changed count is small, else packed into one changed-files `.tar` archive — always packed on initial sync and `ephemeral`), with bounded/chunked transfer and explicit timeout/error; then `ws-mcp` signals the worker over `ControlTransport` to extract the archive and apply deletes.
  3. **`tar`** (SSH exec stdin mux pipe, the current `pushTar` path): explicit opt-in legacy compatibility only; excluded from `auto`.
  4. **`none`:** no-sync mode.
  5. **No SMB or corporate-network workaround logic in Core.** The owner confirmed on `(2923)` not to chase SMB/local-environment edge cases (including the AhnLab V3 large-SFTP note in the `lock_remote_controller.go:187-191` comment) in Core; only an optional decoupled `external` hook remains for a project that supplies its own script.
  - **Rejected:** `tar`-over-mux as `auto` default (the field stall); a custom rolling-checksum delta engine in Go (duplicates `rsync`); SMB/corporate-AV workarounds in Core.

- **Technical Decision — Hold Sentinel (settles open question 1):**
  - During remote `hold`, the local command environment receives `WS_LOCK_HOLD_CONTEXT`, a JSON array of `{"profile","host","remote_root","lane","lease_id"}` objects (`host` and `remote_root` as resolved from the profile). A nested `hold` appends its own entry to the inherited array, so the full chain stays visible.
  - `ws/exec.locked` (MCP, `internal/mcp/server_exec_locked.go`) and `ws-mcp lock` (`cmd/ws-mcp/lock.go`) parse the inherited variable before any lock acquisition, and reject a remote `run` or `hold` whose resolved `(host, remote_root, lane)` — the remote lock domain — matches an entry, so two profile aliases pointing at the same host and `remote_root` cannot bypass the guard. `profile` is carried for the message only. The error code is `hold_nesting` and the message names the active hold context (profile, host, remote_root, lane, lease id) and suggests running the nested command unlocked inside the held session or targeting a distinct lane. A malformed variable is a hard error, not silently ignored.
  - **Hold argument surface:** `mode: "hold"` rejects `sync_dirs`, `fetch_paths`, `sync_mode`, and `job_breakaway` with a validation error before any SSH session opens; the local command manages its own data movement (shell `hold` precedent).
  - **Hold lease end:** `timeout_sec` applies to `hold` exactly as to `run` (default resolved by `prepareRemoteLock` via `Profile.EffectiveTimeoutSec`, `internal/execjob/hosted_lock_remote.go`), enforced by the remote worker's own deadline. When the remote lease ends by deadline expiry, the controller terminates the local command's process tree immediately and reports outcome `timeout` with exit code `124` (`wslock.OutcomeTimeout` / `wslock.TimeoutExitCode`, `internal/wslock/outcome.go`). When the SSH session is lost, the controller terminates the local process tree immediately and reports a transport-loss failure. In neither case may the local command keep running after the remote slot can pass to the next waiter.
  - The remote-assigned slot metadata (`slot`, `slots`, `capacity`, `exclusive`, `priority`, already fields on `wslockremote.Control`) travels back in `ControlState` so the local `hold` command also receives the Wave 2a `WS_LOCK_SLOT*` variables (same names and formatting as `cmd/ws-mcp/lock.go` `WS_LOCK_SLOT`…`WS_LOCK_PRIORITY`).
  - **Rejected:** A colon-joined string (no room for the nesting chain, and `host` may contain `:` in IPv6 form); a guard that only inspects process ancestry (not portable across Windows job trees); keying the guard on `(profile, lane)` (profile aliases for one remote lock domain would bypass it).

- **Technical Decision — exec.probe (contract, thresholds & authority; settles open question 3):**
  - T0 additive MCP tool `ws/exec.probe(profile, cmd | exe+args, cwd?, timeout_sec?)`. `profile` is required (remote only). Strictly no-sync: `sync_dirs`, `fetch_paths`, and `job_breakaway` are not part of the schema, and a call supplying them is rejected. It never acquires a `wslock` slot.
  - Requires write-capable authority (`workdir-write` or above). A `read-only` caller is rejected through the existing `execjob.CheckRemoteReadOnly`, which fails every remote launch closed until target-OS read-only enforcement exists (agents-plugin-tool/internal/execjob/hosted_lock_readonly.go#L3-L18; commit `1b0438e913f0`). `ws/exec.probe` does not add a read-only allowlist or bypass; opening probe to `read-only` callers waits for a future target-side read-only sandbox and is out of scope here.
  - **Rejected:** A controller-side read-command allowlist for `read-only` probe callers (contradicts `1b0438e913f0`: the controller cannot enforce read-only semantics on the target OS).
  - The process-tree CPU circuit breaker is the primary runaway guard, per `(2886)=c`; there is no short fixed wall cap. `timeout_sec` is an optional caller-supplied wall timeout: default `0` (none); a non-zero value is accepted up to a safety ceiling of `3600`. The probe also ends when the caller cancels the job or the SSH session drops.
  - CPU circuit breaker defaults: trip on sustained `>= 150%` cumulative process-tree CPU (1.5 cores) averaged over a `10s` rolling window, sampled every `1s` (Linux: process-group `/proc` utime+stime sum or cgroup v2 `cpu.stat` `usage_usec` when the worker owns a cgroup; Windows: JobObject `JobObjectBasicAccountingInformation`). On trip the entire process tree is terminated cleanly. The result carries structured `circuit_breaker: "cpu_budget_exceeded"` telemetry (observed CPU%, window, elapsed).
  - Thresholds are profile-overridable through `probe_cpu_percent` / `probe_cpu_window_sec` (Technical Decision — Prune & Config Surface).

- **Technical Decision — Prune & Config Surface (settles open question 4):**
  - Default idle TTL `168h` (7 days); `prune_max_bytes: 0` means TTL-only until an operator sets a disk budget, after which the oldest idle workspaces go first (LRU) until under budget.
  - Hard-protected, never pruned: any workspace with an active holder or queued waiter, `<remote_root>/Common/<ProjName>/`, `/storage/*`, and every symlink target outside the workspace root (the prune walk never follows symlinks).
  - Additive optional `exec.lock_profiles` profile fields: `sync_driver` (`auto`|`rsync`|`sftp`|`tar`|`none`|`external`, default `auto`), `sync_external_cmd` (only with `external`), `symlink_policy` (`skip`|`preserve`|`error`, default `preserve`; current `checkLink` permits relative in-root links and rejects escapes (agents-plugin-tool/internal/wslockremote/paths.go#L183-L227; agents-plugin-tool/internal/wslockremote/sync_archive.go#L205-L224), so `preserve` is exactly today's behavior and keeps the default T0: `preserve` recreates relative in-root links and fails on escaping links, `skip` omits every link, `error` fails on any link), `prune_ttl_hours`, `prune_max_bytes`, `probe_cpu_percent`, `probe_cpu_window_sec`. `sync_excludes` already exists on `wslockremote.Profile` and only gains `**` support. `ephemeral` is a per-invocation `sync_mode` argument, not a profile field.
  - `exec.lock_profiles` is one JSON-object setting registered in `internal/mcp/config_registry.go` (`Key: wslockremote.ProfilesConfigKey`, `Normalize` → `ValidateProfilesJSON`), so the new fields are schema fields in `wslockremote.Profile` and its `parseProfiles` null-check list, not new registry items. Its setting description in `internal/wsdashboard/assets/dashboard-settings-catalog.json` and its 11-locale text in `internal/wsi18n/supplemental/exec_lock_profiles.json` are updated together per `ai-docs/manuals/config-settings-ui.md`. A `wsi18n/tables/*.json` key is added only for new UI chrome the dashboard renders (e.g., probe/prune timeline labels), in all 11 locales.

- **Technical Decision — ControlHello.Features & SyncDriver (settles open question 2):**
  - Current `lock-remote-worker` advertises `["deadline", "fetch_always", "wave2a_options"]` (`cmd/ws-mcp/lock_remote_worker.go:85`) and the controller gates on them in its hello handler (`cmd/ws-mcp/lock_remote_controller.go:514-519`). Wave 2b adds T0 feature tokens `hold`, `sync_v2`, `sync_sftp`, `probe`, `prune`, each gated the same way: when a request needs a feature the remote lacks, the controller fails before `start` with an actionable "upgrade `remote_bin_path`" error, except the sync driver, which downgrades (`auto` without `sync_sftp` falls back to the Wave 1 `rsync`/`tar` choice of `ChooseTransport`); `prune` simply does not run on a worker lacking it.
  - `ChooseTransport`/`pushRsync` (`internal/wslockremote/sync_rsync.go`), `PushSync`/`pushTar` (`sync_tar.go`) and `FetchPathsStatus` (`fetch.go`) are refactored behind a `ControlTransport` interface (control framing + `Opener` channels over the existing mux) and a `SyncDriver` interface (`Push(ctx, SyncPlan) error`), one implementation per driver. Fetch stays on the existing tar-pull channel in this wave.
  - `ValidateRelPath` lifts the `.` restriction only for sync roots (full-worktree sync), and `validateExcludes` (`internal/wslockremote/paths.go`) admits `**` with segment-wise matching in `excluded`; `..`, absolute paths, drive letters, NUL, and the Windows reserved-name checks stay rejected.
  - The `sftp` driver shells out to the OpenSSH `sftp` client (batch mode, `-b -`, built from `Profile.SSHArgs` options) instead of adding `github.com/pkg/sftp`; `agents-plugin-tool/go.mod` keeps only `golang.org/x/crypto v0.35.0` for SSH. Uploads are chunked per file (bounded per-file size reporting, per-transfer timeout derived from the job deadline) and staged into a worker-owned `.ws-staging/<nonce>/` directory under the workspace before the worker applies them. `.ws-staging/` is excluded from manifest scans, diff computation, and delete sets; the worker removes its own staging dir after apply, and a leftover (crashed run) is removed only by the prune pass when older than `24h` and no live lock record holds that workspace.
  - The direct-SSH `rsync` driver runs a local `scanTree` pre-scan before launching `rsync`, because the remote `rsync --server` bypasses worker-side `checkLink`: `preserve` fails on any escaping link and passes `--links`, `error` fails on any link, and `skip` passes `--no-links`. It always passes `--timeout=<N>` with `N` the transport stall timeout, so a mid-transfer stall exits with a transport-class error and `auto` falls back to `sftp` instead of hanging.
  - The `lock_remote_controller.go:187-191` comment is rewritten to state the `(2923)` order (rsync direct SSH → sftp out-of-band → opt-in tar-over-mux) and that corporate-AV/SMB behavior is out of Core scope.
  - **Rejected:** Bumping `ProtocolVersion` (breaks every Wave 1/2a worker pairing); vendoring `github.com/pkg/sftp` (unapproved dependency, and the OpenSSH client already carries the user's `ssh_config`/agent setup).

- **Compatibility (T0 Transparent, source-verified at `5880f35c2`):**
  - `ws/exec.probe` is a new tool; `ws/exec.locked` gains optional `mode: "run"|"hold"` (default `run`) and `sync_mode: "incremental"|"ephemeral"` (default `incremental`) arguments only.
  - `wslockremote.Control` decoding ignores unknown fields (`control.go` comment); new `Control` fields and `Features` tokens are additive.
  - `parseProfiles` reads leniently (`ParseProfiles`) and rejects unknown fields only on writes (`ValidateProfilesJSON`), so older readers ignore the new profile fields. A config written with new fields cannot be re-saved through an older daemon's settings UI — the known mixed-version write case, documented in the Phase 4 `release-compatibility.md` verdict.
  - `wslock` lock records decode with a lenient `json.Decoder` (`internal/wslock/lock.go`, the `var r record` load path) and gate only on `Version == 1` and identity fields, so an additive workspace-identity field (Phase 4) keeps older peers compatible.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Required Manuals (read before editing matching paths; rows from `AGENTS.md` `### Implementation Conventions`):**
  - `agents-plugin-tool/`, `agents-plugin-wsflow/` → `ai-docs/manuals/shipped-surface-boundary.md` (downstream-first: zero devenv-specific hostnames, remote names, or repo paths in shipped code/schemas/UI/tool docs).
  - `agents-plugin-tool/internal/` → `ai-docs/manuals/release-compatibility.md` (source-backed T0 verdicts for `ws/exec.probe`, new `ws/exec.locked` args, `Control`/`Features`, `exec.lock_profiles` fields, `wslock` record field).
  - `agents-plugin-tool/` → `ai-docs/manuals/performance.md` (0-open steady-state lock scans, bounded 1s CPU sampling with held handles, memory-first projection, no per-sample file opens beyond the accounting source).
  - `agents-plugin-tool/` → `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, no `time.Sleep` timer debt; CPU-breaker tests use injected samplers/clocks).
  - `agents-plugin-tool/internal/mcp/` → `ai-docs/manuals/ws-mcp.md` (`toolsot/*.d.ts` + `go generate ./internal/mcp`, compact text output).
  - `agents-plugin-tool/internal/mcp/config_registry.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*` → `ai-docs/manuals/config-settings-ui.md` (catalog + 11-locale parity).
  - If dashboard queue/timeline assets render `hold`/`probe`/`prune` states: `agents-plugin-tool/internal/wsdashboard/assets/` → `ai-docs/manuals/dashboard-style.md` and `ai-docs/manuals/live-ui-workflow.md`; `agents-plugin-tool/frontend/` → `ai-docs/manuals/frontend-typescript.md`.
  - If any `agents-plugin-wsflow/` file (tool docs, manifests, skills, `rsrc/`) is touched: `ai-docs/manuals/wsflow-mirroring.md`, and for `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`, `agents-plugin-tool/internal/wsdoc/conventions/` also `ai-docs/manuals/skill-authoring.md`.
- **Safety Invariants:**
  - Remote `hold` must NOT claim a local slot and must strictly reject nested `run`/`hold` targeting a held remote lock domain `(host, remote_root, lane)`, and must terminate the local process tree when the remote lease ends by deadline or SSH loss.
  - `ws/exec.probe` must never sync or fetch, never accept `job_breakaway`, never acquire a build slot, and must terminate the whole process tree on CPU circuit-breaker trip.
  - Remote `prune` must never delete active/queued workspaces, `<remote_root>/Common/<ProjName>/`, `/storage/*`, or anything reached through a symlink.
  - `rsync` direct-SSH and `sftp` drivers must enforce the same path guards as the tar path (`checkedPath`/`within`/`checkLink`), with `symlink_policy` honored on both send and apply.
- **Out of scope:** SMB mounting/auth and corporate-network/AV workarounds in Core (`(2923)`); byte-level delta encoding outside `rsync`; changing fetch (`fetch_paths`) transport.

## Prior Art

- Wave 1 foundation: `261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui`
- Wave 2a prerequisite: `261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat`
- Origin research: `261205-research-exec-resource-governor-and-remote-sys-lock`
- Shell precedent for `hold` semantics (remote slot, local command): the machine-local `sys_lock.sh remote … hold` helper referenced by worker notes (not shipped).

## Prior Decisions

- 261208-feat-ws-exec-locked-wave2a-nslots-qos-priority-and-job-compat (2026-12-08, Decisions): "Wave 2a ships (1) Per-host N-slots (`max_concurrent`) + `WS_LOCK_SLOT` + `--exclusive`" — bearing: supports
- 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui (2026-12-08, Result (984172b84)): "The remote worker enforces it on its own monotonic clock, independent of the controller session." — bearing: constrains
- 1b0438e913f0 (2026-12-08, commit): "Remote read-only execution fails closed until policy is enforced on the target OS, including Unix-controller to Windows sort /O cases." — bearing: constrains
- 984172b8454e (2026-12-07, commit): "Use additive version-1 start.timeout_sec, exit.outcome and hello.features fields instead of a protocol bump." — bearing: supports
- 261205-research-exec-resource-governor-and-remote-sys-lock (2026-12-05, Confirmed Decisions): "Historical initial `lock` parameter sketch (entry point superseded by `(2676)=a`, field semantics carried into `ws/exec.locked`)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslockremote/, cmd/ws-mcp/, internal/execjob/, internal/mcp/, internal/wslock/, internal/wsdashboard/assets/, internal/wsi18n/ |
| scope.surface | cross-module | MCP exec.probe and exec.locked arguments, CLI, remote Control and profile contracts |
| scope.new_public_symbol | yes | ws/exec.probe; ControlTransport, SyncDriver, SyncPlan |
| scope.new_type_contract | yes | SyncDriver.Push(ctx, SyncPlan), profile fields, Control fields, record.workspace |
| scope.test_surface | new-files | New CPU sampler package tests and probe tests; existing lock_remote_worker_flow_test.go and lock_remote_controller_protocol_test.go extended |
| complexity.reuse_points | confirmed | Read manifest.go scanTree/fileHash, sync_archive.go applyTar/removeEntry, sync_rsync.go ChooseTransport/pushRsync, control.go and profile.go |
| complexity.side_effect_risk | high | Remote recursive deletion, local payload spawn under a remote lease, and process-tree termination |
| risk.correctness | high | Lease cleanup, nesting prevention, incremental sync deletion and prune exclusion must remain correct across disconnects and concurrency |
| risk.fit | moderate | Two transport layers and a new sampler package must integrate with existing mux, hosted lifecycle and platform containment |
| risk.test | high | Real SSH/SFTP, Windows JobObject accounting and Linux process-tree CPU require platform integration coverage |
| risk.security_or_contract | high | New unlocked remote probe surface (read-only stays fail-closed via CheckRemoteReadOnly), symlink handling, deletion guards and mixed-version feature negotiation |

## Phases

Phases are sequential: Phase 2 builds on Phase 1's `Features` gating helper; Phases 3 and 4 depend on Phase 2's `ControlTransport` and may land in either order.

### Phase 1: Remote `hold` Mode & Strict Nesting Guard

Behavior: `ws/exec.locked(profile, mode: "hold", …)` and `ws-mcp lock run --profile <p> --hold -- <cmd>` acquire a remote slot through `lock-remote-worker` and run `<cmd>` locally with no local `wslock` acquisition, then release the remote slot when the local command exits or is cancelled. Remote deadline expiry and SSH session loss end the lease and terminate the local process tree (Technical Decision — Hold Sentinel, lease end). `sync_dirs`, `fetch_paths`, `sync_mode`, and `job_breakaway` are rejected in `hold` mode. The nesting guard keys on the remote lock domain `(host, remote_root, lane)`.

Targets:
- `internal/wslockremote/control.go`: `hold` field on `Control` (`start`), `HoldLeaseID` in `ControlState`; feature token `hold`.
- `cmd/ws-mcp/lock_remote_worker.go`, `lock_remote_worker_run.go`: on a `hold` start, acquire the remote slot, send `ControlState{state: "held", slot, slots, capacity, exclusive, priority, lease id}`, skip payload spawn, and hold until `finish`/`cancel`/disconnect; advertise `hold`.
- `cmd/ws-mcp/lock_remote_controller.go`, `lock_remote_controller_options.go`: `hold` gating in the hello handler; on `held`, spawn the local command (own process group / JobObject) with `WS_LOCK_HOLD_CONTEXT` (per Technical Decision — Hold Sentinel) plus `WS_LOCK_SLOT*`; on exit send `finish` and propagate the local exit code; on a remote `exit` with outcome `timeout` or on SSH loss, kill the local process tree and report `timeout`/`124` or transport loss.
- `cmd/ws-mcp/lock.go` and `internal/mcp/server_exec_locked.go`: shared nesting-guard helper evaluated before any acquisition (local or remote).
- `internal/execjob/hosted_lock_remote.go` (`prepareRemoteLock`): carry `mode` into the hosted launch; `hold` requests skip local lock preparation.
- `internal/mcp/toolsot/02_execution.d.ts` (`locked`): optional `mode`; regenerate with `go generate ./internal/mcp`.

Acceptance:
- A `hold` job holds exactly one remote slot and zero local slots for its lifetime (local lock dir shows no holder).
- The local command sees `WS_LOCK_HOLD_CONTEXT` and `WS_LOCK_SLOT`/`WS_LOCK_SLOTS`/`WS_LOCK_CAPACITY`/`WS_LOCK_EXCLUSIVE`/`WS_LOCK_PRIORITY` with the remote-assigned values.
- A nested `ws-mcp lock run` or `ws/exec.locked` on the same `(host, remote_root, lane)` fails immediately with `hold_nesting`, including through a second profile alias with the same host and `remote_root`; a different lane, a different `remote_root`, or a local-only lock proceeds.
- `mode: "hold"` with `sync_dirs`, `fetch_paths`, `sync_mode`, or `job_breakaway` fails validation before any SSH session opens.
- Remote deadline expiry (`timeout_sec` set, or the profile default): the local command's process tree (including grandchildren) is terminated, the remote holder is released, and the job reports outcome `timeout`, exit `124`.
- SSH session loss: the local process tree is terminated, the remote holder is released by the worker, and the job reports a transport-loss failure.
- Cancel releases the remote slot (no leaked holder after worker exit).
- A Wave 2a worker (no `hold` token) yields the actionable upgrade error before `start`.

### Result (cc93d7d43) - 2026-12-09

- Landed: spine `adf5595b9` (feature tokens + `HasFeature`, mode/sync/driver/symlink constants, new `Control`/`Profile` fields with validation and defaults); hold core `269da53b4` (worker `held` state + lease, controller local spawn in own group/JobObject with `WS_LOCK_HOLD_CONTEXT` + `WS_LOCK_SLOT*`, deadline/SSH-loss tree kill, `WS_LOCK_HOLD_CONTEXT` nesting guard keyed on `(host, remote_root, lane)`, `ws-mcp lock run --hold`); hosted/MCP `cc93d7d43` (`mode` on `ws/exec.locked`, hold argument rejection, `mode: hold` in replies, schema regenerated; `@dev_only` gate preserved).
- Decisions: `held` maps to `running` in wakes/remote JSON; hold payloads are prepared with LOCAL shell semantics (the command runs locally); a `read-only` caller is refused for hold.
- Verification (w5090, final integrated gate after review fixes): `go test ./internal/wslockremote/ ./internal/wslock/ ./internal/cpubudget/ ./cmd/ws-mcp/ -run "Hold|Sync|Probe|Prune|Ephemeral|LockRemote|Workspace|CPU|Budget|Breaker|Sampler|External|Watch" -count=1 -v` → 401 run / 401 PASS / 0 FAIL / 0 SKIP; `go test -race ./cmd/ws-mcp/ -run "Hold|Sync|Probe|Prune|Ephemeral|LockRemote|External"` → ok; `go test -race` wslockremote/wslock/cpubudget/execjob → ok; `go test ./internal/mcp/ -run "Locked|Probe|Catalog|Schema|Exec"` → ok; `GOOS=windows GOARCH=amd64 go vet` + `go test -c` for all six touched packages → clean.
- Not done: the real-SSH dogfood from Windows (hold + nested rejection) is left for owner dogfooding.

### Phase 2: 2-Layer `ControlTransport` + `SyncDriver` & Sync Schema Upgrades

Behavior: remote sync runs through the `(2923)` `auto` order; `.` syncs the whole worktree root; `**` excludes work; `sync_mode: "ephemeral"` syncs into a fresh per-run workspace `<remote_root>/Projects/<ProjName>/.ws-ephemeral/<WorktreeKey>__<Lane>__<nonce>/`, removed after the run; `symlink_policy` governs links on every driver, including the direct-SSH `rsync` pre-scan.

Targets:
- New `internal/wslockremote/transport.go` (`ControlTransport`) and `syncdriver.go` (`SyncDriver`, `SyncPlan`, driver registry), with drivers `sync_rsync.go` (direct-SSH `rsync -e "<ssh argv from Profile.SSHArgs>"`, replacing the `lock-bridge` mux path for `auto`), new `sync_sftp.go`, `sync_tar.go` (opt-in `tar`), `none`, and `external` (runs `sync_external_cmd` locally with documented env inputs; no SMB code in Core).
- `internal/wslockremote/manifest.go`: remote-manifest request/response over `ControlTransport`; diff (added/changed/deleted) computed locally using `entry` metadata and `fileHash`; current `entry` has no hash field, and hash responses travel in `syncMessage.SHA256` (agents-plugin-tool/internal/wslockremote/manifest.go#L17-L30; agents-plugin-tool/internal/wslockremote/sync_tar.go#L231-L255).
- `cmd/ws-mcp/lock_remote_worker_payload.go`: worker-side handlers for manifest request, staged-archive/file apply (reusing `applyTar`), deletes (reusing `removeEntry`), `ephemeral` workspace create/remove, and reporting the absolute remote work dir for the direct-SSH `rsync` destination; advertise `sync_v2`, `sync_sftp`.
- `internal/wslockremote/paths.go`: `.` sync root and `**` excludes per Technical Decision — ControlHello.Features & SyncDriver.
- `internal/wslockremote/profile.go`: `sync_driver`, `sync_external_cmd`, `symlink_policy` fields + validation + null-check list.
- `internal/mcp/toolsot/02_execution.d.ts`: optional `sync_mode`.
- `cmd/ws-mcp/lock_remote_controller.go:187-191` comment rewritten per Technical Decision — ControlHello.Features & SyncDriver.

Acceptance:
- `auto` with rsync on both ends uses direct SSH (no bytes of file content on the worker mux channel); with rsync missing locally or remotely, or an injected rsync transport failure, it uses `sftp`; `tar` is chosen only when `sync_driver: "tar"`.
- `sftp` re-sync of an unchanged tree uploads zero files; one changed file uploads one file; a mass change or initial sync uploads one archive; deletes apply; excluded paths are neither sent nor deleted.
- `sftp` transfer stall hits the per-transfer timeout and fails the job with a transport error (no hang).
- Direct-SSH `rsync` stall exits through `--timeout` with a transport-class error and `auto` falls back to `sftp`.
- Direct-SSH `rsync` pre-scan: an escaping link fails before `rsync` starts under `preserve`; any link fails under `error`; `skip` passes `--no-links` and the remote tree has no links.
- `.ws-staging/` never appears in a manifest diff or delete set, and an `ephemeral` run leaves no `.ws-ephemeral/` directory behind on success.
- `..`/absolute/drive-letter sync roots and excludes stay rejected; `.` and `a/**/b` are accepted.
- On every driver: the default `symlink_policy: preserve` reproduces current behavior (relative in-root links recreated, escaping links fail the sync; agents-plugin-tool/internal/wslockremote/manifest.go#L68-L90), `skip` omits all links, and `error` fails on any link.
- A Wave 2a worker (no `sync_v2`) still syncs via the Wave 1 `rsync`/`tar` choice.

### Result (5c7150e80) - 2026-12-09

- Landed: `b0caf61f2` (sync schema `.` roots + `**` excludes, `ControlTransport`, `SyncDriver` registry with `none`/`external`/opt-in `tar`, `symlink_policy` on every driver); `a6f0c86fe` (direct-SSH `rsync` with `scanTree` pre-scan + `--timeout`, `sftp` driver, `auto` order rsync-direct → sftp); `710623a47` (`sync_mode: "ephemeral"` per-run workspaces under `.ws-ephemeral/`, removed after the run); review fix `5c7150e80` (the `external` hook runs in an owned process group (Unix) or the wslock no-breakaway JobObject (Windows); the tree is fenced on cancel, deadline and completion; `WaitDelay` 1s bounds the pipe drain).
- Decisions: `skip` symlink policy also protects existing remote links from deletes (Wave 2a workers enforce it send-side only); rsync `/**/` zero-directory expansion is capped at 1024 filters / 24 KiB; rsync exits 5, 10, 11, 12, 30, 35 and 255 are fallback-eligible; sftp sends individual files when ≤16 files and ≤8 MiB changed, otherwise one archive; sync clients use the job env, not the process env. No git-diff incremental sync (Wave 2c).
- Verification: same final w5090 gate as Phase 1 (401/401 PASS, race ok, Windows vet/test-c clean). R1 also ran `go test ./internal/wslockremote/ ./internal/cpubudget/ ./cmd/ws-mcp/ -run 'External|Watch|Sampler|Probe|Prune' -count=1 -v` → 56 top-level PASS, 0 FAIL/SKIP.
- Not done: the real-SSH `sync_dirs: ["."]` `auto` dogfood from Windows is left for owner dogfooding.

### Phase 3: `ws/exec.probe` T0 MCP Tool & Process-Tree CPU Circuit Breaker

Behavior: per Technical Decision — exec.probe.

Targets:
- `internal/mcp/toolsot/02_execution.d.ts`: new `probe` declaration; regenerate (`go generate ./internal/mcp`); new `internal/mcp/server_exec_probe.go` handler reusing the remote launch path without lock acquisition; `read-only` callers go through the unchanged `execjob.CheckRemoteReadOnly` and are refused.
- `internal/execjob/`: probe launch variant (no `LockSpec` slot, no sync/fetch).
- `cmd/ws-mcp/lock_remote_worker_run.go` (+ `_unix.go`/`_windows.go`): `probe` start type spawning the payload in its own process group / JobObject; new `internal/wslock`-independent sampler package (e.g., `internal/cpubudget`) with Linux and Windows backends and an injectable clock/sampler; advertise `probe`.
- `internal/wslockremote/profile.go`: `probe_cpu_percent`, `probe_cpu_window_sec`.

Acceptance:
- A low-CPU command (sleep/poll loop) runs past several breaker windows with `timeout_sec` omitted and is never tripped or wall-killed; it ends only on completion, cancel, or a caller-supplied `timeout_sec`.
- A sustained ≥150% CPU tree trips within the window + one sample, the whole tree (including grandchildren) is gone, and the result carries `circuit_breaker: "cpu_budget_exceeded"`.
- `sync_dirs`, `fetch_paths`, `job_breakaway`, or a missing `profile` are rejected; `timeout_sec` below `0` or above `3600` is rejected.
- A `read-only` caller is refused by `CheckRemoteReadOnly` with its existing fail-closed message and no SSH session is opened; a `workdir-write` caller runs the probe.
- No slot appears in the remote lock dir during a probe, even with all build slots held.
- A Wave 2a worker yields the actionable upgrade error.

### Result (c427b40cb) - 2026-12-09

- Landed: `a1e1a4bae` (`internal/cpubudget`: Linux process-group and Windows JobObject samplers, rolling-window breaker, injectable clock/sampler); `509982d86` (`ws/exec.probe` @tier0 @dev_only, hosted `ProbeSpec`, worker `probe` start type, `lock probe` CLI, `CheckRemoteReadOnly` refusal for read-only, `probe_cpu_percent`/`probe_cpu_window_sec`, max `timeout_sec` 3600); review fix `c427b40cb` (Linux sampler skips unreadable unrelated PIDs; `Watch` returns `ErrAccountingUnavailable` after 3 consecutive failures; the worker fences the tree with reason `cpu_budget_accounting_unavailable`).
- Decisions: `exec.probe` carries `@dev_only` like `exec.locked`; a trip records outcome `fenced` with `circuit_breaker: "cpu_budget_exceeded"`; the accounting-failure reason is an additive telemetry string (no schema enum).
- Verification: same final w5090 gate (401/401 PASS incl. CPU/Budget/Breaker/Sampler/Watch/Probe; cpubudget race ok; mcp `Locked|Probe|Catalog|Schema|Exec` ok; Windows vet/test-c clean).
- Not done: the real-SSH `nvidia-smi` probe dogfood with all slots held is left for owner dogfooding.

### Phase 4: Isolated Remote Workspace Auto-`prune`

Behavior: per Technical Decision — Prune & Config Surface. The worker records last-use time for its workspace at each run and, best-effort after releasing its slot, runs at most one prune pass per `remote_root` per hour (guarded by a non-blocking prune lockfile), never on the request's critical path.

- Fail-safe scope: if any active or queued lock record under the `remote_root` lacks the `workspace` identity field (e.g., an older binary holds or waits on a slot), the whole pass is skipped for that sweep; prune never guesses which workspace is in use.
- Candidates: `Projects/<ProjName>/<WorktreeKey>__<Lane>/` workspaces past TTL, leftover `Projects/<ProjName>/.ws-ephemeral/<WorktreeKey>__<Lane>__<nonce>/` dirs and `.ws-staging/<nonce>/` dirs older than `24h` whose `(project, worktree_key, lane)` has no live lock record.

Targets:
- `internal/wslock/lock.go`: additive optional `workspace` field on `record` (`{project, worktree_key, lane}`) written by remote-worker acquisitions; snapshot exposes it (Promotion Note 3).
- `cmd/ws-mcp/lock_remote_worker_layout.go`: prune walk over `Projects/<ProjName>/*__*`, excluding active/queued workspaces from the lock dir snapshot, `Common/`, `/storage/*`, and never following symlinks; LRU over `prune_max_bytes` when set.
- `internal/wslockremote/profile.go`: `prune_ttl_hours`, `prune_max_bytes`; `Control` carries them to the worker; advertise `prune`.
- `internal/wsdashboard/assets/dashboard-settings-catalog.json` (`exec.lock_profiles` description) + `internal/wsi18n/supplemental/exec_lock_profiles.json` (all 11 locales) for every new profile field from Phases 2–4; `wsi18n/tables/*.json` only for new rendered UI labels.
- `ai-docs/manuals/release-compatibility.md`-style T0 verdict recorded in this phase's Result, including the mixed-version settings-write note.

Acceptance:
- A workspace idle past TTL with no holder/waiter is removed; one with an active holder or queued waiter, `Common/<ProjName>/`, any `/storage/*` path, and a symlink target outside the root survive.
- With `prune_max_bytes` set, oldest idle workspaces go first until under budget; protected entries never count as candidates.
- Concurrent workers run at most one prune pass; prune failure never changes the job's exit result.
- Older peers decode records with the new `workspace` field unchanged (lenient decode). An active or queued record without it skips the entire prune pass for that sweep (nothing deleted).
- A leftover `.ws-ephemeral/` or `.ws-staging/` dir older than `24h` with no live lock for its workspace is removed; one belonging to a live run survives.

### Result (fde610c96) - 2026-12-09

- Landed: `3d2b3c6ef` (optional `record.workspace {project, worktree_key, lane}` on wslock v1 records, exposed in snapshots); `aaba16b62` (worker last-use sidecar `.ws-prune`, detached self-exec prune helper after slot release, hourly `.ws-prune.lock` + `.ws-prune-last` gate, TTL + LRU `prune_max_bytes`, a shared `.ws-prune-admission.lock` spanning workspace setup → waiting publication, exclusive try-lock + trash rename, `Common/` and `/storage` + direct-children protection, no symlink following, `FeaturePrune`); `82b9dde21` (11-locale `supplemental/exec_lock_profiles.json` docs for every new Phase 2–4 profile field; the settings catalog is key-only, so it is unchanged); review fix `fde610c96` (after the quarantine renames: an injectable 3s settle, then a second snapshot; newly live workspaces are restored, and a new identity-less record restores everything and skips deletion).
- Decisions: absent prune fields mean the 168h default with no byte budget; `/storage` is read as `/storage` and its direct children. The admission gate + trash rename was a parent-approved addition that closes the prune-vs-new-run race between new workers.
- Residual (unresolved, documented in code): a Wave 2a worker that runs `mkdir` before the quarantine rename and publishes only after the second snapshot can still lose an expired workspace. Wave 2a workers respect no shared gate, so this closes fully only once every worker on a `remote_root` is ≥ Wave 2b.
- T0 compatibility verdict (release-compatibility tiers): **T0 additive**.
  - `record.workspace` is optional and old peers decode leniently (`internal/wslock/lock.go` record at :116, lenient decode :314-320).
  - The new `Control` fields (mode, sync_mode, symlink policy, prune/probe limits) are omitempty and unmarshal leniently on old workers (`internal/wslockremote/control.go:140-141`, `cmd/ws-mcp` mux decode at `mux.go:233`). New capabilities are feature-gated by hello tokens: a Wave 2a worker gets the upgrade error for hold/probe, keeps Wave 1 sync, and skips prune.
  - `ws/exec.probe` is a new `@dev_only` tool; `mode`/`sync_mode` are additive optional arguments.
  - Mixed-version settings write: `ParseProfiles` reads leniently but `ValidateProfilesJSON` is strict (`internal/wslockremote/profile.go:98-101`), so a profile written with the new fields cannot be re-saved through an older daemon's settings UI.
- Verification: same final w5090 gate (401/401 PASS incl. Prune/Workspace; wslock race ok; cmd race ok); D2 `go test ./internal/wsdashboard/ -run 'SettingsCatalog|Catalog|I18n|Locale'` and `go test ./internal/mcp/ -run 'ConfigRegistry|Catalog'` → PASS. `go test ./internal/wsi18n/` fails only at the pre-existing `TestEveryUsedKeyIsInTheEnglishTable` (3 unrelated `js.remote.text.*` remote-chat keys); supplemental-table parity passed.
- Not done: the forced prune pass against real w5090 is left for owner dogfooding.

## Verification

Builds and tests run on `w5090` per the worker notes (targeted packages with `-run` while iterating; one broader `-race` pass as the final gate). Local runs are limited to tiny focused node/Python checks.

- **Unit (Go, `agents-plugin-tool/`):**
  - `go test ./internal/wslockremote/ -run 'Control|Features|SyncDriver|Sftp|Rsync|Paths|Excludes|Profile|Manifest'` — feature gating, driver selection matrix (local/remote rsync presence × `sync_driver`), manifest diff, `.`/`**` validation incl. traversal rejects, profile field validation and null checks, strict-vs-lenient parsing.
  - `go test ./cmd/ws-mcp/ -run 'LockRemote|Hold|Nesting|Probe|Prune'` — hold lifecycle (held/finish/cancel/disconnect), hold argument rejection (`sync_dirs`/`fetch_paths`/`sync_mode`/`job_breakaway`), `WS_LOCK_HOLD_CONTEXT` parse/append/reject keyed on `(host, remote_root, lane)` incl. a profile alias, `WS_LOCK_SLOT*` forwarding, probe start type, prune walk protection set, prune skip on an identity-less record, stale staging/ephemeral cleanup.
  - Hold lease end: remote deadline expiry → local process tree terminated, remote holder released, outcome `timeout` exit `124`; SSH session loss → local process tree terminated, remote holder released, transport-loss failure reported.
  - `go test ./internal/wslock/ -run 'Record|Snapshot|Workspace'` — additive `workspace` field round-trip and old-record decode.
  - CPU sampler package tests with an injected sampler/clock: low-CPU never trips; ≥150%×10s trips at the expected sample; tree kill reaches grandchildren (Linux process group, Windows JobObject).
  - `go test ./internal/mcp/ -run 'ExecLocked|ExecProbe'` and `go generate ./internal/mcp` producing no diff — schema, rejected arguments, and `read-only` probe refusal through the unchanged `CheckRemoteReadOnly` (write-capable caller accepted).
- **Mock-SSH/SFTP integration:** extend the existing controller/worker flow tests (`lock_remote_worker_flow_test.go`, `lock_remote_controller_protocol_test.go`) with fake `ssh`/`sftp`/`rsync` executables to cover: `auto` → rsync direct; rsync failure → sftp; rsync stall past `--timeout` → transport-class error and sftp fallback; rsync `symlink_policy` pre-scan per policy; sftp stall → bounded timeout error; Wave 2a hello (`["deadline","fetch_always","wave2a_options"]`) → downgrade or upgrade error per feature.
- **Remote (`w5090`, real SSH):** `D:/sys_lock.sh remote w5090 parallel-run <who> <min> --sync '<wt>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test ./internal/wslockremote/ ./internal/wslock/ ./cmd/ws-mcp/ -run "Hold|Sync|Probe|Prune" -count=1'`, then one final `go test -race ./internal/wslockremote/ ./internal/wslock/ ./cmd/ws-mcp/ ./internal/mcp/ ./internal/execjob/`. Dogfood once from Windows against a real remote: `ws/exec.locked` `hold` with a nested-call rejection, a `sync_dirs: ["."]` `auto` run (confirm rsync direct or sftp chosen and no mux stall), a `ws/exec.probe` `nvidia-smi` call while all slots are held, and a forced prune pass.
- **Config/i18n registry checks:** `go test ./internal/mcp/ -run 'ConfigRegistry|Catalog'`, `go test ./internal/wsdashboard/ -run 'SettingsCatalog'`, `go test ./internal/wsi18n/` (11-locale key parity for `supplemental/exec_lock_profiles.json` and any new `tables/*.json` keys).
- **T0 backward/forward compatibility:**
  - New controller ↔ Wave 2a worker: `run` unchanged; `hold`/`probe` → upgrade error; `auto` sync → Wave 1 transport choice; `prune` skipped.
  - Wave 2a controller ↔ new worker: hello still carries the old tokens; `start` without new fields behaves as Wave 2a.
  - Old `ParseProfiles` reading a profile with new fields succeeds (lenient); new `ValidateProfilesJSON` accepts them.
  - Old `wslock` peer decoding a record with `workspace` succeeds.

## Promotion Notes (from Wave 2a Sage Review) — Traceability

1. `hold` `WS_LOCK_SLOT*` forwarding → Technical Decision — Hold Sentinel, Phase 1 acceptance.
2. `ws/exec.probe` forbids `job_breakaway` → Technical Decision — exec.probe, Phase 3 acceptance.
3. Lock-record workspace identity for prune exclusion → Phase 4 (`record.workspace`), Compatibility.
4. Per-phase verification & acceptance suite → per-phase Acceptance + `## Verification`.

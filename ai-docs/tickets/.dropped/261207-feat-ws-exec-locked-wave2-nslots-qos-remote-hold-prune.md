---
title: "ws/exec.locked Wave 2 — 호스트별 N-슬롯 · CPU/nice 보호 · 원격 hold/프로브 · 원격 자동 prune"
blocked-by: 261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui
related:
  261205-research-exec-resource-governor-and-remote-sys-lock: origin research
  261204-feat-daemon-review-patrol-two-stage-escalation: shared heavy-command concurrency governance
dropped: 2026-12-08
---

# `ws/exec.locked` Wave 2: Per-Host N-Slots, OS QoS Protection, Remote Hold/Probe & Remote Auto-Prune

## Background

Wave 1 (`261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui`) establishes the shared-nothing folder-queue lock engine (`internal/wslock`), the `ws/exec.locked` MCP tool and `ws-mcp lock` CLI, single-session remote SSH offload with `sync_dirs` / guaranteed `fetch_paths` on error and enforced timeout (`124`), and the data-driven v4 12h N-slot-ready timeline modal UI. However, Wave 1 intentionally clamps every lane to exclusive `max_concurrent: 1`, omits OS-level CPU/priority throttling, supports only remote-executed `run` commands, and leaves orphaned remote `<WorktreeKey>__<Lane>` build directories to manual cleanup.

Wave 2 delivers the four common-Core upgrades sequenced by `exec-locked-sys-lock-audit` (`(2827)=a`) while preserving the explicit Core boundary (`(2829)=a`) so project-specific build/environment helpers stay outside Werkschaft Core.

## Decisions

- **`(2827)=a` — Wave 2 Sequencing (4 Common-Core Upgrades After Wave 1):**
  - Wave 2 builds directly on Wave 1 (`261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui`, covering folder-queue lock, SSH offload, enforced timeout `124`, guaranteed `fetch_paths` on error, and the v4 12h N-slot-ready timeline modal UI).
  - Wave 2 delivers four common-Core capabilities: (1) per-host independent N-slots and parallel yield, (2) OS responsiveness / QoS protection, (3) remote `hold` mode and unlocked lightweight remote probe, and (4) automatic TTL/LRU `prune` of synced remote build workspaces.

- **`(2829)=a` — Explicit Werkschaft Core Boundary:**
  - Project-specific helpers remain **OUT of Werkschaft Core** and are delegated to project scripts, `env`, and declarative profiles:
    - Production-line / domain-specific pre-flight guards
    - `subst` drive mappings and Visual Studio / MSBuild environment setup
    - `_System/<proj>` directory junctions
    - 16 GB RAM conditional promotion / hidden `user` jump-queue heuristics
    - Separate standalone system tray utilities
  - **Rejected:** Hardcoding project-specific build environments, drive substitutions, or bespoke queue-jumping rules into `internal/wslock`, `internal/execjob`, or `ws/exec.locked`.

- **Compatibility Tier Expectations (T0 Transparent — Plan-Level):**
  - Wave 2 extends existing schemas and configs additively:
    - `ws/exec.locked` / `ws-mcp lock`: additive optional parameters (e.g., mode/hold, lightweight probe, QoS/slot overrides where permitted by target-host policy).
    - `~/.werkschaft/sys_lock_profile.json` and global-only `exec.lock_profiles`: additive JSON fields (`slots` / `max_concurrent > 1`, QoS policy fields, `prune` TTL/disk-budget fields) ignored forward-tolerantly by Wave 1 readers.
    - Dashboard `/api/locks` and `/rail/events` `locks` payloads: additive slot-index metadata consumed by Wave 1's N-slot-ready v4 timeline modal without UI rewrite.
  - All T0 claims are plan-level and MUST be source-verified with round-trip tests against `ai-docs/manuals/release-compatibility.md` at `ready/` promotion.

- **Open Questions for `ready/` Promotion:**
  - Zero blocking questions for `todo/` landing.
  - Unnumbered future promotion topics to settle before `ready/` promotion:
    - Exact `N`-slot folder-queue lock protocol (`rank < K` rollback, `K > 1` BFS model-checker bounds, and real-Windows NTFS/APFS re-verification).
    - Exact Windows P-core affinity mask discovery / opt-in config shape vs `JobObjectCpuRateControl` defaults.
    - Exact remote `hold` nesting-guard mechanism (environment sentinel / lock-context propagation) and lightweight remote probe entry point (`ws/exec.locked` mode vs `ws/exec.probe` / CLI flag).
    - Exact `prune` default TTL, disk-budget threshold, and interaction with `Common/<ProjName>` (which must never be pruned by per-workspace cleanup).

## Constraints

- **Required Manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (downstream-first: zero devenv-specific hostnames, `w5090`, `sys_lock.ps1`, or `D:/sys_lock.sh` assumptions in shipped code, schemas, UI, or playbooks)
  - `ai-docs/manuals/release-compatibility.md` (source-backed T0 verification for MCP tools, global config profiles, `sys_lock_profile.json`, and lock protocol markers)
  - `ai-docs/manuals/performance.md` (memory-only daemon projections, 0-open steady-state lock scans, bounded directory entries, I/O-free interactive paths)
  - `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, zero `time.Sleep` test flakes)
  - `ai-docs/manuals/config-settings-ui.md` (global-only profile schema, `config_tuning_catalog.go`, dashboard settings metadata, and all 11 `wsi18n` locale tables)
- **Protocol & Safety Invariants:**
  - Preserves Wave 1's shared-nothing R1–R7 / G1–G6 invariants (OS-anchored lock root, no auto-kill of live unresponsive holders, `Fence(ctx)` domain-emptiness proof before `Release()`).
  - Remote `hold` MUST strictly reject nested `run` calls inside a held session to prevent self-deadlock.
  - Remote `prune` MUST exclude any workspace currently held or queued by an active slot and MUST NEVER delete `<remote_root>/Common/<ProjName>/`.

## Prior Art

- Wave 1 implementation ticket: `261207-feat-ws-exec-locked-folder-queue-ssh-and-queue-ui` (`internal/wslock`, `internal/execjob`, `internal/mcp/toolsot/02_execution.d.ts`, `cmd/ws-mcp`, `internal/wsdashboard` v4 N-slot-ready 12h timeline modal).
- Origin research: `261205-research-exec-resource-governor-and-remote-sys-lock`.

## Phases

### Phase 1: Per-Host Independent N-Slots & Parallel Yield

Replace Wave 1's exclusive `max_concurrent: 1` clamp with configurable per-host N-slot concurrency (`slots: N`) for both local hosts and remote SSH profiles, enabling parallel yield across independent slots while preserving FIFO fairness.

**Scope:**
1. **Slot-Indexed `internal/wslock` Protocol:**
   - Support configurable `slots: N` (`max_concurrent >= 1`) per lane in `~/.werkschaft/sys_lock_profile.json` (and per-profile defaults, e.g., Local 2 slots, remote host 4 slots configured declaratively per machine/profile).
   - Extend the R1/R7 folder-queue protocol with slot-indexed acquisition (`rank < N` admission + deterministic rollback on contention) and FIFO queue promotion as any slot releases.
   - Verify multi-slot safety via bounded `K=2, N=4` (and higher) BFS model checking and real-Windows NTFS / macOS APFS contention tests.
2. **Parallel Yield & Wave 1 UI Integration:**
   - Ensure waiting callers yield cleanly and resume immediately when any of the `N` slots becomes free, without busy-spinning or violating 0-open steady-state scans.
   - Emit slot-indexed holder/waiter state into `/api/locks` and `/rail/events` so Wave 1's data-driven N-slot 12h timeline modal UI renders N parallel slot lanes with zero UI rewrite.

**Verification:**
- `internal/wslock` BFS model checker + `-race` contention tests (FIFO promotion, `rank < N` rollback, parallel yield across `N > 1` slots, Windows NTFS + Unix verification).
- Dashboard `/api/locks` projection test confirming N-slot data shape matches Wave 1's v4 timeline modal contract.

### Phase 2: OS Responsiveness / QoS Protection

Protect interactive desktop and shared remote-host responsiveness when heavy locked jobs run concurrently.

**Scope:**
1. **Windows QoS Containment:**
   - Apply `BELOW_NORMAL_PRIORITY_CLASS` on the `Global\wslock-*` Job Object (`internal/wslock`) so heavy builds never starve interactive UI/editor threads.
   - Add opt-in P-core / CPU affinity and/or Job CPU-rate throttle policy (incorporating local `sys_lock.ps1` responsiveness lessons) configurable per target-host profile, with safe defaults for interactive desktops.
2. **Unix / Remote QoS Containment:**
   - Apply `nice 10` (and optional OS QoS hints such as `taskpolicy -b` / ionice where supported) on Unix/remote locked job supervisors, configurable per profile and defaulting to interactive-safe throttling.

**Verification:**
- Unit and OS-level tests verifying Windows Job priority class / affinity / rate-limit flags and Unix `nice` application on spawned supervisors without breaking `Fence(ctx)` domain emptiness.
- Profile config validation and T0 forward-tolerance tests for QoS fields.

### Phase 3: Remote `hold` & Lightweight Remote Probe

Add `hold` mode for local scripts that drive remote endpoints under a remote slot, plus an unlocked lightweight remote probe for fast checks without consuming heavy build slots.

**Scope:**
1. **Remote `hold` Mode:**
   - Acquire a remote slot on the target SSH profile while executing the command **locally** (e.g., a local orchestration or test script communicating with remote endpoints).
   - Propagate a hold-context sentinel into the held local command environment and strictly reject any nested `ws/exec.locked` / `ws-mcp lock` `run` targeting the same profile/lane inside `hold` (preventing self-deadlock).
   - Release the remote slot cleanly (fencing the local domain on stop/cancel/disconnect).
2. **Unlocked Lightweight Remote Probe:**
   - Provide a lightweight remote `exec` / probe path on configured SSH profiles that bypasses heavy build slot queues (non-blocking, bounded timeout, no workspace sync) for quick status/health checks.

**Verification:**
- Integration tests for `hold` (remote slot held during local command execution, clean release on normal exit and `exec.stop`, strict rejection of nested `run` inside `hold`).
- Integration tests for lightweight remote probe (executes immediately even when all heavy build slots are saturated, never increments build slot counts).

### Phase 4: Remote Workspace Auto-`prune`

Automate cleanup of stale synced remote build workspaces (`<remote_root>/Projects/<ProjName>/<WorktreeKey>__<Lane>/`) via configurable TTL and LRU disk-budget policies.

**Scope:**
1. **TTL / LRU Prune Engine (`cmd/ws-mcp` remote worker / `internal/wslock`):**
   - Track last-used timestamps on `<WorktreeKey>__<Lane>` workspaces and run bounded auto-`prune` (per-profile `ttl` and/or `max_bytes` disk-budget guardrails).
   - **Active-Slot Exclusion:** Never prune any workspace whose `(worktree, lane)` currently has an active holder or queued waiter in the remote lock directory.
   - **Shared Cache Preservation:** Never prune `<remote_root>/Common/<ProjName>/`.
2. **Config & Observability:**
   - Expose declarative `prune` settings on global remote SSH profiles (`config_registry.go`, `config_tuning_catalog.go`, dashboard settings, and all 11 `wsi18n` locale tables) and surface non-fatal prune summaries/errors cleanly.

**Verification:**
- Unit and fake-SSH integration tests covering TTL expiry, LRU eviction under disk budget, strict exclusion of active/queued workspaces, preservation of `Common/<ProjName>`, and `wsi18n` 11-locale parity.
- `GOOS=windows go vet ./...` and full targeted `-race` suite across modified packages.

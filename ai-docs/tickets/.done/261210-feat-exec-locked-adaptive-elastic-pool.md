---
title: "exec.locked 무루트 탄력 풀(Adaptive Elastic Pool), 단일 레인 은닉 및 번들 셋업 문서"
related:
  261209-feat-lock-monitor-trace-dump-and-lane-fallback: "sibling in ready/; both edit Profile.EffectiveLane and the dashboard lock view. Its (2660)/(2665) unconfigured-lane fallback still governs CLI `ws-mcp lock --lane`; MCP callers no longer pass lanes after this ticket"
  261209-feat-locks-remote-declared-lanes-and-lane-visual-separation: "sibling in ready/; both extend wslockremote.Control and lock_view.go slot rows. Whichever lands second reconciles DeclaredLanes with (3291): an elastic lane's declared capacity is max_slots and base_capacity is max_concurrent"
  261209-feat-exec-locked-ga-schema-polish-and-prompt-promotion: "sibling in ready/; both rewrite the exec.locked block in toolsot/02_execution.d.ts and tools_golden.json, and its verification passes `lane`. Whichever lands second reconciles the schema and drops `lane` from its commands"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 1f23ba995fbb2c1f
sage-review-design-reviewed: 1f23ba995fbb2c1f
completed: 2026-12-10
---

# Rootless Adaptive Elastic Pool, Single-Pool Lane Hiding, and Bundled Setup Doc for exec.locked

## Background

`ws/exec.locked` currently exposes a free-form `lane` parameter (`default`, `parallel`, `lite`, etc.). In practice, LLM callers frequently misclassify light vs. heavy workloads, while separate per-lane lock directories prevent lanes from observing one another's load—causing multi-core build hosts (e.g., 24-thread / 125 GiB hosts) to sit idle during I/O-bound or small-package runs while still risking oversubscription when heavy runs collide.

Downstream environments (corporate Windows desktops, non-root Linux build containers without systemd or cgroup v2 delegation, macOS) generally do not have root privileges or delegated cgroup v2 write access. We therefore need a rootless, daemonless **Adaptive Elastic Pool** built directly into `internal/wslock` that expands beyond guaranteed base slots only when host CPU/RAM headroom and cooldown guards permit, hides lane selection from the agent MCP surface transparently (T0), and provides a shipped downstream setup reference so fresh downstream sessions can configure remote/local `exec.locked` profiles without relying on repo-private manuals.

## Decisions

1. **Single-pool MCP surface with T0-transparent `lane` removal (`(3266)=a`, `(3268)=a`, `(3274)=ok`):**
   - Remove `lane` from the advertised `ws/exec.locked` MCP tool schema (`agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`, regenerated into `tools_generated.go` via `go generate ./internal/mcp`, with `testdata/tools_golden.json` refreshed separately using `WS_REGEN_TOOLS_GOLDEN=1 go test ./internal/mcp -run TestToolsGoldenParity` from `agents-plugin-tool/` (agents-plugin-tool/internal/mcp/server_schemas.go#L6; agents-plugin-tool/internal/mcp/tool_golden_test.go)).
   - In `agents-plugin-tool/internal/mcp/server_exec_locked.go`, silently accept and ignore any legacy `lane` argument passed by older callers or prompts, routing all MCP `exec.locked` calls into the single `"default"` pool.
   - Keep the CLI `ws-mcp lock --lane` flag intact for manual operational/administrative use.
   - *Rejected:* Keeping `lane` (`lite`/`parallel`) visible to LLM callers — agents repeatedly misclassify workload weight and split-lane lock directories cannot share host load state.

2. **Rootless, daemonless Adaptive Elastic Pool in `internal/wslock` (`(3268)=a`):**
   - Treat existing `max_concurrent` in `~/.werkschaft/sys_lock_profile.json` as guaranteed base capacity (`base_slots`), and add an optional `elastic` block per lane. Omitting `elastic` preserves 100% existing static lane behavior.
   - Reuse `internal/wsostelemetry.NewHostSampler()` directly inside `wslock` (zero new host daemon, zero root/systemd/cgroup v2 dependency).
   - Admission sequence for non-exclusive requests:
     1. Pre-create the OS execution domain (`setsid` / Windows Job Object) and publish the `waiting` lock record.
     2. If `active + ahead < base_slots`, acquire a `base` slot (`slot_index` in `0..base_slots-1`, `tier: "base"`).
     3. Otherwise, if `elastic` is configured and `active + ahead < elastic.max_slots`, evaluate the 3-way admission guard:
        - **Telemetry warm-up & fail-closed:** `HostSampler` returns `0%` on its initial delta baseline sample; elastic admission MUST remain closed until at least 2 valid (`Status == "ok"`) samples spaced `>= 500ms` populate the rolling `sample_window_sec` average. Any telemetry failure fails closed to `base_slots` only.
        - **Cooldown (anti-thundering-herd):** `now - max(active.acquired_at) >= cooldown_sec` (default `20s`), ensuring one newly admitted job ramps CPU/RAM before the next elastic slot evaluates. Existing ticket-priority conflict resolution in `lock.go` withdraws conflicting higher-ticket claims; it does not itself serialize all admissions to one waiter per cycle (agents-plugin-tool/internal/wslock/lock.go#L679-L750; agents-plugin-tool/internal/wslock/slots.go#L97-L106).
        - **Headroom:** rolling free CPU `>= min_free_cpu_pct` (default `40%`) AND available RAM `>= min_free_ram_gb` (default `16` GiB).
     4. On guard pass, atomically acquire the lowest free `slot_index` (`0..max_slots-1`) with `tier: "base"` if `slot_index < base_slots` else `tier: "elastic"`, recording `acquired_at` (Unix ms).
   - Exclusive requests (`exclusive: true`) wait for and claim exclusivity across all `0..max_slots-1` slots; elastic admission never bypasses exclusivity.
   - *Rejected:* Requiring root/systemd cgroup v2 (`cpu.weight`/`cpu.max`/`memory.high`) delegation or dynamic `cpuset` single-core adjustment — unavailable on non-root Linux build containers and Windows desktops, and dynamic core-count resizing disrupts Go/LLVM/Cargo thread pools.

3. **OS-specific unprivileged priority & runtime control (`(3275)=b`):**
   - **Linux (entry-time static `nice` ladder, zero runtime `renice` loop):**
     - Assign entry-time `nice` strictly from the acquired lowest-free `slot_index`:
       `target_nice = min(19, nice + slot_index * nice_step)`
     - Default `nice_step: 2` (with base `nice: 5`, slots `0..5` receive `nice 5, 7, 9, 11, 13, 15` — ~1.56x CFS weight per slot, draining higher-priority slots faster under full-load contention while still allowing lower slots to consume 100% of idle cores). Configurable in `sys_lock_profile.json` (`0` disables the ladder; `1` gives `5, 6, 7, 8, 9, 10`).
     - Because completed slot `0` is reclaimed by the next waiting job (immediately while `active < base_slots`; above base, once the elastic guard reopens), high-priority slots circulate continuously without permanent `nice=15` lock-in or monotonic ratchet bugs.
     - Platform scope (3292): the ladder applies wherever the entry-time `nice` path runs, Linux and macOS (`nice_unix.go`, `darwin || linux`).
     - *Rejected:* Runtime Linux `renice` loop — non-root Linux lacks `CAP_SYS_NICE` so `nice` can only increase and never recover, causing monotonic ratchet degradation under sustained queues.
     - *Rejected:* Flat two-tier Linux cliff (`5` vs `15`) or `nice_step: 1` as default (`(3275)=b` selected `nice_step: 2`).
   - **Windows (unprivileged Job Object bidirectional dynamic control):**
     - Extend `internal/wslock/qos_windows.go` with `JobObjectCpuRateControlInformation` alongside existing `JobObjectExtendedLimitInformation` tiered fallbacks (graceful degradation if OS/nested-job policy rejects rate control).
     - Profile `nice` is not consulted on Windows today: supervisor creation hard-codes `BELOW_NORMAL_PRIORITY_CLASS` (domain_windows.go `CREATE_SUSPENDED ... BELOW_NORMAL_PRIORITY_CLASS`; qos_windows.go `JOB_OBJECT_LIMIT_PRIORITY_CLASS`) before the slot is known, so the rank-based class below is applied by a Job Object limit update after acquisition and replaces that fixed class; no explicit profile value is overridden.
     - Rank active jobs in the lane by `acquired_at` ascending (FIFO), legacy records without `acquired_at` ranking oldest per (3284):
       - Top `base_slots` active jobs: `BELOW_NORMAL_PRIORITY_CLASS` + `JOB_OBJECT_CPU_RATE_CONTROL_ENABLE | JOB_OBJECT_CPU_RATE_CONTROL_WEIGHT_BASED` with weight `win_base_cpu_weight` (default `8`).
       - Active jobs ranked `>= base_slots`: `IDLE_PRIORITY_CLASS` + `WEIGHT_BASED` with weight `win_elastic_cpu_weight` (default `2`).
     - Run a lightweight 2-second monitor loop (Windows-only) while holding a slot:
       - **Bidirectional FIFO promotion:** when an earlier active job finishes so this job's `acquired_at` rank enters `< base_slots`, immediately promote to `BELOW_NORMAL` + `WEIGHT_BASED(win_base_cpu_weight)` and clear any `HARD_CAP`.
       - **Burst protection with hysteresis:** while ranked `>= base_slots`, if host CPU `>= win_burst_cpu_pct` (default `85%`) for 2 consecutive 2s samples, switch to `JOB_OBJECT_CPU_RATE_CONTROL_ENABLE | JOB_OBJECT_CPU_RATE_CONTROL_HARD_CAP` at `win_burst_hard_cap_pct` (default `25%`, scaled to Win32 `CpuRate = pct * 100`); when host CPU `<= win_burst_cpu_pct - 15%` (`70%`) for 3 consecutive 2s samples, revert to `WEIGHT_BASED(win_elastic_cpu_weight)`.

4. **Literal configuration, on-disk record, remote control, and UI sketches (all T0):**
   - `~/.werkschaft/sys_lock_profile.json` lane schema (new optional `elastic` block; `nice_step` governs Linux ladder, `win_*` fields govern Windows Job Object control):

```json
{
  "lanes": {
    "default": {
      "max_concurrent": 2,
      "nice": 5,
      "elastic": {
        "max_slots": 6,
        "min_free_cpu_pct": 40,
        "min_free_ram_gb": 16,
        "sample_window_sec": 10,
        "cooldown_sec": 20,
        "nice_step": 2,
        "win_base_cpu_weight": 8,
        "win_elastic_cpu_weight": 2,
        "win_burst_cpu_pct": 85,
        "win_burst_hard_cap_pct": 25
      }
    }
  }
}
```

   - On-disk lock `record` (`internal/wslock`):

```go
type record struct {
	// Existing fields unchanged (Version, Identity, Capacity, Priority, Exclusive, Slot, Slots, ...).
	// "slot_index" in this ticket means the existing Slot field (Slots[0]); no new slot field is added.
	AcquiredAt int64  `json:"acquired_at,omitempty"` // Unix ms; 0 on legacy records, handled per (3284)
	Tier       string `json:"tier,omitempty"`        // "base" | "elastic"
}
```

   - Remote control protocol (`internal/wslockremote/control.go`): add optional `Tier string` (`json:"tier,omitempty"`) and `BaseCapacity int` (`json:"base_capacity,omitempty"`) fields, propagated through `cmd/ws-mcp` lock status/events into `internal/wsdashboard`.
   - Dashboard Locks view (`internal/wsdashboard/lock_slot_layout.go`, `assets/dashboard-locks-view.js`, `assets/dashboard-locks.css`): show `base <N> · max <M>` capacity summary when elastic is active (`max_slots > base_slots`) and display a subtle tonal `elastic` / localized `탄력` badge on slots with `tier == "elastic"` (no light-theme backgrounds; follow Material tonal surface tokens).

5. **Bundled downstream setup doc & tuning catalog expansion (`(3273)=a`, `(3274)=ok`):**
   - Add a downstream-safe infra reference document `agents-plugin-wsflow/rsrc/exec-locked-setup.md` (discoverable via `ws/infra.read(name: "exec-locked-setup")`, hash-registered in `agents-plugin-wsflow/rsrc/manifest.json`) documenting:
     - Configuring `exec.lock_profiles` and `exec.lock_sync_excludes` via `ws/config.tune` / settings.
     - Remote SSH build host prerequisites (non-login PATH, key auth, `ws-mcp` binary).
     - Host-side `~/.werkschaft/sys_lock_profile.json` schema (`max_concurrent`, `nice`, `cpu_affinity`, `job_breakaway`, and `elastic` including `nice_step` and Windows `win_*` fields).
     - Step-by-step verification and troubleshooting.
   - Update `agents-plugin-tool/internal/mcp/config_registry.go` descriptions consumed by `config_tuning_catalog.go` (agents-plugin-tool/internal/mcp/config_registry.go#L621-L635) for `exec.lock_profiles` and `exec.lock_sync_excludes` to document the key nested fields and point callers to `ws/infra.read(name: "exec-locked-setup")`.
   - *Deferred (`(3273)=a`):* The dedicated read-only sustained `wsflow-guide` playbook agent is tracked in a separate topic/ticket and will reuse `exec-locked-setup.md` directly.

6. **Compatibility Tier — T0 transparent (`(3274)=ok`):**
   - **MCP `ws/exec.locked`:** `toolsot/02_execution.d.ts` removes advertised `lane`; `server_exec_locked.go` ignores legacy `lane` arguments and routes to `"default"`. Old callers passing `lane` continue working without error on both the direct `tools/call` path and the `ws/do` path; `ws/do` preflight rejects arguments absent from the generated schema (agents-plugin-tool/internal/mcp/do_tool.go `strictDoArguments`), so the preflight allowlist entry of (3283) is required alongside handler tolerance. Scheduling semantics change for legacy callers: a passed `lane` no longer selects a separate pool, and on profile-less hosts or hosts with no declared `default` lane all MCP jobs share one 1-slot `default` pool ((3285)=a). This is a behavior change with no wire, schema-decode, or on-disk break, so the tier stays T0. New callers omitting `lane` work on old binaries (which already default empty `lane` to `"default"` in `wslock/lane.go`).
   - **`sys_lock_profile.json`:** `internal/wslock/profile.go` decodes with standard `encoding/json` (ignores unknown fields), so old binaries ignore `elastic` and enforce `max_concurrent`.
   - **On-disk `record`:** `acquired_at` and `tier` use `omitempty`; old binaries ignore them, and new binaries treat a legacy record without `acquired_at` as past cooldown and oldest in FIFO rank (per (3284); file `mtime` is not usable because every heartbeat touches it) and derive `tier` from `slot_index < base_slots`.
   - **`wslockremote.Control`:** optional JSON fields (`tier`, `base_capacity`) are ignored by old peers.
   - Patch-compatible (`0.55.x`); no minor bump or T3 boundary required.

7. **(3286) Invalid `elastic` values clamp with a notice, never fail the load:** Each out-of-range `elastic` field clamps to its nearest bound (Constraints / Validation boundaries) and appends a `wslock: lane %q elastic.<field>=<v> ...; clamping to <bound>` notice to the `EffectiveLane` notice string. `max_slots < max_concurrent` clamps to `max_concurrent` (elastic effectively off), `max_slots > 64` clamps to `MaxLaneSlots`, and a non-positive `sample_window_sec` takes its default `10`. Technical: clamp-with-notice over rejecting the profile - `EffectiveLane` already clamps `max_concurrent`, `cpu_affinity`, and `nice` with notices and `LoadProfile` never aborts a lock acquisition over operator config (agents-plugin-tool/internal/wslock/profile.go `EffectiveLane`).
   - *Rejected:* Rejecting the lane or the whole profile on an invalid `elastic` value - would break the profile-load convention and fail acquisitions over an operator typo.

8. **(3283) Legacy `lane` tolerated by `ws/do` preflight as well as the handler:** Add `name == "exec.locked" && key == "lane"` to the undeclared-argument allowlist in `strictDoArguments` (agents-plugin-tool/internal/mcp/do_tool.go), alongside the existing tolerated keys (`compact` `lead_summary`, `playbook.render` `tier_override`). Without it, preflight rejects a legacy `ws/do` script with `unknown argument: lane` before the handler runs, breaking the T0 promise of (3274)=ok.
   - *Rejected:* Keeping `lane` declared (deprecated) in the schema - contradicts (3266)=a.

9. **(3284) Cross-process serialization of elastic admission (no new on-disk lock file):** Every guard-path admission - any admission made when the base count rule `active + ahead < base_slots` does not admit, whatever `slot_index` it lands on - follows three rules: only the queue head (`occupancy.ahead == 0` in `AcquireWithOptions`) may claim; `acquired_at` and `tier` are written in the same record write as the tentative `held` phase; the existing gate scan withdraws a tentative guard-path claim when a smaller-ticket held record (tentative included) has `acquired_at` within `cooldown_sec`. Legacy records without `acquired_at` count as past cooldown (excluded from `max(active.acquired_at)` and from withdrawal) and rank oldest in Windows FIFO, ordered by ticket among themselves. `AcquireOptions.Capacity` is `max_slots` (3291). Technical: the existing conflict resolution (`conflictsWithSmaller`, the waiting `count+ahead` check) withdraws only slot-overlapping claims, so without these rules two waiters reading the same cooldown state could take different slots together; a later waiter always sees an earlier one either as `ahead` (still waiting) or as a held record with a fresh `acquired_at` (cooldown). Uncertainty: a legacy holder that has just acquired does not hold off one elastic admission; legacy binaries take only base capacity, and the window closes once every binary writes `acquired_at`.
   - *Rejected:* Scoping the rules to slots `>= base_slots` only - lowest-free-index assignment lands a guard-path claim below `base_slots` whenever base-index holders finish first (holders at 0, 2, 3, 4 with base 2: head A takes slot 1 and a non-head waiter B takes freed slot 0 inside A's cooldown, with no overlap and no elastic label), breaking both the cooldown and FIFO order.
   - *Rejected:* File `mtime` as the legacy `acquired_at` - `Lease.heartbeat` calls `touchFile` every tick (lock.go `heartbeat`; domain_linux.go `utimensat`; domain_windows.go file-time update), so every legacy holder looks just acquired: cooldown never elapses in a mixed-version period and legacy holders always rank newest.
   - *Rejected:* A first-observed-time stand-in - process-local, so peers disagree on cooldown and their gate decisions diverge.
   - *Rejected:* A separate elastic-admission lock file - a new on-disk artifact and cross-version surface that head-of-queue gating makes unnecessary.

10. **(3285)=a Profile-less hosts and hosts without a declared `default` lane merge into the single `default` pool:** Routing every MCP call to `"default"` ((3266)=a) applies even when the profile is missing or declares no `default` lane; those hosts run MCP `exec.locked` jobs through one 1-slot `default` pool, where today each lane gets its own exclusive 1-slot pool. For MCP callers this supersedes the concern behind 261209-feat-lock-monitor-trace-dump-and-lane-fallback (2665), which still governs CLI `ws-mcp lock --lane` resolution. `exec-locked-setup.md` documents declaring a `default` lane with `max_concurrent` and `elastic` to restore parallelism.
   - *Rejected:* (b) Honoring a legacy `lane` argument when the profile declares no `default` lane - protects only scripts written before the lane was hidden and adds a second routing path.
   - *Rejected:* (c) An implicit larger base for an undeclared `default` lane - changes bare-host behavior for every caller and contradicts the existing 1-slot exclusive default.

11. **(3291) Elastic lane capacity projection:** for a lane with `elastic` configured, the lock capacity (`AcquireOptions.Capacity`, the projected slot rows, and any declared-lane capacity) is `max_slots`, and `base_capacity` carries `max_concurrent`. Technical: `max_slots` over `max_concurrent` as the row count - slot indices run to `max_slots-1`, so sizing rows by the base would fold elastic history bars onto base rows (`slot_index % visibleSlots` in 261209-feat-locks-remote-declared-lanes-and-lane-visual-separation), and a `Capacity` below `max_slots` makes the gate's `len(slots)+count > capacity` check (slots.go) refuse every elastic claim.
   - *Rejected:* Declaring the base as the lane capacity and carrying `max_slots` separately - every existing reader that sizes by capacity would misplace elastic slots.

12. **(3292) Unix ladder platform scope:** the `nice_step` ladder applies to Linux and macOS alike, through the shared `nice_unix.go` (`darwin || linux`) entry-time path. Technical: shared path over Linux-only - `nice` semantics and the non-root increase-only limit are the same on macOS, and a Linux-only branch would add a platform split with no behavioral reason.
   - *Rejected:* A Linux-only ladder.

13. **(3293) Host sampler lifetime:** open one `wsostelemetry.NewHostSampler()` per acquisition attempt, lazily, the first time that attempt evaluates the elastic guard; keep it while waiting and, on Windows, for the holder's 2s monitor; `Close()` it on release or context cancel. Attempts that never reach the guard path (static lanes, or admitted by the base count rule) open none. Technical: per-attempt over a process-wide shared sampler - each `ws-mcp lock` controller already runs one acquisition per process, so a shared sampler buys nothing and would outlive the lock it serves; on Linux the sampler holds 3 `/proc` files open for its lifetime (wsostelemetry/host_linux.go `NewHostSampler`), so closing on release keeps descriptors bounded.
   - *Rejected:* A fresh sampler per guard evaluation - the first sample is a 0% delta baseline, so warm-up would never complete.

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

- **Implementation convention manuals (read before editing matching paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` — `exec-locked-setup.md` and catalog strings MUST be strictly downstream-first (never reference repo-private hostnames like `w5090`, private manuals under `ai-docs/manuals/`, or this repo's layout).
  - `ai-docs/manuals/skill-authoring.md` & `ai-docs/manuals/wsflow-mirroring.md` — follow rsrc authoring rules and regenerate `agents-plugin-wsflow/rsrc/manifest.json` via `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`.
  - `ai-docs/manuals/ws-mcp.md` & `ai-docs/manuals/release-compatibility.md` — regenerate `tools_generated.go` via `go generate ./internal/mcp`, update `testdata/tools_golden.json`, and preserve T0 compatibility across all 4 cross-version surfaces.
  - `ai-docs/manuals/config-settings-ui.md` — keep catalog, manifests, and settings translations consistent if any settings-UI text is touched.
  - `ai-docs/manuals/performance.md` — reuse `wsostelemetry.NewHostSampler()` persistent FDs; do not add redundant per-poll file I/O or unthrottled directory scans.
  - `ai-docs/manuals/testing.md` — use injectable clocks/samplers and event-driven synchronization in tests; no fragile sleeps or wall-clock flakiness.
  - `ai-docs/manuals/dashboard-style.md` & `ai-docs/manuals/live-ui-workflow.md` — Locks view assets are plain JS/CSS under `internal/wsdashboard/assets/` (`dashboard-locks.js`, `dashboard-locks-view.js`, `dashboard-locks.css`), with VM test `frontend/src/lock-view-wheel.test.ts`; use canonical tonal surface tokens.
- **Validation boundaries:**
  - Validate `elastic` config bounds (`max_slots >= max_concurrent` and `<= 64`, `0 <= min_free_cpu_pct <= 100`, `min_free_ram_gb >= 0`, `sample_window_sec > 0`, `cooldown_sec >= 0`, `0 <= nice_step <= 19`, `1 <= win_base_cpu_weight <= 9`, `1 <= win_elastic_cpu_weight <= 9`, `1 <= win_burst_cpu_pct <= 100`, `1 <= win_burst_hard_cap_pct <= 100`); clamp invalid values with notices per (3286).
  - Do not remove or break `ws-mcp lock --lane` CLI behavior.
  - Do not introduce a dedicated `wsflow-guide` playbook in this ticket (separate ticket per `(3273)=a`).
- **Hold nesting (knock-on of (3266)=a):** with one MCP pool, any `exec.locked` nested inside an active `mode: "hold"` on the same host and root is always refused; the `HoldNestingError` hint "or use a distinct lane" (wslockremote/holdctx.go) no longer helps MCP callers.
- **Rollout (host configuration outside the repo, (3285)=a):** when this ships, fold the owner build host's `parallel` (2) and `lite` (4) lane capacity into its `default` lane (`max_concurrent` plus `elastic.max_slots`) in that host's `~/.werkschaft/sys_lock_profile.json`; otherwise MCP jobs there drop from up to 8 concurrent across lanes to `default`'s 2 base slots plus elastic. Worker notes that prescribe `lane: 'parallel'|'lite'` become no-ops and should be retired. Report both as follow-ups in the Phase 2 Result; the shipped setup doc names no host.

## Prior Decisions

- 261209-feat-lock-monitor-trace-dump-and-lane-fallback (2026-12-09, Decisions): "Rejected: Falling back to an implicit 1-slot default pool when none is declared." — bearing: contradiction-candidate
- 3738f5a1d (2026-12-10, commit): "--project now defaults to the git common-root basename resolved via wsstate" — bearing: constrains
- 86d91e6d6 (2026-12-09, commit): "Reuse canonicalRoot and ensureDir/checkedPath to reject symlink escapes without duplicating confinement logic." — bearing: constrains
- 6d2aba3ca (2026-12-09, commit): "fix(wslock): leave Unix payload priority unchanged by default" — bearing: constrains
- fc8b2c824 (2026-12-08, commit): "Only conflicting lower-ticket claims trigger withdrawal" — bearing: constrains
- 67f917917 (2026-12-08, commit): "feat(dashboard): show per-lane slots and execution badges" — bearing: supports
- eecd32366 (2026-12-07, commit): "the holder owns the ws-mcp lock controller; the daemon only projects" — bearing: constrains
- 248d744b2 (2026-12-07, commit): "R1-R7/G1-G3 protocol behavior remains identical to the verified prototype." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslock/, internal/mcp/, internal/wslockremote/control.go, internal/wsdashboard/, agents-plugin-wsflow/rsrc/exec-locked-setup.md |
| scope.surface | cross-module | wslock admission and OS controls project through CLI, remote Control, MCP schema and dashboard |
| scope.new_public_symbol | yes | Proposed wslock.ElasticProfile, LaneProfile.Elastic, Control.Tier and Control.BaseCapacity |
| scope.new_type_contract | yes | Optional elastic config, acquired_at/tier records, tier/base_capacity wire fields and lane schema removal |
| scope.test_surface | existing | internal/wslock/slots_concurrent_test.go, lane_profile_test.go, qos_windows_test.go; internal/mcp/server_exec_locked_test.go; frontend/src/lock-view-wheel.test.ts |
| complexity.reuse_points | confirmed | Read Lock.AcquireWithOptions, laneOccupancy, LoadProfile/EffectiveLane, NewHostSampler/cpuDelta, applyJobLimitsWithBaseMask and ReadInfraForPackage |
| complexity.side_effect_risk | high | Admission expands concurrent workload count and changes process/job scheduling |
| risk.correctness | high | Cross-process cooldown, mixed capacities, exclusivity and FIFO promotion must remain coherent |
| risk.fit | high | Single MCP pool intersects the ready lane-fallback contract; sampler and QoS have existing lifecycle constraints |
| risk.test | high | Concurrent admission, injectable telemetry/clock, Windows Job controls and mixed-version readers require independent coverage |
| risk.security_or_contract | high | T0 claim spans legacy lane callers, shared lock records, profile decoding and remote wire fields |

## Phases

### Phase 1: Rootless Adaptive Elastic Pool Engine in `internal/wslock`

Implement the core elastic slot admission, OS-specific priority/rate scheduling, and on-disk record extensions in `internal/wslock`:

1. **Profile schema (`profile.go`):**
   - Add optional `Elastic *ElasticProfile` to lane configuration with fields matching the literal JSON schema in `## Decisions` (`max_slots`, `min_free_cpu_pct`, `min_free_ram_gb`, `sample_window_sec`, `cooldown_sec`, `nice_step`, `win_base_cpu_weight`, `win_elastic_cpu_weight`, `win_burst_cpu_pct`, `win_burst_hard_cap_pct`) and documented defaults (`nice_step: 2`, `min_free_cpu_pct: 40`, `min_free_ram_gb: 16`, `sample_window_sec: 10`, `cooldown_sec: 20`, `win_base_cpu_weight: 8`, `win_elastic_cpu_weight: 2`, `win_burst_cpu_pct: 85`, `win_burst_hard_cap_pct: 25`).
   - Preserve exact static behavior when `elastic == nil` or `max_slots <= max_concurrent`.

2. **On-disk record & elastic admission guard (`lock.go`, `slots.go`):**
   - Add `AcquiredAt int64` (`json:"acquired_at,omitempty"`) and `Tier string` (`json:"tier,omitempty"`) to lock records; treat `AcquiredAt == 0` legacy records as past cooldown and oldest in FIFO rank (3284).
   - Integrate `internal/wsostelemetry.NewHostSampler()` behind a narrow injectable interface for deterministic tests:
     - Maintain rolling samples across `sample_window_sec`, requiring `>= 2` valid `Status == "ok"` samples spanning `>= 500ms` before opening elastic admission; fail closed to `base_slots` on errors or insufficient warm-up.
     - Enforce cooldown (`now - max(active.acquired_at) >= cooldown_sec`), free CPU `>= min_free_cpu_pct`, and free RAM `>= min_free_ram_gb`. `HostSample` has no available-RAM field: compute free RAM as `MemTotalBytes - MemUsedBytes`.
     - Sampler lifetime per (3293): one sampler per acquisition attempt, opened lazily on the first guard evaluation, closed on release or cancel. The existing 50 ms waiter re-check loop (lock.go) re-evaluates the guard, so no new file watcher is needed.
     - Assign lowest free `slot_index` (`0..max_slots-1`); preserve full exclusivity for `exclusive: true` across the whole `0..max_slots-1` range and serialize every guard-path admission (base count rule not admitting, any `slot_index`) per (3284): only the queue head (`ahead == 0`) may claim, `acquired_at` and `tier` land in the same write as the tentative `held` phase, and the gate scan withdraws a tentative guard-path claim when a smaller-ticket held record's `acquired_at` is within `cooldown_sec` (legacy records without `acquired_at` count as past cooldown). Pass `max_slots` as `AcquireOptions.Capacity` when `elastic` is configured (3291).

3. **OS scheduling (`nice_unix.go`, `qos_windows.go`):** (Existing Unix entry-time priority handling: agents-plugin-tool/internal/wslock/nice_unix.go; neither `qos_linux.go` nor `qos_unix.go` exists in `rg --files agents-plugin-tool/internal/wslock`.)
   - **Linux and macOS (3292):** Compute entry-time `target_nice = min(19, baseNice + slotIndex*niceStep)` in the shared `nice_unix.go` path (zero runtime `renice` loop). Apply on slot entry.
   - **Windows:** Implement `JobObjectCpuRateControlInformation` (`WEIGHT_BASED` and `HARD_CAP`) in `qos_windows.go` with graceful fallback when restricted. After acquisition, update the Job Object priority-class limit (supervisor creation still starts at `BELOW_NORMAL` before the slot is known) and set the initial class/weight from FIFO `acquired_at` rank (legacy records rank oldest; `< base_slots` -> `BELOW_NORMAL` + `win_base_cpu_weight`; `>= base_slots` -> `IDLE` + `win_elastic_cpu_weight`), and run the 2s monitor goroutine for bidirectional FIFO promotion (clearing any `HARD_CAP` on promotion) and burst `HARD_CAP` hysteresis (2 consecutive samples `>= win_burst_cpu_pct` -> `HARD_CAP win_burst_hard_cap_pct`; 3 consecutive samples `<= win_burst_cpu_pct - 15%` -> revert to `WEIGHT_BASED(win_elastic_cpu_weight)`). Stop the monitor cleanly on release/context cancel. The 2s rank scan reuses the cached peer-record handles and generation check from fc8b2c824 (zero record opens when no generation changed); no per-tick re-read of unchanged records.

4. **Verification (Phase 1):**
   - Deterministic unit & `-race` tests for `internal/wslock` (with fake clock + fake host sampler): warm-up fail-closed (`< 2` samples / `< 500ms` / error), 3-way guard pass/reject, cooldown anti-stampede across concurrent waiters (two waiters reading the same cooldown state admit at most one guard-path claim; a non-head waiter never takes a guard-path slot, including a freed slot below `base_slots` - the holders 0, 2, 3, 4 / base 2 / max 6 interleaving; gate-scan withdrawal of a tentative guard-path claim inside another's cooldown), legacy records without `acquired_at` treated as past cooldown and oldest in FIFO rank even while their heartbeat refreshes the file `mtime`, `Capacity == max_slots` admitting elastic claims at the gate, exclusive lock isolation across elastic slots, Linux `min(19, nice + slot_index * nice_step)` ladder across `nice_step` values (`0`, `1`, `2`, clamping at `19`), and Windows FIFO promotion + 2-up / 3-down burst `HARD_CAP` state-machine transitions.
   - Cross-compile `GOOS=windows go vet ./internal/wslock/...` and Linux `go test -race ./internal/wslock/...`.

### Result (0e80f9fb4) - 2026-12-10

Landed on `impl/develop/cried-panda-blitz` (`3ead9f959..0e80f9fb4`):

- `28d18a825` spine: `elastic.go` adds `ElasticProfile`, `EffectiveElastic`, documented defaults, `TierBase`/`TierElastic`, `EffectiveConfig.Capacity()`, and `SlotNice(slot)`. It also adds `LaneProfile.Elastic`, the record fields `acquired_at`/`tier` (`omitempty`), and the `AcquireOptions.Elastic`/`BaseSlots` fields.
- `f9312e728` profile resolution: every elastic field is clamped with a `wslock:` notice. `sample_window_sec <= 0` falls back to the default. Elastic is disabled when `max_slots <= max_concurrent`, and the static path stays byte-identical.
- `92e3bf0d2` admission: a host window behind an injectable `Options.HostSampler` with a fake `Options.Clock`. It discards the first baseline sample, needs `>= 2` ok samples spanning `>= 500ms`, and fails closed. A guard-path claim requires `ahead == 0`, cooldown, free CPU, and free RAM (`MemTotalBytes - MemUsedBytes`). `acquired_at` and `tier` land in the same tentative `held` write. The gate scan withdraws a guard-path claim when a smaller-ticket holder is inside cooldown. Legacy `acquired_at == 0` records count as past cooldown and rank oldest. There is one lazy sampler per attempt, closed on finish.
- `3da20ecaf` `ws-mcp lock` wiring: passes `Capacity()` / `BaseSlots` / `Elastic` and applies the entry-time nice ladder `min(19, nice + slot*nice_step)`.
- `f082ad4c4` Windows QoS: the Job Object CPU rate control is weight-based. Base rank gets `BELOW_NORMAL` plus `win_base_cpu_weight`, and elastic rank gets `IDLE` plus `win_elastic_cpu_weight`. A 2s FIFO-rank monitor reuses the generation-cached peer records, so it does zero opens when nothing changed. Burst `HARD_CAP` engages after 2 samples at or above the threshold and reverts after 3 samples at or below `win_burst_cpu_pct - 15`, and promotion clears the cap. The monitor joins before Release teardown, and Apply is refused after the domain closes. Restricted or unsupported domains fall back to static behavior with one notice per lease.
- `0e80f9fb4` review fix: `sample_window_sec` and `cooldown_sec` are capped at 86400 s so the Duration conversion cannot overflow negative and disable the cooldown.

Verification:
- w5090 `go test -race -count=1 ./internal/wslock/...` passed at `f082ad4c4`.
- w5090 `go test ./internal/wslock/ -count=1` passed at `0e80f9fb4`.
- `GOOS=windows go vet ./internal/wslock/...` passed, and so did `GOOS=darwin go vet`.
- `GOOS=windows go test -c ./internal/wslock/` compiles.
- `go test ./cmd/ws-mcp/ -run 'Lock|lock'` passed.
- `go build ./...` succeeded with 0 warnings.
- Windows QoS tests compile only. They were not executed natively.

Review (lite):
- `code-review-lite` raised 1 Important, the duration overflow, which is fixed in `0e80f9fb4`.
- `code-review-performance:medium` came back clean.

Decisions:
- The 86400 s ceiling is new; the ticket set no upper bound, and it follows the clamp-with-notice convention.
- When the monitor's rank scan fails, the initial rank defaults to `BaseSlots`, the elastic class (fail toward low priority).

### Phase 2: Single-Pool MCP Schema, Remote/Dashboard Projection, and Bundled Setup Doc

Build on Phase 1's `wslock` types and behavior to hide `lane` on the MCP surface, project elastic tier/capacity to remote clients and the dashboard, and ship the downstream setup reference:

1. **MCP single-pool `lane` hiding (T0):**
   - Remove `lane` from `ws.exec.locked` in `agents-plugin-tool/internal/mcp/toolsot/02_execution.d.ts`, run `go generate ./internal/mcp`, update `internal/mcp/testdata/tools_golden.json`, and pass `tsc --noEmit -p toolsot/tsconfig.json`.
   - In `internal/mcp/server_exec_locked.go`, accept and silently ignore any incoming `lane` field (routing to `"default"`), preserving T0 compatibility with older callers/prompts. Keep `ws-mcp lock --lane` CLI untouched.
   - Add `exec.locked`/`lane` to the `strictDoArguments` undeclared-argument allowlist in `internal/mcp/do_tool.go` (3283).
   - Reword the `HoldNestingError` hint in `internal/wslockremote/holdctx.go` so it no longer suggests a distinct lane to MCP callers: run nested work unlocked inside the hold, or release the hold first. Update its tests.
   - Update affected MCP tests and add a T0 regression test verifying `ws/exec.locked` omits `lane` from its schema yet succeeds and routes to `"default"` when a legacy caller passes `lane: "parallel"` or `lane: "lite"`, on both the direct `tools/call` path and the `ws/do` path (no `unknown argument: lane` preflight refusal).

2. **Remote control & Dashboard Locks UI projection:**
   - Extend `internal/wslockremote/control.go` (and `cmd/ws-mcp` relay) with optional `Tier` and `BaseCapacity` fields (`omitempty`, T0 unknown-field-safe).
   - Wire `tier` and `base_capacity` through `internal/wsdashboard` (`lock_view.go`, `lock_slot_layout.go`, `lock_stream.go`) and update `assets/dashboard-locks-view.js` / `assets/dashboard-locks.css` to render `base <N> · max <M>` when elastic is configured and a tonal `elastic` / `탄력` badge on elastic slots.

3. **Bundled downstream setup doc & tuning catalog:**
   - Create `agents-plugin-wsflow/rsrc/exec-locked-setup.md` (downstream-safe, zero repo-private leakage) documenting `exec.lock_profiles`, `exec.lock_sync_excludes`, SSH setup, `~/.werkschaft/sys_lock_profile.json` (including `elastic`, `nice_step`, and Windows `win_*` fields), and verification. State that every MCP `exec.locked` call runs in the `default` pool, that a missing profile or undeclared `default` lane means one job at a time, and show declaring `default` with `max_concurrent` and `elastic` to restore parallelism ((3285)=a). State that an `exec.locked` call nested inside an active `mode: "hold"` on the same host and root is refused, and that nested work runs unlocked inside the hold.
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` via `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -count=1 -run TestRegenerateShippedManifest`.
   - Update `internal/mcp/config_registry.go` descriptions consumed by `config_tuning_catalog.go` (agents-plugin-tool/internal/mcp/config_registry.go#L621-L635) for `exec.lock_profiles` and `exec.lock_sync_excludes` to document key nested fields and point to `ws/infra.read(name: "exec-locked-setup")`.

4. **Verification (Phase 2):**
   - Run `go test -race` across `./internal/mcp/...`, `./internal/wslockremote/...`, `./internal/wsdashboard/...`, `./internal/wsrsrc/...`, and `./cmd/ws-mcp/...` (including `TestShippedManifestUpToDate`, `TestToolCatalog*`, `toolsot` typecheck, and `ws/infra.read("exec-locked-setup")` read test).
   - Run frontend VM tests (`frontend/src/lock-view-wheel.test.ts` plus unit coverage for elastic badge / `base · max` rendering in `dashboard-locks-view.js`).
   - Run `GOOS=windows go vet ./...` and confirm clean build on both Linux and Windows targets.

### Result (aa40855b2) - 2026-12-10

Landed on `impl/develop/cried-panda-blitz` (Phase 2 commits within `f082ad4c4..aa40855b2`):

- `0b7ef9d57` MCP lane hiding (T0):
  - `lane` is removed from the `exec.locked` toolsot schema; `tools_generated.go`, `tools_golden.json` and the return-shape baseline are regenerated.
  - The handler ignores any incoming `lane` and routes to `default`. Both the `ws/do` strict-argument allowlist and the direct `tools/call` argument check accept a legacy `lane`.
  - The `HoldNestingError` hint now says to run nested work unlocked inside the hold, or release the hold first.
  - A regression test covers `parallel`, `lite`, unknown, and non-string legacy lanes on both paths.
- `4511b931c` Go projection: optional `tier`/`base_capacity` (omitempty) flow through `wslockremote.Control`, `cmd/ws-mcp` wake/relay (`Capacity()` plus base only when elastic), the `wslock` snapshot, the `wslockview` projector, `wslockhistory`, and the dashboard lock wake, view and slot layout. Static lanes emit neither field.
- `3a3c35a86` Locks UI:
  - The capacity chip reads `base N · max M` (`js.lk.slot.cap_elastic`).
  - A tonal `lk-badge is-elastic` badge appears for `tier: "elastic"` (`js.lk.badge.elastic`; ko `탄력`).
  - The keys are in all 11 locale tables, and `frontend/src/lock-view-elastic.test.ts` covers them.
- `5bf87a4d9` bundled `agents-plugin-wsflow/rsrc/exec-locked-setup.md`, readable via `ws/infra.read(name: "exec-locked-setup")`. It is downstream-safe: no repo-private hosts or paths.
- `4206b3dc2`:
  - The `exec.lock_profiles` and `exec.lock_sync_excludes` descriptions are shared by the registry and the tuning catalog, name the key nested fields, and point to the setup doc. Translations are updated.
  - The rsrc manifest is regenerated; only the new entry was added.
  - A `wsdoc` test checks the infra read.
  - The full-lead catalog is 29,876 B, under the 30,000 B cap.
- `bd419e151` and `aa40855b2` are the review fix. `lock_history` keeps `tier`/`base_capacity` in two schema-1 columns that the baseline writer never assigns: it names its columns explicitly at `3ead9f959` `wslockhistory/store.go:125,451`.
  - The columns are added idempotently on Open, and `user_version` stays 1.
  - Reopening overlays the column values, so a baseline rewrite of `entry` no longer loses them.
  - A mixed-version regression covers this, and `ai-docs/manuals/release-compatibility.md` row 45 records it as T0.

Verification (w5090 unless noted):
- `go test -race -count=1` passed for:
  - `./internal/wslock/... ./internal/wslockremote/... ./internal/wslockview/... ./internal/wslockhistory/... ./internal/mcp/...` (mcp 770 s)
  - `./internal/wsrsrc/... ./internal/wsdoc/... ./internal/wsi18n/... ./cmd/ws-mcp/...` (cmd/ws-mcp 1064 s)
  - `./internal/wsdashboard/` with Browser tests and `TestRefreshTickSkipsUntilAKeyPartChanges` skipped (1992 s)
  - the locks browser and node tests: `TestFrontendLocksNodeSuite`, `TestLocksTimelineBrowser`, `TestLocksTimelineShortcutBrowser`, `TestLocksTelemetryBrowser`
- Frontend: `node frontend/build.mjs --install` succeeded; `node --test src/lock-view-elastic.test.ts src/lock-view-wheel.test.ts` passed 11/11; `npm --prefix frontend run typecheck` passed.
- `generate-package-assets.py --check` passed.
- Local `GOOS=windows go vet ./...` and native vet of the lock and dashboard packages passed with 0 warnings.
- Leaf-targeted runs passed for wslockremote, the mcp `ExecLocked|Golden|ReturnShape|ToolCatalog|Config|Infra|Do` tests, and `tsc --noEmit -p internal/mcp/toolsot/tsconfig.json`.
- Pre-existing failures that this branch does not touch:
  - Running the whole `wsdashboard` Browser set on w5090 fails across board, chat, companion and conversation tests. 8 sampled failures also fail at base `3ead9f959`. The full run hits its 45 m timeout at `TestDesktopUpdateBrowser`.
  - `TestRefreshTickSkipsUntilAKeyPartChanges` (`stream_cache_test.go`, untouched) exceeds 10 m without `-short`.

Review (lite):
- `code-review-lite` raised 1 Important: history tier/base_capacity were lost on baseline rewrites. Fixed in `bd419e151` and `aa40855b2`.
- `code-review-performance:medium` came back clean.

Decisions:
- Pool sizing for MCP callers now lives only in each host's `sys_lock_profile.json` `lanes.default`. The terminal CLI `--lane` is unchanged.
- Registry and tuning-catalog descriptions share one source.

Rollout follow-ups (not in scope):
- Fold the owner build host's existing `parallel` (2) and `lite` (4) lane capacity into its `default` lane (`max_concurrent` + `elastic.max_slots`).
- Retire worker notes that prescribe `lane: 'parallel'|'lite'`; those values are now ignored.
- `ai-docs/manuals/ws-mcp.md` still describes lane selection in its Locked Execution section.


## Resolution (2026-12-10)

Adaptive elastic pool engine, single-pool MCP lane hiding, remote/dashboard tier+base_capacity projection, and bundled exec-locked-setup doc landed; both phases have Results.

---
title: "원격 exec.locked 영구 디스크 가드·백킹 마운트 사전 차단 및 prune 관측성 강화"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 89d4170c2ec919cd
sage-review-completeness-reviewed: 89d4170c2ec919cd
promoted: 2027-01-01
completed: 2027-01-02
---

# Remote exec.locked Permanent Disk Guard, Backing-Mount Admission Gate, and Prune Observability

## Background

Remote `exec.locked` build lanes (such as WSL2 Linux build hosts backed by a host Windows VHDX drive) can exhaust the host backing filesystem even when the remote Linux virtual filesystem still reports free space.

A source audit of `agents-plugin-tool/internal/wslockremote/` and `agents-plugin-tool/cmd/ws-mcp/` (`develop` `6871216aa0`, baseline `v0.57.1`, and pinned protocol-1 remote worker `fd3f6f1d`) established that `ws-mcp` already implements six best-effort remote controls (`prune_ttl_hours`, `prune_max_bytes`, `prune_min_free_bytes`, `prune_cache_subpaths`, `prune_cache_max_bytes`, and advisory `warn_free_bytes`) plus managed `.ws-go-build` trimming (`20 GiB` cap, `80%` target, `6h` protect window). Five concrete gaps remain:

1. **Advisory-only, single-point free-space check:** `warn_free_bytes` (`cmd/ws-mcp/lock_remote_freespace.go`) runs once at worker entry and explicitly lets the job continue on both low space and syscall errors. There is no hard admission refusal and no re-check after queue wait (pre-sync) or after sync (pre-launch).
2. **No backing-drive / extra-mount checks:** Free-space checks query only the filesystem containing `remote_root` (`o.Root`), so a WSL2 guest cannot detect low host backing-drive space (e.g., `/mnt/c`) unless additional mount paths are checked.
3. **Silent prune failures and unread notices:** Detached background pruning (`cmd/ws-mcp/lock_remote_prune_worker.go`, `lock_remote_prune.go`) stamps `.ws-prune-last` after validation/guard checks but before cache/workspace passes (so a failure after that stamp update consumes the full `1h` window; earlier validation/guard/root errors do not), exits `0` on failure, writes `.ws-prune-notice` (capped at 8,000 bytes) with no production reader, and never clears stale notices after subsequent clean sweeps.
4. **Incremental workspace and shared-cache accumulation:** Omitted `sync_mode` defaults to `incremental` (`internal/wslockremote/control.go`), leaving finished workspaces until background `168h` pruning, and out-of-workspace shared caches (e.g., Cargo/npm/Go caches outside `remote_root/.ws-go-build`) are not covered by `prune_cache_subpaths`.
5. **Strict-map compatibility trap on `exec.lock_profiles`:** `v0.57.1` strictly decodes `exec.lock_profiles` on writes (`internal/wsconfig/lock_profiles_test.go`), so adding new nested fields inside `exec.lock_profiles` triggers a T3 whole-map write refusal for older binaries.

## Decisions

- **Declared managed-cache consumers (`(10947)=A`, `(10950)=A`, clarified by the lead on 2027-01-01):** Every profile using the same managed root must list its path in `shared_cache_budgets` with a per-profile byte cap. The `.ws-managed-cache` assertion `native-inherited-leases-only` excludes undeclared profiles, detached or breakaway processes, and external consumers. Any such user makes the root ineligible. Acquire shared leases only for declared roots. Jobs without budgets perform no cache discovery. Scanning environment values, `PATH` or `remote_links` could stall admission on unrelated mounts and cannot establish who uses a cache.

- **Admission mode scope (`(10949)=A`, confirmed by lead on 2027-01-01):** `probe` remains advisory-only and is exempt from hard disk refusal so diagnostic inspection works on full hosts. `run` enforces entry, post-queue/pre-sync, and post-sync/pre-launch; `hold` enforces entry and post-queue before `held`, with no sync/payload check. Reject hard-gating probe and exempting hold.
- **Managed-cache enrollment (`(10950)=A`, confirmed by lead on 2027-01-01):** Document `.ws-managed-cache` as a regular link-free/no-reparse sentinel that is never evicted. Native initialization may create it only for an absent configured root it creates or an empty directory it initializes. Existing nonempty unmarked roots remain unmanaged and are skipped with an explicit operator-opt-in diagnostic naming `.ws-managed-cache`. Reject mandatory manual marking for brand-new/empty roots; never silently enroll a nonempty unmarked directory.

- **Guard safety boundaries (`(10951)`, auto-confirmed technical from design-review autonomous issue):** Preserve root-only entry `ENOENT` ancestor resolution over applying it to backing mounts, which could measure the wrong filesystem; backing-mount `ENOENT` and other configured-target query errors refuse visibly. Malformed runtime guard JSON fails closed with a visible config error over silently disabling guards; unknown fields in valid objects remain ignored. Update both `.ws-prune-last` retry gates (`startRemotePrune` and `remotePrune`) to 15m after failure/1h after success over changing only one site. Before incremental cleanup, hold the workspace claim and `.ws-prune-admission.lock` while proving no queued/active sibling references the same `remoteWorkspaceID`. A shared-cache confinement/identity failure fails closed for that root with a visible notice and permits unrelated safe-root/workspace pruning over silently skipping or aborting all cleanup.

- **Explicit disk-guard schema (`(10946)=A`, confirmed by lead on 2027-01-01):** Each profile in the scalar JSON map has an optional positive-integer root `min_free_bytes`, optional `backing_mounts: [{path, min_free_bytes}]` with an explicit positive-integer byte floor per mount, and `require_guard` defaulting to `false`. An omitted root floor disables the root hard check; omitted backing mounts means no extra checks. Configured but unqueryable targets refuse admission. Reject shared-floor inheritance/overrides because they introduce implicit precedence ambiguity.
- **Managed shared-cache eligibility (`(10947)=A`, confirmed by lead on 2027-01-01):** `shared_cache_budgets: [{path, max_bytes}]` uses positive byte caps and dedicated native-managed roots with marker/ownership checks. Forbid filesystem roots, workspace roots, protected control/lock paths, and overlapping configured roots. All consumers, including transfers using a root, hold shared root leases throughout use; trimming takes an exclusive lease, skips busy/unmanaged roots without blocking admission, and reports the reason. Unmanaged users make a root ineligible; no age-based override of a live lease. Keep identity/no-follow checks. Cache-specific eviction adapters are out of scope because they add scope and race risk.
- **Verified-retrieval cleanup (`(10948)=A`, confirmed by lead on 2027-01-01):** `post_fetch_cleanup` defaults to `false`. Opt-in incremental cleanup requires an explicit successful retrieval acknowledgement, transfer/fetch join, and no active hold/reuse lease. Failed, cancelled, skipped, or absent fetch preserves the incremental workspace with a diagnostic. Explicit/promoted ephemeral lifecycle retains its existing contract and receives no new deletion permission. Reject command-success-without-fetch as deletion permission because it risks data loss.

- **3-pillar permanent native scope (Owner `(10917)=a`, 2027-01-01):** Extend the existing `wslockremote` and `cmd/ws-mcp/lock_remote_*` subsystem rather than creating a parallel disk subsystem:
  1. **Pillar 1 — Hard Admission Gate + Backing-Mount Free-Space Checks:** Enforce hard free-space admission checks across `remote_root` and configured extra/backing mount paths at three normal-run worker boundaries (`entry`, `post-queue/pre-sync`, and `post-sync/pre-launch`), with hold gated at entry/post-queue and probe advisory-only, returning a structured error envelope with human-readable mount/measured/threshold diagnostics while keeping advisory `warn_free_bytes` distinct (continues job).
  2. **Pillar 2 — Prune Observability & Reliable Recovery:** Surface prune failures and reclaim status to the controller with explicit freshness, clearing stale notices on clean sweeps so silent exit-0 failures cannot mask disk pressure.
  3. **Pillar 3 — Safe Native Workspace Lifecycle & Bounded Shared-Cache Cleanup:** Build on existing `prune_*` controls while adding native workspace/cache lifecycle bounds that preserve live-workspace protection, identity rechecks, no-follow symlink/reparse confinement, and admission lock discipline.
- **Sibling global scalar config key — `exec.lock_profile_disk_guards` (`(10929)`, settled under active rubber-stamp ON on `wsl-build-disk-guard-270101`):** Place all new remote disk-guard fields in a new sibling global scalar JSON-string config key (`exec.lock_profile_disk_guards`, JSON map keyed by profile name stored as a string in `Overrides map[string]string`, global-only, non-portable in `transfer_portability.go` alongside `exec.lock_profiles`) rather than adding nested fields inside `exec.lock_profiles`. Follows the scalar-sibling `v0.57.1` precedent `agent.tier_routing_expose` (`agents-plugin-tool/internal/mcp/config_registry_tail.go:177-196`, symbolic key defined at `internal/wsconfig/scope.go:188`). That sibling is default-global, not global-only; the global-only precedent is `exec.lock_profiles` (`scope.go:384`).
- **Legacy pinned protocol-1 worker handling — progressive T0/T1 (`(10930)=a`, settled under active rubber-stamp ON):** Remote worker advertises an additive `disk_guard` capability in protocol-1 `hello`. When a profile configures hard disk-guard rules against a legacy worker (e.g., `fd3f6f1d`) lacking `disk_guard`, the controller emits a visible warning (`disk guard configured but unsupported/not enforced by legacy remote worker`) and lets the job proceed by default; `require_guard: false` is the default; an explicit per-profile `require_guard: true` opt-in fails closed whenever `disk_guard` is missing, including legacy workers (`(10930)` wording corrected and confirmed by lead on 2027-01-01).
- **Directional compatibility tier verdict (against `v0.57.1` baseline):** **T0/T1 progressive (patch-compatible, no minor bump required)**:
  - New writes `exec.lock_profile_disk_guards` -> `v0.57.1` load/runtime: **T0** (unknown key ignored; legacy `exec.locked` continues).
  - New writes `exec.lock_profile_disk_guards` -> `v0.57.1` edits unrelated keys OR edits `exec.lock_profiles` -> new reopens: **T0** (sibling JSON string retained untouched in `Overrides`).
  - Old dashboard settings UI omits the new control (`config.list` may show raw stored value without a tuning knob): **T1** display-only degradation; new-key `config.tune` writes require the upgraded registry.
  - Protocol-1 wire additions (`hello`, `start`, `ControlError`): **T0** transport-compatible (`fd3f6f1d` ignores unknown JSON fields); old controllers render complete human-readable `ControlError.Text` (**T1** display fallback for new structured fields).
- **Pillar 3 defaults and native cleanup (`(10931)=a`, settled under active rubber-stamp ON):**
  - Keep compiled default `prune_ttl_hours` at `168h` (preserving `cmd/ws-mcp/lock_remote_prune_integration_test.go:110-118` and downstream expectations).
  - Add opt-in per-profile `post_fetch_cleanup` (reclaim finished incremental workspace after verified transfer/fetch join, deliberately handling workspace reuse, failed/no fetch, cancellation, active holds, explicit ephemeral, and promoted ephemeral).
  - Add opt-in confined native `shared_cache_budgets` (positive byte caps on dedicated managed cache roots with marker/ownership admission, shared-use/exclusive-trim leases, identity, and no-follow symlink/reparse confinement; `(10947)`).
- **Prune notice freshness & failure retry backoff (`(10932)`, corrected and confirmed by lead on 2027-01-01):** Keep `.ws-prune.lock` single-flight concurrency, 1h successful-sweep spacing, and 15m failed-sweep retry spacing at both launcher/sweeper gates. Store bounded structured `.ws-prune-notice` metadata (timestamp, sweep ID, reclaimed bytes, failure summary). After `ValidateStart` supplies `remote_root`, read a prior sweep's unresolved failure/warning notice and emit it through existing protocol-1 `ControlNotice` with its recorded timestamp on each applicable job; use no TTL expiry. A clean completed sweep removes the notice. `hello` precedes `remote_root`, and detached pruning starts after `ControlExit`, so neither hello nor the current job's result can report that detached sweep. Reject those impossible carriers and reject 24h expiry because it can hide unresolved failures across idle intervals.
- **Downstream-first shipped surface:** Do not hardcode hostnames, user paths, repo names, or OS-specific mount paths (such as `/mnt/c`) into shipped Go code, defaults, or i18n text. All backing mounts, thresholds, and shared cache roots must be explicit per-profile configuration.
- **Core config ownership (no adapter-manifest collisions):** Built-in core keys belong in `internal/mcp/config_registry_tail.go` and `internal/wsconfig/scope.go`; never declare them in `config-manifest.json`, `dashboard-config-manifest.json`, or `agy-config-manifest.json` (the manifest parser rejects built-in collisions).
- **Rejected:**
  - Adding nested fields inside `exec.lock_profiles` — rejected because `v0.57.1` strictly decodes the whole map on write, triggering an unnecessary T3 minor bump.
  - Unconditional fail-closed refusal against legacy `fd3f6f1d` workers — rejected in favor of progressive T0/T1 warning default plus explicit per-profile `require_guard: true` opt-in.
  - Lowering compiled default `prune_ttl_hours` globally (`168h -> 72h`) — rejected to avoid breaking pinned `168h` expectations across downstream profiles.
  - Adding an arbitrary user shell cleanup hook — rejected to avoid introducing a new remote shell-execution/confinement contract when native confined cleanup covers the need.
  - Building a standalone parallel disk-management subsystem or replacing existing `prune_ttl_hours`/`prune_max_bytes`/`prune_min_free_bytes`/`prune_cache_*`/`warn_free_bytes` fields — duplicates working `fd3f6f1d` capabilities.
  - Leaving exit-0 silent `1h` failure suppression or running synchronous blocking prune sweeps on job admission — violates observability and `performance.md` latency bounds.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry_tail.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)

- **Binding manuals:**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/config-settings-ui.md`
- **Compatibility baseline (`v0.57.1` & protocol-1 worker `fd3f6f1d`):**
  - Keep `ProtocolVersion = 1` (`internal/wslockremote/frame.go:18`) with additive optional JSON properties on `hello`, `start`, and `ControlError` (`internal/wslockremote/control.go`).
  - Preserve the common `Control` envelope tagged by the `ControlError` message-type constant (`Code`, `Text`, `Path`, `Error`) and populate a complete human-readable `Text` (mount/path, measured free bytes, configured threshold) so older controllers render clear diagnostics.
  - Preserve advisory `warn_free_bytes` semantics and pinned test strings (`"job continues"`, `"below warn_free_bytes"`, `"prune launch notice"`, `"below prune_min_free_bytes"`).
- **Config, tuning catalog, UI, and i18n parity (`config-settings-ui.md`):**
  - Register `exec.lock_profile_disk_guards` in `internal/mcp/config_registry_tail.go`, `internal/wsconfig/scope.go` (global-only, non-structured JSON string in `Overrides map[string]string`), `internal/mcp/config_tuning_catalog.go`, `internal/wsdashboard/assets/dashboard-settings-catalog.json` (execution textarea), all locale blocks in `internal/wsi18n/supplemental/` (not only `en.json`/`ko.json`), and `internal/wsconfigservice/transfer_portability.go` (non-portable alongside `exec.lock_profiles`).
  - Do not declare built-in keys in `agents-plugin-wsflow/*config-manifest.json`.
- **Mode and notice policy (`(10949)`, `(10932)`):** Probe is advisory-only; hold checks entry/post-queue-before-held; run checks all three boundaries. Emit only prior-sweep unresolved failure/warning notices post-ValidateStart through ControlNotice; repeat with recorded timestamp until a clean completed sweep removes them, with no TTL expiry and no synchronous prune wait.
- **Managed-cache enrollment (`(10950)`):** `.ws-managed-cache` is regular, link-free/no-reparse, and excluded from eviction. Native marking is limited to newly created/empty roots; existing nonempty unmarked roots require explicit operator opt-in and otherwise remain untouched with a diagnostic.
- **Guard edge cases (`(10951)`):** Entry root-only ancestor lookup on `ENOENT`; no backing-mount ancestor lookup; malformed runtime JSON refuses visibly; update both retry-spacing gates; cleanup checks queued/active siblings under admission lock plus claim; unsafe cache roots fail closed independently with diagnostics.
- **Confirmed cleanup safeguards (`(10947)`, `(10948)`):** Shared-cache trimming requires eligible managed roots and exclusive trim leases; incremental post-fetch cleanup requires explicit retrieval success acknowledgement, joined transfers, and no active hold/reuse. Skipped/absent/failed/cancelled fetch or missing acknowledgement preserves with diagnostics. Existing ephemeral permissions remain unchanged.
- **Performance and filesystem safety (`performance.md`):**
  - Admission gate checks must use fast native filesystem free-space syscalls only — never run synchronous recursive directory sizing or blocking prune sweeps on the admission path.
  - Preserve live-workspace locks, identity rechecks (`cmd/ws-mcp/lock_remote_prune_identity*.go`), no-follow symlink/reparse confinement (`lock_remote_prune_paths.go`), bounded notice file size (`<= 8000` bytes), and Type 5 persistence classification.
- **Testing discipline (`testing.md`):**
  - New and modified tests must use `wstestutil.Wait*`, fake clocks, or causal barriers (never copy legacy raw sleeps/timers) and satisfy OS/CI parity guards (`TestWindowsTestStaticGuards`).

## Prior Art

- Current fetch success is controller-side: `cmd/ws-mcp/lock_remote_worker_run.go:115-121` intentionally does not record `tar_pull` errors, `lock_remote_controller.go:471-480` sends bare `ControlFinish` even for fetch errors, and `internal/wslockremote/control.go:171-288` has no fetch-status field. A successful retrieval acknowledgement for Phase 2 is new additive protocol work, not an existing worker signal.
- Current `remotePruneConfined` accepts only `remote_root/Projects/<project>/...` (`cmd/ws-mcp/lock_remote_prune_paths.go:49-56`); dedicated shared-cache-root admission and leases are new Phase 2 work.
- Existing remote profile, protocol, and sync-selection owners: `agents-plugin-tool/internal/wslockremote/` (`profile.go`, `control.go`, `frame.go`, `mux.go`, `sync_selection.go`).
- Existing remote worker, free-space check, and detached prune owners: `agents-plugin-tool/cmd/ws-mcp/` (`lock_remote_worker.go`, `lock_remote_worker_run.go`, `lock_remote_worker_layout.go`, `lock_remote_controller.go`, `lock_remote_controller_options.go`, `lock_remote_freespace.go`, `lock_remote_prune.go`, `lock_remote_prune_worker.go`, `lock_remote_prune_paths.go`, `lock_remote_prune_cache.go`, `lock_remote_prune_gocache.go`) and shared trimmer `agents-plugin-tool/internal/wsgocache/trim.go`.
- Released T0 sibling scalar key precedent (default-global, not global-only): `agent.tier_routing_expose` (`agents-plugin-tool/internal/mcp/config_registry_tail.go:177-196`, symbolic constant at `internal/wsconfig/scope.go:188`; global-only profile precedent at `scope.go:384`) and unknown-scalar preservation tests (`internal/wsconfig/worker_supervisor_test.go:112-164`, `internal/wsconfig/lead_idle_test.go:34-55`, `internal/wsconfig/lock_profiles_test.go:15-68`).

## Prior Decisions

- 261217-feat-remote-lock-guard-process-wildcards (2026-12-18, Result): "Kept T0 compatibility and protocol 1." — bearing: constrains
- 261214-bug-windows-prune-samefile-lazy-fileid (2026-12-14, Decisions): "(3829) Eager identity via an explicit platform helper, not `os.SameFile(info, info)` priming" — bearing: constrains
- 5410ee413d21ffd72c7a1dab2ca0e1ff9dffc2ec (2026-12-13, commit): "Case-folded duplicate and nested-overlap validation is conservative for case-insensitive remotes while preserving normalized entry spelling and input order." — bearing: constrains
- 261209-feat-w5090-remote-gocache-trimpath-and-prune (2026-12-09, Result): "Implemented remote locked worker shared `GOCACHE` (`<RemoteRoot>/.ws-go-build`)" — bearing: supports
- 6064c8085e98bbdbcac011840436cb6523879729 (2026-12-19, commit): "Governing constraints: no production blocking on prune completion, no new testwait baseline rows or raw wait sites" — bearing: constrains
- aaba16b62fac2e1c8140973b52a82341bc15c464 (2026-12-09, commit): "Last-use is a type-5 cross-process sidecar at Projects/<project>/.ws-prune/<key>__<lane>, outside every sync root" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names internal/wslockremote, cmd/ws-mcp, wsconfig, mcp, wsdashboard, wsi18n, and wsconfigservice under agents-plugin-tool; Phase 2 extends the worker and prune paths. |
| scope.surface | cross-module | agents-plugin-tool/internal/wslockremote/control.go#L168-L180 carries protocol-1 hello/start; agents-plugin-tool/internal/mcp/config_registry_tail.go#L177-L196 owns the sibling-key precedent; Phase 1 adds config, wire, and settings surfaces. |
| scope.new_public_symbol | yes | Phase 1 adds the user-visible exec.lock_profile_disk_guards config key and the disk_guard protocol capability. |
| scope.new_type_contract | yes | Phase 1 extends hello/start/ControlError and specifies a per-profile JSON guard map; Phase 2 adds opt-in post_fetch_cleanup and shared_cache_budgets contracts. |
| scope.test_surface | existing | agents-plugin-tool/cmd/ws-mcp/lock_remote_freespace_test.go#L12-L57 and lock_remote_prune_integration_test.go#L93-L118 exist; both phases name unit/integration extensions under existing test directories without prescribing new filenames. |
| complexity.reuse_points | confirmed | agents-plugin-tool/cmd/ws-mcp/lock_remote_freespace.go#L47-L73 remoteEntryFreeSpaceNotice; lock_remote_worker_run.go#L339-L371 BeforeRun; lock_remote_prune_worker.go remoteWorkspaceAdmission/startRemotePruneWith; internal/wsgocache/trim.go. |
| complexity.side_effect_risk | high | Phase 1 rejects remote jobs at three boundaries; Phase 2 deletes finished workspaces and shared-cache contents while coordinating transfers, holds, reuse, and live locks. |
| risk.correctness | high | Both phases alter admission and cleanup ordering; agents-plugin-tool/cmd/ws-mcp/lock_remote_worker_run.go#L339-L375 sequences sync/run/fetch and lock_remote_prune_paths.go implements confinement. |
| risk.fit | moderate | The declared owners span config storage/tuning/UI/locales/portability and protocol-1 controller/worker/prune; the ticket names each owner and the existing subsystem reuse. |
| risk.test | high | Phase 1 requires a frozen v0.57.1 writer roundtrip, legacy-worker negotiation, three rejection boundaries, and clock-controlled prune retry tests; Phase 2 requires cancellation/reuse/hold and Windows reparse confinement coverage. |
| risk.security_or_contract | high | Phase 2 expands deletion to explicitly configured shared-cache roots; Phase 1 adds hard admission and mixed-version wire/config contracts while retaining identity and no-follow confinement guards. |

## Phases

### Phase 1: Sibling Disk-Guard Config, Protocol-1 Backing-Mount Admission Gate, and Prune Observability

**Goal:** Deliver the `exec.lock_profile_disk_guards` sibling global config key (T0/T1 progressive), additive protocol-1 backing-mount hard admission enforcement across all three normal-run worker boundaries (`entry`, `post-queue/pre-sync`, `post-sync/pre-launch`), hold entry/post-queue gating, and advisory-only probe behavior with progressive legacy-worker handling (`warn` default + per-profile `require_guard: true` opt-in), and controller-visible prune observability with notice freshness and `15m` failure-retry backoff.

**Scope:**
- **Config & parity:** Register `exec.lock_profile_disk_guards` (JSON map keyed by profile name, stored as scalar string in `Overrides`, strict write validation + lenient forward-compatible read) across `internal/mcp/config_registry_tail.go`, `internal/wsconfig/scope.go`, `internal/mcp/config_tuning_catalog.go`, `internal/wsdashboard/assets/dashboard-settings-catalog.json`, all locale blocks in `internal/wsi18n/supplemental/`, and `internal/wsconfigservice/transfer_portability.go` (non-portable). Resolve per-profile guard config in the controller and forward additive optional guard fields in `start` payloads.
- **Protocol-1 & worker admission gate:**
  - Advertise worker `disk_guard` capability in protocol-1 `hello` and accept optional guard policy fields in `start` (optional positive-integer root `min_free_bytes`, `backing_mounts: [{path, min_free_bytes}]` with explicit positive-integer per-mount floors, `require_guard` defaulting to `false`). Keep `ProtocolVersion = 1` and lenient unknown-field decoding.
  - Exempt `probe` from hard refusal and retain its advisory notices. For `hold`, check entry and post-queue before `held`; it traverses no sync/payload boundary. For `run`, apply all three checks below.
  - Evaluate the configured optional root floor against `remote_root` and each explicit backing-mount floor at entry, after queue wait before sync transfer, and after sync before command launch. Omitted root floor disables that hard check; omitted backing mounts means no extra checks; no shared-floor inheritance.
  - At entry, retain existing ancestor resolution only for a not-yet-created `remote_root` on `ENOENT`; never walk ancestors for configured backing mounts. Refuse backing-mount `ENOENT` and other query failures visibly. Malformed runtime guard JSON fails closed with a visible config error while unknown fields in valid objects remain ignored.
  - Refuse admission with a structured `Control` error message tagged by `ControlError` (extending existing `Code`/`Text`/`Path`/`Error` with additive diagnostic details and a complete human-readable `Text` naming mount/path, measured free bytes, and configured threshold) when below threshold or when an explicitly configured backing mount cannot be queried, while leaving advisory `warn_free_bytes` behavior unchanged.
  - When a profile configures hard disk-guard rules against a legacy worker omitting `disk_guard` in `hello`, emit a visible warning and proceed by default unless `require_guard: true` is set (in which case fail closed with a clear diagnostic error).
- **Prune observability & recovery:**
  - Retain `.ws-prune.lock` single-flight concurrency and `1h` successful-sweep spacing; use `15m` failure retry at both `startRemotePrune` and `remotePrune` gates. Store bounded `<= 8000` byte structured `.ws-prune-notice` metadata (timestamp, sweep ID, reclaimed bytes, failure summary). Post-`ValidateStart`, emit a prior sweep's unresolved failure/warning notice via existing `ControlNotice`, including the recorded timestamp, on each applicable job until a clean completed sweep removes it. No TTL expiry; do not read notices for `hello` or promise current detached-sweep results before exit, and never wait synchronously for prune completion.

**Deferred to Phase 2:** Opt-in `post_fetch_cleanup` and confined out-of-workspace `shared_cache_budgets` (builds sequentially on Phase 1's landed sibling config schema, `disk_guard` capability negotiation, and prune diagnostic reporting).

**Verification:**
- Unit and integration tests under `internal/wslockremote/`, `cmd/ws-mcp/`, `internal/wsconfig/`, `internal/mcp/`, `internal/wsi18n/`, and `internal/wsconfigservice/`:
  - Frozen `v0.57.1` compatibility roundtrip test seeding `exec.lock_profile_disk_guards` and executing both ordinary scalar edits and `exec.lock_profiles` edits, verifying untouched preservation on reopen.
  - Protocol-1 mixed-version test simulating a legacy worker without `disk_guard` capability: verifies warning-and-continue when `require_guard` is false/omitted and fail-closed refusal when `require_guard: true`.
  - 3-boundary admission rejection tests (`entry`, `post-queue/pre-sync`, `post-sync/pre-launch`) covering both `remote_root` and extra backing mount paths (including unqueryable mount refusal), plus omitted-root/omitted-mount defaults, positive-integer floor validation, `require_guard` default false, and regression verifying advisory `warn_free_bytes` still continues with pinned strings.
  - Prior-sweep `ControlNotice` emission only after `ValidateStart`, timestamp/sweep metadata, repeat emission without TTL expiry, removal only on a clean completed sweep, and both launcher/sweeper `15m` failure-retry vs `1h` success-spacing gates using fake clocks / `wstestutil`; prove no synchronous prune join or false current-sweep completion claim.
  - Low-space `probe` remains usable with advisory notices; `hold` rejects at entry/post-queue before `held`; normal run rejects at all three boundaries.
  - Root-only entry `ENOENT` ancestor resolution, backing-mount `ENOENT` refusal without ancestor fallback, malformed-runtime-JSON visible refusal, and unknown valid-object field tolerance.
  - Parity checks per `config-settings-ui.md`: `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`, plus `internal/mcp`, `internal/wsi18n`, and `internal/wspackage` Settings/Manifest/i18n tests.

### Result (41920ab7c7) - 2027-01-01

- Added the global, non-portable `exec.lock_profile_disk_guards` scalar, strict writes, forward-compatible reads, daemon reload, tuning and settings parity. All 11 translations live in a separate supplemental file because the existing profile file is within 232 bytes of its limit.
- Protocol 1 advertises `disk_guard`. A single global snapshot supplies policy and profiles. Run checks entry, pre-sync and pre-launch, hold checks entry and post-queue, and probe keeps advisory access. Older workers warn by default or fail before start when required. Structured refusals distinguish zero from unknown free bytes.
- Workers report bounded, dated prior sweep failures after start validation. Both retry gates use 15 minutes for unresolved failures and one hour for clean completion. A skipped pass preserves the prior notice. Detached cleanup retains its zero-exit contract and does not hold up the job.
- Local asset parity, Settings/Manifest, all wsi18n tests, config and frozen v0.57.1 scalar/profile edits, wire tests, worker and prune regressions, targeted race tests, Windows static guards and test-wait ratchet passed with zero diagnostic warnings. Worker tests used local helpers and fake transports. Darwin covers probe preflight only. No remote or live-daemon run.
- Frontend build and verify passed once. Two repeat Node runs each reported one failure. The first filtered log omitted the test name. The second hit the unchanged whiteboard timer (`wbupdate-virtualstore-perf.test.cjs:391`, 210.878 ms against 200 ms, board-only inputs at lines 5–23). That test passed alone in 73.49 ms.
- The lead skipped intermediate review only. Cumulative review after Phase 2 will cover both phases and compatibility Row 162.

### Phase 2: Opt-In Post-Fetch Workspace Cleanup and Confined Shared-Cache Budgets

**Depends on:** Phase 1 landed Result (extends `exec.lock_profile_disk_guards`, protocol-1 `disk_guard` capability/start payloads, and prune diagnostic reporting).

**Goal:** Deliver Pillar 3 opt-in native workspace reclamation after verified fetch and opt-in confined native shared-cache budgets while keeping compiled default `prune_ttl_hours` at `168h`.

**Scope:**
- Implement per-profile `post_fetch_cleanup` defaulting to `false`. When enabled, reclaim incremental workspaces only after an explicit successful retrieval acknowledgement from the controller, session transfer/fetch join, and proof of no active hold/reuse lease. Failed, cancelled, skipped, or absent fetch preserves the workspace and reports why. Add an optional protocol-1 success acknowledgement: the existing bare `ControlFinish` does not prove successful retrieval; absent acknowledgement preserves. Before deletion, hold the workspace claim and `.ws-prune-admission.lock` while proving no queued/active sibling in `lockRoot` references the same `remoteWorkspaceID`. Preserve existing explicit/promoted ephemeral lifecycle permissions.
- Implement opt-in `shared_cache_budgets: [{path, max_bytes}]` with positive caps on dedicated native-managed roots alongside the existing `.ws-go-build` and `prune_cache_subpaths` controls. Add managed-root marker/ownership admission using documented `.ws-managed-cache` regular link-free/no-reparse sentinel, never evicted. Native initialization may mark only an absent root it creates or an empty directory; skip existing nonempty unmarked roots as unmanaged with explicit opt-in diagnostics naming `.ws-managed-cache`. Reject filesystem/workspace roots, protected control/lock paths, and overlapping configured roots. All consumers/transfers using a cache root hold shared leases throughout use; trimming requires an exclusive lease, skips busy/unmanaged roots without blocking admission, and reports skips/reclaimed bytes via Phase 1 diagnostics. Unmanaged users make a root ineligible; never override a live lease by age. Retain identity rechecks and no-follow symlink/reparse safety. Existing `remotePruneConfined` in `lock_remote_prune_paths.go` only admits project workspace descendants, so dedicated shared-root admission is new work and must not relax existing workspace confinement. Confinement/identity failure refuses that root with a visible notice while unrelated safe roots and workspace pruning continue.
- Preserve compiled default `prune_ttl_hours = 168h` and existing `lock_remote_prune_integration_test.go` behavior.

**Verification:**
- Integration tests covering `post_fetch_cleanup` default false; successful-acknowledgement cleanup only after transfer join and no active hold/reuse; preservation with diagnostics on failed/cancelled/skipped/absent fetch or missing acknowledgement; queued/active sibling reuse protected under admission lock plus claim; and explicit/promoted ephemeral regression parity.
- Cover positive cache caps, absent/empty-root native marker enrollment, nonempty unmarked-root preservation with opt-in diagnostics, regular link-free/no-reparse sentinel validation and non-eviction, managed-root ownership admission, rejection of filesystem/workspace/control paths and overlaps, shared-use/exclusive-trim lease safety, busy/unmanaged-root skips with diagnostics, per-root safety-failure isolation with visible notices, and symlink/reparse/identity confinement. Retain full regression parity with `cmd/ws-mcp/lock_remote_prune*_test.go`.

### Result (304abce53f) - 2027-01-02

- Implemented opt-in `post_fetch_cleanup`. A controller confirms a complete retrieval in the `fetch_succeeded` field of `ControlFinish`. The worker checks successful joined `tar_pull` results, claim and payload locks, workspace identity and the live queue across lanes under the admission lock. It quarantines the workspace before releasing the gate for removal. Missing or uncertain retrieval preserves the workspace. Explicit and promoted ephemeral paths keep their existing lifecycle.
- Implemented opt-in `shared_cache_budgets`. Each profile using a root must declare it. Undeclared, external, detached or breakaway consumers make it ineligible. Admission checks declared paths only, with up to 64 roots. Only newly created or empty roots can acquire the native two-line `.ws-managed-cache` marker automatically. Consumers and transfers hold shared leases. Detached trim takes a nonblocking exclusive lease, checks identities without following links, and skips unsafe roots independently. A sweep scans up to 100,000 entries per root and removes at most 1,024 oldest regular files. Confirmed removals contribute logical bytes to the existing diagnostic. The workspace TTL default remains 168 hours.
- Documented the operator contract and Row 162, T0/T1 progressive against `v0.57.1`. Updated 11 locales. Package assets, configuration and compatibility tests, i18n, protocol, dashboard invalidation, Windows static guards, wait ratchet, 171 worker regressions and 52 targeted race tests passed locally. Windows and Linux test binaries cross-compiled. Frontend build, type checks, tests and contracts passed on the final run. Zero diagnostic warnings in integrated checks.
- Local verification used fixtures only. The rsync subcase skipped because local rsync lacks `--protect-args`. Three browser-conditional tests skipped in each of the two frontend runs. No native Windows, live host, SSH or GUI run.
- Four independent large reviewers recorded clean receipts for `c76c29309745..304abce53f1b` covering both phases and Row 162. Fit noted six optional refactoring and comment improvements. No Critical or Important findings and no escalation.

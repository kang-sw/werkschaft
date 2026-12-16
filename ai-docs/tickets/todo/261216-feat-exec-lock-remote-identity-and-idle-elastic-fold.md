---
title: "원격 실행 락 풀 식별 영속화와 유휴 탄력 슬롯 접기"
---

# Persist verified remote lock-pool identity and fold idle elastic slots

## Background

Multiple configured profiles can address one remote lock pool. Today the dashboard groups them only after receiving verified queue identity during work; daemon restart loses that in-memory evidence. Idle telemetry connections should establish identity without starting a job. Meanwhile idle elastic capacity occupies many empty timeline rows.

This ticket changes display and identity evidence, not admission, routing, capacity allocation, or remote-host configuration. Legacy unused-lane cleanup was completed out-of-band as an operations step and is excluded.

## Decisions

- **(5031)=a — Owner confirmed:** Persist verified remote pool identity (`queue_id`, plus declared lanes metadata as needed) to disk. After daemon restart, configured profiles sharing a previously verified `queue_id` immediately form one shared-pool card without a new job. Also carry verified `queue_id` and declared lanes over `TelemetryFrame` / `lock-remote-telemetry` so idle live connections automatically verify/refresh identity. **Never merge by endpoint/profile name alone.** Until live telemetry or a live job re-verifies persisted identity after restart, explicitly display **last verified (cached)** rather than live confirmation.
  **Rejected:** (5031)=b, merging by endpoint + remote_root without prior verified `queue_id`; (5031)=c, endpoint heuristic fallback on first boot. Neither proves shared queue identity.
- **(5032)=a — Owner confirmed:** Collapse currently idle elastic rows (`slot_index >= base_capacity`) with no active/recent history requiring expansion into one expandable summary fold row, Korean **`+N 탄력 유휴`**, localized in all 11 tables. Active or recent-history elastic rows remain visible.
  **Rejected:** (5032)=b, hiding idle elastic rows completely until used (no discoverable capacity); (5032)=c, permanently expanding every idle elastic row (empty-row clutter).
- **Compatibility: T0/T1 additive.** Phase 1 is T0 display-only folding. Phase 2 adds optional telemetry and lock-view JSON fields and a reconstructible identity cache, targeting T0 where additions are ignored and T1 for display-only missing/default evidence. No protocol/minor boundary, mandatory new CLI flag, history deletion, or T3/T4 change is authorized. The directional evidence and required mixed-version fixtures below constrain implementation; re-audit the actual new readers/writers before release.
  **Rejected:** a protocol-version bump, rejecting old remote workers, or claiming recoverable overwrite merely because a cache exists.

## Constraints

- Apply `ai-docs/manuals/shipped-surface-boundary.md`, `release-compatibility.md`, `performance.md`, `testing.md`, `dashboard-style.md`, `frontend-authoring.md`, `live-ui-workflow.md`, and `ws-mcp.md` (all under `ai-docs/manuals/`). Repository-local ticket/manual references must not leak into shipped MCP text.
- Owner (3909)=a: host-neutral execution and fixtures only. Discover configured offload choices using `ws/config.get` key `exec.lock_profiles`; use `ws/exec.locked` for heavy verification and omit `profile` locally when none is configured. Do not mutate any machine-specific remote configuration.
- Identity cache is small mutable state (performance Type 2, SQLite discipline): bounded active metadata in RAM, reused active store handles, minimum startup metadata only. Persist only verified identity/declaration changes, one changed-state transaction; identical telemetry, heartbeats, refresh requests and periodic timers must cause **zero cache rewrites/commits**. Re-verification freshness must not turn timestamps into periodic writes. No unrelated history hydration or repeated filesystem reads on metrics/render paths. Measure operations per action, startup reads and memory before/after; do not substitute clean-host timings for scanner-heavy baseline evidence.
- Preserve current known/unknown capacity semantics, declared lane replacement and elastic base/max meaning. Cached evidence is not a live connection, job, admission lease, or telemetry sample. Keep original per-profile execution routing and deduplicate shared-pool work without summing duplicate resource metrics.
- Use borderless tonal surfaces and canonical tokens, compact disclosure controls, keyboard activation, `aria-expanded` / `aria-controls`, focus restoration and stable reading position. Collapsed rows must not retain hidden DOM trees. Bound disclosure state and clear it with owner disposal; avoid redundant rerenders and background work while closed/hidden.
- New independent pure frontend logic belongs in strict TypeScript; do not migrate classic-script assets incidentally. Follow Read → Compute → Write scheduling and keyed minimal patches.
- Every new/modified test uses unified wait criteria: Go `wstestutil.Wait/WaitSignal/WaitContext/WaitDeadline`, shared 1m local/3m CI budgets, `WS_TEST_WAIT_TIMEOUT`, deadline reserve and stall logs. No new raw sleeps, positive timeout literals or baseline exemptions. Timeout-error tests use fake clocks or `ShortTimeoutContext/ShortTimeoutTimer` (<=2s); negative checks require causal barriers or justified adjacent `testwait:allow-negative`; elapsed-time measurements require the timing build tag. JS/TS/Playwright use condition waits and inherited harness defaults, no fixed sleeps or per-test timeout literals. Tests must run independently. Preserve Windows/OS static guards.

## Verified Source Evidence

References describe this checkout, not future edit locations. Re-find symbols with `rg -n` before implementation. Paths below are relative to `agents-plugin-tool/`.

### Frontend and locales

- `frontend/src/lock-pool.ts:19` — `groupLockView`; lines 31–37 group only by nonempty `queue_id`; lines 39–56 preserve aliases/current versus retired capacity; lines 58–96 deduplicate work and preserve observed historical slots; `poolMetric` at line 99 selects one observation.
- `internal/wsdashboard/assets/dashboard-locks-view.js:640` — `lkHostGroup`; line 654 selects verified/unverified-pool text from identity presence, line 655 separately shows connection state. Lines 664–673 filter rows and invoke `lkSlotRows` (line 718), currently without idle-elastic folding.
- Same file: `lkRetiredFoldRow` at 691 and `lkRetiredFold` at 995 provide the existing default-collapsed retired-history interaction; `lkLaneCounts` at 1005, `lkSlotCapText` at 1013 and `lkIsElasticSlot` at 1021 define row/capacity display. Elastic badges are at 753 and 1078. Do not confuse retired slots with currently declared idle elastic slots.
- `internal/wsdashboard/assets/dashboard-locks.js:249` — `lkIsSlotHidden` currently knows only retired folds; inspect hidden-row hit testing and selection consumers when adding a separate idle fold.
- All 11 `internal/wsi18n/tables/` files exist: `de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`. In every table, `js.lk.badge.elastic` is at 2316, `js.lk.retired.fold` at 2393 and pool verification labels at 8199–8202. Add matching localized fold and cached-evidence labels with consistent placeholders.
- Unit seams: `frontend/src/lock-pool.test.ts`, `frontend/src/lock-view-elastic.test.ts`, `internal/wsdashboard/testdata/locks-helpers.test.cjs`. Browser fixture `internal/wsdashboard/testdata/locks-declared-lanes.browser.cjs:304–332` currently asserts six expanded rows for idle base-2/max-6 capacity. Preserve the base/max assertion while replacing that row-count contract.
- Browser entry points: `internal/wsdashboard/locks_timeline_browser_test.go:360` (`TestLocksDeclaredLanesBrowser`), `internal/wsdashboard/locks_shared_pools_browser_test.go:19` (`TestLocksTimelineBrowserSharedPools`) and `internal/wsdashboard/lock_pool_bootstrap_browser_test.go:21` (`TestLockPoolDashboardBootstrapNode`).

### Backend, durable state and compatibility directions

- Job identity writer: `cmd/ws-mcp/lock_remote_worker_run.go:357–359` derives `wslock.QueueID(r.lockRoot)`; `stateControl` at 159 copies identity/declarations and writes them at 185–186. Configured declarations are updated at 297–305; queued state also emits them at 407.
- Current identity reader: `internal/wslockview/projector.go:238–260` decodes wake evidence into process-local `remoteQueueIDs`, clearing old declarations on changed identity; lines 263–305 decode/normalize declared lanes and known-capacity evidence. Configured-profile pruning is at 635–645. `internal/wslockview/remote.go:42–62` emits `RemoteProfile` identity/declarations even with no attempts.
- `internal/wslock/profile.go:71–87` defines `DeclaredLane` and `Profile.DeclaredLanes`: capacity is elastic maximum, base is guaranteed capacity, static base is omitted. Reuse these semantics for idle-stream declarations rather than inferring from active slots.
- Telemetry writer: `cmd/ws-mcp/lock_remote_telemetry_cmd.go:48–60` emits hello and resolves lock root; lines 79–81 collect/send frames. Current `internal/wslockremote/telemetry.go:26–32` has sampled time/OS/host/slots/lanes but no queue identity or declared-lane fields. Existing negotiated worker telemetry rule is at 5–12.
- Telemetry reader: `cmd/ws-mcp/lock_remote_telemetry_stream.go:148–163` validates hello and forwards `ControlTelemetry` frames. `internal/wslockremote/mux.go:179–184` marshals controls; lines 231–236 unmarshal into `Control` without rejecting unknown JSON fields. `internal/wslockremote/frame.go:18` keeps ProtocolVersion 1. Add optional fields to existing messages; old receivers ignore them, new receivers accept their absence. Old workers must continue telemetry/jobs without a required identity handshake.
- Daemon telemetry reader: `internal/wsdashboard/lock_telemetry.go:65–78` uses permissive JSON decoding; configured-profile admission follows at 80. Preserve frequent-path RAM-only behavior while delivering verified identity changes to the projector/cache.
- Lock-view writer: `internal/wsdashboard/lock_view.go:168–176` serializes `lockHostView` with optional queue identity. Lines 244–278 reconcile current/historical base capacity. `internal/wsdashboard/lock_slot_layout.go:14–59` caches reduced history metadata by revision with RAM-only hot reads. New evidence/freshness fields must default safely for legacy payloads. Current frontend readers (`lock-pool.ts:30–37`, `dashboard-locks-view.js:654`) ignore extra fields; an old UI can show less freshness detail (T1), while a new UI must not call absent evidence live.
- Durable precedent: `internal/wslockhistory/store.go:25–28` defines a 10,000-entry/seven-day history bound; lines 84–97 define RAM snapshots/reused SQLite state; 99–134 open schema 1 and reject newer schemas. Lines 171–185 load JSON entries, and 548 uses named-column upsert. This is precedent, not authorization to use history retention for identity or raise schema version.
- **Cache compatibility/reopen:** no identity cache writer/reader exists on the above current identity path. The new implementation must cite its actual cache writer, restore reader and old-version non-writer before claiming T0/T1. Keep durable job history and protocol readable by the old binary; old binaries must neither require nor destructively rewrite new cache data. Missing/discarded derived cache is rebuilt from live verified telemetry/jobs, never endpoint heuristics. Do not hide a T3 schema refusal behind “additive.” Add directional old/new fixtures and record exact implementation references in Phase 2 Result.

## Open Decision Queue

Last ID: 5091

- **(5090) Recent-history expansion rule — open, Phase 1 prerequisite.** Should “recent” mean history intersecting the selected timeline window, all retained history (currently seven days), or a separate owner-set horizon? This determines when an idle elastic row may rejoin the fold. No cutoff is chosen here; settle it before implementation and test its boundary, exclusive/multi-slot spans and window changes.
- **(5091) Cache lifecycle — open, Phase 2 prerequisite.** Set cache location/store integration, durable retention and bounds, and invalidation on profile removal, rename, endpoint/root reassignment or changed verified queue ID. Define stale/corrupt-cache handling and alias freshness aggregation without authorizing heuristic merges or periodic timestamp persistence. Existing configured-profile pruning is evidence, not a settled durable eviction policy.

## Phases

### Phase 1: Fold idle elastic rows with localized disclosure

Resolve (5090). Implement the frontend fold using current lock-view capacity and activity evidence. Keep base rows visible and replace eligible idle elastic rows with a single expandable summary row per card; in Korean render `+N 탄력 유휴` with the actual hidden-row count. Keep active and qualifying historical elastic rows expanded. Capacity labels must continue to report declared base/max, not the number of currently mounted rows. Preserve existing retired folds, queue-only history exclusion, exclusive spans, shared aliases, selection/hit testing, lane tone and elastic badges.

Add fold translations across all 11 tables. Update focused unit/VM tests and the declared-lanes browser fixture for base-2/max-6: two base rows plus one summary for four idle elastic rows; expansion restores those four rows; activity/history excludes protected rows from the count; zero eligible rows creates no empty summary. Cover static/unknown capacity and coexistence with retired rows.

Verification (commands from `agents-plugin-tool/`): run `node frontend/build.mjs --install` when TS is edited, `npm run --prefix frontend verify`, then asset generation and `python3 scripts/generate-package-assets.py --check`. Run affected unit/VM checks and targeted `go test -tags browser -run '^TestLocksDeclaredLanesBrowser$' ./internal/wsdashboard`; record browser prerequisites/skips honestly. Use an admitted dedicated FE live-source worktree, build before swapping, follow explicit-owner swap authorization and EMS recovery in live-ui-workflow.md, and capture the real fold collapsed/expanded in light/dark themes with keyboard/focus checks. Do not touch the installed application directory.

Phase 2 builds on Phase 1's landed Result and disclosure behavior. Phase 1 does not implement durable identity or claim restart freshness.

### Phase 2: Restore verified identity and refresh it through idle telemetry

Resolve (5091). Add the bounded reconstructible verified-identity/declaration cache and minimum startup restore. Feed optional verified identity/declarations through the dedicated telemetry hello/frame path and existing job evidence path into one coherent projector/cache update. An idle connection must verify without a job. At restart, aliases with the same retained verified queue ID share one card immediately and show last-verified/cached evidence; live telemetry/job verification replaces that indicator with live evidence. Localize that indicator in all 11 tables. Keep connection availability distinct from identity freshness and never synthesize verification from endpoint/profile names.

Handle changed identity/declarations and stale/absent legacy fields without leaking old lane metadata or unbounded state. Persist only actual verified identity/declaration changes; repeated identical samples can update in-memory verification state but not rewrite disk. Keep Go concurrency/store ownership and shutdown cleanup explicit. Freeze additive JSON/UI evidence contracts before splitting FE/BE work.

Verify restart before any new job, idle-stream verification, same-queue aliases, distinct queues on similar endpoints, first boot without evidence, changed queue ID/declarations, disconnected cached state, corrupt/missing cache, configured-profile changes and mixed old/new peers in both directions. Prove unchanged frames produce zero cache commits and view/metrics reads perform no cache filesystem I/O; measure the changed-state path and startup metadata volume.

Run fast compile/typecheck and focused `go test -short -race` selectors for changed behavior in `./cmd/ws-mcp`, `./internal/wslockremote`, `./internal/wslockview`, `./internal/wsdashboard` and any changed store package, separately rather than an unfiltered full-package race sweep. Extend existing telemetry stream/worker tests, projector queue-identity/capacity-evidence tests and lock-view pool tests. Run targeted shared-pool and declared-lane browser tests plus frontend verification/asset parity and a live-source visual check of cached → live evidence. Re-audit exact new writer/reader/reopen citations and T0/T1 fixtures in the Result.

Broader unfiltered dashboard/whiteboard browser suites and unrelated backend race suites are deferred to integration/CI; report omissions and warnings explicitly. This ticket creates no release, push, remote configuration mutation or operational cleanup step.

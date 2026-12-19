---
title: "어댑터 샤드 Core 통합 및 0.56 T3 전환"
sage-review-design: completed
related:
  261217-chore-codify-three-process-budget-and-exceptions: prerequisite budget and transitional shard note
sage-review-design-reviewed: 462a7363ae1adf41
completed: 2026-12-19
---

# Consolidate adapter shards in Core behind a 0.56 T3 boundary

## Scope

Host eligible agy/codex/framed adapter tenants in the existing Core Holder process, with one Core discovery record/endpoint and four-pillar tenant isolation. Remove extra standalone shard processes from supported steady state and enforce max3 resident ws-mcp roles per owner/cache root: daemon, Core, PTY. Owner (5593)=b rejects the logical-shard strict-T0 coexistence layer. Owner (5792)=a approves0.56.0 T3 on track/0.56, with fail-busy preflight, durable0.56 floor before mutation/recovery/admission and preserved readable history.

Compatibility is **T3 old-version boundary**, explicitly Owner-approved (5792)=a. Keep develop on0.55.x until track/0.56 integration, full verification and Owner approval to advance it. Existing0.55.x plugin sessions must update/restart after the new minor daemon replaces theirs. Historical data stays forward-readable; T4 blocks shipping.

## Non-Scope

- No logical per-tenant compatibility records/listeners, independently surviving endpoint services, dual discovery ownership or live process transplantation.
- No holder protocol bump, public wire-call removal/rename, PTY separation change or arbitrary forced-old-writer protection. The existing minor-floor refusal is deliberately enforced at0.56. Holder1 and legacy history/preflight readers remain.
- No adapter-internal multiplexer protocol redesign or changes to opt-in defaults, dedicated custom-env or unset-ACP dispatch. Never pilot codex.app_server_multiplexer or agy.acp_multiplexer without live Owner supervision.
- No forced migration termination, synthetic Ack, automatic timeout cancellation, credential clearing or deletion/reinterpretation of historical data to pass migration.
- No automatic daemon downgrade after the durable0.56 floor. Existing explicit --below-floor, manual deletion or direct old-reader access can bypass the cooperative fence and remain unsupported, not tested safe coexistence.

## Child Tickets

| Child | Ticket | Implementation ownership and prerequisites |
|---|---|---|
| 1 | `261217-feat-core-holder-multitenant-shard-service` | Core tenant registry, candidate/boot identity, holder1 control operations, single physical discovery view, factory/ShardHost adapter, four-pillar isolation and source-backed compatibility scenario row. No production migration activation in this child. |
| 2 | `261217-feat-adapter-shard-routing-core-holder-cutover` | Depends on Child1. Read-only preliminary and singleton-locked preflight, durable0.56 minor floor before writable stores/recovery/admission/cleanup, pure wsmeta/wsholder preflight readers and release-version synchronization, Core-required fresh routing with no post-commit standalone fallback, single-owner census/retirement pins, retained-data/forward recovery and frozen old-launcher/Electron fallback refusal and updated-session recovery tests. |
| 3 | `261217-feat-three-process-guards-and-standalone-shard-cleanup` | Depends on Child2 and `261217-chore-codify-three-process-budget-and-exceptions`. Closed static self-spawn guard, active-adapter <=3 physical-process runtime guard, obsolete daemon standalone selection cleanup, immediate default/CI enforcement and three budget docs aligned with the new T3 scenario row. |

## Decisions

- **Settled (5792)=a (policy, Owner-confirmed 2026-12-17 21:03 KST; verbatim `5792=a`):** Resolve (5774)=b by a **T3 old-version boundary**, targeting **0.56.0** on **track/0.56**. Keep develop on 0.55.x until the track is integrated, fully verified and Owner explicitly approves advancing develop. Use the existing durable `daemon-minor-floor=0.56` fence to block ordinary frozen 0.55.11 launcher/Electron fallback and old-daemon startup after cutover. Record the floor under dashboard.lock after complete read-only/locked preflight and before any writable-store open, recovery, new admission or destructive cleanup. Current startup writes the floor too late; routing owns this ordering fix and the 0.56.0 release/version prerequisites. Rejected: (5774)=a expanding a patch exception to destructive automatic old-client takeover; (5774)=c deferring production cutover for patch-safe isolation.
- **(5647)-(5650), reopened and superseded by (5792)=a:** Replace the patch-only/no-floor policy with the approved minor boundary. Retain complete fail-busy preflight, unchanged readable history, forward-only recovery and holder protocol v1; T3 is enforced through the existing minor floor and same-minor connection policy, not Core protocol2. The floor is the durable compatibility boundary; reuse the existing floor artifact and format. Do not lower/remove the floor on failure or automatically downgrade. Explicit --below-floor, manual floor deletion or direct authenticated old-holder/store access can bypass this cooperative boundary and remain unsupported; this is not a guarantee against arbitrary forced old writers.

- **(5514)=a / (5593)=b:** Preserve the consolidation outcome; supersede the original strict-bilateral-T0/old-Core-fallback design with the Owner-selected clean single-Core cutover. Rejected: baroque logical-shard endpoint/process lifetime and dual-directory compatibility machinery. New tenant process lifetime is ordinary Core-owned lifetime.
- **(5585)=a / (5643)=ok:** 32-lowercase-hex tenant ID is daemon boot nonce + never-reused monotonic nonzero uint64 incarnation, globally allocated across that daemon's Core generations, with per-instance decimal child allocation and external gs mapping. Require candidate_instance_id on shard_launch and daemon_boot_nonce on shard_drain; boot-scoped credential floors, no predecessor-boot reuse, no ambiguous reservation retry. Keep bounded overflow/replacement independent.
- **(5583)/(5584)/(5590)/(5591), reconciled:** Capability-only selection after committed cutover, no new flag. Ensure/authenticate a capable expected Core before shard-first selection; no standalone fallback on absence, uncertainty or incapable Core. Prefer eligible same-supported-version expected hash, then capable non-retiring generation. Never admit a drain-only generation. Old0.55.x plugins are refused by the0.56 minor boundary and require update/session restart; updated0.56 callers work.
- **(5589)/(5596), reconciled:** Pre-existing standalone gs records remain historical/preflight inputs, not published logical tenants. Keep legacy v1 decoders/utilities and unremoved CLI parsing; remove only unreachable production standalone selection after Core-required routing. The earlier permanent T0 old-Core fallback requirement is superseded by (5593)=b/(5792)=a.
- **Four-pillar isolation:** recover each tenant panic/callback/event path and quarantine only that key; separate hard-coded tenant Limits and adapter-local bounded counters from Core/siblings; independent10m idle and profile/boot/credential drains with active children attached; generation retirement/pinning preserves active/reserved/unconsumed work and durable exit-before-Ack. Errors/uncertainty retain state. Core process owns one canonical adoption/attachment/Ack view; no duplicate logical-record owner.
- **(5513), (5594)-(5598), (5641)/(5642):** Same-version steady-state max3 physical processes, closed exceptions only (remote lock workers, hash-mismatch/non-pipe native lock fallback, direct CLI serve --stdio). Base daemon/Core/PTY spawns are explicitly allowed; shared bootstrap is not blanket shard permission. wssplash is non-resident; legacy Python drain-only and lock-supervisor dispatch-only remain. Legitimate same-version hot reload is transience, not a new exception. Runtime guard holds a real eligible tenant alive, checks shared Core PID and zero standalone shard processes, and detects an existing-call-site regression. Both guards enforce immediately in default/CI on Child3 landing.

## Prior Decisions

Owner (5792)=a explicitly reopened and superseded (5647)-(5650), settled open (5774) as option b, and reversed auto-confirmed (5778). The prior 0.55.x patch exception and its minor-floor prohibition no longer authorize this work. Rejected: expanding that exception to ordinary automatic old-client takeover; deferring the cutover for patch-safe isolation. Preserve (5593)=b single-Core ownership, (5585)/(5643) identity, (5773) exact inventory schema, (5776) authoritative locked recheck/original-owner result recovery and (5777) pure preflight readers. (5775) still stages one compatibility row, now for 0.56.0 T3 with pending routing evidence completed before activation.

## Constraints

- Release isolation: implementation and version-bump work lands on track/0.56; target 0.56.0, T3 explicitly approved under (5792)=a. Do not advance develop from 0.55.x until track integration, full verification and fresh Owner approval. This promotion-document branch is not the implementation track. Old 0.55.x plugin sessions must update the plugin and restart after the minor boundary; no cross-minor continuity promise.
- Preserve holder v1, tenant schema5773, original-owner busy recovery5776 and pure preflight5777. Keep opt-in defaults; never pilot multiplexer settings without direct live Owner supervision. New/modified tests obey unified wait criteria. No forced stop, synthetic Ack, hidden history loss or T4. Read applicable AGENTS.md path manuals before implementation.

## T3 Enforcement Evidence and Required Ordering

Go paths below are under agents-plugin-tool. At both audited baselines, internal/wsdashboard/minor_floor.go:153-176 reads the shared floor, rejects an unreadable/malformed value and refuses a candidate minor below it unless explicitly overridden; :179-201 atomically writes candidate minor and can lower it under --below-floor. daemon_start.go:54-64,93-103 checks under dashboard.lock before wsmeta.Open, but :523 starts recovery before :560 advances the floor and :568 publishes the endpoint. Thus existing check semantics are sufficient for old-runtime refusal only after routing moves the durable 0.56 write ahead of writable stores/recovery/admission/cleanup. This is an explicit routing prerequisite, not proof that current source already has safe ordering.

The released external agents-plugin-wsflow/bin/ws-mcp-launcher.py:1401-1417 refuses a lower-minor candidate and tells the user to update the plugin/restart; :1891-1905,1927-1928,2073-2081 apply lifecycle/connection guards. Its ordinary absence/reconnect paths (:1914-1943,1984-1985,2011-2057,2290,2418,2570-2595) can otherwise launch its own runtime, which caused (5774). agents-plugin-tool/desktop/electron/daemon-connect.cjs:179-206 reads the floor and only tries eligible fallbacks; lkg.cjs:116-157 compares candidate major.minor and fails closed on unreadable floors. A durable 0.56 floor excludes 0.55.11 in those frozen paths. internal/wsdashboard/ensure.go:229-231,266-274 checks before replacement/spawn; daemon_start.go:93-103 independently refuses a direct old start before opening metadata. internal/wsdashboard/proxy.go:290-293 rejects a supplied cross-minor launcher version. Empty-version/direct-holder access is not made safe by these guards; do not widen the verdict to arbitrary manual access.

Routing must synchronize the release/runtime/plugin/Electron version identities to 0.56.0 using the existing release process on track/0.56 before production activation; an executable still identifying as 0.55.x cannot establish this fence by the ordinary candidate-minor writer. Never publish a production 0.56 startup path that records the floor before its required preflight. Before any later develop integration, run the required full verification and obtain Owner approval to advance that branch. Routing owns the prerequisite frozen old-client absence/reconnect and Electron fallback tests, direct old-daemon refusal, malformed/unreadable-floor failures, crash before/after durable write and forward history/recovery tests that demonstrate the ordering. Guard Phase2 verifies this routing-owned evidence through prerequisite fixtures. Source review is not an executed runtime proof.

## Verified Shipped Surface and Compatibility Evidence

Released v0.55.11 is `d5135abab00c747c5afaf47ad0e8e805f72bb402`; promotion reader `48e01392ad8160a6be1d502cbc17e05dd9a1a68a` is a later development snapshot. Independent tag/source verification established: Codex shard holders were never in v0.55.11 or any official tag; they are post-tag develop-only. AGY shard holders shipped in v0.55.10/v0.55.11 opt-in default false; Core and PTY shipped active. The tag's cmd/ws-mcp/holder.go:123 constructs acpshard only; codex/framed factory registry and codexshard package are introduced in the diff to48e01392. agy-config-manifest.json:44-46 is unchanged across those baselines and defaults false.

Use the service child's Old Reader/Writer Evidence table for exact per-version reads/writes and irreversible downgrade consequences, and its pinned build/OS/hash fixtures. Forward0.55.11->0.56.0 must pass default-false and opt-in-true AGY plus Core/PTY cases; current Codex/framed fixtures must be labeled development-only rather than fabricated released migration evidence. Confirm0.55.x caller/new-daemon refusal and update/restart guidance, updated0.56 callers, holder1, durable0.56 floor before mutation and frozen-client fallback refusal. Stage one new (5792)=a T3 compatibility row in service, explicitly pending routing checks; routing completes that evidence before activation (5775).

Retain the verified namespace history: released shard records exist only under `<dashboard dir>/live/holders-go/shards`; no release created a pre-live `<dashboard dir>/holders-go/shards` namespace. Legacy pre-live Core/PTY remain distinct historical inputs, not renamed tenant records. Unreadable/missing/unknown old associations are uncertainty, not proof of successful migration.

## Completion Criteria

- Implement isolated service and stage its0.56.0 T3 evidence row, then complete routing version identities, pure preflight, authoritative locked recheck and early durable0.56 floor, then guards/cleanup after the budget chore. Routing owns the explicit floor-ordering prerequisite within its Phase1; no unnamed external migration owner is assumed.
- Done: all3 children land on track/0.56 and become .done; eligible adapters share one Core discovery/ownership view; no committed production standalone fallback; history from both audited baselines reopens unchanged; AGY false/true and Core/PTY preflight, racing unacked result recovery, T3 floor/crash-forward-restart and frozen old-launcher/Electron refusal tests pass; updated0.56 callers work and old0.55.x sessions are told to update/restart; four-pillar isolation and static/runtime process guards pass; obsolete selection and transitional docs are cleaned; the single T3 row contains verified service and routing evidence.
- Full verification and explicit Owner approval are required before integrating track/0.56 and advancing develop to the new minor. This ticket promotion itself does not authorize branch integration or release.

## Closure (2026-12-19)

### Owner Approvals and Promotion Refs

- **Owner approvals:** `(6140)=a` (promote `track/0.56 -> develop` T3 minor bump now and close Epic `261217`), `(6141)=b` (Home Mac canary ONLY may cut over forward-only to `0.56` post-land; Office PC canary stays held on `0.55.x` until Owner returns to the office), and `(6145)=a` (accepted Review Finding R1 at `ai-docs/manuals/ws-mcp.md:4186-4194` — Codex Plugins UI upstream limitation for first installation / stale plugin-managed MCP refresh accepted as documented under the 5-part standalone CLI recovery runbook).
- **Pre-`0.56` `develop` baseline SHA:** `ff79ace4ab55b52b8d7a8bcd2e1ecddba1ed6b33`
- **`track/0.56` source SHA:** `66c8ae536ed53d8fc33071fc4919ca9a8ef89e6c`
- **Common merge base SHA:** `0048bc62780b0c01ed8557dd693be21fb1e636df`
- **Integrated candidate tip:** `90248378a3d461b91fd3fb80f6019f86b0c04908` (`77ccbd095a86` -> `d2015de3b429` -> `7c768bbd60ba` -> `46472a1c258c` -> `90248378a3d4`)
- **Landed `develop` merge commit SHA:** `375036e76043ee243d7395c763cd1e30eed86a35`

### Completed Child and Companion Tickets

All child and stabilization tickets are `.done/` on `develop`:
- `261217-feat-core-holder-multitenant-shard-service` (`.done`)
- `261217-feat-adapter-shard-routing-core-holder-cutover` (`.done`)
- `261217-feat-three-process-guards-and-standalone-shard-cleanup` (`.done`)
- `261217-chore-codify-three-process-budget-and-exceptions` (`.done`)
- `261219-bug-core-holder-windows-runtime-and-test-parity` (`.done`)
- `261219-bug-track-056-full-suite-debt-and-zombie-reaping` (`.done`)

### T3 `0.55 -> 0.56` Migration / Compatibility Boundary

- Bumps `wsflow`, runtime manifest, and daemon version floor to `0.56.0` / `0.56.0-dev` (`>=0.56.0-dev <0.57.0`), retires standalone `ws-mcp serve`, and enforces the durable `daemon-minor-floor=0.56` boundary before writable-store open, recovery, admission, or cleanup.
- Strictly forward-only daemon cutover with no rollback once SQLite/schema migration runs; `0.55.x` plugin sessions are refused with update/restart guidance.
- `codex.app_server_multiplexer` and `agy.acp_multiplexer` remain `default=false` (never piloted without live Owner supervision).
- Standalone 5-part host-neutral CLI recovery runbook added in `ai-docs/manuals/ws-mcp.md` (`d2015de3b429`) and `ai-docs/manuals/release-compatibility.md` rows 62/63 refreshed.

### Conflict Resolutions, Semantic Overlaps, and Windows Fixes

- Resolved all 12 textual conflicts (`AGENTS.md`, `cmd/ws-mcp/main.go`, `session_migration_clone_test.go`, regenerated `tools_generated.go` & `testdata/return-shapes/baseline.json`, `pishard/host.go`, `wsagent/pirpc_shard_test.go`, `wsholdergo/protocol.go`, `wsholdergo/server_transport.go`, both `plugin.json`, `runtime.json`) and 44 semantic overlaps.
- Enforced strict gated Core-tenant virtual Pi `StopShardSession` contract (Core hello advertises `FeatureMultiTenantShards` + `FeatureShardSessionStop` iff `ShardAdapters != nil`; fail-closed client/hub/tenant-dispatch rejecting native Core children, reservations, missing `ShardSessionStopper`, and unsupported peers with zero legacy `Stop` fallback; single-Core endpoint preserved).
- Included native Windows stabilization fixes: `7c768bbd60ba` (`unique_runtime_temp_path` launcher staging fixing 260-char `MAX_PATH`, `pre_router_route_test.go` floor seed, `runner_core_history_test.go` unsettled held-child + `h.quiesce`), `46472a1c258c` (`lead_handoff_test.go` `+2` `h.quiesce(id)` for Windows status-vs-persist test race), and `90248378a3d4` (`ws-mcp-launcher.py` single-owner `_winapi.PeekNamedPipe` / nonblocking `FileIO` fixing genuine Windows `pipe.close()` vs `read_stderr` `ReadFile()` production deadlock + `[0, budget]` remaining timeout clamp fixing IEEE-754 ULP overshoot; launcher SHA-256 `7f1fc45a50a0984b4a0e60284b1da09d4d593c0b50505a37195cede01b167013`).

### Verification Summary and Honest Disclosures

- **Darwin (arm64, Go 1.23.12, Homebrew Python 3.15.2):** full `-race` `26,581P/0F/39S` across all packages (1 pre-existing `FileIOCounters` flake retry passed 5/5 + full group), `TestLeadRowTaken -race -count=10` `40/40`, `wsflow` Python `266P/0F/5S` (`-W error::ResourceWarning` `39/0/2`; macOS default system Python 3.9.6 lacks `Path.write_text(newline=)` in `test_bump_ws_version.py:58`), `TestLauncher -race` `5/5`, static guards `4/4`, frozen cutover `18/18` (`5/5` embedded Go, `0` skips/warnings), `GOOS=windows` cross-compile `8/8`, assets + 93 FE bundles + `tsc` 7.0.2.
- **ThinkPad Windows 11 (`go1.26.2`, `CGO_ENABLED=0` so no native `-race`, Git `2.38.1`):** Run 1 (`d2015de3b4`) `6/9` (`Check 8` `git_worktree` environmental Git `<2.41` `GIT_ATTR_SYSTEM` failure on untouched `git_merge_plan_scratch.go:85` disclosed), Run 2 (`7c768bbd60ba`) 3/3 targeted fixes PASS, Run 3 (`90248378a3d4`, launcher SHA-256 matched, 0 leaks) `Check 0` `4/0/0`, `Check 6t` `TestLeadRowTaken -count=20` `80/0/0`, `Check 5t` `TestLauncher` `3/0/2` (39-char scratch prefix), `Check 9` full `wsflow` Python suite `267P/0F/3S` + 1 cold-cache `go run` 60s timeout error (`test_runtime_contract_matches_agentless_capabilities`), 0 assertion failures, 0 hangs.
- **Independent 4-lens `:large` reviews:** `30326161-01-findings.md` (`ff79ace4..7c768bbd`) + `9bec9b53-01-findings.md` (`7c768bbd..90248378`) clean across Fit (395 paths), Test, Performance, and all runtime Correctness; sole Important R1 accepted by Owner `(6145)=a`. Immediate range sweep `61d94cbab909..375036e76043` claimed at `6ef23971b170` and dispatched in parallel.


## Resolution (2026-12-19)

All child and companion tickets landed on track/0.56 (66c8ae536ed5) and promoted into develop (375036e76043ee243d7395c763cd1e30eed86a35; pre-0.56 baseline ff79ace4ab55) under Owner (6140)=a, (6141)=b, and (6145)=a.

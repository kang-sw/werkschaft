---
title: "테스트 비결정성 Phase 1: 확인된 캐시 무효화·백그라운드 고루틴 종료 join 6곳 즉시 봉합"
parent: 261210-epic-test-nondeterminism-elimination
related:
  261210-refactor-wsagent-race-timeout-and-acp-recovery-stability: sibling test reliability track
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 52d6719552dbf6aa
sage-review-completeness-reviewed: 52d6719552dbf6aa
completed: 2026-12-10
---

# Seal Six Confirmed Non-Deterministic Cache and Background Shutdown Join Boundaries

## Background

During v0.55.5 release CI verification and the subsequent 4-axis static audit (`test-nondeterminism-elimination`, 2026-12-10), six concrete sibling defects to the `hudTierCache` leak were identified across `wsconfig`, `execjob`, `mcp`, and `wsagent`:

1. **`internal/wsconfig/compaction_summary_compat_test.go` (`TestCompactionSummaryDowngradeRewriteAndReopen`, lines 78–95):** rewrites config directly via `os.WriteFile` and constructs a fresh resolver without invalidating the global watcher/revision-backed `wsconfig` snapshot (`internal/wsconfig/ram_snapshot.go`), risking stale snapshot reads before watcher notification arrives.
2. **`internal/execjob/hosted.go` (lines 381, 389, 421, 674, 700 vs `Close` lines 1105–1119):** retirement and reconciliation goroutines are not deterministically joined before `Close` tears down quit channels, timers, and stores.
3. **`internal/mcp/whiteboard_retirement.go` (lines 29, 46, 62):** detached filesystem sweeps deduplicated by two instance-owned maps (`cacheRoots`, `legacyRoots`), with a global default instance and an injectable sweep seam but no completion handle to drain/join during test or server shutdown (agents-plugin-tool/internal/mcp/whiteboard_retirement.go#L18-L28, agents-plugin-tool/internal/mcp/whiteboard_retirement.go#L39-L76).
4. **`internal/mcp/lead_mail_parked.go` (lines 42, 87):** stop path does not synchronize/join with an already-copied watch scan in flight.
5. **`internal/wsagent/werk_local_window_cache.go` (lines 126–128):** background probe uses a four-second timeout rooted in `context.Background()`; the backend-owned cache exposes per-round completion but is not joined by runner shutdown, which currently closes only the Werk effort cache after `r.wg.Wait()` (agents-plugin-tool/internal/wsagent/werk_local_window_cache.go#L96-L135, agents-plugin-tool/internal/wsagent/runner_conversation.go#L50-L55).
6. **`internal/mcp/hosted_render.go` (line 122):** async release goroutine lacks a completion/join handle on shutdown.

The missing invalidation and joins are confirmed statically against current source; cross-test contamination has not been reproduced. Left open, they allow stale config reads and post-teardown file I/O to contaminate subsequent tests across packages even when `t.Parallel()` is off.

## Decisions

- **(3259)=a (confirmed 2026-12-10):** Seal the 6 already-confirmed non-determinism boundaries first as Child 1 of `261210-epic-test-nondeterminism-elimination`, ahead of the larger `ConfigStore`, instance I/O observer, and guardrail children.
  - Rejected: deferring these 6 known fixes until after a broader 40+ candidate audit or `ConfigStore` rewrite (leaves live CI failure vectors unaddressed).
- **(3287)=ok (confirmed 2026-12-10):** Single Phase 1 fixing all 6 confirmed sites (`compaction_summary_compat_test.go` + 5 unjoined goroutine paths) with deterministic barrier tests and `T0 transparent` compatibility; Children 2–5 stay `Planned:` on the parent epic until Phase 1 lands.
  - Rejected: splitting into 6 micro-tickets or pre-drafting Children 2–5 before Phase 1 surfaces concrete shutdown patterns.
- **(3288)=ok (confirmed 2026-12-10):** Ticket placement at `ai-docs/tickets/todo/261210-epic-test-nondeterminism-elimination.md` and `ai-docs/tickets/todo/261210-bug-test-nondeterminism-immediate-cache-and-shutdown-joins.md` (`parent: 261210-epic-test-nondeterminism-elimination`).
- **(3289) (auto-confirmed 2026-12-10, design review):** The `wsagent` local-window probe drains through a cache-owned `localWindowCache.close()` called next to `b.efforts.close()` after `r.wg.Wait()` in `Runner.Close`, mirroring `werkEffortCache.close`: it cancels a cache-owned context that parents each probe's `werkLocalProbeTimeout`, fences new rounds permanently (a closed cache still serves cached entries but starts no probe, matching the effort cache's permanent `closed` flag), and waits for every in-flight round's `done` channel.
  - Rejected: binding probes to `r.wg` and the runner's context — `localContextWindow` is a `WerkBackend` value method with no runner reference, threading runner state into value copies contradicts the pointer-owned cache design (5c76288382), and a probe's `r.wg.Add` can follow `Runner.Close`'s `r.wg.Wait()`.
- **(3290) (auto-confirmed 2026-12-10, design review):** The whiteboard retirement sweep gets an instance-level wait hook on `whiteboardRetirement` (tracking launched sweeps) that test cleanup and the daemon-level teardown owning the shared `retiredWhiteboardPages` call; production keeps the `cacheRoots`/`legacyRoots` dedup state.
  - Rejected: draining in per-`Server` `Close` (throwaway render servers and unrelated connections would wait on another project's walk) and clearing dedup maps in production (reruns sweeps, adding file I/O against `performance.md`).
- **(3291) (auto-confirmed 2026-12-10, design review):** `hosted_render.go`'s async `release` registers on a package-level release tracker that test cleanup and daemon shutdown drain; the drain is bounded by the caller's shutdown context because it waits on the session-start tracker fetch (`s.tracker.checks.Wait()`). Expiry is never silent: test cleanup fails the test, and production shutdown logs the unreleased count.
  - Rejected: an unbounded drain, or a per-caller join that would hold up the roughly seven production render callers.
- **(3292) (auto-confirmed 2026-12-10, design review):** `LeadMailbox.WatchParked`'s stop installs a per-watch fence so `changed()` never fires after stop returns, without blocking when stop is called from inside `changed()` or the scan goroutine. Its regression proof is "no `changed()` after stop returns"; an in-flight scan may finish its peek after stop, and the mailbox-owned `parkedLoop` still exits once no watch remains.
  - Rejected: stop blocking until the in-flight `scanParked` finishes (deadlocks when stop is re-entered from `changed()`, which `scanParked` calls after releasing `pmu`).
- **(3293) (auto-confirmed 2026-12-10, design review):** `execjob` `Hosted.Close` joins only the `Holders.Stop` calls already issued (`stopHolder`, `retireOld`) and makes `retryRetire`/`reconcileUnlisted` exit on `h.quit`; it never stops surviving holders.
  - Rejected: stopping or retiring live holders during `Close` (holders survive daemon replacement per eecd323669).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/testing.md` — event-driven synchronization (channels/barriers), CI-aware bounded waits (`wstestutil`), no new `time.Sleep` or `< 1s` `time.After`, and `TestTestwaitRatchet` compliance.
  - `ai-docs/manuals/performance.md` — zero extra hot-path file I/O or lock contention on interactive request paths; shutdown joining must not block unrelated live requests.
  - `ai-docs/manuals/release-compatibility.md` — `T0 transparent`; preserve all on-disk formats, MCP wire shapes, and backward-compatible signatures.
  - `ai-docs/manuals/shipped-surface-boundary.md` — no repo-local leakage into shipped surfaces.
- **No goroutine-abandonment shortcuts:** Every fixed background routine must either be cancelled and joined via a WaitGroup/done channel before its owner's `Close`/`Stop` returns, or expose an explicit drain/shutdown hook called in production teardown and test cleanup.
- **Shared `Runner.Close` surface:** `261210-refactor-wsagent-race-timeout-and-acp-recovery-stability` may add a durability drain to `Runner.Close`. Merge order is coordinated at integration, and the local-window drain (3289) must not wait on anything that drain holds.
- **Scope boundary:** Fix only the 6 confirmed sites and their unit/shutdown tests, plus the teardown call sites that invoke the new drain hooks (3290, 3291). Do not introduce `ConfigStore` (Phase 2), instance I/O observers (Phase 3), or repo-wide `goleak` wiring (Phase 4) here.

## Prior Decisions

- eecd323669 (2026-12-07, commit): "A daemon-owned controller was rejected because ordinary holder survival across replacement is the fixed architecture." — bearing: constrains
- 5c76288382 (2026-12-04, commit): "Use pointer-owned cache state across WerkBackend value copies, keyed by provider/BaseURL/model, with single-flight probes" — bearing: constrains
- e2aca179cb (2026-11-19, commit): "Compatibility: T0 - all additions are in-memory runtime fields and prompt text; no store, hello, tracker, or manifest shape changes." — bearing: constrains
- 945081eeb8 (2026-12-08, commit): "Close unmounts and synchronously joins watcher resources after HTTP shutdown; serialize swaps/reverts with shutdown" — bearing: supports
- 641d0cc6ea (2026-11-22, commit): "Runner.Close waits for every loop, then calls awake.Close, which releases a held assertion and joins the worker, so a late Acquire cannot outlive shutdown." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Six named source/test files across agents-plugin-tool/internal/{wsconfig,execjob,mcp,wsagent}/ |
| scope.surface | cross-module | Hosted.Close, LeadMailbox.WatchParked and Runner.Close lifecycle boundaries span four internal packages |
| scope.new_public_symbol | unknown | Explicit drain hooks are permitted but their visibility is unspecified |
| scope.new_type_contract | unknown | Completion/admission tracking design and lifecycle hook signatures are unspecified |
| scope.test_surface | existing | compaction_summary_compat_test.go; mcp/whiteboard_retirement_test.go and lead_mail_test.go; wsagent/werk_local_window_transport_test.go |
| complexity.reuse_points | confirmed | InvalidatePath reloads known snapshots; whiteboardRetirement.sweep is injectable; localWindowCache.completion exposes round completion |
| complexity.side_effect_risk | high | Shutdown joins can deadlock callbacks or close shared dependencies while work remains admitted |
| risk.correctness | high | Five asynchronous ownership boundaries require admission fencing and cancellation before joining |
| risk.fit | moderate | Preserve surviving exec holders, shared whiteboard sweep ownership and pointer-shared backend caches |
| risk.test | high | Deterministic barriers must prove in-flight ordering across five paths; race runs remain required |
| risk.security_or_contract | moderate | Preserve T0 formats and wire/signature contracts plus whiteboard liveness guards during lifecycle changes |

## Phases

### Phase 1: Seal Confirmed Config Invalidation and Five Background Shutdown Joins

1. **`wsconfig` compat test boundary:**
   - Fix `TestCompactionSummaryDowngradeRewriteAndReopen` (`agents-plugin-tool/internal/wsconfig/compaction_summary_compat_test.go`) to invalidate the written path deterministically (matching the `wsconfig.InvalidatePath` contract) before reopening with a fresh resolver, and verify zero stale reads under repeated `-race` runs.
2. **Deterministic shutdown joins for the 5 audited goroutine paths:**
   - `agents-plugin-tool/internal/execjob/hosted.go`: during `Close`, join the already-issued holder stop/retire goroutines and make retry/reconciliation goroutines exit on `h.quit` before closing/tearing down backing stores; surviving holders stay alive (3293).
   - `agents-plugin-tool/internal/mcp/whiteboard_retirement.go`: track launched sweeps on the `whiteboardRetirement` instance and expose a wait hook called by test cleanup and daemon-level teardown; keep dedup state in production (3290).
   - `agents-plugin-tool/internal/mcp/lead_mail_parked.go`: fence each watch so no `changed()` fires after its stop returns, without blocking a stop re-entered from `changed()` (3292).
   - `agents-plugin-tool/internal/wsagent/werk_local_window_cache.go`: add `localWindowCache.close()` (cache-owned cancel, permanent new-round fence, wait on in-flight rounds) and call it next to `b.efforts.close()` in `Runner.Close` (3289).
   - `agents-plugin-tool/internal/mcp/hosted_render.go`: register the async `release` on a package-level release tracker drained, bounded by the shutdown context, by test cleanup and daemon shutdown (3291).
3. **Barrier-driven regression tests:**
   - For each of the 5 shutdown paths, add or extend deterministic tests (using channel barriers/hooks, not sleeps) proving an in-flight background operation is guaranteed finished before `Close`/`Stop` returns and performs zero post-close work/file I/O. Exception: the parked-mail watch proves no `changed()` fires after stop returns (3292).
4. **Verification (`w5090`, from `agents-plugin-tool/`, which contains `go.mod`):**
   - `go vet ./internal/wsconfig ./internal/execjob ./internal/mcp ./internal/wsagent ./internal/wstestutil` (Linux and `GOOS=windows`) — exit 0.
   - `go test -race -count=5 -run 'TestCompactionSummaryDowngradeRewriteAndReopen' ./internal/wsconfig` — PASS.
   - Targeted `-race -count=5` runs on the new/updated shutdown-join tests in `./internal/execjob`, `./internal/mcp`, and `./internal/wsagent` — PASS.
   - `go test -race -count=1 ./internal/wsconfig ./internal/execjob` and `go test -count=1 ./internal/wstestutil` (`TestTestwaitRatchet`) — PASS.
   - `go vet` (Linux and `GOOS=windows`) and `go build` for whichever daemon package (likely `./cmd/ws-mcp`) receives the (3290)/(3291) drain calls — exit 0.
   - `go test -race -count=1 -timeout 30m ./internal/mcp` and `go test -race -count=1 -timeout 30m ./internal/wsagent` (full packages, since the new joins sit on shared teardown paths) — PASS.

### Result (be8906ebc) - 2026-12-10

Landed on `impl/develop/had-cod-dimly` (`a4aa285ed..be8906ebc`, T0, test plus in-memory teardown only):

- `b9db79a0a`: `compaction_summary_compat_test.go` calls `wsconfig.InvalidatePath` after the downgrade rewrite. New `internal/mcp/background_drain.go` adds a ctx-bounded `inflight` counter and `DrainBackground(ctx) (sweeps, renders int)`. Whiteboard retirement sweeps count on the instance (`whiteboardRetirement.wait`) and keep their dedup maps (3290). Hosted render `release` counts on the package tracker `hostedRenderReleases` (3291).
- `44682930f`: `execjob.Hosted` admits background stop/retire/reconcile/retry goroutines through `goBackground`, which refuses work once `closed` and calls `Add` under `h.mu`. `Close` (now `closeOnce`) closes `quit`, marks itself closed, stops the retry timer, waits for admitted goroutines, then closes Locks and Store. Surviving holders are never stopped (3293). `hosted_launch.go` retire/stop launches use the same admission. Tests: `TestHostedCloseJoinsHolderStop`, `TestHostedCloseJoinsRetireRetry`.
- `ccfb30f33`: `localWindowCache` owns `ctx`/`cancel`/`closed`. Probes parent their timeout on the cache context. `close()` fences new rounds, cancels, and waits outside the lock on admitted rounds. `Runner.Close` calls it next to `b.efforts.close()` (3289). Test: `TestWerkLocalWindowCloseDrains/{cache,runner}`.
- `b040ae211`: the daemon (`cmd/ws-mcp/dashboard.go`) runs `mcp.DrainBackground` after `closePool()` with a 10s budget and logs `sweeps=/renders=` on expiry. The `internal/mcp` TestMain fails the run on a nonzero drain. Per-test `t.Cleanup` drains, registered after `TempDir`, cover every render call site and the shared whiteboard/page-source fixtures. Tests: `TestInflightDrainOrdering`, `TestHostedRenderReleaseDrainOrdering`, `TestWhiteboardRetirementDrainOrderingAndDedup`.
- `c6b2c0b11`: `WatchParked` gives each watch a `firing` fence. `stop` waits for an in-flight `changed()` unless it is called on the scan goroutine (goroutine id taken from the `runtime.Stack` header, recorded by `parkedLoop`), so a stop re-entered from `changed()` never blocks (3292). Tests: `TestWatchParkedStopWaitsForFire`, `TestWatchParkedStopReentrant`, `TestWatchParkedStopDuringPeekPreventsFire`. The parked-exit test moved to `wstestutil`, and its testwait baseline row was removed.
- `be8906ebc`: corrected the daemon drain comment (`WaitProxy` bounds proxy callers; `host.wait` joins replacement work). Comment only.

Verification (w5090, from `agents-plugin-tool/`):
- `go vet` for the five packages plus `./cmd/ws-mcp`, Linux and `GOOS=windows`: exit 0. `go build ./cmd/ws-mcp`: exit 0. 0 warning lines.
- `-race -count=5`: `TestCompactionSummaryDowngradeRewriteAndReopen`, the execjob, mcp (`TestInflightDrainOrdering|TestHostedRenderReleaseDrainOrdering|TestWhiteboardRetirementDrainOrderingAndDedup|TestWatchParked`) and wsagent (`TestWerkLocalWindowCloseDrains|LocalWindow`) targets: PASS.
- `-race -count=1 ./internal/wsconfig ./internal/execjob`: PASS. `-count=1 ./internal/wstestutil` (with `AGENTS.md` and `ai-docs` synced; includes `TestTestwaitRatchet`): PASS.
- Full `-race ./internal/wsagent`: PASS (282.7s).
- Full `-race ./internal/mcp`: 2 failures that also fail identically at base `a4aa285ed`, found by A/B on w5090 with this branch's diff reverse-applied: `TestSpawnIdiomSitesListIsComplete` (`lead-coauthor-paged-document` is missing from `spawnIdiomSites`) and `TestDevOnlyDiscovery/{dev,0.55.4-dev}` (`exec_locked` schema is 1665 B, over the 1450 B limit). Neither touches a file in this diff. A base fixture gap (`lifecycleProcess` lacks the `HolderKilled` method that `574997562` added) also breaks `TestMiniAssistantPureLookupHasNoOwnerMailOrHolds` and `TestCompactionConfigTune*`. `develop` fixes it in `fa6ab95c8`. With that one-line fixture applied to the remote copy only, these pass at both head and base.
- Full `-race ./cmd/ws-mcp` (same fixture overlay): head PASS (1089.7s, 0 warnings). Base fails `TestCompanionBrainPersona*` and `TestHostedRemoteLockedWakeLifecycle` (too many open files) in the same run, so those intermittent failures predate this branch.

Review (lite): `code-review-lite` and `code-review-performance:medium` both returned 0 Critical, 0 Important, 0 Minor. Both noted the overstated drain comment, fixed in `be8906ebc`.

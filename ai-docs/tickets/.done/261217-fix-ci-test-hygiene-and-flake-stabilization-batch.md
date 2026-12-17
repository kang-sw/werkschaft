---
title: CI Go 테스트 위생·플레이크 10건 일괄 안정화
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 934401507f9022ca
sage-review-completeness-reviewed: 934401507f9022ca
completed: 2026-12-17
---

# CI Go Test Hygiene and Flake Stabilization Batch

## Background

The CI and dogfood reports identify ten groups of test and fixture risks in `agents-plugin-tool` at `develop @ 19f17cbae121`. Source inspection confirms the code paths below. It does not reproduce individual incidents or establish every historical cause. Site 5 closes an assertion gap. The other sites address timing, framing, publication and fixture isolation hazards. Preserve production behavior and default timeouts throughout.

## Decisions

- **Owner standing autonomy:** `pref.low-risk-autonomy-ci-soak-and-sweeps` authorizes this batch of low-risk CI test-hygiene and flake fixes.
- **Compatibility posture: T0.** Every change is test-only or an unexported test seam. Zero production contract changes, zero exported API/type/event/store/config changes, and zero production default-timeout semantic changes (for example, `finishLine`'s production 1s cutoff, the 5s `wscomputeruse` probe default, and hosted lock timeout behavior remain intact).
- **Scope excludes Dogfood `#7`:** `viewed_performance_test.go` is intentionally excluded until `261215-refactor-board-rail-scroll-scheduler-migration` lands.
- **Foreign-row readiness (auto-confirmed).** Serialize mutation and inspection within one conversation-loop request. Rejected: extending the heartbeat interval, because every loop step may call `settle()` (`runner_conv.go:1013-1022,1061-1070`).
- **Shutdown wait (auto-confirmed).** Use a private per-conversation override for the test's drain budget. Rejected: a mutable package timer, because the test uses `t.Parallel()` and could affect unrelated runners.
- **Hosted timeout (auto-confirmed).** Gate timer creation in a fixture-only controller build via a loopback handshake. Rejected: an in-process parent hook, because `internal/execjob/hosted_lock.go:179-186` invokes the controller as a separate executable. No test switch may ship.

- **Switch-read fixture (auto-confirmed).** Bind a private closed `tierBadgeCache` to the fixture reader. Rejected: sharing the daemon's closed cache, since startup reload still advances its revision.
- **Forwarder join (auto-confirmed).** Check for early return at the validated control-EOF marker. Rejected: `ShortTimeoutTimer`, reserved for timeout-error tests by `internal/wstestutil/wait.go:285-289`.
- **Version probes (auto-confirmed).** Set `probeTimeout` before concurrent use and preserve real probe coverage. Rejected: replacing `m.execute`, a method (`internal/wscomputeruse/process.go:58`) with no assignable hook.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- Follow `ai-docs/manuals/testing.md`:
  - Unified wait criteria (`rule.unified-test-wait-criteria`): positive waits use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`; no new raw `time.Sleep`, `time.After`, raw `time.NewTimer`/`time.NewTicker`, non-browser `context.WithTimeout`/`WithDeadline`, or positive-budget `WaitFor`/`Deadline` calls in tests. Negative/quiescence checks need a causal barrier or an adjacent `// testwait:allow-negative <reason>`.
  - Elapsed-time measurements (Category C) belong in a `//go:build timing` file or a mockable clock seam, not default correctness tests.
  - `TestTestwaitRatchet` must pass with **zero new baseline rows**; removing guarded waits also requires removing their stale baseline entries (four bootstrap entries at `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-wsholdergo-2612-01.tsv#L4-L7`, owned by `261214-refactor-legacy-go-testwait-baseline-burndown`).
  - `TestWindowsTestStaticGuards` must pass with zero new exemptions; keep temp-dir/handle/close ordering and Windows-safe paths.
- Follow `ai-docs/manuals/release-compatibility.md`: T0 only; no cross-version surface changes.
- Keep tests host-neutral: no machine-local hostnames, no host-specific paths, and no machine-specific assumptions.
- Do not weaken assertions that pin real behavior; fix the test harness/fixture instead. Every changed test must pass standalone with `-count` and `-race`.

## Prior Decisions

- 2a9470ab79 (261215-fix-turn-aborted-interrupted-and-replay-boundary, 2026-12-17, commit): "separates interrupted/aborted child turns from resumable compaction cuts" — bearing: constrains
- 04b8bc17ff (2026-12-17, commit): "Only continuation acceptance advances its sequence, preserving the task's time and mark." — bearing: constrains
- 19f17cbae1 (261216-feat-whiteboard-sidecar-agent, 2026-12-17, commit): "Deferred Minor follow-ups WB-M01..WB-M11" — WB-M09 through WB-M11 cover sites 4 and 5. — bearing: supports
- 887f7826c9 (2026-12-15, commit): "Retain only loop-local status, diagnostic, mark and reporting decision." — bearing: constrains
- 3447503264 (2026-12-11, commit): "Compatibility: T0. Existing schema-1 readiness records, protocol fields, authentication and retained data are unchanged; both versions read the same records." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names nine sites across wsindex, wsholdergo, wsdashboard, wsagent and mcp; Phase 2 adds cmd/ws-mcp and wscomputeruse. |
| scope.surface | internal | Tests and unexported timer seams; existing exported contracts remain unchanged by Decisions. |
| scope.new_public_symbol | no | Decisions forbid exported API additions. |
| scope.new_type_contract | no | Private test overrides only. Existing runner, holder, dashboard and job contracts remain intact. |
| scope.test_surface | new-files | Existing correctness tests and a timing-tagged wsindex companion for the two elapsed bounds. |
| complexity.reuse_points | confirmed | wstestutil.WaitDeadline, startStaticRefreshFixture and settleHUDMeasurement exist. |
| complexity.side_effect_risk | moderate | Timer seams touch production paths and must retain defaults; parallel test uses require isolation. |
| risk.correctness | moderate | Framing, publication ordering and interrupted lifecycle assertions require causal synchronization. |
| risk.fit | moderate | Separate controller process limits parent-only timer seam feasibility. |
| risk.test | high | Host-load, race and Windows flakes span seven packages and subprocess fixtures. |
| risk.security_or_contract | moderate | Preserve timeout enforcement and process fencing while introducing test seams. |

## Phases

### Phase 1: Deterministic test synchronization and fixture isolation (sites 1–9)

1. **`agents-plugin-tool/internal/wsindex/storage_test.go:161-199` — `TestA4UnreachableWithCacheIsBoundedAndPending`.**
   - Root cause: line 167 sets `c.opts.WriteTimeout = 1500 * time.Millisecond` before `h.initIndex(c)` at line 168; `initIndex` (`agents-plugin-tool/internal/wsindex/harness_test.go:224-231`) performs the bare-repo initialization under that 1.5s write timeout, which can race on Windows/loaded hosts. Lines 173-190 also make raw `time.Now()` / `time.Since()` wall-clock elapsed assertions in a default correctness test.
   - Fix: move `c.opts.WriteTimeout = 1500 * time.Millisecond` after `h.initIndex(c)` so initialization uses the normal timeout. Remove the raw wall-clock elapsed assertions from the default test and keep the functional assertions (stale view, `TimedOut == DefaultReadTimeout`, `WritePending`, pending-log registration) and move both elapsed bounds with their original thresholds to `internal/wsindex/storage_timing_test.go` under `//go:build timing` per Category C. Share setup without timing the default test.
   - Verify: `cd agents-plugin-tool && go test ./internal/wsindex -run '^TestA4UnreachableWithCacheIsBoundedAndPending$' -count=20 -race`. Also run `go test -tags timing ./internal/wsindex -run '^TestA4UnreachableWithCacheIsBoundedAndPendingTiming$' -race -count=20 -timeout 15m` from the module root. Record original and companion names, file, build expression and `go test -list . ./internal/wsindex` inventories for default, heavy, timing and heavy,timing.

2. **`agents-plugin-tool/internal/wsholdergo/bootstrap_forward_test.go:20-93` — `TestBootstrapJoinsReadinessForwarder`.**
   - Root cause: lines 57-63 encode the forwarded record and decode the child identity with a temporary `json.NewDecoder(conn)`. The decoder can read ahead beyond the variable-length JSON identity into its trailing newline and the child's 1-byte TCP sync marker (`ensure_test.go:71`), so the subsequent `io.ReadFull(conn, controlClosed[:])` at lines 70-73 reads the raw socket instead of buffered bytes and blocks until deadline. Lines 49/55 use positive-budget `wstestutil.Deadline(t, DefaultStartupTimeout)` and lines 76-82 use a legacy 1s `time.NewTimer` observation window.
   - Fix: retain the decoder and read its buffered remainder followed by the connection (for example, `io.MultiReader(dec.Buffered(), conn)`), consume the JSON encoder's trailing newline, then read and validate byte 1. Merely sharing a bufio.Reader does not recover bytes already held inside json.Decoder (`agents-plugin-tool/internal/wsholdergo/ensure_test.go#L68-L73`). Use `wstestutil.WaitContext(t)` for the launch and `WaitDeadline(t)` for both socket deadlines. Once the validated control EOF marker proves the child is held, use an immediate nonblocking `select` on `done` and fail on early return before sending the release byte. Join `done` with `WaitSignal`, verify the returned record and process exit, and keep failure cleanup. Delete the four retired baseline rows. Exercise both coalesced and split JSON/newline/marker reads.
   - Verify: `cd agents-plugin-tool && go test ./internal/wsholdergo -run '^TestBootstrapJoinsReadinessForwarder$' -count=20 -race`.

3. **`agents-plugin-tool/internal/wsdashboard/fragment_switch_read_test.go:22-63` — `TestSwitchReadFreshValidation`.**
   - Root cause: line 23 uses `startPageFixture(t)`, whose asynchronous `hudTierCache` load (`agents-plugin-tool/internal/wsdashboard/pageview_hud_tier.go:204-250`) increments `rev` asynchronously; `pageReader.sessionStampContext` includes `hudTierCache.revision()` (`page_reader.go:652-660`), so `c.rev` can bump `0 -> 1` between Read #2 and Read #3 and break the fresh-reuse assertion. The silent snapshot change at line 50 follows the reuse assertion and tests invalidation separately.
   - Fix: use `startStaticRefreshFixture(t)` (`stream_cache_test.go:319-327`) to close `hudTiers` and `tierBadges`. Startup reload (`daemon_start.go:586-589,668-670`, `companion_config.go:123-129`) can still invalidate a closed badge cache (`pageview_tier_badges.go:134-141,185-192`). Assign a fresh, already closed `tierBadgeCache` to the test reader's `badges` before capturing it in both `render` and `stamp`. Keep the daemon cache untouched by this substitution. Capture a single fixture time at second `:50` in the setup minute. Thread it through test-only fixture setup for the initial `livesession` snapshot (`pages_test.go:167-175`), the later silent write and `pageReader.now`. Preserve the default setup time for other callers. Pass a configured reader through an unexported constructor helper at `fragment_switch_read.go:17-19` if needed. Ordinary callers retain `d.pagesIn(lang)` and the default clock (`page_reader.go:65-69`). A fixed `UpdatedAt` alone can go stale (`internal/wslive/snapshot.go:586-594`). Preserve reuse, input mismatch and no-wake invalidation checks. Log view equality, generation, renders, read count, timing header and stamp on failure.
   - Verify: `cd agents-plugin-tool && go test ./internal/wsdashboard -run '^TestSwitchReadFreshValidation$' -count=20 -race`.

4. **`agents-plugin-tool/internal/wsagent/board_sidecar_steer_test.go:20-57, 211-300` — `WB-M09` and `WB-M11`.**
   - `WB-M09`: `queueBoardSteer` (`lines 47-57`) calls `wsinbox.Send` with `c.r.opts.Now()` and leaves `Entry.SentAt` zero. `wsinbox.Entry.Text()` renders `<ws:user at="...">` at minute granularity (`internal/wsinbox/user_message.go:56-79`), so two sends in `TestBoardSidecarSteerTaggedReplay` can straddle a minute boundary and produce different `p.attempts[0].Text` / `p.attempts[1].Text` (asserted at lines 227-229). Fix: pass a fixed nonzero `SentAt` in `queueBoardSteer`'s `wsinbox.Entry` so identical sends always render identical text across minute boundaries.
   - `WB-M11`: the rejoin subtest (`lines 259-264`) publishes `fresh` into `fresh.r.convs` under `fresh.r.mu` before initializing `fresh.replaying = true` (line 264) and sets `WhiteboardRevision` outside the existing registration/cleanup helper (`newBoardSteerLead`, lines 35-43). Fix: extract/reuse one registration helper that sets `WhiteboardRevision`, `fresh.replaying`, and any required fields before inserting under `fresh.r.mu`, and registers the existing `t.Cleanup` deletion; use it in both `newBoardSteerLead` and the rejoin subtest.
   - Verify: `cd agents-plugin-tool && go test ./internal/wsagent -run '^TestBoardSidecarSteer' -count=20 -race`.

5. **`agents-plugin-tool/internal/mcp/whiteboard_execute_delivery_test.go:157-192` — `WB-M10` (`TestWhiteboardExecuteInterrupted`).**
   - Root cause: lines 185-189 assert only the executor report error (`"executor turn interrupted"`), not the observer failed-lifecycle diagnostic. The runner classifies an aborted turn as `TurnInterrupted, "turn aborted"` in `classifyTurnEnd` (`agents-plugin-tool/internal/wsagent/runner_events.go:794-801`), stores that diagnostic for observer/lifecycle emission (`runner_events.go:823-828`), and only clears it for the persistent executor's own report (`runner_events.go:835-840`); the executor report formats `"executor turn interrupted"` in `whiteboard_execute_result.go:178-184`.
   - Fix: register `f.host.Runner.Watch` before `w.interrupt()` in the three interrupted cases. Filter by `w.id` and `Transition.Kind == "failed"` with a nil guard. Copy the diagnostic under synchronization without blocking the loop, and unregister on cleanup. Check the record while resident and the captured emission after `f.checkDelivery`/`f.mailed` joins the runner (`whiteboard_execute_test.go:209-220`). Require that the failed-lifecycle emission carries `State.Error == "turn aborted"` and the owner `LastTurn` carries status `TurnInterrupted` (the stamp has no diagnostic; `agents-plugin-tool/internal/wsagent/spawn.go#L556-L564`, `agents-plugin-tool/internal/wsagent/spawn.go#L715-L730`), while the executor report (`got.Error` / `item.Error`) remains `"executor turn interrupted"`.
   - Verify: `cd agents-plugin-tool && go test ./internal/mcp -run '^TestWhiteboardExecuteInterrupted$' -count=20 -race`.

6. **`agents-plugin-tool/internal/wsagent/session_migration_readiness_test.go:462-613` — Dogfood `#33` (`TestSessionMigrationReadinessEligibilityCodes`).**
   - Root cause: the test harness runs a 50ms heartbeat (`lead_fake_test.go:1271`). The loop invokes `heartbeat()` (`runner_conv.go:1013-1022`, `1029-1056`) and `settle()` (`runner_conv.go:1061-1070`), and for a foreign row `release()` sets `c.closed = true` (`runner_conv_state.go:533-556`). When the test marks the foreign lead at lines 604-613 and then calls `SessionMigrationReadiness`, the heartbeat can win and make readiness observe `MigrationClosed` (`session_migration_readiness.go:145-159`) instead of `MigrationNotHosted` (`session_migration_readiness.go:157-159, 203-214`).
   - Fix: run `fc.foreignRow.Store(true)` and the foreign `SessionMigrationReadiness` call inside the same `fc.do` callback, restoring the flag before returning. Capture result and error, check that `do` ran, and assert `MigrationNotHosted` on the test goroutine. Hold no runner or conversation mutex across the call. Create `wstestutil.WaitContext(t)` outside the callback and defer cancellation. The foreign path returns before the `c.reqs` send (`session_migration_readiness.go:157-180`), and the context bounds a regression into that path. Keep the non-lead case and all other eligibility assertions. Do not change heartbeat or release behavior.
   - Verify: `cd agents-plugin-tool && go test ./internal/wsagent -run '^TestSessionMigrationReadinessEligibilityCodes$' -count=20 -race`.

7. **`agents-plugin-tool/internal/wsdashboard/insights_page_test.go:158-187` — Dogfood `#6` (`TestInsightsPageTouchesNoFiles`).**
   - Root cause: `startPageFixture(t)` at line 164 leaves asynchronous HUD/index/insights setup running while the test measures process-global `fileOps()`. Background setup can add file operations during measurement and make the framed-page count differ from the 404 baseline.
   - Fix: call `settleHUDMeasurement(t, f.d)` immediately after `startPageFixture(t)`, matching `exec_hud_perf_test.go:64-65` and `exec_hud_changes_test.go:423,570` (helper at `exec_hud_perf_test.go:31-54`), before taking any `fileOps()` baseline.
   - Verify: `cd agents-plugin-tool && go test ./internal/wsdashboard -run '^TestInsightsPageTouchesNoFiles$' -count=20 -race`.

8. **`agents-plugin-tool/internal/wsdashboard/lock_routes_test.go:413-550` — Dogfood `#8` (`TestLockRoutesFallbackFenceAndQueuedCancel`).**
   - Root cause: the test asserts the missing-`LockCanceler` 503 path at lines 547-549 after fencing the holder at lines 532-539. Fencing frees the lane, so the real blocked `l.Acquire` waiter (`lines 464-483`) can acquire the lock before line 548; `lockCancelCode` then returns `"not_queued"` (409) instead of the route reaching the `svc.(LockCanceler)` type assertion (`lock_routes.go:181-185`) that yields `503 unavailable`.
   - Fix: test the missing-`LockCanceler` 503 path deterministically while the holder still holds the lane and the waiter is guaranteed still queued (for example, assert it before the fence loop, restoring the cancel service afterward, or isolate it in a dedicated subtest with a fresh holder/queued waiter and no release). Keep the existing 204/409/404 assertions intact.
   - Verify: `cd agents-plugin-tool && go test ./internal/wsdashboard -run '^TestLockRoutesFallbackFenceAndQueuedCancel$' -count=20 -race`.

9. **`agents-plugin-tool/internal/wsagent/lead_lifecycle_test.go:170-209` vs `runner_events_process.go:572-585` — Dogfood `#10` (`TestLeadShutdownFinishesTheLineItStandsIn`).**
   - Root cause: `finishLine()` uses a hard-coded `time.After(time.Second)` stall cutoff (`runner_events_process.go:573`) while draining the rest of the line. Under heavy CI load, event delivery to `c.events` can exceed 1s, `finishLine` returns early, and the next daemon replays the line, producing duplicate replies.
   - Fix: add a private duration override on `conv` (`runner_conv.go`), zero by default. `finishLine()` uses the positive override or the original one-second cutoff, with one timer per drain. Derive the test budget from `wstestutil.WaitDeadline(t)` on the test goroutine and set it only on the target conversation inside `c.do` before `letGo`. Preserve the mid-line shutdown, persisted sequence assertion, restart and exactly one reply.
   - Verify: `cd agents-plugin-tool && go test ./internal/wsagent -run '^TestLeadShutdownFinishesTheLineItStandsIn$' -count=20 -race`.

### Result (cecac0edb3e0) - 2026-12-17

- Sites 1–9 landed in `0048bc62780b..cecac0edb3e0`. The index fixture initializes before shortening the write timeout. The forwarder reads the decoder remainder and validates both framing bytes before release. The dashboard fixtures isolate the reader clock and badge cache, settle file measurements and check unavailable cancellation while queued. Steering setup precedes publication, foreign-row inspection stays inside one loop request, and interrupted delivery checks both the resident record and the failed emission.
- T0. The dashboard already had `switchReadSourceForReader`. The only production edits add a private, loop-owned duration (`internal/wsagent/runner_conv.go:560`) and use one timer with the original one-second fallback (`runner_events_process.go:603–608`). Only the shutdown test sets it. Neither version changes any stored or wire data.
- All ten Phase 1 commands above passed individually with `GOMAXPROCS=2 -race -count=20` and no short mode, skips or warnings. This includes all five steering tests and the timing companion with `-timeout 15m`. Both static guards passed. The baseline lost four forwarder rows and gained none. Formatting and `git diff --check` were clean. Historical CI failures were inferred from source. No pre-change reproductions were attempted.
- `go test -list . ./internal/wsindex` listed 61 tests each for default and `heavy`, including `TestA4UnreachableWithCacheIsBoundedAndPending` only for A4. Both `timing` and `heavy,timing` listed 62, adding `TestA4UnreachableWithCacheIsBoundedAndPendingTiming` in `internal/wsindex/storage_timing_test.go` under `//go:build timing`. The read and write bounds retain their original slack and thresholds.
- Full review covered `0048bc62780b..cecac0edb3e0` across correctness, fit, tests and performance. No Critical or Important findings. Two minor observations remain. The direct Submit calls preserve the measured boundary outside helper assertions. The immediate forwarder check only detects returns already visible at the marker and cannot rule out every scheduling interleaving. The independent process-exit check remains in place. Windows vet follows in the combined gate.

### Phase 2: Host-load timeout seams (site 10: Dogfood `#27`, `#5`, `#12`)

Run after Phase 1. Reuse its wait, cleanup and baseline checks, then verify both phases together.

10. **Host-load timeout flakes (`#27`, `#5`, `#12`).**
    - **`#27` — `agents-plugin-tool/cmd/ws-mcp/exec_locked_lifecycle_test.go:453-473` (`TestHostedLockedTimeoutOutcome`).** `req.Lock.TimeoutSec = 1` at line 458 is asserted after real launch/entry scheduling (`Launch` at 459, `f.entered` at 464, `state` at 466). The timeout timer starts inside the separate controller after admission, at `agents-plugin-tool/cmd/ws-mcp/lock.go#L681-L687`; pre-admission launch scheduling does not consume this timer's budget. Post-admission entry observation can race its 1s deadline.
      - Build a private `go build -overlay` controller for this fixture only, following the unique-match check in `cmd/ws-mcp/runtime_dev_only_test.go`. Inject a gate immediately before the existing local `time.NewTimer(opts.Timeout)` in the overlay. Keep the original timer statement and fencing path intact. Supply this binary as `LockBinary` before `f.open` constructs the hosted service. Use the usual holder binary and the real tree payload. No edits to shipped controller code or the shared test binary.
      - Open an ephemeral loopback listener and pass its address and a `WaitDeadline`-derived deadline only to the first request via its fixture environment. The overlay gate connects and waits for a release byte. Bound dial, accept and I/O, fail on missing handshake, and register socket cleanup before waits so failure unblocks the child before teardown. Verify the requested one-second duration at the gate. Observe domain identity and `f.entered(t, first.ID)`, launch the successor, then signal the controller to arm its unchanged timer. Retain the timeout exit code, `OutcomeTimeout`, `LockTimeoutSec == 1`, successor entry, empty domain and release checks.
      - Verify: `cd agents-plugin-tool && go test ./cmd/ws-mcp -run '^TestHostedLockedTimeoutOutcome$' -count=20 -race`. Exercise the ordinary controller separately with `go test ./cmd/ws-mcp -run '^TestLockControllerTimeout(AndHandoff|CLI)$' -count=1` from the module root.
    - **`#5` — `agents-plugin-tool/cmd/ws-mcp/composer_exec_test.go:190, 216, 233, 508`.** Fixed `20*time.Second` shell-job `Window` values in `TestComposerExecRunsTheLinesAsTheLeadsOwnExecShell` and `TestComposerExecutableEnvironment` (helper at lines 183-185) are too tight under host load. Fix: replace those fixed 20s windows with a `wstestutil.WaitDeadline(t)`-derived budget (or a fake clock) while preserving production `Window` semantics; keep intentionally short-window timeout tests unchanged.
      - Verify: `cd agents-plugin-tool && go test ./cmd/ws-mcp -run '^(TestComposerExecRunsTheLinesAsTheLeadsOwnExecShell|TestComposerExecutableEnvironment)$' -count=20 -race`.
    - **`#12` — `agents-plugin-tool/internal/wscomputeruse/` tests hitting `resolve.go:87-93` 5s default probe timeout.** Tests create `NewManager()` without setting the test-only `probeTimeout` and then reach `Resolve` via `m.Run` (`manager.go:198`), `m.Status` (`manager.go:296`), or direct `Resolve`. The checksum-failure fixture is not a probe-timeout hit: it clears PATH before `m.Status` (`agents-plugin-tool/internal/wscomputeruse/install_test.go#L149-L166`), has no published cached binary, and returns from candidate lookup before probing (`agents-plugin-tool/internal/wscomputeruse/resolve.go#L49-L63`). Probe candidates include `manager_test.go` `m.Run`/`runAsync` tests at lines 16, 61, 79, 112, 129, 165, 197, 233, 323, 341, 364, 451; existing good patterns set `m.probeTimeout = time.Until(wstestutil.Deadline(t, 0))` at `install_test.go:189` and `manager_test.go:261`. Fix: use a shared test helper to set `m.probeTimeout = time.Until(wstestutil.WaitDeadline(t))` before starting work in each manager that reaches the version-probe branch of `Resolve`, including all three managers in `manager_test.go:456,487,512`. Preserve the real subprocess and the independent queue and request deadline assertions. Leave the production 5s default in `resolve.go:87-93` unchanged.
      - Verify: `cd agents-plugin-tool && go test ./internal/wscomputeruse -count=20 -race`.

### Result (1d9ae155a9f6) - 2026-12-17

- Site 10 uses a private controller overlay. The current unique match is `timer = wslockremote.NewTimer(opts.clock, opts.Timeout)` at `cmd/ws-mcp/lock.go:722`. The ordinary holder intercepts matching binaries in process. The overlay has a different hash, so `holder_lock.go:109–114` selects the native fallback. Only the first request carries the loopback gate. The parent verifies the requested one-second timeout, observes entry and starts the successor before release. Gate errors use the normal cancellation, fencing and join path.
- Four composer windows and the probe-capable test managers now derive budgets from `WaitDeadline`. Independent request and queue deadlines remain intact. Phase 2 changed only tests. T0 holds across both phases. No controller, configuration, API or persistence changes shipped. The default probe still gets five seconds (`internal/wscomputeruse/resolve.go:87–93`).
- With `GOMAXPROCS=2`, the hosted timeout test, both composer tests and all 29 `wscomputeruse` tests passed `-race -count=20` without short mode. The package run took 667 seconds with a 30-minute suite timeout for the repeated subprocesses. Both ordinary controller timeout tests passed once, as did the daemon replacement, in-process holder gate and native fallback mismatch tests. No skips or warnings.
- Combined verification passed `GOOS=windows go vet ./...`, both static guards (998 exact legacy exceptions, four deletions and zero additions), formatting and `git diff --check`. Phase 1 race results remain valid because Phase 2 touched only separate test packages. The race checks ran on macOS. Windows verification was static.
- Two temporary overlays confirmed rejection behavior. Removing the forwarder join failed all 20 attempts at the early-return check. Rejecting the gate release byte produced a stopped outcome, failed the timeout assertion as expected and reported no cleanup survivors.
- Full review covered `cecac0edb3e0..1d9ae155a9f6` across correctness, fit, tests and performance with no findings. Together the two reviews cover all implementation changes from `0048bc62780b` through `1d9ae155a9f6`.

## Batch Verification Gates

- `cd agents-plugin-tool && go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' -count=1`
- `cd agents-plugin-tool && GOOS=windows go vet ./...`
- Re-run the focused per-site `-race -count=20` commands above for every modified test package. Confirm each target ran without `-short` or silent skips. Record any failed or omitted checks and distinguish source evidence from reproduced flakes.
- Confirm `git diff` touches only test files, cleared testwait baseline rows, and unexported test seams, with no production contract or default-timeout semantic changes.

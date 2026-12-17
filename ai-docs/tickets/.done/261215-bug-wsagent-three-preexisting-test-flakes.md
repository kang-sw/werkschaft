---
title: "internal/wsagent 사전 존재 타이밍 플레이크 3종(auth_refresh·agent_collection·permission_http) 테스트 격리 수선"
related:
  261215-bug-testmain-scrub-env-isolation-leak: uncovered these three pre-existing flakes during 7 consecutive full-package internal/wsagent runs (3 PASS / 4 FAIL)
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 01a3487ad68fa4d4
sage-review-design-reviewed: 01a3487ad68fa4d4
completed: 2026-12-15
---

# Repair Three Pre-Existing Timing Flakes in internal/wsagent Tests

## Background

During 7 consecutive full-package runs of `go test -count=1 -timeout 20m -tags=browser -short ./internal/wsagent` for `261215-bug-testmain-scrub-env-isolation-leak`, all `S-1` config-leak tests passed 7/7 with zero panics, but 4 of the 7 runs failed due to three unrelated, pre-existing test-only timing/hermeticity bugs in `internal/wsagent`. Because `agents-plugin-tool/scripts/ci-test-shard.sh lite wsdashboard+ws-mcp+wsagent+rest` (run from `agents-plugin-tool/` per `ai-docs/manuals/testing.md#L314`; CI runs `lite all` and `wsagent` shards in `.github/workflows/ws-mcp-ci.yml`) runs the entire `internal/wsagent` package on every immediate review sweep and CI check, these three flakes make sweep gating nondeterministic:

1. **`TestAuthRefreshQueueWaitsForBackgroundTasks/queue`** (`agents-plugin-tool/internal/wsagent/auth_refresh_test.go:98-113`, failed 2/7 in full package and 1/300 in isolation):
   - `eventually(t, "the restart once the task ended", func() bool { return l.starts() == 2 })` (`:109`) polls `l.starts()` (`credential_refresh_test.go:67-70`), which reads the mock backend's `b.starts` slice appended inside `wsCompactBackend.Start` during `c.startBackend(spec)` (`runner_lead_start.go:442`, `ws_managed_compaction_test.go:58`) **before** `startLead` updates `c.proc`/`c.startCredGen` (`runner_lead_start.go:481-489`) and **before** `c.authRefreshLaunched()` clears `c.authRefreshQueued = false` (`runner_lead_start.go:507`, `auth_refresh.go:155-168`).
   - Reading `l.state()` immediately at `:110-112` races with those post-start state updates and observes `AuthRefreshQueued == true`, `CredentialStale == true`, or `!Process`.
2. **`TestCollectionAnyMailAndExplicitPull`** (and same pattern in sibling `TestCollectionSealsBeforeStartingItsTimeout`) (`agents-plugin-tool/internal/wsagent/agent_collection_test.go:31-114`, failed 1/7 in full package, 300/300 PASS in isolation):
   - Both tests call `t.Parallel()` (`:41`, `:79`) while subscribing to the process-wide `wswake.Mailbox.Subscribe()` hub (`:45`, `:82`; `agents-plugin-tool/internal/wswake/wake.go:24-27`).
   - Any concurrent parallel test in `internal/wsagent` that emits a hard mailbox wake signals `sub.Hard()`, causing `noCollectionWake(t, sub)` (`:31-38`, `:52`, `:72`, `:99`, `:110`) to fail with `"unexpected mailbox wake"`.
3. **`TestPermissionHTTPRegistryAbsentAndLegacy`** (`agents-plugin-tool/internal/wsagent/permission_http_test.go:174-206`, failed 1/7 in full package):
   - Unlike sibling tests `TestPermissionHTTPInvalidZeroWrites` (`:72-76`) and `TestPermissionHTTPWorkerControl` (`:211-222`), it starts `newLeadHarness(t).start()` (`:176`) with the default 50ms periodic heartbeat (`lead_fake_test.go:1093`) and without settling `h.runner.rejoined` / `h.mailSettled(st.ID)` after creating the legacy lead (`:182-186`).
   - While `permissionHTTPFiles(t, h.dir)` (`:118-140`) walks `h.dir` around the `POST /agents/<id>/settings/permission` call (`:187-191`), `heartbeatSnapshot` -> `writeSnapshotFile` -> `writeFileAtomic` (`snapshot_throttle.go:113,330-337`, `record.go:532,552`) concurrently creates and renames `.snapshot.json.<rand>.tmp`, causing `ENOENT` at `:137` or a spurious `before != after` diff at `:189`.

## Decisions

All three fixes are test-only and follow existing sibling patterns in the same files:

- **Fix `auth_refresh_test.go` to wait on the full post-restart settled state:**
  - Replace the `l.starts() == 2` predicate at `agents-plugin-tool/internal/wsagent/auth_refresh_test.go:109-112` with a single `eventually` waiting for the settled post-`authRefreshLaunched` state:
    ```go
    eventually(t, "the restart once the task ended", func() bool {
        st := l.state()
        return l.starts() == 2 && !st.AuthRefreshQueued && !st.CredentialStale && st.Process
    })
    if l.queued() {
        t.Fatal("auth refresh still queued after the restart")
    }
    ```
  - Keep the existing `l.queued()` assertion as a direct post-check after the settled-state `eventually` rather than dropping it: `l.queued()` runs inside the conv loop (`credential_refresh_test.go:77-80`) and `authRefreshLaunched` runs in the same loop turn inside `startLead` (`runner_lead_start.go:507`), so the post-check is race-free once the settled state is observed. Direct post-check over folding into the predicate - preserves the original coverage without masking a stuck queue as a slow wait.
  - Rejected: adding a `time.Sleep` after `l.starts() == 2` (violates `rule.unified-test-wait-criteria` and remains timing-dependent); mutating production `startLead` ordering solely to satisfy a mock observation hook.
- **Fix `agent_collection_test.go` to use per-collection `wakeMailbox` hooks instead of process-wide `wswake.Mailbox.Subscribe()`:**
  - Match existing sibling `TestCollectionSameReleaseWinsOnce` (`agents-plugin-tool/internal/wsagent/agent_collection_test.go:120-122`): inject a per-collection `g.wakeMailbox` hook backed by an `atomic.Int64` on both `TestCollectionAnyMailAndExplicitPull` (`:78-114`) and `TestCollectionSealsBeforeStartingItsTimeout` (`:40-76`) so parallel `internal/wsagent` tests cannot cross-talk through global `wswake.Mailbox`.
  - Atomic counter over buffered channel in `TestCollectionSealsBeforeStartingItsTimeout` - `g.expire()` reaches `wakeCollection` -> `g.wakeMailbox()` synchronously (`agent_collection.go:431-460`; `Options{}` has no `SupervisorAlert`/`Report` and `g.mail` is non-empty), so the positive check (`:64-68`) is `wakes.Load() == 1` immediately after `g.expire()`; a channel wait would add an unnecessary wait site for `TestTestwaitRatchet`.
  - Assign `g.wakeMailbox` immediately after `newSpawnCollection`, before `seal()` arms `g.timer`, so the hook assignment cannot race the timer goroutine.
  - Remove `noCollectionWake` (`:31-38`) and unused `wswake` import if no remaining caller in `agent_collection_test.go` uses them; keep `t.Parallel()` enabled on all collection tests.
  - Rejected: removing `t.Parallel()` from `agent_collection_test.go` (other parallel tests still run concurrently and would still wake global `wswake.Mailbox`, and dropping parallelism slows the suite).
- **Fix `permission_http_test.go` to disable the 50ms periodic heartbeat and settle startup before snapshotting `h.dir`:**
  - Match sibling tests `TestPermissionHTTPInvalidZeroWrites` (`:72-76`) and `TestPermissionHTTPWorkerControl` (`:211-222`): in `TestPermissionHTTPRegistryAbsentAndLegacy` (`:174-206`), configure `h.opts.heartbeat = time.Hour` before `h.start()`, and after creating the legacy lead (`st := decodeState(t, res)` at `:186`), wait for startup/mail quiescence via `wait(t, "the initial holder scan", h.runner.rejoined)` and `h.mailSettled(st.ID)` before calling `before := permissionHTTPFiles(t, h.dir)`.
  - Rejected: ignoring `.tmp` files in `permissionHTTPFiles` alone (the atomic rename still changes `.snapshot.json` contents/size/mtime between `before` and `after`, which would still cause sporadic `before != after` failures).
- **Compatibility tier: T0 transparent.** Test-only changes across three `*_test.go` files in `internal/wsagent`; zero changes to production code, MCP schemas, wire formats, or store layouts.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Test-only scope: edit only the three `internal/wsagent/*_test.go` files (`auth_refresh_test.go`, `agent_collection_test.go`, `permission_http_test.go`); do not alter production code.
- Obey `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md`): zero new `time.Sleep`, raw timers, or non-browser `context.WithTimeout`; use existing `eventually` / `wait` / `wstestutil.Wait` / channel-based assertions. `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- Preserve Go 1.23.0 module compatibility (no Go 1.24+ APIs such as `t.Context()`).
- Overlap: `ready/` ticket `261214-refactor-retire-turn-done-report-contract-and-unify-mail` rewrites `agent_collection.go` turn-done/report-hold semantics that `TestCollectionSealsBeforeStartingItsTimeout` and `TestCollectionAnyMailAndExplicitPull` exercise. The per-collection `wakeMailbox` hook survives that refactor; whichever ticket lands second rebases those test bodies.

## Prior Decisions

- 261215-bug-testmain-scrub-env-isolation-leak (2026-12-15, Result (86fe141751) - 2026-12-15): "Full-package go test -count=1 -timeout 20m -tags=browser -short ./internal/wsagent (ws/exec.locked), 7 runs: 3 PASS, 4 FAIL. ... Each of the 4 failures came from a pre-existing timing flake" — bearing: supports
- 261214-feat-harness-reauth-process-refresh (2026-12-14, commit): "All waits are event-driven (eventually/settled state checks); no raw time.Sleep/time.After so TestTestwaitRatchet stays clean." — bearing: constrains
- 52a1541c (2026-12-14, commit): "Updates worker tool count expectation 63 -> 64 (agenda.list verified sole addition) and fixes 1s TimeoutSec race flake in agent_collection_test.go (-count=20 -race PASS)." — bearing: supports
- 261214-feat-subagent-mail-debounce-and-batch-deprecation (2026-12-14, Decisions): "Soft-deprecate agent.spawn_batch and agent.collection_release in v0.55.8 (T0 patch-safe; hard removal deferred to 0.56.0)" — bearing: supports
- 36eefded (2026-12-10, commit): "Select from the supplied 1917-test static audit, excluding 53 process-wide file-I/O counter assertions, four shared TestMain legacy-harness staging tests, and the binary-generation invalidation test." — bearing: constrains
- 261201-chore-ci-timing-reform (2026-12-02, commit): "Keep synchronization, mock-clock logic and operation-count contracts in default/heavy coverage while making real elapsed-time measurements opt-in." — bearing: constrains
- 261130-feat-ws-agent-spawn-batch-collect (2026-11-30, commit): "Start timeouts at seal and coalesce delivery of queued outputs. Explicit pulls bypass automatic filtering and do not replay consumed entries." — bearing: constrains
- 261115-feat-ws-permission-profile (2026-11-16, commit): "Keep common intent on distinct trusted HTTP variants so old permissive decoders cannot silently discard it; legacy native requests remain intact, and legacy selection-bearing requests refuse before..." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/auth_refresh_test.go, agents-plugin-tool/internal/wsagent/agent_collection_test.go, agents-plugin-tool/internal/wsagent/permission_http_test.go |
| scope.surface | internal | test-only *_test.go files in internal/wsagent; no exported or public surface changes |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/auth_refresh_test.go, agents-plugin-tool/internal/wsagent/agent_collection_test.go, agents-plugin-tool/internal/wsagent/permission_http_test.go |
| complexity.reuse_points | confirmed | eventually at fake_test.go#L504-L509; g.wakeMailbox pattern at agent_collection_test.go#L120-L122; h.opts.heartbeat, h.runner.rejoined, and h.mailSettled at permission_http_test.go#L72-L76 |
| complexity.side_effect_risk | low | test-only edits across three independent *_test.go files with zero production code changes |
| risk.correctness | moderate | must wait for settled post-authRefreshLaunched state in auth_refresh_test.go, isolate both collection tests via per-collection wakeMailbox hooks, and settle legacy lead startup before walking h.dir |
| risk.fit | low | matches existing sibling patterns in auth_refresh_test.go, agent_collection_test.go, and permission_http_test.go |
| risk.test | moderate | fixes three intermittent full-package flakes while obeying rule.unified-test-wait-criteria and TestTestwaitRatchet |
| risk.security_or_contract | low | T0 test-only isolation fixes with no runtime, permission, or wire-contract changes |

## Phases

### Phase 1: Isolate Three Flaky Tests in internal/wsagent

1. **`auth_refresh_test.go`:** Update `TestAuthRefreshQueueWaitsForBackgroundTasks/queue` (`:109-112`) to wait on the settled state (`l.starts() == 2 && !st.AuthRefreshQueued && !st.CredentialStale && st.Process`) in `eventually`, then keep `l.queued()` as a direct post-check.
2. **`agent_collection_test.go`:** Replace process-wide `wswake.Mailbox.Subscribe()` in `TestCollectionAnyMailAndExplicitPull` and `TestCollectionSealsBeforeStartingItsTimeout` with per-collection `g.wakeMailbox` hooks backed by `atomic.Int64` counters (matching `TestCollectionSameReleaseWinsOnce`), assigned right after `newSpawnCollection` and before `seal()`, cleaning up unused `noCollectionWake` / imports while keeping `t.Parallel()`.
3. **`permission_http_test.go`:** In `TestPermissionHTTPRegistryAbsentAndLegacy`, set `h.opts.heartbeat = time.Hour` before `h.start()` and call `wait(t, "the initial holder scan", h.runner.rejoined)` plus `h.mailSettled(st.ID)` before snapshotting `before := permissionHTTPFiles(t, h.dir)`.
4. **Verification:**
   - Run `gofmt -l` on the three files, `go vet ./...`, `GOOS=windows go vet ./...`, and `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...`.
   - Run `go test -race -count=20 -run 'TestAuthRefreshQueueWaitsForBackgroundTasks|TestCollectionAnyMailAndExplicitPull|TestCollectionSealsBeforeStartingItsTimeout|TestPermissionHTTPRegistryAbsentAndLegacy' ./internal/wsagent`.
   - Run full-package `go test -count=1 -timeout 20m -tags=browser -short ./internal/wsagent` **3 consecutive times** under `ws/exec.locked` (no `lane`, no `exclusive: true`) and confirm 3/3 PASS.

### Result (2c7ffc70c7) - 2026-12-15

Landed test-only fixes in `2c7ffc70c7` (3 files, +29/-26, zero production changes):

- `auth_refresh_test.go`: `TestAuthRefreshQueueWaitsForBackgroundTasks/queue` now waits in `eventually` for `l.starts() == 2 && !st.AuthRefreshQueued && !st.CredentialStale && st.Process`, and keeps `l.queued()` as a direct post-check.
- `agent_collection_test.go`: `TestCollectionSealsBeforeStartingItsTimeout` and `TestCollectionAnyMailAndExplicitPull` now use per-collection `g.wakeMailbox` hooks backed by `atomic.Int64` counters, assigned right after `newSpawnCollection`. The positive expiry check is `wakes.Load() == 1` immediately after `g.expire()`. `noCollectionWake` and the `wswake` import were removed, and `t.Parallel()` is kept.
- `permission_http_test.go`: `TestPermissionHTTPRegistryAbsentAndLegacy` sets `h.opts.heartbeat = time.Hour` before `h.start()`, waits on `h.runner.rejoined`, and calls `h.mailSettled(st.ID)` after `decodeState` before snapshotting `h.dir`.

Verification (from `agents-plugin-tool/`):
- `gofmt -l` on the three files: empty output.
- `go vet ./...` and `GOOS=windows go vet ./...`: exit 0.
- `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...` (including `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`): ok.
- `go test -race -count=20 -run 'TestAuthRefreshQueueWaitsForBackgroundTasks|TestCollectionAnyMailAndExplicitPull|TestCollectionSealsBeforeStartingItsTimeout|TestCollectionSameReleaseWinsOnce|TestPermissionHTTPRegistryAbsentAndLegacy' ./internal/wsagent`: ok.
- Full-package `go test -count=1 -timeout 20m -tags=browser -short ./internal/wsagent` run 3 consecutive times under `ws/exec.locked`: 3/3 PASS (184s, 196s, 190s).
- `code-review-lite`: clean, no findings.

Decisions:
- Also waits on `h.runner.rejoined` before the *first* `permissionHTTPFiles` snapshot (absent-registry check), not only after the legacy create. This closed-channel wait is harmless and also removes any race with the startup holder scan on that earlier snapshot.

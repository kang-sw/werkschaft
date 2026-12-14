---
title: "internal/wsagent 사전 존재 타이밍 플레이크 3종(auth_refresh·agent_collection·permission_http) 테스트 격리 수선"
related:
  261215-bug-testmain-scrub-env-isolation-leak: uncovered these three pre-existing flakes during 7 consecutive full-package internal/wsagent runs (3 PASS / 4 FAIL)
---

# Repair Three Pre-Existing Timing Flakes in internal/wsagent Tests

## Background

During 7 consecutive full-package runs of `go test -count=1 -timeout 20m -tags=browser -short ./internal/wsagent` for `261215-bug-testmain-scrub-env-isolation-leak`, all `S-1` config-leak tests passed 7/7 with zero panics, but 4 of the 7 runs failed due to three unrelated, pre-existing test-only timing/hermeticity bugs in `internal/wsagent`. Because `scripts/ci-test-shard.sh lite wsdashboard+ws-mcp+wsagent+rest` runs the entire `internal/wsagent` package on every immediate review sweep and CI check, these three flakes make sweep gating nondeterministic:

1. **`TestAuthRefreshQueueWaitsForBackgroundTasks/queue`** (`agents-plugin-tool/internal/wsagent/auth_refresh_test.go:98-113`, failed 2/7 in full package and 1/300 in isolation):
   - `eventually(t, "the restart once the task ended", func() bool { return l.starts() == 2 })` (`:109`) polls the mock backend's `b.starts` slice (`credential_refresh_test.go:67-70`), which `wsCompactBackend.Start` appends inside `c.startBackend(spec)` (`runner_lead_start.go:442`, `ws_managed_compaction_test.go:58`) **before** `startLead` updates `c.proc`/`c.startCredGen` (`runner_lead_start.go:481-489`) and **before** `c.authRefreshLaunched()` clears `c.authRefreshQueued = false` (`runner_lead_start.go:507`, `auth_refresh.go:155-168`).
   - Reading `l.state()` immediately at `:110-112` races with those post-start state updates and observes `AuthRefreshQueued == true`, `CredentialStale == true`, or `!Process`.
2. **`TestCollectionAnyMailAndExplicitPull`** (and same pattern in sibling `TestCollectionSealsBeforeStartingItsTimeout`) (`agents-plugin-tool/internal/wsagent/agent_collection_test.go:31-114`, failed 1/7 in full package, 300/300 PASS in isolation):
   - Both tests call `t.Parallel()` (`:41`, `:79`) while subscribing to the process-wide `wswake.Mailbox.Subscribe()` hub (`:44`, `:82`; `internal/wswake/wake.go:24-27`).
   - Any concurrent parallel test in `internal/wsagent` that emits a hard mailbox wake signals `sub.Hard()`, causing `noCollectionWake(t, sub)` (`:31-38`, `:99`, `:110`) to fail with `"unexpected mailbox wake"`.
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
    ```
  - Rejected: adding a `time.Sleep` after `l.starts() == 2` (violates `rule.unified-test-wait-criteria` and remains timing-dependent); mutating production `startLead` ordering solely to satisfy a mock observation hook.
- **Fix `agent_collection_test.go` to use per-collection `wakeMailbox` hooks instead of process-wide `wswake.Mailbox.Subscribe()`:**
  - Match existing sibling `TestCollectionSameReleaseWinsOnce` (`agents-plugin-tool/internal/wsagent/agent_collection_test.go:120-122`): inject a per-collection `g.wakeMailbox` hook backed by an `atomic.Int64` (or buffered channel where a positive wake wait is needed in `TestCollectionSealsBeforeStartingItsTimeout`) on both `TestCollectionAnyMailAndExplicitPull` (`:78-114`) and `TestCollectionSealsBeforeStartingItsTimeout` (`:40-76`) so parallel `internal/wsagent` tests cannot cross-talk through global `wswake.Mailbox`.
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

## Phases

### Phase 1: Isolate Three Flaky Tests in internal/wsagent

1. **`auth_refresh_test.go`:** Update `TestAuthRefreshQueueWaitsForBackgroundTasks/queue` (`:109-112`) to wait on the settled state (`l.starts() == 2 && !st.AuthRefreshQueued && !st.CredentialStale && st.Process`) in `eventually`.
2. **`agent_collection_test.go`:** Replace process-wide `wswake.Mailbox.Subscribe()` in `TestCollectionAnyMailAndExplicitPull` and `TestCollectionSealsBeforeStartingItsTimeout` with per-collection `g.wakeMailbox` hooks (matching `TestCollectionSameReleaseWinsOnce`), cleaning up unused `noCollectionWake` / imports while keeping `t.Parallel()`.
3. **`permission_http_test.go`:** In `TestPermissionHTTPRegistryAbsentAndLegacy`, set `h.opts.heartbeat = time.Hour` before `h.start()` and call `wait(t, "the initial holder scan", h.runner.rejoined)` plus `h.mailSettled(st.ID)` before snapshotting `before := permissionHTTPFiles(t, h.dir)`.
4. **Verification:**
   - Run `gofmt -l` on the three files, `go vet ./...`, `GOOS=windows go vet ./...`, and `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...`.
   - Run `go test -race -count=20 -run 'TestAuthRefreshQueueWaitsForBackgroundTasks|TestCollectionAnyMailAndExplicitPull|TestCollectionSealsBeforeStartingItsTimeout|TestPermissionHTTPRegistryAbsentAndLegacy' ./internal/wsagent`.
   - Run full-package `go test -count=1 -timeout 20m -tags=browser -short ./internal/wsagent` **3 consecutive times** under `ws/exec.locked` (no `lane`, no `exclusive: true`) and confirm 3/3 PASS.

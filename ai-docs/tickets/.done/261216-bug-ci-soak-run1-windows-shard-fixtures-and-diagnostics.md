---
title: "CI 소크 Run 1 Windows 샤드 픽스처 및 진단 사각지대 수정"
related:
  261216-bug-wsconfig-ram-snapshot-alias-invalidation: follow-up production hardening for alias-keyed config snapshot publish/invalidation
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 61964820703d0d7f
sage-review-completeness-reviewed: 61964820703d0d7f
completed: 2026-12-16
---

# CI Soak Run 1 Windows Shard Fixtures and Diagnostic Blindspot Fixes

## Background

The lead reported that all-day CI flake soak Run 1 on isolated branch `impl/develop/ci-flake-soak-261216` (GitHub Actions run `49663652846`, SHA `9604edafd3fdd1283f7de2ca1d0034a53a8cca4f`) finished RED with 26 pass / 6 fail (5 Windows shards + Verdict propagation). Independent `claude.xlarge` adversarial verification (`id:frisbeebobbedmutinywaking`) paired with native-Windows targeted reproductions on Office PC (`20599ab26d`) identified three clusters. Timings below are from that report. C2 still needs a Windows rerun after the fixture fix.

1. **Cluster A (`wsagent-0/1/2` — test-only):**
   - Production `harnessCommandFor` (`agents-plugin-tool/internal/wsagent/backend.go:811-820`) intentionally performs Windows path lookup to unwrap `.cmd`/`.bat` shims and append extensions; production callers inject lookup via runner (`runner.go:778-786`, `runner_process.go:320-321`, `runner_lead_start.go:153-154`).
   - Test helper `directAgyStartSpec` (`agents-plugin-tool/internal/wsagent/agy_shard_test.go:279-291`, also used by `agy_shard_lead_test.go:74-76`) sets neither `lookPath` nor `binaryResolver`, so `agy.go:290` falls back to global `exec.LookPath` on synthetic `C:\opt\harness\agy` (`lead_fake_test.go:1286-1291`). Native Windows reproduced 100% of `direct_*` failures in 2.564s.
   - `TestAgyShardPerSlotWakeSerialization` (`agy_shard_test.go:1014-1018`, `:1136-1140`) fails at the same lookup, buffers the `Start` error into `resA1`/`res1`, and waits only on `WaitSignal`, burning the full 3m CI wait budget.
2. **Cluster B (`ws-mcp-1` — fixture-only CI cause; production hardening split out):**
   - `newCompanionFixtureWithConfig` (`agents-plugin-tool/cmd/ws-mcp/companion_runtime_test.go:224-225,280`) passes raw `t.TempDir()` (`RUNNER~1` 8.3 short alias on GitHub Windows runners) as `root`, whereas `MintCompanionLead` normalizes through `canonicalSetupRoot` (`agents-plugin-tool/internal/mcp/agent_keys.go#L127-L139`, `agents-plugin-tool/internal/mcp/server_sessions.go#L22-L36`).
   - Synchronous `wsconfig` cache publication (`agents-plugin-tool/internal/wsconfig/ram_snapshot.go:323-337`) updates only the writer's spelling, leaving canonical readers stale until asynchronous native watch delivery; both `TestCompanionBrainPersonaDriftPropagatesWithoutHandoff` and `PersonaChangeHook` (`companion_brain_persona_test.go:272`) share this hazard. Native Windows with canonical `TEMP` (no 8.3 alias) passed in 1.12s.
   - Production callers that write repo config (`config.tune`, dashboard `config_routes`) use session/worktree roots (`agents-plugin-tool/internal/mcp/server_config.go#L85-L93`, `agents-plugin-tool/internal/wsdashboard/config_routes.go#L255-L263`). The 2s fallback applies to unhealthy/untracked snapshots; a healthy tracked canonical reader trusts its watch revision and has no independent 2s bound (`agents-plugin-tool/internal/wsconfig/ram_snapshot.go#L157-L162`); alias-aware cache fan-out is split to `261216-bug-wsconfig-ram-snapshot-alias-invalidation`.
3. **Cluster C (`rest-1` 829s watchdog timeout — `internal/holderhub` fixture panic/hang + CI diagnostic blindspot):**
   - Native Windows reproduction falsified the Winsock-only hypothesis and exposed two failures in `internal/holderhub`:
     - **C1 (`TestShardBootDrainSurvivingChildAndFromSeqReplay`, 2.04s):** `shardPipeSpawnSpec` and `shardACPSpawnSpec` (`agents-plugin-tool/internal/holderhub/shard_fixture_test.go:303-323`) pass empty `Env: map{}`. `holderhub`'s `TestMain` only short-circuits the `holder` service child (`shard_fixture_test.go:60-63`), so pipe and ACP fixture children enter `runIsolatedTests` (`fixture_env_test.go:18-58`) -> `os.MkdirTemp("")` with stripped `TEMP`/`TMP`/`USERPROFILE` -> fallback to `C:\WINDOWS` -> `panic: mkdir C:\WINDOWS\holderhub-test-home-*: Access is denied.` at `fixture_env_test.go:52`.
     - Latent second defects in `holderhub` fixtures: `TestShardPipeChild` (`shard_fixture_test.go:277-278`) prints bare `"pipe-ready"` and exits 0 on listen failure (stranding later `pipe-reply:` waits); missing `SYSTEMROOT` breaks Winsock on Windows; `newRealShardHub` (`shard_fixture_test.go:296-299`) does not stop spawned shard services before `t.TempDir()` cleanup, causing Windows `unlinkat ... owner.lock / holderhub.test.exe: Access is denied`.
     - **C2 (`TestShardReconnectTargetsLiveEndpoint`, `shard_retirement_test.go:80`, 55s hang):** Spawns through `shardPipeSpawnSpec` (`:71`), so child exit triggers `retireEntryLocked` (`hub.go:457-466`) removing `h.entries[id]`, making `h.entries[id] == e` (`:84-86`) permanently unsatisfiable. Verdict remains `NEEDS_WINDOWS_EXEC_PROOF` until re-run on Windows after fixing C1.
   - **CI diagnostic blindspot:** `.github/workflows/ws-mcp-ci.yml` never sets `WS_SHARD_DEADLINE_SEC`, so `agents-plugin-tool/scripts/ci-test-shard.sh#L210-L226` defaults `pkg_go_timeout` to `20m` (> `840s` watchdog at `:47-54`), causing the watchdog to force-kill `go test` before Go prints running test names and goroutine stacks; workflow artifact upload (`ws-mcp-ci.yml:324-327`) only matches `ci-shard-logs/batch-*.log`, omitting `packages.log` and `shard.log`. Even with the deadline override, stack capture is best-effort. `run_packages` computes one Go timeout before starting the command, so compilation and package scheduling can consume the 60s margin before a test binary starts. `supervise` still enforces the absolute shard deadline (`agents-plugin-tool/scripts/ci-test-shard.sh:215-236,643-668`).

## Decisions

- **(4583)=ok [technical] — Cluster A fail-fast wait helper and `agy_shard_test.go` fix scope:** Inject per-spec `lookPath` and `binaryResolver` in `directAgyStartSpec` (never mutating global `setLookPath` under `t.Parallel()`), strengthen `direct_ephemeral_bypasses` to assert exec-start error (matching `stream.go:245-246`, `start %s: %w` with `filepath.Base(cmd.Path)`, i.e. `start agy:` for the synthetic path) rather than lookup error, and add `wstestutil.WaitSignalOr` applied at `agy_shard_test.go:1018,1140` without modifying the repo-wide testwait AST ratchet or rewriting other `WaitSignal` sites. *Rejected:* patching `backend.go:811` or a repository-wide wait migration.
- **(4584)=ok [technical] — Cluster B fixture-only scope vs production `wsconfig` cache hardening:** Canonicalize `root` (and `dir`) via `wstestutil.CanonicalTempDir(t)` in `newCompanionFixtureWithConfig` (`cmd/ws-mcp/companion_runtime_test.go:224-225,280`) in this ticket and track alias-aware `publishConfigPath`/`InvalidatePath` in separate ticket `261216-bug-wsconfig-ram-snapshot-alias-invalidation`. *Rejected:* coupling production config-cache changes into the CI soak fixture fix because matching fixture path spellings addresses this test independently of cache fan-out. The 2s fallback does not bound healthy tracked readers.
- **(4585)=ok [technical] — Cluster C `holderhub` fixture isolation + CI deadline/log upload wiring:**
  1. Short-circuit `shardFixturePipeArg` and `shardFixtureACPArg` in `holderhub` `TestMain` before `runIsolatedTests` (mirroring `wsholdergo/ensure_test.go:34-51`), pass Windows `SYSTEMROOT` (+ `TEMP`/`TMP` if needed) in fixture spawn specs, emit `pipe-error:<err>` + non-zero exit on `TestShardPipeChild` listen failure, fail waits immediately on retired entry or child exit with entry/child diagnostics, and stop spawned shard services cleanly before `t.TempDir()` cleanup (preserving surviving-child drain/reattach across hub replacement at `shards_test.go:995` -> `:1022`).
  2. Wire `WS_SHARD_DEADLINE_SEC` in `.github/workflows/ws-mcp-ci.yml` (deriving Go `-timeout` strictly below the 840s watchdog in `scripts/ci-test-shard.sh`, keeping the 60s slack/clamp aligned across `ci_contract_test.go:468`, `ai-docs/manuals/testing.md:399`, and `agents-plugin-tool/scripts/test_ci_test_shard.py`) with `GOTRACEBACK=all`, upload `ci-shard-logs/*.log` with `if: always()`, and update `ci_contract_test.go:488`.
  *Rejected:* raising the watchdog above 20m or keeping only `batch-*.log` uploads.
- **(4586)=a [policy] — Include verified Run 1 T0 fix in `v0.55.10` release preparation:** Promote to `ready/`, land on `develop`, and include/cherry-pick into `release/0.55.10` once local verification, Office PC native-Windows `holderhub` C2 proof (`TestShardReconnectTargetsLiveEndpoint`), and independent review pass. *Rejected:* (b) keeping strictly on `impl/develop/ci-flake-soak-261216` until consecutive greens and cutting `v0.55.10` without it.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Compatibility tier:** T0 transparent (test fixtures, `wstestutil` test support, CI workflow/shard scripts, and CI contract tests only; zero production runtime, wire protocol, MCP schema, or on-disk format changes).
- **Production guardrail:** Do **not** modify `agents-plugin-tool/internal/wsagent/backend.go:811` (`harnessCommandFor` is verified correct on Windows).
- **Verified implementation traps to preserve:**
  - `agents-plugin-tool/internal/wsagent/stream.go#L245-L246` wraps process start errors with `start %s: %w`, using `filepath.Base(cmd.Path)` for the name — match the wrapped exec-start error when strengthening `direct_ephemeral_bypasses`.
  - `agents-plugin-tool/internal/holderhub/shards_test.go:995` (`h1.Close()`) -> `:1022` (`h2` reattach) relies on the shard service surviving `h1.Close()` during test execution — stop shard services at final `t.Cleanup` before `t.TempDir()` removal, never prematurely inside `h1.Close()`.
  - Keep the 60s slack/clamp contract synchronized across `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go:468`, `ai-docs/manuals/testing.md:399`, and `agents-plugin-tool/scripts/test_ci_test_shard.py`.
- **Go & test rules:** Go 1.23.0 module compatibility (no Go 1.24+ APIs such as `t.Context()`); follow `ai-docs/manuals/testing.md` (unified 1m/3m wait criteria, no new raw `time.Sleep`/timers, zero new `TestTestwaitRatchet` baseline rows, pass `TestWindowsTestStaticGuards`).
- **Required implementation manuals (from `AGENTS.md`):**
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/performance.md`
- **C2 Windows execution proof:** `TestShardReconnectTargetsLiveEndpoint` must be re-run on native Windows on Office PC with the C1 fix applied before release inclusion per (4586). C2 remains unverified until then.

## Prior Decisions

- 261214-refactor-mcp-short-test-diet-and-parallelism (2026-12-15, commit): "Default stays literal 20m when WS_SHARD_DEADLINE_SEC is unset or empty" — bearing: constrains
- 261214-feat-agy-acp-single-process-multiplexer (2026-12-15, commit): "Adjusted fixture_env_test.go TestMain to dispatch `holder serve --kind=shard` into shard_fixture_test.go" — bearing: supports
- aacb5ad74c (2026-12-14, commit): "Preserved filepath.Join(goroot, "bin", "go") when GOROOT is populated so minimal-PATH environments without go on PATH continue working." — bearing: constrains
- 261216-bug-v0559-ci-run1-dashboard-fixtures-and-windows-tests (2026-12-16, commit): "Unified waits bound observation and cancellation on Go 1.23.0." — bearing: supports
- 261214-bug-ci-test-harness-races-and-shard-diagnostics (2026-12-14, commit): "Fact population added Prior Decisions, Route Facts, convention lines, and the windows_shard dispatch input options to the 4->6 mcp shard expansion" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names wsagent, wstestutil, holderhub, companion fixtures and CI files. |
| scope.surface | cross-module | Shared internal/wstestutil helper used by internal/wsagent; CI script/workflow contract. |
| scope.new_public_symbol | yes | Phase 1 and decision 4583 add exported wstestutil.WaitSignalOr. |
| scope.new_type_contract | yes | WaitSignalOr introduces a shared wait helper signature; exact signature remains implementation detail. |
| scope.test_surface | existing | agy_shard_test.go, companion_runtime_test.go, shard_fixture_test.go, shard_retirement_test.go, internal/wsrsrc/ci_contract_test.go. |
| complexity.reuse_points | confirmed | wstestutil.CanonicalTempDir and unified waits exist; wsholdergo/ensure_test.go dispatches children before isolation. |
| complexity.side_effect_risk | moderate | Shared wait helper, child environment and process cleanup can affect test lifecycle. |
| risk.correctness | moderate | Preserve surviving-child reattach while making child exits fail fast. |
| risk.fit | moderate | Coordinate CI deadline and log assertions with the existing slack/clamp contract. |
| risk.test | high | Office PC native-Windows C2 execution proof is still required after C1. |
| risk.security_or_contract | moderate | Preserve isolated child environment and T0 fixture-only scope while changing shared test support. |

## Phases

### Phase 1: Fix verified Run 1 Windows shard fixtures (Clusters A/B/C) and CI diagnostic blindspot

Resolve all three verified Run 1 clusters and the CI shard timeout/artifact blindspot per settled decisions `(4583)`–`(4586)`:

- **Cluster A (`internal/wsagent` + `internal/wstestutil`):**
  - Provide per-spec identity `lookPath` and `binaryResolver` in `directAgyStartSpec` (`agy_shard_test.go` / `agy_shard_lead_test.go`) without mutating globals.
  - Strengthen `direct_ephemeral_bypasses` to prove exec-start failure rather than lookup failure.
  - Add fail-fast wait helper in `internal/wstestutil` and wire `TestAgyShardPerSlotWakeSerialization` to fail immediately on `Start` error.
- **Cluster B (`cmd/ws-mcp`):**
  - Use `wstestutil.CanonicalTempDir(t)` in `newCompanionFixtureWithConfig` so writer and canonicalized companion reader share the exact path spelling (covering both `TestCompanionBrainPersonaDriftPropagatesWithoutHandoff` and `PersonaChangeHook`).
- **Cluster C (`internal/holderhub` + CI shard harness):**
  - Short-circuit pipe and ACP fixture args in `holderhub` `TestMain` before `runIsolatedTests`.
  - Pass required Windows system environment variables (`SYSTEMROOT`, and `TEMP`/`TMP` if needed) in `shardPipeSpawnSpec` and `shardACPSpawnSpec`.
  - Report `pipe-error:<err>` and exit non-zero on `TestShardPipeChild` listen errors instead of printing bare `"pipe-ready"` with exit 0.
  - Make `shards_test.go` and `shard_retirement_test.go` waits fail fast on retired entry / child exit and include entry identity + child state in `TestShardReconnectTargetsLiveEndpoint` diagnostics.
  - Stop spawned shard services at final test cleanup before `t.TempDir()` removal. C1 uses `newRealShardHub` and C2 uses `newObservedShardHub` (`shard_retirement_test.go:62`, `shards_test.go:1619-1642`). Both currently register only `h.Close()`. Preserve the mid-test detach and reattach in C1.
  - Set `WS_SHARD_DEADLINE_SEC=840` and `GOTRACEBACK=all` on the matrix `Run tests` step to use the existing `pkg_go_timeout` calculation in `agents-plugin-tool/scripts/ci-test-shard.sh` (remaining seconds minus 60, minimum 60). Preserve the unset default and separate 8m batch path. In `.github/workflows/ws-mcp-ci.yml`, upload `ci-shard-logs/*.log` with `if: always()`, and update `ci_contract_test.go` assertions.

#### Verification
- Targeted `-race` tests (Go 1.23.12 on macOS): `./internal/wstestutil`, `./internal/wsagent` (`TestAgyShard.*`), `./cmd/ws-mcp` (`TestCompanionBrainPersona.*`), `./internal/holderhub`, and `./internal/wsrsrc` (`TestCITestShardSelection`, `TestCIWaitBudgetTimeoutAlignment`; `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`).
- Static guards: `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass with zero new baseline rows.
- Run `python3 scripts/test_ci_test_shard.py` from `agents-plugin-tool`. Verify the matrix step environment and the `if: always()` artifact glob covering `packages.log`, `shard.log` and batch logs in `ci_contract_test.go`.
- Native Windows execution proof (Office PC for C2): `internal/wsagent` (`TestAgyShardDefaultAndOptInCallThrough|TestAgyShardBypasses|TestAgyShardPerSlotWakeSerialization`) and `internal/holderhub` (specifically confirming `TestShardBootDrainSurvivingChildAndFromSeqReplay` and `TestShardReconnectTargetsLiveEndpoint` pass with clean `TempDir` removal and zero `Access is denied` lock errors).

### Result (af66df312b) - 2026-12-16

**Local implementation and review complete. Native Windows proof pending.**
Keep this ticket in `ready/` until the Office PC run satisfies (4586).

- Agy fixtures use per-spec identity resolution. The ephemeral case requires
  the `start agy:` error, and both slot waits report an early `Start` result
  through `WaitSignalOr`. The companion fixture uses canonical directories for
  its state and project. Production lookup and config invalidation are unchanged.
- Pipe and ACP children bypass suite setup and receive `SYSTEMROOT` on Windows.
  Pipe listen failure reports `pipe-error:` and exits 1. Output and reconnect
  waits capture child, entry and transport state and fail on exit or retirement.
  Both hub constructors detach on close. Final cleanup rediscovers leftover
  services under the private root, runs `StopAllFenced` and waits for records
  and owner locks to disappear. This preserves the surviving child across
  `h1.Close()` and the second hub's replay.
- Matrix tests set `WS_SHARD_DEADLINE_SEC=840` and `GOTRACEBACK=all` and always
  upload `ci-shard-logs/*.log`. The existing package timeout uses remaining time
  minus 60 seconds with a 60-second minimum. Stack capture remains best effort
  because compilation and scheduling can exhaust that margin. The unset/empty
  20-minute default and separate 8-minute batch timeout remain intact.

#### Local verification

On macOS arm64 with Go 1.23.12 and `CI=1`, `go test -race -count=1 -v`
passed 213 top-level tests with zero skips or failures. All commands ran from
`agents-plugin-tool` with `WS_MCP_NAMESPACE` and `WS_RSRC_DEV_CHECKOUT` unset.

| Package | Selection | Passed |
|---|---|---:|
| `./internal/wsagent` | `^TestAgyShard` | 18 |
| `./cmd/ws-mcp` | `^TestCompanionBrainPersona` | 2 |
| `./internal/holderhub` | Full package, including C1 (1.59s) and C2 (0.46s) | 118 |
| `./internal/wstestutil` | Full package, including both static guards | 55 |
| `./internal/wsrsrc` | All tests in `ci_contract_test.go`, including selection and timeout alignment | 20 |

`TestTestwaitRatchet` scanned 4,088 files with 1,069 existing exceptions and
zero baseline edits. `TestWindowsTestStaticGuards` passed. The Python shard
suite (`python3 scripts/test_ci_test_shard.py`) passed all 28 tests, including
the fixed-clock 840 → 780s and 30 → 60s checks. There were zero compiler or
test-runner warnings and six existing companion fixture advisories about
native tools and permission confinement. Formatting and diff checks passed.
Independent lite and performance reviews of `db1ac13736..af66df312b` were clean.

#### Remaining verification

Windows amd64 test binaries for `holderhub`, `wsagent` and `cmd/ws-mcp`
cross-compiled successfully. C2 remains `NEEDS_WINDOWS_EXEC_PROOF`. Before
closure, merge or release inclusion, run `TestAgyShard*`,
`TestShardBootDrainSurvivingChildAndFromSeqReplay` and
`TestShardReconnectTargetsLiveEndpoint` on native Windows and confirm clean
temporary directory removal with no lock or access-denied errors.

#### Edition (198e0e8436) - 2026-12-16

**Native Windows verification passed.** Office PC cleared the C2 gate under
(4586) on a clean, isolated checkout of
`198e0e84361d08895c05a8b12eec4b662d49cddc` using Go 1.26.3 on Windows 11
(`windows/amd64`, `MINGW64_NT-10.0-26300`). All four `go test -count=1`
commands ran locally under `ws/exec.locked` without CGO or `-race`. Each
exited 0 on the first attempt, with no flakes or reruns.

| Package | Native Windows results | Package time |
|---|---|---:|
| `./internal/wsagent` | `TestAgyShardDefaultAndOptInCallThrough` (1.49s), `TestAgyShardBypasses` (2.56s) and `TestAgyShardPerSlotWakeSerialization` (0.12s) passed | 2.620s |
| `./internal/holderhub` | C1 `TestShardBootDrainSurvivingChildAndFromSeqReplay` (1.32s) and C2 `TestShardReconnectTargetsLiveEndpoint` (1.03s) passed | 3.546s |
| `./internal/holderhub` | Full package passed with zero `owner.lock` contention and zero `TempDir` access-denied errors | 65.332s |
| `./cmd/ws-mcp` | `TestCompanionBrainPersonaDriftPropagatesWithoutHandoff` (0.88s) and `TestCompanionBrainPersonaChangeHookRotatesLiveBrainMechanically` (0.99s) passed | 2.015s |

---
summary: Required before changing Go tests or support code - unified 1m/3m wait criteria, 3-class escape taxonomy, full-surface AST wait ratchet, OS/CI-parity static guards, and opt-in timing/browser lanes
---

# Testing

Every new or modified Go test under `agents-plugin-tool/` MUST use the unified
`internal/wstestutil` wait primitives and the 3-class escape taxonomy below.
Loaded Ubuntu and Windows runners exposed raw sleeps, arbitrary per-call
timeouts, and OS/toolchain assumptions that tested scheduler speed or host
quirks instead of correctness. Production timers retain their own contracts.

## Synchronization and 3-class escape taxonomy

- **Category B: correctness.** Keep completion, publication, cancellation,
  ordering, and liveness assertions in the default or existing heavy suite.
  Wait for entered/released/completed fixture events when available, or use
  `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`. Predicates
  must return promptly with synchronized reads; a timeout cannot interrupt a
  blocked predicate.
- Never replace a wait with a raw `time.Sleep`, `time.After`, `time.NewTimer`,
  `time.NewTicker`, `time.Tick`, `time.AfterFunc`, `time.Now().Add` poll loop,
  `context.WithTimeout`, arbitrary `context.WithDeadline`, or positive-budget
  `WaitFor`/`Deadline`: changing the timer form does not establish ordering.
- Release fixture locks before waiting for callbacks that need those locks.
  Register release/cancel cleanup before a wait can fail, then join spawned
  work before removing its stores or temporary directory.

When a positive causal wait primitive does not fit, use one of **three explicit
escape classes**:

1. **Intentional timeout-error paths** (asserting `ErrTimeout` or
   `context.DeadlineExceeded`): prefer an injected fake clock. When a real
   timer is unavoidable, use `wstestutil.ShortTimeoutContext(t, d)` or
   `wstestutil.ShortTimeoutTimer(t, d)` with `0 < d <= 2s` (values outside
   `(0, 2s]` fail immediately via `t.Fatalf`).
2. **Negative / quiescence assertions** (asserting X does *not* happen):
   first prove the competing work reached the relevant boundary via a causal
   barrier, sentinel, flush hook, or fake clock. Merely launching a goroutine or
   seeing no callback before a timeout is not evidence that the callback was
   blocked. Only when a causal barrier is genuinely infeasible, annotate the
   single adjacent raw call with `// testwait:allow-negative <reason>` (non-empty
   reason required; unused markers fail the scan). Existing
   `// testwait:allow <reason>` annotations stay valid for legacy fixture sites
   only; new negative/quiescence exemptions must use `// testwait:allow-negative`.
3. **Elapsed-time measurements (Category C):** an irreducible real-time
   latency, SLA, stall, debounce, or retry-delay measurement belongs in a file
   whose `//go:build` constraint logically requires `timing` (conjoin existing
   platform/heavy tags such as `heavy && timing`). Retain reusable fixtures in
   every lane using them and keep a default correctness companion for mixed
   tests. Mockable timer logic stays in Category B.

## Shared waits

`internal/wstestutil` is test-only in use and depends only on the Go standard
library (`TestWSTestUtilIsolationAndStdlibOnlyImports` prohibits production
imports and non-stdlib internal dependencies).

### Global positive-wait contract (`internal/wstestutil/wait.go`)

- **Budgets:**
  - **Local default:** `1m` (`60s`), when `CI` is unset, empty, `"0"`, or
    `"false"` (case-insensitively).
  - **CI / remote default:** `3m` (`180s`), for any other non-empty `CI` value.
  - **Override (`WS_TEST_WAIT_TIMEOUT`):** parsed via `time.ParseDuration`.
    Any non-empty invalid or `<= 0` value fails the test immediately via
    `t.Fatalf` rather than falling back silently.
- **Deadline clamping:** when `t.Deadline()` is set, the effective budget is
  clamped to `remaining - 5s` (`waitDeadlineReserve = 5s`) whenever more than
  `5s` remains so failed waits report through `t.Fatal` and run cleanup before
  `-test.timeout` panics. When `0 < remaining <= 5s`, the budget is clamped to
  `min(100ms, remaining/4)` (`waitTightBudgetCap = 100ms`). If no usable budget
  remains, the wait fails immediately before evaluating the predicate or waiting.
- **Periodic stall breadcrumbs:** while `Wait`, `WaitSignal`, or `WaitContext`
  remains unsatisfied, it emits a `t.Logf` breadcrumb every `30s` reporting
  elapsed time, effective budget, mode (`local`, `CI`, or `override`, plus
  `, clamped by test deadline`), condition name, and latest predicate state
  (for `Wait`). Failures name the condition, effective budget, mode, and last
  observed state.

### Primitives

- **`Wait(t, condition, predicate)`:** evaluates `predicate() (bool, string)`
  immediately, then polls every `10ms` until ready or the global budget expires.
  Starts no goroutines and stops its polling timer on return or panic. Prefer a
  fixture signal when one exists; never hold a lock the producer needs.
- **`WaitSignal(t, condition, signal)`:** receives one `struct{}` signal (or
  channel closure) directly under the global budget with `30s` breadcrumbs.
  Starts no goroutines and makes no negative assertion about later work.
- **`WaitSignalOr(t, condition, signal, result)`** uses `WaitContext` for the
  global budget and `30s` breadcrumbs. It returns `(v, true)` for an early
  typed result (`<-chan T`). Receiving a signal or observing signal closure
  returns `(zero, false)` and leaves the result for the caller. Receiving a
  closed result channel without a value fails the test.
- **`WaitContext(t)`:** returns `(context.Context, context.CancelFunc)` bounded
  by the global budget. Unlike `Wait`/`WaitSignal`, it starts **one joined
  breadcrumb goroutine** that logs every `30s` until the budget ends or the
  context is cancelled; both the returned `CancelFunc` (idempotent) and a
  registered `t.Cleanup` cancel the context and wait for that goroutine to exit
  before returning, so no `t.Logf` runs after test completion.
- **`WaitDeadline(t)`:** returns the absolute `time.Time` deadline of the global
  budget.
- **Sanctioned typed-channel receive and deadline forms:** when an existing
  `select` must retain typed value-receive or closed-channel semantics that
  `WaitSignal` (`<-chan struct{}`) cannot express, use:

  ```go
  timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
  defer timer.Stop()
  select {
  case v := <-ch:
      ...
  case <-timer.C:
      t.Fatal(...)
  }
  ```

  or `context.WithDeadline(ctx, wstestutil.WaitDeadline(t))` (likewise
  `WithDeadlineCause`, or with `wstestutil.Deadline(t, 0)`). These sanctioned
  forms inherit the `1m`/`3m` global budget (and `WS_TEST_WAIT_TIMEOUT` /
  deadline clamp) **but do NOT emit 30s stall breadcrumbs** — prefer
  `WaitSignal` or `Wait` whenever a `struct{}` signal or predicate fits.
- **Legacy compatibility helpers (`WaitFor`, `Deadline`):** retained only for
  unmigrated baseline callers. With `budget <= 0`, they select the global
  `1m`/`3m` budget (and `WS_TEST_WAIT_TIMEOUT`). With a positive `budget > 0`,
  they keep the legacy `requested × ciWaitScale(CI)` value (`1×` local, `3×`
  when `CI` is nonempty other than `"false"`/`"0"`), ignore
  `WS_TEST_WAIT_TIMEOUT`, and apply only the `t.Deadline() - 5s` clamp (with
  the small-remaining reserve). **New positive-budget `WaitFor`/`Deadline` calls
  are forbidden** by `TestTestwaitRatchet`.

## AST ratchet and baseline

`TestTestwaitRatchet` (`internal/wstestutil/testwait_scan_test.go`,
`testwait_guard_test.go`) runs in ordinary and `-short` tests. It locates the
module root, reads each on-disk `*_test.go` file once, and parses each once per
test process independent of cwd, host OS, and build tags (`.git`,
`node_modules`, `vendor`, and `testdata` are skipped; zero writes). Named or
aliased imports of `time`, `context`, and `internal/wstestutil` are tracked; dot
imports are rejected.

### Guarded rules

1. **`sleep`:** all `time.Sleep(...)` calls.
2. **`after`:** **all** `time.After(...)` calls regardless of duration or
   constancy (the former `<1s`, `>=1s`, and unresolved duration exemptions are
   removed).
3. **`timer`:** raw `time.NewTimer(...)`, `time.NewTicker(...)`,
   `time.Tick(...)`, and `time.AfterFunc(...)`, except the sanctioned
   `time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))` (or `Deadline(t, 0)`)
   form.
4. **`now-add` (flow-sensitive):** `time.Now().Add(d)` where `d` is **not**
   provably negative or `<= 0` (syntactically negated forms like `-time.Hour`
   or `-2 * window`, or constant `<= 0`) **and** the result flows—directly or
   through a single local variable assignment (`:=`, `=`, or `var`) in the same
   function—into a wait use:
   - compared against a fresh `time.Now()` via `.Before(...)`, `.After(...)`,
     or `.Sub(...)` (either side), or
   - passed to `time.Until(...)`, `context.WithDeadline(...)` /
     `WithDeadlineCause(...)`, or `SetDeadline` / `SetReadDeadline` /
     `SetWriteDeadline`.
   Negative fixture offsets, data assertions against non-`time.Now()` times
   (e.g., `got.After(now.Add(budget))`), struct/map/composite literals, and
   values passed to other calls as data are not flagged.
5. **`context-timeout` and `context-deadline`:** `context.WithTimeout(...)`,
   `WithTimeoutCause(...)`, `WithDeadline(...)`, and `WithDeadlineCause(...)`,
   except:
   - the sanctioned `context.WithDeadline(ctx, wstestutil.WaitDeadline(t))` (or
     `WithDeadlineCause` / `Deadline(t, 0)`) form, and
   - files whose parsed `//go:build` expression logically requires `browser`
     (browser E2E subprocess timeouts are owned by
     `261214-feat-js-ts-playwright-unified-test-timeout-and-guard`; all other
     rules still apply to `browser` files).
6. **`positive-budget`:** `wstestutil.WaitFor(t, >0, ...)` and
   `wstestutil.Deadline(t, >0)` calls (`0` or non-positive constant budgets
   stay allowed).
   (`ShortTimeoutContext` and `ShortTimeoutTimer` are recorded as non-violation
   `short-timeout` inventory sites.)

### Exemptions and build-tag rules

- **Build-tag exemptions:** a parsed `//go:build` (or legacy `// +build`)
  expression exempts a file for `timing` (all rules) or `browser` (`context-*`
  rules only) only when the tag is logically **required** (`heavy && timing`
  qualifies; `heavy || timing` and `!timing` do not). Filenames such as
  `*_timing_test.go` or `*_browser_test.go` alone grant no exemption.
- **Inline markers:** a same-line or immediately preceding
  `// testwait:allow-negative <reason>` (for new negative/quiescence checks) or
  legacy `// testwait:allow <reason>` (for existing fixture sites) exempts one
  adjacent violation/timing call. Empty reasons and unused markers fail the
  scan.

### Baseline format, owners, and hard rule

Exact baselined exceptions live in
`internal/wstestutil/testdata/testwait-baseline/*.tsv` (legacy `*-01.tsv` /
`*-02.tsv` and frozen 261214 `*-2612-NN.tsv` files). Each 7-column TSV row
records: `path` (module-relative `*_test.go`), `function` (enclosing named
function/method or `<package>`), `call` (normalized or compacted call key),
`occurrence` (1-based index within the function), `category` (`B`, `C`, or
`fixture`), `owner`, and `rationale`.

Allowed `owner` values are:
- Legacy pre-261214 rows: `Phase 2`, `Phase 3`, `outside-scope legacy`
- 261214 unified-ratchet freeze rows:
  `261214-refactor-hot-package-test-wait-migration`,
  `261214-refactor-legacy-go-testwait-baseline-burndown`

**Post-freeze baseline totals (`1472` rows):** `442` legacy rows (`Phase 2`
`318`, `outside-scope legacy` `124`) + `1030` newly frozen rows (`after` `351`,
`timer` `118`, `now-add` `131`, `context-timeout` `88`, `context-deadline` `93`,
`positive-budget` `249` [`WaitFor` `27` + `Deadline` `222`]; owners:
`261214-refactor-hot-package-test-wait-migration` `248`,
`261214-refactor-legacy-go-testwait-baseline-burndown` `782`).

**Hard rule:** **never add baseline rows for new code.** New unmatched calls,
duplicate entries, and unused entries all fail `TestTestwaitRatchet`. Baseline
edits may only **remove** rows as the two burn-down child tickets migrate
legacy sites; the existing baseline is debt to eliminate, not permission to add
new raw timers.

`testdata/testwait-inventory/unresolved.tsv` is a historical Phase 1
initial-inventory snapshot that `TestTestwaitRatchet` and
`TestTestwaitInventory` no longer use. To inspect the current module-wide
inventory (including `sanctioned`, `short-timeout`, `timing`, `browser`, and
allow-marked sites):

```bash
env -u WS_MCP_NAMESPACE go test -count=1 -v -run '^TestTestwaitInventory$' ./internal/wstestutil
```

## Priority migration worklist (historical Phase 1 snapshot, 2026-12-01)

This table records the initial `261201-chore-ci-timing-reform` Phase 1 handoff
candidates; completed timing extractions appear under Extracted timing tests
below. Active burn-down of all `1472` current baseline rows—including the
`1030` rows frozen under the expanded AST ratchet—is owned by
`261214-refactor-hot-package-test-wait-migration` (`248` rows) and
`261214-refactor-legacy-go-testwait-baseline-burndown` (`782` new rows plus
remaining legacy debt). Paths below are relative to `agents-plugin-tool/`.

| Phase | Family | Classification and retained assertion |
|---|---|---|
| 2 | `internal/wsagent/startup_publication_test.go`, `heartbeat_summary_lock_test.go` | B: publication and held-writer ordering; establish the competing operation's boundary before a negative assertion. |
| 2 | `cmd/ws-mcp/exec_ready_test.go`, `daemon_proxy*_test.go`, `tracker_watch_test.go` | B: tool-list/readiness/mail/revision propagation; retain callback results and connection cancellation. |
| 2 | `internal/wsdashboard/composer_exec_perf_test.go` | B: zero file operations after asynchronous settling; a performance filename does not make the assertion elapsed-time measurement. |
| 2 | `internal/execjob/hosted_hud_test.go`, `hosted_test.go`, `cancel_tree_test.go` | B: joined stop attempts, cancellation/drain and terminal-row ordering; keep child reaping and release-before-join cleanup. |
| 3 | `TestSendLatencyEvidenceFixture` in `internal/wsdashboard/send_latency_measure_test.go` | C: paced wall/CPU/render sampling; preserve its platform constraint. |
| 3 | `TestExecHUDStopAndReadsThroughProductionPaths` in `internal/wsagent/exec_hud_measure_test.go` | C candidate: split its real idle control from the default operation-count assertions. |
| 3 | `TestWebSocketStreamDropsASilentPeer` in `internal/wsdashboard/stream_ws_test.go` | C candidate: real keepalive/read-window behavior; preserve default subscription and cleanup correctness. |
| 3 | `TestHostedMailboxWaitWakesOnNamedMail`, `TestResultWithContextEndsAWaitWhenTheContextEnds` | Mixed tests: inspect the named-mail latency and cancellation-to-return measurements separately from default correctness, including the latter's `AfterFunc`. |

## OS and CI parity (`TestWindowsTestStaticGuards` & checklist)

`TestWindowsTestStaticGuards` (`internal/wstestutil/wstestutil_test.go`,
`ciparity_guard_test.go`) runs over every `*_test.go` file under `internal/` and
`cmd/`. **It has no baseline** — every violation must be fixed in place or use
one of the recognized guard forms:

1. **TempDir symlink canonicalization:** use `wstestutil.CanonicalTempDir(t)`
   instead of raw `filepath.EvalSymlinks(<x>.TempDir())`.
2. **LIFO `CloseBeforeTempDir` order:** in functions allocating their own
   `TempDir` / `CanonicalTempDir` directly before a helper taking `t`, register
   `wstestutil.CloseBeforeTempDir` *after* the first `TempDir` call so open
   handles close before Windows `os.RemoveAll` runs.
3. **SQLite/store handles closed in `Test*`/`Benchmark*`:** functions calling
   `wsmeta.Open`, `wsusercmd.Open`, `wscron.OpenStore`, or `sql.Open` directly
   must include `Close`, `Cleanup`, `defer`, or `wstestutil.CloseBeforeTempDir`
   in the same function.
4. **Raw `runtime.GOROOT()` (`checkGOROOTFallback`):** `-trimpath` CI builds
   report an empty `runtime.GOROOT()`. Every `runtime.GOROOT()` call must have
   a PATH-based `go` fallback (`exec.LookPath("go")`, `exec.Command("go", ...)`,
   or `exec.CommandContext(ctx, "go", ...)`) in the same enclosing function, or
   an adjacent `// ci-parity:allow-goroot <reason>` marker (same line or
   immediately preceding line; non-empty reason required; unused markers fail).
5. **Unguarded POSIX `Mode().Perm()` assertions (`checkPOSIXPermGuard`):**
   Windows synthesizes file mode bits. Comparisons or bitmask tests (`&`, `&^`,
   `|`) of `.Perm()` against POSIX octal literals (`0o600`, `0600`, `0o700`,
   `0o644`, `0o755`, `0o077`, `os.FileMode(0o...)`) in Windows-buildable files
   are flagged unless the enclosing function checks `runtime.GOOS` or compares
   `os.PathSeparator`, or the file is excluded from Windows via
   `//go:build !windows` / `unix` or a non-Windows `_GOOS[_GOARCH]_test.go`
   filename (`_unix_test.go` alone is not a Go filename tag). Passing `.Perm()`
   as data is not flagged.
6. **Node/npm/npx/esbuild/`node_modules` in default-buildable tests
   (`checkNodeToolchainGuard`):** `exec.Command`, `exec.CommandContext`,
   `exec.LookPath`, `os.Stat`, or `os.Lstat` targeting `node`, `npm`, `npx`,
   `esbuild`, or `node_modules` (excluding a fixture-owned leaf like
   `filepath.Join(tmp, "node_modules")`) in files buildable without
   `//go:build browser` are flagged unless the enclosing function calls
   `t.Skip`/`t.Skipf`/`t.SkipNow` or checks `CI_TEST_SHARD_PREPARED_ASSETS`.
   Never invoke `exec.Command("node", ...)` in untagged Go tests.

Additional **non-AST OS/CI-parity requirements** (enforced by code review and
CI):

- **Sort `os.ReadDir` results** before asserting entry order; APFS, ext4, and
  NTFS do not return entries in identical order.
- **Tar archive entry paths:** always use forward slashes `/` via `path.Join` or
  `filepath.ToSlash`, never `filepath.Join` on Windows.
- **No zero-wait immediate reads** of asynchronous state; wait on a causal
  signal, `Wait`, or `WaitContext`.
- **Go toolchain compatibility:** match `agents-plugin-tool/go.mod`
  (`go 1.23.0`), which `.github/workflows/ws-mcp-ci.yml` installs via
  `go-version-file`. Do not use Go 1.24+ APIs (such as `t.Context()`) even if
  your local machine has a newer Go toolchain installed.

## Commands and lanes

Run from `agents-plugin-tool/`. The review-sweep full suite runs these commands
in order (five logical steps, with step 5 split into three gap-free `lite`
shards):

```bash
node frontend/build.mjs --install
npm run --prefix frontend verify
python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check
env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT CI_TEST_SHARD_PREPARED_ASSETS=1 bash scripts/ci-test-shard.sh verify
env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT CI_TEST_SHARD_PREPARED_ASSETS=1 WS_ALLOW_PLAYWRIGHT_SKIP=1 WS_SHARD_DEADLINE_SEC=2400 bash scripts/ci-test-shard.sh lite wsdashboard+ws-mcp+wsagent+rest
env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT CI_TEST_SHARD_PREPARED_ASSETS=1 WS_ALLOW_PLAYWRIGHT_SKIP=1 WS_SHARD_DEADLINE_SEC=2400 bash scripts/ci-test-shard.sh lite mcp 0 2
env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT CI_TEST_SHARD_PREPARED_ASSETS=1 WS_ALLOW_PLAYWRIGHT_SKIP=1 WS_SHARD_DEADLINE_SEC=2400 bash scripts/ci-test-shard.sh lite mcp 1 2
```

Step 3 generates and checks the package assets once. `CI_TEST_SHARD_PREPARED_ASSETS=1`
then tells the `verify` and `lite` shard runs to only confirm the assets exist
instead of regenerating them. Without it, each shard run repeats the generation
and check. Run the shard commands without that variable when you invoke them on
their own.

Unset `WS_RSRC_DEV_CHECKOUT` prevents live dev-daemon override leakage into
golden/playbook tests; `WS_SHARD_DEADLINE_SEC=2400` gives each shard run room
beyond the 840s single-CI-shard default. The `lite` shards also pass
`WS_ALLOW_PLAYWRIGHT_SKIP=1` so local Node-only review-sweep runs skip
unavailable Playwright when `CI` is unset (`ci-test-shard.sh` defaults it
only when `CI` is non-empty and not `"0"` or case-insensitive `"false"`).
Step 5 splits `lite all` into three local shards to limit cross-package
contention and give faster feedback. `lite mcp 0 2` and `lite mcp 1 2` split
the `internal/mcp` tests in two, and `lite wsdashboard+ws-mcp+wsagent+rest`
covers all other default packages. The batched runner applies `-timeout 8m`
per batch within each local shard's `2400s` budget. `verify_shards` checks
package coverage and the CI test partitions (`mcp` in 6 shards, `wsdashboard`
in 3 and 6, `ws-mcp` in 2, and `wsagent` in 4). It does not directly check
the local two-way `mcp` split.
Each shard may run in its own `ws/exec.locked` call per
`policy.exec-locked-discipline`. GitHub Actions CI
(`.github/workflows/ws-mcp-ci.yml`) still runs `lite all` until a future
shard-contract task changes both `scripts/ci-test-shard.sh` and
`internal/wsrsrc/ci_contract_test.go` in lockstep.

The build, frontend verification, asset generation, and both shard lanes provide
module-wide review evidence; heavy/long `-race` suites, timing lanes, and
Windows vet remain release-gate, CI, or opt-in checks.

For focused local correctness checks, run:

```bash
env -u WS_MCP_NAMESPACE -u CI go test -count=1 -short ./internal/wstestutil
env -u WS_MCP_NAMESPACE CI=1 go test -count=1 -short ./internal/wstestutil
env -u WS_MCP_NAMESPACE go test -short -race -count=1 ./internal/wstestutil
```

For the Windows vet lane, run:

```bash
env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...
```

The default shard lanes exclude `timing`; full selectors use `heavy,browser`,
while lite uses `browser` discovery and `-short` execution (matching `lane_tag`
below). The shard script controls the same tags for discovery and execution and
rejects caller `-tags` overrides.
Use direct Go commands for the opt-in elapsed-time measurement lane:

```bash
env -u WS_MCP_NAMESPACE go test -tags timing -count=1 -timeout 15m ./internal/wsagent ./cmd/ws-mcp ./internal/wsdashboard ./internal/execjob ./internal/werk
env -u WS_MCP_NAMESPACE go test -tags 'heavy,timing' -count=1 -timeout 15m ./internal/wsagent ./cmd/ws-mcp ./internal/wsdashboard ./internal/execjob ./internal/werk
```

`-tags timing` adds timing tests to ordinary tests; it is not a timing-only
filter. Before recording an extraction, compare default, heavy, timing and
combined test inventories with `go test -list .` and record each original name,
new file/build expression and correctness companion. Timing failures remain
visible in the opt-in commands, including on CI hosts.

The timing lane has no automatic CI compile/type check. Its manual commands
are the verification path; a later API change may break a timing file until
they run. Existing required jobs, heavy/lite/long selection and release skip
rules remain the verification contract. Local repeated and race tests support
correctness evidence; they do not reproduce loaded Windows or Ubuntu CI.

### CI test timeouts

- **Batched shard binaries (`agents-plugin-tool/scripts/ci-test-shard.sh`):**
  `run_test_batches` defaults to `-timeout 8m` so two serial `3m` CI
  `wstestutil` waits (clamped to `t.Deadline() - 5s`) can execute within one
  batch. Its batch watchdog tracks `timeout_s + 60` (`540s` = `9m`), staying
  safely inside the `840s` (`14m`) shard budget (`long` shards use `1320s` /
  `22m`; an explicit zero Go timeout falls back to `360 + 60 = 420s`).
  `internal/wsrsrc/ci_contract_test.go` locks `shard_budget=840` and `-timeout 8m`
  in `TestCIWaitBudgetTimeoutAlignment`.
- **Whole-package and single-batch shard `-timeout` (`agents-plugin-tool/scripts/ci-test-shard.sh`):**
  `run_packages()` and the single-batch `run_pkg_shard()` call share
  `pkg_go_timeout()` for their Go `-timeout` flag. When
  `WS_SHARD_DEADLINE_SEC` is unset or empty, it defaults to `20m`. When
  `WS_SHARD_DEADLINE_SEC` is set, it uses the remaining `shard_deadline` time
  minus `60s`, clamped to at least `60s` (Go treats `-timeout <= 0` as no
  timeout). In `.github/workflows/ws-mcp-ci.yml`, the matrix `Run tests` step
  sets `WS_SHARD_DEADLINE_SEC=840` and `GOTRACEBACK=all` to give Go time to
  print goroutine stacks. Stack capture is best effort. Compilation and package
  scheduling after the calculation can consume the margin, and the `60s` floor
  can exceed the time left. In either case, `supervise` enforces the absolute
  shard deadline. The `Upload shard logs` step runs with
  `if: always()` and uploads `ci-shard-logs/*.log`, retaining `packages.log`,
  `shard.log`, and batch logs.
  `TestCITestShardSelection/deadline_override_timeout` in
  `internal/wsrsrc/ci_contract_test.go` verifies both the override and the
  `60s` clamp.
- **Lite race step (`.github/workflows/ws-mcp-ci.yml`):** `"Race-check
  in-memory routing and serialization"` uses `go test -short -race -count=1
  -timeout 7m` (owner decision `(3910)=b`). Because the `lite` job has
  `timeout-minutes: 25`, raising the step to `8m` would push the worst case
  (setup `~0.4m` + `ci-test-shard.sh lite all` `<=14m` + python `~0.5m` + race
  compile `~2.2m` + `8m`) to `~25.2m`. The retry-runner fixtures add about
  `1m` on Linux, so no worst-case fit is claimed for `-timeout 7m`; keep the
  `7m` step cap and the `25`-minute job cap.

### CI automatic test retries

Owner directive 2026-12-16: a failing test is retried automatically, and a test
that passes on any attempt counts as passed. Retries are a CI/runner layer
(compatibility tier `T0`); they change no shipped binary. They do not excuse a
flaky test: keep applying the wait and escape rules above to every new or
modified test, and never add `TestTestwaitRatchet` baseline rows to absorb one.

- **Count and disable switch:** `WS_TEST_MAX_RETRIES` is the number of retries
  after the initial run, so the default `5` allows up to 6 attempts. Retrying
  stops at the first pass. `0` disables retries (use it for local flake
  debugging, where a retry would hide the intermittent failure). Any other
  non-integer value is a configuration error: `ci-test-shard.sh` and
  `ci_retry.py` exit `2`. Every Go retry keeps `-race`, build tags, working
  directory and `-count=1`; never use `-count=5`, which requires all runs to
  pass. The local review-sweep commands under Commands and lanes inherit the
  default of `5`.
- **Go shards (`ci-test-shard.sh` with `scripts/ci_go_retry.py`):** retries are
  selective and top-level. The runner records the failed or unfinished top-level
  tests of each failing package, then reruns only those tests, in whole-package
  mode with `go test -json -count=1 -run '^Name$'` and in batched mode with the
  already compiled test binary (`-test.run`, converted with
  `go tool test2json -t -p <pkg>` so the binary's exit status is preserved).
  The original shard selection is unchanged. A test recovers only on an explicit
  `PASS` event for that test with a passing package result; `SKIP` and
  `[no tests to run]` never recover it. Subtest results do not count.
  Never retried, the shard stays red:
  - compilation or build failures (`[build failed]`, `build-fail`) and any
    `DATA RACE` report, in the original run or in a retry;
  - a failing package with no identifiable failed or unfinished top-level test
    (for example `TestMain` failing after every test passed), even when another
    package recovers;
  - an interrupted selection whose coverage cannot be proven. Selected tests
    that never started (for example after an early panic) count as unfinished
    and must also run and pass. Indexed shards use their exact selection regex;
    other selections use a `go test -list` or `-test.list` inventory, and an
    unparsable pattern or empty inventory keeps the failure.
  Probe and non-test invocations (`-list`, `-bench`, `-fuzz`, `-c`, `-n`, `-h`,
  `-help`, `-args`, `-exec`) are not retried.
- **Other CI test steps (`scripts/ci_retry.py run <label> -- <command>`):** the
  wrapper reruns the whole command and passes on the first green attempt. It
  covers the prep `npm verify` and Python steps, the lite Python tests and
  targeted `-race` run, the Desktop `npm test`, Python and `cargo test` steps,
  the pages `node --test` step, the Tauri `npm test` and Electron smoke steps,
  and the native Windows smoke steps in the release and canary workflows. A Go
  command must carry `-json`. After a failed Go attempt, the wrapper retries
  only while every failure is attributed to a test, never after a build failure
  or `DATA RACE`, and it accepts a green exit only once every earlier failed or
  unfinished top-level test has an explicit `PASS`. `ci-test-shard.sh` itself
  must not receive `WS_TEST_RETRY_ACTIVE=1` when invoked directly; `ci_retry.py`
  and `ci_go_retry.py` set it in the children they start, so a retried command
  never retries again inside itself and attempts do not multiply. Do not add
  retries inside Go-wrapped Node suites.
- **Deadlines:** retries share one absolute cutoff and never extend a budget.
  Each job runs `ci_retry.py deadline --job-minutes <N>` (its `timeout-minutes`)
  and exports `WS_TEST_RETRY_DEADLINE`, a Unix-seconds epoch, as the earliest
  of: the originating run's `run_started_at` plus 30 minutes, the optional
  `retry_deadline` input, and the job start plus `N` minutes. The job-start
  clamp is per job; the value passed on to dependent jobs and reusable
  workflows (the `retry_deadline` output) omits it. Inputs named `retry_deadline`
  exist on `ws-mcp-ci.yml` (`workflow_dispatch` and `workflow_call`),
  `ws-canary.yml` (`workflow_dispatch`) and `werkschaft-tauri-build.yml`
  (`workflow_call`); `ws-canary.yml` passes its value to CI and Tauri and
  `ws-mcp-release.yml` passes its own to Tauri. Without an input, as for pull
  request and tag triggers, the cutoff derives from the originating run start
  (a reusable workflow reads its caller's run). A supplied value can only
  shorten the window. The Go shard additionally stays within its own
  `WS_SHARD_DEADLINE_SEC` (`840` in the CI matrix, `2400` in the review sweep)
  and batch watchdog; the earliest bound wins, so a shorter job, step or shard
  bound always beats the remaining retry count. The 40-minute Desktop and
  50-minute Tauri jobs keep their outer timeouts but retry only inside the same
  30-minute run window. The first attempt is not cut short by the retry
  cutoff. An attempt still running at expiry is killed with its process tree
  (exit `124`) and the step fails. Once the deadline has passed, no further
  attempt starts. Without `WS_TEST_RETRY_DEADLINE` (a local run), `ci_retry.py`
  allows 30 minutes from its start and the shard uses only its own shard
  deadline. Releases carry the cycle deadline from targeted preflight through
  manual dispatch (see `ai-docs/ship/ws.md` § Pre-Final-Gate CI).
- **Flake summaries and logs:** a recovered flake stays visible although the
  run turns green, and every retry log is uploaded even on success (the upload
  steps use `if: always()`). Each attempt writes its own file, so the original
  failing output survives a recovery.
  - Console and summary lines: `[ci-test-shard] retry <pkg> <Test> attempt=<n>/<max>`,
    `[ci-test-shard] recovered flake <pkg> <Test> attempts=<n> elapsed=<s>`
    (`attempts` counts the initial run) or `exhausted <pkg> <Test>`, and
    `[ci-retry] <label>: PASS|recovered flake; attempts=<n>; elapsed=<s>` or
    `FAILED (exit=<code>)`.
  - Shard files live in `WS_SHARD_LOG_DIR` (`$RUNNER_TEMP/ci-shard-logs` in CI;
    set it to keep a local copy): the existing `packages.log`, `shard.log` and
    batch logs, plus `*-retry-*.log` per-test attempt logs, `*.events.log`
    event streams and `retry-summary.log`. The `ci-shard-logs-<os>-<shard>`
    artifact uploads `ci-shard-logs/*.log`.
  - Wrapper files live in `$RUNNER_TEMP/ci-retry-logs/` (the system temp
    directory when `RUNNER_TEMP` is unset): `<label>-<id>-attempt-<n>.log`
    and, on success, `<label>-<id>-summary.log`. They upload as
    `ws-mcp-ci-prep`, `ws-mcp-ci-test-<os>-<shard>`, `ws-mcp-ci-lite`,
    `ws-mcp-ci-desktop-<os>`, `ws-mcp-ci-long-ubuntu`,
    `ws-mcp-ci-long-windows` and the matching artifacts of the other
    workflows.
- **Runner fixtures:** `scripts/test_ci_test_shard.py` and
  `scripts/test_ci_retry.py` run in the lite job through `ci_retry.py`, and
  `internal/wsrsrc/ci_contract_test.go` locks the workflow wiring. Change the
  scripts, workflows, fixtures and this section together.

### Heavy `-race` runs and macOS TSan flakes

- **Heavy package `-race` timeout (`-timeout 40m`):** Under `-race -count=1`,
  `./internal/mcp/...` routinely exceeds Go's default 10m timeout (and often
  20m), and `./internal/wsdashboard/...` also exceeds 20m when sharing the host
  with another concurrent `-race` suite (observed >22m on 2026-12-14). Pass
  `-timeout 40m` only for these heavy full-package `-race` invocations (do not
  use it as a global default or replace the timing lane's `-timeout 15m`), and
  keep heavy packages split across separate `ws/exec.locked` invocations rather
  than chaining them.
- **macOS Go 1.26.2 TSan pre-exec fork flakes (`exit status 66` / `SIGSEGV` / pre-exec hang):**
  Under heavy concurrent `-race` load on macOS (observed on macOS 26.6.2 /
  Go 1.26.2, 2026-12-14), forked `*.test` children before `exec` (for tests
  spawning `git` subprocesses) can intermittently crash with ThreadSanitizer
  exit code `66` or `SIGSEGV` (crash reports in
  `~/Library/Logs/DiagnosticReports/*.test-*.ips`), or wedge before `exec`
  instead of crashing: the test binary hangs with one goroutine in
  `syscall.forkExec` (`readlen` on the child pipe) and sibling tests stuck in
  `exec.(*Cmd).awaitGoroutines`. Classify both the crash and pre-exec hang the
  same way (environmental TSan load contention that predates the change, not
  a code regression): rerun the affected test in isolation (`-race -count=2`
  and/or without `-race`) or rerun the suite with `-parallel 8` to confirm,
  and never hide the flake by gating or skipping tests.

### Host-neutral `exec.lock_profiles`

Per owner decision `(3909)=a`:

- **No hardcoded machine-local profile names:** Never hardcode machine-local
  `exec.lock_profiles` profile names (such as `w5090`, `thinkpad`, or personal
  host aliases) in tracked tickets, manuals, scripts, or verification commands.
- **Host-neutral verification commands:** Write verification commands using
  `ws/exec.locked` without a machine-specific `profile`, or reference
  runtime-discovered profiles via `ws/config.get(key: "exec.lock_profiles")`.
- **Where machine-specific profiles belong:** Machine-specific remote profile
  names and host endpoints belong only in gitignored `*.local.md` files or
  machine-layer notes, never in tracked repository files.

## Host and environment isolation

Tests MUST isolate `HOME`, `XDG_CONFIG_HOME`, `XDG_CACHE_HOME`, `XDG_DATA_HOME`,
provider/credential env vars, temp directories (`TMPDIR`/`TEMP`/`TMP`), and
shard log directories (`WS_SHARD_LOG_DIR`) so tests never read, depend on, or
mutate real host state, user `$HOME` credentials, or shared caches across
parallel shards or runs.

Verify `WS_SHARD_LOG_DIR` isolation whenever running sharded suites via
`scripts/ci-test-shard.sh` so concurrent or repeated shard runs cannot collide
on shared log paths (`discovery-*.log`, `shard.log`, `packages.log`,
`compilation-*.log`, `batch-*.log`). Leave `WS_SHARD_LOG_DIR` unset so each
invocation allocates its own temporary directory, or assign each concurrent or
repeated shard run a distinct directory.

## Tiered 2-vCPU contention stress

High-core local machines (Apple Silicon Macs and multi-core workstations)
spread goroutines across many cores, masking scheduling races and lock
contention that surface on 2-vCPU GitHub Actions runners. Constrain local
contention stress with `GOMAXPROCS=2` on a two-tier cadence:

- **Routine / changed-package work:** Run targeted fast checks while iterating,
  then run bounded contention stress on changed concurrency-sensitive packages
  at handoff:
  `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 <changed-pkgs>`.
- **Release preflight:** Before triggering production CI, run the full suite
  once (`-race -count=1`), run the core concurrency packages under 2-vCPU stress
  (`env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 ./internal/wsagent ./internal/wsmailbox ./internal/wsdashboard`),
  and verify `WS_SHARD_LOG_DIR` isolation across sharded runs.

## Extracted timing tests

Paths are relative to agents-plugin-tool. Names stay unchanged unless the
mapping gives a timing companion. Each listed build expression requires
timing; the AST guard checks that implication independently of filenames.

| Original test | Timing file / build expression | Real-time reason / retained correctness |
|---|---|---|
| TestSendLatencyEvidenceFixture | internal/wsdashboard/send_latency_timing_test.go / !windows && timing | Paced wall/CPU/render sampling; no standalone correctness contract. Render and file-operation contracts remain in default HUD/composer tests. The tag enables sampling; WS_SEND_LATENCY_EVIDENCE optionally retains profiles. |
| TestWebSocketStreamDropsASilentPeer | internal/wsdashboard/stream_ws_timing_test.go / timing | Real ping/read deadlines; default TestWebSocketStreamSubscriptionsAndClose and TestWebSocketSinkConsumesPongAndCloses retain subscriptions, pong consumption and cleanup. |
| TestExecHUDStopAndReadsThroughProductionPaths | internal/wsagent/exec_hud_timing_test.go / timing; TestExecHUDIdleControlThroughProductionPaths | Real 2.2s idle heartbeat control. Original name retains all operation-count and stopped-state assertions with unrelated harness heartbeats disabled. |
| TestHostedMailboxWaitWakesOnNamedMail | cmd/ws-mcp/daemon_proxy_timing_test.go / heavy && timing; TestHostedMailboxNamedMailWakeLatency | Send-to-final-frame latency; original heavy test retains named delivery, outside-write refusal and nudge rejection. |
| TestResultWithContextEndsAWaitWhenTheContextEnds | internal/execjob/result_timing_test.go / timing; TestResultWithContextCancellationLatency | Cancellation-to-return latency against measured I/O baseline; original test observes wait entry through Context.Done, cancels and joins, checking a running result. |
| TestCollectionSealsBeforeStartingItsTimeout | internal/wsagent/collection_timing_test.go / timing; TestCollectionTimeoutUsesRealSealedWindow | Real unsealed/sealed timeout window. Original test uses Options.Now for exact deadline arithmetic and directly exercises expiry/release. Early-report enrollment correctness also stays default, using held-report and admission gates. |
| TestEphemeralPoolWarmTurnFasterThanColdRunOneShot | internal/wsagent/ephemeral_pool_timing_test.go / timing | Cold/warm process-latency ratio; default TestEphemeralPoolModesPureOneShotAndBoundedRotation and TestEphemeralPool20ConsecutiveBoundedRotationNoNativeSessionFiles retain reuse, reset and isolation. |
| TestComposerExecConversionProbe | cmd/ws-mcp/composer_exec_timing_test.go / timing | Conversion/launch percentile sampling; default TestComposerExecConvertsPastTheWindowAndMakesTheIDVisibleFirst retains conversion publication ordering. |
| TestComposerExecPerfProbe | internal/wsdashboard/composer_exec_timing_test.go / timing | Launch/ack/settle/sweep latency samples; TestComposerInteractivePathsTouchNoFiles retains operation-count correctness. |
| TestUserCommandPerfProbe | internal/wsdashboard/composer_usercmd_timing_test.go / timing | Registration/page/event latency samples; TestUserCommandInteractivePathsTouchNoStore retains store-operation correctness. |
| TestAuditSpanScanWork; TestAuditSpanScanStopsAtResponseCap | internal/wsdashboard/audit_spans_timing_test.go / timing | Amortized scan-cost ratios; default TestAuditSpanScanAgreesWithRegexp, TestAuditEventSpanCapCountsVisibleSpans and TestAuditSpanScanScratchAllocation retain results, cap and allocation contracts. Shared auditScanTime moves with these measurements. |
| TestCompanionLeadNudgeRealWindow | internal/wsdashboard/companion_lead_nudge_timing_test.go / timing | Production 350ms debounce window; injected-window/flush coalescing and cancellation tests remain default in companion_lead_nudge_test.go. |
| TestTerminalReapBoundsAStalledViewer | internal/wsdashboard/terminal_reap_timing_test.go / timing; TestTerminalReapStalledViewerDrainBudget | Real stall-window lower/upper bounds; original test retains eventual disconnect and exactly one Stop. |
| TestTerminalRealHolderLastViewerLeavesAfterExit | internal/wsdashboard/terminal_reap_timing_test.go / timing; TestTerminalRealHolderLastViewerLeaveDrainBudget | Real holder departure-to-reap budget; original test retains holder alive before viewer departure and reaped afterward. |
| TestMCPRetriesPreDispatch503WithRetryAfterAndFailsFastOn401 | internal/werk/mcpclient_timing_test.go / timing; TestMCPRetryAfterDelayTiming | Real `Retry-After: 1` elapsed delay (`>= 900ms`); default `TestMCPRetriesPreDispatch503WithRetryAfterAndFailsFastOn401` (`retries_positive_retry_after_to_success`) retains attempt count and success via shared `runPositiveRetryAfterCall`. |

The timing tag enables the extracted composer probes directly; their former
WS_COMPOSER_PERF gate is unnecessary. Existing short-mode and platform fixture
limits still apply. Timing commands above run without -short and do not skip
measurements because CI is set.

Count-based HUD routes, stream authentication, burst coalescing and allocation
tests remain ordinary tests even when they log durations. Mock-clock debounce,
TTL, throttling and stall arithmetic remain ordinary tests. Fast-fail and
cancellation watchdogs in independent historical fixtures remain Category B
debt from the Phase 2 table, rather than being hidden behind a timing tag.
The external overlay-driven terminal lifecycle instrumentation fixture remains
owned by scripts/measure-terminal-lifecycle.py; its historical before/after
source overlay and counters are separate from these extracted assertions.

Default shard discovery and execution both use lane_tag: heavy,browser for full
selectors and browser for lite (with -short). Neither enables timing; direct Go
commands above add it. The scheduled/manual CI hook remains deferred under ticket
decision (2032), and the absent automatic timing compilation under (2034)
remains an accepted limitation.

## Browser tests

The opt-in `browser` build tag gates Playwright `*_browser_test.go` and
Node-client tests in `internal/wsdashboard`, `internal/wswhiteboard`,
`internal/mcp`, and `cmd/ws-mcp`. Default `go test` excludes `browser`-tagged
files, so it runs none of those Playwright or Node-client cases. From the
`agents-plugin-tool/` module root, target a Playwright-backed test with
`go test -tags browser ./internal/wsdashboard -run '^TestTicketMapGraphBrowser$'`,
or add `heavy,browser` when a test also requires `heavy`. If a fixture
isolates `HOME`, keep the existing `PLAYWRIGHT_BROWSERS_PATH` setting. If it
is unset, export the absolute path of your installed browser cache before
running the command.

`wstestutil.RequirePlaywright(t)` (`internal/wstestutil/playwright.go`) resolves
Playwright from `WS_PLAYWRIGHT_MODULE` first and otherwise scans
`filepath.SplitList(os.Getenv("NODE_PATH"))` for `<dir>/playwright` containing
`package.json` or `index.js`. `wstestutil.RequirePlaywrightEnv(t, envNames...)`
checks custom overrides such as `CODE_BLOCK_PLAYWRIGHT_MODULE` or
`WS_VIEWED_PERF_PLAYWRIGHT` in order before `WS_PLAYWRIGHT_MODULE` and
`NODE_PATH`. On resolution, both helpers call `t.Setenv` to export
`WS_PLAYWRIGHT_MODULE` (and `envNames[0]` when provided) only when empty,
leaving existing overrides such as `testdata/localhost-cookie.cjs` untouched.
Child scripts and callers should pass absolute override paths because nonempty
relative values are preserved verbatim in the environment.

An explicitly set but missing or invalid path always fails via `t.Fatalf`
regardless of `WS_ALLOW_PLAYWRIGHT_SKIP`. Likewise, once Playwright resolves,
a module load error or required Chromium launch error fails the test even
when `WS_ALLOW_PLAYWRIGHT_SKIP=1` is set. When neither an
explicit variable nor `NODE_PATH` resolves Playwright, the helpers fail via
`t.Fatalf` unless `WS_ALLOW_PLAYWRIGHT_SKIP=1` is set to call `t.Skip`.
`.github/workflows/ws-mcp-ci.yml` (`test`, `lite`, `long-ubuntu`,
`long-windows`) sets `WS_ALLOW_PLAYWRIGHT_SKIP` to `"1"`, and
`scripts/ci-test-shard.sh` exports
`WS_ALLOW_PLAYWRIGHT_SKIP="${WS_ALLOW_PLAYWRIGHT_SKIP:-1}"` only when `CI` is
truthy (non-empty and not `"0"` or case-insensitive `"false"`), keeping local
non-CI runs fail-loud by default. For mixed Node suites like
`TestUserCommandClientSuites`, `wstestutil.LookupPlaywright(t)` shares the
same lookup, `t.Setenv` export, and invalid-path failure, returning `("", false)`
when unresolved so pure-Node VM cases still run.

Never call `RequirePlaywright`, `RequirePlaywrightEnv`, or `LookupPlaywright`
under `t.Parallel()` because their `t.Setenv` calls panic. Keep
`testing.Short()` and opt-in acceptance gates (`WS_CAMERA_LEGACY_BUNDLE`,
`WS_VRM0_SAMPLE`/`WS_VRM1_SAMPLE`, `WS_HIRE_CAPTURE_SHOTS`,
`WS_SHADER_VISUAL_DIR`) ahead of `RequirePlaywright(t)`. Resolve
`RequirePlaywright(t)` and `PLAYWRIGHT_BROWSERS_PATH` before overwriting `HOME`
with `t.TempDir()` or starting cookie-wrapping fixtures
(`registerLocalhostTestDaemon`). In `internal/wswhiteboard`,
`WS_VIEWED_PERF_CHROMIUM` is optional. Leaving it unset lets
`viewed-performance.cjs` and `history-width.cjs` launch Playwright's bundled
Chromium, whereas setting a non-absolute or missing path fails via `t.Fatalf`
regardless of `WS_ALLOW_PLAYWRIGHT_SKIP`.

New Node-spawning tests must require `browser` (`TestBrowserTagGuard` in
`internal/wsdashboard/browser_tag_guard_test.go`).
`TestPlaywrightResolutionGuard` (`internal/wstestutil/playwright_guard_test.go`)
rejects any Go function body or closure in `*_test.go` (exempting
`internal/wstestutil/`, `browser_tag_guard_test.go`, and
`localhost_cookie_helper_test.go`) that both reads `os.Getenv` on
`WS_PLAYWRIGHT_MODULE`, `CODE_BLOCK_PLAYWRIGHT_MODULE`, or
`WS_VIEWED_PERF_PLAYWRIGHT` and calls `Skip`, `Skipf`, or `SkipNow` on any
receiver. JS-level `skip` gates on `process.env.WS_PLAYWRIGHT_MODULE` remain
outside this Go AST guard's reach. CI and review-sweep shard lanes include
`browser` tests in both full and lite selectors (`scripts/ci-test-shard.sh`) to
preserve module-wide coverage.

### Composite accumulation budget gate

`TestCompositeAccumulationBudgetBrowser` is the composite long-lived frontend
budget gate. Its contract and recalibration rules are in
[frontend-authoring.md](frontend-authoring.md) section 7; its frozen ceilings
live in `internal/wsdashboard/testdata/composite-budget.json`. Run it only when
a ticket verifies that budget. Use `ws/exec.locked` with `exclusive: true`.
If `ws/config.get(key: "exec.lock_profiles")` names a calibration host, pass
that profile. Otherwise omit `profile`. Never pass a hardcoded machine name.

```sh
WS_REQUIRE_BROWSER_GATE=1 WS_PLAYWRIGHT_MODULE=<playwright module dir> \
  go test -tags browser -count=1 -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard
```

Pass `-timeout 25m`: a full run outlasts Go's 10-minute default, and the
test clamps its browser subprocess to the test deadline so a partial report
still prints. The `wsdashboard` `TestMain` scrubs `WS_*` variables that are
not on its allowlist (`fixture_env_test.go`). A new gate control variable
must be added to that allowlist; otherwise the gate silently ignores it.

`WS_REQUIRE_BROWSER_GATE=1` turns the usual prerequisite skips (no
`WS_PLAYWRIGHT_MODULE`, no `node`, `-short`) into failures, so a designated
gate run cannot silently pass. It is an opt-in, single-test run and is not a
licence for unfiltered browser sweeps. CI has no `WS_PLAYWRIGHT_MODULE` and
skips it. The layout-duration ceilings are absolute: the report prints the
current host next to the recorded `calibration.host`, so compare the two
before treating a duration overrun as a regression.

### Routine per-ticket frontend verification (fast-verification first)

Per owner decision `(3807)=a` (2026-12-13), routine frontend changes targeting
`develop` (where UI rollback/refresh is cheap and the owner dogfoods live and
supplies traces for visual or UX anomalies) prioritize fast quantitative
verification (~2–5 min):

1. Frontend build (`node frontend/build.mjs --install`) and TypeScript + unit
   suite (`npm run --prefix frontend verify`).
2. Generated package asset parity (`python3 scripts/generate-package-assets.py`).
3. Static source contract gate (`go test ./internal/frontendcontract/...`).
4. Fast untagged Go tests (`go test` without `-tags browser`) and/or targeted
   fast unit/VM tests for the changed module.
5. Live-source visual peek/look gate ([live-ui-workflow.md](live-ui-workflow.md))
   for visual or interactive changes.

- **No routine unfiltered browser sweeps:** Do NOT run unfiltered
  `go test -tags browser ./internal/wsdashboard` or `./internal/wswhiteboard`
  sweeps per ticket (45–60 min runtime, pre-existing environment-broken baseline
  tests, heavy shared exec-pool contention).
- **Targeted `-tags browser -run <specific>` is opt-in only:** Run targeted
  browser tests only when a ticket explicitly verifies a quantitative
  runtime/protocol/budget contract or reproduces a specific browser bug. Never
  spend retry loops babysitting unrelated flaky browser tests; record unrun
  broad browser suites transparently under `omitted:` and never claim an unrun
  gate passed.
- **CI / review-sweep boundary preserved:** Routine per-ticket `develop`
  verification is distinct from CI and review-sweep shard lanes. Do NOT modify
  `scripts/ci-test-shard.sh` or `ci_contract_test.go` contracts unless changing
  both in lockstep for an explicit shard-contract task.

## JS/TS and Playwright test timeouts

JS/TS/Playwright tests use the zero-dependency shared helpers in
`internal/wstestutil/js/testwait.{cjs,mjs,d.mts}` (`waitBudgetMs`,
`suiteBudgetMs`, `waitMode`, `applyDefaultTimeouts`, `shortTimeoutMs`,
`waitUntil`), which propagate `WS_TEST_WAIT_TIMEOUT` (Go duration such as
`2m`/`90s`/`500ms` or positive integer ms) and match Go's `CI` truthiness
(`60_000` ms local / `180_000` ms CI; `240_000` / `480_000` ms for
`suiteBudgetMs`).

The automated AST guard `TestJSTestwaitRatchet` (`internal/frontendcontract`,
wired into default Go CI and `frontend`'s `npm run verify`) rejects numeric
timeout literals, local numeric constants, and `CI ? A : B` ternaries across
Playwright (`setDefaultTimeout`, `setDefaultNavigationTimeout`, action/locator/expect
`{ timeout }`), `node:test` (`test`/`describe`/`it` `{ timeout }`), and
child-process (`spawnSync`/`execFileSync`/`execSync`/`execFile`/`exec`
`{ timeout }`), as well as `page.waitForTimeout(...)` and non-zero
`setTimeout(..., >0)` (`0`-delay yields, `vm` CPU-loop `{ timeout }`, and
fake-clock `setTimeout` methods are exempt). Only omitted/inherited defaults,
sanctioned helpers, `// testwait:allow-negative <reason>` (with a shared named
constant, never a numeric literal), and `// testwait:allow <reason>` (for
real-timer-mechanism fixtures) are permitted. See
[frontend-authoring.md](frontend-authoring.md) for the full helper API and scan
surface details.

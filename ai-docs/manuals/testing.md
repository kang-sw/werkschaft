---
summary: Before changing Go/Python tests/support code - unified waits, ratchet, OS/CI-parity guards, no prose pins, lanes
---

# Testing

Every new or modified Go test under `agents-plugin-tool/` MUST use the
`internal/wstestutil` wait primitives and the 3-class escape taxonomy below.
Tests assert correctness, not scheduler speed or host quirks. Production timers
keep their own contracts.

## Synchronization and 3-class escape taxonomy

- **Category B: correctness.** Completion, publication, cancellation, ordering,
  and liveness assertions stay in the default or existing heavy suite. Wait on
  fixture entered/released/completed events, or `wstestutil.Wait` /
  `WaitSignal` / `WaitContext` / `WaitDeadline`. Predicates return promptly with
  synchronized reads (a timeout cannot interrupt a blocked predicate).
- Never substitute raw `time.Sleep`, `time.After`, `time.NewTimer`,
  `time.NewTicker`, `time.Tick`, `time.AfterFunc`, `time.Now().Add` poll loops,
  `context.WithTimeout`, arbitrary `context.WithDeadline`, or positive-budget
  `WaitFor`/`Deadline`; a different timer form does not establish ordering.
- Release fixture locks before waiting on callbacks that need them. Register
  release/cancel cleanup before a wait can fail; join spawned work before
  removing its stores or temp dir.

When no positive causal wait fits, use exactly one **escape class**:

1. **Intentional timeout-error paths** (`ErrTimeout`,
   `context.DeadlineExceeded`): prefer an injected fake clock; else
   `wstestutil.ShortTimeoutContext(t, d)` / `ShortTimeoutTimer(t, d)` with
   `0 < d <= 2s` (outside that range → `t.Fatalf`).
2. **Negative / quiescence assertions:** first prove the competing work reached
   its boundary (causal barrier, sentinel, flush hook, fake clock); launching a
   goroutine or seeing no callback before a timeout is not evidence. Only when a
   barrier is infeasible, annotate the single adjacent raw call with
   `// testwait:allow-negative <reason>` (non-empty reason; unused markers fail).
   Legacy `// testwait:allow <reason>` stays valid only for existing fixture
   sites.
3. **Elapsed-time measurements (Category C):** irreducible real-time latency,
   SLA, stall, debounce, or retry-delay measurements live in a file whose
   `//go:build` logically requires `timing` (conjoin existing tags, e.g.
   `heavy && timing`). Keep reusable fixtures in every lane that uses them and a
   default correctness companion for mixed tests. Mockable timer logic stays
   Category B.

## Shared waits

`internal/wstestutil` is test-only and stdlib-only
(`TestWSTestUtilIsolationAndStdlibOnlyImports`).

### Global positive-wait contract (`internal/wstestutil/wait.go`)

- **Budgets:** local `1m` when `CI` is unset, empty, `"0"`, or `"false"`
  (case-insensitive); CI `3m` for any other non-empty `CI`. Override
  `WS_TEST_WAIT_TIMEOUT` (`time.ParseDuration`); invalid or `<= 0` → `t.Fatalf`
  (no silent fallback).
- **Deadline clamp:** with `t.Deadline()` set and `> 5s` remaining, budget =
  `remaining - 5s` (`waitDeadlineReserve`), so failures report via `t.Fatal`
  and run cleanup before `-test.timeout` panics. `0 < remaining <= 5s` →
  `min(100ms, remaining/4)` (`waitTightBudgetCap`). No usable budget → fail
  before evaluating.
- **Stall breadcrumbs:** unsatisfied `Wait` / `WaitSignal` / `WaitContext` log
  every `30s`: elapsed, effective budget, mode (`local` / `CI` / `override`,
  `, clamped by test deadline`), condition, and latest predicate state
  (`Wait`). Failures name condition, budget, mode, and last state.

### Primitives

- **`Wait(t, condition, predicate)`:** evaluates `predicate() (bool, string)`
  immediately, then every `10ms` until ready or budget expiry. No goroutines;
  timer stopped on return/panic. Prefer a fixture signal; never hold a lock the
  producer needs.
- **`WaitSignal(t, condition, signal)`:** receives one `struct{}` signal (or
  closure) under the global budget with breadcrumbs. No goroutines; no negative
  assertion about later work.
- **`WaitSignalOr(t, condition, signal, result)`:** `WaitContext`-backed.
  Returns `(v, true)` for an early typed result (`<-chan T`); signal receive or
  closure returns `(zero, false)` leaving the result to the caller; a closed
  result channel without a value fails.
- **`WaitContext(t)`:** `(context.Context, context.CancelFunc)` bounded by the
  global budget. Starts **one joined breadcrumb goroutine**; the idempotent
  `CancelFunc` and a registered `t.Cleanup` both cancel and join it, so no
  `t.Logf` runs after test completion.
- **`WaitDeadline(t)`:** absolute `time.Time` of the global budget.
- **Sanctioned typed-receive / deadline forms** (only when a `select` needs
  typed value or closed-channel semantics `WaitSignal` cannot express):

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

  or `context.WithDeadline(ctx, wstestutil.WaitDeadline(t))` (also
  `WithDeadlineCause`, or `wstestutil.Deadline(t, 0)`). They inherit the global
  budget, override, and clamp but **emit no breadcrumbs**; prefer `WaitSignal`
  / `Wait` when they fit.
- **Legacy `WaitFor`, `Deadline`:** unmigrated baseline callers only.
  `budget <= 0` selects the global budget (and `WS_TEST_WAIT_TIMEOUT`).
  `budget > 0` keeps legacy `requested × ciWaitScale(CI)` (`1×` local, `3×` CI),
  ignores `WS_TEST_WAIT_TIMEOUT`, and applies only the `t.Deadline() - 5s`
  clamp. **New positive-budget calls are forbidden** (`TestTestwaitRatchet`).

## AST ratchet and baseline

`TestTestwaitRatchet` (`internal/wstestutil/testwait_scan_test.go`,
`testwait_guard_test.go`) runs in ordinary and `-short` tests. It parses every
on-disk `*_test.go` once per process from the module root, independent of cwd,
host OS, and build tags (skips `.git`, `node_modules`, `vendor`, `testdata`;
zero writes). Named/aliased imports of `time`, `context`, and
`internal/wstestutil` are tracked; dot imports are rejected.

### Guarded rules

1. **`sleep`:** every `time.Sleep(...)`.
2. **`after`:** every `time.After(...)`, regardless of duration.
3. **`timer`:** raw `time.NewTimer`, `time.NewTicker`, `time.Tick`,
   `time.AfterFunc`, except the sanctioned
   `time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))` (or `Deadline(t, 0)`).
4. **`now-add` (flow-sensitive):** `time.Now().Add(d)` where `d` is not provably
   `<= 0` (syntactic negation such as `-time.Hour`, `-2 * window`, or constant
   `<= 0`) **and** the result flows (directly or via one local `:=` / `=` /
   `var` in the same function) into a wait use:
   - compared with a fresh `time.Now()` via `.Before` / `.After` / `.Sub`
     (either side), or
   - passed to `time.Until`, `context.WithDeadline` / `WithDeadlineCause`, or
     `SetDeadline` / `SetReadDeadline` / `SetWriteDeadline`.
   Negative fixture offsets, data assertions against non-`time.Now()` times,
   composite literals, and values passed to other calls as data are not flagged.
5. **`context-timeout` / `context-deadline`:** `context.WithTimeout`,
   `WithTimeoutCause`, `WithDeadline`, `WithDeadlineCause`, except the
   sanctioned `WaitDeadline(t)` / `Deadline(t, 0)` form and files whose
   `//go:build` logically requires `browser` (browser E2E subprocess timeouts;
   other rules still apply there).
6. **`positive-budget`:** `wstestutil.WaitFor(t, >0, ...)` and
   `wstestutil.Deadline(t, >0)` (`0` / non-positive constants allowed).
   `ShortTimeoutContext` / `ShortTimeoutTimer` are recorded as non-violation
   `short-timeout` inventory sites.

### Exemptions and build-tag rules

- **Build tags:** a parsed `//go:build` (or `// +build`) expression exempts a
  file for `timing` (all rules) or `browser` (`context-*` only) only when the
  tag is logically **required** (`heavy && timing` yes; `heavy || timing`,
  `!timing` no). Filenames (`*_timing_test.go`, `*_browser_test.go`) grant
  nothing.
- **Inline markers:** same-line or immediately preceding
  `// testwait:allow-negative <reason>` (new negative/quiescence checks) or
  legacy `// testwait:allow <reason>` (existing fixture sites) exempts one
  adjacent call. Empty reasons and unused markers fail.

### Baseline format, owners, and hard rule

Baselined exceptions: `internal/wstestutil/testdata/testwait-baseline/*.tsv`
(legacy `*-01.tsv` / `*-02.tsv`, frozen 261214 `*-2612-NN.tsv`). 7-column rows:
`path` (module-relative `*_test.go`), `function` (enclosing named
function/method or `<package>`), `call` (normalized call key), `occurrence`
(1-based within the function), `category` (`B`, `C`, `fixture`), `owner`,
`rationale`. Current counts live in those TSV files.

Allowed `owner` values:
- Legacy pre-261214 rows: `Phase 2`, `Phase 3`, `outside-scope legacy`
- 261214 freeze rows: `261214-refactor-hot-package-test-wait-migration`,
  `261214-refactor-legacy-go-testwait-baseline-burndown`

**Hard rule:** **never add baseline rows for new code.** New unmatched calls,
duplicate entries, and unused entries fail `TestTestwaitRatchet`. Baseline
edits may only **remove** rows as burn-down tickets migrate sites; the baseline
is debt, not permission.

`testdata/testwait-inventory/unresolved.tsv` is an unused historical snapshot.
Current module-wide inventory (including `sanctioned`, `short-timeout`,
`timing`, `browser`, and allow-marked sites):

```bash
env -u WS_MCP_NAMESPACE go test -count=1 -v -run '^TestTestwaitInventory$' ./internal/wstestutil
```

## OS and CI parity (`TestWindowsTestStaticGuards` & checklist)

`TestWindowsTestStaticGuards` (`internal/wstestutil/wstestutil_test.go`,
`ciparity_guard_test.go`) scans every `*_test.go` under `internal/` and `cmd/`.
**No baseline**: fix in place or use a recognized guard form.

1. **TempDir symlinks:** `wstestutil.CanonicalTempDir(t)`, not raw
   `filepath.EvalSymlinks(<x>.TempDir())`.
2. **LIFO `CloseBeforeTempDir`:** in functions allocating their own `TempDir` /
   `CanonicalTempDir` directly before a helper taking `t`, register
   `wstestutil.CloseBeforeTempDir` *after* the first `TempDir` call so handles
   close before Windows `os.RemoveAll`.
3. **Store handles in `Test*`/`Benchmark*`:** functions calling `wsmeta.Open`,
   `wsusercmd.Open`, `wscron.OpenStore`, or `sql.Open` directly must include
   `Close`, `Cleanup`, `defer`, or `wstestutil.CloseBeforeTempDir` in the same
   function.
4. **`runtime.GOROOT()` (`checkGOROOTFallback`):** empty under `-trimpath`. Each
   call needs a PATH `go` fallback (`exec.LookPath("go")`,
   `exec.Command("go", ...)`, `exec.CommandContext(ctx, "go", ...)`) in the same
   function, or an adjacent `// ci-parity:allow-goroot <reason>` (same or
   preceding line; non-empty reason; unused markers fail).
5. **POSIX `Mode().Perm()` (`checkPOSIXPermGuard`):** Windows synthesizes mode
   bits. Comparisons or bitmasks (`&`, `&^`, `|`) of `.Perm()` against POSIX
   octal literals (`0o600`, `0600`, `0o700`, `0o644`, `0o755`, `0o077`,
   `os.FileMode(0o...)`) in Windows-buildable files are flagged unless the
   function checks `runtime.GOOS` / `os.PathSeparator` or the file excludes
   Windows (`//go:build !windows` / `unix`, or a non-Windows
   `_GOOS[_GOARCH]_test.go` name; `_unix_test.go` is not a Go tag). `.Perm()`
   passed as data is not flagged.
6. **Node toolchain (`checkNodeToolchainGuard`):** `exec.Command`,
   `exec.CommandContext`, `exec.LookPath`, `os.Stat`, or `os.Lstat` targeting
   `node`, `npm`, `npx`, `esbuild`, or `node_modules` (except a fixture-owned
   leaf like `filepath.Join(tmp, "node_modules")`) in files buildable without
   `//go:build browser` are flagged unless the function calls
   `t.Skip`/`t.Skipf`/`t.SkipNow` or checks `CI_TEST_SHARD_PREPARED_ASSETS`.
   Never `exec.Command("node", ...)` in untagged Go tests.

**Non-AST requirements** (review and CI):

- **Sort `os.ReadDir` results** before asserting order (APFS/ext4/NTFS differ).
- **Tar entry paths:** forward slashes via `path.Join` / `filepath.ToSlash`,
  never `filepath.Join`.
- **No zero-wait immediate reads** of async state; wait on a causal signal,
  `Wait`, or `WaitContext`.
- **Go toolchain:** match `agents-plugin-tool/go.mod` (`go 1.23.0`; CI installs
  via `go-version-file`). No Go 1.24+ APIs (e.g. `t.Context()`).

## No verbatim prose-pin tests

Applies to Go and Python tests, including `agents-plugin-wsflow/tests/`. Never
assert that playbook, skill, prompt, manual, or guidance text contains, omits,
or repeats a specific sentence, phrase, heading, or label. Such a pin checks no
behavior, yet every compression or clarification either breaks an unrelated
test or keeps a legacy clause alive to satisfy it (Owner precedent
`84b1f825f5`: a doctrine-phrase pin relaxed to frontmatter-only inspection).

Assert the contract instead; only these categories may name text:

- **Option, config, and mode branching:** the token or block a mode, config
  value, or capability selects is present or absent (review `lite`/`full`/
  `none`, override precedence, capability gating); pin the shortest
  distinguishing token, not its surrounding sentence.
- **Rendering and template substitution:** variables expand, no `{{` survives,
  spliced namespaces, credentials, paths, and interpolated values appear.
- **Regenerable harness goldens:** whole-output goldens refreshed by a
  documented regenerate command (`internal/mcp/testdata/harness-wording/`).
- **Structural, manifest, i18n, and tier parity:** frontmatter fields, section
  presence, non-emptiness, or non-duplication, manifest checks, locale parity,
  tier and role tables.
- **Security and tool-name guards:** required tool names (`fs.grep`,
  `fs.read`), banned calls (`ws.exec.shell` in read-only review, `\brg\b`),
  hosted-only boundaries, MCP response schema fields, and protocol tokens that
  callers parse (`merge_confirm:`, `unresolved:`).

When a check mixes a guard token with prose, keep only the token. When retiring
a pin, delete it rather than rewrite it as a weaker pin; never replace a heading
pin with a check that re-pins the heading text. Before adding a structural
assertion, reuse existing parity tests instead of duplicating them.

## Commands and lanes

Run from `agents-plugin-tool/`. Review-sweep full suite, in order (step 5 = three
gap-free `lite` shards, step 6 = the `wsdev` lane, step 7 = the browser lane):

```bash
node frontend/build.mjs --install
npm run --prefix frontend verify
python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check
env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT CI_TEST_SHARD_PREPARED_ASSETS=1 WS_REQUIRE_FRONTEND_BUILD=1 bash scripts/ci-test-shard.sh verify
env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT CI_TEST_SHARD_PREPARED_ASSETS=1 WS_REQUIRE_FRONTEND_BUILD=1 WS_ALLOW_PLAYWRIGHT_SKIP=1 WS_SHARD_DEADLINE_SEC=2400 bash scripts/ci-test-shard.sh lite wsdashboard+ws-mcp+wsagent+rest
env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT CI_TEST_SHARD_PREPARED_ASSETS=1 WS_REQUIRE_FRONTEND_BUILD=1 WS_ALLOW_PLAYWRIGHT_SKIP=1 WS_SHARD_DEADLINE_SEC=2400 bash scripts/ci-test-shard.sh lite mcp 0 2
env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT CI_TEST_SHARD_PREPARED_ASSETS=1 WS_REQUIRE_FRONTEND_BUILD=1 WS_ALLOW_PLAYWRIGHT_SKIP=1 WS_SHARD_DEADLINE_SEC=2400 bash scripts/ci-test-shard.sh lite mcp 1 2
env -u WS_MCP_NAMESPACE go test -tags wsdev -count=1 ./internal/execjob
env -u WS_MCP_NAMESPACE go test -tags wsdev -count=1 -run '^TestExecGoTmpDirGuardedFS$' ./internal/mcp
# step 7: all eight shards of "Browser lane" below; every one must exit 0
```

- `CI_TEST_SHARD_PREPARED_ASSETS=1`: shards only confirm the assets step 3
  generated. Omit it when running a shard standalone.
- `WS_REQUIRE_FRONTEND_BUILD=1`: a missing frontend build fails the tests that
  need it instead of skipping them, as in CI. Set it on standalone shard calls
  too, after `node frontend/build.mjs --install`.
- **Routine frontend verification (`frontend/package.json`):** run
  `node frontend/build.mjs --install` before `npm run --prefix frontend verify`
  whenever `package.json`, `package-lock.json`, OS, or CPU changes
  `.ws-install-stamp` (so `npm ci` refreshes `node_modules` and
  `src/build.test.ts` passes). `verify` runs `typecheck`, `npm test` (including
  `test-node-suites.test.mjs`, 7 tests), `npm run test:node`, and `contract`.
  `frontend/test-node-suites.mjs` runs only pure-Node/VM suites (never
  Chromium): it globs `*.test.js` / `*.test.cjs` in
  `internal/{wsdashboard,wswhiteboard}` root + `testdata/` (404 discovered /
  401 runnable snapshot at `66b6a5a25b`), applies 3 reasoned `EXCLUDED` entries
  (`composer-bang.test.cjs`, `files-workspace-picker.test.cjs`,
  `dogfood-browser.test.cjs`), runs an independent recursive orphan audit plus
  stale `EXCLUDED` / `TOP_LEVEL_SCRIPTS` (19 scripts) checks, strips
  `WS_PLAYWRIGHT_MODULE` and `WS_REQUIRE_FRONTEND_BUILD` case-insensitively
  and forces `WS_REQUIRE_FRONTEND_BUILD=1` (missing bundles fail globally),
  executes one process per file with package cwd via `node:test` `run()`, and
  checks vacuity from runtime per-file results (not `-- --list`, which runs the
  selection/orphan/stale audit once without executing suites). New suites need
  no registration except reasoned `EXCLUDED` or `TOP_LEVEL_SCRIPTS` entries.
  Loaded-Mac caps: `test:node` <= 60 s and `verify` <= 240 s (measured 29 s /
  111 s at `66b6a5a25b`). See [frontend-authoring.md](frontend-authoring.md)
  section 7.
- Unset `WS_RSRC_DEV_CHECKOUT` keeps live dev-daemon overrides out of
  golden/playbook tests. `WS_SHARD_DEADLINE_SEC=2400` extends past the 840s CI
  shard default. `WS_ALLOW_PLAYWRIGHT_SKIP=1` lets local runs skip missing
  Playwright (`ci-test-shard.sh` defaults it only when `CI` is truthy).
- `lite mcp 0 2` / `1 2` split `internal/mcp`; `lite wsdashboard+ws-mcp+wsagent+rest`
  covers every other default package. Batches use `-timeout 8m` inside each
  shard's `2400s`. `verify_shards` checks package coverage and CI partitions
  (`mcp` 8, `wsdashboard` 3 and 6, `ws-mcp` 3, `wsagent` 7, and `rest` 4 while
  preserving legacy `rest` 3 and `rest` 2 verification), not the local two-way
  `mcp` split.
- `wswhiteboard [I N]` selects `internal/wswhiteboard` alone (bare, `lite`,
  `browser`; no `+` unions). `rest` includes it, so never run both.
- Step 6 runs selected `//go:build wsdev` tests, which no shard lane selects:
  the dev-build Go env hooks in `internal/execjob` (`dev_go_wsdev*_test.go`)
  and the ws exec `GOTMPDIR` guarded-fs regression test in `internal/mcp`.
  Other wsdev-tagged tests (e.g. `internal/wsdashboard`) stay outside every
  lane. It is sweep-only; `scripts/ci-test-shard.sh` and CI stay unchanged.
- One `ws/exec.locked` call per shard (`policy.exec-locked-discipline`). GitHub
  Actions (`.github/workflows/ws-mcp-ci.yml`) keeps job id `lite` and splits it
  into four Ubuntu `lite` matrix legs (`mcp`, `wsagent`, `wsdashboard`, and
  `rest` running `ws-mcp+rest`), gating the extra checks (`wsdev`, Python
  contracts, fixtures, and targeted `-race`) on `matrix.lite == 'rest'` and
  uploading `ws-mcp-ci-lite-<leg>` per leg; the local review sweep stays on its
  separate three gap-free `lite` shards above. Changing CI selectors requires
  `scripts/ci-test-shard.sh` and `internal/wsrsrc/ci_contract_test.go` in
  lockstep.
- Build, frontend verify, asset generation, and the shard lanes are module-wide
  review evidence. Heavy/long `-race`, timing lanes, and Windows vet are
  release-gate, CI, or opt-in; routine worker `-race` scope is defined below.

Focused local checks and Windows vet:

```bash
env -u WS_MCP_NAMESPACE -u CI go test -count=1 -short ./internal/wstestutil
env -u WS_MCP_NAMESPACE CI=1 go test -count=1 -short ./internal/wstestutil
# For a concurrency-touching change, select only the touched tests:
env -u WS_MCP_NAMESPACE go test -short -race -run '^<touched-tests>' -count=1 ./internal/wstestutil
env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...
```

Default shard lanes exclude `timing`: full selectors use `heavy,browser`; lite
uses `browser` discovery with `-short` (`lane_tag`). The shard script applies
the same tags to discovery and execution and rejects caller `-tags`. Opt-in
elapsed-time lane:

```bash
env -u WS_MCP_NAMESPACE go test -tags timing -count=1 -timeout 15m ./internal/wsagent ./cmd/ws-mcp ./internal/wsdashboard ./internal/execjob ./internal/werk
env -u WS_MCP_NAMESPACE go test -tags 'heavy,timing' -count=1 -timeout 15m ./internal/wsagent ./cmd/ws-mcp ./internal/wsdashboard ./internal/execjob ./internal/werk
```

- `-tags timing` adds timing tests to ordinary ones (not a filter). Before
  recording an extraction, compare default/heavy/timing/combined inventories
  with `go test -list .` and record original name, new file/build expression,
  and correctness companion.
- The timing lane has no automatic CI compile check; these manual commands are
  its verification. Timing failures stay visible, including on CI hosts.
- Two timing tests also need the `browser` tag, so neither the commands above
  nor the browser lane selects them. Run them with a frontend build and the
  Playwright variables of the browser lane below:

  ```bash
  env -u WS_MCP_NAMESPACE -u GOTMPDIR WS_REQUIRE_FRONTEND_BUILD=1 go test -tags 'heavy,browser,timing' -count=1 -timeout 15m -run '^(TestLocksTimelineDOMMeasureBrowser|TestPiDesktopProbeAllowsLegacyPublication)$' ./internal/wsdashboard ./cmd/ws-mcp
  ```

  `TestPiMixedReload` (`cmd/ws-mcp`) is opt-in and skips without
  `WS_PI_MIXED_RELOAD=1`; `pi_mixed_reload_test.go` lists its other variables.
- Local repeated/race runs are correctness evidence; they do not reproduce
  loaded Windows/Ubuntu CI.

### Browser lane

Blocking step 7 of the review sweep above: a shard that exits nonzero blocks the
clearing stamp. Fix a new red or give it an open ticket and an allow-list entry.
This lane is separate from `npm run test:node` (which runs pure-Node/VM suites
only and never spawns Chromium).
From `agents-plugin-tool/`, one `ws/exec.locked` per shard, headless only:

```bash
env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT -u GOTMPDIR WS_PLAYWRIGHT_MODULE=<playwright module dir> PLAYWRIGHT_BROWSERS_PATH=<browser cache> WS_SHARD_LOG_DIR=<fresh dir> bash scripts/ci-test-shard.sh browser wsdashboard 0 4
```

- **Shards:** `wsdashboard` `0 4`..`3 4`, plus `wswhiteboard`, `ws-mcp`, `mcp`,
  `wsagent` once each.
- **Budgets:** one retry, `-timeout 30m` and a 2400 s shard deadline
  (`WS_TEST_MAX_RETRIES`, `-timeout` and `WS_SHARD_DEADLINE_SEC` override them)
  for tests outside the allow-list. On the Home Mac (2026-12-27) the slowest
  `wsdashboard` shard took about 1720 s for those tests and 1984 s in all.
- **Allow-list:** `scripts/browser-allow-list.txt` excuses known reds, one
  `<selector> <TestName> <ticket-stem>` per line (currently 71 entries:
  70 `wsdashboard` + 1 `wswhiteboard`). The ticket must be in
  `ai-docs/tickets/` `idea`, `todo` or `ready`; a closed, dropped or missing
  ticket, a stem with files in two states, or a test name the package's lane
  does not have, fails the lane before any test. When you close a ticket named
  there, remove its entries in the same change.
- **Listed tests** run after the others, each alone and once, with
  `-timeout 10m` and an 11-minute watchdog. A failure, panic or timeout is
  printed as `listed excused red` and does not change the exit code; a
  `listed passed` entry can be dropped. A build failure or a listed test that
  never started still fails the lane. Their time is outside the 2400 s deadline:
  allow up to 11 more minutes per listed test in the `ws/exec.locked`
  `timeout_sec`.
- **Tests outside the list** fail the lane on a failure, panic, timeout, or
  missing result; `no verdict: <TestName>` names each one without a result.
- **Selection:** `heavy,browser` inventory minus `heavy`, no `-short`. After
  retiring 196 duplicate pure-Node Go wrappers
  (`261213-chore-wire-pure-node-dashboard-tests-into-verify`), the lane runs
  Go-fixture, inline-JS `runNode`, and Chromium/Playwright wrappers
  (`wsdashboard` 651, `wswhiteboard` 39, `ws-mcp` 2, `mcp` 1, `wsagent` 3).
  Excludes `internal/wspiruntime`, `timing`-tagged files, and (named in output)
  `TestCompositeAccumulationBudgetBrowser`. Rejects `-run`, `-skip`, `-short`,
  `-args`, `-exec`, `-tags`; run one test via `go test` (`## Browser tests`).
- **Preflight & env:** forces `WS_ALLOW_PLAYWRIGHT_SKIP=0` and
  `WS_REQUIRE_FRONTEND_BUILD=1`; `scripts/ci_browser_preflight.cjs` fails
  pre-test if `node`, Playwright, or default headless Chromium is unusable (does
  not prove the full Chromium build `preview-pdf.browser.cjs` needs). Pass
  `PLAYWRIGHT_BROWSERS_PATH` because fixtures isolate `HOME`.
- **Files on another host:** a partial checkout or `sync_dirs` upload needs
  `agents-plugin-tool`, `agents-plugin-wsflow`, `.github/workflows`, `scripts`
  (including `scripts/dev.py`), `site`, `ai-docs/manuals`, `ai-docs/assets`,
  `ai-docs/ref`, `ai-docs/tickets`, root `AGENTS.md`,
  `ai-docs/WORKFLOW.md` and root `THIRD_PARTY_NOTICES.md` (the
  `./internal/wsdashboard` `TestRemoteChatE2EBrowser` serves `site/remote`;
  without `site`, `site/remote/index.html` is missing on `wsl-build` and the
  test times out on `.rc-root`; tests compare against approved mockups in both
  `assets` directories; the allow-list check reads the ticket files;
  `./internal/wsrsrc` workflow/packaging contract tests read the six files
  under `.github/workflows/`: `ws-mcp-ci.yml`, `ws-mcp-release.yml`,
  `ws-canary.yml`, `werkschaft-tauri-build.yml`, `ws-mcp-browser-ci.yml` and
  `pages.yml`). Two
  `wsdashboard` tests also need `esbuild` in `frontend/node_modules`:
  `remote_chat_group_sender_browser_test.go` and
  `companion_scroll_producer_browser_test.go`. A red from a missing file is a
  host condition, not a result.
- **`sync_excludes` recipe:** exclude
  `agents-plugin-tool/desktop/node_modules`,
  `agents-plugin-tool/frontend/node_modules`,
  `agents-plugin-tool/desktop/dist`, `agents-plugin-tool/desktop/dist-electron`,
  `agents-plugin-tool/desktop/out` and `agents-plugin-tool/frontend/dist`; also
  exclude any local `.venv/` under `ai-docs/assets/mockups/` (for example,
  `ai-docs/assets/mockups/261122/companion-local-cast-v2/mannequin-2/starter/deform-probe/.venv`),
  because `wslockremote` rejects out-of-tree absolute symlinks during sync
  transport.
- **Runner logs / `fetch_dest` placement:** never place runner logs or
  `fetch_dest` outputs under
  `agents-plugin-tool/internal/wspackage/generated/` (or any
  tracked/generated tree): `ws/exec.locked` `fetch_dest` nests
  worktree-relative fetch paths, and subsequent syncs reintroduce them,
  contaminating `generate-package-assets.py --check`. Keep shard logs in
  `.ws-shard-logs/` or `.tests/` and exclude them from `sync_dirs`.
- **`TestFSPDFBrowser` and browser shard host placement:** `TestFSPDFBrowser`
  needs full Chromium; remote Linux build hosts that provide only
  `chrome-headless-shell` fail `TestFSPDFBrowser`. Do not hardcode a shard
  number—discover which `wsdashboard` shard contains `TestFSPDFBrowser` for
  each candidate from that shard's `selected-tests.log` (for example, it
  shifted from `2/4` to `3/4` at the 663-test inventory). For closing full
  suites, run the `wsdashboard` and `wswhiteboard` browser shards locally on
  Home Mac headless Chromium rather than on the remote Linux build host, where
  remote Chromium suffers `signal: killed` and WSLg timeouts; keep the smaller
  `ws-mcp`, `mcp`, and `wsagent` browser shards and Linux-compatible `lite` Go
  shards suitable for the remote Linux build host. Preserve the full Chromium
  requirement for `TestFSPDFBrowser` (or run authorized local safe-headless
  `TestFSPDFBrowser` remediation when triaging a remote run that hit it).
- **Inventory:** `selected-tests.log` in `WS_SHARD_LOG_DIR` lists the selected
  names, listed tests included.
- **Skip summary (all test-running lanes):** stderr prints
  `[ci-test-shard] browser skips: total=N short=N playwright=N other=N`
  (optional ` partial=true`) or `unknown (<reason>)`. Top-level browser-tagged
  tests, first attempt only: `playwright` (`Playwright unavailable`, checked
  first); `short` (`-short` lane, site in `if` calling `testing.Short()`);
  `other` (rest, including short guards inside `t.Helper()` helpers, so a large
  `other` in `lite` is normal); `partial=true` (incomplete log: build/setup
  fail, deadline, missing end/verdict, early stop, or sibling log lacking
  records); `unknown`
  (no per-test records, e.g. whole-package `WS_TEST_MAX_RETRIES=0` without `-v`,
  unresolved package, no tests ran, a signal during tests, or counter failure or
  timeout — never read as zero). The counter stops after
  `WS_SHARD_SKIP_REPORT_TIMEOUT_SEC` (default 30) and never changes the exit
  code. A signal during the count itself ends the shard without this line.
- **Hosted CI browser workflow.** Independent `.github/workflows/ws-mcp-browser-ci.yml`
  (`ws-mcp Browser CI`), separate from `.github/workflows/ws-mcp-ci.yml`.
  `ws-mcp CI verdict` and release checks do not read it, so a red run blocks no
  release; known reds remain excused by `scripts/browser-allow-list.txt`. The
  local browser lane above remains blocking step 7 of the review sweep.
  - **Triggers and revision split:** `push` on `main` and `release/*`,
    `workflow_dispatch` (no `retry_deadline` input), `schedule` (`17 18 * * *`,
    18:17 UTC / 03:17 KST nightly), and `pull_request` on paths
    `.github/workflows/ws-mcp-browser-ci.yml`,
    `agents-plugin-tool/frontend/**`,
    `agents-plugin-tool/internal/wsdashboard/**`,
    `agents-plugin-tool/internal/wswhiteboard/**`,
    `agents-plugin-tool/internal/wstestutil/**`,
    `agents-plugin-tool/cmd/ws-mcp/**/*browser*`,
    `agents-plugin-tool/internal/mcp/**/*browser*`,
    `agents-plugin-tool/internal/wsagent/**/*browser*`,
    `agents-plugin-tool/scripts/ci-test-shard.sh`,
    `agents-plugin-tool/scripts/ci_retry.py`,
    `agents-plugin-tool/scripts/ci_go_retry.py`,
    `agents-plugin-tool/scripts/ci_browser_*`, and
    `agents-plugin-tool/scripts/browser-allow-list.txt`. GitHub runs
    `schedule` from the default branch only, so nightly runs take the workflow
    steps, matrix, and Playwright version (`1.65.2`) from `main` against the
    pinned `refs/heads/develop` code and assets SHA (non-schedule runs check
    out `github.sha`). Check both revisions for drift when diagnosing nightly
    failures.
  - **Concurrency:** group keys on workflow, event, and ref, plus `latest`
    (with `cancel-in-progress: true`) only for `pull_request` and `push` to
    `release/*`, replacing older runs on the same PR or release branch. Every
    other run (`main` push, nightly `schedule`, `workflow_dispatch`) uses
    `github.run_id` with `cancel-in-progress: false`, so runs never cancel or
    wait for one another.
  - **Prep job:** `prepare browser test assets` (`ubuntu-latest`, `15m`
    timeout) is build-only (`frontend/build.mjs --install` and
    `generate-package-assets.py` + `--check`); frontend verify, package unit
    tests, and notices stay in `ws-mcp-ci.yml`'s `prep`. It exports
    `checkout_sha`, `run_started_at`, and `retry_deadline` once per run so
    queued legs neither re-resolve `develop` nor restart their retry clock. It
    uploads `ws-mcp-browser-ci-generated-assets` (3-day retention, hidden files
    included) and retry logs as `ws-mcp-browser-ci-prep` (`if: always()`, 7-day
    retention).
  - **Matrix, cap, and budgets:** 20 Ubuntu legs (`ubuntu-24.04`,
    `fail-fast: false`): `wsdashboard 0 15`..`14 15`, `wswhiteboard 0 2`..`1 2`,
    `ws-mcp`, `mcp`, and `wsagent`. Interim `max-parallel: 2` (leaves 18 of 20
    hosted concurrent slots for regular CI; `8ffe035893af`) is a conservative
    provisional cap pending v0.57.1 stabilization and final measured calibration,
    not a final calibrated cap. Standalone run `52207779806` (baseline `33m59s`
    with `long_tests=true`, no browser) is overall RED even though both long
    jobs passed (`total=0 short=0 playwright=0 other=0`), so the `<= 30m` final
    overlap assessment waits for stabilization and is not proof of browser
    contention. Interim browser run `52213081960` (cap `2`) finished `20/20`
    green on attempt 2 after retry (`04:52:45Z`–`05:12:54Z`). Final hosted runs
    on `bd9ecd9b5f8614c7fdb69708fa12b55c6e205a0a` (with zero new hosted rerun
    under Home Main Option A; PR #13 closed `2026-12-28T08:18:41Z`, temp remote
    branch deleted verified; evidence:
    `/tmp/phase3-gha-evidence/final-browser-report.md` and
    `/tmp/phase3-gha-evidence/final-regular-report.md`) ran under 3-way overlap
    with release run `52238584451` (`06:20:34Z`–`07:09:52Z`, `2958s` overlap):
    regular run `52236719524` failed in `43m02s` (`2582s` to verdict, `long`
    jobs skipped, Ubuntu `internal/wsrsrc` `31` `TestCI*` PASS `0` SKIP; neither
    a `<= 30m` pass nor zero Windows deadlines), and browser run `52236719526`
    finished `16/20` pass, `4` fail (`2h03m25s`, all 20 skip summaries valid,
    `partial=false`, missing `0`, `playwright=0`; active 69 allow-list entries
    observed `12 PASS`, `57 excused red`, `0 skipped` — not all green). Of the 4
    unlisted reds, `TestHiddenFrameHoldsItsUpdatesUntilShown` (leg 3) was fixed
    upstream on `develop` by `0e7e45eaac97`, and the remaining 3
    (`TestSceneryPortalBrowser` leg 5, `TestBgExecMonitorBrowser` leg 6,
    `TestSessionUsageModalBrowser` leg 10) were added to
    `scripts/browser-allow-list.txt` (`69 -> 72`, `9f3fbaa9b4`, Home Main
    Option A `(9369)`; subsequently reduced to `71` — `70` `wsdashboard` + `1`
    `wswhiteboard` — when the duplicate pure-Node wrapper was retired).
    Each leg checks out `needs.prep.outputs.checkout_sha`
    (`fetch-depth: 0` for `ws-mcp`, `1` otherwise), passes
    `needs.prep.outputs.run_started_at` and `needs.prep.outputs.retry_deadline`
    to `ci_retry.py deadline --job-minutes 35` (a leg starting past the cutoff
    gets its first attempt only), downloads
    `ws-mcp-browser-ci-generated-assets` without rebuilding the frontend,
    installs Playwright `1.65.2` with full Chromium (`install --with-deps
    chromium`) under `runner.temp`, restores the cache on every leg, and saves
    it only on `strategy.job-index == 0` when `cache-hit != 'true'`. Dashboard
    legs (`startsWith(matrix.args, 'wsdashboard ')`) run `npm ci --prefix
    frontend --no-audit --no-fund` for `esbuild`. Each leg runs `bash
    scripts/ci-test-shard.sh browser ${{ matrix.args }} -timeout 24m` with
    `scripts/browser-allow-list.txt`, setting `WS_ALLOW_PLAYWRIGHT_SKIP: "0"`
    explicitly (the `browser` lane also forces `0`, so missing Playwright fails
    loud), `WS_REQUIRE_FRONTEND_BUILD: "1"`, `CI_TEST_SHARD_PREPARED_ASSETS: "1"`,
    `WS_TEST_EMBEDDED_PACKAGES: "1"`, `GOTRACEBACK: all`, and
    `WS_SHARD_DEADLINE_SEC: "1500"` (Go `-timeout 24m` = `1440s` plus the `60s`
    watchdog fits `1500s`). Hosted budgets are separate from local
    settings: `35m` job timeout, `8m` install timeout, `30m` `Run tests` step
    timeout, and `WS_SHARD_DEADLINE_SEC: "1500"`; listed tests run inside that
    `30m` step and `35m` job cap. Logs (`ci-retry-logs/*.log` and
    `ci-shard-logs/*.log`) upload on every outcome as
    `ws-mcp-ci-browser-${{ strategy.job-index }}` with 7-day retention. The four
    regular Go jobs in `ws-mcp-ci.yml` (`test`, `lite`, `long-ubuntu`,
    `long-windows`) keep `WS_ALLOW_PLAYWRIGHT_SKIP: "1"` and print their skipped
    browser counts.
  - **Ownership:** the review-sweep lead owns checking each `ws-mcp Browser CI`
    run, including nightly `schedule` runs, and filing or updating tracking
    tickets for unresolved failures.
  - **First real `release/*` overlap follow-up:** a follow-up ticket linked at
    closure (`261228-chore-browser-ci-first-release-overlap-measurement`,
    deferred `(9925)`/`(9929)`) tracks the first real `release/*` push with
    overlapping browser and regular CI runs (real 2-way calibration;
    `max-parallel: 2` remains provisional until measured there). The
    review-sweep lead records both run IDs, the release SHA, the
    `max-parallel` cap, and elapsed time from targeted preflight through the
    regular `ws-mcp CI verdict`, checking the `<= 30m` cycle. Land any cap
    adjustment on `develop` for the next release, keeping the current release
    branch unchanged (`ai-docs/ship/ws.md` § Pre-Final-Gate CI); if no cap
    fits, escalate to the Owner before changing the trigger. This is a
    measurement follow-up, not a release gate, and does not hold ticket closure.

### CI test timeouts

- **Batched shard binaries (`scripts/ci-test-shard.sh`):** `run_test_batches`
  defaults to `-timeout 8m` (two serial `3m` CI waits fit). Batch watchdog =
  `timeout_s + 60` (`540s`), inside the `840s` shard budget (`long`: `1320s`;
  explicit zero Go timeout → `420s`). `TestCIWaitBudgetTimeoutAlignment`
  (`internal/wsrsrc/ci_contract_test.go`) locks `shard_budget=840` and
  `-timeout 8m`.
- **Whole-package / single-batch `-timeout`:** `run_packages()` and single-batch
  `run_pkg_shard()` share `pkg_go_timeout()`: `20m` when `WS_SHARD_DEADLINE_SEC`
  is unset/empty, else remaining `shard_deadline - 60s`, floored at `60s`. Both
  `test` and `lite` pre-download modules in a `Download Go modules` step
  (`timeout-minutes: 5`, `ci_retry.py run go-mod-download -- go mod download`).
  CI's indexed matrix `Run tests` step (`timeout-minutes: 18`, job
  `timeout-minutes: 25`, retry window `30m`) sets `WS_SHARD_DEADLINE_SEC=840`,
  `WS_SHARD_DISCOVERY_TIMEOUT_SEC=360` (capped to remaining shard budget), and
  `GOTRACEBACK=all` (best-effort stacks); `supervise` enforces the absolute
  shard deadline. `Upload shard logs` (`if: always()`) uploads
  `ci-shard-logs/*.log` (`packages.log`, `shard.log`, batch logs).
  `TestCITestShardSelection/deadline_override_timeout` verifies override and
  clamp.
- **Lite race step (`ws-mcp-ci.yml`):** `"Race-check in-memory routing and
  serialization"` uses `go test -short -race -count=1 -timeout 7m`. Keep the
  `7m` step cap and `timeout-minutes: 25` job cap; `8m` would overrun the
  worst-case job budget.

### CI automatic test retries

A failing test is retried automatically; a pass on any attempt counts as
passed. Retries are a CI/runner layer (`T0`; no shipped binary change). They
never excuse a flake: apply the wait/escape rules to every new or modified test
and never add `TestTestwaitRatchet` baseline rows to absorb one.

- **Count / disable:** `WS_TEST_MAX_RETRIES` = retries after the first run
  (default `5` → up to 6 attempts; stops at first pass). `0` disables (use for
  local flake debugging). Non-integer → `ci-test-shard.sh` / `ci_retry.py`
  exit `2`. Retries keep `-race`, tags, cwd, and `-count=1`; never `-count=5`
  (requires all runs to pass). Local review-sweep commands inherit `5`;
  the browser lane defaults to `1`.
- **Go shards (`ci-test-shard.sh` + `scripts/ci_go_retry.py`):** selective,
  top-level. Reruns only failed/unfinished top-level tests of each failing
  package (whole-package: `go test -json -count=1 -run '^Name$'`; batched: the
  compiled binary with `-test.run` via `go tool test2json -t -p <pkg>`).
  Selection is unchanged. Recovery requires an explicit `PASS` for that test
  plus a passing package result; `SKIP`, `[no tests to run]`, and subtest
  results never recover. Never retried (shard stays red):
  - build failures (`[build failed]`, `build-fail`) or any `DATA RACE`, in the
    original run or a retry;
  - a failing package with no identifiable failed/unfinished top-level test
    (e.g. `TestMain` failing after all tests passed);
  - an interrupted selection whose coverage cannot be proven. Never-started
    selected tests count as unfinished and must pass. Indexed shards use their
    exact regex; others use a `go test -list` / `-test.list` inventory; an
    unparsable pattern or empty inventory keeps the failure.
  Probe/non-test invocations (`-list`, `-bench`, `-fuzz`, `-c`, `-n`, `-h`,
  `-help`, `-args`, `-exec`) are not retried.
- **Other CI steps (`scripts/ci_retry.py run <label> -- <command>`):** reruns
  the whole command; first green wins. Covers prep `npm verify` and Python, lite
  Python and targeted `-race`, Desktop `npm test` / Python / `cargo test`, pages
  `node --test`, Tauri `npm test` and Electron smoke, and native Windows smoke in
  release/canary workflows. Go commands must carry `-json`; retry only while
  every failure is attributed to a test (never after build failure or
  `DATA RACE`), and green requires an explicit `PASS` for every earlier
  failed/unfinished top-level test. `ci_retry.py` / `ci_go_retry.py` set
  `WS_TEST_RETRY_ACTIVE=1` in children so retries never nest; do not pass it to
  a direct `ci-test-shard.sh` call. No retries inside Go-wrapped Node suites.
- **Deadlines:** one absolute cutoff; retries never extend a budget. Each job
  runs `ci_retry.py deadline --job-minutes <N>` and exports
  `WS_TEST_RETRY_DEADLINE` (Unix seconds) = earliest of originating
  `run_started_at + 30m`, optional `retry_deadline` input, and job start + `N`
  minutes (job clamp not forwarded in the `retry_deadline` output).
  `retry_deadline` inputs: `ws-mcp-ci.yml` (`workflow_dispatch`,
  `workflow_call`), `ws-canary.yml` (`workflow_dispatch`; forwards to CI and
  Tauri), `werkschaft-tauri-build.yml` (`workflow_call`); `ws-mcp-release.yml`
  forwards its own to Tauri. `ws-mcp-browser-ci.yml` `workflow_dispatch` has no
  `retry_deadline` input; its `prep` job derives the cutoff from originating
  `run_started_at + 30m` and passes `run_started_at` and `retry_deadline` to
  every leg (so queued legs do not restart the retry clock, and legs starting
  past the cutoff get one attempt only). Without input (PR/tag triggers) the
  cutoff derives from the originating run start. A supplied value can only
  shorten. Go shards
  also obey `WS_SHARD_DEADLINE_SEC` (`840` ordinary CI, `1500` hosted `browser`,
  `1320` `long`, `2400` review sweep) and the batch
  watchdog; earliest bound wins. Desktop (40m) and Tauri (50m) keep outer
  timeouts but retry only within the 30-minute window. The first attempt is not
  cut short; an attempt running at expiry is killed with its tree (exit `124`);
  no attempt starts after expiry. Locally (no `WS_TEST_RETRY_DEADLINE`)
  `ci_retry.py` allows 30 minutes and shards use only their shard deadline.
  Releases carry the cycle deadline from targeted preflight through manual
  dispatch (`ai-docs/ship/ws.md` § Pre-Final-Gate CI).
- **Flake summaries and logs:** recovered flakes stay visible; every retry log
  uploads even on success (`if: always()`); each attempt writes its own file.
  - Lines: `[ci-test-shard] retry <pkg> <Test> attempt=<n>/<max>`,
    `[ci-test-shard] recovered flake <pkg> <Test> attempts=<n> elapsed=<s>`
    (`attempts` includes the initial run) or `exhausted <pkg> <Test>`;
    `[ci-retry] <label>: PASS|recovered flake; attempts=<n>; elapsed=<s>` or
    `FAILED (exit=<code>)`.

  | Source | Location | Files | Artifact |
  |---|---|---|---|
  | Go shard | `WS_SHARD_LOG_DIR` (`$RUNNER_TEMP/ci-shard-logs` in CI; set locally to keep) | `packages.log`, `shard.log`, batch logs, `*-retry-*.log`, `*.events.log`, `retry-summary.log` | `ci-shard-logs-<os>-<shard>` (`ci-shard-logs/*.log`); `ws-mcp-browser-ci.yml` bundles these into `ws-mcp-ci-browser-<job-index>` |
  | Browser prep assets | `agents-plugin-tool/internal/{wsdashboard/assets,wspackage}/generated/` | generated frontend bundles and embedded workflow packages | `ws-mcp-browser-ci-generated-assets` (3-day retention) |
  | `ci_retry.py` | `$RUNNER_TEMP/ci-retry-logs/` (system temp if unset) | `<label>-<id>-attempt-<n>.log`, on success `<label>-<id>-summary.log` | `ws-mcp-ci-prep`, `ws-mcp-ci-test-<os>-<shard>`, `ws-mcp-ci-lite-<leg>`, `ws-mcp-ci-desktop-<os>`, `ws-mcp-ci-long-ubuntu`, `ws-mcp-ci-long-windows`, `ws-mcp-browser-ci-prep` (`prep`), `ws-mcp-ci-browser-<job-index>` (browser legs; also includes `ci-shard-logs/*.log`), and other workflows' equivalents |

- **Runner fixtures:** `scripts/test_ci_test_shard.py` and
  `scripts/test_ci_retry.py` run in lite via `ci_retry.py`;
  `internal/wsrsrc/ci_contract_test.go` and
  `internal/wsrsrc/ci_browser_contract_test.go` lock workflow wiring. Change
  scripts, workflows, fixtures, and this section together.

### Heavy `-race` runs and macOS TSan flakes

- **Default worker verification:** run targeted `go test -race -run
  '^<touched-tests>'` only when the change touches concurrency, locks, goroutine
  lifecycle, or shared mutable state. Pure docs, prompts, UI, and other
  non-concurrent changes do not require `-race`.
- **Full-package boundary:** unfiltered `go test -race` on heavy/mega packages
  (`internal/mcp`, `internal/wsagent`, `internal/wsinbox`,
  `internal/wsdashboard`) is not routine worker verification. Run it only when
  explicitly justified and approved by the lead, or during an explicit
  release-gate or opt-in soak run. Lead-approved Linux-compatible heavy runs may
  be offloaded to `wsl-build` where available.
- **Review and CI boundary:** normal review sweeps (`ci-test-shard.sh`) and
  default GHA CI shards do not run unfiltered `-race` on `internal/mcp` or
  `internal/wsinbox`. Targeted `-race -run` for concurrency-touching changes,
  plus lead-approved full runs for high-risk concurrency changes, is the intended
  safety boundary.
- **`-timeout 40m`:** `./internal/mcp/...` under `-race -count=1` exceeds Go's
  10m default (often 20m); `./internal/wsdashboard/...` can exceed 20m beside
  another `-race` suite. Use `-timeout 40m` only for approved heavy full-package
  `-race` runs (not a global default; the timing lane keeps `-timeout 15m`), one
  heavy package per `ws/exec.locked` call.
- **macOS TSan pre-exec fork flakes (`exit status 66` / `SIGSEGV` / pre-exec
  hang):** under heavy concurrent `-race` on macOS, forked `*.test` children
  spawning `git` may crash (TSan exit `66` or `SIGSEGV`;
  `~/Library/Logs/DiagnosticReports/*.test-*.ips`) or wedge (one goroutine in
  `syscall.forkExec` `readlen`, siblings in `exec.(*Cmd).awaitGoroutines`).
  Classify both as environmental load contention: rerun the test in isolation
  (`-race -count=2` and/or without `-race`) or the suite with `-parallel 8`.
  Never gate or skip tests to hide it.

### Host-neutral `exec.lock_profiles`

- Never hardcode machine-local profile names (e.g. `w5090`, `thinkpad`, host
  aliases) in tracked tickets, manuals, scripts, or verification commands.
- Write verification as `ws/exec.locked` without `profile`, or reference
  runtime profiles via `ws/config.get(key: "exec.lock_profiles")`.
- Machine-specific profile names and endpoints belong only in gitignored
  `*.local.md` files or machine-layer notes.

## Host and environment isolation

Tests MUST isolate `HOME`, `XDG_CONFIG_HOME`, `XDG_CACHE_HOME`, `XDG_DATA_HOME`,
provider/credential env vars, temp dirs (`TMPDIR`/`TEMP`/`TMP`), and
`WS_SHARD_LOG_DIR`, never reading or mutating real host state, `$HOME`
credentials, or caches shared across parallel shards or runs.

For sharded suites (`scripts/ci-test-shard.sh`), leave `WS_SHARD_LOG_DIR` unset
(each run allocates its own temp dir) or give each concurrent/repeated run a
distinct directory, so `discovery-*.log`, `shard.log`, `packages.log`,
`compilation-*.log`, and `batch-*.log` never collide.

## Tiered 2-vCPU contention stress

High-core hosts mask races and lock contention that 2-vCPU GitHub runners
expose. Stress locally with `GOMAXPROCS=2`:

- **Routine / changed tests:** for concurrency-touching changes, run targeted
  checks while iterating and at handoff:
  `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -run '^<touched-tests>' -count=5 <changed-pkgs>`.
  Keep routine handoff checks targeted; a small non-mega package may use a
  similarly bounded selector, but this is not an unfiltered full-package
  `-race -count=5` mandate for `mcp`, `wsagent`, `wsinbox`, or `wsdashboard`.
- **Lead-approved release preflight / opt-in soak:** before production CI, an
  explicitly approved full suite may run once (`-race -count=1`), followed by
  `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=5 ./internal/wsagent ./internal/wsmailbox ./internal/wsdashboard`,
  and verification of `WS_SHARD_LOG_DIR` isolation across sharded runs.

## Extracted timing tests

Paths relative to `agents-plugin-tool/`. Names are unchanged unless a timing
companion is listed. Every build expression requires `timing` (AST-checked,
independent of filenames).

| Original test | Timing file / build expression | Real-time reason / retained correctness |
|---|---|---|
| TestSendLatencyEvidenceFixture | internal/wsdashboard/send_latency_timing_test.go / !windows && timing | Paced wall/CPU/render sampling; render and file-op contracts stay in default HUD/composer tests. WS_SEND_LATENCY_EVIDENCE optionally retains profiles. |
| TestWebSocketStreamDropsASilentPeer | internal/wsdashboard/stream_ws_timing_test.go / timing | Real ping/read deadlines; TestWebSocketStreamSubscriptionsAndClose and TestWebSocketSinkConsumesPongAndCloses retain subscriptions, pong, cleanup. |
| TestExecHUDStopAndReadsThroughProductionPaths | internal/wsagent/exec_hud_timing_test.go / timing; TestExecHUDIdleControlThroughProductionPaths | Real 2.2s idle heartbeat; original keeps operation-count and stopped-state assertions. |
| TestHostedMailboxWaitWakesOnNamedMail | cmd/ws-mcp/daemon_proxy_timing_test.go / heavy && timing; TestHostedMailboxNamedMailWakeLatency | Send-to-final-frame latency; original heavy test keeps named delivery, outside-write refusal, nudge rejection. |
| TestResultWithContextEndsAWaitWhenTheContextEnds | internal/execjob/result_timing_test.go / timing; TestResultWithContextCancellationLatency | Cancel-to-return latency; original observes wait entry via Context.Done, cancels, joins, checks a running result. |
| TestCollectionSealsBeforeStartingItsTimeout | internal/wsagent/collection_timing_test.go / timing; TestCollectionTimeoutUsesRealSealedWindow | Real sealed timeout window; original uses Options.Now for exact deadline arithmetic and expiry/release; early-report enrollment stays default. |
| TestEphemeralPoolWarmTurnFasterThanColdRunOneShot | internal/wsagent/ephemeral_pool_timing_test.go / timing | Cold/warm latency ratio; TestEphemeralPoolModesPureOneShotAndBoundedRotation and TestEphemeralPool20ConsecutiveBoundedRotationNoNativeSessionFiles keep reuse/reset/isolation. |
| TestComposerExecConversionProbe | cmd/ws-mcp/composer_exec_timing_test.go / timing | Conversion/launch percentiles; TestComposerExecConvertsPastTheWindowAndMakesTheIDVisibleFirst keeps publication ordering. |
| TestComposerExecPerfProbe | internal/wsdashboard/composer_exec_timing_test.go / timing | Launch/ack/settle/sweep latency; TestComposerInteractivePathsTouchNoFiles keeps operation counts. |
| TestUserCommandPerfProbe | internal/wsdashboard/composer_usercmd_timing_test.go / timing | Registration/page/event latency; TestUserCommandInteractivePathsTouchNoStore keeps store-op correctness. |
| TestAuditSpanScanWork; TestAuditSpanScanStopsAtResponseCap | internal/wsdashboard/audit_spans_timing_test.go / timing | Amortized scan-cost ratios; TestAuditSpanScanAgreesWithRegexp, TestAuditEventSpanCapCountsVisibleSpans, TestAuditSpanScanScratchAllocation keep results/cap/allocation. auditScanTime moves with them. |
| TestCompanionLeadNudgeRealWindow | internal/wsdashboard/companion_lead_nudge_timing_test.go / timing | Production 350ms debounce; injected-window coalescing/cancellation tests stay default in companion_lead_nudge_test.go. |
| TestTerminalReapBoundsAStalledViewer | internal/wsdashboard/terminal_reap_timing_test.go / timing; TestTerminalReapStalledViewerDrainBudget | Real stall-window bounds; original keeps eventual disconnect and exactly one Stop. |
| TestTerminalRealHolderLastViewerLeavesAfterExit | internal/wsdashboard/terminal_reap_timing_test.go / timing; TestTerminalRealHolderLastViewerLeaveDrainBudget | Holder departure-to-reap budget; original keeps holder alive before departure and reaped after. |
| TestMCPRetriesPreDispatch503WithRetryAfterAndFailsFastOn401 | internal/werk/mcpclient_timing_test.go / timing; TestMCPRetryAfterDelayTiming | Real `Retry-After: 1` delay (`>= 900ms`); default test (`retries_positive_retry_after_to_success`) keeps attempt count and success via `runPositiveRetryAfterCall`. |

- The timing tag enables composer probes directly (no `WS_COMPOSER_PERF`).
  Existing short-mode/platform fixture limits still apply; timing commands run
  without `-short` and do not skip under `CI`.
- Count-based HUD routes, stream auth, burst coalescing, allocation tests, and
  mock-clock debounce/TTL/throttle/stall arithmetic stay ordinary tests even if
  they log durations. Fast-fail and cancellation watchdogs in legacy fixtures
  stay baselined Category B debt, not hidden behind `timing`.
- Overlay-driven terminal lifecycle instrumentation is owned by
  `scripts/measure-terminal-lifecycle.py`, separate from these assertions.
- No scheduled CI timing hook and no automatic timing compilation (accepted
  limitations).

## Browser tests

The opt-in `browser` tag gates Playwright `*_browser_test.go` and Node-client
tests in `internal/wsdashboard`, `internal/wswhiteboard`, `internal/mcp`, and
`cmd/ws-mcp`; default `go test` runs none. Pure-Node/VM suites run in
`npm run test:node` (inside `npm run verify`, executed in Ubuntu-only CI
`prep` per decision `(8559)`) with `WS_PLAYWRIGHT_MODULE` stripped and no
Chromium, rather than repeatedly via Go browser wrappers (196 duplicate
pure-Node wrappers retired). Surviving `//go:build browser` wrappers retain
Go-fixture, inline-JS `runNode`, and Playwright/Chromium suites (`*.browser.cjs`,
`*_browser_test.go`, `files-workspace-picker.test.cjs` via `files_browser_test.go`,
and the excluded browser-only `composer-bang.test.cjs` /
`dogfood-browser.test.cjs`). Target one from the module root:
`go test -tags browser ./internal/wsdashboard -run '^TestTicketMapGraphBrowser$'`
(add `heavy,browser` when also `heavy`). Fixtures isolating `HOME` need
`PLAYWRIGHT_BROWSERS_PATH`; export the absolute browser cache path if unset.

- **Resolution:** `wstestutil.RequirePlaywright(t)`
  (`internal/wstestutil/playwright.go`) checks `WS_PLAYWRIGHT_MODULE`, then
  `filepath.SplitList(os.Getenv("NODE_PATH"))` for `<dir>/playwright` with
  `package.json` or `index.js`. `RequirePlaywrightEnv(t, envNames...)` checks
  custom overrides (`CODE_BLOCK_PLAYWRIGHT_MODULE`,
  `WS_VIEWED_PERF_PLAYWRIGHT`) first. On success both `t.Setenv`
  `WS_PLAYWRIGHT_MODULE` (and `envNames[0]`) only when empty, leaving overrides
  such as `testdata/localhost-cookie.cjs` intact. Pass absolute override paths
  (relative values are kept verbatim).
- **Fail vs skip:** an explicitly set but missing/invalid path, a module load
  error, or a required Chromium launch error always `t.Fatalf`, regardless of
  `WS_ALLOW_PLAYWRIGHT_SKIP`. Unresolved Playwright fails unless
  `WS_ALLOW_PLAYWRIGHT_SKIP=1` (→ `t.Skip`). `ws-mcp-ci.yml` (`test`, `lite`,
  `long-ubuntu`, `long-windows`) sets it to `"1"`; `scripts/ci-test-shard.sh`
  exports `WS_ALLOW_PLAYWRIGHT_SKIP="${WS_ALLOW_PLAYWRIGHT_SKIP:-1}"` only when
  `CI` is truthy, so local runs fail loud. The independent
  `ws-mcp-browser-ci.yml` `browser` job sets `WS_ALLOW_PLAYWRIGHT_SKIP: "0"`
  explicitly and runs with Playwright and full Chromium. Mixed Node suites
  (`TestUserCommandClientSuites`) use `wstestutil.LookupPlaywright(t)`: same
  lookup/export/invalid-path failure, returns `("", false)` when unresolved so
  pure-Node VM cases still run.
- **Ordering:** never call `RequirePlaywright` / `RequirePlaywrightEnv` /
  `LookupPlaywright` under `t.Parallel()` (`t.Setenv` panics). Keep
  `testing.Short()` and opt-in gates (`WS_CAMERA_LEGACY_BUNDLE`,
  `WS_VRM0_SAMPLE`/`WS_VRM1_SAMPLE`, `WS_HIRE_CAPTURE_SHOTS`,
  `WS_SHADER_VISUAL_DIR`) before `RequirePlaywright(t)`. Resolve Playwright and
  `PLAYWRIGHT_BROWSERS_PATH` before overwriting `HOME` with `t.TempDir()` or
  starting cookie-wrapping fixtures (`registerLocalhostTestDaemon`).
  `WS_VIEWED_PERF_CHROMIUM` (`internal/wswhiteboard`) is optional: unset uses
  bundled Chromium; a non-absolute or missing path `t.Fatalf`s regardless of
  `WS_ALLOW_PLAYWRIGHT_SKIP`.
- **Guards:** new Node-spawning tests must require `browser`
  (`TestBrowserTagGuard`, `internal/wsdashboard/browser_tag_guard_test.go`).
  `TestPlaywrightResolutionGuard` (`internal/wstestutil/playwright_guard_test.go`)
  rejects any `*_test.go` function or closure (exempt: `internal/wstestutil/`,
  `browser_tag_guard_test.go`, `localhost_cookie_helper_test.go`) that reads
  `os.Getenv` of `WS_PLAYWRIGHT_MODULE`, `CODE_BLOCK_PLAYWRIGHT_MODULE`, or
  `WS_VIEWED_PERF_PLAYWRIGHT` and calls `Skip`/`Skipf`/`SkipNow`. JS-level
  `skip` gates are outside its reach. Full selectors include `browser` tests
  without `-short`, but the four CI jobs (`test`, `lite`, `long-ubuntu`,
  `long-windows`) set `WS_ALLOW_PLAYWRIGHT_SKIP=1` (skips when Playwright is
  missing), while `ws-mcp-browser-ci.yml` sets `WS_ALLOW_PLAYWRIGHT_SKIP: "0"`
  explicitly and the `browser` lane also forces `0`. `lite` passes `-short`,
  skipping `testing.Short()` guards
  (review-sweep `lite` also sets `WS_ALLOW_PLAYWRIGHT_SKIP=1`). See the skip
  summary under `## Commands and lanes`.

### Composite accumulation budget gate

`TestCompositeAccumulationBudgetBrowser` is the composite long-lived frontend
budget gate; contract and recalibration in
[frontend-authoring.md](frontend-authoring.md) section 7, frozen ceilings in
`internal/wsdashboard/testdata/composite-budget.json`. Run only when a ticket
verifies that budget, via `ws/exec.locked` with `exclusive: true`; pass the
calibration-host profile only if `ws/config.get(key: "exec.lock_profiles")`
names one, else omit `profile`. Never a hardcoded machine name.

```sh
WS_REQUIRE_BROWSER_GATE=1 WS_PLAYWRIGHT_MODULE=<playwright module dir> \
  go test -tags browser -count=1 -v -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser$' ./internal/wsdashboard
```

- `-timeout 25m`: a full run outlasts 10m; the browser subprocess clamps to the
  test deadline so partial reports still print.
- `-v`: keeps a busy-host `optedInFrameMsPerWindow` caveat visible on a passing
  run (frontend-authoring.md section 7).
- The `wsdashboard` `TestMain` scrubs `WS_*` vars not on its allowlist
  (`fixture_env_test.go`); add new gate controls there or they are ignored.
- `WS_REQUIRE_BROWSER_GATE=1` turns prerequisite skips (no
  `WS_PLAYWRIGHT_MODULE`, no `node`, `-short`) into failures. Single-test
  opt-in only, never a licence for unfiltered sweeps. CI skips it.
- Layout-duration ceilings are absolute: compare the printed current host with
  `calibration.host` before calling an overrun a regression.

### Routine per-ticket frontend verification (fast-verification first)

Routine frontend changes targeting `develop` (cheap rollback; owner dogfoods
live and supplies traces) use fast quantitative verification (~2–5 min):

1. `node frontend/build.mjs --install` and `npm run --prefix frontend verify`.
2. Package asset parity: `python3 scripts/generate-package-assets.py`.
3. Static contract gate: `go test ./internal/frontendcontract/...`.
4. Fast untagged Go tests (no `-tags browser`) and/or targeted unit/VM tests for
   the changed module.
5. Live-source peek/look gate ([live-ui-workflow.md](live-ui-workflow.md)) for
   visual or interactive changes.

- **No routine unfiltered browser sweeps:** never run unfiltered
  `go test -tags browser ./internal/wsdashboard` or `./internal/wswhiteboard`
  per ticket (45–60 min, known env-broken baseline tests, pool contention);
  the `browser` lane is a sweep step, not worker verification.
- **Targeted `-tags browser -run <specific>` is opt-in:** only when the ticket
  verifies a quantitative runtime/protocol/budget contract or reproduces a
  specific browser bug. Do not babysit unrelated flaky browser tests; list
  unrun broad suites under `omitted:`; never claim an unrun gate passed.
- **CI / review-sweep boundary:** per-ticket verification is separate from
  shard lanes. Change `scripts/ci-test-shard.sh` / `ci_contract_test.go` only
  together, in an explicit shard-contract task.

## JS/TS and Playwright test timeouts

JS/TS/Playwright tests use the zero-dependency helpers in
`internal/wstestutil/js/testwait.{cjs,mjs,d.mts}` (`waitBudgetMs`,
`suiteBudgetMs`, `waitMode`, `applyDefaultTimeouts`, `shortTimeoutMs`,
`waitUntil`). They honor `WS_TEST_WAIT_TIMEOUT` (Go duration or positive integer
ms) and Go's `CI` truthiness (`60_000` / `180_000` ms; `suiteBudgetMs`
`240_000` / `480_000` ms).

`TestJSTestwaitRatchet` (`internal/frontendcontract`; default Go CI and
`npm run verify`) rejects numeric timeout literals, local numeric constants,
and `CI ? A : B` ternaries in Playwright (`setDefaultTimeout`,
`setDefaultNavigationTimeout`, action/locator/expect `{ timeout }`),
`node:test` (`test`/`describe`/`it` `{ timeout }`), and child-process
(`spawnSync`/`execFileSync`/`execSync`/`execFile`/`exec` `{ timeout }`), plus
`page.waitForTimeout(...)` and `setTimeout(..., >0)` (`0`-delay yields, `vm`
CPU-loop `{ timeout }`, fake-clock `setTimeout` exempt). Allowed: inherited
defaults, sanctioned helpers, `// testwait:allow-negative <reason>` (with a
shared named constant, never a literal), and `// testwait:allow <reason>` for
real-timer-mechanism fixtures. Full helper API and scan surface:
[frontend-authoring.md](frontend-authoring.md).

## Repo static guards and pre-merge test selector

`devenv` pairs five automated static guards (running in default CI and local
full-suite lanes) with two standalone developer/sweep/release-gate scripts under
`agents-plugin-tool/scripts/` (excluded from blocking default CI and
full-suite).

### Automated guards (Guards 1–5)

1. **`TestRegexpCompileGuard` (`internal/wstestutil/regexp_guard_test.go`):**
   forbids `regexp.Compile`, `regexp.MustCompile`, `regexp.CompilePOSIX`, and
   `regexp.MustCompilePOSIX` inside non-`init()` production function bodies
   outside `internal/regexcache` (hoist literals to package-level `var`/`init()`
   or use `internal/regexcache.Compile`).
2. **`TestResourceCloseGuard` (`internal/wstestutil/resource_close_guard_test.go`):**
   AST check verifying `Close()` coverage on cleanup and error paths for
   production `*os.File` (`os.Open`, `os.Create`, `os.OpenFile`,
   `os.CreateTemp`) and `wsalarm.NewWatcher` acquisitions; narrow
   `// resource-close:allow <reason>` exemptions fail closed when unused or
   reasonless.
3. **`TestPrivfileGuard` (`internal/wstestutil/privfile_guard_test.go`):**
   forbids raw `0600`/`0o600` `os.WriteFile`, `os.OpenFile`, and `os.Chmod`
   calls in guarded Windows-buildable auth/secret files
   (`internal/wscred`, `internal/wshttpauth`, `internal/wssecret`,
   `internal/wsconvidx`, `internal/wsdashboard/access*.go`, and
   `internal/wsagent/agy_slots.go`, excluding `internal/wsprivfile/`,
   `internal/wscred/private_file.go`, and non-Windows build-constrained files)
   in favor of `wsprivfile.CreateExclusive` or `wscred.RestrictPrivateFile`.
4. **`TestClientScriptKeyGuard` (`internal/wsi18n/keys_test.go`):**
   rejects unallowlisted dynamic `js.*` key construction (`+`, `.concat()`,
   template interpolation) and literal `wsT`/`wsTn` calls not shipped by
   `isClientKey` or missing from `ClientTable(Default)` across `wsdashboard`,
   `wswhiteboard`, `mcp`, and `frontend/src`.
5. **`internal/wsdashboard/testdata/css-z-and-anchor.test.cjs`:**
   runs automatically in `npm run --prefix agents-plugin-tool/frontend verify`
   (via `frontend/test-node-suites.mjs`); enforces monotonic canonical `--z-*`
   ordering in `dashboard-shell.css`, `var(--z-*, N)` fallback parity, and
   `overflow-anchor: none` on pinned live-scroll containers while allowing
   explicit `ALLOWED_ANCHOR_AUTO` overrides (`.dgrid.{worktree,history,live} > .bcol`,
   `.rhist-list`, and `.rc-messages`).

### Standalone pre-merge test selector (Guard 6)

`agents-plugin-tool/scripts/select-affected-tests.py` maps changed files to
their enclosing Go packages plus 1-hop direct importers (`Imports`,
`TestImports`, `XTestImports`) via `go list -json ./...`, excluded from
blocking default CI/full-suite:

```bash
python3 agents-plugin-tool/scripts/select-affected-tests.py --base main
python3 agents-plugin-tool/scripts/select-affected-tests.py --range A..B --json
python3 agents-plugin-tool/scripts/select-affected-tests.py --files internal/foo/foo.go
python3 agents-plugin-tool/scripts/select-affected-tests.py --base main --run --test-args="-short -v"
```

- Flags: `--base`, `--range`, `--files`, `--files-from`, `--module-dir`,
  `--repo`, `--json`, `--run`, `--dry-run`, and `--test-args` (or trailing
  `-- <args>`).
- In git mode (`--base`/`--range`), missing `.git` metadata logs `SKIP:` to
  stderr and exits `0` cleanly (for partial remote syncs such as `wsl-build`);
  file mode (`--files`/`--files-from`) works without `.git`.
- Unit tests:

  ```bash
  python3 -m unittest discover -s agents-plugin-tool/scripts -p 'test_select_affected_tests.py'
  ```

### Compatibility diff guard (Guard 7)

`agents-plugin-tool/scripts/check-release-compat-diff.py` is a companion
standalone script (excluded from blocking default CI/full-suite) that inspects
compatibility-surface diffs against the latest `v*` release tag on `main`; see
`## Enforcement State` in [release-compatibility.md](release-compatibility.md).

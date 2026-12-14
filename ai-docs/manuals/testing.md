---
summary: Required before changing Go tests or support code - event-driven synchronization, CI-aware bounded waits, exact AST timer debt, and opt-in real-time measurements
---

# Testing

Use fixture events to establish ordering in Go tests. Loaded Ubuntu and Windows
runners exposed sleeps and short failure windows that asserted scheduler speed
instead of correctness. This manual applies to tests and test support under
`agents-plugin-tool/`; production timers retain their own contracts.

## Synchronization and measurement

- **Category B: correctness.** Keep completion, publication, cancellation,
  ordering and liveness assertions in the default or existing heavy suite.
  Wait for entered/released/completed events when the fixture exposes them.
  Otherwise use bounded condition polling with synchronized reads. Predicates
  must return promptly; a timeout cannot interrupt a blocked predicate.
- Give scheduling-sensitive waits a bounded helper budget rather than a
  hardcoded sub-second failure window. This applies to `time.NewTimer`,
  `time.Tick`, `time.AfterFunc`, `context.WithTimeout` and ticker loops as well
  as `Sleep`/`After`: changing the timer form does not establish ordering.
  Fake-clock tests of timer arithmetic can use small simulated durations.
- A negative assertion needs a known fixture state proving the competing work
  reached the relevant boundary. When an observation window is essential,
  record why that window observes the behavior and how cleanup completes.
  Merely launching a goroutine or seeing no callback before a timeout is not
  evidence that the callback was blocked.
- Release fixture locks before waiting for callbacks that need those locks.
  Register release/cancel cleanup before a wait can fail, then join spawned
  work before removing its stores or temporary directory.
- **Category C: real elapsed time.** An irreducible latency, SLA, stall,
  debounce or budget measurement belongs in a file whose build expression
  requires `timing`. Conjoin existing platform/heavy constraints, retain
  reusable fixtures in every lane using them, and retain a default correctness
  companion for mixed tests. Mockable timer logic stays in Category B.
- **Deliberate fixture blocking.** A child kept alive so cancellation must
  terminate it remains correctness coverage. Explain that purpose at the
  exact timer call; its long duration is not a test failure budget.

## Shared waits

`internal/wstestutil` is test-only in use and depends only on the standard
library. Its existing isolation guard prohibits production imports.

`Wait(t, condition, predicate)` evaluates the predicate immediately, then polls
every 10ms. The predicate returns readiness and a description of the current
state or error. `WaitFor` accepts an explicit maximum budget. The default is
5 seconds, multiplied by 3 when `CI` is nonempty except case-insensitive
`false` or `0`. Only the maximum budget scales; successful calls return
immediately and polling cadence stays unchanged.

All helpers clamp their deadline to 100ms before an available test deadline
to leave cleanup time. With no usable budget they fail before evaluating the
predicate or receiving a signal. Failures name the condition, effective budget,
CI scale and last observed state. Helpers start no goroutines and stop timers
on return or predicate panic.

Use `WaitSignal` to receive one `struct{}` signal or closure directly. Use
`Deadline(t, budget)` with a stopped timer when an existing select must keep
its value-receive or closed-channel semantics. These are positive waits;
they do not prove that later work cannot happen. Keep a useful condition name
and observed error rather than returning an unexplained boolean.

## AST ratchet and migration inventory

`TestTestwaitRatchet` runs in ordinary and `-short` tests. It finds the module
from its own source location, reads each on-disk `_test.go` source once and
parses each once per test process, independent of cwd, host OS and build tags.
VCS, dependency `vendor` and `node_modules` directories are excluded. The scan
has zero writes; its source reads and directory traversal are test startup I/O,
not an interactive runtime path. Support waits perform zero file operations.
Baseline and inventory files are tracked source (storage type 5).

The guard rejects raw `time.Sleep` calls and provably constant `time.After`
durations below one second. It recognizes named/aliased `time` imports; dot
imports are rejected. Constant evaluation uses only scanned test declarations,
including local/package arithmetic. Production declarations, variables and
conflicting platform test constants remain unresolved and appear in the
inventory. An `After` of at least one second passes this narrow syntax check;
it still needs the synchronization review above.

A parsed build expression exempts a source only when it logically requires
`timing`: `heavy && timing` qualifies, `heavy || timing` does not. A filename
ending in `_timing_test.go` alone provides no exemption. A same-line or
immediately preceding `// testwait:allow <reason>` exempts one adjacent raw
timer call. Empty reasons and unused markers fail. Give the fixture-specific
reason; a package-wide timer allowance would hide new races.

Exact legacy entries live in
`internal/wstestutil/testdata/testwait-baseline/*.tsv`. Each row records module
relative path, enclosing named function (including receiver for methods),
normalized call, occurrence index among identical calls, B/C/fixture category,
migration owner and rationale. New unmatched calls, duplicate entries and
unused entries fail. Remove the corresponding row when migrating or extracting
a call. Review added rows individually; the existing baseline is migration
debt, not permission to add similar waits. The non-`_test.go` helper
implementation needs no baseline entry.

Owners are `Phase 2` for priority-package synchronization/fixture debt,
`Phase 3` for identified elapsed-time extraction candidates, and
`outside-scope legacy` elsewhere. The last value keeps other packages ratcheted
without promising their migration in this bounded four-package sweep. Initial B
classification keeps coverage in correctness lanes until assertion-level
inspection establishes an irreducible C measurement. Phase 2 reviews the entire
remaining priority-package table, including calls outside this guard's syntax.

The separate `testdata/testwait-inventory/unresolved.tsv` records the initial
nonconstant `After` sites for review; it is an inventory snapshot, not an
exception list or a claim that these durations are safe. To inspect the current
complete package/function/call inventory, including long and unresolved waits:

```bash
env -u WS_MCP_NAMESPACE go test -count=1 -v -run '^TestTestwaitInventory$' ./internal/wstestutil
```

The initial exact violation baseline has 480 sites: wsagent 139, ws-mcp 42,
wsdashboard 148, execjob 22 and other packages 129. There are 20 unresolved
`After` sites. These counts describe the Phase 1 snapshot; the TSV entries and
current inventory command carry the individual sites as migration progresses.

## Priority migration worklist (Phase 1 snapshot)

These initial candidates identify the phase handoffs. Completed extractions and
current filenames are recorded under Extracted timing tests below.
Paths below are relative to `agents-plugin-tool/`.

| Phase | Family | Classification and retained assertion |
|---|---|---|
| 2 | `internal/wsagent/startup_publication_test.go`, `heartbeat_summary_lock_test.go` | B: publication and held-writer ordering; establish the competing operation's boundary before a negative assertion. |
| 2 | `cmd/ws-mcp/exec_ready_test.go`, `daemon_proxy*_test.go`, `tracker_watch_test.go` | B: tool-list/readiness/mail/revision propagation; retain callback results and connection cancellation. |
| 2 | `internal/wsdashboard/composer_exec_perf_test.go` | B: zero file operations after asynchronous settling; a performance filename does not make the assertion elapsed-time measurement. |
| 2 | `internal/execjob/hosted_hud_test.go`, `hosted_test.go`, `cancel_tree_test.go` | B: joined stop attempts, cancellation/drain and terminal-row ordering; keep child reaping and release-before-join cleanup. |
| 3 | `TestSendLatencyEvidenceFixture` in `internal/wsdashboard/send_latency_measure_test.go` | C: paced wall/CPU/render sampling; preserve its platform constraint. |
| 3 | `TestExecHUDStopAndReadsThroughProductionPaths` in `internal/wsagent/exec_hud_measure_test.go` | C candidate: split its real idle control from the default operation-count assertions. |
| 3 | `TestWebSocketStreamDropsASilentPeer` in `internal/wsdashboard/stream_ws_test.go` | C candidate: real keepalive/read-window behavior; preserve default subscription and cleanup correctness. |
| 3 | `TestHostedMailboxWaitWakesOnNamedMail`, `TestResultWithContextEndsAWaitWhenTheContextEnds` | Mixed tests: inspect the named-mail latency and cancellation-to-return measurements separately from default correctness, including the latter's `AfterFunc` outside guard coverage. |

## Commands and lanes

Run from `agents-plugin-tool/`. The review-sweep full suite runs these five
commands in order:

```bash
node frontend/build.mjs --install
npm run --prefix frontend verify
python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check
env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT CI_TEST_SHARD_PREPARED_ASSETS=1 bash scripts/ci-test-shard.sh verify
env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT CI_TEST_SHARD_PREPARED_ASSETS=1 WS_SHARD_DEADLINE_SEC=2400 bash scripts/ci-test-shard.sh lite all
```

Step 3 generates and checks the package assets once. `CI_TEST_SHARD_PREPARED_ASSETS=1`
then tells both shard runs to only confirm the assets exist instead of
regenerating them. Without it, each shard run repeats the generation and check. Run
the shard commands without that variable when you invoke them on their own.

Unset `WS_RSRC_DEV_CHECKOUT` prevents live dev-daemon override leakage into
golden/playbook tests; `WS_SHARD_DEADLINE_SEC=2400` gives aggregate `lite all`
enough budget beyond the 840s single-CI-shard default.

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

### Heavy `-race` runs and macOS TSan flakes

- **Heavy package `-race` timeout (`-timeout 40m`):** Under `-race -count=1`,
  `./internal/mcp/...` routinely exceeds Go's default 10m timeout (and often
  20m), and `./internal/wsdashboard/...` also exceeds 20m when sharing the host
  with another concurrent `-race` suite (observed >22m on 2026-12-14). Pass
  `-timeout 40m` only for these heavy full-package `-race` invocations (do not
  use it as a global default or replace the timing lane's `-timeout 15m`), and
  keep heavy packages split across separate `ws/exec.locked` invocations rather
  than chaining them.
- **macOS Go 1.26.2 TSan pre-exec fork flakes (`exit status 66` / `SIGSEGV`):**
  Under heavy concurrent `-race` load on macOS (observed on macOS 26.6.2 /
  Go 1.26.2, 2026-12-14), forked `*.test` children before `exec` (for tests
  spawning `git` subprocesses) can intermittently crash with ThreadSanitizer
  exit code `66` or `SIGSEGV` (crash reports in
  `~/Library/Logs/DiagnosticReports/*.test-*.ips`). When encountering exit-66
  or pre-exec `SIGSEGV` under parallel `-race` load, rerun the affected test
  in isolation (`-race -count=2` and/or without `-race`) to confirm whether it
  is environmental TSan load contention rather than a code regression.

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
Node-client tests in `internal/wsdashboard`. Default
`go test ./internal/wsdashboard` spawns no Node or Chromium. From the module
root, use `go test -tags browser ./internal/wsdashboard -run '^TestAuditRowsClient$'`
to target a specific browser test, or add `heavy,browser` when a targeted test
also requires `heavy`. Existing prerequisite skip guards, including an unset
`WS_PLAYWRIGHT_MODULE`, are unchanged.

New Node-spawning tests must require `browser`.
`TestBrowserTagGuard` in `internal/wsdashboard/browser_tag_guard_test.go`
enforces this for default-buildable files. CI and review-sweep shard lanes
include `browser` tests in both full and lite selectors (`scripts/ci-test-shard.sh`)
to preserve module-wide coverage.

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
  tests, heavy `w5090` contention).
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

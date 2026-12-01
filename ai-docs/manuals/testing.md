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

## Priority migration worklist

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

Run from `agents-plugin-tool/`. Prepare embedded inputs with
`node frontend/build.mjs --install` and
`python3 scripts/generate-package-assets.py` before module-wide verification.
Existing frontend verification is `npm run --prefix frontend verify`.

```bash
env -u WS_MCP_NAMESPACE -u CI go test -count=1 -short ./internal/wstestutil
env -u WS_MCP_NAMESPACE CI=1 go test -count=1 -short ./internal/wstestutil
env -u WS_MCP_NAMESPACE go test -short -race -count=1 ./internal/wstestutil
env -u WS_MCP_NAMESPACE bash scripts/ci-test-shard.sh verify
env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...
```

The default shard lanes exclude `timing`; bare selectors use `heavy`, while
lite uses untagged discovery and `-short` execution. The shard script controls
the same tags for discovery and execution and rejects caller `-tags` overrides.
Use direct Go commands for the opt-in measurement lane after Phase 3 extraction:

```bash
env -u WS_MCP_NAMESPACE go test -tags timing -count=1 -timeout 15m ./internal/wsagent ./cmd/ws-mcp ./internal/wsdashboard ./internal/execjob
env -u WS_MCP_NAMESPACE go test -tags 'heavy,timing' -count=1 -timeout 15m ./internal/wsagent ./cmd/ws-mcp ./internal/wsdashboard ./internal/execjob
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

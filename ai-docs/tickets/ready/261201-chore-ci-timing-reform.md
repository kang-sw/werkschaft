---
title: "3계층 CI 타이밍 개편: 테스트 매뉴얼·공용 대기 헬퍼·AST 정적 가드레일"
related:
  261130-feat-test-suite-lite-heavy-split: landed lite/heavy selection and release job contract
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b14f4d29eb508cf4
sage-review-completeness-reviewed: b14f4d29eb508cf4
---

# Three-Layer CI Timing Reform

## Background

Loaded Ubuntu and Windows CI runners expose tests that confuse scheduler speed
with correctness: short sleeps, narrow observation windows, and polling fixtures
can race or deadlock even when the underlying behavior is correct. The owner
reported Release 0.54.2 CI Run #4 flakes and a prior read-only inventory of 158
`time.Sleep` and 157 `time.After` occurrences across `internal/wsagent` and
`cmd/ws-mcp`. Those are historical audit inputs, not a current baseline or proof
that every occurrence is defective. Recount and classify current sites during
implementation, including `internal/wsdashboard` and `internal/execjob`.

The owner approved option `(2026)=a` on 2026-12-01 at 21:55 KST: a testing
manual, shared CI-scaled synchronization helpers and an AST ratchet first;
deterministic fixture remediation second; a separate timing-tag lane for pure
wall-clock assertions third. This ticket captures implementation only; its
authoring and promotion do not implement any of those changes.

## Decisions

- (2026) Owner-confirmed: implement all three layers below. Compatibility is
  **T0 transparent**: test, CI and repository documentation infrastructure only;
  no wire, protocol, production storage or product behavior changes. There is
  no new persisted runtime field or old/new reader/writer surface to migrate.
  Rejected: globally increasing arbitrary sleeps, suppressing flaky assertions,
  or moving concurrency correctness coverage out of the default suite.
- (2027) Technical, settled under the owner's ticket-settlement autonomy:
  extend `agents-plugin-tool/internal/wstestutil/` with wait helpers rather
  than introducing `wstestwait` or a second `testutil` package. The existing
  package already owns shared Windows-safe test support and forbids production
  imports. Rejected: a duplicate utility package with overlapping ownership.
- (2028) Technical: bounded waits use a 5-second default, scaled by 3 when
  `CI` is nonempty except case-insensitive `false` or `0`; local default scale
  is 1. Clamp helper deadlines below an available `testing.T.Deadline` with a
  cleanup reserve, fail immediately if no usable budget remains, and evaluate
  a poll predicate immediately before using a modest 10ms tick. Scale maximum
  budgets, not successful-path latency or production timers. Rejected: fixed
  sub-second test failure windows and multiplying every sleep. These values
  are initial engineering defaults, not product SLAs.
- (2029) Technical: add the AST guardrail to the existing `internal/wstestutil`
  test package so untagged normal and lite CI execute it automatically. Resolve
  the module root from the test source location, scan on-disk `_test.go` source
  regardless of host platform or heavy/long build tags, and parse once per file.
  Reject raw `time.Sleep` calls and `time.After` calls with a provably constant
  duration below one second. Resolve normal and aliased `time` imports and
  local/package constant duration expressions available in the scanned test
  sources as narrowed by (2036); a dot import of `time` is itself
  rejected. Nonconstant `time.After` durations are reported in the migration
  inventory for review, not silently classified as proven safe. Rejected:
  grep as enforcement, platform-only file discovery, or type-checking the
  entire repository for a fast syntax guard.
- (2030) Technical: legacy exceptions are exact call sites keyed by module
  relative path, enclosing named function, normalized call expression and
  occurrence index for identical calls. Include rationale and migration owner
  phase (or the outside-scope legacy value in (2033)); fail unused entries and
  new unmatched violations. No file/package
  wildcards or count-only budgets. A same-line or immediately preceding
  `// testwait:allow <reason>` exempts one call; an empty reason is invalid.
  The shared polling implementation lives in non-test support source outside
  this scan; raw timer calls in its `_test.go` fixtures need the same precise
  exemption rationale as other tests. A source file is timing-exempt only when its parsed build
  constraint logically requires the `timing` tag (for example `heavy && timing`,
  never `heavy || timing`). Rejected: blanket exemptions that admit new calls.
- (2031) Technical: Category B is synchronization, completion or liveness
  correctness; keep it in the default or existing heavy suite with channels,
  callbacks or helper condition waits. Category C is an irreducible measurement
  of real elapsed SLA, stall, debounce or budget behavior; extract only those
  tests into `*_timing_test.go` files requiring `timing`. Preserve existing
  platform/heavy constraints by conjunction and keep reusable fixtures visible
  in every lane using them. Rejected: tagging whole mixed files or treating
  every timeout-named test as a performance test.
- (2032) Technical: document local timing commands only in this change;
  a scheduled or manual workflow hook is optional owner-approved scope and is
  deliberately deferred. Keep current required CI job names, heavy/lite/long
  coverage and release skip rules intact; the default workflow must continue
  excluding `timing`. Rejected: adding a skipped job that the release verifier
  rejects, or imposing timing tests on every PR. Update workflow comments only
  if needed to explain default coverage; do not add a new release gate.
- (2033) Technical, auto-confirmed from autonomous design finding: use
  `outside-scope legacy` as the migration-owner value for baseline sites outside
  the four priority packages. Record the reason in the manual and baseline;
  these entries remain exact and ratcheted. Rejected: assigning them to a phase
  that does not migrate them or expanding this ticket to all-module cleanup.
- (2034) Announced consequence of (2026)'s optional CI hook and (2032)'s
  manual-only lane: timing files have no automatic CI compile/type check.
  Record this accepted limitation and require the documented timing commands
  in Phase 3 verification. Rejected: silently claiming automatic validation or
  adding a CI check to the settled documentation-only lane.
- (2035) Technical, auto-confirmed from autonomous design finding: the manual's
  synchronization rule covers scheduling-sensitive windows expressed through
  `time.NewTimer`, `time.Tick`, `time.AfterFunc`, `context.WithTimeout` and
  ticker loops as well as `Sleep`/`After`. Reject timer-form-only rewrites.
  Rejected: treating the guard's deliberately narrow syntax coverage as the
  full testing rule; extending the guard beyond its two timer forms is deferred.
- (2036) Technical, auto-confirmed from autonomous design finding: evaluate
  constants from scanned test sources only. Non-test declarations and
  conflicting values across platform-specific test files are unresolved and
  follow (2029)'s nonconstant inventory path. Rejected: reading production
  package files or guessing one platform value, which expands the read budget
  or misclassifies another host's timeout.
- (2037) Announced consequence of (2027)'s importable helper and the test-only
  scan: do not create an exception for the helper's non-`_test.go` implementation.
  Rejected: a baseline entry that the stale-entry rule would immediately reject.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Implementation changes are limited to `AGENTS.md`,
  `ai-docs/manuals/testing.md`, Go test/support files in `agents-plugin-tool/`,
  and test-lane documentation/configuration in
  `.github/workflows/ws-mcp-ci.yml` and
  `agents-plugin-tool/scripts/ci-test-shard.sh` where required. New helper
  `.go` code must remain test-only in use; production imports are prohibited.
  Preserve production APIs, lock order, timer defaults and runtime semantics.
- `AGENTS.md` requires reading the matching implementation manuals:
  `ai-docs/manuals/shipped-surface-boundary.md` for `agents-plugin-tool/`,
  `ai-docs/manuals/performance.md` for `agents-plugin-tool/`, and
  `ai-docs/manuals/release-compatibility.md` for `agents-plugin-tool/internal/`.
  If scoped implementation reaches `internal/mcp/`, also read
  `ai-docs/manuals/ws-mcp.md`; if it reaches convention source, read
  `ai-docs/manuals/skill-authoring.md`. No frontend assets or shipped playbook
  changes are planned.
- Before authoring the testing manual and its `AGENTS.md` registration, read
  `ai-docs/manuals/skill-authoring.md` and apply its invariant checklist to new
  rules. Keep this repository's testing rules local; do not embed them in
  downstream playbooks. Add one one-line `summary:` frontmatter value and a
  single Implementation Conventions row covering `agents-plugin-tool/`.
  Commit `b5a3144d2` already injects a checkout-local `# Manuals` index once
  per child instruction build, listing flat Markdown paths and available
  one-line summaries (no bodies; .local.md summaries are suppressed); use
  that existing mechanism rather than changing spawn prompts
  (agents-plugin-tool/internal/wsagent/runner_instructions.go#L48-L63;
  agents-plugin-tool/internal/wsdoc/manuals.go#L23-L30;
  agents-plugin-tool/internal/wsagent/agent_manuals_test.go#L35-L57).
- Storage type: tracked source/documentation, not runtime persistence. The
  guardrail performs one bounded read per test source and no writes; baseline
  changes are reviewed source changes. Wait helpers introduce no filesystem I/O.
  Constant resolution does not add reads of non-test source files.
- The manual timing lane is not compiled automatically in CI. Later API changes
  can break it until its documented command runs; Phase 3 must report this
  limitation explicitly rather than imply that the default CI checks it.
- No new dependency ticket blocks Phase 1. No approved visual reference applies.
- Out of scope: production deadlock repairs, release policy redesign, migration
  of all historical tests outside the four priority packages, and exhaustive
  removal of every raw timer in one pass. If evidence identifies a production
  defect, report it without masking it through test timeout inflation.

## Prior Art

- `agents-plugin-tool/internal/wstestutil/wstestutil.go`: canonical temp paths
  and teardown ordering for Windows via `CanonicalTempDir`, `CanonicalPath`
  and `CloseBeforeTempDir`; use this package's `testing.TB` style
  (agents-plugin-tool/internal/wstestutil/wstestutil.go). Its existing
  `TestWSTestUtilIsolationAndStdlibOnlyImports` prohibits production imports
  and module dependencies in support code, and `TestWindowsTestStaticGuards`
  supplies an AST-walk precedent; its `findModuleRoot` starts from cwd, so
  source-location discovery remains new work
  (agents-plugin-tool/internal/wstestutil/wstestutil_test.go#L125-L247).
- `agents-plugin-tool/scripts/ci-test-shard.sh`: bare selectors use
  `-tags=heavy`, lite uses untagged discovery and `-short` execution, and
  long selects `internal/wsledger` and `internal/wstrackerhost`.
  `select_pkg_test_names` and `verify_shards` share the execution lane tags;
  caller `-tags` overrides are rejected, so timing commands must use direct
  `go test` (agents-plugin-tool/scripts/ci-test-shard.sh#L146-L155;
  agents-plugin-tool/scripts/ci-test-shard.sh#L368-L393). Release verification
  requires lite and all heavy matrix jobs to succeed and permits skips only
  for the two named long legs when not requested (ai-docs/ship/ws.md#L295-L302).
- `.github/workflows/ws-mcp-ci.yml`: Ubuntu/Windows package shards, lite race
  smoke tests, and opt-in long jobs; release validation expects their job set.
- Find candidate sites with
  `rg -n 'time\.(Sleep|After)\(' agents-plugin-tool/{internal/wsagent,cmd/ws-mcp,internal/wsdashboard,internal/execjob} -g '*_test.go'`.

## Prior Decisions

- 261130-feat-test-suite-lite-heavy-split (completed 2026-11-30): bare selectors
  inject `heavy`, lite stays untagged, and release CI retains its named long-job
  skip exceptions — bearing: constrains. This ticket adds an explicit opt-in
  timing category while retaining correctness and existing heavy/long coverage;
  it does not change browser provisioning or release job policy.
- 261130-feat-test-suite-lite-heavy-split (2026-11-30, Result (0d7ef4a45)): "Lite keeps the existing fast paths and uses an unconditional Ubuntu job with targeted race checks." — bearing: constrains
- 12b0c7a37 (2026-11-23, commit): "Test 1 root cause verified by reading; test 2 inferred (CI-only)." — bearing: supports
- 3ea9f8e9d (2026-11-16, commit): "holder reattach test waits with a bounded deadline for async detach bookkeeping; literal timing tests share the amortized best-of-7 helper." — bearing: supports
- d5a9797eb (2026-11-16, commit): "neither workflow nor shard script provisions Playwright or sets WS_PLAYWRIGHT_MODULE." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | AGENTS.md, ai-docs/manuals/testing.md, agents-plugin-tool/internal/wstestutil/, tests in four priority packages, optional CI/script documentation |
| scope.surface | cross-module | shared test support consumed by wsagent, ws-mcp, wsdashboard and execjob; no production interface change |
| scope.new_public_symbol | yes | new exported wait helpers are needed by sibling test packages; exact names remain implementation choices |
| scope.new_type_contract | unknown | helper API and injectable timer seam signatures are not specified |
| scope.test_surface | new-files | Phase 1 helper/AST fixtures and Phase 3 *_timing_test.go extraction; existing priority test files also change |
| complexity.reuse_points | confirmed | CanonicalTempDir, CloseBeforeTempDir and existing AST guards in agents-plugin-tool/internal/wstestutil/; select_pkg_test_names and verify_shards in agents-plugin-tool/scripts/ci-test-shard.sh |
| complexity.side_effect_risk | moderate | build constraints and ratchet exceptions can hide coverage; test helpers must preserve cleanup and synchronization |
| risk.correctness | high | constant evaluation, logical timing-tag implication and exact-site ratcheting can misclassify violations or correctness tests |
| risk.fit | moderate | extends existing test utility and AST mechanisms; timer seam and new manual must fit existing conventions |
| risk.test | high | loaded Windows/Ubuntu behavior cannot be established by local passes; extraction requires inventory and race verification |
| risk.security_or_contract | moderate | release selection and required job contracts must survive timing extraction; no runtime wire or storage changes |

## Phases

### Phase 1: Establish the manual, shared wait contract and AST ratchet

Write `ai-docs/manuals/testing.md` and register it as specified above. Codify
event-driven synchronization first, bounded helper polling when events are
unavailable, no hardcoded sub-second failure windows in scheduling-sensitive
unit tests, and `//go:build timing` for pure elapsed-time assertions. Document
exception syntax, baseline maintenance and the Category B/C classification.
Include (2033)'s outside-scope legacy owner value and (2035)'s rule for all
timer forms; guard coverage is a subset of the manual's testing rules.

Extend `internal/wstestutil` with CI-aware deadline and polling helpers using
the settled behavior. Provide descriptive failures with the awaited condition,
effective budget, CI scale and last observed state/error. Use `t.Helper`,
stop timers and avoid goroutine leaks; predicates must use synchronized reads
and must not block indefinitely. Never hold a mutex while awaiting a callback
that must acquire it. The helper may expose small composable APIs rather than
forcing all channels through polling; preserve channel assertions' semantics.

Implement the fast AST guardrail and record an explicit current legacy baseline
so Phase 1 stays green without mass migration. Inventory by package/function,
classify sites B/C or justified fixture behavior, and identify the mandatory
Phase 2/3 worklist. Baseline entries are migration debt, not approval to add
similar new calls. Diagnostics name the file, line, enclosing test/helper,
offending expression and accepted remediation.

Verify helper success, bounded timeout diagnostics, CI parsing/scaling and
deadline clamping without fragile real elapsed thresholds (use an injectable
clock/timer seam where needed). Guard fixtures must cover aliases, constant
arithmetic, sub-second vs >=1s `After`, baseline duplicate counts and stale
entries, invalid/valid markers, platform-tagged source, and timing build
expressions. Cover unresolved non-test constants and conflicting platform
constants following the inventory path, and ensure no helper implementation
exception is required. Verify a newly inserted violation fails while existing baseline
passes, and `go test -short ./internal/wstestutil` runs the guard.

Deferred to Phase 2: fixture migration. Deferred to Phase 3: timing extraction.

### Result (097f4b55b) - 2026-12-01

Phase 1 adds the testing manual and one package-wide Implementation Conventions
row, CI-aware Deadline/Wait/WaitFor/WaitSignal support, fake-clock helper tests,
and an untagged AST ratchet with alias, constant, platform, build-expression,
marker and exact-occurrence fixtures. Production APIs, timers and storage are
unchanged (T0). The manual-summary discovery mechanism remains unchanged.

The scan reads/parses each of 1,850 on-disk test sources once per test process
from its source location; baseline data is embedded source. Scanning writes
nothing and shared waits add zero filesystem operations. Source/baseline data
uses storage type 5. The compiled guard also passes when launched from the
repository root outside the Go module.

Exact legacy debt remains 480 sites (before/after equal in this establishment
phase): wsagent 139, ws-mcp 42, wsdashboard 148, execjob 22, other packages 129.
Rows carry path/function/call/occurrence/category/owner/rationale: 465 B, three
C candidates and 12 deliberate fixture blockers. Twenty unresolved After
sites are a separate review snapshot, not exemptions. Full current inventory:
`env -u WS_MCP_NAMESPACE go test -count=1 -v -run '^TestTestwaitInventory$'
./internal/wstestutil`. No helper implementation baseline entry is required.
The manual carries the mandatory Phase 2 families and Phase 3 candidates;
initial B debt keeps correctness in existing lanes pending deeper inspection.

Verification from agents-plugin-tool (all Go invocations unset
WS_MCP_NAMESPACE and use uncached test counts):

- CI unset: go test -count=1 ./internal/wstestutil ./internal/wsdoc; pass.
- CI unset and CI=1: go test -count=1 -short ./internal/wstestutil; pass.
- CI=1: go test -tags heavy -count=1 ./internal/wstestutil; pass.
- CI=1: go test -short -race -count=1 ./internal/wstestutil; pass.
- GOOS=windows go vet ./...; pass (compilation/static analysis, not Windows execution).
- go test -count=1 -run '^TestAgentChildManualsUseCheckout$' ./internal/wsagent; pass.
- Existing frontend/package preparation and npm run --prefix frontend verify;
  pass, 165 frontend tests.
- Guard fixtures insert a new and duplicate violation and assert rejection;
  unused/duplicate baseline entries and invalid markers also fail as expected.
- LF, <40,960-byte file limits/no oversized growth, zero CSS :has additions,
  and zero files under retired agents-plugin/; pass.

Shard verification passed for both full and lite: 59 packages total, zero
gaps/duplicates across package and test shard partitions. One-pass independent lite review by id:whyanvilbatboygiven found zero Critical
or Important issues. Its complete report is
`/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/4266999e-01-findings.md`.
Minor recorded per lite policy: WaitSignal has success/exhausted-budget coverage
but no direct unit test of its timer-expiry branch. The reviewer performed
source inspection; read-only execution policy prevented it rerunning Go tests.
Caller verification above includes the subsequently completed shard check.

Decisions: use a 100ms cleanup reserve; provide composable positive event and
predicate waits; split the exact baseline into bounded TSV source files.
Documentation remains checkout-local, with no shipped prompt or inventory
changes. A daemon restart interrupted initial work; drafts were restored and
recovery storage removed before verified implementation was committed.

Omitted/deferred: Phases 2 and 3, timing extraction/mappings and new timing-lane
CI hooks. No automatic timing-file compilation exists; manual Phase 3 commands
are documented. No loaded Ubuntu/Windows execution or release gate is claimed.
The ticket remains in ready/ for the later phases, without merge or push.

### Phase 2: Remove high-risk synchronization races and deadlock patterns

Depends on Phase 1's completed helper and ratchet. Migrate Category B sites in
all four priority packages: `internal/wsagent`, `cmd/ws-mcp`,
`internal/wsdashboard` and `internal/execjob`. At minimum cover startup
publication/held-writer fixtures, command readiness/proxy or mailbox readiness,
dashboard asynchronous state propagation, and hosted execution join/cancel/drain
fixtures. Seed searches (relative to `agents-plugin-tool/`) include
`internal/wsagent/startup_publication_test.go` (publication sleep) and
`internal/wsagent/heartbeat_summary_lock_test.go` (held-writer observation),
`cmd/ws-mcp/exec_ready_test.go`, `cmd/ws-mcp/daemon_proxy*_test.go` and
`cmd/ws-mcp/tracker_watch_test.go` (readiness/notification waits),
`internal/wsdashboard/composer_exec_perf_test.go`
(`TestComposerInteractivePathsTouchNoFiles` waits 120ms for settle ticks,
lines 106–114), and `internal/execjob/hosted_hud_test.go`,
`internal/execjob/hosted_test.go` and `internal/execjob/cancel_tree_test.go`
(join/cancel fixtures, including deliberate 60s child blocking); inspect
actual assertions before choosing mechanisms (the named source files).

Replace scheduler sleeps with explicit entered/released/completed events, and
condition loops with bounded helper waits where callbacks are unavailable.
Fix test fixture lock inversion, cancellation and goroutine cleanup while
preserving the bug-catching assertion. A timeout alone is not proof that work
did not happen: negative assertions require a known fixture state or an
explicitly justified observation-window exception. Preserve child-process
fixtures whose deliberate blocking is the behavior under test, with precise
exemption rationale. Remove the corresponding baseline entries together.

Completion requires at least one concrete migrated high-risk fixture family
per priority package and a reviewed table of every remaining site in those
packages, with reason and Category C handoff or narrowly justified legacy debt.
This bounded sweep does not promise all-module timer eradication.

Verify each changed test family repeatedly with `CI=1`, `-count=20` and a
suitable package timeout; run targeted race checks where supported. Keep normal
and existing heavy-tag tests selectable. Record before/after ratchet counts per
package and demonstrate cleanup completes under cancellation and blocked
callbacks. Do not assert that a local pass reproduces loaded Windows CI.

### Phase 3: Separate irreducible wall-clock tests from correctness coverage

Depends on Phase 2's classified remainder. Review pure timing assertions in
the four packages, especially wall-clock latency/performance checks and real
stall/debounce windows. For every extracted test record the original test
name, new file/build expression, why real time is essential and its retained
default correctness companion (or why none is applicable). Keep mockable timer
logic and synchronization correctness in default tests. Remove migrated raw
timer sites from the legacy baseline; timing files are checked by build
constraint, not filename alone.

Document runnable commands from `agents-plugin-tool/` after the repository's
normal asset/frontend preparation: `go test -tags timing -count=1 -timeout 15m
./internal/wsagent ./cmd/ws-mcp ./internal/wsdashboard ./internal/execjob` and
the `-tags 'heavy,timing'` equivalent for heavy fixtures. Explain that `-tags
timing` adds timing tests to ordinary tests; it is not a timing-only filter.
The CI hook is deferred under (2032). Preserve default shard discovery and
execution without `timing` and verify both use the same tag set.

Verify default, heavy and timing inventories with `go test -list` and a test
name mapping so no correctness test disappears and every extracted test is
reachable with its combined constraints. Run the timing commands on a supported
host and record Ubuntu/Windows CI evidence when available. Timing failures
must remain visible in the opt-in command rather than being skipped on CI.
Record the absence of automatic timing-lane compilation as the explicit
limitation in (2034); the manual command is the verification path for this phase.

## Verification

- Each phase leaves the AST guardrail green, with exact exceptions shrinking
  during migration and extraction. Run guard/helper tests both with `CI` unset
  and `CI=1` and do not depend on previously cached results.
- From `agents-plugin-tool/`, run the changed packages' applicable normal,
  heavy and short suites, and `bash scripts/ci-test-shard.sh verify` after
  preparation. Run affected Ubuntu/Windows shard commands when the environment
  is available; report platform limits explicitly. Existing long/lite coverage
  stays intact. Avoid claiming a release gate pass from local-only evidence.
- Verify manual frontmatter/registration and the existing manual-summary
  discovery contract; no agent inventory or prompt changes are needed.
- Record each phase's `### Result` with commands/outcomes, residual baseline
  counts, extracted test mapping and remaining limitations. No Result is
  written during ticket authoring.

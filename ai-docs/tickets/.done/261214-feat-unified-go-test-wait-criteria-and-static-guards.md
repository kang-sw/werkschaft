---
title: "Go 테스트 대기·타임아웃 글로벌 통일, AST 전면 래칫, OS·CI 패리티 정적 가드 및 신규 테스트 강제 지침"
parent: 261214-epic-unified-ci-test-criteria-and-wait-ratchet
related:
  261201-chore-ci-timing-reform: predecessor introducing wstestutil wait helpers and initial TestTestwaitRatchet
  261214-bug-v0558-ci-test-parity-and-windows-shards: recent v0.55.8 CI fixes motivating OS/CI-parity static guards
  261210-epic-test-nondeterminism-elimination: sibling epic for non-wait nondeterminism
  261214-refactor-hot-package-test-wait-migration: sibling child blocked-by this ticket; owns hot-package baseline rows per (3959)
  261214-feat-js-ts-playwright-unified-test-timeout-and-guard: sibling child blocked-by this ticket; automates the (3961) frontend rule
  261214-refactor-legacy-go-testwait-baseline-burndown: sibling child blocked-by this ticket; owns remaining baseline rows per (3959)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f07e3cd706e9f3f3
sage-review-completeness-reviewed: f07e3cd706e9f3f3
completed: 2026-12-14
---

# Unified Go Test Wait Criteria, Full AST Ratchet, OS/CI-Parity Guards, and Mandatory New-Test Guidelines

## Background

A forensic audit of `v0.55.7..develop` (`42a42e571a..f5c40fa032`) found 18 CI test failures split 50/50 between 9 newly added tests (2026-12-12..14) and 9 pre-existing tests (2026-11-19..12-10). Even though `internal/wstestutil` already has `2,593` call sites (`WaitSignal` 1,518, `Wait` 696, `Deadline` 350, `WaitFor` 29), flakes kept recurring for four concrete reasons:

1. **Short, arbitrary per-call timeouts:** `defaultWaitBudget` in `internal/wstestutil/wait.go` is `5s` locally (`15s` on `CI`), and `WaitFor(t, budget, ...)` / `Deadline(t, budget)` accept arbitrary `1s`/`3s`/`5s`/`10s`/`20s` caller budgets. On contended Windows CI runners, causally sound tests (such as `waitCompanionUntil`'s unscaled 5s wait) routinely cross 5s–15s without being deadlocked.
2. **Wide AST blind spots in `TestTestwaitRatchet`:** `internal/wstestutil/testwait_scan_test.go` only flags `time.Sleep` and constant `<1s` `time.After`, silently allowing an estimated `~626` bypassing timer sites (forensic-audit estimates; the implementation's regenerated baseline snapshot is authoritative) (`356` `time.After(>=1s/non-const)`, `121` `time.Now().Add` deadline loops, `96` non-browser `context.WithTimeout`, `32` raw `time.NewTimer`, `15` `time.NewTicker`, `6` `time.AfterFunc`), plus arbitrary-budget `WaitFor`/`Deadline` calls.
3. **CI shard/batch timeout mismatch:** `scripts/ci-test-shard.sh` runs batched test binaries with `-timeout 6m` (batch watchdog `7m`) and `.github/workflows/ws-mcp-ci.yml` runs the targeted `-short -race` step "Race-check in-memory routing and serialization" with `-timeout 5m`, while `wstestutil` reserves only `100ms` before `t.Deadline()` and emits no periodic stall diagnostics.
4. **Non-timer OS/CI-parity hazards:** 6 of the 9 newly added flakes were OS/CI-parity assumptions (`0o600` mode checks on Windows, raw `runtime.GOROOT()` under `-trimpath`, direct `node_modules`/`esbuild` requirements in default Go tests, unsorted `ReadDir`, Windows tar separators, and zero-wait immediate state reads). `TestWindowsTestStaticGuards` exists in `internal/wstestutil/wstestutil_test.go` but does not yet guard those hazards.

Because parallel implementation across worktrees is expanding rapidly, this ticket lands **first** as a narrow-footprint, high-leverage Day-1 fence (touching test infra, CI config, baseline TSV snapshots, manuals, and a repo worker note — without massive cross-package test rewrites) so every new test written by parallel workers immediately adopts the unified infrastructure and cannot create another migration wave.

## Decisions

- **(3950) Unified Local vs Remote(CI) global positive-wait timeout & CI runner alignment:**
  - Replace the `5s`/`15s` default budget in `internal/wstestutil/wait.go` with separated global budgets:
    - **Local default** (`CI` unset, empty, `"0"`, or `"false"` case-insensitively): **`1m` (`60s`)**
    - **Remote / CI default** (`CI` any other non-empty value): **`3m` (`180s`)**
    - **Override env var:** `WS_TEST_WAIT_TIMEOUT` (parsed via `time.ParseDuration`; non-empty invalid or `<= 0` values fail the test immediately via `t.Fatalf` rather than silently falling back).
  - **Deadline clamping:** clamp effective positive wait budget to `remaining - 5s` whenever `t.Deadline()` has `> 5s` remaining (when `<= 5s` remains, keep a safe positive reserve such as `min(100ms, remaining/4)` so tight subtests still fail cleanly via `t.Fatalf` instead of panicking or getting killed mid-batch by Go's `-test.timeout`).
  - **Periodic stall diagnostics:** while a positive wait (`Wait`, `WaitSignal`, `WaitContext`) remains unsatisfied, emit a `t.Logf` breadcrumb every **`30s`** including elapsed time, effective budget, mode (`local`/`CI`/`override`), condition name, and latest predicate state string (for `Wait`).
  - **Public API contract (`internal/wstestutil/wait.go`, stdlib-only):**
    ```go
    // Positive causal waits — always use the global Local (1m) / CI (3m) budget
    // (or WS_TEST_WAIT_TIMEOUT), clamped to t.Deadline()-5s with 30s stall logs.
    func Wait(t testing.TB, condition string, predicate func() (bool, string))
    func WaitSignal(t testing.TB, condition string, signal <-chan struct{})
    func WaitContext(t testing.TB) (context.Context, context.CancelFunc)
    func WaitDeadline(t testing.TB) time.Time

    // Intentional timeout-error-path escape hatches (when fake clock is infeasible).
    // Recognized explicitly by TestTestwaitRatchet as non-positive timeout tests.
    func ShortTimeoutContext(t testing.TB, d time.Duration) (context.Context, context.CancelFunc)
    func ShortTimeoutTimer(t testing.TB, d time.Duration) *time.Timer
    ```
    Keep existing `WaitFor(t, budget, condition, predicate)` and `Deadline(t, budget)` exported for source compatibility with existing unmigrated callers (with `budget <= 0` using the new global `1m`/`3m` default; positive budgets per (3956)), while `TestTestwaitRatchet` freezes existing positive-budget `WaitFor`/`Deadline` calls into the baseline and **forbids any new positive-budget `WaitFor(t, >0, ...)` or `Deadline(t, >0)` call**.
  - **CI timeout alignment:** raise `agents-plugin-tool/scripts/ci-test-shard.sh` batched `run_test_batches` `-timeout` from `6m` to `8m` (batch watchdog tracks `timeout_s + 60 = 540s` = `9m`, safely inside the `14m`/`840s` shard budget) and `.github/workflows/ws-mcp-ci.yml` step "Race-check in-memory routing and serialization" (`go test -short -race -count=1 -timeout 5m`, `.github/workflows/ws-mcp-ci.yml#L364-L368`) `-timeout` from `5m` to `8m`. The `6m` batch default is coupled in `internal/wsrsrc/ci_contract_test.go#L390-L415` (`build:6m`, `-test.timeout=6m` literals), which must change to `8m`; the workflow `5m` has no `ci_contract_test.go` assertion, and `scripts/test_ci_test_shard.py` has no `6m` literal. The shard script sets the `6m` default at `agents-plugin-tool/scripts/ci-test-shard.sh#L597` and passes `-timeout 6m` at `agents-plugin-tool/scripts/ci-test-shard.sh#L697`.
  - *Rejected:* Local `1m` / CI `5m` (two serial real deadlocks risk exhausting the `14m` shard watchdog before printing summaries); Local `30s` / CI `2m` (narrower Windows contention margin).

- **(3951) Full Go AST timer-surface ratchet & 3-class escape-hatch taxonomy:**
  - Expand `internal/wstestutil/testwait_scan_test.go` and `testwait_guard_test.go` across all `*_test.go` files in `agents-plugin-tool/` (exempting `internal/wstestutil` implementation/unit-test fixtures as needed) to flag:
    1. `time.Sleep(...)`
    2. **All** `time.After(...)` calls (eliminating both the `>= 1s` `"long-after"` and non-constant `"unresolved"` exemptions)
    3. Raw `time.NewTimer(...)`, `time.NewTicker(...)`, `time.Tick(...)`, `time.AfterFunc(...)` (exempting calls whose duration comes directly from `wstestutil.WaitDeadline` / `wstestutil.Deadline` only if clearly wrapped, or freezing existing `time.NewTimer(time.Until(wstestutil.Deadline(...)))` cleanly — prefer freezing/exempting consistently so zero new arbitrary durations pass; settled by (3955))
    4. `time.Now().Add(...)` deadline/poll loops (flag positive-duration `time.Now().Add(...)` expressions used in wait/deadline comparisons such as `Before`/`After`/`Until`/`Since`, while NOT false-positiving on negative fixture timestamps like `time.Now().Add(-time.Hour)` or data fixtures)
    5. Non-browser `context.WithTimeout(...)` and non-`wstestutil` `context.WithDeadline(...)` (files gated by `//go:build browser` are exempt here because browser E2E subprocess timeouts are unified in `261214-feat-js-ts-playwright-unified-test-timeout-and-guard`)
    6. New positive-budget `wstestutil.WaitFor(t, >0, ...)` and `wstestutil.Deadline(t, >0)` calls (`0` budget stays allowed)
  - Freeze all pre-existing newly-flagged sites into `internal/wstestutil/testdata/testwait-baseline/*.tsv` alongside the existing 442 legacy entries, preserving the strict ratchet invariant: zero new unbaselined violations and zero stale/unused baseline rows.
  - **Three explicit escape hatches:**
    1. **Intentional timeout-error paths** ("assert `ErrTimeout` / `context.DeadlineExceeded`"): use an injected fake clock or `wstestutil.ShortTimeoutContext` / `wstestutil.ShortTimeoutTimer`.
    2. **Negative / quiescence assertions** ("assert X does NOT happen"): prefer a causal barrier / sentinel / flush hook or fake clock; when genuinely infeasible, allow a single-call inline directive `// testwait:allow-negative <reason>` (non-empty reason required; unused directive is a scan error). Retain existing `// testwait:allow <reason>` handling for existing legitimate fixture sites (4 sites) while documenting `allow-negative` for new negative-wait exceptions.
    3. **Elapsed-time measurements (Category C):** `//go:build timing` build constraint (unsatisfiable when `timing=false`, preserving existing `requiresTiming` logic).
  - *Rejected:* Big-bang no-baseline cutover of ~1,068 sites in one PR; partial AST expansion leaving `context.WithTimeout` and `time.Now().Add` unguarded.

- **(3953) Deterministic OS/CI-parity AST guards in `TestWindowsTestStaticGuards` + parity checklist:**
  - Extend `TestWindowsTestStaticGuards` (`internal/wstestutil/wstestutil_test.go`) across `*_test.go` to statically block:
    1. Raw `runtime.GOROOT()` calls without a fallback (e.g., `exec.LookPath("go")` fallback in the enclosing function or a `// ci-parity:allow-goroot <reason>` exemption on helper implementations) because `-trimpath` leaves `runtime.GOROOT()` empty.
    2. Unguarded Unix permission mode assertions (`Mode().Perm()` checked against POSIX bitmasks such as `0o600`, `0o700`, `0o644`, `0o755`, `0o077`) in files without `//go:build !windows` / `*_unix_test.go` unless the enclosing function/helper contains a `runtime.GOOS` Windows guard.
    3. Direct `node_modules` / `esbuild` binary execution or existence requirements in default-buildable Go tests (i.e. files without `//go:build browser` that invoke or `Stat` `node_modules/.../esbuild` without `t.Skip` / `CI_TEST_SHARD_PREPARED_ASSETS` fallback).
  - Document non-AST OS/CI-parity hazards in `ai-docs/manuals/testing.md`: sorting `os.ReadDir` results before asserting order, using `/` (`path.Join` / `filepath.ToSlash`) for tar archive entries, avoiding zero-wait immediate reads of async state, and Go toolchain version compatibility (matching `.github/workflows/ws-mcp-ci.yml`).
  - *Rejected:* Checklist-only without AST guards; splitting OS/CI-parity static guards out of Phase 1.

- **Owner directive (2026-12-14 19:44 KST) — mandatory Day-1 new-test guidelines for parallel workers:**
  - Rewrite the wait/timeout and CI-parity sections of `ai-docs/manuals/testing.md` (bound to `agents-plugin-tool/` in `AGENTS.md` `### Implementation Conventions`, verified by `testing_manual_test.go`) so every new or modified Go test MUST use the new `wstestutil` primitives and 3-class taxonomy.
  - Add a mandatory pre-emptive rule to `ai-docs/manuals/frontend-authoring.md` (bound to `agents-plugin-tool/frontend/` and dashboard/whiteboard assets in `AGENTS.md`) forbidding new hardcoded `<=15s` `setDefaultTimeout`, fixed `page.waitForTimeout` sleeps, or `node:test { timeout: 5000 }` in new JS/TS/Playwright tests ahead of Child 2's automated guard.
  - Write a concise repo note (key `rule.unified-test-wait-criteria`, `expose_to_workers: true`, `layer: "repo"`). Repo notes are stored as `ai-docs/ws-notes/<hex-encoded-key>.json` files (e.g. `ai-docs/ws-notes/72756c652e64656c65676174652d696d706c656d656e7465722d737572676963616c2d6f6e6c79.json`), not `.md` files; a `.md` path under `ai-docs/ws-notes/` does not match the tracked note format. Write it via `ws/note.write(layer: "repo", ...)` when that tool is available, else author the tracked JSON file directly using the existing schema (`key`, `value`, `priority`, `written_at`, `visible`, `expose_to_workers`, `updated_at`, `reason`), as the owner directive's "or equivalent tracked note format" permits. Purpose: every spawned worker in this repository receives the mandatory new-test rule in its ambient context immediately after merge.
  - Preserve `AGENTS.md` Architecture Rules 4 & 5: do NOT leak repo-local rules into shipped playbooks under `agents-plugin-wsflow/`.

- **(3955) Sanctioned deadline-derived timer/context forms are exempt, not frozen** (settles the exempt-or-freeze latitude in (3951) item 3):
  - The scanner classifies as non-violations exactly these forms: `time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))`, `time.NewTimer(time.Until(wstestutil.Deadline(t, 0)))`, and `context.WithDeadline(ctx, wstestutil.WaitDeadline(t))` (and the same with `wstestutil.Deadline(t, 0)`). Arbitrary-duration and positive-budget variants (`Deadline(t, >0)`) stay violations and are frozen.
  - `ai-docs/manuals/testing.md` names `time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))` + `select { case v := <-ch: ... case <-timer.C: t.Fatal(...) }` as the sanctioned typed-channel receive form, and states that this form gets the `1m`/`3m` budget but not the 30s stall breadcrumbs, so workers prefer `WaitSignal`/`Wait` whenever a `struct{}` signal or a predicate fits.
  - Exempting over freezing - `WaitSignal` accepts only `<-chan struct{}`, so freezing would leave new typed-value receive tests (the dominant pattern among the existing `Deadline(t, 0)` sites) with no compliant primitive and push them onto allow markers. Rejected: a new generic `WaitRecv[T]` helper (adds API surface Child 1b would have to migrate onto; the exempt form already matches existing sites).
- **(3956) Legacy positive-budget `WaitFor`/`Deadline` semantics:** a positive caller budget keeps today's `requested × ciWaitScale(CI)` value (`ciWaitScale` in `wait.go` is `1` when `CI` is empty/`"0"`/`"false"`, else `3`; e.g. `WaitFor(t, 5*time.Second, ...)` stays `5s` local / `15s` CI, not `1m`/`3m`), gets only the new `t.Deadline() - 5s` clamp (with the (3950) small-remaining reserve), and ignores `WS_TEST_WAIT_TIMEOUT`. Preserving the scaled budget over replacing it with the global `1m`/`3m` default - load-bearing short budgets (e.g. `wsdostate/commit_provenance_test.go` `WaitFor(t, 2300*time.Millisecond, "bounded waiter deadline")`) and the ~350 `Deadline` sites keep their current CI headroom until Child 1b / Phase 3 migrate them; new positive budgets are forbidden by the ratchet anyway.
- **(3957) `WaitContext` stall logging uses a joined goroutine:** `WaitContext` starts one breadcrumb goroutine driven by the injectable `waitClock`; the returned `CancelFunc` and a `t.Cleanup` both stop it and wait for it to exit before returning, so no `t.Logf` runs after the test completes. Its doc comment states this (the "starts no goroutines" property stays documented on `Wait`/`WaitFor`/`WaitSignal` only). Joined goroutine over dropping `WaitContext` breadcrumbs - (3950) requires 30s breadcrumbs for `WaitContext`, and a context cannot report satisfaction without one.
- **(3958) `ShortTimeout*` duration cap:** `ShortTimeoutContext` / `ShortTimeoutTimer` fail via `t.Fatalf` when `d <= 0` or `d > 2s`; their doc comments state they exist only to assert timeout-error paths. Hard cap over an unbounded `d` - an unbounded helper would let `ShortTimeoutContext(t, 10*time.Second)` recreate the arbitrary positive-budget flake class while passing the ratchet.
- **(3959) Baseline owner enum for new rows:** `readTestwaitBaseline` additionally accepts owners `261214-refactor-hot-package-test-wait-migration` and `261214-refactor-legacy-go-testwait-baseline-burndown`. New rows in `cmd/ws-mcp`, `internal/wsremote`, `internal/holderhub`, the forensic flake files that `261214-refactor-hot-package-test-wait-migration` lists in its Phase 1 step 2 (`pooled_compaction_test.go`, `ws_managed_compaction_test.go`, `meta_sqlite_test.go`, `lead_delegation_gate_test.go`, `do_budget_capped_readers_test.go`, `compaction_test.go`, `pythonresolve_test.go`, `ram_snapshot_windows_test.go`), and every positive-budget `WaitFor` row get the hot-package owner; all other new rows get the legacy-burndown owner. The existing 442 rows keep their current owners unchanged. Child stems over reusing `Phase 2`/`Phase 3` - those labels name `261201-chore-ci-timing-reform` phases, and in this epic "Phase 2" is the JS/TS child, which owns no Go rows.
- **(3960) Perm-guard precision:** the (3953) item 2 guard treats `runtime.GOOS` checks and `os.PathSeparator` comparisons in the enclosing function as Windows guards, and flags only comparisons or bitmask tests of `Mode().Perm()` against POSIX literals (not `Perm()` used as data). Any live hit that remains is fixed in place (no baseline for `TestWindowsTestStaticGuards`). Recognizing existing guard forms over rewriting every live site - live sites such as `wsdashboard/access_test.go` and `wslockremote/bridge_test.go` already guard via `os.PathSeparator`; flagging them would be false positives.
- **(3961) Interim compliant frontend test form** (citation: owner directive 2026-12-14 19:44 KST - no second migration wave): the `frontend-authoring.md` rule also states the compliant form - condition-based waits (`expect.poll`, `waitFor*` on a state/selector), inheriting harness/config default timeouts, and no new literal per-test timeout values of any size until Child 2's helper lands; a long scenario that genuinely exceeds the inherited default sets its timeout from a shared named harness constant (never a per-test literal), which Child 2's helper sweeps. Known consumer: `261213-feat-frontend-composite-accumulation-budget-gate` (multi-cycle traversal scenario). Fixed-wait settle/quiescence exceptions follow (3963). Forbidding only `<=15s` literals would let workers hardcode `16s`/`60s`, which Child 2 would then have to migrate.
- **(3963) Interim frontend settle/quiescence escape hatch (owner-confirmed option (a), 2026-12-14):** mirroring Go escape class 2 from (3951), a new JS/TS/Playwright test may use a fixed wait (e.g. `page.waitForTimeout`) only when its duration is a shared named settle/measurement constant (never a per-test literal) and the call carries an inline `// testwait:allow-negative <reason>` marker (non-empty reason). Child 2's guard recognizes and mechanically sweeps these, so `261213-feat-frontend-composite-accumulation-budget-gate`'s frozen settle interval (3754) stays compliant without a second migration wave. `frontend-authoring.md` states this exception alongside the (3961) rule.
  - *Rejected:* (b) no exception, forcing condition-based settle only (leaves the ready ticket's frozen settle-interval protocol without a compliant form); (c) exempting only `261213-feat-frontend-composite-accumulation-budget-gate` by name (ad-hoc, does not generalize to other quiescence measurements).
- **(3962) Lite-job worst-case arithmetic:** with the race step at `-timeout 8m` per (3950), the implementer computes and records in the Result the `lite` job worst case (setup + `ci-test-shard.sh lite all` `840s` budget + python steps + race compile for 4 packages + `8m`) against the job's `timeout-minutes: 25`, noting that the race step runs only after earlier steps succeed. If it does not fit, stop and report to the lead rather than choosing a new step or job timeout.
- **(3910) Lite race step timeout = `7m` (Owner decision (3910)=b, 2026-12-14):** the (3962) arithmetic with the race step at `8m` came to about `25.2m` worst case, over `timeout-minutes: 25`. The measured lite-job steps across the last 4 `ws-mcp-ci` runs were: setup `12-25s`, shard `536-709s` (hard bound `840s`), python `27-29s`, race step `125-131s` (almost all of it race compile). The `lite` job's "Race-check in-memory routing and serialization" step therefore uses `-timeout 7m` (about `24.2m` worst case, which fits). The batched shard timeout stays `8m` per (3950). *Rejected:* (a) keep `8m` and accept the theoretical overrun; (c) raise the lite job to `timeout-minutes: 27`.

## Constraints

- **Compatibility tier: T0.** Changes touch only test utilities (`internal/wstestutil`, guarded against production imports by `TestWSTestUtilIsolationAndStdlibOnlyImports`), CI workflow/shard scripts, test baseline TSV files, and repository manuals/notes. Zero cross-version MCP, wire, or on-disk store format impact.
- **Stdlib-only `internal/wstestutil`:** `TestWSTestUtilIsolationAndStdlibOnlyImports` requires `internal/wstestutil` non-test code to depend on the Go standard library only and have zero production importers.
- **Zero false-positive AST scans:** `time.Now().Add` scanning must distinguish wait/deadline loops from negative/fixture timestamp construction (e.g., `time.Now().Add(-24 * time.Hour)` or struct field test data) so unrelated unit tests are not polluted into the baseline.
- **Zero stale or duplicate baseline entries:** `TestTestwaitRatchet` must continue failing on both newly introduced violations and unused/duplicate TSV rows.
- **CI wall-clock budget:** `.github/workflows/ws-mcp-ci.yml` and `scripts/ci-test-shard.sh` adjustments must stay within the `14m` (`840s`) shard budget, `18m` step timeout, `25m` job timeout, and `<= 30m` per-CI-run wall-clock budget (`ai-docs/ship/ws.md`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/)
- **Required implementation manuals (per `AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/shipped-surface-boundary.md` (confirm zero downstream playbook leak)

## Prior Decisions

- 261214-epic-unified-ci-test-criteria-and-wait-ratchet (2026-12-14, Cross-Child Decisions): "(3952) Phased 3-stage delivery with fast Day-1 new-test fence: Deliver core infra + hard ratchet + mandatory guidelines first (261214-feat-unified-go-test-wait-criteria-and-static-guards)" — bearing: supports
- d61dde41f5 (2026-12-09, commit): "Plan named nonexistent internal/testwait; used actual internal/wstestutil package and explicit TestTestwaitRatchet." — bearing: supports
- 4670e33b0f (2026-12-05, commit): "the wsawake fixture rewrite removed readWhenWritten/waitLogged/settle sleeps without removing their exact baseline rows; the ratchet fails on unused entries." — bearing: constrains
- 261209-refactor-go-test-throughput-browser-and-git-split (2026-12-10, commit): "go test ./internal/wstestutil (testwait ratchet) passed with 0 baseline rows changed." — bearing: supports
- 261214-refactor-legacy-go-testwait-baseline-burndown (2026-12-14, ticket decisions): "(3950), (3951), (3952) Bounded package-wave burn-down of remaining Go baseline debt" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | internal/wstestutil/wait.go, testwait_scan_test.go, wstestutil_test.go, scripts/ci-test-shard.sh, .github/workflows/ws-mcp-ci.yml, internal/wsrsrc/ci_contract_test.go, manuals, repo note |
| scope.surface | cross-module | wstestutil helpers plus CI scripts/workflow, baseline TSVs, manuals and repo note |
| scope.new_public_symbol | yes | WaitContext, WaitDeadline, ShortTimeoutContext, ShortTimeoutTimer (absent from wait.go today) |
| scope.new_type_contract | yes | new exported helper signatures in Decision 3950; WS_TEST_WAIT_TIMEOUT env contract |
| scope.test_surface | existing | wait_test.go, testwait_fixtures_test.go, wstestutil_test.go, ci_contract_test.go, testing_manual_test.go |
| complexity.reuse_points | confirmed | waitClock and pollWait (wait.go#L115-L135), existing testwait scanner and 442-row baseline |
| complexity.side_effect_risk | moderate | default wait budget changes for ~2,593 existing call sites and CI timeouts 6m/5m to 8m |
| risk.correctness | moderate | AST scan false positives for time.Now().Add and budget clamping logic |
| risk.fit | moderate | large one-phase scope across 8+ areas incl. 3 manuals and a repo note |
| risk.test | moderate | ~1,000 new baseline rows must match exactly with zero stale rows; stall cadence needs fake clock |
| risk.security_or_contract | low | T0 test-only change; stdlib-only wstestutil guarded by TestWSTestUtilIsolationAndStdlibOnlyImports |

## Phases

### Phase 1: Core `wstestutil` Unified Timeout, Expanded AST Ratchets, CI 8m Alignment, and Mandatory New-Test Guidelines

Implement the complete Day-1 infrastructure and enforcement fence so all new tests use the unified criteria immediately:

1. **Upgrade `agents-plugin-tool/internal/wstestutil/wait.go` and `wait_test.go`:**
   - Separate global defaults (`1m` local / `3m` CI) with `WS_TEST_WAIT_TIMEOUT` override (failing fast on invalid/non-positive values).
   - Clamp effective wait duration to `t.Deadline() - 5s` (with safe positive reserve when `<= 5s` remains).
   - Add `30s` periodic stall-progress `t.Logf` breadcrumbs to `Wait`, `WaitSignal`, and `WaitContext` (verifiable deterministically via injected `waitClock` in `wait_test.go` without sleeping 30 real seconds!).
   - Export `WaitContext(t)` (joined breadcrumb goroutine per (3957)), `WaitDeadline(t)`, `ShortTimeoutContext(t, d)`, and `ShortTimeoutTimer(t, d)` (`0 < d <= 2s` per (3958)).
   - Keep `WaitFor` and `Deadline` compiling (`budget <= 0` delegates to the new `1m`/`3m` global default; positive budgets keep `requested × ciWaitScale` with only the new clamp, ignoring `WS_TEST_WAIT_TIMEOUT`, per (3956)).
   - Add comprehensive unit tests in `wait_test.go` using fake `waitClock` covering local `1m`, CI `3m`, `WS_TEST_WAIT_TIMEOUT` valid/invalid overrides, `t.Deadline()-5s` clamping, `30s` stall log cadence, `WaitContext`, and `ShortTimeout*` helpers (including the (3958) cap failures, the (3956) positive-budget path, and `WaitContext` goroutine join on cancel/cleanup per (3957)).

2. **Expand `TestTestwaitRatchet` (`testwait_scan_test.go`, `testwait_guard_test.go`, `testwait_fixtures_test.go`) and freeze current baseline:**
   - Scan all `*_test.go` for `time.Sleep`, all `time.After` (const, non-const, `<1s`, `>=1s`), raw `time.NewTimer`/`NewTicker`/`Tick`/`AfterFunc`, `time.Now().Add` wait/deadline loops, non-browser `context.WithTimeout`/`WithDeadline`, and positive-budget `wstestutil.WaitFor`/`Deadline`.
   - Treat the (3955) sanctioned `WaitDeadline`/`Deadline(t, 0)`-derived timer and context forms as non-violations.
   - Support `wstestutil.ShortTimeoutContext` / `ShortTimeoutTimer`, `// testwait:allow-negative <reason>` (alongside existing `// testwait:allow <reason>`), and `//go:build timing`.
   - Snapshot all pre-existing newly-flagged sites into `internal/wstestutil/testdata/testwait-baseline/*.tsv` (keeping existing 442 rows intact or cleanly categorized by package/kind; new rows use the (3959) child-stem owners, accepted by an extended `readTestwaitBaseline` owner enum) and verify zero unmatched violations and zero unused baseline rows.
   - Add AST fixture tests in `testwait_fixtures_test.go` covering every newly guarded construct, every escape hatch, the (3955) sanctioned forms, negative/fixture `time.Now().Add` non-false-positives, and `//go:build browser` context exemption.

3. **Extend `TestWindowsTestStaticGuards` (`internal/wstestutil/wstestutil_test.go`) for OS/CI-parity:**
   - Add AST checks for raw `runtime.GOROOT()` without fallback, unguarded POSIX `Mode().Perm()` (`0o600`/`0o700`/etc.) checks on Windows, and direct `node_modules`/`esbuild` requirements in default-buildable Go tests. The Perm guard follows (3960): `runtime.GOOS` and `os.PathSeparator` guards count, only comparisons/bitmask tests against POSIX literals are flagged, and remaining live hits are fixed in place.
   - Add unit/fixture tests proving both violations and valid guarded forms pass/fail accurately, and confirm the live repository passes cleanly.

4. **Align CI timeouts (`scripts/ci-test-shard.sh`, `.github/workflows/ws-mcp-ci.yml`, `internal/wsrsrc/ci_contract_test.go`):**
   - Update `run_test_batches` `-timeout 6m` -> `-timeout 8m` in `scripts/ci-test-shard.sh`.
   - Update the "Race-check in-memory routing and serialization" step `-short -race` `-timeout 5m` -> `-timeout 8m` in `.github/workflows/ws-mcp-ci.yml#L364-L368`.
   - Update the `6m` literals in `internal/wsrsrc/ci_contract_test.go#L390-L415` (`build:6m`, `-test.timeout=6m`) to `8m`, and add assertions verifying the `8m` alignment and shard budget invariants (`shard_budget=840` at `scripts/ci-test-shard.sh#L41`, watchdog `timeout_s + 60` at `#L639`). The `run_test_batches` default `timeout=6m` at `scripts/ci-test-shard.sh#L597` is the same batch timeout and also becomes `8m` per (3950); the `360`s watchdog fallback for an explicit zero timeout (`#L639`) is a separate path and stays unchanged.
   - Compute and record the (3962) `lite` job worst-case arithmetic; if it exceeds `timeout-minutes: 25`, stop and report to the lead.

5. **Bake mandatory new-test rules into manuals and repo worker note:**
   - Update `ai-docs/manuals/testing.md` with the Local `1m` / CI `3m` global wait contract, 3-class wait taxonomy, expanded AST ratchet rules, OS/CI-parity checklist (`ReadDir`, tar `/`, zero-wait races, Go version parity, `GOROOT`, `0o600`, `esbuild`), the (3955) sanctioned typed-channel receive form (with its no-breadcrumb caveat and the prefer-`WaitSignal`/`Wait` guidance), and pre-emptive JS/TS/Playwright timeout rules.
   - Update `ai-docs/manuals/frontend-authoring.md` with the mandatory rule forbidding new hardcoded `<=15s` `setDefaultTimeout`, fixed `page.waitForTimeout` (except per (3963)), or `node:test { timeout: 5000 }` in new frontend/Playwright tests, plus the (3961) compliant form (condition-based waits, inherited harness/config defaults, no new literal per-test timeouts) and the (3963) shared-constant `// testwait:allow-negative <reason>` settle/quiescence exception.
   - Add the repo note `rule.unified-test-wait-criteria` (stored as `ai-docs/ws-notes/<hex-encoded-key>.json`, `expose_to_workers: true`, high priority) summarizing the mandatory rule so parallel workers see it automatically on every session start.

**Verification:**
- `go test -race -count=1 ./internal/wstestutil/... ./internal/wsrsrc/...` (both local `CI=""` and `CI=1`, verifying `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestWSTestUtilIsolationAndStdlibOnlyImports`, `testing_manual_test.go`, and `ci_contract_test.go`).
- `GOOS=windows go vet ./internal/wstestutil/... ./internal/wsrsrc/...`.
- Targeted smoke run verifying at least one existing consumer package (`go test -count=1 ./internal/holderhub/...`) compiles and passes cleanly under the upgraded `1m`/`3m` defaults and `WS_TEST_WAIT_TIMEOUT` override.
- Verify `ai-docs/manuals/frontend-authoring.md` contains the (3961) rule and the (3963) exception, and that the repo note `rule.unified-test-wait-criteria` exists as valid JSON in the existing `ai-docs/ws-notes/` schema with `visible: true` and `expose_to_workers: true` (e.g. `ws/note.query` or `python -m json.tool <file>`).
- Record the (3962) lite-job worst-case arithmetic in the Result.
- Verify no files under `agents-plugin-wsflow/` were modified (zero shipped-surface leak).

### Result (290a28cfb9) - 2026-12-14

Landed on `impl/develop/roast-crib-rift` in `90c64bfef8..290a28cfb9` (7 commits).

- **`wstestutil` wait contract** (`ba5d5a9bc4`):
  - `wait.go` sets the global positive-wait budget to `1m` locally and `3m` on CI. `WS_TEST_WAIT_TIMEOUT` overrides it; an invalid or `<=0` value fails the test via `t.Fatalf`. Diagnostics carry the mode label `local`, `CI` or `override`.
  - The budget is clamped to `t.Deadline()-5s`. When 5s or less remains, it is `min(100ms, remaining/4)`.
  - `Wait`, `WaitFor`, `WaitSignal` and `WaitContext` log a 30s stall breadcrumb through the injectable `waitClock`.
  - New: `WaitContext` (one breadcrumb goroutine, joined by both cancel and `t.Cleanup`), `WaitDeadline`, and `ShortTimeoutContext`/`ShortTimeoutTimer` (`0 < d <= 2s`, else `t.Fatalf`).
  - Legacy positive-budget `WaitFor`/`Deadline` keep `requested x ciWaitScale` and ignore the override (3956).
  - Fake-clock unit tests cover every case, including the joined-goroutine and no-Logf-after-return checks.
- **Consumer fix** (`f52c4ffb70`): `TestCodexModelProbeTimeout` waits out its whole budget (`hang_init`), so `Deadline(t, 0)` would have made it take 1m/3m. It is pinned to the legacy `Deadline(t, 5*time.Second)` (5s/15s) and frozen in the baseline. A leaf audited the other 127 `Deadline(x, 0)` sites and found no further expected-expiry waits.
- **AST ratchet** (`a2588266b9`):
  - `TestTestwaitRatchet` now flags these rules: `sleep`, all `after`, `timer` (NewTimer/NewTicker/Tick/AfterFunc), `now-add` (only positive `time.Now().Add` values that flow into Until/WithDeadline/Set*Deadline or a Before/After/Sub against a fresh `time.Now()`), `context-timeout`/`context-deadline` (including the `*Cause` variants), and `positive-budget` (WaitFor/Deadline).
  - Import aliases are resolved and shadowed names ignored; dot imports are errors.
  - Exempt: the (3955) sanctioned forms (kind `sanctioned`), `ShortTimeout*`, `// testwait:allow-negative <reason>` (new; an empty or unused marker is an error), `// testwait:allow`, `//go:build timing`, and `//go:build browser` (context rules only).
  - 1030 new rows across 45 `*-2612-NN.tsv` files. By rule: after 351, timer 118, now-add 131, context-timeout 88, context-deadline 93, positive-budget 249. By owner: hot-package 248, legacy-burndown 782. The 442 existing rows are byte-identical; total 1472, with 0 unmatched and 0 unused. The owner enum is extended per (3959), the csv reader uses `LazyQuotes`, and no regeneration mode was committed.
- **OS/CI-parity guards** (`9f4a9c8775`):
  - `TestWindowsTestStaticGuards` now also runs pure-function checks in `ciparity_guard_test.go`: `runtime.GOROOT()` without an `exec.LookPath("go")`/`go` command fallback or `// ci-parity:allow-goroot <reason>`; POSIX `Perm()` comparisons or bitmask tests without a `runtime.GOOS`/`os.PathSeparator` guard or a non-Windows build constraint/filename (3960); and node/npm/npx/esbuild/node_modules exec or Stat in non-browser files without `t.Skip`/`CI_TEST_SHARD_PREPARED_ASSETS`.
  - Live hits were 0 GOROOT, 2 Perm and 0 node after tightening precision. The 2 Perm hits are fixed in place in `wsdashboard/account_slots_agy_signin_test.go`.
- **CI alignment** (`40693eb6e2`):
  - `ci-test-shard.sh` changes the `run_test_batches` default and the batched caller from `6m` to `8m`. The watchdog is `timeout_s + 60 = 540s`, inside `shard_budget=840`; the explicit-zero `360` fallback is unchanged.
  - The lite race step moves from `5m` to `7m` per (3910)=b.
  - The `ci_contract_test.go` literals change from `6m` to `8m`. The new `TestCIWaitBudgetTimeoutAlignment` parses the script and asserts that the budget fits and that the workflow uses 7m.
- **(3962) lite-job arithmetic**, using measured step times from the last 4 runs: setup ~0.4m + shard <=14.0m (the race step runs only if the shard succeeds, i.e. under 840s) + python ~0.5m + race compile ~2.2m + Go timeout + post ~0.1m. With `8m` the total is ~25.2m, which exceeds `timeout-minutes: 25`. I reported this to the lead, and the owner chose (3910)=b, `7m`, giving ~24.2m, which fits. At the observed max shard time of 709s, a hung race step at 7m gives ~22.0m.
- **Guidelines** (`7057c08211`, `290a28cfb9`):
  - `testing.md` is rewritten: the 1m/3m contract, the 3-class taxonomy, the sanctioned typed-channel form with its no-breadcrumb caveat, the six ratchet rules, the OS/CI-parity checklist, the CI timeouts, and a pointer to the frontend rules.
  - `frontend-authoring.md` adds the mandatory rule from (3961) and the exception from (3963).
  - Repo note `rule.unified-test-wait-criteria` added at `ai-docs/ws-notes/72756c652e756e69666965642d746573742d776169742d6372697465726961.json`, with `visible`/`expose_to_workers` true and priority 90.
- **Verification** (all exit 0, 0 warnings):
  - `go vet ./...` and `GOOS=windows go vet ./...` (whole module).
  - `go test -race -count=1 ./internal/wstestutil/... ./internal/wsrsrc/...` with `CI=` (40.7s / 170.2s) and with `CI=1` (39.7s / 169.8s).
  - `go test -count=1 ./internal/holderhub/...` passes both plain and with `WS_TEST_WAIT_TIMEOUT=2m`.
  - `python3 -m unittest scripts/test_ci_test_shard.py` (23 OK).
  - The repo note passes `python3 -m json.tool`.
  - `git diff --stat 90c64bfef8..HEAD -- agents-plugin-wsflow` is empty.
- **Review (lite):** `code-review-lite` and `code-review-performance:medium` found no Critical or Important issues.
  - Correctness Minors: `allow`/`allow-negative` markers are not scoped by rule; function-value aliases and `Timer.Reset` are an evasion surface; `now-add` covers only the literal `time.Now().Add` shape; the parity guards' fallback/guard detection is function-wide and loose; the parity guards walk only `internal/` and `cmd/`; the zero-timeout watchdog fallback is still 360.
  - Performance Minors: three separate whole-module walks; per-decl maps built without import gating; no import gate on the Perm guard. These cost seconds per process (`wstestutil` takes ~40s under `-race`).
  - These Minors are left for follow-up.

---
title: "CI 테스트 기준 통일 및 대기·플레이크 구조적 제거 에픽"
sage-review-design: required
related:
  261201-chore-ci-timing-reform: prior wstestutil and initial TestTestwaitRatchet foundation
  261210-epic-test-nondeterminism-elimination: sibling epic covering cache/FileIO/shutdown nondeterminism
  261214-bug-v0558-ci-test-parity-and-windows-shards: v0.55.8 CI parity fixes that exposed recurring flake classes
---

# Unified CI Test Criteria and Wait/Flake Elimination Epic

## Scope

Unify test waiting, timeout, and OS/CI-parity criteria across the repository so tests prove **causality and absence of deadlock** instead of racing arbitrary `5s`/`10s`/`15s` environment-sensitive timeouts:

1. **Core Go wait infrastructure, expanded AST timer/OS-parity ratchets, CI shard alignment, and mandatory new-test guidelines** (`261214-feat-unified-go-test-wait-criteria-and-static-guards`) — landed first as an immediate hard fence so parallel workers cannot introduce new legacy sleep/timer/timeout/OS-parity debt.
2. **High-risk Go hot-package & arbitrary `WaitFor` migration** (`261214-refactor-hot-package-test-wait-migration`) — burn down high-flake packages (`cmd/ws-mcp`, `internal/wsremote`, `internal/holderhub`, recent forensic flake sites) and remove all 29 legacy arbitrary-budget `wstestutil.WaitFor` calls.
3. **JS/TS/Playwright unified local/CI timeout helper & static guard (Day-1 fence)** (`261214-feat-js-ts-playwright-unified-test-timeout-and-guard`) — introduce the shared `internal/wstestutil/js/testwait.{cjs,mjs,d.mts}` helper and pure-Go `TestJSTestwaitRatchet` (freezing legacy baseline hits), migrate 100% of `agents-plugin-tool/frontend/src/**/*.test.ts`, 100% of `agents-plugin-tool/desktop/test/`, and a representative Playwright smoke set.
4. **Legacy Playwright, frozen JS baseline & Go `//go:build browser` subprocess timeout burn-down** (`261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown`) — burn down deferred legacy Playwright `setDefaultTimeout`/`{ timeout }`/`waitForTimeout` calls (`128` `.cjs` files + inline Go browser strings), frozen JS VM/script baseline hits (`157` `internal/wsdashboard/*.test.js`, `pi-native-payload-identity.test.mjs`, `desktop/scripts/`), and `101` Go `//go:build browser` subprocess `context.WithTimeout` sites while closing the `//go:build browser` static guard gap.
5. **Remaining legacy Go `testwait-baseline` burn-down** (`261214-refactor-legacy-go-testwait-baseline-burndown`) — systematically eliminate remaining grandfathered entries in `wsdashboard`, `wsagent`, `mcp`, and smaller packages.

Forensic motivation (v0.55.7 `42a42e571a`..`develop` `f5c40fa032`): 18 CI test failures split 50/50 between 9 newly added tests (2026-12-12..14; 6 of 9 non-timer OS/CI-parity hazards plus zero-wait/unscaled waits) and 9 pre-existing tests (2026-11-19..12-10; grandfathered loops, unscaled `time.Now().Add` polls, and `.cjs` harness timeouts).

## Non-Scope

- Changing production runtime timeout semantics or MCP wire contracts (all changes in this epic are test infrastructure, CI runner/shard configuration, static guards, and test authoring manuals — compatibility tier **T0**).
- Rewriting cache invalidation, `FileIOCounters`, or daemon shutdown goroutine-join logic owned by sibling epic `261210-epic-test-nondeterminism-elimination`.
- Removing legitimate Category C elapsed-time measurement tests tagged `//go:build timing`.
- Raising the `<= 30m` per-CI-run wall-clock budget documented in `ai-docs/ship/ws.md`.

## Child Tickets

- `261214-feat-unified-go-test-wait-criteria-and-static-guards` - Phase 1a (`.done/`): core `wstestutil` Local `1m` / CI `3m` global timeout + `t.Deadline()-5s` clamping + `30s` stall logs + `WaitContext` / `ShortTimeout*`, `ci-test-shard.sh` & `ws-mcp-ci.yml` `8m` alignment, expanded Go AST timer ratchet (freezing existing bypasses + blocking new arbitrary positive `WaitFor`/`Deadline`), `TestWindowsTestStaticGuards` OS/CI-parity extensions, and mandatory new-test guidelines (`testing.md`, `frontend-authoring.md`, repo worker note).
- `261214-refactor-hot-package-test-wait-migration` - Phase 1b (`ready/`, `blocked-by: 261214-feat-unified-go-test-wait-criteria-and-static-guards`): migrate high-flake Go packages (`cmd/ws-mcp`, `internal/wsremote`, `internal/holderhub`, forensic flake sites) and all 29 existing `wstestutil.WaitFor` calls onto budgetless `Wait`/`WaitSignal`/`WaitContext`.
- `261214-feat-js-ts-playwright-unified-test-timeout-and-guard` - Phase 2a (`ready/`, `blocked-by: 261214-feat-unified-go-test-wait-criteria-and-static-guards`): unified Local vs CI timeout helper (`internal/wstestutil/js/`) and pure-Go `TestJSTestwaitRatchet` with frozen legacy baseline, migrating 100% of `frontend/src/**/*.test.ts`, 100% of `desktop/test/`, and a representative Playwright smoke set.
- `261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown` - Phase 2b (`todo/`, `blocked-by: 261214-feat-js-ts-playwright-unified-test-timeout-and-guard`): burn down frozen legacy Playwright (`~100` `setDefaultTimeout`, `~495` per-call `{ timeout }`, `~748` `waitForTimeout` across `128` `.cjs` files + inline Go browser strings), frozen legacy JS VM/script baselines (`157` `internal/wsdashboard/*.test.js`, `pi-native-payload-identity.test.mjs`, `desktop/scripts/`), and `101` Go `//go:build browser` subprocess `context.WithTimeout` sites with static guard coverage.
- `261214-refactor-legacy-go-testwait-baseline-burndown` - Phase 3 (`todo/`, `blocked-by: 261214-feat-unified-go-test-wait-criteria-and-static-guards`): phased burn-down of remaining legacy Go `testwait-baseline` rows (`internal/wsdashboard`, `internal/wsagent`, `internal/mcp`, and remaining packages).

## Cross-Child Decisions

- **(3950) Separate Local vs Remote(CI) global positive-wait timeout (`1m` local / `3m` CI):**
  - All positive causal waits use one global budget — Local `1m`, CI (`CI` env truthy) `3m`, overrideable via `WS_TEST_WAIT_TIMEOUT` — clamped to `t.Deadline() - 5s` with periodic `30s` stall-state logging.
  - Arbitrary per-call positive budgets (`WaitFor(t, 5*time.Second, ...)`, `Deadline(t, 10*time.Second)`) are forbidden for new tests.
  - CI runner alignment: raise `ci-test-shard.sh` batch `-timeout` (`6m` -> `8m`) and `ws-mcp-ci.yml` `lite` `-short -race` `-timeout` (`5m` -> `8m`) while keeping the `14m` shard budget and `<= 30m` per-CI-run wall-clock budget intact.
  - *Rejected:* Local `1m` / CI `5m` (two serial deadlocks risk tripping the `14m` shard watchdog before reporting summaries); Local `30s` / CI `2m` (narrower headroom for extreme Windows process-spawn spikes).
- **(3951) Full Go AST timer-surface ratchet + 3-class wait taxonomy & explicit escape hatches:**
  - Every `*_test.go` timer API (`time.Sleep`, all `time.After` regardless of duration/const-ness, raw `time.NewTimer`/`NewTicker`/`Tick`/`AfterFunc`, `time.Now().Add` deadline loops, non-browser `context.WithTimeout`/`WithDeadline`, and new positive-budget `wstestutil.WaitFor`/`Deadline`) is statically guarded; pre-existing sites are frozen in `testdata/testwait-baseline/*.tsv` (ratchet allows zero new unbaselined sites and zero stale baseline rows).
  - Three explicit escape hatches separate non-positive waits from the multi-minute positive wait budget:
    1. Intentional timeout-error paths ("assert `ErrTimeout`/`DeadlineExceeded`") -> fake clock or `wstestutil.ShortTimeoutContext` / `ShortTimeoutTimer`.
    2. Negative / quiescence assertions ("assert X does NOT happen") -> causal barrier / sentinel / fake clock, or `// testwait:allow-negative <reason>` when a barrier is infeasible.
    3. Elapsed-time measurement tests -> `//go:build timing`.
  - *Rejected:* Big-bang no-baseline cutover (~1,068 sites in one PR, severe merge-conflict risk during parallel work); partial AST expansion leaving `context.WithTimeout` and `time.Now().Add` unguarded.
- **(3952) Phased 3-stage delivery with fast Day-1 new-test fence:**
  - Deliver core infra + hard ratchet + mandatory guidelines first (`261214-feat-unified-go-test-wait-criteria-and-static-guards`), followed by hot-package burn-down, JS/TS/Playwright unification, and remaining legacy Go baseline burn-down.
  - *Rejected:* Go-only scope omitting JS/TS/Playwright (leaves `>=180` hardcoded browser/TS timeouts and `.cjs` harness flakes unguarded); ratchet-only with no proactive burn-down (leaves known pre-existing flake hotspots exposed).
- **(3953) Deterministic OS/CI-parity AST guards in Phase 1 + `testing.md` parity checklist:**
  - Extend `TestWindowsTestStaticGuards` to block raw `runtime.GOROOT()` without fallback, unguarded `0o600`/`0o700` Unix mode assertions on Windows, and direct `node_modules`/`esbuild` requirements in default-buildable Go tests; document `ReadDir` sorting, tar `/` path separators, zero-wait async races, and Go toolchain parity in `ai-docs/manuals/testing.md`.
  - *Rejected:* Docs/checklist-only (misses mechanical checks where `TestWindowsTestStaticGuards` already exists); deferring OS/CI-parity guards to a separate disconnected epic.
- **(4034)=a Split Day-1 JS/TS/Playwright fence from bulk legacy Playwright & Go browser-subprocess burn-down:**
  - `261214-feat-js-ts-playwright-unified-test-timeout-and-guard` focuses on landing the Day-1 helper, `TestJSTestwaitRatchet` + frozen legacy baseline TSV, 100% of `frontend/src/**/*.test.ts`, 100% of `desktop/test/`, and a small Playwright smoke set.
  - Bulk legacy Playwright burn-down (`128` `.cjs` files + inline Go browser strings), frozen JS VM/script baselines (`157` `internal/wsdashboard/*.test.js`, `pi-native-payload-identity.test.mjs`, `desktop/scripts/`), and `101` Go `//go:build browser` subprocess `context.WithTimeout` sites (plus closing the `//go:build browser` static guard gap) live in dedicated child ticket `261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown`.
- **Owner directive (2026-12-14 19:44 KST) — hard Day-1 enforcement for parallel workers:**
  - Because parallel implementation is expanding rapidly, both mechanical guards (AST ratchets) and test authoring guidelines (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`, and an `expose_to_workers: true` repo note) must explicitly require every new test to use the new unified infrastructure immediately so no second migration wave accumulates.
  - Shipped downstream playbooks under `agents-plugin-wsflow/` must NOT hardcode repo-local rules (per `AGENTS.md` Architecture Rules 4 & 5); enforcement lives in repo-local tests, manuals wired via `AGENTS.md` `### Implementation Conventions`, and repo notes.

## Completion Criteria

- Done: All five child tickets are in `.done/`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestJSTestwaitRatchet`, and the `//go:build browser` Go subprocess timeout guard pass with zero unbaselined sites, and `ai-docs/manuals/testing.md` + `frontend-authoring.md` reflect the unified criteria.
- Dropped: Owner cancels the test-criteria unification initiative in favor of an alternative testing architecture.
- Deferred: Remaining low-risk legacy baseline entries explicitly deferred by owner decision after Phase 3 review, and any non-deterministic runtime bugs outside test harnesses (tracked under `261210-epic-test-nondeterminism-elimination`).

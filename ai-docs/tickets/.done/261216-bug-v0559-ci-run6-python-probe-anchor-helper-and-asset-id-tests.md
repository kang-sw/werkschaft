---
title: v0.55.9 CI Run 6 Windows Python 프로브·wslock 헬퍼 데드락·대시보드 에셋 ID 테스트 수선
related:
  261216-bug-v0559-ci-run3-typed-nil-crash-test-budgets-and-ubuntu-shard: follow-up (prior v0.55.9 CI stabilization wave)
  261216-bug-v0559-ci-run2-sync-exec-liveness-and-holder-drain-test: follow-up (prior v0.55.9 CI stabilization wave)
  261214-feat-unified-go-test-wait-criteria-and-static-guards: constrains (unified wstestutil wait budget and static ratchet rules)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f7521b82e0290e04
sage-review-completeness-reviewed: f7521b82e0290e04
completed: 2026-12-16
---

# Fix v0.55.9 CI Run 6 Windows Python probe fixture budget, wslock helper deadlock, and dashboard asset-ID test runtime

## Background

[v0.55.9 CI Run 6](https://github.com/kang-sw/werkschaft/actions/runs/49641200084) on `release/0.55.9` (`da5d0c4c6d74aa14de993ec900339e227fa435a1`) passed 31 of 34 executed jobs — including all required Ubuntu jobs (clearing Run 5's `dashboard-1` failure) and all 3 Desktop builds — and failed in 3 Windows jobs with 3 distinct, non-production test-fixture and test-budget root causes. All affected packages (`internal/pythonresolve/`, `internal/wslock/`, `internal/wsdashboard/pages.go`, `assets_id_heavy_test.go`, `devassets_test.go`) are identical between `release/0.55.9` (`da5d0c4c6d`) and `develop` (`cc4e3d0deb4d`), with only minor unrelated line shifts in `internal/mcp/server_exec_*_test.go`:

1. **Windows `mcp-3` `TestDoExecLockedLargeStdoutKeepsPreview` (`152891245694`, `batch-mcp-2.log:10-16`, `26.64s`):**
   - `do_budget_capped_readers_test.go:248` (`:249` on `develop`) calls `newLockedMCPFixture` (`agents-plugin-tool/internal/mcp/server_exec_locked_test.go:133-141`, `:142` on `develop`), which invokes `wsext.ResolvePython(runtime.GOOS, os.Getenv, nil)` -> `pythonresolve.Resolve` (`agents-plugin-tool/internal/pythonresolve/pythonresolve.go:21-25,187-189,217-230`).
   - Python 3.12.10 was installed on the runner (`C:\hostedtoolcache\windows\Python\3.12.10\x64\python3.exe`, `python.exe`, `C:\Windows\py.exe`), yet all three version probes timed out after the production `probeTimeout = 3 * time.Second` under cold Windows CI batch startup before `exec.locked` ever ran.
   - Commit `f057d8d1b3` previously hit the exact same 3s cold-start ceiling in `agents-plugin-tool/internal/pythonresolve/pythonresolve_test.go:130-132` and introduced `probePythonWithTimeout` to use the unified test budget without changing production behavior.
   - Because MCP `TestMain` scrubs inherited `WS_*` variables (`agents-plugin-tool/internal/mcp/server_test.go:33-39,48-69,127-144`, `WS_MCP_HOLDER_PYTHON` is absent from the exemption list), an external CI env override cannot bypass the probe. Furthermore, `pythonresolve.Resolve` formats candidate errors with `%v` (`pythonresolve.go:93-116`), so callers cannot detect `context.DeadlineExceeded` via `errors.Is` after aggregation.
   - Adjacent MCP fixtures (`server_exec_hosted_test.go:90`, `server_exec_deadline_test.go:116`/`118`, `server_exec_hosted_unix_test.go:91`) share the identical `wsext.ResolvePython` setup call.

2. **Windows `rest-0` `TestWindowsAnchorNestedDescendantIOCPAndAccounting` (`152891246325`, `anchor_windows_test.go:702`, `0.26s`):**
   - The test failed with `OpenProcess descendant 2848: The parameter is incorrect.` (`ERROR_INVALID_PARAMETER` = 87, Windows's error when opening a PID whose process object has already been destroyed).
   - `agents-plugin-tool/internal/wslock/anchor_windows_test.go:94-108` launches the test executable directly in `sleep_forever` mode with only `-test.run` (no `-test.timeout` alarm) and unset stderr (discarded to NUL), prints `child.Process.Pid`, and exits.
   - In `sleep_forever` mode (`anchor_windows_test.go:92-93`), the grandchild executes `select {}`. In a standalone Go test subprocess with no test timer and no other runnable goroutines, `select {}` can trigger Go's runtime deadlock detector (`fatal error: all goroutines are asleep - deadlock!`), which would kill the grandchild before the parent calls `OpenProcess` at line 702. The discarded stderr prevents direct confirmation. The observed failure precedes the Job Object membership and accounting assertions, and `internal/wslock/` is byte-identical on `release/0.55.9` and `develop`.

3. **Windows `wsdashboard-0` batch 10 watchdog exit 124 (`152891245988`, `SHARD DEADLINE EXCEEDED`, zero failed assertions):**
   - Two passing `//go:build heavy` tests in `agents-plugin-tool/internal/wsdashboard/assets_id_heavy_test.go` consumed **497.91s (59.3%)** of the 840s Windows shard budget:
     - Batch 1 (`178s`): `TestAssetIDFollowsAssetContent` (`assets_id_heavy_test.go:21-62`, **147.88s**) runs 253 serial full `buildDashboardAssets` rebuilds (~0.58s each), each recomputing source maps, immutable frame resources, all 11 `wsi18n.Script` JSON tables (`wsi18n/i18n.go:312-336,447-449`), and parsing all 11 language HTML templates *after* `assetID` is computed (`pages.go:1064-1099`).
     - Batch 5 (`372s`): `TestDevAssetsIDFollowsEverySourceFragment` (`assets_id_heavy_test.go:64-117`, **350.03s**) runs 250 sequential live edit + restore cycles (~1.40s each), triggering 500 `wsdevassets` watcher publications (40ms debounce + metadata fingerprint walk per publication) and 250 full dashboard + whiteboard rebuilds.
   - Batches 2–4 and 6–9 took only 13–44s each, leaving batch 10 with only 7s when it entered `TestParentPillFallsBackToRailNesting`.
   - Source inspection of `pages.go:822-1099`, `pages_script_map.go:20-53,137-179`, `frame_assets.go:113-129`, `generated_assets.go:88-117`, and `wswhiteboard/render_assets.go:31-72,291` confirms that every single enumerated category (155 dashboard JS, 3 generated `.mjs`, 77 dashboard CSS, 6 tracker CSS, 9 usage JS, `rail.js`/`shell.js`/`memo.js`, `memo.css`/`usage.css`, `dashboard.tmpl`, and 9 whiteboard `page*.css`) preserves an ASCII C-style comment probe verbatim in the serialized hash inputs at `pages.go:1088-1099` — none is represented solely by a precomputed hash.

## Decisions

All three changes are pure T0 test-fixture and test-runtime fixes authorized under `AGENTS.md` Approval Protocol auto-proceed and the v0.55.9 CI stabilization posture (no production protocol, store, or external contract changes).

- **F1 — Opt-in deadline-aware Python resolver for integration test fixtures (`pythonresolve.ResolveWithDeadline`):**
  - Keep `pythonresolve.Resolve` and its production `probeTimeout = 3 * time.Second` completely unchanged so extension startup and broken-interpreter fallback keep bounded latency.
  - **(4574)** Match the return tuple consumed by all four fixtures and `wsext.ResolvePython` (`wsext/launch.go:74-79`). Rejected: adding a `pythonresolve.Result` type solely for these callers.
  - **(4575)** Keep the four-argument entry point and direct `internal/pythonresolve` imports in the MCP tests. Use a private implementation accepting `lookPath` for deterministic unit tests. Pass nil for normal lookup and reuse `Resolve` with a recording probe so production discovery stays intact. Rejected: adding a `wsext` wrapper or exporting an extra lookup parameter that no fixture needs.
  - Add `ResolveWithDeadline(goos string, getenv func(string) string, probe Probe, deadline time.Time) (string, []string, error)` in `agents-plugin-tool/internal/pythonresolve/pythonresolve.go`:
    1. Run the exact normal cached discovery pass first (`WS_MCP_HOLDER_PYTHON` fast path, deduplicated PATH/PATHEXT candidates, 3s default `probeTimeout`, existing cache rules that exclude deadline errors), tracking before error formatting which candidates failed with `errors.Is(err, context.DeadlineExceeded)`.
    2. Only if the normal pass finds no usable interpreter AND at least one candidate timed out with `context.DeadlineExceeded`, retry each timed-out candidate at most once in order within the single caller-supplied absolute `deadline`.
    3. Before each retry attempt, compute `remaining := time.Until(deadline)`; if `remaining <= 0`, stop immediately and return the aggregated error (never falling back to `probeTimeout = 3s`, because `probePythonWithTimeout` at `pythonresolve.go:222` substitutes the 3s default for non-positive timeouts). When `probe == nil`, use `probePythonWithTimeout(cand.path, cand.prefixArgs, remaining)` and preserve cache updates for successful or non-timeout results; when an injected `probe` is provided, re-invoke `probe` for the timed-out candidate while `time.Until(deadline) > 0`.
  - Wire `pythonresolve.ResolveWithDeadline(runtime.GOOS, os.Getenv, nil, wstestutil.WaitDeadline(t))` into the four MCP Python test fixtures (`agents-plugin-tool/internal/mcp/server_exec_locked_test.go`, `server_exec_hosted_test.go`, `server_exec_deadline_test.go`, and `server_exec_hosted_unix_test.go`), preserving each site's fatal error handling, including `t.Fatalf` in the Unix test.
  - Add deterministic injected-probe unit tests in `agents-plugin-tool/internal/pythonresolve/pythonresolve_test.go` covering timeout-then-recovery, timeout followed by a working later candidate in pass 1, permanently missing/old/broken interpreters (no blind retry on non-timeout errors), `WS_MCP_HOLDER_PYTHON` override, and already-exhausted deadline; keep `TestProbePythonTimesOut` intact against the production 3s default.
  - *Rejected:* Raising global production `probeTimeout`, blindly retrying non-timeout errors, exempting `WS_MCP_HOLDER_PYTHON` in `TestMain` / setting workflow env overrides, skipping `TestDoExecLockedLargeStdoutKeepsPreview`, or giving each PATH candidate its own fresh 3-minute timeout.

- **F2 — Kernel wait in `wslock` Windows `sleep_forever` test helper (`anchor_windows_test.go:92-93`):**
  - Replace `select {}` under `case "sleep_forever":` in `agents-plugin-tool/internal/wslock/anchor_windows_test.go:92-93` with:
    ```go
    case "sleep_forever":
        // Stay alive until the owning Job Object terminates this process.
        // An empty select can trigger the Go runtime deadlock detector when
        // launched directly without -test.timeout.
        _, err := windows.WaitForSingleObject(windows.CurrentProcess(), windows.INFINITE)
        t.Fatalf("unexpected return from process lifetime wait: %v", err)
    ```
  - Leave `caller_death_owner` (`anchor_windows_test.go:132`, which owns an active IOCP watcher) and all production `wslock` code untouched; preserve all Job Object membership, EcoQoS, accounting, and fencing assertions.
  - *Rejected:* Retrying `OpenProcess` on `ERROR_INVALID_PARAMETER` (risks opening a recycled PID and masks helper death), polling/sleeps (violates `rule.unified-test-wait-criteria`), or passing `-test.timeout` to the grandchild as a workaround.

- **F3 — Separate exhaustive asset-ID input sensitivity from repeated full dashboard assembly (`pages.go` + `assets_id_heavy_test.go`):**
  - **(4576)** Extract `dashboardTemplateSource(get func(string) string) string` from `pages.go:1054` to join `dashboard.tmpl`, `dashboard-reply.tmpl`, `dashboard-wbupdate.tmpl`, and `dashboard-permission.tmpl` in that order. Use the same getter in production and the corresponding marked reader in each test, checking read errors. Rejected: retaining template source on every cached `dashboardAssets` solely for parity tests.
  - Extract the existing ID serialization and SHA-256 digest logic at `agents-plugin-tool/internal/wsdashboard/pages.go:1088-1099` into private production helpers (`dashboardAssetIDPayload(data pageAssetsData, source string) []byte` returning the exact byte stream currently hashed — `InlineScript`-cleared JSON-marshaled `data`, the concatenated template source, and every language's `wsi18n.Script` in identical order — plus `hashDashboardAssetIDPayload` computing the exact SHA-256 truncated hex ID). Production `assetID` calls these helpers directly with zero behavior or output change.
  - Refactor `TestAssetIDFollowsAssetContent` and `TestDevAssetsIDFollowsEverySourceFragment` in `agents-plugin-tool/internal/wsdashboard/assets_id_heavy_test.go` while retaining 100% exhaustive per-asset (253 embedded) and per-fragment (250 live) coverage:
    1. Keep the unchanged determinism check (`baseA == baseB`) and ordinary embedded loader equality check (`assets_id_heavy_test.go:39-45`).
    2. Keep real isolated single-file end-to-end rebuild checks for representative assets spanning every category:
       - Embedded: at least one dashboard JS, dashboard CSS, tracker CSS, usage JS, standalone script (`rail.js`/`shell.js`/`memo.js`), and `dashboard.tmpl`.
       - Live (`devSource(t)`): real isolated `writeLiveAsset` -> `loadDashboardAssets()` -> ID-change assertion -> restore cycles for representative files spanning every live category (dashboard JS fragment, dashboard CSS fragment, tracker CSS, generated `.mjs` module, and whiteboard `page*.css`), exercising Windows `ReadDirectoryChangesW` watcher publication, snapshot generation bump, live cache invalidation, and whiteboard revision invalidation end-to-end.
    3. For exhaustive coverage of all 253 embedded assets and all 250 live source fragments, run one combined marked build per test appending a distinct deterministic ASCII probe `fmt.Sprintf("\n/* ws-asset-id-probe-%03d */\n", i)` to every enumerated asset (via the injected reader for embedded; via one batch write to the temp tree followed by a single watcher publication wait for live), capture the exact serialized production hash payload via `dashboardAssetIDPayload`, assert that every single unique probe token appears at least once in that payload, and for each enumerated asset/fragment independently alter all occurrences of only that probe token in a payload copy and assert `hashDashboardAssetIDPayload` yields a different ID from the marked baseline ID.
    4. Add a focused parity check verifying `hashDashboardAssetIDPayload(dashboardAssetIDPayload(...))` matches the built `a.data.ID` for each marked build. Use `a.data` and the matching four-fragment source from (4576). The `ID` field is excluded from JSON (`pages.go:651,1065`).
  - *Rejected:* Raising the 840s shard watchdog, adding `t.Parallel()` to process-wide `devSource` tests (`devassets_test.go:17-20`), editing all files simultaneously without per-asset unique probe verification, splitting Windows `wsdashboard` into more shards instead of removing the 498s quadratic test cost, or skipping `assets_id_heavy_test.go`.

- **Compatibility Tier — T0 transparent:**
  - `pythonresolve.Resolve` and all existing production callers are unchanged; `pythonresolve.ResolveWithDeadline` is an internal additive helper used only by test fixtures.
  - `pages.go` extracts private helpers with byte-for-byte identical asset ID computation.
  - `anchor_windows_test.go` and `assets_id_heavy_test.go` are test-only. No MCP tool/argument, `/mcp` hello, shared-store on-disk shape, tracker event, or config/rsrc manifest changes.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
- Keep edits tightly scoped to the files listed in Phase 1 so the landing commit cherry-picks cleanly onto `release/0.55.9` (`da5d0c4c6d74aa14de993ec900339e227fa435a1`).
- Maintain Go 1.23.0 module compatibility (`agents-plugin-tool/go.mod:3` — no Go 1.24+ APIs such as `t.Context()`), follow `rule.unified-test-wait-criteria` (zero new raw sleeps/timers/timeout literals or `testwait-baseline` rows), and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Follow `policy.exec-locked-discipline` (never pass `lane`; use `exec.shell`/`exec.run` for narrow targeted checks and `exec.locked` for `-race` or multi-package suites).
- Keep review focused on practical impact per `pref.lead-cut-codex-edgecase-loops`. Obtain one clean independent `code-review-lite` pass before closing the ticket and reporting `done` + `next: merge`.

## Prior Decisions

- 8bda3f1af4 keeps PATH ordering, environment and Python 3.10+ discovery centralized in the resolver. Preserve the explicit override and Windows launcher prefix.
- f057d8d1b3 keeps the production three-second probe and tests its timeout separately from the CI-aware subprocess fixture.
- 978c3d79af ties reload identity to page data, template source and every language's client strings. Preserve the existing byte order and digest truncation.
- 5a0c506216 requires live edits to await snapshot publication and refresh revision-dependent caches.
- 184af59975 maps `wb/*` and generated `.mjs` files through `devFragmentPath` for real live edits.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 edits pythonresolve.go, pythonresolve_test.go, 4 mcp/server_exec_*_test.go files, wslock/anchor_windows_test.go, wsdashboard/pages.go, wsdashboard/assets_id_heavy_test.go |
| scope.surface | cross-module | Exports pythonresolve.ResolveWithDeadline consumed by internal/mcp and extracts private helpers in internal/wsdashboard/pages.go |
| scope.new_public_symbol | yes | pythonresolve.ResolveWithDeadline |
| scope.new_type_contract | yes | New internal ResolveWithDeadline signature in F1 uses the existing Probe and (string, []string, error) return tuple |
| scope.test_surface | existing | Edits existing tests in pythonresolve_test.go, mcp/server_exec_*_test.go, wslock/anchor_windows_test.go, wsdashboard/assets_id_heavy_test.go |
| complexity.reuse_points | confirmed | Reuses probePythonWithTimeout, probePythonCached, wstestutil.WaitDeadline, windows.WaitForSingleObject, buildDashboardAssets, writeLiveAsset |
| complexity.side_effect_risk | moderate | Touches pythonresolve deadline retry cache behavior, Windows process lifetime wait helper, and assetID serialization helper extraction |
| risk.correctness | moderate | Must avoid 3s probeTimeout fallback when deadline expires and preserve byte-identical assetID hashing and unstripped probe tokens |
| risk.fit | moderate | Four MCP test callers must retain launcher behavior across release and develop. Both marked builds must reproduce the exact template source without changing cached assets. |
| risk.test | high | Windows mcp-3, wslock sleep_forever, and wsdashboard-0 failures execute natively only on Windows CI and F3 refactors two heavy tests |
| risk.security_or_contract | low | Test-only and internal T0 helpers with unchanged Resolve production behavior and identical SHA-256 assetID output |

## Phases

### Phase 1: Fix Python probe fixture budget, wslock sleep_forever deadlock, and dashboard asset-ID test runtime

1. **F1 — Deadline-aware Python resolver and MCP fixtures:**
   - Implement `ResolveWithDeadline(goos string, getenv func(string) string, probe Probe, deadline time.Time) (string, []string, error)` in `agents-plugin-tool/internal/pythonresolve/pythonresolve.go`, keeping `Resolve` and `probeTimeout = 3 * time.Second` untouched, tracking `errors.Is(err, context.DeadlineExceeded)` per candidate prior to error aggregation, and retrying only timed-out candidates while `time.Until(deadline) > 0` without falling back to the 3s default when the deadline is exhausted.
   - Use the private lookup seam from (4575) to isolate candidate order from the host PATH. Add deterministic unit tests in `agents-plugin-tool/internal/pythonresolve/pythonresolve_test.go` for timeout-then-recovery, timeout followed by a working later candidate, permanent non-timeout failures, `WS_MCP_HOLDER_PYTHON` override, and exhausted deadline, keeping `TestProbePythonTimesOut` unchanged.
   - Update `agents-plugin-tool/internal/mcp/server_exec_locked_test.go`, `server_exec_hosted_test.go`, `server_exec_deadline_test.go`, and `server_exec_hosted_unix_test.go` to call `pythonresolve.ResolveWithDeadline(runtime.GOOS, os.Getenv, nil, wstestutil.WaitDeadline(t))` directly, preserving each site's fatal error handling.

2. **F2 — `wslock` Windows `sleep_forever` kernel wait:**
   - Replace `select {}` with `windows.WaitForSingleObject(windows.CurrentProcess(), windows.INFINITE)` + `t.Fatalf(...)` under `case "sleep_forever":` in `agents-plugin-tool/internal/wslock/anchor_windows_test.go:92-93`. Leave `caller_death_owner` and production `wslock` files untouched.

3. **F3 — Dashboard asset-ID payload helpers and fast exhaustive tests:**
   - Extract private `dashboardTemplateSource`, `dashboardAssetIDPayload` and `hashDashboardAssetIDPayload` from `agents-plugin-tool/internal/wsdashboard/pages.go:1054,1088-1099` with byte-for-byte identical output. Verify both marked payloads against the corresponding `a.data.ID` per (4576).
   - Refactor `TestAssetIDFollowsAssetContent` and `TestDevAssetsIDFollowsEverySourceFragment` in `agents-plugin-tool/internal/wsdashboard/assets_id_heavy_test.go` to keep baseline determinism/loader checks, real isolated single-file end-to-end rebuild checks covering every embedded and live asset category (including watcher publication and restore for live JS, CSS, tracker CSS, generated `.mjs`, and whiteboard `page*.css`), and one combined uniquely-probed (`\n/* ws-asset-id-probe-%03d */\n`) build per test verifying every enumerated asset/fragment appears in `dashboardAssetIDPayload` and individually alters `hashDashboardAssetIDPayload`. Keep `TestWhiteboardFragmentChangesFrameAsset` and `TestDevAssetsIDFollowsTheServedFiles` passing.

4. **Verification (from `agents-plugin-tool/`):**
   - `gofmt -l` on all touched Go files and `git diff --check`.
   - Native and `GOOS=windows GOARCH=amd64` `go vet` across `./internal/pythonresolve/...`, `./internal/wsext/...`, `./internal/mcp/...`, `./internal/wslock/...`, `./internal/wsdashboard/...`, `./internal/wstestutil/...`.
   - Windows test binary cross-compile check: `GOOS=windows GOARCH=amd64 go test -c -o /tmp/wslock-run6.test.exe ./internal/wslock && rm -f /tmp/wslock-run6.test.exe` and `GOOS=windows GOARCH=amd64 go test -tags heavy -c -o /tmp/wsdashboard-run6.test.exe ./internal/wsdashboard && rm -f /tmp/wsdashboard-run6.test.exe`.
   - `go test -race -count=5 -v ./internal/pythonresolve`.
   - `go test -race -count=1 -v -run '^(TestResolvePython.*|TestLaunchEnvOptionsUsesDefaultPathScan|TestLaunchEnvAndTrustConsentGuard)$' ./internal/wsext`.
   - `go test -race -count=1 -v -run '^TestDoExecLockedLargeStdoutKeepsPreview$' ./internal/mcp` (without `-short`).
   - `go test -tags heavy -race -count=1 -v -run '^(TestAssetIDFollowsAssetContent|TestDevAssetsIDFollowsEverySourceFragment|TestWhiteboardFragmentChangesFrameAsset|TestDevAssetsIDFollowsTheServedFiles)$' ./internal/wsdashboard` — record measured elapsed time for both refactored tests in `### Result` to verify order-of-magnitude speedup.
   - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards|TestWSTestUtilIsolationAndStdlibOnlyImports)$' ./internal/wstestutil`.
   - Check clean backport applicability onto `release/0.55.9` (`da5d0c4c6d74aa14de993ec900339e227fa435a1`) via `git merge-tree --write-tree -Xno-renames --merge-base=<base> da5d0c4c6d74aa14de993ec900339e227fa435a1 HEAD` and record result in `### Result`.
   - Obtain one clean independent `code-review-lite` pass on the complete diff before closing the ticket and reporting `done` + `next: merge`.

### Result (94819e5bba) - 2026-12-16

- `9718d60123` and `d48543ef37` added the opt-in resolver and switched the four MCP fixtures. Only first-pass timeouts qualify for an ordered retry under one deadline. The default probe checks the remaining budget again after the cache lookup. Failure preserves the original discovery diagnostics.
- `5d843b1867` keeps the Windows `sleep_forever` helper alive in a kernel wait until Job Object termination. The owner helper and accounting assertions are unchanged.
- `6c074955b6` and `94819e5bba` share the exact dashboard ID payload and template order. Six isolated embedded rebuilds and five live edit/restore cycles exercise the loaders. Each marked build checks parity and every marker independently using one reusable payload copy. The live batch stays in the temporary tree until cleanup.
- T0 remains transparent. Production Python discovery retains its three-second timeout (`internal/pythonresolve/pythonresolve.go:21-117`). The dashboard serializes the same data, templates and language scripts and takes the same first eight digest bytes (`internal/wsdashboard/pages.go:1054-1111`). A temporary logging overlay on `TestPagesAndStreamsCarryTheAssetID` showed `bd23b425cdd892bd` before and after extraction. No store or wire format changed.

Verification on macOS arm64 with Go 1.26.2 passed with zero skips and zero warnings.

| Heavy dashboard test | Inputs | `-tags heavy -race -count=1 -v` | Focused without race |
|---|---|---:|---:|
| `TestAssetIDFollowsAssetContent` | 253 embedded assets | 23.89s | 4.46s |
| `TestDevAssetsIDFollowsEverySourceFragment` | 250 live fragments | 29.93s | 13.62s |

The two race timings total 53.82s locally. Run 6 took 497.91s on Windows. The hosts differ, so a Windows rerun is still needed to measure the Windows speedup and exercise the native watcher and Job Object. The same heavy race run passed `TestWhiteboardFragmentChangesFrameAsset` (38.26s) and `TestDevAssetsIDFollowsTheServedFiles` (5.45s).

- `gofmt -l` on all nine Go files and `git diff --check` were clean. Native and Windows amd64 `go vet` passed for all six package groups. Both Windows test binaries cross-compiled, including the heavy dashboard tests.
- `go test -race -count=5 -v ./internal/pythonresolve` passed, including all nine injected cases and the unchanged production timeout test. The four selected extension tests and non-short `TestDoExecLockedLargeStdoutKeepsPreview` (22.17s) passed under `-race`. All four MCP fixture selectors passed without race. The wait ratchet, Windows static guards and test utility isolation checks passed.
- At code HEAD `94819e5bba362f76d2d48e19a69863e6b2e661d7`, `git merge-tree --write-tree -Xno-renames --merge-base=720d2d38d333e0264b1e3a0fe594905ac1484ab5 da5d0c4c6d74aa14de993ec900339e227fa435a1 HEAD` exited 0 against `release/0.55.9`, producing conflict-free tree `7868f26ac464f6e80571aa10741775fe89392ddb`. Both nine-file diffs had stable patch ID `892265ab7fb4f68ae4c66da0f504f19c12ae6e67`. No backport was applied.
- Independent `code-review-lite` and `code-review-performance:medium` each reviewed `720d2d38d3..94819e5bba` in one pass and reported no findings.

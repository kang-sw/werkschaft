---
title: "프론트엔드 컴포짓 예산 게이트 부하 인지 프레임 시간 리포팅 및 처리 ((4986)=a)"
related:
  261213-feat-frontend-composite-accumulation-budget-gate: follow-up-load-aware-opted-in-frame-ms
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2cafe4053a855dad
sage-review-completeness-reviewed: 2cafe4053a855dad
promoted: 2026-12-26
completed: 2026-12-26
---

# Composite Budget Gate Load-Aware Frame-Time Reporting and Handling

## Background

`261213-feat-frontend-composite-accumulation-budget-gate` introduces the browser composite accumulation budget gate (`agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs`, `testdata/composite-budget.json`, and `composite_budget_browser_test.go`). It measures `FireAnimationFrame` durations into `analyze().rafMs` (`profiles.optedIn.idle.rafMs`) and enforces the ceiling key `optedInFrameMsPerWindow = 300` ms.

On a quiet host (calibrated on a quiet M3 Max), `profiles.optedIn.idle.rafMs` measures `145.9–165.4 ms` (`~1.1 ms/frame`). Under concurrent non-ws host CPU load (`loadavg 8–17.5`), however, per-frame wall time rises to `2.7–5.1 ms` (`360–720 ms/window`) even when frame count (`raf`: `132–140`), single-frame peak (`maxRafMs < 50 ms`), and all deterministic checks (forced layouts, DOM/detached leaks, cache residency, view-switch bounds, and idle rAF) pass. `ws/exec.locked(exclusive: true)` serializes ws-managed jobs but cannot pause external host processes.

Currently `hostDescriptor()` in `composite-budget.browser.cjs` records `os.cpus()` (model and `cores: cpus.length`) but omits `os.loadavg()` and normalized per-frame timing (`rafMs / raf`), and `composite_budget_browser_test.go` checks only the subprocess exit status (it logs the combined output). Per Owner decision `(4986)=a` (2026-12-16), this post-drain follow-up adds host-load observability and clean load-aware handling for `optedInFrameMsPerWindow` without relaxing quiet-host or deterministic enforcement.

## Decisions

- `(4986)=a` — Keep `optedInFrameMsPerWindow = 300` ms strictly enforced on quiet hosts; do not loosen the quiet-host wall-clock budget.
- `(4986)=a` — Keep all deterministic checks (forced layouts, DOM/detached leaks, cache bounds, view-switch checks, idle rAF, frame count, and `maxRafMs`) strictly enforced regardless of host load.
- `(4986)=a` — Capture host `loadavg`, CPU core count, and normalized per-frame `rafMs/frame` in the composite gate report artifact, and design load-aware reporting/handling for `optedInFrameMsPerWindow` as a post-drain follow-up.

- `(4435)=a` — Confirmed by Owner WB `(7675)=a` (2026-12-26): downgrade an `optedInFrameMsPerWindow` breach to a structured warning on busy hosts only when the busy threshold is exceeded and `raf`, `maxRafMs`, and all deterministic checks pass; quiet hosts remain strict at `300` ms, with the busy-host caveat recorded in the report and test output.
- `Rejected:` `(4435)=b` — Apply a load-normalized wall-clock ceiling (or `rafMs/frame` scaling factor) on busy hosts.
- `Rejected:` `(4435)=c` — Report host-load diagnostics only while still failing on `> 300` ms regardless of host load.
- `(4436)=a` — Confirmed by Owner WB `(7676)=a` (2026-12-26): use `os.loadavg()` on Unix and treat Windows `[0, 0, 0]` / unavailable loadavg as quiet-host with strict `300` ms enforcement, tagging `loadSource` in the report without WMI/PowerShell polling.
- `Rejected:` `(4436)=b` — Bracket `os.cpus()` tick snapshots around the measurement window to derive a shared cross-platform busy-host signal.
- Owner lifted the drain-first backlog hold on 2026-12-26 (`(7675)=a`, `(7676)=a`) for immediate `ready/` promotion; the ticket remains in `todo/` for the ticket-handler to promote next.
- `(8840)` [announced] — Busy-host threshold: a host is busy when the sampled 1-minute load average exceeds half the logical core count (`loadavg[0] > os.cpus().length / 2`), the threshold cited in the Owner-confirmed `(4435)` queue context ("for example, `loadavg > cores / 2`", commit `466d1a09ea` parent text). Freeze the ratio (`0.5`) as a named key in `testdata/composite-budget.json` `measurement` (not `ceilings`, so `CEILING_KEYS` stays unchanged) and never derive it per run. On the 16-core calibration host this classifies the observed flaky runs (`loadavg 8–17.5`) as busy only above `8`.
- `(8841)` [technical] — Sample `os.loadavg()` immediately before and after the opted-in visible idle trace window and use the larger 1-minute value for the busy verdict, over a single snapshot in `hostDescriptor()` at browser launch — `report.host` is captured before either profile runs (`composite-budget.browser.cjs` main IIFE), minutes before the opted-in idle window, so a launch-time snapshot does not describe the measured window. `hostDescriptor()` may still record a launch-time snapshot for context.
- `(8842)` [technical] — Put the busy-host downgrade verdict in a pure function exported from `testdata/composite-classify.cjs` and cover cases (a)–(c) in `testdata/composite-classify.test.cjs` (run by `TestCompositeClassifierCases`), over a new standalone test script — it follows the existing pure-verdict pattern (`rangeVerdict`, `abortVerdict`, `retentionChecks`) and Go runner (`runNodeTestSuite`) without a browser.
- `(8843)` [technical] — Evaluate the downgrade once at the end of an enforced run over the complete failure set (a downgrade applies only when the sole remaining failure is the opted-in `optedInFrameMsPerWindow` check and the host is busy), and route a downgraded breach to a separate `report.warnings` array plus a `COMPOSITE-BUDGET WARN` output line instead of `failures`, over per-check downgrading at `check()` time — the `(4435)=a` condition requires every deterministic check across both profiles to pass, which is only known after `runProfile` completes for both profiles. The check row keeps its observed value and limit and records the downgrade reason (busy-host caveat) so the report artifact explains the exit-0 outcome. The verdict is computed **before** the final `writeReport()` call in the main IIFE (today `writeReport()` precedes the failure evaluation), so the written artifact carries the warning. The pure verdict takes structured input, never the opaque `failures` strings: the check rows of every profile (`report.profiles[*].checks`, `{ name, ok, observed, limit }`), each profile's `error`, the `failures` count, and the load sample. It downgrades only when exactly one check row is failing, that row is `optedIn` / `opted-in visible: frame callback ms per window`, `failures.length === 1`, no profile has `error` (an aborted profile already adds a failing `profile completed` row), and the busy verdict holds. A SIGTERM-stopped run never downgrades.
- `(8844)` [technical] — Busy-host caveat visibility in test output: `TestCompositeAccumulationBudgetBrowser` scans the script output for `COMPOSITE-BUDGET WARN` lines and re-emits them as a dedicated `t.Logf("busy-host caveat: ...")` summary after the full output log, and the designated invocation gains `-v` (in `ai-docs/manuals/frontend-authoring.md` gate section and this ticket's verification) so a passing downgraded run shows the caveat, over relying on the JSON artifact alone — `go test` without `-v` drops `t.Log` output from passing tests, and `(4435)=a` requires the caveat in the test output.
- `(8845)` [technical] — Pinned names and fail-closed guards: the busy ratio is `measurement.busyLoadPerCore` (`0.5`) in `testdata/composite-budget.json`; a missing or non-numeric value makes the host quiet (strict `300` ms). `loadSource` is `os.loadavg` (Unix sample), `unavailable-win32` (`process.platform === 'win32'`, detected by platform rather than by `[0, 0, 0]` alone), or `unavailable` (`os.loadavg()` throws or returns non-finite values); any `unavailable*` source is quiet. Report fields: `report.host.loadavg` and `report.host.loadSource` (launch snapshot); `profiles.optedIn.idle.rafMsPerFrame` (`rafMs / raf`, `null` when `raf` is `0`); `profiles.optedIn.idle.load` = `{ source, before, after, sampled1m, cores, busyLoadPerCore, threshold, busy }` so every downgrade is auditable against the sampled values and threshold; `report.warnings` entries `{ profile, check, observed, limit, reason }`. The gate's own Chromium load contributing to the 1-minute average is accepted under `(4435)=a`/`(8840)` and made auditable by these fields.

## Constraints

- Post-drain priority: Owner lifted the drain-first backlog hold on 2026-12-26 (`(7675)=a`, `(7676)=a`) for immediate `ready/` promotion; this ticket-handler pass promotes it to `ready/` on 2026-12-26 (the "remains in `todo/`" note under Decisions records the pre-promotion state).
- Prerequisite: `261213-feat-frontend-composite-accumulation-budget-gate` has landed (`.done/`, completed 2026-12-17; merged to `develop` at `b8a5e518f0`).
- Compatibility: test/harness-internal (`testdata/composite-budget.browser.cjs`, `testdata/composite-budget.json`, `composite_budget_browser_test.go`); additive JSON report fields preserve existing consumers (T0).
- Scope: the downgrade applies only to `optedInFrameMsPerWindow`. Other load-sensitive observations (for example the opted-out idle bottom-bar refit rAF check reading `2/1` at load 11–12) stay strict and are out of scope.
- Calibration (`WS_COMPOSITE_CALIBRATE`) and narrowed (`WS_COMPOSITE_PROFILES`) runs keep their current semantics; the downgrade never applies to them.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Reference: `ai-docs/manuals/frontend-authoring.md` documents the composite gate's designated invocation and frozen-ceiling rule ("never derived per run"); not a declared `### Implementation Conventions` row for these testdata paths.

## Post-Merge Observations (261213 landing)

Factual context recorded after the prerequisite landed; these are observations and follow-ups, not new decisions.

- Prerequisite `261213-feat-frontend-composite-accumulation-budget-gate` landed on `develop` at `b8a5e518f01e664811780d2ae2f5e3051395ab36`: 243/243 enforced checks PASS, 4/4 negative controls FAIL, and the 4-lens review (`d9767fc6-01-findings.md`) is clear.
- Observed load-sensitive / headroom follow-ups from that merge:
  - Load-sensitive opted-out visible idle bottom-bar refit rAF (2/1 at host load 11–12).
  - Opted-in renderer-beyond ~5% headroom (`66,598 / 70,000`).
  - Minor M19 listener-level abort/drain coverage follow-up (`composite-classify.test.cjs:145`).
  - `size_soft_limit` advisory on `wswhiteboard/assets/stream-view.js` (41.1 KiB) — informational advisory from the landing review.

## Prior Decisions

- cf59860f16 (2026-12-16, commit): "Owner caps are unchanged: optedInFrameMsPerWindow 300 ((4986)=a). It is load-sensitive (observed 86-632 ms); load-aware handling belongs to follow-up 261216-feat-composite-budget-load-aware-frame-ms." — bearing: supports
- be8ac15e1c (2026-12-16, commit): "The owner settled 4970,4985,4986=a (2026-12-16). The ambientRefitFlush carve-out is confirmed (2 -> 0 under 261215-refactor-board-rail-scroll-scheduler-migration), and optedInFrameMsPerWindow stays st[rict]" — bearing: constrains
- 261213-feat-frontend-composite-accumulation-budget-gate (2026-12-16, Result (7a1ed96aef)): "Load-aware duration handling: Handed to 261216-feat-composite-budget-load-aware-frame-ms." — bearing: supports
- 4588ec8bb6 (2026-12-17, commit): "Gate observations carried to 261216-feat-composite-budget-load-aware-frame-ms: the opted-out idle bottom-bar refit rAF check (cap 1) reads 2 at loadavg 11-12; the opted-in renderer-beyond-ledger inter[...]" — bearing: constrains
- ea755afeee (2026-12-16, commit): "Diagnostics only, all under WS_COMPOSITE_INVALIDATIONS=1 (DIAG); no ceiling reads them, and the gated run does not set the flag." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | testdata/composite-budget.browser.cjs, testdata/composite-classify.cjs, testdata/composite-classify.test.cjs, testdata/composite-budget.json, composite_budget_browser_test.go, ai-docs/manuals/frontend-authoring.md gate invocation |
| scope.surface | internal | test harness only under agents-plugin-tool/internal/wsdashboard testdata and browser-tagged test; no production asset or MCP surface |
| scope.new_public_symbol | no | new pure verdict export lives in testdata/composite-classify.cjs module.exports, test-internal |
| scope.new_type_contract | no | additive report fields (host loadavg, loadSource, rafMsPerFrame, warnings) in the test report artifact, T0 per Constraints |
| scope.test_surface | existing | composite-classify.test.cjs via TestCompositeClassifierCases (composite_budget_browser_test.go L174-176) and TestCompositeAccumulationBudgetBrowser (L209) |
| complexity.reuse_points | confirmed | hostDescriptor() cjs L98-103, check() L299-303, failures L51, analyze() rafMs/raf L817-885, composite-classify.cjs rangeVerdict/abortVerdict L157-179, runNodeTestSuite board_snap_deck_test.go L11 |
| complexity.side_effect_risk | moderate | changes gate exit semantics: a wrong busy verdict or downgrade scope could mask a real optedInFrameMsPerWindow regression or a deterministic failure |
| risk.correctness | moderate | downgrade must apply only when optedInFrameMsPerWindow is the sole failure across both profiles and must run before writeReport at cjs L2180; final failure evaluation at cjs L2189-2193 |
| risk.fit | low | policy settled by (4435)=a and (4436)=a plus (8840)-(8845); single touched gate path cjs L2065 |
| risk.test | moderate | busy and quiet branches need pure unit coverage because the real browser gate outcome depends on ambient host load |
| risk.security_or_contract | low | test-only harness, additive report JSON, no shipped surface or persistent store |

## Phases

### Phase 1: Add host load observability and load-aware `optedInFrameMsPerWindow` handling

1. Extend the composite gate report in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs` (`hostDescriptor()`, measurement metadata, and `profiles.optedIn.idle`) to record host `loadavg` with `loadSource` (`(4436)=a`), the opted-in idle-window load samples (`(8841)`), and normalized per-frame wall time (`rafMs / raf`), using the field names pinned in `(8845)` and keeping all existing report fields intact. CPU core count is already recorded as `report.host.cores` (`hostDescriptor()`); reuse it as the busy-threshold denominator.
2. Implement the settled `(4435)`, `(4436)`, and `(8840)`–`(8843)` load-aware reporting/handling policy strictly scoped to `optedInFrameMsPerWindow`: the pure verdict in `testdata/composite-classify.cjs`, its use at the end of an enforced run in `composite-budget.browser.cjs`, the frozen busy-load ratio in `testdata/composite-budget.json` `measurement`, the `COMPOSITE-BUDGET WARN` re-emission in `composite_budget_browser_test.go` and the `-v` designated invocation in `ai-docs/manuals/frontend-authoring.md` (`(8844)`), preserving strict `300 ms` quiet-host enforcement and unconditional enforcement of all deterministic checks plus `raf` and `maxRafMs`.
3. Verification:
   - Automated unit/script tests in `testdata/composite-classify.test.cjs` covering: (a) quiet-host `optedInFrameMsPerWindow > 300 ms` fails strictly (including `unavailable-win32` / `unavailable` load sources and a missing `busyLoadPerCore`), (b) busy-host behavior matches the settled `(4435)`/`(4436)`/`(8840)` rule with host load and normalized `rafMs/frame` emitted in the report, and (c) deterministic check, `raf`, `maxRafMs`, aborted-profile (`error`), or SIGTERM failures still fail regardless of host load, including when they co-occur with an `optedInFrameMsPerWindow` breach. Run from `agents-plugin-tool/`: `go test -count=1 -run '^TestCompositeClassifierCases$' ./internal/wsdashboard` (no `-race`; test-harness-only change).
   - Browser gate check (designated invocation from `agents-plugin-tool/`, via `ws/exec.locked` with `exclusive: true`): `WS_REQUIRE_BROWSER_GATE=1 WS_PLAYWRIGHT_MODULE=<playwright module dir> go test -tags browser -count=1 -v -timeout 25m -run '^TestCompositeAccumulationBudgetBrowser
 ./internal/wsdashboard` passes on a quiet host and emits the new host-load and normalized per-frame fields in the report output. A downgraded busy-host run (if observed) must show the `busy-host caveat:` log line and the `report.warnings` entry; the downgrade path itself is otherwise covered by the unit tests above.

### Result (e5273f1553) - 2026-12-26

Landed in `e5273f1553` (range `d153acbafc..e5273f1553`, test harness and manuals only; no production asset, frontendcontract allowlist, or `DebtCeiling` change):

- `testdata/composite-classify.cjs`: new pure, fail-closed helpers. `loadSample(platform, read)` tags `os.loadavg`, `unavailable-win32` (by platform), or `unavailable` (throw or non-finite). `hostLoad(before, after, cores, busyLoadPerCore)` produces `{ source, before, after, sampled1m, cores, busyLoadPerCore, threshold, busy }`, using the larger 1-minute sample; any unavailable source, bad ratio, or bad core count is quiet. `rafMsPerFrame(rafMs, raf)` returns `null` without frames. `frameMsDowngrade({ run, profiles, failureCount, load })` downgrades only when all of these hold: `run === 'enforced'`; both profiles are present with no `error`; exactly one check row fails and `failureCount === 1`; that row is `optedIn` / `opted-in visible: frame callback ms per window` with a finite observed value above its limit; the `raf` and `maxRafMs` rows exist and pass; and busy is re-derived from `sampled1m > threshold` with source `os.loadavg`.
- `testdata/composite-budget.browser.cjs`: `report.host.loadavg` and `loadSource` (launch snapshot); `profiles.*.idle.rafMsPerFrame`; `profiles.optedIn.idle.load` from samples taken immediately before and after the opted-in idle trace. The verdict is evaluated once after both profiles and before `writeReport()`. A downgrade sets `report.warnings[]` to `{ profile, check, observed, limit, reason }`, annotates the row with `downgraded`, clears the single failure, and prints a `COMPOSITE-BUDGET WARN` line. Calibration (`run: 'calibrate'`) and `WS_COMPOSITE_PROFILES` (`run: 'narrowed'`) runs never downgrade, and the SIGTERM path never calls the verdict.
- `testdata/composite-budget.json`: `measurement.busyLoadPerCore = 0.5`. `CEILING_KEYS` and `optedInFrameMsPerWindow = 300` are unchanged.
- `composite_budget_browser_test.go`: re-logs each `COMPOSITE-BUDGET WARN` line as `busy-host caveat: ...` after the full output; the designated invocation gains `-v`, and the same change is mirrored in `ai-docs/manuals/frontend-authoring.md` (with a short busy-host caveat paragraph) and `ai-docs/manuals/testing.md`.

Verification:

- `node --test testdata/composite-classify.test.cjs`: 44/44 pass. New cases cover (a) quiet, `unavailable-win32`, `unavailable`, missing or invalid `busyLoadPerCore`, at-threshold, and forged-load strict failures; (b) the busy-host downgrade and warning fields, plus the `hostLoad` and `rafMsPerFrame` report values; (c) deterministic, `raf`, `maxRafMs`, aborted-profile (with and without its row), extra (SIGTERM-style) failure, missing guard rows, and calibrate/narrowed/stopped/partial runs, each alone and with a frame-ms breach.
- `go test -tags browser -count=1 -run '^TestCompositeClassifierCases$' ./internal/wsdashboard`: PASS. Note: this test lives in a `//go:build browser` file, so the plan's command without `-tags browser` reports `[no tests to run]`.
- `go vet -tags browser ./internal/wsdashboard`: clean. `go test -count=1 ./internal/frontendcontract`: ok.
- Designated gate (`exec.locked` exclusive, headless, HEAD `e5273f1553` clean, `-v -timeout 25m`): **FAIL (1)** in 782 s on a busy host (loadavg 8–14, 16 cores). The sole failure is optedIn `pure scroll #bcol: scheduler read-pass flushes`, observed `{flushes: 2, layouts: 2, maxPerFlush: 1}` against limit `bcolSchedulerFlush = 1`. The new fields were emitted as designed: `host {cores 16, loadavg [8.20, 11.34, 12.98], loadSource os.loadavg}`; `optedIn.idle {raf 127, rafMs 66.4, maxRafMs 6, rafMsPerFrame 0.52, load {before 14.42, after 13.59, sampled1m 14.42, threshold 8, busy true}}`; `warnings []`, which is correct because frame-ms passed and a deterministic failure never downgrades. The quiet-host pass criterion is unmet because no quiet host was available. The `#bcol` failure is disjoint from this diff: the browser-script hunks run before both profiles (one synchronous `os.loadavg()` in `hostDescriptor`), in the opted-in idle window (two synchronous samples), or after both profiles, while the `#bcol` pure-scroll trace runs earlier in `runProfile`. Main owns a follow-up to rerun the gate on develop on a quiet host, to classify it as pre-existing/load-sensitive or a regression from 261215-perf (`c9d1c6239e`).

Review: lite, by a lead-selected independent read-only reviewer over `d153acbafc..e5273f1553`. Verdict clean (`escalation: none`, receipt recorded). Two Minor findings were deferred: the check-name coupling (a rename of the frame-ms `check()` string in `composite-budget.browser.cjs` would silently disable the downgrade; this fails closed and is not unit-detected), and self-load on low-core hosts tipping the `0.5` ratio (accepted by `(8845)` and auditable in `idle.load`).

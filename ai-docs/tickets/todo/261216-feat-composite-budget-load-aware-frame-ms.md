---
title: "프론트엔드 컴포짓 예산 게이트 부하 인지 프레임 시간 리포팅 및 처리 ((4986)=a)"
blocked-by:
  - 261213-feat-frontend-composite-accumulation-budget-gate
related:
  261213-feat-frontend-composite-accumulation-budget-gate: follow-up-load-aware-opted-in-frame-ms
---

# Composite Budget Gate Load-Aware Frame-Time Reporting and Handling

## Background

`261213-feat-frontend-composite-accumulation-budget-gate` introduces the browser composite accumulation budget gate (`agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs`, `testdata/composite-budget.json`, and `composite_budget_browser_test.go`). It measures `FireAnimationFrame` durations into `analyze().rafMs` (`profiles.optedIn.idle.rafMs`) and enforces the ceiling key `optedInFrameMsPerWindow = 300` ms.

On a quiet host (calibrated on a quiet M3 Max), `profiles.optedIn.idle.rafMs` measures `145.9–165.4 ms` (`~1.1 ms/frame`). Under concurrent non-ws host CPU load (`loadavg 8–17.5`), however, per-frame wall time rises to `2.7–5.1 ms` (`360–720 ms/window`) even when frame count (`raf`: `132–140`), single-frame peak (`maxRafMs < 50 ms`), and all deterministic checks (forced layouts, DOM/detached leaks, cache residency, view-switch bounds, and idle rAF) pass. `ws/exec.locked(exclusive: true)` serializes ws-managed jobs but cannot pause external host processes.

Currently `hostDescriptor()` in `composite-budget.browser.cjs` records `os.cpus()` but omits `os.loadavg()` and normalized per-frame timing (`rafMs / raf`), and `composite_budget_browser_test.go` checks only the subprocess exit status. Per Owner decision `(4986)=a` (2026-12-16), this post-drain follow-up adds host-load observability and clean load-aware handling for `optedInFrameMsPerWindow` without relaxing quiet-host or deterministic enforcement.

## Decisions

- `(4986)=a` — Keep `optedInFrameMsPerWindow = 300` ms strictly enforced on quiet hosts; do not loosen the quiet-host wall-clock budget.
- `(4986)=a` — Keep all deterministic checks (forced layouts, DOM/detached leaks, cache bounds, view-switch checks, idle rAF, frame count, and `maxRafMs`) strictly enforced regardless of host load.
- `(4986)=a` — Capture host `loadavg`, CPU core count, and normalized per-frame `rafMs/frame` in the composite gate report artifact, and design load-aware reporting/handling for `optedInFrameMsPerWindow` as a post-drain follow-up.

## Open Decision Queue

Last ID: (4436)

- (4435) [open] [policy] Busy-host threshold and enforcement mode for `optedInFrameMsPerWindow`
  - Context: Concurrent external host CPU load (`loadavg 8–17.5`) pushes `profiles.optedIn.idle.rafMs` to `360–720 ms` while `raf`, `maxRafMs`, and all deterministic invariants pass. Decide how `composite-budget.browser.cjs` should handle `optedInFrameMsPerWindow` breaches under elevated host load (for example, `loadavg > cores / 2`).
  - Options:
    - a: Downgrade `optedInFrameMsPerWindow` failure to a structured warning (keeping exit 0) only when host load exceeds the busy threshold AND `raf`, `maxRafMs`, and all deterministic checks pass, while recording the busy-host caveat in the report and test output.
    - b: Apply a load-normalized wall-clock ceiling (or `rafMs/frame` scaling factor) on busy hosts and still fail if the normalized ceiling is exceeded.
    - c: Report host load diagnostics only without relaxing exit-code enforcement (fail on `> 300 ms` regardless of host load).
  - Recommendation: a — eliminates false-negative flakes from unrelated external processes while preserving strict `300 ms` enforcement on quiet hosts and strict failure on every deterministic invariant.
- (4436) [open] [policy] Cross-platform host load signal on Windows (`os.loadavg()` returns `[0, 0, 0]`)
  - Context: Node's `os.loadavg()` always returns `[0, 0, 0]` on Windows, so a Unix `loadavg`-only check cannot detect busy Windows hosts.
  - Options:
    - a: Use `os.loadavg()` on Unix and treat `[0, 0, 0]` / unavailable loadavg on Windows as quiet-host (strict `300 ms` enforcement), tagging `loadSource` in the report without adding WMI/PowerShell polling.
    - b: Measure cross-platform host CPU utilization via bracketing `os.cpus()` tick snapshots around the measurement window so macOS, Linux, and Windows share one busy-host signal.
  - Recommendation: a — keeps the browser harness simple and zero-dependency while leaving the door open to tick-based sampling if Windows flakes appear.

## Constraints

- Post-drain priority: keep in `todo/` until active drain work finishes (`(4986)=a`, `pref.drain-first-and-dogfood-batch-triage`).
- Prerequisite: blocked on `261213-feat-frontend-composite-accumulation-budget-gate` landing on `develop` first.
- Compatibility: test/harness-internal (`testdata/composite-budget.browser.cjs`, `testdata/composite-budget.json`, `composite_budget_browser_test.go`); additive JSON report fields preserve existing consumers (T0).
- Implementation manuals (`AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`

## Post-Merge Observations (261213 landing)

Factual context recorded after the prerequisite landed; these are observations and follow-ups, not new decisions.

- Prerequisite `261213-feat-frontend-composite-accumulation-budget-gate` landed on `develop` at `b8a5e518f01e664811780d2ae2f5e3051395ab36`: 243/243 enforced checks PASS, 4/4 negative controls FAIL, and the 4-lens review (`d9767fc6-01-findings.md`) is clear.
- Observed load-sensitive / headroom follow-ups from that merge:
  - Load-sensitive opted-out visible idle bottom-bar refit rAF (2/1 at host load 11–12).
  - Opted-in renderer-beyond ~5% headroom (`66,598 / 70,000`).
  - Minor M19 listener-level abort/drain coverage follow-up (`composite-classify.test.cjs:145`).
  - `size_soft_limit` advisory on `wswhiteboard/assets/stream-view.js` (41.1 KiB) — informational advisory from the landing review.

## Phases

### Phase 1: Add host load observability and load-aware `optedInFrameMsPerWindow` handling

1. Extend the composite gate report in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.browser.cjs` (`hostDescriptor()`, measurement metadata, and `profiles.optedIn.idle`) to record host `loadavg`, CPU core count (`os.cpus().length`), and normalized per-frame wall time (`rafMs / raf`), keeping all existing report fields intact.
2. Implement the settled `(4435)` and `(4436)` load-aware reporting/handling policy strictly scoped to `optedInFrameMsPerWindow` in `composite-budget.browser.cjs` (and any matching schema/logging updates in `composite-budget.json` and `composite_budget_browser_test.go`), preserving strict `300 ms` quiet-host enforcement and unconditional enforcement of all deterministic checks plus `raf` and `maxRafMs`.
3. Verification:
   - Automated unit/script tests covering: (a) quiet-host `optedInFrameMsPerWindow > 300 ms` fails strictly, (b) busy-host behavior matches the settled `(4435)`/`(4436)` rule with host load and normalized `rafMs/frame` emitted in the report, and (c) deterministic check or `maxRafMs` failures still fail regardless of host load.
   - Browser gate check (`go test -tags browser -run TestCompositeBudget ./internal/wsdashboard/...`) passes on a quiet host and emits the new host-load and normalized per-frame fields in the report output.

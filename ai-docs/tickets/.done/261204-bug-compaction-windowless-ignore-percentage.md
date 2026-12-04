---
title: "압축 임계치: window=0일 때 percentage 무시 및 절대 토큰 상한 유지"
completed: 2026-12-04
---

# Compaction Thresholds: Ignore Percentage and Preserve Absolute Token Floor When window=0

## Background

When a model or provider omits the context window (`ctx.Window <= 0`, such as local `werk` providers before `/v1/models` probing completes or endpoints that do not advertise `max_model_len`), compaction thresholds with absolute token floors are silently disabled:

- `Threshold.Point(window)` (`agents-plugin-tool/internal/wsconfig/compaction.go:100-109`) returns `+Inf` when `window <= 0`, discarding `t.Tokens` even for dual thresholds such as `70%|200k` or `80%|500k`.
- `observeCompaction` (`agents-plugin-tool/internal/wsagent/compaction.go:840`) returns early on `ctx.Window <= 0`, skipping observation entirely.
- `compactMilestones` (`L678`), `workerCompactionBands` (`L699`), and `usageCompaction` (`L743`) also short-circuit on `window <= 0`.

Observed live when `qwen4-35b-a3b-fp8` ran to `258,680` tokens with zero 200K advisory nudge and zero hard compaction.

## Decisions

- **Compatibility Tier:** T0 (transparent) — internal threshold evaluation and steer text formatting only; no MCP, wire, or on-disk store shape changes.
- **Track:** Track B (`todo/` handoff directly to Main for lightweight delegate and close citing the commit).
- **Windowless threshold evaluation:** When `window <= 0`, ignore `t.Percent` and return `float64(t.Tokens)` if `t.Tokens > 0`, otherwise `+Inf` (so percent-only thresholds such as `70%` stay disabled when the window is unknown).
- **`checkUsageDropCompaction` (`L890`):** Keep the usage-drop ratio check working when `used > 0` without relying on `window` (relax or decouple the `window <= 0` guard cleanly so sudden usage drops are still detected when `window == 0`).
- **Percentage formatting without a denominator (`L1402`, `L2148-2155`):** Never print `(+Inf%)` and never silently drop a soft nudge when `denom <= 0`; omit the percentage suffix when `c.compactWindow <= 0` or `denom <= 0`.

## Phases

### Phase 1: Ignore percentage and honor absolute token caps when `window <= 0`

Update threshold evaluation, compaction observation, and nudge/hard-compaction formatting across two Go packages, with unit tests:

1. `agents-plugin-tool/internal/wsconfig/compaction.go:100-109` (`Threshold.Point(window)`):
   - When `window <= 0`, ignore `t.Percent`; return `float64(t.Tokens)` if `t.Tokens > 0`, else `+Inf`.
2. `agents-plugin-tool/internal/wsagent/compaction.go`:
   - `L840` (`observeCompaction`): remove `|| ctx.Window <= 0`; store `float64(max(ctx.Window, 0))` in `c.compactWindow`.
   - `L678` (`compactMilestones`), `L699` (`workerCompactionBands`), `L743` (`usageCompaction`): remove `|| window <= 0` guards (all three already handle `math.IsInf(soft)` and `math.IsInf(hard)` safely).
   - `L890` (`checkUsageDropCompaction`): relax `window <= 0` so the ratio check continues to work when `used > 0` without relying on `window`.
   - `L1402` (`stageHardCompaction` when `compactUnsupported() != ""`): guard `c.compactWindow > 0` before computing `c.compactTokens/c.compactWindow*100` to avoid printing `(+Inf%)`.
   - `L2148-2155` (`stageCompactionNudge`): when `!(denom > 0)` (for example `advisory="70%|200k"` with percent-only `hard="80%"` and `window == 0`), do not return early; emit the soft nudge omitting `(%.0f%%)` (using `soft` cleanly without a percentage).
3. Unit tests in `agents-plugin-tool/internal/wsconfig/compaction_test.go` and `agents-plugin-tool/internal/wsagent/worker_compaction_test.go`:
   - `Threshold.Point(0)` for `70%|200k` (`200000`), `80%|500k` (`500000`), and `70%` (`+Inf`).
   - `observeCompaction` + `workerCompactionBands` + `aboveCompactHard` with `Window: 0`.
   - No `+Inf%` in `stageHardCompaction` when `compactWindow == 0`.
   - Soft nudge still fires in `stageCompactionNudge` when `hard` is percent-only and `Window == 0`.

Verification: run targeted Go unit tests for `internal/wsconfig` and `internal/wsagent` on `w5090` via `sys_lock.sh`.


## Resolution (2026-12-04)

Implemented in 9e1073d7dda7677eda5e9f8b2d76a7287722aefe (T0). Unknown windows now preserve absolute token caps while percentage-only thresholds remain disabled. Observation, milestones, usage metadata, usage-drop detection, and percentage-free guidance are covered by regression tests. Updated the existing native fallback threshold expectation to match the resolved absolute cap.

Verification on w5090: targeted wsconfig/wsagent race tests PASS (wsagent 37.667s), full wsconfig race suite PASS (23.950s), Windows amd64 vet PASS; remote command exited 0. git diff --check clean. Independent code-review-lite review of develop...HEAD: CLEAN (b229f948-01-findings.md). No merge, push, or release performed.

---
title: 우하단 주 단위 사용량 탐침 일간 소모율(%/d) 표시 추가
---

# Weekly Usage Probe Daily Burn Rate (`m.n%/d`)

## Background

The bottom-right dashboard plan-usage pill (`.usage-toggle` in `#shell-bottom #slot-bot-right`, powered by `WsUsage` in `agents-plugin-tool/internal/wsdashboard/assets/usage*.js` and served by `GET /rail/usage`) displays each active provider's 5-hour and 7-day utilization percentage alongside its cumulative pace delta (`±n%` relative to linear elapsed budget).

While `±n%` shows whether cumulative weekly consumption is ahead of or behind schedule, it does not show how fast the weekly quota is currently being burned over recent hours or whether the current burn rate will exhaust the remaining quota before the weekly reset.

Timestamped `float64` utilization history (`asOf`, `resetsAt`, `percent`) is already persisted for 35 days (`12,500`-row cap per `(harness, group, kind)`) across daemon restarts in SQLite `wsmeta.usage_samples` (and JSON fallbacks) for Claude, Codex (including unified `codex_openai`), and AgY (`gemini`, `claude_gpt`), recording new samples whenever `asOf` advances even when the percentage is unchanged.

## Decisions

- **Weekly probe daily burn rate specification (Owner request 2026-12-24 16:08 KST):**
  - Alongside `±n%` on bottom-right **weekly (`seven_day`)** probes (`claude`, `codex` / `codex_openai`, `agy` groups `gemini` and `claude_gpt`), display a rolling 6-hour daily burn rate formatted as `m.n%/d` (1 decimal place, floored at `0.0%/d`).
  - Scope exclusions: do not display on 5-hour (`five_hour`) windows or on the USD-based OpenRouter footer summary; standalone non-unified `werk_openai` lacks persisted history and gracefully omits the burn rate.
  - Anchor the rolling window at the active sample timestamp `t_now = w.asOf`, looking back up to 6 hours (`t_target = t_now - 6h`) within the **current continuous monotonic segment** (breaking on `resetsAt` change or any utilization drop such as reset credits so resets and refunds never produce negative or distorted rates). Linearly interpolate between the bracketing samples around `t_target` when history spans `>= 6h`.
  - When continuous refresh history in the current segment is shorter than 6 hours (`1h <= Δt < 6h`), compress the denominator to the observed span `Δt`: `rate = max(0, (p_now - p_earliest) / (Δt / 24h))`.
  - Follow existing staleness suppression: when the reading is stale/unreported (`now - w.asOf > 30m`, where `.usage-pace` is omitted), omit `m.n%/d` as well.
  - Include the computed burn rate, effective observation window (e.g. `6h` or compressed `2.3h`), and remaining-week sustainable budget context in the hover tooltip.
- **(7284) — Early-history floor (`< 1h` continuous span):**
  - When the current continuous observation span `Δt` is under 1 hour and at least 2 samples exist in the segment, clamp the denominator to `max(1h, Δt)` (1-hour floor) and display `m.n%/d` immediately so early spikes are dampened without blanking the reading for an hour. Omit `m.n%/d` only when fewer than 2 samples exist in the current continuous segment (`Δt == 0`).
  - *Rejected:* Hiding `m.n%/d` completely until `Δt >= 1h`.
- **(7285) — Dynamic remaining-budget color threshold and 2-stage narrow-screen hiding:**
  - **Color threshold (`(rest-quota / rest-day) %/d`):** Judge color dynamically against the remaining-week sustainable daily budget `rest_quota / rest_days`, where `rest_quota = max(0, 100 - w.percent)` and `rest_days = (w.resetsAt - w.asOf) / 86400000`. Evaluate safely without division-by-zero as `burn_rate * rest_days > rest_quota` (for `rest_days > 0`):
    - Over (`burn_rate * rest_days > rest_quota`, projected to exhaust 100% before weekly reset): `--wb-fail` (`.over`).
    - Within remaining budget (`burn_rate * rest_days <= rest_quota`, projected to last until weekly reset): `--wb-ok` (`.under`).
    - Missing `resetsAt` (`0`): neutral muted color (`--wb-muted-fg`).
  - **2-stage progressive hiding in `#shell-bottom`:** Adding `m.n%/d` widens `.usage-toggle` by ~120–170px across active providers. Extend `botWatch()` (`assets/rail.js`) so that when the full pill exceeds `.bot-usage-room`, stage 1 hides the burn-rate spans first (preserving the base `5h / 주 % ±n%` pill, while keeping burn rate visible in hover tooltips and popover), and stage 2 collapses to the 24px `.usage-mini` icon (`.bu`) only if even the base pill does not fit.
  - *Rejected:* Static 14.3%/d (`100/7`) color threshold; neutral-only coloring; single-stage all-or-nothing collapse to `.usage-mini`.

## Constraints

- **Release compatibility (`T0` — transparent):** Strictly additive (`ai-docs/manuals/release-compatibility.md`). Optional `omitempty` JSON fields on `GET /rail/usage` `planUsageWindow` (no SQLite DDL or persisted history file schema change) are ignored by older clients.
- **Performance (`ai-docs/manuals/performance.md`):** Zero new background polling goroutines and zero additional disk I/O on `/rail/usage` — compute solely from existing in-memory loaded history (`s.hist`, `s.agyHist`).
- **Footer redraw integrity:** Include the burn-rate value, effective window, and color state in `footerSig()` (`agents-plugin-tool/internal/wsdashboard/assets/usage-icons.js`) so `drawFooter()` never skips updates when `percent` and `±n%` remain unchanged while `m.n%/d` changes.
- **Manuals & localization:** Follow `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/live-ui-workflow.md` (Trap 4: any new localized tooltip keys added to `internal/wsi18n/tables/*.json` must be added across all locale tables using double-quoted full-key literals so `TestEveryEnglishKeyIsUsed` passes, and require rebuilding the Go daemon).

## Phases

### Phase 1: Compute 6h rolling weekly daily burn rate (1h floor) and render with dynamic remaining-budget coloring and 2-stage bottom-bar condensation

- **Goal:** Provide an accurate, reset-safe 6-hour rolling daily burn rate (`m.n%/d`, 1h denominator floor) on bottom-right weekly usage probes, color-coded against remaining sustainable daily budget `(rest-quota / rest-day) %/d` with 2-stage progressive hiding when footer width is constrained.
- **Suggested approach and required changes:**
  1. **Backend rolling burn-rate computation (`agents-plugin-tool/internal/wsdashboard/plan_usage*.go`):**
     - Compute optional additive `omitempty` fields on weekly (`seven_day`) `planUsageWindow` entries from existing in-memory history (`s.hist`, `s.agyHist`) — e.g. `dailyBurnPct *float64` and `dailyBurnWindowMs int64` — using the current continuous monotonic segment ending at `w.AsOf` (breaking on `ResetsAt` change or utilization drop), linear interpolation at `w.AsOf - 6h` when `Δt >= 6h`, denominator `max(1h, Δt)` when `0 < Δt < 6h` with `>= 2` samples, and omitted when `< 2` samples exist.
     - Keep zero extra disk I/O and preserve backward compatibility on `GET /rail/usage`.
  2. **Frontend rendering, dynamic threshold coloring, and tooltip (`agents-plugin-tool/internal/wsdashboard/assets/usage.js`, `usage-icons.js`, `usage.css`, `internal/wsi18n/tables/*.json`):**
     - Format `m.n%/d` (1 decimal place, tabular numerals, matching `.usage-pace` typography) next to `±n%` on weekly columns when fresh (`!unreported(at, now)`), omitting on `5h`, OpenRouter, stale readings, or missing burn-rate values.
     - Color-code via safe overflow-free comparison `burn_rate * rest_days > rest_quota` (`over` vs `under`, neutral when `resetsAt` is missing).
     - Update `footerSig()` so redraws trigger whenever the burn rate or its color state changes.
     - Surface burn rate, effective observation window (`6h` or compressed duration), and remaining-budget threshold in the weekly probe tooltip (`title` / `aria-label`).
  3. **2-stage bottom-bar condensation (`agents-plugin-tool/internal/wsdashboard/assets/rail.js`, `usage.css`, `assets/dashboard-ide-shell.css`):**
     - Update `botWatch()` measurement so stage 1 hides the burn-rate spans (`.bu-compact` or equivalent modifier class) before stage 2 collapses the entire pill to `.bu` (24px `.usage-mini`), avoiding premature collapse on 1280px viewports or when `#talert` / `#locks-trigger` / `#holders-trigger` are visible.
- **Verification:**
  - Go unit tests in `internal/wsdashboard/` covering: `>= 6h` rolling window with linear interpolation across irregular/sleep intervals; `1h..6h` denominator compression; `< 1h` 1-hour denominator floor (`>= 2` samples); single-sample omission; unchanged `%` refresh history (`0.0%/d`); weekly `resetsAt` boundary reset and intra-cycle credit-refund drop segment breaking; non-negative clamping; and T0 `omitempty` JSON compatibility.
  - Frontend unit tests (`internal/wsdashboard/usage.test.js`): `m.n%/d` formatting, dynamic `(rest-quota / rest-day)` over/under/missing-`resetsAt`/near-zero-`rest-days` coloring, `footerSig()` invalidation, stale omission, 5h/OpenRouter exclusion, and tooltip text.
  - Fast frontend & layout gates: `npm run --prefix frontend verify`, `go test ./internal/frontendcontract/... ./internal/wsdashboard/... ./internal/wsi18n/...`, and targeted browser verification (`testdata/usage-footer.browser.cjs` / targeted `-tags browser -run`) checking wide display, stage-1 burn-rate hide before stage-2 `.bu` collapse, and zero clipping/wrapping.

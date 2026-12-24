---
title: 우하단 주 단위 사용량 탐침 일간 소모율(%/d) 표시 추가
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6b7355ef4cb9a208
sage-review-completeness-reviewed: 6b7355ef4cb9a208
completed: 2026-12-24
---

# Weekly Usage Probe Daily Burn Rate (`m.n%/d`)

## Background

The bottom-right dashboard plan-usage pill (`.usage-toggle` in `#shell-bottom #slot-bot-right`, powered by `WsUsage` in `agents-plugin-tool/internal/wsdashboard/assets/usage*.js` and served by `GET /rail/usage` — route `daemon_http.go:133`, handler `Daemon.handlePlanUsage` at `plan_usage_runtime.go:344-359` -> `buildPlanUsagePayloadWithRefresh` `:447-519`; the footer fetches `/rail/usage?history=1` at `assets/usage-popover-render.js:407` then `drawFooter` at `:418`) displays each active provider's 5-hour and 7-day utilization percentage alongside its cumulative pace delta (`±n%` relative to linear elapsed budget).

While `±n%` shows whether cumulative weekly consumption is ahead of or behind schedule, it does not show how fast the weekly quota is currently being burned over recent hours or whether the current burn rate will exhaust the remaining quota before the weekly reset.

Timestamped `float64` utilization history (`asOf`, `resetsAt`, `percent`) is already persisted for 35 days (`12,500`-row cap per `(harness, group, kind)`) across daemon restarts in SQLite `wsmeta.usage_samples` (and JSON fallbacks) for Claude, Codex (including unified `codex_openai`), and AgY (`gemini`, `claude_gpt`), recording new samples whenever `asOf` advances even when the percentage is unchanged (retention `planUsageHistoryAge`/`planUsageHistoryCap` at `plan_usage_history.go:26-27`, pruning `:291-334`; dedup identity `(harness, group, kind, source, slotID, resetsAt, asOf)` at `:351-357`). The shared series carries rows from multiple account slots (`SlotID` at `plan_usage_history.go:37`); the active-slot drawable view filters them in `projectPlanUsageHistoryForSlots` (`plan_usage_history.go:675-705`). `planUsageWindow` (`plan_usage.go:28-34`: `kind`, `percent`, `resetsAt,omitempty`, `asOf`, `disabled,omitempty`) has no burn field today and is also serialized into the `plan-usage.json` live cache (`plan_usage.go:24`).

Frontend today: `stale`/`unreported` (30m) and `pace` are file-local in `assets/usage.js:61-69`; `footerSig()` is `assets/usage-icons.js:168-203`, `drawFooter()` `:204-315` (sig-skip `:219`, per-window loop `:278-304` covers both `five_hour` and `seven_day`, `.usage-pace` `:293-303`, weekly tooltip English literal `:300`). `botWatch()` (`assets/rail.js:485-524`, `botOver`/`botFit` `:457-480`) has exactly one condensation stage: it toggles `.bu` on the shell bottom bar (`rail.js:524`), which shows only the `.usage-mini` icon (`usage-icons.js:134`; CSS `usage.css:24-41`, `dashboard-ide-shell.css:184-193`).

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
- **(7322) (auto-confirmed, technical) Compute burn fields on the response projection only:** attach `dailyBurnPct`/`dailyBurnWindowMs` to the `GET /rail/usage` payload copy of `planUsageWindow` over writing them onto stored windows — `planUsageWindow` is also persisted in the `plan-usage.json` live cache (`plan_usage.go:24`), and the T0 constraint forbids a persisted-shape change.
  - *Rejected:* Setting the fields on the in-store window structs (would leak them into the persisted cache).
- **(7323) (auto-confirmed, technical) Restrict the burn segment to the displayed window's active slot:** build the continuous segment from samples that pass the same active-slot filter as `projectPlanUsageHistoryForSlots` (`plan_usage_history.go:695-705`, non-strict mode) over the unfiltered shared series — the series interleaves rows of multiple account slots (`SlotID`), which would fabricate drops/jumps and break segments.
  - *Rejected:* Using all `(harness, group, kind)` rows regardless of slot.

## Constraints

- **Release compatibility (`T0` — transparent):** Strictly additive (`ai-docs/manuals/release-compatibility.md`). Optional `omitempty` JSON fields on `GET /rail/usage` `planUsageWindow` (no SQLite DDL or persisted history file schema change) are ignored by older clients.
- **Performance (`ai-docs/manuals/performance.md`):** Zero new background polling goroutines and zero additional disk I/O on `/rail/usage` — compute solely from existing in-memory loaded history (`s.hist`, `s.agyHist`; `planUsageHistoryMemo` at `plan_usage_history.go:104-117`, fields at `plan_usage.go:97,132`). Fact: `readHistoryFileLocked` (`plan_usage_history.go:201-215`) returns the memo with no I/O when SQLite `s.meta != nil`, but on the legacy JSON fallback (`s.meta == nil`) each call performs one `os.Stat`.
- **Footer redraw integrity:** Include the burn-rate value, effective window, and color state in `footerSig()` (`agents-plugin-tool/internal/wsdashboard/assets/usage-icons.js`) so `drawFooter()` never skips updates when `percent` and `±n%` remain unchanged while `m.n%/d` changes.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- **Manuals & localization:** Follow `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/live-ui-workflow.md` (Trap 4: any new localized tooltip keys added to `internal/wsi18n/tables/*.json` must be added across all locale tables using double-quoted full-key literals so `TestEveryEnglishKeyIsUsed` passes, and require rebuilding the Go daemon). Locale tables: `agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json` (11); existing `js.usage.*` keys start at `en.json:7282`, mapped at `usage-icons.js:11-31`; `TestEveryEnglishKeyIsUsed` at `wsi18n/keys_test.go:247`.

## Prior Decisions

- 261114-feat-ws-dashboard-usage-footer-meter (2026-11-14, Decisions): "(732): each harness has one column per available window (5-hour and weekly). The top row is current usage percentage; the smaller bottom row is the pace delta" — bearing: constrains
- 74c8cc7092 (2026-11-22, commit): "Updated stale assertions for both the header handle (em-dash main figure, omitted .usage-pace, no dotted underline)" — bearing: supports
- 26906d4f09 (2026-11-22, commit): "usage footer 5h/weekly keys come from i18n (js.usage.key5h/keyweekly in all 11 tables) instead of a hardcoded Korean label." — bearing: constrains
- 4bf511c9d0 (2026-12-24, commit): "Exact byte-for-byte concat parity verified with cmp across all 5 pairs: usage.js+usage-icons.js (17721+22916=40637 B)" — bearing: supports
- b9c3611a39 (2026-11-17, commit): "Tier: T0. The on-disk shape is unchanged: plan-usage-history.json is schema 1, written through the same envelope and record maps" — bearing: constrains
- 261120-feat-ws-dashboard-composer-controls-and-context-meter (2026-11-20, Decisions): "`planUsageWindow` in the live cache `plan-usage.json` already accepts `five_hour` for any harness (`plan_usage.go` load validation), so the live Codex 5h window is T0." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | plan_usage.go, plan_usage_history.go or a new plan_usage burn helper, plan_usage_runtime.go payload, assets/usage.js, assets/usage-icons.js, assets/rail.js, assets/usage.css, assets/dashboard-ide-shell.css, 11 wsi18n tables |
| scope.surface | public-interface | GET /rail/usage planUsageWindow JSON gains additive omitempty fields; route daemon_http.go:133 |
| scope.new_public_symbol | yes | new JSON fields dailyBurnPct and dailyBurnWindowMs on planUsageWindow plan_usage.go:28-34; new js.usage tooltip i18n keys |
| scope.new_type_contract | yes | additive optional wire fields on planUsageWindow; T0 per release-compatibility.md |
| scope.test_surface | existing | plan_usage_*_test.go incl. plan_usage_compat_test.go:458-479; internal/wsdashboard/usage.test.js; ide_shell_browser_test.go:16 TestIdeShellPhase2BottomBarJS; wsi18n/keys_test.go:247 |
| complexity.reuse_points | confirmed | slot filter projectPlanUsageHistoryForSlots plan_usage_history.go:675-705; stale and pace helpers usage.js:61-69; botWatch measurement rail.js:485-524 |
| complexity.side_effect_risk | moderate | planUsageWindow also persisted in plan-usage.json cache plan_usage.go:24; footerSig usage-icons.js:168-203 gates redraw; botWatch single stage rail.js:517-524 changes shell layout; 11 locale tables move together |
| risk.correctness | moderate | segment breaking on resetsAt change or drop, 6h interpolation, 1h floor, multi-slot interleaved series plan_usage_history.go:37 |
| risk.fit | moderate | botWatch has exactly one condensation stage today rail.js:517-524; two-stage needs new measurement of burn spans |
| risk.test | moderate | usage.test.js is not listed in frontend/test-node-suites.mjs and a past ticket recorded 6 pre-existing chart failures in it; testdata/usage-footer.browser.cjs is a manual script with no Go runner |
| risk.security_or_contract | moderate | public wire addition must stay omitempty and must not reach the persisted plan-usage.json cache shape |

## Phases

### Phase 1: Compute 6h rolling weekly daily burn rate (1h floor) and render with dynamic remaining-budget coloring and 2-stage bottom-bar condensation

- **Goal:** Provide an accurate, reset-safe 6-hour rolling daily burn rate (`m.n%/d`, 1h denominator floor) on bottom-right weekly usage probes, color-coded against remaining sustainable daily budget `(rest-quota / rest-day) %/d` with 2-stage progressive hiding when footer width is constrained.
- **Suggested approach and required changes:**
  1. **Backend rolling burn-rate computation (`agents-plugin-tool/internal/wsdashboard/plan_usage*.go`):**
     - Compute optional additive `omitempty` fields on weekly (`seven_day`) `planUsageWindow` entries (`plan_usage.go:28-34`) in the `/rail/usage` response projection only (7322), restricted to the active slot (7323), from existing in-memory history (`s.hist`, `s.agyHist`) — e.g. `dailyBurnPct *float64` and `dailyBurnWindowMs int64` — using the current continuous monotonic segment ending at `w.AsOf` (breaking on `ResetsAt` change or utilization drop), linear interpolation at `w.AsOf - 6h` when `Δt >= 6h`, denominator `max(1h, Δt)` when `0 < Δt < 6h` with `>= 2` samples, and omitted when `< 2` samples exist.
     - Keep zero extra disk I/O and preserve backward compatibility on `GET /rail/usage`.
  2. **Frontend rendering, dynamic threshold coloring, and tooltip (`agents-plugin-tool/internal/wsdashboard/assets/usage.js`, `usage-icons.js`, `usage.css`, `internal/wsi18n/tables/*.json`):**
     - Format `m.n%/d` (1 decimal place, tabular numerals, matching `.usage-pace` typography) next to `±n%` on weekly columns when fresh (`!unreported(at, now)`), omitting on `5h`, OpenRouter, stale readings, or missing burn-rate values.
     - Color-code via safe overflow-free comparison `burn_rate * rest_days > rest_quota` (`over` vs `under`, neutral when `resetsAt` is missing).
     - Update `footerSig()` so redraws trigger whenever the burn rate or its color state changes.
     - Surface burn rate, effective observation window (`6h` or compressed duration), and remaining-budget threshold in the weekly probe tooltip (`title` / `aria-label`).
  3. **2-stage bottom-bar condensation (`agents-plugin-tool/internal/wsdashboard/assets/rail.js`, `usage.css`, `assets/dashboard-ide-shell.css`):**
     - Update `botWatch()` measurement (`rail.js:485-524`; `full = 14 + sum(widths) + gaps` at `:507-515`, compact test `:517`) so stage 1 hides the burn-rate spans (`.bu-compact` or equivalent modifier class) before stage 2 applies the existing `.bu` class on the shell bottom bar (`rail.js:524`, 24px, leaving only the `.usage-mini` icon), avoiding premature collapse on 1280px viewports or when `#talert` / `#locks-trigger` / `#holders-trigger` are visible.
- **Verification:**
  - Go unit tests in `internal/wsdashboard/` covering: `>= 6h` rolling window with linear interpolation across irregular/sleep intervals; `1h..6h` denominator compression; `< 1h` 1-hour denominator floor (`>= 2` samples); single-sample omission; unchanged `%` refresh history (`0.0%/d`); weekly `resetsAt` boundary reset and intra-cycle credit-refund drop segment breaking; non-negative clamping; and T0 `omitempty` JSON compatibility.
  - Frontend unit tests (`agents-plugin-tool/internal/wsdashboard/usage.test.js`, run with `node --test usage.test.js` from `internal/wsdashboard/`; it is not listed in `frontend/test-node-suites.mjs`, and `ai-docs/tickets/.done/261116-bug-ws-dashboard-frontend-idle-and-switch-cost.md:54` recorded 6 pre-existing chart failures — unverified at current HEAD): `m.n%/d` formatting, dynamic `(rest-quota / rest-day)` over/under/missing-`resetsAt`/near-zero-`rest-days` coloring, `footerSig()` invalidation, stale omission, 5h/OpenRouter exclusion, and tooltip text.
  - Fast frontend & layout gates: `npm run --prefix frontend verify`, `go test ./internal/frontendcontract/... ./internal/wsdashboard/... ./internal/wsi18n/...`, and targeted browser verification checking wide display, stage-1 burn-rate hide before stage-2 `.bu` collapse, and zero clipping/wrapping: extend `go test -tags browser -run TestIdeShellPhase2BottomBarJS ./internal/wsdashboard/` (`ide_shell_browser_test.go:16`, existing `botFit`/`.bu`/`.usage-toggle` coverage) for the two stages; `testdata/usage-footer.browser.cjs` is a manual look-check script (no Go runner; needs `WS_PLAYWRIGHT_MODULE` plus `<mockup.html> <shots-dir>` args).

### Result (3248876b45) - 2026-12-24

- **Landed** (`c9a1200325..3248876b45`, 5 commits):
  - `28ad914e78`: response-only `planUsageWindow.dailyBurnPct` (`*float64`, omitempty) and `dailyBurnWindowMs` (omitempty).
  - `b21b2449d9`: new `plan_usage_burn.go`.
    - `dailyBurnRate` builds the current continuous segment and breaks on any exact `resetsAt` change or any utilization drop.
    - With `>= 6h` of history it interpolates linearly at `asOf - 6h`. Otherwise the denominator is `max(1h, Δt)`. Fewer than 2 points means the field is omitted.
    - The result is clamped to `>= 0` and rounded to 0.1.
    - `withDailyBurn` runs once at the end of `buildPlanUsagePayloadWithRefresh`, on cloned `seven_day` windows only (7322).
    - It reads only the already-loaded `s.hist` / `s.agyHist` memo records. It never calls `readHistoryFileLocked`, so there is zero disk I/O and no `os.Stat` on legacy JSON.
    - It filters with `historySampleFitsActiveSlot`, which is now shared with `projectPlanUsageHistoryForSlots` (7323).
  - `d1c618e063`: footer `.usage-burn > .usage-burn-v` (`m.n%/d`). It appears only on fresh weekly columns in the standard branch, never on 5h, OpenRouter, stale, or missing values.
    - Color is `over` when `burn * rest_days > rest_quota`, otherwise `under`. It is neutral when `resetsAt` is missing or `rest_days <= 0`.
    - `footerSig` now covers burn text, state and window.
    - The tooltip adds rate, window and sustainable budget through `js.usage.burn_rate` / `js.usage.burn_budget` in all 11 wsi18n tables.
  - `3c41ecf5cb`: two-stage `botWatch` / `botFit`.
    - Stage 1 adds `.bu-base`, which sets `max-width:0` plus `overflow:clip` plus `visibility:hidden` on `.usage-burn`. The inner `.usage-burn-v` stays measurable by ResizeObserver, so the stages do not oscillate.
    - Stage 2 is `.bu` + `.bu-base`.
  - `3248876b45`: popover 7D number cell `.up-nc-b`, which reuses the footer tooltip text via `burnTitle`.
- **Verification** at the `3248876b45` inputs:
  - `go build ./...`: ok.
  - `go test ./internal/wsdashboard/ -count=1 -timeout 25m`: ok (1213s). The default 10m timeout is too short for this package under load.
  - `go test ./internal/wsi18n/... ./internal/frontendcontract/...`: ok.
  - `go test ./internal/wstestutil/ -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards'`: ok.
  - Focused wsdashboard `-run 'Asset|Usage|PlanUsage|DailyBurn|Burn|Page|Embed|Frontend|Source|I18n|Locale'`, rerun after the popover commit: ok.
  - `npm run --prefix frontend verify`: exit 0 (5314/5317 + 2503/2506 + 57/57 pass, 0 fail).
  - `node --test usage.test.js`: 34/35. The one failure is the pre-existing `usage styles use explicit state selectors`, caused by `:has(` in the untouched `usage-werk.css:162` / `usage-token-views.css:372`. It also failed on the pre-change tree (24/25).
  - `go test -tags browser -run TestIdeShellPhase2BottomBarJS` with durable Playwright env: PASS. The `botWatch` and `botWatchBurn` subtests both ran.
  - `go vet ./internal/wsdashboard/`: one pre-existing finding in the untouched `voice_routes_test.go:884` (go1.24 API, go.mod 1.23).
  - Soft-limit: every touched source file is under 40 KiB.
  - `git diff --check`: clean.
- **Review:** full 4-lens at large tier (correctness, fit, test, performance), all clean with read-only receipts on `c9a1200325..3248876b45`. Six optional minors remain as follow-ups:
  - Make `TestDailyBurnRateCollapsesEqualAsOf` non-vacuous.
  - Add a `codex_openai` -> `codex` store test.
  - `usage.test.js` is still absent from `test-node-suites.mjs`.
  - Consolidate the budget format in `burnTitle`.
  - Group the CSS selectors.
  - Add a cross-reference comment for `dailyBurnSeries.add`.
- **Decisions:**
  - `dailyBurnWindowMs` is the denominator span actually used.
  - The stage-1 class is named `bu-base` because `.bub` is already the chat-bubble class.
  - The header `.tcen` hides burn.
  - A legacy JSON store with an unloaded memo reports no rate. This is the price of the zero-I/O rule.

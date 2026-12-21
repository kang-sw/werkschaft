---
title: "텔레메트리 리셋 드롭다운 7일 리셋 지원 · 비활성 노이즈 정리 · 5시간 경계 시계 오차 완화"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: b533b42b2ee1db0d
---

# Telemetry Reset Dropdown 7-Day Support, Disabled Noise Cleanup, and Skew Tolerance

## Background

In Plan Usage View D (`agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js:498-547`), the slot reset dropdown is hard-coded to `5시간 리셋` (`five_hour`) only. In live Home Mac usage (`/rail/usage?history=1`), providers such as Codex ProMax and OpenRouter expose only a `seven_day` reset window (no `five_hour` window), Claude push may have no windows, and AgY may expose only `gemini` without `claude_gpt`. Because:

1. `plan_usage_telemetry_slots.go:64-82` populates `telemetrySlot.resets` exclusively from `Kind == five_hour` windows and rejects `seven_day` windows;
2. `usage-token-view-d.js:523-547` emits a disabled `리셋 정보 없음` option for every slot without a 5H reset (including OpenRouter/Pi/Werk, historical slots, and an unconditionally synthesized `AgY · Claude/GPT` row even when `entries` has no `claude_gpt` group); and
3. `plan_usage_telemetry_slots.go:72-80` enforces a strict `now < resetsAt < now + 5h` ceiling (zero skew tolerance, dropping exact `+5h` or slight clock skew, unlike `usage.js:6-8, 706-710` and `tokenMatrixResetSkewTolerance = 5m` at `plan_usage_token_matrix.go:15-24`),

almost every entry in the dropdown appears grayed out as `리셋 정보 없음` even while 7D reset timings are visible elsewhere in the UI.

## Decisions

- **(6454) Support both 5-hour and 7-day reset-anchored telemetry windows, remove disabled slot noise, and relax the `< 5h` skew boundary (confirmed by Owner `6454=a`):**
  - **7-day reset-anchored queries alongside 5-hour resets:**
    - Preserve existing `preset=7d` as the rolling `[now - 7d, now)` window (`plan_usage_token_matrix.go:118-128`).
    - Preserve existing `reset=1` (with `window` omitted or `window=five_hour`) as the 5-hour reset-anchored window `[resetsAt - 5h, min(now, resetsAt))`.
    - Extend `GET /rail/usage/telemetry` (`plan_usage_telemetry.go:27-57, 104-127`) with allowlisted optional query parameter `window=five_hour|seven_day`:
      - Valid **only** when `reset=1` is present; reject `window` with HTTP 400 when combined with `preset` or `startMs`/`endMs`, or for any value outside `five_hour` / `seven_day`.
      - Resolve the selected slot (and `group=gemini|claude_gpt` with optional `scope=all` for AgY) against the matching `(window, group)` reset timestamp, and query the half-open interval `[resetsAt - windowDuration, min(now, resetsAt))` (obeying existing retention/ordering bounds `start >= now - retention`, `start < end`, `end <= now`).
      - Drive both reset lookup and range duration (`5h` vs `7d`) from a single window-duration table so `five_hour` and `seven_day` paths cannot diverge.
  - **Additive wire contract (`T0` transparent):**
    - Keep `telemetrySlot.resets` (`map[string]int64`, containing `five_hour` for non-AgY and `gemini`/`claude_gpt` 5H resets for AgY) intact for existing decoders and tests.
    - Add an additive `resetWindows` slice (`json:"resetWindows,omitempty"`) on `telemetrySlot` (`plan_usage_telemetry.go:18-25`):
      ```json
      [
        { "window": "five_hour", "group": "gemini", "resetsAt": 1797877086000 },
        { "window": "seven_day", "group": "gemini", "resetsAt": 1798327039000 }
      ]
      ```
      - Non-AgY slots emit `"group": ""` (or omitted with `omitempty`), `"window": "five_hour"` and/or `"window": "seven_day"`.
      - Sort `resetWindows` deterministically: `five_hour` before `seven_day`, then AgY `gemini` before `claude_gpt`.
      - **Rejected:** Mutating `telemetrySlot.resets` values from `int64` to nested objects (breaking existing `map[string]int64` decoders/tests).
  - **Clock-skew tolerance (`plan_usage_telemetry_slots.go:64-82`):**
    - Reuse the existing `tokenMatrixResetSkewTolerance` (`5m`, `plan_usage_token_matrix.go:15-24`) for both `five_hour` and `seven_day` reset admission:
      - Accept a non-disabled window with valid percent when `now - 5m < resetsAt && resetsAt <= now + windowDuration + 5m`.
      - This fixes dropping exact `+5h` / `+7d` resets and minor provider/local clock skew while still rejecting stale expired observations (> 5m past) and invalid far-future timestamps.
  - **Frontend dropdown grouping & disabled-row noise cleanup (`usage-token-view-d.js:488-600, 747-793`):**
    - Present available reset choices grouped cleanly by window (`5시간 리셋` / `5H reset` and `7일 리셋` / `7D reset` `<optgroup>` sections, omitting an empty `<optgroup>`).
    - Include **only** slot/group entries that actually carry a valid reset timestamp in `resetWindows` (with fallback to `resets` if `resetWindows` is absent). Do **not** synthesize disabled `AgY · Claude/GPT` rows when absent, and do **not** clutter the menu with disabled `리셋 정보 없음` rows for OpenRouter/Pi/Werk 5H, unavailable providers, or historical slots without resets.
    - Preserve two explicit disabled fallback cases:
      1. When **zero** slots have any valid `5H` or `7D` reset, show a single disabled placeholder (`리셋 정보 없음` / `tm_d_missing`) and disable the reset select cleanly.
      2. When a user's **currently applied** reset selection disappears on a live refresh (`syncMenus.refresh` at `usage-token-view-d.js:582-600`), keep that single applied option visible (disabled with its retained clock or missing label) and keep the applied totals/interval intact until the user switches away.
    - Fix `usage-token-view-d.js:778`: derive the resolved reset clock from `result.startMs + selectedWindowDurationMs` (`5h` or `7d`) instead of hard-coding `TM_D_FIVE_HOURS`.
    - Keep View D's existing closure-local / refresh-only selection lifecycle (no new `localStorage` persistence).
  - **Rejected alternatives:**
    - `(6454)=b`: Keeping 5H-only without 7D reset anchoring (rejected because Codex ProMax and OpenRouter expose 7D resets only).
    - `(6454)=c`: Keeping current behavior unchanged.
- **Compatibility tier: `T0` transparent:**
  - Purely additive `resetWindows` field on `/rail/usage?history=1` (`tokenMatrix.slots`) and optional `window` query param on `/rail/usage/telemetry` (defaulting to `five_hour` when omitted). Existing `resets map[string]int64` and `reset=1` callers remain fully compatible.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
- **RAM-only history and bounded explicit telemetry reads:**
  - Preserve RAM-only `/rail/usage?history=1` and slot synthesis (`agents-plugin-tool/internal/wsdashboard/plan_usage_telemetry_test.go#L201-L302`). Explicit `/rail/usage/telemetry` queries already read bounded persisted ledger aggregates and merge pending RAM turns (`agents-plugin-tool/internal/wsdashboard/plan_usage_telemetry_range.go#L10-L35`); preserve this behavior without provider probes or ledger commits on GET.
- **Privacy-safe opaque slot IDs & query allowlist:**
  - Preserve opaque hashed slot IDs and strict query parameter allowlisting (`plan_usage_telemetry.go:43-57`), rejecting unknown params, duplicate params, or invalid `window` combinations with HTTP 400.
- **All 11 locales parity (`internal/wsi18n/supplemental/usage_telemetry.json`):**
  - Add new keys (unified reset selector placeholder label and 7D reset label alongside existing 5H reset label) across all 11 locales (`en`, `ko`, `de`, `es`, `fr`, `it`, `ja`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) and keep `usage-token-matrix.test.js:318-338` locale parity green.
- **Unified test wait criteria (`ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`):**
  - No fixed sleeps or per-test timeout literals in Go, Node, or Playwright tests.
- **Asset build sync:**
  - Rebuild frontend bundles/generated assets if any TS/bundled assets change; verify `npm run verify` and Go tests pass cleanly.

## Prior Art

- Existing 5m skew tolerance constant: `agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go:15-24` (`tokenMatrixResetSkewTolerance`) and weekly reset alignment at `:566-578, 743-785`.
- Telemetry backend: `agents-plugin-tool/internal/wsdashboard/plan_usage_telemetry.go:14-194`, `plan_usage_telemetry_slots.go:14-239`, `plan_usage_telemetry_range.go:10-35`.
- Telemetry frontend & tests: `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js:488-793`, `usage-telemetry.test.js`, `usage-token-matrix.test.js`, `testdata/usage-token-fixture.cjs`, `testdata/usage-telemetry.browser.cjs`, `usage_token_matrix_browser_test.go`.

## Prior Decisions

- d8f3bf798b9b (2026-12-16, commit): "Only an explicit GET invokes the bounded persisted-first ledger" — bearing: constrains
- 55135fec2a6d (2026-12-16, commit): "single extraReset retention in tmDMenus sync so applied timestamps/labels remain visibly selected" — bearing: constrains
- ea33b7ae1764 (2026-12-21, commit): "patchPrice summary=true now maps to threeDecimal visible text, title still exact" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Backend telemetry files, assets/usage-token-view-d.js, supplemental/usage_telemetry.json, and existing Go/JS/browser tests under agents-plugin-tool/ |
| scope.surface | public-interface | GET /rail/usage/telemetry adds window; /rail/usage history tokenMatrix.slots adds resetWindows |
| scope.new_public_symbol | no | telemetryResetWindow is package-private; additive JSON fields and query parameter are the public surface |
| scope.new_type_contract | yes | telemetrySlot.ResetWindows []telemetryResetWindow; window/group/resetsAt JSON contract |
| scope.test_surface | existing | plan_usage_telemetry_test.go, plan_usage_slots_test.go, plan_usage_agy_slots_test.go, usage-telemetry.test.js, usage-token-matrix.test.js, testdata/usage-telemetry.browser.cjs |
| complexity.reuse_points | confirmed | tokenMatrixResetSkewTolerance; telemetryQuery.applyReset; tmDMenus refresh retention; existing browser fixture |
| complexity.side_effect_risk | moderate | Reset admission and explicit ledger query ranges change across provider groups |
| risk.correctness | high | 5H/7D skew boundaries, half-open retention bounds, and AgY group/scope mapping must agree |
| risk.fit | moderate | Grouped options and disappeared applied selection must preserve the existing refresh lifecycle |
| risk.test | moderate | Go filters must select TestTelemetry and browser acceptance requires the browser build tag and Playwright |
| risk.security_or_contract | moderate | Additive wire/query changes must preserve legacy resets decoding, opaque slot IDs, and strict validation |

## Phases

### Phase 1: Backend 7D reset windows + skew tolerance, frontend grouped clean dropdown, i18n, and tests

1. **Backend slot synthesis & skew tolerance (`plan_usage_telemetry.go`, `plan_usage_telemetry_slots.go`):**
   - Add `telemetryResetWindow` struct (`Window string`, `Group string` `omitempty`, `ResetsAt int64`) and `ResetWindows []telemetryResetWindow` (`json:"resetWindows,omitempty"`) on `telemetrySlot`, keeping `Resets map[string]int64` populated for 5H backward compatibility.
   - Update `addReset` (`plan_usage_telemetry_slots.go:64-82`) to admit both `wslive.LimitFiveHour` (`5h`) and `wslive.LimitSevenDay` (`7d`) windows using `tokenMatrixResetSkewTolerance` (`5m`): `now - 5m < resetsAt && resetsAt <= now + windowDuration + 5m`, non-disabled, valid percent.
   - Deterministically order `ResetWindows` (`five_hour` before `seven_day`, AgY `gemini` before `claude_gpt`) and ensure active/inactive/AgY-cached slot attachment handles both 5H and 7D cleanly without disk I/O or probes.
2. **Backend query & range resolution (`plan_usage_telemetry.go`):**
   - Allowlist optional `window` query parameter (`five_hour` | `seven_day`, defaulting to `five_hour` when omitted with `reset=1`).
   - Reject `window` when `reset!=1` (e.g., with `preset` or `startMs`/`endMs`) or for invalid values with HTTP 400.
   - Resolve `(slot, window, group)` from the slot's reset windows (supporting AgY `scope=all` on both `five_hour` and `seven_day`), computing `[resetsAt - windowDuration, min(now, resetsAt))` with unified duration lookup and existing retention/ordering validation.
3. **Frontend dropdown & i18n (`usage-token-view-d.js`, `internal/wsi18n/supplemental/usage_telemetry.json`):**
   - Add localized keys for unified reset picker placeholder (`tm_d_reset_window` or equivalent) and 7D reset group label (`tm_d_reset_7d`, keeping `tm_d_reset` for 5H reset and `tm_d_missing` for empty/disappeared fallback) across all 11 locales in `usage_telemetry.json`.
   - Build reset dropdown choices from `slot.resetWindows` (falling back to `slot.resets` if absent), grouping available options under `5H` and `7D` `<optgroup>` elements (omitting empty groups) and excluding slots/AgY groups with no valid reset timestamp (no unconditional `AgY · Claude/GPT`, no OpenRouter 5H noise, no historical no-reset noise).
   - Keep a single disabled `tm_d_missing` placeholder only when zero resets exist across all slots, and preserve the existing disappeared-applied-selection behavior in `syncMenus.refresh`.
   - Send `reset=1&window=<five_hour|seven_day>&slot=<id>` (plus `group` and optional `scope=all` for AgY) and compute the resolved reset clock via `result.startMs + selectedWindowDurationMs` (`usage-token-view-d.js:778`).
4. **Tests & verification:**
   - Update and expand Go tests (`plan_usage_telemetry_test.go`, `plan_usage_slots_test.go`, `plan_usage_agy_slots_test.go`):
     - `resetWindows` population for AgY 5H+7D (`gemini` only without synthesizing `claude_gpt`), Codex 7D-only, OpenRouter 7D-only, Claude empty, and historical slots;
     - `window=five_hour` (and omitted default), `window=seven_day`, AgY `window=seven_day&group=gemini&scope=all`, invalid `window` combinations (HTTP 400);
     - Boundary skew tests: exact `+5h`, `+5h+4m` (accepted), `+5h+6m` (rejected), `now-4m` (accepted with `end=min(now,at)`), `now-6m` (rejected), and equivalent `7d` skew bounds;
     - Existing RAM-only / zero-disk-I/O / backward-compatible `resets` map assertions remain green.
   - Update JS fixtures and unit tests (`testdata/usage-token-fixture.cjs`, `usage-telemetry.test.js`, `usage-token-matrix.test.js`):
     - AgY `gemini` 5H+7D + Codex/OpenRouter 7D-only grouped dropdown rendering, zero noise rows for missing/historical/absent `claude_gpt`, empty-all placeholder, refresh disappearance preservation, 7D clock arithmetic, and 11-locale parity.
   - Update Playwright browser test (`testdata/usage-telemetry.browser.cjs`) and run `go test ./internal/wsi18n/... && go test ./internal/wsdashboard -run 'TestTelemetry|TestPlanUsageSlot|TestPlanUsageAgySlot' && go test -tags browser ./internal/wsdashboard -run '^TestUsageTokenMatrixBrowser$'` (from agents-plugin-tool/; TestTelemetry names in plan_usage_telemetry_test.go; browser tag in usage_token_matrix_browser_test.go#L1; with Playwright env for browser lane) plus `npm run verify` (from agents-plugin-tool/frontend/) / Node unit tests (`usage-telemetry.test.js`, `usage-token-matrix.test.js`).

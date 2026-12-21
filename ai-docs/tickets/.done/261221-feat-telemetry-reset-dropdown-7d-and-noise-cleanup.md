---
title: "텔레메트리 리셋 드롭다운 7일 리셋 지원 · 비활성 노이즈 정리 · 5시간 경계 시계 오차 완화"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 2e63f3845885cf83
completed: 2026-12-22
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
    - Preserve existing `reset=1` (with `window` omitted or `window=five_hour`) as the 5-hour reset-anchored query; ordinary anchors use `[resetsAt - 5h, min(now, resetsAt))`, with the bounded empty-interval exception below.
    - Extend `GET /rail/usage/telemetry` (`plan_usage_telemetry.go:27-57, 104-127`) with allowlisted optional query parameter `window=five_hour|seven_day`:
      - Valid **only** when `reset=1` is present; reject `window` with HTTP 400 when combined with `preset` or `startMs`/`endMs`, or for any value outside `five_hour` / `seven_day`.
      - Resolve the selected slot (and `group=gemini|claude_gpt` with optional `scope=all` for AgY) against the matching `(window, group)` reset timestamp. Set `anchorStart = resetsAt - windowDuration`: when `anchorStart < now`, query `[anchorStart, min(now, resetsAt))`; when `anchorStart >= now`, use `[anchorStart, anchorStart)` only under the reset-only bounds below. Preserve `startMs > 0` and `startMs >= now - retention` in both cases.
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
  - **Bounded empty reset intervals (technical correction auto-confirmed under (6454), Owner standing directive `pref.ticket-settlement-autonomy`; no new policy decision):**
    - An admitted anchor with `now + windowDuration <= resetsAt <= now + windowDuration + tokenMatrixResetSkewTolerance` has `anchorStart >= now`. Return HTTP 200 with `startMs = endMs = anchorStart` and empty usage; this includes exact `+5h` / `+7d` and `+5h+4m` / `+7d+4m`.
    - Relax range validation only for a resolved `reset=1` query satisfying `now <= startMs && startMs == endMs && startMs <= now + tokenMatrixResetSkewTolerance`. Reject reset anchors outside the admission/empty-range bounds; keep strict `startMs < endMs && endMs <= now` for all preset and explicit queries.
    - Short-circuit `telemetryRange` on equality before DB reads or RAM pending-turn scans, then project empty aggregates through the existing response. Keep `telemetryResponse` fields and JSON shape unchanged (`plan_usage_telemetry.go:30-35, 149-158`).
    - In View D, retain safe-integer validation for both bounds (which also rejects non-finite numbers); accept equality only in reset mode, reject `startMs > endMs` in every mode, and keep strict ordering for non-reset modes. Render empty reset responses with zero totals and the exact clock `result.startMs + selectedWindowDurationMs === resetsAt`.
    - **Rejected:** Clamping `startMs` back to `now` or rejecting these admitted reset anchors: clamping changes the derived reset clock, while rejection contradicts the confirmed exact-boundary/5m admission contract.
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
  - Purely additive `resetWindows` field on `/rail/usage?history=1` (`tokenMatrix.slots`) and optional `window` query param on `/rail/usage/telemetry` (defaulting to `five_hour` when omitted). Existing `resets map[string]int64` and `reset=1` callers remain compatible for their previously valid ranges; the newly admitted empty reset intervals require the paired View D validation update. The telemetry response adds no fields, and preset/explicit-query validation is unchanged.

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
- **Reset-only empty interval invariant:**
  - Preserve exact anchor arithmetic for both 5H and 7D: `startMs + windowDuration == resetsAt`, including empty future-skew intervals. Permit equality only for resolved `reset=1` anchors with `now <= startMs == endMs <= now + 5m`; never generalize equality or future bounds to preset/explicit queries.
  - Empty intervals perform zero DB reads and zero pending-RAM scans in `telemetryRange`; ordinary nonempty explicit telemetry reads retain the existing bounded persisted-first behavior.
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

### HEAD contract evidence for the revision

Verified with `git show HEAD:<path>` at `2198e7c08ac53c50a52822c61a2cf34d426aa764` before editing this ticket:

- `agents-plugin-tool/internal/wsdashboard/plan_usage_telemetry.go:91-101` resolves the slot and applies reset before unconditionally requiring `startMs < endMs && endMs <= now`; `:122-127` currently computes `at - telemetryFiveHours` and `min(now, at)`; `:183-186` maps a failed parse to HTTP 400. These sites must be revised together for the newly admitted boundary anchors.
- `agents-plugin-tool/internal/wsdashboard/plan_usage_telemetry_range.go:12-35` reads persisted ranges and scans pending RAM without an equality fast path. Add the empty-range return before those operations.
- `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js:773-787` rejects `startMs >= endMs` and derives the reset clock with a fixed 5H duration. Update mode-specific validation together with the selected-window arithmetic.
- `agents-plugin-tool/internal/wsdashboard/plan_usage_telemetry_slots.go:72-80` currently excludes exact `+5h` and has no 7D admission; the wider admission is the unimplemented (6454) contract above.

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
| risk.correctness | high | 5H/7D skew boundaries, reset-only empty future intervals, strict preset/explicit bounds, and AgY group/scope mapping must agree |
| risk.fit | moderate | Grouped options and disappeared applied selection must preserve the existing refresh lifecycle |
| risk.test | moderate | Go filters must select TestTelemetry and browser acceptance requires the browser build tag and Playwright |
| risk.security_or_contract | moderate | Additive wire/query changes must preserve legacy resets decoding, opaque slot IDs, and strict validation |

## Phases

### Phase 1: Backend 7D reset windows + skew tolerance, frontend grouped clean dropdown, i18n, and tests

1. **Backend slot synthesis & skew tolerance (`plan_usage_telemetry.go`, `plan_usage_telemetry_slots.go`):**
   - Add `telemetryResetWindow` struct (`Window string`, `Group string` `omitempty`, `ResetsAt int64`) and `ResetWindows []telemetryResetWindow` (`json:"resetWindows,omitempty"`) on `telemetrySlot`, keeping `Resets map[string]int64` populated for 5H backward compatibility.
   - Update `addReset` (`plan_usage_telemetry_slots.go:64-82`) to admit both `wslive.LimitFiveHour` (`5h`) and `wslive.LimitSevenDay` (`7d`) windows using `tokenMatrixResetSkewTolerance` (`5m`): `now - 5m < resetsAt && resetsAt <= now + windowDuration + 5m`, non-disabled, valid percent.
   - Deterministically order `ResetWindows` (`five_hour` before `seven_day`, AgY `gemini` before `claude_gpt`) and ensure active/inactive/AgY-cached slot attachment handles both 5H and 7D cleanly without disk I/O or probes.
2. **Backend query & range resolution (`plan_usage_telemetry.go`, `plan_usage_telemetry_range.go`):**
   - Allowlist optional `window` query parameter (`five_hour` | `seven_day`, defaulting to `five_hour` when omitted with `reset=1`).
   - Reject `window` when `reset!=1` (e.g., with `preset` or `startMs`/`endMs`) or for invalid values with HTTP 400.
   - Resolve `(slot, window, group)` from the slot's reset windows (supporting AgY `scope=all` on both `five_hour` and `seven_day`) with unified duration lookup. Compute `anchorStart = resetsAt - windowDuration`; use `[anchorStart, min(now, resetsAt))` when `anchorStart < now`, otherwise set `startMs = endMs = anchorStart`.
   - Preserve positive-start and retention validation. The only ordering/future-bound exception is a resolved `reset=1` interval with `now <= startMs && startMs == endMs && startMs <= now + tokenMatrixResetSkewTolerance`; reject reset anchors outside admission/bounds. All preset and explicit queries retain strict `startMs < endMs && endMs <= now`, returning HTTP 400 on violation.
   - Short-circuit `telemetryRange` when `startMs == endMs`, before any DB access or pending-RAM scan, returning empty rows for normal projection (HTTP 200, zero usage, unchanged `telemetryResponse` JSON fields).
3. **Frontend dropdown & i18n (`usage-token-view-d.js`, `internal/wsi18n/supplemental/usage_telemetry.json`):**
   - Add localized keys for unified reset picker placeholder (`tm_d_reset_window` or equivalent) and 7D reset group label (`tm_d_reset_7d`, keeping `tm_d_reset` for 5H reset and `tm_d_missing` for empty/disappeared fallback) across all 11 locales in `usage_telemetry.json`.
   - Build reset dropdown choices from `slot.resetWindows` (falling back to `slot.resets` if absent), grouping available options under `5H` and `7D` `<optgroup>` elements (omitting empty groups) and excluding slots/AgY groups with no valid reset timestamp (no unconditional `AgY · Claude/GPT`, no OpenRouter 5H noise, no historical no-reset noise).
   - Keep a single disabled `tm_d_missing` placeholder only when zero resets exist across all slots, and preserve the existing disappeared-applied-selection behavior in `syncMenus.refresh`.
   - Send `reset=1&window=<five_hour|seven_day>&slot=<id>` (plus `group` and optional `scope=all` for AgY) and compute the resolved reset clock via `result.startMs + selectedWindowDurationMs` (`usage-token-view-d.js:778`).
   - At the response validator (`usage-token-view-d.js:773-787`), keep `Number.isSafeInteger` checks on both bounds, accept `startMs == endMs` only in reset mode, reject reversed bounds in every mode, and retain strict ordering for non-reset modes. Empty reset responses must paint zero totals without an error and retain the exact resolved reset clock.
4. **Tests & verification:**
   - Update and expand Go tests (`plan_usage_telemetry_test.go`, `plan_usage_slots_test.go`, `plan_usage_agy_slots_test.go`):
     - `resetWindows` population for AgY 5H+7D (`gemini` only without synthesizing `claude_gpt`), Codex 7D-only, OpenRouter 7D-only, Claude empty, and historical slots;
     - `window=five_hour` (and omitted default), `window=seven_day`, AgY `window=seven_day&group=gemini&scope=all`, invalid `window` combinations (HTTP 400);
     - HTTP-level boundary skew tests for exact `+5h`, `+5h+4m`, exact `+7d`, and `+7d+4m`: HTTP 200 with zero usage, empty `harnesses`, and exact `startMs == endMs == resetsAt - selectedWindowDurationMs`. Cover omitted `window` as the 5H default as well as explicit window selection.
     - Verify `+5h+6m` / `+7d+6m` remain inadmissible and reset queries are HTTP 400; `now-4m` remains accepted with `end=min(now,at)`, `now-6m` is rejected, and test the inclusive `+5m` and exclusive `now-5m` admission edges for both durations.
     - Explicit `startMs == endMs`, reversed intervals, and future ends remain HTTP 400. Valid preset queries remain nonempty and successful; preset combinations attempting the reset exception (e.g. `preset=7d&reset=1` or `preset=7d&window=seven_day`) remain HTTP 400.
     - Prove empty intervals bypass both persisted DB range reads and pending-RAM iteration using deterministic existing instrumentation or a narrow test seam; do not infer zero scans solely from zero totals;
     - Existing RAM-only / zero-disk-I/O / backward-compatible `resets` map assertions remain green.
   - Update JS fixtures and unit tests (`testdata/usage-token-fixture.cjs`, `usage-telemetry.test.js`, `usage-token-matrix.test.js`):
     - AgY `gemini` 5H+7D + Codex/OpenRouter 7D-only grouped dropdown rendering, zero noise rows for missing/historical/absent `claude_gpt`, empty-all placeholder, refresh disappearance preservation, 7D clock arithmetic, and 11-locale parity.
     - Empty reset responses for exact `+5h`, `+5h+4m`, exact `+7d`, and `+7d+4m` render zero totals and ready status without error, with `result.startMs + selectedWindowDurationMs === resetsAt`. Reversed bounds and non-finite/unsafe bounds still error; equality still errors in preset/custom modes.
   - Update Playwright browser test (`testdata/usage-telemetry.browser.cjs`) and run `go test ./internal/wsi18n/... && go test ./internal/wsdashboard -run 'TestTelemetry|TestPlanUsageSlot|TestPlanUsageAgySlot' && go test -tags browser ./internal/wsdashboard -run '^TestUsageTokenMatrixBrowser$'` (from agents-plugin-tool/; TestTelemetry names in plan_usage_telemetry_test.go; browser tag in usage_token_matrix_browser_test.go#L1; with Playwright env for browser lane) plus `npm run verify` (from agents-plugin-tool/frontend/) / Node unit tests (`usage-telemetry.test.js`, `usage-token-matrix.test.js`).

### Result (59a3a4d) - 2026-12-22

- **Landed** (`8b3d3df` backend, `79382ef` frontend+i18n, `e4a0b20` real-DOM fix, `59a3a4d` review repairs): additive `resetWindows` (five_hour+seven_day, AgY groups, legacy `resets` map untouched) with shared 5m skew admission `now-5m < resetsAt <= now+duration+5m` for active and historical slots (cutoff plumbing behind existing entry helpers; live views keep `cutoff == now`); bounded-copy zero-scan empty reset interval `[anchorStart, anchorStart)` HTTP 200 within `now+5m`; View D grouped 5H/7D optgroup dropdown with valid-reset-only rows, disabled empty placeholder, refresh-retained applied option visible-but-disabled, reset-mode `startMs <= endMs` validation and resolved clock via `result.startMs + selectedWindowDurationMs`; 11-locale `usage_telemetry.json` strings.
- **Verification:** Go telemetry/plan-usage/token-matrix tests pass incl. focused `-race` (`Telemetry|PlanUsage|TokenMatrix`) and `TestTelemetryActiveResetSkewLowerEdge`; Node `usage-telemetry.test.js` + `usage-token-matrix.test.js` 33/33; Chromium `-tags browser TestUsageTokenMatrixBrowser` PASS; `GOOS=windows GOARCH=amd64 go test -c` wsdashboard+wsi18n OK; `TestTestwaitRatchet` + `TestWindowsTestStaticGuards` + `TestJSTestwaitRatchet` PASS; `npm run verify` PASS; `internal/wsi18n/...` PASS. No warnings observed in run tails. One load flake (`TestPlanUsageAgyDaemonShutdownKillsInFlightProbe`, Close-bound 5.6s under full race-set load) passes isolated non-race (0.45s) and isolated `-race`.
- **Review:** full 4-lens at `:large`, Round 1 + Round 2. Round 1 (correctness `0ec16614`, fit `d3ab02ae`, test `ed6ce9db`, performance `486a354e`) found 1 Important (active-slot lower skew edge) + 2 Minor (retained disabled, real-DOM tagName) — all repaired in `59a3a4d`. Round 2 clean 4/4 over `18bbb823..59a3a4db`: correctness `4b6e5c96`, fit `0025d9db`, test `a39e9cd1`, performance `786e994f` (all under `~/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/`); no `escalation:` signals.
- **Decisions:** `snapshot.entries` keeps live expiry filtering while slot choices build from a second RAM-only skew-tolerant entry build (bounded entry set; performance lens accepted, runtime cost unmeasured); refresh-retained option disabled only on the refresh path (server-resolved clock extra stays enabled); `Array.from` + case-insensitive tagName for real-DOM `HTMLCollection`/`OPTION` semantics the Node mock cannot surface.

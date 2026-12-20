---
title: "플랜 사용량 텔레메트리 비용 표시 소수점 최대 3자리 제한"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 611e073b0e73944e
sage-review-completeness-reviewed: 611e073b0e73944e
completed: 2026-12-21
---

# Cap Telemetry Summary and Price Breakdown USD Display to 3 Decimal Places

## Background

In the Plan Usage Telemetry view (`div.rpop.usage-pop > div.up-pinned > div.d-price-breakdown` and the pinned `Combined cost ($)` summary, shared with the Session Usage modal), visible USD values currently call the exact formatter (the function returned by `tmCostFormatter()` with its second argument `true`, max 12 fraction digits (`agents-plugin-tool/internal/wsdashboard/assets/usage-token-matrix.js#L307-L317`; callers in `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js#L185-L230`)), rendering unwieldy numbers such as `$11,526.95406601164`, `$28.72297814964`, `$5.13120252`, and `$11,493.099885342`.

Owner directive (2026-12-21 06:52 KST, screenshot capture on `.d-price-breakdown` & Telemetry pinned summary): cap these visible USD numbers to at most 3 decimal places.

## Decisions

- `(6345)` [confirmed, Owner screenshot note 2026-12-21 06:52 KST]: Cap visible USD display amounts in the Telemetry pinned summary (`usage-token-view-d.js` pinned `Combined cost ($)` and shared `session-usage-modal.ts` KPI) and `.d-price-breakdown` source amounts (`provider_actual`, `pi_estimate`, `pricing_catalog_estimate`) to at most 3 decimal places:
  - Add a 3-decimal USD display mode/formatter alongside compact (max 2) and exact (max 12) in `agents-plugin-tool/internal/wsdashboard/assets/usage-token-matrix.js`:
    - `Intl.NumberFormat("en-US", { style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 3 })`
    - `usd === 0` -> `"$0.00"`
    - `0 < usd < 0.001` -> `"<$0.001"`
    - Absent / unavailable source or summary -> `"—"` (unchanged)
  - Use this 3-decimal formatter for the visible text of `.d-price-breakdown` `.d-price-amount` USD rows and the `summary = true` visible text in `patchPrice` (`usage-token-view-d.js`, which also updates `session-usage-modal.ts` via the shared View-D table kit).
  - Preserve full exact precision (`exact = true`, max 12 fraction digits) in hover `title` tooltips (including `patchPrice` `title` and setting an exact hover `title` on `.d-price-amount` when it displays a USD value so exact figures remain inspectable on hover).
  - Leave View-D telemetry table harness/model/footer compact cells (max 2 fraction digits, `<$0.01`), View C heatmap (`usage-token-view-c.js`), `usage-werk.js`, and Go backend JSON payloads untouched.
  - Rejected: changing the shared `exact = true` formatter globally to 3 digits (would silently truncate exact hover tooltips, View C heatmap, and Werk tooltips).

- `(6346)` [auto-confirmed announced, `ai-docs/manuals/release-compatibility.md`]: Pure frontend display formatting change; `T0` transparent with no MCP, HTTP, or on-disk schema impact.

- `(6360)` [auto-confirmed technical, design-review autonomous issue]: Update the direct `$0.025011261234` summary assertion in `agents-plugin-tool/internal/wsdashboard/testdata/usage-token-matrix.browser.cjs` (search `$0.025011261234`) to `$0.025` alongside the shared fixture and unit expectations, so the existing browser verification checks the prescribed visible output. Rejected: updating only the shared fixture, which leaves the separate browser assertion expecting superseded exact visible text.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

- Manuals governing edited paths (`AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/testing.md`
- Rebuild frontend assets (`node agents-plugin-tool/frontend/build.mjs`) and verify generated assets are present (bundles under `assets/generated/` are git-ignored, not tracked output; `ai-docs/manuals/frontend-authoring.md` §2) if `session-usage-modal.ts` or bundled assets are touched.
- Unified test wait criteria (`testing.md`, `frontend-authoring.md`): no new raw sleeps or timeout literals.

## Prior Decisions

- 9d8d1fc81e (2026-12-17, commit): "The session and telemetry summaries share View D so source labels, precise amounts, partial status and token fractions stay aligned without new cards or controls." — bearing: supports
- 4affc75e4a (2026-12-17, commit): "The 1280px Chromium capture split the Korean partial label between syllables beside a 12-decimal amount. Keep words intact while retaining overflow wrapping for long prices." — bearing: constrains
- 08c119abf3 (2026-12-18, commit): "Show the two catalog timestamps independently and match rate metadata to model dimensions. A single base source title would misattribute OpenRouter rates." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names two JS assets, two unit tests, a shared fixture, and the existing browser harness. |
| scope.surface | cross-module | Shared View-D table kit serves telemetry assets and frontend/src/lib/session-usage-modal.ts#L344. |
| scope.new_public_symbol | no | Phase 1 adds a formatter mode within existing assets; no exported API addition specified. |
| scope.new_type_contract | no | Existing patchPrice signature and backend payloads remain; formatting only. |
| scope.test_surface | existing | internal/wsdashboard/usage-token-matrix.test.js; frontend/src/lib/session-usage-modal.test.ts; existing browser harnesses. Paths relative to agents-plugin-tool/. |
| complexity.reuse_points | confirmed | tmCostFormatter and shared View-D patchPrice/breakdown; assets/usage-token-view-d.js#L185-L231 under internal/wsdashboard/. |
| complexity.side_effect_risk | moderate | Shared formatter also supplies View C and Werk exact tooltips; preserve existing modes. |
| risk.correctness | moderate | Tiny positive, explicit zero, unavailable values, and exact hover precision must stay distinct. |
| risk.fit | low | Decisions 6345–6346 prescribe output, scope, and compatibility; existing shared table kit covers both hosts. |
| risk.test | moderate | Locale-sensitive assertions and browser asset builds cover two hosts; browser tests require Playwright. |
| risk.security_or_contract | low | Phase 1 changes rendered currency text and titles only; no payload, store, or protocol changes per Decision 6346. |

## Phases

### Phase 1: 3-decimal USD display for Telemetry summary and price breakdown

1. **Formatter & View-D wiring (`assets/usage-token-matrix.js`, `assets/usage-token-view-d.js`)**:
   - Add the 3-decimal USD formatter (`min 2, max 3`, `0 -> "$0.00"`, `0 < usd < 0.001 -> "<$0.001"`) in `usage-token-matrix.js`.
   - Use it for visible text in `.d-price-breakdown` USD `.d-price-amount` elements and `patchPrice(..., summary=true)` while keeping exact (max 12) precision in hover `title` tooltips (and adding exact hover `title` to USD `.d-price-amount` elements).
2. **Tests & Fixtures**:
   - Update `agents-plugin-tool/internal/wsdashboard/usage-token-matrix.test.js`, `agents-plugin-tool/frontend/src/lib/session-usage-modal.test.ts`, and `agents-plugin-tool/internal/wsdashboard/testdata/usage-token-fixture.cjs` for 3-decimal visible output (including `$0.000011261234 -> <$0.001`, `$0.525011261234 -> $0.525`, `$28.72297814964 -> $28.723`, `$0.50 -> $0.50`, `$0.00 -> $0.00`) and exact hover `title` preservation. Also update the direct summary assertion in `agents-plugin-tool/internal/wsdashboard/testdata/usage-token-matrix.browser.cjs` from `$0.025011261234` to `$0.025` (Decision 6360). Verify refresh transitions retain exact USD titles and clear stale USD titles when the amount becomes unavailable.
   - From `agents-plugin-tool/`, run `node --test internal/wsdashboard/usage-token-matrix.test.js frontend/src/lib/session-usage-modal.test.ts` (Node >=24; `frontend/package.json`) and `go test -tags browser ./internal/wsdashboard -run '^(TestUsageTokenMatrixBrowser|TestSessionUsageModalBrowser)$'` with Playwright configured and built frontend assets. The Go tests launch `testdata/usage-token-matrix.browser.cjs` and `testdata/session-usage-modal.browser.cjs` respectively (`internal/wsdashboard/usage_token_matrix_browser_test.go#L18-L40`, `internal/wsdashboard/session_usage_modal_browser_test.go#L20-L87`).

## Verified Implementation Sites

- Superseded display call sites: `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js#L198-L205` passes summary through the exact flag; `#L223-L225` formats source USD exactly. These are the sites to replace for visible output; the exact formatter itself remains required by hover titles, View C, and Werk (`usage-token-view-c.js#L202`, `usage-werk.js#L856-L916`). No whole obsolete component was identified.
- The Session Usage modal calls the shared `table.patchPrice(ui.price, view.totals, true)` (`agents-plugin-tool/frontend/src/lib/session-usage-modal.ts#L344`) and mounts its breakdown at `#L165`; no separate formatter is needed there.
- Existing breakdown refresh has no amount hover title (`agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js#L214-L229`).

### Result (ea33b7a) - 2026-12-21

- Landed: 3-decimal USD display mode in `tmCostFormatter()` (`usage-token-matrix.js`, `currency(3, 2)`: min 2/max 3, `0<usd<0.001` → `<$0.001`, `0` → `$0.00`); `patchPrice` summary visible text and `.d-price-breakdown` USD `.d-price-amount` rows use it (`usage-token-view-d.js`), with exact max-12 hover `title`s preserved on summary/breakdown amounts and stale titles cleared when a source becomes unavailable. Compact cells, View C, Werk, and backend payloads unchanged. Tests/fixtures updated: `usage-token-matrix.test.js` (en/ko loop incl. tiny, partitions, cost-only zero/tiny/`$28.723` rounding, title refresh/clear), `session-usage-modal.test.ts` (same transitions incl. refresh clear), `testdata/usage-token-fixture.cjs` (shared browser visible-cost assertion + exact title), `testdata/usage-token-matrix.browser.cjs` (`$0.025011261234` → `$0.025`, Decision 6360).
- Verification: `node --test internal/wsdashboard/usage-token-matrix.test.js frontend/src/lib/session-usage-modal.test.ts` → 24 pass; `npm run typecheck` (frontend) → exit 0; `node frontend/build.mjs` (95 bundles) + `go test -tags browser ./internal/wsdashboard -run '^(TestUsageTokenMatrixBrowser|TestSessionUsageModalBrowser)$'` with Playwright env → `ok 23.664s`.
- Review: lead-approved `lite` scope over `0f9308b5bfaa874d79e345b6540b40f505d1235d..ea33b7ae1764edb53393f33f42585c3f479be8e2` — `code-review-lite:medium` and `code-review-performance:medium` both clean, no `escalation:` signal, clean review receipts recorded.
- Decisions: reused existing `currency()` helper with `locale()` + `narrowSymbol` + `minimumFractionDigits: 2` for display3 instead of Decision 6345's literal `Intl.NumberFormat("en-US", ...)`; verified en/ko/en-US produce identical strings (`$0.00`, `$0.001`, `$0.525`, `$28.723`) so output matches the Decision while staying locale-consistent with compact/exact (rationale also in commit `## AI Context`). `tmCostFormatter` gains a third `threeDecimal` argument; existing `(usd, exact)` View C/Werk callers unchanged. A `TestElement.title` accessor in `frontend/src/ws-view/test-dom.ts` was tried and reverted (broke `overview-agents.test.ts` typecheck: subclass declares `title` as instance field); the session test uses a local typed `titleOf` cast instead, no test-dom change lands.

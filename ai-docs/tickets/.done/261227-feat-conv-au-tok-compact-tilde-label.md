---
title: 대화창 도구 호출 추정 토큰(.au-tok) 축약 표기(~+N) 및 최소 너비 축소
related:
  261226-feat-audit-metrics-separation-and-base64-collapse: Follow-up refining conversation-row .au-tok compact label and min-width introduced in Phase 2 Leaf 2B while preserving tooltip and detail-grid estimate wording.
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 54162e1ea706acc7
sage-review-completeness-reviewed: 54162e1ea706acc7
promoted: 2026-12-27
completed: 2026-12-27
---

# Compact tilde-only conversation .au-tok estimate label (~+N) and width reduction

## Background

Phase 2 Leaf 2B of `261226-feat-audit-metrics-separation-and-base64-collapse` (merged via `f5ade41063`, commits `f7dc1437af` and `1c9aa3d7a5`) rendered conversation tool-call `.au-tok` pills using the localized `js.audit.tok.est` string (`~+2.1k 추정` in Korean, `~+2.1k est.` in English) and widened `.au-tok` `min-width` from `34px` to `84px` so the extra word fits cleanly.

In daily conversation timelines, combining both `~` and a localized word (`추정` / `est.`) widens every tool-call row badge and adds visual noise, even though `~` already signals an estimate and both the hover tooltip (`js.audit.tok.est.title`) and the audit-detail meta grid (`dashboard-audit-window.js`) already carry the full localized estimate explanation.

## Decisions

- `(9775)=a` (2026-12-27): Shorten the conversation tool-call `.au-tok` row pill to compact tilde-only `~+N` (for example `~+2.1k`, dropping `추정` / `est.` from the row pill), reduce `.au-tok` `min-width`, and keep localized estimate wording on hover tooltips and audit-detail surfaces.
- `(9781)=ok` (2026-12-27): Keep `js.audit.tok.est` untouched in all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`) and emit locale-neutral `"~" + compact` directly in `auFormatEstLabel` (`dashboard-audit.js`) and the `syncHydratedTok` fallback (`dashboard-conversation-merge.js`), preserving full localized estimate wording in the shared audit-detail meta grid (`dashboard-audit-window.js`).
- `(9792)=a` (2026-12-27) corrects the file count in `(9781)` to 3 tracked assets and 4 test files (7 total). The fourth test extracts the real formatter. Change only its `~4000B est.` expectation to `~4000B` and preserve all mutation, scan and timing guards.
- `(9794)=a` (2026-12-27) supersedes the 34px width in `(9782)`. Reduce `.au-tok` `min-width` from `84px` to `52px` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit.css`. This saves 32px while retaining the 1px right-axis tolerance. In isolated headless Chromium 159 with the repository CSS, the duration right edge shifted 0.00px relative to an empty spacer for `~+300`, `~+2.1k`, `~+2.2M` and `~+99.9k` at 52px. Add a long-label geometry assertion in `testdata/audit-view.browser.cjs` within the seven-file scope.
- `(9783)=ok` (2026-12-27): Compatibility tier **T0** (transparent presentation-only UI/CSS/test change with zero MCP, store, event, manifest, or API changes) on the `0.57.1` `develop` track as standalone ticket `261227-feat-conv-au-tok-compact-tilde-label`.
- `(9784)=a` (2026-12-27): Promote to `ready/` immediately for Home Main `0.57.1` dispatch.
- Prior `(9568)=a` (2026-12-26): Retain the per-call byte-based `(in_bytes + out_bytes) / 4` estimate on tool-call rows and visually distinguish estimates from exact token counts.
- Rejected:
  - Keep `~+2.1k 추정` / `~+2.1k est.` with `84px` `min-width` (`(9775)` option b) — unnecessary horizontal clutter on dense conversation tool-call rows.
  - Drop both `~` and `추정`/`est.` leaving bare `+2.1k` (`(9775)` option c) — makes byte-based estimates visually indistinguishable from exact token deltas.
  - Remove the per-call estimate pill from conversation rows (`(9775)` option d) — sacrifices quick per-call size scanability already settled under `(9568)=a`.
  - Edit `js.audit.tok.est` across all 11 locale tables to `~{0}` or add a redundant `~{0}` locale key (`(9781)` rejected alternative) — replacing the shared key would strip localized wording from the audit-detail grid (`dashboard-audit-window.js`). Either alternative would touch 11 more files (18 total).
  - Restore `34px` as originally chosen in `(9782)` — the same Chromium measurement showed drift of 4.11px for `~+300`, 10.13px for `~+2.1k` and `~+2.2M`, and 16.16px for `~+99.9k`, exceeding the 1px tolerance.
  - Park in `todo/` backlog (`(9784)` option b) — Owner chose immediate `ready/` promotion for `0.57.1`.

## Constraints

- Leave all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json` untouched; emit locale-neutral `"~" + compact` directly in conversation-row formatters.
- Tracked dashboard assets under `agents-plugin-tool/internal/wsdashboard/assets/` are edited directly (`dashboard-audit.js`, `dashboard-conversation-merge.js`, `dashboard-audit.css`); they are not generated from `agents-plugin-tool/frontend/src/` or `generated_assets.go`.
- Preserve deliberately untouched surfaces:
  - Hover tooltip (`js.audit.tok.est.title`) retains full localized estimate wording.
  - Audit-detail meta grid (`.au-meta` / `.au-v` rendered by `dashboard-audit-window.js`) retains full localized estimate wording (`~+... est. (...)`).
  - Mail-notification row token labels (`+<compact>`) remain untouched.
  - Keep the `+` prefix checks in `testdata/conv-sumi-visual.browser.cjs#L424-L426`. Its audit fixture supplies only a thinking event (`conv_sumi_visual_browser_test.go#L209-L222`), so `auApplyHydration` leaves the server-rendered `+N` intact (`dashboard-audit.js#L37-L43`, `page_format.go#L354-L360`).
  - Right-axis alignment (`<=1px`) and empty-token spacer invariants remain intact without loosening browser or unit test guards.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

## Prior Decisions

- 1c9aa3d7a5 (2026-12-27, commit): "TestConversationRowGrammarBrowser caught a 28.19px right-column axis drift between hydrated tool rows (~+... est.) and mail/empty .au-hid rows under min-width: 34px." — bearing: constrains
- 63a0b032e1 (2026-12-27, commit): "Decision (9568) labels hydrated .au-tok byte estimates explicitly (~+N est.) and surfaces request-level ctx_after - ctx_before delta in the tooltip." — bearing: constrains
- f7dc1437af (2026-12-27, commit): "wbupdate-virtualstore-perf.test.cjs extracts hydration functions by name, so its list and expected label changed with them." — bearing: supports
- edf5ed2667 (2026-12-27, commit): "Review repair R1-UI for ticket 261226-feat-audit-metrics-separation-and-base64-collapse; each dashboard-audit*.js must stay under 40,960 bytes." — bearing: constrains
- 761c79c90b (2026-12-14, commit): "Rejected alternative: keeping coarse <=26px/<=28px height ceilings or skipping light-theme and compact right-axis assertions." — bearing: constrains

Decisions `(9775)` and `(9794)` supersede the hydrated row suffix and the 84px minimum in `63a0b032e1` and `1c9aa3d7a5`. The tilde still marks the per-call estimate under `(9568)`. The tooltip, detail grid and alignment checks stay in force.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `dashboard-audit.js`, `dashboard-conversation-merge.js`, `dashboard-audit.css` and existing dashboard tests listed in Phase 1 |
| scope.surface | internal | The three assets are bundled within wsdashboard (`pages.go#L92`, `pages.go#L232`, `pages.go#L444`). Only the hydrated row label and shared minimum width change. |
| scope.new_public_symbol | no | `window.WsAudit.formatEstLabel` already exposes `auFormatEstLabel` in `dashboard-audit.js#L615`. |
| scope.new_type_contract | no | `dashboard-audit.js#L96-L99` and `dashboard-conversation-merge.js#L69-L79` consume compact strings and produce text. |
| scope.test_surface | existing | `frontend-audit.test.js#L1396`, `testdata/audit-view.browser.cjs#L73-L76`, `testdata/conv-live-call-graft.test.cjs#L275-L325`, `testdata/wbupdate-virtualstore-perf.test.cjs#L802-L865` |
| complexity.reuse_points | confirmed | `auApplyHydration` calls the formatter at `dashboard-audit.js#L56-L65`. `syncHydratedTok` uses its export or the inline fallback at `dashboard-conversation-merge.js#L77`. |
| complexity.side_effect_risk | moderate | `dashboard-audit.css#L179-L187` also sizes mail and empty cells. `dashboard-conv-trace-grid.css#L175-L190` keeps empty cells in the layout. |
| risk.correctness | moderate | Hydration and live completion share a label but can take different code paths. `dashboard-audit-window.js#L117` and `dashboard-audit-window.js#L609` retain localized tooltip and detail text. |
| risk.fit | moderate | Border-box sizing (`agents-plugin-tool/internal/wswhiteboard/assets/page.css#L156`) and 8px horizontal padding (`dashboard-audit-rows.css#L123-L134`) leave 44px for text at 52px. See `(9794)` for measured offsets. |
| risk.test | moderate | The hydration harness extracts the formatter by name. Phase 1 adds a long-label geometry check to `audit-view.browser.cjs`. Existing browser checks compare widths and right edges within 1px in `conversation-row-grammar.browser.cjs#L193-L198` and `conv-sumi-visual.browser.cjs#L418-L433`. |
| risk.security_or_contract | low | Decision `(9783)` limits the change to T0 display text, CSS and tests. No API, storage, locale key or permission changes. |

## Phases

### Phase 1: Compact tilde-only conversation `.au-tok` label and width reduction

- **Goal:** Display conversation tool-call `.au-tok` row pills as compact tilde-only `~+N` (for example `~+2.1k`) and reduce `.au-tok` `min-width` from `84px` to `52px`, while keeping localized estimate explanations on hover tooltips and the audit-detail meta grid.
- **Scope (locate by symbol/text search):**
  - Emit locale-neutral `"~" + compact` directly in `auFormatEstLabel` (`window.WsAudit.formatEstLabel`) in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit.js` and the hydrated-row fallback (`syncHydratedTok`) in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation-merge.js`, leaving `js.audit.tok.est` in `agents-plugin-tool/internal/wsi18n/tables/*.json` untouched.
  - Reduce `.au-tok` `min-width` from `84px` to `52px` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit.css`.
  - Update conversation-row label expectations in `agents-plugin-tool/internal/wsdashboard/frontend-audit.test.js`, `agents-plugin-tool/internal/wsdashboard/testdata/audit-view.browser.cjs`, and `agents-plugin-tool/internal/wsdashboard/testdata/conv-live-call-graft.test.cjs` (keeping tooltip, audit-detail meta-grid, mail-token, and `>=34px`/`<=1px` alignment guard assertions intact).
  - In `testdata/audit-view.browser.cjs`, compare the right edge of a visible `.au-dur` beside a long hydrated label with its position beside an empty `.au-tok` spacer. Use the existing hydrated row (`~+2.2M`) and include a seven-character sample (`~+99.9k`). The test can measure the same row with temporary token text in one synchronous browser evaluation, restoring the original text afterward. Keep the fixture and Go wrapper unchanged.
  - In `agents-plugin-tool/internal/wsdashboard/testdata/wbupdate-virtualstore-perf.test.cjs`, change only the P1-5 `newTok.textContent` expectation from `~4000B est.` to `~4000B`. The stub supplies `4000B` to the extracted formatter (`testdata/wbupdate-virtualstore-perf.test.cjs#L802-L865`). Preserve all mutation, scan and timing guards.
- **Out of scope:** Changing the `(in_bytes + out_bytes) / 4` byte-estimate formula, changing mail-row `+N` tokens, altering turn-footer `~+N tok` labels, or removing estimate wording from tooltips or the audit-detail view.
- **Verification:**
  - From `agents-plugin-tool/internal/wsdashboard/`, run `node --test frontend-audit.test.js frontend-audit-rows.test.js testdata/conv-live-call-graft.test.cjs testdata/wbupdate-virtualstore-perf.test.cjs`. Check the formatter, hydrated labels, merge fallback, tooltip, detail grid and empty spacers. Verify P1-5 renders `~4000B` after the coalesced animation frame and leaves the previously hydrated row untouched.
  - From `agents-plugin-tool/` with the frontend built and Playwright available, run `go test -count=1 -v -tags browser -run '^(TestAuditViewBrowser|TestConversationRowGrammarBrowser|TestConversationRowOverflowBrowser|TestConvSumiVisualBrowser)$' ./internal/wsdashboard`. Confirm all four tests run without skips. Check the mail-time and tool-duration right edges at 440px and 1440px in `testdata/conversation-row-overflow.browser.cjs#L103`. Check compact `~+2.2M` and `~+20` in `testdata/audit-view.browser.cjs`. Assert that the empty spacer occupies space and that the duration right edge moves by at most 1px for both `~+2.2M` and `~+99.9k` relative to the empty spacer. Retain the `<=1px` alignment and `>=34px` spacer guards in `testdata/conversation-row-grammar.browser.cjs` and `testdata/conv-sumi-visual.browser.cjs`.
  - From `agents-plugin-tool/`, run `go test -count=1 -run '^TestConversationMailAndWakeTokenCount$' ./internal/wsdashboard` and `go test -count=1 -run '^(TestEveryUsedKeyIsInTheEnglishTable|TestEveryEnglishKeyIsUsed|TestOtherTablesHoldEveryEnglishKey|TestPlaceholdersMatchEnglish)$' ./internal/wsi18n`.

### Result (aa804a2078) - 2026-12-27

Landed: the conversation tool-call `.au-tok` pill reads `~+N` on both the hydration path (`auFormatEstLabel`) and the merge fallback (`syncHydratedTok`); `.au-tok` `min-width` is `52px`. Locale tables, tooltip, detail grid and mail tokens are unchanged. `audit-view.browser.cjs` checks that the duration right edge stays within 1px of the empty spacer for `~+2.2M` and `~+99.9k`.

Verification:
- `TestAuditViewBrowser`, `TestConversationRowGrammarBrowser`, `TestConversationRowOverflowBrowser`, `TestConvSumiVisualBrowser`: PASS, no skips (headless).
- With `min-width: 34px` the new assertion fails (`~+2.2M` drifts -10.125px).
- Named Node files: 175/175. `TestJSTestwaitRatchet`, `TestTestwaitRatchet`, `TestCSSClassesDoNotCollideAcrossModules`, `TestScriptLineStartMetadata`, `TestConversationMailAndWakeTokenCount`, the four wsi18n table tests and `go vet` (with and without `-tags browser`): pass.
- All wsdashboard Node suites: 5260 of 5360 pass, 78 fail; the failing list is identical in a tree copy with this change reverted.
- Review: lite (lead-approved), correctness/test and performance both clean.

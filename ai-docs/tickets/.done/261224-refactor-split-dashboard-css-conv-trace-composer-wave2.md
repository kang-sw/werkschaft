---
title: Wave 2 대시보드 CSS 그룹 B 기계적 분할 (conv-trace·conversation·composer)
blocked-by:
  - 261224-refactor-split-dashboard-css-ticketmap-board-rail-wave2
related:
  261127-refactor-split-oversized-multi-responsibility-files: umbrella
  261224-refactor-split-dashboard-css-ticketmap-board-rail-wave2: prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 10184760425e248e
sage-review-design-reviewed: 10184760425e248e
completed: 2026-12-24
---

# Wave 2 Mechanical Split: Dashboard CSS Group B (`dashboard-conv-trace.css`, `dashboard-conversation.css`, `dashboard-composer.css`)

## Background

Under Owner decisions `(6927)=a` and `(6928)=a` (2-wave mechanical production code file split targeting `<= 30 KiB` / `30,720 B` per output file with zero behavioral change, tracked under umbrella `261127-refactor-split-oversized-multi-responsibility-files`), three oversized first-party stylesheets in `dashboardStyleFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go:313-400`, `asset_source_test.go:47`, `pages_script_map.go:15-58` joined with `""`) exceed `35 KiB` (`35,840 B`) at baseline `dcd8c839c1`, have **0 `allowlist.tsv` rows**, are LF-only (`i/lf w/lf attr/text=auto eol=lf`, 0 CR bytes), share several common test readers (`frontend-idle.test.js:22`, `usage-render-perf.test.js:143`, `testdata/conv-turn-summary.test.cjs:16`, `testdata/composer-usercmd-compact.test.cjs:776`), and have zero open CSS rules/comments at their cut seams:

1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-trace.css` (`52,206 B`, `950` lines, `pages.go:325`) — cascade-preserving seam at `L414/L415` (`L414` blank, `depth=0`, `inCmt=false`; `L415-420` `/* Unified operational trace row grid: ... */`): `30,177 B` (`L1..414`) + `22,029 B` (`L415..950`) = `52,206 B` (keeps `.hchips .achip[data-wb-nav]` at `L402` together with `.hchips` base `L66-73` in Part 1). Zero `css_animation_invariant_test.go` hits. Key readers: `sent_css_test.go:37,46` (`mustAsset`, `.hchips` in Part 1), `pageview_ctxstrip_test.go:132` (`mustAsset` whole-sheet negative check), `frontend-audit.test.js:789` (raw `readFileSync` checks `grid-template-columns: var(--conv-row-icon, 16px) minmax(0, 1fr) auto;` at `L423` -> **Part 2**!), `frontend-idle.test.js:22`, `usage-render-perf.test.js:143`, `testdata/{textrefs,textfiles,conv-turn-summary,composer-usercmd-compact,loaf-hotfix}.test.cjs`, and `testdata/conversation-continuation.browser.cjs:28`.
2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.css` (`46,387 B`, `573` lines, `pages.go:318`) — cascade-preserving seam at `L262/L263` (`L261` closes `@media (scripting: enabled)`, `L262` blank, `depth=0`, `inCmt=false`; `L263` `/* Display-only conversation projections; ... */`): `24,857 B` (`L1..262`) + `21,530 B` (`L263..573`) = `46,387 B`. Guarded by `css_animation_invariant_test.go:42` (`.caret` at `L206` -> `ws-caret-blink`, with reduced-motion guard at `L257-259` — **both stay in Part 1**, so `:42` stays unchanged!). Key readers: `conversation_log_markdown_test.go:165,183` (uses logical `dashboardTestAsset("assets/dashboard.css")` — works transparently), `testdata/clock-chip-containment.test.cjs:9` (uses `readAssetSource` and checks `.conv-row > .row-time` at `L268` -> Part 2, works automatically once registered in `asset-source.cjs`), `testdata/chat-wb-card-staged-empty.test.cjs:10,42` (reads logical `dashboard.css`), `frontend-idle.test.js:22`, `usage-render-perf.test.js:143,192`, `testdata/{convo-scroll-css,conv-turn-summary,composer-usercmd-compact,loaf-hotfix}.test.cjs`, `testdata/{indicator-compositing,conversation-continuation}.browser.cjs`, plus `internal/wswhiteboard/testdata/ws-view.test.cjs:111` (raw `fs.readFileSync`, whole-sheet negative `max-width: ...ch` check).
3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css` (`43,949 B`, `377` lines, `pages.go:319`) — cascade-preserving seam at `L222/L223` (`L218-221` closes `@media (prefers-reduced-motion: reduce)`, `L222` blank, `depth=0`, `inCmt=false`; `L223` `/* Option D: pips and star medal; ... */`): `27,353 B` (`L1..222`) + `16,596 B` (`L223..377`) = `43,949 B`. Guarded by `css_animation_invariant_test.go:38,40,41,88`:
   - **Stay in Part 1 (unchanged):** `:38` `.ibadge.busy .istop` (`L16`, guards `L199,212-221`) and `:41` `.tt-cmp .d-now::before` (`L175`, guards `L176,218-221`).
   - **Move to Part 2 (update filename key):** `:40` `.bgbadge.active .bg-cursor` (`L326`, `@keyframes` `L327`, paused `L328`, reduced-motion `L329` — all in Part 2) and `:88` `.hud-node.xk[data-state="running"] .xk-cur` (`L259`, `@keyframes` `L258`, paused `L260`, reduced-motion `L261` — all in Part 2). Single-file `checkMotionCSSGuards` keeps passing without any assembled-group override!
   - Key readers: `composer_harness_badge_test.go:68` (`mustAsset`, whole-sheet negative `hud-emblem[data-h` check), `frontend-idle.test.js:22`, `frontend-mockup-idle.test.js:86`, `usage-render-perf.test.js:143,170` (whole-sheet negative `backdrop-filter` check), `testdata/{convo-steer-all,convo-scroll-lock,session-switch-stale-hud,loaf-hotfix,conv-turn-summary,composer-usercmd-compact}.test.cjs`, `testdata/spinner-phase.test.cjs:30` (pre-existing stale `ws-led-blink` assertion, already retired by `css_animation_invariant_test.go:320`), `testdata/indicator-compositing.browser.cjs:66-69` (`:68` `.xk-cur` `L259` and `:69` `.bg-cursor` `L326` move to **Part 2**!), and `testdata/capsules.browser.cjs:15,102`.

`pages.go:29` `//go:embed` already covers `assets/dashboard-*.css`, so all three new `dashboard-*-*.css` fragments embed automatically without touching `pages.go:29` or `pages_script_map.go`.

## Decisions

- **Compatibility Tier:** **T0 (transparent).** Internal CSS fragment decomposition in `dashboardStyleFiles`; assembled stylesheet bytes, cascade order, selectors, and visual rendering remain byte-for-byte identical.
- **Wave 2 mechanical split scope (`(6927)=a`, `(6928)=a`):** Split each of the 3 CSS files verbatim into 2 adjacent cascade-preserving LF-only fragments (`6` output `.css` files total, each `<= 30,720 B`), inserted immediately after its parent file in `dashboardStyleFiles` (`pages.go:313-400`) and `asset_source_test.go:47`:
  - `dashboard-conv-trace.css` (`L1..414`, `30,177 B`) + `dashboard-conv-trace-grid.css` (`L415..950`, `22,029 B`)
  - `dashboard-conversation.css` (`L1..262`, `24,857 B`) + `dashboard-conversation-projections.css` (`L263..573`, `21,530 B`)
  - `dashboard-composer.css` (`L1..222`, `27,353 B`) + `dashboard-composer-hud.css` (`L223..377`, `16,596 B`)
- **`(7072)` (auto-confirmed technical) `dashboard-conv-trace.css` seam (`L414/L415`) and pre-existing stale `spinner-phase.test.cjs:30`:**
  - Cut `dashboard-conv-trace.css` at `L414/L415` (`30,177 B` + `22,029 B`, both `<= 30,720 B`) over `L400/L401` (`29,052 B` + `23,154 B`) so `.hchips .achip[data-wb-nav]` (`L402`) stays cohesive with `.hchips` base rules (`L66-73`) in Part 1 and `dashboard-conv-trace-grid.css` begins cleanly at the `/* Unified operational trace row grid: ... */` banner (`L415`).
  - Migrate `testdata/spinner-phase.test.cjs:30`'s `dashboard-composer.css` file read to `readAssetSource('wsdashboard', 'dashboard-composer.css')` for read hygiene, without modifying its pre-existing stale `/ws-led-blink/` assertion (retired by `css_animation_invariant_test.go:320`; already failing on HEAD with no Go caller).
  - *Rejected:* splitting `.hchips` rules across `L400/L401`; rewriting unrelated retired `ws-led-blink` assertions inside a mechanical split.
- **Keep `css_animation_invariant_test.go` and `testdata/asset-source.cjs` exact:**
  - Update ONLY `css_animation_invariant_test.go:40` (`.bgbadge.active .bg-cursor`) and `:88` (`.hud-node.xk[data-state="running"] .xk-cur`) to `wsdashboard/assets/dashboard-composer-hud.css|...` (all keyframes, paused, and reduced-motion guards for both rules live in Part 2; `:38`, `:41`, `:42` remain in Part 1 unchanged).
  - Register all 3 ordered fragment arrays in `testdata/asset-source.cjs:38` `fragments` map (automatically serving `testdata/clock-chip-containment.test.cjs:9`), and migrate raw single-file Go/JS/browser readers itemized in Phase 1.
- **Serialized behind CSS Group A:** Blocked by `261224-refactor-split-dashboard-css-ticketmap-board-rail-wave2` so `pages.go`, `asset_source_test.go`, `css_animation_invariant_test.go`, `testdata/asset-source.cjs`, `frontend-idle.test.js`, `usage-render-perf.test.js`, `testdata/loaf-hotfix.test.cjs`, and `testdata/indicator-compositing.browser.cjs` edits land serially without merge conflicts.
- **Rejected:** Reordering CSS rules across cascade boundaries; altering any animation invariant or dropping any whole-sheet negative test assertion; editing `allowlist.tsv`, `pages_script_map.go`, `harness_name_scan_test.go`, or `.gitattributes`.

## Constraints

- Strict behavioral and visual equivalence: exact cascade order preserved; zero-separator (`""`) concatenated CSS byte parity verified via `cmp` against pre-split originals for all 3 stylesheets.
- Every resulting `.css` file must be strictly `<= 30,720 B` (`30 KiB`) and LF-only (0 CR bytes).
- New fragment filenames (`dashboard-conv-trace-grid.css`, `dashboard-conversation-projections.css`, `dashboard-composer-hud.css`) contain zero harness tokens (`werk`, `codex`, `claude`, `agy`, `pi`) so `TestCommonCodeHasNoHarnessNameBranch` stays clean with zero `harness_name_scan_test.go` edits.
- Preserve whole-sheet negative assertions in `pageview_ctxstrip_test.go:132`, `composer_harness_badge_test.go:68`, `frontend-idle.test.js:22`, `usage-render-perf.test.js:143,170`, `testdata/loaf-hotfix.test.cjs:19` (use per-sheet `readAssetSource` 2-fragment concat, NOT the full `dashboard.css` bundle per Wave 1 `(6950)`), and `internal/wswhiteboard/testdata/ws-view.test.cjs:111`.
- Do not modify `allowlist.tsv`, `pages_script_map.go`, `harness_name_scan_test.go`, `dashboard-ticketmap.css`, `dashboard-board.css`, `dashboard-rail.css`, or `.gitattributes`.
- Cited line numbers (`pages.go`, `asset_source_test.go`, `css_animation_invariant_test.go`, etc.) are baseline `dcd8c839c1` evidence; rebase onto `develop` after `261224-refactor-split-dashboard-css-ticketmap-board-rail-wave2` lands and locate insertion points by filename/symbol rather than fixed line numbers.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Affected Files

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-trace.css` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-trace-grid.css` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.css` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation-projections.css` (add)
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css` (modify) + `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-hud.css` (add)
- `agents-plugin-tool/internal/wsdashboard/pages.go` (`dashboardStyleFiles`) & `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`
- `agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go` (`:40`, `:88` -> `dashboard-composer-hud.css`)
- `agents-plugin-tool/internal/wsdashboard/sent_css_test.go` (`:37,46`), `pageview_ctxstrip_test.go` (`:132`), `composer_harness_badge_test.go` (`:68`)
- `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs` (`:38` `fragments` map)
- `agents-plugin-tool/internal/wsdashboard/frontend-audit.test.js` (`:789`), `frontend-idle.test.js` (`:22`), `frontend-mockup-idle.test.js` (`:86`), `usage-render-perf.test.js` (`:143,170,192`)
- `agents-plugin-tool/internal/wsdashboard/testdata/{composer-usercmd-compact,loaf-hotfix,convo-scroll-css,convo-steer-all,convo-scroll-lock,session-switch-stale-hud,textrefs,textfiles,conv-turn-summary,spinner-phase}.test.cjs`
- `agents-plugin-tool/internal/wsdashboard/testdata/{indicator-compositing,conversation-continuation,capsules}.browser.cjs`
- `agents-plugin-tool/internal/wswhiteboard/testdata/ws-view.test.cjs` (`:111`)

## Prior Decisions

- `261127-refactor-split-oversized-multi-responsibility-files` (2026-12-24, Decisions): "`(6927)=a` Bucket A production-first 2-wave split (Wave 2 `35–60 KiB`, target `<= 30,720 B`, T0 transparent); `(6928)=a` serialized `pages.go` / `asset_source_test.go` slots." — bearing: constrains
- `261224-refactor-split-dashboard-css-wave1` (2026-12-24, Decisions): "Verbatim CSS fragment split in `dashboardStyleFiles` with `""` join, `testdata/asset-source.cjs` explicit fragment lists, exact `css_animation_invariant_test.go` allowance key updates, and `(6950)` isolated concat for negative readers." — bearing: supports
- `d79ba38e92a1` (2026-12-13, commit): "Non-.au- CSS rules (`.ws-restore-*`) live in `dashboard-conv-trace.css` to satisfy `TestAuditCSSUsesAuPrefix` on `dashboard-audit-rows.css`." — bearing: constrains
- `fa9ecae33101` (2026-12-14, commit): "Scoped `.hchips .achip.tchip` stacking/wrapping rules in `dashboard-conv-trace.css` verified by `sent_css_test.go`." — bearing: constrains
- `4a1f1153ec4b` (2026-12-23, commit): "Conversation continuation seam styles in `dashboard-conversation.css` proven by `conversation-continuation.browser.cjs` (T0 display-only)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 CSS assets split into 6 fragments plus `pages.go`, 5 Go tests, `testdata/asset-source.cjs`, 14 JS/Node test files, 3 Playwright `.browser.cjs` specs, and `internal/wswhiteboard/testdata/ws-view.test.cjs` |
| scope.surface | cross-module | Touches `internal/wsdashboard` stylesheets/tests and `internal/wswhiteboard/testdata/ws-view.test.cjs:111` (exercised by `TestWSViewRuntime`) |
| scope.new_public_symbol | no | CSS selectors, custom properties, and cascade order are byte-for-byte identical |
| scope.new_type_contract | no | Zero HTTP, DOM, store, schema, or manifest contract changes |
| scope.test_surface | existing | Updates existing Go/Node/browser contract tests (`asset_source_test.go`, `css_animation_invariant_test.go`, `pageview_ctxstrip_test.go`, `composer_harness_badge_test.go`, `testdata/asset-source.cjs`, and direct readers) |
| complexity.reuse_points | confirmed | Extends Wave 1 CSS split (`261224-refactor-split-dashboard-css-wave1`, `4811751c7d40`) and CSS Group A (`261224-refactor-split-dashboard-css-ticketmap-board-rail-wave2`) `dashboardStyleFiles` + `testdata/asset-source.cjs:38` pattern |
| complexity.side_effect_risk | moderate | Edits shared `pages.go`, `asset_source_test.go`, `css_animation_invariant_test.go`, `testdata/asset-source.cjs`, 3 Go tests, 14 JS/Node readers, 3 browser specs, and `wswhiteboard/testdata/ws-view.test.cjs` |
| risk.correctness | moderate | Exact verbatim `""` concatenation, brace-balanced seams (`L414/415`, `L262/263`, `L222/223`), and exact `css_animation_invariant_test.go:40,88` key migration (with both guards staying co-located in Part 2) |
| risk.fit | low | Mechanical Wave 2 CSS split serialized behind CSS Group A; existing `//go:embed assets/dashboard-*.css` (`pages.go:29`) covers all 3 new fragments |
| risk.test | moderate | Part 2 moves break raw readers (`frontend-audit.test.js:789` `L423`, `indicator-compositing.browser.cjs:68-69` `L259,326`) and whole-sheet negative readers (`pageview_ctxstrip_test.go:132`, `composer_harness_badge_test.go:68`, `ws-view.test.cjs:111`) unless updated atomically |
| risk.security_or_contract | moderate | Preserves byte-identical served `dashboard.css` cascade, `TestCSSInfiniteAnimationBudget` per-file guards, `TestAuditCSSUsesAuPrefix`, `TestCommonCodeHasNoHarnessNameBranch`, and zero `allowlist.tsv` / `.gitattributes` churn |

## Phases

### Phase 1: Mechanically split dashboard-conv-trace.css, dashboard-conversation.css, and dashboard-composer.css into <= 30 KiB fragments

Before editing any file (after rebasing onto CSS Group A), capture `PRE_SPLIT_SHA=$(git rev-parse HEAD)` for the verbatim byte-parity and untouched-path checks in `## Verification`.

1. **Split the 3 CSS files verbatim (LF-only, `<= 30,720 B` each, exact cascade order):**
   - `dashboard-conv-trace.css` (`52,206 B`, `950` L): per `(7072)`, retain `L1..414` (`30,177 B`, keeps `.hchips` base `L66-73` and `.hchips .achip[data-wb-nav]` `L402` together) in `dashboard-conv-trace.css`; move `L415..950` (`22,029 B`, `/* Unified operational trace row grid: ... */`..end) into `dashboard-conv-trace-grid.css`.
   - `dashboard-conversation.css` (`46,387 B`, `573` L): retain `L1..262` (`24,857 B`, keeps `.caret` `L206` and reduced-motion guard `L257-259`) in `dashboard-conversation.css`; move `L263..573` (`21,530 B`, `/* Display-only conversation projections; ... */`..end) into `dashboard-conversation-projections.css`.
   - `dashboard-composer.css` (`43,949 B`, `377` L): retain `L1..222` (`27,353 B`, keeps `.ibadge.busy .istop` `L16`, `.tt-cmp .d-now::before` `L175`, and their guards `L176,199,212-221`) in `dashboard-composer.css`; move `L223..377` (`16,596 B`, `/* Option D: pips and star medal; ... */`..end, including `.hud-node.xk[data-state="running"] .xk-cur` `L258-261` and `.bgbadge.active .bg-cursor` `L326-329`) into `dashboard-composer-hud.css`.
2. **Update loader & Go tests (locate by filename after CSS Group A rebase):**
   - `agents-plugin-tool/internal/wsdashboard/pages.go`: insert `"dashboard-conversation-projections.css"` after `"dashboard-conversation.css"` (`:318`), `"dashboard-composer-hud.css"` after `"dashboard-composer.css"` (`:319`), and `"dashboard-conv-trace-grid.css"` after `"dashboard-conv-trace.css"` (`:325`) in `dashboardStyleFiles` (`:313-400`).
   - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`: mirror the exact same 3 insertions in `TestDashboardAssetSourceAssembly` (`"dashboard.css"` at `:47`).
   - `agents-plugin-tool/internal/wsdashboard/css_animation_invariant_test.go`: update `:40` (`"wsdashboard/assets/dashboard-composer.css|.bgbadge.active .bg-cursor"`) and `:88` (`"wsdashboard/assets/dashboard-composer.css|.hud-node.xk[data-state=\"running\"] .xk-cur"`) to `"wsdashboard/assets/dashboard-composer-hud.css|..."`. Leave `:38`, `:41`, `:42` unchanged.
   - Update whole-sheet / direct Go `mustAsset` readers:
     - `pageview_ctxstrip_test.go:132`: include `"dashboard-conv-trace-grid.css"` alongside `"dashboard-conv-trace.css"` so the negative `ctx-tip`/`.ctx-bd` check covers both parts.
     - `composer_harness_badge_test.go:68`: check both `"dashboard-composer.css"` and `"dashboard-composer-hud.css"` so the negative `hud-emblem[data-h` check covers both parts.
     - `sent_css_test.go:37,46`: concatenate `"dashboard-conv-trace.css"` + `"dashboard-conv-trace-grid.css"` (or keep Part 1 + cover Part 2 for parity; `.hchips` stays in Part 1). (Note: `conversation_log_markdown_test.go:165,183` already reads logical `dashboardTestAsset("assets/dashboard.css")` and needs no change.)
3. **Update `testdata/asset-source.cjs` & migrate direct JS/browser readers:**
   - `agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs:38`: register `"dashboard-conv-trace.css": ["dashboard-conv-trace.css", "dashboard-conv-trace-grid.css"]`, `"dashboard-conversation.css": ["dashboard-conversation.css", "dashboard-conversation-projections.css"]`, and `"dashboard-composer.css": ["dashboard-composer.css", "dashboard-composer-hud.css"]` in `fragments` (automatically serving `testdata/clock-chip-containment.test.cjs:9`).
   - Migrate mandatory raw JS/Node readers (Part 2 rules or whole-sheet negative checks) to `readAssetSource('wsdashboard', ...)`:
     - `frontend-audit.test.js:789` (checks `dashboard-conv-trace.css:423` -> Part 2!)
     - `frontend-idle.test.js:22`, `usage-render-perf.test.js:143,170,192`, `testdata/composer-usercmd-compact.test.cjs:776`, `testdata/loaf-hotfix.test.cjs:19` (per-sheet `readAssetSource`, NOT full `dashboard.css` bundle)
     - `internal/wswhiteboard/testdata/ws-view.test.cjs:111`: replace raw `fs.readFileSync` of `../../wsdashboard/assets/dashboard-conversation.css` with the `readAssetSource('wsdashboard', 'dashboard-conversation.css')` helper already imported at the top of `ws-view.test.cjs` (used alongside `readAssetSource('wswhiteboard', 'ws-view.css')` on the same line).
   - Migrate remaining raw JS/Node readers to `readAssetSource('wsdashboard', ...)` for parity: `frontend-mockup-idle.test.js:86`, `testdata/session-switch-stale-hud.test.cjs:13`, `testdata/textrefs.test.cjs:802,804`, `testdata/textfiles.test.cjs:371`, `testdata/conv-turn-summary.test.cjs:16`, `testdata/convo-scroll-css.test.cjs:14,22`, `testdata/convo-steer-all.test.cjs:13`, `testdata/convo-scroll-lock.test.cjs:12` (and per `(7072)`, `testdata/spinner-phase.test.cjs:30` read only, preserving its pre-existing `ws-led-blink` assertion untouched).
   - Migrate Playwright `.browser.cjs` raw readers: `testdata/indicator-compositing.browser.cjs:57,61,66-69` (required: `:68` `.xk-cur` and `:69` `.bg-cursor` move to `dashboard-composer-hud.css`), `testdata/conversation-continuation.browser.cjs:28`, and `testdata/capsules.browser.cjs:15,102`. (Mock fixture strings in `conversation-row-grammar.browser.cjs:14`, `conv_sumi_visual_browser_test.go:96,170`, `conv_ux_restyle_live_polish_browser_test.go:84` need no change.)

### Result (a50cf7c460) - 2026-12-24

Mechanically split all three Wave 2 Group B stylesheets into 6 adjacent LF-only fragments (`<= 30,720 B` each, `CR=0`) with exact byte-for-byte `""`-concatenation parity against base `ecbc90af7f54572fdc8aa5b71af06d447e0d0fc6` (T0 transparent, zero behavioral or visual change):

- `dashboard-conv-trace.css` (`30,177 B`, `414 L`, keeps `.hchips` base and `.hchips .achip[data-wb-nav]` cohesive per `(7072)`) + `dashboard-conv-trace-grid.css` (`22,029 B`, `536 L`) = `52,206 B` (SHA-256 `e9812a286a339f466b8e9253a04b72b1ec6b6134de449eb48c0264b3324397c2`).
- `dashboard-conversation.css` (`24,857 B`, `262 L`, keeps `.caret` and reduced-motion guard) + `dashboard-conversation-projections.css` (`21,530 B`, `311 L`) = `46,387 B` (SHA-256 `a0fda683c3e36f6edfe40ba75798daa5209c5c91bcc6a93153a890582951249e`).
- `dashboard-composer.css` (`27,353 B`, `222 L`, keeps `.ibadge.busy .istop` and `.tt-cmp .d-now::before`) + `dashboard-composer-hud.css` (`16,596 B`, `155 L`, holds `.bgbadge.active .bg-cursor` and `.hud-node.xk[data-state="running"] .xk-cur` with keyframes/guards co-located) = `43,949 B` (SHA-256 `767f50fada0a2506911938e92f086d80e2ed6af59df56b50277fce03db29a9b5`).

Registered the 3 fragments in `pages.go` (`dashboardStyleFiles`), `asset_source_test.go`, and `testdata/asset-source.cjs`; updated `css_animation_invariant_test.go:40,88` to `dashboard-composer-hud.css` (and ran `gofmt -w` for column alignment); preserved whole-sheet negative checks per `(6950)` in `pageview_ctxstrip_test.go`, `composer_harness_badge_test.go`, `sent_css_test.go`, `frontend-idle.test.js`, `usage-render-perf.test.js`, `testdata/loaf-hotfix.test.cjs`, `testdata/composer-usercmd-compact.test.cjs`, `testdata/textfiles.test.cjs`, `testdata/textrefs.test.cjs`, and `internal/wswhiteboard/testdata/ws-view.test.cjs`; migrated `testdata/spinner-phase.test.cjs:31` read only (keeping its pre-existing stale `ws-led-blink` assertion per `(7072)`); and migrated remaining JS/Playwright readers (`frontend-audit.test.js`, `frontend-mockup-idle.test.js`, `testdata/session-switch-stale-hud.test.cjs`, `testdata/conv-turn-summary.test.cjs`, `testdata/convo-scroll-css.test.cjs`, `testdata/convo-steer-all.test.cjs`, `testdata/convo-scroll-lock.test.cjs`, `testdata/indicator-compositing.browser.cjs`, `testdata/conversation-continuation.browser.cjs`, `testdata/capsules.browser.cjs`). Guarded files untouched (`.gitattributes`, `allowlist.tsv`, `harness_name_scan_test.go`, `pages_script_map.go`, `dashboard-ticketmap.css`, `dashboard-board.css`, `dashboard-rail.css`).

**Verification:**
- Size/EOL/parity: all 6 files `<= 30,720 B`, `CR=0`, `cmp` exit 0 against `ecbc90af7f54572fdc8aa5b71af06d447e0d0fc6`, guarded files `git diff --exit-code` clean.
- `gofmt -l` clean (after `gofmt -w css_animation_invariant_test.go`); `go vet ./internal/wsdashboard ./internal/wswhiteboard` exit 0.
- Narrow Go (`exec_chosen-quiet-egomaniac`): `wsdashboard` 11 focused tests PASS (2.977s), `wswhiteboard` `TestWSViewRuntime` PASS (1.005s), `frontendcontract` PASS (6.134s), `wsagent` `TestCommonCodeHasNoHarnessNameBranch` PASS (2.824s), `wstestutil` `TestTestwaitRatchet|TestWindowsTestStaticGuards` PASS (4.436s), `go test -tags browser -c -o /dev/null ./internal/wsdashboard` PASS.
- Full `wsdashboard` (`exec_destitute-sprung-try`, `ws/exec.locked`, `-timeout 20m`): `ok github.com/kang-sw/devenv/internal/wsdashboard 883.434s` (prior default 10m attempt hit timeout at `TestProxyDrainReleasesTheLockBeforeACallThatOutlivesTheBudgetEnds` with transient `TestPreRouterRouteContractAndSSEPropagation` timeout under load; both passed in isolation in 0.95s / 4.78s).
- Clean Node tests: 189 pass / 0 fail / 3 skip + `ws-view.test.cjs` 16 pass / 0 fail. Pre-existing failing Node tests (`frontend-idle.test.js`, `usage-render-perf.test.js`, `testdata/spinner-phase.test.cjs`): exact same 6 failures vs pre-split `HEAD`.
- Playwright specs (`exec_residue-woozy-dangling`, `ws/exec.locked`): `capsules.browser.cjs`, `conversation-continuation.browser.cjs`, `indicator-compositing.browser.cjs` (66 cases, 57 running compositor targets across 54 cases) ALL PASS.

**Review (`full`, medium-clamped to caller tier; all 4 read-only receipts recorded for `ecbc90af7f54572fdc8aa5b71af06d447e0d0fc6..a50cf7c460f9f976a9ae3c6fb6c442dfbb42ec43`, zero `escalation:` signals):**
- `correctness`: clean (`4cd199a1-01-findings.md`), 0 findings.
- `fit`: clean (`7d9d1102-01-findings.md`), 1 minor non-blocking (`indicator-compositing.browser.cjs:32` intercepts the 3 Group B sheets inside `read()` via `readAssetSource`, matching `ws-view.css`/`page-stream.css` convention).
- `test`: clean (`80b5f7aa-01-findings.md`), 2 minor non-blocking (`sent_css_test.go:46` error label still names `dashboard-conv-trace.css` only; `css_animation_invariant_test.go` `checkRetiredMotionCSS` is now at line 332 rather than baseline 320).
- `performance`: clean (`fcf412a4-01-findings.md`), 0 findings.

## Verification

1. **Byte-size, LF-only EOL, and verbatim `""`-concatenation parity** against `PRE_SPLIT_SHA=$(git rev-parse HEAD)` captured before editing:
   - Confirm `wc -c <= 30720` and zero CR bytes (`! grep -l $'\r' ...`) on all 6 `.css` files (`dashboard-conv-trace.css`, `dashboard-conv-trace-grid.css`, `dashboard-conversation.css`, `dashboard-conversation-projections.css`, `dashboard-composer.css`, `dashboard-composer-hud.css`).
   - Verify `cmp <(git show "$PRE_SPLIT_SHA:<orig>") <(cat <part1> <part2>)` exits 0 for all 3 stylesheets, plus `gofmt -l` and `go vet ./internal/wsdashboard ./internal/wswhiteboard`.
   - Confirm `git diff --exit-code "$PRE_SPLIT_SHA" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv agents-plugin-tool/internal/wsagent/harness_name_scan_test.go agents-plugin-tool/internal/wsdashboard/pages_script_map.go agents-plugin-tool/internal/wsdashboard/assets/dashboard-ticketmap.css agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.css agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css`.
2. **Go suites** (use `ws/exec.locked` for full-package tests per `policy.exec-locked-discipline`):
   - `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestCSSInfiniteAnimationBudget|TestCSSInfiniteAnimationBudgetRejectsRegressions|TestHchipsTopicChipStacksAndWrapsNote|TestSentStateDimsAckAndCheckRows|TestContextBarRetiresTip|TestConversationLogOptionCStyles|TestHarnessBadgeCanonicalTable|TestComposerHarnessBadgeUnification|TestAuditCSSUsesAuPrefix|TestCSSClassesDoNotCollideAcrossModules' ./internal/wsdashboard)` (plus full `(cd agents-plugin-tool && go test ./internal/wsdashboard)` under `ws/exec.locked`)
   - `(cd agents-plugin-tool && go test -count=1 -run TestWSViewRuntime ./internal/wswhiteboard)`
   - `(cd agents-plugin-tool && go test ./internal/frontendcontract)`
   - `(cd agents-plugin-tool && go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent)`
   - `(cd agents-plugin-tool && go test ./internal/wstestutil -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards')`
   - Compile-check `//go:build browser` tests: `(cd agents-plugin-tool && go test -tags browser -c -o /dev/null ./internal/wsdashboard)`.
3. **Node unit tests:**
   - Clean expected-pass suites: `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-audit.test.js frontend-mockup-idle.test.js testdata/textrefs.test.cjs testdata/textfiles.test.cjs testdata/conv-turn-summary.test.cjs testdata/composer-usercmd-compact.test.cjs testdata/clock-chip-containment.test.cjs testdata/chat-wb-card-staged-empty.test.cjs testdata/convo-scroll-css.test.cjs testdata/convo-steer-all.test.cjs testdata/convo-scroll-lock.test.cjs testdata/session-switch-stale-hud.test.cjs testdata/loaf-hotfix.test.cjs)` and `node --test agents-plugin-tool/internal/wswhiteboard/testdata/ws-view.test.cjs`
   - Pre-existing unrelated HEAD-failing suites (confirm zero new failures vs pre-split `HEAD`): `frontend-idle.test.js`, `usage-render-perf.test.js`, `testdata/spinner-phase.test.cjs` (pre-existing retired `ws-led-blink` assertion at `:30`).
   - Opt-in Playwright browser tests (`indicator-compositing.browser.cjs`, `conversation-continuation.browser.cjs`, `capsules.browser.cjs`): run under `ws/exec.locked` with Playwright env if configured, or record explicit omission.


## Resolution (2026-12-24)

Split dashboard-conv-trace.css, dashboard-conversation.css, and dashboard-composer.css into 6 LF-only fragments <= 30,720 B with exact byte-for-byte concat parity, verified full wsdashboard Go tests + Node + Playwright suites, and cleared full 4-lens read-only review with recorded receipts.

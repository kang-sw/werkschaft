---
title: 비브라우저 대시보드·화이트보드 순수 Node 테스트 실패 복구, npm run verify 글롭 러너 통합 및 중복 Go 래퍼 정리
blocked-by:
  - 261226-feat-browser-playwright-sweep-lane-and-skip-visibility
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: landed prerequisite for Phase 3 browser allow-list and CI shard reconciliation
  261216-bug-ci-soak-run2-stream-split-and-node-verify-gate: introduced interim allowlist runner frontend/test-node-suites.mjs inside npm run verify (a3cff444eb)
  261213-feat-frontend-visibility-lifecycle-and-companion-decoupling: originating dogfood surprise where 19 VRM/relay regressions were missed by routine verification
  261213-epic-frontend-structural-perf-and-authoring-contract: shares frontend verification posture and routine per-ticket verification rules
  261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown: shares wsdashboard/*.test.js and //go:build browser test surfaces
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 28443fc8d6220629
sage-review-completeness-reviewed: 58dc1e41d4c20661
promoted: 2026-12-27
---

# Wire Non-Browser Dashboard and Whiteboard Pure-Node Test Suites into `npm run verify`

## Background

During `261213-feat-frontend-visibility-lifecycle-and-companion-decoupling`, 19 regressions in VRM/relay Node tests went unseen by routine verification. Subsequently, `261216-bug-ci-soak-run2-stream-split-and-node-verify-gate` (`a3cff444eb`) wired `npm run test:node` (`agents-plugin-tool/frontend/test-node-suites.mjs`) into `npm run verify` (`agents-plugin-tool/frontend/package.json#L6-L13`), but only as a hard-coded allowlist of Go-wrapped `testdata/*.test.cjs` stems.

Historical triage on macOS and WSL Linux at `e7ff68fdfb` (rechecked at `8d5da42d6b`) found **403** candidate files across `agents-plugin-tool/internal/wsdashboard/` and `agents-plugin-tool/internal/wswhiteboard/` (`*.test.js` and `*.test.cjs`, excluding `*.browser.cjs`). The table and findings below describe that snapshot.

| Scope | Total | In `verify` (`test:node`) | Go Wrappers Only | Run by Nobody (`NOBODY`) | Red (Mac & WSL identical) |
|---|---:|---:|---:|---:|---:|
| `internal/wsdashboard/*.test.js` | 163 | 0 | 65 | 98 | 27 |
| `internal/wsdashboard/testdata/*.test.cjs` | 229 | 182 | 4 | 43 | 12 |
| `internal/wswhiteboard/*.test.cjs` + `testdata/*.test.cjs` | 11 | 6 | 3 | 2 | 1 |
| **Total** | **403** | **188** | **72** | **143** | **40** |

Historical findings at `e7ff68fdfb` (identical per-file pass/fail/skip on macOS and WSL):

1. **Allowlist drift leaves 215 of 403 files outside `verify` (53.3%):** `agents-plugin-tool/frontend/test-node-suites.mjs#L8-L58` hard-codes 182 `wsdashboard/testdata/*.test.cjs` stems and 6 `wswhiteboard/testdata/*.test.cjs` stems (188 total, with `status-badges.test.cjs` filtered by `--test-name-pattern="topic status"` and `settings-workflow-mode.test.cjs` having no Go wrapper). It runs **0** of the 163 `wsdashboard/*.test.js` files, misses 47 `wsdashboard/testdata/*.test.cjs` files, and misses 5 `wswhiteboard` files (`history_range_click.test.cjs`, `dogfood-browser.test.cjs`, `mermaid-lint-oracle.test.cjs`, `pill-hold.test.cjs`, `session-reset-retention.test.cjs`).
2. **40 red suites (0 in `verify`), 1 real product defect:** All 40 red files sit outside `verify` (in Go-only or `NOBODY` buckets). Live triage and follow-up confirmation classified **39** as stale tests/harnesses/over-strict pins (groups G1–G4, G3b, G6, plus stale checks in `frontend-idle.test.js`, `css-layers.test.cjs`, and `usage-render-perf.test.js`) and **1** as a real product defect: `:empty` inside `:has()` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact-composer.css#L139-L140` and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-trace.css#L70`.
3. **One real-clock load flake in `verify`:** `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-controller.test.cjs#L117-L132` calls `world(10)` imported from `agents-plugin-tool/internal/wsdashboard/testdata/board-scroll-stability.test.cjs#L135-L165`, which passes the real `Date` (`#L149`) and sets `ctx.window = ctx` with no `performance`, so `agents-plugin-tool/internal/wswhiteboard/assets/layout-phase.js#L7-L8` (`READ_BUDGET_MS = 8`, enforced at `#L182`) falls back to the real `Date.now()` and flakes under CPU load (whereas `clockWorld()` is already deterministic). It passed 8/8 in isolation.
4. **Measured runtime fits well inside routine inner-loop budgets:** Running all 403 files took **32.2 s** combined on the loaded 16-CPU Mac (load 13–27; `wsdashboard` 26.8 s, `wswhiteboard` 5.4 s; serial sum 181.7 s) and **31.0 s** on WSL (serial sum 162.4 s). Baseline `npm run verify` on the Mac took **114.5 s** (`typecheck` 1.7 s, `npm test` 78.9 s, `test:node` 16.4 s, `contract` 17.5 s). The three `-tags heavy` suites (`agents-island.test.cjs`, `capsules.test.cjs`, `composer-inline.test.cjs`) run in 179–312 ms each.
5. **Duplicate Go wrappers stack CI and browser-lane overhead:** Static inspection and source audit at `8d5da42d6b` found **79** `//go:build browser` `wsdashboard` whole files that only run file-backed `*.test.js` / `*.test.cjs` suites covered by `test:node` (plus **4** files that pair a file-backed wrapper with an inline-JS `runNode` unit test that has no standalone file, and **1** Go-fixture file `conversation_presentation_browser_test.go`), **34** file-backed node-only functions in mixed `wsdashboard` files (alongside **12** mixed Go+Node fixture functions and `TestUserCommandClientSuites` which runs Chromium cases), **2** `//go:build heavy` pure-Node-only files (`agents_island_test.go`, `capsules_heavy_test.go`), and **5** untagged `wswhiteboard` pure-Node-only wrappers (2 whole files + 3 functions, including `history_range_click_test.go` at 6.3 s on Mac). Meanwhile `TestBrowserTagGuard` (`agents-plugin-tool/internal/wsdashboard/browser_tag_guard_test.go#L14-L115`, `7c4f35ff3d`) keeps default-buildable `wsdashboard` Go tests free of `node` subprocesses.

**Inventory at `7e667f9a11` (2026-12-28).** Dashboard root and `testdata/` contain 163 and 230 matches, whiteboard 1 and 10. Of **404 discovered**, **401 are runnable** after the three exclusions in (8557). `ebb641f9e6` added `wsdashboard/testdata/draft-unload.test.cjs`, already listed in `agents-plugin-tool/frontend/test-node-suites.mjs#L28`. The counts in (8552) and (8558) describe the original triage. Recheck red files and wrapper candidates against the live tree on resume.

## Decisions

- **(3793)=a — Integrate pure-Node suites into `npm run verify` via a single Node runner with orphan triage and an orphan-detection guard (Owner-confirmed):**
  - Triage all non-browser pure-Node suites across `internal/wsdashboard/` and `internal/wswhiteboard/` live, wire them into `npm run verify` through a unified Node runner without spawning Chromium/Playwright or weakening `TestBrowserTagGuard`, and enforce an automated orphan guard so new `*.test.js` / `*.test.cjs` files (excluding `*.browser.cjs`) cannot silently go unexecuted.
  - Keep Playwright/Chromium browser tests (`*.browser.cjs` and `*_browser_test.go`) gated behind `//go:build browser`.
  - **Rejected:** Option B (splitting Go `-tags node` vs `-tags browser` with Go glob runners) — avoids Go build-tag churn and hundreds of `go test` subprocess spawns.
  - **Rejected:** Option C (leaving the pipeline unchanged and logging backlog only) — routine verification misses over half the pure-Node suites and 40 red files.
- **(8552) [technical] — Three-phase delivery: repair red suites and product defect first, then replace allowlist with glob runner + orphan guard, then retire pure-Node-only Go wrappers (Lead-confirmed):**
  - **Phase 1:** Repair all 40 red files (stale tests in groups G1–G4, G3b, G6, and stale checks in `frontend-idle.test.js`, `css-layers.test.cjs`, and `usage-render-perf.test.js`), put a controllable fake clock in `world()` (`board-scroll-stability.test.cjs#L135-L165`) or the flaky test in `board-scroll-controller.test.cjs#L117-L132` (as `#L155` does), fix the `:empty`-in-`:has()` product defect (`dashboard-compact-composer.css#L139-L140`, `dashboard-conv-trace.css#L70`), and document both CSS rules in `ai-docs/manuals/performance.md`.
  - **Phase 2:** Supersede `a3cff444eb`'s interim hard-coded allowlist in `agents-plugin-tool/frontend/test-node-suites.mjs` with one glob runner covering all pure-Node files across `internal/wsdashboard/` and `internal/wswhiteboard/`, a short explicit exclusion list with a reason per entry, and a non-tautological orphan guard that independently walks both package trees and fails on any unaccounted file, stale exclusion, or vacuous 0-test file.
  - **Phase 3:** Retire every Go wrapper whose entire script set is executed by `npm run verify`, once Phase 2 is green, keeping every variant that passes Go-built fixtures, executes inline-JS `runNode` tests without standalone files, or runs Playwright/Chromium cases.
  - **Rejected:** Wiring only the green files and leaving the 40 red files excluded — hides broken tests again.
- **(8553) [technical] — Wall-clock caps on the loaded Mac: `npm run test:node` <= 60 s and `npm run verify` <= 240 s (Lead-confirmed):**
  - Measured baseline at `e7ff68fdfb`: all 403 files 32.2 s combined, `npm run verify` 114.5 s. Both stay well below the caps.
  - **Rejected:** A changed-files-only fast mode — unnecessary at current runtimes and risks coverage gaps.
- **(8554) [technical] — Allow-list transient modal/drop scrims in the `backdrop-filter` guard without changing visuals (Lead-confirmed):**
  - Add `.rail-drop-overlay` (`dashboard-rail-overlays.css#L107-L120`, blur 3px), `.lk-backdrop` (`dashboard-locks-timeline.css#L110-L120`, blur 2px), and `.cq-back` (`dashboard-command-modal.css#L6-L18`, blur 2px) to the `backdrop-filter` allow-list in `usage-render-perf.test.js#L142-L188`. Narrow `css-layers.test.cjs#L26-L28` ("companion FAB has no backdrop-filter") from a whole-file regex on `dashboard-companion.css` to the companion FAB selector so the transient `.ws-companion-recovery` pill (`dashboard-companion.css#L581-L582`, blur 8px, `62f8cf574d`) keeps its look unchanged.
  - **Rejected:** Removing the blur from those transient scrims (visible UI change); dropping the `backdrop-filter` guard (loses performance protection).
- **(8555) [technical] — Repair the `:empty`-in-`:has()` selectors in product code with unchanged look and layout (Lead-confirmed):**
  - Replace `:root[data-compact="1"] .composer:has(> .cimgs:not(:empty))` and `.composer:has(> .cchips:not(:empty))` (`dashboard-compact-composer.css#L139-L140`) with explicit `[hidden]` or `data-*` state toggled by `renderImgs()` (`dashboard-composer-images.js#L336-L355`), `renderChips()` (`dashboard-composer.js#L381-L395`), and the direct `#cchips` clear in `dashboard-session-reset.js#L138`, matching the existing `[hidden]` grid-track pattern on `#L142-L143`. Replace `.hchips .achip.tchip:has(> .anote:not(:empty))` (`dashboard-conv-trace.css#L70`) by conditionally emitting `.anote` / setting an explicit class or `data-*` flag in `dashboard.tmpl#L507` (and any JS `.hchips .achip.tchip` builder) when the note is non-empty.
  - **Rejected:** Allow-listing `:empty` inside `:has()` in `findForbiddenHas` — violates the CSS performance rule enforced by `frontend-idle.test.js`.
- **(8556) [technical] — Include the three `-tags heavy` pure-Node suites in the unified runner (Lead-confirmed):**
  - Keep `agents-island.test.cjs` (247 ms Mac), `capsules.test.cjs` (312 ms Mac), and `composer-inline.test.cjs` (179 ms Mac) inside `npm run test:node`; their measured runtimes need no exclusion.
  - **Rejected:** Excluding `-tags heavy` pure-Node suites from `test:node`.
- **(8557) [technical] — Keep Go-embedded fragment `files-workspace-picker.test.cjs` in the Phase 2 explicit exclusion list alongside browser-only suites (auto-confirmed):**
  - `agents-plugin-tool/internal/wsdashboard/testdata/files-workspace-picker.test.cjs` defines `async function workspacePickerChecks()` with zero top-level `test()` calls and is read as a JS source fragment by `files_browser_test.go#L58` (`TestFilesExplorerInstances`), which wraps and runs it via `runNode`. Running it directly under `node --test` exits 0 with 0 assertions (vacuous pass); `test-node-suites.mjs#L5-L7` already excludes it as fixture-only.
  - The Phase 2 exclusion list therefore has 3 entries with explicit reasons: `wsdashboard/testdata/composer-bang.test.cjs` (browser-only Playwright/Chromium), `wswhiteboard/testdata/dogfood-browser.test.cjs` (browser-only Playwright/Chromium), and `wsdashboard/testdata/files-workspace-picker.test.cjs` (Go-embedded JS fragment executed by `TestFilesExplorerInstances`).
  - **Rejected:** Running `files-workspace-picker.test.cjs` directly in `node --test` (vacuous 0-assertion pass); refactoring it into a standalone Node suite in this ticket (unnecessary scope; Go fixture test already covers it).
- **(8558) [technical] — Phase 3 deletion invariant: retire a Go wrapper only if every script it runs is executed by `npm run verify`; preserve all Go-fixture, inline-JS `runNode`, and Playwright variants (auto-confirmed):**
  - Retire once Phase 2 is green: (a) **79** `//go:build browser` `wsdashboard` whole files whose tests only invoke `*.test.js` / `*.test.cjs` files run by `test:node`, (b) **4** file-backed sibling functions inside the 4 `wsdashboard` files that also contain inline-JS `runNode` tests (`conversation_follow_test.go`, `overview_shortcut_test.go`, `question_cards_test.go`, `rail_rows_client_test.go`), keeping those 4 files and their inline-JS `runNode` tests intact, (c) **34** file-backed node-only functions in mixed `wsdashboard` files, (d) the **2** `//go:build heavy` pure-Node-only files (`agents_island_test.go`, `capsules_heavy_test.go`), and (e) the **5** untagged `wswhiteboard` pure-Node-only wrappers (2 whole files `history_range_click_test.go`, `pill_layout_test.go` + 3 functions `TestMermaidInitNode`, `TestTopicStatusButtonsNavigateWithoutAnswers`, `TestWSViewRuntime`).
  - Keep every Go-fixture, inline-JS, and Chromium wrapper: `conversation_presentation_browser_test.go` (`TestConversationBadgeNavigationNode`), the 4 inline-JS `runNode` functions above, `TestUserCommandClientSuites` (`composer_usercmd_browser_test.go#L21-L29`, sole runner of the 3 Chromium cases in `composer-usercmd-compact.test.cjs`), `TestSearchPaletteRenderedEntries` (`search_palette_browser_test.go`), `files_browser_test.go` fixture tests, all 12 mixed Go+Node functions listed in Phase 3, and all Playwright/Chromium browser tests (`wswhiteboard/dogfood_browser_test.go`, etc.). Relocate `runNodeTestSuite` (`board_snap_deck_test.go#L11-L26`) to a surviving `//go:build browser` helper file (e.g., `toast_browser_test.go` alongside `runNode`) before deleting `board_snap_deck_test.go`, because `TestUserCommandClientSuites` continues to call it.
  - **Rejected:** Deleting the 4 inline-JS `runNode` files without standalone replacements (silently drops coverage); leaving `-tags heavy` and untagged `wswhiteboard` pure-Node-only wrappers duplicating `test:node` (including 6.3 s `history_range_click.test.cjs` on every untagged `go test`).
- **(8559) [announced] — Accept Ubuntu-only CI execution for these pure-Node VM suites after Phase 3 retires the Go wrappers (auto-confirmed; cites Owner `(7749)=a` / `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` `(9368)` and `TestCIPrepWiring`):**
  - Today, `windows-latest` `wsdashboard` and `rest` CI shards execute the Go wrappers with Node installed and without `-short`, while `npm run verify` runs only in the Ubuntu `prep` job (`.github/workflows/ws-mcp-ci.yml#L186-L229`) and `TestCIPrepWiring` forbids `run: npm` inside shard jobs. Retiring the wrappers ends Windows CI runs of these pure-Node VM suites, leaving them covered on Ubuntu in `prep` (consistent with the existing 4,270+ `frontend/src/**/*.test.ts` suites, Owner decision `(7749)=a` accepting Ubuntu-only frontend/browser CI coverage, and the fact that Windows path-separator cases in `files-workspace-picker.test.cjs` stay covered synthetically and via `files_browser_test.go`).
  - **Rejected:** Adding a dedicated Windows `npm run test:node` CI job — duplicates V8 VM frontend suites across OSes and adds Windows CI latency/wiring overhead against `(7749)=a`.

## Constraints

- **Landing prerequisite (`blocked-by:`) met.** `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` landed on `develop` at `a3c766e503`. Reconcile Phase 3 with its browser allow-list, shard selection, and CI contracts before closing this ticket.
- **Keep `TestBrowserTagGuard` intact:** `agents-plugin-tool/internal/wsdashboard/browser_tag_guard_test.go` stays unchanged in scope and enforcement; default untagged `go test ./internal/wsdashboard/...` must continue to pass without requiring `node` or Chromium.
- **No assertion weakening on stale-test repairs:** Repairs in Phase 1 must never weaken an assertion that still guards live behavior. Every modified or removed assertion must cite the commit that intentionally changed the behavior (in a code comment or commit `## AI Context`).
- **Document both CSS rules in `ai-docs/manuals/performance.md`:** Document (a) forbidden `:has()` forms matching `findForbiddenHas` (sibling combinators, `:empty` inside `:has()`, high-ancestor `:has()` on `:root|html|body|.dash|.dbody|.dwrap|.dgrid`), and (b) the complete `backdrop-filter` rule derived from `usage-render-perf.test.js#L142-L188` and `css-layers.test.cjs#L26-L28`, naming both the covered files (`dashboard-conversation.css`, `dashboard-composer.css`, `dashboard-composer-input.css`, `dashboard-conv-trace.css`, `dashboard-conv-turns.css`, `dashboard-ticketmap.css`, `dashboard.css`, `dashboard-new-session.css`, plus the companion FAB selector in `dashboard-companion.css`, explicitly noting that `ws-view*.css` is outside this guard) and every sanctioned allow-list entry (`.agisland` glass surface, `.d-ov-scrim`, `.d-ov-panel*`, `.gal-plus[data-scenery]` glass, transient modal/drop scrims `.rail-drop-overlay`, `.lk-backdrop`, `.cq-back`, and transient `.ws-companion-recovery` pill).
- **Keep `composer-usercmd-compact.test.cjs` VM-only and fail loud on missing bundles in `test:node`:** In `test-node-suites.mjs`, continue stripping `WS_PLAYWRIGHT_MODULE` case-insensitively in the child environment (`#L67-L70`) so `composer-usercmd-compact.test.cjs` runs its 18 VM tests without Chromium, and set `WS_REQUIRE_FRONTEND_BUILD=1` in the child environment so companion/VRM suites (`companion-directional-gaze`, `companion-motion-pose-feedback`, `frontend-companion-clip-v2-*`, `frontend-companion-phone-grip`) fail loudly rather than silently skipping if generated bundles are absent.
- **Frontend build precondition:** Generated classic bundles (`node agents-plugin-tool/frontend/build.mjs`) must be built before running `npm run test:node` / `npm run verify`.
- **Wall-clock budgets (`(8553)`):** On the loaded Mac, `npm run test:node` must complete in <= 60 s and `npm run verify` in <= 240 s.
- **Compatibility: T0 transparent** against `v0.56.2` — test suites, frontend runner, CSS selector refactor preserving identical visual/layout output, CI shard tests, and manuals only; no MCP tool/schema, wire protocol, or persistent store change. (No `release-compatibility.md` convention row per lead directive.)
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- ace028a35d (2026-12-26, commit): "Tracks are conditional on [hidden] state (--cc-recovery/--cc-outbox) so hidden containers reserve no gap; template order is images, chips, recovery, outbox, row regardless of DOM order." — bearing: supports
- 261216-bug-compact-composer-outbox-recovery-grid-placement (2026-12-26, Result): "Added conditional recovery and outbox full-width grid tracks to the compact composer (dashboard-compact-composer.css), keyed on :not([hidden]), ordered images, chips, recovery, outbox, row." — bearing: supports
- a50cf7c460 (2026-12-24, commit): "dashboard-conv-trace.css L1..414 (30,177 B) + dashboard-conv-trace-grid.css L415..950 (22,029 B) keeps .hchips rules cohesive in Part 1." — bearing: constrains
- f789f2ad81 (2026-12-24, commit): "Updated css_animation_invariant_test.go:29 key to wsdashboard/assets/dashboard-rail-tree.css|.rail .hb.perm::after since both rule (L486-491) and reduced-motion guard (L492-494) moved into Part 2." — bearing: constrains
- a3cff444eb (2026-12-16, commit): "Use per-package Node test batches with relative paths to preserve working directories and avoid shell expansion. Remove WS_PLAYWRIGHT_MODULE case-insensitively only in the child environment." — bearing: supports
- 261216-bug-ci-soak-run2-stream-split-and-node-verify-gate (2026-12-16, Result): "npm run verify now includes an explicit manifest in frontend/test-node-suites.mjs." — bearing: constrains
- 7c4f35ff3d (2026-12-10, commit): "TestBrowserTagGuard parses full test ASTs, requires browser on browser-named files, and rejects direct Node spawns in default-buildable files." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Node suites, CSS and template/JS state, frontend/test-node-suites.mjs, Go wrappers in both packages, scripts/browser-allow-list.txt, CI contracts, testing.md, frontend-authoring.md, performance.md |
| scope.surface | cross-module | frontend/ runner, internal/wsdashboard and internal/wswhiteboard, scripts/ci-test-shard.sh, scripts/browser-allow-list.txt, internal/wsrsrc/ci_contract_test.go and ci_browser_contract_test.go |
| scope.new_public_symbol | no | no exported Go API or MCP tool symbols added |
| scope.new_type_contract | no | no new schemas, structs, or cross-module type contracts |
| scope.test_surface | existing | retest the 40 historical failures and live inventory, check existing Go and Python CI contracts and wrapper coverage |
| complexity.reuse_points | confirmed | testdata/asset-source.cjs readAssetSource, frontend-idle.test.js findForbiddenHas, dashboard-compact-composer.css [hidden] track pattern, test-node-suites.mjs WS_PLAYWRIGHT_MODULE stripping |
| complexity.side_effect_risk | moderate | CSS/template/JS state changes and Go wrapper removal affect layout, browser shard membership and allow-list validity |
| risk.correctness | moderate | repairing live failures without weakening live assertions, preserving layout parity on :empty-in-:has() refactor, preserving all inline-JS/Go-fixture/Chromium wrappers |
| risk.fit | moderate | lockstep with TestBrowserTagGuard, ci-test-shard.sh, browser-allow-list.txt, ci_contract_test.go and ci_browser_contract_test.go |
| risk.test | moderate | all discovered Node suites except the three in (8557) within 60 s (verify <= 240 s), deterministic fake-clock flake fix, non-tautological orphan guard, Go wrapper retirement verification |
| risk.security_or_contract | moderate | touches new-session.test.js event.isTrusted/grant tests and ci-test-shard.sh / ci_contract_test.go verification contracts |

## Phases

### Phase 1: Repair Failing Pure-Node Suites, the Real-Clock Flake, and the `:empty`-in-`:has()` Defect

Bring all runnable pure-Node suites across `internal/wsdashboard/` and `internal/wswhiteboard/` to 100% green before wiring them into the glob runner, eliminate the real-clock load flake, repair the single product CSS defect, and document the two CSS performance rules.

On resume, inventory the live paths using Phase 2's discovery rules and exactly the three exclusions in (8557). Build the bundles and run the resulting suites from their package directories with Phase 2's child environment. Compare the failing files with the 40 historical cases below and re-audit the Go wrappers against the full runnable set. Record the revision, counts, and differences in the phase results.

1. **Product defect repair — `:empty` inside `:has()` (`(8555)`):**
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact-composer.css#L139-L140`: replace `:root[data-compact="1"] .composer:has(> .cimgs:not(:empty))` and `:root[data-compact="1"] .composer:has(> .cchips:not(:empty))` with explicit `[hidden]` or `data-*` state (matching `#L142-L143`), updating `dashboard.tmpl#L79`, `renderImgs()` (`dashboard-composer-images.js#L336-L355`), `renderChips()` (`dashboard-composer.js#L381-L395`), AND the direct `#cchips` clear in `dashboard-session-reset.js#L138` (`cchips.textContent = ""`, which does not call `renderChips()`), so initial, dynamic, and post-reset states stay synchronized with identical layout and zero empty-track gap.
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-trace.css#L70`: replace `.hchips .achip.tchip:has(> .anote:not(:empty))` with an explicit class/attribute (or conditional `.anote` emission matching the `{{else}}` branch in `dashboard.tmpl#L507`) in `dashboard.tmpl#L507` and any JS `.hchips .achip.tchip` renderer, preserving identical visual layout.
2. **Real-clock flake repair (`board-scroll-controller.test.cjs#L117-L132` & `board-scroll-stability.test.cjs#L135-L165`):**
   - `board-scroll-controller.test.cjs#L117-L132` calls `world(10)` (imported from `board-scroll-stability.test.cjs`), which currently exposes the real `Date` (`#L149`) and sets `ctx.window = ctx` with no `performance`, causing `layout-phase.js#L7-L8` (`READ_BUDGET_MS = 8`, `#L182`) to read wall-clock `Date.now()`.
   - Provide a controllable fake clock (`Date.now` / `performance.now` on `ctx` where `ctx.window = ctx`) in `world()` (or override `ctx.Date` in this test as `correctionWorld()` at `board-scroll-controller.test.cjs#L155` does), ensuring `swap boot places the mounting selection before the next nested geometry reader` never depends on wall-clock scheduling jitter.
3. **Repair live failures and recheck all 40 historical cases (preserving every live assertion and citing the intentional behavior-change commit for each changed assertion):**
   - **G1 — File split harness drift (6 files; load concatenated assets via `testdata/asset-source.cjs` `readAssetSource` and include missing helper files):**
     - `wsdashboard/frontend-companion-choice.test.js` (`leadModelEntries` undefined; `0d3fbfedaa`)
     - `wsdashboard/frontend-harness-switch.test.js` (`permSeg` undefined; `0d3fbfedaa`)
     - `wsdashboard/frontend-approval.test.js` (`apBody` / `authRefreshDraw` undefined; `dc6173a247`, `9d7539ef84`)
     - `wsdashboard/frontend-scroll.test.js` (`sessionCurrent` undefined; verify exact commit around `6ba046300d` / `5f26ad91f3`)
     - `wsdashboard/testdata/composer-indent-highlight.test.cjs` (`composerWindowSendError` undefined; `6ba046300d`)
     - `wsdashboard/frontend-companion-scenery-lifecycle.test.js` (`Unexpected end of input` from evaluating split fragments individually; `35ba0ded44`)
   - **G2 — Missing runtime helpers/stubs in VM sandbox (11 files; load the real helper or provide accurate stubs):**
     - `wsdashboard/frontend-geometry.test.js` (`wsReadPhase` missing)
     - `wsdashboard/frontend-history.test.js` (`wsReadPhase` missing; `board` / `watch`)
     - `wsdashboard/frontend-interaction.test.js` (`wsReadPhase` missing; rail ghost helper)
     - `wsdashboard/testdata/panelcard.test.cjs` (`window.wsReadPhase` missing)
     - `wsdashboard/frontend-mockup-idle.test.js` (`frameUnband` undefined; `684dc15936`)
     - `wsdashboard/frontend-viewport-first-switch.test.js` (`frameOwnNear` undefined; `684dc15936`)
     - `wsdashboard/frontend-perf-switch-scroll.test.js` (`frameUnband` undefined; stale source-block pin for `boardScrolling`/`railGate`/`railRelease`; `684dc15936`)
     - `wsdashboard/frontend-voice-input-badge.test.js` (`draftSeedRestored` undefined; `20aeba664e`)
     - `wsdashboard/testdata/session-cache-frames.test.cjs` (`missingSeq` undefined; `00c17e6d09`)
     - `wsdashboard/testdata/board-hold-all.test.cjs` (`desktopShell` undefined; missing DOM target causing `null.setAttribute`)
     - `wswhiteboard/testdata/pill-hold.test.cjs` (`setTimeout` missing in sandbox; Overview placeholder and in-card find fixture drift)
   - **G3 — Intentional UI/behavior changes with stale test pins/fixtures (10 files):**
     - `wsdashboard/frontend-companion.test.js` (relay turn attribution uses `turnStartedAtMs`; `7e266b06db`)
     - `wsdashboard/new-session.test.js` (curl toggle requires `event.isTrusted`; `/api/http-auth/slots` fetch counted as label call; `33f5c2a697`)
     - `wsdashboard/frontend-settings-nav.test.js` (new `http_auth` section in `account-auth` group; `7ae4daeccd`)
     - `wsdashboard/frontend-settings.test.js` (new `http_auth` section in `sections` list; `7ae4daeccd`)
     - `wsdashboard/frontend-settings-account-rework.test.js` (new `http_auth` section between `account` and `voice`; `7ae4daeccd`)
     - `wsdashboard/testdata/composer-multiline.test.cjs` (template regex drift; `25ba20dcf8`)
     - `wsdashboard/testdata/cards-session.test.cjs` (scrapes `const cardsDOMBase` which moved from `cards_test.go` to `cards_contracts_1_test.go`; `5d38c2f226`)
     - `wsdashboard/testdata/rail-worktree-header.test.cjs` (intentional flex value changes; verify exact commit around `dbf45d635b` / `f789f2ad81`)
     - `wsdashboard/testdata/rail-worktree-toggle.test.cjs` (`.rficons` `margin-left: 0`; `b3d1078137`)
     - `wsdashboard/testdata/spinner-phase.test.cjs` (animation period table gained `tracker: 1000`; verify exact commit around `9bd693248d` / `4aed32d8e4`)
   - **G3b — Intentionally removed function (1 file):**
     - `wsdashboard/stage-fill.test.js`: remove the obsolete `shCompanionEntrySend` assertion (`358e4ffb14`); keep the other two tests intact.
   - **G4 — Over-strict `:has()` count pins on permitted local selectors (3 files; replace zero/count pins with `findForbiddenHas` from `frontend-idle.test.js` or a shared helper):**
     - `wsdashboard/testdata/rail-horizontal-scroll.test.cjs` (`:has` count `3 != 1`; `dbf45d635b`)
     - `wsdashboard/usage.test.js` (local `:has` in `usage.css`; `9d8d1fc81e`)
     - `wsdashboard/usage-slots.test.js` (local `:has` in `usage.css`; `9d8d1fc81e`)
   - **G5 — CSS performance guards (3 files; apply `(8554)` and `(8555)` and update stale pins):**
     - `wsdashboard/frontend-idle.test.js`: (a) narrow `#L93` to forbid `sbn-breathe-soft` and animated `drop-shadow(` only (preserving intentional static badge filters at `dashboard-rail-leads-compact.css#L245-L259` and `dashboard-rail-tree.css#L160`, `d2dc5010b8` / `0d2aadafd9` / `fc7c5e6fca`); (b) update `#L154-L158` for `ws-eq8` / `ws-step-rot` stepped animations, grouped paused selector, and `animation-play-state: paused` reduced-motion (`e62fa319e3`); (c) `:empty`-in-`:has()` guard (`#L272-L293`) passes unchanged once item 1 fixes the product CSS.
     - `wsdashboard/testdata/css-layers.test.cjs`: replace `:has(` count cap `HAS_MAX = 58` (`#L15`, `#L60-L63`) with `findForbiddenHas`; narrow `#L26-L28` ("companion FAB has no backdrop-filter") to the companion FAB selector so `.ws-companion-recovery` (`dashboard-companion.css#L581-L582`, `62f8cf574d`) stays allowed per `(8554)`; update `#L47-L50` `willChange('dashboard-voice.css')` expectation to `[]` (verify commit `7d076d848d` / `e62fa319e3` that removed `will-change` from `dashboard-voice.css`).
     - `wsdashboard/usage-render-perf.test.js`: Item 1 (`#L142-L188`) allow-lists `.rail-drop-overlay`, `.lk-backdrop`, and `.cq-back` per `(8554)`; Item 2 (`#L190+`) stubs `railVirtualRow` (`b9ddacd6a5`) in the VM sandbox.
   - **G6 — Confirmed stale tests/fakes (6 files; settled in follow-up triage, zero product defects):**
     - `wsdashboard/frontend-companion-clip-v2-runtime.test.js`: update pending-sentinel assertion (`#L353`) to expect `1` (previous base held while replacement downloads; `15691328c2`); keep failed-load assertion unchanged.
     - `wsdashboard/frontend-companion-vrm.test.js`: add `update() {}` to `humanoid`, `lookAt`, and `expressionManager` fakes (`4eb189a8ed`).
     - `wsdashboard/frontend-companion-vrm-overlay.test.js`: add `update() {}` to `humanoid`, `lookAt`, and `expressionManager` fakes (`4eb189a8ed`).
     - `wsdashboard/testdata/companion-thinking-slerp.test.cjs`: replace the obsolete `<5 deg` damping assertion (`f09799b61a` removed damping intentionally) with asserting that the node equals the target each step.
     - `wsdashboard/frontend-companion-rig-studio-gizmos-pivot.test.js`: add `sub`, `multiplyScalar`, and `add` methods to the fake `Vector3` (`#L17-L27`; `2d6f0da2ba`).
     - `wsdashboard/frontend-loaf-phase1.test.js`: update `#L452` (`writes.length == 0`) to drain `pill-pager.js` writes (`47d1c570cc`) and assert `children.length == 0`.
4. **Document CSS rules in `ai-docs/manuals/performance.md`:**
   - Add a concise frontend CSS rules subsection (under the frontend pointer at `performance.md#L85-L88`) documenting: (a) forbidden `:has()` forms matching `findForbiddenHas`, and (b) the complete `backdrop-filter` rule derived from `usage-render-perf.test.js#L142-L188` and `css-layers.test.cjs#L26-L28`, explicitly listing the covered CSS files (noting `ws-view*.css` is outside the guard) and every sanctioned allow-list entry (`.agisland`, `.d-ov-scrim`, `.d-ov-panel*`, `.gal-plus[data-scenery]` glass, `.rail-drop-overlay`, `.lk-backdrop`, `.cq-back`, and `.ws-companion-recovery`).

Verification:

- With fresh bundles (`node agents-plugin-tool/frontend/build.mjs`), run `node --test` over the full live runnable set, including `board-scroll-controller.test.cjs` and `draft-unload.test.cjs`. Require 0 failures and account for each historical case, including any already fixed upstream.
- Prove the `board-scroll-controller.test.cjs` fake-clock fix deterministically (not only by isolated reruns): confirm that before/without fake clock a clock jumping > 8 ms per read triggers the `READ_BUDGET_MS` failure, and with the fake clock the test passes deterministically.
- `frontend-idle.test.js` `:has()` check passes with 0 violations on unmodified `findForbiddenHas`; compact composer (including after session reset clearing `#cchips`) and `.hchips .achip.tchip` render identically with and without content/notes.
- `npm run --prefix agents-plugin-tool/frontend verify` passes cleanly.

### Phase 2: Replace the Hard-Coded Allowlist with a Unified Glob Runner, Explicit Exclusion List, and Orphan Guard

Depends on Phase 1 green.

1. **Unified glob runner in `agents-plugin-tool/frontend/test-node-suites.mjs`:**
   - Replace the hard-coded `dashboard` stem string and manual `wswhiteboard` list with discovery of all `*.test.js` and `*.test.cjs` files (excluding `*.browser.cjs`) under `agents-plugin-tool/internal/wsdashboard/` (root + `testdata/`) and `agents-plugin-tool/internal/wswhiteboard/` (root + `testdata/`).
   - Maintain a short, explicit `EXCLUDED` map (path -> reason) containing only the 3 justified exclusions (`(8557)`):
     - `internal/wsdashboard/testdata/composer-bang.test.cjs` — browser-only Playwright/Chromium suite (19 tests self-skip without `WS_PLAYWRIGHT_MODULE`).
     - `internal/wswhiteboard/testdata/dogfood-browser.test.cjs` — browser-only Playwright/Chromium suite (both tests at `#L8-L9` and `#L94-L95` self-skip without `WS_PLAYWRIGHT_MODULE`).
     - `internal/wsdashboard/testdata/files-workspace-picker.test.cjs` — Go-embedded JS fragment (`files_browser_test.go#L58`) with no standalone `test()` entry points.
   - Include every remaining pure-Node file (including `wsdashboard/testdata/draft-unload.test.cjs`, the 3 `-tags heavy` suites per `(8556)`, `wswhiteboard/history_range_click.test.cjs`, and `wswhiteboard/testdata/status-badges.test.cjs` without needing a special-case single-file pattern batch once its single test runs directly).
   - Preserve per-package working directories (`internal/wsdashboard/` and `internal/wswhiteboard/`), preserve `node --test`'s default per-file process isolation (`test-node-suites.mjs#L83`: one `node --test` invocation per package, one child process per file; do not disable isolation because top-level-assert scripts rely on it), preserve case-insensitive `WS_PLAYWRIGHT_MODULE` removal from child env (for `composer-usercmd-compact.test.cjs`), set `WS_REQUIRE_FRONTEND_BUILD=1` in child env (so missing generated bundles fail loudly instead of silently skipping companion suites), and preserve `--list` audit output.
2. **Non-tautological automated orphan-detection guard:**
   - Walk `agents-plugin-tool/internal/wsdashboard/` and `agents-plugin-tool/internal/wswhiteboard/` **recursively and independently** of the runner's root + `testdata/` selection (e.g., as a dedicated audit step inside `test-node-suites.mjs` or `internal/frontendcontract`) so a `*.test.js` / `*.test.cjs` file placed in any unexpected subdirectory (excluding `*.browser.cjs`) fails loudly instead of being silently missed.
   - Fail loudly on any stale `EXCLUDED` entry pointing to a nonexistent file or missing a non-empty reason.
   - Fail loudly on any runnable test file that neither invokes `node:test` (`test(` / `describe(` / `it(`) nor appears in an explicit `TOP_LEVEL_SCRIPTS` allow-list (or uniform header marker comment, e.g. `// ws-node-top-level-assert`) for the ~25 top-level-assert scripts (such as `capsules.test.cjs`, `draft-merge.test.cjs`, `pill-layout.test.cjs`, `frontend-loaf-phase2.test.js`); text-searching for `assert` is not sufficient because Go-embedded fragments like `files-workspace-picker.test.cjs` contain assertions inside an uncalled function.
3. **Document the live suite inventory.**
   - Update the `test:node` command and suite instructions in `ai-docs/manuals/frontend-authoring.md#L62` and `#L227-L240`. Replace the manual stem registration rule and `status-badges` name filter with glob discovery, the three exclusions, direct `status-badges` execution, and the `--list` audit.
   - Update `ai-docs/manuals/testing.md` (Routine per-ticket frontend verification and `## Browser tests` / review-sweep sections) to document `npm run test:node` inside `npm run verify`, its coverage of the live `wsdashboard`/`wswhiteboard` pure-Node inventory, `WS_REQUIRE_FRONTEND_BUILD=1`, the explicit exclusion list + orphan guard, and the `(8553)` wall-clock caps (`test:node` <= 60 s, `verify` <= 240 s on the loaded Mac).

Verification:

- `npm run --prefix agents-plugin-tool/frontend test:node -- --list` exits 0. Compare its suite paths with the independent recursive inventory minus exactly the three (8557) exclusions. Require each runnable path exactly once, including `internal/wsdashboard/testdata/draft-unload.test.cjs`, with no extra paths. Record observed totals in `### Result`.
- `npm run --prefix agents-plugin-tool/frontend test:node` passes with 0 failures in <= 60 s on the loaded Mac; `npm run --prefix agents-plugin-tool/frontend verify` passes with 0 failures in <= 240 s on the loaded Mac. Record measured wall-clock timings in `### Result`.
- Negative guard checks (each reverted before finishing):
  - Placing a temporary `*.test.cjs` in an unexpected nested subdirectory under `internal/wsdashboard/` (outside root and `testdata/`) fails the recursive orphan guard.
  - Adding a bogus path to `EXCLUDED` fails the stale-exclusion check.
  - Placing a temporary vacuous `*.test.cjs` file with no `test()` calls or top-level assertions fails the vacuous-suite guard.
  - Running `test:node` with generated bundles absent fails loudly due to `WS_REQUIRE_FRONTEND_BUILD=1` rather than silently skipping companion suites.

### Phase 3: Retire Pure-Node-Only Go Test Wrappers and Reconcile Shard/Contract Tests

Depends on Phase 2 green and landed `261226-feat-browser-playwright-sweep-lane-and-skip-visibility`.

**Deletion invariant (`(8558)`):** Retire a Go wrapper file or function **only** when every JS test it runs is executed by `npm run verify`. Never delete a Go wrapper that builds a Go fixture, runs an inline JS body with no standalone test file, or executes Chromium/Playwright cases.

1. **Relocate `runNodeTestSuite` before deleting `board_snap_deck_test.go`:**
   - Move `runNodeTestSuite` (`agents-plugin-tool/internal/wsdashboard/board_snap_deck_test.go#L11-L26`) into a surviving `//go:build browser` helper file (e.g., `toast_browser_test.go` alongside `runNode`) because `TestUserCommandClientSuites` (`composer_usercmd_browser_test.go#L21-L29`) stays preserved and calls it. Keep `runNode` (`toast_browser_test.go#L21-L39`) intact for surviving Go-fixture and inline-JS callers.
2. **Retire pure-Node-only Go wrappers after a live audit.** Recheck the candidates below from `8d5da42d6b` and the addition from `ebb641f9e6` against the current Go sources and Phase 2 execution. Apply (8558) to every file and function, including any additions. Record differences from the historical inventory in `### Result`.
   - **Whole-file candidates in `//go:build browser` `wsdashboard/*_test.go` (79 at `8d5da42d6b`).**

     `audit_rows_client_test.go`, `auxiliary_deferral_browser_test.go`, `bg_exec_times_test.go`, `board_export_client_test.go`, `board_exposure_client_test.go`, `board_scalar_residency_browser_test.go`, `board_scroll_update_boundary_test.go`, `board_snap_deck_test.go`, `bundle_badge_surfaces_test.go`, `card_ctrl_r_client_test.go`, `close_request_browser_test.go`, `companion_away_browser_test.go`, `companion_directional_gaze_browser_test.go`, `companion_head_anchor_test.go`, `companion_motion_pose_feedback_test.go`, `companion_phone_parity_test.go`, `companion_phone_typing_ik_test.go`, `companion_rig_studio_node_suites_test.go`, `companion_soul_and_textures_test.go`, `companion_vrm_discovery_browser_test.go`, `companion_vrm_elbow_framing_test.go`, `composer_pending_nav_test.go`, `composer_placeholder_browser_test.go`, `composer_send_hold_test.go`, `composer_ucmd_card_test.go`, `conversation_date_separator_test.go`, `conversation_residency_test.go`, `cron_asset_browser_test.go`, `daemon_guide_client_test.go`, `daemon_guide_intro_test.go`, `daemon_guide_steps_browser_test.go`, `desktop_caps_test.go`, `dogfood_test.go`, `exec_hud_model_browser_test.go`, `files_dnd_client_test.go`, `frame_cap_client_test.go`, `frame_inline_client_test.go`, `frame_window_browser_test.go`, `frontend_dump_client_test.go`, `frontend_node_suites_test.go`, `frontend_outbox_node_suites_test.go`, `git_graph_worktree_row_test.go`, `harness_font_browser_test.go`, `html_preview_zoom_test.go`, `jank_sourcemap_browser_test.go`, `lead_isolation_browser_test.go`, `macos_word_nav_browser_test.go`, `notifications_test.go`, `onboarding_test.go`, `rail_header_menu_test.go`, `rail_safe_stop_browser_test.go`, `remote_chat_shortcut_test.go`, `scenery_manager_test.go`, `session_hire_client_test.go`, `session_load_browser_test.go`, `session_reentry_burst_client_test.go`, `session_swap_audit_bootstrap_composer_test.go`, `session_swap_cancel_fallback_test.go`, `session_swap_slicing_test.go`, `session_swap_voice_ticketmap_overlays_test.go`, `settings_bundle_client_browser_test.go`, `shader_pack_feed_client_test.go`, `shader_pack_overlay_client_test.go`, `shell_camera_shortcut_test.go`, `shell_post_layout_test.go`, `subagent_close_client_test.go`, `swap_layout_phase_test.go`, `terminal_page_browser_test.go`, `textfile_routes_browser_test.go`, `textref_browser_test.go`, `tier_routing_badges_ui_test.go`, `titlebar_browser_test.go`, `topic_close_admission_test.go`, `topic_reply_bar_test.go`, `topic_user_close_client_test.go`, `wbupdate_virtualstore_perf_test.go`, `webcard_native_test.go`, `whiteboard_only_client_test.go`, `ws_input_browser_test.go`.
   - **Keep 4 inline-JS `runNode` `wsdashboard` files and remove only their 4 file-backed sibling wrapper functions:**
     - `conversation_follow_test.go`: keep `TestConversationSendRearmsBottomFollow`; remove `TestConversationScrollLockClient`
     - `overview_shortcut_test.go`: keep `TestBoardOverviewShortcutTargets`; remove `TestDashboardGlobalShortcuts`
     - `question_cards_test.go`: keep `TestChatStreamQuestionCardsUnit`; remove `TestChatWbCardStagedEmptyContract`
     - `rail_rows_client_test.go`: keep `TestRailRowsClientRecovery`; remove `TestRailRowsStructuredSignalsAndNodeCache`
   - **File-backed Node-only candidates in mixed `wsdashboard/*_test.go` files (34 at `8d5da42d6b`).** Keep all Playwright, Go, and Go-fixture tests in those files.

     `auto_permission_ui_browser_test.go: TestAutoPermissionControls`; `board_reading_restore_browser_test.go: TestBoardReadingStore`; `board_snap_deck_0512_test.go: TestBoardSnapDeck0512Contracts`; `compact_thinking_spinner_browser_test.go: TestCompanionDogfoodFixesNodeSuite`; `companion_choice_browser_test.go: TestCompanionChoiceContracts`; `companion_vrm_badge_browser_test.go: TestCompanionVrmBadgeUnit`; `companion_vrm_variants_browser_test.go: TestCompanionVrmVariantsContracts`; `companion_vrm_variants_browser_test.go: TestCompanionVrmPolish1778Contracts`; `composite_budget_browser_test.go: TestCompositeClassifierCases`; `conv_history_ui_test.go: TestConvRevealClientContracts`; `conv_live_call_graft_test.go: TestConversationLiveCallGraft`; `draft_recovery_browser_test.go: TestDraftRecoveryMerge`; `file_card_scroll_browser_test.go: TestCardScrollHelpers`; `files_browser_test.go: TestWideExplorerRouting`; `files_browser_test.go: TestFilesExplorerDblclickOpen`; `gallery_view_state_browser_test.go: TestGalleryViewStateHelpers`; `locks_timeline_browser_test.go: TestFrontendLocksNodeSuite`; `login_gate_browser_test.go: TestLoginGateCopyAutoPaste`; `note_typing_test.go: TestComposerNoteChipsBehavior`; `panel_freeze_client_test.go: TestPanelFreezeContracts`; `pincol_width_browser_test.go: TestBgalWidthContracts`; `reply_split_browser_test.go: TestReplySplitNodeSuite`; `search_palette_browser_test.go: TestSearchPaletteBehavior`; `session_swap_gate_browser_test.go: TestSessionSwapSafeGate`; `settings_side_chat_browser_test.go: TestSettingsSideChatNode`; `shell_frame_browser_test.go: TestShellSwitchesFramesThroughItsGlue`; `shell_frame_browser_test.go: TestShellHotkeyForwarderLeavesSearchKeysToTerminals`; `stream_opening_browser_test.go: TestStreamRegionTasks`; `tracker_projection_browser_test.go: TestTrackerProjectionFrontend`; `tracker_registration_frontend_test.go: TestTrackerRegistrationFrontend`; `tracker_scroll_scheduler_browser_test.go: TestTrackerScrollSchedulerVM`; `voice_meeting_ui_test.go: TestFrontendVoiceMeetingContracts`; `voice_meeting_ui_test.go: TestFrontendVoiceMeetingPTTContracts`; `webcard_scripts_browser_test.go: TestWebCardScripts`.
   - **Additional mixed-file candidate.** `agents-plugin-tool/internal/wsdashboard/draft_recovery_browser_test.go#L53-L67` runs only `testdata/draft-unload.test.cjs` in `TestDraftUnloadJournal`. Retire this function once Phase 2 executes that suite. Keep `TestDashboardDraftUnloadBrowser` (`draft-unload.browser.cjs`, lines 69–78) and all other browser and Go-only tests in that file.
   - **Delete 2 `//go:build heavy` pure-Node-only `wsdashboard` files:** `agents_island_test.go`, `capsules_heavy_test.go`.
   - **Retire 5 untagged `wswhiteboard` pure-Node-only wrappers:** delete `history_range_click_test.go` and `pill_layout_test.go`; remove `TestMermaidInitNode` (`mermaid_style_test.go#L12-L24`), `TestTopicStatusButtonsNavigateWithoutAnswers` (`topic_header_test.go#L323-L335`), and `TestWSViewRuntime` (`ws_view_test.go#L164-L176`), keeping all native Go tests in those files.
   - **Explicitly preserve every Go-fixture, inline-JS, and Chromium wrapper:**
     - `conversation_presentation_browser_test.go: TestConversationBadgeNavigationNode` (Go-rendered HTML fixture for `badge-navigation.test.cjs`)
     - `composer_usercmd_browser_test.go: TestUserCommandClientSuites` (sole runner of the 3 Chromium cases in `composer-usercmd-compact.test.cjs`)
     - The 4 inline-JS `runNode` functions named above
     - The 12 mixed Go+Node functions: `confirmation_test.go: TestDashboardConfirmation`; `conv_extra_motion_browser_test.go: TestConvExtraMotionEmbeddedAndUnitHarness`; `files_browser_test.go: TestFilesExplorerInstances`; `files_browser_test.go: TestFilesExplorerRows`; `gallery_model_browser_test.go: TestGalleryModel`; `local_browse_card_test.go: TestHoldersLocalBrowseAnchorCard`; `pincol_width_browser_test.go: TestGalleryLayoutModes`; `search_palette_browser_test.go: TestSearchPaletteRenderedEntries`; `selection_composer_test.go: TestComposerCapsuleVisibility`; `shell_frame_browser_test.go: TestHiddenFrameHoldsItsUpdatesUntilShown`; `ticketmap_model_test.go: TestTicketMapModel`; `webcard_scripts_browser_test.go: TestWebCardPopoverFitsPositionedSlot`
     - All Playwright/Chromium browser tests (including `wswhiteboard/dogfood_browser_test.go: TestDogfoodBrowser`).
3. **Reconcile browser-lane allow-list, CI shards, contract tests, and `testing.md`:**
   - Remove the `wsdashboard TestFrontendCompanionSceneryLifecycleContracts` entry for this ticket from `agents-plugin-tool/scripts/browser-allow-list.txt#L45` when retiring the wrapper in `frontend_node_suites_test.go#L112-L113`. Confirm `frontend-companion-scenery-lifecycle.test.js` runs under `verify`. Remove any other entries for this ticket or retired tests in the same change. Preserve unrelated entries (`ai-docs/manuals/testing.md#L372-L377`).
   - Recheck `scripts/ci-test-shard.sh`, `scripts/test_ci_test_shard.py` and `internal/wsrsrc/{ci_contract_test.go,ci_browser_contract_test.go}` under `agents-plugin-tool/` against the reduced inventory. `TestCIBrowserJob` pins the hosted matrix in `.github/workflows/ws-mcp-browser-ci.yml` (15 dashboard and 2 whiteboard shards at `7e667f9a11`). Recheck the existing splits and contract pins, adjusting only if the reduced inventory requires it.
   - Keep `TestBrowserTagGuard` (`agents-plugin-tool/internal/wsdashboard/browser_tag_guard_test.go`) intact.
   - Update `ai-docs/manuals/testing.md` to record any updated shard/browser-lane inventory and the accepted Ubuntu-only CI posture for pure-Node VM suites (`(8559)`).

Verification:

- `npm run --prefix agents-plugin-tool/frontend verify` passes within the `(8553)` caps (<= 60 s `test:node`, <= 240 s `verify`).
- Untagged `go test -count=1 ./internal/wsdashboard/... ./internal/wswhiteboard/... ./internal/frontendcontract/... ./internal/wsrsrc/...` passes (including `TestBrowserTagGuard`, `TestCITestShardSelection`, `TestCIWaitBudgetTimeoutAlignment`, `TestCIPlaywrightSkipWiring`, `TestCIBrowserPullRequestPaths`, and `TestCIBrowserJob`).
- `go test -tags=heavy,browser -list . ./internal/wsdashboard ./internal/wswhiteboard` compiles cleanly with zero missing-helper errors and retains every preserved Go-fixture, inline-JS, and Playwright test (`TestConversationBadgeNavigationNode`, `TestUserCommandClientSuites`, `TestConversationSendRearmsBottomFollow`, `TestBoardOverviewShortcutTargets`, `TestChatStreamQuestionCardsUnit`, `TestRailRowsClientRecovery`, `TestDashboardDraftUnloadBrowser`, `TestDogfoodBrowser`, and all 12 mixed Go+Node functions listed above).
- `bash agents-plugin-tool/scripts/ci-test-shard.sh verify` and `python3 -m unittest agents-plugin-tool/scripts/test_ci_test_shard.py` pass. The former checks full and lite partitions. The Python tests use a fixture list (`test_ci_test_shard.py#L1184-L1186`).
- Check the real `scripts/browser-allow-list.txt` for zero references to this ticket or retired tests. From `agents-plugin-tool/`, for each of `wsdashboard` and `wswhiteboard`, save the package's full browser-lane names one per line (`go test -list .` top-level Test/Example/Fuzz names with `-tags=heavy,browser` minus `-tags=heavy`, excluding `TestCompositeAccumulationBudgetBrowser`, per `scripts/ci-test-shard.sh#L929-L972`). Run `python3 scripts/ci_browser_allow_list.py --list scripts/browser-allow-list.txt --tickets ../ai-docs/tickets --selector <package> --inventory <names-file>` for each package and require exit 0. A shard `-list` probe bypasses this check (`ci-test-shard.sh#L1348-L1350`).

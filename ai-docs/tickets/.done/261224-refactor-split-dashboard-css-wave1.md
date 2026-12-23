---
title: "대시보드 대형 CSS 에셋 3종 기계적 분할"
related:
  - 261127-refactor-split-oversized-multi-responsibility-files
blocked-by:
  - 261224-refactor-split-dashboard-virtual-and-companion-assets
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 80943166928876c1
sage-review-completeness-reviewed: 80943166928876c1
completed: 2026-12-24
---

# Split the Three Large Dashboard CSS Assets

## Background

This final Wave 1 Batch 2B ticket follows `261224-refactor-split-dashboard-virtual-and-companion-assets` on the serialized `pages.go` / `asset_source_test.go` axis. At `816616f0c416575ee53026365aa7e8a0870eab40`, three files under `agents-plugin-tool/internal/wsdashboard/assets/` total 3,831 lines / 202,631 B: `ext-chat-drawer.css` (596 L / 70,510 B), `dashboard-locks.css` (2,239 L / 67,486 B), and `dashboard.css` (996 L / 64,635 B).

## Decisions

- Owner `(6927)=a` and `(6928)=a` authorize mechanical production splits and the serial dashboard loader chain.
- `(6950)` Direct `dashboard.css` readers use ordered 3-fragment core-sheet concatenation (`dashboard.css` + `dashboard-status.css` + `dashboard-user-alert.css`, or a dedicated core-sheet fragment helper) over `readAssetSource('wsdashboard', 'dashboard.css')` — `testdata/asset-source.cjs:23` expands `dashboard.css` to all 81 files in `dashboardStyleFiles`, which breaks isolated/negative direct readers (`testdata/loaf-hotfix.test.cjs:19` asserts `doesNotMatch(..., /rpop-open/)` against `dashboard-motion.css`, `testdata/indicator-compositing.browser.cjs:26` isolates per-indicator stylesheets, and scoped fixtures `frontend-audit.test.js:785`, `board-scroll-update-boundary-fixture.cjs:48`, `composer-usercmd-compact.test.cjs:776` expect only the core stylesheet).
  - Rejected: substituting the 81-file logical `dashboard.css` bundle at direct core-sheet reader sites.
- `(6951)` Evaluate `checkMotionCSSGuards` over the assembled 3-fragment `dashboard.css` core group (`dashboard.css` + `dashboard-status.css` + `dashboard-user-alert.css`) in `TestCSSInfiniteAnimationBudget` (`css_animation_invariant_test.go:118-137`) while preserving per-file `checkMotionCSSGuards` enforcement for all unsplit stylesheets, exact per-fragment allowance keys (`L24,L77,L367`), and hidden-subtree guard checks (`L143`). Splitting `dashboard.css` verbatim places `.pulse` (`L462`) and its non-`!important` reduced-motion rule (`L464`, rejected by `css_animation_invariant_test.go:240-242`) in `dashboard-status.css` while moving the only `!important` reduced-motion guard (`L994-996`) into `dashboard-user-alert.css`; evaluating `checkMotionCSSGuards` over the assembled 3-fragment group preserves verbatim `cmp` byte parity and exact cascade order, matching and extending the assembled-group helper introduced for `ws-view.css` by `ready/` sibling `261224-refactor-split-wswhiteboard-view-css-and-popup-composer` `(6935)`.
  - Rejected: relocating `dashboard.css:994-996` into `dashboard-status.css` (breaks verbatim `cmp` byte parity and alters cascade position).
- Split each stylesheet verbatim into three cohesive fragments. Each resulting file must be strictly `< 35,840 B` (35 KiB), targeting `<= 30,720 B`. Preserve comments/section banners, selectors, declarations, cascade order, tokens, keyframes, and media/container boundaries. Reject visual redesign, style cleanup, `@import` or extra requests, runtime measurement changes, and size exemptions.
- **T0 transparent:** serving produces exactly the original CSS bytes and styling, with no HTTP, DOM, data, API, wire, store, or manifest changes. Old clients receive the same assembled stylesheet. `pages.go:869-875` resolves logical sources through `readDashboardSource`; `pages_script_map.go:20-21,45-53` already joins `dashboardStyleFiles` without separators. Extend this same pattern to the external chat stylesheet.
- Add an explicit `extChatDrawerStyleFiles` ordered list and logical `ext-chat-drawer.css` assembly in `pages_script_map.go`, so `pages.go:1066`'s existing `get("ext-chat-drawer.css")` receives all fragments while retaining its single outer newline after tracker CSS. Add all new ext-chat CSS files to `pages.go:29`'s embed (currently only `assets/ext-chat-drawer.css`). Add CJS logical lookup and a Go source-assembly case. Existing `assets/dashboard-*.css` covers dashboard/locks outputs.
- Keep `dashboard.css` as Part 1 to retain `.top {` (`css_collision_test.go:235`) and live-source edit tests. Keep `dashboard-locks.css` as Part 3 to retain `.lk-m-pulse` (`css_animation_invariant_test.go:20`, `testdata/indicator-compositing.browser.cjs:96`).
- **Zero edits to `internal/frontendcontract/testdata/allowlist.tsv`:** no rows touch these three exact CSS paths. Update CSS invariant path keys where rules move; this is not permission to weaken assertions or edit the frontend allowlist.
- **Attributes audit:** all three paths have only `text: auto` / `eol: lf`; no path-specific `.gitattributes` line/size exception exists. There is no exception to remove or prior exemption commit to supersede under `(6927)=a` / `(6928)=a`. Preserve global normalization at L9.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- No visual behavior or copy changes. All modified tests follow unified waits and OS/CI parity; no sleeps, ad hoc wait budgets, or new allowance rows.
- Keep the unchanged frame CSS assembly in `frame_assets.go:119-133`: content-addressed CSS is assigned `text/css; charset=utf-8`, and `FrameCSSFile` joins CSS and TrackerCSS with one newline. `page_routes.go:194-212` serves only the built `a.files[rest]` entry with its original content type/cache/access semantics. Do not introduce per-fragment CSS routes. The `ext-chat-drawer-` route at L267-275 is for the JS module, not a CSS handler.
- Locked exclusions: `dashboard-composer-delivery.js`, `backend.go`, `ephemeral_pool.go`, `children.go`, `proxy.go`, `server_dispatch.go`, `ws-mcp-launcher.py`, `holder.py`, `runner_conv.go`, `claude-mod/*`.
- HEAD citations are evidence, not fixed edit coordinates. Rebase after the blocker lands and rediscover shared lists/readers before editing.

## Prior Art

`dashboardStyleFiles` (`pages.go:281-364`) already represents split CSS, with `dashboard.css` at L282 and `dashboard-locks.css` at L343. `asset_source_test.go:47` pins the ordered logical stylesheet. `testdata/asset-source.cjs:23` maps `dashboard.css` to this Go list, joined with `""`; reuse that explicit-list pattern for ext chat.

## Prior Decisions

- 261127-refactor-split-oversized-multi-responsibility-files (2026-12-24, Decisions): "(6927)=a production-first Wave 1 (>= 60 KiB Bucket A); (6928)=a umbrella tracker with disjoint child tickets serialized on pages.go / asset_source_test.go." — bearing: constrains
- 016ed50d7885 (2026-12-23, commit): "TestCSSInfiniteAnimationBudget failed on unapproved infinite animation key; exact asset-path|selector keys are enforced." — bearing: constrains
- 4ac566566242 (2026-12-23, commit): "Governing constraints: ticket 261223-refactor-wsdashboard-devassets-heap-floor phase 1 frame memory slice; T0 only, served bytes unchanged." — bearing: constrains
- 261216-feat-ext-chat-mail-hub-multi-instance-docking (2026-12-22, Result): "Built on compact drawer and unified directory; drafts, selection and scroll survive same-document transfers and remounts." — bearing: constrains
- 561b4ea0c86c (2026-12-15, commit): "Move scan-sweep and skeleton shimmer onto compositor pseudos under reduced-motion and animation-budget invariants." — bearing: constrains
- e72c31105ade (2026-11-28, commit): "Git CSS split from dashboard-drawer.css into ordered dashboard-git.css and dashboard-gitpage.css fragments." — bearing: supports
- 74e1ac5b45ac (2026-07-24, commit): "global * text=auto eol=lf normalization in .gitattributes:9 preserves byte-exact shipped text on Windows (retained; no path-specific size exception)." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 3 stylesheets become 9 fragments; pages.go, pages_script_map.go, asset_source_test.go, CJS helper, direct tests |
| scope.surface | cross-module | internal/wsdashboard and frontend/src/{ext-chat,lib} test readers |
| scope.new_public_symbol | no | CSS selectors/custom properties unchanged |
| scope.new_type_contract | no | T0; no HTTP/store/schema/manifest changes |
| scope.test_surface | existing | CSS invariant, collision, source assembly, live reload, Node/TS/browser suites |
| complexity.reuse_points | confirmed | pages.go#L281; pages_script_map.go#L20; asset_source_test.go#L47; testdata/asset-source.cjs#L23 |
| complexity.side_effect_risk | moderate | Ext chat must enter logical source assembly; cascade bytes and outer separators stay identical |
| risk.correctness | moderate | Fragment order and animation invariant ownership must remain exact |
| risk.fit | low | Owner (6927)=a and (6928)=a; no UI redesign |
| risk.test | moderate | Raw core-sheet readers use 3-fragment concatenation per (6950); TestCSSInfiniteAnimationBudget uses assembled 3-fragment guard scope per (6951) |
| risk.security_or_contract | moderate | Preserve frame access/content type, per-file guards on unsplit sheets, and hidden-subtree animation guards |

## Phases

### Phase 1: Split CSS and Preserve Assembly, Invariants, and Live Reload

#### Verified Split Plan

Each range was measured against `816616f0c416`, materialized temporarily, concatenated, and compared by concrete `cmp` to `git show HEAD:<original>`: all three comparisons passed. Every output is below 30 KiB. Proposed new names are collision-free at baseline.

| Original | Output in assembly order | Baseline lines | Bytes | Responsibility |
|---|---|---|---:|---|
| ext-chat-drawer.css | ext-chat-drawer.css | 1-214 | 24,876 | Chat handle/drawer/sheet, room/timeline/composer, dialogs/proposals, detail sheet and closed @container ec-sheet |
| ext-chat-drawer.css | ext-chat-drawer-mail.css | 215-419 | 22,574 | Mail banner, controls/menus/sidebar/search/toolbar/list/reader |
| ext-chat-drawer.css | ext-chat-drawer-threads.css | 420-596 | 23,060 | Thread-body banner, drafts dock/tabs/composer, archive and @container em-mail |
| dashboard-locks.css | dashboard-locks-timeline.css | 1-791 | 20,704 | Trigger/modal/header/filter/legend, timeline scroll/axis/host lanes |
| dashboard-locks.css | dashboard-locks-detail.css | 792-1566 | 23,522 | Timeline Bars banner, history/live bars, queue popover, hover tooltip, #lk-detail |
| dashboard-locks.css | dashboard-locks.css | 1567-2239 | 23,260 | WsHoldConfirm banner, disclosures, telemetry .lk-m-pulse, coordinates/graph/analyze/pool headers |
| dashboard.css | dashboard.css | 1-444 | 29,381 | Typography/clock/:root tokens, scrollbars/layout/top bar/.sname/.hb/.host/.sse/menus/banner/handed |
| dashboard.css | dashboard-status.css | 445-678 | 22,022 | Chips/phases/spinners banner, .pulse, sticky title boxes, batch/agent tree/peer leads/admission |
| dashboard.css | dashboard-user-alert.css | 679-996 | 13,232 | call_user/alarm banner stack, alarm chip/popover, hidden-subtree animation guard |

#### Loader and Invariant Updates

Paths here are under `agents-plugin-tool/` unless explicitly marked root.

- Replace the `dashboardStyleFiles` L282 entry with original/status/user-alert, and L343 with locks-timeline/locks-detail/original, preserving all intervening files and cascade order. Update `asset_source_test.go:47`'s literal expected list in exactly the same order. Add source-assembly coverage for logical ext chat.
- Add `extChatDrawerStyleFiles` with original/mail/threads, extend `readDashboardSource`, and add embed entries as specified in Decisions. Preserve `pages.go:1060` CSS and L1066 TrackerCSS outer separators and downstream frame serving.
- `testdata/asset-source.cjs`: `dashboard.css` already follows the Go list. Add `dashboard-locks.css` ordered fragment lookup and `ext-chat-drawer.css` -> the explicit Go style list. Do not accidentally serve the full dashboard bundle for a locks-only reader.
- `css_animation_invariant_test.go:24,77,118-137,143,367`: move the full alarm selector allowance key to `wsdashboard/assets/dashboard-user-alert.css|.d-ualert-alarm .d-ualert-badge::before`, the `.pulse` key to `wsdashboard/assets/dashboard-status.css|.pulse`, and the hidden-subtree guard sheet path L143 to `dashboard-user-alert.css`. Update regression fixture keys at L367 consistently. Per `(6951)`, evaluate `checkMotionCSSGuards` (`L135`) over the assembled 3-fragment `dashboard.css` core group (`dashboard.css` + `dashboard-status.css` + `dashboard-user-alert.css`) — extending the assembled-group helper introduced for `ws-view.css` by `ready/` sibling `261224-refactor-split-wswhiteboard-view-css-and-popup-composer` `(6935)` if already landed — while preserving per-file `checkMotionCSSGuards` enforcement for all unsplit sheets and all allowance/regression assertions. The locks pulse allowance L20 stays on `dashboard-locks.css`.
- `css_collision_test.go:235`'s raw `os.ReadFile` local helper (`TestWhiteboardPillEdgesCannotMatchHeaderTop`) still sees `.top {` in `dashboard.css` Part 1; `TestMemoUsesSharedEditorStyles` (`L264`) and `TestCSSClassesDoNotCollideAcrossModules` (`L313`) use logical `dashboardTestAsset`, and `TestAuditCSSUsesAuPrefix` (`L359`) uses `readDashboardSource`.
- Preserve raw live-edit sites: `devassets_test.go:132`, `devassets_heavy_test.go:50,78`, `dev_generation_test.go:66,91`, `dev_watcher_lifecycle_test.go:22`, `live_asset_cache_test.go:84`. They mutate the first brace in original `dashboard.css`; it remains present and must invalidate the full logical bundle.
- Preserve raw runtime token reader `insights_page.go:72-79,98`: `readInsightsAssetFor(snap, "dashboard.css")` delegates to `embeddedDashboardAsset("dashboard.css")` and passes the raw bytes to `cssRootRules` (`insights_page.go:107`). Every `:root` block in `dashboard.css` (`L2,28,54,77,135,253,254`) stays in Part 1 (`dashboard.css`, `L1-444`), so Insights receives identical token blocks without changing `insights_page.go`; verify with `TestInsightsShellCarriesTheTokensItUses` and `TestCSSRootRulesKeepOnlyTokenBlocks`.

#### Complete Reader Classification

Searched full filenames and quoted bare stems across `agents-plugin-tool/` (Go tests, testdata, frontend, scripts) and root `scripts/`; inspected helper definitions rather than classifying by function names. No extra bare-stem asset reader or `frontend/test/**` reader was found. Actual TS tests are under `frontend/src/`.

**Direct ext-chat CSS readers (2):** `frontend/src/ext-chat/core.test.ts:560` calls async `readFile`; `internal/wsdashboard/testdata/tracker-registration.browser.cjs:15` uses raw `read`. Switch both to the complete ext-chat source (or explicit ordered concatenation). No direct Go test reader of this filename exists at baseline.

**Direct locks CSS readers:** `internal/wsdashboard/testdata/locks-helpers.test.cjs:1025,1195` calls `readFileSync`; assertions span moved sections, so assemble all three fragments. `testdata/indicator-compositing.browser.cjs:96` raw-loads `.lk-m-pulse`, preserved in original Part 3. Go `css_animation_invariant_test.go` enumerates raw CSS sheets and therefore needs the path-key updates above.

**Direct dashboard CSS readers (15 files):**

- `frontend/src/appearance-bootstrap.test.ts:63`, `frontend/src/lib/user-alert-render.test.ts:16` (alert selectors move to Part 3).
- `internal/wsdashboard/frontend-audit.test.js:785`, `frontend-idle.test.js:79,105,142`, `usage-render-perf.test.js:191` (its L146 already uses the logical helper, but L191's `readAsset` is raw).
- `internal/wsdashboard/testdata/convo-scroll-lock.test.cjs:688` (`.r-entries, .r-convlive` moves to status), `board-scroll-stability.browser.cjs:28`, `board-viewport-live-blank.browser.cjs:52`, `board-scroll-update-boundary-fixture.cjs:48`, `board-snap-deck-0512.browser.cjs:152`, `board-scroll-p1-fixes.browser.cjs:31`, `indicator-compositing.browser.cjs:26`, `voice-meeting.browser.cjs:65`, `loaf-hotfix.test.cjs:19`, `composer-usercmd-compact.test.cjs:776`.
- Use ordered 3-fragment core-sheet concatenation (`dashboard.css` + `dashboard-status.css` + `dashboard-user-alert.css`, or a dedicated core-sheet fragment helper) at these 15 raw sites per `(6950)` — do **not** replace them with `readAssetSource('wsdashboard', 'dashboard.css')`, which returns all 81 files in `dashboardStyleFiles` and breaks negative/isolated assertions (such as `loaf-hotfix.test.cjs:19`'s `doesNotMatch(..., /rpop-open/)` against `dashboard-motion.css` and `indicator-compositing.browser.cjs:26`'s per-indicator isolation). Preserve the source-overlay behavior in `board-scroll-update-boundary-fixture.cjs:48`. Note soft coordination on `indicator-compositing.browser.cjs:95` with `ready/` sibling `261224-refactor-split-wswhiteboard-view-css-and-popup-composer` (which updates L95 for `ws-view.css`; this ticket updates L26 for `dashboard.css` and verifies L96 `dashboard-locks.css` Part 3).
- Go raw CSS reader/scan, `insights_page.go:98` (`:root` token reader, preserved in Part 1), and five live-edit test files are separately itemized above; they are not counted in these 15 JS/TS/CJS files.

**Logical helper readers (retain call sites; verify transparently):**

- Go `dashboardTestAsset` / `mustAsset` callers include `sticky_header_corner_bleed_test.go:13`, `board_toolbar_test.go:10`, `shell_search_test.go:9`, `pageview_hover_label_test.go:7`, `composer_placeholder_test.go:27`, `conversation_presentation_style_test.go:14,121`, `pageview_agents_test.go:169`, `gallery_freeze_css_test.go:15,88`, `terminal_page_test.go:98,111,143,150`, `ide_shell_test.go:36`, `explorer_cards_test.go:11`, `fs_pdf_browser_test.go:37`, `rail_test.go:1447,1518,1847`, `whiteboard_effects_test.go:173,401`, `label_route_test.go:549`, `user_message_test.go:115`, `board_frame_bands_test.go:12,48,74`, `composer_harness_badge_test.go:13,47`, `pageview_hover_test.go:140`, `settings_test.go:38`, `gitdrawer_test.go:405`, `sent_css_test.go:13,23`, `search_palette_test.go:21,64,95`, `conversation_log_markdown_test.go:165`, `pincol_width_test.go:20,37,52,72,78,117,129,133,148,163,172,181`, `files_test.go:42,68,75,96,109,159`, `rail_actions_browser_test.go:20`, `orbit_css_test.go:11,23,27,86,114`, and `css_collision_test.go:264,313`. Follow their existing logical chain through `asset_source_test.go:14-15` and `pageview_band_test.go:48-55`.
- JS/Node: `frontend-settings.test.js:303`, `stage-fill.test.js:62`; testdata `clock-chip-containment.test.cjs:8`, `close-request.test.cjs:127`, `composer-{multiline,indent-highlight,note-chips,autosize}.test.cjs`, `chat-wb-card-staged-empty.test.cjs:10`, `composer-bang.test.cjs:26`, `wide-explorer.test.cjs:423,429`, `rail-attention.test.cjs:314`, `hold-confirm.test.cjs:760,1179`, `composer-meter-fixture.cjs:75`, `daemon-guide.test.cjs:34`.
- Browser CJS helpers: `convo-width:6`, `folder-sheet-dock:27,58`, `fullscreen-width:21,60`, `wheel-zoom:30,62`, `clock-chip-containment:30`, `overview-related-agents:42`, `overview-translucent-overlay:51`, `board-snap-deck-feel:23`, `board-snap-deck-p2:44`, `board-snap-deck-p3:126`, `board-snap-deck-p4:149`, `codex-resets:18`, `note-typing:23`, `compact-composer:14`, `compact-messenger-subagent-toolrow:16`, `composer-send-hold:10`, `files-mkdir:14`, `files-sort-group:17`, `usage-{agy,footer,popover}:15,17,25`, and `tracker-registration:14` (all filenames end `.browser.cjs`). In contrast, tracker registration L15's ext-chat read is direct.
- Root `scripts/board-headless.mjs:488` and `scripts/board-headless/split.test.mjs:18` read current dashboard CSS via `readAssetSource`; historical baselines at `scripts/board-headless.mjs:943-946` and `scripts/board-headless/overview-focus.mjs:150-165` intentionally use `git show ref:<original>` (not `readAssetSource`). Keep byte-coverage behavior.
- Other hits in historical manifest/hash fixtures, frontend source-contract test fixture maps, `self_spawn_guard_test.go`, and `scripts/test-holder-cutover.py` are fixture/config/path-label references, not direct reads of these CSS assets; do not change unrelated fixtures or the excluded holder path.

#### Verification

Capture `split_base=$(git rev-parse HEAD)` before editing after the blocker lands. From repository root in Bash:

```bash
asset_dir=agents-plugin-tool/internal/wsdashboard/assets
cmp <(git show "$split_base:$asset_dir/ext-chat-drawer.css") <(cat "$asset_dir/ext-chat-drawer.css" "$asset_dir/ext-chat-drawer-mail.css" "$asset_dir/ext-chat-drawer-threads.css")
cmp <(git show "$split_base:$asset_dir/dashboard-locks.css") <(cat "$asset_dir/dashboard-locks-timeline.css" "$asset_dir/dashboard-locks-detail.css" "$asset_dir/dashboard-locks.css")
cmp <(git show "$split_base:$asset_dir/dashboard.css") <(cat "$asset_dir/dashboard.css" "$asset_dir/dashboard-status.css" "$asset_dir/dashboard-user-alert.css")
for f in ext-chat-drawer.css ext-chat-drawer-mail.css ext-chat-drawer-threads.css dashboard-locks-timeline.css dashboard-locks-detail.css dashboard-locks.css dashboard.css dashboard-status.css dashboard-user-alert.css; do
  test "$(wc -c < "$asset_dir/$f")" -lt 35840 || exit 1
done
git diff --exit-code "$split_base" -- .gitattributes agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv
```

All comparisons must exit 0. Also verify assembled logical `dashboard.css`, `TrackerCSS` (including `ext-chat-drawer.css` joined via `""` with its unchanged outer newline), and `FrameCSSFile` bytes equal pre-split `buildDashboardAssets` output verbatim by capturing pre-split hashes/bytes or asserting assembled parity in `asset_source_test.go` (extending existing assembly tests rather than weakening path assertions).

- Go: `(cd agents-plugin-tool && go test -count=1 -run 'TestDashboardAssetSourceAssembly|TestCSSInfiniteAnimationBudget|TestCSSInfiniteAnimationBudgetRejectsRegressions|TestCSSClassesDoNotCollideAcrossModules|TestWhiteboardPillEdgesCannotMatchHeaderTop|TestInsightsShellCarriesTheTokensItUses|TestCSSRootRulesKeepOnlyTokenBlocks|TestDevAssets|TestDevGenerationStreamWake|TestLiveAssetCacheWarmRequestsAndRecovery' ./internal/wsdashboard)`.
- Node: `(cd agents-plugin-tool/internal/wsdashboard && node --test frontend-audit.test.js frontend-idle.test.js usage-render-perf.test.js testdata/locks-helpers.test.cjs testdata/convo-scroll-lock.test.cjs testdata/loaf-hotfix.test.cjs testdata/composer-usercmd-compact.test.cjs)`.
- TS: `(cd agents-plugin-tool/frontend && node --test src/appearance-bootstrap.test.ts src/lib/user-alert-render.test.ts src/ext-chat/core.test.ts)`.
- Source contracts and all Node readers: `npm run --prefix agents-plugin-tool/frontend contract`, `npm run --prefix agents-plugin-tool/frontend test:node`; root harness parity `node --test scripts/board-headless/split.test.mjs`.
- Playwright: export `NODE_PATH=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules`, `WS_PLAYWRIGHT_MODULE=$NODE_PATH/playwright`, `PLAYWRIGHT_BROWSERS_PATH=/Users/kang-sw/Library/Caches/ms-playwright`, `WS_REQUIRE_FRONTEND_BUILD=1` on verified Home Mac (else installed host equivalents). Build via `npm run --prefix agents-plugin-tool/frontend build`; run `(cd agents-plugin-tool/internal/wsdashboard && node --test testdata/tracker-registration.browser.cjs testdata/indicator-compositing.browser.cjs testdata/board-scroll-stability.browser.cjs testdata/board-viewport-live-blank.browser.cjs testdata/board-snap-deck-0512.browser.cjs testdata/board-scroll-p1-fixes.browser.cjs testdata/voice-meeting.browser.cjs)`.
- Use `ws/exec.locked` for heavy builds, browser suites, race/multi-package tests; unlocked exec for narrow checks. Browser prerequisites missing means a recorded omission, not a pass. No new visual mockup is required for byte-identical CSS; verify existing rendered fixtures.

Both content and intent refactor checklists were applied while drafting. HEAD sizes, section boundaries, readers, attributes, zero allowlist rows, and temporary `cmp` passed; implementation suites are specified for the implementer and have not been claimed as executed.

### Result (4811751c7d40) - 2026-12-24

- **Landed (`4811751c7d405808990fe4d3e8fae30398471d05` on `impl/develop/trio-zesty-ajar`, base `71d846e8999f6eb66927f81ce6f61c031ef17558`):**
  - Verbatim byte-exact T0 split of 3 large CSS assets under `agents-plugin-tool/internal/wsdashboard/assets/` into 9 LF-only fragments strictly `< 35,840 B` (and `<= 30,720 B`):
    - `ext-chat-drawer.css` (24,876 B / 214 L) + `ext-chat-drawer-mail.css` (22,574 B / 205 L) + `ext-chat-drawer-threads.css` (23,060 B / 177 L) = **70,510 B** (SHA-256 `7e3d822fb04ceb70391ae3ad98bf15f827fd43aa4be51bcc79cf1d736b1ae820`).
    - `dashboard-locks-timeline.css` (20,704 B / 791 L) + `dashboard-locks-detail.css` (23,522 B / 775 L) + `dashboard-locks.css` (23,260 B / 673 L) = **67,486 B** (SHA-256 `2c1904abe1c4afec309c48404496c0a610156365176b59a98ba0cc17b942cb56`; `.lk-m-pulse` retained in Part 3).
    - `dashboard.css` (29,381 B / 444 L) + `dashboard-status.css` (22,022 B / 234 L) + `dashboard-user-alert.css` (13,232 B / 318 L) = **64,635 B** (SHA-256 `e9c98cf9b68875003ac6aa3611f023acef368b54e9470c5b125fbc5b2aa3d6c8`; all `:root` token blocks and `.top {` retained in Part 1).
  - Updated `pages.go` (`//go:embed` + `extChatDrawerStyleFiles` + `dashboardStyleFiles`), `pages_script_map.go` (`case "ext-chat-drawer.css"`), `asset_source_test.go` (+ `TestDashboardAssetSourceAssemblyIncludesExtChatAndFrameCSS`), `css_animation_invariant_test.go` (`dashboardCoreCSS` 3-fragment `checkMotionCSSGuards` per `(6951)`, exact allowance keys moved to `dashboard-status.css|.pulse` and `dashboard-user-alert.css|.d-ualert-alarm .d-ualert-badge::before`, hidden-subtree guard on `dashboard-user-alert.css`, regression fixture key updated), `testdata/asset-source.cjs` (`ext-chat-drawer.css` Go-list decl + `dashboard-locks.css` 3-fragment lookup), 2 direct ext-chat readers (`frontend/src/ext-chat/core.test.ts`, `testdata/tracker-registration.browser.cjs`), 1 direct locks reader (`testdata/locks-helpers.test.cjs`), and 15 raw `dashboard.css` JS/TS/CJS readers using ordered 3-fragment concat per `(6950)`.
  - Zero edits to `.gitattributes`, `internal/frontendcontract/testdata/allowlist.tsv`, `frame_assets.go`, `page_routes.go`, `insights_page.go`, or locked warm-branch overlap files.
- **Verification:**
  - Byte parity (`cmp` / Node Buffer equality + SHA-256), sizes `< 35,840 B`, LF-only (CR=0), and `git diff --exit-code` clean on `.gitattributes`, `allowlist.tsv`, and locked overlap files.
  - Go: `TestDashboardAssetSourceAssembly|TestCSSInfiniteAnimationBudget|TestCSSInfiniteAnimationBudgetRejectsRegressions|TestCSSClassesDoNotCollideAcrossModules|TestWhiteboardPillEdgesCannotMatchHeaderTop|TestInsightsShellCarriesTheTokensItUses|TestCSSRootRulesKeepOnlyTokenBlocks|TestDevAssets|TestDevGenerationStreamWake|TestLiveAssetCacheWarmRequestsAndRecovery` PASS (19.303s); `TestTestwaitRatchet|TestWindowsTestStaticGuards` PASS (4.241s).
  - Frontend: `typecheck` PASS (exit 0), `contract` PASS (`TestFrontendSourceContract|TestJSTestwaitRatchet`, exit 0), `test:node` PASS (exit 0: 2500/2503 pass, 0 fail, 3 skipped; 57/57; 1/1).
  - TS: `appearance-bootstrap.test.ts`, `ext-chat/core.test.ts` (49 pass, 0 fail; 1 skipped without Playwright), `user-alert-render.test.ts` re-run with Playwright enabled (1/1 pass, 0 skipped).
  - Root split test: `scripts/board-headless/split.test.mjs` PASS (4 pass, 0 fail, 1 skipped).
  - Node targeted: `frontend-audit.test.js`, `locks-helpers.test.cjs`, `convo-scroll-lock.test.cjs`, `loaf-hotfix.test.cjs`, `composer-usercmd-compact.test.cjs` PASS. Pre-existing unrelated failures (source-disjoint on untouched files / verbatim base CSS): `frontend-idle.test.js` (3 fail: `drop-shadow()` in untouched CSS, missing shared stepped voice LED, 8 `:has()` hits in untouched CSS files), `usage-render-perf.test.js` (2 fail: `backdrop-filter` in untouched CSS files, `ReferenceError: railVirtualRow is not defined` in untouched `dashboard-rail-popovers.js`).
  - Playwright browser tests (7): `tracker-registration` PASS, `indicator-compositing` PASS (66 cases), `board-scroll-stability` PASS (6/6), `board-viewport-live-blank` PASS (2/2), `voice-meeting` PASS. Pre-existing unrelated failures reproduced identically against byte-identical `71d846e899` `dashboard.css`: `board-snap-deck-0512.browser.cjs` (10/11 fail, incl. `ReferenceError: boardJsonActive is not defined`) and `board-scroll-p1-fixes.browser.cjs` (1/2 fail, `{ outerReads: 1, otherReads: 0 }`).
- **Review (`full` 4-lens, clamped `:large` -> `:medium` to match worker tier):**
  - `code-review-correctness:medium` (`8ba92216-01-findings.md`), `code-review-fit:medium` (`2952dbdc-01-findings.md`), `code-review-test:medium` (`eb9f6b79-01-findings.md`), `code-review-performance:medium` (`d3e5aee4-01-findings.md`) all returned **clean** over `71d846e8999f6eb66927f81ce6f61c031ef17558..4811751c7d405808990fe4d3e8fae30398471d05` with 4 independent `read-only` receipts recorded and **0 escalations**.
  - Minor notes left untouched (`fit`): `pages.go:29` uses explicit ext-chat embeds per ticket text rather than `assets/ext-chat-drawer-*.css`; `frontend-companion-messenger-host.test.js:458` slices `dashboardStyleFiles..trackerStyleFiles` across newly inserted `extChatDrawerStyleFiles` (still passes); baseline follow-up `assets_id_heavy_test.go:53-54,91` omits `extChatDrawerStyleFiles` (same as pre-split `ext-chat-drawer.css`).
- **Decisions:**
  - Followed `(6950)` (3-fragment core-sheet concat at all 15 raw `dashboard.css` readers) and `(6951)` (assembled `dashboardCoreCSS` guard scope in `TestCSSInfiniteAnimationBudget`).
  - Left 2 pre-existing unrelated browser test failures and 5 pre-existing unrelated Node test failures untouched (reproduced/proven disjoint from the verbatim split).

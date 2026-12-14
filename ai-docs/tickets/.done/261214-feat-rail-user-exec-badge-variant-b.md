---
title: "세션 레일 사용자 실행 배지 B안(둥근 재생·밝은 초록·× 왼쪽 밀착) 적용"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: bff9bd1a2a852497
completed: 2026-12-14
---

# Session Rail User-Exec Badge Variant B & Sprite Parity

## Background

In dark mode, the session rail's user-exec badge (`.rail .ubn` and collapsed worktree rollup `.wt-rollup-ubn`) currently renders a sharp, small `#i-play` triangle in a muted green (`--wb-ok`) that blends into the dark rail surface compared to neighboring subagent/exec badges.

After comparing visual variants in the tracked mockup `ai-docs/assets/mockups/261214/rail-user-exec-badge/index.html`, the owner approved **Variant B** (brighter dark-theme green with subtle drop-shadow glow and a larger rounded play triangle) with one explicit layout refinement: tucking the `×` count subscript further left into the triangle's lower-right negative space (`padding-right: 3.5px / 7.5px / 11.5px`).

An initial 2-file surgical attempt uncovered two structural reasons this requires a 4-file ticketed change under the Delegation Gate (`>2` files / cross-package sprite + CSS contract test):
1. `dashboard.tmpl:43,128,525` emits `{{.Assets.WhiteboardSprite}}{{.Assets.Sprite}}` into `<body>`, so `wswhiteboard/assets/sprite.svg:2`'s `#i-play` appears earlier in tree order and shadows `wsdashboard/assets/sprite.svg:45`'s `#i-play` on every rendered dashboard page. Updating `#i-play` in `wsdashboard/assets/sprite.svg` alone has zero visible effect in the live browser.
2. `TestRailSubagentIconCSSContract` (`wsdashboard/rail_kid_busy_test.go:158-160`) asserts literal CSS substrings (`--ubn-accent: var(--wb-ok);`, `width: 11px; height: 11px;`), requiring the contract test to be updated alongside clean non-duplicated CSS rules and a `#i-play` sprite-parity guard.

## Decisions

- **Variant B visual palette & rounded `#i-play` geometry (confirmed `(3905)=a` and `(3906)` Variant B; visual reference: `ai-docs/assets/mockups/261214/rail-user-exec-badge/index.html`):**
  - Replace the sharp `#i-play` path (`M5 3.4l7 4.6-7 4.6z`) with the larger rounded play triangle:
    ```xml
    <symbol id="i-play" viewBox="0 0 16 16"><path d="M3.1 3.7 Q3.1 1.9 4.7 2.8 L12.3 7.1 Q13.9 8 12.3 8.9 L4.7 13.2 Q3.1 14.1 3.1 12.3 Z"/></symbol>
    ```
    with no inline `fill`/`stroke` attributes so stroked callers (`wswhiteboard` `.wb-hold-play` at `page.tmpl:45` and `#hd-pause` at `dashboard-holders.js:613`) continue rendering stroked outlines while filled callers (`.rail .ubn`, `.wt-rollup-ubn`, `.rhc-metric.uexec`) render solid fills.
  - Dark-theme `.rail` accent tokens:
    ```css
    .rail { --ubn-accent: #86e39f; --ubn-glow: rgb(134 227 159 / .32); }
    :root[data-theme="light"] .rail { --ubn-accent: var(--wb-ok); --ubn-glow: transparent; }
    ```
  - Icon sizing & glow (single non-duplicated rules):
    - `.rail .ubn .i`: `width: 14.5px; height: 14.5px; color: var(--ubn-accent); fill: currentColor; stroke: none; filter: drop-shadow(0 0 2px var(--ubn-glow));`
    - `.rail .wthd .wt-rollup-ubn .i`: `width: 11.5px; height: 11.5px; color: var(--ubn-accent); fill: currentColor; stroke: none; filter: drop-shadow(0 0 1.5px var(--ubn-glow));`
  - **Rejected:** Variant A (subtle contrast bump only) and Variant C (enclosed pill container), per owner choice of Variant B in `(3906)`.

- **Leftward `×` count subscript tuck (confirmed `(3906)` owner adjustment):**
  - Keep `.d-ubn-sub` anchored at `right: 0; bottom: 0` with its 5-layer `--rs-ground` halo, and tighten `.rail .ubn` `padding-right` by 4px relative to the Variant B mockup so the `×` subscript tucks into the play triangle's lower-right slope without exceeding sibling `.sbn`/`.ebn`/`.qbn` widths:
    ```css
    .rail .ubn { padding-right: 3.5px; }
    .rail .ubn[data-digits="2"] { padding-right: 7.5px; }
    .rail .ubn[data-digits="3"] { padding-right: 11.5px; }
    ```
  - **Rejected:** Mockup B's wider `7.5px / 11.5px` `padding-right`, which left a noticeable gap between the sloped triangle edge and the `×` subscript.

- **Update `#i-play` identically in both `wswhiteboard/assets/sprite.svg` and `wsdashboard/assets/sprite.svg` (over adding a separate `#i-play-round` symbol):**
  - `dashboard.tmpl` emits `{{.Assets.WhiteboardSprite}}{{.Assets.Sprite}}`, so first-in-document `#i-play` from `wswhiteboard/assets/sprite.svg` wins on every dashboard page.
  - Codebase audit verified `wswhiteboard` has exactly one `#i-play` caller (`wswhiteboard/assets/page.tmpl:45`, `.wb-hold-play`, rendered stroked via `page-panels.css:78`), no test pins the old path string, and the closed rounded path stays inside `0..16` cleanly under stroke or fill.
  - Updating both sprites in lockstep keeps `rail_exec_badge_test.go:75,92` and `topic_user_close_render_test.go:89` (`href="#i-play"`) intact with zero template/JS churn, backed by a Go parity test asserting identical `#i-play` symbol markup across both sprites.
  - **Rejected:** Introducing a new `#i-play-round` symbol only in `wsdashboard/assets/sprite.svg`, which would require churning `dashboard.tmpl`, `rail_exec_badge_test.go`, and CSS comments while leaving the `#i-play` shadowing hazard unguarded.

- **Compatibility tier: T0:**
  - Pure embedded CSS/SVG asset and Go unit-test change; touches no MCP tools, store schemas, manifests, or wire formats.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Do not leave dead/overridden duplicate CSS blocks in `dashboard-rail-leads.css` solely to satisfy outdated substring checks; update `TestRailSubagentIconCSSContract` to assert the real active Variant B contract.
- Fast-verification-first policy: run frontend build, `npm run --prefix frontend verify`, `generate-package-assets.py --check`, `internal/frontendcontract`, targeted `wsdashboard`/`wswhiteboard` Go tests, and side-by-side live visual check against `ai-docs/assets/mockups/261214/rail-user-exec-badge/index.html` (Variant B + leftward `×` tuck); do not run unfiltered `-tags browser` sweeps.

## Prior Art

- Approved visual mockup: `ai-docs/assets/mockups/261214/rail-user-exec-badge/index.html`
- Sprite definitions & template ordering:
  - `agents-plugin-tool/internal/wswhiteboard/assets/sprite.svg:2` (`#i-play`)
  - `agents-plugin-tool/internal/wsdashboard/assets/sprite.svg:45` (`#i-play`)
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:43,128,525,625,632` (`{{.Assets.WhiteboardSprite}}{{.Assets.Sprite}}`, `.rail .ubn`, `.rhc-metric.uexec`)
  - `agents-plugin-tool/internal/wsdashboard/pages.go:946,1001,1015-1020`
  - `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:45` and `page-panels.css:78` (only `wswhiteboard` caller, stroked)
- Rail CSS & contract tests:
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css:470-480`
  - `agents-plugin-tool/internal/wsdashboard/rail_kid_busy_test.go:141-199` (`TestRailSubagentIconCSSContract`)
  - `agents-plugin-tool/internal/wsdashboard/rail_exec_badge_test.go:75,92` (`TestRailExecBadge`)
  - `agents-plugin-tool/internal/wswhiteboard/topic_user_close_render_test.go:89` (`TestTopicHoldHeaderStates`)

## Prior Decisions

- 4df25e856f (2026-12-14, commit): "Mirrored .ebn badge geometry (.sbn/.ebn/.qbn/.ubn) and .d-ubn-sub subscript in dashboard-rail-leads.css and dashboard.tmpl; styled #i-play with var(--wb-ok) and explicit fill: currentColor; stroke: none" — bearing: constrains
- 261214-feat-session-rail-user-exec-green-badge (2026-12-14, Result (4df25e856f)): "green .ubn badge (#i-play, data-userexec, data-digits, aria-hidden .d-ubn-sub ×N) ... dashboard-rail-leads.css joins .ubn into shared layout/digit/narrow-hide selectors with --wb-ok" — bearing: constrains
- 261214-bug-compaction-ui-status-indicator (2026-12-14, commit): "Compatibility tier T0/T1 (RAM-only AgentSessionMeta.Compacting + conv.applyRAM early CompactStart, zero disk/ring schema change)." — bearing: supports
- 261205-feat-8fps-digital-spinner-and-motion-system (2026-12-05, commit): "Implement only Phase 1 of 261205-feat-8fps-digital-spinner-and-motion-system; leave the ticket, origin lease, Phase 2 spinners, Phase 3 invariant gate, and publishing untouched. Compatibility is T0" — bearing: constrains
- 261205-feat-board-unified-note-popup-and-voice-provenance (2026-12-05, commit): "Used var(--wb-fail, var(--wb-ck-no)) and var(--wb-muted) so standalone wswhiteboard exports render identically to dashboard pages without dashboard-only tokens." — bearing: constrains
- 54aa87adf6 (2026-12-04, commit): "Reuse the global Pause sprite and matching Play geometry; two stable icon children keep SSR and client state aligned without replacing SVG markup." — bearing: constrains
- 41269621f2 (2026-11-28, commit): "Tree default: a holder opens when it has spawned holders (mockup expands only h-main); OS-process-only holders start closed; the user's chevron choice is kept in hd.exp across re-renders." — bearing: constrains
- 261128-feat-ws-dashboard-global-holders-popup (2026-11-28, commit): "Phase 1 and the Phase 2 backend land together because holders.go mixes both; the Phase 2 UI (tree, sparklines, trace loop) follows in a later commit." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/assets/sprite.svg, agents-plugin-tool/internal/wsdashboard/assets/sprite.svg, agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css, agents-plugin-tool/internal/wsdashboard/rail_kid_busy_test.go |
| scope.surface | cross-module | shared #i-play symbol across wswhiteboard/assets/sprite.svg and wsdashboard/assets/sprite.svg consumed by .rail .ubn, .wt-rollup-ubn, .rhc-metric.uexec, #hd-pause, and .wb-hold-play |
| scope.new_public_symbol | no | updates existing #i-play SVG symbol, CSS custom properties --ubn-accent/--ubn-glow, and TestRailSubagentIconCSSContract plus an unexported test parity check |
| scope.new_type_contract | no | SVG path, CSS rules, and Go unit-test assertions only; no new Go types, MCP tools, or JSON schemas |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/rail_kid_busy_test.go, rail_exec_badge_test.go, internal/wswhiteboard/topic_user_close_render_test.go, internal/frontendcontract |
| complexity.reuse_points | confirmed | shared #i-play sprite symbol, .rail :is(.sbn, .ebn, .qbn, .ubn) rules in dashboard-rail-leads.css, and --wb-ok light-theme token |
| complexity.side_effect_risk | moderate | updating #i-play in wswhiteboard/assets/sprite.svg affects stroked .wb-hold-play in page.tmpl and #hd-pause in dashboard-holders.js, plus filled .rhc-metric.uexec in hover cards |
| risk.correctness | moderate | leftward padding-right 3.5px/7.5px/11.5px tuck with 14.5px icon and drop-shadow must keep ×N legible across 1-3 digits and dark/light themes without clipping |
| risk.fit | low | isolates styling to the .rail .ubn/.wt-rollup-ubn block in dashboard-rail-leads.css and keeps #i-play symbol ID unchanged across templates |
| risk.test | moderate | requires updating literal CSS substring assertions in TestRailSubagentIconCSSContract, adding a cross-package #i-play parity test, and live visual verification against mockup |
| risk.security_or_contract | low | T0 embedded SVG/CSS asset and Go test change only; touches no auth, MCP tools, store schemas, or manifests |

## Phases

### Phase 1: Apply Variant B play badge, sprite parity & CSS contract tests

- **Sprite update (both packages in lockstep):**
  - Update `<symbol id="i-play" viewBox="0 0 16 16">` to `<path d="M3.1 3.7 Q3.1 1.9 4.7 2.8 L12.3 7.1 Q13.9 8 12.3 8.9 L4.7 13.2 Q3.1 14.1 3.1 12.3 Z"/>` (no inline `fill`/`stroke`) in both `agents-plugin-tool/internal/wswhiteboard/assets/sprite.svg` and `agents-plugin-tool/internal/wsdashboard/assets/sprite.svg`.
- **Dashboard rail CSS (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css`):**
  - Apply Variant B dark/light tokens (`--ubn-accent: #86e39f`, `--ubn-glow: rgb(134 227 159 / .32)` in dark mode; `:root[data-theme="light"] .rail` `var(--wb-ok)` and `transparent`).
  - Apply single clean rules for `.rail .ubn .i` (`14.5px`, `drop-shadow(0 0 2px var(--ubn-glow))`) and `.rail .wthd .wt-rollup-ubn .i` (`11.5px`, `drop-shadow(0 0 1.5px var(--ubn-glow))`), plus leftward `×` tuck (`padding-right: 3.5px / 7.5px / 11.5px` for 1 / 2 / 3 digits).
- **Contract & parity tests (`agents-plugin-tool/internal/wsdashboard/rail_kid_busy_test.go`):**
  - Update `TestRailSubagentIconCSSContract` to assert the real active Variant B rules (dark `#86e39f` + `--ubn-glow`, light theme override, `14.5px`/`11.5px` sizing, `padding-right: 3.5px / 7.5px / 11.5px`, `fill: currentColor; stroke: none`).
  - Add a `#i-play` sprite-parity regression check verifying that the `#i-play` `<symbol>` definition in `wswhiteboard/assets/sprite.svg` matches `wsdashboard/assets/sprite.svg` identically (so `WhiteboardSprite` emitted ahead of `Sprite` in `dashboard.tmpl` always renders the updated rounded play icon).
- **Verification:**
  - `node agents-plugin-tool/frontend/build.mjs --install`
  - `npm run --prefix agents-plugin-tool/frontend verify` (tsc + TS unit tests)
  - `python agents-plugin-tool/scripts/generate-package-assets.py --check`
  - `node --test agents-plugin-tool/internal/wsdashboard/testdata/rail-worktree-fold.test.cjs agents-plugin-tool/internal/wsdashboard/frontend-rail-layout.test.js`
  - Targeted Go tests (`./internal/frontendcontract`, `./internal/wsdashboard -run "TestRail|TestAsset|TestSprite|TestBadge|TestFrame"`, `./internal/wswhiteboard -run "TestTopicHold|TestRegions|TestBoardPopup"`)
  - Side-by-side live visual check of `.rail .ubn` (1-digit & 2-digit counts, dark & light themes, collapsed worktree rollup) against `ai-docs/assets/mockups/261214/rail-user-exec-badge/index.html` Variant B (verifying the leftward `×` tuck refinement).

### Result (0d2aadafd9) - 2026-12-14

- Both `#i-play` sprites updated to the rounded path; Variant B tokens, sizing, glow and `padding-right: 3.5/7.5/11.5px` tuck applied in `dashboard-rail-leads.css`; `TestRailSubagentIconCSSContract` updated and `TestIPlaySpriteParity` added.
- Verification: `frontendcontract` ok; `wsdashboard -run "TestRail|TestAsset|TestSprite|TestBadge|TestFrame|TestIPlay"` ok; `wswhiteboard -run "TestTopicHold|TestRegions|TestBoardPopup"` ok; `generate-package-assets.py --check` produced no output (no drift).
- Not run: frontend build/verify, node tests (no TS/JS changed), and the side-by-side live browser visual check (no running dashboard in this worktree). Visual match to mockup is unverified.

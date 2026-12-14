---
title: 대화창 생각 행 우측 시각 열 정렬·스타일 통일 및 도구·메일 체인 상하 밀도 개선
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: f8bcb414a2913c88
completed: 2026-12-14
---

# Align conversation thinking row style/right-column timestamp and tighten operational chain vertical density

## Background

Standalone thinking rows (`.au-hid.conv-row.au-kind-thinking`, rendered client-side by `auBuildRowNode` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-rows.js:97-121`) share the 3-column operational row grid (`grid-template-columns: var(--conv-row-icon, 16px) minmax(0, 1fr) auto`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-trace.css:414-421`), yet diverge visually from adjacent tool (`.au-calls .au-row`) and mail (`.mailline/.mail-notification > .conv-row`) rows in three verified ways:

1. **Right-column timestamp misalignment:** Tool rows (`dashboard.tmpl:510`) and mail rows (`dashboard.tmpl:516`) render `span.row-time.au-right` containing timestamp/duration + `7px` gap + `.au-tok` (`min-width: 34px; text-align: right`, `dashboard-audit.css:142-183`), aligning their timestamp `~(34 + 7)px` inward from the row's right edge. Thinking rows emit a bare `time.row-time` without `.au-right` or a token-delta spacer, so their timestamp sits flush against the right edge directly inside the adjacent rows' token-delta (`+73` / `+3.8k`) column.
2. **Typography, tone, icon size, and height floor mismatch:** Thinking rows use `12px/1.3` sans at full opacity (`1.0`) with a `14×14px` `#i-chat` icon (`dashboard-conversation.css:264`), `11px` sans timestamp (`dashboard-conversation.css:266`), and no `--sumi-height` floor (`18px` rendered from `16px` `--conv-row-icon` + `2px` padding at `dashboard-conv-trace.css:419,430`; `17.6px` text box at `dashboard-conv-trace.css:403`), whereas tool rows use `11px` `.au-tool`/`.au-args` at `1.25` (`dashboard-audit-rows.css:97,108,114`), `.60` opacity, `11×11px` icons (`dashboard-conv-trace.css:474`), and `10.5px` mono `.au-right` (`dashboard-audit-rows.css:125`), and mail rows use `11.5px / 1.25`, `.74` opacity, `11.5×11.5px` icons (`dashboard-conv-trace.css:516-533`), and `11px` mono `.au-right` (`dashboard-audit.css:149-150`), both sharing the `--sumi-height` floor.
3. **Stacked chain vertical density:** Consecutive operational rows already collapse outer margins to `1px` (`dashboard-conv-trace.css:124-129`), so perceived vertical spread in long tool/mail/thinking chains is controlled by `--sumi-height` (`25px` normal at `dashboard-conversation.css:16`, `23px` compact at `dashboard-compact.css:158`).

## Decisions

- `(3855)` **Combine thinking-row alignment/style parity and 1-step operational chain density tightening into one ticket:**
  - **Thinking row right-column alignment & visual parity:**
    - Align standalone thinking rows (`.au-hid.conv-row.au-kind-thinking`, and sibling standalone `.au-hid` operational rows sharing the same bare `time.row-time` pattern) so their timestamp sits on the exact same vertical x-axis as adjacent tool and mail rows' timestamps (reserving the token-delta column width matching `.au-tok` `min-width: 34px` + `.au-right` `gap: 7px` in normal mode and compact equivalent in compact mode), never bleeding into the `+tok` column.
    - Match thinking-row typography (`11–11.5px / 1.25`), muted tone/opacity, `10.5px` mono right-column timestamp (`10px` compact), icon size (`11–11.5px` instead of `14px`), and operational row height floor (`--sumi-height`) to adjacent tool/mail rows.
  - **Operational chain vertical density (-1 step):**
    - Tighten `--sumi-height` and matching normal/compact operational chain row heights by one step: **normal `25px -> ~21–22px`** and **compact `23px -> ~19–20px`** across tool rows, mail rows, recv/send rows, thinking rows, and compact overrides, keeping single-line legibility and preserving specialized cards/dividers proportionally (paired demoted rows, turn footer, whiteboard/spawn cards, compaction boundary margins).
  - **Rejected:** Fixing thinking-row alignment/style alone while keeping `25px`/`23px` row heights (`(3855)=b`), and splitting vertical density selection into a separate live-preview comparison round (`(3855)=c`).
- `(3890)` [technical] **Density values:** normal `--sumi-height` `25px -> 22px`, compact `23px -> 20px` (same `-3px` step in both modes, preserving the existing `2px` normal/compact delta); every `var(--sumi-height, 25px)` / `var(--sumi-height, 23px)` fallback moves to the new value. Paired demoted tool rows (`.au-calls .au-row.au-paired`, fixed `22px` at `dashboard-audit-rows.css:254-256`) move to a fixed `19px` so they stay below the baseline in both modes. Rich Tier 3-1 cards (`min-height: 34px` subagent/agent cards at `dashboard-conv-trace.css:482-484` and the `34px` rows at `dashboard-audit-rows.css:216`), the turn footer (`.cfoot` `min-height: 22px`, `dashboard-conv-trace.css:84`), and compaction boundary margins stay unchanged: they are not stacked chain rows and their invariants are already guarded. 22/20 over 21/19 - compact mail text is `11.5px / 1.25` (`~14.4px` line box) and the tool `.au-tok` pill is `10px` text plus `1px` vertical padding, so `19px` leaves `~2.3px` per side and crowds hover/selection washes while `20px` keeps `~2.8px`; both satisfy the confirmed `(3855)` range. Uncertainty: legibility is confirmed by the live peek; if `20px` clips anything, record it as a finding instead of silently changing the value.
  - **Rejected:** `21px` normal / `19px` compact.
- `(3891)` [technical] **Thinking/standalone row tokens follow tool rows:** `.conv > .au-hid` rows use `11px` text at `line-height: 1.25`, `11x11px` `.au-event-icon svg.i`, muted opacity `.60` restored to `1` on `:hover`, `:focus-visible`, `.au-cur`, and `.au-sel` (use the low-specificity `:where(...)` pattern from 23486db96b so hover wins), `min-height: var(--sumi-height)`, and a right column in `font: 400 10.5px/1 var(--wb-mono)` (`10px` compact). `.au-hbadge` keeps its weight/color distinction. Tool tokens over mail tokens (`11.5px`, `.74`, `11px` mono) - `.au-hid` rows come from the same audit renderer (`dashboard-audit-rows.js`) and interleave most densely with `.au-calls` tool rows, while mail tokens carry mail-specific emphasis. Uncertainty: light-theme contrast of `.60` badge text is checked in the live peek (tool rows already ship at `.60`).
  - **Rejected:** Mail-row tokens for `.au-hid` rows.
- `(3892)` [technical] **One right-column axis via a reused `.au-tok` spacer:**
  - `auBuildRowNode` (not the shared `auTime`, so `.au-sysrow` session-start summaries from `auBuildSessionStart` stay unchanged) emits `span.row-time.au-right` wrapping the `time` element plus an empty `span.au-tok` spacer.
  - Under `.conv`, an empty `.au-tok` in operational rows (`.au-hid`, `.au-calls .au-row`, mail rows) keeps its column width as an invisible placeholder (`visibility: hidden`, no wash) instead of `display: none` (`dashboard-audit.css:185-187`), so tok-less tool and mail rows share the axis too.
  - Unify the `.au-tok` outer box width and `.au-right` gap across tool, mail, and `.au-hid` rows in each mode. Tool rows' current tok box (`min-width: 34px` plus `padding: 1px 4px` at `dashboard-audit-rows.css:128-133`, `gap: 7px` normal / `gap: 4px` compact at `dashboard-compact.css:293-295`) is canonical, because tool rows dominate chains and their pill wash defines the visible column. Mail rows currently use a padding-less tok and keep `gap: 7px` in compact, so they move to the tool geometry.
  - The axis is the right edge of the timestamp `time` (mail, `.au-hid`) and of `.au-dur` (tool rows, which show duration).
  - `#d-conv-pop` `.au-hid` clones (`.d-conv-pop-list`, `dashboard-conv-trace.css:813-840`) hide the spacer and keep their current geometry.
  - Placement: new `au-`-only rules go in `dashboard-audit-rows.css` (per `TestAuditCSSUsesAuPrefix`); shared selectors that mix in non-`au-` classes go in `dashboard-conv-trace.css` / `dashboard-compact.css`.
  - Spacer reuse over CSS-only `margin-right` constants (`34px + 7px`) - reusing the `.au-tok` element tracks any future tok/gap change and covers compact without duplicating magic numbers. Placeholder over keeping `display: none` for empty toks - otherwise the confirmed axis breaks on every row without a token delta. Uncertainty: tok-less tool/mail rows give up about one token-column width of preview text; the live peek records this.
  - **Rejected:** CSS-only right padding constants on `.au-hid` rows; leaving empty-tok tool/mail rows collapsed.
- `(3893)` [technical] **Row-kind scope:** typography, height, and right-column parity apply to every standalone `.conv > .au-hid` kind built by `auBuildRowNode` (`thinking`, `hook`, `system_reminder`, `compaction`, `system`, other). `.au-kind-subagent` keeps its Tier 3-1 card typography, padding, and `34px` min-height but still gets the right-column spacer, so its timestamp shares the axis. `.au-sysrow` (centered `details.sysline.boundary-badge` pill) is out of scope. Including the non-thinking kinds over thinking-only - they emit the same bare `time.row-time` DOM and interleave in the same chains. Not restyling subagent cards - their prior Tier 3-1 card hierarchy stays.
  - **Rejected:** Thinking-only scope; restyling `.au-kind-subagent` cards to chain-row tokens.
- **Compatibility tier:** **T0 (transparent).** Pure client-side dashboard CSS/JS presentation and browser/unit test updates. No wire schema, MCP tool/argument, `/mcp` hello, ring storage, or config manifest changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/testing.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Before editing, read all matching `AGENTS.md` implementation convention manuals: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, and `ai-docs/manuals/live-ui-workflow.md`.
- Preserve static Go CSS and asset contracts:
  - `agents-plugin-tool/internal/wsdashboard/css_collision_test.go:357-373` (`TestAuditCSSUsesAuPrefix`): any new class defined in `dashboard-audit.css` or `dashboard-audit-rows.css` MUST carry the `au-` prefix; shared non-`au-` operational row rules belong in `dashboard-conv-trace.css`.
  - `agents-plugin-tool/internal/wsdashboard/asset_source_test.go:47` (locked CSS bundle order in `pages.go:271-349`).
  - `agents-plugin-tool/internal/wsdashboard/conversation_presentation_style_test.go:26-31` (keep legacy `.conv-row` base tokens in `dashboard-conversation.css` intact; apply operational row overrides in `dashboard-conv-trace.css` / `dashboard-audit-rows.css` / `dashboard-compact.css`).
  - `agents-plugin-tool/internal/wsdashboard/conversation_mail_tok_test.go:173-174` (do not break server-rendered template `row-time au-right` span counts).
- Preserve all existing visual invariants:
  - `.row-icon` X and `.row-content` X aligned within `<= 1px` across all visible operational `.conv-row` elements in normal and compact modes, dark and light themes.
  - Zero-scroll-shift attached hidden-row rule (`dashboard-conv-trace.css:703-716`).
  - Compaction boundary margin invariants (normal `>= 18px` / `>= 16px`, compact `>= 14px` / `>= 12px`; `conv-sumi-visual.browser.cjs:281-282`).
- `dashboard-audit-rows.js` and the dashboard CSS files are canonical classic assets; keep them in place (no TS conversion in this ticket) and follow `ai-docs/manuals/dashboard-style.md` and `ai-docs/manuals/frontend-authoring.md`.

## Prior Decisions

- 23486db96b (2026-12-13, commit): "Excluded :not(:where(.au-run, .au-fail)) so specificity stays lower than :hover (:is(:hover,...)) and running heads/children stay opacity 1 in Chromium getComputedStyle checks." — bearing: constrains
- 58d4560eb9 (2026-12-13, commit): "dashboard-conv-trace.css and dashboard-compact.css unify .conv .conv-row:not(.mh):not(.aph) on a shared 3-column grid (var(--conv-row-icon, 14px) minmax(0, 1fr) auto)" — bearing: constrains
- 6f76e917c1 (2026-12-12, commit): "Placed cross-class tool-row grid/alignment rules in dashboard-conv-trace.css and added display:grid on .au-calls .au-row in dashboard-audit-rows.css" — bearing: constrains
- 261210-feat-context-bar-morph-and-scoped-telemetry (2026-12-11, commit): "Span classes use a usg- prefix: an au-tok class collided with the audit-trace .au-tok muted style and failed light-theme AA contrast. Text uses --wb-fg (muted-fg measured 4.27:1 on the card)." — bearing: constrains
- 261127-refactor-split-oversized-multi-responsibility-files (2026-11-29, commit): "Verified SHA-256 byte-for-byte identical concatenation for both assembled dashboard.css and dashboard.js fragments; every resulting fragment is strictly < 40,960 B (max 35,063 B)." — bearing: constrains
- 261126-epic-ws-dashboard-conversation-ux-restyle (2026-11-27, commit): "Fix 5 & 6: Restored per-tool .au-tok and batch .btok token deltas; replaced the elevated card .d-turn-drawer with a flush left vertical group rail" — bearing: supports
- 261119-feat-ws-audit-capture-harness-adapters (2026-11-24, commit): "Thought chunk assembly (1730=b / Decision 5): assembled contiguous agent_thought_chunk updates in agyAudit into one KindThinking envelope (meta.assembled=true)" — bearing: supports
- 89cb558686 (2026-11-23, commit): "Keep one keyed owning disclosure per event. A finished turn lists chronological references to native rows so they can open in place without duplicating their expanded content." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-rows.js`, `dashboard-conv-trace.css`, `dashboard-audit-rows.css`, `dashboard-conversation.css`, `dashboard-compact.css`, and test files |
| scope.surface | internal | Dashboard CSS/JS presentation assets and browser/unit tests only; no Go server handlers, templates, MCP tools, or store shapes |
| scope.new_public_symbol | no | Modifies internal `auTime`/`auBuildRowNode` DOM construction in `dashboard-audit-rows.js` and CSS rules only |
| scope.new_type_contract | no | Classic dashboard CSS/JS and tests only; no TypeScript interfaces, Go structs, or wire contracts |
| scope.test_surface | existing | Updates `agents-plugin-tool/internal/wsdashboard/testdata/conv-sumi-visual.browser.cjs`, `conv_sumi_visual_browser_test.go`, `testdata/conversation-row-grammar.browser.cjs`, `testdata/conversation-row-overflow.browser.cjs`, and `frontend-audit-rows.test.js` |
| complexity.reuse_points | confirmed | Reuses existing `.au-right`, `.au-tok`, `--sumi-height`, and unified 3-column `.conv-row` grid (`dashboard-audit.css#L142-L187`, `dashboard-conv-trace.css#L414-L421`) |
| complexity.side_effect_risk | moderate | `--sumi-height` and `.au-hid` CSS/DOM changes affect all operational trace rows across normal/compact modes and `#d-conv-pop` popup `.au-hid` clones |
| risk.correctness | moderate | Must replace `.au-tok:empty { display: none }` with a placeholder only inside `.conv` operational rows (`(3892)`) without breaking `.au-kind-subagent` cards, `.au-sysrow`, or `#d-conv-pop` popup rows |
| risk.fit | moderate | Exact values and mechanism settled by `(3890)`-`(3893)`; tok-less tool/mail rows gain a reserved placeholder column (`(3892)`), a visible knock-on change outside thinking rows |
| risk.test | moderate | Visual alignment and height invariants rely on `WS_PLAYWRIGHT_MODULE`-gated browser tests that skip when Playwright is absent |
| risk.security_or_contract | low | Pure CSS/textContent layout changes constrained by `TestAuditCSSUsesAuPrefix`, `TestDashboardAssetSourceAssembly`, `TestConversationPresentationStyleContract`, and `internal/frontendcontract` |

## Phases

### Phase 1: Unify thinking-row timestamp alignment & styling and tighten operational chain height

1. **Thinking-row right-column alignment & visual parity (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-audit-rows.js`, `dashboard-conv-trace.css`, `dashboard-audit-rows.css`, `dashboard-compact.css`):**
   - Per `(3892)`: in `auBuildRowNode` (`dashboard-audit-rows.js:97-121`; leave the shared `auTime` output for `.au-sysrow` intact) emit `span.row-time.au-right` > `time` + empty `span.au-tok` spacer; keep empty `.au-tok` as an invisible fixed-width placeholder in `.conv` operational rows (tool, mail, `.au-hid`); unify the tok outer box and `.au-right` gap to the tool-row geometry in normal and compact modes; hide the spacer in `.d-conv-pop-list` clones.
   - Per `(3891)`/`(3893)`: give every non-subagent `.conv > .au-hid` row tool-row tokens (`11px / 1.25`, `11x11px` icon, `.60` opacity restored on hover/focus/`.au-cur`/`.au-sel`, `min-height: var(--sumi-height)`, `10.5px` mono right column, `10px` compact) while keeping `.au-hbadge` readable and distinct; `.au-kind-subagent` keeps its card styling and only gains the spacer.
2. **Operational chain vertical density (-1 step) (`dashboard-conversation.css`, `dashboard-conv-trace.css`, `dashboard-audit-rows.css`, `dashboard-compact.css`):**
   - Per `(3890)`: lower `--sumi-height` from `25px` to `22px` in normal mode and from `23px` to `20px` in compact mode (updating every `var(--sumi-height, 25px|23px)` fallback), tightening tool rows (`.au-calls .au-row`), mail rows (`.mailline/.mail-notification > .conv-row`), recv/send rows, thinking rows, and compact overrides consistently without clipping text, icons, or timestamps.
   - Paired demoted rows move from fixed `22px` to fixed `19px`; Tier 3-1 `34px` cards, `.cfoot` (`22px`), and compaction boundary margins stay unchanged (`(3890)`).
3. **Verification:**
   - Update height/alignment assertions (`22px` normal / `20px` compact operational rows, `19px` paired rows) and add an explicit right-column X-alignment check: the right edges of `.au-hid` `time` (standalone `KindThinking` row added to the `conv_sumi_visual_browser_test.go` fixture), mail-row `time`, and tool-row `.au-dur` agree within `<= 1px`, both with and without a token delta, in normal and compact modes, in:
     - `agents-plugin-tool/internal/wsdashboard/testdata/conv-sumi-visual.browser.cjs` + `conv_sumi_visual_browser_test.go`
     - `agents-plugin-tool/internal/wsdashboard/testdata/conversation-row-grammar.browser.cjs` + `conversation-row-overflow.browser.cjs`
     - `agents-plugin-tool/internal/wsdashboard/frontend-audit-rows.test.js` (update if `.au-hid` right-column DOM markup changes)
   - Run fast verification gates (from `agents-plugin-tool/`): `node frontend/build.mjs --install` (0 warnings), `python scripts/generate-package-assets.py --check`, `node --test internal/wsdashboard/frontend-audit-rows.test.js`, `go test ./internal/frontendcontract/...`, targeted `go test ./internal/wsdashboard -run 'TestAuditCSSUsesAuPrefix|TestConversationPresentationStyle|TestConversationMailAndWakeTokenCount|TestDashboardAssetSource|TestAuditRowsClient'`, and targeted opt-in `WS_PLAYWRIGHT_MODULE`-gated Playwright suites (`TestConvSumiVisualBrowser|TestConversationRowGrammarBrowser|TestConversationRowOverflowBrowser`, recording honestly as omitted in `### Result` if Playwright is unavailable rather than running unfiltered sweeps), plus a live visual peek verifying normal and compact alignment and density.

### Result (d0511034c6) - 2026-12-14

Landed on `impl/develop/steep-trout-gap` (`df2bfc1217..d0511034c6`):

- `82d11b4d1c` - `auBuildRowNode` ends every `.au-hid` row in `span.row-time.au-right > time` + empty `span.au-tok` spacer (`auTime` gained an optional class arg; `.au-sysrow` DOM unchanged). `--sumi-height` 25->22px normal / 23->20px compact with all fallbacks; paired rows 22->19px (plus a compact paired override, since compact sumi rules out-ranked the base rule and compact paired rows were really 23px). Non-subagent `.conv > .au-hid` rows take tool-row tokens (11px/1.25, 11x11 icon, `.60` rest -> `1` on hover/focus/`.au-cur`/`.au-sel`, 10.5px/10px mono right column). Empty `.au-tok` in `.conv` tool/mail/`.au-hid` rows is an invisible 34px placeholder; mail toks moved to tool geometry (padding `1px 4px`, compact gap 4px); `.d-conv-pop-list` hides the spacer. `frontend-audit-rows.test.js` asserts the new DOM shape and the unchanged `.au-sysrow` (keyed-turn DOM-write budget 22->23 for the two new nodes; no-op reconcile still 0).
- `c82ea42a87` - compact expandable paired rows (`summary.conv-row.au-row.au-paired`) now compute 19px instead of 20px (specificity fix).
- `761c79c90b` - browser suites: standalone `KindThinking` row plus tok/tok-less tool and mail rows in the `conv_sumi_visual` fixture; height assertions 22/20, paired 19, subagent 34, `.cfoot` 22; explicit <=1px right-column X alignment (`.au-hid time`, mail `time.t`, tool `.au-dur`, with and without tok) in normal/compact x dark/light; spacer invisibility, `.au-hid` opacity/typography; grammar/overflow suites updated likewise (pop-list spacer hidden).
- `d0511034c6` - live peek measured the `.au-hid` `.au-hbadge` at 2.09:1 light-theme rest contrast vs 3.57:1 for adjacent `.au-tool`; the badge now uses the tool-name ink (`color-mix(--wb-fg 68%, --sumi-tool/--conv-trace-dim)`), keeping weight 600 as its distinction from preview text.

Verification (final head `d0511034c6`, from `agents-plugin-tool/`): `node frontend/build.mjs --install` exit 0, 0 warnings; `python3 scripts/generate-package-assets.py --check` exit 0; `node --test internal/wsdashboard/frontend-audit-rows.test.js` 55/55 pass; `go test ./internal/frontendcontract/...` ok; `go test ./internal/wsdashboard -run 'TestAuditCSSUsesAuPrefix|TestConversationPresentationStyle|TestConversationMailAndWakeTokenCount|TestDashboardAssetSource|TestCSSClassesDoNotCollide'` ok; Playwright `go test -tags browser ./internal/wsdashboard -run 'TestConvSumiVisualBrowser|TestConversationRowGrammarBrowser|TestConversationRowOverflowBrowser|TestAuditRowsClient'` all PASS, 0 skipped. Review: `code-review-lite` and `code-review-performance:medium` both clean.

Live peek (normal/compact x dark/light): right-column axis delta 0.00px across tool+tok, tool-notok, thinking, mail+tok, mail-notok; no clipping at 20px compact (~2.8px clearance per side); tok-less rows give up 41px (normal) / 38px (compact) of preview width, as expected under `(3892)`. Observation, not changed: compact mail `.au-right` computes 11px vs 10px for tool/`.au-hid`; the axis is unaffected.

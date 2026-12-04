---
title: "세션 레일 가운데 '작업 중' 실시간 활동 슬롯(.ract) 추가"
created: 2026-12-04
related:
  261203-feat-session-rail-compact-row-layout: reverses (1971) to restore .ract inside .drtail
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d9f7730a8522c08d
sage-review-completeness-reviewed: d9f7730a8522c08d
completed: 2026-12-04
---

# Session Rail Middle Live-Activity Slot (.ract)

## Background

`261203-feat-session-rail-compact-row-layout` compressed each session rail row's first line (`.s1`) to a `28px` single-line layout without resting hover-button width reservations, leaving ample open space between the session title (`.rid` / `.sbn`) and the right-anchored timestamp (`.drslot` / `.when`). Decision `(1971)` of that ticket initially omitted an inline live-activity slot so hover-only live updates would never replace `.rs` rows or restart `.hbr` spinners (`TestRailHoverUpdatesBrowser`).

After using the compact rail, the owner decided to bring back a quiet, low-churn middle live-activity slot (`.ract`) inside `<a class="drtail">` for working sessions — showing only a short fixed localized stage caption (`작업 중` / `도구 실행` / `응답 중` / `컴팩션 중` / `서브에이전트`) while keeping volatile elapsed timers and tool-argument previews strictly inside `<template class="shp-source">`, and extending client `mergeRows` so stage caption transitions patch `.ract` in-place without replacing `.rs` or mutating `class` attributes.

Approved visual reference (committed on `develop` at `ae02c10328050717f23a712db827bb4ff609de0b`):
`ai-docs/assets/mockups/261204/session-rail-middle-activity-slot/index.html` — **Style A (plain subtle inline text) + Left-anchored** alignment mode.

## Decisions

- **(2115)=a (Owner, policy — reverses `(1971)` from `261203-feat-session-rail-compact-row-layout`):** Show **short fixed localized stage captions** inside `.ract` while a session is working (`작업 중` / `도구 실행` / `응답 중` / `컴팩션 중` / `서브에이전트` in Korean, localized across all 11 `wsi18n` locale tables under `agents-plugin-tool/internal/wsi18n/tables/`). Keep volatile elapsed durations (`Since` / `dur`) and tool argument previews strictly inside the hover card (`<template class="shp-source">`), never in visible `.s1` markup. Idle rows render an empty `.ract` (blank middle space). *Rejected:* Rendering volatile tool names, argument previews, or live elapsed clocks in `.s1` (causes constant width jitter and DOM churn); keeping `.ract` omitted (reverses `(1971)`).
- **(2116)=a (Owner, policy — Visual Style A, plain subtle inline text):** Render `.ract` as `11px` muted inline text (`--ract-muted: color-mix(in srgb, var(--wb-muted-fg) 80%, transparent)`), with `응답 중` (`data-act="reply"`) highlighted using the `--wb-ph-reply` family ink (readable in both light and dark modes over `--wb-card`, using `color-mix(in srgb, var(--wb-on-ph-reply) 74%, var(--wb-ph-reply))` in dark mode and `var(--wb-ph-reply)` in light mode as validated in the mockup) and `컴팩션 중` (`data-act="compacting"`) using a subtle amber tint (`--wb-warn-ink` family). Use zero extra pill background, border, or status dot chrome so `.ract` stays visually quiet beside `.hbr` spinners and `.chip` capsules. *Rejected:* Mockup Style B (micro-pill) and Style C (leading dot + text).
- **(2117)=b (Owner, policy — Left-anchored alignment & Priority 1 > 2 > 3 flex collapse):** Place `.ract` left-anchored `6px` immediately after `.rl` (session title / `.sbn`) while `<span class="drslot">` (`<time class="when">`) and `.chip` capsules stay anchored at the right edge. Preserve Priority 1 (`flex: none` for `.hb`, `.sbn`, `.when`, `.chip`) > Priority 2 (`flex: 0 1 auto; min-width: 0` for `.rl` / `.rid`) > Priority 3 (`flex: 1 1 0; min-width: 0; contain: inline-size; overflow: hidden; text-overflow: ellipsis; white-space: nowrap` for `.ract`) so `.ract` elides and collapses to `0px` BEFORE `.rid` truncates. *Rejected:* Right-anchored alignment beside `.when` (mockup `data-align="right"`).
- **Server stage mapping (`pageview_rail_row.go`, `pageview_hover.go`, `assets/dashboard.tmpl`):**
  - Add `ActStage string` to `RailRow` and derive it in `railRow` after `railRowHover`:
    - If `!row.Working || row.Approval != nil` → `""` (empty `.ract`). Note that the own-approval `.chip.perm` renders when `Approval != nil` and `.chip.bgt` renders only when `!Working && !Approval && BackgroundTasks > 0`, so `.ract` is mutually exclusive with those two chips; the separate `.chip.perm.kap` renders when `KidApprovals > 0` and can coexist with a working stage (agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L593-L593).
    - Otherwise (`row.Working && row.Approval == nil`):
      1. `snap != nil && snap.Lead.Phase == wslive.PhaseCompacting` (or `Hover.Act.Kind == ActCompacting`) → `"compacting"` (`rail.act.compacting`: `컴팩션 중` / `Compacting`) — matching `wslive/state.go` where compaction overrides lead phase except `PhasePermission`.
      2. `Hover.Act.Kind == ActTool || Hover.Act.Kind == ActToolPrep` (or `snap.Lead.Phase == wslive.PhaseTool`) → `"tool"` (`rail.act.tool`: `도구 실행` / `Running tool`).
      3. `Hover.Act.Kind == ActChild` → `"subagent"` (`rail.act.subagent`: `서브에이전트` / `Subagent`).
      4. `Hover.Act.Kind == ActReply` (or `snap.Lead.Phase == wslive.PhaseReplying`) → `"reply"` (`rail.act.reply`: `응답 중` / `Replying`).
      5. All other working cases (`ActThinking`, `ActExec`, nil `Hover.Act`, or any other non-idle/non-permission working phase) → `"working"` (`rail.act.working`: `작업 중` / `Working`).
  - Render `<span class="ract"{{with .ActStage}} data-act="{{.}}"{{end}}>{{with .ActStage}}{{if eq . "tool"}}{{t "rail.act.tool"}}{{else if eq . "reply"}}{{t "rail.act.reply"}}{{else if eq . "compacting"}}{{t "rail.act.compacting"}}{{else if eq . "subagent"}}{{t "rail.act.subagent"}}{{else}}{{t "rail.act.working"}}{{end}}{{end}}</span>` as the first child inside `<a class="drtail">` (left of `.chip` and `.drslot`). Use explicit literal `{{t "rail.act.*"}}` calls (matching `define "rhc-act"` at `assets/dashboard.tmpl:607`) rather than `printf`, so `internal/wsi18n/keys_test.go` (`TestEveryEnglishKeyIsUsed`) statically recognizes all five keys. Do NOT add a `title` attribute or elapsed timer to `.ract`. Note: rail `data-act` click dispatch is scoped to `.drarch` buttons (`assets/dashboard-rail-popovers.js:848`), so `<span class="ract" data-act="...">` does not collide with action handlers.
- **Client `mergeRows` in-place DOM patching (`assets/rail.js`, `assets/dashboard-board.js`):**
  - Extend `mergeRows(root, previous, next)` (`assets/rail.js`) by normalizing each cloned row before equality comparison: strip `:scope > template.shp-source` AND, when `.s1 > .drtail > .ract` exists with zero child elements (`children.length === 0`), clear its `textContent` and remove `data-act` on the comparison clones.
  - When the normalized `a` and `b` match and the live row holds matching `oldSource` and `oldRact` (with matching `className` and zero element children on `bRact`), patch `template.shp-source` (when changed) and `.ract` (`data-act` via `setAttribute`/`removeAttribute`, and `textContent` when changed) in-place without replacing `.rs`, restarting `.hbr`, losing focus on `.rl`, or mutating any `class` attribute, returning `false` so `dashboard-board.js` skips full re-marking.
  - Any diff outside `<template class="shp-source">` and `.ract` (`textContent`/`data-act`) — including working↔idle transitions (`.hbr` added/removed), `LastTool` timestamp updates on `<time class="when" data-ms>` (e.g., when a newly started running batch advances `lastToolAt` in `pageview_rail_row.go`), unexpected attributes or child elements on `.ract`, or a missing live `.ract` — falls through to the existing full `.rs` replacement (`visible = true`). Thus the in-place path preserves row/spinner identity across phase, generating-tool, subagent, and steady-`LastTool` transitions without hiding genuine timestamp updates.
  - Style stage accents exclusively via `.rail .ract[data-act="reply"]` and `.rail .ract[data-act="compacting"]` selectors (never class toggles like `.is-reply`) so `TestRailHoverUpdatesBrowser`'s zero-class-mutation `MutationObserver` invariant stays green even across live stage transitions.
  - Leave the legacy full-HTML `hoverUpdates` fallback (`assets/rail.js`) untouched; production connections opt into `railrows=1` (`mergeRows`), and legacy string fallback simply performs its normal swap on visible changes.
- **CSS placement, single-element indent, and rename hygiene (`assets/dashboard-rail-leads.css`, `assets/dashboard-rail.js`):**
  - Place all new tokens and `.ract`/`.drtail` overrides in `assets/dashboard-rail-leads.css` (bundled after `dashboard-rail.css` in `pages.go`), leaving `assets/dashboard-rail.css` untouched so `testdata/rail-horizontal-scroll.test.cjs` pins (`.rail .drtail` base rule, `< 40,960 B`, `:has(` = `1`) and `testdata/css-layers.test.cjs` (`:has(` ceiling) remain green.
  - Use `text-indent: 6px` (with zero horizontal margin/padding) + `contain: inline-size` on the single `<span class="ract">` element so left-anchored text starts `6px` after `.rl` while contributing `0px` to `.drtail`'s `min-content` width when collapsed.
  - Add `row.querySelector(".ract")` to `railRename()`'s `hide` array (`assets/dashboard-rail.js`) so inline rename hides `.ract` without adding any `:has(` selector.
- **Compatibility Tier (`T0` — transparent):** Purely additive dashboard UI markup (`RailRow.ActStage` rendered as `<span class="ract">` in `assets/dashboard.tmpl`), additive CSS rules/tokens in `assets/dashboard-rail-leads.css`, additive `wsi18n` keys (`rail.act.*`) in `internal/wsi18n/tables/*.json`, and backward-compatible client in-place DOM patching in `assets/rail.js` (`mergeRows`). No MCP tools, `/mcp` hello, WebSocket/SSE event schemas (`rail-rows` keeps `{key, hash, html}`), or on-disk storage files change; old and new binaries interoperate with zero data loss or lockout (per `ai-docs/manuals/release-compatibility.md`).

## Visual & Geometry Specification

Reference mockup: `ai-docs/assets/mockups/261204/session-rail-middle-activity-slot/index.html` (**Style A + Left-anchored** mode, Dark & Light themes).

### 1. Theme Tokens (`assets/dashboard-rail-leads.css`)
- **Dark (`:root:not([data-theme="light"])`):**
  - `--ract-muted: color-mix(in srgb, var(--wb-muted-fg) 80%, transparent);`
  - `--ract-reply-ink: color-mix(in srgb, var(--wb-on-ph-reply) 74%, var(--wb-ph-reply));`
  - `--ract-compact-ink: color-mix(in srgb, var(--wb-warn-ink) 86%, var(--wb-muted-fg));`
- **Light (`:root[data-theme="light"]`):**
  - `--ract-muted: color-mix(in srgb, var(--wb-muted-fg) 80%, transparent);`
  - `--ract-reply-ink: var(--wb-ph-reply);`
  - `--ract-compact-ink: var(--wb-warn-ink);`

### 2. Flex Priority & Style A Rules (`assets/dashboard-rail-leads.css`)
```css
/* Priority 1 (.drslot/.chip) protected by min-width: min-content;
   Priority 3 (.ract) uses contain: inline-size so it contributes 0px
   to .drtail's min-content and collapses to 0px BEFORE .rid truncates. */
.rail .drtail {
  min-width: min-content;
  gap: 0;
}
.rail .drtail > .chip {
  flex: none;
  margin-left: 6px;
}
.rail .ract {
  flex: 1 1 0;
  min-width: 0;
  contain: inline-size;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-align: left;
  text-indent: 6px;
  font-size: 11px;
  font-weight: 500;
  line-height: 1.3;
  color: var(--ract-muted);
}
.rail .ract[data-act="reply"] {
  color: var(--ract-reply-ink);
  font-weight: 550;
}
.rail .ract[data-act="compacting"] {
  color: var(--ract-compact-ink);
}
```
Existing rules in `assets/dashboard-rail-leads.css` hide `.drtail > *` for non-`.rdkid` rows on `:hover` (inside `@media (hover: hover)`), `:focus-within`, `.d-holding`, and `.d-rfocus`, with `:root:not(.rdragging)` gating; they do not set a hover `min-content` width explicitly, and keep `.rail .rs.rdkid .drtail { visibility: hidden; }` (agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css#L297-L305).

### 3. Localized Stage Captions (`agents-plugin-tool/internal/wsi18n/tables/*.json`)
Add 5 keys across all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`):
- `rail.act.working` — `ko`: `작업 중`, `en`: `Working`
- `rail.act.tool` — `ko`: `도구 실행`, `en`: `Running tool`
- `rail.act.reply` — `ko`: `응답 중`, `en`: `Replying`
- `rail.act.compacting` — `ko`: `컴팩션 중`, `en`: `Compacting`
- `rail.act.subagent` — `ko`: `서브에이전트`, `en`: `Subagent`

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Row height & gutter preservation:** Keep the `28px` single-line compact row height and the `cb43ac046` left-gutter clearance on `.rail .rl` untouched.
- **Hover/focus preservation:** Keep `.drtail > *` hidden on `:hover`, `:focus-within`, `.d-holding`, and `.d-rfocus` so `.ract` and `.d-rhover` actions never collide.
- **No `.sbn` clipping edits:** An independent CSS hotfix (`impl/develop/fix-rail-subagent-badge-clip`) owns `.rail .sbn` / `.d-sbn-sub` overlap/clipping adjustments; do not modify `.sbn` clipping rules unless strictly required to preserve Priority 1 `flex: none`.
- **CSS budgets & zero new `:has(`:** Do not touch `assets/dashboard-rail.css` (`< 40,960 B`, `:has(` = `1`) and do not add `:has(` selectors anywhere in `assets/*.css`; keep `TestCSSClassesDoNotCollideAcrossModules` green.
- **Zero volatile attributes/timers in `.ract`:** Never put `title`, elapsed durations (`Since`/`dur`), or tool argument previews in `.ract`.
- **Verification host policy:** Run `go test` and Playwright Chromium acceptance tests on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run` (do NOT run local `go test` on Windows per V3 worker verification policy); tiny local `node --test` checks (`1-3s`) are permitted.

## Prior Decisions

- ae02c103 (2026-12-04, commit): "Owner confirmed (2115)=a (short fixed stage captions for the session rail middle .ract slot)" — bearing: supports
- 261203-feat-session-rail-compact-row-layout (2026-12-04, Result): "Relocated `{{with .Subagents}}<span class="sbn" ...>` into `.rl` immediately after `.rid`" — bearing: constrains
- f0d954ea (2026-11-28, commit): "Preserves rail unread-question attention animation phase across mergeRows DOM replacement and row reordering" — bearing: constrains
- 261115-feat-ws-dashboard-board-topic-transport (2026-11-16, commit): "Client canonical inputs are immutable and independent of marked/formatted/optimistically moved DOM." — bearing: constrains
- fa65f7c5 (2026-11-15, commit): "Compare canonical incoming server markup against a pre-client-mutation baseline, not the marked/formatted live DOM" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/pageview_rail_row.go, assets/dashboard.tmpl, assets/rail.js, assets/dashboard-rail.js, assets/dashboard-rail-leads.css, internal/wsi18n/tables/*.json (package-relative paths in phase text) |
| scope.surface | cross-module | wsdashboard rendering and wsi18n locale tables; no MCP/event schema changes planned |
| scope.new_public_symbol | yes | ActStage exported field added to existing RailRow in agents-plugin-tool/internal/wsdashboard/pageview_rail_row.go |
| scope.new_type_contract | yes | RailRow.ActStage string carries five stage values plus empty string to template |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/rail_test.go, rail_hover_browser_test.go, testdata/rail-hover.browser.cjs, testdata/rail-row-meta.browser.cjs, testdata/rail-horizontal-scroll.browser.cjs |
| complexity.reuse_points | confirmed | Read railRowHover, hoverActivity, mergeRows, railRename, existing CSS hover swap and browser identity assertions |
| complexity.side_effect_risk | moderate | Canonical comparison changes can replace live rows and restart animation or lose focus |
| risk.correctness | moderate | Stage precedence must reconcile snapshot compaction with hover tool/child ranking |
| risk.fit | moderate | Single-element production markup must reproduce approved nested mockup geometry across themes and widths |
| risk.test | moderate | Existing browser identity assertions cover hover-only updates; new stage transitions and collapse geometry need extended coverage |
| risk.security_or_contract | moderate | Exported row field and client comparison contract change; retain escaped template text and unchanged keyed-row wire schema |

## Phases

### Phase 1: Session rail `.ract` stage slot, in-place `mergeRows` patch, i18n, and tests

- **Server stage derivation & template (`agents-plugin-tool/internal/wsdashboard/pageview_rail_row.go`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`):**
  - Add `ActStage string` on `RailRow` and a helper (e.g., `railActStage(row RailRow, snap *wslive.Snapshot) string`) invoked in `railRow` after `railRowHover` implementing the 5-stage mapping (`compacting`, `tool`, `subagent`, `reply`, `working`; `""` when `!Working || Approval != nil`).
  - Render `<span class="ract"{{with .ActStage}} data-act="{{.}}"{{end}}>{{with .ActStage}}{{if eq . "tool"}}{{t "rail.act.tool"}}{{else if eq . "reply"}}{{t "rail.act.reply"}}{{else if eq . "compacting"}}{{t "rail.act.compacting"}}{{else if eq . "subagent"}}{{t "rail.act.subagent"}}{{else}}{{t "rail.act.working"}}{{end}}{{end}}</span>` as the first child of `<a class="drtail">` in `define "rrow"` (`assets/dashboard.tmpl`) using literal `{{t "rail.act.*"}}` calls so `TestEveryEnglishKeyIsUsed` stays green.
- **i18n (`agents-plugin-tool/internal/wsi18n/tables/*.json`):**
  - Add `rail.act.working`, `rail.act.tool`, `rail.act.reply`, `rail.act.compacting`, and `rail.act.subagent` to all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), keeping `wsi18n` key-parity tests green.
- **Client in-place patching & inline rename (`agents-plugin-tool/internal/wsdashboard/assets/rail.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.js`):**
  - Update `mergeRows` in `assets/rail.js` to normalize `<template class="shp-source">` and text-only `.s1 > .drtail > .ract` (`textContent` + `data-act`) and patch both in-place without replacing `.rs`, restarting `.hbr`, losing focus, or mutating `class` attributes.
  - Add `row.querySelector(".ract")` to `railRename()`'s `hide` array in `assets/dashboard-rail.js`.
- **CSS (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css`):**
  - Add dark/light `--ract-muted`, `--ract-reply-ink`, and `--ract-compact-ink` tokens, `.rail .drtail` (`min-width: min-content; gap: 0;`), `.rail .drtail > .chip` (`flex: none; margin-left: 6px;`), and Style A left-anchored `.rail .ract` / `.rail .ract[data-act="reply"]` / `.rail .ract[data-act="compacting"]` rules per `## Visual & Geometry Specification`.
- **Unit & Playwright browser tests (`rail_test.go`, `rail_hover_browser_test.go`, `testdata/rail-hover.browser.cjs`, `testdata/rail-row-meta.browser.cjs` / `testdata/rail-horizontal-scroll.browser.cjs`, `wsi18n` tests):**
  - Add Go unit tests covering `railActStage` / rendered `rrow` markup for all 5 working stages (`thinking`→`working`, `tool`/`toolprep`→`tool`, `child`→`subagent`, `reply`→`reply`, `compacting`→`compacting`, `exec`→`working`) plus idle, approval, and background-task rows (verifying empty `.ract`, zero `title` attribute, and mutual exclusion with `.chip.perm`/`.chip.bgt`).
  - Keep all existing `TestRailHoverUpdatesBrowser` assertions green (`[true, true, true, true, true, 0]` on hover-only pushes).
  - Extend `rail_hover_browser_test.go` + `testdata/rail-hover.browser.cjs` (including direct `WsRail.mergeRows` unit assertions and live fixture pushes) to verify:
    1. Live `.ract` stage transitions driven via `Lead.Phase`, `Generating`, and `Agents` with `LastTool` held fixed (e.g., `thinking`→`toolprep`/`PhaseTool`→`reply`→`compacting`→`subagent`) patch `textContent` and `data-act` in-place with zero `.rs`/`.hbr` replacement, preserved `.rl` focus, and zero `class` attribute mutations.
    2. Hover-only pushes (`TurnStartedAt`/`Since`) leave `.ract` untouched.
    3. Unexpected `.ract` diffs (added attribute/child or missing live `.ract`), `LastTool` advances on `<time class="when" data-ms>`, and working↔idle transitions still fall back to full `.rs` replacement.
  - Extend rail browser geometry tests (`testdata/rail-horizontal-scroll.browser.cjs` / `testdata/rail-row-meta.browser.cjs`) to verify in Dark and Light themes:
    1. Priority 3 `.ract` collapses to `0px` BEFORE `.rid` truncates on narrow rail widths while `.when`/`.chip`/`.hb`/`.sbn` remain unclipped (including indented `.rkids` child rows at the narrowest `200px` rail width) and `#rlist.scrollWidth <= clientWidth`.
    2. Left-anchored placement (`6px` visual offset after `.rl`) with Style A ink colors (`reply` and `compacting` accents distinct from default muted ink).
    3. `:hover` and `:focus-within` hide `.ract` (`.drtail > *`) cleanly with zero row height shift (`28px`).
    4. Inline rename hides `.ract` and Escape restores it.

### Result (f2f90e2fb) - 2026-12-04

- **Landed** (`93bcd8934..f2f90e2fb`): `RailRow.ActStage` + `railActStage` (compacting > tool/toolprep/PhaseTool > subagent > reply > working; `""` when `!Working || Approval != nil`) and `RailAct*` constants in `pageview_rail_row.go`; `<span class="ract"[ data-act]>` as first child of `.drtail` with literal `{{t "rail.act.*"}}` calls in `dashboard.tmpl`; five `rail.act.*` keys in all 11 `wsi18n` tables (`93bcd8934`). `mergeRows` (`rail.js`) normalizes text-only `.ract` on both comparison clones and patches `data-act`/`textContent` in place with zero class mutations, falling back to full `.rs` replacement for a missing live `.ract`, element children, any attribute other than `class`/`data-act` on the live or incoming `.ract`, `data-ms` changes, and working↔idle; `railRename()` hides `.ract`; Style A tokens and Priority 1 > 2 > 3 rules in `dashboard-rail-leads.css` only (`9799f9726`, `6486c9eab`). Go stage/markup tests in `rail_test.go`; Playwright coverage in `rail-hover.browser.cjs` (in-place stage chain, hover-only, fallbacks incl. stray live attribute), `rail-row-meta.browser.cjs` and `rail-horizontal-scroll.browser.cjs` (dark/light 200–280px collapse, unclipped `.when`/`.chip`/`.hb`/`.sbn`, 6px anchor, ink, hover/focus hide at 28px, rename hide/restore) (`addff9fe3`, `6486c9eab`, `f2f90e2fb`).
- **Decisions:** `.rail .drslot` gains `display: inline-flex; align-items: center` (leads css) so timestamp rows keep the single-line height instead of a 19.5px inline strut. Approval-row width assertion in `rail-horizontal-scroll.browser.cjs` now checks `.chip` unclipped plus positive title space rather than the generic 80/40px floors, because `.drtail { min-width: min-content }` (2117)=b protects Priority 1 chips over Priority 2 titles. The `plainlong` fixture became a working `PhaseTool` row to exercise `.ract` collapse; the pre-existing hover loop then raced the viewer-triggered worktree-admission region swap (`railworktrees.go` `l.viewers > 0`), fixed by waiting for admission attributes and atomic `page.evaluate` reads (`f2f90e2fb`). Lite review: one Important (stray live `.ract` attribute kept in place) fixed in `6486c9eab`.
- **Verification (w5090 unless noted):** `go test -count=1 ./internal/wsi18n/...` ok; `GOOS=windows go vet ./internal/wsdashboard/... ./internal/wsi18n/...` clean; `go test -count=1 ./internal/wsdashboard` (full, at `93bcd8934`) ok; `go test -v -count=1 ./internal/wsdashboard -run 'Test(Rail|CSSClassesDoNotCollide)'` at `6486c9eab`: all pass except `TestRailSessionRowBrowser` (line 76, documented in `79bb8062b`), `TestRailNavigationBrowser`, `TestRailWorktreeAdmissionBrowser`, `TestRailWsbarGearLayoutBrowser` — all four also fail on base `b3d974bf1` in the same environment (unbuilt `textfile-classic.mjs` / pre-existing) — and the then-flaky `TestRailHorizontalScrollBrowser`, fixed in `f2f90e2fb` (8/8 consecutive pass, plus `TestRailHoverUpdatesBrowser` and `TestRailRowMetaBrowser` pass). Local: `node --test rail-horizontal-scroll.test.cjs css-layers.test.cjs` 9/9 pass; `dashboard-rail.css` untouched; zero added `:has(`.
- **Visual:** resting and hovered captions (dark/light, 200px and 260px) compared side by side against `ai-docs/assets/mockups/261204/session-rail-middle-activity-slot/index.html` Style A + Left-anchored: match (captures kept out of the repo).

## Verification

- Local quick static CSS checks (`1-3s`):
  - `cd agents-plugin-tool && node --test internal/wsdashboard/testdata/rail-horizontal-scroll.test.cjs internal/wsdashboard/testdata/css-layers.test.cjs`
- Remote `w5090` Go unit & i18n parity/usage tests (via `D:/sys_lock.sh remote w5090 parallel-run`):
  - `cd agents-plugin-tool && go test -count=1 ./internal/wsi18n/...` (runs full `wsi18n` parity and `TestEveryEnglishKeyIsUsed` without filtering)
  - `cd agents-plugin-tool && go test -count=1 ./internal/wsdashboard -run 'Test(Rail|CSSClassesDoNotCollide)'`
  - `cd agents-plugin-tool && GOOS=windows go vet ./...`
- Remote `w5090` Playwright Chromium browser tests (with `WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set):
  - `cd agents-plugin-tool && go test -v -count=1 ./internal/wsdashboard -run 'TestRailHoverUpdatesBrowser|TestRailRowMetaBrowser|TestRailHorizontalScrollBrowser|TestRailSessionRowBrowser'`
- Side-by-side visual capture comparison: capture resting and hovered session rail screenshots in both Dark and Light themes (narrow `200px` and standard `260px`/`280px` rail widths) and compare side by side against `ai-docs/assets/mockups/261204/session-rail-middle-activity-slot/index.html` (**Style A + Left-anchored** mode) to verify typography weight/ink (`working`/`tool`/`subagent` muted, `reply` teal, `compacting` amber), `6px` left-anchored spacing after `.rl`, Priority 3 collapse to `0px` before `.rid` truncation, and `:hover`/`:focus-within` handoff.

---
title: "세션 레일 1줄 행 안쪽(.s1) 공간 배정·호버 액션 전환 및 컴팩트 아래첨자 서브에이전트 뱃지(C1)"
created: 2026-12-03
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 69781ebfc467ebd0
sage-review-completeness-reviewed: 69781ebfc467ebd0
completed: 2026-12-04
---

# Session Rail Compact Inner `.s1` Row Layout, Hover Action Swap & `C1` Subagent Badge

## Summary

Refine the inner `.s1` row slot allocation and resting/hover transition inside the dashboard's existing compact single-line session rail (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`, `dashboard-rail.css`, `dashboard-rail-leads.css`, `dashboard-rail-popovers.css`, `dashboard-rail.js`, `dashboard-rail-popovers.js`, `dashboard-remote-chat.js`) so that:
1. Resting rows maximize title readability by removing the always-visible normal hosted icon (`.hosted`) and all resting hover-button width reservations (`44px`/`66px`/`88px` `.drslot` min-width and `26px` `.r-config-gear` reservation), showing only the harness icon (`.hiw` with `.qdot`/`.hstar` + a `7px` bottom-right green `.remote-dot` for `remote_bound` sessions), the session title (`.rid`), an inline compact breathing subscript subagent badge (`C1`: `13px` robot icon + tightly tucked `×N` subscript) when subagents are active, and a natural-width right-hugging tail (`.drtail` / `.drslot`).
2. Hovering or keyboard-focusing a row (`:hover`, `:focus-within`, `.d-holding`) cleanly swaps only the right-hand slot from `.drtail` to a compact right-aligned action cluster (`.d-rhover`: `.r-config-gear` + `.dracts`) without shifting the `28px` single-line row height, clipping left/right badges, or altering outer rail/scroll container geometry.

Reference mockup (committed on `develop @ fa1af8ba5`; all normative CSS, SVG, and geometry details are adapted and embedded in `## Visual & Geometry Specification` below so this ticket is self-contained on `track/v0.55.1` without checking out `develop`): `ai-docs/assets/mockups/261203/session-rail-compact-layout/index.html` (concept `C1` and `Before` vs `After`).

## Background

The session rail already uses a compact `28px` single-line row (`define "rrow"` in `assets/dashboard.tmpl:592`) and already includes the `cb43ac046` left-gutter fix on `.rail .rl` (`padding: 5px 0 5px 5px; margin-left: -5px; overflow: hidden`) preventing `.qdot`/`.hstar` clipping. However, inside `.s1`:
- `.rail .drslot` reserves `44px` by default, `66px` on `.hosted-row` or `:has(.rc-rail-more)`, and `88px` on `.hosted-row:has(.rc-rail-more)`, while `.rail .r-config-gear` reserves another `21px + 5px` margin-right at `opacity: 0` — consuming `70px–114px` of explicit slot/gear width at rest before flex gaps (agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css#L255-L263, agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css#L484-L485, agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-popovers.css#L452-L471) even when only a short timestamp (`2m`, `지금`) is displayed.
- Every hosted row renders an always-visible `<span class="hosted">` icon beside the title, consuming another `14px + gap`, and previously overloaded `.hosted` green tinting for `remote_bound` hosted rows while non-hosted rows used `.hiw::after`.
- The subagent indicator (`.sbn`) currently overlays the top-right corner of `.hb` as a `10px` blinking robot icon with no visible count (`rail-blink`), requiring hover to see how many subagents are running.

Through three mockup iterations (`v1`–`v3`), the owner finalized the inner-`.s1` slot layout, `.remote-dot` placement, and compact `C1` breathing subscript subagent badge.

## Decisions

- **(1938)=a, (1939)=a, (1940)=a (Owner, policy):** Maximize title width in resting state inside the single-line session row; show row actions cleanly on `:hover` / `:focus-within` via right-slot swap (no row-height shift, no outer rail chrome restructuring); keep keyboard `:focus-within` accessibility intact.
- **(1944)=a (Owner, policy):** Represent `remote_bound` sessions (both hosted and non-hosted) with a compact `7px` green indicator dot (`--rc-remote-green`: `#56d364` dark / `#2ea043` light, with `1.5px` `--rs-ground` knockout ring) at the bottom-right corner of the harness icon (`.hiw`), matching the `.qdot`/`.hstar` overlay grammar, and omit `<span class="hosted">` on standard rail rows.
- **(1943)=a (Owner, policy):** Use concept **`C1` (Subscript Robot `×N` + gentle `breathe` pulse)** for active subagent count: a crisp `13px` robot silhouette with a soft `sbn-breathe-soft` opacity/glow animation (disabled under `prefers-reduced-motion: reduce` and paused under `:root[data-animation-paused]`) and a tightly tucked bottom-right tabular `×N` subscript inside a self-contained compact width box (`19px` for 1-digit, `23px` for 2-digit) placed inside `.rl` after `.rid` so `×1`, `×3`, and `×12` never clip at the right edge of `.rl`.
- **(1945)=ok (Owner, check — strict scope boundary):** Restrict implementation strictly to the **inner `.s1` slot allocation, resting/hover right-slot swap, `.remote-dot` overlay, and `C1` subagent badge**. Do NOT regress the existing `28px` single-line height or the `cb43ac046` unclipped `.qdot`/`.hstar` gutter padding on `.rl`/`.s1`, and do NOT restructure outer rail containers, group headers, or popovers.
- **(1970) [announced] CSS file-size & `:has()` budget placement:** `dashboard-rail.css` is `40,932 B` against the `40,960 B` hard ceiling (`testdata/rail-horizontal-scroll.test.cjs:63`, leaving 28 B), and `dashboard-rail-popovers.css` is `40,531 B`. Keep base `.rail .rl` and `.rail .drtail` rules in `dashboard-rail.css` (pinned by `testdata/rail-horizontal-scroll.test.cjs:39-60`), place the new `C1` badge, `.remote-dot`, and compact `.s1` hover-swap styles in `assets/dashboard-rail-leads.css` (`22,285 B`, bundled after `dashboard-rail.css` and `dashboard-rail-popovers.css` in `pages.go:256-259`), and remove the now-obsolete `.rail .drslot` min-width / `.rail .dracts` / `.rdragging .rail .rs .dracts` / `.rdragging .rail .rs .drslot` / `.s1:has(.drinp) .dracts` / `.s1:has(.drinp) .drslot` / `:has(.rc-rail-more) .drslot` / old `.rail .sbn` / `.rail .hb.sm ~ .sbn` / `@keyframes rail-blink` / old `.hosted` & `.hiw::after` remote rules from `dashboard-rail.css` (lines `232-233, 255-256, 263, 276-281, 285-286, 311-313, 354, 482-485`; updating the `:has(` count expectation in `testdata/rail-horizontal-scroll.test.cjs:65` from `5` to `1`, with 1 `:has(.drinp)` rule in `dashboard-rail-leads.css` for a net `-3` across `assets/*.css`).
- **(1971) [announced] Preserve `<a class="drtail">` and omit mockup `.ract` inline activity text:** Keep `<a class="drtail">` as the resting right-hand flex container (`flex: 1 1 0; min-width: 0; overflow: hidden`) so row click targets, `dashboard-rail.js` (`conv-reveal-jump` insertion at `:228`, inline `railRename` anchor at `:579`), and `testdata/rail-horizontal-scroll.test.cjs:39-45` remain intact. Do NOT port the v3 mockup's `.ract` inline tool-activity text column into `.s1`: live activity stays inside `<template class="shp-source">` so hover-only live updates never mutate visible row DOM or restart `.hbr` spinners (`TestRailHoverUpdatesBrowser`, `(1945)=ok`).
- **(1972) [announced] Hosted-row context-menu & index-row preservation:** Removing `<span class="hosted">` from `define "rrow"` (`dashboard.tmpl:592`) must not break hosted session setup/lifecycle menus in `assets/dashboard-rail-popovers.js:1062` (currently `if (row.querySelector(".hosted"))`): update that check to detect hosted rows via `row.classList.contains("hosted-row") || !!row.querySelector('.drgrip[data-host="1"]')`. Keep `<span class="hosted">` intact in `define "srow"` (`dashboard.tmpl:532`, index page) and keep `.hosted` CSS in `dashboard-rail-leads.css:7-8` for `.sess .hostc`.
- **(1973) [technical] Client-synced `<span class="remote-dot">` DOM element over CSS `.hiw::after`:** Render `<span class="remote-dot" role="img" title="..." aria-label="..."></span>` inside `.hiw` dynamically from `assets/dashboard-remote-chat.js` (`applyRailRemoteMarks`) whenever `binding === "remote_bound"` (for both hosted and non-hosted rows) and remove it otherwise, using `--rc-remote-green` (`#56d364` dark / `#2ea043` light, preserving existing light-mode contrast from `dashboard-rail.css:480-481` and `remote-chat-e2e.browser.cjs:253`). *Rejected:* CSS `.hiw::after` pseudo-element, because pseudo-elements cannot carry native `title`/`aria-label` tooltips or direct Playwright `getBoundingClientRect()` bounds, and SSR-always-hidden DOM nodes would bloat unbound rows.
- **(1974) [technical] Class naming, `#i-robot` sprite reuse, and `.s1`-scoped narrow hover container query:** Reuse `.sbn` and `{{icon "robot"}}` (`sprite.svg:25`) for the `C1` badge inside `.rl` (with `d-`-prefixed new child/wrapper classes `.d-sbn-sub` and `.d-rhover`, plus `.remote-dot` per `(1945)=ok`) so `:root[data-animation-paused]` (`dashboard.css:325`, exact-matched by `css_collision_test.go:303`) remains valid and no class collides across CSS modules (`TestCSSClassesDoNotCollideAcrossModules`). Scope the narrow-width hover badge-hiding container query directly on `.rail .s1` (`container-type: inline-size; container-name: rail-s1; @container rail-s1 (max-width: 186px)`) — derived from `248px` outer rail width minus `43px` `.rsessions` margin/border (`dashboard-rail.css:125`), `14px` `.rs` left padding (`dashboard-rail.css:137`), and `5px` `.s1` right padding (`= 186px` `.s1` content box for top-level rows, and automatically triggered earlier for `.rkids` rows indented by an extra `16px`) — rather than adding `container-type` to `.rail` or `.rlist`, preserving `(1945)=ok` outer-container invariance. *Rejected:* Adding `container-type: inline-size` to `.rail`/`.rlist` (violates `(1945)=ok` outer-container scope) or inline-duplicating the robot SVG per row (breaks sprite reuse and existing `use[href="#i-robot"]` assertions).
- **(1975) [announced] Keep `<a class="drtail">` in flex flow and hide only `.drtail > *` on hover/focus/hold:** Never set `display: none` on `<a class="drtail">`. Keeping `<a class="drtail">` in flow (`flex: 1 1 0; min-width: 0`) while hiding `.drtail > *` ensures (a) hovered/focused rows with short titles keep the full gap between `.rl` and `.d-rhover` clickable via `t.closest("a[href]")` (`dashboard-rail-interactions.js:238-248`) with zero dead zone, and (b) direct pointer clicks without prior hover (including `@media (hover: none)`) never hide `.drtail` on `mousedown` focus before `mouseup`/`click` completes.
- **(1976) [announced] `.r-config-gear` specificity and `frontend-settings.test.js:282-287` pin preservation:** Leave `dashboard-rail-popovers.css:452-466, 468-469, 480-482` intact so `frontend-settings.test.js:282-287` regex pins stay green; remove only unpinned session-row rules (`471-475, 478-479`). Style `.r-config-gear` inside `.d-rhover` in `dashboard-rail-leads.css` using `:root[data-can-control] .rail .d-rhover .r-config-gear` (specificity `(0,5,0)`, overriding `(0,4,0)` at `dashboard-rail-popovers.css:452,489` while keeping `:root:not([data-can-control])` hidden).
- **(1977) [technical] Focus restoration across live rail swaps and popover Escape for `.d-rhover` controls:** Add `".rc-rail-more"` to `RAIL_FOCUS` (`dashboard-rail.js:268`) and introduce a transient `.d-rfocus` class on `.rs` (which reveals `.d-rhover` via CSS) toggled synchronously around `getClientRects()`/`focus()` in `railRefocus()` (`dashboard-rail.js:275-280`) and `railPopClose(true)` (`dashboard-rail-popovers.js:534`) whenever the target sits inside `.d-rhover`. Once `focus()` lands, `:focus-within` keeps `.d-rhover` visible and `.d-rfocus` is immediately removed; control-gated hidden gears still report `getClientRects().length === 0`. *Rejected:* Keeping `.d-rhover` permanently laid out with `visibility: hidden` (would reserve width at rest and defeat `(1938)-(1940)=a`).
- **(1978) [announced] Popover motion-pause inheritance, `.hiw` null guard/idempotency, and all 11 i18n locale tables:** Add `.rail .sbn.rpop-motion-paused .i { animation-play-state: paused; }` in `dashboard-rail-leads.css` so `railPopRootState(on)` (`dashboard-rail-popovers.js:540`) pauses the child icon animation when popovers open; guard `if (!hiw) return;` and update `.remote-dot` idempotently in `applyRailRemoteMarks()` (`dashboard-remote-chat.js:8`) so `.unreg-notif` rows without `.hiw` never throw and repeated `railMarks()` ticks do not churn DOM; update `testdata/remote-chat-e2e.browser.cjs:247` (`use[href="#i-hosted"]`) alongside lines `255-257`; and add `js.remote.rail.bound` across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`.
- **(1979)=A (Lead-confirmed, announced default complying with `261123-bug-ws-dashboard-webview-idle-cpu` Decision `(1408)` & `performance.md` Rule 1):** Make `@keyframes sbn-breathe-soft` strictly compositor-only (`opacity: .72` at `0%, 100%` -> `opacity: 1` at `50%`, smooth `2.8s ease-in-out infinite`) paired with a static `filter: drop-shadow(0 0 2px var(--sbn-glow))` on `.rail .sbn .i`, preserving the soft cyan breathing glow on the compositor thread with zero main-thread repaint. Update `agents-plugin-tool/internal/wsdashboard/frontend-idle.test.js:87,120-124` from `rail-blink 1.4s steps(4) infinite` to pin `sbn-breathe-soft 2.8s ease-in-out infinite`, include `'sbn-breathe-soft'` in the compositor-only keyframe array at line 120, and guard `/box-shadow|filter|--[a-z]/` at line 123. *Rejected:* Stepped `steps(4)`/`steps(8)` timing (Option B — trades away smooth breathing feel unnecessarily once animation is compositor-only) and animating `filter: drop-shadow` on the main thread as a Rule 8 exception (Option C — contradicts `(1408)` and adds per-frame repaint cost).
- **Compatibility tier (T0 — transparent):** Pure dashboard frontend CSS/DOM presentation polish; zero changes to MCP tools, `/mcp` hello, API schemas, SSE/WS wire formats, or on-disk storage.

## Visual & Geometry Specification (Self-Contained from v3 Mockup)

Derived from `fa1af8ba5:ai-docs/assets/mockups/261203/session-rail-compact-layout/index.html` with production class/token and container-query adaptations; the mockup file is absent from this worktree (git show fa1af8ba5:ai-docs/assets/mockups/261203/session-rail-compact-layout/index.html; test ! -e ai-docs/assets/mockups/261203/session-rail-compact-layout/index.html):

### 1. Theme Tokens (`dashboard-rail-leads.css`)
- **Dark (`:root:not([data-theme="light"])`):**
  - `--sbn-accent: #67c7d6;`
  - `--sbn-glow: rgb(103 199 214 / .42);`
  - `--sbn-num: var(--wb-fg);` (`#e7e7e4`)
  - `--rc-remote-green: #56d364;`
- **Light (`:root` / `:root[data-theme="light"]`):**
  - `--sbn-accent: #0b7a83;`
  - `--sbn-glow: rgb(11 122 131 / .28);`
  - `--sbn-num: var(--wb-fg);` (`#1b1d21`)
  - `--rc-remote-green: #2ea043;` (existing light-mode contrast token from `dashboard-rail.css:481`)

### 2. Inner `.s1` Flex & Resting/Hover Right-Slot Swap
```css
/* Inner .s1 container: 28px single-line height, zero outer container changes */
.rail .s1 {
  position: relative;
  display: flex;
  align-items: center;
  gap: 0;
  min-height: 28px;
  min-width: 0;
  max-width: 100%;
  padding: 0 5px 0 0;
  container-type: inline-size;
  container-name: rail-s1;
}

/* 1st priority group (.rl): preserves cb43ac046 left overhang clearance */
.rail .rl {
  display: flex;
  align-items: center;
  gap: 5px;
  flex: 0 1 auto;
  min-width: 0;
  overflow: hidden;
  padding: 5px 0 5px 5px;
  margin-left: -5px;
  color: inherit;
  text-decoration: none;
  border-radius: 6px;
}

/* Resting right-hand tail: zero hover-button width reservation */
.rail .drtail {
  flex: 1 1 0;
  min-width: 0;
  overflow: hidden;
  align-self: stretch;
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 4px;
  padding: 5px 0;
  color: inherit;
  text-decoration: none;
}
.rail .drslot {
  flex: none;
  min-width: 0;
  margin-left: 4px;
  text-align: right;
}

/* Hover / focus-within / hold action cluster: 0px layout reservation at rest */
.rail .d-rhover {
  display: none;
  flex: none;
  align-items: center;
  gap: 1px;
  padding-left: 6px;
}
:root[data-can-control] .rail .d-rhover .r-config-gear {
  width: 19px;
  height: 19px;
  flex: 0 0 19px;
  border-radius: 4.5px;
  opacity: 1;
  margin: 0;
}
.rail .d-rhover .dracts button {
  width: 19px;
  height: 19px;
  border-radius: 4.5px;
  opacity: 1;
  margin: 0;
}
.rail .d-rhover .dracts {
  position: static;
  display: inline-flex;
  align-items: center;
  gap: 1px;
}

/* Resting -> Hover / Focus-within / Hold swap:
   Keep <a class="drtail"> in flow (flex: 1 1 0) and hide only its children (.drtail > *)
   so short-title rows stay clickable up to .d-rhover and direct clicks on .drtail
   never hide the anchor before mouseup/click. */
@media (hover: hover) {
  :where(:root:not(.rdragging)) .rail .rs:not(.rdkid):hover .drtail > * { display: none; }
  :where(:root:not(.rdragging)) .rail .rs:not(.rdkid):hover .d-rhover { display: inline-flex; }
}
:where(:root:not(.rdragging)) .rail .rs:not(.rdkid):is(:focus-within, .d-holding, .d-rfocus) .drtail > * { display: none; }
:where(:root:not(.rdragging)) .rail .rs:not(.rdkid):is(:focus-within, .d-holding, .d-rfocus) .d-rhover { display: inline-flex; }

/* Inline rename (.s1:has(.drinp)): suppress action cluster; .drtail flex: none stays in dashboard-rail.css:284 */
:root .rail .rs .s1:has(.drinp) .d-rhover { display: none; }
.rail .rs.rdkid .drtail { visibility: hidden; }

/* Ultra-narrow rail (<= 248px outer rail => <= 186px inner .s1 content box): drop C1 badge on hover/focus so title + 5 actions fit */
@container rail-s1 (max-width: 186px) {
  @media (hover: hover) {
    .rail .rs:hover .sbn { display: none; }
  }
  .rail .rs:focus-within .sbn,
  .rail .rs.d-holding .sbn,
  .rail .rs.d-rfocus .sbn { display: none; }
}
```
Note: Preserve `.rail .rs .s1:has(.drinp) .drtail { flex: none; }` (`dashboard-rail.css:284`) so inline rename expands `.drinp` across `.s1` without colliding with `.drtail`. Keep `dashboard-rail-popovers.css:452-466, 468-469, 480-482` untouched (`frontend-settings.test.js:282-287`); `:root[data-can-control] .rail .d-rhover .r-config-gear` (`(0,5,0)`) cleanly overrides `(0,4,0)` while `:root:not([data-can-control]) .rail .r-config-gear` stays `display: none`.

### 3. `.remote-dot` Geometry (`(1944)=a`)
```css
.rail .remote-dot {
  position: absolute;
  right: -2.5px;
  bottom: -2.5px;
  z-index: 3;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--rc-remote-green);
  box-shadow: 0 0 0 1.5px var(--rs-ground);
  pointer-events: auto;
}
```
Placed inside `.hiw` (after `.hb`, `.qdot`, `.hstar`) by `applyRailRemoteMarks()` in `assets/dashboard-remote-chat.js` whenever `binding === "remote_bound"`, with `role="img"`, `title`, and `aria-label` set to a localized i18n string (e.g. `js.remote.rail.bound`).

### 4. `C1` Subscript Robot Subagent Badge (`(1943)=a`)
- **Markup inside `.rl` (immediately after `.rid`, before `.rstate`/`.rbt` — or after `.rstate`/`.rbt` only when absent; specifically right after `.rid` matching mockup `renderAfterRow`):**
  ```html
  {{with .Subagents}}<span class="sbn" role="img" data-digits="{{if ge . 100}}3{{else if ge . 10}}2{{else}}1{{end}}" title="{{t "srow.agents" .}}" aria-label="{{t "srow.agents" .}}">{{icon "robot"}}<span class="d-sbn-sub" aria-hidden="true">×{{.}}</span></span>{{end}}
  ```
- **Robot SVG geometry:** `sprite.svg:25` (`#i-robot`, `viewBox="0 0 16 16"`, `stroke: currentColor; stroke-width inherited from the production icon CSS; the existing rail badge overrides it to 1.9 in agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css#L312-L312`) differs from the v3 mockup's `robotSvgMarkup` (`<path d="M8 2.1v2.1"/><circle cx="8" cy="1.7" r=".95" fill="currentColor" stroke="none"/><rect x="2.6" y="4.5" width="10.8" height="8.6" rx="2.5"/><circle cx="6" cy="8.7" r="1.1" fill="currentColor" stroke="none"/><circle cx="10" cy="8.7" r="1.1" fill="currentColor" stroke="none"/><path d="M1.1 7.9v2.2M14.9 7.9v2.2"/>`, the production rect is x=2.8, y=4.6, width=10.4, height=8.4, rx=2.4, so differences reach 0.4 viewBox units; reuse the existing sprite per (1974) (agents-plugin-tool/internal/wsdashboard/assets/sprite.svg#L25-L25)).
- **CSS & `breathe` Keyframes (compositor-only per `(1979)=A`; define `@keyframes sbn-breathe-soft` multi-line at column 0 after existing rules in `dashboard-rail-leads.css` so `frontend-idle.test.js:121`'s `^@keyframes` regex matches cleanly across `readRailCss()`'s `join('')`):**
  ```css
  @keyframes sbn-breathe-soft {
    0%, 100% { opacity: .72; }
    50% { opacity: 1; }
  }
  .rail .sbn {
    position: relative;
    flex: none;
    display: inline-flex;
    align-items: center;
    justify-content: flex-start;
    vertical-align: middle;
    user-select: none;
    line-height: 1;
    font-variant-numeric: tabular-nums;
    height: 18px;
    padding: 1px 6px 0 0;
    cursor: default;
  }
  .rail .sbn[data-digits="2"] { padding-right: 10px; }
  .rail .sbn[data-digits="3"] { padding-right: 14px; }
  .rail .sbn .i {
    display: block;
    flex: none;
    width: 13px;
    height: 13px;
    stroke-width: 1.45;
    overflow: visible;
    color: var(--sbn-accent);
    filter: drop-shadow(0 0 2px var(--sbn-glow));
    animation: sbn-breathe-soft 2.8s ease-in-out infinite;
  }
  .rail .sbn .d-sbn-sub {
    position: absolute;
    right: 0;
    bottom: 0;
    font-family: var(--wb-sans);
    font-size: 8.5px;
    font-weight: 750;
    line-height: 1;
    letter-spacing: -.03em;
    color: var(--sbn-num);
    text-shadow:
      0 0 2px var(--rs-ground),
      1px 0 0 var(--rs-ground),
      -1px 0 0 var(--rs-ground),
      0 1px 0 var(--rs-ground),
      0 -1px 0 var(--rs-ground);
  }
  :root[data-animation-paused] .rail .sbn .i,
  .rail .sbn.rpop-motion-paused .i { animation-play-state: paused; }
  @media (prefers-reduced-motion: reduce) {
    .rail .sbn,
    .rail .sbn .i { animation: none; }
  }
  ```

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Strict inner-`.s1` scope (`(1945)=ok`):** Touch only inner row `.s1` slot allocation, resting/hover right-slot swap, `.remote-dot` overlay, and `C1` subagent badge. Preserve `28px` single-line height and `cb43ac046` left-gutter overhang clearance (`padding: 5px 0 5px 5px; margin-left: -5px; overflow: hidden` on `.rail .rl`) so `.qdot`, `.hstar`, and `.remote-dot` are never clipped at any rail width (`196px`–`280px`). Do NOT restructure outer rail containers, group headers, or popovers.
- **Dark & Light theme parity:** Follow `ai-docs/manuals/dashboard-style.md` semantic tokens (no hardcoded dark-only ink that breaks light mode; knockout halos use `--rs-ground` so resting, hover, and `.cur` states match seamlessly).
- **Accessibility & reduced motion:** Hover-revealed actions must appear on `:focus-within` and `.d-holding` for keyboard/hold users; `C1` `sbn-breathe-soft` keyframes must disable under `@media (prefers-reduced-motion: reduce)` and pause under `:root[data-animation-paused]` and closed overlay drawer (`@media (max-width: 1599.98px) :root:not(.rail-open)`).
- **CSS budgets & zero class collisions:** Keep `dashboard-rail.css` and `dashboard-rail-popovers.css` strictly `< 40,960 B`, do not exceed `:has(` ceilings (`testdata/rail-horizontal-scroll.test.cjs`, `testdata/css-layers.test.cjs`), preserve `:root[data-animation-paused]` exact rule in `dashboard.css:325`, and keep `TestCSSClassesDoNotCollideAcrossModules` green.
- **Hover-only update stability:** Do not add volatile live-activity text to visible `.s1` markup; `TestRailHoverUpdatesBrowser` must stay green with zero row/spinner DOM replacement on hover-only pushes.

## Prior Decisions

- 6536b8227 (2026-12-03, commit): "Owner approved one-row compression and Variant B (2109=a, 2110=b). Preserve row-one controls and collapsed roll-ups." — bearing: constrains
- 261202-feat-ws-remote-chat-pwa-and-drawer (2026-12-03, commit 6db6a3622): "The shell owns the single mounted broker and drawer so iframe navigation preserves connections, IndexedDB state and chat selection." — bearing: constrains
- 3996eb829 (2026-11-24, commit): "Rendered existing #i-robot sprite inside .sbn with role="img", title, and aria-label preserving the running subagent count for tooltips and screen readers." — bearing: supports
- 261114-refactor-ws-dashboard-whiteboard-asset-split (2026-11-15, commit 961c8e3bf): "Concatenate contiguous JavaScript source fragments without separators into the original single IIFE, preserving declaration hoisting, early return, shared state, handler ordering and initialization." — bearing: constrains
- 261115-feat-ws-dashboard-board-topic-transport (2026-11-15, Decisions): "Rail rows: a row's identity is its data-rid; a row ships when the hash of its rendered HTML changes." — bearing: constrains
- 261123-bug-ws-dashboard-webview-idle-cpu (2026-11-23, Decisions (1408)): "Keep animation quality; fix only how they paint. Every visible animation stays. Phase 1 makes spins/pulses compositor-only (`transform`/`opacity`), contains their invalidation to the element." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl, dashboard-rail.css, dashboard-rail-leads.css, dashboard-rail-popovers.css, dashboard-rail.js, dashboard-rail-popovers.js, dashboard-remote-chat.js and existing tests |
| scope.surface | internal | Dashboard presentation within wsdashboard; no exported Go/API changes |
| scope.new_public_symbol | no | none; internal CSS classes and DOM only |
| scope.new_type_contract | no | none; no wire or storage signature changes planned |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/rail_kid_busy_test.go and testdata/rail-*.browser.cjs, testdata/remote-chat-e2e.browser.cjs |
| complexity.reuse_points | confirmed | Read rrow/srow, applyRailRemoteMarks, railRename, #i-robot sprite, gear selectors and existing CSS/browser assertions |
| complexity.side_effect_risk | moderate | Hiding anchors and relocating actions affect focus, inline rename, drag, and hosted context menus |
| risk.correctness | moderate | Flex clipping and container-query thresholds require browser geometry verification |
| risk.fit | moderate | Tight inner-row scope must preserve established outer layout and keyboard behavior |
| risk.test | moderate | Existing CSS contracts and remote binding assertions encode markup being replaced |
| risk.security_or_contract | moderate | Control-gated actions and accessible labels must survive DOM relocation |

## Phases

### Phase 1: Inner `.s1` slot layout, `.remote-dot` badge, and resting/hover right-slot swap
- **Template (`assets/dashboard.tmpl` `define "rrow"`):**
  - Remove `<span class="hosted" ...>` from `rrow` (keep `<span class="hosted">` in `srow` index rows untouched).
  - Wrap the session `.r-config-gear` and `.dracts` inside `<span class="d-rhover">...</span>` as the trailing flex child of `.s1` (after `<a class="drtail">`).
- **JS (`assets/dashboard-rail-popovers.js`, `assets/dashboard-remote-chat.js`, `assets/dashboard-rail.js`) & i18n (`internal/wsi18n/tables/`):**
  - Update `dashboard-rail-popovers.js:1062` hosted-row check from `row.querySelector(".hosted")` to `row.classList.contains("hosted-row") || !!row.querySelector('.drgrip[data-host="1"]')`.
  - Update `dashboard-rail.js:268-280` (`RAIL_FOCUS` / `railRefocus`) and `dashboard-rail-popovers.js:534` (`railPopClose`) to include `".rc-rail-more"` in `RAIL_FOCUS` and transiently toggle `.d-rfocus` on `.rs` around `getClientRects()`/`focus()` when refocusing a control inside `.d-rhover` (so live rail swaps and Escape from row menus retain keyboard focus seamlessly under `:focus-within`).
  - Update `applyRailRemoteMarks()` in `assets/dashboard-remote-chat.js` to guard `if (!hiw) return;` (skipping `.unreg-notif` rows without `.hiw`) and idempotently insert/update/remove `<span class="remote-dot" role="img" title="..." aria-label="..."></span>` inside `.hiw` whenever `binding === "remote_bound"` (for both hosted and non-hosted rows), using a localized `js.remote.rail.bound` key added to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`.
  - Update `railRename()` in `assets/dashboard-rail.js:582` `hide` list to include `row.querySelector(".sbn")` and remove the stale `row.querySelector(".hosted")` lookup.
- **CSS (`assets/dashboard-rail.css`, `assets/dashboard-rail-popovers.css`, `assets/dashboard-rail-leads.css`):**
  - Keep base `.rail .rl` (`padding: 5px 0 5px 5px; margin-left: -5px; overflow: hidden; flex: 0 1 auto; min-width: 0; gap: 5px;`) and `.rail .drtail` (`flex: 1 1 0; min-width: 0; overflow: hidden; gap: 4px; padding: 5px 0;`) rules in `dashboard-rail.css` (preserving `cb43ac046` and `testdata/rail-horizontal-scroll.test.cjs:39-60`).
  - Remove obsolete resting `.drslot` min-width reservations (`44px`, `66px`, `88px`), old `.dracts`/`.drslot` hover/focus/drag/rename rules, and old `.hosted`/`.hiw::after` remote rules from `dashboard-rail.css:232-233, 255-256, 263, 276-281, 285-286, 482-485` (keeping line `284` `.s1:has(.drinp) .drtail { flex: none; }` and line `234` `.rs.rdkid .drslot { visibility: hidden; }`).
  - Leave `dashboard-rail-popovers.css:452-466, 468-469, 480-482` untouched (`frontend-settings.test.js:282-287`); remove only the unpinned session-row gear/dracts rules at `dashboard-rail-popovers.css:471-475, 478-479`.
  - Implement the inner `.s1` flex layout, `:root[data-can-control] .rail .d-rhover .r-config-gear` `(0,5,0)` override, `.d-rhover` / `.drtail > *` resting/hover/focus-within/hold/`.d-rfocus` swap, `:root .rail .rs .s1:has(.drinp) .d-rhover`, and `.remote-dot` styles in `dashboard-rail-leads.css` per `## Visual & Geometry Specification`.
- **Tests updated in Phase 1:** `rail_test.go`, `testdata/rail-horizontal-scroll.test.cjs` (`:has(` count `5 -> 1`), `testdata/remote-chat-e2e.browser.cjs:247,255-257` (remove `use[href="#i-hosted"]` expectation on rail row; assert `.remote-dot` on both hosted and manual `remote_bound` rows, absent on `local_only`), plus `frontend-settings.test.js` verification.

### Result (79bb8062b) - 2026-12-04
- **Landed:** Removed `<span class="hosted">` from `define "rrow"` (preserving `define "srow"`), wrapped session `.r-config-gear` + `.dracts` in `<span class="d-rhover">` trailing `<a class="drtail">`, updated hosted-row detection in `dashboard-rail-popovers.js`, added `".rc-rail-more"` and transient `.d-rfocus` refocus handling in `dashboard-rail.js` / `dashboard-rail-popovers.js`, updated `railRename()` `hide` list, implemented guarded/idempotent `.remote-dot` DOM sync in `dashboard-remote-chat.js` with `js.remote.rail.bound` across all 11 `wsi18n` locale tables, moved inner-`.s1` compact slot/hover-swap and `.remote-dot` CSS into `dashboard-rail-leads.css`, removed obsolete resting `.drslot`/`.dracts`/remote CSS from `dashboard-rail.css` (`39,326 B`, `:has(` = `1`) and unpinned session-row rules from `dashboard-rail-popovers.css` (`40,128 B`, preserving `frontend-settings.test.js:282-287` pins), and updated Phase 1 tests (`rail_test.go`, `rail-horizontal-scroll.test.cjs`, `remote-chat-e2e.browser.cjs`, `rail-row-meta.browser.cjs`, `rail-session-row.browser.cjs`).
- **Verification:** `go test ./internal/wsdashboard -run '^TestRail(Markup|Favorite|Subagent|Rows)'`, `wsi18n` locale/placeholder/duplicate parity across all 11 locales, `node --test` on `rail-horizontal-scroll.test.cjs` + `css-layers.test.cjs` (9/9 pass), Chromium Playwright (`TestRailHoverUpdatesBrowser`, `TestRailRowMetaBrowser`, `TestRailHorizontalScrollBrowser`), and `GOOS=windows go vet ./...` all passed.
- **Decisions:** Kept `TestRemoteChatE2EBrowser` `.remote-dot` assertions updated in place while verifying live Chromium `.remote-dot` geometry/color directly in `TestRailRowMetaBrowser` as well, since `TestRemoteChatE2EBrowser` has a pre-existing unrelated failure at line 205 on `track/v0.55.1`.

### Phase 2: Compact `C1` breathing subscript subagent badge (`×N`) and browser verification
- **Template & CSS (`assets/dashboard.tmpl`, `assets/dashboard-rail.css`, `assets/dashboard-rail-leads.css`):**
  - Move `{{with .Subagents}}<span class="sbn" ...>` out of `.hiw` into `.rl` immediately after `.rid`, adding `data-digits` (`1`/`2`/`3`) and `<span class="d-sbn-sub" aria-hidden="true">×{{.}}</span>` around `{{icon "robot"}}`.
  - Remove the old overlaid `.rail .sbn`, `.rail .hb.sm ~ .sbn`, and `@keyframes rail-blink` rules from `dashboard-rail.css:311-313,354`.
  - Add the `C1` badge CSS (`--sbn-accent`, `--sbn-glow`, `--sbn-num` for Dark & Light themes, compositor-only multi-line `@keyframes sbn-breathe-soft` + static `filter: drop-shadow(0 0 2px var(--sbn-glow))` on `.rail .sbn .i` per `(1979)=A`, `.rail .sbn`, `.d-sbn-sub`, `@container rail-s1 (max-width: 186px)` narrow hover hide, `:root[data-animation-paused] .rail .sbn .i`, `.rail .sbn.rpop-motion-paused .i`, and `@media (prefers-reduced-motion: reduce)`) in `dashboard-rail-leads.css` per `## Visual & Geometry Specification`.
- **Unit & Playwright Browser Verification:**
  - Update `rail_kid_busy_test.go` (`TestRailMarkupAvatarBadges`, `TestRailSubagentIconCSSContract`), `frontend-idle.test.js:87,120-124` (replace `rail-blink 1.4s steps(4) infinite` with `sbn-breathe-soft 2.8s ease-in-out infinite`, add `'sbn-breathe-soft'` to the perpetual keyframe array at line 120, and extend the forbidden-property check at line 123 to `/box-shadow|filter|--[a-z]/`), `testdata/rail-row-meta.browser.cjs`, and `testdata/rail-session-row.browser.cjs` for `5px` `.rl` gap and `C1` `.sbn` placement/text.
  - Extend Playwright rail browser coverage (in `rail-row-meta.browser.cjs` / `rail-horizontal-scroll.browser.cjs` / `rail-session-row.browser.cjs` as appropriate) to assert in both Dark and Light themes across narrow (`200px`) and wide (`260px`/`280px`) rail widths:
    1. Unclipped bounding boxes for `.qdot`, `.hstar`, and `.remote-dot` within `.rl` (and `.s1`).
    2. `28px` single-line row height preservation at rest and on `:hover`/`:focus-within` (zero height shift).
    3. Resting title width gain, resting -> `:hover` / `:focus-within` right-slot swap (`.drtail` stays in flow for full-row clickability while `.drtail > *` hides and `.d-rhover` shows, zero horizontal overflow), keyboard refocus across rail swap / popover Escape, and direct click on `.drtail` without prior hover.
    4. `C1` badge visibility, `×1` / `×3` / `×12` text, non-clipping inside `.rl` right edge, narrow-hover hide (`<= 248px`), popover-open motion pause (`.rpop-motion-paused`), and `animation-name: none` under `prefers-reduced-motion: reduce`.

### Result (af0124bfb) - 2026-12-04
- **Landed:** Relocated `{{with .Subagents}}<span class="sbn" ...>` into `.rl` immediately after `.rid` with `data-digits` (`1`/`2`/`3`) and `<span class="d-sbn-sub" aria-hidden="true">×{{.}}</span>` (`076167d6e`), removed old overlaid `.rail .sbn` / `@keyframes rail-blink` from `dashboard-rail.css` (now `38,662 B`, `:has(` = `1`), added Dark/Light `C1` tokens, multi-line compositor-only `@keyframes sbn-breathe-soft` (`opacity` only + static `filter: drop-shadow` on `.rail .sbn .i`), `@container rail-s1 (max-width: 186px)` narrow-hover hide, pause/reduced-motion rules in `dashboard-rail-leads.css` (`25,866 B`), and updated `rail_kid_busy_test.go`, `frontend-idle.test.js`, `rail_row_meta_browser_test.go`, `rail-row-meta.browser.cjs` (`cb807d767`), `rail-horizontal-scroll.browser.cjs`, and `rail-session-row.browser.cjs`. Fixed `code-review-lite` Important finding in `af0124bfb` by also marking `.rail .sbn .i` directly with `.rpop-motion-paused` in `railPopRootState()` (`dashboard-rail-popovers.js:544`) so popover pause wins against `dashboard-home-rail.css:30-32`'s `< 1600px` `!important` running override, with a `1200px` Home Playwright regression test.
- **Verification:** `GOOS=windows go vet ./...` (pass); `go test -count=1 ./internal/wsdashboard -run '^TestRail(Markup|Favorite|Subagent|Rows)'` (pass); `node --test` on `rail-horizontal-scroll.test.cjs`, `css-layers.test.cjs`, `loaf-hotfix.test.cjs` (12/12 pass) and `frontend-idle.test.js` CSS/idle/motion/has suites (5/5 pass); Chromium Playwright `TestRailRowMetaBrowser`, `TestRailHorizontalScrollBrowser`, `TestRailHoverUpdatesBrowser`, `TestRailKidBusyBrowser` (4/4 pass); visual gate side-by-side comparison of resting + hovered Dark & Light captures at `200px` and `260px` against `fa1af8ba5:ai-docs/assets/mockups/261203/session-rail-compact-layout/index.html` (`match`).
- **Decisions:** Added `.rail .sbn .i` alongside `.rail .sbn` in `railPopRootState()` so animation-owner pausing matches `.rail .rs.attn, .rail .rs.attn .hb` and defeats `dashboard-home-rail.css`'s `< 1600px` running override without changing `dashboard-home-rail.css` or `dashboard.css:325`.

## Verification

- `cd agents-plugin-tool && go test ./internal/wsdashboard/... ./internal/wsi18n/...` (includes `TestCSSClassesDoNotCollideAcrossModules`, `TestRailMarkupAvatarBadges`, `TestRailSubagentIconCSSContract`, `TestRailFavoriteMarkup`, `TestRailRows*`)
- `cd agents-plugin-tool && node --test internal/wsdashboard/testdata/rail-horizontal-scroll.test.cjs internal/wsdashboard/testdata/css-layers.test.cjs internal/wsdashboard/frontend-settings.test.js internal/wsdashboard/frontend-idle.test.js`
- Playwright rail browser tests with `WS_PLAYWRIGHT_MODULE=...`:
  - `cd agents-plugin-tool && go test -v ./internal/wsdashboard -run 'TestRailRowMetaBrowser|TestRailSessionRowBrowser|TestRailHorizontalScrollBrowser|TestRailHoverUpdatesBrowser'`
  - Plus `TestRemoteChatE2EBrowser` (or the remote-chat rail binding browser test) covering `.remote-dot` on hosted and non-hosted `remote_bound` rows
- Visual capture comparison: capture resting and hovered session rail screenshots in both Dark and Light themes (at narrow `200px` and standard `260px`/`280px` widths) and compare side by side against the approved v3 mockup (`ai-docs/assets/mockups/261203/session-rail-compact-layout/index.html` via `git show fa1af8ba5:ai-docs/assets/mockups/261203/session-rail-compact-layout/index.html` when available, and against `## Visual & Geometry Specification`) to verify `C1` subscript proportion, `.remote-dot` placement/halo, resting title gain, and unclipped left/right gutters.
- `cd agents-plugin-tool && GOOS=windows go vet ./...`


## Resolution (2026-12-04)

Implemented Phases 1 and 2 on `impl/track/v0.55.1/canal-truck-slate` (`79bb8062b`..`af0124bfb`): inner `.s1` compact row layout without resting hover reservations or `.hosted` icons, guarded/idempotent `.remote-dot` badge with `js.remote.rail.bound` across all 11 locales, resting-to-hover/focus right-slot swap preserving `<a class="drtail">` clickability and `.d-rfocus` focus handoff, inline `C1` breathing subscript subagent badge (`×N`) with compositor-only `sbn-breathe-soft` keyframes and narrow-width container hide, Home `<1600px` popover-pause fix from `code-review-lite`, Go/Node/Chromium Playwright verification, and Dark/Light `200px`/`260px` visual-gate match against the v3 mockup.

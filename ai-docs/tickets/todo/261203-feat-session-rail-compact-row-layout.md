---
title: "세션 레일 1줄 행 안쪽(.s1) 공간 배정·호버 액션 전환 및 컴팩트 아래첨자 서브에이전트 뱃지(C1)"
created: 2026-12-03
---

## Summary

Refine the inner `.s1` row slot allocation and resting/hover transition inside the dashboard's existing compact single-line session rail (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css` and rail row rendering JS/templates) so that:
1. Resting rows maximize title readability by showing only the harness icon (`.hiw` with its existing `.qdot`/`.hstar` + a new bottom-right green `.remote-dot` for `remote_bound` sessions), the session title, and a compact breathing subscript subagent badge (`C1`: robot icon + tucked `×N` subscript) when subagents are active — hiding the normal hosted glyph and inline action icons while resting.
2. Hovering a row smoothly swaps only the right-hand slot to reveal compact row actions (e.g., rename/pin/archive/close) without shifting row height, clipping left-edge badges, or altering outer rail/scroll container geometry.

Reference mockup (committed on `develop @ fa1af8ba5`): `ai-docs/assets/mockups/261203/session-rail-compact-layout/index.html` (see concept `C1` and the `Before` vs `After` comparison).

## Background

The session rail already uses a compact 28px single-line row and already includes the `cb43ac046` left-gutter fix preventing `.qdot`/`.hstar` clipping. However, inside `.s1`, always-visible status/action icons and wide subagent indicators crowd the session title at standard rail widths (`196px`–`240px`), and `remote_bound` sessions previously competed for inline horizontal space. Through three mockup iterations (`v1`–`v3`), the owner finalized the inner-`.s1` layout, `remote_bound` dot placement, and compact `C1` breathing subscript subagent badge.

## Decisions

- **(1938)=a, (1939)=a, (1940)=a (Owner, policy):** Maximize title width in resting state inside the single-line session row; show row actions cleanly on hover/focus-within via right-slot swap (no row-height shift, no outer rail chrome restructuring); keep keyboard focus-within accessibility intact.
- **(1944)=a (Owner, policy):** Represent `remote_bound` sessions with a compact `7px` green indicator dot (`#56d364` with `1.5px` `--rs-ground` knockout ring) at the bottom-right corner of the harness icon (`.hiw`), matching the `.qdot`/`.hstar` overlay grammar, and omit the regular hosted icon on standard hosted rows.
- **(1943)=a (Owner, policy):** Use concept **`C1` (Subscript Robot `×N` + gentle `breathe` pulse)** for active subagent count: a crisp compact robot silhouette with a soft `breathe` opacity/glow animation (respecting `prefers-reduced-motion: reduce`) and a tightly tucked bottom-right tabular `×N` subscript inside a self-contained compact width (~`19px`–`22px`) so two-digit counts (`×12`) never clip at the right edge of `.rl`.
- **(1945)=ok (Owner, check — strict scope boundary):** Restrict implementation strictly to the **inner `.s1` slot allocation, resting/hover right-slot swap, `.remote-dot` overlay, and `C1` subagent badge**. Do NOT regress the existing 28px single-line height or the `cb43ac046` unclipped `.qdot`/`.hstar` gutter padding on `.rl`/`.s1`, and do NOT restructure outer rail containers, group headers, or popovers.
- **Compatibility tier (T0 — transparent):** Pure dashboard frontend CSS/DOM presentation polish; zero changes to MCP tools, `/mcp` hello, API schemas, or on-disk storage.

## Constraints

- **Strict inner-`.s1` scope (`(1945)=ok`):** Touch only inner row slot layout/CSS/rendering for `.s1`, `.hiw` (`.remote-dot`), resting/hover right-slot transition, and the `C1` subagent badge. Preserve `cb43ac046` left-gutter overhang clearance so `.qdot`, `.hstar`, and `.remote-dot` are never clipped at any rail width (`196px`–`280px`).
- **Dark & Light theme parity:** Follow `ai-docs/manuals/dashboard-style.md` semantic tokens (no hardcoded dark-only ink that breaks light mode; knockout halos use the row/rail surface background token).
- **Accessibility & reduced motion:** Hover-revealed actions must also appear on `:focus-within` for keyboard users; `C1` `breathe` keyframes must disable smoothly under `@media (prefers-reduced-motion: reduce)`.
- **No CSS class collisions:** Verify `TestCSSClassesDoNotCollideAcrossModules` and all `wsdashboard` Go/JS/Playwright rail tests pass.
- **Reference mockup parity:** Match the visual geometry and behavior of concept `C1` in `ai-docs/assets/mockups/261203/session-rail-compact-layout/index.html` (on `develop`, inspect exact rules if present or port the `C1` geometry cleanly). Note: on `track/v0.55.1`, verify whether `ai-docs/assets/mockups/261203/session-rail-compact-layout/index.html` exists in the checkout or inspect via `develop`/git if branched earlier, and copy all concrete CSS dimensions/tokens directly into the ticket's implementation notes so workers have self-contained specs.

## Phases

### Phase 1: Inner `.s1` slot layout, `.remote-dot` badge, and resting/hover right-slot swap
- Audit current session rail row markup and CSS (`dashboard-rail.css`, rail rendering JS/TS) and preserve existing 28px single-line height and `cb43ac046` `.rl`/`.s1` gutter padding.
- Remove the always-visible normal hosted icon on standard hosted rows and render `.remote-dot` (`7px`, green accent with `1.5px` surface knockout halo) at the bottom-right corner of `.hiw` for `remote_bound` sessions with tooltip/title.
- Allocate inner `.s1` flex space so the title expands cleanly at rest and right-slot actions appear cleanly on `:hover` / `:focus-within` without shifting row height or causing horizontal overflow.

### Phase 2: Compact `C1` breathing subscript subagent badge (`×N`) and browser verification
- Implement the `C1` subagent badge (compact robot icon + gentle `breathe` animation + tightly tucked bottom-right tabular `×N` subscript within a self-contained width box so `×1`, `×3`, and `×12` never clip on the right edge of `.rl`, and `prefers-reduced-motion: reduce` disables animation).
- Ensure dark and light theme legibility (`dashboard-style.md` tokens).
- Add/update Go and Playwright browser tests verifying: unclipped `.qdot`/`.hstar`/`.remote-dot` bounding boxes inside `.rl`, single-line 28px height preservation, resting vs `:hover`/`:focus-within` action swap, `C1` badge visibility and non-clipping for `N=1`, `N=3`, and `N=12` across narrow (`200px`) and wide (`260px`) rail widths, and `TestCSSClassesDoNotCollideAcrossModules`.

## Verification

- `go test ./internal/wsdashboard/... ./internal/wsi18n/...`
- Relevant Playwright session rail browser test(s) (`WS_PLAYWRIGHT_MODULE=...`) asserting zero clipping on `.qdot`/`.hstar`/`.remote-dot`/`C1` badge, 28px row height, and hover/focus-within action swap.
- `GOOS=windows go vet ./...`

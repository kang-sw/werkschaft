# Delegate Plan: Fix Session Rail `.ebn` Badge Icon, Tone, and `.sbn`-Matching Subscript Geometry

## Problem (Owner Live Screenshot)
Inspect the live screenshot at `/Users/kang-sw/.cache/ws@kang-sw-devenv/dashboard/sessions/retreadsnortangrilyrevisable/inbox/attachments/5213298ff4ceb68d-1.png`.
Compared to `.sbn` (the crisp cyan glowing robot icon with a tiny white `×3` subscript tucked at its bottom-right corner), the newly landed `.ebn` (`7459d03fb`) is visually broken:
1. It renders a browser/window icon (3 top-left dots in a box) instead of a **terminal prompt (`>_`) icon**.
2. Its icon color/tone is plain gray/white instead of matching `.sbn`'s tinted glowing icon aesthetic.
3. Its `×1` label is stacked vertically below the icon in large text instead of being a tiny bottom-right subscript tucked onto the icon, blowing out the rail row height and colliding with the row's blue selection outline.
4. Two non-blocking review minors from `6fe3df1e-01-findings.md` should also be fixed in the same patch:
   - Move `.ebn` hover-hide at `dashboard-rail-leads.css:520-521` inside `@container rail-s1 (max-width: 186px)` to match `.sbn` 1:1.
   - Avoid double-counting listed descendants (`list_in_index: true`) in `wtRollup` when already counted in their ancestor lead's recursive subtree count.

## Scope & Implementation Details
1. **Read required manuals & inspect `.sbn` vs `.ebn`:**
   - Read `ai-docs/manuals/dashboard-style.md` and `ai-docs/manuals/testing.md`.
   - Run `git show 7459d03fb --stat` and inspect EVERY rule, template, and JS builder for `.sbn` and `.ebn` across `agents-plugin-tool/internal/wsdashboard/` (`dashboard.tmpl`, `dashboard-rail.css`, `dashboard-rail-leads.css`, `dashboard-rail-popovers.css`, `dashboard-rail.js`, `rail_render.go`, and SVG sprite definitions).
2. **Match `.sbn` geometry, subscript, and tone 1:1:**
   - **Markup:** Ensure `.ebn` uses the EXACT same DOM structure as `.sbn` (icon `<svg>` + subscript count `<span>` / class matching `.sbn`'s subscript positioning, NOT bare text stacked in a flex-column or wrapping block).
   - **Icon (`>_` terminal):** Replace the browser-window SVG with a crisp terminal prompt icon (`>_` inside a rounded terminal box, or clean Lucide-style terminal prompt `>_` matching `.sbn`'s robot `viewBox`, dimensions, and `stroke-width` so it reads unmistakably as a terminal at 14–16px). Add a dedicated SVG sprite symbol (e.g., `#i-rail-exec` or `#i-term-prompt`) rather than mutating a shared browser-window icon used elsewhere.
   - **Color & Glow Tone:** Match `.sbn`'s visual language (soft tinted stroke + subtle drop-shadow glow in warm amber/gold complementing `.sbn`'s cyan-teal glow, in both dark and light themes) + exact same tiny bold crisp subscript `×M` with the same dark text-shadow/halo tucked into the bottom-right corner.
   - **Inline Baseline & Row Height:** `.ebn` must sit inline right next to `.sbn` with identical width/height/alignment (`flex-shrink: 0`, `white-space: nowrap`), ZERO vertical stacking, and ZERO increase in rail row height (including in active/focused row outline and collapsed worktree rollup rows).
3. **Fix review minors:**
   - Put `.ebn` hover-hide inside `@container rail-s1 (max-width: 186px)` alongside `.sbn`.
   - Guard `wtRollup` against double-counting listed descendants (`list_in_index: true`) already aggregated into an ancestor lead's recursive `exec_count`.
4. **Tests & Visual Geometry Verification (Mandatory):**
   - Run `node build.mjs --install` inside `agents-plugin-tool/frontend/` first (do NOT stage generated assets).
   - Add/extend a Chromium browser test rendering a rail row with BOTH `.sbn` (`×3`) and `.ebn` (`×1`) in dark and light themes, asserting computed DOM geometry & styles:
     - `Math.abs(ebnRect.height - sbnRect.height) <= 2` and `ebnRect.height <= 24`
     - `Math.abs(ebnRect.top - sbnRect.top) <= 2`
     - `.ebn` subscript `fontSize` equals `.sbn` subscript `fontSize`, and subscript bottom-right sits tucked onto the icon (its `top` is within the icon's vertical span, NOT stacked below `svgRect.bottom`!)
     - Rail row height with both `.sbn` + `.ebn` equals rail row height with `.sbn` alone (`<= 1px` delta).
     - `.ebn` SVG does NOT reference the browser-window icon and renders the terminal prompt paths.
   - Run `go test ./internal/wsdashboard -run 'Test.*Rail|Test.*Hover|Test.*Exec' -count=1`, `go test ./internal/wsi18n/... -count=1`, JS `frontend-rail-layout` tests, and `git diff --check`.
5. **Commit:**
   - Commit explicitly modified files cleanly via `ws/git.commit` on `impl/develop/fix-rail-ebn-badge-style-and-icon` with `## AI Context`.
   - Keep working tree clean (no generated assets staged). Do NOT push or merge.

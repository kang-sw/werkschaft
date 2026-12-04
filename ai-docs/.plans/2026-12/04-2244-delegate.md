# Delegate Plan: 7-Bucket Segmented Context Progress Bar + Outer Neon Threshold Glow

## Goal
Upgrade the live conversation context progress bar above the composer (`dashboard.tmpl:416-419`, `pageview_band.go`, `pageview_ctxbreakdown.go`, `dashboard-conv-trace.css`, `dashboard-ctx-breakdown.css`):
1. Render the center progress bar's filled region as **7-bucket color segments** (`ws`, `file`, `exec`, `agent`, `mailbox`, `other`, `Base`) matching the 7-bucket breakdown popover colors 1:1.
2. When crossing warning / hot / critical thresholds (`warn`, `d-hot`, `crit`):
   - Apply the warning/hot/critical color (yellow/amber, orange/hot, red) to **BOTH the left percentage AND the right token numbers** (normal state keeps the right numbers muted `--wb-muted-fg`).
   - Keep the **center progress bar's 7-bucket color segmentation intact** (do NOT overwrite the fill with solid yellow/red).
   - Express the warning/hot/critical state on the progress bar via a crisp **outer neon glow** around the bar track (amber / orange-hot / red neon halo, clean in both dark and light themes).

## Scope & Implementation Details
1. **Read required manuals & inspect current files:**
   - Read `ai-docs/manuals/dashboard-style.md` and `ai-docs/manuals/testing.md`.
   - Inspect:
     - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` (lines 410–425)
     - `agents-plugin-tool/internal/wsdashboard/pageview_band.go` (lines 41–84, 148–259)
     - `agents-plugin-tool/internal/wsdashboard/pageview_ctxbreakdown.go` (lines 14–74, 186–273)
     - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conv-trace.css` (lines 70–110)
     - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-ctx-breakdown.css` (lines 1–60)
     - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact-composer.js` (lines 446–509 — ensure compact ring mirror stays intact)
2. **Server-side 7-bucket segment model (`pageview_band.go` / `pageview_ctxbreakdown.go` / `dashboard.tmpl`):**
   - Reuse the already-computed 7-bucket breakdown attached to the context snapshot (`pageview_ctxbreakdown.go:256-273`), using the exact same bucket order and keys (`ws`, `file`, `exec`, `agent`, `mailbox`, `other`, `Base`; omit 0-token buckets).
   - Inside the filled bar wrapper (whose width is `ContextPct%` of the track, with `border-radius` + `overflow: hidden` + `display: flex`), render one `<span class="... seg-<key>" style="flex: <weight> 0 0%" ...>` (or percentage width summing to 100% of the filled bar) per non-zero bucket.
   - Ensure the filled bar's total width still equals `ContextPct%` accurately and rounds smoothly at outer corners via the wrapper.
   - When breakdown data is absent/empty (e.g., fresh session or non-breakdown harness), render the normal single accent fill (`var(--wb-primary)`) as a clean fallback so the bar is never empty when `ContextPct > 0`.
   - Keep threshold tick marks (`||`, `|`, `|`) visually legible over/above the segmented fill (`z-index` / contrast).
3. **CSS Color Tokens & Outer Neon Glow (`dashboard-ctx-breakdown.css` + `dashboard-conv-trace.css`):**
   - Share/reuse the exact 7 bucket color tokens from `dashboard-ctx-breakdown.css:7-14` (`ws`, `file`, `exec`, `agent`, `mailbox`, `other`, `Base`) so the bar segments and the click popover donut/legend match 100% in both dark and light themes (define the `--cbd-*` variables at `:root` or shared scope if currently scoped only inside the popover).
   - **Threshold text colors:**
     - Left percentage: keeps threshold color (`--wb-warn` / `--wb-hot` / `--wb-fail`) as before.
     - Right token/cache numbers: in normal state keep `var(--wb-muted-fg)`; in `warn` / `d-hot` / `crit` states switch to `var(--c)` (yellow/amber, orange/hot, red) so both left percentage and right numbers carry the threshold signal!
   - **Center progress bar threshold neon glow:**
     - Remove/override the old solid-fill threshold override on the segmented bar so the 7 bucket colors ALWAYS stay visible across all states (`normal`, `warn`, `d-hot`, `crit`).
     - Apply a crisp multi-layered outer neon glow to the bar track on `warn` / `d-hot` / `crit`: e.g. crisp colored hairline ring + soft outer `box-shadow` glow using `color-mix(in srgb, var(--c) ..., transparent)` (clearly visible neon halo in dark mode, refined crisp glow without muddiness in light mode; static glow, no distracting blink; ensure no horizontal/vertical clipping by parent `overflow`!).
   - Keep CSS class names collision-free (remember `wsdashboard` CSS collision guard test).
4. **Tests & Verification:**
   - Run `node build.mjs --install` inside `agents-plugin-tool/frontend/` before running Go Chromium browser tests (never stage generated assets).
   - Update/add Go unit tests (`pageview_band_test.go`, `pageview_ctxbreakdown_test.go`) asserting segmented bar HTML rendering, proportional segment weights, omission of zero buckets, and single-fill fallback when breakdown is absent.
   - Extend Chromium browser tests (`composer_controls_browser_test.go` / `ctx_breakdown_browser_test.go` / `compact_composer_browser_test.go`) verifying in dark & light themes:
     - Segmented bar renders distinct 7-bucket colors matching the popover tokens.
     - Under `warn` / `d-hot` / `crit`, the segmented fills retain their individual bucket colors (NOT overwritten to solid warning/critical color), the bar track has an outer neon `box-shadow` glow, and BOTH left percentage and right token numbers reflect the threshold color.
     - Compact composer ring mirror continues passing.
     - No new CSS class collisions.
   - Run `go test ./internal/wsdashboard -run 'TestBandContextStates|TestCtxBreakdown|TestComposerControls|TestCompactComposer' -count=1` and `git diff --check`.
5. **Commit:**
   - Commit explicitly modified files cleanly via `ws/git.commit` on `impl/develop/feat-convo-context-bar-7bucket-neon` with clear `## AI Context`.
   - Leave working tree clean (no generated assets staged). Do NOT push or merge.

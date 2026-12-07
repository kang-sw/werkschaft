---
title: 에이전트 카드 작업 중 스피너 링·내부 점 정렬 오차 수정
completed: 2026-12-07
---

# Fix Agent Card Spinning Status Dot Alignment

## Background

On Overview / topic-card active agent ribbons (for example, running / "사고 중"), the purple inner dot inside the rotating segmented spinner ring appears subtly offset toward the bottom-right instead of centered.

### Source Locations

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview-agents.css#L58-L66`:
  - `.d-ov-status-dot` is `8px × 8px` (`border-radius: 50%`, radius `4.0px`).
  - `.d-ov-status-dot[data-tone="running"]` sets the purple inner dot (`light-dark(#6a4fc4, #a78bfa)`).
  - `.d-ov-status-dot[data-spinning="true"]::after` uses `position: absolute; inset: -3px;` (`14px × 14px`) with `-webkit-mask` / `mask: var(--ws-spin-ring-mask) center / contain no-repeat` and `animation: ws-step-rot var(--T6) steps(6, end) infinite;`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview-agents.css#L44-L46`: `.d-ov-ribbon-line` (`display: flex; align-items: center; gap: 6px;`), `.d-ov-role` (`height: 17px`, odd), `.d-ov-name` (`12.5px`, `line-height: 1.3` -> `16.25px`).
- `agents-plugin-tool/internal/wswhiteboard/assets/page.css#L17` & `#L465`: `--ws-spin-ring-mask` (`viewBox="0 0 24 24"`, 6 arc `<path>`s with `r="9"`, `stroke-width="3.4"`, centered at `(12, 12)`) and `@keyframes ws-step-rot { to { transform: rotate(360deg); } }`.
- `agents-plugin-tool/frontend/src/overview-agents.ts#L220-L226`, `#L103-L111`, `#L288-L312`: `dot(item)` builds `<span class="d-ov-status-dot">`, shared across all 5 Overview-Agents surfaces (active ribbons, child chips, ended strip, ended popover, detail popover).
- Registered in `agents-plugin-tool/internal/wsdashboard/pages.go#L285`.

### Root Cause

1. **Tight geometric clearance:** Scaling `--ws-spin-ring-mask` (`r=9`, `stroke-width=3.4` in `24×24`) into `14px × 14px` yields a ring inner radius of `(9 - 1.7) × (14 / 24) = 4.258px`. Against the `4.0px` dot radius, radial clearance is only **`0.258px`**.
2. **Sub-pixel compositing split:** In `.d-ov-ribbon-line` (`align-items: center` against `17px` odd `.d-ov-role`), the `8px` dot lands at `y = 4.5px` (a `0.5px` sub-pixel offset). The static dot background snaps on the main layer while `::after` is promoted to a separate GPU composited layer by `animation: ws-step-rot`. At `1.0x` and fractional Windows DPI (`1.25x`/`1.5x`, where `inset: -3px` becomes `-3.75px` and rounds asymmetrically), the `0.5px` layer/grid snap exceeds the `0.258px` gap and visibly crowds one side of the ring.

## Decisions

- **Compatibility Tier:** `T0` — purely visual CSS adjustment; no cross-version protocol, store, or API surface is affected.
- **Preserve layout and outer ring footprints:** Shrink the spinning inner dot to `6px × 6px` with `margin: 1px` (preserving the exact `8px × 8px` flex footprint for zero layout shift on idle↔running transitions, and increasing radial clearance from `0.258px` to `1.258px`) and expand `::after` to `inset: -4px` (preserving the exact `14px × 14px` outer ring footprint while mapping `-4px` to exact integer device pixels at `1.0x`, `1.25x`, `1.5x`, and `2.0x` DPI).
- **Avoid `transform: translate(-50%, -50%)` on `::after`:** `ws-step-rot` animates `transform: rotate(360deg)` on `::after` and would overwrite a centering translation.
- **Shared compositing origin:** Promote `.d-ov-status-dot[data-spinning="true"]` only (for example, `transform: translateZ(0)`, or an equivalent verified fix) so dot and ring share the same sub-pixel origin while idle dots incur zero GPU layers.

## Constraints

- Follow `ai-docs/manuals/dashboard-style.md` (introduce no borders, box-shadows, or light backgrounds).
- Follow `ai-docs/manuals/shipped-surface-boundary.md`.
- Preserve all existing pause and reduced-motion rules (`dashboard-overview-agents.css#L128-L136`, `dashboard-motion.css#L71`).

## Phases

### Phase 1: Center spinning status dot inside ring with adequate radial clearance

1. Inspect `--ws-spin-ring-mask` (`agents-plugin-tool/internal/wswhiteboard/assets/page.css#L17`) to confirm its 6 arc `<path>` endpoints are mathematically symmetric around `(12, 12)`. Fix any off-center arc coordinate if found; otherwise leave `page.css` untouched.
2. Update `.d-ov-status-dot[data-spinning="true"]` and `.d-ov-status-dot[data-spinning="true"]::after` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview-agents.css` (without `transform: translate(-50%, -50%)` on `::after`):
   - On `.d-ov-status-dot[data-spinning="true"]`: set `width: 6px; height: 6px; margin: 1px;` and keep dot and ring on the same sub-pixel origin (e.g., `transform: translateZ(0)` on `[data-spinning="true"]` only, or equivalent verified fix).
   - On `.d-ov-status-dot[data-spinning="true"]::after`: set `inset: -4px;`.
   - Preserve existing pause/reduced-motion rules (`dashboard-overview-agents.css#L128-L136`, `dashboard-motion.css#L71`).

### Result (f56ae6ccb) - 2026-12-07

Merged to develop in f56ae6ccb873c017568fca9d369e91e9e7e5f99a. The spinner alignment fix passed code-review-lite (d11cf7ac-01-findings.md) and w5090 Chromium DPR 1/1.25 pixel-alignment verification, as recorded in the resolution below.

## Verification

- Run targeted `w5090` checks on `internal/wsdashboard`, including CSS collision/lint tests.
- Run a Chromium bounding-box / visual symmetry check of `.d-ov-status-dot[data-spinning="true"]` vs `::after` center at `1.0x` and `1.25x` `deviceScaleFactor`, confirming `|dx| <= 0.5px`, `|dy| <= 0.5px`, and uniform radial clearance.


## Resolution (2026-12-07)

Merged to develop at f56ae6ccb873c017568fca9d369e91e9e7e5f99a after code-review-lite clean (d11cf7ac-01-findings.md) and w5090 Chromium DPR 1/1.25 pixel-alignment verification.

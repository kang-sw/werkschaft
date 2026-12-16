---
title: "컴팩트 입력창 전송 버튼 세로 확장과 상태 칩·첨부 레이아웃 수정"
---

# Restore compact composer send-button span and layout

## Background

Themed Messenger compact composers leave a short send button at the bottom of a growing input row. The temporary multiline revert badge then follows the full-height wrapper instead of the visible button corner. Top-edge status chips intrude into the input area, secondary compact textareas can remain one line tall, and attachment previews auto-place after the footer.

### Source evidence and reproduction

Paths below are relative to `agents-plugin-tool/internal/wsdashboard/`; line numbers are evidence, not edit targets. Locate rules by the quoted selectors/functions.

- `assets/dashboard-compact-themes.css:453-457` sets butter `.composer .csend` to `align-self: flex-end; height: 32px`. The skyline/forest shared rule at `:487-495` sets the same alignment with 34px height and 50% radius; mint at `:525-530` uses 32px and 50%; channel at `:648-652` uses 32px. Hold-state color, background, ring, and pseudo-element overrides at `:660-700` must survive.
- `assets/dashboard-composer-input.css:1`, `:57`, and `:63-64` establish stretched `.crow`, `.cacts`, and relative `.csend-wrap`. The multiline presentation at `:118-126` places the sibling `.csend-revert` absolutely at `top: -5px; right: -5px`. Fixed themed button height breaks visible-button/wrapper corner parity.
- `assets/dashboard-compact-composer.css:25` and `:124` use `padding: 9px 9px 7px`; the badge rails sit at `top: 0` (`:37`, `:144`). The secondary rail translates upward by 50%, leaving half a 24px badge below the card edge. Theme card shorthand overrides also exist in `assets/dashboard-compact-themes.css` (skyline/forest `:466`, mint `:513`, channel `:632`); inspect cascade effectiveness when enforcing top clearance.
- The real compact card declares only `"row row" "foot ctx"` at `assets/dashboard-compact-composer.css:130-136`. Its `.cimgs` / `.cchips` receive `grid-column: 1 / -1` without an explicit row, allowing implicit placement below the named footer row.
- `assets/dashboard-compact-composer.js:252-255` creates a `textarea.cc-input` with `rows = 1`. Its `inst.grow` helper at `:456-462` clamps plain textareas to 30..88px, but the component does not itself wire that helper to input events. `assets/dashboard-compact-composer.css:46-47` supplies min/max heights and hidden vertical overflow for the plain textarea, without `field-sizing: content`.
- The exact modern-browser sizing gap is `assets/ws-input.js:466-478`: `syncGrow()` returns when CSS supports `field-sizing: content`, assuming CSS handles growth. However, `assets/dashboard-composer-input.css:22` applies that property only to `#ctext`, not `.cc-input`. Thus the plain secondary textarea retains its intrinsic one-row (30px) height. This is not a literal fixed `height: 30px` declaration. `assets/dashboard-composer-input.js:12,32-34` similarly branches on support for the main composer; its contenteditable path deliberately relies on natural CSS sizing.
- `assets/dashboard-tracker-support.js:121-130,144-179,194-198` constructs the shared card and attaches `WsInput` with `autoGrow: true`; its fallback sizing is used only without `WsInput`. The checkout's production `WsCompactComposer.create` caller search identifies tracker support; the owner also includes the command-modal secondary compact surface in acceptance. Exercise its actual rendered input path rather than inventing a second constructor caller.
- `testdata/composer-attach.browser.cjs:6-35` already covers compact default and all five themes in dark/light modes, but `:26` asserts only send containment in the row. It never enters multiline text, compares equal heights, shows the revert badge/status chips, mounts secondary inputs, or populates preview rows.

Reproduce with multiline text in compact Messenger under butter and skyline or mint, enable temporary multiline mode and visible status chips, then attach image and chip previews. Separately enter multiline text into secondary compact inputs (command modal and tracker support), including the plain-textarea path on a browser supporting field-sizing.

## Decisions

- **(5030)=a — Owner confirmed:** Restore themed compact send-button vertical span parity by removing fixed 32–34px height and `align-self: flex-end` from butter, skyline, forest, mint, and channel. `#csend` / `.csend` must stretch to the full `.crow` textarea height like default compact and regular chat, restoring `#csend-revert` (`×`) to the button's top-right corner. Replace 50% radii in skyline, forest, and mint with fixed pill/capsule radii (for example 17px / 16px) so taller buttons do not become pinched ovals. Preserve colors, widths, and all hold-to-send color/shadow overrides.
  Increase top padding from 9px to 13px on both the compact iframe composer card and secondary `.ccomp` card, ensuring effective themed cascade clearance for the 24px top-edge rail's 12px lower intrusion. Fix the sibling secondary compact-composer 30px one-line lock and explicit attachment-preview placement above input/footer in this same surface. Keep compact textarea `max-height: 88px` unchanged.
  **Rejected alternatives:** (5030)b, raising the compact textarea maximum to 140px; (5030)c, deferring the secondary height-lock and attachment-placement fixes into another ticket.

## Constraints

- Read `ai-docs/manuals/dashboard-style.md`, `frontend-authoring.md`, `live-ui-workflow.md`, and `testing.md` before implementation. Follow tonal surfaces, scoped theme rules, scheduler read/compute/write ordering, lifecycle cleanup, and unified test waits. Do not add a per-keystroke reset/read layout-thrashing workaround or arbitrary sleeps/timeouts.
- Retain send/hold/revert interactions, draft and IME behavior, attachment controls, and 88px compact bounds. Fix both plain textarea and contenteditable paths as applicable; do not migrate existing classic scripts incidentally.
- Use runtime-discovered execution profiles (`ws/config.get(key: "exec.lock_profiles")`) for build/test offload, or local `ws/exec.locked` when none is configured. Keep tracked guidance host-neutral.
- This ticket authorizes UI layout repair only; no protocol, persistent data, or cross-version schema changes are required.

## Phases

### Phase 1: Repair compact span, clearance, growth, and preview placement

Implement the complete (5030)=a behavior as one reviewable UI slice, including all five themes and both compact card variants. Explicitly place visible `.cimgs` and `.cchips` in the intended preview slot above the input/footer, including when both appear together; absent previews must not leave empty rows. Ensure secondary multiline input grows past 30px and remains bounded at 88px. Check the actual command-modal input and tracker support integration.

Extend the existing geometry regression or add a focused sibling browser fixture with self-contained setup and condition-based waits:

1. Under compact butter and at least one circular-style theme (skyline or mint), enter enough text to grow multiple lines. Compare `.csend` height and top/bottom to `.crow` within a documented subpixel tolerance (for example 1px); mere containment is insufficient. Cover all five themes and default compact as regression controls in dark/light modes.
2. Show temporary multiline mode and `.csend-revert`; assert the badge remains at the visible send button's top-right corner with the existing -5px offsets, and verify revert still works.
3. Display 24px status chips and assert their rectangles do not overlap textarea or send button at one-line and multiline sizes. Verify effective 13px top padding under theme overrides and both card variants.
4. Exercise secondary `.ccomp` multiline text beyond 30px on the CSS-supported plain-textarea path and applicable contenteditable path, including command-modal and tracker support entry points. Assert the 88px cap and usable overflow behavior.
5. Populate image previews, chips, and both together; assert previews precede input/footer geometrically, do not overlap either, and removal restores the empty layout. Preserve footer attachment adjacency and context-ring containment.
6. Verify original button widths/colors, fixed capsule radii, and active/armed hold cues remain correct after growth. Include a regular-chat control to catch shared-selector regressions.

Verification from `agents-plugin-tool/`: frontend build (`node frontend/build.mjs --install`), `npm run --prefix frontend verify`, package asset generation/check (`python3 scripts/generate-package-assets.py` then `--check`), and focused affected unit/VM checks. The frontend verify command includes the static frontend contract and JS wait ratchet; avoid redundant full-package reruns. This ticket explicitly opts into a targeted `-tags browser -run <specific>` geometry bug regression; select the exact existing/new wrapper after inspecting its registration. Run no unfiltered dashboard/whiteboard browser sweep and leave CI shard contracts unchanged.

Perform a live-source visual peek/look using the live UI manual (prepare/build first and honor its swap approval gate), compare single/multiline states across the named themes, and record numeric geometry evidence, commands, skips, warning totals, and omitted broad suites in the implementation Result. No application change or implementation test execution is part of this drafting task.

---
title: "컴팩트 입력창 전송 버튼 세로 확장과 상태 칩·첨부 레이아웃 수정"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9b8c4de0179f5053
sage-review-completeness-reviewed: 9b8c4de0179f5053
completed: 2026-12-16
---

# Restore compact composer send-button span and layout

## Background

Themed Messenger compact composers leave a short send button at the bottom of a growing input row. The temporary multiline revert badge then follows the full-height wrapper instead of the visible button corner. Top-edge status chips intrude into the input area, secondary compact textareas can remain one line tall, and attachment previews auto-place after the footer.

### Source evidence and reproduction

Paths below are relative to `agents-plugin-tool/internal/wsdashboard/`; line numbers are evidence, not edit targets. Locate rules by the quoted selectors/functions.

- `assets/dashboard-compact-themes.css:453-457` sets butter `.composer .csend` to `align-self: flex-end; height: 32px`. The skyline/forest shared rule at `:487-495` sets the same alignment with 34px height and 50% radius; mint at `:525-530` uses 32px and 50%; channel at `:648-652` uses 32px. Hold-state color, background, ring, and pseudo-element overrides at `:660-700` must survive.
- `assets/dashboard-composer-input.css:1`, `:57`, and `:63-64` establish stretched `.crow`, `.cacts`, and relative `.csend-wrap`. The multiline presentation at `:118-126` places the sibling `.csend-revert` absolutely at `top: -5px; right: -5px`. Fixed themed button height breaks visible-button/wrapper corner parity.
- `assets/dashboard-compact-composer.css:25` and `:124` use `padding: 9px 9px 7px`; the badge rails sit at `top: 0` (`:37`, `:144`). The secondary rail translates upward by 50%, leaving half a 24px badge below the card edge. Theme card shorthand overrides also exist in `assets/dashboard-compact-themes.css` (skyline/forest `:466`, mint `:514`, channel `:632`); inspect cascade effectiveness when enforcing top clearance.
- The real compact card declares only `"row row" "foot ctx"` at `assets/dashboard-compact-composer.css:130-136`. Its `.cimgs` / `.cchips` receive `grid-column: 1 / -1` without an explicit row, allowing implicit placement below the named footer row.
- `assets/dashboard-compact-composer.js:252-255` creates a `textarea.cc-input` with `rows = 1`. Its `inst.grow` helper at `:456-462` clamps plain textareas to 30..88px, but the component does not itself wire that helper to input events. `assets/dashboard-compact-composer.css:46-47` supplies min/max heights and hidden vertical overflow for the plain textarea, without `field-sizing: content`.
- The exact modern-browser sizing gap is `assets/ws-input.js:466-478`: `syncGrow()` returns when CSS supports `field-sizing: content`, assuming CSS handles growth. However, `assets/dashboard-composer-input.css:22` applies that property only to `#ctext`, not `.cc-input`. Thus the plain secondary textarea retains its intrinsic one-row (30px) height. This is not a literal fixed `height: 30px` declaration. `assets/dashboard-composer-input.js:12,32-34` similarly branches on support for the main composer; its contenteditable path deliberately relies on natural CSS sizing.
- `assets/dashboard-tracker-support.js:121-130,144-179,194-198` constructs the shared card and attaches `WsInput` with `autoGrow: true`; its fallback sizing is used only without `WsInput`. The classic-JavaScript caller is tracker support, but the TypeScript command modal is another production caller: `agents-plugin-tool/frontend/src/command-modal.ts#L1191-L1210` creates the shared composer and appends it to the modal slot (`frontend/src/lib/command-modal-render.ts#L136-L143` creates that slot). `frontend/src/command-modal.ts#L1253-L1271` attaches `WsInput` to `composer.ta`, disabling markdown, mentions, topics, and slash while inheriting capsules and autoGrow defaults (`assets/ws-input.js#L238-L250`). When `WsCapsules` is available, `assets/ws-input.js#L349-L352` attaches it; `assets/capsules.js#L395-L400` and `#L1022` create the contenteditable `.wsc-editor` and hide the backing textarea through `.wsc-backing` (`assets/dashboard-composer-input.css#L2`). Thus markdown being disabled does not establish a plain-textarea path: normal command-modal and tracker-support mounting can both use the CSS-sized contenteditable editor. The CSS-supported plain-textarea sizing gap applies when capsule attachment is unavailable; it is not proof of a one-line lock in the normal command-modal editor. Without `WsInput`, the modal binds raw input/key events (`frontend/src/command-modal.ts#L1268-L1271`), while programmatic `setInputValue` explicitly calls `composer.grow()` (`#L183-L189`). Preserve command-modal acceptance and exercise the actual editor and fallback paths.
- `testdata/composer-attach.browser.cjs:6-35` already covers compact default and all five themes in dark/light modes, but `:26` asserts only send containment in the row. It never enters multiline text, compares equal heights, shows the revert badge/status chips, mounts secondary inputs, or populates preview rows.

Reproduce with multiline text in compact Messenger under butter and skyline or mint, enable temporary multiline mode and visible status chips, then attach image and chip previews. Separately enter multiline text into secondary compact inputs (command modal and tracker support), including the plain-textarea path on a browser supporting field-sizing.

## Decisions

- **(5030)=a — Owner confirmed:** Restore themed compact send-button vertical span parity by removing fixed 32–34px height and `align-self: flex-end` from butter, skyline, forest, mint, and channel. `#csend` / `.csend` must stretch to the full `.crow` textarea height like default compact and regular chat, restoring `#csend-revert` (`×`) to the button's top-right corner. Replace 50% radii in skyline, forest, and mint with fixed pill/capsule radii (for example 17px / 16px) so taller buttons do not become pinched ovals. Preserve colors, widths, and all hold-to-send color/shadow overrides.
  Increase top padding from 9px to 13px on both the compact iframe composer card and secondary `.ccomp` card, ensuring effective themed cascade clearance for the 24px top-edge rail's 12px lower intrusion. Fix the sibling secondary compact-composer 30px one-line lock and explicit attachment-preview placement above input/footer in this same surface. Keep compact textarea `max-height: 88px` unchanged.
  **Rejected alternatives:** (5030)b, raising the compact textarea maximum to 140px; (5030)c, deferring the secondary height-lock and attachment-placement fixes into another ticket.

- **(5292) [technical] Fallback growth after programmatic value changes:** Preserve dynamic growth after `composer.grow()` writes an inline height, and make text beyond 88px scrollable. Handle the existing inline-height lifecycle over a CSS-only `field-sizing: content` addition, because inline height can pin the plain-textarea fallback and `overflow-y: hidden` can hide capped content.
  - Rejected: relying only on CSS field sizing while retaining stale inline pixel heights and hidden capped overflow.

- **(5291) [announced] Owner confirmed:** (5030)=a supersedes commit `a7faa4cc47` (bottom-aligned/fixed-height compact send) and `261203-feat-settings-appearance-fonts-and-messenger-themes` (2120) / approved mockup `1cbc77bba` only for compact send-button span and shape. Multiline rows require full-height send and revert-corner parity. Preserve the remaining theme visual contract.
- **(5293)=a — Owner confirmed:** Defer `.d-outbox` / `.d-outbox-recovery` compact grid placement to `261216-bug-compact-composer-outbox-recovery-grid-placement`; Phase 1 remains bounded to the (5030)=a send geometry and image/chip preview repair. Avoid regressions to existing outbox and recovery behavior.
  - Rejected: (5293)b, adding outbox/recovery placement and populated/empty geometry acceptance to this repair.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)

- Read `ai-docs/manuals/dashboard-style.md`, `frontend-authoring.md`, `live-ui-workflow.md`, and `testing.md` before implementation. Follow tonal surfaces, scoped theme rules, scheduler read/compute/write ordering, lifecycle cleanup, and unified test waits. Do not add a per-keystroke reset/read layout-thrashing workaround or arbitrary sleeps/timeouts.
- Retain send/hold/revert interactions, draft and IME behavior, attachment controls, and 88px compact bounds. Fix both plain textarea and contenteditable paths as applicable; do not migrate existing classic scripts incidentally.
- Use runtime-discovered execution profiles (`ws/config.get(key: "exec.lock_profiles")`) for build/test offload, or local `ws/exec.locked` when none is configured. Keep tracked guidance host-neutral.
- Out of scope per (5293)=a: `.d-outbox` / `.d-outbox-recovery` compact grid placement; track that repair in `261216-bug-compact-composer-outbox-recovery-grid-placement`. Preserve their existing visibility, controls, and recovery interactions during the image/chip grid change.
- This ticket authorizes UI layout repair only; no protocol, persistent data, or cross-version schema changes are required.

## Prior Decisions

- `a7faa4cc47` (2026-12-04, commit): bottom-right aligned fixed-height compact send buttons across non-default presets — bearing: superseded by (5030)=a / (5291) for compact send span and alignment only.
- `261203-feat-settings-appearance-fonts-and-messenger-themes` (2120), approved mockup `1cbc77bba`: preset Send button style — bearing: superseded by (5030)=a / (5291) for compact send-button span/shape only; all remaining theme styling stays applicable.

- da2f17fc819f (2026-11-26, commit): "Introduced window.WsInput as an instance-scoped, feature-flagged multi-line input controller in assets/ws-input.js" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard-compact-themes.css, dashboard-compact-composer.css, and composer geometry fixture under agents-plugin-tool/internal/wsdashboard |
| scope.surface | internal | Existing dashboard compact composer UI and WsInput integration |
| scope.new_public_symbol | no | Phase 1 repairs existing selectors and inputs; no new exported symbol requested |
| scope.new_type_contract | no | Existing UI geometry only; Constraints exclude protocol and schema changes |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/composer-attach.browser.cjs; optional sibling permitted |
| complexity.reuse_points | confirmed | WsCompactComposer.create at dashboard-tracker-support.js#L121; WsInput.attach at #L145; TestComposerAttachBrowser |
| complexity.side_effect_risk | moderate | Shared input selectors and theme cascade can affect regular chat and secondary editors |
| risk.correctness | moderate | Must preserve hold/revert, IME, growth caps, and preview ordering across five themes |
| risk.fit | moderate | Effective padding and button radii must match Owner 5030 across both card variants |
| risk.test | moderate | Existing fixture checks containment only; growth and secondary-input coverage must be added |
| risk.security_or_contract | low | UI geometry repair uses existing inputs and attachment controls; no wire or persistence change |

## Visual Reference

Approved reference: [Appearance and Messenger theme mockup](../../assets/mockups/261204/settings-appearance-fonts-themes/index.html), with sibling `styles.css` and `app.js` at commit `1cbc77bba`. Compare result captures side by side against the reference in dark/light modes, treating full-height compact send buttons and fixed capsule radii as the intentional (5030)=a / (5291) deviation. Preserve the other preset styling.

## Phases

### Phase 1: Repair compact span, clearance, growth, and preview placement

Implement the complete (5030)=a behavior as one reviewable UI slice, including all five themes and both compact card variants. Explicitly place visible `.cimgs` and `.cchips` in the intended preview slot above the input/footer, including when both appear together; absent previews must not leave empty rows. Outbox/recovery placement is deferred per (5293)=a; preserve existing outbox/recovery visibility, controls, and interactions. Ensure secondary multiline input grows past 30px and remains bounded at 88px. Check the actual command-modal input and tracker support integration. For plain-textarea fallback, reconcile any inline height written by `composer.grow()` with subsequent user-input growth and capped scrolling; a CSS-only field-sizing addition is insufficient when that inline height remains.

Extend the existing geometry regression or add a focused sibling browser fixture with self-contained setup and condition-based waits:

1. Under compact butter and at least one circular-style theme (skyline or mint), enter enough text to grow multiple lines. Compare `.csend` height and top/bottom to `.crow` within a documented subpixel tolerance (for example 1px); mere containment is insufficient. Cover all five themes and default compact as regression controls in dark/light modes.
2. Show temporary multiline mode and `.csend-revert`; assert the badge remains at the visible send button's top-right corner with the existing -5px offsets, and verify revert still works.
3. Display 24px status chips and assert their rectangles do not overlap textarea or send button at one-line and multiline sizes. Verify effective 13px top padding under theme overrides and both card variants.
4. Exercise secondary `.ccomp` multiline text beyond 30px on the CSS-supported plain-textarea path and applicable contenteditable path, including command-modal and tracker support entry points. Assert the 88px cap and usable overflow behavior. In the no-WsInput command-modal fallback, set text programmatically (triggering `composer.grow()`), then type additional lines and verify continued growth plus scrolling beyond the cap.
5. Populate image previews, chips, and both together; assert previews precede input/footer geometrically, do not overlap either, and removal restores the empty layout. Preserve footer attachment adjacency and context-ring containment.
6. Verify original button widths/colors, fixed capsule radii, and active/armed hold cues remain correct after growth. Include a regular-chat control to catch shared-selector regressions.

Verification from `agents-plugin-tool/`: frontend build (`node frontend/build.mjs --install`), `npm run --prefix frontend verify`, package asset generation/check (`python3 scripts/generate-package-assets.py` then `--check`), and focused affected unit/VM checks. The frontend verify command includes the static frontend contract and JS wait ratchet (`frontend/package.json#L7-L14`); avoid redundant full-package reruns. This ticket explicitly opts into a targeted `-tags browser -run <specific>` geometry bug regression; the existing wrapper is `TestComposerAttachBrowser` (`internal/wsdashboard/composer_attach_browser_test.go#L18-L56`), so the existing-fixture selection is `go test -tags browser -run ^TestComposerAttachBrowser$ ./internal/wsdashboard`; select a sibling wrapper if adding a new fixture. Run no unfiltered dashboard/whiteboard browser sweep and leave CI shard contracts unchanged.

Perform a live-source visual peek/look using the live UI manual (prepare/build first and honor its swap approval gate), compare single/multiline states across the named themes and result captures side by side with the linked approved reference (honoring the (5291) geometry deviation), and record numeric geometry evidence, commands, skips, warning totals, and omitted broad suites in the implementation Result. No application change or implementation test execution is part of this drafting task.

### Result (4ad24e4025) - 2026-12-16

Landed production repair `93e8483d45` and browser regressions `4ad24e4025`. All five themed send buttons now inherit row stretch; skyline/forest/mint use fixed capsule radii. Both card variants and theme overrides have effective 13px top clearance. Populated image/chip rows precede input/footer and disappear without gaps. Secondary textareas use native field sizing or a local text mirror after raw programmatic draft restoration, retain the 30..88px bound, scroll beyond the cap, and shrink after clearing. Contenteditable, hold/revert, regular chat, and existing callers remain covered. No Go, route, bundle-registration, translation, protocol or persistence changes. Outbox/recovery placement remains deferred under (5293)=a.

verification:
- Remote frontend build `node frontend/build.mjs --install`: pass, 82 bundles. `python3 scripts/generate-package-assets.py` then `--check`: pass. First green build/check notification sent to lead before review; generated frontend bundles fetched into this worktree for preview.
- `npm run --prefix frontend verify`: pass (typechecks; 4267 TypeScript tests passed / 3 skipped; dashboard Node 2193 passed / 3 skipped; whiteboard 56 passed / 0 skipped; source contract and JS wait ratchet passed). One pre-existing esbuild remote-chat bundle-size marker; zero introduced warnings.
- `go test -count=1 -tags browser -run "^TestComposerCompactSendHoldContracts$" ./internal/wsdashboard`: pass (0.393s).
- `go test -count=1 -run "TestPostWriteRead|TestParse|TestFrontendSourceContract|TestJSTestwaitRatchet" ./internal/frontendcontract`: pass (9.090s), including final changed browser fixture.
- `go test -count=1 -v -tags browser -run "^TestComposerAttachBrowser$" ./internal/wsdashboard -timeout=20m`: pass (20.89s), no reported skips. All six compact presets dark/light: send 30→70px, row edges within 1px, revert offsets −5px. Regular chat 38→74.6875px. Secondary tracker/modal capsule/plain and raw modal native/mirror paths: 30→50→88→30px, scrollTop 62px. Fixture also checks 24px rail clearance, 13px padding, paint/width/radius/hold cues, actual revert, preview population/removal, footer/ring containment. Final job warning total: one existing size marker, zero introduced warnings.
- Captured 58 PNGs in untracked `.tmp/compact-browser/compact-shots/`. Compared `{dark,light}-{default,butter,skyline,forest,mint,channel}-{single,multi}.png` vs corresponding `*-reference.png`: match for retained preset surfaces/colors; full-height send and fixed radii are the intentional (5291) deviation. Inspected preview and tracker/modal captures; preview ordering and capped raw scrolling are visible.

review: full, four independent large read-only lenses, exact complete implementation range `01494e6518ff559cc30e6c5de6fc8faf2db04d54..4ad24e40258006ebb5cbf3d2142a1837ad1a96c1`; all clean, zero Critical/Important/Minor. Findings under session review-paths: correctness `8c4df4d9-01-findings.md`, fit `889cca1d-01-findings.md`, test `f001119d-01-findings.md`, performance `1b7de04f-01-findings.md`. No repair or Round 2 required.

decisions: kept WsInput and production entry points unchanged; native sizing clears stale inline height and the raw fallback mirror avoids synchronous reset/read layout work. Preview tracks are allocated only when populated to preserve empty layout and avoid changing deferred outbox/recovery placement.

omitted: unfiltered dashboard/whiteboard browser suites and backend race suites (static frontend scope and explicit directive). No separate TestCompactComposerBrowser rerun; the expanded existing fixture covers both secondary entry points. Owner live-source swap/peek not triggered: first-green checkpoint and exact worktree were handed to lead for approval/Office Main coordination; continued verification/review without waiting as instructed. Headless production browser captures/reference comparison completed.

dogfood_surprises:
- Incremental remote sync removed ignored package-generated assets between jobs; initial standalone parity check failed after passing npm verify. Regenerated package assets immediately before checking in the final synced job; pass.
- Regular-chat top-level URL serves the shell; initial new fixture selectors timed out. Corrected fixture to enter `?frame=1`; all final browser chains passed.
- Parent exec.tail cannot read a child session job (job not found). Child exported retained status/summary to shared scratch `composer-final-evidence.txt`, which parent read.
- Large source dumps/whole-repo searches hit command/scan caps. Focused fs.read, directory-narrowed searches and tracked-file git grep completed caller coverage.

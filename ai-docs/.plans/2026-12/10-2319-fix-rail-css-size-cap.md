# Plan: Fix dashboard-rail.css 40 KiB Size-Cap Test Failure

## Goal
Fix the pre-existing test failure in `agents-plugin-tool/internal/wsdashboard/testdata/rail-horizontal-scroll.test.cjs:59-61` where `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css` (currently 42,458 bytes) exceeds the 40,960-byte (40 KiB) size cap after commit `790a61756c` ("add rail folder drop module, overlay styling, and i18n") added ~2.1 KiB of folder-drop overlay rules.

## Required Changes
1. Inspect:
   - `agents-plugin-tool/internal/wsdashboard/testdata/rail-horizontal-scroll.test.cjs`
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.css`
   - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-popovers.css`
   - All places where `dashboard-rail.css` and `dashboard-rail-popovers.css` are referenced/loaded (HTML templates, asset lists, Go tests, and other `.test.cjs` files that read `dashboard-rail.css` or `dashboard-rail-popovers.css` directly!).
2. Move cohesive overlay/popover/drop rules (specifically the folder-drop overlay styling added in `790a61756c`, ~2.1 KiB — or another cohesive overlay block if cleaner) from `dashboard-rail.css` into `dashboard-rail-popovers.css` (confirming `dashboard-rail-popovers.css` stays well below 40,960 bytes AND is always loaded wherever `dashboard-rail.css` is loaded, preserving exact CSS cascade order and visual behavior!).
   - Also check any `.test.cjs` test that greps/parses `dashboard-rail.css` for folder-drop selectors so no test breaks when those selectors move to `dashboard-rail-popovers.css`.
   - Do NOT weaken or raise the 40,960-byte cap in `rail-horizontal-scroll.test.cjs`; make both `dashboard-rail.css` and `dashboard-rail-popovers.css` genuinely `< 40,960` bytes!
3. Verify:
   - Run `node --test agents-plugin-tool/internal/wsdashboard/testdata/rail-horizontal-scroll.test.cjs` and all rail/folder-drop/dashboard `.test.cjs` tests under `agents-plugin-tool/internal/wsdashboard/testdata/`.
   - Run targeted Go dashboard asset/HTML tests (`go test ./internal/wsdashboard -count=1 -run 'Asset|Rail|Template|Embed'`, with `WS_*`/`WERKSCHAFT_*` stripped).
   - Check byte sizes of both `dashboard-rail.css` and `dashboard-rail-popovers.css` (`< 40,960` bytes).
   - Delete this untracked plan file before returning, and commit only target CSS/test files via `ws/git.commit` on `impl/develop/fix-rail-css-size-cap`.

## Constraints & Manuals
- Read `ai-docs/manuals/dashboard-style.md` before editing `agents-plugin-tool/internal/wsdashboard/assets/`.
- Compatibility: T0 (pure CSS file split preserving identical cascade & selectors).
- Use `ws/exec.shell` / `ws/exec.run` for fast narrow checks.
- Return commit SHA, exact file sizes before/after, files changed, verification output, and any `dogfood_surprises:`.

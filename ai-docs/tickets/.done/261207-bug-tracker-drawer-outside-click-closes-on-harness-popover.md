---
title: "트래커 드로워 모드에서 하네스·모델 팝업 조작 시 드로워 전체 닫힘 수정"
completed: 2026-12-07
---

# Fix Tracker Drawer Closing on Harness Popover and Mention Autocomplete Clicks

## Background

### Symptoms

When the Tracker UI is opened in **drawer mode** (`#tkdrawer.open`, `ui.open` truthy) and the user opens the "모델 · 추론 강도" (`#harness-popover`) switcher from the Tracker Chat composer bar, clicking the model dropdown (`button.lmenu-model-trig`), a model option, the search box, the effort slider, a harness pill, or the `?` help button immediately collapses the entire `#tkdrawer` (which in turn closes `#harness-popover` via `supRendered` -> `supPickerClose`).

This does not occur in full-page mode (`#tkpage`, where `ui.open` is `null`).

### Root Cause

- `agents-plugin-tool/internal/wsdashboard/assets/tracker-mount.js#L128-L133`: the capture-phase `document.addEventListener('click', ...)` handler calls `collapse()` whenever `ui.open` is truthy and both `t.closest('#tkdrawer, #tkclip, #tkhandles, #tkmenu, #tkcap, #tkwin, #tkdlg, #tkpm, #tkorged, #tkqpop, #tkqs, .ws-confirm')` and `own(t)` (`t.closest('.tk')`, `tracker-mount.js#L90`) return falsy.
- `#harness-popover` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-harness-popover.js#L103-L108`) is portaled directly to `document.body` outside `#tkdrawer` and without `.tk`, and is omitted from `tracker-mount.js:131`'s exclusion selector.
- Sibling body-portaled popup from `WsInput` in Tracker Chat: `.wsm-pop` (`@mention` / `/slash` / `#topic` autocomplete at `agents-plugin-tool/internal/wsdashboard/assets/mention.js#L124-L129`, `#L301-L305`) is also appended to `document.body` without `.tk` and absent from `tracker-mount.js:131`, so clicking a mention or autocomplete item dispatches `click` on `.wsm-pop` and hits the exact same drawer-collapse trap.
- The existing browser test `TestTrackerHarnessPopoverBrowser` (`agents-plugin-tool/internal/wsdashboard/composer_controls_browser_test.go#L60-L75`, `agents-plugin-tool/internal/wsdashboard/testdata/tracker-harness.browser.cjs#L32,L48`) stubbed `#tkdrawer` without mounting `tracker-mount.js`/`tracker-render.js`, so this regression escaped CI.

## Decisions

- **Exclude body-portaled popovers in `tracker-mount.js` outside-click handler:** Add `#harness-popover, .wsm-pop` to the `t.closest(...)` exclusion selector in `agents-plugin-tool/internal/wsdashboard/assets/tracker-mount.js#L131`.
  - *Rejected alternative:* Moving `#harness-popover` and `.wsm-pop` inside `#tkdrawer` or adding `.tk` to shared body-portaled popups, which would couple shared dashboard/mention popovers to Tracker drawer stacking and clipping contexts.
- **Compatibility Tier:** `T0` (client-side JS event exclusion only; zero protocol, store, or manifest impact).

## Constraints

- Implementation conventions: read `ai-docs/manuals/testing.md` and `ai-docs/manuals/dashboard-style.md` before editing `agents-plugin-tool/internal/wsdashboard/` assets or tests.
- Keep outside-click collapse working for genuine outside clicks (such as `#outside`) when `ui.open` is truthy.

## Phases

### Phase 1: Exclude body-portaled popovers from drawer outside-click collapse and add browser test

1. Update `agents-plugin-tool/internal/wsdashboard/assets/tracker-mount.js#L131` to add `#harness-popover, .wsm-pop` to the outside-click exclusion selector:
   ```js
   if (t.closest('#tkdrawer, #tkclip, #tkhandles, #tkmenu, #tkcap, #tkwin, #tkdlg, #tkpm, #tkorged, #tkqpop, #tkqs, .ws-confirm, #harness-popover, .wsm-pop') || own(t)) return;
   ```
2. Extend `agents-plugin-tool/internal/wsdashboard/testdata/tracker-harness.browser.cjs` (run by `TestTrackerHarnessPopoverBrowser` in `agents-plugin-tool/internal/wsdashboard/composer_controls_browser_test.go`) with a real drawer-mode integration case mounting `tracker-mount.js` + `tracker-render.js` with `ui.open` active:
   - Open `#harness-popover` from `.cc-model`, click `.lmenu-model-trig`, select a `[data-model-id="..."]` option, click an effort stop, and assert `#tkdrawer` stays `.open`.
   - Verify clicking `.wsm-pop` keeps `#tkdrawer` `.open`.
   - Verify clicking `#outside` still collapses `#tkdrawer`.

## Verification

- Run `TestTrackerHarnessPopoverBrowser` on `w5090` with `WS_PLAYWRIGHT_MODULE` and `PLAYWRIGHT_BROWSERS_PATH` set:
  - `go test -v -run TestTrackerHarnessPopoverBrowser ./internal/wsdashboard/...`
- Run `internal/wsdashboard` asset and unit tests:
  - `go test ./internal/wsdashboard/...`


## Resolution (2026-12-07)

Merged fix commit d9a29d57d via 3cad9017d4498bf7c2ac1b3ee93b794f1258f69e into develop: exempted harness popover portal descendants from capture-phase outside-click drawer collapse in tracker-mount.js and added real WsTracker Chromium regression in tracker-harness.browser.cjs (w5090 build/Chromium/GOOS=windows vet exit 0, code-review-lite 1b112893-01-findings.md 0 code/test defects).

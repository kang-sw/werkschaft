---
title: "좁은 화면 갤러리 딥링크 시 첫 항목이 패널 위로 잘리는 스크롤 문제"
related:
  261227-chore-browser-test-stale-expectations-batch-3: discovered and held red as product fault #5 per (8635)
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list entry for TestGalleryBrowser points here until this lands
---

# Narrow gallery deep-link leaves item-1 scrolled above pane after Chromium scrollTop clamp

## Background

During Batch 3 (`261227-chore-browser-test-stale-expectations-batch-3`, `0c030d78e6`), `TestGalleryBrowser` remained red on a confirmed product fault (held untouched per `(8635)` and `(2038)=a`):

- The narrow deep-link check (`agents-plugin-tool/internal/wsdashboard/testdata/gallery.browser.cjs:403`) fails with `item-1` positioned above the visible pane (`top -16.78, head 117.22, scrolled 279`).
- A diagnostic capture on `bcef788fd4` (`exec_ambiance-galleria-rehydrate`) recorded `scrolls=[0, 279]`, `inHistory=true`: Chromium clamps off-page `.gal-pbody.scrollTop` to `0` during `kit.jump`, then restores `279` on repaint while `stream-view-owner.js:322-331` `align()` compares content-space `measure()` against clamped `0` and skips re-scrolling.

## Open Decision Queue

Last ID: (8750)

- (8749) [open] [policy] May this narrow gallery deep-link `align()` case (`stream-view-owner.js:322-331`) be repaired although scroll code is frozen under `(2038)=a`?
  - a: Repair only this gallery deep-link `align()` case so it re-aligns after Chromium restores `.gal-pbody.scrollTop` from the off-page `0` clamp.
  - b: Keep scroll code frozen and leave `TestGalleryBrowser` on the browser allow-list until `(2038)` is lifted.
  - Recommendation: a. This is a deterministic, measured gallery deep-link bug (`top -16.78, head 117.22, scrolled 279`, `scrolls=[0, 279]`) scoped to gallery `stream-view-owner.js` rather than conversation scroll, and a headless test holds the result.
- (8750) [open] [announced] Split out as a `todo/` bug ticket `261227-bug-gallery-narrow-deeplink-scroll-clamped-above-pane` per `(8635)`. Compatibility tier T0; no scroll code edits before `(8749)=a` is confirmed.

## Constraints

- No change to scroll code (`stream-view-owner.js`) before `(8749)` is answered with `a`.
- Conversation scroll code remains frozen by `(2038)=a`.
- Compatibility tier T0: gallery script only; follow `ai-docs/manuals/frontend-authoring.md` and `ai-docs/manuals/testing.md`.

## Phases

### Phase 1: Re-align narrow gallery deep-link after Chromium scrollTop restore

- Reproduce `item-1` above pane (`top -16.78, head 117.22, scrolled 279`) in `TestGalleryBrowser` headless on base.
- Once `(8749)=a` is confirmed, repair `stream-view-owner.js:322-331` `align()` so off-page `.gal-pbody.scrollTop` clamping during `kit.jump` does not cause `align()` to skip aligning after repaint restores the scroll offset.
- Verification: `TestGalleryBrowser` headless PASS (0 skip) on both narrow and wide viewports; sibling gallery browser tests (`TestGalleryViewStateBrowser` aside if still open under its own bug ticket) do not regress; `TestJSTestwaitRatchet`, `TestScriptLineStartMetadata`, and `npm run --prefix frontend verify` PASS. Remove the `TestGalleryBrowser` entry from `agents-plugin-tool/scripts/browser-allow-list.txt` if present.

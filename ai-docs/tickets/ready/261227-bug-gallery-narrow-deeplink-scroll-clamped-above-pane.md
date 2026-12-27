---
title: "좁은 화면 갤러리 딥링크 시 첫 항목이 패널 위로 잘리는 스크롤 문제"
related:
  261227-chore-browser-test-stale-expectations-batch-3: discovered and held red as product fault #5 per (8635)
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list entry for TestGalleryBrowser points here until this lands
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 783e09c8e9a6ae58
sage-review-completeness-reviewed: 783e09c8e9a6ae58
promoted: 2026-12-27
---

# Narrow gallery deep-link leaves item-1 scrolled above pane after Chromium scrollTop clamp

## Background

During Batch 3 (`261227-chore-browser-test-stale-expectations-batch-3`, `0c030d78e6`), `TestGalleryBrowser` remained red on a confirmed product fault (held untouched per `(8635)` and `(2038)=a`):

- The narrow deep-link check (`agents-plugin-tool/internal/wsdashboard/testdata/gallery.browser.cjs:379-412`, geometry read `:401-407`, assertion `:408`) fails with `item-1` positioned above the visible pane (`top -16.78, head 117.22, scrolled 279`).
- A diagnostic capture on `bcef788fd4` (`exec_ambiance-galleria-rehydrate`) recorded `scrolls=[0, 279]`, `inHistory=true`: Chromium clamps off-page `.gal-pbody.scrollTop` to `0` during `kit.jump` (`dashboard-gallery.css:163` applies `content-visibility: auto` on inactive `.gal-page` `.gal-pbody`), then restores `279` on repaint while `agents-plugin-tool/internal/wswhiteboard/assets/stream-view-owner.js:320-340` (`measure()` `:320-327`, `align()` `:328-340`, rAF loop `:341-369`) compares content-space `measure()` against its recorded `position` (which stays unchanged even as `scrollTop` jumps to `279`) and skips re-scrolling. Note: `cards-view-state.js:183` also writes `body.scrollTop` when restoring saved view state, so Phase 1 must confirm on reproduction that `279` comes from Chromium's off-page restore rather than `cards-view-state.js`. `stream-view-owner.js` is an authored wswhiteboard asset assembled via `pageStreamFiles` (`internal/wswhiteboard/render_assets.go:46-61`) and used by whiteboard/gallery docked-topic navigation (`stream-navigation.js:102-142`, `stream-panels.js:216-222`); conversation scrolling uses separate `ConvoScroll` assets (`dashboard-convo-scroll.js`, `dashboard-conv-navigation.js`) and does not load `stream-view-owner.js`.

## Decisions

- (8749) (Owner Main `(8749)`, WB `(9675)=a` policy, confirmed 2026-12-27 10:36 KST): Repair only this gallery deep-link `align()` case so it re-aligns after Chromium restores `.gal-pbody.scrollTop` from the off-page `0` clamp, despite the scroll-code freeze under `(2038)=a`. Rejected: `b` (keep scroll code frozen and leave `TestGalleryBrowser` on the browser allow-list until `(2038)` is lifted).
- (8750) (Owner Main `(8750)`, WB `(9676)=ok`, confirmed 2026-12-27 10:36 KST): Split out this work as the `todo/` bug ticket `261227-bug-gallery-narrow-deeplink-scroll-clamped-above-pane` per `(8635)`. Compatibility tier is T0; no scroll-code edits precede confirmation of `(8749)=a`.

## Constraints

- Only the narrow gallery deep-link `align()` clamp repair approved under `(8749)=a` may touch `agents-plugin-tool/internal/wswhiteboard/assets/stream-view-owner.js`.
- Conversation scroll code (`dashboard-convo-scroll.js`, `dashboard-conv-navigation.js`) remains frozen by `(2038)=a` and untouched.
- Compatibility tier T0: gallery/whiteboard scroll-owner script only; no MCP, wire, or persisted-store changes.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 261224-refactor-split-wswhiteboard-stream-js-slot3 (2026-12-24, Decisions): "Compatibility Tier: T0 (transparent). Internal pageStreamFiles fragment split inside the existing whiteboard stream IIFE; stream-view.js + stream-view-owner.js <= 30 KiB" — bearing: constrains
- 0439706485 (2026-12-27, commit): "Scope set by lead: tests and fixtures only, no ticket edits, no raw waits or per-call Playwright timeouts." — bearing: supports
- 8ae3135ca9 (2026-12-04, commit): "Implemented Leaf 4 (Phase 2c) Playwright Chromium acceptance tests for the 3-section gallery rail, daemon-backed global panels, warm-swap retention" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/assets/stream-view-owner.js and tests (gallery.browser.cjs, frontend/src/lib/board-jump.test.ts) |
| scope.surface | internal | internal wswhiteboard scroll-owner align()/rAF settle logic in stream-view-owner.js; no public API |
| scope.new_public_symbol | no | none; modifies internal align() inside existing viewKit scroll owner |
| scope.new_type_contract | no | none; no wire, schema, or type contract changes |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/gallery_browser_test.go (TestGalleryBrowser), testdata/gallery.browser.cjs, frontend/src/lib/board-jump.test.ts |
| complexity.reuse_points | confirmed | reuses measure()/align()/rAF loop in stream-view-owner.js:320-369 and narrow deep-link assertion in gallery.browser.cjs:379-412 |
| complexity.side_effect_risk | moderate | stream-view-owner.js is shared by whiteboard and gallery docked-topic navigation (conversation ConvoScroll is separate); align() change must not break whiteboard jumps or user-scroll cancellation |
| risk.correctness | moderate | Chromium off-page scrollTop clamp/repaint restore timing race; must re-align without fighting user wheel/pointer cancel or infinite rAF loop |
| risk.fit | low | surgical fix inside existing stream-view-owner.js align() within <=30 KiB fragment cap; conversation scroll code untouched |
| risk.test | moderate | requires headless Chromium Playwright run of TestGalleryBrowser (narrow and wide) plus board-jump unit tests and sourcemap/ratchet checks |
| risk.security_or_contract | low | T0 client-side scroll alignment only; no auth, network, MCP, or persisted-store changes |

## Phases

### Phase 1: Re-align narrow gallery deep-link after Chromium scrollTop restore

- Reproduce `item-1` above pane (`top -16.78, head 117.22, scrolled 279`) in `TestGalleryBrowser` headless on base, and confirm the writer of `279` (ruling out `cards-view-state.js:183` before editing `stream-view-owner.js`, since `(8749)=a` approves only the Chromium off-page clamp/restore case).
- Per confirmed `(8749)=a`, repair `agents-plugin-tool/internal/wswhiteboard/assets/stream-view-owner.js:320-369` (`align()`) so off-page `.gal-pbody.scrollTop` clamping during `kit.jump` does not cause `align()` to skip re-aligning after repaint restores the scroll offset. Compare against the clamped scroll destination (not unclamped non-`centerVisible` `measure()` at `:324-326`, which would re-land until the 2 s cap for out-of-range targets) and only when no smooth scroll is in progress (preserving smooth jumps at `:333-334`).
- Verification: `TestGalleryBrowser` (`go test -tags browser -count=1 ./internal/wsdashboard -run '^TestGalleryBrowser$'`) headless PASS (0 skip) on both narrow and wide viewports; sibling gallery browser tests (`TestGalleryViewStateBrowser` aside if still open under `261227-bug-gallery-pinned-topic-loses-reading-position-on-session-switch`) do not regress; `TestJSTestwaitRatchet` (`./internal/frontendcontract`), `TestScriptLineStartMetadata` (`./internal/wsdashboard`), and `npm run --prefix agents-plugin-tool/frontend verify` (which executes `src/**/*.test.ts` including `agents-plugin-tool/frontend/src/lib/board-jump.test.ts` — add/verify unit regression coverage for the clamped-destination and smooth-scroll guard) PASS. Remove the `TestGalleryBrowser` entry from `agents-plugin-tool/scripts/browser-allow-list.txt` if present (pending `261226-feat-browser-playwright-sweep-lane-and-skip-visibility`).

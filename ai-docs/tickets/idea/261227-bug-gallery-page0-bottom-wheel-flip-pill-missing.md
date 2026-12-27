---
title: "갤러리 0페이지 하단에서 휠로 넘길 때 표시가 나타나지 않음"
related:
  261227-bug-gallery-narrow-deeplink-scroll-clamped-above-pane: separate allow-listed TestGalleryBrowser owner after narrow deep-link fix
---

# Gallery Page 0 bottom wheel-flip pill missing

## Background

Home Main authorized this follow-up as the owner of the allow-listed `TestGalleryBrowser` row (`agents-plugin-tool/scripts/browser-allow-list.txt:51`), separate from narrow deep links (`261227-bug-gallery-narrow-deeplink-scroll-clamped-above-pane`).

In an isolated headless Chromium Page 0 fixture, `agents-plugin-tool/internal/wsdashboard/testdata/gallery.browser.cjs:1043` throws a TypeError on `pl.side` because `pill()` returns `null` after `wheel(boardAt, 100)`. The test expects `['bottom', '31%', [0], '↓ 1: alpha (31%)', 'r-board']` and then a flip to Page 1 (`pos(page) === 0` at `:1045`).

Both setup probes ran in temporary overlays. The cause remains unresolved. All scroll measurements below give the current offset and maximum in pixels.

- **`exec_stew-childish-valuables` (original Page 0 setup)**. `pill()` returned `null` 3/3 on unmodified base production `6fc4cd1819` overlay and 3/3 on candidate `impl/develop/void-plant-silo`, with zero `clearSavedOffset` calls.
  - On base, `#bcol` grew from `1167/1167` to `1976/2430`. The pointer was over `zeta` and the last card, `gamma`, ended at `1268`, below the viewport bottom of `862`.
  - On the candidate, `#bcol` grew from `1167/1167` to `2044/3002`. The pointer was over `zeta` and `gamma` ended at `1440`.
  - `agents-plugin-tool/internal/wsdashboard/assets/cards-gallery-nav.js:283-291` allows native scrolling here (`last` has `data-wb-offwindow`, `panel !== last`, or `more`/`last` bottom extends past `colRect.bottom + G.C.EPS`).
- **`exec_freckles-decline-barbed` (ephemeral rendered-bottom retry after two frames)**. Base `2293/2338` got `31%` but no flip. The candidate returned `null` at `2523/2523`.
- **`exec_viewing-husked-bunt` (ephemeral board-idle wait)**. The first base iteration passed both flips at `2682/2682` and `3226/3226`, second grew to `2522/2603` (`gamma` bottom `894` vs viewport `862`, pill `null`). The candidate reached `2510/2510` (`gamma` bottom `814` vs viewport `862`, pill `null`).

## Constraints

- Preserve `(2038)=a` scroll freeze. Make no production scroll changes without Owner authorization.
- Keep the Page 0 bottom pill and flip assertions in `agents-plugin-tool/internal/wsdashboard/testdata/gallery.browser.cjs:1043-1046`.
- No new raw waits or ratchet baselines.
- Require a clean real `TestGalleryBrowser` run with 0 skips before removing `agents-plugin-tool/scripts/browser-allow-list.txt:51`.
- Keep `TestGalleryViewStateBrowser` (`agents-plugin-tool/scripts/browser-allow-list.txt:52`) intact.

## Phases

### Phase 1: Isolate product vs test cause and restore reliable Page 0 bottom wheel-flip

Determine why `#bcol` grows or leaves `gamma`/`zeta` allowing native scrolling (`cards-gallery-nav.js:283-291`) — and why candidate `2510/2510` still returned pill `null` with `gamma` bottom `814` vs viewport `862` — to settle whether this is a product fault or a test-fixture readiness gap (`gallery.browser.cjs:1037-1046`).

- If the fixture runs too early, stabilize it with condition-based waits (no raw waits or ratchet baselines) while keeping `:1043-1046` assertions unchanged.
- If the product needs a fix, stop and get Owner authorization before any production scroll change under `(2038)=a`.
- Remove `agents-plugin-tool/scripts/browser-allow-list.txt:51` only after a clean real `TestGalleryBrowser` run with 0 skips. Keep `TestGalleryViewStateBrowser`.

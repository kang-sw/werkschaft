---
title: "스왑 홀드 뒤에도 시너리 포털 오버레이가 숨겨지지 않아 TestSceneryPortalBrowser가 시간 초과됨"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the browser sweep lane that observed this repeated failure and requires an open owner stem for its allow-list
completed: 2026-12-28
---

# Scenery portal overlay stays visible after swap hold in TestSceneryPortalBrowser

## Background

During the browser sweep lane baseline (`a05b23ceec`) and rerun (`e5e522d731` after merging `dfc3d3edc3`), `TestSceneryPortalBrowser` in `agents-plugin-tool/internal/wsdashboard` failed consistently twice (71 s and 78 s, zero recovery on retry).

Observed failure from lane logs (`scratch baseline/re-4/TestSceneryPortalBrowser.log` and `.run2.log`):
- After `ok - swap hold (worker)`, the test waits 60 s for `#ws-scenery-portal` to become hidden, but it stays visible (`agents-plugin-tool/internal/wsdashboard/testdata/scenery-portal.browser.cjs`, line 232, called from line 452).
- Previously the only open ticket naming `TestSceneryPortalBrowser` was `261226-feat-browser-playwright-sweep-lane-and-skip-visibility`, which closes when the lane lands and cannot own an allow-list entry.

## Decisions

- **(8728) resolved on 2026-12-28** under `261228-bug-scenery-overlay-pause-and-layer-separation` (9952). The original line 232 failure was the overlay-yield loop after the successful swap hold. The test waited for the portal to hide behind a frame popup. Frame popovers and toasts now keep scenery visible and running, while large overlays retain the visible paused frame. The original swap-hold and pending-session-swap assertions remain unchanged.

## Constraints

- **Art pause lifted.** The Owner lifted the 2026-12-27 Art hold on 2026-12-28 at 07:30 KST, as recorded in `261228-bug-scenery-overlay-pause-and-layer-separation` (9952), citing (361)=a and (362)=a. That decision authorized Phase 2 to resolve this browser failure and remove the allow-list entry after a full pass.
- Binding manuals when editing under `agents-plugin-tool/`:
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- Browser-test verification must run `TestJSTestwaitRatchet` on the final head with zero new baseline rows and no per-call timeouts, and `TestSceneryPortalBrowser` must PASS (not SKIP) with `WS_REQUIRE_FRONTEND_BUILD=1`.

## Phases

### Phase 1: Diagnose and fix #ws-scenery-portal visibility after swap hold

Once the Owner lifts the Art pause:
1. Reproduce `TestSceneryPortalBrowser` in isolation and determine whether `#ws-scenery-portal` failing to hide after `swap hold (worker)` is a product regression in the scenery portal lifecycle or a stale test assertion.
2. Apply the confirmed fix without loosening assertions unless a deliberate contract change is documented and approved.
3. Verify `TestSceneryPortalBrowser` passes deterministically under `-tags browser -count=1` with `WS_REQUIRE_FRONTEND_BUILD=1` and `TestJSTestwaitRatchet` passes on the final head.

### Result (9bf6a13b16) - 2026-12-28

Phase 2 of `261228-bug-scenery-overlay-pause-and-layer-separation` updated the overlay loop, moved control interactions to the session frame, and checked the later context loss, pending session swap and navigation paths. The swap holds still hide the portal and stop drawing on both renderers.

On `wsl-build` with `WS_REQUIRE_FRONTEND_BUILD=1` and `WS_ALLOW_PLAYWRIGHT_SKIP=0`, `go test -count=1 -v -tags browser -run '^TestSceneryPortalBrowser$' ./internal/wsdashboard` passed in full three times with zero skips (177.48 s, 173.81 s and 157.85 s). The final pass included wheel input on a long shader error list. Stock Chromium used SwiftShader with parallel compilation disabled, so the unchanged 50 ms check was inactive. `TestJSTestwaitRatchet` passed with the 250 ms sleep baseline removed and no new rows. Commit `219cbd1251` removed the test's `browser-allow-list.txt` entry.

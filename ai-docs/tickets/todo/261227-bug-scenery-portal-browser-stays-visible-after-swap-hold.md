---
title: "스왑 홀드 뒤에도 시너리 포털 오버레이가 숨겨지지 않아 TestSceneryPortalBrowser가 시간 초과됨"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: the browser sweep lane that observed this repeated failure and requires an open owner stem for its allow-list
---

# Scenery portal overlay stays visible after swap hold in TestSceneryPortalBrowser

## Background

During the browser sweep lane baseline (`a05b23ceec`) and rerun (`e5e522d731` after merging `dfc3d3edc3`), `TestSceneryPortalBrowser` in `agents-plugin-tool/internal/wsdashboard` failed consistently twice (71 s and 78 s, zero recovery on retry).

Observed failure from lane logs (`scratch baseline/re-4/TestSceneryPortalBrowser.log` and `.run2.log`):
- After `ok - swap hold (worker)`, the test waits 60 s for `#ws-scenery-portal` to become hidden, but it stays visible (`agents-plugin-tool/internal/wsdashboard/testdata/scenery-portal.browser.cjs`, line 232, called from line 452).
- Previously the only open ticket naming `TestSceneryPortalBrowser` was `261226-feat-browser-playwright-sweep-lane-and-skip-visibility`, which closes when the lane lands and cannot own an allow-list entry.

## Open Decision Queue

- (8728) [open] [technical] Diagnose `#ws-scenery-portal` after `swap hold (worker)` (`scenery-portal.browser.cjs`) once the Owner lifts the Art pause — determine whether the product swap-hold hide transition regressed or the test expectation drifted, and scope the fix accordingly.

Last ID: (8728)

## Constraints

- **Art pause hold:** `TestSceneryPortalBrowser` is Art-owned and all Art work is paused by Owner directive (2026-12-27 01:00 KST). Keep this ticket parked in `todo/` until the Owner explicitly lifts the Art pause; do not promote or dispatch it before then.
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

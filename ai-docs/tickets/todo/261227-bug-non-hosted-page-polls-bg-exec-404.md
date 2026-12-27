---
title: "비호스트 페이지에서도 백그라운드 exec 엔드포인트를 폴링해 404가 발생하는 문제"
related:
  261227-chore-browser-test-stale-expectations-batch-3: discovered and held red as product fault #1 per (8635)
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list entry for TestUnifiedCardPageZeroBrowser points here until this lands
---

# Non-hosted page polls background exec endpoints and receives HTTP 404

## Background

During Batch 3 (`261227-chore-browser-test-stale-expectations-batch-3`, `0c030d78e6`), `TestUnifiedCardPageZeroBrowser` remained red on a confirmed product fault (held untouched per `(8635)`):

- `startPageFixture` sets `Hosted: false` (`agents-plugin-tool/internal/wsdashboard/pages_test.go:172`).
- Server handlers `exec_hud.go:218` and `exec_hud_changes.go:96,141` reject `!Hosted` requests with HTTP 404.
- Client `bgExecFetchList` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-bg-exec-monitor-state.js:482`) never checks `data-hosted` before polling `/s/<id>/exec/bg/{changes,jobs}`, triggering 7 HTTP 404 responses on a non-hosted page.

## Open Decision Queue

Last ID: (8742)

- (8741) [open] [announced] Split out as a `todo/` bug ticket `261227-bug-non-hosted-page-polls-bg-exec-404` per `(8635)` (test-only batch cannot edit product code). Compatibility tier T0 (client page script only).
- (8742) [open] [technical] Gate background exec polling in `bgExecFetchList` (and related monitor entry points in `dashboard-bg-exec-monitor-state.js`) on `data-hosted` over relaxing the server's `!Hosted` 404 guard in `exec_hud.go` / `exec_hud_changes.go` — non-hosted sessions have no hosted exec backend and should not issue needless requests.

## Constraints

- Compatibility tier T0: page script only; no route or stored-shape changes.
- Follow `ai-docs/manuals/frontend-authoring.md` and `ai-docs/manuals/testing.md` (condition-based waits, no per-call timeouts, no new ratchet baseline rows).

## Phases

### Phase 1: Skip background exec polling on non-hosted pages

- Reproduce the 7 HTTP 404s in `TestUnifiedCardPageZeroBrowser` headless on base.
- Apply `(8742)` so non-hosted pages do not poll `/s/<id>/exec/bg/{changes,jobs}`, while hosted pages retain full polling and HUD behavior.
- Verification: `TestUnifiedCardPageZeroBrowser` headless PASS (0 skip, 0 unexpected 404s); `TestExecHUDBrowser`, `TestExecHUDReviewBrowser`, and `TestExecHUDChangesScaleBrowser` PASS; `TestJSTestwaitRatchet`, `TestCSSClassesDoNotCollideAcrossModules`, `TestScriptLineStartMetadata`, and `npm run --prefix frontend verify` PASS. Remove the `TestUnifiedCardPageZeroBrowser` entry from `agents-plugin-tool/scripts/browser-allow-list.txt` if present.

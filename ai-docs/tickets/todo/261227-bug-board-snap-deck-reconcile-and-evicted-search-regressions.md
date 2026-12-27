---
title: "보드 스냅 덱의 불필요한 전체 재조정·데코레이션 중복 및 축출 이력 검색 누락 문제"
related:
  261227-chore-browser-test-stale-expectations-batch-3: discovered and held red as product fault #4 per (8635)
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: its allow-list entry for TestBoardSnapDeck0512Browser points here until this lands
---

# Board snap deck regressions: extra full reconciles, duplicate scoped decorations, and evicted-history search miss

## Background

During Batch 3 (`261227-chore-browser-test-stale-expectations-batch-3`, `0c030d78e6`), 7 of 11 subtests in `TestBoardSnapDeck0512Browser` passed after fixture updates, while 3 product regressions remained red (held untouched per `(8635)`):

1. **Finding #12 (`fullReconciles 6 !== 0`):** commit `e333fc2733` added `dirty |= ORDER | NAV` at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture-frame.js:219`, triggering full board reconciles during gesture frames where zero full reconciles are expected.
2. **Important #4 (`decorateScoped 8 !== 1`):** entering a stashed topic triggers 8 `decorateScoped` calls instead of 1.
3. **Evicted-history reply search (`entry: false`):** commit `e5fd4b2c80` removed `virtualSearchParsed` write-back inside `virtualSearchRoots` at `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual-reconcile.js:228-236`, causing evicted-history replies to miss during virtual search.

Note also code-review-lite minor from Batch 3: check `board-snap-deck-0512.browser.cjs:659,693` history fetch count (`>= 1` vs `=== 1`) once the evicted-history regression is fixed.

## Open Decision Queue

Last ID: (8748)

- (8747) [open] [announced] Split out as a `todo/` bug ticket `261227-bug-board-snap-deck-reconcile-and-evicted-search-regressions` per `(8635)`. Compatibility tier T0 (dashboard JS only).
- (8748) [open] [technical] Repair all three `TestBoardSnapDeck0512Browser` regressions in one scoped ticket over splitting into three separate tickets — all three fail within a single browser test and share one allow-list owner and verification loop.

## Constraints

- Compatibility tier T0: board page scripts only; preserve the gesture-frame ordering/navigation and memory-bounding invariants introduced by `e333fc2733` and `e5fd4b2c80` while fixing the regressions.
- Follow `ai-docs/manuals/frontend-authoring.md` and `ai-docs/manuals/testing.md` (no new ratchet rows; no per-call timeouts).

## Phases

### Phase 1: Fix the three board snap-deck regressions

- Reproduce all three failing subtests in `TestBoardSnapDeck0512Browser` headless on base and trace the exact trigger of `decorateScoped 8 !== 1` on stashed-topic entry.
- Fix Finding #12 (`dashboard-board-gesture-frame.js:219`), Important #4 (stashed-topic `decorateScoped` fan-out), and evicted-history virtual search (`dashboard-board-virtual-reconcile.js:228-236`), tightening `board-snap-deck-0512.browser.cjs:659,693` back to exact fetch count if appropriate.
- Verification: all 11/11 subtests of `TestBoardSnapDeck0512Browser` headless PASS (0 skip); sibling `TestBoardSnapDeckP3Browser`, `TestBoardCenterAnchorBrowser`, `TestBoardScrollUpdateBoundaryBrowser` PASS; `TestJSTestwaitRatchet`, `TestScriptLineStartMetadata`, and `npm run --prefix frontend verify` PASS. Remove the `TestBoardSnapDeck0512Browser` entry from `agents-plugin-tool/scripts/browser-allow-list.txt` if present.

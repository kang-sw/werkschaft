---
title: "문서 스크롤 보드에서 화면에 보이는 헤더 전용 스텁 토픽이 본문으로 다시 채워지지 않음"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: browser sweep lane whose allow-list tracks TestBoardTopicUnitsBrowser until fixed
  261227-chore-browser-test-stale-expectations-batch-2: closed batch 2 ticket that isolated this suspected product fault under (8635)
  261227-research-browser-red-leftovers: browser red triage tracker
  261227-bug-conversation-text-jumps-when-older-page-lands-at-top: holds (8684) scroll freeze; verify non-overlap before touching scroll listeners
---

# Visible header-only stubs on the document-scroll board never refill

## Background

During `261227-chore-browser-test-stale-expectations-batch-2` (`impl/develop/shale-fetch-yam`, merged as `83f64b9304`), `TestBoardTopicUnitsBrowser` (`agents-plugin-tool/internal/wsdashboard/board_units_browser_test.go`, `testdata/board-units.browser.cjs`) remained red under `(8635)` (zero production edits) with strong evidence of a real product fault.

Observed evidence from Batch 2 (`5a105ad8df` / `5def75a59d`):
- All 112 topic keys and hashes match (`cc368d61da`), and the stale `board-units.browser.cjs` row in `jstestwait-baseline.tsv` was removed.
- Per-topic text comparison times out after 30 s because visible header-only stubs (`topic-005` / `topic-017`, top ~546 px inside a 974 px viewport on the document-scroll board) remain `data-wb-virtual` + `data-wb-stub` with no `residency-paused` state and no load in flight.
- Even after real mouse wheel scrolling down and back up in a probe, those visible stubs still did not hydrate/refill.
- Suspected mechanism (not yet confirmed in code/fix): `cc368d61da` made evicted records demand-only while `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js` (around line 273) attaches its scroll listener to `#bcol` only, missing document-level scroll events on document-scroll boards.

## Open Decision Queue

- (8733) [open] [technical] Confirm why visible header-only stubs on a document-scroll board stay unhydrated (`dashboard-board-gesture.js` `#bcol`-only scroll listener vs document/window scroll and `cc368d61da` demand-only stub residency) and choose the minimal fix — verify non-conflict with the `(8684)` board/conversation scroll freeze before promoting.
- (8734) [open] [technical] Verify `TestBoardTopicUnitsBrowser` passes deterministically under `-tags browser -count=1` with `WS_REQUIRE_FRONTEND_BUILD=1` (and confirm `TestJSTestwaitRatchet` passes on the final head with zero new baseline rows and no per-call timeouts).

Last ID: (8734)

## Constraints

- **Scroll freeze check:** Check whether any scroll-listener or hydration edit conflicts with the `(8684)` scroll freeze (`261227-bug-conversation-text-jumps-when-older-page-lands-at-top`) before promoting or implementing.
- Compatibility: T0 (client-side board stub hydration only).
- Binding manuals:
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
- `TestBoardTopicUnitsBrowser` must PASS (not SKIP) with `WS_REQUIRE_FRONTEND_BUILD=1`, and `TestJSTestwaitRatchet` must pass on the final head with zero new baseline rows.

## Phases

### Phase 1: Refill visible evicted stubs on document-scroll boards

1. Settle `(8733)` and `(8734)` and verify non-overlap with `(8684)` before promotion.
2. Ensure visible `data-wb-virtual` + `data-wb-stub` topics on document-scroll boards trigger on-demand hydration when scrolled into or present in the viewport.
3. Verify `TestBoardTopicUnitsBrowser` and related board hydration/scroll tests pass under `-tags browser -count=1` with `WS_REQUIRE_FRONTEND_BUILD=1`, plus `TestJSTestwaitRatchet`.

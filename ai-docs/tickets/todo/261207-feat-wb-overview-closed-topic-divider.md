---
title: "화이트보드 '한 눈에 보기' 활성·종료 토픽 경계 구분선 추가"
---

# Add active/closed topic boundary divider in whiteboard Overview

## Background

In the whiteboard Overview ("한 눈에 보기") overlay, closed topics sit below active topics with the same vertical row spacing, making the boundary between active and closed topics easy to miss while scanning.

### Verified Sorting & Layout Facts

- **Order preservation:** Server-side `agents-plugin-tool/internal/wswhiteboard/view.go:791-824` partitions topics into `shown` vs `capped` (`Closed && !waiting()`, with `waiting()` at `line 429`), appending `capped` strictly below `shown` (followed by `.closed-page`). Client `overview.js:40-52` (`boardItems()`) and `dashboard-board.js:449-450,532-561` (`morphBoard()`) preserve that order.
- **Column containment:** Left column (`.d-ov-gutter`) and center column (`.d-ov-card`) share `.d-ov-panel > .d-ov-scroll > .d-ov-list` (`dashboard-overview.css:6-18`, `dashboard-overview-agents.css:3-24`), while the right preview pane (`.overview-preview`) lives separately inside `#bgal` (`overview.js:241-265`, `dashboard-overview.css:45,51`).
- **Span behavior:** A direct child separator inside `.d-ov-list` therefore spans **left + center columns only** in `side` mode (`var(--ov-gutter) + var(--ov-width)`) and center-only in narrow `inline` mode (`var(--ov-width)`), leaving the right preview pane untouched.

## Constraints

- **Manuals:** Follow `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/shipped-surface-boundary.md`.
- **Compatibility:** T0 / UI-only change; touches no cross-version surface.
- **CSS module isolation:** Prefix new classes with `d-ov-` so `TestCSSClassesDoNotCollideAcrossModules` (`css_collision_test.go:276-336`) remains green.
- **DOM reconciliation & navigation:** Keep `overlay.list` reconciliation free of stale duplicate separators and do not interfere with `overlayCards()` (`.d-ov-card` queries) or keyboard roving (`rove()`).

## Phases

### Phase 1: Add trailing closed-topic divider to Overview list

Track B small 3-file change:

1. **`agents-plugin-tool/internal/wsdashboard/assets/overview.js` (`refresh()`, lines 509-553)**
   - Identify the trailing contiguous block of closed topic rows by scanning backwards from the end of `nextRows` while each row represents a closed topic (e.g., `.d-ov-closed` / closed state), so that a rare closed topic with `waiting() == true` sorted in `shown` never places a divider above still-active topics.
   - Only when both at least one non-closed row precedes it and at least one trailing closed row exists, insert/reconcile a single `<div class="d-ov-closed-sep" role="separator" aria-hidden="true"></div>` in `overlay.list` immediately before the first row of the trailing closed block.
   - Remove the separator whenever active/non-closed count is `0`, trailing closed count is `0`, or active filters (`closed`, `researching`, etc.) hide either side.
   - Keep `overlay.list` reconciliation clean (no stale duplicate separators, no interference with `overlayCards()` querying `.d-ov-card` or keyboard roving `rove()`).

2. **`agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview.css`**
   - Add `.d-ov-closed-sep` using the canonical hairline token `--wb-line` (`ai-docs/manuals/dashboard-style.md:84`) with clear vertical margin (e.g., `height: 1px; background: var(--wb-line); margin: 8px 0; flex: none;`), optionally tuned slightly for `[data-ov-gutter="side"]` if needed so the boundary stands out clearly above the regular 6px/14px row gap.
   - Use the `d-ov-` prefix to satisfy `TestCSSClassesDoNotCollideAcrossModules`.

3. **`agents-plugin-tool/internal/wsdashboard/testdata/overview-preview-shape.test.cjs`**
   - Add focused unit tests covering:
     - mixed open + closed topics (separator inserted once right before the trailing closed block),
     - all-open topics (no separator),
     - all-closed topics (no separator),
     - filtered views hiding one side (no separator), and
     - rare closed-with-open-asks interleaving above an active topic (separator placed only before the trailing closed block, never above an active topic).

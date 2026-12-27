---
title: "다른 갤러리 페이지를 열어 둔 채 세션을 전환하면 고정된 토픽의 읽기 위치가 유실됨"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: browser sweep lane whose allow-list tracks TestGalleryViewStateBrowser until fixed
  261227-research-browser-red-leftovers: settling run (item 3) that established this product fault
  261227-bug-conversation-text-jumps-when-older-page-lands-at-top: holds (8684) scroll freeze; verify non-overlap before touching scroll hooks
---

# Pinned gallery topic loses reading position across session switch when off-page

## Background

Settling run item 3 (`id:overfilluncleuntreatedcider`, 2026-12-26T23:44:02Z, logs under `settling-2/item3-run1`, `item3c`, `item3d`) confirmed that `TestGalleryViewStateBrowser` fails due to a real product fault: a pinned topic's reading position is never saved when another gallery page is active at session-switch time.

Verified measurements:
- Switching away from the pinned topic's gallery page, switching to another session, and switching back produces no `set`/`delete` of `p:t:deep`; the stored entry is `null` and the topic reopens at `scrollTop = 0` instead of `222`.
- Gallery page flips without a session switch preserve `222` (3/3).
- Switching sessions while the pinned topic's page is currently shown saves `y = 222` and restores it.
- In `agents-plugin-tool/internal/wsdashboard/assets/cards-view-state.js` (search for `viewSnapshot`, around lines 120–133), `viewSnapshot` skips any body where `viewLive` is false (off-page bodies report `viewLive: false`, `scrollTop: 0`, `scrollHeight === clientHeight`). Commit `bb14b71586` (2026-12-07) removed the `viewLeavePage` capture added in `4685101d3a` and relied on the browser retaining the offset.
- User impact: a pinned topic jumps back to the top after switching sessions whenever another gallery page was open at switch time. (Full reload behavior was not yet measured.)

## Open Decision Queue

- (8729) [open] [technical] Capture an off-page pinned topic's scroll offset when its gallery page is left (or from its last live scroll) and persist that offset in `viewSnapshot` (`cards-view-state.js`) rather than reading DOM `scrollTop` from a non-`viewLive` off-page body — confirm mechanism and verify non-conflict with the `(8684)` board/conversation scroll freeze before promotion.
- (8730) [open] [technical] Extend verification to check both session-switch-and-return (`TestGalleryViewStateBrowser`) and reload persistence for an off-page pinned topic, with `TestJSTestwaitRatchet` green and zero new baseline rows.

Last ID: (8730)

## Constraints

- **Scroll freeze check:** Check whether any edit touches hooks governed by the `(8684)` scroll freeze (`261227-bug-conversation-text-jumps-when-older-page-lands-at-top`) before promoting or implementing.
- Compatibility: T0 (client-side reading-state persistence only; no wire/store schema change expected).
- Binding manuals:
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/performance.md`
- `TestGalleryViewStateBrowser` must PASS (not SKIP) with `WS_REQUIRE_FRONTEND_BUILD=1`, and `TestJSTestwaitRatchet` must pass on the final head with zero new baseline rows and no per-call timeouts.

## Phases

### Phase 1: Preserve off-page pinned topic reading position across session switches

1. Settle `(8729)` and `(8730)` and verify non-overlap with `(8684)` before promotion.
2. Restore saving of off-page pinned topic scroll offsets in `cards-view-state.js` so switching sessions while another gallery page is open persists the pinned topic's last live reading position.
3. Verify `TestGalleryViewStateBrowser` passes deterministically under `-tags browser -count=1` with `WS_REQUIRE_FRONTEND_BUILD=1` and check reload persistence plus `TestJSTestwaitRatchet`.

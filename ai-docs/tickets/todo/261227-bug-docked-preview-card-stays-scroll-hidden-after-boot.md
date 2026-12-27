---
title: "도킹된 프리뷰 카드가 부팅 시 _scrollHidden 상태로 고정되어 스크롤 저장과 새로고침 복원이 동작하지 않음"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: browser sweep lane whose allow-list tracks TestFileCardScrollBrowser until fixed
  261227-research-browser-red-leftovers: settling run (item 10) that established this product fault
  261227-bug-conversation-text-jumps-when-older-page-lands-at-top: holds (8684) scroll freeze; verify non-overlap before touching scroll hooks
---

# Docked preview card stays flagged _scrollHidden after boot and drops scroll persistence

## Background

Settling run item 10 (`id:overfilluncleuntreatedcider`, 2026-12-26T23:44:02Z, logs under `settling-2/item10`, `item10b`, `item10w`) confirmed that `TestFileCardScrollBrowser` fails due to a real product fault in `agents-plugin-tool/internal/wsdashboard/assets/cards-scroll.js`.

Verified measurements:
- Refresh restore fails 7/7 (`p1` 5 times, `p2` 2 times). On timeout: `scrollTop: 0`, `scrollHeight: 10041` (`p1`) / `7647` (`p2`), `_previewScroll: null`, `_viewInput: null`, `_scrollFillReset: false`, `_scrollHidden: true`, `folded: false`, `live: true`, body `content-visibility: visible`.
- Mechanism measured: the card body receives `contentvisibilityautostatechange` with `skipped=true` at boot and never receives `skipped=false` (`p1`). The card is initially skipped as a board card (`dashboard-board.css`, search `content-visibility: auto`, around line 89) and then docked into a gallery pane whose body is `content-visibility: visible`, so no un-skip event ever fires; boot timing determines which card gets stuck.
- Code site: `agents-plugin-tool/internal/wsdashboard/assets/cards-scroll.js` (search `_scrollHidden`, around lines 10, 23–26, 40–42), introduced by commit `6c0544b386` (2026-12-08).
- User impact: scroll events are ignored while `_scrollHidden` stays `true`. With 3 real wheel ticks (top `300`), recorded position lagged at `200` and Refresh left pending `{200}`; programmatic or scrollbar-dragged scroll returned to `0` on Refresh. (Effect across session switch was not yet measured.)

## Open Decision Queue

- (8731) [open] [technical] Clear `_scrollHidden` when a card is docked/shown (or trust `viewLive` instead of `_scrollHidden` when the body is not `content-visibility: auto`) in `cards-scroll.js` so visible docked preview cards never ignore scroll events — confirm mechanism and verify non-conflict with the `(8684)` board/conversation scroll freeze before promotion.
- (8732) [open] [technical] Verify Refresh restore across repeated runs of `TestFileCardScrollBrowser` (and check docked preview card reading persistence across session switch) while keeping `TestJSTestwaitRatchet` green with zero new baseline rows.

Last ID: (8732)

## Constraints

- **Scroll freeze check:** Check whether any edit touches hooks governed by the `(8684)` scroll freeze (`261227-bug-conversation-text-jumps-when-older-page-lands-at-top`) before promoting or implementing.
- Compatibility: T0 (client-side preview card scroll tracking only).
- Binding manuals:
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/performance.md`
- `TestFileCardScrollBrowser` must PASS (not SKIP) across repeated runs (`-count=5` or equivalent) with `WS_REQUIRE_FRONTEND_BUILD=1`, and `TestJSTestwaitRatchet` must pass on the final head with zero new baseline rows and no per-call timeouts.

## Phases

### Phase 1: Clear stale _scrollHidden state for docked preview cards

1. Settle `(8731)` and `(8732)` and verify non-overlap with `(8684)` before promotion.
2. Ensure `_scrollHidden` cannot stay `true` once a card body is docked/visible (`content-visibility: visible`) in `cards-scroll.js`.
3. Verify `TestFileCardScrollBrowser` passes reliably under `-tags browser` with `WS_REQUIRE_FRONTEND_BUILD=1`, check session-switch persistence, and confirm `TestJSTestwaitRatchet` passes on the final head.

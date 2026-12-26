---
title: 파일(프리뷰) 카드 실시간 추적 모드 페이지·세션 전환 시 탭 단위 유지
related:
  261210-feat-preview-card-longpress-file-tracking: original implementation (in-memory card._pvTrack; same-tab persistence added per Owner (7756)=a)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 6d00eaa53f6b25e4
sage-review-completeness-reviewed: 6d00eaa53f6b25e4
promoted: 2026-12-26
completed: 2026-12-27
---

# Persist Preview Card Live-Watch Mode Across Session and Page Navigation via sessionStorage

## Background

File cards (`preview` kind) support a 0.75 s long-press live-watch mode on the Refresh button (`agents-plugin-tool/internal/wsdashboard/assets/preview-track.js:4,30,45,59`, added at `assets/preview.js:192`) backed by `GET /s/<rid>/fs/watch?path=&root=` (`preview-track.js:359`, `wsdashboard/fs_watch.go:32-40,85-101`, 32-file daemon cap at `fs_watch_hub.go:86` answered as `429` at `fs_watch.go:132`, 240 ms debounce, 2 s delete grace).

Tracking state currently lives solely in the in-memory object `card._pvTrack` (`preview-track.js:13`) and is omitted from `persist()` (`assets/cards-unit.js:352-361`, stored in `localStorage` under `ws.dashboard.cards.<cardIdentity>` at `dashboard-board-mount.js:286`, `dashboard.js:60,200-206`). This matched the original `261210-feat-preview-card-longpress-file-tracking.md:35` design ("Tracking state is in-memory per card").

Because the shell keeps one session iframe (`CACHE_LIMIT = 1` at `assets/shell.js:108`), switching sessions or navigating pages either warm-swaps the iframe (`resetSession` `dashboard-session-swap.js:159` -> `resetBoardCards` `dashboard-session-reset.js:39` -> `WsPreview.unmount` `preview-edit.js:660` -> `stopTracking(card, "close")` `preview-edit.js:550`) or drops the iframe (`dashboard-shell-host.js:380-403,553`). `stopTracking(..., "close")` returns early without notice (`preview-track.js:407-411`), so live-watch silently disappears on return. Global gallery cards differ: a warm swap keeps them mounted and tracking (`onCardsUnmountGlobal`, `assets/cards-gallery-global-panels.js:563`), so they lose tracking only on a reload or iframe drop (`disposeGlobalPanels`, `:549`).

Owner answered `(7756)=a` (2026-12-26 21:47 KST) approving tab-scoped `sessionStorage` persistence as an intentional behavior update over `261210`.

## Decisions

- `(7756)` **Owner decision (`(7756)=a`):** Persist preview card live-watch intent in browser **`sessionStorage`** (per browser tab), so tracking survives in-place session swaps, page navigation / iframe drops, and tab reloads without reviving stale watches across browser restarts or other tabs (precedent: `ws.dashboard.session-views` at `assets/dashboard-session-view.js:2,74`). Rejected: `localStorage` persistence (revives old watches across tabs/restarts and burns the 32-file daemon watch cap) and frame-only in-memory map (breaks on iframe drop/reload).

- `(9510)` **Scoped `sessionStorage` key and bounded cleanup:** Store live-watch intent under a dedicated `sessionStorage` key scoped by `cardIdentity` (e.g. `ws.dashboard.preview-track.<cardIdentity>`; global gallery cards use the fixed scope in `(9515)`) mapping `card.id` to `{ path, root }` (matching the preview card identity), leaving `localStorage` card records (`ws.dashboard.cards.<cardIdentity>`) and server-side global panel records untouched. Prune stale entries whenever cards are explicitly closed/removed or when a stored `card.id` no longer matches any restored card on mount (bounded to current tab cards). Guard all `sessionStorage` access in `try/catch` and fail open: live-watch keeps working in memory and only the restore is lost, silently, as in `assets/dashboard-session-view.js`. A malformed stored map or entry reads as empty and never throws inside `trackSeen`, which runs in the preview load path.

- `(9511)` **Re-arm on preview payload readiness (`trackSeen`), not raw mount:** Because `trackEligible` (`preview-track.js:20-25`) requires `isActive`, `answer.watchable`, and matching `answerFor`, hook auto re-arm into `trackSeen(card, v, true)` (`assets/preview.js:643`) once the preview answer confirms watchability and path/root match. Deferred cards (`cards-mount.js:131-142,568-571`) naturally re-arm when opened. Opening `/s/<rid>/fs/watch` runs `trackPull` on `open`, immediately reconciling edits that occurred while away.

- `(9512)` **Distinguish unmount teardown from explicit card close, and handle edit/failure cleanly:**
  - Keep persisted intent during unmount teardown (`WsPreview.unmount` / `WsCards.unmount`, `stopTracking(card, "close")` during session swap or page leave).
  - Clear persisted intent on explicit user toggle off (`user`), entering edit mode (`edit`), file deleted (`deleted`), file retargeted to a different path (`retarget`), or explicit user card close/removal (`cards-unit.js` explicit close path — never on `WsCards.unmount`).
  - Skip auto re-arm without triggering `releaseEdit` confirmation prompts (`preview-track.js:355`) if the card is editing or has a dirty draft.
  - On `failed` (including HTTP `429` watch cap or daemon disconnect, `preview-track.js:371`), surface the existing failure notice and clear the persisted intent so later navigations do not silently retry-loop against a saturated cap.

- `(9513)` **Global gallery preview cards and hidden-frame guard:** Global gallery preview cards share the preview code path and participate in the same tab-scoped `sessionStorage` intent store, under their own scope `(9515)` (so a reload or iframe drop restores their live-watch in the same tab without altering server-side global panel storage). Also ensure `trackPull` (`preview-track.js:272`) defers reloads when a diagnostic cached frame is shell-hidden (`shHidden`, matching `dashboard-stream-reload.js:287-292` and `ai-docs/manuals/frontend-authoring.md:169-174`). Explorer cards (click-only refresh at `files-dom.js:282`) and inline explorer preview panes (`_isPane` at `preview-track.js:31`) remain unchanged.

- `(9514)` **Compatibility tier T0:** Frontend dashboard assets only (`assets/preview-track.js`, `assets/preview.js`, `assets/preview-edit.js`, the explicit-close hook in `assets/cards-unit.js`, and the prune and visibility wiring in `assets/dashboard-board-mount.js` and `assets/cards-gallery-global-panels.js`); zero wire, backend API, or persistent server store changes.

- `(9515)` **Storage scope by card owner:** Session cards (Main Board, gallery, and Conversation gallery) use `ws.dashboard.preview-track.<cardIdentity>`. Global gallery cards (`card._global`) use the fixed `ws.dashboard.preview-track.global`, because they belong to no session and stay mounted across warm swaps. `cardIdentity` lives in the dashboard bundle closure (`dashboard.js:60`) and the preview bundle is a separate IIFE, so derive it from the root attributes as `answerKey` does (`preview.js:122`: `wt:<data-worktree>`, else the rid). Remove a key when its map becomes empty. Rejected: storing global intent under the current `cardIdentity` (lost when the reload lands on another session, and pruned as an unknown session card).

- `(9516)` **Close and prune wiring:**
  - Clear a session card's intent from `Card.prototype.close` (`cards-unit.js:664`) through a new optional kind hook that also runs for a still-deferred card, since `k.close` is skipped for those (`:674`). `WsCards.unmount` (`cards-mount.js:430,474`) never runs this hook, although it does run the preview kind's `close`.
  - Prune the session scope once `WsCards.mount` returns in `mountBoardCards` (`dashboard-board-mount.js:278-285`), against `WsCards.list("preview")`, which holds deferred cards, and Conversation gallery cards when the page renders `#conv-gal`. Skip this prune when `#conv-gal` is absent, except on worktree pages (`data-worktree` set), which never have Conversation cards: board-only and saved-conversation pages mount without `convo` (`dashboard-board-mount.js:291`, `cards-convo.js:27`) under the same `cardIdentity`, so the prune would drop the intents of Conversation cards that are still persisted.
  - Prune the global scope only from a server-confirmed catalog, after `reconcileGlobalPanels()` in `applyGlobalSnapshot` (`cards-gallery-global-panels.js:106-150`). This also covers removal by the user or from another tab. Never clear from `unmountGlobalEntry` (`cards-gallery-global.js:488`), which also runs on `pagehide`, nor from the memo-seeded catalog.
  - Rejected: hooking the preview kind's `close` / `stop(card)` (shared by unmount teardown).

- `(9517)` **Hidden-frame signal and resume:** `shHidden` is not visible to the preview bundle. Pass an `isHidden` getter through `WsPreview.setup` (`dashboard-board-mount.js:279`, the pattern `WsCards.mount` uses at `:288`) and retain it across `WsPreview.unmount`, since global cards outlive that call. `trackPull` and the `trackTick` counter pause while `doc.hidden` or `isHidden()`; the shared visibility listener (`trackLiveSet`) also listens to `ws-page-visibility` (`dashboard.js:121`), so a pending reload runs once the frame is shown again.

- `(9518)` **Clear semantics at the edges:**
  - Clear before `stopTracking`'s `if (!was) return` (`preview-track.js:412`), so a `user` or `edit` stop that arrives while starting, or before the re-arm, also clears.
  - A stream drop during page exit is teardown, not `failed`: `WsOpenStream` maps `onclose` to `drop` (`dashboard-stream.js:509`), so a drop inside the page-exit window ends the stream without clearing the intent or showing the failure notice. The window opens at `beforeunload` or `pagehide` (both already bound at `dashboard-companion-messenger-presence.js:82-83`), because a browser may close sockets before `pagehide`. It closes at `pageshow`, or, when the navigation was cancelled or was only a download, at the end (`pointerup`, `pointercancel` or `keyup`) of the first pointer or key gesture that began after the window opened (ignore `event.repeat`). Closing at the gesture's end lets a hold on Refresh start tracking itself instead of finding the card already re-armed and stopping it as `user`; requiring a gesture that began later keeps the `keyup` of a reload shortcut from closing the window early.
  - When the window closes, each mounted card that has an intent but is neither tracking nor starting runs the same eligibility check and re-arms once. This covers a back/forward cache restore and a cancelled navigation, where no fresh preview load would call `trackSeen`. Untested: a browser that delivers the socket `close` after `pageshow` would clear the intent as `failed`.
  - On restore, a stored `path`/`root` that differs from the card's clears as `retarget`, and a `404` preview answer clears as `deleted`. Any other failed or non-`watchable` answer does not arm and keeps the entry.
  - Re-arm only when neither tracking nor starting, so the reloads tracking itself triggers through `trackSeen` never re-enter `startTracking`.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md`
- Convention: `ai-docs/manuals/frontend-authoring.md`
- Convention: `ai-docs/manuals/live-ui-workflow.md`
- Convention: `ai-docs/manuals/testing.md`
- Preserve the 32-file server watch cap (`wsdashboard/fs_watch.go:32-34`), 240 ms debounce, 2 s delete grace, and local same-origin viewer guard untouched.
- Follow `rule.unified-test-wait-criteria` (condition-based Playwright/JS waits only; no raw sleeps) and `rule.no-windowed-electron-on-home-mac` (headless Playwright only).
- Asset sizes: `preview.js` must stay under 40,960 B (`testdata/html-preview-zoom.test.cjs:653-655`; now 32,120 B), and the merge guard warns when a file crosses 40,960 B (`internal/mcp/git_merge_size.go:67`). `cards-mount.js` is at 40,382 B, so leave it unedited; `preview-track.js` (18,980 B) hosts the helper.
- `sessionStorage` is copied by the browser into a duplicated tab and may be restored by the browser's own session restore. Both are accepted; nothing extra detects them.

## Prior Decisions

- 261210-feat-preview-card-longpress-file-tracking (2026-12-11, `(3303)` & `(3311)`): "Tracking state is in-memory per card (closing a card or unloading the tab immediately stops tracking and tears down its subscription)." — bearing: contradiction-candidate (reversed knowingly by Owner `(7756)=a`; the subscription is still torn down)
- 1a4c0612f4 (2026-12-10, commit): "end/drop -> stopTracking with 'deleted'/'failed' and an inline error notice. No reconnect (ticket line 71)." — bearing: constrains
- 5785a4e792 (2026-12-10, commit): "Start reconciliation moved to stream on.open: server arms the watch before the upgrade, so open implies admission; the old immediate load could miss a write." — bearing: supports
- 1dda32a645 (2026-12-12, commit): "Offscreen card c.k.open() and topic decoration run in mountEpoch-cancelled rAF slices" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/preview-track.js, preview.js, preview-edit.js, cards-unit.js, dashboard-board-mount.js, cards-gallery-global-panels.js, preview_track_browser_test.go |
| scope.surface | cross-module | WsPreview.setup, WsCards kind hook, dashboard and cards bundles |
| scope.new_public_symbol | yes | WsPreview prune entry point, WsCards optional kind close hook |
| scope.new_type_contract | no | plain sessionStorage JSON map of card id to path and root |
| scope.test_surface | existing | internal/wsdashboard/preview_track_browser_test.go TestPreviewTrackBrowser |
| complexity.reuse_points | confirmed | startTracking, stopTracking, trackEligible, trackSeen, answerKey identity, WsCards isHidden pattern, addLivePeer fixture |
| complexity.side_effect_risk | moderate | teardown and explicit close share stop(card); automatic watches count against the 32-file daemon cap |
| risk.correctness | moderate | lifecycle ordering across unmount, pagehide, deferred open, and stream drop |
| risk.fit | low | reuses the existing tracking state machine and tab-scoped sessionStorage precedent |
| risk.test | moderate | browser-tag scenarios for warm swap, reload, 429, and hidden frame |
| risk.security_or_contract | low | no wire, route, or persistent-store change; watch route guard untouched |

## Phases

### Phase 1: Tab-Scoped sessionStorage Persistence and Safe Re-Arm for Preview Live-Watch

1. Add a small `sessionStorage` persistence helper in `assets/preview-track.js` keyed per `(9515)` (`try/catch`-safe, bounded/pruned to existing card ids per `(9516)`).
2. Record tracking intent when live-watch activates (only after `startTracking` succeeds / arms), preserve it across unmount (`WsPreview.unmount` / `WsCards.unmount`), and clear it on `user`, `edit`, `deleted`, `retarget`, `failed`, or explicit user close/removal of the card (wiring explicit close distinct from unmount teardown per `(9516)`, with the edge rules of `(9518)`).
3. Hook auto re-arm into `trackSeen(card, v, true)` (`assets/preview.js:643`) when path/root match and the card is watchable and not dirty-editing (skipping `releaseEdit` prompts). Guard `trackPull` and `trackTick` against the shell-hidden state alongside `doc.hidden`, resuming per `(9517)`.
4. Add regression tests (Playwright/browser test in `internal/wsdashboard/preview_track_browser_test.go` + unit/fixture tests as appropriate) verifying:
   - Long-press arm -> session swap (warm swap) and full reload/re-mount -> live-watch automatically re-arms, `data-tracking` restores, and file edits made while away + after return sync automatically.
   - Explicit stop (hold again) and explicit card close clear `sessionStorage` so returning does NOT re-arm.
   - Retarget / delete / edit / `failed` (429) clear persisted intent and do not silently loop; dirty draft skips re-arm without prompt.
   - Different tab (empty `sessionStorage`) does NOT auto-arm.
   - A deferred (never opened) card keeps its intent through a swap, and closing it clears the intent.
   - A global gallery card re-arms after a reload, including on another session, and removing it clears the intent.
   - A change that arrives while the frame is shell-hidden reloads once the frame is shown.
   - A session page without `#conv-gal` keeps the stored intents of Conversation gallery cards.
   - A stream drop after a dispatched `beforeunload` keeps the intent, and the card re-arms when the window closes; the same drop outside the window clears it as `failed`. Holding Refresh on that dropped card starts tracking and keeps the intent.
   - A malformed stored map, or a `sessionStorage` that throws, leaves preview loading and manual live-watch working.
5. Verify with the routine frontend gates (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py`), untagged `go test ./internal/wsdashboard` runs targeted at touched suites, and only the targeted browser run `go test -tags browser -count=1 -run '^TestPreviewTrackBrowser$' ./internal/wsdashboard`. The existing `addLivePeer` fixture (`warm_switch_reads_browser_test.go:126`) supplies the second session for the swap scenarios. New waits use `internal/wstestutil/js/testwait.cjs`.

### Result (1b3853798e) - 2026-12-27

A preview card's live watch now survives a session swap, a dropped session frame and a tab reload, per browser tab. Commits: 635a773289 (feature), 28c9975ed4 (browser tests), eccf918419 (hold fix from review), 4456da6289 (test repairs); 1b3853798e joins develop c091fb0982.

**What landed**
- `preview-track.js` keeps `card id -> { path, root }` in sessionStorage under `ws.dashboard.preview-track.<rid | wt:worktree | global>`. A watch starts again once the card has a fresh watchable answer; an open editor or pending Eye request keeps the card as it is.
- User stop, edit, delete, retarget and failure clear the entry. Teardown and page exit keep it. A user close clears it through a new optional kind hook, `removed(card)`, also for a card that never opened.
- A drop during page exit stops quietly and keeps the entry. If the exit was cancelled, the watch resumes at `pageshow` or at the end of the next gesture in that frame.
- A frame hidden by the shell pauses its counter and reloads like a hidden tab.
- Entries of cards that no longer exist are pruned after a session mount and after a server-confirmed global catalog.
- `cards-mount.js` is unchanged.

**Decisions made while implementing**
- A 404 is passed as a fourth argument of `trackSeen`, because `gallery-view-state.test.cjs` stubs the track functions.
- A hold on Refresh does what its tip said when it began. Before, a watch that resumed during a start hold was stopped by that same hold.
- A session card moved to the global board gets a new card id, so its watch does not carry over.

**Verification** (this Mac, headless, on 1b3853798e)
- Frontend build and `verify`, `go vet -tags browser`, ratchet and static guards, package assets and `--check`: pass.
- TestPreviewTrackBrowser 35/35 (15 existing, 20 new). Ten overlay mutations each turned their scenario red on 4456da6289.
- TestCardSessionRebind, TestGalleryCursorBrowser, TestWidthGlobalSOTBrowser, TestBoardJSONGoldenParity, TestCSSClassesDoNotCollideAcrossModules: pass.
- Red on develop c091fb0982 as well, compared by overlaying develop's assets:
  - TestScriptLineStartMetadata: the source map limit is 500,000 bytes; develop alone gives 501,665, this branch 501,991.
  - TestPreviewEditBrowser and TestPreviewRegionBrowser: 57 of 57 scenarios fail as checked in, on both sides. 56 fail because the fixture has no config backend. With that repaired through an overlay, 56 pass on both sides and only `frame_embed_clip` still times out on both.

**Review**: full, four large lenses over 2cc4c7ab77..02b980ecb1, then correctness and test over the repairs and the join up to 1b3853798e. No Critical or Important finding.

**Open, all Minor**
- No test covers a stop hold whose watch drops midway, or the tip text in either hold race.
- No test covers a successful but non-watchable answer on return, which must keep the entry.
- No test opens a worktree page, so the `wt:` key and the worktree prune branch are untested.
- The page identity expression exists in both `preview.js` and `preview-track.js`, linked by a comment.

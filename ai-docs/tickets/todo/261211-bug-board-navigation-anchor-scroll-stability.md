---
title: "화이트보드 미결 네비게이션 직후 비동기 카드 확장 시 스크롤 상하 튐 수정"
related:
  261210-feat-ws-whiteboard-partial-csr-hybrid: parallel whiteboard partial-CSR work (overlaps only 3 hooks in dashboard-board-virtual.js)
---

# Fix Whiteboard Navigation Scroll Bounce Across Asynchronous Card and Frame Expansion

## Background

Clicking the unresolved-item pill (`.oq-seg` in `agents-plugin-tool/internal/wswhiteboard/assets/pill.js`) or other instant jump triggers navigates via `wbHistory.navigate(el, {behavior: "instant"})` -> `WsBoardAnchor.land` -> `BoardViewport.land` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js`).

On the very first instant placement, `dashboard-board-scroll.js` sets `clearJump = true`, immediately relinquishing the clicked target node before asynchronous document iframe height reports (`doc-frame.js` `ResizeObserver` `wbDoc: "height"` -> `dashboard-frames.js`) or topic stub hydration (`dashboard-board-virtual.js`) complete. `dashboard-board-gesture.js` retains only the card key (`landedKey`) and immediately recaptures a replacement reading anchor from `elementsFromPoint` at the 50% viewport center line (`dashboard-board-anchor.js`).

As frames remount and report staggered heights (amplified heavily by `945b33ff1`'s 12-frame eviction cap in `dashboard-frame-cap.js` and 20-record topic LRU in `dashboard-board-virtual.js`, plus `dashboard-frames.js` running `virtualReclaim` in `finally` before frame heights arrive), each batch applies signed geometry corrections (`delta = currentCardY - capturedCardY + descendantShift`) against the wrong center anchor or fallback reference, bouncing the viewport up and down while the user tries to read the jumped item.

Existing browser acceptance (`agents-plugin-tool/internal/wsdashboard/testdata/board-viewport-nav-bounce.browser.cjs`) exercised a smooth `WsBoardAnchor.land` call and did not cover the instant `.oq-seg` unresolved-pill click with initially unmeasured/capped frames and staggered height batches.

## Decisions

- **Structural `BoardViewport` navigation-anchor lifecycle fix (`(3532)=a`):** Fix the premature jump-target handoff structurally inside `BoardViewport` and its frame/hydration coordination rather than applying a settle timer or disabling the frame/topic bounds.
  - Rejected: `(3532)=b` ad-hoc delegate without a ticket; `(3532)=c` temporary disable/rollback of `945b33ff1` caps as the primary response.
- **Sticky destination ownership until explicit user input or new navigation (`(3540)=a`):** Keep the clicked jump destination pinned as the active `BoardViewport` reading anchor across all subsequent async height, resize (including late Mermaid/font/image resizes), and hydration passes until the user explicitly scrolls/interacts (via the existing filtered gesture path in `dashboard-board-gesture.js`) or triggers a new navigation; protect the landing region from `virtualReclaim`/frame-cap eviction until initial frame-height/hydration readiness settles (retiring failed/unmounted frames cleanly).
  - Rejected: `(3540)=b` first-height barrier handoff back to the 50% viewport center anchor (secondary Mermaid/font/image resizes after first height could still shift the jumped item).
- **Resilient target identity descriptor (`(3541)=ok`):** Retain a re-resolvable target descriptor (`{key, targetId, selector, fallbackNode, offset}`) alongside `jump.node` in `BoardViewport.land` (`dashboard-board-gesture.js`) so the exact clicked unresolved item survives topic stub hydration and whole-section DOM replacement (`dashboard-board-mount.js`) instead of degrading to card-top fallback (`dashboard-board-scroll.js`).
  - Rejected: holding only a raw DOM node reference.
- **Per-mount iframe measurement generation tracking for reclaim protection (`(3542)=ok`):** Track explicit per-mount measurement generations across queued mounts and landing-region frames (retiring on height apply+commit, iframe error, or unmount) to prevent `dashboard-frames.js` `finally` reclamation from evicting landing-region content mid-expansion, deterministically and CI-safely (`ai-docs/manuals/testing.md`).
  - Rejected: arbitrary `setTimeout` settle delays.
- **Compatibility tier T0 transparent and browser regression coverage (`(3543)=ok`):** Purely client-side `wsdashboard`/`wswhiteboard` JS changes with no wire, protocol, or store schema change (`T0` per `ai-docs/manuals/release-compatibility.md`); extend `board_scroll_update_boundary_browser_test.go` / `testdata/board-viewport-nav-bounce.browser.cjs` plus controller unit tests (`testdata/board-scroll-controller.test.cjs`, `testdata/board-scroll-ownership.test.cjs`, `frontend/src/lib/board-jump.test.ts`).

## Constraints

- **Required manuals (from `AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/testing.md`
- **No arbitrary settle timers:** Navigation ownership transitions and reclaim protection must be driven by explicit DOM/frame/hydration/input lifecycle events, never `setTimeout` delays.
- **Preserve existing gesture filtering:** Keep existing user-input cancellation distinctions in `dashboard-board-gesture.js` (Ctrl-wheel, horizontal-only wheel, inner scroller input, and typing remain filtered; forwarded iframe wheel cancels navigation ownership).
- **Minimal overlap with `261210-feat-ws-whiteboard-partial-csr-hybrid`:** Only `dashboard-board-virtual.js` overlaps (its `boardJsonForget`/`boardJsonAdopt` hooks); keep `dashboard-board-virtual.js` changes cleanly isolated around reclaim protection.
- **Verification environment:** Run Go/Playwright browser suites remotely on `w5090` via `ws/exec.locked(profile: "w5090", ...)` with `ulimit -n 65536` and asset build in the same job (never routine local `go test` on Windows under AhnLab V3).

## Phases

### Phase 1: Explicit `BoardViewport` navigation-anchor lifecycle, reclaim protection, and browser regression tests

Replace immediate instant-jump target relinquishment (`clearJump = true` in `dashboard-board-scroll.js`) with sticky `BoardViewport` destination ownership across asynchronous frame heights, secondary resizes, and topic hydration:
1. **Sticky destination ownership & resilient target descriptor:** Keep the jumped destination pinned via `{key, targetId, selector, fallbackNode, offset}` in `BoardViewport.land` (`dashboard-board-gesture.js`, `dashboard-board-scroll.js`, `dashboard-board-anchor.js`, `dashboard-board-mount.js`) across instant and smooth jumps until explicit user input (preserving existing filtered gesture exclusions) or a subsequent navigation.
2. **Deterministic landing-region reclaim protection:** Track explicit per-mount iframe measurement generations across queued mounts and landing-region frames (`dashboard-frames.js`, `dashboard-frame-cap.js`, `dashboard-board-virtual.js`), retiring on height apply+commit, iframe error, or unmount so `virtualReclaim` / frame-cap eviction cannot strip landing-region content mid-expansion while keeping `dashboard-board-virtual.js` cleanly isolated from `261210-feat-ws-whiteboard-partial-csr-hybrid`'s `boardJsonForget`/`boardJsonAdopt` hooks.
3. **Browser and controller regression tests:** Prove zero scroll bounce/drift across instant `.oq-seg` clicks, staggered frame heights, stub hydration / section replacement, reclaim protection retirement, and user-input cancellation.

Verification expectations:
- Extend `agents-plugin-tool/internal/wsdashboard/testdata/board-viewport-nav-bounce.browser.cjs` (run by `TestBoardScrollUpdateBoundaryBrowser`) and controller unit tests (`testdata/board-scroll-controller.test.cjs`, `testdata/board-scroll-ownership.test.cjs`, `frontend/src/lib/board-jump.test.ts`) to reproduce and assert zero bounce/drift on:
  1. Actual `.oq-seg` unresolved-item instant click (`behavior: "instant"`) landing on a topic with initially unmeasured / frame-capped iframes and staggered `wbDoc: "height"` batches (including above-target growth and frame remount).
  2. Topic stub hydration and whole-section DOM replacement during/after landing (destination re-resolves to the clicked item, not card top or 50% center).
  3. Landing-region reclaim protection (no mid-landing eviction; broken/unmounted frames retire protection cleanly).
  4. Explicit user wheel/pointer/key input cancels destination ownership cleanly (preserving filtered gestures like Ctrl-wheel and typing), and a second navigation supersedes ownership cleanly.
- Remote verification on `w5090` (`ulimit -n 65536`, frontend build + package assets, `go test -count=1 ./internal/wsdashboard -run 'TestBoardScrollUpdateBoundary|TestBoardCenterAnchor|TestBoardHoldScroll'`).

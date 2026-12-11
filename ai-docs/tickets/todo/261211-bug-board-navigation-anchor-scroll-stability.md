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

## Open Decision Queue

Last ID: (3543)

- (3540) [open] [policy] Navigation destination ownership lifetime after instant jump
  - Context: Once `BoardViewport.land` lands on an instant jump target (such as clicking `.oq-seg`), frames in and above the landing region report heights asynchronously, and rich content (Mermaid diagrams, fonts, images) may resize again after initial height.
  - Option a: Sticky destination ownership until explicit user input or new navigation — keep the clicked destination pinned as the active `BoardViewport` reading anchor across all subsequent async height, resize, and hydration passes until the user scrolls/interacts (existing filtered gesture path in `dashboard-board-gesture.js`) or triggers a new navigation; protect the landing region from `virtualReclaim`/frame-cap eviction until initial frame-height/hydration readiness settles (retiring failed/unmounted frames cleanly).
  - Option b: First-height barrier handoff — keep the destination pinned only until landing-region frames report their first `wbDoc: "height"` and stub hydration finishes, then hand off to the 50% viewport center anchor (simpler lifetime, but secondary Mermaid/font/image resizes arriving after first height can still shift the jumped item).
  - Recommendation: a — eliminates late Mermaid/font/image shifts completely without needing a fragile "final layout" heuristic, and limits readiness-barrier tracking strictly to reclaim protection.

- (3541) [open] [technical] Resilient target identity descriptor (`{key, targetId, selector, fallbackNode, offset}`) over raw DOM node reference
  - Retain a re-resolvable target descriptor alongside `jump.node` in `BoardViewport.land` (`dashboard-board-gesture.js`) over holding only a raw DOM reference — survives topic stub hydration and whole-section DOM replacement (`dashboard-board-mount.js`) so the exact clicked unresolved item stays pinned instead of degrading to card-top fallback (`dashboard-board-scroll.js`).

- (3542) [open] [technical] Per-mount iframe measurement generation tracking with error/unmount retirement for reclaim protection over arbitrary settle timeouts
  - Track explicit per-mount measurement generations across queued mounts and landing-region frames (retiring on height apply+commit, iframe error, or unmount) over `setTimeout` delays — deterministic, CI-safe (`ai-docs/manuals/testing.md`), and prevents `dashboard-frames.js` `finally` reclamation from evicting landing-region content mid-expansion.

- (3543) [open] [announced] Compatibility tier T0 transparent (browser-side dashboard JS only) and browser regression coverage extending `board-viewport-nav-bounce.browser.cjs`
  - Cited `ai-docs/manuals/release-compatibility.md` and `ai-docs/manuals/testing.md`: purely client-side `wsdashboard`/`wswhiteboard` JS changes with no wire, protocol, or store schema change (T0); extend `board_scroll_update_boundary_browser_test.go` / `testdata/board-viewport-nav-bounce.browser.cjs` (plus controller unit tests in `testdata/board-scroll-controller.test.cjs` / `board-scroll-ownership.test.cjs` and `frontend/src/lib/board-jump.test.ts`).

## Phases

### Phase 1: Explicit `BoardViewport` navigation-anchor lifecycle, reclaim protection, and browser regression tests

Replace immediate instant-jump target relinquishment (`clearJump = true`) with explicit `BoardViewport` destination ownership across asynchronous frame heights and topic hydration, protect landing-region topics/frames from premature reclamation, and prove zero scroll bounce via Playwright browser regression tests once Open Decision Queue items `(3540)`–`(3543)` are settled.

Verification expectations:
- Extend `agents-plugin-tool/internal/wsdashboard/testdata/board-viewport-nav-bounce.browser.cjs` (run by `TestBoardScrollUpdateBoundaryBrowser`) and controller unit tests (`testdata/board-scroll-controller.test.cjs`, `testdata/board-scroll-ownership.test.cjs`, `frontend/src/lib/board-jump.test.ts`) to reproduce and assert zero bounce/drift on:
  1. Actual `.oq-seg` unresolved-item instant click (`behavior: "instant"`) landing on a topic with initially unmeasured / frame-capped iframes and staggered `wbDoc: "height"` batches (including above-target growth and frame remount).
  2. Topic stub hydration and whole-section DOM replacement during/after landing (destination re-resolves to the clicked item, not card top or 50% center).
  3. Landing-region reclaim protection (no mid-landing eviction; broken/unmounted frames retire protection cleanly).
  4. Explicit user wheel/pointer/key input cancels destination ownership cleanly (preserving filtered gestures like Ctrl-wheel and typing), and a second navigation supersedes ownership cleanly.
- Remote verification on `w5090` (`ulimit -n 65536`, frontend build + package assets, `go test -count=1 ./internal/wsdashboard -run 'TestBoardScrollUpdateBoundary|TestBoardCenterAnchor|TestBoardHoldScroll'`).

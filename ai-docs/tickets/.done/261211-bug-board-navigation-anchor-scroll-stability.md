---
title: "화이트보드 미결 네비게이션 직후 비동기 카드 확장 시 스크롤 상하 튐 수정"
related:
  261210-feat-ws-whiteboard-partial-csr-hybrid: parallel whiteboard partial-CSR work; exact shared edit sites unverified (pending 261210-feat-ws-whiteboard-partial-csr-hybrid)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4e879d8a376b8e5b
sage-review-completeness-reviewed: 4e879d8a376b8e5b
completed: 2026-12-11
---

# Fix Whiteboard Navigation Scroll Bounce Across Asynchronous Card and Frame Expansion

## Background

Clicking the unresolved-item pill (`.oq-seg` in `agents-plugin-tool/internal/wswhiteboard/assets/pill.js`) or other instant jump triggers navigates via `wbHistory.navigate(el, {behavior: "instant"})` -> `WsBoardAnchor.land` -> `BoardViewport.land` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js`).

On the very first instant placement, `dashboard-board-scroll.js` sets `clearJump = true`, immediately relinquishing the clicked target node before asynchronous document iframe height reports (`doc-frame.js` `ResizeObserver` `wbDoc: "height"` -> `dashboard-frames.js`) or topic stub hydration (`dashboard-board-virtual.js`) complete. `dashboard-board-gesture.js` retains only the card key (`landedKey`) and immediately recaptures a replacement reading anchor from `elementsFromPoint` at the 50% viewport center line (`dashboard-board-anchor.js`).

As frames remount and report staggered heights (amplified heavily by `945b33ff1`'s 12-frame soft eviction cap in `dashboard-frame-cap.js` and 20-record soft topic LRU in `dashboard-board-virtual.js` (protected content can exceed both; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frame-cap.js#L59-L85`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js#L112-L123`), plus `dashboard-frames.js` running `virtualReclaim` in `finally` before frame heights arrive), each batch applies signed geometry corrections (`delta = m.cardY(hold.index) - hold.cardY + hold.shift`; `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-scroll.js#L103-L105`) against the wrong center anchor or fallback reference, bouncing the viewport up and down while the user tries to read the jumped item.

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
- **Landing region = destination card plus cards intersecting the viewport at landing (`(3550)`, technical, auto-confirmed from design review):** Reclaim/frame-cap protection covers the destination card and every card intersecting the viewport when the jump lands, and ends when its per-mount generations retire or when destination ownership ends (user input or superseding navigation), whichever comes first, keeping the protected set bounded per `ai-docs/manuals/performance.md`.
  - Rejected: destination card only - visible neighbor frames above the target could still be evicted and remount, re-creating above-target height shifts during landing; the whole topic - unbounded protection that defeats `945b33ff1`'s caps.
- **Compatibility tier T0 transparent and browser regression coverage (`(3543)=ok`):** Purely client-side `wsdashboard`/`wswhiteboard` JS changes with no wire, protocol, or store schema change (`T0` per `ai-docs/manuals/release-compatibility.md`); extend `board_scroll_update_boundary_browser_test.go` / `testdata/board-viewport-nav-bounce.browser.cjs` plus controller unit tests (`testdata/board-scroll-controller.test.cjs`, `testdata/board-scroll-ownership.test.cjs`, `frontend/src/lib/board-jump.test.ts`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Required manuals (from `AGENTS.md` Implementation Conventions):**
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/live-ui-workflow.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/testing.md`
- **No arbitrary settle timers:** Navigation ownership transitions and reclaim protection must be driven by explicit DOM/frame/hydration/input lifecycle events, never `setTimeout` delays.
- **Preserve existing gesture filtering:** Keep existing user-input cancellation distinctions in `dashboard-board-gesture.js` (Ctrl-wheel, horizontal-only wheel, inner scroller input, and typing remain filtered; forwarded iframe wheel cancels navigation ownership).
- **Minimal overlap with `261210-feat-ws-whiteboard-partial-csr-hybrid`:** Exact shared sites are unverified: `rg -n "boardJsonForget|boardJsonAdopt" agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` returns no matches at HEAD (pending 261210-feat-ws-whiteboard-partial-csr-hybrid); keep `dashboard-board-virtual.js` changes cleanly isolated around reclaim protection.
- **Verification environment:** Run Go/Playwright browser suites remotely on `w5090` via `ws/exec.locked(profile: "w5090", ...)` with `ulimit -n 65536` and asset build in the same job (never routine local `go test` on Windows under AhnLab V3).

## Prior Decisions

- 261208-feat-ws-dashboard-stream-single-parse-and-dom-memory-bounds (2026-12-11, Resolution): "All three phases landed on impl/develop/avoid-diner-crave: single-parse rail/regions, rowresume/rowdelta=2 reconnect deltas, and bounded virtualStore/doc-frame/rail-source/entry-window retention." — bearing: constrains
- 738b63c1ca (2026-12-10, commit): "LRU eviction creates stub sections even when the server initially sent full topics." — bearing: constrains
- 1893571768 (2026-12-08, commit): "Owner (2985)=a approved fixing the 3 center-line anchor defects on impl/develop/board-scroll-center-anchor-fixes while keeping 8cf632480 top-edge scrollTop <= EPS suppression intact." — bearing: constrains
- 83ef4d0017 (2026-12-05, commit): "Preserved develop Overview translucent overlay exclusions, sticky-header 0-dH fixes, flowJump + bootFrameGen/resetCol/wsReadPhase, LoAF stubSettle batching, and navNow MOUNTING guard." — bearing: constrains
- 8cf6324804 (2026-12-05, commit): "Suppressing pickHeld when top <= EPS prevents cold-booted scrollTop=0 boards from anchoring onto mid-viewport cards and drifting down during initial frame hydration" — bearing: constrains
- 261202-refactor-ws-dashboard-board-viewport-controller (2026-12-03, commit): "Enforced pure MEASURE -> COMPUTE -> APPLY -> PUBLISH frame pipeline" — bearing: constrains
- 261201-feat-ws-board-single-scroll-controller (2026-12-02, commit): "Reuse the shared sampled scroll frame and projected bounds to retain zero geometry reads in native handlers and the ordinary one-top-read budget." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names seven wsdashboard assets and existing browser/controller tests. |
| scope.surface | cross-module | BoardViewport coordinates wsdashboard frame lifecycle with wswhiteboard pill.js and doc-frame.js. |
| scope.new_public_symbol | no | Phase 1 extends existing BoardViewport.land and WsBoardAnchor APIs; no new public API specified. |
| scope.new_type_contract | yes | Decision 3541 target descriptor: key, targetId, selector, fallbackNode, offset; Decision 3542 per-mount generations. |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/testdata/board-viewport-nav-bounce.browser.cjs and agents-plugin-tool/frontend/src/lib/board-jump.test.ts exist. |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js#L493-L503 and dashboard-board-scroll.js#L90-L105 provide land and geometry ownership. |
| complexity.side_effect_risk | high | Sticky ownership and reclaim protection change scrolling and frame retention across hydration and repeated navigation. |
| risk.correctness | high | Target identity must survive replacement while generations retire on height commit, error and unmount. |
| risk.fit | moderate | Existing viewport frame pipeline must coordinate with frame cap and topic reclaim; CSR edit sites remain unverified. |
| risk.test | high | Real pill clicks, staggered measurements, replacement, eviction and filtered input require browser coverage. |
| risk.security_or_contract | moderate | T0 client-only scope preserves wire/store formats but changes navigation ownership and resource retention contracts. |

## Phases

### Phase 1: Explicit `BoardViewport` navigation-anchor lifecycle, reclaim protection, and browser regression tests

Replace immediate instant-jump target relinquishment (`clearJump = true` in `dashboard-board-scroll.js`) with sticky `BoardViewport` destination ownership across asynchronous frame heights, secondary resizes, and topic hydration:
1. **Sticky destination ownership & resilient target descriptor:** Keep the jumped destination pinned via `{key, targetId, selector, fallbackNode, offset}` in `BoardViewport.land` (`dashboard-board-gesture.js`, `dashboard-board-scroll.js`, `dashboard-board-anchor.js`, `dashboard-board-mount.js`) across instant and smooth jumps until explicit user input (preserving existing filtered gesture exclusions) or a subsequent navigation. The existing `armDeadman` `setTimeout(DEADMAN_MS)` in `dashboard-board-gesture.js` (which today sets `jump = null; mode = READING` for armed smooth jumps) may only retire the glide/input-arming phase and hand off to the sticky destination descriptor; it must not end destination ownership.
2. **Deterministic landing-region reclaim protection:** Track explicit per-mount iframe measurement generations across queued mounts and landing-region frames (`dashboard-frames.js`, `dashboard-frame-cap.js`, `dashboard-board-virtual.js`), retiring on height apply+commit, iframe error, or unmount, and dropping all remaining protection when destination ownership ends (Decision `(3550)` defines the protected landing region), so `virtualReclaim` / frame-cap eviction cannot strip landing-region content mid-expansion while keeping `dashboard-board-virtual.js` cleanly isolated from `261210-feat-ws-whiteboard-partial-csr-hybrid`'s planned integration (exact hooks unverified; pending 261210-feat-ws-whiteboard-partial-csr-hybrid).
3. **Browser and controller regression tests:** Prove zero scroll bounce/drift across instant `.oq-seg` clicks, staggered frame heights, stub hydration / section replacement, reclaim protection retirement, and user-input cancellation.

Verification expectations:
- Extend `agents-plugin-tool/internal/wsdashboard/testdata/board-viewport-nav-bounce.browser.cjs` (run by `TestBoardScrollUpdateBoundaryBrowser`) and controller unit tests (`testdata/board-scroll-controller.test.cjs`, `testdata/board-scroll-ownership.test.cjs`, `frontend/src/lib/board-jump.test.ts`) to reproduce and assert zero bounce/drift on:
  1. Actual `.oq-seg` unresolved-item instant click (`behavior: "instant"`) landing on a topic with initially unmeasured / frame-capped iframes and staggered `wbDoc: "height"` batches (including above-target growth and frame remount).
  2. Topic stub hydration and whole-section DOM replacement during/after landing (destination re-resolves to the clicked item, not card top or 50% center).
  3. Landing-region reclaim protection (no mid-landing eviction; broken/unmounted frames retire protection cleanly).
  4. A late secondary resize (e.g. Mermaid/font/image growth above or inside the target) after initial frame-height commit and reclaim-protection retirement keeps the clicked item pinned with zero drift while no user input or new navigation has occurred.
  5. Explicit user wheel/pointer/key input cancels destination ownership cleanly (preserving filtered gestures like Ctrl-wheel and typing), and a second navigation supersedes ownership cleanly.
  6. Reclaim protection is released when destination ownership ends even if a protected frame never reports height.
  7. A smooth jump whose `armDeadman` fires keeps the destination pinned afterwards.
- Remote verification on `w5090` in one job (`ulimit -n 65536`, frontend build + package assets, then `go test -tags browser -count=1 ./internal/wsdashboard -run 'TestBoardScrollUpdateBoundary|TestBoardCenterAnchor|TestBoardHoldScroll'`, `go test -count=1 ./internal/wsdashboard -run 'TestBoardScrollControllerContracts'` for the `.cjs` controller suites, and `npm test` in `agents-plugin-tool/frontend` for `board-jump.test.ts`).

### Result (f053c9904a) - 2026-12-11

Landed on `impl/develop/oboe-cope-audio` (`6cb29b5f1c..f053c9904a`; commits `a32cb09ea2`, `e4a4789166`, `1995dc0a4a`, `f053c9904a`).

- **Sticky destination (`dashboard-board-gesture.js`, `dashboard-board-scroll.js`):** `BoardViewport.land` records a destination descriptor `{key, targetId, selector, fallbackNode, offset}`. MEASURE re-resolves it every frame: first the live node, then `targetId`, then a selector scoped to the card that skips hidden or closed-`<details>` duplicates. An unresolved placeholder keeps the last relative offset until it hydrates.
  - **Frame planning:** `vpComputeFrame` has a destination branch between the jump branch and the held anchor. It plans an instant, non-forced write to `cardY + relative - offset`. While the destination is active, the center-line `held` anchor is never captured, including in `beginUpdate`.
  - **What ends ownership:** accepted user input, foreign scroll attribution (from `onScroll` or the frame's echo-mismatch check), `goTop`, a non-still select, a new `land`, `clearRuntime`/`reset`/`suspend`/`dispose`, the card leaving the board, and the board leaving free mode.
  - **Deadman:** `armDeadman` now only retires the glide phase and hands the position to the destination.
  - **Test accessor:** `BoardViewport.destination()` exposes the descriptor.
- **Landing guard (`dashboard-frame-cap.js`, `dashboard-frames.js`, one line in `dashboard-board-virtual.js`):** the first frame that processes a land registers the destination card and the cards visible at the target top. Their pending frames get per-mount measurement generations (`wbMeasureGen`).
  - **What it blocks:** `frameCapProtected` and `virtualReclaim` (one isolated `boardLandingHoldsKey` skip line) do not evict guarded content.
  - **How generations retire:** a height apply followed by `commitUpdate`, an iframe `error`, unmount, or a mount-slice skip. Retirement is terminal per mount generation (`wbRetired`); a remount gets a fresh generation.
  - **Release:** the guard is released when its pending entries drain or when ownership ends, whichever comes first. Release schedules a deferred frame-cap reclaim when more than 12 frames are loaded. No settle timers were added and no caps were disabled.
- **Forwarded iframe wheel fix (`dashboard-frames.js`):** forwarded iframe `wheel` messages called `anchorCancelProg`, which is defined nowhere in the repo. That was dead code at base, so a wheel over an iframe never cancelled ownership. They now route through the existing `BoardScroll.input`, and the gesture filters are unchanged. A controller test stub that injected the obsolete hook was corrected.
- **Tests:**
  - `board-viewport-nav-bounce.browser.cjs`: scenarios 1–7 at both viewport sizes. They use the shipped pill `.oq-seg` handler, `navigate`, `jump` and silent iframe mounts through opt-in extensions in `board-scroll-update-boundary-fixture.cjs`.
  - `board-scroll-ownership.test.cjs` and `board-scroll-controller.test.cjs`: destination lifecycle and filtered versus accepted input.
  - `frame-cap.test.cjs`: generations, error before the first land, land → error → second land, remount, and automatic reclaim from 15 frames back to 12.
  - `board-jump.test.ts`: the clicked item reaches `anchor.land` after stub hydration.

Verification (w5090, `ws/exec.locked`):

- **Integrated run at `f053c9904a`:** frontend build and package assets, then `go test -tags browser -count=1 ./internal/wsdashboard -run 'TestBoard.*Contracts|TestFrameCapClient|TestBoardVirtual|TestBoardScrollUpdateBoundary|TestBoardCenterAnchor|TestBoardReadingRestore|TestBoardScrollStability'`. 17/17 Go suites passed with 0 failures and 0 skips.
- **Frontend `npm test`** (Playwright enabled): 3115 passed, 0 failed, 0 skipped. 0 warnings.
- **Stability:** `-count=3` on `TestBoardScrollUpdateBoundaryBrowser` passed 3/3, with all 14 new scenario cases passing in 4 total runs (at `1995dc0a4a`).
- **Baseline check:** with the production assets from `6cb29b5f1c` overlaid, scenarios 1 and 2 fail at both viewport sizes, drifting 308px and 289px.
- **Pre-existing failures:** `TestBoardHoldScrollBrowser` (the `.n` chip at `board-hold-scroll.browser.cjs:61`) and `TestBoardScrollP1FixesBrowser` (`outerReads=1` at `:440`) fail identically at base `6cb29b5f1c` in an isolated w5090 checkout. They are out of scope for this ticket.

Decisions:

- **Contract runners:** they require the `browser` build tag, so the controller `.cjs` suites ran under `-tags browser` and not the plain `go test` named above.
- **Untouched files:** `dashboard-board-anchor.js` and `dashboard-board-mount.js` are unchanged. The descriptor re-resolves across hydration and whole-section replacement without hooks there.
- **Center-anchor fixture:** its `reading()` helper now hands off through a real accepted wheel event after navigation. No assertion values changed.
- **Hidden-card records:** `virtualReclaim` has no deferred trigger. Records retained above its cap stay limited to the landing keys and are reclaimed on the next existing trigger (store insert, search end, or the `boardJump` `finally`).
- **Review:** lite review (correctness plus performance) raised two Important guard findings: re-enrolment of failed generations and no reclaim after release. Both were fixed in `f053c9904a` with regression tests.


## Resolution (2026-12-11)

Sticky BoardViewport destination descriptor + per-mount landing guard; browser scenarios 1-7 (f053c9904a).

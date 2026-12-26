---
title: 입력창 멘션 동기화(syncHostMention) DOM 순회·강제 레이아웃 최적화
sage-review-design: completed
sage-review-completeness: completed
related:
  261212-bug-whiteboard-scroll-and-switch-layout-batching: predecessor that deferred this syncHostMention traversal work under (3587)=a
  261212-bug-session-switch-responsiveness-and-deferred-hydration: Result follow-up names the hostMention/syncHostMention forced-layout stacks on session swap
  261224-bug-composer-unfocused-caret-insertion-order: caret semantics (7276) in the same file that this change must preserve
sage-review-design-reviewed: 54ca2a0336e5125a
sage-review-completeness-reviewed: 54ca2a0336e5125a
promoted: 2026-12-26
completed: 2026-12-26
---

# Optimize syncHostMention DOM Traversal and Forced Layout

## Background

The composer selection-mention path re-evaluates the host selection on ordinary selection changes and positions the floating mention action. The current path walks selected DOM content, checks computed styles and client rects, creates clipped fragments, and then reads frame geometry before writing the button position. On large composer/whiteboard documents or rapid caret and input activity, this can produce unnecessary full-DOM traversal and interleaved layout work.

This is the second of the two confirmed real-impact frontend performance todo tickets. It addresses the unclosed `syncHostMention` DOM traversal gap previously noted under `(3587)` while deferring speculative refactors until post-v0.55.9 metrics.

## Verified Source Evidence

Re-grounded against `develop` on 2026-12-26 (line anchors refreshed; the gap is still live).

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js#L2-L5` defines `endRect`, which reads `Range.getClientRects()` and falls back to `getBoundingClientRect()` for the final mention anchor. Selection-container and entry helpers (`selectionContainer`, `entryAt`, `selEl`) live in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections-scope.js#L36-L44`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js#L10-L80` implements `selectionMentions`. At `#L11` it collects every board `[data-entry]` through `boardQ` and filters them with `Range.intersectsNode`. The non-entry `.wsv-cam-viewport` fallback (`#L13-L50`) recursively copies selected nodes, reads `getComputedStyle` at `#L25`, `#L31`, and `#L40`, clones nodes, and inserts line-break text. The entry path (`#L54-L76`) walks every text node under the range's common ancestor with a `TreeWalker` and calls `closest(...)` plus `el.getClientRects()` (`#L60`) per text node.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.js#L327-L332` defines `boardBoxes`, `boardQ` (concatenates a query over every board box), and `inBoard` (a `contains` check per box).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js#L83-L97` implements `hostMention`. It already returns early, before any traversal, for a missing board region, a collapsed or empty selection (`#L85`), anchors outside the board (`#L87`), diagram-only selections (`#L89`), and a focused board `TEXTAREA`/`INPUT`/contenteditable (`#L90`). Only non-collapsed board selections reach `selectionMentions` (`#L93`) and `endRect` (`#L95`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js#L298-L313` implements `hideMention`. `#L315-L352` implements `placeMention`, which reads the iframe's `getBoundingClientRect()` (`#L319`), writes `mbtn.hidden` (`#L348`), then reads `mbtn.offsetWidth`/`offsetHeight` (`#L349`) before writing `style.left`/`style.top` (`#L350-L351`). That is a write-then-read forced layout inside one call.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js#L413-L419` defines `syncHostMention`. It clears the `mraf` token, exits for a locked mention, calls `hostMention`, and then either places the mention or hides a non-frame mention.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections.js#L528-L531` coalesces document `selectionchange` into one `requestAnimationFrame(syncHostMention)` per frame. The `follow` function at `#L540-L545` is bound to capture-phase `scroll` (`#L546`) and `resize` (`#L547`), and re-runs `hostMention` and `placeMention` whenever a non-locked, non-frame `mpend` exists.
- A separate cheap `selectionchange` listener in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-selections-frames.js#L36-L42` only releases the held host selection and does no traversal.
- Shared layout scheduler: `agents-plugin-tool/internal/wswhiteboard/assets/layout-phase.js#L255-L263` defines `wsReadPhase`, `wsWritePhase`, `wsPostWriteRead`, and `wsLayoutFlush`. It is bundled into `dashboard.js` as `wb/layout-phase.js` (`agents-plugin-tool/internal/wsdashboard/asset_source_test.go#L46`), and `ai-docs/manuals/frontend-authoring.md#L114` requires one scheduler instance per document through `wsReadPhase`/`wsWritePhase`.
- The served `dashboard-composer-selections.js` is the concatenation of `-scope.js`, the main file, and `-frames.js` (`agents-plugin-tool/internal/wsdashboard/testdata/asset-source.cjs#L90`). There is no TypeScript source for these functions (an empty search for `selectionMentions|syncHostMention|hostMention` under `agents-plugin-tool/frontend/src`).
- A repo-wide search found `syncHostMention` only at its definition and the local `selectionchange` scheduling. No dedicated `syncHostMention` performance or layout-thrash test exists.
- Existing coverage and name-based source extractors that a refactor must keep working (or update in the same change):
  - `agents-plugin-tool/internal/wsdashboard/wbmention_test.go#L41-L52`: `TestBoardMentionFromSelection` extracts the named functions `mentionOf`, `selEl`, `selectionContainer`, `entryAt`, `itemIdAt`, `endRect`, `selectionMentions`, `hostMention`, `frameMention`, `validMentions`, `saveMention`, `refreshSelectionChip`, `releaseSelection`, and `addMention`. Its checks at `#L124-L273` cover item, card, and entry splitting, collapsed and hidden exclusion, diagrams, and pinned panels.
  - `agents-plugin-tool/internal/wsdashboard/testdata/selection-capture.browser.cjs#L7`: slices the source from `  function selectionMentions(` to `  // hostMention`. It is run by `agents-plugin-tool/internal/wsdashboard/selection_capture_browser_test.go#L35`.
  - `agents-plugin-tool/internal/wsdashboard/testdata/board-free-canvas-contracts-0.cjs#L6`: matches `  function hideMention(keep) {` by regex.
  - `agents-plugin-tool/internal/wsdashboard/testdata/composer-note-chips.test.cjs`: run by `agents-plugin-tool/internal/wsdashboard/note_typing_test.go#L23`.
  - None of these assert traversal bounds or forced-layout read/write ordering.

## Decisions

- `(4703)=a` (Owner confirmed): Register focused real-impact frontend tickets for whiteboard `morphBoard` selection loss, dead `wbHoldSelection` cleanup, and composer `syncHostMention` DOM traversal; defer speculative items (VRM worker migration, file splits, and single-large-row split) until post-v0.55.9 real metrics.
- This is the second of the two confirmed real-impact frontend performance todo tickets, addressing the unclosed `syncHostMention` traversal gap under `(3587)`; speculative refactors remain deferred until post-v0.55.9 metrics.
- `(4769)=ok` (Owner confirmed): Use a fast-path early exit, bounded/incremental anchor inspection, and batched read-before-write scheduling in `syncHostMention`, eliminating full-DOM re-traversal and interleaved forced synchronous layout reads on ordinary typing/caret moves while preserving exact mention-chip and selection semantics. Rejected: rewriting the entire composer editor architecture.
- `(4770)=ok` (Owner confirmed): Add dedicated unit/DOM regression and layout-thrash guard tests for `syncHostMention` covering large composer documents, rapid caret/input events, mention insert/edit/remove, and zero behavior regressions under unified wait criteria. Rejected: relying only on broad existing composer coverage.
- `(4771)=ok` (Owner confirmed): Place this ticket at `todo/261215-perf-composer-synchostmention-dom-traversal.md`, retain the pure-T0 compatibility and stop-and-re-grade rule, preserve post-v0.55.9 backlog ordering, matching frontend/testing/performance manuals, compatibility governance, and host-neutral verification.
- Compatibility verdict: pure T0. The intended change preserves the existing local selection/mention contract and makes no daemon/MCP/store/config schema change. If implementation requires any cross-version wire, store, or config-schema break, stop implementation and re-grade compatibility before proceeding.
- `(8620)` (auto-confirmed, technical): The before/after baseline covers three paths besides ordinary typing and caret moves: non-collapsed board selections (drag-extend and shift+arrow extend), the scroll/resize `follow` re-run, and the session-swap forced-layout stack recorded by prior tickets. Collapsed and focused-field selections already exit `hostMention` before any traversal (`#L85`, `#L90`), so measuring typing and caret alone would show a near-zero baseline and miss the documented cost. Rejected: measuring only typing and caret moves.
- `(8621)` (auto-confirmed, announced): Route the read-before-write batching required by `(4769)` through the shared per-document `wsReadPhase`/`wsWritePhase` scheduler (`ai-docs/manuals/frontend-authoring.md#L114`; `agents-plugin-tool/internal/wswhiteboard/assets/layout-phase.js#L260-L262`), including the `placeMention` write-then-read of `mbtn.offsetWidth`/`offsetHeight`. Rejected: a bespoke `requestAnimationFrame` read/write split.
- `(8622)` (auto-confirmed, announced; Sage completeness/design review): Acceptance gates. (a) Correctness: mention output stays equivalent, so every existing `TestBoardMentionFromSelection` case and `selection-capture.browser.cjs` assertion passes unchanged. (b) Forced layout: when the selection mention syncs, at most one scheduler read pass per flush (`schedulerMaxPerFlush <= 1`), and no unscheduled forced layout on the scroll `follow` path (`ai-docs/manuals/frontend-authoring.md#L359-L377`). (c) Traversal cost: the target is set from the `(8620)` baseline per `ai-docs/manuals/performance.md` and recorded in `### Result`. Rejected: fixing an absolute numeric traversal ceiling before the baseline is measured.
- `(8623)` (auto-confirmed, technical; Sage design review): Once the work is scheduled, re-evaluate the `mpend.locked` early exit and the hide/place choice inside the write step, so that a stale `hostMention` read never places or hides the chip after the selection or lock state has changed. Pass an explicit `job` key to `wsReadPhase`/`wsWritePhase`. This dedupes repeated `follow` runs on scroll and keeps the steps off the anonymous `lpSessionOwner`, which a session swap cancels (`agents-plugin-tool/internal/wswhiteboard/assets/layout-phase.js#L254-L258`). Rejected: anonymous unkeyed scheduler steps.

## Constraints

- The `agents-plugin-tool/` path is a shipped surface; follow `ai-docs/manuals/shipped-surface-boundary.md` and keep downstream-facing text host-neutral.
- The `agents-plugin-tool/` implementation is bound to `ai-docs/manuals/performance.md`; decide by measurement, avoid repeated full-collection sweeps on hot interaction paths, and report before/after latency, layout-read, and traversal-cost evidence for representative large documents.
- Desktop/assets and any new or modified Go/support tests under `agents-plugin-tool/` follow `ai-docs/manuals/testing.md`; Go correctness waits use `wstestutil.Wait`, `WaitSignal`, `WaitContext`, or `WaitDeadline`, with `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- The dashboard asset paths are governed by `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, and `ai-docs/manuals/live-ui-workflow.md`; preserve classic-script boundaries, canonical UI tokens, live-source workflow, and generated-asset parity if generated assets are touched.
- The internal dashboard assets also fall under `ai-docs/manuals/release-compatibility.md`; preserve the pure-T0 verdict and stop-and-re-grade rule.
- Unified wait criteria are mandatory: no fixed `page.waitForTimeout` sleeps, no per-test timeout literals, and condition-based waits only in JS/TS/Playwright; Go tests use the shared `wstestutil.Wait*` primitives, `TestTestwaitRatchet`, and `TestWindowsTestStaticGuards`.
- Follow fast-verification-first FE policy `(3807)=a`: run the frontend build and verify, generated-asset parity when applicable, the static frontend contract gate, focused composer tests, and a live visual check for mention placement/caret behavior.
- Before heavy verification, inspect local `exec.lock_profiles` through `ws/config.get` or `local-machine-context.local.md`. If none is configured, use local `ws/exec.locked` with `profile` omitted; do not encode a machine-specific profile name in this ticket.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Keep the function names that the existing tests extract by name (`selectionMentions`, `hostMention`, `endRect`, `hideMention(keep)`, and the rest of the `wbmention_test.go#L52` list), plus the `  // hostMention` comment boundary used by `selection-capture.browser.cjs#L7`. If any of them is renamed or split, update the extractor in the same change.
- Preserve the provenance invariant at `dashboard-composer-selections.js#L6-L9`: locator and item provenance come only from host-owned entry wrappers, never from authored references or frame messages.

## Prior Decisions

- 261212-bug-whiteboard-scroll-and-switch-layout-batching (2026-12-12, Decisions): "(3587) (confirmed a): Keep Phase 1 strictly focused on whiteboard scroll and view/topic-switch geometry paths ... and defer dashboard-composer-selections.js (syncHostMention() / hostMention()) selection-capture DOM traversal" — bearing: supports
- 261212-bug-session-switch-responsiveness-and-deferred-hydration (2026-12-13, Result Follow-ups): "The livepeer swap still forces up to 7 layouts on a loaded host. The extra stacks come from hostMention via syncHostMention and from measure via wsLayoutFlush." — bearing: supports
- 261202-feat-ws-dashboard-loaf-swap-stream-perf (2026-12-03, Result): "The final forced-layout stacks are retained in the trace ... hostMention@dashboard-a5f333a6e1d7b33eede5003e.js:17041 through syncHostMention:17205" — bearing: supports
- 261215-bug-whiteboard-morphboard-selection-loss-and-hold-flag (2026-12-16 dropped, Decisions): "(4703)=a (Owner confirmed): Register focused real-impact frontend tickets for whiteboard morphBoard selection loss, dead wbHoldSelection cleanup, and composer syncHostMention DOM traversal" — bearing: supports
- 261224-bug-composer-unfocused-caret-insertion-order (2026-12-24, Decisions): "(7276) Unify all external composer insertions to follow saved caret, always advance saved caret after insertion, and reset stale caret state on composer clear/send" — bearing: constrains
- da2583b4bf (2026-12-06, commit): "T0: client-only stacking and provenance fallback; no stored or wire schema changes. Keep source-window and docKey validation unchanged and preserve arbitrary mockup iframe behavior." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard-composer-selections.js plus new dedicated test files and possibly the name-based extractors in wbmention_test.go, selection-capture.browser.cjs, and board-free-canvas-contracts-0.cjs |
| scope.surface | internal | classic-script closure functions hostMention, selectionMentions, placeMention, and syncHostMention with no exported window API; the window.WsBoardSelection API in -frames.js is untouched |
| scope.new_public_symbol | no | optimization stays inside the selections closure; the shared wsReadPhase and wsWritePhase scheduler is reused, not added |
| scope.new_type_contract | no | the mention object shape from mentionOf and the pending object fields m, ms, x, y, and frame are unchanged |
| scope.test_surface | new-files | decision (4770) requires dedicated syncHostMention regression and layout-thrash tests; the existing wbmention_test.go and selection-capture.browser.cjs stay as regression coverage |
| complexity.reuse_points | confirmed | wsReadPhase, wsWritePhase, and wsPostWriteRead at layout-phase.js lines 260-262; the function extraction harness at wbmention_test.go line 52; the browser harness selection-capture.browser.cjs |
| complexity.side_effect_risk | moderate | syncHostMention drives hideMention, which resets the board popup and calls WsBoardVirtual.markExemptDirty, and follow runs on every capture-phase scroll; deferred placement can reorder against the lockMention and openSelectionMemo flows |
| risk.correctness | moderate | exact mention text depends on clipped visible text nodes, collapsed-entry and script exclusion, and cross-entry splitting; bounded or incremental inspection risks stale or partial text, though about 25 named cases in wbmention_test.go guard it |
| risk.fit | moderate | must use the per-document wsReadPhase and wsWritePhase scheduler per frontend-authoring.md line 114 and respect the pure-scroll forced-layout gate in frontend-authoring.md lines 359-377 for the scroll follow path |
| risk.test | moderate | layout-thrash guards need headless browser instrumentation that counts forced layouts with condition-based waits only; jsdom-style extraction harnesses cannot observe layout |
| risk.security_or_contract | moderate | the provenance invariant at dashboard-composer-selections.js lines 6-9 must survive traversal changes; the pure-T0 verdict holds with no wire, store, or config change |

## Phases

### Phase 1: Optimize host-mention synchronization

Optimize `syncHostMention` while preserving exact mention-chip, selection, popup-placement, and caret semantics. Add the dedicated unit/DOM regression and layout-thrash guard coverage specified by the confirmed test decision, including large documents, rapid selection/input events, and mention insert/edit/remove. Keep speculative editor architecture refactors out of scope.

Implementation notes:

- Route reads and writes through the shared scheduler according to `(8621)`.
- Re-check the lock state and the hide/place choice inside the write step, and use an explicit job key, according to `(8623)`.
- Keep the name-based test extractors listed under Constraints working.
- Acceptance follows `(8622)`.

Verification must include focused composer test files/filters, frontend build and `npm run --prefix agents-plugin-tool/frontend verify`, generated-asset parity when generated assets are touched, the `internal/frontendcontract` static gate, applicable focused Go tests, and a live visual check of mention placement and caret behavior. Record the measured before/after evidence in this phase's `### Result`: traversal cost (nodes visited and `intersectsNode` calls), forced-layout count with attributed stacks, and `syncHostMention` latency on a representative large board document. Cover each path named in `(8620)`: typing and caret moves, non-collapsed drag/shift-extend selections, scroll/resize `follow`, and session swap. Separate pre-existing baseline failures from regressions.

Phase 1 is done when all of the following hold:

- Every verification command listed above passes, or each failure is shown to be a pre-existing baseline failure.
- The `(8622)` acceptance gates hold.
- The `### Result` records the before/after evidence for every `(8620)` path.

### Result (71640c347d) - 2026-12-26

What landed (range `6f52372caf..71640c347d`):

- `dashboard-composer-selections.js`: the `selectionchange`, capturing scroll/resize `follow`, and direct `placeMention` paths now only record intent bits (`MSYNC`/`MFOLLOW`/`MPLACE`). Each queues one keyed `wsReadPhase(readHostMention, mjob)`. The read step reads the selection, the frame rect, and the chip size. Its `wsWritePhase(writeHostMention)` re-checks `mpend` identity and the lock against the read snapshot and requeues on a mismatch `(8623)`. `placeMention` keeps its synchronous state (`mpend`, `mbtn.hidden`, provisional `screenX`), and its geometry follows in the next phase pair. A chip that was hidden, or that now shows a different mention, stays `visibility:hidden` until `placeAt` positions it. The file has no rAF left.
- `selectionMentions` is a bounded `TreeWalker` walk from the range start to the first node past the range end, with a per-call, per-parent text verdict cache. There is no board-wide `[data-entry]` sweep and no full common-ancestor walk. The diagram fallback builds a string instead of cloning detached DOM. Provenance still comes only from host-owned entry wrappers.
- `dashboard-composer-selections-scope.js`: `mjob = {owner, key: "host-mention"}`. Session reset calls `wsLayoutScheduler.cancelOwner(mjob.owner)` and clears `mbits`; this replaces `cancelAnimationFrame(mraf)`.
- frontendcontract: the `raf (top)` row and four `scroll-listener-read` rows for this file are retired, and `scroll-listener (top)` became a designated adapter. `DebtCeiling` went from 240 to 234 (lowered only).
- New gate: `TestHostMentionSyncBrowser` (`testdata/host-mention-sync.browser.cjs`). It loads the real dashboard page in headless Chromium on a large synthetic board (7 topics x 200 entries, grown to 30 topics for the scale check). It counts `intersectsNode` and `nextNode`, traces forced layouts with CDP, and attributes their stacks. Its assertions:
  - typing and caret moves traverse nothing;
  - every path has zero unscheduled mention-path layouts and `schedulerMaxPerFlush <= 1`;
  - traversal stays at or below 400/400 per path;
  - scroll and resize really re-run the follow sync;
  - one sync costs about the same on the 1x and 4x boards;
  - the chip settles at the independently computed range end, and quote insert, memo edit, and hide behave as before.
- Harnesses updated for dependency injection only; no assertion changed in `TestBoardMentionFromSelection` or `selection-capture.browser.cjs` (gate (a)). `selection-capture.browser.cjs` now injects `inBoard`. The `wbmention_test.go` fake walker yields elements and supports `currentNode`. `session-swap-audit-bootstrap-composer.test.cjs` now asserts the scheduler is cancelled on reset. The `selection_composer_test.go` runtime now loads `dashboard-layout-answers.js`, `layout-phase.js`, and the `assetsSkewed` declaration; these were missing before this ticket. The chip fixture extractor now includes the split helpers.

Before (base `6f52372caf`) and after (head), headless Chromium, same harness:

| `(8620)` path | intersectsNode / nextNode before | after | Forced layouts on the mention path |
|---|---|---|---|
| typing + caret | 0 / 0 | 0 / 0 | none |
| drag (non-collapsed, 3 entries) | 19634 / 8421 | 189 / 161 | before: 1 unscheduled (`placeMention` `offsetWidth` after its write, called from `syncHostMention`); after: 0 |
| shift-extend (12 keys) | 2602 / 1202 | 36 / 34 | after: 0, `schedulerMaxPerFlush` 0 |
| rapid burst (41 changes in one task) | 2602 / 1202 | 33 / 31 | after: 0 |
| scroll follow (10 steps) | 26010 / 12020 | 320 / 310 | after: 0 unscheduled, `schedulerMaxPerFlush` 1; scroll event dispatch 22.3 ms -> 1.9 ms |
| resize follow (4 events) | 10418 / 4808 | 46 / 31 | after: 0 |
| drag on the 4x board | 58082 / 8421 (grows with the board) | 237 / 161 | after: 0 |
| one programmatic sync, 1x vs 4x board | grows with the board (`boardQ` sweep) | 33 / 31-34 at both sizes | 0 |
| session swap (`TestSwapForcedLayoutsBrowser`) | 6 / 8 / 6 forced layouts per swap (limit 5), FAIL | 5 / 8 / 6 and 5 / 9 / 6, FAIL | none attributed to `hostMention`/`syncHostMention`/`readHostMention`/`placeAt`/`selectionMentions`, before or after |

After the change, latency is: largest frame cost 3.2 ms on drag, 2.3 ms on scroll, 0.5 ms on shift-extend. The 400/400 traversal gate comes from the baseline, per `(8622)(c)`: base cost 2602/1202 for one three-entry sync and up to 26010/12020 per path, so 400 keeps every path under 2% of base while holding headroom over the measured 320/310.

Pre-existing, not regressions: `TestSwapForcedLayoutsBrowser` fails on the base with the same counts and no mention stacks (reproduced twice on the base). On the base, a real viewport resize collapses the board selection without firing `selectionchange`, which leaves a stale visible chip; the harness measures resize with window `resize` events instead. The offline `WS_COMPOSER_CHIP_FIXTURE` page fails to initialize for reasons in files this ticket does not touch: `window.WsTextFile` is not loaded, `applyChipNav` is undefined, and a gallery fetch is blocked by CSP.

Verification at head `71640c347d`:

- Frontend: `npm run --prefix agents-plugin-tool/frontend build` passed with no generated-asset diff. `npm run --prefix agents-plugin-tool/frontend verify` passed: 2576 pass, 0 fail.
- `go test ./internal/frontendcontract/` passed.
- `go vet -tags browser ./internal/wsdashboard/` is clean.
- `go test -tags browser` passed for `TestHostMentionSyncBrowser` (3 consecutive runs), `TestSelectionCaptureBrowser`, `TestBoardMentionFromSelection`, `TestSelectionComposer*` (4), `TestSelectionAutoTagFollowsMemoInput`, `TestSelectionSessionSendChords`, `TestComposerChipHandoffFixture`, `TestSessionSwapAuditBootstrapComposer`, and `TestBoardFreeCanvasContracts`.
- Review: full scope, with four `:large` lenses over `6f52372caf..ffd5a6c5b4`. One Important finding (fixture extractor) was fixed in `71640c347d`. Round 2 correctness closure over `ffd5a6c5b4..71640c347d` was clean.
- Live visual check: this deviates from the L65/L115 wording under `(8320)=b`. The headless real-Chromium gate (`TestHostMentionSyncBrowser` plus the focused browser set above) is accepted as the Phase 1 visual evidence for mention placement and caret behavior. No live-source slot was used, because on the Home Mac a live check would also run headless against the same embedded bundle.

Follow-ups:

- Owned by Main: after the next forward-only daemon reload, run a headless live check of drag/shift-extend chip placement, scroll follow, and caret insert in the post-reload battery.
- `TestSwapForcedLayoutsBrowser` is red on develop with or without this change, and its stacks are not attributed to host-mention functions.
- A real viewport resize collapses the board selection without firing `selectionchange`, which leaves a stale visible chip. This predates this ticket.
- The offline `WS_COMPOSER_CHIP_FIXTURE` page needs `WsTextFile`, `applyChipNav`, and CSP repairs.
- Deferred Minors from review:
  - Executable cases for the bounded walk's element-container start and climb-to-next-sibling branches.
  - A test for the `writeHostMention` stale requeue.
  - A frame-mention scheduler flush case in the node composer fixture.
  - Reusing the same host mention on scroll follow instead of copying it again in `adoptMention` each frame; the base had the same cost.
  - Renaming the `text1` loop variable.

Decisions: compatibility is pure T0, with no daemon, MCP, store, or config change. `placeMention` stays synchronous for state because `editSelection` and the tests open the memo right after it. The 1x vs 4x comparison allows slack of up to 1.25x + 8, because unrelated page walkers move `nextNode` between 31 and 34.

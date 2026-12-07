---
title: "화이트보드 '로그 더 불러오기' 다중 항목(ask:) 거부·2차 클릭 잠금 및 최상단 카드 클릭 유실 수정"
completed: 2026-12-07
---

# Fix whiteboard 'load more logs' multi-item ask refusal, second-click lockout, and topmost-card click loss

## Background

Clicking "Load more logs" (`[data-load]`) on a whiteboard topic card—most visibly on the topmost visible card (`data-anchor-cap="0"`)—can respond in ~15 ms with zero DOM change on the first click and emit zero network requests on the second click.

Verified forensic root causes against current `HEAD`:

1. **Primary root cause — multi-item `ask:<itemID>` refusal (`rangeRows` / `rangeCut`):**
   - *Server markup:* In `agents-plugin-tool/internal/wswhiteboard/timeline_view.go`, `CreatedRows()` (`timelineCreated`, `"Items added: ..."`) clears `row.Key = ""` for `i > 0`. Combined with `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl` (`timelinerow` / `timelineask`), a single turn that adds 2+ items emits multiple `<article class="wb-entry system timeline-ask">` siblings inside one `<div class="timeline-row">`: index `0` carries `data-entry="eN"`, while indices `1..k` carry `data-entry="ask:<itemID>"`.
   - *Client refusal:* In `agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js`, `rangeRows()` collects all `.wb-entry[data-entry]` IDs inside the `.timeline-row` (`['eN', 'ask:<itemID>', ...]`). `inside(id)` only matches `/^e([1-9][0-9]*)$/`, so `'ask:<itemID>'` fails and `keep.length < ids.length`. `rangeRows()` then calls `rangeCut()`, which requires `details.system-run` via `rangeSystem(row)` (always `null` on `<article>` rows) and refuses the entire fetched page with `'non-fold multi-entry overlap'`.
   - *Lockout + topmost-card amplification:* `rangeApply()` calls `rangeRefused.add(gap)` and falls back to `gapFallback(h, gap, 'up')` -> `hydrateTopic` -> `fetchNames` -> `fillRoots` (`agents-plugin-tool/internal/wswhiteboard/assets/stream.js`). On the topmost visible card (`data-anchor-cap="0"`), `init()` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js`) already ran automatic `rangeFill` / `rangeAuto`, narrowing the leading gap cursor/count so `fillRoots()` sees `same === false` and calls `rangeFillGap(g, full)`. `rangeFillGap()` invokes the same `rangeRows()`, gets refused again, returns `0`, leaves `[data-lazy]` intact, and inserts 0 rows.
   - *Click #2 zero network requests:* `rangeLoad()` sees `!rangeRefused.has(gap) === false`, skips `rangePage()`, and goes straight to `gapFallback` -> `fetchNames()`, which hits `window.wbHistoryCache.get(name, th, stamp)` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js`, backed by `shellMemo("ws.topic-history", 128, 4 << 20)`) in memory with zero HTTP requests, then fails identically in `rangeFillGap()`.

2. **Secondary Trap A — `rangeRefused` permanent poisoning:**
   - `rangeRefused.add(gap)` permanently locks out `rangePage()` even when `gapFallback()` also fails and leaves `[data-lazy]` unresolved.

3. **Secondary Trap B — `forceResume` / `enqueueHydrate` rAF / `pausedSlices` `rangeBusy` lockout:**
   - In `stream-range.js` (`forceResume`, `rangePage`) and `stream.js` (`resume`, `enqueueHydrate`), `rangePage()` adds `gap` to `rangeBusy` and sets `data-loading="1"`. If `requestAnimationFrame` is throttled/stalled while `!pagePaused()`, or `gapFallback()` calls `enqueueHydrate()` -> `scheduleSlice()` (`stream-navigation.js`) without `{ immediate: true }` while `pagePaused()` flips `true` (parking the job in `pausedSlices`), `done()` never runs and `rangeBusy` stays populated—causing Click #2 to hit `if (rangeBusy.has(gap))` and return `true` with zero network requests.

4. **Secondary Trap C — Topmost card sticky chrome + `focusin` -> `navigate` mid-click jump:**
   - On the topmost card, sticky `.tophead` (`z-index: 2`) and `.oq-wrap.wb-oq-top` / `.oq-pill` (`z-index: 4`, `agents-plugin-tool/internal/wswhiteboard/assets/page-sticky.css`) sit over the top horizontal center. The `focusin` listener in `stream-navigation.js` runs on `pointerdown` before `click`, checks `document.elementFromPoint` at the gap's horizontal center, and calls `navigate(node)` mid-click, shifting the button away before `mouseup`/`click`.

## Decisions

- **Owner decision settled:** `(2868)=a` (2026-12-07). No open decisions remain (Open Decision Queue empty; last-ID line: `2868`).
- **Compatibility tier:** `T0` (transparent) — client-side whiteboard JS bugfix only; no cross-version protocol, MCP tool, store, API, or config manifest change.

## Constraints

- Matching `AGENTS.md` `### Implementation Conventions` manuals for `agents-plugin-tool/internal/wswhiteboard/assets/` and `agents-plugin-tool/`:
  - `agents-plugin-tool/internal/` -> `ai-docs/manuals/release-compatibility.md`
  - `agents-plugin-tool/` -> `ai-docs/manuals/performance.md`
  - `agents-plugin-tool/` -> `ai-docs/manuals/testing.md`
  - `agents-plugin-tool/internal/wswhiteboard/assets/` -> `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/shipped-surface-boundary.md` (if any user-visible strings or diagnostics are touched)
- **Verification execution:** Run Go and Playwright tests on `w5090` (do not run `go test` locally on Windows V3); tiny focused local Node tests (1–3 s) are permitted.

## Phases

### Phase 1: Fix multi-item ask refusal, rangeBusy/rangeRefused lockouts, and sticky focusin click jump

Fix all four root causes across `agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js`, `stream.js`, and `stream-navigation.js` (and any minimal test/helper support in `agents-plugin-tool/internal/wswhiteboard/` if required):

1. **Allow co-located `ask:<itemID>` siblings in `rangeRows()`:**
   - In `stream-range.js`, when a `.timeline-row` holds a primary entry `eN` that passes `inside(id)` alongside `ask:<itemID>` siblings emitted by `CreatedRows()` (`timeline_view.go` / `page.tmpl`), include those co-located `ask:<itemID>` siblings belonging to the admitted row (unless already present) rather than treating them as un-cuttable foreign entries that trigger `'non-fold multi-entry overlap'`. Keep the refusal guard for genuine non-fold multi-entry overlaps across distinct `e<N>` entries.
2. **Prevent permanent `rangeRefused` poisoning:**
   - Only retain `gap` in `rangeRefused` when fallback cleanly resolves the gap, or clear/scope the refusal when fallback leaves `[data-lazy]` unresolved so recovery remains possible.
3. **Prevent `rangeBusy` / `data-loading` wedging under paused or throttled rAF:**
   - Ensure explicit user-click `rangeApply` / `gapFallback` -> `enqueueHydrate` / `resume` paths pass `{ immediate: true }` and have a bounded non-rAF fallback (e.g., `setTimeout(0)` / microtask drain for explicit clicks) so `done()` always settles `rangeBusy` and clears `data-loading`.
4. **Prevent pointer-initiated `focusin` -> `navigate` jump on `[data-load]` buttons:**
   - Track pointer interaction in `stream-navigation.js` so pointer-initiated `focusin` on `[data-load]` buttons does not trigger `navigate(node)` mid-click under sticky overlays (`.tophead`, `.oq-wrap.wb-oq-top`), while preserving keyboard `Tab` focus scrolling.

#### Verification

Add deterministic regression tests (Go unit / JS / browser tests in `agents-plugin-tool/internal/wswhiteboard/`) covering:
- (a) Multi-ask `CreatedRows()` `data-entry="ask:<id>"` inside a lazy gap loaded via `rangeApply` and via `rangeFillGap` after `rangeAuto` narrowing.
- (b) Repeated clicks after a fallback failure without permanent `rangeRefused` or `rangeBusy` lockout.
- (c) Explicit click hydration completing even under paused or throttled `requestAnimationFrame`.
- (d) Pointer click on `[data-load]` under sticky overlay without `focusin` jump while keyboard `Tab` focus still navigates.

Run targeted `wswhiteboard` Go/Playwright tests on `w5090` and verify all pass.


## Resolution (2026-12-07)

Fixed per (2868)=a (T0) on develop @ ccc05fcc3cda84008877fab59cd53ac07029b919; full go test -race ./internal/wswhiteboard/..., Playwright Chromium, Windows vet, and independent code-review-lite CLEAR (8271bdff-01-findings.md).

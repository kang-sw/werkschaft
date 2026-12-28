---
title: "화이트보드 \"위쪽 더 불러오기\" 시스템 접기 내 묶음 질문 거부·누락 버그 수정"
related:
  261228-feat-wb-visible-height-auto-fold-and-lazy-fold-stubs: orthogonal client-side stream-range.js fix on shared whiteboard assets
---

# Fix Whiteboard "Load More Above" Refusal and Silent Drop for Bundled Asks Inside System Folds

## Context

- Observed symptom: clicking "Load more above" on a topic with older history repeatedly fetches the exact same `before=41787&limit=50` page (~226 KB) with zero visible entries inserted, zero scroll delta, and only a brief loading flicker.
- Grounded root cause (client-side `agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js:11-82`, shared by both explicit `/range` application in `rangeApply` `:131-146` and full-render fallback in `stream-hydrate.js:324-337` `hydrateRangeGap`):
  1. Every system event (including ask-creation events) is fold-eligible (`wswhiteboard/stream_view.go:131-132`, `timeline_facts.go:118-133`, `timeline_view.go:432-501`). When one event creates 2+ items, the first keeps `data-entry="eN"` and subsequent siblings emit `data-entry="ask:M"` (`timeline_view.go:572-583`, `page.tmpl:60-69`), all rendered as direct `.wb-entry` children inside the system fold.
  2. `rangeRows` (`stream-range.js:18-45`) only special-cases `ask:M` when `primary.length === 1` (unfolded bundled ask). Inside a multi-entry system fold, `asks` is false, `inside()` only admits numeric `eN` IDs, and `ask:M` is omitted from `keep`.
  3. **Bug 1 (mid-fold refusal):** When `ask:M` sits in the middle of the kept numeric slice (e.g., `e41784(sys), e41785(ask), ask:M, e41786(sys)`), `keep` is non-contiguous in original ID order (`stream-range.js:46-49`), refusing the entire page as `misplaced cut`. `rangeApply` invokes `gapFallback` (`stream-range-read.js:118-124`), which hydrates from `wbHistoryCache` (0 extra HTTP), misses `fillRoots`'s strict wholesale fast path (`stream-hydrate.js:372-382`), calls `hydrateRangeGap` -> the same `rangeRows` -> refused again, leaving the gap unfilled so every subsequent click repeats the same `before=` cursor.
  4. **Bug 2 (end-of-fold silent drop):** When `ask:M` sits at the end (or outside boundary) of an exact system fold, `keep` remains contiguous so `rangeCut` (`stream-range.js:64-82`) succeeds and silently strips the trailing `ask:M` nodes instead of keeping them with their owning `eN`.
  5. Existing tests in `agents-plugin-tool/internal/wswhiteboard/history_range_click.test.cjs:45-61` cover only unfolded single-primary bundled asks.
- Note: Whiteboard assets under `internal/wswhiteboard/assets/` are directly `go:embed`ed by `render_assets.go:21-27` (not built by `frontend/build.mjs` or `scripts/generate-package-assets.py`).

## Decisions

- **(10017):** Fix both the mid-fold bundled-ask refusal (`misplaced cut`) and the end-of-fold bundled-ask silent drop as a structural `v0.57.2+` bug ticket, keeping the `v0.57.1` cutline clean.
- **(10030) [settled] [technical]:** In `rangeRows` and `rangeCut` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js:11-82`), bind each `ask:M` sibling inside a multi-entry system fold to its immediately preceding numeric `eN` entry so every `eN` and its trailing `ask:M` siblings are admitted, kept, or cut as one atomic unit (removing already-present duplicate `ask:M` nodes as the single-primary path does at `:38-45`, keeping `misplaced cut` refusal for genuinely non-contiguous numeric `eN` slices, preserving accurate `data-count`/`data-from`/`data-to`/label recomputation in `rangeCut`, and failing closed on any defensive orphan leading `ask:M` with no preceding `eN`).
  **Rejected:** (a) forbidding bundled asks from joining system folds on the server (`stream_view.go`/`timeline_view.go`), which breaks visual system-run grouping; (b) relaxing `hydrateRangeGap` validation, which leaves direct `/range` clicks broken and masks real overlap/cut bugs.
- **(10031) [settled] [technical]:** Keep the fix strictly client-side (`stream-range.js` + `history_range_click.test.cjs`; no server template/Go rendering changes and no `frontend/build.mjs` or `generate-package-assets.py` regeneration) and add deterministic regression tests in `agents-plugin-tool/internal/wswhiteboard/history_range_click.test.cjs` covering: (1) mid-fold bundled ask on direct `/range` click and via `hydrateRangeGap` fallback, (2) end-of-fold bundled ask verifying `ask:M` is retained (not silently dropped), and (3) seam-split fold where `rangeCut` trims an older or newer boundary `eN` along with its attached `ask:M` siblings (plus already-present `ask:M` dedup).
  **Rejected:** Playwright-only testing, because it is slower and misses direct unit coverage of seam-cut invariants.
- **(10032) [settled] [announced]:** Track as standalone single-phase bug ticket `261228-bug-wb-load-more-above-bundled-ask-refusal` (`T0` transparent: client-side DOM range slicing only; zero HTTP/API/store/wire contract changes; `related:` `261228-feat-wb-visible-height-auto-fold-and-lazy-fold-stubs`), promoted locally to `ready/` on Office PC and handed off to Home Main's `v0.57.2+` execution queue per `(10017)=a`.
  **Rejected:** Treating this as a server/template or HTTP/API/store/wire contract change, or merging it into the related feature, because the fix is an orthogonal client-side DOM range-slicing change and must remain T0-transparent.

## Constraints

- Binding manuals (from `AGENTS.md` Implementation Conventions): `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`.
- Preserve all existing seam-safety invariants in `stream-range.js`: `misplaced cut` for genuinely non-contiguous numeric `eN` entries, `non-fold multi-entry overlap` for non-fold multi-entry rows, older/newer seam-position checks (`:56-60`), and already-present deduplication.
- Follow `rule.unified-test-wait-criteria` and `frontend-fast-verify-policy-20261213`.
- Do not run `frontend/build.mjs` or regenerate `generated_assets.go` / `generate-package-assets.py` (whiteboard assets are embedded directly via `render_assets.go:21-27`).

## Phases

### Phase 1: Fix Bundled-Ask Ownership in Multi-Entry System Folds (`stream-range.js`) and Add Folded-Bundle Regression Tests

- Implement atomic `eN` + trailing `ask:M` unit handling in `rangeRows` and `rangeCut` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js:11-82`) per settled decisions `(10030)`–`(10032)` so both `rangeApply` and `hydrateRangeGap` admit mid-fold bundled asks without `misplaced cut`, retain end-of-fold bundled asks without silent drop, deduplicate already-present `ask:M` siblings, and cleanly cut attached `ask:M` siblings when trimming seam-split folds.
- Add deterministic regression cases to `agents-plugin-tool/internal/wswhiteboard/history_range_click.test.cjs` covering mid-fold `/range` + `hydrateRangeGap` fallback, end-of-fold retention, seam-split boundary cuts with attached `ask:M`, and duplicate `ask:M` dedup.

## Verification

- `cd agents-plugin-tool && go test -count=1 -run "TestHistoryRangeClickRegressions|TestHistoryResidencyRollingUnderNode" ./internal/wswhiteboard`
- `cd agents-plugin-tool && go test -count=1 -run "TestAssetSource" ./internal/wswhiteboard` (or targeted asset assembly test in `asset_source_test.go`)
- `cd agents-plugin-tool && go test -count=1 -run "TestFrontendSourceContract|TestJSTestwaitRatchet" ./internal/frontendcontract`

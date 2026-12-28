---
title: "화이트보드 \"위쪽 더 불러오기\" 시스템 접기 내 묶음 질문 거부·누락 버그 수정"
related:
  261228-feat-wb-visible-height-auto-fold-and-lazy-fold-stubs: soft landing order, no hard prerequisite; its Phase 2 reworks the same rangeRows, rangeCut and fold label/merge code, so whichever lands second rebases
  261213-chore-wire-pure-node-dashboard-tests-into-verify: soft landing order; it deletes the Go wrapper of history_range_click.test.cjs and moves that suite into npm run verify
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9e29dccf62847bb8
sage-review-completeness-reviewed: 9e29dccf62847bb8
promoted: 2026-12-28
completed: 2026-12-28
---

# Fix Whiteboard "Load More Above" Refusal and Silent Drop for Bundled Asks Inside System Folds

## Background

- Observed symptom: clicking "Load more above" on a topic with older history repeatedly fetches the exact same `before=41787&limit=50` page (~226 KB) with zero visible entries inserted, zero scroll delta, and only a brief loading flicker.
- Grounded root cause (client-side `agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js:11-82`, shared by both explicit `/range` application in `rangeApply` `:131-146` and full-render fallback in `stream-hydrate.js:324-337` `hydrateRangeGap`; the palette seek cut at `stream-range.js:434` is the third production caller of `rangeRows`):
  1. Every system event (including ask-creation events) is fold-eligible (`wswhiteboard/stream_view.go:131-132`, `timeline_facts.go:118-133`, `timeline_view.go:432-501`). When one event creates 2+ items, the first keeps `data-entry="eN"` and subsequent siblings emit `data-entry="ask:M"` (`timeline_view.go:572-583`, `page.tmpl:60-69`), all rendered as direct `.wb-entry` children inside the system fold.
  2. `rangeRows` (`stream-range.js:18-45`) only special-cases `ask:M` when `primary.length === 1` (unfolded bundled ask). Inside a multi-entry system fold, `asks` is false, `inside()` only admits numeric `eN` IDs, and `ask:M` is omitted from `keep`.
  3. **Bug 1 (mid-fold refusal):** When `ask:M` sits in the middle of the kept numeric slice (e.g., `e41784(sys), e41785(ask), ask:M, e41786(sys)`), `keep` is non-contiguous in original ID order (`stream-range.js:46-49`), refusing the entire page as `misplaced cut`. `rangeApply` invokes `gapFallback` (`stream-range-read.js:118-124`), which hydrates from `wbHistoryCache` (0 extra HTTP), misses `fillRoots`'s strict wholesale fast path (`stream-hydrate.js:372-382`), calls `hydrateRangeGap` -> the same `rangeRows` -> refused again, leaving the gap unfilled so every subsequent click repeats the same `before=` cursor.
  4. **Bug 2 (end-of-fold silent drop):** When `ask:M` sits at the end (or outside boundary) of an exact system fold, `keep` remains contiguous so `rangeCut` (`stream-range.js:64-82`) succeeds and silently strips the trailing `ask:M` nodes instead of keeping them with their owning `eN`.
  5. Existing tests in `agents-plugin-tool/internal/wswhiteboard/history_range_click.test.cjs:45-61` cover only unfolded single-primary bundled asks.
- Count semantics: the server counts events, not rendered siblings (`page-fold.tmpl` `len .Systems`, `timeline_view.go:491-500`, `timeline_facts.go:118-133`). On the client, `rangeCut` writes `data-count = hi - lo` over all `.wb-entry` siblings, `rangeApply` sums row `data-count` values into `added`, and `pageInsert` subtracts `added` from the gap's `data-count` and can drop the gap at zero. `rangeLabel` (`stream-range-read.js:446`, called by `rangeCut` and `rangeMerge`) also writes the label count from all `.wb-entry` siblings.
- Note: Whiteboard assets under `internal/wswhiteboard/assets/` are directly `go:embed`ed by `render_assets.go:21-27` (not built by `frontend/build.mjs` or `scripts/generate-package-assets.py`).

## Decisions

- **(10017):** Fix both the mid-fold bundled-ask refusal (`misplaced cut`) and the end-of-fold bundled-ask silent drop as a structural `v0.57.2+` bug ticket, keeping the `v0.57.1` cutline clean.
- **(10030) [settled] [technical]:** In `rangeRows` and `rangeCut` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js:11-82`), bind each `ask:M` sibling inside a multi-entry system fold to its immediately preceding numeric `eN` entry so every `eN` and its trailing `ask:M` siblings are admitted, kept, or cut as one atomic unit (removing already-present duplicate `ask:M` nodes as the single-primary path does at `:38-45`, keeping `misplaced cut` refusal for genuinely non-contiguous numeric `eN` slices, preserving accurate `data-count`/`data-from`/`data-to`/label recomputation in `rangeCut`, and failing closed on any defensive orphan leading `ask:M` with no preceding `eN`).
  **Rejected:** (a) forbidding bundled asks from joining system folds on the server (`stream_view.go`/`timeline_view.go`), which breaks visual system-run grouping; (b) relaxing `hydrateRangeGap` validation, which leaves direct `/range` clicks broken and masks real overlap/cut bugs.
- **(10031) [settled] [technical]:** Keep the fix strictly client-side (`stream-range.js`, `rangeLabel` in `stream-range-read.js`, and `history_range_click.test.cjs`; no server template/Go rendering changes and no `frontend/build.mjs` or `generate-package-assets.py` regeneration) and add deterministic regression tests in `agents-plugin-tool/internal/wswhiteboard/history_range_click.test.cjs` covering: (1) mid-fold bundled ask on direct `/range` click and via `hydrateRangeGap` fallback, (2) end-of-fold bundled ask verifying `ask:M` is retained (not silently dropped), and (3) seam-split fold where `rangeCut` trims an older or newer boundary `eN` along with its attached `ask:M` siblings (plus already-present `ask:M` dedup).
  File list amended 2026-12-28 (Owner, `(10077)=a`): `rangeLabel` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-range-read.js:446`) may change so fold labels count only numeric `eN` entries, as `(10030)` requires.
  **Rejected:** (a) Playwright-only testing, because it is slower and misses direct unit coverage of seam-cut invariants; (b) leaving `stream-range-read.js` untouched, because folds that keep `ask:M` siblings would show inflated counts.
- **(10032) [settled] [announced]:** Track as standalone single-phase bug ticket `261228-bug-wb-load-more-above-bundled-ask-refusal` (`T0` transparent: client-side DOM range slicing only; zero HTTP/API/store/wire contract changes; `related:` `261228-feat-wb-visible-height-auto-fold-and-lazy-fold-stubs`), promoted locally to `ready/` on Office PC and handed off to Home Main's `v0.57.2+` execution queue per `(10017)=a`.
  **Rejected:** Treating this as a server/template or HTTP/API/store/wire contract change, or merging it into the related feature, because the fix is an orthogonal client-side DOM range-slicing change and must remain T0-transparent.
- **(10061) [settled] [technical] (auto-confirmed at grounding, 2026-12-28):** `rangeCut` counts only numeric `eN` entries in `data-count`, matching the server's event count; retained `ask:M` siblings add nothing.
  **Rejected:** counting `ask:M` siblings, because `rangeApply`/`pageInsert` would subtract too much from the gap's `data-count` and could drop a gap that still has older history.
- **(10062) [settled] [technical] (auto-confirmed from design review, 2026-12-28):** The orphan guard of `(10030)` refuses with its own reason, `orphan ask`, so `rangeWarn` reports it, and it applies only to a fold row that would place at least one entry in the current gap. Current server output always emits `eN` first (`timeline_view.go:572-583`), so the guard is defensive.
  **Rejected:** reusing `misplaced cut`, because the warning would not tell the two causes apart; checking every row, because `hydrateRangeGap` also passes rows outside the gap and one unrelated row would refuse the whole fill.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wswhiteboard/assets/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wswhiteboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wswhiteboard/assets/`)
- Preserve all existing seam-safety invariants in `stream-range.js`: `misplaced cut` for genuinely non-contiguous numeric `eN` entries, `non-fold multi-entry overlap` for non-fold multi-entry rows, older/newer seam-position checks (`:56-60`), and already-present deduplication.
- Follow `rule.unified-test-wait-criteria` and `frontend-fast-verify-policy-20261213`.
- Do not run `frontend/build.mjs` or regenerate `generated_assets.go` / `generate-package-assets.py` (whiteboard assets are embedded directly via `render_assets.go:21-27`).

## Prior Decisions

- 21a71e62cc (2026-12-13, commit): "Range deduplication includes evicted entries so subsequent cursor loads cannot duplicate them." — bearing: constrains
- 19544549f2 (2026-12-24, commit): "Mechanically split stream-range.js (57,643 B) into stream-range-read.js (28,512 B) + stream-range.js (29,131 B)" — bearing: constrains
- 450d6336e4 (2026-12-07, commit): "Keep genuine non-fold multi-numeric overlap refusal rather than broadly relaxing range boundaries." — bearing: supports
- 3916539258 (2026-12-07, commit): "A system fold overlapping held entries becomes a copy cut at entry boundaries, with the server's count" — bearing: constrains
- 0c324a1f11 (2026-12-07, commit): "SSR rows and other gaps' rows never merge because the server never folds across a gap edge." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | assets/stream-range.js, assets/stream-range-read.js, history_range_click.test.cjs |
| scope.surface | internal | rangeRows, rangeCut and rangeLabel are private to the assembled stream script |
| scope.new_public_symbol | no | none; existing private functions change |
| scope.new_type_contract | no | no wire, store or markup contract change per (10032) |
| scope.test_surface | existing | history_range_click.test.cjs via TestHistoryRangeClickRegressions |
| complexity.reuse_points | confirmed | single-primary ask path at stream-range.js:32-44; rangeEntries, rangeSystem and rangeLabel in stream-range-read.js |
| complexity.side_effect_risk | moderate | rangeRows also serves hydrateRangeGap and the palette seek cut; data-count feeds gap accounting; rangeLabel mixes count and last-entry lookup |
| risk.correctness | moderate | unit ownership, seam position and count must agree or history is refused, dropped or miscounted |
| risk.fit | low | extends the existing ask ownership rule from 450d6336e4 to folds |
| risk.test | moderate | the fold fixture has no bundled-ask markup, so new fixture markup is needed |
| risk.security_or_contract | low | client-side DOM slicing of already served HTML; no request or response change |

## Phases

### Phase 1: Fix Bundled-Ask Ownership in Multi-Entry System Folds (`stream-range.js`, `stream-range-read.js`) and Add Folded-Bundle Regression Tests

- Implement atomic `eN` + trailing `ask:M` unit handling in `rangeRows` and `rangeCut` (`agents-plugin-tool/internal/wswhiteboard/assets/stream-range.js:11-82`) per settled decisions `(10030)`–`(10032)` so both `rangeApply` and `hydrateRangeGap` admit mid-fold bundled asks without `misplaced cut`, retain end-of-fold bundled asks without silent drop, deduplicate already-present `ask:M` siblings, and cleanly cut attached `ask:M` siblings when trimming seam-split folds. Per `(10061)`, `rangeCut` sets `data-count` to the number of numeric `eN` entries kept, not `hi - lo` over all siblings.
- Make `rangeLabel` (`stream-range-read.js:446`) show the number of numeric `eN` entries per `(10031)`, for both its callers, `rangeCut` and `rangeMerge`. Only the displayed count changes. Its single `n = all.length` also drives the last-entry time lookup (`all[n - 1]`) and the `logs.length === n` toggle check, so those two keep using the full sibling list.
- The orphan guard follows `(10062)`. The palette seek cut (`seekCut`, `stream-range.js:429-434`) gets the same unit handling through `rangeRows` and needs no separate change.
- Out of scope: `wbFold.sys` (`stream-events.js:176-184`) counts every `.wb-entry.system` child, so its "N system" toggle text can still include `ask:M` siblings and differ from the label. This already happens today; note it in Result.
- Add deterministic regression cases to `agents-plugin-tool/internal/wswhiteboard/history_range_click.test.cjs` covering mid-fold `/range` + `hydrateRangeGap` fallback, end-of-fold retention, seam-split boundary cuts with attached `ask:M`, and duplicate `ask:M` dedup. The seam-split case also checks the cut row's `data-count` and the remaining gap's `data-count` per `(10061)`, and the label count after a cut and after a merge per `(10031)`. The current `fold()` fixture (`history_range_click.test.cjs:29`) emits only `eN` entries, so these cases need bundled-ask markup. At least one label case puts `data-at` and `data-stamp` on its entry times and checks the range's end time, because the current fixture has neither. Also cover the `(10062)` orphan refusal, an orphan row outside the gap that does not refuse the fill, and a palette seek into a fold with a mid-fold bundled ask.

## Verification

- `cd agents-plugin-tool/internal/wswhiteboard && node --test history_range_click.test.cjs` (the new regression cases; this command keeps working if `261213-chore-wire-pure-node-dashboard-tests-into-verify` lands first and deletes the `TestHistoryRangeClickRegressions` wrapper, in which case the Go command below exits 0 without running them)
- `cd agents-plugin-tool && go test -count=1 -tags browser -run "TestHistoryRangeStickyFocusBrowser" ./internal/wswhiteboard` (its fixture calls `rangeLabel` on `.wb-entry` nodes without `data-entry`, so their `eN` count is 0; that is expected, because the test asserts only the time range and its attributes, never the count, and it needs no edit; record it as omitted in Result if no browser is available)
- `cd agents-plugin-tool && go test -count=1 -run "TestHistoryRangeClickRegressions|TestHistoryResidencyRollingUnderNode" ./internal/wswhiteboard`
- `cd agents-plugin-tool && go test -count=1 -run "TestPageSourceIncludesAllEmbeddedStreamScripts|TestPageSourceAssembly" ./internal/wswhiteboard`
- `cd agents-plugin-tool && go test -count=1 -run "TestFrontendHistoryBoundedContracts" ./internal/wsdashboard` (runs `frontend-history-bounded.test.js` and `frontend-history-gap-click.test.js`, which pin fold cut, merge, count and label behavior)
- The Node-backed Go tests skip under `-short` or when `node` is missing; a skip is not a pass.
- `cd agents-plugin-tool && go test -count=1 -run "TestFrontendSourceContract|TestJSTestwaitRatchet" ./internal/frontendcontract`

### Result (7cce9bd72b) - 2026-12-28

**Re-grounded baseline.** `261228-feat-wb-visible-height-auto-fold-and-lazy-fold-stubs` (`wb-auto-fold`, cd7fbdac1204) landed first, so this phase was built on its `primaryIDs` / `entryGroups` / stub code, and the line numbers above predate it. On that base, fold rows already list only `eN` ids. The mid-fold refusal, the end-of-fold silent drop, the numeric `data-count` and the numeric label count were therefore already correct; the new tests pin them.

**Landed** (e150a8b827, 7cce9bd72b):
- `stream-range.js` `rangeRows`: already-held `ask:M` siblings are removed from multi-entry folds, and a fold with a leading ownerless ask that would fill the gap is refused as `orphan ask`.
- `stream-range-read.js` `rangeLabel`: the label counts numeric `eN` members only; the range's end time and the logs-only toggle check read every mounted sibling. `entryTime` is shared with `foldMembers`.
- `history_range_click.test.cjs`: seven cases covering direct click and gap hydration, end-of-fold retention, both seam cuts, merge labels with `data-at`/`data-stamp`, duplicate dedup, orphan refusal inside and outside the gap, and palette seek.

**Verification** (`wsl-build`, head 7cce9bd72b, no skips):
- `node --test history_range_click.test.cjs`: 70 pass, 0 fail.
- `-tags browser` `TestHistoryRangeStickyFocusBrowser`: pass.
- `TestHistoryRangeClickRegressions|TestHistoryResidencyRollingUnderNode`: pass.
- `TestPageSourceIncludesAllEmbeddedStreamScripts|TestPageSourceAssembly`: pass.
- `TestFrontendHistoryBoundedContracts`: pass with `-tags browser`. The command in Verification above omits the tag and runs no test.
- `TestFrontendSourceContract|TestJSTestwaitRatchet`: pass.
- `TestTestwaitRatchet|TestWindowsTestStaticGuards`: pass, no new baseline rows.

**Review:** full four-lens review of 9d6939bc35..7cce9bd72b, all clean (reviewers ran at `medium`, clamped from `large`). Minor, left as is: the new test helper `same` duplicates `must`; the fixtures give asks their entry's time, so no case tells the last sibling's time from its entry's.

**Scope note:** the `wbFold.sys` toggle count stayed out of scope. The Phase 1 concern about it no longer applies on this base: `stream-events.js` `sys` already excludes `ask:` siblings.

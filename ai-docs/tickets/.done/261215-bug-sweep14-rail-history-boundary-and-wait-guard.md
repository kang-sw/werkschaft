---
title: "스윕 14 rail-history 페이지네이션 원시 경계키(end) 보존 및 레거시 waitFor → wstestutil.Wait 전환"
related:
  261212-feat-session-index-hot-archive-buckets-and-lazy-load: Sweep 14 review of Phase 2 uncovered I1 (filtered tail boundary omission violating (3723)) and I2 (two new legacy waitFor call sites)
  261214-feat-unified-go-test-wait-criteria-and-static-guards: establishes rule.unified-test-wait-criteria enforced by I2
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: b193e1f384927c69
sage-review-design-reviewed: b193e1f384927c69
completed: 2026-12-15
---

# Repair Sweep 14 rail-history Raw Pagination Boundary and Legacy waitFor Call Sites

## Background

Immediate Review Sweep 14 (`b85cf4821642031f6a183ac4f1d93757c15c8fda..8356e668325d64611dfb69362a63b9f6df955c84`, findings `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@f6f00df6/review-paths/a9b7529b-01-findings.md`) passed the declared full suite with 0 Critical and 2 Important findings (`I1`, `I2`) that block clearing the range:

1. **`I1` — `rail-history` pagination can permanently omit an archived row** (`agents-plugin-tool/internal/wsdashboard/rail_history.go:180-229`, `agents-plugin-tool/frontend/src/lib/rail-history-model.ts:62-102`):
   - `serveRailHistoryPage` skips `ArchivePendingHot` rows that still exist in `d.index` (`:192-196`), yet encodes `next` from `last := catRows[len(catRows)-1]` (`:212-221`) — the last *raw* catalog row.
   - `RailHistoryModel.page` instead computes `segment.end` solely from `page.rows.at(-1)` (`:67-69`) and returns without recording any boundary when zero rows survive filtering (`:96`).
   - During first-upgrade migration, if `migrateStep` finishes archiving an `ArchivePendingHot` row that lay in a loaded page's filtered tail (or in a fully filtered page), `since` catch-up delivers it with `location: "archive"`. Because its key is past the last surviving row's `segment.end` (or `slots` is empty) while `!exhausted`, `range()` (`:119-132`) returns `undefined` and ignores the row while advancing the watermark, and the next Load More starts after `next` (past that row). The session disappears from both rails until page reload, violating `261212` Phase 2 `(3723)` (`ai-docs/tickets/.done/261212-feat-session-index-hot-archive-buckets-and-lazy-load.md#L388`: "concurrent archive/revive must not duplicate or silently omit retained history").
2. **`I2` — two newly added positive test waits use legacy `waitFor`** (`agents-plugin-tool/internal/wsdashboard/conv_host_test.go:474-477`, `agents-plugin-tool/internal/wsdashboard/rail_history_browser_test.go:236-246`):
   - Both sites call legacy `waitFor` (`index_test.go:498`), a hard-coded 5s `time.Now().Add` + `time.Sleep` loop that bypasses `TestTestwaitRatchet` because the helper body is baselined.
   - `conv_host_test.go:474` waits on an asynchronous expiry pass (`/meta/prune` -> `nudgeExpiry` -> `runExpiryLoop` gated on `expiryReady`), which can exceed 5s on loaded CI hosts or under `-race` and ignores the 1m local / 3m CI wait budget and `WS_TEST_WAIT_TIMEOUT`, violating `rule.unified-test-wait-criteria` and `ai-docs/manuals/testing.md`.

## Decisions

- **I1 — Expose raw catalog boundary `end` on `GET /rail/history` page payloads (T0 transparent additive field):**
  - Go contract (`agents-plugin-tool/internal/wsdashboard/rail_history_contract.go:57-75`):
    ```go
    type railHistoryBoundary struct {
        ID         string `json:"id"`
        Bucket     string `json:"bucket"`
        ActivityMS int64  `json:"activity_ms"`
        Seq        int64  `json:"seq,omitempty"`
    }
    // Added field on railHistoryPage:
    // End *railHistoryBoundary `json:"end,omitempty"`
    ```
  - Go handler (`agents-plugin-tool/internal/wsdashboard/rail_history.go:180-229`):
    - Whenever `len(catRows) > 0` (whether `exhausted` is `false` or `true`, and regardless of whether the tail or all rows were filtered out as `ArchivePendingHot`), populate `End` from `last := catRows[len(catRows)-1]` (`ReplyID`, `BucketDate`, `ArchiveActivity`, `ArchiveSeq`).
    - When `len(catRows) == 0`, leave `End: nil` so the JSON field is omitted.
  - TypeScript contract (`agents-plugin-tool/frontend/src/lib/rail-history-contract.ts:19-38`):
    ```ts
    export interface RailHistoryBoundary {
      readonly id: string;
      readonly bucket: string;
      readonly activity_ms: number;
      readonly seq?: number;
    }
    ```
    Add `readonly end?: RailHistoryBoundary;` to `RailHistoryPage`.
- **I1 — Preserve scanned boundary continuity in `RailHistoryModel` without inserting empty `Segment`s into `slots`:**
  - Widen `key(...)`'s parameter type to accept `RailHistoryRow | RailHistoryBoundary` (a `Pick` with optional `seq`) and normalize optional `seq` (`seq: row.seq ?? 0`) so `key(rawEnd)` typechecks; `compare(a, b)` already orders strictly by `(bucket desc, activity_ms desc, id asc)` and ignores `seq`.
  - Compute the page's raw boundary as `const rawEnd = page.end ?? page.rows.at(-1);` so responses from older servers omitting `end` preserve exact prior behavior.
  - Use `rawEnd` in `complete` (`gap && (page.exhausted || (rawEnd && compare(key(rawEnd), gap.end) >= 0))`) and `end` (`complete ? gap.end : rawEnd && key(rawEnd)`).
  - Keep `this.slots` free of 0-row `Segment`s (`Segment.cursor` becomes mutable `cursor: string` and `Gap.end` becomes mutable `end: Key`, so boundary extensions mutate the existing slot objects in place — replacing a `Gap` object would make `rail-history.ts` `reconcile()` treat it as a new slot, recreate its `.rhist-gap` element, and drop focus on its "Earlier" button; add `private covered?: { cursor: string; end: Key }` cleared in `restart()` (`agents-plugin-tool/frontend/src/lib/rail-history-model.ts#L54-L60`) and on materialization/absorption):
    1. **Surviving rows (`segment.rows.length > 0`):** if `index === 0 && this.covered && (!gap || !complete)`, adopt `segment.cursor = this.covered.cursor` and clear `this.covered` before splicing `segment` at `index`, so evicting `segment` reloads from the true start cursor.
    2. **Zero surviving rows with a known boundary (`!segment?.rows.length && end`):**
       - If `index > 0` and `this.slots[index - 1]` is a `Segment`, extend `prev.end = end` when `compare(end, prev.end) > 0`.
       - If `index > 0` and `this.slots[index - 1]` is a `Gap`, extend `prevGap.end = end` when `compare(end, prevGap.end) > 0` (reloading that gap covers the filtered range too).
       - If `index === 0`, `gap && complete` removed the leading gap, and `this.slots[0]` is a `Segment`, set `this.slots[0].cursor = this.covered?.cursor ?? gap.cursor` and clear `this.covered`.
       - Otherwise (`index === 0` with empty `this.slots` or leading `Gap`), record/extend `this.covered = { cursor: this.covered?.cursor ?? cursor, end: (this.covered && compare(this.covered.end, end) > 0) ? this.covered.end : end }`.
    3. **`range(row: Key)`:**
       - When `!this.slots.length`: materialize a `head` `Segment` if `this.exhausted || (this.covered && compare(row, this.covered.end) <= 0)`, using `cursor: this.covered?.cursor ?? ""` and `end: (this.covered && compare(this.covered.end, row) > 0) ? this.covered.end : key(row)`, clear `this.covered`, push `head`, and return `head`.
       - When `this.slots.length > 0 && this.covered && compare(row, this.covered.end) <= 0` (e.g., partial leading gap refill before `slots[0]`): materialize `head` with `{ number: ++this.serial, cursor: this.covered.cursor, end: this.covered.end, rows: [] }`, `this.slots.unshift(head)`, clear `this.covered`, and return `head`.
    4. **`remove(id)` (`:104-115`):** when removing the last row of a `Segment` splices it out at `at`, preserve its covered boundary using the same rules (extend preceding `Segment.end`, adopt `segment.cursor` on leading next `Segment`, save `this.covered` if `slots` is empty or leads with a `Gap`, or extend preceding `Gap.end` and `mergeGaps(at)`). Saving `this.covered` always uses the rule-2 merge form (`cursor: this.covered?.cursor ?? removed.cursor`, `end` = the later of `this.covered.end` and `removed.end`), never a plain overwrite, because rule 1's `!complete` exception can leave an earlier `covered` range in place before a leading `Segment`.
  - Rejected: inserting empty `Segment` objects (`rows: []`) into `this.slots` — `agents-plugin-tool/frontend/src/rail-history.ts#L130-L180` `reconcile()` (loop `:148-179`) would emit empty `.rhist-seg` DOM nodes and broken focus targets, `trim()` (`:167-192`) would pick 0-row segments without reducing `this.byId.size`, and existing `rail-history-model.test.ts:65` requires `slots.length === 0` for an empty exhausted page.
- **I2 — Replace both legacy `waitFor` call sites with `wstestutil.Wait`:**
  - `agents-plugin-tool/internal/wsdashboard/conv_host_test.go:474-477`: import `"github.com/kang-sw/devenv/internal/wstestutil"` and replace `waitFor(...)` with `wstestutil.Wait(t, "expiry pass deletes expiredID conv index", func() (bool, string) { ... })`, returning diagnostic `err` or remaining hit count when false.
  - `agents-plugin-tool/internal/wsdashboard/rail_history_browser_test.go:236-246`: import `"github.com/kang-sw/devenv/internal/wstestutil"` and replace `waitFor(...)` with `wstestutil.Wait(t, "browser fixture hot sessions indexed and archive classified", func() (bool, string) { ... })`, returning which readiness condition is still false.
  - Rejected: keeping `waitFor` because `TestTestwaitRatchet` ignores calls to the baselined helper body (fails under `-race`/CI load and violates `rule.unified-test-wait-criteria`).
- **Compatibility tier: T0 transparent.** `railHistoryPage.end` is an optional additive JSON field on the internal dashboard `GET /rail/history` response; older frontends ignore unknown JSON fields and newer frontends fall back to `page.rows.at(-1)` when `end` is absent. `I2` is test-only.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (`agents-plugin-tool/frontend/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (`agents-plugin-tool/frontend/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Do NOT commit generated frontend assets (`agents-plugin-tool/internal/wsdashboard/assets/generated/*` is gitignored except `PLACEHOLDER`); run `node build.mjs` only to refresh local embedded assets for browser verification.
- Obey `rule.unified-test-wait-criteria` (`ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md`): zero new `time.Sleep`, raw timers, or JS/TS timeout literals; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- Preserve Go 1.23.0 module compatibility (no Go 1.24+ APIs such as `t.Context()`).
- Scope boundary: address only Sweep 14 `I1` and `I2`; Sweep 14 Minor items (`M1..M20`) and baseline flakes (`F1`) remain review-ledger follow-ups outside this ticket.
- Out of scope (pre-existing): when the model ends in a trailing `Gap` while `exhausted` is true (reachable via `remove()` rule 4 extending a preceding `Gap`), `range()` still ignores `since()` rows past that `Gap` because it only absorbs past-the-end rows when the tail is a `Segment` (`rail-history-model.ts:129-131`). Do not widen `range()` for this here; the `remove()` + re-archive unit test must place the re-archived row inside a covered range and note this limitation in a comment.

## Prior Decisions

- 261212-feat-session-index-hot-archive-buckets-and-lazy-load (2026-12-15, Result (2f0908dfbe)): "Pending-hot rows already in the hot index are skipped, but the cursor advances from the last raw catalog row." — bearing: constrains
- 0af981702e (2026-12-15, commit): "Exempted location=conflict from hot-set suppression while keeping location=hot removal signals active; added regression coverage in rail-history-model.test.ts." — bearing: constrains
- 423f9a93df (2026-12-14, commit): "Filter-but-advance cursor rule: page mode skips pending-hot catalog rows already present in the hot index (checked via PeekSession to avoid promoting hydration)" — bearing: constrains
- f50c354704 (2026-12-14, commit): "Panel internals frozen in RAIL_HISTORY_DOM: data-rail-history-close, data-rail-history-list, data-rail-history-more, data-rail-history-status." — bearing: constrains
- 982bf02b4a (2026-12-15, commit): "Removed ledger.deleteSurfaceItemNodes from suspend() because hide() leaves segment nodes connected in the DOM; reconcile() remains the sole owner of deleting surface node counts when segments unmount." — bearing: constrains
- b38121bf3d (2026-12-15, commit): "added untagged TestArchivePhase2RoundTripWithHistoryAndExpiry covering new->old->new reopen with Load More /rail/history pagination, layout edits, and bounded expiry." — bearing: supports
- c0cdb8823a (2026-12-15, commit): "Uses wstestutil.Wait(t, ...) in stream_cache_test.go for predicate polling under the global 1m local / 3m CI wait budget." — bearing: supports
- 6a5eb4b588 (2026-12-14, commit): "next cursor advances by the last CATALOG row even when the handler filters it; exhausted only when classified && catalog returned < limit; indexing state returns no rows." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/rail_history_contract.go, rail_history.go, rail_history_test.go, conv_host_test.go, rail_history_browser_test.go; agents-plugin-tool/frontend/src/lib/rail-history-contract.ts, rail-history-model.ts, rail-history-model.test.ts |
| scope.surface | cross-module | GET /rail/history JSON payload contract shared across internal/wsdashboard (Go) and frontend/src/lib (TypeScript) |
| scope.new_public_symbol | yes | RailHistoryBoundary and RailHistoryPage.end exported in agents-plugin-tool/frontend/src/lib/rail-history-contract.ts |
| scope.new_type_contract | yes | railHistoryBoundary and railHistoryPage.End in rail_history_contract.go mirrored by RailHistoryBoundary and RailHistoryPage.end in rail-history-contract.ts |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/rail_history_test.go, conv_host_test.go, rail_history_browser_test.go; agents-plugin-tool/frontend/src/lib/rail-history-model.test.ts |
| complexity.reuse_points | confirmed | catRows cursor encoding in rail_history.go:212-221; RailHistoryModel key/compare/mergeGaps/trim in rail-history-model.ts; wstestutil.Wait in internal/wstestutil/wait.go:178-181 |
| complexity.side_effect_risk | moderate | RailHistoryModel boundary and covered-range transitions govern Load More cursors, gap refills, residency eviction, and since catch-up routing |
| risk.correctness | moderate | Keyset boundary edge cases across partially/fully filtered pages, partial/complete gap refills, remove() emptying segments, and since() head materialization |
| risk.fit | low | Additive T0 optional field end on existing /rail/history response plus localized RailHistoryModel and wstestutil.Wait updates |
| risk.test | moderate | Requires browser fixture TestRailHistoryBrowser, unit tests in rail-history-model.test.ts and rail_history_test.go, and async expiry pass in TestDaemonConvHostIncrementalBackfillRevealAndPrune |
| risk.security_or_contract | moderate | Extends shared HTTP/JSON contract in rail_history_contract.go and rail-history-contract.ts with backward-compatible T0 fallback page.end ?? page.rows.at(-1) |

## Phases

### Phase 1: Preserve rail-history Raw Pagination Boundary and Migrate Legacy waitFor Sites

1. **Go server (`rail_history_contract.go`, `rail_history.go`) & tests (`rail_history_test.go`):**
   - Add `railHistoryBoundary` and `End *railHistoryBoundary` (`json:"end,omitempty"`) to `railHistoryPage`.
   - Populate `End` from `catRows[len(catRows)-1]` whenever `len(catRows) > 0` (including partially filtered pages, fully filtered pages with `rows: []`, and `exhausted: true` pages); leave `End: nil` when `len(catRows) == 0`.
   - Add Go unit tests verifying `end` matches the raw catalog boundary when the page tail or entire page is filtered as `ArchivePendingHot`, and is omitted when the catalog returns zero rows.
2. **Frontend contract & model (`rail-history-contract.ts`, `rail-history-model.ts`) & tests (`rail-history-model.test.ts`):**
   - Add `RailHistoryBoundary` and `readonly end?: RailHistoryBoundary` to `RailHistoryPage`.
   - Update `RailHistoryModel` (`key`, `page`, `range`, `remove`, `restart`, `covered` empty-range cover with merge-on-save, mutable `Segment.cursor` and `Gap.end`, widened `key()` input type, and `rawEnd = page.end ?? page.rows.at(-1)` fallback) preserving `no empty Segment in slots`.
   - Add unit tests covering:
     - filtered tail row delivered later via `since()` routed into the loaded segment (not dropped);
     - fully filtered first page (`rows: []`, `next`, `exhausted: false`, `end`) followed by a `since()` row in that covered range materializing a head segment, and followed by page 2 preserving `cursor: ""` on eviction;
     - fully filtered subsequent page (`rows: []`, `end`) extending the prior segment's `end` so later `since()` rows route into it;
     - fully filtered gap refill (partial and complete) preserving boundary continuity and cursor ranges;
     - older-server fallback (`end` omitted) and empty exhausted page (`slots.length === 0`);
     - `remove()` emptying a segment followed by re-archive via `since()` without losing the row.
3. **Go test wait migration (`conv_host_test.go`, `rail_history_browser_test.go`):**
   - Replace `waitFor` at `conv_host_test.go:474-477` and `rail_history_browser_test.go:236-246` with `wstestutil.Wait` and informative failure diagnostics.
4. **Verification:**
   - Frontend: in `agents-plugin-tool/frontend/`, run `node build.mjs` and `npm run verify` (all tests including `rail-history-model.test.ts` and typecheck must pass).
   - Go: run `gofmt -l` on touched Go files, `go vet ./...`, `GOOS=windows go vet ./...`, `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...`, `go test -race -count=1 -run 'TestRailHistory|TestDaemonConvHost' ./internal/wsdashboard`, and `go test -tags=browser -c -o /dev/null ./internal/wsdashboard` (plus run `go test -tags=browser -count=1 -run TestRailHistoryBrowser ./internal/wsdashboard` with `NODE_PATH=/Users/kang-sw/.npm/_npx/e41f203b7505f1fb/node_modules` if Chromium/Playwright is accessible).
   - Verify `git status` has no staged/committed files under `agents-plugin-tool/internal/wsdashboard/assets/generated/`.

### Result (a560703294) - 2026-12-15

- **Landed** (`05b3d69c3d..a560703294`):
  - `258579198b` — Go `railHistoryBoundary` + `railHistoryPage.End` (`end,omitempty`) populated from the last raw catalog row whenever `len(catRows) > 0` (partially/fully pending-hot-filtered and exhausted pages), omitted for zero catalog rows; TS `RailHistoryBoundary` + optional `RailHistoryPage.end`.
  - `399f405645` — `RailHistoryModel`: widened `key()`, `rawEnd = page.end ?? page.rows.at(-1)`, mutable `Segment.cursor`/`Gap.end`, private `covered` prefix with merge-on-save, rules 1–4 via a shared `cover(at, cursor, end)` helper; no 0-row `Segment` ever enters `slots`. 8 new unit tests.
  - `5d0c6b9a26` — `TestRailHistoryPageEndBoundary` (tail-filtered, all-filtered, exhausted, zero-row omission); `conv_host_test.go` and `rail_history_browser_test.go` legacy `waitFor` → `wstestutil.Wait` with diagnostics.
  - `a560703294` — review-lite Important fix: dropped the rule-1 `(!gap || !complete)` exception, which leaked `covered` when a leading gap was completely refilled with surviving rows (evicting that segment then reloaded from the partial-refill cursor and skipped the filtered prefix). The regression test fails on the old condition and passes on the fix.
- **Decisions:**
  - Rule 1 now adopts `covered.cursor` for any segment landing at `slots[0]` (append into empty slots, partial or complete leading-gap refill), matching `cover()`'s unconditional adoption in the zero-row case. This deviates from the Decisions text, whose `!complete` exception was a spec defect.
  - `mergeGaps` extends the left `Gap` in place (`left.end = right.end`) instead of replacing both, preserving slot identity for `rail-history.ts` `reconcile()`. Partial gap refill still replaces the `Gap` (its cursor changes), unchanged prior behavior.
  - Legacy `waitFor` helper stays in `index_test.go` (other callers remain).
- **Verification:**
  - `node build.mjs` + `npm run verify`: pass (3980 tests: 3977 pass, 0 fail, 3 pre-existing Playwright-gated skips; typecheck ok; `TestFrontendSourceContract|TestJSTestwaitRatchet` ok; 0 warnings).
  - `node --test src/lib/rail-history-model.test.ts`: 20/20 pass.
  - `gofmt -l` on touched Go files: clean; `go vet ./...` and `GOOS=windows go vet ./...`: clean.
  - `go test -count=1 ./internal/wstestutil/... ./internal/frontendcontract/...`: ok (includes `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
  - `go test -race -count=1 -run 'TestRailHistory|TestDaemonConvHost' ./internal/wsdashboard`: ok.
  - `go test -tags=browser -c -o /dev/null ./internal/wsdashboard`: ok; `WS_PLAYWRIGHT_MODULE=… go test -tags=browser -count=1 -run TestRailHistoryBrowser ./internal/wsdashboard`: PASS (7/7 subtests).
  - No files under `assets/generated/` staged or committed.
- **Review:** code-review-lite found 1 Important (fixed in `a560703294`); code-review-performance:medium clean.

---
title: "프론트엔드 단일 읽기·쓰기 스케줄러 강제, 정적 계약 게이트 및 5대 스크롤 우회 통합"
parent: 261213-epic-frontend-structural-perf-and-authoring-contract
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b6bd9887d67aed9a
sage-review-completeness-reviewed: b6bd9887d67aed9a
completed: 2026-12-13
---

# Frontend Single Read/Write Scheduler Enforcement, Static Contract Gate, and 5 Scroll-Bypass Migrations

## Background

Chrome trace `Trace-20261213T105627.json.gz` (20.7s steady-state scrolling on `/s/eaterybotanicalsnifffreeness`) measured **773.71 ms across 748 forced synchronous layouts**—1.52x larger than the browser's entire normal lifecycle style+layout cost (507.30 ms)—saturating the main thread at 76–100% during active scrolling and causing 325 dropped frames.

Repository archaeology established why repeated optimization rounds failed to prevent relapse:
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout-phase.js` (`wsReadPhase` / `wsWritePhase` / `wsLayoutFlush`) is opt-in: across non-test `.js`/`.ts` files in `frontend/src/`, `internal/wsdashboard/assets/`, and `internal/wswhiteboard/assets/` (excluding generated output), a lexical count of symbol followed by `(` finds 33 `wsReadPhase` occurrences (including declarations; 0 in TypeScript), 163 `requestAnimationFrame`, 71 `ResizeObserver`, and 86 `MutationObserver` occurrences. Capturing scroll registrations exist at `live-producers.ts#L281-L282`, `live-producers.ts#L375-L376`, and `tracker-mount.js#L461-L465`; these counts are source occurrences, not runtime callback counts.
- Five concrete callers directly interleave DOM writes and synchronous layout reads during scroll:
  1. `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js:30-42,82-128` (**352.76 ms rAF / 310.01 ms forced layout**): writes `data-scenery-paused` before calling `geometry()`, which walks all ancestors calling `getComputedStyle` and `getBoundingClientRect` on every scroll frame.
  2. `agents-plugin-tool/frontend/src/lib/companion-state-machine/live-producers.ts:230-248,281,375` (**140.97 ms EventDispatch / 126.61 ms forced layout**): capturing `scroll` listeners on both shell and session frame documents read `target.scrollTop` synchronously on every scroll event.
  3. `agents-plugin-tool/internal/wsdashboard/assets/tracker-mount.js:461-465` + `tracker-search.js:143` + `tracker-writes.js:372-379` (**154.72 ms across 156 scroll events**): capturing `scroll` listener on `document` unconditionally runs full-document `document.querySelectorAll('.tk .irow:hover, .tk .irow:focus-within, .tk .irow.sel')` (`placeShownMore()`) and `insHide()` even while the tracker drawer is closed.
  4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js:240-270,316-328` + `dashboard-board-scroll.js:77-105,136-145` (**300.07 ms rAF / 140.39 ms forced layout**): runs its own rAF + `queueMicrotask` transaction querying `col.clientHeight`, `col.clientWidth`, and `getComputedStyle(col)` instead of ordering all stages through the shared document scheduler; viewport dimension/style reads are conditional on size deliveries, ORDER/VIEWPORT/GEOMETRY flags, or missing height (`dashboard-board-gesture.js#L320-L330`), rather than every SCROLLED frame.
  5. `agents-plugin-tool/internal/wswhiteboard/assets/rail.js:108-131,194-217,325-363` (**part of 86.87 ms forced layout**): executes inside `wsReadPhase` yet mutates the DOM by inserting sticky-header measurement probes and drawing before immediately reading bounds—violating read-phase purity.

## Decisions

- **Unified frontend authoring contract (`(3740)=a`, merged `029a5fa679`):** Enforce the canonical **Read -> Compute -> Write** phase contract codified in `ai-docs/manuals/frontend-authoring.md`. Rejected: keeping scheduling opt-in or applying one-off local rAF wrappers per hotspot.
- **Fail-closed static source contract check (`(3740)=a`):** Reject newly introduced raw scroll-time geometry reads, DOM writes inside `wsReadPhase`, and unsanctioned `requestAnimationFrame` loops automatically in standard Go tests (without Node or Playwright) and mirrored in `npm run verify` (3775). Rejected: relying solely on manual trace reviews or optional Playwright runs.
- **Static checker architecture (3745, technical):** One Go checker is the single source of truth: TypeScript sources are type-stripped through the esbuild Go API (`github.com/evanw/esbuild/pkg/api` `Transform`, loader `ts`, no minify, no lowering by default, source map kept for positions), then every file is parsed by one ES2020+ JS AST parser; `npm run verify` invokes the same Go check (`go test -run` on the checker package) rather than reimplementing it. The parser library is whichever of `github.com/dop251/goja/parser` (already in `go.mod`) or `github.com/tdewolff/parse/v2/js` parses every current file in the three trees. If neither parses the stripped output, lower the input through a fixed esbuild target (positions mapped back through the source map) before failing closed. A file that still does not parse fails the gate. This adds the `github.com/evanw/esbuild` Go module (and `tdewolff/parse` if chosen) to `agents-plugin-tool/go.mod`. Rejected: a parallel Node checker (two sources of truth drift) and regex scanning (cannot trace aliases/helpers).
- **Scheduler job contract (3746, technical):** Follow `frontend-authoring.md` section 3 for the `LayoutScheduler` shape (jobs carry owner, key, generation, cancellation; coalesce by owner/key; reject stale generations; cancel on owner teardown). Keep the existing 8-round recursive read-drain bound as the round cap and add a per-flush job-count cap plus frame-time budget; the implementation picks those two values against the existing browser tests and records them in the Result. Rejected: unbounded draining.
- **Landing baseline and resolution scope (3774, technical):** Only the 5 hotspots are migrated here. Every other existing violation the gate finds (raw rAF loops, raw scroll listeners, unresolved read-phase helpers) enters the symbol-level allowlist at landing, each with file, symbol, reason, and retirement condition; the list only shrinks afterwards. Resolve helpers across each concatenated classic-script bundle (the dashboard and whiteboard fragment sets as served), not file by file, so globals defined in sibling fragments resolve instead of failing closed. Rejected: per-file resolution, which would fail closed on every cross-fragment global.
- **Mirror in `npm run verify`, not `npm test` (3775, technical):** Wire the Go check into `npm run verify` and CI only. `npm test` stays `node --test` as `frontend-authoring.md` section 2 documents. Calling `go test` from every local `npm test` would force a local Go test run, which the no-local-go-test (V3) worker rule forbids. Section 7's "`npm test` / `npm run verify`" is satisfied by `verify`.
- **Shared scheduler fragment location (3760, technical):** `wsdashboard` imports `wswhiteboard` (e.g. `wsdashboard/access.go`), not the reverse, and `go:embed` cannot cross packages. Move the per-document scheduler fragment source into `agents-plugin-tool/internal/wswhiteboard/assets/`. Standalone whiteboard installs it directly; the dashboard includes it from there (exported by `wswhiteboard`) in place of its current copy of `dashboard-layout-phase.js`. The activity-lease registry and residency ledger installed alongside it (3751, 3753) use the same location. Rejected: duplicating the fragment in both packages (drift).
- **Sticky-rail probes only on invalidation (3777, technical):** The rail.js write -> next-frame read -> write probe split runs only when measurements are invalidated (resize, content change, layout-mode change). Steady scrolling places sticky headers from cached measurements in the same frame as the scroll, so headers never trail the scroll by 1-2 frames. Rejected: probing on every scroll frame, which would visibly lag headers.
- **Composite gate sequencing (3747, announced):** The composite long-lived browser budget gate is delivered by `261213-feat-frontend-composite-accumulation-budget-gate`, which lands after this ticket (epic `## Child Tickets` order). Per `frontend-authoring.md` section 8 ("Record ... any missing or deferred gates ... never label an unrun gate as passed"), this ticket's Result records the composite gate as deferred pending that child instead of claiming it.
- **No visible UX change (owner framing, epic):** Migrations change only when reads and writes run. Tracker, scenery, companion scroll velocity, board gestures, and sticky rail headers keep identical visible behavior.
- **Compatibility tier: T0 (transparent).** All runtime changes are browser-local JS/TS edits plus test-only static checks; no HTTP routes, `/mcp` hello, relay payload schemas, stored files, or generated-asset fallback contracts change. Existing behavior when generated TypeScript bundles are absent remains intact.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/)

- Binding manuals: `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/release-compatibility.md`.
- Preserve the no-Node Go build and `go test ./...` contract: the static source contract test must parse all three frontend trees (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`) using Go without requiring Node or Playwright at `go test` time.
- Keep routine `go test` and Playwright runs on `w5090` via `ws/exec.locked(profile: "w5090", ...)` (no local `go test` under corporate V3).
- Preserve existing standalone whiteboard execution (whiteboard scripts running outside the dashboard shell must install the same per-document scheduler with no immediate-execution bypass).
- Preserve all user-visible tracker, scenery, companion scroll-velocity, board gesture, and sticky-rail features—this ticket eliminates layout thrashing and closed-surface work without regressing interactive behavior.

## Prior Decisions

- 261212-bug-whiteboard-scroll-and-switch-layout-batching (2026-12-12, Result): "rail_scroll_deferral_browser_test.go + testdata/rail-scroll-deferral.browser.cjs: covers settle and deadline, with and without the dashboard layout-phase scheduler." — bearing: superseded in part. `frontend-authoring.md` section 3 (029a5fa679, owner-backed) removes the no-scheduler path, so adapt that test's "without scheduler" case to the always-installed scheduler while keeping its settle/deadline coverage.
- 3264863664 (2026-12-11, commit): "TestBoardScrollUpdateBoundaryBrowser 3/3 PASS" — bearing: constrains
- 64522660ef (2026-12-12, commit): "A single layout generation invalidates overflow and scroller caches on explicit owner calls, resize, and guarded layout-mode attribute observation" — bearing: constrains
- e333fc2733 (2026-12-03, commit): "Every frame run (rAF schedule, no-rAF fallback, sync invalidate, flushNow, overview resume) goes through the public viewport.flush entry (gesture.js runFrame)." — bearing: constrains
- 312755d148 (2026-11-30, commit): "Batch boot/swap preparation before one geometry-read/apply pass, defer iterative toolbar probes and nonfree virtualization to later session frames" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Scheduler, TS bridge, five hotspot groups, Go checker, frontend/package.json |
| scope.surface | cross-module | wsReadPhase/wsWritePhase shared by dashboard, whiteboard, and TS callers |
| scope.new_public_symbol | yes | LayoutScheduler browser bridge shared between frontend modules |
| scope.new_type_contract | yes | Proposed typed LayoutScheduler interface; signature unsettled |
| scope.test_surface | new-files | New untagged Go contract test and negative fixtures; existing warm_switch_reads_browser_test.go |
| complexity.reuse_points | confirmed | dashboard-layout-phase.js scheduler, ResizeObserver sizes, existing Go browser harness |
| complexity.side_effect_risk | high | Scheduling and cancellation change timing across five interactive surfaces |
| risk.correctness | high | Phase purity and next-frame probe staging must preserve scroll anchors and gestures |
| risk.fit | high | Cross-tree singleton delivery and conservative JS/TS helper analysis need architecture choices |
| risk.test | high | New AST fence and pure-scroll browser coverage; existing swap test does not cover five surfaces |
| risk.security_or_contract | moderate | T0 target preserves endpoints, relay schemas and optional generated-module behavior |

## Phases

### Phase 1: Enforced Per-Document Scheduler, Static Contract Fence, and 5-Hotspot Migration

1. **Per-document scheduler contract and TypeScript bridge:**
   - Harden `agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout-phase.js` as the single per-document `wsReadPhase` / `wsWritePhase` scheduler supporting owner/key coalescing, generation/cancellation tokens, bounded read draining, and next-frame deferral for work queued by writes.
   - Relocate the fragment source to `agents-plugin-tool/internal/wswhiteboard/assets/` and have the dashboard include it from there (3760). Install the same scheduler on standalone whiteboard boot and remove the immediate-execution fallbacks that bypass phasing.
   - Add a typed `LayoutScheduler` interface and browser adapter under `agents-plugin-tool/frontend/src/lib/` so TypeScript modules schedule reads/writes through the document singleton while keeping pure logic independent of browser globals.
   - Add dev/test phase-violation assertions: track active phase (`read` vs `write`) and throw/fail in test and dev modes if a `wsReadPhase` callback mutates DOM/styles/attributes or a `wsWritePhase` callback queries layout geometry.

2. **Fail-closed static source contract test (Go + Node parity):**
   - Implement an untagged Go test under `agents-plugin-tool/` using a Go JS/TS AST parser (not brittle regex) scanning all non-test source files across `agents-plugin-tool/frontend/src/`, `agents-plugin-tool/internal/wsdashboard/assets/`, and `agents-plugin-tool/internal/wswhiteboard/assets/`.
   - Enforce:
     - Raw `scroll` listener registrations are permitted only in designated adapters or explicit allowlist entries; listener bodies may record target/timestamp and schedule a read-phase job, never read layout geometry (`scrollTop`, `getBoundingClientRect`, `getComputedStyle`, `clientHeight`, etc.) synchronously.
     - `wsReadPhase` callbacks (including conservatively traced helper calls) must not invoke DOM/style/attribute mutation APIs; unresolved potentially mutating helpers fail closed unless explicitly classified.
     - Raw `requestAnimationFrame` acquisition is rejected outside designated scheduler/rendering entry points and explicit symbol-level allowlist entries.
     - Allowlist entries must name exact file, symbol, reason, and retirement condition; fail on stale/unused allowlist entries and forbid file-wide wildcards.
   - Add negative fixture tests proving aliases, helper indirection, style/attribute setters, and capture-phase scroll variants are caught.
   - Wire `agents-plugin-tool/frontend/package.json` `verify` to invoke the identical Go static check so both `go test` and `npm run verify` enforce one source of truth (3775).
   - Seed the allowlist with every pre-existing violation outside the 5 migrated hotspots, and resolve helpers per concatenated bundle (3774).

3. **Migrate all 5 verified bypasses onto the enforced contract (and retire their allowlist slots):**
   - **`gal-launch.js`:** Short-circuit when scenery is inactive/hidden; split `sync()` so geometry reads run in `wsReadPhase` (caching overflow-clipping ancestors across steady scroll) and `data-scenery-paused` / portal mutations apply strictly in `wsWritePhase`.
   - **`frontend/src/lib/companion-state-machine/live-producers.ts`:** Change capturing `scroll` handlers to only record target/timestamp and request a coalesced `LayoutScheduler` read-phase sample (`scrollTop`), publishing velocity without synchronous mid-frame layout reads. Rebuild generated bundles via `node build.mjs --install`.
   - **`tracker-mount.js` / `tracker-search.js` / `tracker-writes.js`:** Gate the document scroll listener so it does zero DOM queries (`placeShownMore`, `insHide`, `mentionSync`, `openerMoved`) when the tracker drawer, tooltip, mention popup, and item menu are closed/inactive, and route any active-scroll geometry reads through `wsReadPhase`.
   - **`dashboard-board-gesture.js` & `dashboard-board-scroll.js`:** Route viewport read/plan/write stages through the shared per-document scheduler rather than an isolated rAF/microtask loop; reuse `ResizeObserver` `borderBoxSize`/`contentRect` instead of re-querying `clientHeight`/`clientWidth`/`getComputedStyle` on the current conditional viewport-measurement path (`dashboard-board-gesture.js#L320-L330`); ensure `virtualReconcile()` runs in the write stage.
   - **`wswhiteboard/assets/rail.js`:** Split sticky-panel probe handling into strict phase stages (probe insertion in `wsWritePhase` -> bounds read in next-frame `wsReadPhase` -> probe cleanup and drawing in `wsWritePhase`), eliminating the write-inside-read violation. Run that sequence only on invalidation; steady scroll draws from cached measurements in the same frame (3777).

4. **Verification:**
   - Rebuild frontend bundles (`node build.mjs --install`) and run `npm test` + JS asset tests on `w5090`.
   - Run the new untagged Go static source contract test (including negative fixtures) and focused `internal/wsdashboard` + `internal/wswhiteboard` Go tests on `w5090`.
   - Run existing swap browser test (`warm_switch_reads_browser_test.go`) plus focused Playwright/unit regressions verifying zero forced layouts during steady scrolling across the 5 migrated surfaces and zero behavioral regressions for tracker, scenery, companion scroll velocity, board gestures, and sticky rail headers. Include a check that sticky-header placement matches the scroll position in the same frame during steady scrolling (3777).
   - Confirm T0 compatibility (generated-bundle-absent fallback still works cleanly).
   - Record the composite long-lived browser budget gate as deferred pending `261213-feat-frontend-composite-accumulation-budget-gate` (3747).

### Result (0731b1f9d3) - 2026-12-13

**Scope:**
- **Owner cut `(3804)=a` (2026-12-13 15:10 KST, supersedes `(3803)=a`):** Items 1, 2, and 4 landed. Item 3 landed for three of the five hotspots: `gal-launch.js`, `live-producers.ts`, and tracker. The board migration (`dashboard-board-gesture.js` / `dashboard-board-scroll.js`) and the rail migration (`rail.js`, including the (3777) same-frame sticky-header check) are deferred to a follow-up ticket that the lead creates after merge. The C4 board checkpoint `eeb45ef9e0` was reverted by `1a691e2dbe`, and the tree after the revert is identical to `5df4e60a8d`.
- **Owner cut `(3806)=a` (2026-12-13 16:42 KST):** Dashboard browser verification is limited to the touched areas, and the full `wsdashboard -tags browser` sweep was waived (see Verification).
- The phase plan text above is unchanged.

**What landed:**
- **Scheduler (`6bde6533b5`, `d6ec863d75`, `5df4e60a8d`, `1f3a006f56`, `ece848d63a`):**
  - **Location and install:** The scheduler moved to `internal/wswhiteboard/assets/layout-phase.js` (3760). The dashboard includes it from there, standalone whiteboard installs it directly, and the immediate-execution fallbacks are removed.
  - **Job contract:** Jobs coalesce by owner/key. Generation tokens reject stale work, including across read, write, and post slots. Owner cancellation is supported. Idle owner/key entries without generations are released; `residency()` is the diagnostic.
  - **Caps (3746):** The existing 8-round read drain is kept as `ROUND_CAP`. Each flush also caps reads at `READ_JOB_CAP=512` jobs and `READ_BUDGET_MS=8`; a 4 ms budget fragmented ordinary boot reads. Writes that were already computed still apply when readers yield.
  - **Post-write stage:** `wsPostWriteRead` adds a bounded post-write read stage. A flush runs read rounds, then the write batch, then the postWriteRead batch, then one trailing write round.
  - **Phase assertions:** `wsLayoutPhaseAssert` is opt-in and records or throws on phase violations.
  - **TypeScript bridge:** A typed `LayoutScheduler` interface and browser adapter live under `frontend/src/lib/`.
- **Static gate (`bbf92f80ad`..`1a6ced48a3`, `internal/frontendcontract`):**
  - **Parsing:** An untagged Go test strips TypeScript through the esbuild Go API (`v0.28.2`) and parses all three trees with `dop251/goja`.
  - **Rules:** `raf`, `scroll-listener`, `scroll-listener-read`, `read-phase-write`, and `read-phase-unresolved`. Helpers are resolved per concatenated classic-script bundle through the exposed bundle manifests (3774).
  - **Allowlist:** Rows are exact rule/file/symbol entries with a reason and a retirement condition. The test rejects duplicate, wildcard, empty, stale, and unknown rows. An exact ratchet requires the row count to equal `DebtCeiling`.
  - **`npm run verify`:** Runs the same Go test (3775).
  - **Debt ceiling:** Seeded at 321 rows, including 11 permanent adapter rows. Lowered to 320 by gal-launch, 318 by companion, and 298 by tracker (final).
- **gal-launch (`432e2c81ae`, `ece848d63a`):**
  - Inactive scenery does zero DOM queries and acquires no frame.
  - Geometry reads run in the read phase, with clipping ancestors cached across steady scroll. `data-scenery-paused` and portal writes run in the write phase.
  - `pointerSeq` fencing keeps `pointerleave` and blur final, so a queued pointer move cannot undo them.
- **Companion (`c098bb2d07`, `e67f2f675e`):** Capturing scroll handlers only record the target and timestamp, then request a coalesced scheduler read sample. A hidden `scrollend` still publishes zero synchronously, without reading geometry.
- **Tracker (`67aeb4f93e`, `f26c657054`):** Scroll reads and placement writes run as coalesced scheduler jobs. When the tracker is closed, its scroll handling does zero DOM queries. Tooltip and insertion cleanup, the close-on-opener-movement rule, and render sizing are preserved.
- **Whiteboard test harnesses (`80f12401af`):** Legacy Node and browser harnesses now load the production scheduler before the scripts under test.
- **Dashboard test harnesses (`6bf7426f04`, `0731b1f9d3`):**
  - Legacy VM and Chromium fixtures now load the production scheduler through `testdata/scheduler-source.cjs`. It returns `layout-phase.js`, or the pre-relocation `dashboard-layout-phase.js` at base, so the same harness runs on both sides.
  - The fixtures call `wsLayoutFlush()` where the old code ran synchronously.
- **Board-json golden (`d53a6f14a8`):** Regenerated with `WS_UPDATE_BOARD_JSON_GOLDEN=1`. The doc-frame bundle now includes `layout-phase.js`, so the content-hashed frame JS changes the snapshot's rev/th/ref/slot hashes. The byte diff contained only those hash values, with no structural change.
- **No assertion was relaxed:** All harness and golden commits change test files only.

**Verification (all on w5090):**
- **Final frontend build (`ece848d63a`):** No production code changed after `ece848d63a`; later commits touch only tests, testdata, and the golden.
  - `node build.mjs --install` + `npm run verify`: 3782/3782 pass, 0 skipped, 0 warnings. The 14 log lines that match "warn" are test names.
  - `remote-chat/ui-attachments.test.ts` run in isolation: 3/3 runs, each 8/8. The one earlier failure happened under load, in a file this ticket does not touch.
  - `generate-package-assets.py`: PASS.
  - `go vet` on `frontendcontract`, `wsdashboard`, and `wswhiteboard`: PASS.
  - `go test ./internal/frontendcontract`, including negative fixtures: PASS.
- **`go test -tags browser ./internal/wswhiteboard/...` (`80f12401af`):** Everything passes except `TestTopicStateCompactBrowser`, which fails the same way at base `9bd7117728` (a 30 s `waitForFunction` timeout). 0 skips.
  - The 11 tests repaired in `80f12401af` pass at HEAD. They also pass on a base export carrying the same harness files, which shows the harness changes do not depend on this branch.
  - `TestTopicTicketIconBrowser`: 4/4 at HEAD and 4/4 at base. Its single earlier failure happened under load.
- **`go test -tags browser ./internal/wsdashboard/`, touched areas only (`(3806)=a`):**
  - **One `-run` job covered:** script bundles and source maps, `TestSwapLayoutPhaseContracts`, `TestGalleryModel`, `TestGalLaunchSteadyScrollBrowser`, `TestCompanionScrollProducerBrowser`, `TestTracker*`, `TestDrawer*`, warm/session swap, board scroll stability, controller, and live-blank viewport, `TestGeneratedAsset*`, and `TestBoardJSONGoldenParity`.
  - **Result:** 115 pass, 0 skips, 2 failures. Both fail identically at base `9bd7117728`:
    - `TestSwapForcedLayoutsBrowser`: forced layouts [4,7,6] at HEAD, the same as the base array.
    - `TestSessionSwapBrowser`: the `A -> B -> A leaks no observed` check, with ResizeObserver count 84→85 at HEAD and 2/2 runs at base with identical counts.
  - **Missing-scheduler fixtures, one exact-name run at HEAD:**
    - 9 pass: `TestBoardStateFilter`, `TestBoardStateFilterAsks`, `TestBoardStateFilterTickets`, `TestBoardStateFilterPinnedGalleryExempt`, `TestBoardToolbarPlacementAndCounts`, `TestToolbarTerminalAvailability`, `TestToolbarFloatingGeometry`, `TestTitleClickScrollTopContracts`, and `TestBoardExposureNoHiddenLayoutUnderNode`.
    - 4 fail on board assertions: `TestBoardSnapDeck0512Browser`, `TestBoardScrollP1FixesBrowser`, `TestBoardSnapDeckP3Browser`, and `TestBoardSnapDeckP4Browser`. Base with the identical harness produces the same 24 failing node:test subtests, with the same messages. These assertions only held under the synchronous no-scheduler fallback that the real dashboard never used, so this is existing board-fixture debt, not a regression from this ticket.
  - **`TestBoardJSONGoldenParity` after regeneration:** PASS ×2 (`-count=2`); the 5 `src/board-json/*.test.ts` suites pass 25/25.
- **Per-hotspot Chromium traces (from the leaf commits):** Each measured 0 forced layouts and 0 phase violations.
  - gal-launch: focused scenery trace.
  - Companion: `TestCompanionScrollProducerBrowser`, covering the shell and frame documents.
  - Tracker: closed and open scroll traces. `TestTracker|TestDrawers`: 88 pass.
- **Swap test (`TestSwapForcedLayoutsBrowser`, cap ≤5):** Fails at base as well. Base arrays: [4,7,6] and [3,6,6]. Spine `5df4e60a8d` arrays: [3,8,6] and [4,9,6]. The gate was not weakened.
- **T0 compatibility:** The generated-bundle-absent fallback is covered by `TestGeneratedAssetEmbedSmoke`, `TestGeneratedAssetDevRoot`, `TestGeneratedAssetMissingLiveModuleRequired`, and `TestGeneratedAssetMissingLiveModuleFailsDashboardBuild`. All pass in the touched-area run.

**Deferred / not claimed:**
- **Full `wsdashboard -tags browser` sweep, waived by `(3806)=a`:** An earlier full run at HEAD hit its 45-minute limit and never reached the later test files. These failures from it were not triaged:
  - **Also fail at base (partial targeted base run):** `TestAppearanceFontsBrowser`, `TestAutoPermissionControls`, `TestAuxiliaryDeferralContracts`, `TestBand3BoardWidthDoesNotLeakBrowser`, `TestBoardBulkHoldBrowser`, `TestBoardChatSmallUXBrowser`, `TestBoardHoldHeaderOverviewRailBrowser`, `TestBoardHoldPillBrowser`, `TestBoardHoldScrollBrowser`, `TestBoardPanelFullscreenBrowser`, and `TestBoardScrollUpdateBoundaryBrowser`.
  - **Not checked at base:** `TestBoardSnapDeck0512Contracts`, `TestBoardSnapDeckP2Browser`, `TestBoardSnapDeckFeelBrowser`, `TestBoardStateFilterBrowser`, `TestPinnedCardsIgnoreBoardFilterBrowser`, `TestBoardToolbarCollapseBrowser`, `TestBoardTopicMaximizeBrowser`, and `TestBoardTopicUnitsBrowser`.
  - **From the partial run of the later test files:**
    - `TestBundleBadgeSurfaces` fails with `ReferenceError: leadEpoch is not defined`. Neither `dashboard-leads.js`, `dashboard-composer-pickers.js`, nor that test's files are changed by this ticket.
    - `TestCaptureHandoffBrowser` was killed at 180 s while w5090 load was about 254.
  - **Evidence the waiver relied on:** `npm run verify` 3782/3782, `frontendcontract`, assets, `go vet`, full `wswhiteboard -tags browser`, the touched-area `wsdashboard` run above, and both independent reviews.
- **Composite gate:** The composite long-lived browser budget gate is deferred to `261213-feat-frontend-composite-accumulation-budget-gate` (3747). It was not run.
- **Board and rail:** Both migrations are deferred under `(3804)=a`. The 4 board browser fixtures above, which fail at base too, go to the same follow-up.
- **Notes for the board follow-up, from the C4 attempt:**
  - An explicit shared flush must not close a batch that is still open in the same task.
  - Treat a ResizeObserver entry as "not rendered" only when its border-box is 0×0, and round its sizes the way `clientHeight` does.
  - In a swap boot, the apply step of a nested read must stay synchronous.
  - Keep the synchronous no-RAF fallback and the `typeof queueMicrotask` guards. Do not add globals to test fixtures.
  - The board LRU-bound test fails identically on the old board code, so that failure predates this work.
- **Checker gaps:**
  - Shorthand-method and unresolved-member resolution (e.g. `{ flush }`).
  - The read-phase effect walker handles `CallExpression` but not `NewExpression` (`checker.go`), so a constructor called inside a read phase can mutate the DOM without a finding.
- **Lite review:** The verdict was "blocked: incomplete coverage" because the reviewer did not read `wswhiteboard/script_bundles.go`, the tail of `render_assets.go`, or the allowlist rows. Its 3 Important findings and 1 Minor finding, plus the perf reviewer's 1 Important finding, were fixed in `1f3a006f56` and `ece848d63a`. The one exception is the `NewExpression` gap above, which is deferred.


## Resolution (2026-12-13)

Phase 1 landed within the scope cuts: owner (3804)=a deferred the board and rail migrations to a follow-up ticket, and owner (3806)=a limited dashboard browser verification to the touched areas.

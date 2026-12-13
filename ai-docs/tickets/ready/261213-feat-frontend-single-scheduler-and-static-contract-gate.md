---
title: "프론트엔드 단일 읽기·쓰기 스케줄러 강제, 정적 계약 게이트 및 5대 스크롤 우회 통합"
parent: 261213-epic-frontend-structural-perf-and-authoring-contract
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b6bd9887d67aed9a
sage-review-completeness-reviewed: b6bd9887d67aed9a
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

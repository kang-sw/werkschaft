---
title: "프론트엔드 단일 읽기·쓰기 스케줄러 강제, 정적 계약 게이트 및 5대 스크롤 우회 통합"
parent: 261213-epic-frontend-structural-perf-and-authoring-contract
---

# Frontend Single Read/Write Scheduler Enforcement, Static Contract Gate, and 5 Scroll-Bypass Migrations

## Background

Chrome trace `Trace-20261213T105627.json.gz` (20.7s steady-state scrolling on `/s/eaterybotanicalsnifffreeness`) measured **773.71 ms across 748 forced synchronous layouts**—1.52x larger than the browser's entire normal lifecycle style+layout cost (507.30 ms)—saturating the main thread at 76–100% during active scrolling and causing 325 dropped frames.

Repository archaeology established why repeated optimization rounds failed to prevent relapse:
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout-phase.js` (`wsReadPhase` / `wsWritePhase` / `wsLayoutFlush`) is opt-in (33 call sites, 0 in TypeScript) alongside 151 `requestAnimationFrame`, 71 `ResizeObserver`, 86 `MutationObserver`, and 22+ capturing `scroll` registrations.
- Five concrete callers directly interleave DOM writes and synchronous layout reads during scroll:
  1. `agents-plugin-tool/internal/wsdashboard/assets/gal-launch.js:30-42,82-128` (**352.76 ms rAF / 310.01 ms forced layout**): writes `data-scenery-paused` before calling `geometry()`, which walks all ancestors calling `getComputedStyle` and `getBoundingClientRect` on every scroll frame.
  2. `agents-plugin-tool/frontend/src/lib/companion-state-machine/live-producers.ts:230-248,281,375` (**140.97 ms EventDispatch / 126.61 ms forced layout**): capturing `scroll` listeners on both shell and session frame documents read `target.scrollTop` synchronously on every scroll event.
  3. `agents-plugin-tool/internal/wsdashboard/assets/tracker-mount.js:461-465` + `tracker-search.js:143` + `tracker-writes.js:372-379` (**154.72 ms across 156 scroll events**): capturing `scroll` listener on `document` unconditionally runs full-document `document.querySelectorAll('.tk .irow:hover, .tk .irow:focus-within, .tk .irow.sel')` (`placeShownMore()`) and `insHide()` even while the tracker drawer is closed.
  4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js:240-270,316-328` + `dashboard-board-scroll.js:77-105,136-145` (**300.07 ms rAF / 140.39 ms forced layout**): runs its own rAF + `queueMicrotask` transaction querying `col.clientHeight`, `col.clientWidth`, and `getComputedStyle(col)` instead of ordering through the shared document scheduler and reusing `ResizeObserver` sizes.
  5. `agents-plugin-tool/internal/wswhiteboard/assets/rail.js:108-131,194-217,325-363` (**part of 86.87 ms forced layout**): executes inside `wsReadPhase` yet mutates the DOM by inserting sticky-header measurement probes and drawing before immediately reading bounds—violating read-phase purity.

## Decisions

- **Unified frontend authoring contract (`(3740)=a`, merged `029a5fa679`):** Enforce the canonical **Read -> Compute -> Write** phase contract codified in `ai-docs/manuals/frontend-authoring.md`. Rejected: keeping scheduling opt-in or applying one-off local rAF wrappers per hotspot.
- **Fail-closed static source contract check (`(3740)=a`):** Reject newly introduced raw scroll-time geometry reads, DOM writes inside `wsReadPhase`, and unsanctioned `requestAnimationFrame` loops automatically in standard Go tests (without Node or Playwright) and mirrored in `npm test`. Rejected: relying solely on manual trace reviews or optional Playwright runs.
- **Compatibility tier: T0 (transparent).** All runtime changes are browser-local JS/TS edits plus test-only static checks; no HTTP routes, `/mcp` hello, relay payload schemas, stored files, or generated-asset fallback contracts change. Existing behavior when generated TypeScript bundles are absent remains intact.

## Constraints

- Binding manuals: `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/release-compatibility.md`.
- Preserve the no-Node Go build and `go test ./...` contract: the static source contract test must parse all three frontend trees (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`) using Go without requiring Node or Playwright at `go test` time.
- Keep routine `go test` and Playwright runs on `w5090` via `ws/exec.locked(profile: "w5090", ...)` (no local `go test` under corporate V3).
- Preserve existing standalone whiteboard execution (whiteboard scripts running outside the dashboard shell must install the same per-document scheduler with no immediate-execution bypass).
- Preserve all user-visible tracker, scenery, companion scroll-velocity, board gesture, and sticky-rail features—this ticket eliminates layout thrashing and closed-surface work without regressing interactive behavior.

## Phases

### Phase 1: Enforced Per-Document Scheduler, Static Contract Fence, and 5-Hotspot Migration

1. **Per-document scheduler contract and TypeScript bridge:**
   - Harden `agents-plugin-tool/internal/wsdashboard/assets/dashboard-layout-phase.js` as the single per-document `wsReadPhase` / `wsWritePhase` scheduler supporting owner/key coalescing, generation/cancellation tokens, bounded read draining, and next-frame deferral for work queued by writes.
   - Install the same scheduler implementation on standalone whiteboard boot (remove immediate-execution fallbacks that bypass phasing).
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
   - Wire `agents-plugin-tool/frontend/package.json` verification to invoke the identical static check so both `go test` and `npm test` enforce one source of truth.

3. **Migrate all 5 verified bypasses onto the enforced contract (and retire their allowlist slots):**
   - **`gal-launch.js`:** Short-circuit when scenery is inactive/hidden; split `sync()` so geometry reads run in `wsReadPhase` (caching overflow-clipping ancestors across steady scroll) and `data-scenery-paused` / portal mutations apply strictly in `wsWritePhase`.
   - **`frontend/src/lib/companion-state-machine/live-producers.ts`:** Change capturing `scroll` handlers to only record target/timestamp and request a coalesced `LayoutScheduler` read-phase sample (`scrollTop`), publishing velocity without synchronous mid-frame layout reads. Rebuild generated bundles via `node build.mjs --install`.
   - **`tracker-mount.js` / `tracker-search.js` / `tracker-writes.js`:** Gate the document scroll listener so it does zero DOM queries (`placeShownMore`, `insHide`, `mentionSync`, `openerMoved`) when the tracker drawer, tooltip, mention popup, and item menu are closed/inactive, and route any active-scroll geometry reads through `wsReadPhase`.
   - **`dashboard-board-gesture.js` & `dashboard-board-scroll.js`:** Route viewport read/plan/write stages through the shared per-document scheduler rather than an isolated rAF/microtask loop; reuse `ResizeObserver` `borderBoxSize`/`contentRect` instead of re-querying `clientHeight`/`clientWidth`/`getComputedStyle` on every `SCROLLED`/`GEOMETRY` frame; ensure `virtualReconcile()` runs in the write stage.
   - **`wswhiteboard/assets/rail.js`:** Split sticky-panel probe handling into strict phase stages (probe insertion in `wsWritePhase` -> bounds read in next-frame `wsReadPhase` -> probe cleanup and drawing in `wsWritePhase`), eliminating the write-inside-read violation.

4. **Verification:**
   - Rebuild frontend bundles (`node build.mjs --install`) and run `npm test` + JS asset tests on `w5090`.
   - Run the new untagged Go static source contract test (including negative fixtures) and focused `internal/wsdashboard` + `internal/wswhiteboard` Go tests on `w5090`.
   - Run existing swap browser test (`warm_switch_reads_browser_test.go`) plus focused Playwright/unit regressions verifying zero forced layouts during steady scrolling across the 5 migrated surfaces and zero behavioral regressions for tracker, scenery, companion scroll velocity, board gestures, and sticky rail headers.
   - Confirm T0 compatibility (generated-bundle-absent fallback still works cleanly).

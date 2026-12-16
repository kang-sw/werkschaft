---
title: "보드·레일 스크롤 레이아웃 읽기 스케줄러 마이그레이션 및 #bcol 래칫 제거 ((3804)=a·(4936)=a·(4937)=a 후속)"
blocked-by:
  - 261213-feat-frontend-composite-accumulation-budget-gate
related:
  261213-feat-frontend-composite-accumulation-budget-gate: follow-up-retires-board-rail-ratchet
---

# Migrate board and whiteboard rail scroll paths to `wsLayoutScheduler` and retire `#bcol` ratchets

## Background

The layout-scheduler migration (`0731b1f9d3`) completed 3 of 5 forced-layout hotspots and deferred the remaining board (`dashboard-board-gesture.js`, `dashboard-board-scroll.js`) and whiteboard rail (`wswhiteboard/assets/rail.js`, plus the `(3777)` sticky-header check) scroll bypasses to a follow-up ticket under Owner decision `(3804)=a` (the earlier C4 board migration attempt was reverted `eeb45ef9e0 -> 1a691e2dbe`).

Those deferred bypasses remain tracked as debt rows in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (current `DebtCeiling=281` in `agents-plugin-tool/internal/frontendcontract/allowlist.go`). Under Owner decision `(4259)=c` (ticket `(3986)` on `261213-feat-frontend-composite-accumulation-budget-gate`), the composite accumulation budget gate lands immediately with hard `0` forced layouts everywhere else and isolates stack-attributed `#bcol` forced layouts behind temporary decrease-only ratchets.

During calibration of `261213-feat-frontend-composite-accumulation-budget-gate`, Owner settled two addendum decisions (`(4936)=a` and `(4937)=a`, 2026-12-16) assigning the remaining `#bcol` decrease-only ceilings to this ticket:

- **`(4936)=a`:** `#bcol` deferred gesture-scroll-loop forced layouts (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-gesture.js` `flush`/`frame`) and the `#bcol` `schedulerReadPassFlush` decrease-only ratchet (`~32` -> `<= 1`).
- **`(4937)=a`:** 3 non-gesture `#bcol` forced-layout sites:
  1. `agents-plugin-tool/internal/wswhiteboard/assets/stream-navigation.js` history height measurement (`.history-live` `getBoundingClientRect().height`, ~4 layouts),
  2. `agents-plugin-tool/internal/wswhiteboard/assets/stream.js` `readyHeight` (`getBoundingClientRect()` / `getClientRects()`, ~4 layouts),
  3. `about:srcdoc` card-content initialization forced layout (~4 layouts).
  (`virtualHasSelection` 2 sites are fixed directly inside `261213-feat-frontend-composite-accumulation-budget-gate` and are not part of this ticket.)

This follow-up ticket tracks migrating the board/rail scroll paths and the three non-gesture `#bcol` sites onto `wsLayoutScheduler`, removing their `allowlist.tsv` debt rows, and burning down the `#bcol` forced-layout and `schedulerReadPassFlush` decrease-only ratchets in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` to hard `0` forced layouts and `<= 1` read-pass flush.

## Decisions

- `(3804)=a` & `(4259)=c` (Owner confirmed): Keep the board/rail scroll migration in a dedicated follow-up ticket so `261213-feat-frontend-composite-accumulation-budget-gate` can enforce hard `0` forced layouts on every other surface immediately without reversing `(3804)=a`.
- `(4936)=a` (Owner confirmed): This ticket also owns burning down the composite gate's decrease-only `#bcol` ceilings for deferred gesture-scroll-loop forced layouts (`dashboard-board-gesture.js` `flush`/`frame`) and `#bcol` `schedulerReadPassFlush` (`~32` -> `<= 1`).
- `(4937)=a` (Owner confirmed): This ticket also owns eliminating the 3 non-gesture `#bcol` forced-layout sites (`stream-navigation.js` history height, `wswhiteboard/assets/stream.js` `readyHeight`, and `about:srcdoc` card-content init) and retiring their composite-gate ceilings (`virtualHasSelection` 2 sites remain in `261213-feat-frontend-composite-accumulation-budget-gate`).
- Compatibility tier: **T0 transparent** (`ai-docs/manuals/release-compatibility.md`) — frontend asset scheduling refactor, static contract allowlist tightening, and test ratchet retirement only; no MCP, daemon wire, or on-disk store changes.

## Constraints

- Follow `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`).
- Scope covers:
  1. The three deferred scroll files (`dashboard-board-gesture.js` including `flush`/`frame`, `dashboard-board-scroll.js`, `wswhiteboard/assets/rail.js`, plus the `(3777)` sticky-header check),
  2. The 3 non-gesture `#bcol` sites (`wswhiteboard/assets/stream-navigation.js` history height, `wswhiteboard/assets/stream.js` `readyHeight`, and the `about:srcdoc` card-content init site — confirm the exact script origin inside rendered `srcdoc` HTML from the composite-gate stack trace rather than assuming a standalone filename),
  3. Their `allowlist.tsv` debt entries and `DebtCeiling` tightening, and
  4. Retiring the `#bcol` forced-layout and `schedulerReadPassFlush` (`~32` -> `<= 1`) decrease-only ratchets in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` / `composite-budget.browser.cjs`.
- Out of scope: `virtualHasSelection` (2 sites, fixed directly in `261213-feat-frontend-composite-accumulation-budget-gate`), `#convo` `dashboard-convo-scroll.js` (`261216-refactor-convo-scroll-read-write-phase-split`), and board virtualizer restore refetch / detached DOM leak (`261216-bug-board-virtual-restore-range-refetch-and-detached-stream-leak`).
- Investigate and avoid repeating the regressions that caused the C4 board revert (`eeb45ef9e0 -> 1a691e2dbe`), preserving board drag/pan/scroll gesture fidelity and whiteboard rail sticky-header behavior.
- Keep browser tests host-neutral (no hardcoded machine lock profiles) and compliant with `rule.unified-test-wait-criteria`.

## Phases

### Phase 1: Migrate board/rail scroll and non-gesture `#bcol` sites onto `wsLayoutScheduler` and retire `#bcol` composite ratchets

1. Inspect the reverted C4 migration (`eeb45ef9e0 -> 1a691e2dbe`), every remaining debt entry in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` for `dashboard-board-gesture.js`, `dashboard-board-scroll.js`, and `wswhiteboard/assets/rail.js`, and the composite-gate stack traces for the 3 non-gesture `#bcol` sites (`stream-navigation.js` `.history-live` height, `wswhiteboard/assets/stream.js` `readyHeight`, and `about:srcdoc` card-content init).
2. Batch geometry reads and DOM writes through `wsLayoutScheduler` across `dashboard-board-gesture.js` (`flush`/`frame`), `dashboard-board-scroll.js`, `wswhiteboard/assets/rail.js` (including the `(3777)` sticky-header check), and the 3 non-gesture `#bcol` sites, driving `#bcol` forced layouts to `0` and `#bcol` `schedulerReadPassFlush` from `~32` down to `<= 1` without breaking gesture latency, sticky-header pinning, or `srcdoc` card sizing.
3. Remove the migrated debt rows from `allowlist.tsv` (tightening `DebtCeiling` in `agents-plugin-tool/internal/frontendcontract/allowlist.go`) and retire the temporary `#bcol` forced-layout and `schedulerReadPassFlush` ratchets in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` / `composite-budget.browser.cjs`.
4. Verification:
   - `npm run --prefix agents-plugin-tool/frontend verify` (including `TestFrontendSourceContract*` and `TestJSTestwaitRatchet`).
   - `go test -count=1 ./internal/frontendcontract/... ./internal/wstestutil/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
   - Targeted `WS_REQUIRE_BROWSER_GATE=1` composite accumulation budget gate passing with `0` `#bcol` forced layouts (gesture + 3 non-gesture sites) and `#bcol` `schedulerReadPassFlush <= 1`, plus targeted board-gesture and whiteboard-rail browser tests.
   - Independent `code-review-lite` and `code-review-performance`.

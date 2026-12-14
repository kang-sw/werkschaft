---
title: "보드·레일 스크롤 레이아웃 읽기 스케줄러 마이그레이션 ((3804)=a 후속)"
related:
  261213-feat-frontend-composite-accumulation-budget-gate: follow-up-retires-board-rail-ratchet
---

# Migrate board and whiteboard rail scroll paths to `wsLayoutScheduler`

## Background

The layout-scheduler migration (`0731b1f9d3`) completed 3 of 5 forced-layout hotspots and deferred the remaining board (`dashboard-board-gesture.js`, `dashboard-board-scroll.js`) and whiteboard rail (`wswhiteboard/assets/rail.js`, plus the `(3777)` sticky-header check) scroll bypasses to a follow-up ticket under Owner decision `(3804)=a` (the earlier C4 board migration attempt was reverted `eeb45ef9e0 -> 1a691e2dbe`).

Those deferred bypasses remain tracked as debt rows in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` (`DebtCeiling=287`). Under Owner decision `(4259)=c` (ticket `(3986)` on `261213-feat-frontend-composite-accumulation-budget-gate`), the composite accumulation budget gate lands immediately with hard `0` forced layouts everywhere else and isolates only stack-attributed forced layouts from those three exact files behind a temporary decrease-only ratchet.

This follow-up ticket tracks migrating those three files onto `wsLayoutScheduler`, removing their `allowlist.tsv` debt rows, and retiring the temporary board/rail ratchet to hard `0` across all documents.

## Decisions

- `(3804)=a` & `(4259)=c` (Owner confirmed): Keep the board/rail scroll migration in a dedicated follow-up ticket so `261213-feat-frontend-composite-accumulation-budget-gate` can enforce hard `0` forced layouts on every other surface immediately without reversing `(3804)=a`.
- Compatibility tier: **T0 transparent** (`ai-docs/manuals/release-compatibility.md`) — frontend asset scheduling refactor and test ratchet retirement only; no MCP, daemon wire, or on-disk store changes.

## Constraints

- Follow `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, and `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`).
- Scope is limited to the three deferred files (`dashboard-board-gesture.js`, `dashboard-board-scroll.js`, `wswhiteboard/assets/rail.js`, plus the `(3777)` sticky-header check), their `allowlist.tsv` debt entries, and retiring the board/rail forced-layout ratchet in the composite accumulation budget gate.
- Investigate and avoid repeating the regressions that caused the C4 board revert (`eeb45ef9e0 -> 1a691e2dbe`), preserving board drag/pan/scroll gesture fidelity and whiteboard rail sticky-header behavior.

## Phases

### Phase 1: Migrate board and whiteboard rail scroll paths and retire the composite ratchet

1. Inspect the reverted C4 migration (`eeb45ef9e0 -> 1a691e2dbe`) and every remaining debt entry in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` for `dashboard-board-gesture.js`, `dashboard-board-scroll.js`, and `wswhiteboard/assets/rail.js`.
2. Batch geometry reads and DOM writes in those three files through `wsLayoutScheduler` (including the `(3777)` sticky-header check), verifying zero forced synchronous layouts during board and rail scrolling without breaking gesture latency or sticky-header pinning.
3. Remove the migrated debt rows from `allowlist.tsv` (tightening `DebtCeiling`) and retire the temporary board/rail forced-layout ratchet introduced by `261213-feat-frontend-composite-accumulation-budget-gate` so pure-scroll forced layouts are enforced at hard `0` across all documents.
4. Verification:
   - `npm run --prefix agents-plugin-tool/frontend verify` (including `TestFrontendSourceContract*` and `TestJSTestwaitRatchet`).
   - `go test -count=1 ./internal/frontendcontract/... ./internal/wstestutil/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
   - Targeted `WS_REQUIRE_BROWSER_GATE=1` composite accumulation budget gate passing with `0` forced layouts across all documents (board/rail ratchet retired), plus targeted board-gesture and whiteboard-rail browser tests.
   - Independent `code-review-lite` and `code-review-performance`.

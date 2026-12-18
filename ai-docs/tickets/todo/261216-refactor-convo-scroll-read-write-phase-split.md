---
title: "대화 스크롤 컨트롤러 읽기·쓰기 페이즈 분리 및 #convo 래칫 제거 ((4938)=a)"
blocked-by:
  - 261213-feat-frontend-composite-accumulation-budget-gate
related:
  261213-feat-frontend-composite-accumulation-budget-gate: follow-up-burns-down-convo-scroll-ratchet
---

# Split `dashboard-convo-scroll.js` into read/write phases and retire `#convo` ratchet

## Background

During `261213-feat-frontend-composite-accumulation-budget-gate` calibration, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-convo-scroll.js` (`createConvoScroll` `onScroll` + `capture`/`edge`, along with mode/pin transitions `toFollow`, `toReading`, `endJump`, `setMode`, `pin`, and `set`) triggered ~10–14 forced synchronous layouts per cycle when synchronous scroll-geometry reads (`maxTop`, `mark`, `gap`, `edge`) ran after native `:hover`/`Animation` pre-frame invalidations or interleaved with DOM/style writes (`data-scroll`, `scrollTop`, and `convoEvictInto` / `overflowAnchor` writes in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js`).

The synchronous scroll path is also recorded as an allowlist debt row in `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv`:

```tsv
scroll-listener-read	internal/wsdashboard/assets/dashboard-convo-scroll.js	createConvoScroll.onScroll	debt	Existing synchronous scroll geometry path in createConvoScroll.onScroll	migrate this component to the document scheduler in follow-up work
```

Under Owner decision `(4938)=a` (2026-12-16), `261213-feat-frontend-composite-accumulation-budget-gate` isolates the `#convo` `dashboard-convo-scroll.js` forced layouts behind a temporary decrease-only ratchet so the gate can land immediately, and assigns splitting `dashboard-convo-scroll.js` into `wsReadPhase`/`wsWritePhase`, clearing the `frontendcontract` allowlist debt row, and burning the `#convo` ratchet back to `0` (while keeping `#convo` `schedulerReadPassFlush <= 1`) to this follow-up refactor ticket.

## Decisions

- `(4938)=a` (Owner confirmed): Split `dashboard-convo-scroll.js` (`createConvoScroll` `onScroll` + `capture`/`edge` and transition/pin helpers `toFollow`/`toReading`/`endJump`/`setMode`/`pin`) into `wsReadPhase`/`wsWritePhase`, burn down the `#convo` `dashboard-convo-scroll.js` decrease-only ratchet in `261213-feat-frontend-composite-accumulation-budget-gate` back to `0` while keeping `#convo` `schedulerReadPassFlush <= 1`, and remove the `scroll-listener-read createConvoScroll.onScroll` allowlist debt row.
  - Rejected alternative: Keeping a permanent `#convo` forced-layout exemption or folding the `dashboard-convo-scroll.js` refactor into `261213-feat-frontend-composite-accumulation-budget-gate` (rejected so the gate lands immediately without delaying Wave-2 drain).
- Compatibility tier: **T0 transparent** (`ai-docs/manuals/release-compatibility.md`) — frontend asset scheduling refactor, static contract allowlist tightening, and browser test ratchet retirement only; no MCP, daemon wire, or on-disk store changes.

## Constraints

- Follow `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`).
- Reuse the existing `readPhase`/`writePhase` (`wsReadPhase`/`wsWritePhase`) patterns already present in `dashboard-convo-scroll.js` and `dashboard-conversation.js` (`convoEvictInto` / `overflowAnchor` restoration) so scroll geometry reads and DOM/style writes are cleanly separated without introducing extra read-pass flushes (`#convo` `schedulerReadPassFlush <= 1`).
- Preserve user-visible conversation scroll semantics: tail-follow pinning, reading-mode preservation, jump-to-end, scroll anchor retention across eviction/restore, and absence of scroll jumps or race regressions.
- Tighten `DebtCeiling` in `agents-plugin-tool/internal/frontendcontract/allowlist.go` to match the removed allowlist row(s) (`scroll-listener-read createConvoScroll.onScroll`).
- Keep browser tests host-neutral (no hardcoded machine lock profiles) and compliant with `rule.unified-test-wait-criteria`.

## Phases

### Phase 1: Split `dashboard-convo-scroll.js` read/write phases, clear allowlist debt, and retire `#convo` ratchet

1. Audit `agents-plugin-tool/internal/wsdashboard/assets/dashboard-convo-scroll.js` (`createConvoScroll`: `onScroll`, `capture`, `edge`, `set`, `pin`, `queuePin`, `toFollow`, `toReading`, `endJump`, `setMode`, `maxTop`, `mark`, `gap`) and its interaction with `convoEvictInto` / `overflowAnchor` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js`.
2. Refactor the scroll geometry reads and DOM/state mutations into batched `wsReadPhase` / `wsWritePhase` passes so native `:hover`/animation pre-frame invalidations and eviction/anchor writes trigger `0` forced synchronous layouts in `dashboard-convo-scroll.js` while maintaining `#convo` `schedulerReadPassFlush <= 1`.
3. Remove the `scroll-listener-read` debt row for `internal/wsdashboard/assets/dashboard-convo-scroll.js` (`createConvoScroll.onScroll`) from `agents-plugin-tool/internal/frontendcontract/testdata/allowlist.tsv` and tighten `DebtCeiling` in `agents-plugin-tool/internal/frontendcontract/allowlist.go`.
4. Burn down the `#convo` `dashboard-convo-scroll.js` decrease-only ratchet ceiling in `agents-plugin-tool/internal/wsdashboard/testdata/composite-budget.json` (and corresponding assertions in `composite-budget.browser.cjs`) back to `0`.
5. Verification:
   - `npm run --prefix agents-plugin-tool/frontend verify` (including `TestFrontendSourceContract*` and `TestJSTestwaitRatchet`).
   - `go test -count=1 ./internal/frontendcontract/... ./internal/wstestutil/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`).
   - Targeted `WS_REQUIRE_BROWSER_GATE=1` composite accumulation budget gate passing with `0` `#convo` `dashboard-convo-scroll.js` forced layouts and `#convo` `schedulerReadPassFlush <= 1`, plus targeted conversation scroll/follow/jump browser tests.
   - Independent `code-review-lite` and `code-review-performance`.

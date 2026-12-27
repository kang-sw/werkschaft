---
title: 화이트보드 가상화 복원 시 토픽 입력창이 열린 질문 위로 밀리는 버그 수정
related:
  261227-bug-wb-sticky-bottom-bars-overlap-sticky-headers: adjacent whiteboard topic layout and sticky z-order work (disjoint files)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 262b381e45ec272e
sage-review-completeness-reviewed: 262b381e45ec272e
promoted: 2026-12-27
completed: 2026-12-27
---

# Fix Whiteboard Topic Composer Ordering After Virtualized Rehydration

## Background

In the dashboard whiteboard, the per-topic reply/note composer (`.wb-treply`) is designed to render last inside each open `section.topic`, below open asks (`.tbody.wb-asks`). The server template (`agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl`, `children-topic` / `node-treply`) already emits `.tophead`, `.tdoc`, `.topic-stream`, `.tbody.wb-asks`, and `.wb-treply` in that order, and live board JSON patching (`agents-plugin-tool/frontend/src/board-json/patch.ts`) walks keyed nodes right-to-left so newly added asks land before `.wb-treply`.

However, an Owner capture on the live dashboard showed `.wb-treply` appearing above `.wb-pg-bar` and `.wb-asks`. Static code analysis points to a cached-segment index-shift bug in dashboard virtualization:

1. `virtualCollapse` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js#L292-L315`) retains `.tophead`, `.wb-asks` (`virtualHasAskItem`), active edits/selections, and client-only nodes (`virtualIsClientOnly`, `#L218-L220`, matching `.wb-pg-ui`), removes other children into cached segments, and records each segment's insertion slot as `beforeKeptIndex = kept`.
2. When a topic collapses before `agents-plugin-tool/internal/wswhiteboard/assets/pill-pager.js` (`#L80-L95`, `#L162-L176`) asynchronously inserts `.wb-pg-bar.wb-pg-ui` (a client-only node inserted before `.wb-asks`), `kept` is `[head, asks]` and `.wb-treply` records `beforeKeptIndex = 2`.
3. `pill-pager.js` then inserts `.wb-pg-bar.wb-pg-ui`, shifting live retained children to `[head, .wb-pg-bar, asks]`.
4. During cached-segment rehydration (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual-reconcile.js#L135-L147`), `insertBefore(n, keptNodes[2])` inserts `.wb-treply` before `.wb-asks`, and `pill-pager.js` keeps `.wb-pg-bar` immediately before `.wb-asks`, leaving `stream, .wb-treply, .wb-pg-bar, .wb-asks` until a full re-render.

Only the dashboard virtualized board's cached-segment rehydration path is affected (the full-section rehydration path preserves DOM order). This root cause is static analysis and has not yet been runtime-reproduced.

## Decisions

- **(9652)=a (Owner confirmed 2026-12-27):** Fix the virtualization rehydration ordering bug that places `.wb-treply` above `.wb-asks` and promote this bug ticket to `ready/`.
  - **Rejected:** Redesigning `.wb-treply` as a sticky bottom bar (separate layout design competing with `.wb-pg-bar` and `.r-board .reply` for bottom offset and z-order); deferring the fix.
- **(9658)=ok (Owner confirmed 2026-12-27):** Standalone `bug` ticket `261227-bug-wb-topic-composer-order-on-virtual-rehydrate` drafted in `todo/` on `docs/261227-wb-composer-rehydration-order` and promoted to `ready/` per `(9652)=a`; compatibility tier `T0` / none (internal dashboard client JS DOM reconciliation only, no MCP/store/manifest surface change).
- **(9659)=ok (Owner confirmed 2026-12-27):** Repro-first client-only index exclusion — first reproduce the misorder deterministically in `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize.test.cjs` (collapse without `.wb-pg-ui`, insert `.wb-pg-ui` before asks, hydrate, assert `.wb-treply` remains last after `.wb-asks`), then update both sides of cached-segment tracking together: have `virtualCollapse` (`dashboard-board-virtual.js`) stop incrementing `kept` for `virtualIsClientOnly(n)` while still retaining the node, and have cached-segment rehydration (`dashboard-board-virtual-reconcile.js`) filter client-only nodes out of `keptNodes` and step the insertion anchor back over any preceding client-only sibling so `.wb-pg-bar` stays adjacent to `.wb-asks`.
  - **Rejected:** Editing `page.tmpl` or CSS ordering (template already puts `.wb-treply` last and does not address cached-segment index drift).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Repro first:** Because the current explanation rests on static code inspection, the implementer must confirm a deterministic failing reproduction for the inserted-while-collapsed case and audit the remaining hydrate branches (`cached.isFullSection`, `rec.stashed`, `rec.children`) plus `board-json` patching to confirm no other reorder path explains the capture before landing the fix; if an out-of-scope second path is found, report it as a follow-up or blocker rather than expanding beyond the two virtualization files.
- **Disjoint from sticky z-order fix:** Do not touch `page-sticky.css`, `page.tmpl` server child order, `dashboard-board.css` / `css_collision_test.go` containment rules on `.wb-treply`, or `WsTopicReply` / `WsBoardNotes` draft and `@` mention bindings.
- **Test hygiene:** Use deterministic condition/DOM assertions with no raw sleeps or timing hacks (`testing.md`, `frontend-authoring.md`).

## Prior Decisions

- `261226-feat-whiteboard-inline-asks-sticky-jump-bar` (2026-12-26, Result): "A client-only .wb-pg-bar.wb-pg-ui sits as a direct sibling right before .wb-asks (9190)." — bearing: constrains
- `9e3994f803` (2026-12-26, commit): "Chose keep-in-place over drop-and-rebind: the bar accompanies the always-kept asks of a collapsed topic, the kept-index bookkeeping already counts kept nodes" — bearing: constrains
- `35ba0ded44` (2026-12-24, commit): "Verbatim T0 mechanical split of dashboard-board-virtual.js into 3 fragments and dashboard-companion-state-machine.js into 4 fragments (<35 KiB each, LF-only, byte-identical concatenation)" — bearing: constrains
- `47d1c570cc` (2026-12-26, commit): "No page wrapper elements: board-json patch-inspect locatePrevTree/patch index .wb-asks children directly" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual-reconcile.js`, `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize.test.cjs` (and harness helper if `previousSibling` is added) |
| scope.surface | internal | Internal dashboard virtualization helpers (`virtualCollapse`, `virtualHydrate` cached-segment branch); no MCP, store, or manifest surface change |
| scope.new_public_symbol | no | Modifies existing `virtualCollapse` (`dashboard-board-virtual.js#L292-L315`) and cached-segment rehydration (`dashboard-board-virtual-reconcile.js#L135-L147`) only |
| scope.new_type_contract | no | Preserves `{ html, beforeKeptIndex }` segment object shape with updated client-only exclusion semantics |
| scope.test_surface | existing | Extends `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize.test.cjs` (run directly, via `TestBoardVirtualizeContracts` in `board_snap_deck_test.go#L64-L66`, and via `frontend/test-node-suites.mjs#L8-L16`) |
| complexity.reuse_points | confirmed | Reuses `virtualIsClientOnly` (`dashboard-board-virtual.js#L218-L220`, shared concatenated scope per `pages.go#L78-L80`) and `board-virtualize-harness.cjs` helpers |
| complexity.side_effect_risk | moderate | Changes cached-segment insertion indexing shared by all virtualized topic rehydrations (`.tophead`, `.wb-asks`, `.wb-pg-ui`, active edits, selections) |
| risk.correctness | moderate | Edge cases around client-only sibling insertion/removal while collapsed, multiple consecutive client-only siblings, `beforeKeptIndex` bounds (`0`, `keptNodes.length`), and non-element siblings |
| risk.fit | low | Confined to coupled collapse/rehydrate functions in two direct JS assets and their unit suite; leaves `page.tmpl`, CSS, `pill-pager.js`, and full-section rehydration untouched |
| risk.test | moderate | Root cause is static-analysis-only until runtime-reproduced; `board-virtualize-harness.cjs#L16-L65` mocks `previousElementSibling`/`nextSibling` but lacks `previousSibling`; browser anchor suite also guards `.wb-pg-bar` hydration |
| risk.security_or_contract | low | Client-side DOM ordering only; T0 compatibility with no security, persistence, or cross-version protocol/store contract change |

## Phases

### Phase 1: Reproduce and fix cached-segment composer ordering on virtualized rehydration

1. **Deterministic reproduction:** Add a test case to `agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize.test.cjs` that collapses a topic section before `.wb-pg-bar` (`.wb-pg-ui`) is present, inserts a client-only pager bar before `.wb-asks` while collapsed, rehydrates via the cached-segment path, and asserts that the resulting DOM order preserves `.tophead`, `.tdoc`, `.topic-stream`, `.wb-pg-bar`, `.tbody.wb-asks`, `.wb-treply` (with `.wb-treply` strictly last after `.wb-asks`, and `.wb-pg-bar` remaining immediately before `.wb-asks`). Also cover the symmetric case where a client-only node is present at collapse time and removed or shifted before rehydration, ensuring no off-by-one regression.
2. **Fix collapse/rehydration index invariant:** Update `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual.js` and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-virtual-reconcile.js` together so cached-segment `beforeKeptIndex` counts only non-client-only kept nodes, rehydration resolves targets against non-client-only `keptNodes`, and inserting a segment that precedes a kept node steps the insertion anchor back across any immediately preceding client-only siblings (keeping `.wb-pg-bar` attached immediately before `.wb-asks` while placing `.wb-treply` at the end when its index equals `keptNodes.length`). Keep the full-section rehydration path behavior unchanged.
3. **Verification:** Confirm the inserted-while-collapsed regression test fails before the fix and passes after it (with the symmetric present-at-collapse-then-removed/shifted case passing both before and after as a non-regression guard), and record a brief audit note in `### Result` confirming the remaining hydrate branches (`cached.isFullSection`, `rec.stashed`, `rec.children`) and `board-json` patch path do not produce the misorder (reporting any separate out-of-scope reorder path as a follow-up/blocker). Run `node --test agents-plugin-tool/internal/wsdashboard/testdata/board-virtualize.test.cjs`, `go test -C agents-plugin-tool ./internal/wsdashboard -run '^TestBoardVirtualizeContracts$'`, `npm --prefix agents-plugin-tool/frontend run test:node`, and the `.wb-pg-bar` hydration browser guard (`TestBoardJSONAnchorBrowser` / `board-json-anchor.browser.cjs`) per `ai-docs/manuals/testing.md`.

### Result (9796c405c1) - 2026-12-27

**Landed.** `virtualCollapse` no longer counts client-only nodes in `beforeKeptIndex`; cached-segment rehydration filters them out of the anchor list and inserts above any client-only run preceding the anchor, so `.wb-pg-bar` stays adjacent to `.wb-asks` and `.wb-treply` stays last. The full-section path is unchanged.

**Repro.** The new inserted-while-collapsed case in `board-virtualize.test.cjs` failed on the unfixed assets (`wb-treply` above `wb-asks`) and passes after. The present-at-collapse kept/removed/shifted guard passed both before and after. The harness gained `previousSibling`; the fake head in `session-swap-layout.test.cjs` gained `classList.contains`, which the collapse loop now reaches and real elements always have.

**Audit: no second misorder path found (static reading).**
- `cached.isFullSection`: removes non-head, non-ask children and appends the incoming section in its order; the pager re-inserts its bar. `virtualStashUpdate` takes this path, `virtualStashHeader` rewrites only the head.
- `rec.stashed` / `rec.children`: `virtualScalarMeta` (`dashboard-board-virtual-state.js:265`) sets both to `null` and no production code assigns another value, so these branches appear unreachable. Both append in source order.
- `board-json` patching: collapse calls `boardJsonForget`, the patcher skips `wb-pg-ui`, and its right-to-left anchor walk does not move the composer above the asks.
- Whitespace: `pill-pager.js` uses `insertBefore(bar, asks)`, so no text node sits between them at insertion.

**Verification.** `board-virtualize*.test.cjs` 37/37; frontend `verify` exit 0 (`test:node` 2647 pass, 0 fail, 3 skip); `TestScriptLineStartMetadata*`, `TestBoardVirtualizeContracts`, `internal/frontendcontract`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards` ok; headless `TestBoardJSONAnchorBrowser` PASS.

**Review.** Lead selected `full` (correctness, fit, test, performance), clamped to tier medium: all clean. One Minor left open: no test fails if only the collapse-side index exclusion is reverted (no misorder results with the current server order).

**Known limits.** Not observed on a live dashboard; the capture's cause is confirmed only by the unit repro. Noticed by the performance reviewer and not traced: in the full-section branch, retained asks with no incoming counterpart would stay above the appended content.

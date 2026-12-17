---
title: "화이트보드 페어드 패널 노트를 전용 행으로 이동해 제목 칼럼 압착 해소"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 8b88ade0552998f2
sage-review-design-reviewed: 8b88ade0552998f2
completed: 2026-12-17
---

# Move Whiteboard Paired Reply+Panel Note Slot to a Dedicated Header Row

## Background

In `agents-plugin-tool/internal/wswhiteboard/assets/`:

- **Unpaired panels** (`page.tmpl:91`, `page-stream.css:157, 194-198, 479-484`) render `[data-panel-note-slot]` in a dedicated third full-width grid row (`grid-column: 2 / -1; grid-row: 3`), so the normal header gives the note its own row. In the stuck sticky header it becomes a shrinkable flex slot capped at 25% width (`agents-plugin-tool/internal/wswhiteboard/assets/page-stream.css#L479-L489`).
- **Paired reply+panel cards** (`page-pair.tmpl:3`, `page-stream.css:245-248`) use a two-column outer grid (`grid-template-columns: minmax(0, 1fr) auto`) with `.entry-panel-head` in column 1 and `.entry-panel-tools` in column 2, row 1 — and place `[data-panel-note-slot]` **inside** `.entry-panel-tools`. A long note pill can expand the `auto` right column and squeeze `.entry-panel-head` / `.entry-recap`. The reported symptom was a single-character title width. Measure the actual width in the browser regression. In the stuck sticky-rail state (`page-stream.css:444-465`), paired tools also become non-wrapping (`:457-462`), worsening long-note overflow.

## Decisions

- **Owner direction `(5331)=a` & ODQ `(5358)`–`(5359)` confirmed (2026-12-16 20:53 KST):**
  - Standalone bug ticket `261216-bug-whiteboard-paired-panel-note-header-row` with **T0 transparent** compatibility tier (`(5358)` — SSR template, whiteboard CSS, and browser test adjustment only; zero whiteboard store, API, or MCP schema change).
  - **Dedicated sibling grid row (`(5359)`):** Relocate `[data-panel-note-slot]` in `page-pair.tmpl:3` out of `.entry-panel-tools` into a dedicated full-width grid row spanning columns `1 / -1` (aligned to content indent matching unpaired `page-stream.css:479-484`) between the `.entry-panel-head`/`.entry-panel-tools` top row and `.wb-pair-reply`, while preserving empty-slot collapse (`page-bpc.css:547-557`), disclosure exclusion (`stream-panels.js:241-252`), `form.js:74-92` `data-bpc-key` binding, and sticky-rail geometry (`page-stream.css:444-465`, `rail.js:81-116`) across expanded, collapsed, historical, message-only, narrow-width, and dashboard-maximized variants.
    - *Rejected:* Truncating/hiding notes or CSS-only wrapping/clamping inside `.entry-panel-tools` (cannot match unpaired panels' full-width row without breaking `.entry-panel-tools` alignment or stealing `.entry-recap` title width).

## Constraints

- Follow `ai-docs/manuals/dashboard-style.md` (preserve borderless tonal surface system and canonical CSS tokens).
- Follow `ai-docs/manuals/frontend-authoring.md` (read/compute/write batching, lifecycle discipline, shared browser wait helpers, and layout/regression gates).
- Follow `ai-docs/manuals/live-ui-workflow.md` for existing UI polish. The live-source loader reads `page-pair.tmpl` alongside CSS (`internal/wswhiteboard/render_assets.go:147-179,353`). Trap 4 applies to non-live surfaces.
- Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`; no `page.waitForTimeout` or fixed sleeps in browser tests).
- Follow `ai-docs/manuals/performance.md` and `ai-docs/manuals/shipped-surface-boundary.md`.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 261209-feat-wb-reply-panel-pairing (2026-12-09, commit): "Band clock (.wb-pair-time) hidden, matching mockup B: the header ptime already dates a same-batch pair." — bearing: constrains
- a9d21dfb2764 (2026-12-09, commit): "Combine pairing template dispatch with develop's quieter labels and timestamp rendering; extend timestamp rendering to paired panel history as well." — bearing: constrains
- 06ab3e1f47f5 (2026-12-06, commit): "Move the pill out of the fixed action group into a constrained grid row, with a shrinkable sticky-header slot, so the note cannot push pen, link, pin or fullscreen controls outside a 360px card." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | page-pair.tmpl, page-stream.css, reply_pair_render_test.go and browser fixtures in Phase 1 |
| scope.surface | cross-module | wswhiteboard layout and wsdashboard maximized layout/browser harness |
| scope.new_public_symbol | no | Phase 1 changes existing DOM placement and tests; no exported symbol |
| scope.new_type_contract | no | Existing note attributes and binding retained; no new signature |
| scope.test_surface | existing | internal/wswhiteboard/reply_pair_render_test.go and internal/wsdashboard/testdata/board-paired-panel.browser.cjs |
| complexity.reuse_points | confirmed | form.js#L74-L92 binds slot by article lookup; page-bpc.css#L555-L557 hides empty slots |
| complexity.side_effect_risk | moderate | Moving a grid child affects sticky compensation and maximized explicit row placement |
| risk.correctness | moderate | rail.js#L81-L116 measures head/tools separately; dashboard-board.css#L181-L186 fixes reply/body rows |
| risk.fit | low | Dedicated sibling note row follows confirmed decision and existing unpaired note-row pattern |
| risk.test | moderate | Existing browser fixtures need new long-note geometry across narrow, sticky and maximized states |
| risk.security_or_contract | low | Existing browser-local note binding retained with unchanged store/API/MCP schemas in declared T0 scope |

## Phases

### Phase 1: Relocate Paired Panel Note Slot to Dedicated Row and Add Geometry Regressions

#### Goals

1. **Template and CSS layout (`agents-plugin-tool/internal/wswhiteboard/assets/page-pair.tmpl`, `page-stream.css`, and `rail.js` if sticky measurement needs adjustment):**
   - Move `[data-panel-note-slot]` in `page-pair.tmpl:3` out of `.entry-panel-tools` into a dedicated row between the header/tools row and `.wb-pair-reply` (collapsing cleanly with zero extra gap when empty via `page-bpc.css:547-557`).
   - Update paired grid row placement in `page-stream.css:245-279` (and stuck-rail rules at `:444-465` / `:485-489`, plus narrow breakpoint `:298-306`, message-only `:261-264`, historical `:287-291`, and dashboard maximized `dashboard-board.css:166-187`, where the reply, body and preview explicitly occupy rows 2, 5 and 6) so:
     - `.entry-panel-head` and `.entry-panel-tools` remain on row 1 with `.entry-recap` preserving full available title width regardless of note length.
     - `[data-panel-note-slot]` sits on its own dedicated row above `.wb-pair-reply` with full card content width and clean wrapping/styling matching unpaired panels (`page-stream.css:479-484`).
     - Sticky rail (`page-stream.css:444-465`, `rail.js:81-116`) handles paired cards with a long note cleanly without overflowing or clipping the title/tools.
   - Verify `form.js:74-92` note binding and `stream-panels.js:241-252` paired disclosure toggle continue working without treating clicks on the note row as panel fold toggles.
2. **SSR and Chromium browser regression coverage:**
   - Update/add SSR assertions in `agents-plugin-tool/internal/wswhiteboard/reply_pair_render_test.go` and sticky contract test in `render_test.go:626-660`.
   - Add Chromium browser geometry tests (extending `agents-plugin-tool/internal/wswhiteboard/testdata/reply-pair.browser.cjs` / `agents-plugin-tool/internal/wsdashboard/testdata/board-paired-panel.browser.cjs`, mirroring unpaired long-note coverage in `testdata/panel-header-rows.browser.cjs:683-702`) verifying:
     - Paired card with a long note renders the note slot on a separate row below `.entry-panel-head` / `.entry-panel-tools` and above `.wb-pair-reply`.
     - `.entry-recap` title width does not collapse at both desktop and narrow widths, in both collapsed and expanded states.
     - Empty paired note slot occupies zero extra height/gap; sticky-rail state remains intact with a long note; clicking inside the note slot does not toggle panel disclosure.

#### Verification

- Compare a browser capture of the paired card side by side with [approved Option B](ai-docs/assets/mockups/261209/wb-reply-panel-pairing/index.html?opt=b&open=1&view=stream) from `261209-feat-wb-reply-panel-pairing` for the existing title, tools and reply band. Compare the new long-note row against a matching unpaired panel and check the empty-slot case against the original card.
- From `agents-plugin-tool/`:
  - `go test -race -count=1 ./internal/wswhiteboard`
  - Run whiteboard paired-panel & header-row browser tests under `//go:build browser` with `WS_PLAYWRIGHT_MODULE`, `NODE_PATH`, and `PLAYWRIGHT_BROWSERS_PATH` set (`TestReplyPairBrowser` and `TestPanelHeaderRowsBrowser` in `./internal/wswhiteboard`; `TestBoardPairedPanelBrowser` in `./internal/wsdashboard`, declared in `agents-plugin-tool/internal/wsdashboard/board_paired_panel_browser_test.go#L1-L30`).
  - Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` in `./internal/wstestutil` (`agents-plugin-tool/internal/wstestutil/testwait_guard_test.go#L98`, `agents-plugin-tool/internal/wstestutil/wstestutil_test.go#L206`).

### Result (3c233ae6) - 2026-12-17

- **Landed (`b8a5e518f01e664811780d2ae2f5e3051395ab36..3c233ae61d7a57b18a0fa8c62c739afe5ce4bf3f`):**
  - `f9402d6838ae` — Relocated `<span class="bpc-pill-slot" data-panel-note-slot></span>` out of `.entry-panel-tools` to a sibling immediately following `.entry-panel-tools` in `agents-plugin-tool/internal/wswhiteboard/assets/page-pair.tmpl` and byte-oracle `agents-plugin-tool/internal/wswhiteboard/testdata/board-json-legacy/page-pair.tmpl`; updated `agents-plugin-tool/internal/wswhiteboard/assets/page-stream.css` (dedicated `grid-column: 1 / -1; grid-row: 2` row with content-aligned indent, desktop & `@container (max-width: 440px)` padding, open/hover/msg/pending/historical/reduced-motion backgrounds, and `.wb-rail` `--wb-stuck-comp` transfer to populated `[data-panel-note-slot]:not(:empty)` while resetting `.wb-pair-reply` margin-top to `0`); updated `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.css` (`[data-max]` 7-row grid with `[data-panel-note-slot]` on row 2, `.wb-pair-reply` row 3, `.entry-body.doc-body` row 6, `.pfprev` row 7, and hover tint); updated `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json`.
  - `3c233ae61d7a` — Added SSR assertions in `agents-plugin-tool/internal/wswhiteboard/reply_pair_render_test.go`, `reply_pair_lazy_target_test.go`, and `render_test.go`; added Chromium geometry regressions in `agents-plugin-tool/internal/wswhiteboard/testdata/reply-pair.browser.cjs` (`assertPairedNoteHeaderRow` across open/folded/msg, empty collapse, `data-bpc-key` binding, long-note row geometry, title width preservation, click non-toggle, `360px` narrow width, and `#bcol` sticky-rail `scrollHeight` invariance) via `reply_pair_browser_test.go`, plus `assertDashboardPairedLongNote` in `agents-plugin-tool/internal/wsdashboard/testdata/board-paired-panel.browser.cjs`; fixed pre-existing `wsReadPhase(setup)` race in `agents-plugin-tool/internal/wswhiteboard/testdata/panel-header-rows.browser.cjs`.
- **Verification:**
  - `node frontend/build.mjs --install && npm run --prefix frontend verify && python3 scripts/generate-package-assets.py && python3 scripts/generate-package-assets.py --check`: pass.
  - `go test -race -count=1 -timeout 20m ./internal/wswhiteboard`: pass (`489.574s`).
  - `go test -count=1 -short ./internal/wsdashboard`: pass (`203.263s`).
  - `go test -tags browser -count=1 -v -run '^TestReplyPairBrowser$' ./internal/wswhiteboard`: pass (`30.45s`).
  - `go test -tags browser -count=1 -v -run '^TestPanelHeaderRowsBrowser$' ./internal/wswhiteboard`: pass (`347.22s`).
  - `go test -tags browser -count=1 -v -run '^TestBoardPairedPanelBrowser$' ./internal/wsdashboard`: pass (`2.20s`).
  - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`: pass (`6.108s`).
  - `go test -count=1 -run '^(TestFrontendSourceContract|TestJSTestwaitRatchet)$' ./internal/frontendcontract`: pass (`5.461s`).
  - Visual comparison: `pair-open-dark-806.png` vs `mockup-opt-b.png` match; `pair-long-note-dark-806.png` vs `unpaired-long-note-dark-806.png` match.
- **Review:** Independent 4-lens `full` review over `b8a5e518f01e664811780d2ae2f5e3051395ab36..3c233ae61d7a57b18a0fa8c62c739afe5ce4bf3f` (`code-review-correctness`, `code-review-fit`, `code-review-test`, `code-review-performance`, clamped `:large` -> `:medium` by worker tier cap): all 4 lenses returned `clean` with zero findings.
- **Decisions:** Preserved `rail.js` head/tools sticky cloning while transferring `--wb-stuck-comp` via CSS sibling rule to `:not(:empty)` note slots; mounted `#bcol` in `reply_pair_browser_test.go` to exercise real `rail.js` sticky-rail probes; fixed pre-existing `panel-header-rows.browser.cjs` `wbRail.refresh()` initialization race under `wsReadPhase(setup)`.

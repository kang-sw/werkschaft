---
title: "화이트보드 페어드 패널 노트를 전용 행으로 이동해 제목 칼럼 압착 해소"
---

# Move Whiteboard Paired Reply+Panel Note Slot to a Dedicated Header Row

## Background

In `agents-plugin-tool/internal/wswhiteboard/assets/`:

- **Unpaired panels** (`page.tmpl:91`, `page-stream.css:157, 194-198, 479-484`) render `[data-panel-note-slot]` in a dedicated third full-width grid row (`grid-column: 2 / -1; grid-row: 3`), so a long panel note never competes horizontally with `.entry-recap` (the title) or action buttons.
- **Paired reply+panel cards** (`page-pair.tmpl:3`, `page-stream.css:245-248`) use a two-column outer grid (`grid-template-columns: minmax(0, 1fr) auto`) with `.entry-panel-head` in column 1 and `.entry-panel-tools` in column 2, row 1 — and place `[data-panel-note-slot]` **inside** `.entry-panel-tools`. When a paired panel has a long note pill, the `auto` right column expands and crushes `.entry-panel-head` / `.entry-recap` down to a single character wide. In the stuck sticky-rail state (`page-stream.css:444-465`), paired tools also become non-wrapping (`:457-462`), worsening long-note overflow.

## Decisions

- **Owner direction `(5331)=a` (2026-12-16):** Move paired panel notes to a dedicated full-width header row matching unpaired panels, rather than truncating or hiding notes inside `.entry-panel-tools`.

## Open Decision Queue

Last ID: (5359)

- (5358) [open] [announced] Standalone bug ticket stem `261216-bug-whiteboard-paired-panel-note-header-row` (`todo/` -> `ready/` on settle) with T0 transparent compatibility tier.
  Citation: `AGENTS.md` `### Compatibility Tiers` and `ai-docs/manuals/release-compatibility.md` — SSR template, whiteboard CSS, and browser test adjustment only; zero whiteboard store, API, or MCP schema change.
- (5359) [open] [technical] Relocate `[data-panel-note-slot]` in `page-pair.tmpl:3` out of `.entry-panel-tools` into a dedicated full-width grid row spanning columns `1 / -1` (aligned to content indent matching unpaired `page-stream.css:479-484`) between the `.entry-panel-head`/`.entry-panel-tools` top row and `.wb-pair-reply`, while preserving empty-slot collapse (`page-bpc.css:547-557`), disclosure exclusion (`stream-panels.js:241-252`), and sticky-rail geometry (`page-stream.css:444-465`, `rail.js:81-116`) across expanded, collapsed, historical, message-only, narrow-width, and dashboard-maximized variants.
  Dedicated sibling grid row in `page-pair.tmpl` + `page-stream.css` over CSS-only wrapping/clamping inside `.entry-panel-tools` - keeping the slot inside the `auto` tools column cannot match unpaired panels' full-width third row without breaking `.entry-panel-tools` alignment or continuing to steal title width; placing the slot as a dedicated grid row directly parallels `page.tmpl:91` / `page-stream.css:479-484` and leaves `form.js:74-92` `data-bpc-key` binding and `stream-panels.js` toggle delegation intact.

## Constraints

- Follow `ai-docs/manuals/dashboard-style.md` (preserve borderless tonal surface system and canonical CSS tokens).
- Follow `ai-docs/manuals/frontend-authoring.md` (read/compute/write batching, lifecycle discipline, shared browser wait helpers, and layout/regression gates).
- Follow `ai-docs/manuals/live-ui-workflow.md` (existing UI polish — use direct FE live-source loop rather than `/lead-mockup`; note `page-pair.tmpl` is a Go embedded template so rebuild Go/assets as required by Trap 4).
- Follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`; no `page.waitForTimeout` or fixed sleeps in browser tests).
- Follow `ai-docs/manuals/performance.md` and `ai-docs/manuals/shipped-surface-boundary.md`.

## Phases

### Phase 1: Relocate Paired Panel Note Slot to Dedicated Row and Add Geometry Regressions

#### Goals

1. **Template and CSS layout (`agents-plugin-tool/internal/wswhiteboard/assets/page-pair.tmpl`, `page-stream.css`, and `rail.js` if sticky measurement needs adjustment):**
   - Move `[data-panel-note-slot]` in `page-pair.tmpl:3` out of `.entry-panel-tools` into a dedicated row between the header/tools row and `.wb-pair-reply` (collapsing cleanly with zero extra gap when empty via `page-bpc.css:547-557`).
   - Update paired grid row placement in `page-stream.css:245-279` (and stuck-rail rules at `:444-465` / `:485-489`, plus narrow breakpoint `:298-306`, message-only `:261-264`, historical `:287-291`, and dashboard maximized `dashboard-board.css:166-187` if affected) so:
     - `.entry-panel-head` and `.entry-panel-tools` remain on row 1 with `.entry-recap` preserving full available title width regardless of note length.
     - `[data-panel-note-slot]` sits on its own dedicated row above `.wb-pair-reply` with full card content width and clean wrapping/styling matching unpaired panels (`page-stream.css:479-484`).
     - Sticky rail (`page-stream.css:444-465`, `rail.js:81-116`) handles paired cards with a long note cleanly without overflowing or clipping the title/tools.
   - Verify `form.js:74-92` note binding and `stream-panels.js:241-252` paired disclosure toggle continue working without treating clicks on the note row as panel fold toggles.
2. **SSR and Chromium browser regression coverage:**
   - Update/add SSR assertions in `agents-plugin-tool/internal/wswhiteboard/reply_pair_render_test.go` and sticky contract test in `render_test.go:626-660`.
   - Add Chromium browser geometry tests (extending `testdata/reply-pair.browser.cjs` / `testdata/board-paired-panel.browser.cjs`, mirroring unpaired long-note coverage in `testdata/panel-header-rows.browser.cjs:683-702`) verifying:
     - Paired card with a long note renders the note slot on a separate row below `.entry-panel-head` / `.entry-panel-tools` and above `.wb-pair-reply`.
     - `.entry-recap` title width does not collapse at both desktop and narrow widths, in both collapsed and expanded states.
     - Empty paired note slot occupies zero extra height/gap; sticky-rail state remains intact with a long note; clicking inside the note slot does not toggle panel disclosure.

#### Verification

- From `agents-plugin-tool/`:
  - `go test -race -count=1 ./internal/wswhiteboard`
  - Run whiteboard paired-panel & header-row browser tests under `//go:build browser` with `WS_PLAYWRIGHT_MODULE`, `NODE_PATH`, and `PLAYWRIGHT_BROWSERS_PATH` set (`TestReplyPairBrowser`, `TestPanelHeaderRowsBrowser`, `TestBoardPairedPanelBrowser` or matching suite names).
  - Run `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.

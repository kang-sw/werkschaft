---
title: 통합 업데이트 팝오버 Phase 2 — 데몬 런타임 및 컴패니언 팩 연동
related:
  261226-feat-unified-updates-popover-shell-and-harness-helper: prerequisite Phase 1 unified Updates popover shell
---

# 통합 업데이트 팝오버 Phase 2 — 데몬 런타임 및 컴패니언 팩 연동

## Background

Extend the unified Updates popover delivered in Phase 1 (`261226-feat-unified-updates-popover-shell-and-harness-helper`) with the remaining two sections from the approved rev3 design (`ai-docs/assets/mockups/261226/harness-update-check-and-helper/index.html`): Daemon Runtime (`ws-mcp`) and Companion Packs, plus unified badge-count aggregation across all four sections.

## Decisions

- `(7703)` [confirmed]: Split daemon runtime and companion-pack integration out of Phase 1 into this Phase 2 follow-up.
- `(7707)` [confirmed]: Visual reference is `ai-docs/assets/mockups/261226/harness-update-check-and-helper/index.html` (Daemon card + Companion Pack summary card).

## Open Decision Queue

Last ID: (8992)

Reserved band `8980-8999`; Phase 1 uses `8980-8987`.

- `(8990) [open] [technical]` Wire Daemon Runtime (`ws-mcp`) card via existing Electron `ws:runtime-update:*` + `window.werkschaftDesktop.daemon.{info,replace}` IPC in Desktop and read-only version display in web browsers over introducing an unauthenticated HTTP `/api/daemon/restart` endpoint — Desktop already provides user-activation-gated `daemon.replace` (`preload.cjs:186-189`) and `ws:runtime-update:*` (`ipc-channels.cjs:45-48`), matching rev3 web copy (`웹에서는 버전만 표시됩니다.`).
- `(8991) [open] [technical]` Expose Companion Pack update summary (`{updatable, total}`) on `GET /api/updates` and link `설정에서 보기 →` directly to the Companion Packs settings section over duplicating pack install controls inside the compact popover — keeps the popover calm and bounded per `(7703)` and rev3 mockup.
- `(8992) [open] [announced]` Include `daemon.pending` (Desktop only) and `packs.updatable` in the `#upcnt` bottom-bar badge total once both cards are live — completes the rev3 badge count formula (`app.js:21-32`).

## Constraints

- T0 additive target (same tier as Phase 1; no new manifest JSON fields).
- Binding manuals: `ai-docs/manuals/frontend-authoring.md`, `dashboard-style.md`, `live-ui-workflow.md`, `performance.md`, `release-compatibility.md`, `testing.md`.
- Visual reference: `ai-docs/assets/mockups/261226/harness-update-check-and-helper/index.html`; a side-by-side comparison against it is required on completion.
- `wsi18n` 11-table parity for all new keys.

## Phases

### Phase 1: Wire Daemon Runtime and Companion Packs into Unified Updates Popover

Depends on the landed Phase 1 of `261226-feat-unified-updates-popover-shell-and-harness-helper` (`updates-popover.ts` controller and `GET /api/updates` contract).

- Daemon Runtime card in `updates-popover.ts`: in Desktop, read version/pending state via `window.werkschaftDesktop.daemon.info` and the `ws:runtime-update:*` channels (`desktop/electron/ipc-channels.cjs:45-48`), and trigger replacement through user-activation-gated `daemon.replace` (`desktop/electron/preload.cjs:186-189`); in plain browsers show version only (`웹에서는 버전만 표시됩니다.`). Release lookup semantics follow `internal/wsruntimeupdate/fetch.go`. No new HTTP restart endpoint.
- Companion Packs card: extend `GET /api/updates` with a `{updatable, total}` pack summary and render a compact summary row with `설정에서 보기 →` linking to the Companion Packs settings section; no install controls in the popover.
- Badge: `#upcnt` total aggregates harness updates + Desktop Shell + `daemon.pending` (Desktop only) + `packs.updatable`; hidden when 0.
- Verification: Go tests for the extended `/api/updates` payload; browser tests for the new cards, badge total, and web read-only daemon display; `npm run verify`; headless Chromium side-by-side capture (dark/light, 1100px/420px) against the rev3 mockup; `wsi18n` parity tests.

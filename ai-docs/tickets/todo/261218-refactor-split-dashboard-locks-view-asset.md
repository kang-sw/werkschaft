---
title: "dashboard-locks-view.js(82.7 KiB) 모듈 분할 리팩터링 (size_hard_limit 해소)"
related:
  261217-bug-locks-idle-telemetry-status-and-hello-identity: "preceding Locks fix (12ff38650a5a) that pushed dashboard-locks-view.js to 82.7 KiB"
  261218-chore-locks-remote-telemetry-live-copy-i18n: "sibling i18n-only copy update that intentionally avoids editing dashboard-locks-view.js"
---

# Split `dashboard-locks-view.js` Below the Asset Size Guard Limit

## Background

`agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js` is a tracked classic-JS dashboard source fragment currently measuring 84,648 bytes (82.66 KiB, 1,534 lines). This exceeds the repository's default 80 KiB `size_hard_limit` enforced by `internal/mcp/git_merge_size.go` (40 KiB soft / 80 KiB hard), so future feature or bug-fix edits to the Locks view will hit the merge size guard unless the file is decomposed.

Owner decided via Home Discuss WB `(5833)=a` to track this as a `todo/` module-split refactoring ticket rather than adding a `.gitattributes` size override or ignoring the warning.

## Decisions

- **Decompose `dashboard-locks-view.js` into cohesive classic-JS fragments (`(5833)=a`):** Split the monolithic view file along existing logical responsibilities following the dashboard fragment assembly pattern already used in `agents-plugin-tool/internal/wsdashboard/pages.go` (composer, ticketmap, rail, audit fragments) rather than exempting the file in `.gitattributes`.
  - Rejected: Adding `ws-size-guard-bytes=100K` to `.gitattributes` (`(5833)=c`), ignoring the excess (`(5833)=b`), or permanently silencing warnings (`(5833)=d`).
- **Behavior-preserving internal refactor (T0 transparent):** Preserve all runtime DOM structure, CSS classes, i18n keys, shared classic-script globals (`lk`, `lkT`, `lkEl`, `window.WsLockPool`, `window.WsHoldConfirm`), and inline `<script>` assembly contract (`assets/dashboard.tmpl`). No wire, store, API, or manifest changes.

## Constraints

- Every resulting fragment under `agents-plugin-tool/internal/wsdashboard/assets/` must stay below the 80 KiB hard limit and target comfortably under the 40 KiB soft limit (`internal/mcp/git_merge_size.go`).
- Do not add a `.gitattributes` size-guard override for `dashboard-locks-view.js` or its split fragments.
- Maintain fragment load order in `agents-plugin-tool/internal/wsdashboard/pages.go` (`asset_source_test.go`) and update direct source-loading tests (`agents-plugin-tool/internal/wsdashboard/testdata/locks-helpers.test.cjs`, `agents-plugin-tool/frontend/src/lock-view-elastic.test.ts`, `agents-plugin-tool/frontend/src/lock-view-wheel.test.ts`) to load the split fragments in the same order.
- Applicable manuals (`AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`

## Prior Art

- Multi-fragment classic-JS assembly in `agents-plugin-tool/internal/wsdashboard/pages.go` (composer, ticketmap, rail, locks model/view, and audit fragments) verified by `agents-plugin-tool/internal/wsdashboard/asset_source_test.go`.
- Existing natural section boundaries inside `dashboard-locks-view.js`:
  - Modal DOM/icon construction, timeline gestures/pan/zoom, and render/selection orchestration (~lines 1–483)
  - Telemetry readouts, SVG telemetry graph, host cards, and slot rows (~lines 484–896)
  - Pure view helpers, timeline row/tree/bar rendering, tooltips, and inspector/detail guarded actions (~lines 897–1534)

## Phases

### Phase 1: Split `dashboard-locks-view.js` Into Cohesive Fragments and Update Loaders

Decompose `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks-view.js` into 3 cohesive classic-JS fragments (exact filenames and cut points to be finalized at `ready/` promotion; suggested split: shell/gestures/orchestration in `dashboard-locks-view.js`, telemetry readouts/SVG/host cards in `dashboard-locks-telemetry.js`, and pure helpers/timeline/inspector in `dashboard-locks-timeline.js`), preserving identical runtime behavior and zero functional regressions.

- Register new fragments in exact dependency order in `agents-plugin-tool/internal/wsdashboard/pages.go` after `dashboard-locks.js`.
- Update source-reading test harnesses (`locks-helpers.test.cjs`, `frontend/src/lock-view-elastic.test.ts`, `frontend/src/lock-view-wheel.test.ts`, and `asset_source_test.go` if applicable) so every unit and browser test exercises the exact assembled fragment order.
- Out of scope: Migrating the Locks view to TypeScript, changing Locks UI styling/copy, or altering telemetry polling semantics in `dashboard-locks.js`.
- Verification:
  - Check byte sizes of all resulting `dashboard-locks-*.js` fragments (each `< 40 KiB` soft limit).
  - `go test -count=1 ./internal/wsdashboard` (including `asset_source_test.go` and `locks-helpers.test.cjs` via `locks_timeline_browser_test.go`).
  - Frontend Node/Vitest tests covering `lock-view-elastic.test.ts` and `lock-view-wheel.test.ts`.
  - Chromium browser test `TestLocksTimelineBrowser` with Playwright environment configured.

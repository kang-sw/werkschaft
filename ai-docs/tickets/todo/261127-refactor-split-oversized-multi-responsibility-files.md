---
title: "1,000라인 초과·다중 책임 소스 파일 전수 조사 및 모듈 분리 리팩터링"
sage-review-design: required
sage-review-completeness: required
related:
  261218-refactor-split-dashboard-locks-view-asset: "Wave 1 serial assets slot 1 (dashboard-locks-view.js) [.done]"
  261224-refactor-split-wsagent-compaction: "Wave 1 parallel lane 1 (wsagent Go) [.done]"
  261224-refactor-split-wsdashboard-go-expiry-and-openrouter: "Wave 1 parallel lane 2 (wsdashboard Go) [.done]"
  261224-refactor-split-jstestwait-and-wsext-supervisor: "Wave 1 parallel lane 3 (frontendcontract & wsext Go) [.done]"
  261224-refactor-split-frontend-ts-wave1: "Wave 1 parallel lane 4 (frontend/src TS) [.done]"
  261224-refactor-split-desktop-runtime-manager: "Wave 1 parallel lane 5a (desktop/electron CJS) [.done]"
  261224-refactor-split-dev-and-headless-scripts: "Wave 1 parallel lane 5b (scripts) [.done]"
  261224-refactor-split-wswhiteboard-view-css-and-popup-composer: "Wave 1 parallel lane 6 (wswhiteboard assets) [.done]"
  261224-refactor-split-dashboard-settings-assets: "Wave 1 Batch 2 Settings (settings loader axis) [.done]"
  261224-refactor-split-dashboard-tracker-assets: "Wave 1 Batch 2A pages.go Part 1 slot 2 [.done]"
  261224-refactor-split-dashboard-audit-and-jank-assets: "Wave 1 Batch 2A pages.go Part 1 slot 3 [.done]"
  261224-refactor-split-dashboard-conv-and-stream-assets: "Wave 1 Batch 2A pages.go Part 1 slot 4 [.done]"
  261224-refactor-split-dashboard-rail-overview-usage-assets: "Wave 1 Batch 2B pages.go Part 2 slot 5 [.done]"
  261224-refactor-split-dashboard-virtual-and-companion-assets: "Wave 1 Batch 2B pages.go Part 2 slot 6 [.done]"
  261224-refactor-split-dashboard-css-wave1: "Wave 1 Batch 2B pages.go Part 2 slot 7 [.done]"
  261224-refactor-split-mcp-core-wave2-batch1: "Wave 2 Batch 1A-Go parallel lane 1 (internal/mcp Go) [.done]"
  261224-refactor-split-wsagent-runner-wave2-batch1: "Wave 2 Batch 1A-Go parallel lane 2 (internal/wsagent Go) [.done]"
  261224-refactor-split-wsdoc-wstracker-wschat-wave2-batch1: "Wave 2 Batch 1A-Go parallel lane 3 (internal/wsdoc, wstracker, wschat Go) [.done]"
  261224-refactor-split-wsdashboard-go-wave2-batch1: "Wave 2 Batch 1A-Go parallel lane 4 (internal/wsdashboard Go) [.done]"
  261224-refactor-split-frontend-ts-wave2-batch1: "Wave 2 Batch 1A-FE parallel lane 5 (frontend/src TS) [.done]"
  261224-refactor-split-desktop-cutover-and-i18n: "Wave 2 Batch 1A-FE parallel lane 6 (desktop/electron CJS) [.done]"
  261224-refactor-split-dashboard-ticketmap-and-tracker-panel: "Wave 2 Batch 1A-FE pages.go serial slot 1 (dashboard-ticketmap.js, tracker-panel.js) [.done]"
  261224-refactor-split-dashboard-assets-wave2-slot2: "Wave 2 pages.go serial slot 2 (dashboard-ticketmap-graph.js, dashboard-leads.js, tracker-wiki.js) [.done]"
---

# Split Oversized Multi-Responsibility Source Files

## Background

During day-to-day feature delivery on `develop`, `ws/git.merge` repeatedly surfaced `size_hard_limit` / file-size advisories (e.g., `dashboard-board-anchor.js`, `runner_conv.go`, `support.go`). Per owner directive (2026-11-27 10:24 KST; recorded in clone note `ignore-file-size-advisories-20261127`), per-merge file-size advisories were deferred rather than split piecemeal during unrelated feature commits, and consolidated here (superseding the duplicate `261126-refactor-oversized-multi-responsibility-files` placeholder) for intentional, responsibility-driven modularization.

An initial line-count baseline on `develop` (`cd4d87742`, 2026-11-27) identified 69 unique production files exceeding 1,000 lines. On 2026-11-29, the owner superseded line-count triage with a byte-size standard (`40 KiB` soft / `80 KiB` hard). The byte-guard switch has since shipped (`agents-plugin-tool/internal/mcp/git_merge_size.go:15-68`, enforcing `40 KiB` soft / `80 KiB` hard with legacy `*_lines` keys deprecated and ignored).

Pre-Wave-1 audit on `develop @ 1546c988ea59` (`git ls-tree -r -l HEAD`, threshold `> 35,840 B` = `35.0 KiB`) yielded **247 Bucket A production files** (plus 382 Bucket B tests deferred under `(6927)=a`, 29 Bucket C generated/vendored/binary, and 937 Bucket D docs/mockups/JSON/golden).

Post-Wave-1 audit on `develop @ 86b6c5b7a072` (after all 15/15 Wave 1 child tickets landed `.done/`) confirms:
- **0 missed `>= 60 KiB` Bucket A code files** (only intentional exclusions remain: `ws-mcp-launcher.py`, `holder.py`, `runner_conv.go`, `hooks/claude-mod/{dashboard,watcher}.ts`).
- **2 non-code `>= 60 KiB` template/installer files** surfaced and triaged outside Bucket A code splits: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` (`190,079 B`) and `agents-plugin-tool/desktop/installer/bridge.nsi` (`67,897 B`).
- **202 total / ~185 clean `35–60 KiB` (`35,841..61,439 B`) Bucket A code files** remain for Wave 2 after excluding files touched by the 7 live `ready/` tickets (`#320`, `pre-router`, `261122`, `261210`, `261212`, `261214`).

## Decisions

### Historical Decisions (2026-11-27 to 2026-11-29)

- `(1855)=f`: Run this refactoring (`261127`) first under the new byte-size standard, then switch `git_merge_size` to byte-based thresholds and deprecate legacy downstream line-count settings (the byte-guard switch has now shipped).
- `(1701)=b`: Confirmed byte thresholds: **`40 KiB (soft) / 80 KiB (hard)`**.
- `(1699)=a`: Original 2-wave plan, superseded operationally by `(6927)=a` and `(6928)=a`.
- `(1700)=a`: Original 3-lead parallel non-overlapping domain split, superseded operationally by `(6927)=a` and `(6928)=a`.
- `(1702)=a`: 2-stage hybrid tier strategy and `.gitattributes` anti-abuse governance: workers never raise `.gitattributes` limits directly; verified single-responsibility override candidates are recorded in the table below.

### Updated Decisions (2026-12-24)

- **`(6927)=a` (Bucket A production-first 2-wave split):**
  - **Wave 1** covers `>= 60 KiB` (`>= 61,440 B`) Bucket A production files (now **15/15 `.done/` COMPLETE** @ `86b6c5b7a072`).
  - **Wave 2** expands sequentially to `35–60 KiB` Bucket A production files.
  - **Bucket B tests (382 files)** are deferred out of mechanical splitting because `internal/wstestutil/testdata/testwait-baseline/*.tsv` (364 Go test files) and `internal/frontendcontract/testdata/jstestwait-baseline.tsv` (260 JS/TS test files) pin filenames/functions under `rule.unified-test-wait-criteria`; handle those alongside `261214-refactor-legacy-go-testwait-baseline-burndown` and `261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown`.
  - Rejected: all-Bucket-A single pass, including Bucket B simultaneously, and `>= 80 KB`-only pilot.
- **`(6928)=a` (Umbrella tracker + parallel disjoint child tickets):**
  - Keep `261127` as the refreshed `todo/` umbrella tracker.
  - Decompose work into small 3–5 file disjoint parallel tickets per package/conflict axis, serializing `internal/wsdashboard/assets/` on the shared `pages.go` / `asset_source_test.go` axis and `internal/wswhiteboard/assets/` on the shared `render_assets.go` / `script_bundles.go` / `asset_source_test.go` axis.
  - Rejected: single monolithic multi-phase ticket and 1-file-per-ticket granularity.
- **Target output size & compatibility:** Target `<= 30 KiB` (`<= 30,720 B`) per resulting file (strict `< 35,840 B` ceiling where noted). Every split is a **`T0 transparent` behavior-preserving mechanical split** (no wire, schema, store, API, DOM/CSS contract, or manifest changes).
- **Explicit exclusions & deferrals (retained into Wave 2):**
  - Standalone single-file deploy exemption: `agents-plugin-wsflow/bin/ws-mcp-launcher.py` (`115,158 B`, `.gitattributes:27` `-ws-size-guard`).
  - Single-file embedded & disabled legacy holder: `agents-plugin-tool/internal/wsholder/holder.py` (`90,627 B`, `.gitattributes:69` `ws-size-guard-bytes=120K`).
  - Deferred non-mechanical struct decomposition: `agents-plugin-tool/internal/wsagent/runner_conv.go` (`61,471 B`; `type conv struct` alone is `47,069 B` with 332 `&conv{...}` literals).
  - Deferred external test-harness gap: `agents-plugin-wsflow/hooks/claude-mod/{dashboard.ts,watcher.ts}` (`77,727 B`, `71,749 B`).
  - Non-code templates/installers triaged outside Bucket A mechanical code splits: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` (`190,079 B`) and `agents-plugin-tool/desktop/installer/bridge.nsi` (`67,897 B`).
  - Live `ready/` overlap files excluded until their active tickets land/rebase:
    - `#320` (`261223-bug-agy-mux-worker-recycle-mcp-token-stability`): `cmd/ws-mcp/proxy.go`, `internal/mcp/server_dispatch.go`, `internal/wsagent/children.go`.
    - `pre-router` (`261223-bug-pre-router-ephemeral-cold-start-and-attachment-contract`): `internal/wsagent/backend.go`, `internal/wsagent/ephemeral_pool.go`, `internal/wsdashboard/assets/dashboard-composer-delivery.js`.
    - `261122-feat-werkschaft-tray-notifications-full-quit`: `cmd/ws-mcp/dashboard.go`, `internal/execjob/hosted.go`, `internal/wsdashboard/rail_layout.go`, `internal/wsagent/codex_mapper.go`.
    - `261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree`: `internal/wsdashboard/index.go`, `internal/mcp/dashboard_sessions.go`, `internal/wsagent/spawn.go`.
    - `261210-feat-electron-ctrl-r-card-routing`: `desktop/electron/main.cjs`, `internal/wsdashboard/assets/{dashboard-shell-host.js,files-dom.js,dashboard-companion-messenger-control.js}`.
    - `261212-feat-lead-hotfix-mode-and-reconciliation`: `cmd/ws-mcp/dashboard.go`, `internal/wsdashboard/daemon.go`, `internal/mcp/config_tuning_catalog.go`.
    - `261224-feat-ext-chat-ui-polish-and-mail-docked-header`: `internal/wsdashboard/assets/cards-gallery-global.js`, `frontend/src/ext-chat/chat-view.ts`, `frontend/src/lib/global-docking.ts` (deferred behind active Office ticket).

## Constraints

- **Behavior-preserving refactors only (`T0 transparent`):** Every split must preserve observable behavior, DOM/CSS class contracts, HTTP/MCP schemas, exported signatures, JSON tags, and on-disk formats.
- **Cohesive boundaries within byte targets:** Split along cohesive domain boundaries (pure helpers vs orchestration vs I/O/rendering) rather than arbitrary line counts, targeting `<= 30 KiB` (`<= 30,720 B`) per resulting file.
- **Anti-abuse governance:** Workers must never raise `.gitattributes` `ws-size-guard` / `ws-size-guard-bytes` limits directly during splits. Single-responsibility exceptions are recorded in the override table below for batched owner review.
- **Harness-name scan guard (Wave 1 range-sweep lesson):** Whenever any Wave 2 split introduces new fragment filenames or moves Go code containing a harness token (`werk`, `codex`, `claude`, `agy`, `pi`) into common Go code (e.g., `pages.go`, `plan_usage.go`, `record.go`), the ticket must update `internal/wsagent/harness_name_scan_test.go` (`classDeclarative` / exact `site(...)` rows) and verify `go test -count=1 -run TestCommonCodeHasNoHarnessNameBranch ./internal/wsagent`.
- **Package & asset parity:**
  - The sole distributed package is `agents-plugin-wsflow/`; any shipped surface touched must obey `ai-docs/manuals/shipped-surface-boundary.md` and `ai-docs/manuals/wsflow-mirroring.md`.
  - Any frontend JS/CSS split under `agents-plugin-tool/internal/wsdashboard/assets/` must preserve embedded asset loading order in `pages.go` / `asset_source_test.go`, `ai-docs/manuals/dashboard-style.md` tokens, and `ai-docs/manuals/performance.md` budgets.
  - Any split under `agents-plugin-tool/internal/wswhiteboard/assets/` must serialize with `internal/wswhiteboard/{render_assets.go,script_bundles.go,asset_source_test.go}`.
- **Verification:** Run heavy Go `-race` / multi-package / frontend build / browser suites through `ws/exec.locked` per machine policy, and narrow targeted checks via `ws/exec.shell` / `ws/exec.run`.
- **Applicable manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/ws-mcp.md` (when touching `agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/wsflow-mirroring.md` (when touching `agents-plugin-wsflow/`)
  - `ai-docs/manuals/config-settings-ui.md` (when touching `config_registry.go` or settings UI assets)
  - `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md` (when touching dashboard/whiteboard assets or `frontend/`)

## Single-Responsibility Byte-Guard Overrides

Current entries verified verbatim in `.gitattributes:1-72` at `develop @ 86b6c5b7a072` (plus standalone deploy exemption at `.gitattributes:27` and test fixture exemption at `.gitattributes:72`):

| File | Current Size | `.gitattributes` Limit | Rationale / Status | Approved By |
|---|---|---|---|---|
| `agents-plugin-tool/internal/wsholder/holder.py` | `90,627 B` (`88.5 KiB`) | `ws-size-guard-bytes=120K` (`.gitattributes:69`) | Single-file `//go:embed` + hash-pinned legacy holder; legacy production launch disabled via `ErrLegacyLaunchDisabled` | `261127` override (active) |
| `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-colead.js` | `6,536 B` (`6.4 KiB`) | `ws-size-guard-bytes=52K` (`.gitattributes:70`) | **Stale override** (file has shrunk well below `35 KiB`); candidate for cleanup | `261127` override (stale) |
| `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js` | `39,823 B` (`38.9 KiB`) | `ws-size-guard-bytes=50K` (`.gitattributes:71`) | Active override (under `40 KiB` soft guard, still in `35–60 KiB` Wave 2 band) | `261127` override (candidate) |

Note: `agents-plugin-wsflow/bin/ws-mcp-launcher.py` (`115,158 B`) carries `-ws-size-guard` at `.gitattributes:27` as a standalone single-file deploy exemption; `agents-plugin-tool/internal/wsdashboard/testdata/pre_convo/cards.js` (`233,746 B`) carries `-ws-size-guard-bytes` at `.gitattributes:72` as a test fixture.

## Phases

### Phase 1: Wave 1 Batch 1 — Disjoint `>= 60 KiB` Production Splits (8 Child Tickets)

Execute the 8 linked child tickets in parallel across disjoint package/conflict axes (serializing `internal/wsdashboard/assets/` on `pages.go` / `asset_source_test.go`):

1. `261218-refactor-split-dashboard-locks-view-asset` — Wave 1 serial assets slot 1 (`dashboard-locks-view.js`, `< 35 KiB` per `(5833)=a`).
2. `261224-refactor-split-wsagent-compaction` — Wave 1 parallel lane 1 (`internal/wsagent/compaction.go`).
3. `261224-refactor-split-wsdashboard-go-expiry-and-openrouter` — Wave 1 parallel lane 2 (`internal/wsdashboard/{session_archive_child_expiry,openrouter_probe}.go`).
4. `261224-refactor-split-jstestwait-and-wsext-supervisor` — Wave 1 parallel lane 3 (`internal/frontendcontract/jstestwait.go`, `internal/wsext/supervisor.go`).
5. `261224-refactor-split-frontend-ts-wave1` — Wave 1 parallel lane 4 (`agents-plugin-tool/frontend/src/` TS).
6. `261224-refactor-split-desktop-runtime-manager` — Wave 1 parallel lane 5a (`desktop/electron` CJS).
7. `261224-refactor-split-dev-and-headless-scripts` — Wave 1 parallel lane 5b (`scripts/`).
8. `261224-refactor-split-wswhiteboard-view-css-and-popup-composer` — Wave 1 parallel lane 6 (`internal/wswhiteboard/assets/`).

### Result (86b6c5b7a072) - 2026-12-24

All 8/8 Phase 1 child tickets landed cleanly on `develop` and closed to `ai-docs/tickets/.done/` with zero Wave 1 regressions and zero leaked worktrees.

### Phase 2: Wave 1 Batch 2 — Remaining `internal/wsdashboard/assets/` `>= 60 KiB` Files

After Wave 1 serial assets slot 1 (`261218-refactor-split-dashboard-locks-view-asset`) landed cleanly, decompose the remaining `internal/wsdashboard/assets/` `>= 60 KiB` files in serialized `pages.go` / `asset_source_test.go`-safe batches (plus the separate Settings loader axis).

#### Wave 1 Child Inventory (15/15 `.done/` COMPLETE @ `86b6c5b7a072`)

| Batch / conflict axis | Ticket | Targets | Status | Landing prerequisite |
|---|---|---|---|---|
| 1A / pages.go serial slot 1 | `261218-refactor-split-dashboard-locks-view-asset` | dashboard-locks-view.js | .done | none |
| 1A / wsagent Go | `261224-refactor-split-wsagent-compaction` | compaction.go | .done | none |
| 1A / wsdashboard Go | `261224-refactor-split-wsdashboard-go-expiry-and-openrouter` | session_archive_child_expiry.go, openrouter_probe.go | .done | none |
| 1A / frontendcontract + wsext Go | `261224-refactor-split-jstestwait-and-wsext-supervisor` | jstestwait.go, supervisor.go | .done | none |
| 1B / frontend TS | `261224-refactor-split-frontend-ts-wave1` | frontend/src Wave 1 TS | .done | none |
| 1B / desktop CJS | `261224-refactor-split-desktop-runtime-manager` | electron/runtime-manager.cjs | .done | none |
| 1B / scripts | `261224-refactor-split-dev-and-headless-scripts` | dev/headless scripts | .done | none |
| 1B / whiteboard assets | `261224-refactor-split-wswhiteboard-view-css-and-popup-composer` | view CSS and popup composer | .done | none |
| 2 Settings / settings loader axis | `261224-refactor-split-dashboard-settings-assets` | dashboard settings assets | .done | none; coordinate shared asset manifests |
| 2A / pages.go Part 1 slot 2 | `261224-refactor-split-dashboard-tracker-assets` | tracker-mount.js, tracker-picker.js, tracker-menu.js | .done | `261218-refactor-split-dashboard-locks-view-asset` |
| 2A / pages.go Part 1 slot 3 | `261224-refactor-split-dashboard-audit-and-jank-assets` | audit and jank assets | .done | `261224-refactor-split-dashboard-tracker-assets` |
| 2A / pages.go Part 1 slot 4 | `261224-refactor-split-dashboard-conv-and-stream-assets` | drafts, conversation, stream, conv-motion assets | .done | `261224-refactor-split-dashboard-audit-and-jank-assets` |
| 2B / pages.go Part 2 slot 5 | `261224-refactor-split-dashboard-rail-overview-usage-assets` | rail.js, overview.js, usage-werk.js | .done | `261224-refactor-split-dashboard-conv-and-stream-assets` |
| 2B / pages.go Part 2 slot 6 | `261224-refactor-split-dashboard-virtual-and-companion-assets` | dashboard-board-virtual.js, dashboard-companion-state-machine.js | .done | `261224-refactor-split-dashboard-rail-overview-usage-assets` |
| 2B / pages.go Part 2 slot 7 | `261224-refactor-split-dashboard-css-wave1` | ext-chat-drawer.css, dashboard-locks.css, dashboard.css | .done | `261224-refactor-split-dashboard-virtual-and-companion-assets` |

### Result (86b6c5b7a072) - 2026-12-24

All 7/7 Phase 2 child tickets (15/15 Wave 1 total) landed on `develop` through `86b6c5b7a072` and closed to `ai-docs/tickets/.done/`. Post-Wave-1 byte audit confirmed 0 missed `>= 60 KiB` Bucket A code files. Range review `e9d90ed5..86b6c5b7` caught one missing `classDeclarative` entry in `internal/wsagent/harness_name_scan_test.go` for `"usage-werk-{details,table}.js"` from #13 (repaired at `4525f64202b1` -> `061022eec661`), establishing the Wave 2 harness-token verification rule in `## Constraints`.

### Phase 3: Wave 2 — Remaining `35–60 KiB` Bucket A Production Files (~185 Clean Files)

Expand sequentially across the ~185 clean `35–60 KiB` Bucket A production files in disjoint parallel batches per package/conflict axis (excluding Bucket B test files, which burn down alongside `261214-refactor-legacy-go-testwait-baseline-burndown` and `261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown`). Clean up stale `.gitattributes:70` (`dashboard-companion-vrm-colead.js`) in a dedicated cleanup/asset pass once verified. Revisit deferred exclusions (`runner_conv.go`, `hooks/claude-mod/{dashboard,watcher}.ts`) only when dedicated structural/harness tickets are created.

#### Wave 2 Batch 1A Child Inventory (7 100%-Disjoint Tickets; 21 Oversized Files)

| Batch / conflict axis | Ticket | Targets | Status | Landing prerequisite |
|---|---|---|---|---|
| W2-1A / internal/mcp Go | `261224-refactor-split-mcp-core-wave2-batch1` | session_state.go, server_fs.go, implement_resolver.go | .done | none |
| W2-1A / internal/wsagent Go | `261224-refactor-split-wsagent-runner-wave2-batch1` | runner.go, runner_conv_input.go, runner_events.go | .done | none |
| W2-1A / wsdoc+wstracker+wschat Go | `261224-refactor-split-wsdoc-wstracker-wschat-wave2-batch1` | tickets_mutate.go, check.go, view.go, mail_archive.go | .done | none |
| W2-1A / wsdashboard Go | `261224-refactor-split-wsdashboard-go-wave2-batch1` | composer_exec.go, sse.go, pageview_inbox.go | .done | none |
| W2-1A / frontend/src TS | `261224-refactor-split-frontend-ts-wave2-batch1` | command-modal.ts, overview-agents.ts, ws-view/compiler.ts, scenery/ground-meadow-terrain.ts | .done | none |
| W2-1A / desktop/electron CJS | `261224-refactor-split-desktop-cutover-and-i18n` | cutover-process.cjs, i18n.cjs | .done | none |
| W2-1A / pages.go serial slot 1 | `261224-refactor-split-dashboard-ticketmap-and-tracker-panel` | dashboard-ticketmap.js, tracker-panel.js | .done | none |

#### Wave 2 `pages.go` Serial Slot 2 & Seam-Audit Findings (`develop @ d593496c5a29`)

- `pages.go` **Slot 2** (`261224-refactor-split-dashboard-assets-wave2-slot2`, `blocked-by: [261224-refactor-split-dashboard-ticketmap-and-tracker-panel]`): splits `dashboard-ticketmap-graph.js`, `dashboard-leads.js`, and `tracker-wiki.js` (0 `allowlist.tsv` rows, low reader fan-out; `cards-gallery-global.js` deferred behind active `261224-feat-ext-chat-ui-polish-and-mail-docked-header`).
- **`companion/default-pack/state-machine.js` (`61,355 B`) verdict — DO NOT mechanically split:** zero-import sandbox ES module (`Content-Security-Policy: default-src 'none'; sandbox`, `connect-src 'none'`), flat-file manifest & SHA-256 `scriptDigest` / materialize byte-equality contract (`companion_pack_base_override.go`, `companion_state_machine_routes.go`). Treated as a genuine single-file override candidate (like `holder.py` / `ws-mcp-launcher.py`); keep `.gitattributes` unchanged unless Owner explicitly approves a `64K` override.
- **`pre-router` `.done/` (`f28decc21eae`) unblocked:** `internal/wsagent/runner_operations.go` (`46,059 B`) and `internal/wsagent/ephemeral_pool.go` (`41,461 B`) are no longer warm-branch overlaps and are eligible for Wave 2 Batch 2.
- **`dashboard-settings*.{js,css}` (`8` files > `35,840 B`) hazard:** `script_bundles.go:155-156` and `pages.go:1124,1177` join slices with `"\n;\n"`, so single-IIFE splits must concatenate with `""` or extract standalone closures and sync `ai-docs/manuals/config-settings-ui.md:65`.

Next Wave 2 Batch 1B+ cohorts (queued/promoting):
- `internal/wsdashboard/assets/` serialized `pages.go` Slot 3+: `capsules.js` (16 raw readers + `allowlist.tsv:30`), `dashboard-frames.js` (13 raw readers + 6 `allowlist.tsv` rows), `cards-gallery-global.js` (deferred behind `261224-feat-ext-chat-ui-polish-and-mail-docked-header`), and the 8-file `dashboard-settings*` lane.
- `internal/wswhiteboard/assets/` (serialized with `render_assets.go`, `script_bundles.go`, `asset_source_test.go`): `stream-range.js`, `topic-reply-bar.js`, `stream-view.js`, `pill.js`, `stream-navigation.js`, `page-stream.css`, `stream.js`, `page-items.css`.
- Remaining Go batches: `internal/mcp/config_registry.go` (`config-settings-ui.md`) + `live_snapshot.go` + `session_migration_stores.go` + `dashboard_page.go` + `worktree_release.go`; `internal/wsagent/record.go` (4 live test pins) + `session_migration_jobs.go` + `runner_operations.go` + `account_slots.go` + `support.go` + ...; `internal/wsdashboard/plan_usage.go` (13 `harness_name_scan_test.go` rows) + `global_panels.go` + `companion_pack_*`; `internal/wsext/cache.go` + `internal/wsmeta/{holder_quarantine,store}.go` + `internal/holderhub/cutover_stop.go` + `internal/wsconfig/*` + remaining `internal/*`.
- Remaining `frontend/src/**/*.ts` (~18 files): `lib/claude-import-picker.ts`, `lib/window-camera.ts`, `user-alert.ts`, `ephemeral-audit.ts`, `workflow-mode-ui.ts`, etc. (`ext-chat/chat-view.ts` and `global-docking.ts` deferred behind `261224-feat-ext-chat-ui-polish-and-mail-docked-header`).

### Result (c8b609bcd4) - 2026-12-25

- Wave 1: 15/15 `.done/` (unchanged).
- Wave 2: Batch 1A inventory 7/7 `.done/` (table rows updated from `ready/`), plus `261224-refactor-split-dashboard-assets-wave2-slot2`. Counting every `261224-refactor-split-*` child, `.done/` holds 65 tickets (43 with `wave2` in the stem, the rest being Wave 1 children, Batch 1A lane tickets and dashboard-settings/wswhiteboard slot tickets); `ready/`, `todo/` and `idea/` hold 0 such children. Wave 2 child tickets therefore show no open item in the board.
- The Wave 2 Batch 1B+ cohort bullets above were planning snapshots; their child tickets (assets slot3, settings, wswhiteboard slots, Go batch 2 lanes, frontend-ts batches 2-4, ext-chat docking) are all `.done/`.
- Still open, so this umbrella stays in `todo/`: not re-verified in this sync were the post-Wave-2 byte audit (remaining `> 35 KiB` Bucket A files), the stale `.gitattributes:70` override cleanup, the deferred exclusions (`runner_conv.go`, `hooks/claude-mod/*`, `dashboard.tmpl`, `bridge.nsi`, `companion/default-pack/state-machine.js`), and Bucket B test-file burndown.

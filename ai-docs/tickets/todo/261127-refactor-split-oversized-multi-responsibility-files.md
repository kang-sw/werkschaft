---
title: "1,000라인 초과·다중 책임 소스 파일 전수 조사 및 모듈 분리 리팩터링"
sage-review-design: required
sage-review-completeness: required
related:
  261218-refactor-split-dashboard-locks-view-asset: "Wave 1 serial assets slot 1 (dashboard-locks-view.js)"
  261224-refactor-split-wsagent-compaction: "Wave 1 parallel lane 1 (wsagent Go)"
  261224-refactor-split-wsdashboard-go-expiry-and-openrouter: "Wave 1 parallel lane 2 (wsdashboard Go)"
  261224-refactor-split-jstestwait-and-wsext-supervisor: "Wave 1 parallel lane 3 (frontendcontract & wsext Go)"
  261224-refactor-split-frontend-ts-wave1: "Wave 1 parallel lane 4 (frontend/src TS)"
  261224-refactor-split-desktop-runtime-manager: "Wave 1 parallel lane 5a (desktop/electron CJS)"
  261224-refactor-split-dev-and-headless-scripts: "Wave 1 parallel lane 5b (scripts)"
  261224-refactor-split-wswhiteboard-view-css-and-popup-composer: "Wave 1 parallel lane 6 (wswhiteboard assets)"
  261224-refactor-split-dashboard-settings-assets: "Wave 1 Batch 2 Settings (settings loader axis)"
  261224-refactor-split-dashboard-tracker-assets: "Wave 1 Batch 2A pages.go Part 1 slot 2"
  261224-refactor-split-dashboard-audit-and-jank-assets: "Wave 1 Batch 2A pages.go Part 1 slot 3"
  261224-refactor-split-dashboard-conv-and-stream-assets: "Wave 1 Batch 2A pages.go Part 1 slot 4"
  261224-refactor-split-dashboard-rail-overview-usage-assets: "Wave 1 Batch 2B pages.go Part 2 slot 5"
  261224-refactor-split-dashboard-virtual-and-companion-assets: "Wave 1 Batch 2B pages.go Part 2 slot 6"
  261224-refactor-split-dashboard-css-wave1: "Wave 1 Batch 2B pages.go Part 2 slot 7"
---

# Split Oversized Multi-Responsibility Source Files

## Background

During day-to-day feature delivery on `develop`, `ws/git.merge` repeatedly surfaced `size_hard_limit` / file-size advisories (e.g., `dashboard-board-anchor.js`, `runner_conv.go`, `support.go`). Per owner directive (2026-11-27 10:24 KST; recorded in clone note `ignore-file-size-advisories-20261127`), per-merge file-size advisories were deferred rather than split piecemeal during unrelated feature commits, and consolidated here (superseding the duplicate `261126-refactor-oversized-multi-responsibility-files` placeholder) for intentional, responsibility-driven modularization.

An initial line-count baseline on `develop` (`cd4d87742`, 2026-11-27) identified 69 unique production files exceeding 1,000 lines. On 2026-11-29, the owner superseded line-count triage with a byte-size standard (`40 KiB` soft / `80 KiB` hard). The byte-guard switch has since shipped (`agents-plugin-tool/internal/mcp/git_merge_size.go:15-68`, enforcing `40 KiB` soft / `80 KiB` hard with legacy `*_lines` keys deprecated and ignored).

A fresh audit on `develop @ 1546c988ea59` (`git ls-tree -r -l HEAD`, threshold `> 35,840 B` = `35.0 KiB`) yields:

- **247 Bucket A production files** (246 at `17626ebfe4c2` + `agents-plugin-tool/frontend/src/scenery/ground-meadow-terrain.ts` at `49,498 B` landed at `941dd2b29a0b`). Only **9 Bucket A files are `>= 80 KiB`** (12 `>= 80 KB`), down from 21 HARD in the 2026-11-29 baseline.
- **382 Bucket B test/harness files** (deferred out of mechanical splitting; see `(6927)=a`).
- **29 Bucket C generated/vendored/binary files** (excluded).
- **937 Bucket D docs/mockups/JSON/golden files** (excluded).

## Decisions

### Historical Decisions (2026-11-27 to 2026-11-29)

- `(1855)=f`: Run this refactoring (`261127`) first under the new byte-size standard, then switch `git_merge_size` to byte-based thresholds and deprecate legacy downstream line-count settings (the byte-guard switch has now shipped).
- `(1701)=b`: Confirmed byte thresholds: **`40 KiB (soft) / 80 KiB (hard)`** (2026-11-29 baseline: 87 unique production files on `HEAD` — **21 HARD >= 80 KiB**, **66 SOFT 40.0–79.9 KiB**; excluding 3 mirrors `register.ts`/`dashboard.ts`/`watcher.ts` and `scripts/test_dev.py`). Note `wsagent/agy.go` was already split (`354L / 16.1 KiB`).
- `(1699)=a`: Original 2-wave plan — Wave 1 targeting the 21 HARD (`>= 80 KiB`) files (+ Companion SOFT 8), Wave 2 targeting remaining SOFT (`40–79.9 KiB`), plus follow-up byte-guard switch (now shipped).
- `(1700)=a`: Original 3-lead parallel non-overlapping domain split (Art Lead Companion/VRM, Feature 1 Lead Dashboard Tracker/Board/Rail/Settings, Main Lead Go Core/Holder/Hooks/Headless + Conversation/Cards/Lifecycle/Files). Superseded operationally for remaining inventory by `(6927)=a` and `(6928)=a`.
- `(1702)=a`: 2-stage hybrid tier strategy (Stage 1 lead/`large` triage & boundary brief -> Stage 2 `medium` fanout for routine splits, `large` for high-coupling cores) and `.gitattributes` anti-abuse governance: workers never raise `.gitattributes` limits directly; verified single-responsibility override candidates are recorded in the table below.

### Updated Decisions (2026-12-24)

- **`(6927)=a` (Bucket A production-first 2-wave split):**
  - **Wave 1** covers `>= 60 KiB` (`>= 61,440 B`) Bucket A production files.
  - **Wave 2** expands sequentially to `35–60 KiB` Bucket A production files.
  - **Bucket B tests (382 files)** are deferred out of mechanical splitting because `internal/wstestutil/testdata/testwait-baseline/*.tsv` (364 Go test files) and `internal/frontendcontract/testdata/jstestwait-baseline.tsv` (260 JS/TS test files) pin filenames/functions under `rule.unified-test-wait-criteria`; handle those alongside `261214-refactor-legacy-go-testwait-baseline-burndown` and `261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown`.
  - Rejected: all-Bucket-A single pass, including Bucket B simultaneously, and `>= 80 KB`-only pilot.
- **`(6928)=a` (Umbrella tracker + parallel disjoint child tickets):**
  - Keep `261127` as the refreshed `todo/` umbrella tracker.
  - Promote `261218-refactor-split-dashboard-locks-view-asset` immediately as Wave 1 serial assets slot 1.
  - Decompose remaining Wave 1 work into small 3–5 file disjoint parallel tickets per package/conflict axis, serializing `internal/wsdashboard/assets/` on the shared `pages.go` / `asset_source_test.go` axis.
  - Rejected: single monolithic multi-phase ticket and 1-file-per-ticket granularity.
- **Target output size & compatibility:** Target `<= 30 KiB` (`<= 30,720 B`) per resulting file (or `< 35 KiB` / `< 35,840 B` for `261218-refactor-split-dashboard-locks-view-asset` per `(5833)=a`). Every split is a **`T0 transparent` behavior-preserving mechanical split** (no wire, schema, store, API, DOM/CSS contract, or manifest changes).
- **Explicit Wave 1 exclusions & deferrals:**
  - Standalone single-file deploy exemption: `agents-plugin-wsflow/bin/ws-mcp-launcher.py` (`115,158 B`, `.gitattributes:27` `-ws-size-guard`).
  - Single-file embedded & disabled legacy holder: `agents-plugin-tool/internal/wsholder/holder.py` (`90,627 B`, `.gitattributes:72` `ws-size-guard-bytes=120K`, pinned by `//go:embed`, `ScriptHash()`, `_file_sha256(__file__)`, `holder_qos_test.go`, `wsholdertest/host.go`, `wsholdergo/filter_parity_test.go`, and `tests/test_holder.py`; legacy production launch is disabled via `ErrLegacyLaunchDisabled`).
  - Deferred non-mechanical struct decomposition: `agents-plugin-tool/internal/wsagent/runner_conv.go` (`61,471 B`; `type conv struct` alone is `47,069 B` with 332 `&conv{...}` literals across `internal/wsagent/`).
  - Deferred external test-harness gap: `agents-plugin-wsflow/hooks/claude-mod/{dashboard.ts,watcher.ts}` (`77,727 B`, `71,749 B`; `*.test.ts` imports `claude-code/testing` with no repo CI runner).
  - Warm-branch overlaps excluded until landed/rebased: `#320` (`avoid-usher-macaw`: `internal/wsagent/children.go`, `cmd/ws-mcp/proxy.go`, `internal/mcp/server_dispatch.go`) and Slot 2 pre-router (`woozy-voice-acre`: `internal/wsdashboard/assets/dashboard-composer-delivery.js`, `internal/wsagent/backend.go`, `internal/wsagent/ephemeral_pool.go`).

## Constraints

- **Behavior-preserving refactors only (`T0 transparent`):** Every split must preserve observable behavior, DOM/CSS class contracts, HTTP/MCP schemas, exported signatures, JSON tags, and on-disk formats.
- **Cohesive boundaries within byte targets:** Split along cohesive domain boundaries (pure helpers vs orchestration vs I/O/rendering) rather than arbitrary line counts, targeting `<= 30 KiB` per resulting file (`< 35 KiB` for `261218-refactor-split-dashboard-locks-view-asset`).
- **Anti-abuse governance:** Workers must never raise `.gitattributes` `ws-size-guard` / `ws-size-guard-bytes` limits directly during splits. Single-responsibility exceptions are recorded in the override table below for batched owner review.
- **Package & asset parity:**
  - The sole distributed package is `agents-plugin-wsflow/`; any shipped surface touched must obey `ai-docs/manuals/shipped-surface-boundary.md` and `ai-docs/manuals/wsflow-mirroring.md`.
  - Any frontend JS/CSS split under `agents-plugin-tool/internal/wsdashboard/assets/` must preserve embedded asset loading order in `pages.go` / `asset_source_test.go`, `ai-docs/manuals/dashboard-style.md` tokens, and `ai-docs/manuals/performance.md` budgets.
- **Verification:** Run heavy Go `-race` / multi-package / frontend build / browser suites through `ws/exec.locked` per machine policy, and narrow targeted checks via `ws/exec.shell` / `ws/exec.run`.
- **Applicable manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/wsflow-mirroring.md` (when touching `agents-plugin-wsflow/`)
  - `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md` (when touching dashboard/whiteboard assets or `frontend/`)

## Single-Responsibility Byte-Guard Overrides

Current entries in `.gitattributes:72-74` (plus standalone deploy exemption at `.gitattributes:27`):

| File | Current Size | `.gitattributes` Limit | Rationale / Status | Approved By |
|---|---|---|---|---|
| `agents-plugin-tool/internal/wsholder/holder.py` | `90,627 B` (`88.5 KiB`) | `ws-size-guard-bytes=120K` (`.gitattributes:72`) | Single-file `//go:embed` + hash-pinned legacy holder; legacy production launch disabled via `ErrLegacyLaunchDisabled` | `261127` override (active) |
| `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm-colead.js` | `6,536 B` (`6.4 KiB`) | `ws-size-guard-bytes=52K` (`.gitattributes:73`) | **Stale override** (file has shrunk well below `40 KiB`); candidate for cleanup | `261127` override (stale) |
| `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js` | `39,823 B` (`38.9 KiB`) | `ws-size-guard-bytes=50K` (`.gitattributes:74`) | **Stale override** (file is now under `40 KiB`); candidate for cleanup | `261127` override (stale) |

Note: `agents-plugin-wsflow/bin/ws-mcp-launcher.py` (`115,158 B`) carries `-ws-size-guard` at `.gitattributes:27` as a standalone single-file deploy exemption.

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

### Phase 2: Wave 1 Batch 2 — Remaining `internal/wsdashboard/assets/` `>= 60 KiB` Files

After Wave 1 serial assets slot 1 (`261218-refactor-split-dashboard-locks-view-asset`) lands cleanly, decompose the remaining **23 `internal/wsdashboard/assets/` `>= 60 KiB` files** in serialized `pages.go` / `asset_source_test.go`-safe batches (each batch updating `pages.go`, `asset_source_test.go`, and direct source-loading tests cleanly without overlapping edits). Warm-branch overlap files (`dashboard-composer-delivery.js`, etc.) enter only after their active branches land or rebase.

#### Wave 1 Child Inventory (15 Tickets; HEAD `816616f0c416`)

Statuses below are the live directory status at this HEAD, not inferred completion from a batch label. The three Batch 2B drafts remain in `todo/` for ticket-handler promotion; this umbrella also stays in `todo/`.

| Batch / conflict axis | Ticket | Targets | Status at baseline | Landing prerequisite |
|---|---|---|---|---|
| 1A / pages.go serial slot 1 | `261218-refactor-split-dashboard-locks-view-asset` | dashboard-locks-view.js | ready | none |
| 1A / wsagent Go | `261224-refactor-split-wsagent-compaction` | compaction.go | ready | none |
| 1A / wsdashboard Go | `261224-refactor-split-wsdashboard-go-expiry-and-openrouter` | session_archive_child_expiry.go, openrouter_probe.go | ready | none |
| 1A / frontendcontract + wsext Go | `261224-refactor-split-jstestwait-and-wsext-supervisor` | jstestwait.go, supervisor.go | .done | none |
| 1B / frontend TS | `261224-refactor-split-frontend-ts-wave1` | frontend/src Wave 1 TS | ready | none |
| 1B / desktop CJS | `261224-refactor-split-desktop-runtime-manager` | electron/runtime-manager.cjs | .done | none |
| 1B / scripts | `261224-refactor-split-dev-and-headless-scripts` | dev/headless scripts | ready | none |
| 1B / whiteboard assets | `261224-refactor-split-wswhiteboard-view-css-and-popup-composer` | view CSS and popup composer | ready | none |
| 2 Settings / settings loader axis | `261224-refactor-split-dashboard-settings-assets` | dashboard settings assets | ready | none; coordinate shared asset manifests |
| 2A / pages.go Part 1 slot 2 | `261224-refactor-split-dashboard-tracker-assets` | tracker-mount.js, tracker-picker.js, tracker-menu.js | ready | `261218-refactor-split-dashboard-locks-view-asset` |
| 2A / pages.go Part 1 slot 3 | `261224-refactor-split-dashboard-audit-and-jank-assets` | audit and jank assets | ready | `261224-refactor-split-dashboard-tracker-assets` |
| 2A / pages.go Part 1 slot 4 | `261224-refactor-split-dashboard-conv-and-stream-assets` | drafts, conversation, stream, conv-motion assets | ready | `261224-refactor-split-dashboard-audit-and-jank-assets` |
| 2B / pages.go Part 2 slot 5 | `261224-refactor-split-dashboard-rail-overview-usage-assets` | rail.js, overview.js, usage-werk.js | todo | `261224-refactor-split-dashboard-conv-and-stream-assets` |
| 2B / pages.go Part 2 slot 6 | `261224-refactor-split-dashboard-virtual-and-companion-assets` | dashboard-board-virtual.js, dashboard-companion-state-machine.js | todo | `261224-refactor-split-dashboard-rail-overview-usage-assets` |
| 2B / pages.go Part 2 slot 7 | `261224-refactor-split-dashboard-css-wave1` | ext-chat-drawer.css, dashboard-locks.css, dashboard.css | todo | `261224-refactor-split-dashboard-virtual-and-companion-assets` |

The Settings ticket uses its own settings-script conflict axis; coordinate any common embed/source-manifest edits while preserving the seven-ticket `pages.go` chain above. Each successor rebases only after its predecessor lands. Batch 2B covers the final eight baseline targets in 25 fragments, all strictly `< 35,840 B`, with zero `allowlist.tsv` edits. The `<= 30 KiB` goal above remains the preferred target; these Wave 1 dashboard asset children use the strict `< 35 KiB` ceiling, including the cohesive 31,173 B overview first fragment. Their HEAD audit found no path-specific `.gitattributes` exception for these eight targets; retain global LF normalization. Locked warm-branch exclusions and Wave 2 deferrals above remain in force.

### Phase 3: Wave 2 — Remaining `35–60 KiB` Bucket A Production Files

Expand sequentially across the remaining `35–60 KiB` Bucket A production files (excluding Bucket B test files, which burn down alongside `261214-refactor-legacy-go-testwait-baseline-burndown` and `261214-refactor-legacy-playwright-js-and-browser-subprocess-burndown`). Clean up the stale `.gitattributes:73-74` overrides (`dashboard-companion-vrm-colead.js`, `dashboard-companion-rig-studio-stage.js`) in a follow-up pass once verified. Revisit deferred exclusions (`runner_conv.go`, `hooks/claude-mod/{dashboard,watcher}.ts`) only when dedicated structural/harness tickets are created.

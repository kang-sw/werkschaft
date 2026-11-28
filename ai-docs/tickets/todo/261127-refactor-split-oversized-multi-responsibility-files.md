---
title: "1,000라인 초과·다중 책임 소스 파일 전수 조사 및 모듈 분리 리팩터링"
sage-review-design: required
sage-review-completeness: required
---

# Split Oversized Multi-Responsibility Source Files

## Background

During day-to-day feature delivery on `develop`, `ws/git.merge` repeatedly surfaced `size_hard_limit` / file-size advisories (e.g., `dashboard-board-anchor.js`, `runner_conv.go`, `support.go`). Per owner directive (2026-11-27 10:24 KST; recorded in clone note `ignore-file-size-advisories-20261127`), per-merge file-size advisories were deferred rather than split piecemeal during unrelated feature commits, and consolidated here (superseding the duplicate `261126-refactor-oversized-multi-responsibility-files` placeholder) for intentional, responsibility-driven modularization.

An initial line-count baseline on `develop` (`cd4d87742`, 2026-11-27) identified 69 unique production files exceeding 1,000 lines. On 2026-11-29, the owner superseded line-count triage with a byte-size standard (`40 KiB` soft / `80 KiB` hard) ahead of switching `git_merge_size` to byte thresholds. Re-auditing `HEAD` under the byte-size standard yields **87 unique production files >= 40 KiB** (**21 HARD >= 80 KiB** and **66 SOFT 40.0–79.9 KiB**), excluding 3 identical `agents-plugin-wsflow/` mirrors (`register.ts`, `dashboard.ts`, `watcher.ts`), `scripts/test_dev.py` (test file), and vendored/generated/mockup assets. Notably, `wsagent/agy.go` is already split (`354L / 16.1 KiB`), and 14 lightweight Go/CSS files (`> 1000L` but `<= 36 KiB`, plus 20 files in `36–40 KiB`) fall cleanly below `40 KiB`.

## Decisions

- `(1855)=f`: Run this refactoring (`261127`) first under the new byte-size standard, then switch `git_merge_size` to byte-based thresholds and deprecate legacy downstream line-count settings (planned for the next minor release).
- `(1701)=b`: Confirmed byte thresholds: **`40 KiB (soft) / 80 KiB (hard)`** (87 unique production files on `HEAD`: **21 HARD >= 80 KiB**, **66 SOFT 40.0–79.9 KiB**; excluding 3 identical `agents-plugin-wsflow/` mirrors `register.ts`/`dashboard.ts`/`watcher.ts` and `scripts/test_dev.py`). Note `wsagent/agy.go` is already split (`354L / 16.1 KiB`) and 14 lightweight Go/CSS files (`> 1000L` but `<= 36 KiB`, plus 20 files in `36–40 KiB`) fall cleanly below `40 KiB`.
- `(1699)=a`: Wave 1 targets all **21 unique HARD (`>= 80 KiB`)** files (+ Companion SOFT 8 in Art's domain sweep); Wave 2 targets remaining SOFT (`40–79.9 KiB`); a follow-up ticket implements the `git_merge_size` byte-guard switch (`T0` `*_bytes` keys + deprecate `*_lines` + `.gitattributes` unit migration `ws-size-guard-bytes` or `k` suffix).
- `(1700)=a`: 3-lead parallel non-overlapping domain split:
  - **Art Lead (Companion / VRM — 2 HARD + 8 SOFT = 10 files)**: HARD `dashboard-companion-vrm.js` (100.8K), `dashboard-settings-companion.js` (92.0K); SOFT `dashboard-companion-rig-studio.js` (78.5K), `dashboard-companion-stage.js` (71.3K), `companion_phone.go` (53.8K), `companion_soul.go` (47.1K), `dashboard-companion-vrm-colead.js` (44.6K), `companion_soul_prompt.go` (41.7K), `dashboard-companion-rig-studio-stage.js` (41.4K), `dashboard-companion-vrm-props.js` (40.8K).
  - **Feature 1 Lead (Dashboard Tracker / Board / Rail / Settings — 7 HARD)**: `tracker.css` (152.4K), `dashboard-rail.css` (135.0K), `dashboard-board-anchor.js` (103.0K, `large`), `dashboard-board.js` (93.1K), `dashboard-settings.js` (87.1K), `tracker-window.js` (85.8K), `dashboard-leads.js` (83.8K).
  - **Main Lead (Go Core / Holder / Hooks / Headless + Conversation / Cards / Lifecycle / Files — 12 HARD)**: `mcp/server_schemas.go` (95.8K), `wsagent/runner_conv.go` (94.5K, `large`), `mcp/server_dispatch.go` (80.6K), `hooks/claude-mod/register.ts` (91.0K + wsflow mirror, `large`), `wsholder/holder.py` (88.5K, `large`), `scripts/rail-headless.mjs` (103.5K), `scripts/board-headless/toolbar-overview.mjs` (99.4K), `cards.js` (167.9K, `large`), `dashboard-conversation.css` (131.9K), `dashboard-lifecycle.js` (103.3K, `large`), `dashboard-conversation.js` (95.2K, `large`), `files.js` (86.4K).
- `(1702)=a`: 2-stage hybrid tier strategy (Stage 1 lead/`large` triage & boundary brief -> Stage 2 `medium` fanout for ~80% routine splits, `large` for high-coupling cores) and `.gitattributes` anti-abuse governance: workers never raise `.gitattributes` limits directly; verified single-responsibility override candidates are recorded in the table below and applied together in the follow-up byte-guard switch commit.

## Constraints

- **Behavior-preserving refactors only:** Every split must preserve observable behavior, DOM/CSS class contracts, HTTP/MCP schemas, and on-disk formats (`T0 transparent` unless a separate ticket explicitly settles otherwise).
- **Responsibility boundaries over mechanical line-slicing:** Split along cohesive domain boundaries (e.g., pure state/math vs DOM/HTTP wiring, parser vs store vs transport) rather than arbitrary byte or line counts.
- **Anti-abuse governance:** Workers must never raise `.gitattributes` `ws-size-guard` limits directly during splits. If a file is genuinely single-responsibility and should not be split mechanically, record it in `## Single-Responsibility Byte-Guard Overrides (Deferred to Byte-Guard Switch)` for batched review and application in the follow-up byte-guard switch commit.
- **Asset & mirror parity:**
  - Any `agents-plugin/` file mirrored in `agents-plugin-wsflow/` (`ws-mcp-launcher.py`, `hooks/claude-mod/{register,dashboard,watcher}.ts`) must follow `ai-docs/manuals/wsflow-mirroring.md` and keep parity tests green.
  - Any frontend JS/CSS split under `agents-plugin-tool/internal/wsdashboard/assets/` must preserve embedded asset loading order, `dashboard-style.md` tokens, and `performance.md` frontend update/file-touch budgets.
  - Any shipped surface touched must obey `ai-docs/manuals/shipped-surface-boundary.md`.
- **Verification:** Run Go tests on remote `w5090` (never local `go test` on Windows per AhnLab V3 rule) and local `node --test` / Playwright checks where applicable.

## Single-Responsibility Byte-Guard Overrides (Deferred to Byte-Guard Switch)

| File | Current KiB | Proposed Byte Limit | Single-Responsibility Rationale | Approved By |
|---|---|---|---|---|

## Phases

### Phase 1: Wave 1 — Split All 21 HARD (>= 80 KiB) Modules + Art Companion SOFT (8 Files)

Execute the 3-lead parallel non-overlapping domain split using the 2-stage hybrid tier strategy (Stage 1 lead/`large` triage and boundary brief -> Stage 2 `medium` fanout for routine splits, `large` for high-coupling cores marked below):

1. **Art Lead (Companion / VRM — 2 HARD + 8 SOFT = 10 files):**
   - HARD: `dashboard-companion-vrm.js` (100.8K), `dashboard-settings-companion.js` (92.0K).
   - SOFT: `dashboard-companion-rig-studio.js` (78.5K), `dashboard-companion-stage.js` (71.3K), `companion_phone.go` (53.8K), `companion_soul.go` (47.1K), `dashboard-companion-vrm-colead.js` (44.6K), `companion_soul_prompt.go` (41.7K), `dashboard-companion-rig-studio-stage.js` (41.4K), `dashboard-companion-vrm-props.js` (40.8K).
2. **Feature 1 Lead (Dashboard Tracker / Board / Rail / Settings — 7 HARD files):**
   - `tracker.css` (152.4K), `dashboard-rail.css` (135.0K), `dashboard-board-anchor.js` (103.0K, `large`), `dashboard-board.js` (93.1K), `dashboard-settings.js` (87.1K), `tracker-window.js` (85.8K), `dashboard-leads.js` (83.8K).
3. **Main Lead (Go Core / Holder / Hooks / Headless + Conversation / Cards / Lifecycle / Files — 12 HARD files):**
   - `mcp/server_schemas.go` (95.8K), `wsagent/runner_conv.go` (94.5K, `large`), `mcp/server_dispatch.go` (80.6K), `hooks/claude-mod/register.ts` (91.0K + wsflow mirror, `large`), `wsholder/holder.py` (88.5K, `large`), `scripts/rail-headless.mjs` (103.5K), `scripts/board-headless/toolbar-overview.mjs` (99.4K), `cards.js` (167.9K, `large`), `dashboard-conversation.css` (131.9K), `dashboard-lifecycle.js` (103.3K, `large`), `dashboard-conversation.js` (95.2K, `large`), `files.js` (86.4K).

### Phase 2: Wave 2 — Split Remaining SOFT (40.0–79.9 KiB) Multi-Responsibility Modules

Audit and decompose the remaining ~58 unique production files in the `40.0–79.9 KiB` band (excluding Art's 8 Companion SOFT files completed in Phase 1 and the 3 `agents-plugin-wsflow/` mirrors updated in lockstep with their `agents-plugin/` sources):
1. Apply the same 2-stage hybrid tier strategy across the 3 domain boundaries without overlapping edits.
2. Record any verified single-responsibility files in `## Single-Responsibility Byte-Guard Overrides (Deferred to Byte-Guard Switch)` rather than slicing mechanically or modifying `.gitattributes` directly.
3. After Wave 1 and Wave 2 settle, hand off to the dedicated follow-up `git_merge_size` byte-guard transition ticket (`T0` `*_bytes` keys, deprecation of legacy `*_lines` settings, `.gitattributes` unit migration to `ws-size-guard-bytes` or `k` suffix, and application of approved table overrides).

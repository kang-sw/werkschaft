---
title: "좌측 레일 헤더 '실시간 N' 칩 제거"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: baaf1a393e8a635c
sage-review-design-reviewed: baaf1a393e8a635c
completed: 2026-12-21
---

# Remove Left Rail Header 'Live N' Chip

## Background

In the left session rail header (`.rhd` inside the `r-rail` template at `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:638`), a static `<span class="chip">` displays `{{t "index.live" .Live}}` (`rail.live.title` tooltip) counting the total live sessions across all workspaces. Because each workspace row already displays its own `.ct` live count and the header also shows the `.chip.perm` approval badge, the Owner decided on whiteboard `(6322)=b` to remove this redundant global live-count chip from `.rhd`.

## Decisions

- **Compatibility tier: T0 transparent.** Pure server-rendered dashboard HTML template removal of one redundant `<span>` inside `.rhd`; no MCP tool, `/mcp` hello, shared store, config manifest, or i18n schema change.
- **Remove only the `.rhd` live-count chip (`dashboard.tmpl:638`) (Owner `(6322)=b`).** Remove the live-count `<span>` (`title="{{t "rail.live.title"}}">{{t "index.live" .Live}}</span>`) from `.rhd` while keeping the approval chip (`.chip.perm`) and per-workspace `.ct` live counters intact.
- **Keep `index.live` (technical).** It is still actively used by the index-page template (`dashboard.tmpl:609`) and the pinned historical fixture (`testdata/pre_effects/dashboard.tmpl:328,354`).
- **Keep `rail.live.title` in all 11 locale tables (technical).** It remains used by the live per-workspace `.ct` counter at `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl#L638`, as well as the pinned historical fixture `testdata/pre_effects/dashboard.tmpl:354`, which `wsi18n/keys_test.go:83-90` walks for both used-key and English-key sweeps; the exemption at `keys_test.go:127-132` is narrowly hard-coded to `gear.theme.auto*`. Retaining `rail.live.title` keeps `TestEveryEnglishKeyIsUsed` and `TestEveryUsedKeyIsInTheEnglishTable` passing without altering the pinned fixture or sweep policy.
- **Keep `RailView.Live` struct field and computation (technical).** Shared rail read state (`pageview_rail.go:37-48`, `pageview_rail_build.go:256-260`, `rail.go:350-365,399-407`) is asserted by six test functions across three files (`rail_test.go#L84-L85`, `rail_test.go#L177-L178`, `rail_test.go#L270-L271`, `rail_test.go#L425-L426`, `rail_lifecycle_test.go#L88-L89`, `rail_incremental_test.go#L107-L108`).
- **Keep existing rail chip CSS (technical).** `dashboard-rail.css:50-53` styles `.rail .chip` generically (shared with `.chip.perm` styled at `dashboard-rail-leads.css:10-15`); no live-chip-only CSS rule exists.
- **(6325) Technical, auto-confirmed from completeness review — Rendered workspace counter coverage.** Verify retained per-workspace `.ct` markup and counts outside `.rhd`, independently of the header-chip absence assertion. Rejected: relying on `view.Live` alone, which cannot detect accidental removal of workspace counter markup.
- **(6326) Announced, auto-confirmed from design review — Required visual verification.** Include the implementation's live-source visual peek/look gate required by `ai-docs/manuals/frontend-authoring.md#L223-L224`; report it under `omitted:` if unrun. A separate approved mockup is unnecessary for this settled existing-surface removal (`ai-docs/manuals/live-ui-workflow.md#L17-L24`).
- **Rejected alternatives:** Option A (`(6322)` keeping the chip with clarified tooltip/copy) was rejected per Owner `(6322)=b`; removing `rail.live.title` or `RailView.Live` was rejected because of the pinned `pre_effects` fixture i18n sweep and shared rail read-state tests.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Follow `ai-docs/manuals/shipped-surface-boundary.md` for the shipped dashboard template surface.
- Follow `ai-docs/manuals/release-compatibility.md` for the T0 compatibility classification.
- Follow `ai-docs/manuals/performance.md` and `ai-docs/manuals/testing.md` for tooling and verification boundaries.
- Follow `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, and `ai-docs/manuals/live-ui-workflow.md` for dashboard asset and frontend changes.
- Keep `agents-plugin-tool/internal/wsdashboard/testdata/pre_effects/dashboard.tmpl`, all 11 locale files, and `RailView.Live` untouched.

## Prior Decisions

- 261220-feat-rail-virtual-groups-icon-toggle-dnd-and-density (2026-12-21, commit): "Owner decisions (6283)=a and (6285)=a; Compatibility Tier T0 transparent" — bearing: constrains
- 261127-feat-ws-non-git-directory-workspace-support (2026-11-29, commit): "Rejected: a separate plain-only button style; reused .rnew markup and added .wsbar:hover .rnew to the CSS opacity rule." — bearing: constrains
- 261114-bug-ws-dashboard-rail-drag-regression (2026-11-14, commit): "Owner-approved T0: optional schema-1 worktree_order and wtmove {workspace,path,before|after}; full displayed inventory includes root and empty groups." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 edits agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl and agents-plugin-tool/internal/wsdashboard/rail_test.go |
| scope.surface | public-interface | User-visible r-rail header markup; T0 template-only removal, no wire change |
| scope.new_public_symbol | no | No new symbol; RailView.Live retained |
| scope.new_type_contract | no | RailView fields and signatures retained |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/rail_test.go |
| complexity.reuse_points | confirmed | Existing r-rail render assertions in rail_test.go; existing CountApproval and workspace Live projections |
| complexity.side_effect_risk | low | Removes one span; retains approval controls, workspace counters, shared state and CSS |
| risk.correctness | low | Exact header span at dashboard.tmpl#L638; adjacent controls retained and covered by markup assertions |
| risk.fit | low | Owner-approved removal within existing r-rail template and rail_test.go |
| risk.test | moderate | Header-scoped assertion must distinguish retained workspace rail.live.title counters and exercise nonzero approval state |
| risk.security_or_contract | low | T0 display-only deletion; no permission control, persisted schema or MCP argument changes |

## Phases

### Phase 1: Remove redundant live-count chip from left rail header and add regression test

Edit `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:638` to remove only the live-count `<span>` inside `.rhd`, preserving `.chip.perm` and per-workspace `.ct`.

Add targeted markup assertions in `agents-plugin-tool/internal/wsdashboard/rail_test.go` using live workspace rows and a nonzero approval state. Scope the removed live-count chip assertion to rendered `.rhd`, preserve its `.chip.perm` approval badge, and separately assert that workspace `.ct` counters outside `.rhd` retain their expected nonzero counts and translated `rail.live.title` tooltip. Also retain the `view.Live` assertion; do not use whole-rail tooltip absence as a proxy for header-chip removal.

Perform the live-source visual peek/look required by `ai-docs/manuals/frontend-authoring.md#L223-L224`, following the build and activation rules in `ai-docs/manuals/live-ui-workflow.md`. Compare before/after rail captures to verify the header live-count chip is gone while approval and per-workspace counters remain intact. No approved mockup is supplied or required for this settled removal. If the visual check cannot be run, record it under `omitted:` with the reason rather than report it as passed.

Verification: from `agents-plugin-tool/`, run `go test ./internal/wsdashboard/... ./internal/wsi18n/...` through `ws/exec.locked` (multi-package check; confirming `TestEveryEnglishKeyIsUsed` and `TestEveryUsedKeyIsInTheEnglishTable` pass). Also run `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` (definitions: `agents-plugin-tool/internal/wstestutil/testwait_guard_test.go#L98`, `agents-plugin-tool/internal/wstestutil/wstestutil_test.go#L206`). The package generator is not a dashboard asset gate: `agents-plugin-tool/scripts/generate-package-assets.py#L19-L22` selects wsflow package inputs, not this dashboard template.

### Result (bdf0586cc3) - 2026-12-21

Removed only the global live-count `<span class="chip" title="{{t "rail.live.title"}}">{{t "index.live" .Live}}</span>` from `.rhd` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` (commit bdf0586cc35831b6aaeca64dbfabc27b7c300ac2 on impl/develop/study-carve-gap, range e6153cb7e075913ab56624c21076fca3774570a1..bdf0586cc35831b6aaeca64dbfabc27b7c300ac2). Added `TestRailMarkupHeaderNoLiveChip` in `rail_test.go`: header-scoped absence of the chip/`live 7` at `Live=7`, retained `.chip.perm` at `CountApproval=2`, and workspace `.ct` counters (1 and 4, `live sessions` tooltip) outside `.rhd`. Untouched: `.chip.perm`, per-workspace `.ct`, `index.live`/`rail.live.title` in all 11 locales, `testdata/pre_effects/dashboard.tmpl`, `.rail .chip` CSS, and `RailView.Live` (incl. existing `baseView.Live != 7` assertion).

Verification: `go test ./internal/wsdashboard/... ./internal/wsi18n/... -count=1` via ws/exec.locked PASS (wsdashboard 828.998s, wsi18n 8.877s; incl. TestEveryEnglishKeyIsUsed); `TestTestwaitRatchet|TestWindowsTestStaticGuards` PASS; `TestRailMarkupHeaderNoLiveChip` PASS; `generate-package-assets.py --check` PASS (not a dashboard gate per ticket note); `git diff --check` PASS. Compatibility T0 transparent.

Visual: offline rendered-HTML Playwright before/after in this worktree (real `renderRailRegion` output, durable Playwright path) — before shows `live 7` beside Sessions, after it is gone while perm `2` and `.ct` 1/4 remain. Live-source peek/look NOT run: standing lead instruction forbade touching the live daemon/activating `/api/dev/live-source` (dashboard.tmpl is a Go template); offline captures substituted.

Review: lead-approved `lite` — independent read-only code-review-lite (medium) and code-review-performance:medium over e6153cb..bdf0586 both clean with clean receipts recorded for exact HEAD; no `escalation:` line in either findings artifact.
